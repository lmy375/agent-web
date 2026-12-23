package acpclient

import (
	"encoding/json"
	"strings"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// The ACP conversation's wire shapes. Only the fields this adapter reads are
// declared; the CLIs add optional fields freely.

type acpSessionResult struct {
	SessionID string `json:"sessionId"`
	Models    struct {
		CurrentModelID  string     `json:"currentModelId"`
		AvailableModels []acpModel `json:"availableModels"`
	} `json:"models"`
	Modes struct {
		CurrentModeID  string    `json:"currentModeId"`
		AvailableModes []acpMode `json:"availableModes"`
	} `json:"modes"`
	ConfigOptions []acpConfigOption `json:"configOptions"`
}

type acpModel struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type acpMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type acpConfigOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue json.RawMessage `json:"currentValue"`
	Options      json.RawMessage `json:"options"`
}

type acpChoice struct {
	Value       string      `json:"value"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Options     []acpChoice `json:"options"`
}

type acpPlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

type acpCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input"`
}

// sessionUpdate is one session/update's update object. Which fields carry
// data depends on SessionUpdate.
type sessionUpdate struct {
	SessionUpdate  string                     `json:"sessionUpdate"`
	MessageID      string                     `json:"messageId"`
	Content        json.RawMessage            `json:"content"`
	ToolCallID     string                     `json:"toolCallId"`
	Title          string                     `json:"title"`
	Kind           string                     `json:"kind"`
	Status         string                     `json:"status"`
	RawInput       json.RawMessage            `json:"rawInput"`
	RawOutput      json.RawMessage            `json:"rawOutput"`
	Entries        []acpPlanEntry             `json:"entries"`
	CurrentModeID  string                     `json:"currentModeId"`
	CurrentModelID string                     `json:"currentModelId"`
	ConfigOptions  []acpConfigOption          `json:"configOptions"`
	Meta           map[string]json.RawMessage `json:"_meta"`
}

type acpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type acpToolContent struct {
	Type    string `json:"type"`
	Content *struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Data     string `json:"data"`
		MimeType string `json:"mimeType"`
	} `json:"content"`
	Path       string  `json:"path"`
	OldText    *string `json:"oldText"`
	NewText    string  `json:"newText"`
	TerminalID string  `json:"terminalId"`
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type permissionParams struct {
	SessionID string `json:"sessionId"`
	ToolCall  struct {
		ToolCallID string                     `json:"toolCallId"`
		Title      string                     `json:"title"`
		Kind       string                     `json:"kind"`
		RawInput   json.RawMessage            `json:"rawInput"`
		Meta       map[string]json.RawMessage `json:"_meta"`
	} `json:"toolCall"`
	Options []permissionOption `json:"options"`
}

func initializeParams() map[string]any {
	// No client capabilities are declared: the CLIs execute their own tools
	// and the adapter does not serve fs, terminal or elicitation methods.
	return map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "agent-web", "version": "1"},
	}
}

// promptBlocks turns the owner's text and images into ACP prompt content
// blocks. Doubao's capability limit of zero images keeps them out of here.
func promptBlocks(cmd protocol.ClientCommand) []map[string]any {
	blocks := make([]map[string]any, 0, len(cmd.Images)+1)
	for _, image := range cmd.Images {
		blocks = append(blocks, map[string]any{
			"type": "image", "data": image.DataBase64, "mimeType": image.MediaType,
		})
	}
	if cmd.Text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": cmd.Text})
	}
	return blocks
}

// sessionSnapshot is the current value of every knob the CLI reported when
// the session opened, so applying stored options only sends what differs.
type sessionSnapshot struct {
	model   string
	mode    string
	configs map[string]string
}

func snapshotFrom(result acpSessionResult) sessionSnapshot {
	snap := sessionSnapshot{configs: map[string]string{}}
	for _, opt := range result.ConfigOptions {
		if value, ok := rawString(opt.CurrentValue); ok {
			snap.configs[opt.ID] = value
		}
	}
	snap.model = result.Models.CurrentModelID
	if snap.model == "" {
		snap.model = snap.configs["model"]
	}
	snap.mode = result.Modes.CurrentModeID
	if snap.mode == "" {
		snap.mode = snap.configs["mode"]
	}
	return snap
}

