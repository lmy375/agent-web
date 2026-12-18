package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// session is one thread's live view of a `claude` subprocess. Everything the
// CLI says arrives on its reader goroutine and leaves as protocol events; the
// mutex guards the state those events are derived from.
type session struct {
	harness.Live[process]
	launcher func(rec chat.ThreadRecord, resume bool, cfg protocol.ModelConfig) launch
	// selectedModel turns the model an init message reports into the value the
	// picker offers for it.
	selectedModel func(reported, current string) string
	modelConfig   func() protocol.ModelConfig

	pending map[string]*pending
	// turnUsage is each assistant message's accounting keyed by message id.
	// The CLI writes one assistant line per content block and repeats the
	// message's whole usage on each, so an id is overwritten rather than added.
	turnUsage    map[string]protocol.Usage
	contextUsage *protocol.ContextUsage
	lastTurn     *protocol.TurnSummary
	// backgroundTasks is the live set the CLI last reported. It belongs to one
	// process, so a restart empties it and the next change repopulates it.
	backgroundTasks []protocol.BackgroundTask
	// effort the live process was launched with; changing it needs a restart
	// because it is a CLI flag rather than a control request.
	launchedEffort string
	// launchedModel is the fingerprint of the model configuration the live
	// process was launched with; changing it needs a restart too, because the
	// endpoint arrives through the process environment.
	launchedModel string

	// Per-message stream assembly: which content block index is what.
	messageID  string
	blockTools map[int]string
	// assembled is one message's content blocks as the CLI reveals them: it
	// writes an `assistant` line per block, and assistant_message carries the
	// whole array, so a block's position in it is the index its deltas used.
	assembled map[string][]protocol.ContentBlock
}

func newSession(threadID string, deps chat.Deps, launcher func(chat.ThreadRecord, bool, protocol.ModelConfig) launch, selectedModel func(string, string) string, modelConfig func() protocol.ModelConfig) *session {
	if modelConfig == nil {
		modelConfig = func() protocol.ModelConfig { return protocol.ModelConfig{} }
	}
	return &session{
		Live:            harness.NewLive[process](threadID, deps),
		launcher:        launcher,
		selectedModel:   selectedModel,
		modelConfig:     modelConfig,
		pending:         map[string]*pending{},
		blockTools:      map[int]string{},
		turnUsage:       map[string]protocol.Usage{},
		assembled:       map[string][]protocol.ContentBlock{},
		backgroundTasks: []protocol.BackgroundTask{},
	}
}

// settle puts the session back into the state a finished turn leaves it in:
// still working while background tasks are in flight, because the CLI opens a
// turn of its own the moment one of them reports back.
func (s *session) settle() {
	s.Mu.Lock()
	working := false
	for _, task := range s.backgroundTasks {
		working = working || !task.Ambient
	}
	s.Mu.Unlock()
	if working {
		s.SetState(protocol.StateBackground)
		return
	}
	s.SetState(protocol.StateIdle)
}

func (s *session) liveState() chat.LiveState {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	requests := make([]protocol.InteractionRequest, 0, len(s.pending))
	for _, p := range s.pending {
		requests = append(requests, p.request)
	}
	tasks := make([]protocol.BackgroundTask, len(s.backgroundTasks))
	copy(tasks, s.backgroundTasks)
	var current *protocol.RunningTurn
	if !s.TurnStarted.IsZero() {
		spent := s.spent()
		current = &protocol.RunningTurn{ClientMessageID: s.Turn, StartedAt: s.TurnStarted, Usage: &spent}
	}
	return chat.LiveState{
		Pending:         requests,
		ContextUsage:    s.contextUsage,
		CurrentTurn:     current,
		LastTurn:        s.lastTurn,
		BackgroundTasks: tasks,
	}
}

// spent totals what this turn has cost so far. The caller holds the lock.
func (s *session) spent() protocol.Usage {
	var total protocol.Usage
	for _, one := range s.turnUsage {
		total.Add(one)
	}
	return total
}

// --- lifecycle ---

