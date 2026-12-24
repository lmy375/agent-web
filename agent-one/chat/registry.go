package chat

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// ThreadRecord is one directory row plus what the next process start needs, and
// is also the mapped model: the table is this struct and nothing else.
//
// Options has every knob the kind offers filled on a thread created here; it
// stays one JSON column because it is kind-specific and grows with the
// descriptors, and a column per knob would tie the schema to the protocol's
// enum set. A row materialized from a harness's own history starts with empty
// options, so resuming the conversation keeps the settings the harness
// recorded for it. UpdatedAt is this server's clock for threads created here
// and the harness's last activity for imported ones; the directory's keyset
// cursor sorts on this column.
//
// NativeID is the harness's own identifier and is deliberately not the thread
// id's suffix: Claude lets us pin a session id up front, but Codex and OpenCode
// only mint one when the first turn starts, and a cold thread still has to have
// a stable id to appear in the directory.
type ThreadRecord struct {
	ThreadID  string                 `gorm:"primaryKey;index:threads_keyset,priority:2,sort:desc"`
	AgentKind protocol.AgentKind     `gorm:"not null"`
	NativeID  string                 `gorm:"not null"`
	Cwd       string                 `gorm:"not null"`
	Title     *string                // NULL until the owner names the thread
	Options   protocol.ThreadOptions `gorm:"serializer:json;not null"`
	// SystemPrompt is the workspace prompt as it stood when this thread was
	// created, already reduced to what this kind can do with it. A thread keeps
	// what it started with: the harnesses that take a prompt take it when the
	// conversation opens, so following a later edit would mean one set of
	// instructions for the turns before it and another for the turns after.
	// The column has no NOT NULL because rows written before it existed read
	// back as the zero value, which is no prompt.
	SystemPrompt protocol.SystemPrompt `gorm:"serializer:json"`
	CreatedAt    time.Time             `gorm:"not null"`
	UpdatedAt    time.Time             `gorm:"not null;index:threads_keyset,priority:1,sort:desc"`
}

func (ThreadRecord) TableName() string { return "threads" }

// settingsRow is the one row of workspace settings. Its id is pinned to 1, so
// a save replaces the row rather than growing the table.
type settingsRow struct {
	ID           uint                  `gorm:"primaryKey"`
	Locale       protocol.Locale       `gorm:"not null"`
	SystemPrompt protocol.SystemPrompt `gorm:"serializer:json;not null"`
	Model        protocol.ModelConfig  `gorm:"serializer:json"`
}

func (settingsRow) TableName() string { return "settings" }

const settingsRowID = 1

// Registry is this web UI's SQLite database: the threads it created or
// materialized from a harness's own history, and the workspace settings, so a
// preference follows the owner to any browser.
type Registry struct {
	db *gorm.DB

	// Wired once by the service, which is the only thing that knows every
	// backend: a row's run state lives in its harness, not in this database.
	mu       sync.Mutex
	runState func(ThreadRecord) protocol.ThreadRunState
	publish  func(protocol.ServerEvent)
}

// NewRegistry opens the database and migrates it, creating both as needed. A
// file that will not open is the owner's to deal with: the reasons are as often
// a permission or a disk as a damaged file, and a server that moves one aside
// to start anyway throws away a healthy directory to do it.
func NewRegistry(path string) (*Registry, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		// Every failure here already reaches the caller as a value; a library
		// writing to stdout on its own would be the only thing in this server
		// that does.
		Logger: logger.Discard,
		// The stamps GORM writes are a cursor's sort key and reach the client
		// as JSON, so they are UTC wherever the machine happens to be.
		NowFunc: func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	// One connection serialises every statement, which for a few kilobytes
	// belonging to a single user is cheaper than reasoning about SQLITE_BUSY.
	// WAL and the timeout cover the one case that leaves: a second server
	// started by accident against the same file.
	pool.SetMaxOpenConns(1)
	for _, pragma := range []string{`PRAGMA journal_mode = WAL`, `PRAGMA busy_timeout = 5000`} {
		if err := db.Exec(pragma).Error; err != nil {
			return nil, err
		}
	}
	// Migrating on every start is what keeps a schema change to editing the
	// struct above. It only ever adds tables, columns and indexes, so a binary
	// rolled back still reads the database a newer one left behind.
	if err := db.AutoMigrate(&ThreadRecord{}, &settingsRow{}); err != nil {
		return nil, err
	}
	// SQLite creates its files 0644. The records name every directory their
	// owner works in, so they get 0600; the write-ahead files SQLite creates
	// from here on inherit the database's mode.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Chmod(path+suffix, 0o600); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return &Registry{db: db}, nil
}

