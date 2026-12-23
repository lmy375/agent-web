// Package agentone is the unified SDK for driving coding agents. It owns the
// thread directory, the uniform event stream and every harness adapter, so a
// consumer only sees kinds, threads and protocol events.
package agentone

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/acpclient"
	"github.com/lmy375/agent-web/agent-one/agents/claudecode"
	"github.com/lmy375/agent-web/agent-one/agents/codex"
	"github.com/lmy375/agent-web/agent-one/agents/dsh"
	"github.com/lmy375/agent-web/agent-one/agents/opencode"
	"github.com/lmy375/agent-web/agent-one/agents/pi"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Version is reported to ACP clients and by the command line tool.
const Version = "0.1.0"

// Config describes one agent-one service. Agents nil exposes every built-in
// kind in their default order; a non-nil slice selects and orders the kinds.
type Config struct {
	// RootDir is the default working directory for new threads.
	RootDir string
	// DataDir holds the thread registry and generated harness files.
	DataDir string
	// IdleTimeout stops a harness process that has had nothing to do; the
	// next prompt resumes the thread.
	IdleTimeout time.Duration
	// Explicit harness binaries; empty looks the binary up on PATH.
	ClaudePath    string
	CodexPath     string
	OpenCodePath  string
	PiPath        string
	DSHPath       string
	DoubaoPath    string
	WorkBuddyPath string
	// ClaudeOAuthToken is forwarded to the claude CLI as
	// CLAUDE_CODE_OAUTH_TOKEN when set.
	ClaudeOAuthToken string
	Agents           []protocol.AgentKind
}

// New opens the thread registry and constructs a service with the configured
// built-in agents.
func New(cfg Config) (*chat.Service, error) {
	if cfg.DataDir == "" {
		return nil, fmt.Errorf("agent-one: DataDir is required")
	}
	registry, err := chat.NewRegistry(filepath.Join(cfg.DataDir, "threads.db"))
	if err != nil {
		return nil, err
	}
	hub := chat.NewHub()
	deps := chat.Deps{Publish: hub.Publish, Registry: registry}
	idle := cfg.IdleTimeout
	if idle <= 0 {
		idle = 15 * time.Minute
	}
	wanted := cfg.Agents
	if wanted == nil {
		wanted = []protocol.AgentKind{protocol.KindClaudeCode, protocol.KindCodex, protocol.KindOpenCode, protocol.KindPi, protocol.KindDSH, protocol.KindDoubao, protocol.KindWorkBuddy}
	}
	seen := map[protocol.AgentKind]bool{}
	backends := make([]chat.Backend, 0, len(wanted))
	for _, kind := range wanted {
		if seen[kind] {
			continue
		}
		seen[kind] = true
		switch kind {
		case protocol.KindClaudeCode:
			backends = append(backends, claudecode.New(claudecode.Options{
				Bin: cfg.ClaudePath, DefaultCwd: cfg.RootDir,
				OAuthToken: cfg.ClaudeOAuthToken, IdleTimeout: idle,
			}, deps))
		case protocol.KindCodex:
			backends = append(backends, codex.New(codex.Options{
				Bin: cfg.CodexPath, DefaultCwd: cfg.RootDir, IdleTimeout: idle,
			}, deps))
		case protocol.KindOpenCode:
			backends = append(backends, opencode.New(opencode.Options{
				Bin: cfg.OpenCodePath, DefaultCwd: cfg.RootDir, IdleTimeout: idle,
			}, deps))
		case protocol.KindPi:
			backends = append(backends, pi.New(pi.Options{
				Bin: cfg.PiPath, DefaultCwd: cfg.RootDir, DataDir: cfg.DataDir, IdleTimeout: idle,
			}, deps))
		case protocol.KindDSH:
			backends = append(backends, dsh.New(dsh.Options{
				Bin: cfg.DSHPath, DefaultCwd: cfg.RootDir, DataDir: cfg.DataDir, IdleTimeout: idle,
			}, deps))
		case protocol.KindDoubao:
			backends = append(backends, acpclient.NewDoubao(acpclient.Options{
				Bin: cfg.DoubaoPath, DefaultCwd: cfg.RootDir, IdleTimeout: idle,
			}, deps))
		case protocol.KindWorkBuddy:
			backends = append(backends, acpclient.NewWorkBuddy(acpclient.Options{
				Bin: cfg.WorkBuddyPath, DefaultCwd: cfg.RootDir, DataDir: cfg.DataDir, IdleTimeout: idle,
			}, deps))
		default:
			_ = registry.Close()
			return nil, fmt.Errorf("agent-one: unknown agent kind %q", kind)
		}
	}
	return chat.NewService(registry, hub, backends...), nil
}
