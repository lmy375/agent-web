package chat

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/fsx"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// nativeCacheTTL is how long a backend's harness-side session list is reused.
// The directory is read twice on every page load (the fetch and the stream
// reconnect) and once per older page, and listing a remote CLI's history can
// cost a process start; a short cache keeps those reads cheap without making
// a terminal session invisible for long.
const nativeCacheTTL = 5 * time.Second

// rememberedPrompts is how many client_message_ids the replay check keeps.
// Recognising a replay from process memory only is deliberate: this is one
// process, and a restart forgetting an id costs one duplicated turn, never a
// lost one.
const rememberedPrompts = 4096

// promptLedger records which client_message_id carried which payload.
type promptLedger struct {
	mu      sync.Mutex
	order   []string
	digests map[string]string
}

func newPromptLedger() *promptLedger { return &promptLedger{digests: map[string]string{}} }

// seen reports whether this is the same prompt again, and fails when the same
// id arrives carrying a different one.
func (l *promptLedger) seen(cmd protocol.ClientCommand) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	digest := cmd.PayloadDigest()
	remembered, ok := l.digests[cmd.ClientMessageID]
	if !ok {
		return false, nil
	}
	if remembered != digest {
		return false, protocol.Errorf(protocol.CodeClientMessageConflict,
			"%s already carried a different prompt", cmd.ClientMessageID)
	}
	return true, nil
}

func (l *promptLedger) record(cmd protocol.ClientCommand) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.digests[cmd.ClientMessageID]; ok {
		return
	}
	if len(l.order) >= rememberedPrompts {
		delete(l.digests, l.order[0])
		l.order = l.order[1:]
	}
	l.order = append(l.order, cmd.ClientMessageID)
	l.digests[cmd.ClientMessageID] = cmd.PayloadDigest()
}

// Service dispatches by agent kind and is the single place every kind-neutral
// policy lives, so a backend only ever sees input that is already legal.
type Service struct {
	backends map[protocol.AgentKind]Backend
	registry *Registry
	hub      *Hub
	prompts  *promptLedger

	nativeMu    sync.Mutex
	nativeCache map[protocol.AgentKind]cachedNative

	syncMu sync.Mutex
}

type cachedNative struct {
	fetched  time.Time
	sessions []NativeSession
}

func NewService(registry *Registry, hub *Hub, backends ...Backend) *Service {
	s := &Service{
		backends:    map[protocol.AgentKind]Backend{},
		registry:    registry,
		hub:         hub,
		prompts:     newPromptLedger(),
		nativeCache: map[protocol.AgentKind]cachedNative{},
	}
	for _, b := range backends {
		s.backends[b.Kind()] = b
	}
	registry.Wire(s.runState, hub.Publish)
	return s
}

func (s *Service) Hub() *Hub { return s.hub }

func (s *Service) Close() {
	for _, b := range s.backends {
		b.Close()
	}
	_ = s.registry.Close()
}

// runState asks the owning backend; a thread whose kind is gone is idle.
func (s *Service) runState(rec ThreadRecord) protocol.ThreadRunState {
	backend, ok := s.backends[rec.AgentKind]
	if !ok {
		return protocol.StateIdle
	}
	return backend.RunState(rec.ThreadID)
}

func (s *Service) backendFor(ctx context.Context, threadID string) (Backend, ThreadRecord, error) {
	rec, err := s.registry.Get(threadID)
	if err == nil {
		backend, ok := s.backends[rec.AgentKind]
		if !ok {
			return nil, ThreadRecord{}, protocol.Errorf(protocol.CodeAgentUnavailable,
				"no backend for agent kind %s", rec.AgentKind)
		}
		return backend, rec, nil
	}
	if protocolErr, ok := err.(*protocol.Error); !ok || protocolErr.Code != protocol.CodeThreadNotFound {
		return nil, ThreadRecord{}, err
	}
	return s.materialize(ctx, threadID)
}

