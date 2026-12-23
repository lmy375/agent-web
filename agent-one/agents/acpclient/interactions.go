package acpclient

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// pending is one server-to-client permission request waiting on the owner.
type pending struct {
	request protocol.InteractionRequest
	rpcID   json.RawMessage
	plan    bool
	options []permissionOption
}

// result is the ACP session/request_permission response for one decision.
func (p *pending) result(d protocol.InteractionDecision) map[string]any {
	optionID := ""
	switch d.Type {
	case protocol.DecisionAllow:
		optionID = p.selectOption(d.Remember != nil, "allow")
	case protocol.DecisionDeny:
		optionID = p.selectOption(false, "reject")
		if p.plan && d.Interrupt {
			for _, option := range p.options {
				if option.OptionID == "reject_and_exit_plan" {
					optionID = option.OptionID
					break
				}
			}
		}
	}
	if optionID == "" {
		return cancelledOutcome()
	}
	return map[string]any{
		"outcome": map[string]any{"outcome": "selected", "optionId": optionID},
	}
}

// selectOption maps a decision onto the CLI's own option ids: ACP names the
// semantics in kind, while the ids differ per CLI ("allow_once" vs "allow").
func (p *pending) selectOption(remember bool, want string) string {
	for _, option := range p.options {
		switch {
		case want == "allow" && remember && option.Kind == "allow_always":
			return option.OptionID
		case want == "allow" && !remember && option.Kind == "allow_once":
			return option.OptionID
		case want == "reject" && option.Kind == "reject_once" && option.OptionID != "reject_and_exit_plan":
			return option.OptionID
		}
	}
	for _, option := range p.options {
		switch {
		case want == "allow" && strings.HasPrefix(option.Kind, "allow"):
			return option.OptionID
		case want == "reject" && strings.HasPrefix(option.Kind, "reject") && option.OptionID != "reject_and_exit_plan":
			return option.OptionID
		}
	}
	return ""
}

func cancelledOutcome() map[string]any {
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

// permissionSuggestions offers the CLI's "always allow" choice as the thing a
// remember decision selects. Both CLIs scope it to the current session.
func permissionSuggestions(options []permissionOption) []protocol.PermissionSuggestion {
	suggestions := []protocol.PermissionSuggestion{}
	for _, option := range options {
		if option.Kind != "allow_always" || option.OptionID == "" {
			continue
		}
		name := option.Name
		if name == "" {
			name = option.OptionID
		}
		suggestions = append(suggestions, protocol.PermissionSuggestion{
			Rule: name, Scope: protocol.ScopeSession,
		})
	}
	return suggestions
}

func (s *session) onRequest(proc *process, method string, rpcID, params json.RawMessage) {
	switch method {
	case "session/request_permission":
		s.onRequestPermission(proc, rpcID, params)
	default:
		_ = proc.replyError(rpcID, -32601, "method not found: "+method)
	}
}

func (s *session) onRequestPermission(proc *process, rpcID, raw json.RawMessage) {
	s.Mu.Lock()
	loading, sessionID, running := s.loading, s.sessionID, !s.TurnStarted.IsZero()
	s.Mu.Unlock()
	var params permissionParams
	if loading || !running || json.Unmarshal(raw, &params) != nil || params.SessionID == "" || params.SessionID != sessionID {
		_ = proc.reply(rpcID, cancelledOutcome())
		return
	}

	requestID := "permission-" + strings.Trim(strings.TrimSpace(string(rpcID)), `"`)
	toolCallID := params.ToolCall.ToolCallID
	if toolCallID == "" {
		toolCallID = requestID
	}
	input := params.ToolCall.RawInput
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage(`{}`)
	}
	name := metaToolName(params.ToolCall.Meta)
	if name == "" {
		name = params.ToolCall.Title
	}
	if name == "" {
		name = "Tool permission"
	}
	request := protocol.InteractionRequest{
		RequestID: requestID,
		CreatedAt: time.Now().UTC(),
		Payload: protocol.PermissionPayload{
			PayloadKind: protocol.InteractionPermission,
			ToolUseID:   toolCallID,
			ToolName:    name,
			ToolKind:    toolKindFor(name, params.ToolCall.Kind),
			ToolInput:   input,
			Suggestions: permissionSuggestions(params.Options),
		},
	}

	plan := false
	if text := metaPlan(params.ToolCall.Meta); text != "" && strings.EqualFold(name, "ExitPlanMode") {
		plan = true
		request.Payload = protocol.PlanPayload{
			PayloadKind:  protocol.InteractionPlan,
			PlanMarkdown: text,
		}
	}

	item := &pending{request: request, rpcID: rpcID, plan: plan, options: params.Options}
	s.Mu.Lock()
	s.Pending[requestID] = item
	s.Mu.Unlock()
	s.Publish(protocol.InteractionRequested(s.ThreadID, request))
	s.SetState(protocol.StateWaitingInput)
}

func (s *session) Respond(ctx context.Context, requestID string, d protocol.InteractionDecision) error {
	interrupt := false
	err := s.Answer(requestID, d, func(proc *process, item *pending) error {
		if err := proc.reply(item.rpcID, item.result(d)); err != nil {
			return protocol.Errorf(protocol.CodeAgentUnavailable, "cannot answer %s: %v", s.profile.binName, err)
		}
		interrupt = d.Type == protocol.DecisionDeny && d.Interrupt
		return nil
	})
	if err == nil && interrupt {
		return s.Interrupt(ctx)
	}
	return err
}