func rawString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func optString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// modelSection reads the model picker data. Doubao and CodeBuddy both expose
// a models block; the configOptions model select is a fallback.
func modelSection(result acpSessionResult) (string, []protocol.ModelOption) {
	models := make([]protocol.ModelOption, 0, len(result.Models.AvailableModels))
	for _, m := range result.Models.AvailableModels {
		if m.ModelID == "" {
			continue
		}
		label := m.Name
		if label == "" {
			label = m.ModelID
		}
		models = append(models, protocol.ModelOption{
			ID: m.ModelID, Label: label, Description: optString(m.Description),
		})
	}
	current := result.Models.CurrentModelID
	if opt := findConfigOption(result.ConfigOptions, "model", "model"); opt != nil {
		if len(models) == 0 {
			for _, choice := range configChoices(opt.Options) {
				models = append(models, protocol.ModelOption{
					ID: choice.Value, Label: choice.Label, Description: choice.Description,
				})
			}
		}
		if current == "" {
			current, _ = rawString(opt.CurrentValue)
		}
	}
	return current, models
}

// modeSection reads the permission-mode picker data from the ACP modes block,
// falling back to a configOption named mode.
func modeSection(result acpSessionResult) (string, []protocol.OptionChoice) {
	choices := make([]protocol.OptionChoice, 0, len(result.Modes.AvailableModes))
	for _, m := range result.Modes.AvailableModes {
		if m.ID == "" {
			continue
		}
		label := m.Name
		if label == "" {
			label = m.ID
		}
		choices = append(choices, protocol.OptionChoice{
			Value: m.ID, Label: label, Description: optString(m.Description),
		})
	}
	current := result.Modes.CurrentModeID
	if opt := findConfigOption(result.ConfigOptions, "mode", ""); opt != nil {
		if len(choices) == 0 {
			choices = configChoices(opt.Options)
		}
		if current == "" {
			current, _ = rawString(opt.CurrentValue)
		}
	}
	return current, choices
}

// reasoningOption locates the thinking-effort select. Doubao calls the config
// option "effort" and CodeBuddy "thought_level"; both mark it with category
// thought_level.
func reasoningOption(options []acpConfigOption) *acpConfigOption {
	for i := range options {
		if options[i].Category == "thought_level" {
			return &options[i]
		}
	}
	for i := range options {
		switch options[i].ID {
		case "effort", "thought_level", "reasoning_effort":
			return &options[i]
		}
	}
	return nil
}

func findConfigOption(options []acpConfigOption, id, category string) *acpConfigOption {
	for i := range options {
		if options[i].ID == id || (category != "" && options[i].Category == category) {
			return &options[i]
		}
	}
	return nil
}

func configChoices(raw json.RawMessage) []protocol.OptionChoice {
	var items []acpChoice
	if len(raw) == 0 || json.Unmarshal(raw, &items) != nil {
		return nil
	}
	out := make([]protocol.OptionChoice, 0, len(items))
	var collect func(items []acpChoice)
	collect = func(items []acpChoice) {
		for _, item := range items {
			if len(item.Options) > 0 {
				collect(item.Options)
				continue
			}
			if item.Value == "" {
				continue
			}
			label := item.Name
			if label == "" {
				label = item.Value
			}
			out = append(out, protocol.OptionChoice{
				Value: item.Value, Label: label, Description: optString(item.Description),
			})
		}
	}
	collect(items)
	return out
}

// namedToolKinds maps the tool names CodeBuddy and Doubao put in their
// permission metadata and tool_call titles onto the detailed categories.
var namedToolKinds = map[string]protocol.ToolKind{
	"bash":            protocol.ToolShell,
	"shell":           protocol.ToolShell,
	"edit":            protocol.ToolFileEdit,
	"multiedit":       protocol.ToolFileEdit,
	"notebookedit":    protocol.ToolFileEdit,
	"write":           protocol.ToolFileWrite,
	"read":            protocol.ToolFileRead,
	"glob":            protocol.ToolFileRead,
	"ls":              protocol.ToolFileRead,
	"grep":            protocol.ToolSearch,
	"websearch":       protocol.ToolWeb,
	"webfetch":        protocol.ToolWeb,
	"task":            protocol.ToolSubagent,
	"agent":           protocol.ToolSubagent,
	"todowrite":       protocol.ToolTodo,
	"update_plan":     protocol.ToolTodo,
	"askuserquestion": protocol.ToolOther,
	"exitplanmode":    protocol.ToolOther,
}

