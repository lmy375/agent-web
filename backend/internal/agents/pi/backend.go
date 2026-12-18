package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// providerID names the provider written into the generated pi models.json.
const providerID = "agent-web"

// capabilities is constant for the process lifetime; the service enforces it
// before any command reaches this backend. The image limits are sized so that
// a prompt echoed back by pi, base64 and all, fits one stdout line.
var capabilities = protocol.AgentCapabilities{
	MaxImagesPerPrompt: 10,
	MaxImageBytes:      5 << 20,
	SupportsSteer:      true, // steer queues a message the running turn picks up
	ReportsCost:        true, // every assistant message carries usage.cost
	SupportsInterrupt:  true,
	// --system-prompt stands in for pi's own coding-assistant prompt;
	// --append-system-prompt adds to it.
	SystemPromptSupport: protocol.SystemPromptReplace,
}

// thinkingLevels is pi's one knob, named and valued as `pi --thinking` takes
// it. pi clamps a level the model cannot do, and the row follows what it kept.
var thinkingLevels = protocol.OptionGroup{ID: "thinking", Label: "thinking",
	Options:   protocol.Choices("off", "minimal", "low", "medium", "high", "xhigh", "max"),
	Placement: protocol.PlacementReasoning}

type Options struct {
	// Bin is the pi executable; empty looks it up on PATH.
	Bin string
	// DefaultCwd is where a thread runs when the owner picked no directory.
	DefaultCwd string
	// DataDir holds the generated agent dir used while a model override is
	// active, so the owner's own ~/.pi/agent is left untouched.
	DataDir string
	// IdleTimeout stops a subprocess that has had nothing to do; the next
	// prompt resumes the thread from its session file.
	IdleTimeout time.Duration
}

// Backend drives the `pi` CLI: one subprocess per live thread, reaped when
// idle, resumed transparently on the next prompt.
type Backend struct {
	chat.NoBackgroundTasks
	opts Options
	deps chat.Deps

	sessions *harness.Sessions[*session]
	runtime  harness.RuntimeCache

	stop chan struct{}
}

func New(opts Options, deps chat.Deps) *Backend {
	if opts.Bin == "" {
		opts.Bin = "pi"
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = 15 * time.Minute
	}
	b := &Backend{
		NoBackgroundTasks: chat.NoBackgroundTasks{AgentKind: protocol.KindPi},
		opts:              opts,
		deps:              deps,
		sessions:          harness.NewSessions[*session](),
		stop:              make(chan struct{}),
	}
	go b.sessions.Reap(b.stop, 30*time.Second, opts.IdleTimeout,
		func(s *session) (time.Duration, bool) { return s.IdleSince() },
		func(s *session) { s.StopProcess((*process).Stop) })
	return b
}

func (b *Backend) Kind() protocol.AgentKind                 { return protocol.KindPi }
func (b *Backend) Label() string                            { return "Pi" }
func (b *Backend) InstallCommand() string                   { return "npm i -g @earendil-works/pi-coding-agent" }
func (b *Backend) Capabilities() protocol.AgentCapabilities { return capabilities }

// --- runtime probe ---

// RuntimeInfo starts a throwaway subprocess to ask pi for its models, its
// defaults and its commands. A failure is an UnavailableReason, never an
// error: one broken kind must not hide the others.
func (b *Backend) RuntimeInfo(ctx context.Context) protocol.AgentRuntimeInfo {
	cfg := b.deps.ModelConfig()
	return b.runtime.Get(cfg.Fingerprint(), ctx, func(ctx context.Context) protocol.AgentRuntimeInfo {
		return b.probe(ctx, cfg)
	})
}

