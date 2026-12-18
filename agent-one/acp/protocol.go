// Package acp exposes an agent-one service over the Agent Client Protocol:
// JSON-RPC 2.0 on stdio, so any ACP client can create sessions, stream turns
// and answer permission requests without knowing any harness.
package acp

import (
	"encoding/json"
	"strings"

	"github.com/lmy375/agent-web/agent-one"
)

const protocolVersion = 1

const (
	codeParseError       = -32700
	codeInvalidRequest   = -32600
	codeMethodNotFound   = -32601
	codeInvalidParams    = -32602
	codeInternalError    = -32603
	codeAuthRequired     = -32000
	codeResourceNotFound = -32002
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type rpcResponse struct {
	Result json.RawMessage
	Error  *rpcError
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeParams struct {
	ProtocolVersion    int             `json:"protocolVersion"`
	ClientCapabilities json.RawMessage `json:"clientCapabilities"`
	ClientInfo         *implementation `json:"clientInfo"`
}

type promptCapabilities struct {
	Image           bool `json:"image"`
	Audio           bool `json:"audio"`
	EmbeddedContext bool `json:"embeddedContext"`
}

type sessionCapabilities struct {
	List   *struct{} `json:"list,omitempty"`
	Resume *struct{} `json:"resume,omitempty"`
}

type agentCapabilities struct {
	LoadSession         bool                `json:"loadSession"`
	PromptCapabilities  promptCapabilities  `json:"promptCapabilities"`
	SessionCapabilities sessionCapabilities `json:"sessionCapabilities"`
}

type initializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities agentCapabilities `json:"agentCapabilities"`
	AgentInfo         implementation    `json:"agentInfo"`
	AuthMethods       []json.RawMessage `json:"authMethods"`
}

type contentBlock struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	Data     string            `json:"data,omitempty"`
	MimeType string            `json:"mimeType,omitempty"`
	URI      string            `json:"uri,omitempty"`
	Name     string            `json:"name,omitempty"`
	Resource *resourceContents `json:"resource,omitempty"`
}

type resourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

type toolCallContent struct {
	Type       string        `json:"type"`
	Content    *contentBlock `json:"content,omitempty"`
	Path       string        `json:"path,omitempty"`
	OldText    *string       `json:"oldText,omitempty"`
	NewText    string        `json:"newText,omitempty"`
	TerminalID string        `json:"terminalId,omitempty"`
}

type toolCall struct {
	ToolCallID string            `json:"toolCallId"`
	Title      string            `json:"title"`
	Kind       string            `json:"kind,omitempty"`
	Status     string            `json:"status,omitempty"`
	Content    []toolCallContent `json:"content,omitempty"`
	RawInput   json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage   `json:"rawOutput,omitempty"`
}

type toolCallUpdate struct {
	ToolCallID string            `json:"toolCallId"`
	Title      string            `json:"title,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Status     string            `json:"status,omitempty"`
	Content    []toolCallContent `json:"content,omitempty"`
	RawInput   json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage   `json:"rawOutput,omitempty"`
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type requestPermissionParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  toolCallUpdate     `json:"toolCall"`
	Options   []permissionOption `json:"options"`
}

type permissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

type requestPermissionResult struct {
	Outcome permissionOutcome `json:"outcome"`
}

type configOptionValue struct {
	Value       string  `json:"value"`
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
}

type configOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  *string             `json:"description,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type"`
	CurrentValue string              `json:"currentValue"`
	Options      []configOptionValue `json:"options"`
}

type newSessionParams struct {
	Cwd        string            `json:"cwd"`
	McpServers []json.RawMessage `json:"mcpServers"`
	Meta       json.RawMessage   `json:"_meta"`
}

type newSessionMeta struct {
	Agent    string                  `json:"agent"`
	Options  *agentone.ThreadOptions `json:"options"`
	AgentOne *newSessionMeta         `json:"agent-one"`
}

type newSessionResult struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []configOption `json:"configOptions,omitempty"`
}

type loadSessionParams struct {
	SessionID  string            `json:"sessionId"`
	Cwd        string            `json:"cwd"`
	McpServers []json.RawMessage `json:"mcpServers"`
}

type loadSessionResult struct {
	ConfigOptions []configOption `json:"configOptions,omitempty"`
}

type resumeSessionParams struct {
	SessionID  string            `json:"sessionId"`
	Cwd        string            `json:"cwd"`
	McpServers []json.RawMessage `json:"mcpServers"`
}

type listSessionsParams struct {
	Cursor string  `json:"cursor"`
	Cwd    *string `json:"cwd"`
}

type sessionInfo struct {
	SessionID string  `json:"sessionId"`
	Cwd       string  `json:"cwd"`
	Title     *string `json:"title"`
	UpdatedAt string  `json:"updatedAt,omitempty"`
}

type listSessionsResult struct {
	NextCursor *string       `json:"nextCursor,omitempty"`
	Sessions   []sessionInfo `json:"sessions"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type promptResult struct {
	StopReason string `json:"stopReason"`
}

type setConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type setConfigOptionResult struct {
	ConfigOptions []configOption `json:"configOptions"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type availableCommandInput struct {
	Hint string `json:"hint"`
}

type availableCommand struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Input       *availableCommandInput `json:"input,omitempty"`
}

// Session update variants sent as session/update notifications.

type sessionUpdate interface{ sessionUpdateKind() string }

type updateNotification struct {
	SessionID string        `json:"sessionId"`
	Update    sessionUpdate `json:"update"`
}

type userMessageChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"`
	Content       contentBlock `json:"content"`
}

func (userMessageChunkUpdate) sessionUpdateKind() string { return "user_message_chunk" }

type agentMessageChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"`
	Content       contentBlock `json:"content"`
}

