package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// session is one thread's live view of a `dsh --profile sdk` subprocess.
// Everything dsh says arrives on its reader goroutine and leaves as protocol
// events; Mu guards the state those events are derived from, and is never held
// across a call into deps, because republishing a row reads the run state back.
type session struct {
	harness.Live[process]
	launcher    func(ctx context.Context, rec chat.ThreadRecord, cfg protocol.ModelConfig) (launch, error)
	modelConfig func() protocol.ModelConfig
	// launched is the route fingerprint the live process was initialized with;
	// changing the model or reasoning effort starts a fresh process.
	launched string
	// initializing marks the launch handshake, whose failure the prompt path
	// reports itself rather than as a mid-turn crash.
	initializing bool

	pending map[string]*pending
	// echoed says the owner's prompt has already come back as the turn's user
	// message.
	echoed               bool
	turnStartedPublished bool
	turnUsage            protocol.Usage
	contextWindow        int
	contextUsage         *protocol.ContextUsage
	lastTurn             *protocol.TurnSummary
	toolInputs           map[string]json.RawMessage
}

func newSession(threadID string, deps chat.Deps, launcher func(context.Context, chat.ThreadRecord, protocol.ModelConfig) (launch, error), modelConfig func() protocol.ModelConfig) *session {
	if modelConfig == nil {
		modelConfig = func() protocol.ModelConfig { return protocol.ModelConfig{} }
	}
	return &session{
		Live:        harness.NewLive[process](threadID, deps),
		launcher:    launcher,
		modelConfig: modelConfig,
		pending:     map[string]*pending{},
		toolInputs:  map[string]json.RawMessage{},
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
	lc, err := s.launcher(ctx, rec, s.modelConfig())
	if err != nil {
		return nil, err
	}
	s.Mu.Lock()
	proc, launched := s.Proc, s.launched
	s.Mu.Unlock()
	if proc != nil && launched == lc.route.fingerprint {
		return proc, nil
	}
	if proc != nil {
		// A route change needs a fresh initialize; the session log keeps the
		// conversation. Stopping clears the slot first so this planned exit is
		// not mistaken for a crash.
		s.StopProcess((*process).Stop)
	}
	return s.startProcess(ctx, lc, rec)
}

func (s *session) startProcess(ctx context.Context, lc launch, rec chat.ThreadRecord) (*process, error) {
	s.SetState(protocol.StateStarting)
	proc, err := start(lc.spec, handlers{
		onNotification: s.onNotification,
		onRequest:      s.onRequest,
		onExit:         s.onExit,
	})
	if err != nil {
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	s.Mu.Lock()
	s.Proc = proc
	s.launched = lc.route.fingerprint
	s.initializing = true
	s.Mu.Unlock()

	initParams := map[string]any{
		"cwd":              rec.Cwd,
		"provider":         lc.route.provider,
		"model":            lc.route.model,
		"approvalRequests": true,
		"capabilities":     map[string]any{"userQuestions": true},
	}
	if lc.route.effort != "" {
		initParams["reasoningEffort"] = lc.route.effort
	}
	if _, err := proc.request(ctx, startupTimeout, "initialize", initParams); err != nil {
		s.StopProcess((*process).Stop)
		s.SetState(protocol.StateIdle)
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "dsh did not start: %v", err)
	}
	localID := chat.LocalID(s.ThreadID)
	if sessionExists(localID) {
		if _, err := proc.request(ctx, startupTimeout, "session/resume", map[string]any{"sessionId": localID}); err != nil {
			s.StopProcess((*process).Stop)
			s.SetState(protocol.StateIdle)
			return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "dsh could not resume the session: %v", err)
		}
	}
	s.Mu.Lock()
	s.initializing = false
	s.Mu.Unlock()
	s.SetState(protocol.StateIdle)
	return proc, nil
}

func (s *session) onExit(proc *process, err error) {
	s.settleExit(proc, err)
}

