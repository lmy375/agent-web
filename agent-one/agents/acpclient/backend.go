package acpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Options configures one ACP backend.
type Options struct {
	// Bin is the CLI executable; empty looks the profile's binary up on PATH.
	Bin string
	// DefaultCwd is where a thread runs when the owner picked no directory.
	DefaultCwd string
	// IdleTimeout stops a subprocess that has had nothing to do; the next
	// prompt resumes the same ACP session.
	IdleTimeout time.Duration
	// DataDir holds the generated WorkBuddy config used while a workspace
	// model override is active, so the owner's ~/.codebuddy is never rewritten.
	DataDir string
}

// Backend drives one ACP CLI kind, one subprocess per live thread.
type Backend struct {
	chat.NoSteer
	chat.NoBackgroundTasks
	*harness.Single[*session]

	profile profile
	opts    Options
	deps    chat.Deps
	runtime harness.RuntimeCache
	history doubaoHistoryStore
}

// NewDoubao returns the backend for `doubao acp serve`.
func NewDoubao(opts Options, deps chat.Deps) *Backend {
	return newBackend(doubaoProfile, opts, deps)
}

// NewWorkBuddy returns the backend for `codebuddy --acp`.
func NewWorkBuddy(opts Options, deps chat.Deps) *Backend {
	return newBackend(workbuddyProfile, opts, deps)
}

func newBackend(p profile, opts Options, deps chat.Deps) *Backend {
	if opts.Bin == "" {
		opts.Bin = p.binName
	}
	b := &Backend{
		NoSteer:           chat.NoSteer{AgentKind: p.kind},
		NoBackgroundTasks: chat.NoBackgroundTasks{AgentKind: p.kind},
		profile:           p,
		opts:              opts,
		deps:              deps,
	}
	b.Single = harness.NewSingle[*session](opts.IdleTimeout,
		func(s *session) (time.Duration, bool) { return s.IdleSince() },
		func(s *session) { s.StopProcess((*process).Stop) })
	return b
}

func (b *Backend) Kind() protocol.AgentKind { return b.profile.kind }

func (b *Backend) Label() string { return b.profile.label }

func (b *Backend) InstallCommand() string { return b.profile.installCommand }

func (b *Backend) Capabilities() protocol.AgentCapabilities { return b.profile.capabilities }

// RuntimeInfo probes the CLI by opening a throwaway ACP session. Kinds that
// ignore the workspace model endpoint keep the zero cache key, so toggling
// that setting does not re-probe them.
func (b *Backend) RuntimeInfo(ctx context.Context) protocol.AgentRuntimeInfo {
	cfg := protocol.ModelConfig{}
	if b.profile.supportsModelOverride {
		cfg = b.deps.ModelConfig()
	}
	return b.runtime.Cached(ctx, cfg, b.probe)
}

func (b *Backend) Transcript(ctx context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	if rec.NativeID == "" {
		return protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}, nil
	}
	switch b.profile.kind {
	case protocol.KindWorkBuddy:
		return readTranscript(rec.ThreadID, rec.Cwd, rec.NativeID, before, limit)
	case protocol.KindDoubao:
		return b.doubaoTranscript(ctx, rec, before, limit)
	default:
		return protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}, nil
	}
}

func (b *Backend) Prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	if b.profile.supportsModelOverride {
		if cfg := b.deps.ModelConfig(); cfg.Active() {
			b.deps.PinModel(&rec, cfg.Model)
		}
	}
	s := b.OrCreate(rec.ThreadID, func() *session {
		return newSession(rec.ThreadID, b.deps, b.profile, b.opts, b.processEnv)
	})
	return s.prompt(ctx, rec, cmd)
}

// SetOptions pushes changed knobs to a live session; a cold thread only keeps
// the stored record, which the next process start reads.
func (b *Backend) SetOptions(ctx context.Context, rec chat.ThreadRecord) error {
	s, ok := b.Get(rec.ThreadID)
	if !ok {
		return nil
	}
	return s.applyOptionsToLive(ctx, rec)
}

