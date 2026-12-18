package main

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one"
)

type commonFlags struct {
	dataDir          string
	rootDir          string
	idleTimeoutS     int
	claudePath       string
	codexPath        string
	openCodePath     string
	piPath           string
	dshPath          string
	claudeOAuthToken string
}

func defaultHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	return home
}

// envString reads AGENT_ONE_<name> first, then AGENT_WEB_<name>, so the CLI
// sees the same harness paths and data directory the web server uses.
func envString(name, fallback string) string {
	for _, prefix := range []string{"AGENT_ONE_", "AGENT_WEB_"} {
		if value := os.Getenv(prefix + name); value != "" {
			return value
		}
	}
	return fallback
}

func envInt(name string, fallback int) int {
	raw := envString(name, "")
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	home := defaultHome()
	flags := &commonFlags{
		idleTimeoutS: envInt("IDLE_TIMEOUT_S", 900),
	}
	fs.StringVar(&flags.dataDir, "data-dir", envString("DATA_DIR", filepath.Join(home, ".agent-web")), "thread registry and harness data directory")
	fs.StringVar(&flags.rootDir, "root-dir", envString("ROOT_DIR", filepath.Join(home, "agent-web-workspace")), "default working directory for new sessions")
	fs.IntVar(&flags.idleTimeoutS, "idle-timeout-s", flags.idleTimeoutS, "seconds before an idle harness process is stopped")
	fs.StringVar(&flags.claudePath, "claude-path", envString("CLAUDE_PATH", ""), "claude binary path")
	fs.StringVar(&flags.codexPath, "codex-path", envString("CODEX_PATH", ""), "codex binary path")
	fs.StringVar(&flags.openCodePath, "opencode-path", envString("OPENCODE_PATH", ""), "opencode binary path")
	fs.StringVar(&flags.piPath, "pi-path", envString("PI_PATH", ""), "pi binary path")
	fs.StringVar(&flags.dshPath, "dsh-path", envString("DSH_PATH", ""), "dsh binary path")
	fs.StringVar(&flags.claudeOAuthToken, "claude-oauth-token", envString("CLAUDE_OAUTH_TOKEN", ""), "token from claude setup-token")
	return flags
}

func (c *commonFlags) open() (*agentone.Service, error) {
	var kinds []agentone.AgentKind
	for _, name := range strings.Split(envString("AGENTS", ""), ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			kinds = append(kinds, agentone.AgentKind(name))
		}
	}
	return agentone.New(agentone.Config{
		RootDir:          c.rootDir,
		DataDir:          c.dataDir,
		IdleTimeout:      time.Duration(c.idleTimeoutS) * time.Second,
		ClaudePath:       c.claudePath,
		CodexPath:        c.codexPath,
		OpenCodePath:     c.openCodePath,
		PiPath:           c.piPath,
		DSHPath:          c.dshPath,
		ClaudeOAuthToken: c.claudeOAuthToken,
		Agents:           kinds,
	})
}