// settleExit finishes a process exit exactly once: the planned stop paths
// clear Proc before stopping, so a late OnExit for an old process sees the
// identity miss and returns. An interrupted turn is closed here because dsh's
// SDK profile has no cancel call; its turn ends when the process goes away.
func (s *session) settleExit(proc *process, err error) {
	s.Mu.Lock()
	if s.Proc != proc {
		s.Mu.Unlock()
		return
	}
	s.Proc = nil
	defer proc.markSettled()
	if s.initializing {
		s.initializing = false
		s.Mu.Unlock()
		s.SetState(protocol.StateIdle)
		return
	}
	wasRunning, interrupted := s.Running, s.Interrupted
	s.Mu.Unlock()

	s.cancelPending(proc)
	if !wasRunning {
		s.SetState(protocol.StateIdle)
		return
	}
	if interrupted {
		s.Mu.Lock()
		turn, summary, ok := s.endTurnLocked(protocol.TurnInterrupted, time.Now().UTC())
		s.Mu.Unlock()
		if ok {
			s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
			s.Deps.Registry.Touch(s.ThreadID)
		}
		s.SetState(protocol.StateIdle)
		return
	}
	message := "the dsh process exited"
	if err != nil {
		message = err.Error()
	}
	s.Mu.Lock()
	s.endTurnLocked(protocol.TurnFailed, time.Now().UTC())
	s.Mu.Unlock()
	s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrHarnessExited, message, true))
	s.SetState(protocol.StateIdle)
}

// endTurnLocked captures and clears the running turn. The caller holds Mu.
func (s *session) endTurnLocked(status protocol.TurnStatus, finished time.Time) (string, protocol.TurnSummary, bool) {
	if !s.Running {
		return "", protocol.TurnSummary{}, false
	}
	spent := s.turnUsage
	summary := protocol.TurnSummary{
		Status: status, Usage: &spent,
		StartedAt: s.TurnStarted, FinishedAt: finished,
	}
	s.lastTurn = &summary
	turn := s.Turn
	s.Turn, s.Running, s.Interrupted, s.TurnStarted = "", false, false, time.Time{}
	s.turnStartedPublished = false
	s.echoed = false
	s.turnUsage = protocol.Usage{}
	s.toolInputs = map[string]json.RawMessage{}
	return turn, summary, true
}

// --- commands ---

func (s *session) prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	s.Mu.Lock()
	if s.Running {
		s.Mu.Unlock()
		return protocol.Errorf(protocol.CodeThreadBusy, "a turn is already running")
	}
	// The turn is claimed before the process is up: a second prompt racing
	// this one is refused as busy, and the echo dsh sends back belongs to this
	// turn whatever else arrives.
	s.Turn, s.Running, s.Interrupted, s.echoed = cmd.ClientMessageID, true, false, false
	s.turnStartedPublished = false
	s.turnUsage = protocol.Usage{}
	s.TurnStarted = time.Now().UTC()
	started := s.TurnStarted
	s.LastActive = time.Now()
	s.toolInputs = map[string]json.RawMessage{}
	s.Mu.Unlock()

	proc, err := s.ensureRunning(ctx, rec)
	if err != nil {
		s.abandonTurn()
		return err
	}
	params := map[string]any{
		"sessionId":     chat.LocalID(s.ThreadID),
		"contentBlocks": []map[string]any{{"type": "text", "text": cmd.Text}},
	}
	// Events of the turn can arrive before this response does, which is why
	// the turn was claimed above and turn/start is published at most once.
	if _, err := proc.request(ctx, requestTimeout, "session/prompt", params); err != nil {
		s.abandonTurn()
		return protocol.Errorf(protocol.CodeAgentUnavailable, "dsh refused the prompt: %v", err)
	}
	s.Mu.Lock()
	running := s.Running && s.Turn == cmd.ClientMessageID
	publishStart := running && !s.turnStartedPublished
	if publishStart {
		s.turnStartedPublished = true
	}
	s.Mu.Unlock()
	if running {
		s.SetState(protocol.StateRunning)
		if publishStart {
			s.Publish(protocol.TurnStarted(s.ThreadID, cmd.ClientMessageID, started))
		}
	}
	return nil
}

