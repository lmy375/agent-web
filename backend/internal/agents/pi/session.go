package pi

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// pending is one extension dialog the owner has not answered yet.
type pending struct {
	request protocol.InteractionRequest
	method  string
}

// session is one thread's live view of a `pi` subprocess. Everything pi says
// arrives on its reader goroutine and leaves as protocol events; Mu guards the
// state those events are derived from, and is never held across a call into
// deps, because republishing a row reads the run state back.
type session struct {
	harness.Live[process]
	launcher    func(rec chat.ThreadRecord, resume bool, cfg protocol.ModelConfig) (launch, error)
	modelConfig func() protocol.ModelConfig
	// launchedModel is the fingerprint of the model configuration the live
	// process was launched with; changing it needs a fresh process because the
	// endpoint arrives through the process environment.
	launchedModel string

	pending map[string]*pending
	// echoed says the owner's prompt has already come back from pi as the
	// turn's first user message; every later one is a steer.
	echoed     bool
	turnUsage  protocol.Usage
	turnCost   float64
	turnFailed bool
	// contextWindow is the current model's, learnt from get_state.
	contextWindow int
	contextUsage  *protocol.ContextUsage
	lastTurn      *protocol.TurnSummary

	// Per-message stream assembly: the assistant message being streamed and
	// which content index is which tool call.
	messageID  string
	blockTools map[int]string
	// toolOutput is the last cumulative output snapshot per running tool,
	// which is what pi streams and what the delta is taken against.
	toolOutput map[string]string
}

func newSession(threadID string, deps chat.Deps, launcher func(chat.ThreadRecord, bool, protocol.ModelConfig) (launch, error), modelConfig func() protocol.ModelConfig) *session {
	if modelConfig == nil {
		modelConfig = func() protocol.ModelConfig { return protocol.ModelConfig{} }
	}
	return &session{
		Live:        harness.NewLive[process](threadID, deps),
		launcher:    launcher,
		modelConfig: modelConfig,
		pending:     map[string]*pending{},
		blockTools:  map[int]string{},
		toolOutput:  map[string]string{},
	}
}

func (s *session) liveState() chat.LiveState {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	requests := make([]protocol.InteractionRequest, 0, len(s.pending))
	for _, p := range s.pending {
		requests = append(requests, p.request)
	}
	var current *protocol.RunningTurn
	if !s.TurnStarted.IsZero() {
		spent := s.turnUsage
		current = &protocol.RunningTurn{ClientMessageID: s.Turn, StartedAt: s.TurnStarted, Usage: &spent}
	}
	return chat.LiveState{
		Pending: requests, ContextUsage: s.contextUsage,
		CurrentTurn: current, LastTurn: s.lastTurn,
	}
}

func (s *session) process() *process {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Proc
}

// --- lifecycle ---

func (s *session) ensureRunning(ctx context.Context, rec chat.ThreadRecord) (*process, error) {
	cfg := s.modelConfig()
	wanted := cfg.Fingerprint()
	s.Mu.Lock()
	proc, launched := s.Proc, s.launchedModel
	s.Mu.Unlock()
	if proc != nil && launched == wanted {
		return proc, nil
	}
	if proc != nil {
		// The model endpoint arrives through the process environment, so a
		// changed configuration needs a new process. The session file keeps
		// the conversation.
		s.StopProcess((*process).Stop)
	}
	return s.startProcess(ctx, rec, cfg)
}

func (s *session) startProcess(ctx context.Context, rec chat.ThreadRecord, cfg protocol.ModelConfig) (*process, error) {
	s.SetState(protocol.StateStarting)
	spec, err := s.launcher(rec, rec.NativeID != "", cfg)
	if err != nil {
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	proc, err := start(spec, handlers{
		onEvent:     s.onEvent,
		onUIRequest: s.onUIRequest,
		onExit:      s.onExit,
	})
	if err != nil {
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	s.Mu.Lock()
	s.Proc = proc
	s.launchedModel = cfg.Fingerprint()
	s.Mu.Unlock()

	// get_state is the handshake: it proves pi is up, and it names the
	// session file, the model and the thinking level pi actually came up
	// with, which the row then follows.
	raw, err := proc.request(ctx, map[string]any{"type": "get_state"}, startupTimeout)
	if err != nil {
		s.StopProcess((*process).Stop)
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "pi did not start: %v", err)
	}
	var state sessionState
	if err := json.Unmarshal(raw, &state); err != nil {
		s.StopProcess((*process).Stop)
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "pi returned a state this build cannot read: %v", err)
	}
	s.reconcile(state)
	s.SetState(protocol.StateIdle)
	return proc, nil
}

