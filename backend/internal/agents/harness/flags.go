package harness

import "github.com/lmy375/agent-web/backend/internal/protocol"

// SystemPromptArgs appends the flags the stdio CLIs share for a thread's
// stored system prompt.
func SystemPromptArgs(args []string, prompt protocol.SystemPrompt) []string {
	switch prompt.Mode {
	case protocol.SystemPromptReplace:
		return append(args, "--system-prompt", prompt.Text)
	case protocol.SystemPromptAppend:
		return append(args, "--append-system-prompt", prompt.Text)
	}
	return args
}