func (s *session) abandonTurn() {
	s.Mu.Lock()
	s.Turn, s.Running, s.Interrupted = "", false, false
	s.TurnStarted = time.Time{}
	s.turnStartedPublished = false
	s.echoed = false
	s.turnUsage = protocol.Usage{}
	s.toolInputs = map[string]json.RawMessage{}
	s.Mu.Unlock()
	s.SetState(protocol.StateIdle)
}

func (s *session) interrupt(_ context.Context) error {
	s.Mu.Lock()
	proc, running := s.Proc, s.Running
	if running {
		s.Interrupted = true
	}
	s.Mu.Unlock()
	if proc == nil || !running {
		return nil
	}
	// Unblock any waiting dialog before the process goes away, then let the
	// exit settle the turn synchronously so a prompt right after sees it idle.
	s.cancelPending(proc)
	proc.Stop()
	s.settleExit(proc, nil)
	<-proc.settled
	return nil
}

func (s *session) respond(ctx context.Context, requestID string, d protocol.InteractionDecision) error {
	s.Mu.Lock()
	p, ok := s.pending[requestID]
	if ok {
		delete(s.pending, requestID)
	}
	proc, running := s.Proc, s.Running
	s.Mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	if proc == nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", harness.ErrGone)
	}
	if err := proc.reply(p.rpcID, p.result(d)); err != nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return protocol.Errorf(protocol.CodeAgentUnavailable, "cannot answer dsh: %v", err)
	}
	s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, &d))
	if running {
		s.SetState(protocol.StateRunning)
	}
	if d.Type == protocol.DecisionDeny && d.Interrupt {
		return s.interrupt(ctx)
	}
	return nil
}

// cancelPending ends every unanswered dialog, which is what a finished turn,
// an interrupt or a dead process does to them.
func (s *session) cancelPending(proc *process) {
	s.Mu.Lock()
	waiting := s.pending
	s.pending = map[string]*pending{}
	s.Mu.Unlock()
	for id, p := range waiting {
		if proc != nil {
			result := map[string]any{"cancelled": true}
			if p.kind == "approval" {
				result = map[string]any{"outcome": "cancelled"}
			}
			_ = proc.reply(p.rpcID, result)
		}
		s.Publish(protocol.InteractionResolved(s.ThreadID, id, nil))
	}
}

// --- incoming ---