// ensureRunning starts the subprocess if there is none, or restarts it when the
// effort flag or the model configuration it was launched with no longer matches.
func (s *session) ensureRunning(ctx context.Context, rec chat.ThreadRecord) error {
	cfg := s.modelConfig()
	wantedModel := cfg.Fingerprint()
	s.Mu.Lock()
	live, launched, launchedModel := s.Proc, s.launchedEffort, s.launchedModel
	s.Mu.Unlock()

	wanted := rec.Options.Setting("effort")
	if live != nil && launched == wanted && launchedModel == wantedModel {
		return nil
	}
	if live != nil {
		// Effort is a CLI flag and the model configuration arrives as
		// environment variables, so either change means a new process. The
		// conversation is resumed from the transcript; nothing is lost.
		s.StopProcess((*process).Stop)
	}
	return s.startProcess(ctx, rec, cfg)
}

func (s *session) startProcess(ctx context.Context, rec chat.ThreadRecord, cfg protocol.ModelConfig) error {
	s.SetState(protocol.StateStarting)
	// The task set belongs to the process that reported it, and the new one
	// starts carrying nothing.
	s.setBackgroundTasks(nil)
	proc, err := start(s.launcher(rec, rec.NativeID != "", cfg), handlers{
		onMessage:        s.onMessage,
		onControlRequest: s.onControlRequest,
		onExit:           s.onExit,
	})
	if err != nil {
		s.SetState(protocol.StateIdle)
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}

	s.Mu.Lock()
	s.Proc = proc
	s.launchedEffort = rec.Options.Setting("effort")
	s.launchedModel = cfg.Fingerprint()
	s.Mu.Unlock()

	if _, err := proc.control(ctx, initializeRequest(true), initializeTimeout); err != nil {
		s.StopProcess((*process).Stop)
		return protocol.Errorf(protocol.CodeAgentUnavailable, "claude did not initialize: %v", err)
	}
	s.SetState(protocol.StateIdle)
	return nil
}

// onExit fires when the subprocess is gone. A death mid-turn is a fatal stream
// error the client reconnects from; a death while idle is invisible, because
// the next prompt starts a fresh process and resumes the transcript.
func (s *session) onExit(err error) {
	wasRunning := s.ResetTurn()

	s.resolveAllPending()
	// Whatever the process was carrying died with it.
	s.setBackgroundTasks(nil)
	if wasRunning {
		message := "the claude process exited"
		if err != nil {
			message = err.Error()
		}
		s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrHarnessExited, message, true))
	}
	s.SetState(protocol.StateIdle)
}

// setBackgroundTasks replaces the live set and tells the client, which is the
// shape the CLI asks for: every background_tasks_changed carries the whole set
// after the change, so a missed frame cannot strand a task on screen.
func (s *session) setBackgroundTasks(tasks []protocol.BackgroundTask) {
	if tasks == nil {
		tasks = []protocol.BackgroundTask{}
	}
	s.Mu.Lock()
	unchanged := len(s.backgroundTasks) == 0 && len(tasks) == 0
	s.backgroundTasks = tasks
	s.Mu.Unlock()
	if unchanged {
		return
	}
	s.Publish(protocol.BackgroundTasks(s.ThreadID, tasks))
}

// --- commands ---

func (s *session) prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	s.Mu.Lock()
	if s.Running {
		s.Mu.Unlock()
		return protocol.Errorf(protocol.CodeThreadBusy, "a turn is already running")
	}
	s.Mu.Unlock()

	if err := s.ensureRunning(ctx, rec); err != nil {
		return err
	}

	blocks := promptBlocks(cmd)
	s.Mu.Lock()
	s.Turn, s.Running = cmd.ClientMessageID, true
	s.Interrupted = false
	s.TurnStarted = time.Now().UTC()
	s.turnUsage = map[string]protocol.Usage{}
	started := s.TurnStarted
	s.LastActive = time.Now()
	proc := s.Proc
	s.Mu.Unlock()
	if proc == nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "the claude process is gone")
	}

	message := map[string]any{
		"type":               "user",
		"message":            map[string]any{"role": "user", "content": blocks},
		"parent_tool_use_id": nil,
		"session_id":         rec.NativeID,
	}
	if err := proc.Send(message); err != nil {
		s.Mu.Lock()
		s.Turn, s.Running = "", false
		s.TurnStarted = time.Time{}
		s.Mu.Unlock()
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}

	s.SetState(protocol.StateRunning)
	s.Publish(protocol.TurnStarted(s.ThreadID, cmd.ClientMessageID, started))
	// The CLI does not echo an owner prompt back, so the echo is ours to emit
	// -- and emitting it from the very blocks that were sent means the
	// transcript the browser renders cannot drift from what the model saw.
	id := cmd.ClientMessageID
	s.Publish(protocol.UserMessage(s.ThreadID, "prompt-"+id, protocol.EchoBlocks(cmd), &id, nil))
	return nil
}

