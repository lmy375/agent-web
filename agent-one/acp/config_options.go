package acp

import (
	"context"
	"encoding/json"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

func (b *bridge) handleSetConfigOption(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	var params setConfigOptionParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, nil, invalidParams(err)
	}
	if b.session(params.SessionID) == nil {
		return nil, nil, &rpcError{Code: codeResourceNotFound, Message: "unknown session: " + params.SessionID}
	}
	options := protocol.ThreadOptions{}
	if params.ConfigID == "model" {
		value := params.Value
		options.Model = &value
	} else {
		options.Set(params.ConfigID, params.Value)
	}
	if err := b.svc.Handle(ctx, params.SessionID, protocol.ClientCommand{
		Type:    protocol.CmdSetOptions,
		Options: options,
	}); err != nil {
		return nil, nil, rpcErrorFrom(err)
	}
	detail, err := b.svc.GetThread(ctx, params.SessionID)
	if err != nil {
		return nil, nil, rpcErrorFrom(err)
	}
	desc, ok := findDescriptor(b.svc.DescribeAgents(ctx), detail.Summary.AgentKind)
	if !ok {
		return nil, nil, rpcErrorFrom(protocol.Errorf(protocol.CodeThreadNotFound, "agent %q is not configured", detail.Summary.AgentKind))
	}
	return setConfigOptionResult{ConfigOptions: buildConfigOptions(desc.Runtime, detail.Summary.Options)}, nil, nil
}

func buildConfigOptions(runtime protocol.AgentRuntimeInfo, options protocol.ThreadOptions) []configOption {
	configs := make([]configOption, 0, 1+len(runtime.Groups))
	if len(runtime.Models) > 0 {
		current := ""
		if options.Model != nil {
			current = *options.Model
		}
		if current == "" && runtime.Defaults.Model != nil {
			current = *runtime.Defaults.Model
		}
		values := make([]configOptionValue, 0, len(runtime.Models))
		found := false
		defaultID := ""
		for _, model := range runtime.Models {
			found = found || model.ID == current
			if model.Default && defaultID == "" {
				defaultID = model.ID
			}
			values = append(values, configOptionValue{Value: model.ID, Name: model.Label, Description: model.Description})
		}
		if !found {
			if defaultID != "" {
				current = defaultID
			} else {
				current = runtime.Models[0].ID
			}
		}
		configs = append(configs, configOption{
			ID:           "model",
			Name:         "Model",
			Category:     "model",
			Type:         "select",
			CurrentValue: current,
			Options:      values,
		})
	}
	for _, group := range runtime.Groups {
		current := options.Setting(group.ID)
		if current == "" {
			current = runtime.Defaults.Setting(group.ID)
		}
		values := make([]configOptionValue, 0, len(group.Options))
		found := false
		for _, choice := range group.Options {
			found = found || choice.Value == current
			values = append(values, configOptionValue{Value: choice.Value, Name: choice.Label, Description: choice.Description})
		}
		if !found && len(group.Options) > 0 {
			current = group.Options[0].Value
		}
		category := "_settings"
		if group.Placement == protocol.PlacementReasoning {
			category = "thought_level"
		}
		configs = append(configs, configOption{
			ID:           group.ID,
			Name:         group.Label,
			Category:     category,
			Type:         "select",
			CurrentValue: current,
			Options:      values,
		})
	}
	return configs
}
