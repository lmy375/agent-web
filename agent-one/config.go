package agentone

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// ConfigFromEnv reads the AGENT_WEB_* settings shared by the web server and
// the command line tool.
func ConfigFromEnv() Config {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return Config{
		RootDir:          env("ROOT_DIR", filepath.Join(home, "agent-web-workspace")),
		DataDir:          env("DATA_DIR", filepath.Join(home, ".agent-web")),
		IdleTimeout:      time.Duration(envInt("IDLE_TIMEOUT_S", 900)) * time.Second,
		ClaudePath:       env("CLAUDE_PATH", ""),
		CodexPath:        env("CODEX_PATH", ""),
		OpenCodePath:     env("OPENCODE_PATH", ""),
		PiPath:           env("PI_PATH", ""),
		DSHPath:          env("DSH_PATH", ""),
		DoubaoPath:       env("DOUBAO_PATH", ""),
		WorkBuddyPath:    env("WORKBUDDY_PATH", ""),
		ClaudeOAuthToken: env("CLAUDE_OAUTH_TOKEN", ""),
		Agents:           agentKinds(env("AGENTS", "")),
	}
}

func env(name, fallback string) string {
	if value := os.Getenv("AGENT_WEB_" + name); value != "" {
		return value
	}
	return fallback
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(env(name, ""))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func agentKinds(raw string) []protocol.AgentKind {
	var kinds []protocol.AgentKind
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			kinds = append(kinds, protocol.AgentKind(name))
		}
	}
	return kinds
}
