// Package dsh drives the DeepSeek Harness CLI. A live thread runs one
// `dsh --profile sdk` subprocess speaking newline-delimited JSON-RPC 2.0 over
// stdio. The model catalog comes from a throwaway `dsh --profile acp` session,
// because the SDK profile has no call that lists models.
package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// providerID names the provider the generated patch inserts when a workspace
// model override is active.
const providerID = "agent-web"

// apiKeyEnv carries the override credential into the dsh process, named by the
// generated provider entry.
const apiKeyEnv = "AGENT_WEB_DSH_API_KEY"

// personaPrefix is the default system-prompt entry's persona line. The patch
// replaces that entry's whole config, so the line has to travel with the
// owner's suffix.
const personaPrefix = "You are a coding agent powered by the {{model}} model."

// capabilities is constant for the process lifetime; the service enforces it
// before any command reaches this backend. Neither the built-in models nor a
// custom OpenAI-compatible endpoint advertises image input, so prompts carry
// text only.
var capabilities = protocol.AgentCapabilities{
	MaxImagesPerPrompt:  0,
	MaxImageBytes:       5 << 20,
	SupportsSteer:       false,
	ReportsCost:         false,
	SupportsInterrupt:   true,
	SystemPromptSupport: protocol.SystemPromptAppend,
}

type Options struct {
	// Bin is the dsh executable; empty looks it up on PATH.
	Bin string
	// DefaultCwd is where a thread runs when the owner picked no directory.
	DefaultCwd string
	// DataDir holds the generated patch files, so the owner's ~/.dsh is never
	// rewritten.
	DataDir string
	// IdleTimeout stops a subprocess that has had nothing to do; the next
	// prompt resumes the thread from its session log.
	IdleTimeout time.Duration
}

// Backend drives the `dsh` CLI: one subprocess per live thread, reaped when
// idle, resumed transparently on the next prompt.
type Backend struct {
	chat.NoSteer
	chat.NoOptions
	chat.NoBackgroundTasks
	opts Options
	deps chat.Deps

	sessions *harness.Sessions[*session]
	runtime  harness.RuntimeCache

	stop chan struct{}
}

func New(opts Options, deps chat.Deps) *Backend {
	if opts.Bin == "" {
		opts.Bin = "dsh"
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = 15 * time.Minute
	}
	b := &Backend{
		NoSteer:           chat.NoSteer{AgentKind: protocol.KindDSH},
		NoBackgroundTasks: chat.NoBackgroundTasks{AgentKind: protocol.KindDSH},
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

func (b *Backend) Kind() protocol.AgentKind                 { return protocol.KindDSH }
func (b *Backend) Label() string                            { return "DeepSeek Harness" }
func (b *Backend) InstallCommand() string                   { return "npm i -g @deepseek-ai/dsh" }
func (b *Backend) Capabilities() protocol.AgentCapabilities { return capabilities }

// --- runtime probe ---

// RuntimeInfo asks the ACP profile for the configured models and reasoning
// levels. A failure is an UnavailableReason, never an error: one broken kind
// must not hide the others.
func (b *Backend) RuntimeInfo(ctx context.Context) protocol.AgentRuntimeInfo {
	cfg := b.deps.ModelConfig()
	return b.runtime.Get(cfg.Fingerprint(), ctx, func(ctx context.Context) protocol.AgentRuntimeInfo {
		return b.probe(ctx, cfg)
	})
}

// --- launch ---

type route struct {
	provider    string
	model       string
	effort      string
	fingerprint string
}

type launch struct {
	spec  harness.Spec
	route route
}

// routeFor resolves the provider, model and reasoning effort the next process
// must be initialized with. A thread whose stored model was cleared when a
// workspace override went away falls back to the probed default.
func (b *Backend) routeFor(ctx context.Context, rec chat.ThreadRecord, cfg protocol.ModelConfig) (route, error) {
	if cfg.Active() {
		r := route{provider: providerID, model: cfg.Model}
		r.fingerprint = cfg.Fingerprint() + "\x00" + r.provider + "\x00" + r.model
		return r, nil
	}
	option := ""
	if rec.Options.Model != nil {
		option = *rec.Options.Model
	}
	if option == "" {
		info := b.RuntimeInfo(ctx)
		if info.UnavailableReason != nil {
			return route{}, protocol.Errorf(protocol.CodeAgentUnavailable, "%s", *info.UnavailableReason)
		}
		if info.Defaults.Model == nil || *info.Defaults.Model == "" {
			return route{}, protocol.Errorf(protocol.CodeAgentUnavailable, "dsh reported no default model; run `dsh` and sign in, or select a model")
		}
		option = *info.Defaults.Model
	}
	provider, modelID, ok := strings.Cut(option, "/")
	if !ok || provider == "" || modelID == "" {
		return route{}, protocol.Errorf(protocol.CodeOptionInvalid, "dsh model %q is not in provider/model form", option)
	}
	r := route{provider: provider, model: modelID, effort: rec.Options.Setting("reasoning_effort")}
	r.fingerprint = cfg.Fingerprint() + "\x00" + r.provider + "\x00" + r.model + "\x00" + r.effort
	return r, nil
}

// launchFor builds the command line and process environment for one thread.
// A provider override or a custom reasoning effort only reaches dsh through
// `initialize`, so it is applied by starting a fresh process, which then
// resumes the same session log.
func (b *Backend) launchFor(ctx context.Context, rec chat.ThreadRecord, cfg protocol.ModelConfig) (launch, error) {
	r, err := b.routeFor(ctx, rec, cfg)
	if err != nil {
		return launch{}, err
	}
	args := []string{"--profile", "sdk"}
	if rec.SystemPrompt.Text != "" || cfg.Active() {
		patch := b.patchPath(rec.ThreadID)
		if err := writePatch(patch, patchDocument(rec.SystemPrompt.Text, cfg)); err != nil {
			return launch{}, protocol.Errorf(protocol.CodeInternal, "%v", err)
		}
		args = append(args, "--patch", patch)
	}
	var env []string
	if cfg.Active() {
		env = []string{apiKeyEnv + "=" + cfg.Credential()}
	}
	return launch{
		spec: harness.Spec{
			Name: "dsh process", Bin: b.opts.Bin, Args: args, Cwd: rec.Cwd,
			Env: env, MaxLineBytes: maxLineBytes,
		},
		route: r,
	}, nil
}

// workDir is where agent-web keeps generated dsh patch files.
func (b *Backend) workDir() string {
	base := b.opts.DataDir
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "dsh")
}

func (b *Backend) patchPath(threadID string) string {
	return filepath.Join(b.workDir(), "thread-"+chat.LocalID(threadID)+".yaml")
}

// patchDocument renders the cordis patch for one thread. The system-prompt
// override replaces the entry's whole config, so it repeats the default
// persona line before appending the owner's prompt.
func patchDocument(prompt string, cfg protocol.ModelConfig) string {
	doc := ""
	if prompt != "" {
		doc += "- id: system-prompt\n" +
			"  config:\n" +
			"    personaPrefix: " + yamlString(personaPrefix) + "\n" +
			"    personaSuffix: " + yamlString(prompt) + "\n"
	}
	if cfg.Active() {
		doc += providerPatch(cfg)
	}
	return doc
}

func providerPatch(cfg protocol.ModelConfig) string {
	return "- insert:\n" +
		"    - id: llm-pi-ai-" + providerID + "\n" +
		"      name: '@deepseek-ai/dsh-llm-pi-ai/provider'\n" +
		"      config:\n" +
		"        provider: " + providerID + "\n" +
		"        displayName: Agent Web\n" +
		"        apiKeyEnv: " + apiKeyEnv + "\n" +
		"        api: openai-completions\n" +
		"        baseURL: " + yamlString(cfg.BaseURL) + "\n" +
		"        models:\n" +
		"          - id: " + yamlString(cfg.Model) + "\n" +
		"            name: " + yamlString(cfg.Model) + "\n"
}

// yamlString quotes a scalar for the generated patch. A JSON string is a valid
// YAML double-quoted scalar.
func yamlString(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(raw)
}

// writePatch replaces path atomically so a concurrent dsh launch never reads a
// half-written patch.
func writePatch(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot create dsh data dir %s: %w", dir, err)
	}
	file, err := os.CreateTemp(dir, "patch-*.yaml")
	if err != nil {
		return fmt.Errorf("cannot write dsh patch: %w", err)
	}
	temp := file.Name()
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return fmt.Errorf("cannot write dsh patch: %w", err)
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return fmt.Errorf("cannot write dsh patch: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("cannot write dsh patch: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("cannot write dsh patch: %w", err)
	}
	return nil
}

