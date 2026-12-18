package dsh

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// sessionEvent is the durable event envelope carried by session.event
// notifications and stored (minus the envelope) one per line in the session
// log.
type sessionEvent struct {
	Type string          `json:"type"`
	Seq  int             `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

// contentPart is one durable content block: text, reasoning, a tool call or an
// attachment-bearing block this build renders as a placeholder.
type contentPart struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type userMessageData struct {
	ID      string        `json:"id"`
	Content []contentPart `json:"content"`
	Source  struct {
		Kind string `json:"kind"`
	} `json:"source"`
}

type assistantMessageData struct {
	Message struct {
		ID      string        `json:"id"`
		Content []contentPart `json:"content"`
	} `json:"message"`
	Usage *tokenUsage `json:"usage"`
}

type toolCallData struct {
	CallID    string `json:"callId"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type toolResultData struct {
	Message struct {
		ID         string        `json:"id"`
		ToolCallID string        `json:"toolCallId"`
		Content    []contentPart `json:"content"`
		IsError    bool          `json:"isError"`
	} `json:"message"`
	Error *struct {
		Name   string `json:"name"`
		Code   string `json:"code"`
		Reason string `json:"reason"`
	} `json:"error"`
}

// tokenUsage is dsh's per-call accounting. Input counts exclude cache tokens,
// so the four counts are disjoint and add up to totalTokens.
type tokenUsage struct {
	InputTokens      int  `json:"inputTokens"`
	OutputTokens     int  `json:"outputTokens"`
	TotalTokens      int  `json:"totalTokens"`
	CacheReadTokens  int  `json:"cacheReadTokens"`
	CacheWriteTokens int  `json:"cacheWriteTokens"`
	ReasoningTokens  *int `json:"reasoningTokens"`
}

func (u tokenUsage) protocol() protocol.Usage {
	out := protocol.Usage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
	if u.ReasoningTokens != nil && *u.ReasoningTokens > 0 {
		value := *u.ReasoningTokens
		out.ReasoningTokens = &value
	}
	return out
}

func (u tokenUsage) contextTokens() int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

type failure struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
}

type turnEndData struct {
	Turn   int `json:"turn"`
	Reason struct {
		Kind  string   `json:"kind"`
		Error *failure `json:"error"`
	} `json:"reason"`
}

type requestContextData struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	ContextWindow int    `json:"contextWindow"`
}

type compactionSummaryData struct {
	SourceCommandID    string `json:"sourceCommandId"`
	ShadowedTokenCount int    `json:"shadowedTokenCount"`
}

type retryData struct {
	Retry      int     `json:"retry"`
	MaxRetries *int    `json:"maxRetries"`
	DelayMs    int     `json:"delayMs"`
	Failure    failure `json:"failure"`
}

func eventTime(ev sessionEvent) time.Time {
	if ev.Time > 0 {
		return time.UnixMilli(ev.Time).UTC()
	}
	return time.Now().UTC()
}

// toolKinds maps dsh's built-in tool names to rendering categories.
var toolKinds = map[string]protocol.ToolKind{
	"bash": protocol.ToolShell, "pwsh": protocol.ToolShell, "run_code": protocol.ToolShell,
	"terminal_open": protocol.ToolShell, "terminal_send": protocol.ToolShell,
	"terminal_read": protocol.ToolShell, "terminal_close": protocol.ToolShell,
	"terminal_signal": protocol.ToolShell, "terminal_list": protocol.ToolShell,
	"edit": protocol.ToolFileEdit, "apply_patch": protocol.ToolFileEdit, "str_replace_editor": protocol.ToolFileEdit,
	"write": protocol.ToolFileWrite,
	"read":  protocol.ToolFileRead, "read_image": protocol.ToolFileRead, "glob": protocol.ToolFileRead,
	"grep": protocol.ToolSearch, "lsp": protocol.ToolSearch, "session_search": protocol.ToolSearch,
	"todo_write": protocol.ToolTodo,
	"subagent":   protocol.ToolSubagent, "subagent_oar": protocol.ToolSubagent, "workflow": protocol.ToolSubagent,
	"send_message": protocol.ToolSubagent, "list_agents": protocol.ToolSubagent, "wait_agent": protocol.ToolSubagent,
	"interrupt_agent": protocol.ToolSubagent, "list_subagent_models": protocol.ToolSubagent,
	"team_task_create": protocol.ToolSubagent, "team_task_get": protocol.ToolSubagent,
	"team_task_list": protocol.ToolSubagent, "team_task_update": protocol.ToolSubagent,
	"web_search": protocol.ToolWeb, "web_fetch": protocol.ToolWeb,
	"list_mcp_resources": protocol.ToolMCP, "list_mcp_resource_templates": protocol.ToolMCP, "read_mcp_resource": protocol.ToolMCP,
}

