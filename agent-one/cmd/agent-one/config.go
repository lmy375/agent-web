package main

import (
	"flag"
	"time"

	"github.com/lmy375/agent-web/agent-one"
	"github.com/lmy375/agent-web/agent-one/chat"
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
	doubaoPath       string
	workBuddyPath    string
	claudeOAuthToken string
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	env := agentone.ConfigFromEnv()
	flags := &commonFlags{
		idleTimeoutS: int(env.IdleTimeout / time.Second),
	}
	fs.StringVar(&flags.dataDir, "data-dir", env.DataDir, "thread registry and harness data directory")
	fs.StringVar(&flags.rootDir, "root-dir", env.RootDir, "default working directory for new sessions")
	fs.IntVar(&flags.idleTimeoutS, "idle-timeout-s", flags.idleTimeoutS, "seconds before an idle harness process is stopped")
	fs.StringVar(&flags.claudePath, "claude-path", env.ClaudePath, "claude binary path")
	fs.StringVar(&flags.codexPath, "codex-path", env.CodexPath, "codex binary path")
	fs.StringVar(&flags.openCodePath, "opencode-path", env.OpenCodePath, "opencode binary path")
	fs.StringVar(&flags.piPath, "pi-path", env.PiPath, "pi binary path")
	fs.StringVar(&flags.dshPath, "dsh-path", env.DSHPath, "dsh binary path")
	fs.StringVar(&flags.doubaoPath, "doubao-path", env.DoubaoPath, "doubao binary path")
	fs.StringVar(&flags.workBuddyPath, "workbuddy-path", env.WorkBuddyPath, "codebuddy binary path for WorkBuddy")
	fs.StringVar(&flags.claudeOAuthToken, "claude-oauth-token", env.ClaudeOAuthToken, "token from claude setup-token")
	return flags
}

func (c *commonFlags) open() (*chat.Service, error) {
	cfg := agentone.ConfigFromEnv()
	cfg.RootDir = c.rootDir
	cfg.DataDir = c.dataDir
	cfg.IdleTimeout = time.Duration(c.idleTimeoutS) * time.Second
	cfg.ClaudePath = c.claudePath
	cfg.CodexPath = c.codexPath
	cfg.OpenCodePath = c.openCodePath
	cfg.PiPath = c.piPath
	cfg.DSHPath = c.dshPath
	cfg.DoubaoPath = c.doubaoPath
	cfg.WorkBuddyPath = c.workBuddyPath
	cfg.ClaudeOAuthToken = c.claudeOAuthToken
	return agentone.New(cfg)
}