// reconcile makes the row follow pi: the session file it will write, the
// model it resolved and the thinking level it kept. pi clamps a level a model
// cannot do and refuses a model it does not know, so after every start and
// every option change the row is corrected from what pi reports.
func (s *session) reconcile(state sessionState) {
	s.Mu.Lock()
	if state.Model != nil {
		s.contextWindow = state.Model.ContextWindow
	}
	s.Mu.Unlock()
	s.Deps.Registry.Update(s.ThreadID, func(rec *chat.ThreadRecord) {
		if state.SessionFile != "" {
			rec.NativeID = state.SessionFile
		}
		if state.Model != nil {
			rec.Options.Model = protocol.Ptr(state.Model.option())
		}
		if state.ThinkingLevel != "" {
			rec.Options.Set("thinking", state.ThinkingLevel)
		}
	})
}

// onExit fires when the subprocess is gone. A death mid-turn is a fatal stream
// error the client reconnects from; a death while idle is invisible, because
// the next prompt starts a fresh process on the same session file.
func (s *session) onExit(err error) {
	wasRunning := s.ResetTurn()

	s.cancelPending()
	if wasRunning {
		message := "the pi process exited"
		if err != nil {
			message = err.Error()
		}
		s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrHarnessExited, message, true))
	}
	s.SetState(protocol.StateIdle)
}

// --- commands ---

func (s *session) prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	s.Mu.Lock()
	if s.Running {
		s.Mu.Unlock()
		return protocol.Errorf(protocol.CodeThreadBusy, "a turn is already running")
	}
	// The turn is claimed before the process is even up: a second prompt
	// racing this one is refused as busy, and the echo pi sends back for
	// this prompt is the turn's first user message whatever else arrives.
	s.Turn, s.Running, s.Interrupted, s.echoed = cmd.ClientMessageID, true, false, false
	s.turnUsage, s.turnCost, s.turnFailed = protocol.Usage{}, 0, false
	s.TurnStarted = time.Now().UTC()
	started := s.TurnStarted
	s.LastActive = time.Now()
	s.Mu.Unlock()

	proc, err := s.ensureRunning(ctx, rec)
	if err != nil {
		s.abandonTurn()
		return err
	}
	request := map[string]any{"type": "prompt", "message": cmd.Text}
	if len(cmd.Images) > 0 {
		request["images"] = promptImages(cmd.Images)
	}
	// The response is pi's preflight verdict; it can arrive after the first
	// events of the turn, which is why the turn was claimed above.
	if _, err := proc.request(ctx, request, requestTimeout); err != nil {
		s.abandonTurn()
		return protocol.Errorf(protocol.CodeAgentUnavailable, "pi refused the prompt: %v", err)
	}
	s.SetState(protocol.StateRunning)
	s.Publish(protocol.TurnStarted(s.ThreadID, cmd.ClientMessageID, started))
	return nil
}

// abandonTurn gives up a turn pi never accepted; no event of it was published.
func (s *session) abandonTurn() {
	s.Mu.Lock()
	s.Turn, s.Running, s.Interrupted = "", false, false
	s.TurnStarted = time.Time{}
	s.Mu.Unlock()
	s.SetState(protocol.StateIdle)
}

func (s *session) interrupt(ctx context.Context) error {
	s.Mu.Lock()
	proc, running := s.Proc, s.Running
	if running {
		s.Interrupted = true
	}
	s.Mu.Unlock()
	if proc == nil || !running {
		return nil
	}
	// An extension blocked on a dialog never lets the run settle, so the
	// dialogs are cancelled before pi is asked to stop.
	s.cancelPending()
	if _, err := proc.request(ctx, map[string]any{"type": "abort"}, requestTimeout); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "abort failed: %v", err)
	}
	return nil
}

func (s *session) steer(ctx context.Context, text string) error {
	proc := s.process()
	if proc == nil {
		return protocol.Errorf(protocol.CodeNoRunningTurn, "no turn is running")
	}
	if _, err := proc.request(ctx, map[string]any{"type": "steer", "message": text}, requestTimeout); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "steer failed: %v", err)
	}
	return nil
}