func (r *Registry) Close() error {
	pool, err := r.db.DB()
	if err != nil {
		return err
	}
	return pool.Close()
}

// Wire supplies what composing a ThreadSummary needs. Calling it twice is a
// wiring bug, not a runtime case, so it simply overwrites.
func (r *Registry) Wire(runState func(ThreadRecord) protocol.ThreadRunState, publish func(protocol.ServerEvent)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runState, r.publish = runState, publish
}

// Get reads one record, telling a missing row apart from a database failure.
func (r *Registry) Get(threadID string) (ThreadRecord, error) {
	var rec ThreadRecord
	err := r.db.First(&rec, "thread_id = ?", threadID).Error
	if err == nil {
		return rec, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ThreadRecord{}, protocol.Errorf(protocol.CodeThreadNotFound, "unknown thread %s", threadID)
	}
	return ThreadRecord{}, protocol.Errorf(protocol.CodeInternal, "cannot read thread %s: %v", threadID, err)
}

// Put inserts or replaces a record and publishes the new row.
func (r *Registry) Put(rec ThreadRecord) error {
	if err := r.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&rec).Error; err != nil {
		return err
	}
	r.publishRow(rec)
	return nil
}

// Ensure inserts rec when no row has its id and returns the stored row either
// way, so two requests opening the same harness session at once do not
// overwrite what the first one already changed.
func (r *Registry) Ensure(rec ThreadRecord) (ThreadRecord, error) {
	result := r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec)
	if result.Error != nil {
		return ThreadRecord{}, protocol.Errorf(protocol.CodeInternal, "cannot store thread %s: %v", rec.ThreadID, result.Error)
	}
	stored, err := r.Get(rec.ThreadID)
	if err != nil {
		return ThreadRecord{}, err
	}
	if result.RowsAffected > 0 {
		r.publishRow(stored)
	}
	return stored, nil
}

// Update mutates one record in place, bumps UpdatedAt, publishes the row and
// returns the stored record -- so it is for real record changes, and a run
// state that moved is Republish. A thread this database does not have comes back
// as CodeThreadNotFound: a backend may report on a thread the owner deleted a
// moment ago, and its caller can ignore that.
func (r *Registry) Update(threadID string, mutate func(*ThreadRecord)) (ThreadRecord, error) {
	var rec ThreadRecord
	// The transaction commits before anything is published: it holds the single
	// connection, so a publish callback that reads the registry back would
	// deadlock if it ran inside.
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&rec, "thread_id = ?", threadID).Error; err != nil {
			return err
		}
		mutate(&rec)
		// Save writes every column and lets GORM stamp UpdatedAt, which is what
		// lifts the thread back to the top of the directory.
		return tx.Save(&rec).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ThreadRecord{}, protocol.Errorf(protocol.CodeThreadNotFound, "unknown thread %s", threadID)
		}
		return ThreadRecord{}, protocol.Errorf(protocol.CodeInternal, "cannot update thread %s: %v", threadID, err)
	}
	r.publishRow(rec)
	return rec, nil
}

