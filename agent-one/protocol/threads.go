package protocol

import (
	"encoding/base64"
	"maps"
	"strings"
	"time"
)

// ThreadOptions are the knobs set_options can change. Settings is keyed by
// OptionGroup.ID and its values are the harness's own, carried through
// untouched. A nil model or an absent setting means: on create, the descriptor
// default; in set_options, unchanged; on a listed thread, a knob this kind
// does not have (every knob it has is filled).
type ThreadOptions struct {
	Model    *string           `json:"model"`
	Settings map[string]string `json:"settings"`
}

// Setting is the value of one knob, or "" when this kind has no such knob.
func (o ThreadOptions) Setting(id string) string { return o.Settings[id] }

// Set stores one knob's value, allocating the map on first use.
func (o *ThreadOptions) Set(id, value string) {
	if o.Settings == nil {
		o.Settings = map[string]string{}
	}
	o.Settings[id] = value
}

// Merge returns these options with every field next fills applied. Settings
// merge key by key, so changing one knob never clears the others.
func (o ThreadOptions) Merge(next ThreadOptions) ThreadOptions {
	if next.Model != nil {
		o.Model = next.Model
	}
	if len(next.Settings) > 0 {
		merged := maps.Clone(o.Settings)
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, next.Settings)
		o.Settings = merged
	}
	return o
}

// ThreadKeyset is a cursor over (updated_at desc, thread_id desc). Every
// backend receives the same keyset and returns threads strictly before it, so
// the union list pages correctly without per-source cursors.
type ThreadKeyset struct {
	UpdatedAt time.Time
	ThreadID  string
}

func (k ThreadKeyset) Encode() string {
	return encodeKeyset(k.UpdatedAt, k.ThreadID)
}

func ParseKeyset(cursor string) (ThreadKeyset, error) {
	at, id, err := decodeKeyset(cursor)
	if err != nil {
		return ThreadKeyset{}, err
	}
	return ThreadKeyset{UpdatedAt: at, ThreadID: id}, nil
}

// DirectoryKeyset is a cursor over the directory index grouped by working
// directory: (latest thread updated_at desc, directory path desc).
type DirectoryKeyset struct {
	UpdatedAt time.Time
	Path      string
}

func (k DirectoryKeyset) Encode() string {
	return encodeKeyset(k.UpdatedAt, k.Path)
}

func ParseDirectoryKeyset(cursor string) (DirectoryKeyset, error) {
	at, path, err := decodeKeyset(cursor)
	if err != nil {
		return DirectoryKeyset{}, err
	}
	return DirectoryKeyset{UpdatedAt: at, Path: path}, nil
}

func encodeKeyset(at time.Time, key string) string {
	raw := at.UTC().Format(time.RFC3339Nano) + "|" + key
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeKeyset(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cursor, "="))
	if err != nil {
		return time.Time{}, "", Errorf(CodeCursorInvalid, "unreadable cursor: %s", cursor)
	}
	stamp, key, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, "", Errorf(CodeCursorInvalid, "unreadable cursor: %s", cursor)
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}, "", Errorf(CodeCursorInvalid, "unreadable cursor: %s", cursor)
	}
	return at, key, nil
}

// ThreadSummary is one directory row. ThreadID is "<agent_kind>:<native id>":
// the prefix routes on the server, AgentKind is the same fact for the client so
// no client parses ids.
type ThreadSummary struct {
	ThreadID  string    `json:"thread_id"`
	AgentKind AgentKind `json:"agent_kind"`
	// Nil until the harness summarizes the first turn or the owner renames; the
	// placeholder is the client's i18n, not a server string.
	Title *string `json:"title"`
	Cwd   string  `json:"cwd"`
	// Directory and Worktree are the index's grouping keys: Directory is the
	// top-level working directory (a repository's main root for git sessions),
	// Worktree is the checkout root inside it and Branch is that checkout's
	// branch. Worktree is empty for sessions outside a git worktree.
	Directory        string         `json:"directory"`
	Worktree         string         `json:"worktree"`
	Branch           string         `json:"branch"`
	DirectoryMissing bool           `json:"directory_missing"`
	WorktreeMissing  bool           `json:"worktree_missing"`
	UpdatedAt        time.Time      `json:"updated_at"`
	RunState         ThreadRunState `json:"run_state"`
	Options          ThreadOptions  `json:"options"`
}

