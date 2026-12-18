package protocol

import (
	"net/url"
	"strings"
)

// Locale is the language the browser UI speaks. It is stored on the server so
// the choice follows the owner to every browser they open the app in. Empty is
// an install nobody has chosen a language for yet, which is what leaves the
// first visit following the browser's own language preferences.
type Locale string

const (
	LocaleEN Locale = "en"
	LocaleZH Locale = "zh"
)

// SystemPromptMode is what the owner asked their prompt to do to the harness's
// own instructions. Each member names the native parameter it becomes.
type SystemPromptMode string

const (
	// Append adds the text to the instructions the harness already has.
	// Claude: --append-system-prompt | Codex: developerInstructions |
	// OpenCode: the message's `system` | Pi: --append-system-prompt
	SystemPromptAppend SystemPromptMode = "append"
	// Replace stands in for them.
	// Claude: --system-prompt | Codex: baseInstructions | Pi: --system-prompt
	SystemPromptReplace SystemPromptMode = "replace"
)

// maxSystemPromptBytes is what one prompt may be. Two of the four harnesses
// take it as a command-line argument, so it has to stay well inside any
// platform's argument limit.
const maxSystemPromptBytes = 16 << 10

// SystemPrompt is the owner's own instructions and what to do with them. An
// empty Text is no prompt at all, whatever the mode says.
type SystemPrompt struct {
	Text string           `json:"text"`
	Mode SystemPromptMode `json:"mode"`
}

// ModelConfig is the owner's own model endpoint. BaseURL speaks the OpenAI
// wire format (usually ending in /v1) and is also the address GET /models is
// read from; APIKey may be empty for local endpoints. An empty BaseURL and
// Model means no override, and every harness keeps its own configured default.
type ModelConfig struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}

// Active reports whether this configuration replaces the harnesses' own model.
func (c ModelConfig) Active() bool { return c.BaseURL != "" && c.Model != "" }

// Clean trims what an owner can accidentally type around the values. The
// trailing slash of a base URL is dropped so joining a path never doubles it.
func (c ModelConfig) Clean() ModelConfig {
	return ModelConfig{
		BaseURL: strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"),
		APIKey:  strings.TrimSpace(c.APIKey),
		Model:   strings.TrimSpace(c.Model),
	}
}

// Credential is the API key, or a placeholder for endpoints that want an
// Authorization header while ignoring its value; several CLIs refuse to talk
// to a provider that has no key at all.
func (c ModelConfig) Credential() string {
	if c.APIKey != "" {
		return c.APIKey
	}
	return "agent-web"
}

// Fingerprint identifies a configuration for runtime caches and for deciding
// whether a live harness process was started with it. Empty when inactive.
func (c ModelConfig) Fingerprint() string {
	if !c.Active() {
		return ""
	}
	return c.BaseURL + "\x00" + c.APIKey + "\x00" + c.Model
}

// ValidBaseURL reports whether raw is an absolute http(s) URL.
func ValidBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (c ModelConfig) validate() error {
	if (c.BaseURL == "") != (c.Model == "") {
		return Errorf(CodeSettingsInvalid, "a model configuration needs both a base URL and a model")
	}
	if c.BaseURL != "" && !ValidBaseURL(c.BaseURL) {
		return Errorf(CodeSettingsInvalid, "model base URL must be an http(s) URL")
	}
	return nil
}

// WorkspaceSettings is what is true of the whole workspace rather than of one
// thread: the language the UI speaks, the system prompt every thread created
// from now on is given, and the model endpoint every harness is pointed at.
type WorkspaceSettings struct {
	Locale       Locale       `json:"locale"`
	SystemPrompt SystemPrompt `json:"system_prompt"`
	Model        ModelConfig  `json:"model"`
}

// DefaultSettings is what an install that has never been configured reads as:
// no prompt, no model override, and no language chosen.
func DefaultSettings() WorkspaceSettings {
	return WorkspaceSettings{SystemPrompt: SystemPrompt{Mode: SystemPromptAppend}}
}

func (s WorkspaceSettings) Validate() error {
	switch s.Locale {
	case "", LocaleEN, LocaleZH:
	default:
		return Errorf(CodeSettingsInvalid, "%s is not a language this build speaks", s.Locale)
	}
	switch s.SystemPrompt.Mode {
	case SystemPromptAppend, SystemPromptReplace:
	default:
		return Errorf(CodeSettingsInvalid, "%s is not a system prompt mode", s.SystemPrompt.Mode)
	}
	if len(s.SystemPrompt.Text) > maxSystemPromptBytes {
		return Errorf(CodeSettingsInvalid, "a system prompt is at most %d bytes", maxSystemPromptBytes)
	}
	if err := s.Model.validate(); err != nil {
		return err
	}
	return nil
}