// applyOptions pushes the model and the thinking level to a live process; a
// cold thread only needed the record, which the service stored. Whatever pi
// made of them is read back, so a refused model or a clamped level does not
// stay in the row.
func (s *session) applyOptions(ctx context.Context, rec chat.ThreadRecord) error {
	proc := s.process()
	if proc == nil {
		return nil
	}
	var failure error
	cfg := s.modelConfig()
	model := rec.Options.Model
	if cfg.Active() {
		id := providerID + "/" + cfg.Model
		model = &id
	}
	if model != nil {
		provider, modelID := splitModel(*model)
		request := map[string]any{"type": "set_model", "provider": provider, "modelId": modelID}
		if _, err := proc.request(ctx, request, requestTimeout); err != nil {
			failure = protocol.Errorf(protocol.CodeOptionInvalid, "cannot set model %s: %v", *model, err)
		}
	}
	if level := rec.Options.Setting("thinking"); level != "" && failure == nil {
		request := map[string]any{"type": "set_thinking_level", "level": level}
		if _, err := proc.request(ctx, request, requestTimeout); err != nil {
			failure = protocol.Errorf(protocol.CodeOptionInvalid, "cannot set thinking level %s: %v", level, err)
		}
	}
	raw, err := proc.request(ctx, map[string]any{"type": "get_state"}, requestTimeout)
	if err != nil && failure == nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "pi did not answer get_state: %v", err)
	}
	var state sessionState
	if err == nil {
		if err := json.Unmarshal(raw, &state); err != nil && failure == nil {
			return protocol.Errorf(protocol.CodeAgentUnavailable, "pi returned a state this build cannot read: %v", err)
		}
		s.reconcile(state)
	}
	return failure
}

func (s *session) respond(requestID string, decision protocol.InteractionDecision) error {
	s.Mu.Lock()
	p, ok := s.pending[requestID]
	delete(s.pending, requestID)
	proc, running := s.Proc, s.Running
	s.Mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	if proc == nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", harness.ErrGone)
	}
	if err := proc.Send(uiResponse(requestID, p.method, decision)); err != nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return protocol.Errorf(protocol.CodeAgentUnavailable, "cannot answer pi: %v", err)
	}
	s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, &decision))
	if running {
		s.SetState(protocol.StateRunning)
	}
	return nil
}

// cancelPending ends every unanswered dialog, which is what an interrupt, a
// finished turn or a dead process does to them. The extension sees each one
// as cancelled, which is its default answer.
func (s *session) cancelPending() {
	s.Mu.Lock()
	waiting := s.pending
	s.pending = map[string]*pending{}
	proc := s.Proc
	s.Mu.Unlock()
	for id := range waiting {
		if proc != nil {
			_ = proc.Send(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true})
		}
		s.Publish(protocol.InteractionResolved(s.ThreadID, id, nil))
	}
}

// --- incoming ---

func (s *session) onEvent(kind string, raw json.RawMessage) {
	s.Mu.Lock()
	s.LastActive = time.Now()
	s.Mu.Unlock()

	switch kind {
	case "agent_start":
		s.openTurn()
	case "message_start":
		s.onMessageStart(raw)
	case "message_update":
		s.onMessageUpdate(raw)
	case "message_end":
		s.onMessageEnd(raw)
	case "tool_execution_update":
		s.onToolUpdate(raw)
	case "agent_settled":
		s.onSettled()
	case "compaction_end":
		s.onCompaction(raw)
	case "auto_retry_start":
		s.onRetry(raw)
	case "thinking_level_changed":
		s.onThinkingChanged(raw)
	}
}

// openTurn covers the turn nobody prompted: an extension can drive the agent
// on its own, and content arriving with no prompt behind it is bracketed like
// any other turn, with an empty client_message_id saying it was not the
// owner's.
func (s *session) openTurn() {
	s.Mu.Lock()
	if s.Running {
		s.Mu.Unlock()
		return
	}
	s.Turn, s.Running, s.Interrupted, s.echoed = "", true, false, false
	s.turnUsage, s.turnCost, s.turnFailed = protocol.Usage{}, 0, false
	s.TurnStarted = time.Now().UTC()
	started := s.TurnStarted
	s.Mu.Unlock()
	s.Publish(protocol.TurnStarted(s.ThreadID, "", started))
	s.SetState(protocol.StateRunning)
}

type messageEvent struct {
	Message agentMessage `json:"message"`
}

func (s *session) onMessageStart(raw json.RawMessage) {
	var env messageEvent
	if json.Unmarshal(raw, &env) != nil || env.Message.Role != "assistant" {
		return
	}
	s.Mu.Lock()
	s.messageID = env.Message.id()
	s.blockTools = map[int]string{}
	s.Mu.Unlock()
}

