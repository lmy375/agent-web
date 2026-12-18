package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// capabilities is constant for the process lifetime; the service enforces it
// before any command reaches this backend.
var capabilities = protocol.AgentCapabilities{
	MaxImagesPerPrompt: 20,
	MaxImageBytes:      5 << 20,
	SupportsSteer:      false, // the CLI has no mid-turn steer
	ReportsCost:        true,  // result carries total_cost_usd
	SupportsInterrupt:  true,
	// --system-prompt replaces the CLI's own instructions outright;
	// --append-system-prompt adds to them.
	SystemPromptSupport: protocol.SystemPromptReplace,
}

// permissionModes is the one knob the CLI does not describe over the control
// protocol, so its choices are read off `claude --help` and kept in that
// order. The initialize response adds the rest.
var permissionModes = protocol.OptionGroup{ID: "permission-mode", Label: "permission-mode",
	Options: protocol.Choices("acceptEdits", "auto", "bypassPermissions", "manual", "dontAsk", "plan")}

type Options struct {
	// Bin is the claude executable; empty looks it up on PATH.
	Bin string
	// DefaultCwd is where a thread runs when the owner picked no directory.
	DefaultCwd string
	// OAuthToken, when set, is forwarded as CLAUDE_CODE_OAUTH_TOKEN.
	OAuthToken string
	// IdleTimeout stops a subprocess that has had nothing to do; the next
	// prompt resumes the thread from its transcript.
	IdleTimeout time.Duration
}

// Backend drives the `claude` CLI: one subprocess per live thread, reaped when
// idle, resumed transparently on the next prompt.
type Backend struct {
	chat.NoSteer
	opts Options
	deps chat.Deps

	sessions *harness.Sessions[*session]

	runtime    harness.RuntimeCache
	resolvedMu sync.Mutex
	resolved   []resolvedModel

	stop chan struct{}
}

func New(opts Options, deps chat.Deps) *Backend {
	if opts.Bin == "" {
		opts.Bin = "claude"
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = 15 * time.Minute
	}
	b := &Backend{
		NoSteer:  chat.NoSteer{AgentKind: protocol.KindClaudeCode},
		opts:     opts,
		deps:     deps,
		sessions: harness.NewSessions[*session](),
		stop:     make(chan struct{}),
	}
	go b.sessions.Reap(b.stop, 30*time.Second, opts.IdleTimeout,
		func(s *session) (time.Duration, bool) { return s.IdleSince() },
		func(s *session) { s.StopProcess((*process).Stop) })
	return b
}

func (b *Backend) Kind() protocol.AgentKind                 { return protocol.KindClaudeCode }
func (b *Backend) Label() string                            { return "Claude Code" }
func (b *Backend) InstallCommand() string                   { return "npm i -g @anthropic-ai/claude-code" }
func (b *Backend) Capabilities() protocol.AgentCapabilities { return capabilities }

// --- runtime probe ---

// RuntimeInfo starts a throwaway subprocess just to run initialize, which is
// the only way to ask the CLI for its model and command lists. A failure is an
// UnavailableReason, never an error: one broken kind must not hide the others.
func (b *Backend) RuntimeInfo(ctx context.Context) protocol.AgentRuntimeInfo {
	cfg := b.deps.ModelConfig()
	return b.runtime.Get(cfg.Fingerprint(), ctx, func(ctx context.Context) protocol.AgentRuntimeInfo {
		return b.probe(ctx, cfg)
	})
}