// promptBlocks is the content array of the stream-json user message.
func promptBlocks(cmd protocol.ClientCommand) []any {
	blocks := make([]any, 0, len(cmd.Images)+1)
	for _, image := range cmd.Images {
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type": "base64", "media_type": image.MediaType, "data": image.DataBase64,
			},
		})
	}
	if cmd.Text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": cmd.Text})
	}
	return blocks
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
	if _, err := proc.control(ctx, map[string]any{"subtype": "interrupt"}, controlTimeout); err != nil {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "interrupt failed: %v", err)
	}
	return nil
}

// stopTask ends one background task. The CLI answers the control request only
// once it has actually stopped the task and emitted the new set, so nothing
// here has to guess at the outcome.
func (s *session) stopTask(ctx context.Context, taskID string) error {
	s.Mu.Lock()
	proc := s.Proc
	s.Mu.Unlock()
	if proc == nil {
		return protocol.Errorf(protocol.CodeTaskNotFound, "no background task %s", taskID)
	}
	if _, err := proc.control(ctx, map[string]any{"subtype": "stop_task", "task_id": taskID}, controlTimeout); err != nil {
		return protocol.Errorf(protocol.CodeTaskNotFound, "cannot stop task %s: %v", taskID, err)
	}
	return nil
}

// applyOptions pushes model and mode to a live process. Effort is a launch flag
// and is picked up by the restart the next prompt performs; a cold thread has
// nothing to push at all.
func (s *session) applyOptions(ctx context.Context, rec chat.ThreadRecord) error {
	s.Mu.Lock()
	proc := s.Proc
	s.Mu.Unlock()
	if proc == nil {
		return nil
	}
	if rec.Options.Model != nil && !s.modelConfig().Active() {
		if _, err := proc.control(ctx, map[string]any{"subtype": "set_model", "model": *rec.Options.Model}, controlTimeout); err != nil {
			return protocol.Errorf(protocol.CodeOptionInvalid, "cannot set model: %v", err)
		}
	}
	if mode := rec.Options.Setting("permission-mode"); mode != "" {
		request := map[string]any{"subtype": "set_permission_mode", "mode": mode}
		if _, err := proc.control(ctx, request, controlTimeout); err != nil {
			return protocol.Errorf(protocol.CodeOptionInvalid, "cannot set permission mode: %v", err)
		}
	}
	return nil
}

func (s *session) respond(requestID string, decision protocol.InteractionDecision) error {
	// The send happens under Mu so resolveAllPending cannot close the channel
	// between the lookup and the hand-off.
	s.Mu.Lock()
	defer s.Mu.Unlock()
	p, ok := s.pending[requestID]
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	select {
	case p.answered <- decision:
		delete(s.pending, requestID)
		return nil
	default:
		return protocol.Errorf(protocol.CodeInteractionNotPending, "interaction %s was already answered", requestID)
	}
}

// --- incoming ---

// onControlRequest answers the CLI. Only can_use_tool is expected: hooks and
// SDK-side MCP servers are not configured, so anything else is refused rather
// than left to time out.
func (s *session) onControlRequest(requestID, subtype string, payload json.RawMessage) {
	s.Mu.Lock()
	proc := s.Proc
	s.Mu.Unlock()
	if proc == nil {
		return
	}
	if subtype != "can_use_tool" {
		_ = proc.replyError(requestID, fmt.Sprintf("unsupported control request %q", subtype))
		return
	}
	var request canUseToolRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		_ = proc.replyError(requestID, "unreadable can_use_tool request")
		return
	}

	p := newPending(requestID, request)
	s.Mu.Lock()
	s.pending[requestID] = p
	s.Mu.Unlock()
	s.Publish(protocol.InteractionRequested(s.ThreadID, p.request))
	s.SetState(protocol.StateWaitingInput)

	// Block this one goroutine until the owner answers or the turn ends; the
	// CLI is waiting on the response and has nothing else to say meanwhile.
	go func() {
		decision, answered := <-p.answered
		s.Mu.Lock()
		delete(s.pending, requestID)
		stillRunning := s.Running
		s.Mu.Unlock()

		if !answered {
			// resolveAllPending closed the channel: the turn ended first.
			_ = proc.reply(requestID, map[string]any{"behavior": "deny", "message": "The turn ended before a decision was made."})
			s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
			return
		}
		_ = proc.reply(requestID, p.controlReply(decision))
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, &decision))
		if stillRunning {
			s.SetState(protocol.StateRunning)
		}
	}()
}

