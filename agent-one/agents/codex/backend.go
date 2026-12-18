package codex

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

var capabilities = protocol.AgentCapabilities{
	MaxImagesPerPrompt: 10,
	MaxImageBytes:      5 << 20,
	SupportsSteer:      true, // turn/steer
	ReportsCost:        false,
	SupportsInterrupt:  true,
	// thread/start takes baseInstructions, which stands in for the agent's own
	// prompt, and developerInstructions, which becomes one more section of it.
	SystemPromptSupport: protocol.SystemPromptReplace,
}

// approvalAndSandbox are the app-server's own parameters, with the values its
// AskForApproval and SandboxMode schemas accept. Codex asks about approval and
// about the sandbox separately, so they stay two controls: every pairing the
// server accepts is reachable, and neither one has to stand for the other.
// The effort list is not here -- the models advertise their own.
var approvalAndSandbox = []protocol.OptionGroup{
	{ID: "approvalPolicy", Label: "approvalPolicy", Options: protocol.Choices(
		"untrusted", "on-request", "never")},
	{ID: "sandbox", Label: "sandbox", Options: protocol.Choices(
		"read-only", "workspace-write", "danger-full-access")},
}

type Options struct {
	Bin         string
	DefaultCwd  string
	IdleTimeout time.Duration
}

// thread is one conversation inside the shared app-server. The shared fields
// live in harness.Thread; Mu guards them and everything below.
type thread struct {
	harness.Thread
	// turnID is the server's id for the running turn, which turn/steer and
	// turn/interrupt name it by.
	turnID  string
	pending map[string]*approval
	// lastUsage is the most recent per-turn accounting; Codex reports it as a
	// notification rather than with turn/completed, so it is kept here.
	lastUsage *protocol.Usage
	// tools maps a Codex item id to the tool_use id the client already saw.
	tools map[string]bool
	// errorNotified records that this turn already streamed an error so
	// turn/completed does not show the same failure twice.
	errorNotified bool
}

func newThread() *thread {
	return &thread{Thread: harness.NewThread(), pending: map[string]*approval{}, tools: map[string]bool{}}
}

// approval is one unanswered server request, with the JSON-RPC id to answer on.
type approval struct {
	rpcID   json.RawMessage
	method  string
	request protocol.InteractionRequest
}

// Backend drives one `codex app-server` for every thread. The server is started
// on the first probe and kept: it is one process for the whole surface, not one
// per conversation, so there is nothing per-thread to reap.
type Backend struct {
	chat.NoBackgroundTasks
	chat.NoOptions
	opts Options
	deps chat.Deps

	mu       sync.Mutex
	server   harness.Lazy[client]
	threads  map[string]*thread
	byNative map[string]string // codex threadId -> our thread id

	// serverMu serializes replacing the shared server when the model
	// configuration changed; serverKey is what the current one was started with.
	serverMu  sync.Mutex
	serverKey protocol.ModelConfig

	runtime harness.RuntimeCache
}

func New(opts Options, deps chat.Deps) *Backend {
	if opts.Bin == "" {
		opts.Bin = "codex"
	}
	return &Backend{
		NoBackgroundTasks: chat.NoBackgroundTasks{AgentKind: protocol.KindCodex},
		opts:              opts, deps: deps,
		threads: map[string]*thread{}, byNative: map[string]string{},
	}
}

func (b *Backend) Kind() protocol.AgentKind                 { return protocol.KindCodex }
func (b *Backend) Label() string                            { return "Codex" }
func (b *Backend) InstallCommand() string                   { return "npm i -g @openai/codex" }
func (b *Backend) Capabilities() protocol.AgentCapabilities { return capabilities }

// --- the shared server ---