func (b *Backend) probe(ctx context.Context, cfg protocol.ModelConfig) protocol.AgentRuntimeInfo {
	defaults := protocol.ThreadOptions{
		Model:    protocol.Ptr("default"),
		Settings: map[string]string{"permission-mode": "manual", "effort": "high"},
	}
	info := protocol.AgentRuntimeInfo{
		DefaultCwd: b.opts.DefaultCwd,
		Defaults:   defaults,
		Models:     []protocol.ModelOption{},
		Groups:     []protocol.OptionGroup{permissionModes},
		Commands:   []protocol.SlashCommandInfo{},
	}
	if !harness.OnPath(b.opts.Bin) {
		info.UnavailableReason = protocol.Ptr("the `claude` CLI is not on PATH; install Claude Code or set AGENT_WEB_CLAUDE_PATH")
		return info
	}

	cwd := harness.DefaultCwd(b.opts.DefaultCwd)
	// --no-session-persistence keeps the probe out of the owner's session list.
	spec := launch{
		bin: b.opts.Bin, cwd: cwd, env: b.env(cfg),
		args: []string{
			"--print", "--verbose", "--output-format", "stream-json",
			"--input-format", "stream-json", "--no-session-persistence",
		},
	}
	proc, err := start(spec, handlers{
		onMessage:        func(string, json.RawMessage) {},
		onControlRequest: func(string, string, json.RawMessage) {},
		onExit:           func(error) {},
	})
	if err != nil {
		info.UnavailableReason = protocol.Ptr(err.Error())
		return info
	}
	defer proc.Stop()

	probeCtx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	response, err := proc.control(probeCtx, initializeRequest(false), initializeTimeout)
	if err != nil {
		info.UnavailableReason = protocol.Ptr("claude did not answer initialize: " + err.Error())
		return info
	}
	var server serverInfo
	if json.Unmarshal(response, &server) != nil {
		info.UnavailableReason = protocol.Ptr("claude returned an initialize response this build cannot read")
		return info
	}
	if server.Account == nil && !cfg.Active() {
		info.UnavailableReason = protocol.Ptr("not signed in; run `claude login` or set AGENT_WEB_CLAUDE_OAUTH_TOKEN")
		return info
	}
	info.Models = server.modelOptions()
	// The resolved models and the list they belong to are replaced together
	// under resolvedMu, which selectedModel reads them under.
	b.resolvedMu.Lock()
	b.resolved = server.resolvedModels()
	b.resolvedMu.Unlock()
	info.Groups = server.optionGroups()
	info.Commands = server.slashCommands()
	if server.CurrentPermissionMode != "" {
		info.Defaults.Settings["permission-mode"] = modeAsFlag(server.CurrentPermissionMode)
	}
	if cfg.Active() {
		info.Models = []protocol.ModelOption{{ID: cfg.Model, Label: cfg.Model}}
		info.Defaults.Model = protocol.Ptr(cfg.Model)
	}
	return info
}

// env is what the subprocess is pointed at. A configured model arrives as the
// CLI's own environment variables; every alias and the small/fast model resolve
// to the same id so a background call cannot land on a model the endpoint does
// not have.
func (b *Backend) env(cfg protocol.ModelConfig) []string {
	if !cfg.Active() {
		if b.opts.OAuthToken == "" {
			return nil
		}
		return []string{"CLAUDE_CODE_OAUTH_TOKEN=" + b.opts.OAuthToken}
	}
	return []string{
		"ANTHROPIC_BASE_URL=" + anthropicBaseURL(cfg.BaseURL),
		"ANTHROPIC_AUTH_TOKEN=" + cfg.Credential(),
		"ANTHROPIC_API_KEY=",
		"CLAUDE_CODE_OAUTH_TOKEN=",
		"ANTHROPIC_MODEL=" + cfg.Model,
		"ANTHROPIC_DEFAULT_OPUS_MODEL=" + cfg.Model,
		"ANTHROPIC_DEFAULT_SONNET_MODEL=" + cfg.Model,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL=" + cfg.Model,
		"ANTHROPIC_DEFAULT_FABLE_MODEL=" + cfg.Model,
		"ANTHROPIC_SMALL_FAST_MODEL=" + cfg.Model,
		"CLAUDE_CODE_SUBAGENT_MODEL=" + cfg.Model,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}
}

// anthropicBaseURL drops the OpenAI-style /v1 suffix: the Anthropic SDK paths
// already carry /v1 themselves.
func anthropicBaseURL(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
}

// launcher builds the command line for one thread. Resuming is how a thread
// whose process was reaped picks its conversation back up.
func (b *Backend) launcher(rec chat.ThreadRecord, resume bool, cfg protocol.ModelConfig) launch {
	args := []string{
		"--print", "--verbose",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--include-partial-messages",
		// Route permission prompts over the control protocol instead of a tool.
		"--permission-prompt-tool", "stdio",
		// Ask for summarized thinking: newer models otherwise stream empty
		// thinking blocks and the UI has nothing to show.
		"--thinking-display", "summarized",
	}
	if mode := rec.Options.Setting("permission-mode"); mode != "" {
		args = append(args, "--permission-mode", mode)
	}
	// A configured model reaches the CLI through ANTHROPIC_MODEL; --model would
	// take precedence over that environment variable.
	if !cfg.Active() && rec.Options.Model != nil {
		args = append(args, "--model", *rec.Options.Model)
	}
	if effort := rec.Options.Setting("effort"); effort != "" {
		args = append(args, "--effort", effort)
	}
	// The thread's prompt never changes, so --system-prompt-snapshot is left
	// at its default: what the CLI records on the first request and replays on
	// every resume is the same text this flag carries anyway.
	args = harness.SystemPromptArgs(args, rec.SystemPrompt)
	if resume && rec.NativeID != "" {
		args = append(args, "--resume="+rec.NativeID)
	} else {
		args = append(args, "--session-id="+chat.LocalID(rec.ThreadID))
	}
	return launch{bin: b.opts.Bin, args: args, cwd: rec.Cwd, env: b.env(cfg)}
}