// materialize turns a harness session the directory listed into a registry row
// the first time the owner opens or continues it. Its native id, cwd and title
// come from the same lookup that produced the directory row, so every later
// request resumes the session the harness already has.
func (s *Service) materialize(ctx context.Context, threadID string) (Backend, ThreadRecord, error) {
	kind, _, ok := strings.Cut(threadID, ":")
	backend, ok := s.backends[protocol.AgentKind(kind)]
	if !ok {
		return nil, ThreadRecord{}, protocol.Errorf(protocol.CodeThreadNotFound, "unknown thread %s", threadID)
	}
	sessions, err := s.nativeSessions(ctx, backend)
	if err != nil {
		return nil, ThreadRecord{}, protocol.Errorf(protocol.CodeInternal,
			"cannot read %s history: %v", backend.Kind(), err)
	}
	for _, session := range sessions {
		if session.ThreadID != threadID {
			continue
		}
		if session.NativeID == "" || session.Cwd == "" {
			break
		}
		now := time.Now().UTC()
		createdAt := session.CreatedAt
		if createdAt.IsZero() {
			createdAt = session.UpdatedAt
		}
		if createdAt.IsZero() {
			createdAt = now
		}
		updatedAt := session.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = createdAt
		}
		cwd := filepath.Clean(session.Cwd)
		workspace := inspectWorkspace(ctx, cwd)
		if workspace.Directory == "" {
			workspace.Directory = cwd
		}
		rec := ThreadRecord{
			ThreadID:  threadID,
			AgentKind: backend.Kind(),
			NativeID:  session.NativeID,
			Cwd:       cwd,
			Directory: workspace.Directory,
			Worktree:  workspace.Worktree,
			Branch:    workspace.Branch,
			Title:     session.Title,
			CreatedAt: createdAt,
			UpdatedAt: updatedAt,
		}
		stored, err := s.registry.Ensure(rec)
		if err != nil {
			return nil, ThreadRecord{}, err
		}
		return backend, stored, nil
	}
	return nil, ThreadRecord{}, protocol.Errorf(protocol.CodeThreadNotFound, "unknown thread %s", threadID)
}

// nativeSessions asks one backend for its harness-side conversations, reusing
// the last answer for nativeCacheTTL.
func (s *Service) nativeSessions(ctx context.Context, backend Backend) ([]NativeSession, error) {
	s.nativeMu.Lock()
	entry, cached := s.nativeCache[backend.Kind()]
	s.nativeMu.Unlock()
	if cached && time.Since(entry.fetched) < nativeCacheTTL {
		return entry.sessions, nil
	}
	sessions, err := backend.NativeSessions(ctx)
	if err != nil {
		return nil, err
	}
	s.nativeMu.Lock()
	s.nativeCache[backend.Kind()] = cachedNative{fetched: time.Now(), sessions: sessions}
	s.nativeMu.Unlock()
	return sessions, nil
}

// DescribeAgents probes every kind at once; a probe that fails becomes an
// UnavailableReason inside its own descriptor.
func (s *Service) DescribeAgents(ctx context.Context) []protocol.AgentDescriptor {
	out := make([]protocol.AgentDescriptor, len(s.backends))
	kinds := s.sortedBackends()
	var wg sync.WaitGroup
	for i, b := range kinds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = protocol.AgentDescriptor{
				Kind:           b.Kind(),
				Label:          b.Label(),
				InstallCommand: b.InstallCommand(),
				Capabilities:   b.Capabilities(),
				Runtime:        b.RuntimeInfo(ctx),
			}
		}()
	}
	wg.Wait()
	return out
}

// sortedBackends gives the descriptor list a stable order across restarts.
func (s *Service) sortedBackends() []Backend {
	out := make([]Backend, 0, len(s.backends))
	for _, b := range s.backends {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind() < out[j].Kind() })
	return out
}

func (s *Service) Settings() (protocol.WorkspaceSettings, error) {
	settings, err := s.registry.Settings()
	if err != nil {
		return protocol.WorkspaceSettings{}, protocol.Errorf(protocol.CodeInternal, "cannot read settings: %v", err)
	}
	return settings, nil
}

// SaveSettings validates and stores the workspace settings. The system prompt
// is not pushed anywhere: a thread is given the prompt that stood when it was
// created, so this reaches the harnesses through the threads started next.
func (s *Service) SaveSettings(settings protocol.WorkspaceSettings) (protocol.WorkspaceSettings, error) {
	previous, err := s.registry.Settings()
	if err != nil {
		return protocol.WorkspaceSettings{}, protocol.Errorf(protocol.CodeInternal, "cannot read settings: %v", err)
	}
	settings.Model = settings.Model.Clean()
	if err := settings.Validate(); err != nil {
		return protocol.WorkspaceSettings{}, err
	}
	if previous.Model.Active() && settings.Model != previous.Model {
		oldModel := previous.Model.Model
		replacements := map[string]string{oldModel: "", "agent-web/" + oldModel: ""}
		if settings.Model.Active() {
			newModel := settings.Model.Model
			replacements[oldModel] = newModel
			replacements["agent-web/"+oldModel] = "agent-web/" + newModel
		}
		if err := s.registry.ReplaceModelSelection(replacements); err != nil {
			return protocol.WorkspaceSettings{}, err
		}
	}
	if err := s.registry.SaveSettings(settings); err != nil {
		return protocol.WorkspaceSettings{}, protocol.Errorf(protocol.CodeInternal, "cannot store settings: %v", err)
	}
	return settings, nil
}

