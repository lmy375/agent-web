package agentone

import (
	"encoding/json"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Service, registry and backend types re-exported from the engine.
type (
	Service           = chat.Service
	Backend           = chat.Backend
	Deps              = chat.Deps
	LiveState         = chat.LiveState
	ThreadRecord      = chat.ThreadRecord
	Registry          = chat.Registry
	Hub               = chat.Hub
	NoSteer           = chat.NoSteer
	NoOptions         = chat.NoOptions
	NoBackgroundTasks = chat.NoBackgroundTasks
)

const (
	GlobalStream       = chat.GlobalStream
	ToolCallPending    = protocol.ToolCallPending
	ToolCallInProgress = protocol.ToolCallInProgress
	ToolCallCompleted  = protocol.ToolCallCompleted
	ToolCallFailed     = protocol.ToolCallFailed
)

var (
	NewHub          = chat.NewHub
	NewRegistry     = chat.NewRegistry
	NewService      = chat.NewService
	ValidateCwd     = chat.ValidateCwd
	LocalID         = chat.LocalID
	Errorf          = protocol.Errorf
	WriteError      = protocol.WriteError
	EventType       = protocol.EventType
	EventThreadID   = protocol.EventThreadID
	SSEFrame        = protocol.SSEFrame
	ValidBaseURL    = protocol.ValidBaseURL
	DefaultSettings = protocol.DefaultSettings
	ParseKeyset     = protocol.ParseKeyset
	Choices         = protocol.Choices
	EchoBlocks      = protocol.EchoBlocks
)

func Ptr[T any](v T) *T                           { return protocol.Ptr(v) }
func Text(text string) protocol.TextBlock         { return protocol.Text(text) }
func Thinking(text string) protocol.ThinkingBlock { return protocol.Thinking(text) }

func ThreadUpdated(s ThreadSummary) ThreadUpdatedEvent { return protocol.ThreadUpdated(s) }
func ThreadDeleted(threadID string) ThreadDeletedEvent { return protocol.ThreadDeleted(threadID) }
func ContextUsageChanged(threadID string, u ContextUsage) ContextUsageEvent {
	return protocol.ContextUsageChanged(threadID, u)
}
func BackgroundTasks(threadID string, tasks []BackgroundTask) BackgroundTasksEvent {
	return protocol.BackgroundTasks(threadID, tasks)
}
func BackgroundTaskFinished(threadID, taskID string, status TaskStatus, summary string) BackgroundTaskFinishedEvent {
	return protocol.BackgroundTaskFinished(threadID, taskID, status, summary)
}
func TurnStarted(threadID, clientMessageID string, startedAt time.Time) TurnStartedEvent {
	return protocol.TurnStarted(threadID, clientMessageID, startedAt)
}
func TurnUsage(threadID, clientMessageID string, u Usage) TurnUsageEvent {
	return protocol.TurnUsage(threadID, clientMessageID, u)
}
func TurnFinished(threadID, clientMessageID string, s TurnSummary) TurnFinishedEvent {
	return protocol.TurnFinished(threadID, clientMessageID, s)
}
func AgentMessageChunk(threadID, messageID string, index int, text string, parent *string) AgentMessageChunkEvent {
	return protocol.AgentMessageChunk(threadID, messageID, index, text, parent)
}
func AgentThoughtChunk(threadID, messageID string, index int, text string, parent *string) AgentThoughtChunkEvent {
	return protocol.AgentThoughtChunk(threadID, messageID, index, text, parent)
}
func UserMessageChunks(threadID, messageID string, blocks []UserBlock, clientMessageID, parent *string) []UserMessageChunkEvent {
	return protocol.UserMessageChunks(threadID, messageID, blocks, clientMessageID, parent)
}
func InteractionRequested(threadID string, r InteractionRequest) InteractionRequestEvent {
	return protocol.InteractionRequested(threadID, r)
}
func InteractionResolved(threadID, requestID string, d *InteractionDecision) InteractionResolvedEvent {
	return protocol.InteractionResolved(threadID, requestID, d)
}
func Notice(threadID string, kind NoticeKind, message string) NoticeEvent {
	return protocol.Notice(threadID, kind, message)
}
func StreamError(threadID string, code StreamErrorCode, message string, fatal bool) ErrorEvent {
	return protocol.StreamError(threadID, code, message, fatal)
}
func UserMessage(threadID, messageID string, blocks []UserBlock, clientMessageID, parent *string) UserMessageEvent {
	return protocol.UserMessage(threadID, messageID, blocks, clientMessageID, parent)
}
func AssistantMessage(threadID, messageID string, blocks []ContentBlock, parent *string) AssistantMessageEvent {
	return protocol.AssistantMessage(threadID, messageID, blocks, parent)
}
func ToolCall(threadID, messageID string, index int, toolCallID, title string, kind ToolKind, parent *string) ToolCallEvent {
	return protocol.ToolCall(threadID, messageID, index, toolCallID, title, kind, parent)
}
func ToolCallInputDelta(threadID, toolCallID, partialJSON string) ToolCallUpdateEvent {
	return protocol.ToolCallInputDelta(threadID, toolCallID, partialJSON)
}
func ToolCallInput(threadID, toolCallID string, input json.RawMessage) ToolCallUpdateEvent {
	return protocol.ToolCallInput(threadID, toolCallID, input)
}
func ToolCallOutputDelta(threadID, toolCallID, text string) ToolCallUpdateEvent {
	return protocol.ToolCallOutputDelta(threadID, toolCallID, text)
}
func ToolCallResult(threadID, toolCallID string, content []ContentBlock, isError bool) ToolResultEvent {
	return protocol.ToolCallResult(threadID, toolCallID, content, isError)
}
func ContextBoundary(threadID string, reason ContextBoundaryReason, tokensBefore *int) ContextBoundaryEvent {
	return protocol.ContextBoundary(threadID, reason, tokensBefore)
}

// Protocol value types.
type (
	AgentKind                   = protocol.AgentKind
	ThreadRunState              = protocol.ThreadRunState
	TaskStatus                  = protocol.TaskStatus
	TurnStatus                  = protocol.TurnStatus
	ToolKind                    = protocol.ToolKind
	InteractionKind             = protocol.InteractionKind
	RememberScope               = protocol.RememberScope
	ContextBoundaryReason       = protocol.ContextBoundaryReason
	NoticeKind                  = protocol.NoticeKind
	StreamErrorCode             = protocol.StreamErrorCode
	CommandType                 = protocol.CommandType
	ErrorCode                   = protocol.ErrorCode
	Locale                      = protocol.Locale
	SystemPromptMode            = protocol.SystemPromptMode
	DecisionType                = protocol.DecisionType
	ThreadOptions               = protocol.ThreadOptions
	ThreadKeyset                = protocol.ThreadKeyset
	ThreadSummary               = protocol.ThreadSummary
	BackgroundTask              = protocol.BackgroundTask
	ThreadDetail                = protocol.ThreadDetail
	ThreadList                  = protocol.ThreadList
	CreateThreadRequest         = protocol.CreateThreadRequest
	UpdateThreadRequest         = protocol.UpdateThreadRequest
	FileSearchResult            = protocol.FileSearchResult
	ClientCommand               = protocol.ClientCommand
	ModelOption                 = protocol.ModelOption
	OptionChoice                = protocol.OptionChoice
	OptionGroup                 = protocol.OptionGroup
	SlashCommandInfo            = protocol.SlashCommandInfo
	AgentCapabilities           = protocol.AgentCapabilities
	AgentRuntimeInfo            = protocol.AgentRuntimeInfo
	AgentDescriptor             = protocol.AgentDescriptor
	Error                       = protocol.Error
	SystemPrompt                = protocol.SystemPrompt
	ModelConfig                 = protocol.ModelConfig
	WorkspaceSettings           = protocol.WorkspaceSettings
	ContentBlock                = protocol.ContentBlock
	UserBlock                   = protocol.UserBlock
	TextBlock                   = protocol.TextBlock
	ThinkingBlock               = protocol.ThinkingBlock
	ImageBlock                  = protocol.ImageBlock
	ToolUseBlock                = protocol.ToolUseBlock
	ToolResultBlock             = protocol.ToolResultBlock
	Usage                       = protocol.Usage
	ContextCategory             = protocol.ContextCategory
	ContextUsage                = protocol.ContextUsage
	TurnSummary                 = protocol.TurnSummary
	RunningTurn                 = protocol.RunningTurn
	PermissionSuggestion        = protocol.PermissionSuggestion
	InteractionPayload          = protocol.InteractionPayload
	PermissionPayload           = protocol.PermissionPayload
	QuestionOption              = protocol.QuestionOption
	Question                    = protocol.Question
	QuestionPayload             = protocol.QuestionPayload
	PlanPayload                 = protocol.PlanPayload
	InteractionRequest          = protocol.InteractionRequest
	QuestionAnswer              = protocol.QuestionAnswer
	InteractionDecision         = protocol.InteractionDecision
	EventBase                   = protocol.EventBase
	ServerEvent                 = protocol.ServerEvent
	TranscriptEntry             = protocol.TranscriptEntry
	TranscriptPage              = protocol.TranscriptPage
	Meta                        = protocol.Meta
	AgentOneMeta                = protocol.AgentOneMeta
	UpdateContent               = protocol.UpdateContent
	ToolCallContent             = protocol.ToolCallContent
	ToolCallStatus              = protocol.ToolCallStatus
	ToolCallPayload             = protocol.ToolCallPayload
	ToolCallUpdatePayload       = protocol.ToolCallUpdatePayload
	ThreadUpdatedEvent          = protocol.ThreadUpdatedEvent
	ThreadDeletedEvent          = protocol.ThreadDeletedEvent
	ContextUsageEvent           = protocol.ContextUsageEvent
	BackgroundTasksEvent        = protocol.BackgroundTasksEvent
	BackgroundTaskFinishedEvent = protocol.BackgroundTaskFinishedEvent
	TurnStartedEvent            = protocol.TurnStartedEvent
	TurnUsageEvent              = protocol.TurnUsageEvent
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
	InteractionResolvedEvent    = protocol.InteractionResolvedEvent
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

// Run states.
const (
	StateStarting     = protocol.StateStarting
	StateIdle         = protocol.StateIdle
	StateRunning      = protocol.StateRunning
	StateWaitingInput = protocol.StateWaitingInput
	StateBackground   = protocol.StateBackground
)

// Task and turn statuses.
const (
	TaskCompleted = protocol.TaskCompleted
	TaskFailed    = protocol.TaskFailed
	TaskStopped   = protocol.TaskStopped

	TurnCompleted   = protocol.TurnCompleted
	TurnInterrupted = protocol.TurnInterrupted
	TurnFailed      = protocol.TurnFailed
)

// Tool categories.
const (
	ToolShell     = protocol.ToolShell
	ToolFileEdit  = protocol.ToolFileEdit
	ToolFileWrite = protocol.ToolFileWrite
	ToolFileRead  = protocol.ToolFileRead
	ToolSearch    = protocol.ToolSearch
	ToolTodo      = protocol.ToolTodo
	ToolMCP       = protocol.ToolMCP
	ToolSubagent  = protocol.ToolSubagent
	ToolWeb       = protocol.ToolWeb
	ToolOther     = protocol.ToolOther
)

var ACPToolKind = protocol.ACPToolKind

// Interaction kinds and scopes.
const (
	InteractionPermission = protocol.InteractionPermission
	InteractionQuestion   = protocol.InteractionQuestion
	InteractionPlan       = protocol.InteractionPlan

	ScopeSession = protocol.ScopeSession
	ScopeAlways  = protocol.ScopeAlways
)

// Context boundaries and notices.
const (
	CompactAuto   = protocol.CompactAuto
	CompactManual = protocol.CompactManual

	NoticeRateLimit = protocol.NoticeRateLimit
	NoticeAccount   = protocol.NoticeAccount
)

// Stream error codes.
const (
	ErrHarnessExited   = protocol.ErrHarnessExited
	ErrCredential      = protocol.ErrCredential
	ErrRateLimited     = protocol.ErrRateLimited
	ErrContextOverflow = protocol.ErrContextOverflow
	ErrUnrenderable    = protocol.ErrUnrenderable
	ErrStreamOverflow  = protocol.ErrStreamOverflow
	ErrOther           = protocol.ErrOther
)

// Command types.
const (
	CmdPrompt              = protocol.CmdPrompt
	CmdInterrupt           = protocol.CmdInterrupt
	CmdSteer               = protocol.CmdSteer
	CmdSetOptions          = protocol.CmdSetOptions
	CmdInteractionResponse = protocol.CmdInteractionResponse
	CmdStopTask            = protocol.CmdStopTask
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
	CodeSettingsInvalid       = protocol.CodeSettingsInvalid
	CodeModelFetchFailed      = protocol.CodeModelFetchFailed
	CodeBadRequest            = protocol.CodeBadRequest
	CodeUnauthorized          = protocol.CodeUnauthorized
	CodeInternal              = protocol.CodeInternal
)

// Settings vocabulary.
const (
	PlacementReasoning  = protocol.PlacementReasoning
	LocaleEN            = protocol.LocaleEN
	LocaleZH            = protocol.LocaleZH
	SystemPromptAppend  = protocol.SystemPromptAppend
	SystemPromptReplace = protocol.SystemPromptReplace
)

// Decision types.
const (
	DecisionAllow  = protocol.DecisionAllow
	DecisionDeny   = protocol.DecisionDeny
	DecisionAnswer = protocol.DecisionAnswer
)