// ensureServer starts and initializes the app-server if it is not running.
// Lazy.Get means a burst of prompts produces one process, not several. The
// model configuration is part of the process environment, so a changed one
// replaces the server before the next request.
func (b *Backend) ensureServer(ctx context.Context) (*client, error) {
	b.serverMu.Lock()
	defer b.serverMu.Unlock()
	cfg := b.deps.ModelConfig()
	if current := b.server.Current(); current != nil {
		if b.serverKey == cfg {
			return current, nil
		}
		if old := b.server.Take(); old != nil {
			old.stop()
		}
	}
	cwd := harness.DefaultCwd(b.opts.DefaultCwd)
	server, err := b.server.Get(ctx, func(ctx context.Context) (*client, error) {
		server, err := dial(b.opts.Bin, cwd, cfg, rpcHandlers{
			onNotification: b.onNotification,
			onRequest:      b.onRequest,
			onExit:         b.onServerExit,
		})
		if err != nil {
			return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
		}

		var info struct {
			CodexHome string `json:"codexHome"`
		}
		params := map[string]any{"clientInfo": map[string]any{"name": "agent-web", "version": "0.1.0"}}
		if err := server.call(ctx, "initialize", params, &info); err != nil {
			server.stop()
			return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "codex did not initialize: %v", err)
		}
		// The server does nothing until the handshake is acknowledged.
		if err := server.notify("initialized", map[string]any{}); err != nil {
			server.stop()
			return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
		}
		return server, nil
	})
	if err != nil {
		return nil, err
	}
	b.serverKey = cfg
	return server, nil
}

// onServerExit forgets every live thread: the app-server dying takes all of
// them with it, and each is resumed by its next prompt.
func (b *Backend) onServerExit(err error) {
	b.server.Clear()
	b.mu.Lock()
	threads := b.threads
	b.threads = map[string]*thread{}
	b.byNative = map[string]string{}
	b.mu.Unlock()

	message := "the codex app-server exited"
	if err != nil {
		message = err.Error()
	}
	for id, t := range threads {
		t.Mu.Lock()
		running := t.Turn != ""
		t.Mu.Unlock()
		if running {
			b.deps.Publish(protocol.StreamError(id, protocol.ErrHarnessExited, message, true))
		}
		b.deps.StateChanged(id)
	}
}

// --- runtime probe ---

func (b *Backend) RuntimeInfo(ctx context.Context) protocol.AgentRuntimeInfo {
	cfg := b.deps.ModelConfig()
	return b.runtime.Get(cfg.Fingerprint(), ctx, func(ctx context.Context) protocol.AgentRuntimeInfo {
		return b.probe(ctx, cfg)
	})
}

func (b *Backend) probe(ctx context.Context, cfg protocol.ModelConfig) protocol.AgentRuntimeInfo {
	info := protocol.AgentRuntimeInfo{
		DefaultCwd: b.opts.DefaultCwd,
		Defaults: protocol.ThreadOptions{Settings: map[string]string{
			"approvalPolicy": defaultApprovalPolicy,
			"sandbox":        defaultSandbox,
			"effort":         "medium",
		}},
		Models: []protocol.ModelOption{},
		Groups: approvalAndSandbox,
		// The app-server exposes no slash command list; the composer simply
		// offers none for this kind.
		Commands: []protocol.SlashCommandInfo{},
	}
	if !harness.OnPath(b.opts.Bin) {
		info.UnavailableReason = protocol.Ptr("the `codex` CLI is not on PATH; install Codex or set AGENT_WEB_CODEX_PATH")
		return info
	}
	server, err := b.ensureServer(ctx)
	if err != nil {
		info.UnavailableReason = protocol.Ptr(err.Error())
		return info
	}
	var models struct {
		Data []modelEntry `json:"data"`
	}
	listErr := server.call(ctx, "model/list", map[string]any{}, &models)
	if listErr != nil && !cfg.Active() {
		info.UnavailableReason = protocol.Ptr("codex could not list models: " + listErr.Error())
		return info
	}
	info.Models = modelOptions(models.Data)
	if efforts := effortChoices(models.Data); len(efforts) > 0 {
		info.Groups = append(info.Groups, protocol.OptionGroup{ID: "effort", Label: "effort", Options: efforts, Placement: protocol.PlacementReasoning})
	}
	if cfg.Active() {
		info.Models = []protocol.ModelOption{{ID: cfg.Model, Label: cfg.Model}}
		info.Defaults.Model = protocol.Ptr(cfg.Model)
	} else if len(models.Data) > 0 {
		info.Defaults.Model = &info.Models[0].ID
		if effort := models.Data[0].DefaultReasoningEffort; effort != "" {
			info.Defaults.Settings["effort"] = effort
		}
	}
	return info
}