// ReplaceModelSelection rewrites stored thread models that followed a workspace
// override: each key is the model a thread may carry, and its value is the
// replacement, or empty to return the thread to its harness's own default.
// UpdatedAt is kept: a settings change must not reorder the directory.
func (r *Registry) ReplaceModelSelection(replacements map[string]string) error {
	if len(replacements) == 0 {
		return nil
	}
	var changed []ThreadRecord
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var records []ThreadRecord
		if err := tx.Find(&records).Error; err != nil {
			return err
		}
		for _, rec := range records {
			if rec.Options.Model == nil {
				continue
			}
			replacement, ok := replacements[*rec.Options.Model]
			if !ok {
				continue
			}
			if replacement == "" {
				rec.Options.Model = nil
			} else {
				rec.Options.Model = protocol.Ptr(replacement)
			}
			if err := tx.Omit("updated_at").Save(&rec).Error; err != nil {
				return err
			}
			changed = append(changed, rec)
		}
		return nil
	})
	if err != nil {
		return protocol.Errorf(protocol.CodeInternal, "cannot reset thread models: %v", err)
	}
	for _, rec := range changed {
		r.publishRow(rec)
	}
	return nil
}

// Touch bumps UpdatedAt so the thread rises to the top of the directory.
func (r *Registry) Touch(threadID string) { _, _ = r.Update(threadID, func(*ThreadRecord) {}) }

// Republish re-emits a row whose run state moved. The record itself is
// unchanged, so nothing is written to disk.
func (r *Registry) Republish(threadID string) {
	if rec, err := r.Get(threadID); err == nil {
		r.publishRow(rec)
	}
}

func (r *Registry) Remove(threadID string) error {
	result := r.db.Delete(&ThreadRecord{}, "thread_id = ?", threadID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return nil
	}
	r.mu.Lock()
	publish := r.publish
	r.mu.Unlock()
	if publish != nil {
		publish(protocol.ThreadDeleted(threadID))
	}
	return nil
}

// publishRow emits a row's current state. It must be called with no transaction
// still open, so a publish callback is free to read the registry back on its
// single connection.
func (r *Registry) publishRow(rec ThreadRecord) {
	r.mu.Lock()
	publish := r.publish
	r.mu.Unlock()
	if publish != nil {
		publish(protocol.ThreadUpdated(r.Summary(rec)))
	}
}

// Summary composes a directory row. The record already carries the kind, so the
// run state comes from its backend without reading this registry again.
func (r *Registry) Summary(rec ThreadRecord) protocol.ThreadSummary {
	r.mu.Lock()
	runState := r.runState
	r.mu.Unlock()
	state := protocol.StateIdle
	if runState != nil {
		state = runState(rec)
	}
	return protocol.ThreadSummary{
		ThreadID:  rec.ThreadID,
		AgentKind: rec.AgentKind,
		Title:     rec.Title,
		Cwd:       rec.Cwd,
		UpdatedAt: rec.UpdatedAt,
		RunState:  state,
		Options:   rec.Options,
	}
}

// All returns every row, newest first, for the service to merge with the
// sessions harnesses recorded on their own.
func (r *Registry) All() ([]ThreadRecord, error) {
	var records []ThreadRecord
	if err := r.db.Order("updated_at DESC, thread_id DESC").Find(&records).Error; err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "cannot list threads: %v", err)
	}
	return records, nil
}

// Settings reads the workspace settings. An install where nothing has been
// saved yet has no row, which is the defaults rather than a failure.
func (r *Registry) Settings() (protocol.WorkspaceSettings, error) {
	var row settingsRow
	if err := r.db.First(&row, settingsRowID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return protocol.DefaultSettings(), nil
		}
		return protocol.WorkspaceSettings{}, err
	}
	return protocol.WorkspaceSettings{Locale: row.Locale, SystemPrompt: row.SystemPrompt, Model: row.Model}, nil
}

// SaveSettings replaces the single row. The caller has already validated it.
func (r *Registry) SaveSettings(settings protocol.WorkspaceSettings) error {
	row := settingsRow{ID: settingsRowID, Locale: settings.Locale, SystemPrompt: settings.SystemPrompt, Model: settings.Model}
	return r.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}