// toolKindFor prefers the tool's own name (more specific) and falls back to
// the ACP kind enum, which Doubao fills even when the title is only prose.
func toolKindFor(name, acpKind string) protocol.ToolKind {
	lower := strings.ToLower(name)
	if kind, ok := namedToolKinds[lower]; ok {
		return kind
	}
	if strings.HasPrefix(lower, "mcp__") {
		return protocol.ToolMCP
	}
	// Doubao reports Bash calls with ACP kind "read"; its title is the only
	// clue that the tool ran a shell command.
	for _, marker := range []string{
		"bash", "shell", "command", "terminal", "命令", "终端",
		"执行", "运行", "输出", "创建", "删除", "移动", "复制", "安装", "构建", "进程",
	} {
		if strings.Contains(lower, marker) {
			return protocol.ToolShell
		}
	}
	switch acpKind {
	case "read":
		return protocol.ToolFileRead
	case "edit", "delete", "move":
		return protocol.ToolFileEdit
	case "search":
		return protocol.ToolSearch
	case "execute":
		return protocol.ToolShell
	case "fetch":
		return protocol.ToolWeb
	default:
		return protocol.ToolOther
	}
}

func acpKindFor(kind string) protocol.ToolKind {
	return toolKindFor("", kind)
}

func metaToolName(meta map[string]json.RawMessage) string {
	raw, ok := meta["codebuddy.ai/toolName"]
	if !ok {
		return ""
	}
	name, _ := rawString(raw)
	return name
}

// metaPlan reads the plan markdown CodeBuddy attaches to ExitPlanMode: the
// permission request carries it under codebuddy.ai/plan.
func metaPlan(meta map[string]json.RawMessage) string {
	for _, key := range []string{"codebuddy.ai/plan", "codebuddy.ai/planContent"} {
		raw, ok := meta[key]
		if !ok {
			continue
		}
		if text, ok := rawString(raw); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// toolResultBlocks converts ACP tool_call_update content items into the
// protocol's terminal content blocks, falling back to rawOutput.
func toolResultBlocks(content []acpToolContent, rawOutput json.RawMessage) []protocol.ContentBlock {
	out := make([]protocol.ContentBlock, 0, len(content))
	for _, item := range content {
		switch item.Type {
		case "content":
			if item.Content == nil {
				continue
			}
			switch item.Content.Type {
			case "text":
				if item.Content.Text != "" {
					out = append(out, protocol.Text(item.Content.Text))
				}
			case "image":
				image := protocol.ImageBlock{Type: "image", MediaType: item.Content.MimeType, DataBase64: item.Content.Data}
				if image.Valid() {
					out = append(out, image)
				}
			}
		case "diff":
			text := item.NewText
			if text == "" && item.OldText != nil {
				text = *item.OldText
			}
			if text != "" {
				out = append(out, protocol.Text(text))
			}
		}
	}
	if len(out) == 0 && len(rawOutput) > 0 && string(rawOutput) != "null" {
		var text string
		if json.Unmarshal(rawOutput, &text) == nil {
			if text != "" {
				out = append(out, protocol.Text(text))
			}
		} else {
			out = append(out, protocol.Text(string(rawOutput)))
		}
	}
	return out
}

// planInput is the TodoWrite-shaped input the timeline renders for an ACP
// plan update.
func planInput(entries []acpPlanEntry) json.RawMessage {
	type todo struct {
		Content  string `json:"content"`
		Status   string `json:"status"`
		Priority string `json:"priority,omitempty"`
	}
	todos := make([]todo, 0, len(entries))
	for _, entry := range entries {
		todos = append(todos, todo{Content: entry.Content, Status: entry.Status, Priority: entry.Priority})
	}
	raw, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		return json.RawMessage(`{"todos":[]}`)
	}
	return raw
}