func (s ThreadSummary) Keyset() ThreadKeyset {
	return ThreadKeyset{UpdatedAt: s.UpdatedAt, ThreadID: s.ThreadID}
}

// BackgroundTask is one piece of work the harness carries outside a turn: a
// backgrounded shell command, a subagent, a workflow. Claude reports the whole
// live set on every membership change, so this is always current rather than
// assembled from start and end events.
type BackgroundTask struct {
	TaskID string `json:"task_id"`
	// TaskType is the harness's own vocabulary: Claude spells a backgrounded
	// Bash call local_bash, a subagent local_agent, a workflow local_workflow.
	TaskType    string `json:"task_type"`
	Description string `json:"description"`
	// Ambient tasks are housekeeping -- watchers and the like -- and are shown
	// in the task list without counting as work the thread is doing.
	Ambient bool `json:"ambient"`
}

// ThreadDetail is what a client fetches after opening /events: the summary plus
// the live state the transcript does not hold. None of these are events in any
// harness; they are current values, so they are a resource.
type ThreadDetail struct {
	Summary         ThreadSummary        `json:"summary"`
	Pending         []InteractionRequest `json:"pending"`
	ContextUsage    *ContextUsage        `json:"context_usage"`
	CurrentTurn     *RunningTurn         `json:"current_turn"`
	LastTurn        *TurnSummary         `json:"last_turn"`
	BackgroundTasks []BackgroundTask     `json:"background_tasks"`
}

type ThreadList struct {
	Threads    []ThreadSummary `json:"threads"`
	NextCursor *string         `json:"next_cursor"`
}

// DirectorySummary is one top-level folder row in the indexed sidebar: its
// latest thread activity and how many worktree groups and threads live under it.
// Missing marks a path that no longer exists on disk.
type DirectorySummary struct {
	Path          string    `json:"path"`
	UpdatedAt     time.Time `json:"updated_at"`
	ThreadCount   int       `json:"thread_count"`
	WorktreeCount int       `json:"worktree_count"`
	Missing       bool      `json:"missing"`
}

type DirectoryList struct {
	Directories []DirectorySummary `json:"directories"`
	NextCursor  *string            `json:"next_cursor"`
}

// WorktreeSummary is one checkout under a directory. Path is the checkout root
// and equals the directory path for the main checkout; Branch is empty when
// HEAD is detached or the checkout has been removed.
type WorktreeSummary struct {
	Path        string    `json:"path"`
	Branch      string    `json:"branch"`
	Main        bool      `json:"main"`
	UpdatedAt   time.Time `json:"updated_at"`
	ThreadCount int       `json:"thread_count"`
	Missing     bool      `json:"missing"`
}

type WorktreeList struct {
	Worktrees []WorktreeSummary `json:"worktrees"`
}

// SyncResult reports how many indexed threads and directories a sync left in
// the database.
type SyncResult struct {
	Threads     int `json:"threads"`
	Directories int `json:"directories"`
}

type CreateThreadRequest struct {
	AgentKind AgentKind `json:"agent_kind"`
	// Absolute directory the thread runs in; empty is the kind's default_cwd.
	// The service validates it before any backend sees the request.
	Cwd     string        `json:"cwd"`
	Options ThreadOptions `json:"options"`
}

type UpdateThreadRequest struct {
	Title string `json:"title"`
}

// FileSearchResult holds paths relative to the thread's cwd, best match first.
type FileSearchResult struct {
	Paths     []string `json:"paths"`
	Truncated bool     `json:"truncated"`
}
