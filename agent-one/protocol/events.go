package protocol

import (
	"encoding/json"
	"time"
)

// EventBase carries the fields every server event has. SSE framing is
// "event: <type>\ndata: <json>\n\n"; the stream carries increments only. A
// client that (re)connects opens /events first, then fetches the thread detail
// and /messages, deduplicating by id -- the other order drops whatever lands
// in the gap, a permission prompt included.
//
// The core stream event names and payload shapes follow ACP's session/update
// vocabulary. Type is the discriminator in the SSE/CLI envelope and becomes
// sessionUpdate when the ACP bridge serializes the same event; agent-one only
// adds fields under _meta.agent-one and uses separate extension events for
// what ACP does not define.
type EventBase struct {
	Type     string    `json:"type"`
	Ts       time.Time `json:"ts"`
	ThreadID string    `json:"thread_id"`
}

type ServerEvent interface {
	base() EventBase
}

func (e EventBase) base() EventBase { return e }

func newBase(kind, threadID string) EventBase {
	return EventBase{Type: kind, Ts: time.Now().UTC(), ThreadID: threadID}
}

// EventType is the discriminator, for a caller that only has the interface.
func EventType(e ServerEvent) string { return e.base().Type }

// EventThreadID is which thread the event belongs to.
func EventThreadID(e ServerEvent) string { return e.base().ThreadID }

// SSEFrame encodes one event as a text/event-stream frame.
func SSEFrame(e ServerEvent) []byte {
	payload, err := json.Marshal(e)
	if err != nil {
		// Every event is a plain struct of JSON-safe fields; a failure here is
		// a programming error, and a dropped frame beats a torn stream.
		return nil
	}
	frame := make([]byte, 0, len(payload)+32)
	frame = append(frame, "event: "...)
	frame = append(frame, e.base().Type...)
	frame = append(frame, "\ndata: "...)
	frame = append(frame, payload...)
	return append(frame, "\n\n"...)
}

// ThreadUpdatedEvent says the directory row changed: run state (including
// "starting" while a harness restarts), a knob the harness itself moved, the
// title, or updated_at. The client replaces its row; the state machine lives on
// the server. Also carried on the global directory stream.
type ThreadUpdatedEvent struct {
	EventBase
	Summary ThreadSummary `json:"summary"`
}

func ThreadUpdated(s ThreadSummary) ThreadUpdatedEvent {
	return ThreadUpdatedEvent{newBase("thread_updated", s.ThreadID), s}
}

// ThreadDeletedEvent only ever reaches the global directory stream; a per-thread
// stream ends instead.
type ThreadDeletedEvent struct {
	EventBase
}

func ThreadDeleted(threadID string) ThreadDeletedEvent {
	return ThreadDeletedEvent{newBase("thread_deleted", threadID)}
}

// ContextUsageEvent: Claude get_context_usage() after each turn, Codex
// thread/tokenUsage/updated, OpenCode message tokens.
type ContextUsageEvent struct {
	EventBase
	Usage ContextUsage `json:"usage"`
}

func ContextUsageChanged(threadID string, u ContextUsage) ContextUsageEvent {
	return ContextUsageEvent{newBase("context_usage", threadID), u}
}

// BackgroundTasksEvent carries every live background task after a change.
// Claude: background_tasks_changed. The payload replaces the client's set
// wholesale, so a missed frame cannot leave a task on screen forever. The set
// belongs to one harness process, which is why a restart publishes an empty
// one rather than leaving the last set standing.
type BackgroundTasksEvent struct {
	EventBase
	Tasks []BackgroundTask `json:"tasks"`
}

func BackgroundTasks(threadID string, tasks []BackgroundTask) BackgroundTasksEvent {
	return BackgroundTasksEvent{newBase("background_tasks", threadID), tasks}
}