// --- thread state ---

func (b *Backend) thread(threadID string) (*thread, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.threads[threadID]
	return t, ok
}

func (b *Backend) RunState(threadID string) protocol.ThreadRunState {
	if t, ok := b.thread(threadID); ok {
		return t.RunState()
	}
	return protocol.StateIdle
}

func (b *Backend) LiveState(threadID string) chat.LiveState {
	t, ok := b.thread(threadID)
	if !ok {
		return chat.LiveState{}
	}
	t.Mu.Lock()
	defer t.Mu.Unlock()
	pending := make([]protocol.InteractionRequest, 0, len(t.pending))
	for _, a := range t.pending {
		pending = append(pending, a.request)
	}
	return t.Live(pending, t.lastUsage)
}

func (b *Backend) setState(threadID string, state protocol.ThreadRunState) {
	if t, ok := b.thread(threadID); ok && t.SetState(state) {
		b.deps.StateChanged(threadID)
	}
}

// --- commands ---

// Prompt starts the turn, opening or resuming the Codex thread first. A thread
// only gets a native id here, on its first prompt: thread/start is the moment
// Codex has a conversation at all.
func (b *Backend) Prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	if t, ok := b.thread(rec.ThreadID); ok {
		t.Mu.Lock()
		busy := t.Turn != ""
		t.Mu.Unlock()
		if busy {
			return protocol.Errorf(protocol.CodeThreadBusy, "a turn is already running")
		}
	}
	cfg := b.deps.ModelConfig()
	server, err := b.ensureServer(ctx)
	if err != nil {
		return err
	}
	nativeID, err := b.openThread(ctx, server, rec, cfg)
	if err != nil {
		return err
	}
	if cfg.Active() && (rec.Options.Model == nil || *rec.Options.Model != cfg.Model) {
		b.deps.Registry.Update(rec.ThreadID, func(r *chat.ThreadRecord) { r.Options.Model = protocol.Ptr(cfg.Model) })
	}

	t, _ := b.thread(rec.ThreadID)
	t.Mu.Lock()
	t.Turn, t.Interrupted = cmd.ClientMessageID, false
	t.TurnStarted = time.Now().UTC()
	t.Mu.Unlock()

	params := map[string]any{
		"threadId":            nativeID,
		"clientUserMessageId": cmd.ClientMessageID,
		"input":               turnInput(cmd),
	}
	params["approvalPolicy"] = approvalPolicy(rec.Options)
	params["sandboxPolicy"] = sandboxPolicy(rec.Options)
	if model := effectiveModel(cfg, rec); model != nil {
		params["model"] = *model
	}
	if effort := rec.Options.Setting("effort"); effort != "" {
		params["effort"] = effort
	}

	if err := server.call(ctx, "turn/start", params, nil); err != nil {
		t.Mu.Lock()
		t.Turn, t.TurnStarted = "", time.Time{}
		t.Mu.Unlock()
		return protocol.Errorf(protocol.CodeAgentUnavailable, "turn/start failed: %v", err)
	}
	b.setState(rec.ThreadID, protocol.StateRunning)
	return nil
}

// effectiveModel is the model a request names: the configured one while a
// model override is active, which wins over whatever a thread stored earlier.
func effectiveModel(cfg protocol.ModelConfig, rec chat.ThreadRecord) *string {
	if cfg.Active() {
		return &cfg.Model
	}
	return rec.Options.Model
}