// ListThreads is the merged directory: registry rows plus every harness
// session not yet represented by one. Registry rows win on a native id match,
// so a conversation shows once whether it started here or in a terminal.
func (s *Service) ListThreads(ctx context.Context, cursor string, limit int) (protocol.ThreadList, error) {
	var keyset *protocol.ThreadKeyset
	if cursor != "" {
		parsed, err := protocol.ParseKeyset(cursor)
		if err != nil {
			return protocol.ThreadList{}, err
		}
		keyset = &parsed
	}
	records, err := s.registry.All()
	if err != nil {
		return protocol.ThreadList{}, err
	}
	rows := make([]protocol.ThreadSummary, 0, len(records))
	knownThreads := make(map[string]bool, len(records))
	knownNative := map[protocol.AgentKind]map[string]bool{}
	for _, rec := range records {
		rows = append(rows, s.registry.Summary(rec))
		knownThreads[rec.ThreadID] = true
		native := rec.NativeID
		if native == "" {
			native = LocalID(rec.ThreadID)
		}
		if knownNative[rec.AgentKind] == nil {
			knownNative[rec.AgentKind] = map[string]bool{}
		}
		knownNative[rec.AgentKind][native] = true
	}

	backends := s.sortedBackends()
	nativeLists := make([][]NativeSession, len(backends))
	nativeErrs := make([]error, len(backends))
	var wg sync.WaitGroup
	for i, backend := range backends {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nativeLists[i], nativeErrs[i] = s.nativeSessions(ctx, backend)
		}()
	}
	wg.Wait()
	for i, backend := range backends {
		if nativeErrs[i] != nil {
			log.Printf("agent-web: cannot list %s sessions: %v", backend.Kind(), nativeErrs[i])
			continue
		}
		known := knownNative[backend.Kind()]
		for _, session := range nativeLists[i] {
			if session.ThreadID == "" || session.NativeID == "" || session.Cwd == "" {
				continue
			}
			if known[session.NativeID] || knownThreads[session.ThreadID] {
				continue
			}
			knownThreads[session.ThreadID] = true
			rows = append(rows, protocol.ThreadSummary{
				ThreadID:  session.ThreadID,
				AgentKind: backend.Kind(),
				Title:     session.Title,
				Cwd:       session.Cwd,
				UpdatedAt: session.UpdatedAt,
				RunState:  protocol.StateIdle,
			})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].UpdatedAt.Equal(rows[j].UpdatedAt) {
			return rows[i].UpdatedAt.After(rows[j].UpdatedAt)
		}
		return rows[i].ThreadID > rows[j].ThreadID
	})
	if keyset != nil {
		kept := rows[:0]
		for _, row := range rows {
			if row.UpdatedAt.Before(keyset.UpdatedAt) ||
				(row.UpdatedAt.Equal(keyset.UpdatedAt) && row.ThreadID < keyset.ThreadID) {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	list := protocol.ThreadList{Threads: rows}
	if len(rows) > limit {
		list.Threads = rows[:limit]
		next := list.Threads[limit-1].Keyset().Encode()
		list.NextCursor = &next
	}
	return list, nil
}

// SyncIndex rescans every harness's session files and writes the directory
// index into SQLite. One unreadable backend is skipped rather than aborting the
// rest; rows of a backend that is unavailable or failed to list are kept, so a
// transient failure never erases the sidebar.
func (s *Service) SyncIndex(ctx context.Context) (protocol.SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	existing, err := s.registry.All()
	if err != nil {
		return protocol.SyncResult{}, err
	}
	final := make(map[string]ThreadRecord, len(existing))
	byNative := map[protocol.AgentKind]map[string]string{}
	for _, rec := range existing {
		if rec.Cwd != "" {
			rec.Cwd = filepath.Clean(rec.Cwd)
		}
		final[rec.ThreadID] = rec
		if rec.NativeID != "" {
			if byNative[rec.AgentKind] == nil {
				byNative[rec.AgentKind] = map[string]string{}
			}
			byNative[rec.AgentKind][rec.NativeID] = rec.ThreadID
		}
	}

	type scan struct {
		backend       Backend
		sessions      []NativeSession
		err           error
		authoritative bool
	}
	backends := s.sortedBackends()
	scans := make([]scan, len(backends))
	var wg sync.WaitGroup
	for i, backend := range backends {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sessions, scanErr := backend.NativeSessions(ctx)
			item := scan{backend: backend, sessions: sessions, err: scanErr}
			if scanErr == nil {
				item.authoritative = backend.RuntimeInfo(ctx).UnavailableReason == nil
			}
			scans[i] = item
		}()
	}
	wg.Wait()

	s.nativeMu.Lock()
	for _, item := range scans {
		if item.err == nil {
			s.nativeCache[item.backend.Kind()] = cachedNative{fetched: time.Now(), sessions: item.sessions}
		}
	}
	s.nativeMu.Unlock()

	matched := map[string]bool{}
	now := time.Now().UTC()
	for _, item := range scans {
		if item.err != nil {
			log.Printf("agent-web: cannot sync %s sessions: %v", item.backend.Kind(), item.err)
			continue
		}
		kind := item.backend.Kind()
		for _, session := range item.sessions {
			if session.ThreadID == "" || session.NativeID == "" || session.Cwd == "" {
				continue
			}
			if rec, ok := final[session.ThreadID]; ok {
				matched[rec.ThreadID] = true
				mergeIndexedSession(&rec, session)
				final[rec.ThreadID] = rec
				if byNative[kind] == nil {
					byNative[kind] = map[string]string{}
				}
				byNative[kind][session.NativeID] = rec.ThreadID
				continue
			}
			if threadID, ok := byNative[kind][session.NativeID]; ok {
				if rec, ok := final[threadID]; ok {
					matched[rec.ThreadID] = true
					mergeIndexedSession(&rec, session)
					final[rec.ThreadID] = rec
					continue
				}
			}
			createdAt := session.CreatedAt
			if createdAt.IsZero() {
				createdAt = session.UpdatedAt
			}
			if createdAt.IsZero() {
				createdAt = now
			}
			updatedAt := session.UpdatedAt
			if updatedAt.IsZero() {
				updatedAt = createdAt
			}
			rec := ThreadRecord{
				ThreadID:  session.ThreadID,
				AgentKind: kind,
				NativeID:  session.NativeID,
				Cwd:       filepath.Clean(session.Cwd),
				Title:     session.Title,
				CreatedAt: createdAt,
				UpdatedAt: updatedAt,
			}
			final[rec.ThreadID] = rec
			matched[rec.ThreadID] = true
			if byNative[kind] == nil {
				byNative[kind] = map[string]string{}
			}
			byNative[kind][session.NativeID] = rec.ThreadID
		}
	}

	var removeIDs []string
	for _, item := range scans {
		if item.err != nil || !item.authoritative {
			continue
		}
		kind := item.backend.Kind()
		for _, rec := range existing {
			if rec.AgentKind != kind || rec.NativeID == "" || matched[rec.ThreadID] {
				continue
			}
			removeIDs = append(removeIDs, rec.ThreadID)
			delete(final, rec.ThreadID)
		}
	}

	cwdSet := map[string]bool{}
	for _, rec := range final {
		if rec.Cwd != "" {
			cwdSet[rec.Cwd] = true
		}
	}
	cwds := make([]string, 0, len(cwdSet))
	for cwd := range cwdSet {
		cwds = append(cwds, cwd)
	}
	sort.Strings(cwds)
	workspaces := resolveWorkspaces(ctx, cwds)

	records := make([]ThreadRecord, 0, len(final))
	directories := map[string]bool{}
	for _, rec := range final {
		info := workspaces[rec.Cwd]
		rec.Directory = info.Directory
		rec.Worktree = info.Worktree
		rec.Branch = info.Branch
		if rec.Directory == "" {
			rec.Directory = rec.Cwd
		}
		records = append(records, rec)
		directories[rec.Directory] = true
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ThreadID < records[j].ThreadID })
	if err := s.registry.ApplySync(records, removeIDs); err != nil {
		return protocol.SyncResult{}, err
	}
	return protocol.SyncResult{Threads: len(records), Directories: len(directories)}, nil
}