func toolKind(name string) protocol.ToolKind {
	if strings.HasPrefix(name, "mcp__") {
		return protocol.ToolMCP
	}
	if kind, ok := toolKinds[name]; ok {
		return kind
	}
	return protocol.ToolOther
}

// rawInput turns a tool call's raw argument string into valid JSON; a model
// that produced malformed JSON still gets a renderable input object.
func rawInput(arguments string) json.RawMessage {
	trimmed := strings.TrimSpace(arguments)
	if trimmed == "" {
		return json.RawMessage("{}")
	}
	if json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	encoded, err := json.Marshal(map[string]string{"raw": arguments})
	if err != nil {
		return json.RawMessage("{}")
	}
	return encoded
}

// assistantBlocks drops the empty reasoning blocks dsh records for models that
// stream no thought, so the transcript does not fill with blank thinking rows.
func assistantBlocks(parts []contentPart) []protocol.ContentBlock {
	out := make([]protocol.ContentBlock, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text":
			if part.Text != "" {
				out = append(out, protocol.Text(part.Text))
			}
		case "reasoning":
			if part.Text != "" {
				out = append(out, protocol.Thinking(part.Text))
			}
		case "tool-call":
			out = append(out, protocol.ToolUseBlock{
				Type: "tool_use", ID: part.ID, Name: part.Name,
				ToolKind: toolKind(part.Name), Input: rawInput(part.Arguments),
			})
		default:
			if part.Type != "" {
				out = append(out, protocol.Text("["+part.Type+"]"))
			}
		}
	}
	return out
}

func userBlocks(parts []contentPart) []protocol.UserBlock {
	out := make([]protocol.UserBlock, 0, len(parts))
	for _, part := range parts {
		if part.Type == "text" && part.Text != "" {
			out = append(out, protocol.Text(part.Text))
		}
	}
	return out
}

func resultBlocks(parts []contentPart) []protocol.ContentBlock {
	out := make([]protocol.ContentBlock, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text":
			if part.Text != "" {
				out = append(out, protocol.Text(part.Text))
			}
		default:
			if part.Type != "" {
				out = append(out, protocol.Text("["+part.Type+"]"))
			}
		}
	}
	return out
}

// classify reads a provider failure so the client can render and retry by code
// rather than by reading the message. The machine code is tried first; the
// message heuristics cover failures that arrive without one.
func classify(code, message string, status int) protocol.StreamErrorCode {
	upper := strings.ToUpper(code)
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(upper, "RATE") || strings.Contains(upper, "OVERLOAD") || strings.Contains(upper, "BUSY") || status == 429 || status == 529:
		return protocol.ErrRateLimited
	case strings.Contains(upper, "CONTEXT") || strings.Contains(upper, "TOKEN_LIMIT") || strings.Contains(upper, "MAX_TOKENS"):
		return protocol.ErrContextOverflow
	case strings.Contains(upper, "AUTH") || strings.Contains(upper, "CREDENTIAL") || strings.Contains(upper, "API_KEY") ||
		strings.Contains(upper, "UNAUTHORIZED") || strings.Contains(upper, "FORBIDDEN") ||
		strings.Contains(upper, "QUOTA") || strings.Contains(upper, "BALANCE") || status == 401 || status == 403:
		return protocol.ErrCredential
	case strings.Contains(lower, "rate limit"), strings.Contains(lower, "rate_limit"), strings.Contains(lower, "429"), strings.Contains(lower, "overloaded"):
		return protocol.ErrRateLimited
	case strings.Contains(lower, "context"), strings.Contains(lower, "too long"), strings.Contains(lower, "exceeds"), strings.Contains(lower, "max_tokens"):
		return protocol.ErrContextOverflow
	case strings.Contains(lower, "401"), strings.Contains(lower, "unauthorized"), strings.Contains(lower, "api key"), strings.Contains(lower, "credential"), strings.Contains(lower, "authenticat"):
		return protocol.ErrCredential
	}
	return protocol.ErrOther
}

// --- interactions ---

type askOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type askIntent struct {
	Kind    string `json:"kind"`
	Approve string `json:"approve"`
	CallID  string `json:"callId"`
}

