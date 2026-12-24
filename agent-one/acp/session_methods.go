package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

func (b *bridge) handleNewSession(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	var params newSessionParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, nil, invalidParams(err)
	}
	if strings.TrimSpace(params.Cwd) == "" {
		return nil, nil, &rpcError{Code: codeInvalidParams, Message: "cwd is required"}
	}
	if len(params.McpServers) > 0 {
		return nil, nil, &rpcError{Code: codeInvalidParams, Message: "mcpServers are not supported by agent-one; configure MCP servers in the underlying agent"}
	}
	var meta newSessionMeta
	if len(params.Meta) > 0 {
		if err := json.Unmarshal(params.Meta, &meta); err != nil {
			return nil, nil, invalidParams(fmt.Errorf("_meta: %w", err))
		}
	}
	selected := agentSelection{Agent: meta.Agent, Options: meta.Options}
	if meta.AgentOne != nil {
		selected = *meta.AgentOne
	}
	kind := protocol.AgentKind(selected.Agent)
	descriptors := b.svc.DescribeAgents(ctx)
	if kind == "" {
		kind = b.opts.DefaultAgent
	}
	if kind == "" {
		kind = pickDefaultAgent(descriptors)
	}
	desc, ok := findDescriptor(descriptors, kind)
	if !ok {
		return nil, nil, rpcErrorFrom(protocol.Errorf(protocol.CodeAgentUnavailable, "agent %q is not configured", kind))
	}
	if desc.Runtime.UnavailableReason != nil {
		return nil, nil, rpcErrorFrom(protocol.Errorf(protocol.CodeAgentUnavailable, "agent %q is unavailable: %s", kind, *desc.Runtime.UnavailableReason))
	}
	options := protocol.ThreadOptions{}
	if selected.Options != nil {
		options = *selected.Options
	}
	summary, err := b.svc.CreateThread(ctx, protocol.CreateThreadRequest{
		AgentKind: kind,
		Cwd:       params.Cwd,
		Options:   options,
	})
	if err != nil {
		return nil, nil, rpcErrorFrom(err)
	}
	s := b.attachSession(summary.ThreadID, summary.AgentKind, summary.Cwd)
	configOptions := buildConfigOptions(desc.Runtime, summary.Options)
	after := func() {
		s.sendCommands(desc.Runtime.Commands)
		s.sendSessionInfo(summary)
	}
	return newSessionResult{SessionID: summary.ThreadID, ConfigOptions: configOptions}, after, nil
}

func pickDefaultAgent(descriptors []protocol.AgentDescriptor) protocol.AgentKind {
	for _, desc := range descriptors {
		if desc.Runtime.UnavailableReason == nil {
			return desc.Kind
		}
	}
	if len(descriptors) > 0 {
		return descriptors[0].Kind
	}
	return ""
}

func findDescriptor(descriptors []protocol.AgentDescriptor, kind protocol.AgentKind) (protocol.AgentDescriptor, bool) {
	for _, desc := range descriptors {
		if desc.Kind == kind {
			return desc, true
		}
	}
	return protocol.AgentDescriptor{}, false
}

func (b *bridge) existingSession(ctx context.Context, raw json.RawMessage) (protocol.ThreadDetail, *session, *rpcError) {
	var params loadSessionParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return protocol.ThreadDetail{}, nil, invalidParams(err)
	}
	if len(params.McpServers) > 0 {
		return protocol.ThreadDetail{}, nil, &rpcError{Code: codeInvalidParams, Message: "mcpServers are not supported by agent-one; configure MCP servers in the underlying agent"}
	}
	detail, err := b.svc.GetThread(ctx, params.SessionID)
	if err != nil {
		return protocol.ThreadDetail{}, nil, rpcErrorFrom(err)
	}
	if err := checkSessionCwd(detail.Summary.Cwd, params.Cwd); err != nil {
		return protocol.ThreadDetail{}, nil, rpcErrorFrom(err)
	}
	s := b.attachSession(detail.Summary.ThreadID, detail.Summary.AgentKind, detail.Summary.Cwd)
	return detail, s, nil
}

func (b *bridge) handleLoadSession(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	detail, s, rpcErr := b.existingSession(ctx, raw)
	if rpcErr != nil {
		return nil, nil, rpcErr
	}
	if err := s.replayTranscript(ctx); err != nil {
		return nil, nil, rpcErrorFrom(err)
	}
	desc, ok := findDescriptor(b.svc.DescribeAgents(ctx), detail.Summary.AgentKind)
	configOptions := []configOption(nil)
	if ok {
		configOptions = buildConfigOptions(desc.Runtime, detail.Summary.Options)
	}
	return loadSessionResult{ConfigOptions: configOptions}, nil, nil
}

func (b *bridge) handleResumeSession(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	if _, _, rpcErr := b.existingSession(ctx, raw); rpcErr != nil {
		return nil, nil, rpcErr
	}
	return struct{}{}, nil, nil
}

func checkSessionCwd(stored, requested string) error {
	if requested == "" {
		return nil
	}
	cwd, err := chat.ValidateCwd(requested)
	if err != nil {
		return err
	}
	if stored != "" && stored != cwd {
		return protocol.Errorf(protocol.CodeCwdInvalid, "cwd %s does not match session cwd %s", cwd, stored)
	}
	return nil
}

func (b *bridge) handleListSessions(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	var params listSessionsParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, nil, invalidParams(err)
		}
	}
	filterCwd := ""
	if params.Cwd != nil && *params.Cwd != "" {
		cwd, err := chat.ValidateCwd(*params.Cwd)
		if err != nil {
			return nil, nil, rpcErrorFrom(err)
		}
		filterCwd = cwd
	}
	list, err := b.svc.ListThreads(ctx, params.Cursor, 100)
	if err != nil {
		return nil, nil, rpcErrorFrom(err)
	}
	sessions := make([]sessionInfo, 0, len(list.Threads))
	for _, summary := range list.Threads {
		if filterCwd != "" && summary.Cwd != filterCwd {
			continue
		}
		sessions = append(sessions, sessionInfo{
			SessionID: summary.ThreadID,
			Cwd:       summary.Cwd,
			Title:     summary.Title,
			UpdatedAt: summary.UpdatedAt.UTC().Format(sessionTimeFormat),
		})
	}
	return listSessionsResult{NextCursor: list.NextCursor, Sessions: sessions}, nil, nil
}
