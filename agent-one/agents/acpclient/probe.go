package acpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// probe starts a throwaway ACP process, opens one session and reads the
// models, modes and config options it reports. The session is deleted right
// after, because the probe runs on a short cache TTL and must not leave empty
// sessions in the owner's history.
func (b *Backend) probe(ctx context.Context, cfg protocol.ModelConfig) protocol.AgentRuntimeInfo {
	cwd := harness.DefaultCwd(b.opts.DefaultCwd)
	info := harness.Info(cwd, protocol.ThreadOptions{}, nil)
	if !harness.OnPath(b.opts.Bin) {
		reason := fmt.Sprintf("the `%s` CLI is not on PATH; install it with `%s` or set %s",
			b.profile.binName, b.profile.installCommand, b.profile.pathEnv)
		return harness.Unavailable(info, reason)
	}
	env, err := b.processEnv(cfg)
	if err != nil {
		return harness.Unavailable(info, err.Error())
	}

	var mu sync.Mutex
	var commands []protocol.SlashCommandInfo
	proc, err := start(harness.Spec{
		Name:         b.profile.binName + " probe",
		Bin:          b.opts.Bin,
		Args:         b.profile.args,
		Cwd:          cwd,
		Env:          env,
		MaxLineBytes: maxLineBytes,
	}, handlers{
		onNotification: func(method string, params json.RawMessage) {
			if method != "session/update" {
				return
			}
			var note struct {
				SessionID string          `json:"sessionId"`
				Update    json.RawMessage `json:"update"`
			}
			if json.Unmarshal(params, &note) != nil {
				return
			}
			var update struct {
				SessionUpdate     string       `json:"sessionUpdate"`
				AvailableCommands []acpCommand `json:"availableCommands"`
			}
			if json.Unmarshal(note.Update, &update) != nil || update.SessionUpdate != "available_commands_update" {
				return
			}
			list := make([]protocol.SlashCommandInfo, 0, len(update.AvailableCommands))
			for _, command := range update.AvailableCommands {
				if command.Name == "" {
					continue
				}
				hint := ""
				if command.Input != nil {
					hint = command.Input.Hint
				}
				list = append(list, protocol.SlashCommandInfo{
					Name: command.Name, Description: command.Description, ArgumentHint: hint,
				})
			}
			mu.Lock()
			commands = list
			mu.Unlock()
		},
		onRequest: func(proc *process, method string, rpcID, params json.RawMessage) {
			// Nothing should need the owner during a probe; decline anything that asks.
			if method == "session/request_permission" {
				_ = proc.reply(rpcID, cancelledOutcome())
				return
			}
			_ = proc.replyError(rpcID, -32601, "method not found: "+method)
		},
		onExit: func(*process, error) {},
	})
	if err != nil {
		return harness.Unavailable(info, err.Error())
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			proc.Stop()
		}
	}
	defer stop()

	if _, err := proc.request(ctx, startupTimeout, "initialize", initializeParams()); err != nil {
		if isAuthError(err) {
			return harness.Unavailable(info, b.profile.notSignedIn)
		}
		return harness.Unavailable(info, fmt.Sprintf("%s did not answer initialize: %v", b.profile.binName, err))
	}
	raw, err := proc.request(ctx, startupTimeout, "session/new", map[string]any{
		"cwd": cwd, "mcpServers": []any{},
	})
	if err != nil {
		if isAuthError(err) {
			return harness.Unavailable(info, b.profile.notSignedIn)
		}
		return harness.Unavailable(info, fmt.Sprintf("%s did not open a probe session: %v", b.profile.binName, err))
	}
	var result acpSessionResult
	if json.Unmarshal(raw, &result) != nil {
		return harness.Unavailable(info, fmt.Sprintf("%s returned a probe session this build cannot read", b.profile.binName))
	}
	stop()
	b.cleanupSession(cwd, result.SessionID)

	mu.Lock()
	info.Commands = append([]protocol.SlashCommandInfo{}, commands...)
	mu.Unlock()

	if cfg.Active() && b.profile.supportsModelOverride {
		info.Models = []protocol.ModelOption{{ID: cfg.Model, Label: cfg.Model}}
		info.Defaults.Model = protocol.Ptr(cfg.Model)
	} else {
		currentModel, models := modelSection(result)
		info.Models = models
		if currentModel != "" {
			info.Defaults.Model = &currentModel
		}
	}
	currentMode, modes := modeSection(result)
	if len(modes) > 0 {
		info.Groups = append(info.Groups, protocol.OptionGroup{
			ID: "permission-mode", Label: "permission-mode", Options: modes,
		})
		if currentMode != "" {
			info.Defaults.Settings["permission-mode"] = currentMode
		}
	}
	if opt := reasoningOption(result.ConfigOptions); opt != nil {
		label := opt.Name
		if label == "" {
			label = opt.ID
		}
		info.Groups = append(info.Groups, protocol.OptionGroup{
			ID:        opt.ID,
			Label:     label,
			Options:   configChoices(opt.Options),
			Placement: protocol.PlacementReasoning,
		})
		if current, ok := rawString(opt.CurrentValue); ok && current != "" {
			info.Defaults.Settings[opt.ID] = current
		}
	}
	return info
}