type askQuestion struct {
	ID          string      `json:"id"`
	Question    string      `json:"question"`
	Detail      string      `json:"detail"`
	Header      string      `json:"header"`
	Options     []askOption `json:"options"`
	MultiSelect bool        `json:"multiSelect"`
	Intent      *askIntent  `json:"intent"`
}

// planReview reports whether the question batch is dsh's plan-mode exit
// review, which the protocol renders as a plan card.
func planReview(questions []askQuestion) (askQuestion, bool) {
	if len(questions) != 1 || questions[0].Intent == nil || questions[0].Intent.Kind != "plan-review" {
		return askQuestion{}, false
	}
	return questions[0], true
}

func planPayload(q askQuestion) protocol.PlanPayload {
	text := q.Detail
	if text == "" {
		text = q.Question
	}
	return protocol.PlanPayload{PayloadKind: protocol.InteractionPlan, PlanMarkdown: text}
}

func questionPayload(questions []askQuestion) protocol.QuestionPayload {
	out := make([]protocol.Question, 0, len(questions))
	for _, q := range questions {
		prompt := q.Question
		if q.Detail != "" {
			if prompt != "" {
				prompt += "\n\n" + q.Detail
			} else {
				prompt = q.Detail
			}
		}
		options := make([]protocol.QuestionOption, 0, len(q.Options))
		for _, o := range q.Options {
			option := protocol.QuestionOption{Label: o.Label}
			if o.Description != "" {
				option.Description = protocol.Ptr(o.Description)
			}
			options = append(options, option)
		}
		out = append(out, protocol.Question{
			ID: q.ID, Prompt: prompt, Options: options, MultiSelect: q.MultiSelect,
		})
	}
	return protocol.QuestionPayload{PayloadKind: protocol.InteractionQuestion, Questions: out}
}

// pending is one server-to-client request the owner has not answered yet.
type pending struct {
	request      protocol.InteractionRequest
	rpcID        json.RawMessage
	kind         string // approval, question or plan
	questions    []askQuestion
	approveLabel string
}

// result is the JSON-RPC result dsh expects for the owner's decision.
func (p *pending) result(d protocol.InteractionDecision) any {
	switch p.kind {
	case "approval":
		outcome := "cancelled"
		switch d.Type {
		case protocol.DecisionAllow:
			outcome = "allowed-once"
		case protocol.DecisionDeny:
			outcome = "rejected"
		}
		return map[string]any{"outcome": outcome}
	case "plan":
		q := p.questions[0]
		approve := p.approveLabel
		if approve == "" {
			approve = "Approve"
		}
		id := q.ID
		if id == "" {
			id = "plan-review"
		}
		selected := []string{approve}
		item := map[string]any{"id": id, "selected": selected}
		if d.Type != protocol.DecisionAllow {
			keep := ""
			for _, option := range q.Options {
				if option.Label != approve {
					keep = option.Label
					break
				}
			}
			selected = []string{}
			if keep != "" {
				selected = append(selected, keep)
			}
			item["selected"] = selected
			if message := strings.TrimSpace(d.Message); message != "" {
				item["custom"] = message
			}
		}
		return map[string]any{"answers": []map[string]any{item}}
	case "question":
		if d.Type != protocol.DecisionAnswer {
			return map[string]any{"cancelled": true}
		}
		return map[string]any{"answers": questionAnswers(p.questions, d)}
	}
	return map[string]any{"cancelled": true}
}

// questionAnswers returns one answer item per question. The client sends
// picked option labels and free text in the same list, so labels that name an
// offered option become selected and the rest become custom text.
func questionAnswers(questions []askQuestion, d protocol.InteractionDecision) []map[string]any {
	answers := map[string]protocol.QuestionAnswer{}
	for _, answer := range d.Answers {
		answers[answer.QuestionID] = answer
	}
	out := make([]map[string]any, 0, len(questions))
	for _, q := range questions {
		offered := map[string]bool{}
		for _, option := range q.Options {
			offered[option.Label] = true
		}
		answer := answers[q.ID]
		selected := make([]string, 0, len(answer.Answers))
		custom := make([]string, 0, len(answer.Answers))
		for _, text := range answer.Answers {
			switch {
			case offered[text]:
				selected = append(selected, text)
			case strings.TrimSpace(text) != "":
				custom = append(custom, text)
			}
		}
		item := map[string]any{"id": q.ID, "selected": selected}
		if len(custom) > 0 {
			item["custom"] = strings.Join(custom, "\n")
		}
		out = append(out, item)
	}
	return out
}