// selectedModel names, in the vocabulary the model picker uses, the model an
// init message reported by its resolved id. A selection that already resolves
// to that id stands: `default` and `opus[1m]` are the same model, and the id
// alone cannot tell them apart. Any other id means the CLI came up with a
// different model than the row asked for, so the row follows it. An id from no
// known model leaves the row's selection alone.
func (b *Backend) selectedModel(reported, current string) string {
	b.resolvedMu.Lock()
	defer b.resolvedMu.Unlock()
	for _, m := range b.resolved {
		if m.value == current && m.model == reported {
			return current
		}
	}
	for _, m := range b.resolved {
		if m.model == reported {
			return m.value
		}
	}
	return current
}

// --- threads ---

func (b *Backend) session(threadID string) (*session, bool) {
	return b.sessions.Get(threadID)
}

func (b *Backend) orCreate(threadID string) *session {
	return b.sessions.OrCreate(threadID, func() *session {
		return newSession(threadID, b.deps, b.launcher, b.selectedModel, b.deps.ModelConfig)
	})
}

func (b *Backend) RunState(threadID string) protocol.ThreadRunState {
	if s, ok := b.session(threadID); ok {
		return s.RunState()
	}
	return protocol.StateIdle
}

func (b *Backend) LiveState(threadID string) chat.LiveState {
	if s, ok := b.session(threadID); ok {
		return s.liveState()
	}
	return chat.LiveState{}
}

func (b *Backend) Transcript(_ context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	return readTranscript(rec.ThreadID, rec.Cwd, sessionID(rec), before, limit)
}

// sessionID is the CLI session a thread owns: the native id it reported, or
// the deterministic one the first launch was told to use.
func sessionID(rec chat.ThreadRecord) string {
	if rec.NativeID != "" {
		return rec.NativeID
	}
	return chat.LocalID(rec.ThreadID)
}

func (b *Backend) Prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	// NativeID is set by the init message of the first launch, and it is what
	// makes every later launch a --resume. Pinning it before the CLI has
	// actually created the conversation would make the first launch try to
	// resume a session that does not exist.
	if cfg := b.deps.ModelConfig(); cfg.Active() && (rec.Options.Model == nil || *rec.Options.Model != cfg.Model) {
		b.deps.Registry.Update(rec.ThreadID, func(r *chat.ThreadRecord) { r.Options.Model = protocol.Ptr(cfg.Model) })
	}
	return b.orCreate(rec.ThreadID).prompt(ctx, rec, cmd)
}

func (b *Backend) Interrupt(ctx context.Context, threadID string) error {
	if s, ok := b.session(threadID); ok {
		return s.interrupt(ctx)
	}
	return nil
}

func (b *Backend) SetOptions(ctx context.Context, rec chat.ThreadRecord) error {
	if s, ok := b.session(rec.ThreadID); ok {
		return s.applyOptions(ctx, rec)
	}
	return nil // A cold thread only needed the record, which the service stored.
}

func (b *Backend) Respond(_ context.Context, threadID, requestID string, d protocol.InteractionDecision) error {
	s, ok := b.session(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	return s.respond(requestID, d)
}

func (b *Backend) StopTask(ctx context.Context, threadID, taskID string) error {
	s, ok := b.session(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeTaskNotFound, "no background task %s", taskID)
	}
	return s.stopTask(ctx, taskID)
}

func (b *Backend) Discard(_ context.Context, rec chat.ThreadRecord) error {
	if s, ok := b.sessions.Delete(rec.ThreadID); ok {
		s.StopProcess((*process).Stop)
	}
	if path := transcriptPath(rec.Cwd, sessionID(rec)); path != "" {
		_ = os.Remove(path)
	}
	return nil
}

func (b *Backend) Close() {
	close(b.stop)
	for _, s := range b.sessions.TakeAll() {
		s.StopProcess((*process).Stop)
	}
}