// BackgroundTaskFinishedEvent is one task reaching a terminal state. Claude:
// task_notification, which is also the moment it starts a turn of its own to
// read the result, so the transcript keeps this to say why it resumed.
type BackgroundTaskFinishedEvent struct {
	EventBase
	TaskID  string     `json:"task_id"`
	Status  TaskStatus `json:"status"`
	Summary string     `json:"summary"`
}

func (BackgroundTaskFinishedEvent) transcriptEntry() {}

func BackgroundTaskFinished(threadID, taskID string, status TaskStatus, summary string) BackgroundTaskFinishedEvent {
	return BackgroundTaskFinishedEvent{newBase("background_task_finished", threadID), taskID, status, summary}
}

// TurnStartedEvent opens a turn. Claude: emitted by the session before the
// first message of a prompt, and again when the CLI opens a turn of its own to
// read a finished background task, where the client_message_id is empty.
// Codex: turn/started.
type TurnStartedEvent struct {
	EventBase
	ClientMessageID string `json:"client_message_id"`
	// StartedAt is when the session claimed the turn, which is earlier than Ts
	// whenever the harness had to be started first: that wait is part of how
	// long the turn took.
	StartedAt time.Time `json:"started_at"`
}

func TurnStarted(threadID, clientMessageID string, startedAt time.Time) TurnStartedEvent {
	return TurnStartedEvent{newBase("turn_started", threadID), clientMessageID, startedAt}
}

// TurnUsageEvent is what the running turn has spent so far. A harness reports
// it per assistant message or per token-usage notification; the payload is the
// whole turn's total, so a missed frame cannot leave the count short.
type TurnUsageEvent struct {
	EventBase
	ClientMessageID string `json:"client_message_id"`
	Usage           Usage  `json:"usage"`
}

func TurnUsage(threadID, clientMessageID string, u Usage) TurnUsageEvent {
	return TurnUsageEvent{newBase("turn_usage", threadID), clientMessageID, u}
}

// TurnFinishedEvent closes it, carrying the prompt that opened the turn so a
// pair needs no bracketing.
type TurnFinishedEvent struct {
	EventBase
	ClientMessageID string      `json:"client_message_id"`
	Summary         TurnSummary `json:"summary"`
}

func TurnFinished(threadID, clientMessageID string, s TurnSummary) TurnFinishedEvent {
	return TurnFinishedEvent{newBase("turn_finished", threadID), clientMessageID, s}
}

// UserMessageEvent: with a client_message_id it echoes an owner prompt, with a
// parent_tool_use_id it is a subagent prompt, with neither the harness
// synthesized it. It is an agent-one extension event; ACP carries its blocks as
// user_message_chunk updates.
type UserMessageEvent struct {
	EventBase
	MessageID       string      `json:"message_id"`
	Blocks          []UserBlock `json:"blocks"`
	ClientMessageID *string     `json:"client_message_id"`
	ParentToolUseID *string     `json:"parent_tool_use_id"`
}

func (UserMessageEvent) transcriptEntry() {}

// AssistantMessageEvent settles one assistant message. Deltas stream first;
// this event carries the message's whole content array, so a block's position
// in it is the block_index the deltas used and the client can replace its
// assembly one position at a time. A harness that reveals a message block by
// block -- the claude CLI writes a line per block -- sends the array again,
// grown, rather than sending the new block on its own. It is an agent-one
// extension event; ACP carries its content as chunks and tool_call updates.
type AssistantMessageEvent struct {
	EventBase
	MessageID       string         `json:"message_id"`
	Blocks          []ContentBlock `json:"blocks"`
	ParentToolUseID *string        `json:"parent_tool_use_id"`
}

func (AssistantMessageEvent) transcriptEntry() {}

// UpdateContent is the ACP ContentBlock shape used by streamed chunks.
type UpdateContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// ToolCallContent is one entry of an ACP tool call's content collection.
type ToolCallContent struct {
	Type       string         `json:"type"`
	Content    *UpdateContent `json:"content,omitempty"`
	Path       string         `json:"path,omitempty"`
	OldText    *string        `json:"oldText,omitempty"`
	NewText    string         `json:"newText,omitempty"`
	TerminalID string         `json:"terminalId,omitempty"`
}