func (agentMessageChunkUpdate) sessionUpdateKind() string { return "agent_message_chunk" }

type agentThoughtChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"`
	Content       contentBlock `json:"content"`
}

func (agentThoughtChunkUpdate) sessionUpdateKind() string { return "agent_thought_chunk" }

type toolCallUpdateNotification struct {
	SessionUpdate string            `json:"sessionUpdate"`
	ToolCallID    string            `json:"toolCallId"`
	Title         string            `json:"title,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	Status        string            `json:"status,omitempty"`
	Content       []toolCallContent `json:"content,omitempty"`
	RawInput      json.RawMessage   `json:"rawInput,omitempty"`
}

func (toolCallUpdateNotification) sessionUpdateKind() string { return "tool_call_update" }

type toolCallNotification struct {
	SessionUpdate string            `json:"sessionUpdate"`
	ToolCallID    string            `json:"toolCallId"`
	Title         string            `json:"title"`
	Kind          string            `json:"kind,omitempty"`
	Status        string            `json:"status,omitempty"`
	Content       []toolCallContent `json:"content,omitempty"`
	RawInput      json.RawMessage   `json:"rawInput,omitempty"`
}

func (toolCallNotification) sessionUpdateKind() string { return "tool_call" }

type planUpdate struct {
	SessionUpdate string      `json:"sessionUpdate"`
	Entries       []planEntry `json:"entries"`
}

type planEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
}

func (planUpdate) sessionUpdateKind() string { return "plan" }

type availableCommandsUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	AvailableCommands []availableCommand `json:"availableCommands"`
}

func (availableCommandsUpdate) sessionUpdateKind() string { return "available_commands_update" }

type sessionInfoUpdate struct {
	SessionUpdate string  `json:"sessionUpdate"`
	Title         *string `json:"title,omitempty"`
	UpdatedAt     string  `json:"updatedAt,omitempty"`
}

func (sessionInfoUpdate) sessionUpdateKind() string { return "session_info_update" }

func mapToolKind(kind agentone.ToolKind) string {
	switch kind {
	case agentone.ToolShell:
		return "execute"
	case agentone.ToolFileEdit, agentone.ToolFileWrite:
		return "edit"
	case agentone.ToolFileRead:
		return "read"
	case agentone.ToolSearch:
		return "search"
	case agentone.ToolWeb:
		return "fetch"
	case agentone.ToolSubagent, agentone.ToolMCP, agentone.ToolTodo:
		return "other"
	}
	return "other"
}

func contentBlockFromSDK(block agentone.ContentBlock) (contentBlock, bool) {
	switch b := block.(type) {
	case agentone.TextBlock:
		return contentBlock{Type: "text", Text: b.Text}, true
	case agentone.ThinkingBlock:
		return contentBlock{Type: "text", Text: b.Text}, true
	case agentone.ImageBlock:
		return contentBlock{Type: "image", Data: b.DataBase64, MimeType: b.MediaType}, true
	}
	return contentBlock{}, false
}

func toolCallContents(blocks []agentone.ContentBlock) []toolCallContent {
	out := make([]toolCallContent, 0, len(blocks))
	for _, block := range blocks {
		converted, ok := contentBlockFromSDK(block)
		if !ok {
			continue
		}
		convertedBlock := converted
		out = append(out, toolCallContent{Type: "content", Content: &convertedBlock})
	}
	return out
}

func rawJSONObject(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	return raw
}
