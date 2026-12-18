package agentone

import (
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Service and Hub are re-exported from the engine.
type (
	Service = chat.Service
	Hub     = chat.Hub
)

const (
	GlobalStream      = chat.GlobalStream
	ToolCallPending   = protocol.ToolCallPending
	ToolCallCompleted = protocol.ToolCallCompleted
	ToolCallFailed    = protocol.ToolCallFailed
)

var (
	ValidateCwd = chat.ValidateCwd
	Errorf      = protocol.Errorf
	WriteError  = protocol.WriteError
	EventType   = protocol.EventType
	SSEFrame    = protocol.SSEFrame
)

func Ptr[T any](v T) *T { return protocol.Ptr(v) }

func AgentMessageChunk(threadID, messageID string, index int, text string, parent *string) AgentMessageChunkEvent {
	return protocol.AgentMessageChunk(threadID, messageID, index, text, parent)
}

func AgentThoughtChunk(threadID, messageID string, index int, text string, parent *string) AgentThoughtChunkEvent {
	return protocol.AgentThoughtChunk(threadID, messageID, index, text, parent)
}

func UserMessageChunks(threadID, messageID string, blocks []UserBlock, clientMessageID, parent *string) []UserMessageChunkEvent {
	return protocol.UserMessageChunks(threadID, messageID, blocks, clientMessageID, parent)
}

func ToolCall(threadID, messageID string, index int, toolCallID, title string, kind ToolKind, parent *string) ToolCallEvent {
	return protocol.ToolCall(threadID, messageID, index, toolCallID, title, kind, parent)
}

// Protocol value types.
type (
	AgentKind                   = protocol.AgentKind
	ToolKind                    = protocol.ToolKind
	ThreadOptions               = protocol.ThreadOptions
	ThreadSummary               = protocol.ThreadSummary
	ThreadDetail                = protocol.ThreadDetail
	ThreadList                  = protocol.ThreadList
	CreateThreadRequest         = protocol.CreateThreadRequest
	UpdateThreadRequest         = protocol.UpdateThreadRequest
	ClientCommand               = protocol.ClientCommand
	SlashCommandInfo            = protocol.SlashCommandInfo
	AgentRuntimeInfo            = protocol.AgentRuntimeInfo
	AgentDescriptor             = protocol.AgentDescriptor
	Error                       = protocol.Error
	ModelConfig                 = protocol.ModelConfig
	WorkspaceSettings           = protocol.WorkspaceSettings
	ContentBlock                = protocol.ContentBlock
	UserBlock                   = protocol.UserBlock
	TextBlock                   = protocol.TextBlock
	ThinkingBlock               = protocol.ThinkingBlock
	ImageBlock                  = protocol.ImageBlock
	ToolUseBlock                = protocol.ToolUseBlock
	ToolResultBlock             = protocol.ToolResultBlock
	PermissionPayload           = protocol.PermissionPayload
	Question                    = protocol.Question
	QuestionPayload             = protocol.QuestionPayload
	PlanPayload                 = protocol.PlanPayload
	InteractionRequest          = protocol.InteractionRequest
	QuestionAnswer              = protocol.QuestionAnswer
	InteractionDecision         = protocol.InteractionDecision
	ServerEvent                 = protocol.ServerEvent
	TranscriptEntry             = protocol.TranscriptEntry
	UpdateContent               = protocol.UpdateContent
	ToolCallContent             = protocol.ToolCallContent
	ToolCallUpdatePayload       = protocol.ToolCallUpdatePayload
	ThreadUpdatedEvent          = protocol.ThreadUpdatedEvent
	BackgroundTaskFinishedEvent = protocol.BackgroundTaskFinishedEvent
	TurnFinishedEvent           = protocol.TurnFinishedEvent
	UserMessageEvent            = protocol.UserMessageEvent
	AssistantMessageEvent       = protocol.AssistantMessageEvent
	AgentMessageChunkEvent      = protocol.AgentMessageChunkEvent
	AgentThoughtChunkEvent      = protocol.AgentThoughtChunkEvent
	UserMessageChunkEvent       = protocol.UserMessageChunkEvent
	ToolCallEvent               = protocol.ToolCallEvent
	ToolCallUpdateEvent         = protocol.ToolCallUpdateEvent
	ToolResultEvent             = protocol.ToolResultEvent
	InteractionRequestEvent     = protocol.InteractionRequestEvent
	ContextBoundaryEvent        = protocol.ContextBoundaryEvent
	NoticeEvent                 = protocol.NoticeEvent
	ErrorEvent                  = protocol.ErrorEvent
)

// Agent kinds.
const (
	KindClaudeCode = protocol.KindClaudeCode
	KindCodex      = protocol.KindCodex
	KindOpenCode   = protocol.KindOpenCode
	KindPi         = protocol.KindPi
	KindDSH        = protocol.KindDSH
)

const StateIdle = protocol.StateIdle

// Task and turn statuses.
const (
	TurnCompleted   = protocol.TurnCompleted
	TurnInterrupted = protocol.TurnInterrupted
	TurnFailed      = protocol.TurnFailed
)

var ACPToolKind = protocol.ACPToolKind

// Command types.
const (
	CmdPrompt              = protocol.CmdPrompt
	CmdInterrupt           = protocol.CmdInterrupt
	CmdSetOptions          = protocol.CmdSetOptions
	CmdInteractionResponse = protocol.CmdInteractionResponse
)

// Error codes.
const (
	CodeThreadNotFound        = protocol.CodeThreadNotFound
	CodeThreadBusy            = protocol.CodeThreadBusy
	CodeAgentUnavailable      = protocol.CodeAgentUnavailable
	CodeCapabilityUnsupported = protocol.CodeCapabilityUnsupported
	CodeNoRunningTurn         = protocol.CodeNoRunningTurn
	CodeClientMessageConflict = protocol.CodeClientMessageConflict
	CodeInteractionNotPending = protocol.CodeInteractionNotPending
	CodeTaskNotFound          = protocol.CodeTaskNotFound
	CodeDecisionMismatch      = protocol.CodeDecisionMismatch
	CodeTooManyImages         = protocol.CodeTooManyImages
	CodeImageTooLarge         = protocol.CodeImageTooLarge
	CodeCwdInvalid            = protocol.CodeCwdInvalid
	CodeOptionInvalid         = protocol.CodeOptionInvalid
	CodeCursorInvalid         = protocol.CodeCursorInvalid
	CodeFileInvalid           = protocol.CodeFileInvalid
	CodeFileNotFound          = protocol.CodeFileNotFound
	CodeFileNotText           = protocol.CodeFileNotText
	CodeFileTooLarge          = protocol.CodeFileTooLarge
	CodeBadRequest            = protocol.CodeBadRequest
	CodeUnauthorized          = protocol.CodeUnauthorized
	CodeInternal              = protocol.CodeInternal
)

const PlacementReasoning = protocol.PlacementReasoning

// Decision types.
const (
	DecisionAllow  = protocol.DecisionAllow
	DecisionDeny   = protocol.DecisionDeny
	DecisionAnswer = protocol.DecisionAnswer
)