type ToolCallStatus string

const (
	ToolCallPending    ToolCallStatus = "pending"
	ToolCallInProgress ToolCallStatus = "in_progress"
	ToolCallCompleted  ToolCallStatus = "completed"
	ToolCallFailed     ToolCallStatus = "failed"
)

// AgentMessageChunkEvent is one text chunk of an assistant message. The
// message id and block position ACP omits travel in _meta.agent-one.
type AgentMessageChunkEvent struct {
	EventBase
	Content UpdateContent `json:"content"`
	Meta    *Meta         `json:"_meta,omitempty"`
}

func (e AgentMessageChunkEvent) Text() string { return e.Content.Text }

func AgentMessageChunk(threadID, messageID string, index int, text string, parent *string) AgentMessageChunkEvent {
	return AgentMessageChunkEvent{
		EventBase: newBase("agent_message_chunk", threadID),
		Content:   UpdateContent{Type: "text", Text: text},
		Meta: agentOneMeta(AgentOneMeta{
			MessageID:       messageID,
			BlockIndex:      &index,
			ParentToolUseID: parent,
		}),
	}
}

// AgentThoughtChunkEvent is one reasoning chunk, in ACP's agent_thought_chunk
// shape.
type AgentThoughtChunkEvent struct {
	EventBase
	Content UpdateContent `json:"content"`
	Meta    *Meta         `json:"_meta,omitempty"`
}

func (e AgentThoughtChunkEvent) Text() string { return e.Content.Text }

func AgentThoughtChunk(threadID, messageID string, index int, text string, parent *string) AgentThoughtChunkEvent {
	return AgentThoughtChunkEvent{
		EventBase: newBase("agent_thought_chunk", threadID),
		Content:   UpdateContent{Type: "text", Text: text},
		Meta: agentOneMeta(AgentOneMeta{
			MessageID:       messageID,
			BlockIndex:      &index,
			ParentToolUseID: parent,
		}),
	}
}

// UserMessageChunkEvent echoes one block of a user prompt in ACP's
// user_message_chunk shape; the message id and client id live in _meta.
type UserMessageChunkEvent struct {
	EventBase
	Content UpdateContent `json:"content"`
	Meta    *Meta         `json:"_meta,omitempty"`
}

func UserMessageChunks(threadID, messageID string, blocks []UserBlock, clientMessageID, parent *string) []UserMessageChunkEvent {
	out := make([]UserMessageChunkEvent, 0, len(blocks))
	for i, block := range blocks {
		var content UpdateContent
		switch b := block.(type) {
		case TextBlock:
			content = UpdateContent{Type: "text", Text: b.Text}
		case ImageBlock:
			content = UpdateContent{Type: "image", Data: b.DataBase64, MimeType: b.MediaType}
		default:
			continue
		}
		index := i
		out = append(out, UserMessageChunkEvent{
			EventBase: newBase("user_message_chunk", threadID),
			Content:   content,
			Meta: agentOneMeta(AgentOneMeta{
				MessageID:       messageID,
				BlockIndex:      &index,
				ParentToolUseID: parent,
				ClientMessageID: clientMessageID,
			}),
		})
	}
	return out
}

// ToolCallPayload is the ACP tool_call / tool_call_update payload.
type ToolCallPayload struct {
	ToolCallID string            `json:"toolCallId"`
	Title      string            `json:"title"`
	Kind       string            `json:"kind,omitempty"`
	Status     ToolCallStatus    `json:"status,omitempty"`
	Content    []ToolCallContent `json:"content,omitempty"`
	RawInput   json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage   `json:"rawOutput,omitempty"`
	Meta       *Meta             `json:"_meta,omitempty"`
}