// openThread makes sure the app-server has this conversation loaded, starting
// it the first time and resuming it after a server restart.
func (b *Backend) openThread(ctx context.Context, server *client, rec chat.ThreadRecord, cfg protocol.ModelConfig) (string, error) {
	b.mu.Lock()
	_, live := b.threads[rec.ThreadID]
	b.mu.Unlock()
	if live && rec.NativeID != "" {
		return rec.NativeID, nil
	}

	params := map[string]any{
		"cwd":            rec.Cwd,
		"approvalPolicy": approvalPolicy(rec.Options),
		"sandbox":        sandboxMode(rec.Options),
	}
	if model := effectiveModel(cfg, rec); model != nil {
		params["model"] = *model
	}
	// Both fields belong to thread/start and thread/resume alike, so a thread
	// the server reloaded carries the same instructions it opened with.
	switch rec.SystemPrompt.Mode {
	case protocol.SystemPromptReplace:
		params["baseInstructions"] = rec.SystemPrompt.Text
	case protocol.SystemPromptAppend:
		params["developerInstructions"] = rec.SystemPrompt.Text
	}

	method := "thread/start"
	if rec.NativeID != "" {
		method, params["threadId"] = "thread/resume", rec.NativeID
	}
	var response struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := server.call(ctx, method, params, &response); err != nil {
		return "", protocol.Errorf(protocol.CodeAgentUnavailable, "%s failed: %v", method, err)
	}
	nativeID := response.Thread.ID
	if nativeID == "" {
		nativeID = rec.NativeID
	}

	b.mu.Lock()
	b.threads[rec.ThreadID] = newThread()
	b.byNative[nativeID] = rec.ThreadID
	b.mu.Unlock()
	if nativeID != rec.NativeID {
		b.deps.Registry.Update(rec.ThreadID, func(r *chat.ThreadRecord) { r.NativeID = nativeID })
	}
	return nativeID, nil
}

// turnInput is the content array turn/start takes.
func turnInput(cmd protocol.ClientCommand) []any {
	input := make([]any, 0, len(cmd.Images)+1)
	for _, image := range cmd.Images {
		input = append(input, map[string]any{
			"type": "image",
			"url":  "data:" + image.MediaType + ";base64," + image.DataBase64,
		})
	}
	if cmd.Text != "" {
		input = append(input, map[string]any{"type": "text", "text": cmd.Text})
	}
	return input
}

func (b *Backend) Interrupt(ctx context.Context, threadID string) error {
	server, native, err := b.live(threadID)
	if err != nil || server == nil {
		return err
	}
	t, _ := b.thread(threadID)
	t.Mu.Lock()
	running, turnID := t.Turn != "", t.turnID
	if running {
		t.Interrupted = true
	}
	t.Mu.Unlock()
	if !running {
		return nil
	}
	params := map[string]any{"threadId": native}
	if turnID != "" {
		params["turnId"] = turnID
	}
	if err := server.call(ctx, "turn/interrupt", params, nil); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "interrupt failed: %v", err)
	}
	return nil
}

func (b *Backend) Steer(ctx context.Context, threadID, text string) error {
	server, native, err := b.live(threadID)
	if err != nil {
		return err
	}
	t, open := b.thread(threadID)
	if server == nil || !open {
		return protocol.Errorf(protocol.CodeNoRunningTurn, "there is no running turn to steer")
	}
	t.Mu.Lock()
	turnID := t.turnID
	t.Mu.Unlock()
	// The server requires the turn being steered as a precondition, so a steer
	// aimed at a turn that has already ended is refused rather than applied to
	// whatever is running now.
	if turnID == "" {
		return protocol.Errorf(protocol.CodeNoRunningTurn, "there is no running turn to steer")
	}
	params := map[string]any{
		"threadId":       native,
		"expectedTurnId": turnID,
		"input":          []any{map[string]any{"type": "text", "text": text}},
	}
	if err := server.call(ctx, "turn/steer", params, nil); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "steer failed: %v", err)
	}
	return nil
}

func (b *Backend) Respond(_ context.Context, threadID, requestID string, decision protocol.InteractionDecision) error {
	t, ok := b.thread(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	t.Mu.Lock()
	a, found := t.pending[requestID]
	delete(t.pending, requestID)
	running := t.Turn != ""
	t.Mu.Unlock()
	if !found {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}

	server := b.server.Current()
	if server == nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "the codex app-server is gone")
	}
	if err := server.respond(a.rpcID, approvalResult(a.method, decision)); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	b.deps.Publish(protocol.InteractionResolved(threadID, requestID, &decision))
	if running {
		b.setState(threadID, protocol.StateRunning)
	}
	return nil
}