// updateEvent is a message_update as pi writes it over RPC: the delta alone,
// without the partial message, plus the call id and name on toolcall_start.
type updateEvent struct {
	Event struct {
		Type         string `json:"type"`
		ContentIndex int    `json:"contentIndex"`
		Delta        string `json:"delta"`
		ID           string `json:"id"`
		ToolName     string `json:"toolName"`
		ToolCall     struct {
			ID        string          `json:"id"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"toolCall"`
	} `json:"assistantMessageEvent"`
}

func (s *session) onMessageUpdate(raw json.RawMessage) {
	var env updateEvent
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	event := env.Event
	s.Mu.Lock()
	if event.Type == "toolcall_start" {
		s.blockTools[event.ContentIndex] = event.ID
	}
	messageID, toolUseID := s.messageID, s.blockTools[event.ContentIndex]
	s.Mu.Unlock()

	switch event.Type {
	case "text_delta":
		s.Publish(protocol.TextDelta(s.ThreadID, messageID, event.ContentIndex, event.Delta, nil))
	case "thinking_delta":
		s.Publish(protocol.ThinkingDelta(s.ThreadID, messageID, event.ContentIndex, event.Delta, nil))
	case "toolcall_start":
		s.Publish(protocol.ToolUseStart(s.ThreadID, messageID, event.ContentIndex, event.ID, event.ToolName, toolKind(event.ToolName), nil))
	case "toolcall_delta":
		if toolUseID != "" {
			s.Publish(protocol.ToolInputDelta(s.ThreadID, toolUseID, event.Delta))
		}
	case "toolcall_end":
		input := event.ToolCall.Arguments
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		s.Publish(protocol.ToolUseEnd(s.ThreadID, event.ToolCall.ID, input))
	}
}

// onMessageEnd settles one message. The owner's prompt comes back from pi as
// the turn's first user message and is claimed by its client_message_id; a
// later user message is a steer. An assistant message adds to the turn's
// usage and cost, and says how full the window is now.
func (s *session) onMessageEnd(raw json.RawMessage) {
	var env messageEvent
	if json.Unmarshal(raw, &env) != nil {
		s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrUnrenderable, "unreadable message from pi", false))
		return
	}
	m := env.Message

	var clientMessageID *string
	var window *protocol.ContextUsage
	var spent *protocol.Usage
	s.Mu.Lock()
	turn := s.Turn
	switch m.Role {
	case "user":
		if !s.echoed && s.Turn != "" {
			clientMessageID = protocol.Ptr(s.Turn)
		}
		s.echoed = true
	case "assistant":
		if m.Usage != nil {
			s.turnUsage.Add(protocol.Usage{
				InputTokens:      m.Usage.Input,
				OutputTokens:     m.Usage.Output,
				CacheReadTokens:  m.Usage.CacheRead,
				CacheWriteTokens: m.Usage.CacheWrite,
				ReasoningTokens:  m.Usage.Reasoning,
			})
			s.turnCost += m.Usage.Cost.Total
			total := s.turnUsage
			spent = &total
		}
		if m.StopReason == "error" {
			s.turnFailed = true
		}
		// An aborted or failed response reports no usable usage; the window
		// reading stays at the last complete response.
		if m.Usage != nil && m.StopReason != "error" && m.StopReason != "aborted" && s.contextWindow > 0 {
			usage := protocol.ContextUsage{
				TotalTokens: contextTokens(*m.Usage),
				MaxTokens:   s.contextWindow,
				Categories:  []protocol.ContextCategory{},
			}
			s.contextUsage = &usage
			window = &usage
		}
	case "toolResult":
		delete(s.toolOutput, m.ToolCallID)
	}
	s.Mu.Unlock()

	if entry, ok := messageEntry(s.ThreadID, m, clientMessageID); ok {
		s.Publish(entry)
	}
	if m.Role != "assistant" {
		return
	}
	if m.StopReason == "error" {
		message := cmp.Or(m.ErrorMessage, "pi reported an error without a message")
		s.Publish(protocol.StreamError(s.ThreadID, classify(message), message, false))
	}
	if window != nil {
		s.Publish(protocol.ContextUsageChanged(s.ThreadID, *window))
	}
	if spent != nil {
		s.Publish(protocol.TurnUsage(s.ThreadID, turn, *spent))
	}
}

type toolUpdateEvent struct {
	ToolCallID    string `json:"toolCallId"`
	PartialResult struct {
		Content []contentPart `json:"content"`
	} `json:"partialResult"`
}