type ToolCallUpdatePayload struct {
	ToolCallID string            `json:"toolCallId"`
	Title      *string           `json:"title,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Status     ToolCallStatus    `json:"status,omitempty"`
	Content    []ToolCallContent `json:"content,omitempty"`
	RawInput   json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage   `json:"rawOutput,omitempty"`
	Meta       *Meta             `json:"_meta,omitempty"`
}

// ToolCallEvent opens a tool call card.
type ToolCallEvent struct {
	EventBase
	ToolCallPayload
}

func ToolCall(threadID, messageID string, index int, toolCallID, title string, kind ToolKind, parent *string) ToolCallEvent {
	return ToolCallEvent{
		EventBase: newBase("tool_call", threadID),
		ToolCallPayload: ToolCallPayload{
			ToolCallID: toolCallID,
			Title:      title,
			Kind:       ACPToolKind(kind),
			Status:     ToolCallPending,
			Meta: agentOneMeta(AgentOneMeta{
				MessageID:       messageID,
				BlockIndex:      &index,
				ParentToolUseID: parent,
				ToolKind:        kind,
			}),
		},
	}
}

// ToolCallUpdateEvent carries an incremental update: partial argument JSON and
// streamed output use the agent-one _meta fields, while ACP clients see the
// standard update. Codex and OpenCode deliver the whole input at once and
// never emit a partial-argument update.
type ToolCallUpdateEvent struct {
	EventBase
	ToolCallUpdatePayload
}

func ToolCallInputDelta(threadID, toolCallID, partialJSON string) ToolCallUpdateEvent {
	return ToolCallUpdateEvent{
		EventBase: newBase("tool_call_update", threadID),
		ToolCallUpdatePayload: ToolCallUpdatePayload{
			ToolCallID: toolCallID,
			Meta:       agentOneMeta(AgentOneMeta{PartialJSONDelta: partialJSON}),
		},
	}
}

func ToolCallInput(threadID, toolCallID string, input json.RawMessage) ToolCallUpdateEvent {
	return ToolCallUpdateEvent{
		EventBase: newBase("tool_call_update", threadID),
		ToolCallUpdatePayload: ToolCallUpdatePayload{
			ToolCallID: toolCallID,
			RawInput:   input,
		},
	}
}

func ToolCallOutputDelta(threadID, toolCallID, text string) ToolCallUpdateEvent {
	return ToolCallUpdateEvent{
		EventBase: newBase("tool_call_update", threadID),
		ToolCallUpdatePayload: ToolCallUpdatePayload{
			ToolCallID: toolCallID,
			Meta:       agentOneMeta(AgentOneMeta{OutputDelta: text}),
		},
	}
}

// ToolResultEvent settles a tool call in ACP's tool_call_update shape. It is
// also the transcript entry persisted for a finished tool call.
type ToolResultEvent struct {
	EventBase
	ToolCallUpdatePayload
}

func (ToolResultEvent) transcriptEntry() {}

func ToolCallResult(threadID, toolCallID string, content []ContentBlock, isError bool) ToolResultEvent {
	status := ToolCallCompleted
	if isError {
		status = ToolCallFailed
	}
	return ToolResultEvent{
		EventBase: newBase("tool_call_update", threadID),
		ToolCallUpdatePayload: ToolCallUpdatePayload{
			ToolCallID: toolCallID,
			Status:     status,
			Content:    toolCallContents(content),
		},
	}
}

func toolCallContents(blocks []ContentBlock) []ToolCallContent {
	out := make([]ToolCallContent, 0, len(blocks))
	for _, block := range blocks {
		var content UpdateContent
		switch b := block.(type) {
		case TextBlock:
			content = UpdateContent{Type: "text", Text: b.Text}
		case ThinkingBlock:
			content = UpdateContent{Type: "text", Text: b.Text}
		case ImageBlock:
			content = UpdateContent{Type: "image", Data: b.DataBase64, MimeType: b.MediaType}
		default:
			continue
		}
		converted := content
		out = append(out, ToolCallContent{Type: "content", Content: &converted})
	}
	return out
}

type InteractionRequestEvent struct {
	EventBase
	Request InteractionRequest `json:"request"`
}

func InteractionRequested(threadID string, r InteractionRequest) InteractionRequestEvent {
	return InteractionRequestEvent{newBase("interaction_request", threadID), r}
}

// InteractionResolvedEvent says the request left the pending list. Decision is
// what answered it, possibly from another device; nil means the turn ended first.
type InteractionResolvedEvent struct {
	EventBase
	RequestID string               `json:"request_id"`
	Decision  *InteractionDecision `json:"decision"`
}

func InteractionResolved(threadID, requestID string, d *InteractionDecision) InteractionResolvedEvent {
	return InteractionResolvedEvent{newBase("interaction_resolved", threadID), requestID, d}
}

type ContextBoundaryEvent struct {
	EventBase
	Reason       ContextBoundaryReason `json:"reason"`
	TokensBefore *int                  `json:"tokens_before"` // Claude: pre_tokens
}

func (ContextBoundaryEvent) transcriptEntry() {}

// NoticeEvent is owner-facing text that is neither a message nor an error.
type NoticeEvent struct {
	EventBase
	Kind    NoticeKind `json:"kind"`
	Message string     `json:"message"`
}

func Notice(threadID string, kind NoticeKind, message string) NoticeEvent {
	return NoticeEvent{newBase("notice", threadID), kind, message}
}

// ErrorEvent ends the stream when fatal; a reconnect reopens it.
type ErrorEvent struct {
	EventBase
	Code    StreamErrorCode `json:"code"`
	Message string          `json:"message"`
	Fatal   bool            `json:"fatal"`
}

func StreamError(threadID string, code StreamErrorCode, message string, fatal bool) ErrorEvent {
	return ErrorEvent{newBase("error", threadID), code, message, fatal}
}

// TranscriptEntry is what both harnesses persist: user messages, assistant
// messages, tool results, context boundaries and finished background tasks.
// System entries are the backend's to filter.
type TranscriptEntry interface {
	ServerEvent
	transcriptEntry()
}

// TranscriptPage is one page of settled transcript in chronological order;
// NextCursor points at the older page.
type TranscriptPage struct {
	Entries    []TranscriptEntry `json:"entries"`
	NextCursor *string           `json:"next_cursor"`
}

// Constructors for the events whose payloads are wide enough that a positional
// literal would be unreadable at the call site.

func UserMessage(threadID, messageID string, blocks []UserBlock, clientMessageID, parent *string) UserMessageEvent {
	return UserMessageEvent{newBase("user_message", threadID), messageID, blocks, clientMessageID, parent}
}

func AssistantMessage(threadID, messageID string, blocks []ContentBlock, parent *string) AssistantMessageEvent {
	return AssistantMessageEvent{newBase("assistant_message", threadID), messageID, blocks, parent}
}

func ContextBoundary(threadID string, reason ContextBoundaryReason, tokensBefore *int) ContextBoundaryEvent {
	return ContextBoundaryEvent{newBase("context_boundary", threadID), reason, tokensBefore}
}

// At returns a copy of the event with its timestamp replaced, for a transcript
// entry replayed from disk where the harness recorded the real time.
func (e UserMessageEvent) At(ts time.Time) UserMessageEvent           { e.Ts = ts; return e }
func (e AssistantMessageEvent) At(ts time.Time) AssistantMessageEvent { e.Ts = ts; return e }
func (e ToolResultEvent) At(ts time.Time) ToolResultEvent             { e.Ts = ts; return e }
func (e ContextBoundaryEvent) At(ts time.Time) ContextBoundaryEvent   { e.Ts = ts; return e }

func (e BackgroundTaskFinishedEvent) At(ts time.Time) BackgroundTaskFinishedEvent {
	e.Ts = ts
	return e
}