func mergeIndexedSession(rec *ThreadRecord, session NativeSession) {
	if rec.NativeID == "" {
		rec.NativeID = session.NativeID
	}
	if session.Cwd != "" {
		rec.Cwd = filepath.Clean(session.Cwd)
	}
	if rec.Title == nil && session.Title != nil {
		title := *session.Title
		rec.Title = &title
	}
	if rec.CreatedAt.IsZero() && !session.CreatedAt.IsZero() {
		rec.CreatedAt = session.CreatedAt
	}
	if session.UpdatedAt.After(rec.UpdatedAt) {
		rec.UpdatedAt = session.UpdatedAt
	}
}

// ListDirectories reads the first sidebar layer from the database index.
func (s *Service) ListDirectories(cursor string, limit int) (protocol.DirectoryList, error) {
	settings, err := s.Settings()
	if err != nil {
		return protocol.DirectoryList{}, err
	}
	return s.registry.DirectoryPage(cursor, limit, settings.ShowDeletedDirectories)
}

// ListWorktrees reads the worktree layer under one indexed directory.
func (s *Service) ListWorktrees(directory string) (protocol.WorktreeList, error) {
	settings, err := s.Settings()
	if err != nil {
		return protocol.WorktreeList{}, err
	}
	return s.registry.Worktrees(directory, settings.ShowDeletedDirectories)
}