func (b *Backend) probe(ctx context.Context, cfg protocol.ModelConfig) protocol.AgentRuntimeInfo {
	info := protocol.AgentRuntimeInfo{
		DefaultCwd: b.opts.DefaultCwd,
		Defaults:   protocol.ThreadOptions{Settings: map[string]string{}},
		Models:     []protocol.ModelOption{},
		Groups:     []protocol.OptionGroup{thinkingLevels},
		Commands:   []protocol.SlashCommandInfo{},
	}
	if !harness.OnPath(b.opts.Bin) {
		info.UnavailableReason = protocol.Ptr("the `pi` CLI is not on PATH; install it with `npm i -g @earendil-works/pi-coding-agent` or set AGENT_WEB_PI_PATH")
		return info
	}
	cwd := harness.DefaultCwd(b.opts.DefaultCwd)
	env, err := b.agentDirEnv(cfg)
	if err != nil {
		info.UnavailableReason = protocol.Ptr(err.Error())
		return info
	}
	args := []string{"--mode", "rpc", "--no-session"}
	if cfg.Active() {
		args = append(args, "--model", providerID+"/"+cfg.Model)
	}
	// --no-session keeps the probe out of the owner's session list.
	proc, err := start(launch{bin: b.opts.Bin, args: args, cwd: cwd, env: env}, handlers{
		onEvent:     func(string, json.RawMessage) {},
		onUIRequest: func(json.RawMessage) {},
		onExit:      func(error) {},
	})
	if err != nil {
		info.UnavailableReason = protocol.Ptr(err.Error())
		return info
	}
	defer proc.Stop()

	probeCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()

	// The model list is already filtered to providers with credentials, so
	// an empty list is pi's way of saying nobody is signed in.
	raw, err := proc.request(probeCtx, map[string]any{"type": "get_available_models"}, startupTimeout)
	if err != nil {
		info.UnavailableReason = protocol.Ptr("pi did not answer get_available_models: " + err.Error())
		return info
	}
	var catalog struct {
		Models []model `json:"models"`
	}
	if json.Unmarshal(raw, &catalog) != nil {
		info.UnavailableReason = protocol.Ptr("pi returned a model list this build cannot read")
		return info
	}
	if len(catalog.Models) == 0 && !cfg.Active() {
		info.UnavailableReason = protocol.Ptr("no provider is signed in; run `pi` and use /login, or export a provider API key")
		return info
	}
	if cfg.Active() {
		info.Models = []protocol.ModelOption{{ID: providerID + "/" + cfg.Model, Label: cfg.Model}}
	} else {
		for _, m := range catalog.Models {
			option := protocol.ModelOption{ID: m.option(), Label: m.option()}
			if m.Name != "" && m.Name != m.ID {
				option.Description = protocol.Ptr(m.Name)
			}
			info.Models = append(info.Models, option)
		}
	}

	raw, err = proc.request(probeCtx, map[string]any{"type": "get_state"}, requestTimeout)
	if err != nil {
		info.UnavailableReason = protocol.Ptr("pi did not answer get_state: " + err.Error())
		return info
	}
	var state sessionState
	if json.Unmarshal(raw, &state) != nil {
		info.UnavailableReason = protocol.Ptr("pi returned a state this build cannot read")
		return info
	}
	if cfg.Active() {
		info.Defaults.Model = protocol.Ptr(providerID + "/" + cfg.Model)
	} else if state.Model != nil {
		info.Defaults.Model = protocol.Ptr(state.Model.option())
	}
	if state.ThinkingLevel != "" {
		info.Defaults.Settings["thinking"] = state.ThinkingLevel
	}

	raw, err = proc.request(probeCtx, map[string]any{"type": "get_commands"}, requestTimeout)
	if err != nil {
		info.UnavailableReason = protocol.Ptr("pi did not answer get_commands: " + err.Error())
		return info
	}
	var commands struct {
		Commands []rpcCommand `json:"commands"`
	}
	if json.Unmarshal(raw, &commands) != nil {
		info.UnavailableReason = protocol.Ptr("pi returned a command list this build cannot read")
		return info
	}
	for _, c := range commands.Commands {
		info.Commands = append(info.Commands, protocol.SlashCommandInfo{Name: c.Name, Description: c.Description})
	}
	return info
}

