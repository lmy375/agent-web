package harness

import (
	"strings"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// ClassifyError maps a provider failure to a retryable stream error code. A
// machine code and HTTP status, when present, are checked before message
// heuristics.
func ClassifyError(code, message string, status int) protocol.StreamErrorCode {
	upper := strings.ToUpper(code)
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(upper, "RATE") || strings.Contains(upper, "OVERLOAD") ||
		strings.Contains(upper, "BUSY") || status == 429 || status == 529:
		return protocol.ErrRateLimited
	case strings.Contains(upper, "CONTEXT") || strings.Contains(upper, "TOKEN_LIMIT") ||
		strings.Contains(upper, "MAX_TOKENS"):
		return protocol.ErrContextOverflow
	case strings.Contains(upper, "AUTH") || strings.Contains(upper, "CREDENTIAL") ||
		strings.Contains(upper, "API_KEY") || strings.Contains(upper, "UNAUTHORIZED") ||
		strings.Contains(upper, "FORBIDDEN") || strings.Contains(upper, "QUOTA") ||
		strings.Contains(upper, "BALANCE") || status == 401 || status == 403:
		return protocol.ErrCredential
	case strings.Contains(lower, "rate limit"), strings.Contains(lower, "rate_limit"),
		strings.Contains(lower, "429"), strings.Contains(lower, "overloaded"),
		strings.Contains(lower, "too many requests"), strings.Contains(lower, "usage limit"):
		return protocol.ErrRateLimited
	case strings.Contains(lower, "context"), strings.Contains(lower, "too long"),
		strings.Contains(lower, "exceeds"), strings.Contains(lower, "max_tokens"):
		return protocol.ErrContextOverflow
	case strings.Contains(lower, "401"), strings.Contains(lower, "unauthorized"),
		strings.Contains(lower, "api key"), strings.Contains(lower, "credential"),
		strings.Contains(lower, "authenticat"), strings.Contains(lower, "oauth"),
		strings.Contains(lower, "login"), strings.Contains(lower, "auth"):
		return protocol.ErrCredential
	}
	return protocol.ErrOther
}
