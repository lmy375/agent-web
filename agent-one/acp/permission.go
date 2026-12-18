package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/lmy375/agent-web/agent-one"
)

type interactionPlan struct {
	toolCall  agentone.ToolCallUpdatePayload
	options   []permissionOption
	decisions map[string]agentone.InteractionDecision
}

func (s *session) answerInteraction(t *turn, request agentone.InteractionRequest) {
	plan, ok := interactionPlanFor(request)
	if !ok {
		s.respondInteraction(t, request.RequestID, agentone.InteractionDecision{
			Type:    agentone.DecisionDeny,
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
	decision := agentone.InteractionDecision{
		Type:      agentone.DecisionDeny,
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
			decision = agentone.InteractionDecision{
				Type:    agentone.DecisionDeny,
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

func (s *session) respondInteraction(t *turn, requestID string, decision agentone.InteractionDecision) {
	err := s.bridge.svc.Handle(t.ctx, s.threadID, agentone.ClientCommand{
		Type:      agentone.CmdInteractionResponse,
		RequestID: requestID,
		Decision:  decision,
	})
	if err == nil {
		return
	}
	var appErr *agentone.Error
	if errors.As(err, &appErr) && appErr.Code == agentone.CodeInteractionNotPending {
		return
	}
	log.Printf("agent-one acp: interaction response failed: %v", err)
}

func interactionPlanFor(request agentone.InteractionRequest) (interactionPlan, bool) {
	switch payload := request.Payload.(type) {
	case agentone.PermissionPayload:
		return permissionPlan(request, payload), true
	case agentone.PlanPayload:
		return planPlan(request, payload), true
	case agentone.QuestionPayload:
		return questionPlan(request, payload)
	}
	return interactionPlan{}, false
}

func permissionPlan(request agentone.InteractionRequest, payload agentone.PermissionPayload) interactionPlan {
	toolCallID := payload.ToolUseID
	if toolCallID == "" {
		toolCallID = request.RequestID
	}
	title := payload.ToolName
	if title == "" {
		title = "Permission request"
	}
	plan := interactionPlan{
		toolCall: agentone.ToolCallUpdatePayload{
			ToolCallID: toolCallID,
			Title:      &title,
			Kind:       agentone.ACPToolKind(payload.ToolKind),
			Status:     agentone.ToolCallPending,
			RawInput:   rawJSONObject(payload.ToolInput),
		},
		decisions: map[string]agentone.InteractionDecision{},
	}
	plan.options = append(plan.options, permissionOption{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"})
	plan.decisions["allow_once"] = agentone.InteractionDecision{Type: agentone.DecisionAllow}
	for i := range payload.Suggestions {
		suggestion := payload.Suggestions[i]
		optionID := fmt.Sprintf("allow_always_%d", i)
		name := "Allow always"
		if suggestion.Rule != "" {
			name = "Always allow: " + suggestion.Rule
		}
		plan.options = append(plan.options, permissionOption{OptionID: optionID, Name: name, Kind: "allow_always"})
		plan.decisions[optionID] = agentone.InteractionDecision{
			Type:     agentone.DecisionAllow,
			Remember: &suggestion,
		}
	}
	plan.options = append(plan.options, permissionOption{OptionID: "reject_once", Name: "Reject", Kind: "reject_once"})
	plan.decisions["reject_once"] = agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "denied by user"}
	return plan
}

func planPlan(request agentone.InteractionRequest, payload agentone.PlanPayload) interactionPlan {
	block := agentone.UpdateContent{Type: "text", Text: payload.PlanMarkdown}
	return interactionPlan{
		toolCall: agentone.ToolCallUpdatePayload{
			ToolCallID: request.RequestID,
			Title:      agentone.Ptr("Approve plan"),
			Kind:       "switch_mode",
			Status:     agentone.ToolCallPending,
			Content:    []agentone.ToolCallContent{{Type: "content", Content: &block}},
		},
		options: []permissionOption{
			{OptionID: "approve", Name: "Approve plan", Kind: "allow_once"},
			{OptionID: "reject", Name: "Reject plan", Kind: "reject_once"},
		},
		decisions: map[string]agentone.InteractionDecision{
			"approve": {Type: agentone.DecisionAllow},
			"reject":  {Type: agentone.DecisionDeny, Message: "plan rejected"},
		},
	}
}

func questionPlan(request agentone.InteractionRequest, payload agentone.QuestionPayload) (interactionPlan, bool) {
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
	block := agentone.UpdateContent{Type: "text", Text: details.String()}
	plan := interactionPlan{
		toolCall: agentone.ToolCallUpdatePayload{
			ToolCallID: request.RequestID,
			Title:      &question.Prompt,
			Kind:       "other",
			Status:     agentone.ToolCallPending,
			Content:    []agentone.ToolCallContent{{Type: "content", Content: &block}},
		},
		decisions: map[string]agentone.InteractionDecision{},
	}
	for i, option := range question.Options {
		optionID := fmt.Sprintf("option_%d", i)
		plan.options = append(plan.options, permissionOption{OptionID: optionID, Name: option.Label, Kind: "allow_once"})
		plan.decisions[optionID] = agentone.InteractionDecision{
			Type: agentone.DecisionAnswer,
			Answers: []agentone.QuestionAnswer{{
				QuestionID: question.ID,
				Answers:    []string{option.Label},
			}},
		}
	}
	plan.options = append(plan.options, permissionOption{OptionID: "cancel", Name: "Cancel", Kind: "reject_once"})
	plan.decisions["cancel"] = agentone.InteractionDecision{Type: agentone.DecisionDeny, Message: "question cancelled"}
	return plan, true
}