// ListIndexedThreads reads the conversation layer under one directory and
// worktree, using only the database index; transcripts stay with the harness.
func (s *Service) ListIndexedThreads(directory, worktree string) (protocol.ThreadList, error) {
	settings, err := s.Settings()
	if err != nil {
		return protocol.ThreadList{}, err
	}
	if !settings.ShowDeletedDirectories &&
		(directoryMissing(directory) || (worktree != "" && directoryMissing(worktree))) {
		return protocol.ThreadList{Threads: []protocol.ThreadSummary{}}, nil
	}
	threads, err := s.registry.IndexThreads(directory, worktree)
	if err != nil {
		return protocol.ThreadList{}, err
	}
	return protocol.ThreadList{Threads: threads}, nil
}

// ListWaitingThreads reads indexed threads whose live run state is waiting for
// the owner, so the sidebar can surface them without loading every leaf.
func (s *Service) ListWaitingThreads() (protocol.ThreadList, error) {
	settings, err := s.Settings()
	if err != nil {
		return protocol.ThreadList{}, err
	}
	records, err := s.registry.All()
	if err != nil {
		return protocol.ThreadList{}, err
	}
	missing := map[string]bool{}
	isMissing := func(path string) bool {
		if path == "" {
			return false
		}
		value, ok := missing[path]
		if !ok {
			value = directoryMissing(path)
			missing[path] = value
		}
		return value
	}
	threads := []protocol.ThreadSummary{}
	for _, rec := range records {
		summary := s.registry.Summary(rec)
		if summary.RunState != protocol.StateWaitingInput {
			continue
		}
		summary.DirectoryMissing = isMissing(summary.Directory)
		summary.WorktreeMissing = summary.Worktree != "" && isMissing(summary.Worktree)
		if !settings.ShowDeletedDirectories && (summary.DirectoryMissing || summary.WorktreeMissing) {
			continue
		}
		threads = append(threads, summary)
	}
	return protocol.ThreadList{Threads: threads}, nil
}