// agentDirEnv points pi at a generated agent directory whose models.json
// declares the configured endpoint. Pi has no environment variable that names a
// provider, so this directory variable is how the configuration arrives, and
// the owner's own ~/.pi/agent is never rewritten.
func (b *Backend) agentDirEnv(cfg protocol.ModelConfig) ([]string, error) {
	if !cfg.Active() {
		return nil, nil
	}
	dir := b.agentDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create pi agent dir %s: %w", dir, err)
	}
	document := map[string]any{
		"providers": map[string]any{
			providerID: map[string]any{
				"baseUrl": cfg.BaseURL,
				"api":     "openai-completions",
				"apiKey":  cfg.Credential(),
				"models":  []map[string]any{{"id": cfg.Model, "name": cfg.Model}},
			},
		},
	}
	raw, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("cannot encode pi models config: %w", err)
	}
	file, err := os.CreateTemp(dir, "models-*.json")
	if err != nil {
		return nil, fmt.Errorf("cannot write pi models config: %w", err)
	}
	temp := file.Name()
	if _, err := file.Write(raw); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return nil, fmt.Errorf("cannot write pi models config: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return nil, fmt.Errorf("cannot write pi models config: %w", err)
	}
	if err := os.Rename(temp, filepath.Join(dir, "models.json")); err != nil {
		_ = os.Remove(temp)
		return nil, fmt.Errorf("cannot write pi models config: %w", err)
	}
	return []string{"PI_CODING_AGENT_DIR=" + dir}, nil
}

func (b *Backend) agentDir() string {
	base := b.opts.DataDir
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "pi-agent")
}

// effectiveModel is the model pi is told to use: the configured provider model
// while an override is active, else the thread's stored option.
func effectiveModel(cfg protocol.ModelConfig, rec chat.ThreadRecord) *string {
	if cfg.Active() {
		id := providerID + "/" + cfg.Model
		return &id
	}
	return rec.Options.Model
}

// launcher builds the command line for one thread. A new thread pins pi's
// session id to the thread's own uuid; a thread whose process was reaped
// reopens the session file pi named, which is how the conversation continues.
func (b *Backend) launcher(rec chat.ThreadRecord, resume bool, cfg protocol.ModelConfig) (launch, error) {
	env, err := b.agentDirEnv(cfg)
	if err != nil {
		return launch{}, err
	}
	args := []string{"--mode", "rpc"}
	if resume && rec.NativeID != "" {
		args = append(args, "--session", rec.NativeID)
	} else {
		args = append(args, "--session-id", chat.LocalID(rec.ThreadID))
	}
	if model := effectiveModel(cfg, rec); model != nil {
		args = append(args, "--model", *model)
	}
	if level := rec.Options.Setting("thinking"); level != "" {
		args = append(args, "--thinking", level)
	}
	// pi's RPC has set_model and set_thinking_level and nothing for the system
	// prompt, so this is the only way in -- which is also why the thread keeps
	// the prompt it was created with across every relaunch.
	args = harness.SystemPromptArgs(args, rec.SystemPrompt)
	return launch{bin: b.opts.Bin, args: args, cwd: rec.Cwd, env: env}, nil
}

// --- threads ---

func (b *Backend) session(threadID string) (*session, bool) {
	return b.sessions.Get(threadID)
}

func (b *Backend) orCreate(threadID string) *session {
	return b.sessions.OrCreate(threadID, func() *session {
		return newSession(threadID, b.deps, b.launcher, b.deps.ModelConfig)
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

// Transcript reads the session file pi named on the first launch. A thread
// that never started has no file and no history.
func (b *Backend) Transcript(_ context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	if rec.NativeID == "" {
		return protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}, nil
	}
	return readTranscript(rec.ThreadID, rec.NativeID, before, limit)
}

func (b *Backend) Prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	return b.orCreate(rec.ThreadID).prompt(ctx, rec, cmd)
}

func (b *Backend) Interrupt(ctx context.Context, threadID string) error {
	if s, ok := b.session(threadID); ok {
		return s.interrupt(ctx)
	}
	return nil
}

func (b *Backend) Steer(ctx context.Context, threadID, text string) error {
	s, ok := b.session(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeNoRunningTurn, "no turn is running")
	}
	return s.steer(ctx, text)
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

func (b *Backend) Discard(_ context.Context, rec chat.ThreadRecord) error {
	if s, ok := b.sessions.Delete(rec.ThreadID); ok {
		s.StopProcess((*process).Stop)
	}
	if rec.NativeID == "" {
		return nil
	}
	if err := os.Remove(rec.NativeID); err != nil && !os.IsNotExist(err) {
		return protocol.Errorf(protocol.CodeInternal, "cannot delete session file %s: %v", rec.NativeID, err)
	}
	return nil
}

func (b *Backend) Close() {
	close(b.stop)
	for _, s := range b.sessions.TakeAll() {
		s.StopProcess((*process).Stop)
	}
}