// Discard stops the subprocess and removes the CLI-side session state where
// the CLI offers a way to do so.
func (b *Backend) Discard(_ context.Context, rec chat.ThreadRecord) error {
	b.Stop(rec.ThreadID)
	b.history.forget(rec.ThreadID)
	b.cleanupSession(rec.Cwd, rec.NativeID)
	return nil
}

// workBuddyKeyEnv carries the override credential into the generated
// models.json without writing the key into a file.
const workBuddyKeyEnv = "AGENT_WEB_WORKBUDDY_API_KEY"

// processEnv is the environment every spawned process receives. With a
// workspace model override active, WorkBuddy runs against a generated config
// directory whose models.json points at that endpoint; its projects directory
// links back to the owner's own so transcripts and session/load stay shared
// between override and account modes.
func (b *Backend) processEnv(cfg protocol.ModelConfig) ([]string, error) {
	env := append([]string{}, b.profile.env...)
	if !b.profile.supportsModelOverride || !cfg.Active() {
		return env, nil
	}
	dir, err := b.writeWorkBuddyConfig(cfg)
	if err != nil {
		return nil, err
	}
	env = append(env,
		"CODEBUDDY_CONFIG_DIR="+dir,
		"CODEBUDDY_MODEL="+cfg.Model,
		"CODEBUDDY_SMALL_FAST_MODEL="+cfg.Model,
		"CODEBUDDY_BIG_SLOW_MODEL="+cfg.Model,
		"CODEBUDDY_CODE_SUBAGENT_MODEL="+cfg.Model,
		"CODEBUDDY_API_KEY="+cfg.Credential(),
		workBuddyKeyEnv+"="+cfg.Credential(),
	)
	return env, nil
}

type workBuddyModel struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Vendor           string `json:"vendor"`
	APIKey           string `json:"apiKey"`
	URL              string `json:"url"`
	SupportsToolCall bool   `json:"supportsToolCall"`
	SupportsImages   bool   `json:"supportsImages"`
}

type workBuddyModels struct {
	Models          []workBuddyModel `json:"models"`
	AvailableModels []string         `json:"availableModels"`
}

func (b *Backend) writeWorkBuddyConfig(cfg protocol.ModelConfig) (string, error) {
	base := b.opts.DataDir
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "workbuddy")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot create workbuddy config directory: %w", err)
	}
	home := codebuddyHome()
	if home == "" {
		return "", fmt.Errorf("cannot locate the codebuddy config directory")
	}
	projects := filepath.Join(home, "projects")
	if err := os.MkdirAll(projects, 0o700); err != nil {
		return "", fmt.Errorf("cannot create codebuddy projects directory: %w", err)
	}
	link := filepath.Join(dir, "projects")
	if target, err := os.Readlink(link); err != nil || target != projects {
		if err == nil {
			if err := os.Remove(link); err != nil {
				return "", fmt.Errorf("cannot replace codebuddy projects link: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("cannot inspect codebuddy projects link: %w", err)
		}
		if err := os.Symlink(projects, link); err != nil {
			return "", fmt.Errorf("cannot link codebuddy projects directory: %w", err)
		}
	}
	document := workBuddyModels{
		Models: []workBuddyModel{{
			ID:               cfg.Model,
			Name:             cfg.Model,
			Vendor:           "agent-web",
			APIKey:           "${" + workBuddyKeyEnv + "}",
			URL:              strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions",
			SupportsToolCall: true,
			SupportsImages:   true,
		}},
		AvailableModels: []string{cfg.Model},
	}
	raw, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return "", fmt.Errorf("cannot encode workbuddy models config: %w", err)
	}
	if err := harness.WriteFileAtomic(filepath.Join(dir, "models.json"), raw, 0o600); err != nil {
		return "", fmt.Errorf("cannot write workbuddy models config: %w", err)
	}
	return dir, nil
}

func (b *Backend) cleanupSession(cwd, sessionID string) {
	if sessionID == "" {
		return
	}
	switch b.profile.kind {
	case protocol.KindDoubao:
		deleteDoubaoSession(b.opts.Bin, sessionID)
	case protocol.KindWorkBuddy:
		removeCodebuddySession(cwd, sessionID)
	}
}