func (s *Service) CreateThread(ctx context.Context, req protocol.CreateThreadRequest) (protocol.ThreadSummary, error) {
	backend, ok := s.backends[req.AgentKind]
	if !ok {
		return protocol.ThreadSummary{}, protocol.Errorf(protocol.CodeAgentUnavailable,
			"no backend for agent kind %s", req.AgentKind)
	}
	runtime := backend.RuntimeInfo(ctx)
	if runtime.UnavailableReason != nil {
		return protocol.ThreadSummary{}, protocol.Errorf(protocol.CodeAgentUnavailable, "%s", *runtime.UnavailableReason)
	}
	if err := runtime.CheckOptions(req.Options); err != nil {
		return protocol.ThreadSummary{}, err
	}
	settings, err := s.Settings()
	if err != nil {
		return protocol.ThreadSummary{}, err
	}
	cwd := runtime.DefaultCwd
	if req.Cwd != "" {
		validated, err := ValidateCwd(req.Cwd)
		if err != nil {
			return protocol.ThreadSummary{}, err
		}
		cwd = validated
	}
	now := time.Now().UTC()
	workspace := inspectWorkspace(ctx, cwd)
	if workspace.Directory == "" {
		workspace.Directory = cwd
	}
	rec := ThreadRecord{
		ThreadID:  string(req.AgentKind) + ":" + protocol.NewID(),
		AgentKind: req.AgentKind,
		Cwd:       cwd,
		Directory: workspace.Directory,
		Worktree:  workspace.Worktree,
		Branch:    workspace.Branch,
		Options:   runtime.Defaults.Merge(req.Options),
		// The workspace prompt is read once, here, and kept on the row: it is
		// what makes an edit reach the threads started after it and leave the
		// conversations already under way alone.
		SystemPrompt: backend.Capabilities().EffectiveSystemPrompt(settings.SystemPrompt),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.registry.Put(rec); err != nil {
		return protocol.ThreadSummary{}, err
	}
	return s.registry.Summary(rec), nil
}

func (s *Service) GetThread(ctx context.Context, threadID string) (protocol.ThreadDetail, error) {
	backend, rec, err := s.backendFor(ctx, threadID)
	if err != nil {
		return protocol.ThreadDetail{}, err
	}
	live := backend.LiveState(threadID)
	if live.Pending == nil {
		live.Pending = []protocol.InteractionRequest{}
	}
	if live.BackgroundTasks == nil {
		live.BackgroundTasks = []protocol.BackgroundTask{}
	}
	return protocol.ThreadDetail{
		Summary:         s.registry.Summary(rec),
		Pending:         live.Pending,
		ContextUsage:    live.ContextUsage,
		CurrentTurn:     live.CurrentTurn,
		LastTurn:        live.LastTurn,
		BackgroundTasks: live.BackgroundTasks,
	}, nil
}

func (s *Service) UpdateThread(ctx context.Context, threadID string, req protocol.UpdateThreadRequest) (protocol.ThreadSummary, error) {
	if req.Title == "" || len(req.Title) > 200 {
		return protocol.ThreadSummary{}, protocol.Errorf(protocol.CodeBadRequest, "title must be 1-200 characters")
	}
	if _, _, err := s.backendFor(ctx, threadID); err != nil {
		return protocol.ThreadSummary{}, err
	}
	title := req.Title
	rec, err := s.registry.Update(threadID, func(rec *ThreadRecord) { rec.Title = &title })
	if err != nil {
		return protocol.ThreadSummary{}, err
	}
	return s.registry.Summary(rec), nil
}

func (s *Service) DeleteThread(ctx context.Context, threadID string) error {
	backend, rec, err := s.backendFor(ctx, threadID)
	if err != nil {
		return err
	}
	if err := backend.Discard(ctx, rec); err != nil {
		return err
	}
	return s.registry.Remove(threadID)
}

func (s *Service) Transcript(ctx context.Context, threadID, before string, limit int) (protocol.TranscriptPage, error) {
	backend, rec, err := s.backendFor(ctx, threadID)
	if err != nil {
		return protocol.TranscriptPage{}, err
	}
	page, err := backend.Transcript(ctx, rec, before, limit)
	if err != nil {
		return protocol.TranscriptPage{}, err
	}
	if page.Entries == nil {
		page.Entries = []protocol.TranscriptEntry{}
	}
	return page, nil
}

// TranscriptAll reads every page of a thread's settled transcript and returns
// it in chronological order.
func (s *Service) TranscriptAll(ctx context.Context, threadID string) ([]protocol.TranscriptEntry, error) {
	var pages []protocol.TranscriptPage
	before := ""
	for {
		page, err := s.Transcript(ctx, threadID, before, 200)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
		if page.NextCursor == nil || *page.NextCursor == "" || *page.NextCursor == before {
			break
		}
		before = *page.NextCursor
	}
	var entries []protocol.TranscriptEntry
	for i := len(pages) - 1; i >= 0; i-- {
		entries = append(entries, pages[i].Entries...)
	}
	return entries, nil
}

// Handle is the one place a command is matched: kind-neutral policy here, the
// harness call in the backend.
func (s *Service) Handle(ctx context.Context, threadID string, cmd protocol.ClientCommand) error {
	if err := cmd.Validate(); err != nil {
		return err
	}
	backend, rec, err := s.backendFor(ctx, threadID)
	if err != nil {
		return err
	}
	switch cmd.Type {
	case protocol.CmdPrompt:
		if err := backend.Capabilities().CheckImages(cmd.Images); err != nil {
			return err
		}
		replay, err := s.prompts.seen(cmd)
		if err != nil || replay {
			return err
		}
		if err := backend.Prompt(ctx, rec, cmd); err != nil {
			return err
		}
		s.prompts.record(cmd)
		// The first prompt names the thread. Only one harness summarizes a
		// conversation, and a title that appears at once and then holds still
		// is worth more in a directory than a better one that arrives later.
		s.registry.Update(threadID, func(r *ThreadRecord) {
			if r.Title == nil {
				if title := TitleFrom(cmd.Text); title != "" {
					r.Title = &title
				}
			}
		})
		return nil

	case protocol.CmdInterrupt:
		return backend.Interrupt(ctx, threadID)

	case protocol.CmdSteer:
		if !backend.Capabilities().SupportsSteer {
			return protocol.Errorf(protocol.CodeCapabilityUnsupported, "%s cannot steer a turn", backend.Kind())
		}
		// Steering is an edit to a turn in flight. The client only offers it
		// while one is running, so reaching here idle is the race where the
		// turn ended first -- and saying so beats a harness-level failure.
		if state := backend.RunState(threadID); state != protocol.StateRunning {
			return protocol.Errorf(protocol.CodeNoRunningTurn, "there is no running turn to steer")
		}
		return backend.Steer(ctx, threadID, cmd.Text)

	case protocol.CmdSetOptions:
		// The knobs a kind offers come from its probe, so the check reads the
		// probe rather than a constant; it is cached and never fails hard.
		if err := backend.RuntimeInfo(ctx).CheckOptions(cmd.Options); err != nil {
			return err
		}
		updated, err := s.registry.Update(threadID, func(r *ThreadRecord) { r.Options = r.Options.Merge(cmd.Options) })
		if err != nil {
			return err
		}
		return backend.SetOptions(ctx, updated)

	case protocol.CmdInteractionResponse:
		pending := backend.LiveState(threadID).Pending
		var request *protocol.InteractionRequest
		for i := range pending {
			if pending[i].RequestID == cmd.RequestID {
				request = &pending[i]
			}
		}
		if request == nil {
			return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", cmd.RequestID)
		}
		if !request.Accepts(cmd.Decision) {
			return protocol.Errorf(protocol.CodeDecisionMismatch,
				"%s does not take a %s", request.Payload.Kind(), cmd.Decision.Type)
		}
		return backend.Respond(ctx, threadID, cmd.RequestID, cmd.Decision)

	case protocol.CmdStopTask:
		return backend.StopTask(ctx, threadID, cmd.TaskID)
	}
	return protocol.Errorf(protocol.CodeBadRequest, "unknown command type %q", cmd.Type)
}

func (s *Service) SearchFiles(ctx context.Context, threadID, query string, limit int) (protocol.FileSearchResult, error) {
	_, rec, err := s.backendFor(ctx, threadID)
	if err != nil {
		return protocol.FileSearchResult{}, err
	}
	paths, truncated, err := fsx.Search(rec.Cwd, query, limit)
	if err != nil {
		return protocol.FileSearchResult{}, protocol.Errorf(protocol.CodeInternal, "search failed: %v", err)
	}
	return protocol.FileSearchResult{Paths: paths, Truncated: truncated}, nil
}

// ValidateCwd holds an owner-picked directory to one rule: absolute after
// canonicalization, existing, and a directory.
func ValidateCwd(path string) (string, error) {
	resolved, err := fsx.Canonicalize(path)
	if err != nil {
		return "", protocol.Errorf(protocol.CodeCwdInvalid, "no such directory: %s", path)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", protocol.Errorf(protocol.CodeCwdInvalid, "not a directory: %s", path)
	}
	return resolved, nil
}

// TitleFrom is the first line of a prompt, short enough for a sidebar row and
// for the title a harness session inherited from its first user message.
func TitleFrom(text string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(text), "\n", 2)[0])
	if runes := []rune(line); len(runes) > 60 {
		return strings.TrimSpace(string(runes[:59])) + "\u2026"
	}
	return line
}