func (s *session) onNotification(method string, params json.RawMessage) {
	localID := chat.LocalID(s.ThreadID)
	switch method {
	case "session.event":
		var note struct {
			SessionID string       `json:"sessionId"`
			Event     sessionEvent `json:"event"`
		}
		if json.Unmarshal(params, &note) != nil || note.SessionID != localID {
			return
		}
		s.Mu.Lock()
		s.LastActive = time.Now()
		s.Mu.Unlock()
		s.onEvent(note.Event)
	case "user-question.cancelled":
		var note struct {
			RequestID string `json:"requestId"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(params, &note) != nil || note.SessionID != localID || note.RequestID == "" {
			return
		}
		s.onQuestionCancelled(note.RequestID)
	case "session.status":
		var note struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(params, &note) == nil && note.SessionID == localID {
			s.Mu.Lock()
			s.LastActive = time.Now()
			s.Mu.Unlock()
		}
	}
}

type approvalRequestParams struct {
	SessionID string `json:"sessionId"`
	ToolName  string `json:"toolName"`
	CallID    string `json:"callId"`
	Reason    string `json:"reason"`
}

type userQuestionRequestParams struct {
	RequestID string        `json:"requestId"`
	SessionID string        `json:"sessionId"`
	Questions []askQuestion `json:"questions"`
}

func (s *session) onRequest(proc *process, method string, rpcID, params json.RawMessage) {
	switch method {
	case "approval/request":
		s.onApproval(proc, rpcID, params)
	case "user-question/ask":
		s.onUserQuestion(proc, rpcID, params)
	default:
		_ = proc.replyError(rpcID, -32601, "method not found: "+method)
	}
}

func (s *session) onApproval(proc *process, rpcID, raw json.RawMessage) {
	var params approvalRequestParams
	if json.Unmarshal(raw, &params) != nil || params.SessionID != chat.LocalID(s.ThreadID) {
		_ = proc.reply(rpcID, map[string]any{"outcome": "cancelled"})
		return
	}
	requestID := "approval-" + strings.Trim(strings.TrimSpace(string(rpcID)), `"`)
	toolUseID := params.CallID
	if toolUseID == "" {
		toolUseID = requestID
	}
	input := json.RawMessage("{}")
	if params.CallID != "" {
		s.Mu.Lock()
		if stored, ok := s.toolInputs[params.CallID]; ok {
			input = stored
		}
		s.Mu.Unlock()
	}
	request := protocol.InteractionRequest{
		RequestID: requestID, CreatedAt: time.Now().UTC(),
		Payload: protocol.PermissionPayload{
			PayloadKind: protocol.InteractionPermission,
			ToolUseID:   toolUseID, ToolName: params.ToolName,
			ToolKind: toolKind(params.ToolName), ToolInput: input,
			Suggestions: []protocol.PermissionSuggestion{},
		},
	}
	s.Mu.Lock()
	s.pending[requestID] = &pending{request: request, rpcID: rpcID, kind: "approval"}
	s.Mu.Unlock()
	s.Publish(protocol.InteractionRequested(s.ThreadID, request))
	s.SetState(protocol.StateWaitingInput)
}

func (s *session) onUserQuestion(proc *process, rpcID, raw json.RawMessage) {
	var params userQuestionRequestParams
	if json.Unmarshal(raw, &params) != nil || len(params.Questions) == 0 || params.SessionID != chat.LocalID(s.ThreadID) {
		_ = proc.reply(rpcID, map[string]any{"cancelled": true})
		return
	}
	requestID := params.RequestID
	if requestID == "" {
		requestID = "question-" + strings.Trim(strings.TrimSpace(string(rpcID)), `"`)
	}
	request := protocol.InteractionRequest{RequestID: requestID, CreatedAt: time.Now().UTC()}
	p := &pending{rpcID: rpcID, questions: params.Questions}
	if q, ok := planReview(params.Questions); ok {
		p.kind = "plan"
		p.approveLabel = q.Intent.Approve
		if p.approveLabel == "" {
			for _, option := range q.Options {
				if strings.EqualFold(option.Label, "Approve") {
					p.approveLabel = option.Label
					break
				}
			}
		}
		request.Payload = planPayload(q)
	} else {
		p.kind = "question"
		request.Payload = questionPayload(params.Questions)
	}
	p.request = request
	s.Mu.Lock()
	s.pending[requestID] = p
	s.Mu.Unlock()
	s.Publish(protocol.InteractionRequested(s.ThreadID, request))
	s.SetState(protocol.StateWaitingInput)
}

func (s *session) onQuestionCancelled(requestID string) {
	s.Mu.Lock()
	_, ok := s.pending[requestID]
	if ok {
		delete(s.pending, requestID)
	}
	running := s.Running
	s.Mu.Unlock()
	if !ok {
		return
	}
	s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
	if running {
		s.SetState(protocol.StateRunning)
	}
}

// --- session events ---

func (s *session) onEvent(ev sessionEvent) {
	switch ev.Type {
	case "turn/start":
		s.onTurnStart()
	case "turn/end":
		s.onTurnEnd(ev)
	case "user/message":
		s.onUserMessage(ev)
	case "assistant/message":
		s.onAssistantMessage(ev)
	case "tool/call":
		s.onToolCall(ev)
	case "tool/result":
		s.onToolResult(ev)
	case "request/context":
		s.onRequestContext(ev)
	case "compaction/summary":
		s.onCompaction(ev)
	case "llm/retry":
		s.onRetry(ev)
	}
}

func (s *session) onTurnStart() {
	s.Mu.Lock()
	if s.Running {
		if s.turnStartedPublished {
			s.Mu.Unlock()
			return
		}
		s.turnStartedPublished = true
		turn, started := s.Turn, s.TurnStarted
		s.Mu.Unlock()
		s.Publish(protocol.TurnStarted(s.ThreadID, turn, started))
		s.SetState(protocol.StateRunning)
		return
	}
	// A turn nobody prompted: its events still need the same bracketing, with
	// an empty client_message_id saying it was not the owner's.
	s.Turn, s.Running, s.Interrupted, s.echoed = "", true, false, false
	s.turnStartedPublished = true
	s.turnUsage = protocol.Usage{}
	s.TurnStarted = time.Now().UTC()
	s.toolInputs = map[string]json.RawMessage{}
	started := s.TurnStarted
	s.Mu.Unlock()
	s.Publish(protocol.TurnStarted(s.ThreadID, "", started))
	s.SetState(protocol.StateRunning)
}

func (s *session) onTurnEnd(ev sessionEvent) {
	var data turnEndData
	if json.Unmarshal(ev.Data, &data) != nil {
		return
	}
	status := protocol.TurnCompleted
	var failure *failure
	switch data.Reason.Kind {
	case "completed", "max-tokens":
	case "aborted", "interrupted", "forked":
		status = protocol.TurnInterrupted
	case "error":
		status = protocol.TurnFailed
		failure = data.Reason.Error
	case "blocked":
		status = protocol.TurnFailed
	}
	s.cancelPending(s.process())
	s.Mu.Lock()
	if s.Interrupted {
		status = protocol.TurnInterrupted
	}
	turn, summary, ok := s.endTurnLocked(status, eventTime(ev))
	s.Mu.Unlock()
	if !ok {
		return
	}
	if status == protocol.TurnFailed {
		message := "dsh reported an error without a message"
		code := protocol.ErrOther
		if failure != nil {
			if failure.Message != "" {
				message = failure.Message
			}
			code = classify(failure.Code, failure.Message, failure.Status)
		}
		s.Publish(protocol.StreamError(s.ThreadID, code, message, false))
	}
	s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
	s.SetState(protocol.StateIdle)
	s.Deps.Registry.Touch(s.ThreadID)
}

func (s *session) onUserMessage(ev sessionEvent) {
	var data userMessageData
	if json.Unmarshal(ev.Data, &data) != nil || data.ID == "" || data.Source.Kind != "user" {
		return
	}
	blocks := userBlocks(data.Content)
	if len(blocks) == 0 {
		return
	}
	s.Mu.Lock()
	if !s.Running {
		s.Mu.Unlock()
		return
	}
	var clientID *string
	if !s.echoed && s.Turn != "" {
		clientID = protocol.Ptr(s.Turn)
	}
	s.echoed = true
	s.Mu.Unlock()
	s.Publish(protocol.UserMessage(s.ThreadID, data.ID, blocks, clientID, nil).At(eventTime(ev)))
}

func (s *session) onAssistantMessage(ev sessionEvent) {
	var data assistantMessageData
	if json.Unmarshal(ev.Data, &data) != nil || data.Message.ID == "" {
		return
	}
	blocks := assistantBlocks(data.Message.Content)
	if len(blocks) == 0 {
		return
	}
	var window *protocol.ContextUsage
	var spent *protocol.Usage
	s.Mu.Lock()
	if !s.Running {
		s.Mu.Unlock()
		return
	}
	for _, part := range data.Message.Content {
		if part.Type == "tool-call" && part.ID != "" {
			s.toolInputs[part.ID] = rawInput(part.Arguments)
		}
	}
	turn := s.Turn
	if data.Usage != nil {
		s.turnUsage.Add(data.Usage.protocol())
		total := s.turnUsage
		spent = &total
		if s.contextWindow > 0 {
			usage := protocol.ContextUsage{
				TotalTokens: data.Usage.contextTokens(), MaxTokens: s.contextWindow,
				Categories: []protocol.ContextCategory{},
			}
			s.contextUsage = &usage
			window = &usage
		}
	}
	s.Mu.Unlock()
	s.Publish(protocol.AssistantMessage(s.ThreadID, data.Message.ID, blocks, nil).At(eventTime(ev)))
	if window != nil {
		s.Publish(protocol.ContextUsageChanged(s.ThreadID, *window))
	}
	if spent != nil {
		s.Publish(protocol.TurnUsage(s.ThreadID, turn, *spent))
	}
}

func (s *session) onToolCall(ev sessionEvent) {
	var data toolCallData
	if json.Unmarshal(ev.Data, &data) != nil || data.CallID == "" {
		return
	}
	s.Mu.Lock()
	if s.Running {
		s.toolInputs[data.CallID] = rawInput(data.Arguments)
	}
	s.Mu.Unlock()
}

func (s *session) onToolResult(ev sessionEvent) {
	var data toolResultData
	if json.Unmarshal(ev.Data, &data) != nil || data.Message.ToolCallID == "" {
		return
	}
	s.Mu.Lock()
	if !s.Running {
		s.Mu.Unlock()
		return
	}
	delete(s.toolInputs, data.Message.ToolCallID)
	s.Mu.Unlock()
	blocks := resultBlocks(data.Message.Content)
	isError := data.Message.IsError || data.Error != nil
	if len(blocks) == 0 && data.Error != nil && data.Error.Reason != "" {
		blocks = append(blocks, protocol.Text(data.Error.Reason))
	}
	s.Publish(protocol.ToolResult(s.ThreadID, data.Message.ToolCallID, blocks, isError).At(eventTime(ev)))
}

func (s *session) onRequestContext(ev sessionEvent) {
	var data requestContextData
	if json.Unmarshal(ev.Data, &data) != nil || data.ContextWindow <= 0 {
		return
	}
	s.Mu.Lock()
	s.contextWindow = data.ContextWindow
	if s.contextUsage != nil {
		usage := *s.contextUsage
		usage.MaxTokens = data.ContextWindow
		s.contextUsage = &usage
	}
	s.Mu.Unlock()
}

func (s *session) onCompaction(ev sessionEvent) {
	var data compactionSummaryData
	if json.Unmarshal(ev.Data, &data) != nil {
		return
	}
	reason := protocol.CompactAuto
	if data.SourceCommandID != "" {
		reason = protocol.CompactManual
	}
	s.Publish(protocol.ContextBoundary(s.ThreadID, reason, protocol.Ptr(data.ShadowedTokenCount)))
}

func (s *session) onRetry(ev sessionEvent) {
	var data retryData
	if json.Unmarshal(ev.Data, &data) != nil {
		return
	}
	message := data.Failure.Message
	if message == "" {
		message = "the provider request failed"
	}
	attempt := fmt.Sprintf("attempt %d", data.Retry)
	if data.MaxRetries != nil {
		attempt = fmt.Sprintf("attempt %d/%d", data.Retry, *data.MaxRetries)
	}
	s.Publish(protocol.Notice(s.ThreadID, protocol.NoticeRateLimit,
		fmt.Sprintf("%s; retrying in %ds (%s)", message, data.DelayMs/1000, attempt)))
}