// resolveAllPending ends every unanswered request, which is what an interrupt
// or a finished turn does to them.
func (s *session) resolveAllPending() {
	// Entries are removed as they are closed, under the same lock respond
	// sends under, so a second call never closes a channel twice and a late
	// answer never lands on a closed channel.
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for id, p := range s.pending {
		delete(s.pending, id)
		close(p.answered)
	}
}

func (s *session) onMessage(kind string, raw json.RawMessage) {
	s.Mu.Lock()
	s.LastActive = time.Now()
	s.Mu.Unlock()

	switch kind {
	case "stream_event":
		s.openTurn()
		s.onStreamEvent(raw)
	case "assistant":
		s.openTurn()
		s.onAssistant(raw)
	case "user":
		s.openTurn()
		s.onUser(raw)
	case "result":
		s.onResult(raw)
	case "system":
		s.onSystem(raw)
	case "rate_limit_event":
		s.onRateLimit(raw)
	}
}

// openTurn covers the turn nobody asked for: when a background task reports
// back, the CLI feeds itself the notification and answers it, so turn content
// arrives with no prompt behind it. The turn is bracketed like any other, with
// an empty client_message_id saying it was not the owner's.
func (s *session) openTurn() {
	s.Mu.Lock()
	if s.Running {
		s.Mu.Unlock()
		return
	}
	s.Turn, s.Running = "", true
	s.TurnStarted = time.Now().UTC()
	s.turnUsage = map[string]protocol.Usage{}
	started := s.TurnStarted
	s.Mu.Unlock()
	s.Publish(protocol.TurnStarted(s.ThreadID, "", started))
	s.SetState(protocol.StateRunning)
}

type streamEnvelope struct {
	Event struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		ContentBlock rawBlock `json:"content_block"`
		Delta        struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	} `json:"event"`
	ParentToolUseID *string `json:"parent_tool_use_id"`
}

func (s *session) onStreamEvent(raw json.RawMessage) {
	var env streamEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	event, parent := env.Event, env.ParentToolUseID

	switch event.Type {
	case "message_start":
		s.Mu.Lock()
		s.messageID = event.Message.ID
		s.blockTools = map[int]string{}
		s.Mu.Unlock()

	case "content_block_start":
		if event.ContentBlock.Type != "tool_use" {
			return
		}
		s.Mu.Lock()
		s.blockTools[event.Index] = event.ContentBlock.ID
		messageID := s.messageID
		s.Mu.Unlock()
		s.Publish(protocol.ToolUseStart(s.ThreadID, messageID, event.Index,
			event.ContentBlock.ID, event.ContentBlock.Name, toolKind(event.ContentBlock.Name), parent))

	case "content_block_delta":
		s.Mu.Lock()
		messageID, toolUseID := s.messageID, s.blockTools[event.Index]
		s.Mu.Unlock()
		switch event.Delta.Type {
		case "text_delta":
			s.Publish(protocol.TextDelta(s.ThreadID, messageID, event.Index, event.Delta.Text, parent))
		case "thinking_delta":
			s.Publish(protocol.ThinkingDelta(s.ThreadID, messageID, event.Index, event.Delta.Thinking, parent))
		case "input_json_delta":
			if toolUseID != "" {
				s.Publish(protocol.ToolInputDelta(s.ThreadID, toolUseID, event.Delta.PartialJSON))
			}
		}
	}
}

type assistantEnvelope struct {
	Message         rawMessage `json:"message"`
	ParentToolUseID *string    `json:"parent_tool_use_id"`
}

