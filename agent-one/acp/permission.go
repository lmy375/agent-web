package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

type interactionPlan struct {
	toolCall  protocol.ToolCallPayload
	options   []permissionOption
	decisions map[string]protocol.InteractionDecision
}

func (s *session) answerInteraction(t *turn, request protocol.InteractionRequest) {
	plan, ok := interactionPlanFor(request)
	if !ok {
		s.respondInteraction(t, request.RequestID, protocol.InteractionDecision{
			Type:    protocol.DecisionDeny,
			Message: "agent-one ACP bridge cannot present this interaction to the client",
		})
		return
	}
	result, rpcErr := s.bridge.request(t.ctx, "session/request_permission", requestPermissionParams{
		SessionID: s.threadID,
		ToolCall:  plan.toolCall,
		Options:   plan.options,
	})
	if rpcErr != nil {
		return
	}
	decision := protocol.InteractionDecision{
		Type:      protocol.DecisionDeny,
		Message:   "cancelled",
		Interrupt: true,
	}
	var outcome requestPermissionResult
	if len(result) > 0 {
		if err := json.Unmarshal(result, &outcome); err != nil {
			log.Printf("agent-one acp: unreadable permission result: %v", err)
		}
	}
	if outcome.Outcome.Outcome == "selected" {
		if selected, found := plan.decisions[outcome.Outcome.OptionID]; found {
			decision = selected
		} else {
			decision = protocol.InteractionDecision{
				Type:    protocol.DecisionDeny,
				Message: "unknown permission option " + outcome.Outcome.OptionID,
			}
		}
	}
	select {
	case <-t.done:
		return
	default:
	}
	s.respondInteraction(t, request.RequestID, decision)
}

func (s *session) respondInteraction(t *turn, requestID string, decision protocol.InteractionDecision) {
	err := s.bridge.svc.Handle(t.ctx, s.threadID, protocol.ClientCommand{
		Type:      protocol.CmdInteractionResponse,
		RequestID: requestID,
		Decision:  decision,
	})
	if err == nil {
		return
	}
	var appErr *protocol.Error
	if errors.As(err, &appErr) && appErr.Code == protocol.CodeInteractionNotPending {
		return
	}
	log.Printf("agent-one acp: interaction response failed: %v", err)
}

func interactionPlanFor(request protocol.InteractionRequest) (interactionPlan, bool) {
	switch payload := request.Payload.(type) {
	case protocol.PermissionPayload:
		return permissionPlan(request, payload), true
	case protocol.PlanPayload:
		return planPlan(request, payload), true
	case protocol.QuestionPayload:
		return questionPlan(request, payload)
	}
	return interactionPlan{}, false
}

func permissionPlan(request protocol.InteractionRequest, payload protocol.PermissionPayload) interactionPlan {
	toolCallID := payload.ToolUseID
	if toolCallID == "" {
		toolCallID = request.RequestID
	}
	title := payload.ToolName
	if title == "" {
		title = "Permission request"
	}
	plan := interactionPlan{
		toolCall: protocol.ToolCallPayload{
			ToolCallID: toolCallID,
			Title:      &title,
			Kind:       protocol.ACPToolKind(payload.ToolKind),
			Status:     protocol.ToolCallPending,
			RawInput:   rawJSONObject(payload.ToolInput),
		},
		decisions: map[string]protocol.InteractionDecision{},
	}
	plan.options = append(plan.options, permissionOption{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"})
	plan.decisions["allow_once"] = protocol.InteractionDecision{Type: protocol.DecisionAllow}
	for i := range payload.Suggestions {
		suggestion := payload.Suggestions[i]
		optionID := fmt.Sprintf("allow_always_%d", i)
		name := "Allow always"
		if suggestion.Rule != "" {
			name = "Always allow: " + suggestion.Rule
		}
		plan.options = append(plan.options, permissionOption{OptionID: optionID, Name: name, Kind: "allow_always"})
		plan.decisions[optionID] = protocol.InteractionDecision{
			Type:     protocol.DecisionAllow,
			Remember: &suggestion,
		}
	}
	plan.options = append(plan.options, permissionOption{OptionID: "reject_once", Name: "Reject", Kind: "reject_once"})
	plan.decisions["reject_once"] = protocol.InteractionDecision{Type: protocol.DecisionDeny, Message: "denied by user"}
	return plan
}

func planPlan(request protocol.InteractionRequest, payload protocol.PlanPayload) interactionPlan {
	block := protocol.UpdateContent{Type: "text", Text: payload.PlanMarkdown}
	return interactionPlan{
		toolCall: protocol.ToolCallPayload{
			ToolCallID: request.RequestID,
			Title:      protocol.Ptr("Approve plan"),
			Kind:       "switch_mode",
			Status:     protocol.ToolCallPending,
			Content:    []protocol.ToolCallContent{{Type: "content", Content: &block}},
		},
		options: []permissionOption{
			{OptionID: "approve", Name: "Approve plan", Kind: "allow_once"},
			{OptionID: "reject", Name: "Reject plan", Kind: "reject_once"},
		},
		decisions: map[string]protocol.InteractionDecision{
			"approve": {Type: protocol.DecisionAllow},
			"reject":  {Type: protocol.DecisionDeny, Message: "plan rejected"},
		},
	}
}

func questionPlan(request protocol.InteractionRequest, payload protocol.QuestionPayload) (interactionPlan, bool) {
	if len(payload.Questions) != 1 {
		return interactionPlan{}, false
	}
	question := payload.Questions[0]
	if question.MultiSelect || len(question.Options) == 0 {
		return interactionPlan{}, false
	}
	var details strings.Builder
	details.WriteString(question.Prompt)
	for _, option := range question.Options {
		details.WriteString("\n- ")
		details.WriteString(option.Label)
		if option.Description != nil && *option.Description != "" {
			details.WriteString(": ")
			details.WriteString(*option.Description)
		}
	}
	block := protocol.UpdateContent{Type: "text", Text: details.String()}
	plan := interactionPlan{
		toolCall: protocol.ToolCallPayload{
			ToolCallID: request.RequestID,
			Title:      &question.Prompt,
			Kind:       "other",
			Status:     protocol.ToolCallPending,
			Content:    []protocol.ToolCallContent{{Type: "content", Content: &block}},
		},
		decisions: map[string]protocol.InteractionDecision{},
	}
	for i, option := range question.Options {
		optionID := fmt.Sprintf("option_%d", i)
		plan.options = append(plan.options, permissionOption{OptionID: optionID, Name: option.Label, Kind: "allow_once"})
		plan.decisions[optionID] = protocol.InteractionDecision{
			Type: protocol.DecisionAnswer,
			Answers: []protocol.QuestionAnswer{{
				QuestionID: question.ID,
				Answers:    []string{option.Label},
			}},
		}
	}
	plan.options = append(plan.options, permissionOption{OptionID: "cancel", Name: "Cancel", Kind: "reject_once"})
	plan.decisions["cancel"] = protocol.InteractionDecision{Type: protocol.DecisionDeny, Message: "question cancelled"}
	return plan, true
}
