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
	case status == 429 || status == 529 ||
		containsAny(upper, "RATE", "OVERLOAD", "BUSY") ||
		containsAny(lower, "rate limit", "rate_limit", "429", "overloaded", "too many requests", "usage limit"):
		return protocol.ErrRateLimited
	case containsAny(upper, "CONTEXT", "TOKEN_LIMIT", "MAX_TOKENS") ||
		containsAny(lower, "context", "too long", "exceeds", "max_tokens"):
		return protocol.ErrContextOverflow
	case status == 401 || status == 403 ||
		containsAny(upper, "AUTH", "CREDENTIAL", "API_KEY", "UNAUTHORIZED", "FORBIDDEN", "QUOTA", "BALANCE") ||
		containsAny(lower, "401", "unauthorized", "api key", "credential", "authenticat", "oauth", "login", "auth"):
		return protocol.ErrCredential
	}
	return protocol.ErrOther
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}