func (s *session) onAssistant(raw json.RawMessage) {
	var env assistantEnvelope
	if json.Unmarshal(raw, &env) != nil {
		s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrUnrenderable, "unreadable assistant message", false))
		return
	}
	blocks := env.Message.blocks()
	// A tool call's input is only complete here, so this is where it settles.
	for _, block := range blocks {
		if block.Type == "tool_use" {
			input := block.Input
			if len(input) == 0 {
				input = json.RawMessage("{}")
			}
			s.Publish(protocol.ToolUseEnd(s.ThreadID, block.ID, input))
		}
	}
	s.Mu.Lock()
	settled := s.assembled[env.Message.ID]
	whole := make([]protocol.ContentBlock, 0, len(settled)+len(blocks))
	whole = append(append(whole, settled...), contentBlocks(blocks)...)
	s.assembled[env.Message.ID] = whole
	turn, running := s.Turn, s.Running
	var spent *protocol.Usage
	if reported := usage(env.Message.Usage); reported != nil && running {
		s.turnUsage[env.Message.ID] = *reported
		total := s.spent()
		spent = &total
	}
	s.Mu.Unlock()
	s.Publish(protocol.AssistantMessage(s.ThreadID, env.Message.ID, whole, env.ParentToolUseID))
	if spent != nil {
		s.Publish(protocol.TurnUsage(s.ThreadID, turn, *spent))
	}
}

type userEnvelope struct {
	Message         rawMessage `json:"message"`
	ParentToolUseID *string    `json:"parent_tool_use_id"`
	UUID            string     `json:"uuid"`
}

// onUser splits what the CLI calls a user message: tool results become their own
// events, and anything else is a message the harness synthesized, since an owner
// prompt is echoed at the point it is sent.
func (s *session) onUser(raw json.RawMessage) {
	var env userEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	blocks := env.Message.blocks()
	for _, block := range blocks {
		if block.Type == "tool_result" {
			s.Publish(protocol.ToolResult(s.ThreadID, block.ToolUseID, resultContent(block.Content), block.IsError))
		}
	}
	if visible := userBlocks(blocks); len(visible) > 0 {
		s.Publish(protocol.UserMessage(s.ThreadID, env.UUID, visible, nil, env.ParentToolUseID))
	}
}

func (s *session) onResult(raw json.RawMessage) {
	var result rawResult
	_ = json.Unmarshal(raw, &result)

	s.resolveAllPending()

	s.Mu.Lock()
	turn, interrupted := s.Turn, s.Interrupted
	s.Turn, s.Running, s.Interrupted = "", false, false
	summary := turnSummary(result, interrupted)
	// The CLI's result line is the authority on what the whole turn cost; the
	// per-message totals only carry the count while it is still running.
	if summary.Usage == nil {
		spent := s.spent()
		summary.Usage = &spent
	}
	summary.StartedAt, summary.FinishedAt = s.TurnStarted, time.Now().UTC()
	s.TurnStarted = time.Time{}
	s.turnUsage = map[string]protocol.Usage{}
	s.lastTurn = &summary
	// Every message of the turn is complete; nothing is left to append to.
	s.assembled = map[string][]protocol.ContentBlock{}
	s.Mu.Unlock()

	if code, message, failed := resultError(result); failed && !interrupted {
		s.Publish(protocol.StreamError(s.ThreadID, code, message, false))
	}
	s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
	s.settle()
	s.Deps.Registry.Touch(s.ThreadID)
	go s.refreshContextUsage()
}

// refreshContextUsage asks the CLI what the window holds now. It is a control
// request rather than an event in any harness, which is why the protocol also
// exposes it as part of the thread detail.
func (s *session) refreshContextUsage() {
	s.Mu.Lock()
	proc := s.Proc
	s.Mu.Unlock()
	if proc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	response, err := proc.control(ctx, map[string]any{"subtype": "get_context_usage"}, controlTimeout)
	if err != nil {
		return
	}
	var raw rawContextUsage
	if json.Unmarshal(response, &raw) != nil || raw.MaxTokens == 0 {
		return
	}
	usage := contextUsage(raw)
	s.Mu.Lock()
	s.contextUsage = &usage
	s.Mu.Unlock()
	s.Publish(protocol.ContextUsageChanged(s.ThreadID, usage))
}