func (b *Backend) Transcript(ctx context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	empty := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}
	if rec.NativeID == "" {
		return empty, nil
	}
	server, err := b.ensureServer(ctx)
	if err != nil {
		return empty, err
	}
	params := map[string]any{"threadId": rec.NativeID, "limit": limit, "sortDirection": "desc"}
	if before != "" {
		params["cursor"] = before
	}
	var response struct {
		Data []struct {
			Item json.RawMessage `json:"item"`
		} `json:"data"`
		NextCursor *string `json:"nextCursor"`
	}
	if err := server.call(ctx, "thread/items/list", params, &response); err != nil {
		// A thread the server has never loaded has no items to list; that is
		// an empty page, not a failure the owner should see.
		return empty, nil
	}
	page := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}, NextCursor: response.NextCursor}
	// The listing comes back newest first; the protocol's page is chronological.
	for i := len(response.Data) - 1; i >= 0; i-- {
		page.Entries = append(page.Entries, b.transcriptEntries(rec.ThreadID, response.Data[i].Item)...)
	}
	return page, nil
}

func (b *Backend) transcriptEntries(threadID string, raw json.RawMessage) []protocol.TranscriptEntry {
	parsed, ok := decodeItem(raw)
	if !ok {
		return nil
	}
	switch {
	case parsed.Type == "userMessage":
		return []protocol.TranscriptEntry{protocol.UserMessage(threadID, parsed.ID, parsed.userContent(), nil, nil)}
	case parsed.Type == "agentMessage":
		blocks := []protocol.ContentBlock{protocol.Text(parsed.textContent())}
		return []protocol.TranscriptEntry{protocol.AssistantMessage(threadID, parsed.ID, blocks, nil)}
	case parsed.Type == "reasoning":
		text := parsed.reasoningText()
		if text == "" {
			return nil
		}
		blocks := []protocol.ContentBlock{protocol.Thinking(text)}
		return []protocol.TranscriptEntry{protocol.AssistantMessage(threadID, parsed.ID, blocks, nil)}
	case parsed.Type == "contextCompaction":
		return []protocol.TranscriptEntry{protocol.ContextBoundary(threadID, protocol.CompactAuto, nil)}
	case parsed.isTool():
		// A finished tool call is two settled entries: the call, as an
		// assistant message, and its output.
		call := protocol.ToolUseBlock{
			Type: "tool_use", ID: parsed.ID, Name: parsed.toolName(),
			ToolKind: parsed.toolKind(), Input: parsed.toolInput(),
		}
		output, failed := parsed.toolOutput()
		return []protocol.TranscriptEntry{
			protocol.AssistantMessage(threadID, parsed.ID+"-call", []protocol.ContentBlock{call}, nil),
			protocol.ToolCallResult(threadID, parsed.ID, []protocol.ContentBlock{protocol.Text(output)}, failed),
		}
	}
	return nil
}

func (b *Backend) Discard(ctx context.Context, rec chat.ThreadRecord) error {
	b.mu.Lock()
	delete(b.threads, rec.ThreadID)
	delete(b.byNative, rec.NativeID)
	b.mu.Unlock()
	server := b.server.Current()
	if server != nil && rec.NativeID != "" {
		_ = server.call(ctx, "thread/delete", map[string]any{"threadId": rec.NativeID}, nil)
	}
	return nil
}

func (b *Backend) Close() {
	if server := b.server.Take(); server != nil {
		server.stop()
	}
}

// live returns the shared server and a thread's native id, or a nil server when
// the thread has no conversation open -- which is not an error for a command
// that simply has nothing to act on.
func (b *Backend) live(threadID string) (*client, string, error) {
	rec, err := b.deps.Registry.Get(threadID)
	if err != nil {
		return nil, "", err
	}
	b.mu.Lock()
	running := b.threads[threadID]
	b.mu.Unlock()
	server := b.server.Current()
	if server == nil || running == nil || rec.NativeID == "" {
		return nil, "", nil
	}
	return server, rec.NativeID, nil
}
