// Package acpclient drives coding-agent CLIs that speak the Agent Client
// Protocol (ACP) v1 over stdio. One subprocess serves one live thread: the
// adapter sends session/prompt, turns session/update notifications into
// protocol events, and answers session/request_permission with the owner's
// decision. The CLIs differ only in how they are launched and what they can
// carry, so those differences live in profile.
package acpclient

import "github.com/lmy375/agent-web/agent-one/protocol"

// profile is what differs between the ACP CLIs this package drives. The
// protocol conversation itself is the same for all of them.
type profile struct {
	kind  protocol.AgentKind
	label string
	// binName is the executable looked up on PATH and named in error messages.
	binName string
	// args put the binary into ACP stdio mode.
	args []string
	// env is set on every spawned process.
	env []string
	// installCommand is what the owner runs to get the CLI on PATH.
	installCommand string
	// pathEnv is the AGENT_WEB_* variable that overrides the binary path.
	pathEnv      string
	capabilities protocol.AgentCapabilities
	// supportsModelOverride is true when the CLI can be pointed at the
	// workspace's own model endpoint instead of its account models.
	supportsModelOverride bool
	// notSignedIn is the UnavailableReason when the CLI rejects a session for
	// lack of a logged-in account.
	notSignedIn string
}

var doubaoProfile = profile{
	kind:    protocol.KindDoubao,
	label:   "豆包",
	binName: "doubao",
	args:    []string{"acp", "serve"},
	// --foreground-scripts lets npm run the CLI's native binary download
	// instead of hiding it behind a silent postinstall.
	installCommand: "npm i -g @bytedance/doubao-cli --foreground-scripts",
	pathEnv:        "AGENT_WEB_DOUBAO_PATH",
	capabilities: protocol.AgentCapabilities{
		// ACP prompt blocks with images are rejected by Doubao's session/prompt.
		MaxImagesPerPrompt: 0,
		MaxImageBytes:      5 << 20,
		SupportsSteer:      false,
		ReportsCost:        false,
		SupportsInterrupt:  true,
		// session/new has no system prompt field and `acp serve` takes none.
		SystemPromptSupport: "",
	},
	notSignedIn: "not signed in; run `doubao login` in a terminal",
}

var workbuddyProfile = profile{
	kind:           protocol.KindWorkBuddy,
	label:          "WorkBuddy",
	binName:        "codebuddy",
	args:           []string{"--acp"},
	env:            []string{"DISABLE_AUTOUPDATER=1"},
	installCommand: "npm i -g @tencent-ai/codebuddy-code",
	pathEnv:        "AGENT_WEB_WORKBUDDY_PATH",
	capabilities: protocol.AgentCapabilities{
		MaxImagesPerPrompt: 20,
		MaxImageBytes:      5 << 20,
		SupportsSteer:      false,
		ReportsCost:        false,
		SupportsInterrupt:  true,
		// session/new has a systemPrompt field, but the ACP agent does not
		// read the CLI --system-prompt flags, so there is nothing reliable to
		// declare here.
		SystemPromptSupport: "",
	},
	supportsModelOverride: true,
	notSignedIn:           "not signed in; run `codebuddy` in a terminal and sign in",
}