// --- threads ---

func (b *Backend) session(threadID string) (*session, bool) {
	return b.sessions.Get(threadID)
}

func (b *Backend) orCreate(threadID string) *session {
	return b.sessions.OrCreate(threadID, func() *session {
		return newSession(threadID, b.deps, b.launchFor, b.deps.ModelConfig)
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

// Transcript reads the dsh session log for this thread. A thread that never
// ran has no log and no history.
func (b *Backend) Transcript(_ context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	return readTranscript(rec.ThreadID, chat.LocalID(rec.ThreadID), before, limit)
}

func (b *Backend) Prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	// Keep the row's model showing the override that actually ran, including
	// threads created before it was switched on.
	if cfg := b.deps.ModelConfig(); cfg.Active() {
		id := providerID + "/" + cfg.Model
		if rec.Options.Model == nil || *rec.Options.Model != id {
			rec.Options.Model = protocol.Ptr(id)
			if b.deps.Registry != nil {
				b.deps.Registry.Update(rec.ThreadID, func(r *chat.ThreadRecord) { r.Options.Model = protocol.Ptr(id) })
			}
		}
	}
	return b.orCreate(rec.ThreadID).prompt(ctx, rec, cmd)
}

func (b *Backend) Interrupt(ctx context.Context, threadID string) error {
	if s, ok := b.session(threadID); ok {
		return s.interrupt(ctx)
	}
	return nil
}

func (b *Backend) Respond(ctx context.Context, threadID, requestID string, d protocol.InteractionDecision) error {
	s, ok := b.session(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	return s.respond(ctx, requestID, d)
}

func (b *Backend) Discard(_ context.Context, rec chat.ThreadRecord) error {
	if s, ok := b.sessions.Delete(rec.ThreadID); ok {
		s.StopProcess((*process).Stop)
	}
	if err := removeSessionState(chat.LocalID(rec.ThreadID)); err != nil {
		return protocol.Errorf(protocol.CodeInternal, "cannot delete dsh session %s: %v", rec.ThreadID, err)
	}
	if err := os.Remove(b.patchPath(rec.ThreadID)); err != nil && !os.IsNotExist(err) {
		return protocol.Errorf(protocol.CodeInternal, "cannot delete dsh patch file: %v", err)
	}
	return nil
}

func (b *Backend) Close() {
	close(b.stop)
	for _, s := range b.sessions.TakeAll() {
		s.StopProcess((*process).Stop)
	}
}
