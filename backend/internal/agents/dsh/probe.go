package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// acpConfigOption is one entry of the ACP session/new configOptions: the
// model select and the reasoning effort select.
type acpConfigOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue string          `json:"currentValue"`
	Options      json.RawMessage `json:"options"`
}

// acpModelChoice decodes both a grouped model option (group/name/options) and
// a flat choice (value/name).
type acpModelChoice struct {
	Value       string           `json:"value"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Group       string           `json:"group"`
	Options     []acpModelChoice `json:"options"`
}

// probe asks the ACP profile for the configured providers and reasoning
// levels. The ACP session is throwaway: it is closed and its log deleted
// before the probe returns, so the owner's session list stays clean.
func (b *Backend) probe(ctx context.Context, cfg protocol.ModelConfig) protocol.AgentRuntimeInfo {
	info := protocol.AgentRuntimeInfo{
		DefaultCwd: b.opts.DefaultCwd,
		Defaults:   protocol.ThreadOptions{Settings: map[string]string{}},
		Models:     []protocol.ModelOption{},
		Groups:     []protocol.OptionGroup{},
		Commands:   []protocol.SlashCommandInfo{},
	}
	if !harness.OnPath(b.opts.Bin) {
		info.UnavailableReason = protocol.Ptr("the `dsh` CLI is not on PATH; install it with `npm i -g @deepseek-ai/dsh` or set AGENT_WEB_DSH_PATH")
		return info
	}
	cwd := harness.DefaultCwd(b.opts.DefaultCwd)
	args := []string{"--profile", "acp"}
	var env []string
	if cfg.Active() {
		patch := filepath.Join(b.workDir(), fmt.Sprintf("probe-%d.yaml", time.Now().UnixNano()))
		if err := writePatch(patch, providerPatch(cfg)); err != nil {
			info.UnavailableReason = protocol.Ptr(err.Error())
			return info
		}
		defer os.Remove(patch)
		args = append(args, "--patch", patch)
		env = []string{apiKeyEnv + "=" + cfg.Credential()}
	}

	configOptions, err := b.acpProbe(ctx, cwd, args, env)
	if err != nil {
		info.UnavailableReason = protocol.Ptr(err.Error())
		return info
	}
	if cfg.Active() {
		id := providerID + "/" + cfg.Model
		info.Models = []protocol.ModelOption{{ID: id, Label: cfg.Model}}
		info.Defaults.Model = protocol.Ptr(id)
		return info
	}

	var modelOption, effortOption *acpConfigOption
	for i := range configOptions {
		switch configOptions[i].ID {
		case "model":
			modelOption = &configOptions[i]
		case "reasoning_effort":
			effortOption = &configOptions[i]
		}
	}
	if modelOption != nil {
		info.Models = parseModelOptions(modelOption.Options)
		if id, ok := modelChoiceID(modelOption.CurrentValue); ok {
			info.Defaults.Model = protocol.Ptr(id)
		}
	}
	if len(info.Models) == 0 {
		info.UnavailableReason = protocol.Ptr("dsh reported no models; run `dsh` and sign in, or configure a provider API key")
		return info
	}
	if info.Defaults.Model == nil {
		info.Defaults.Model = protocol.Ptr(info.Models[0].ID)
	}
	if effortOption != nil {
		if choices := parseReasoningChoices(effortOption.Options); len(choices) > 0 {
			label := effortOption.Name
			if label == "" {
				label = effortOption.ID
			}
			info.Groups = append(info.Groups, protocol.OptionGroup{
				ID: "reasoning_effort", Label: label, Options: choices,
				Placement: protocol.PlacementReasoning,
			})
			if effortOption.CurrentValue != "" {
				info.Defaults.Settings["reasoning_effort"] = effortOption.CurrentValue
			}
		}
	}
	return info
}

// acpProbe runs initialize, session/new and session/close on a throwaway ACP
// subprocess and returns session/new's configOptions.
func (b *Backend) acpProbe(ctx context.Context, cwd string, args, env []string) ([]acpConfigOption, error) {
	proc, err := harness.Start(harness.Spec{
		Name: "dsh acp process", Bin: b.opts.Bin, Args: args, Cwd: cwd, Env: env,
		MaxLineBytes: maxLineBytes,
	}, harness.Handlers{
		OnLine: func(p *harness.Process, line json.RawMessage) {
			var frame struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &frame) != nil {
				return
			}
			var id string
			if len(frame.ID) == 0 || json.Unmarshal(frame.ID, &id) != nil {
				return
			}
			if frame.Error != nil {
				p.Resolve(id, nil, frame.Error.Message)
				return
			}
			p.Resolve(id, frame.Result, "")
		},
		OnExit: func(error) {},
	})
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	call := func(method string, params any, timeout time.Duration) (json.RawMessage, error) {
		return proc.Request(probeCtx, timeout, func(id string) any {
			return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
		})
	}
	finish := func(sessionID string, failure error) ([]acpConfigOption, error) {
		if sessionID != "" {
			_, _ = call("session/close", map[string]any{"sessionId": sessionID}, 10*time.Second)
		}
		proc.Stop()
		if sessionID != "" {
			// Probe cleanup is best-effort; leftover probe sessions only cost
			// disk space and never touch the owner's sessions.
			_ = removeSessionState(sessionID)
		}
		return nil, failure
	}

	if _, err := call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "agent-web", "version": "1"},
	}, startupTimeout); err != nil {
		return finish("", fmt.Errorf("dsh did not answer initialize: %w", err))
	}
	raw, err := call("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}, startupTimeout)
	if err != nil {
		return finish("", fmt.Errorf("dsh did not answer session/new: %w", err))
	}
	var created struct {
		SessionID     string            `json:"sessionId"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return finish("", fmt.Errorf("dsh returned a session this build cannot read: %w", err))
	}
	if _, err := finish(created.SessionID, nil); err != nil {
		return nil, err
	}
	return created.ConfigOptions, nil
}