// onToolUpdate turns pi's cumulative output snapshots into deltas. A snapshot
// that does not extend the previous one -- pi truncates long output from the
// front -- is sent whole.
func (s *session) onToolUpdate(raw json.RawMessage) {
	var env toolUpdateEvent
	if json.Unmarshal(raw, &env) != nil || env.ToolCallID == "" {
		return
	}
	var text strings.Builder
	for _, part := range env.PartialResult.Content {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	snapshot := text.String()

	s.Mu.Lock()
	previous := s.toolOutput[env.ToolCallID]
	s.toolOutput[env.ToolCallID] = snapshot
	s.Mu.Unlock()

	delta := snapshot
	if strings.HasPrefix(snapshot, previous) {
		delta = snapshot[len(previous):]
	}
	if delta == "" {
		return
	}
	s.Publish(protocol.ToolOutputDelta(s.ThreadID, env.ToolCallID, delta))
}

// onSettled closes the turn. agent_settled is pi's word that nothing more
// will happen on its own -- no retry, no queued follow-up -- so it is the
// turn boundary rather than agent_end, which a retry can follow.
func (s *session) onSettled() {
	s.cancelPending()

	s.Mu.Lock()
	if !s.Running {
		s.Mu.Unlock()
		return
	}
	turn := s.Turn
	status := protocol.TurnCompleted
	switch {
	case s.Interrupted:
		status = protocol.TurnInterrupted
	case s.turnFailed:
		status = protocol.TurnFailed
	}
	spent, cost := s.turnUsage, s.turnCost
	summary := protocol.TurnSummary{
		Status: status, Usage: &spent, CostUSD: &cost,
		StartedAt: s.TurnStarted, FinishedAt: time.Now().UTC(),
	}
	s.lastTurn = &summary
	s.TurnStarted = time.Time{}
	s.Turn, s.Running, s.Interrupted, s.messageID = "", false, false, ""
	s.blockTools = map[int]string{}
	s.Mu.Unlock()

	s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
	s.SetState(protocol.StateIdle)
	s.Deps.Registry.Touch(s.ThreadID)
}

type compactionEvent struct {
	Reason string `json:"reason"`
	Result *struct {
		TokensBefore         int  `json:"tokensBefore"`
		EstimatedTokensAfter *int `json:"estimatedTokensAfter"`
	} `json:"result"`
}

func (s *session) onCompaction(raw json.RawMessage) {
	var env compactionEvent
	if json.Unmarshal(raw, &env) != nil || env.Result == nil {
		return
	}
	reason := protocol.CompactAuto
	if env.Reason == "manual" {
		reason = protocol.CompactManual
	}
	s.Publish(protocol.ContextBoundary(s.ThreadID, reason, protocol.Ptr(env.Result.TokensBefore)))

	if env.Result.EstimatedTokensAfter == nil {
		return
	}
	s.Mu.Lock()
	if s.contextUsage == nil {
		s.Mu.Unlock()
		return
	}
	usage := *s.contextUsage
	usage.TotalTokens = *env.Result.EstimatedTokensAfter
	s.contextUsage = &usage
	s.Mu.Unlock()
	s.Publish(protocol.ContextUsageChanged(s.ThreadID, usage))
}

type retryEvent struct {
	Attempt      int    `json:"attempt"`
	MaxAttempts  int    `json:"maxAttempts"`
	DelayMs      int    `json:"delayMs"`
	ErrorMessage string `json:"errorMessage"`
}

// onRetry surfaces pi's automatic retry, which it only does for transient
// provider failures such as an overloaded or rate-limited endpoint.
func (s *session) onRetry(raw json.RawMessage) {
	var env retryEvent
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	s.Publish(protocol.Notice(s.ThreadID, protocol.NoticeRateLimit,
		fmt.Sprintf("%s; retrying in %ds (attempt %d/%d)", env.ErrorMessage, env.DelayMs/1000, env.Attempt, env.MaxAttempts)))
}

// onThinkingChanged follows a level pi changed on its own, which it does when
// a model change makes the current level impossible.
func (s *session) onThinkingChanged(raw json.RawMessage) {
	var env struct {
		Level string `json:"level"`
	}
	if json.Unmarshal(raw, &env) != nil || env.Level == "" {
		return
	}
	s.Deps.Registry.Update(s.ThreadID, func(rec *chat.ThreadRecord) { rec.Options.Set("thinking", env.Level) })
}

// onUIRequest turns an extension's dialog into a question the owner answers
// from the browser. Fire-and-forget methods (notify, status, widgets) have no
// place in the transcript and are dropped.
func (s *session) onUIRequest(raw json.RawMessage) {
	var req uiRequest
	if json.Unmarshal(raw, &req) != nil || req.ID == "" || !req.blocking() {
		return
	}
	request := protocol.InteractionRequest{RequestID: req.ID, CreatedAt: time.Now(), Payload: req.question()}
	s.Mu.Lock()
	s.pending[req.ID] = &pending{request: request, method: req.Method}
	s.Mu.Unlock()
	s.Publish(protocol.InteractionRequested(s.ThreadID, request))
	s.SetState(protocol.StateWaitingInput)
}