type systemEnvelope struct {
	Subtype        string `json:"subtype"`
	SessionID      string `json:"session_id"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
	// status messages carry the mode under a different name
	Mode            string `json:"mode"`
	Trigger         string `json:"trigger"`
	PreTokens       *int   `json:"pre_tokens"`
	CompactMetadata *struct {
		Trigger   string `json:"trigger"`
		PreTokens *int   `json:"pre_tokens"`
	} `json:"compact_metadata"`
	// background_tasks_changed carries the whole live set after the change.
	Tasks []struct {
		TaskID      string `json:"task_id"`
		TaskType    string `json:"task_type"`
		Description string `json:"description"`
		Ambient     bool   `json:"ambient"`
	} `json:"tasks"`
	// task_notification
	TaskID  string `json:"task_id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

func (s *session) onSystem(raw json.RawMessage) {
	var env systemEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	switch env.Subtype {
	case "init":
		// The CLI is the authority on the session id and on which model and
		// mode it actually came up with; the row follows it, not the reverse.
		// The model configuration is read before the transaction, which holds
		// the registry's only connection.
		cfg := s.modelConfig()
		s.Deps.Registry.Update(s.ThreadID, func(rec *chat.ThreadRecord) {
			if env.SessionID != "" {
				rec.NativeID = env.SessionID
			}
			if cfg.Active() {
				rec.Options.Model = protocol.Ptr(cfg.Model)
			} else if env.Model != "" {
				current := ""
				if rec.Options.Model != nil {
					current = *rec.Options.Model
				}
				if model := s.selectedModel(env.Model, current); model != "" {
					rec.Options.Model = &model
				}
			}
			if env.PermissionMode != "" {
				rec.Options.Set("permission-mode", modeAsFlag(env.PermissionMode))
			}
		})
	case "compact_boundary":
		reason, tokens := protocol.CompactAuto, env.PreTokens
		trigger := env.Trigger
		if env.CompactMetadata != nil {
			trigger = env.CompactMetadata.Trigger
			tokens = env.CompactMetadata.PreTokens
		}
		if trigger == "manual" {
			reason = protocol.CompactManual
		}
		s.Publish(protocol.ContextBoundary(s.ThreadID, reason, tokens))
	case "status":
		// The owner can change the mode inside the CLI (a plan approval does);
		// the row has to follow.
		if env.Mode != "" {
			s.Deps.Registry.Update(s.ThreadID, func(rec *chat.ThreadRecord) { rec.Options.Set("permission-mode", modeAsFlag(env.Mode)) })
		}
	case "background_tasks_changed":
		tasks := make([]protocol.BackgroundTask, 0, len(env.Tasks))
		for _, task := range env.Tasks {
			tasks = append(tasks, protocol.BackgroundTask{
				TaskID:      task.TaskID,
				TaskType:    task.TaskType,
				Description: task.Description,
				Ambient:     task.Ambient,
			})
		}
		s.setBackgroundTasks(tasks)
		// Between turns the set is what decides whether the thread is still
		// working; during one the turn already says so.
		s.Mu.Lock()
		running := s.Running
		s.Mu.Unlock()
		if !running {
			s.settle()
		}
	case "task_notification":
		s.Publish(protocol.BackgroundTaskFinished(s.ThreadID, env.TaskID, taskStatus(env.Status), env.Summary))
	}
}

// taskStatus maps the CLI's terminal status onto the protocol's. A status this
// build has not seen reads as a failure, which is the honest reading of a task
// that ended on something other than completion.
func taskStatus(status string) protocol.TaskStatus {
	switch status {
	case "completed":
		return protocol.TaskCompleted
	case "stopped":
		return protocol.TaskStopped
	}
	return protocol.TaskFailed
}

type rateLimitEnvelope struct {
	Info struct {
		Status        string `json:"status"`
		RateLimitType string `json:"rateLimitType"`
	} `json:"rate_limit_info"`
}

func (s *session) onRateLimit(raw json.RawMessage) {
	var env rateLimitEnvelope
	if json.Unmarshal(raw, &env) != nil || env.Info.Status == "allowed" {
		return
	}
	s.Publish(protocol.Notice(s.ThreadID, protocol.NoticeRateLimit,
		fmt.Sprintf("%s rate limit: %s", env.Info.RateLimitType, env.Info.Status)))
}