// parseModelOptions flattens the grouped model choices into provider/model
// ids. The provider name becomes part of the description so models with the
// same name under different accounts stay apart in the picker.
func parseModelOptions(raw json.RawMessage) []protocol.ModelOption {
	var groups []acpModelChoice
	if json.Unmarshal(raw, &groups) != nil {
		return []protocol.ModelOption{}
	}
	out := make([]protocol.ModelOption, 0, len(groups))
	for _, group := range groups {
		groupName := group.Name
		if groupName == "" {
			groupName = group.Group
		}
		choices := group.Options
		if len(choices) == 0 && group.Value != "" {
			choices = []acpModelChoice{group}
		}
		for _, choice := range choices {
			id, ok := modelChoiceID(choice.Value)
			if !ok {
				continue
			}
			label := choice.Name
			if label == "" {
				label = id
			}
			parts := make([]string, 0, 2)
			if groupName != "" && groupName != label {
				parts = append(parts, groupName)
			}
			if choice.Description != "" {
				parts = append(parts, choice.Description)
			}
			option := protocol.ModelOption{ID: id, Label: label}
			if len(parts) > 0 {
				option.Description = protocol.Ptr(strings.Join(parts, " · "))
			}
			out = append(out, option)
		}
	}
	return out
}

// modelChoiceID turns ACP's JSON-encoded [provider, model] value into the
// provider/model id the picker stores.
func modelChoiceID(raw string) (string, bool) {
	var pair []string
	if json.Unmarshal([]byte(raw), &pair) == nil && len(pair) == 2 && pair[0] != "" && pair[1] != "" {
		return pair[0] + "/" + pair[1], true
	}
	provider, model, ok := strings.Cut(raw, "/")
	if ok && provider != "" && model != "" {
		return provider + "/" + model, true
	}
	return "", false
}

func parseReasoningChoices(raw json.RawMessage) []protocol.OptionChoice {
	var choices []struct {
		Value       string `json:"value"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &choices) != nil {
		return nil
	}
	out := make([]protocol.OptionChoice, 0, len(choices))
	for _, c := range choices {
		if c.Value == "" {
			continue
		}
		label := c.Name
		if label == "" {
			label = c.Value
		}
		choice := protocol.OptionChoice{Value: c.Value, Label: label}
		if c.Description != "" {
			choice.Description = protocol.Ptr(c.Description)
		}
		out = append(out, choice)
	}
	return out
}
