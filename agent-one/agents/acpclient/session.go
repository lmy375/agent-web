package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// session is one thread's ACP conversation. Live subprocess fields come from
// the embedded Stdio; everything below is guarded by Mu.
type session struct {
	harness.Stdio[process, *pending]
	profile   profile
	bin       string
	envFor    func(protocol.ModelConfig) ([]string, error)
	sessionID string
	// launchedConfig is the model-config fingerprint the live process was
	// started with; a settings change restarts it with the new environment.
	launchedConfig string
	// loading is true while session/load replays history as session/update
	// notifications, which must not be republished as live events.
	loading      bool
	initializing bool
	// The session's current knob values as the CLI last reported them, so
	// applying stored options only sends what differs.
	model        string
	mode         string
	configValues map[string]string

	// Per-turn streaming state, cleared at reset and when the turn ends.
	turnMessageID    string
	currentMessageID string
	blocks           map[string]*messageBlocks
	tools            map[string]toolState
	planSeen         bool
}

type toolState struct {
	title string
	kind  protocol.ToolKind
}

type messageBlocks struct {
	kind  string
	index int
	next  int
}

func newSession(threadID string, deps chat.Deps, p profile, opts Options, envFor func(protocol.ModelConfig) ([]string, error)) *session {
	return &session{
		Stdio:   harness.NewStdio[process, *pending](threadID, deps),
		profile: p,
		bin:     opts.Bin,
		envFor:  envFor,
	}
}

// modelConfig is the workspace model override this kind honours. Doubao always
// stays on its account models.
func (s *session) modelConfig() protocol.ModelConfig {
	if !s.profile.supportsModelOverride {
		return protocol.ModelConfig{}
	}
	return s.Deps.ModelConfig()
}

func (s *session) LiveState() chat.LiveState {
	return s.LiveView(func(p *pending) protocol.InteractionRequest { return p.request },
		func() protocol.Usage { return protocol.Usage{} })
}

func (s *session) resetTurn() {
	s.turnMessageID = ""
	s.currentMessageID = ""
	s.blocks = map[string]*messageBlocks{}
	s.tools = map[string]toolState{}
	s.planSeen = false
}

func (s *session) endTurnLocked(status protocol.TurnStatus, finished time.Time) (string, protocol.TurnSummary, bool) {
	turn, summary, ok := s.EndTurn(protocol.TurnSummary{Status: status}, finished)
	if !ok {
		return "", protocol.TurnSummary{}, false
	}
	s.resetTurn()
	return turn, summary, true
}

// --- process lifecycle ---

func (s *session) ensureRunning(ctx context.Context, rec chat.ThreadRecord) (*process, error) {
	cfg := s.modelConfig()
	wanted := cfg.Fingerprint()
	s.Mu.Lock()
	proc, launched := s.Proc, s.launchedConfig
	s.Mu.Unlock()
	if proc != nil && launched == wanted {
		return proc, nil
	}
	if proc != nil {
		s.StopProcess((*process).Stop)
	}
	return s.startProcess(ctx, rec)
}

func (s *session) startProcess(ctx context.Context, rec chat.ThreadRecord) (*process, error) {
	cfg := s.modelConfig()
	env, err := s.envFor(cfg)
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	s.SetState(protocol.StateStarting)
	proc, err := start(harness.Spec{
		Name:         s.profile.binName + " process",
		Bin:          s.bin,
		Args:         s.profile.args,
		Cwd:          rec.Cwd,
		Env:          env,
		MaxLineBytes: maxLineBytes,
	}, handlers{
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
	s.initializing = true
	s.launchedConfig = cfg.Fingerprint()
	s.Mu.Unlock()

	fail := func(err error) (*process, error) {
		s.StopProcess((*process).Stop)
		s.Mu.Lock()
		s.sessionID, s.loading, s.initializing = "", false, false
		s.Mu.Unlock()
		s.SetState(protocol.StateIdle)
		return nil, err
	}

	if _, err := proc.request(ctx, startupTimeout, "initialize", initializeParams()); err != nil {
		if isAuthError(err) {
			return fail(protocol.Errorf(protocol.CodeAgentUnavailable, "%s", s.profile.notSignedIn))
		}
		return fail(protocol.Errorf(protocol.CodeAgentUnavailable, "%s did not answer initialize: %v", s.profile.binName, err))
	}
	result, sessionID, err := s.openSession(ctx, proc, rec)
	if err != nil {
		return fail(err)
	}
	snap := snapshotFrom(result)
	s.Mu.Lock()
	s.sessionID = sessionID
	s.loading = false
	s.model, s.mode, s.configValues = snap.model, snap.mode, snap.configs
	s.Mu.Unlock()
	if sessionID != rec.NativeID {
		_, _ = s.Deps.Registry.Update(s.ThreadID, func(r *chat.ThreadRecord) {
			r.NativeID = sessionID
		})
	}
	if err := s.applyOptions(ctx, proc, rec); err != nil {
		return fail(err)
	}
	s.Mu.Lock()
	s.initializing = false
	s.Mu.Unlock()
	s.SetState(protocol.StateIdle)
	return proc, nil
}

// openSession resumes the stored ACP session when there is one, falling back
// to a fresh session if the CLI no longer knows it.
func (s *session) openSession(ctx context.Context, proc *process, rec chat.ThreadRecord) (acpSessionResult, string, error) {
	if rec.NativeID != "" {
		s.Mu.Lock()
		s.loading = true
		s.Mu.Unlock()
		raw, err := proc.request(ctx, startupTimeout, "session/load", map[string]any{
			"sessionId": rec.NativeID, "cwd": rec.Cwd, "mcpServers": []any{},
		})
		s.Mu.Lock()
		s.loading = false
		s.Mu.Unlock()
		if err == nil {
			var result acpSessionResult
			if json.Unmarshal(raw, &result) == nil {
				sessionID := result.SessionID
				if sessionID == "" {
					sessionID = rec.NativeID
				}
				return result, sessionID, nil
			}
		}
	}
	raw, err := proc.request(ctx, startupTimeout, "session/new", map[string]any{
		"cwd": rec.Cwd, "mcpServers": []any{},
	})
	if err != nil {
		if isAuthError(err) {
			return acpSessionResult{}, "", protocol.Errorf(protocol.CodeAgentUnavailable, "%s", s.profile.notSignedIn)
		}
		return acpSessionResult{}, "", protocol.Errorf(protocol.CodeAgentUnavailable, "%s did not open a session: %v", s.profile.binName, err)
	}
	var result acpSessionResult
	if json.Unmarshal(raw, &result) != nil || result.SessionID == "" {
		return acpSessionResult{}, "", protocol.Errorf(protocol.CodeAgentUnavailable, "%s returned a session this build cannot read", s.profile.binName)
	}
	return result, result.SessionID, nil
}

func isAuthError(err error) bool {
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"authentication required", "not logged in", "login required", "unauthorized"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// onExit fires when the subprocess is gone. A death mid-turn is a fatal
// stream error the client reconnects from; a death while idle is invisible,
// because the next prompt resumes the ACP session in a fresh process.
func (s *session) onExit(proc *process, err error) {
	defer proc.markSettled()
	s.Mu.Lock()
	if s.Proc != proc {
		s.Mu.Unlock()
		return
	}
	s.Proc = nil
	waiting := s.Pending
	s.Pending = map[string]*pending{}
	if s.initializing {
		s.initializing = false
		s.sessionID = ""
		s.Mu.Unlock()
		for id := range waiting {
			s.Publish(protocol.InteractionResolved(s.ThreadID, id, nil))
		}
		s.SetState(protocol.StateIdle)
		return
	}
	running, interrupted := !s.TurnStarted.IsZero(), s.Interrupted
	var turn string
	var summary protocol.TurnSummary
	settled := false
	if running {
		status := protocol.TurnFailed
		if interrupted {
			status = protocol.TurnInterrupted
		}
		turn, summary, settled = s.endTurnLocked(status, time.Now().UTC())
	}
	s.Mu.Unlock()
	for id := range waiting {
		s.Publish(protocol.InteractionResolved(s.ThreadID, id, nil))
	}
	if !settled {
		s.SetState(protocol.StateIdle)
		return
	}
	if summary.Status == protocol.TurnFailed {
		message := "the " + s.profile.binName + " process exited"
		if err != nil && err.Error() != "" {
			message = err.Error()
		}
		s.Publish(protocol.StreamError(s.ThreadID, protocol.ErrHarnessExited, message, true))
	} else {
		s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
	}
	s.SetState(protocol.StateIdle)
	s.Deps.Registry.Touch(s.ThreadID)
}

// --- options ---

func (s *session) applyOptionsToLive(ctx context.Context, rec chat.ThreadRecord) error {
	proc := s.Process()
	if proc == nil {
		return nil
	}
	return s.applyOptions(ctx, proc, rec)
}

func (s *session) applyOptions(ctx context.Context, proc *process, rec chat.ThreadRecord) error {
	if rec.Options.Model != nil && *rec.Options.Model != "" && !s.modelConfig().Active() {
		if err := s.setConfigOption(ctx, proc, "model", *rec.Options.Model); err != nil {
			return err
		}
	}
	if mode := rec.Options.Setting("permission-mode"); mode != "" {
		if err := s.setMode(ctx, proc, mode); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(rec.Options.Settings)) {
		if id == "permission-mode" {
			continue
		}
		value := rec.Options.Settings[id]
		if value == "" {
			continue
		}
		if err := s.setConfigOption(ctx, proc, id, value); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) setMode(ctx context.Context, proc *process, mode string) error {
	s.Mu.Lock()
	sessionID, unchanged := s.sessionID, s.mode == mode
	s.Mu.Unlock()
	if sessionID == "" {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%s session is not open yet", s.profile.binName)
	}
	if unchanged {
		return nil
	}
	if _, err := proc.request(ctx, requestTimeout, "session/set_mode", map[string]any{
		"sessionId": sessionID, "modeId": mode,
	}); err != nil {
		return protocol.Errorf(protocol.CodeOptionInvalid, "cannot set permission-mode on %s: %v", s.profile.binName, err)
	}
	s.Mu.Lock()
	s.mode = mode
	s.Mu.Unlock()
	return nil
}

func (s *session) setConfigOption(ctx context.Context, proc *process, id, value string) error {
	s.Mu.Lock()
	sessionID := s.sessionID
	unchanged := s.configValues[id] == value
	if id == "model" {
		unchanged = s.model == value
	}
	s.Mu.Unlock()
	if sessionID == "" {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%s session is not open yet", s.profile.binName)
	}
	if unchanged {
		return nil
	}
	raw, err := proc.request(ctx, requestTimeout, "session/set_config_option", map[string]any{
		"sessionId": sessionID, "configId": id, "value": value,
	})
	if err != nil {
		return protocol.Errorf(protocol.CodeOptionInvalid, "cannot set %s on %s: %v", id, s.profile.binName, err)
	}
	s.Mu.Lock()
	if s.configValues == nil {
		s.configValues = map[string]string{}
	}
	s.configValues[id] = value
	if id == "model" {
		s.model = value
	}
	s.applyConfigOptionsLocked(raw)
	s.Mu.Unlock()
	return nil
}

// applyConfigOptionsLocked replaces current values with whatever the CLI
// reported in a set_config_option response, which is authoritative when it
// adjusts another knob (Doubao resets effort when the model changes).
func (s *session) applyConfigOptionsLocked(raw json.RawMessage) {
	var out struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil || len(out.ConfigOptions) == 0 {
		return
	}
	if s.configValues == nil {
		s.configValues = map[string]string{}
	}
	for _, opt := range out.ConfigOptions {
		value, ok := rawString(opt.CurrentValue)
		if !ok {
			continue
		}
		s.configValues[opt.ID] = value
		if opt.ID == "model" {
			s.model = value
		}
	}
}

// --- turn ---

func (s *session) prompt(ctx context.Context, rec chat.ThreadRecord, cmd protocol.ClientCommand) error {
	reset := s.resetTurn
	started, err := s.BeginTurn(cmd.ClientMessageID, reset)
	if err != nil {
		return err
	}
	proc, err := s.ensureRunning(ctx, rec)
	if err != nil {
		s.Abandon(reset)
		return err
	}
	blocks := promptBlocks(cmd)
	if len(blocks) == 0 {
		s.Abandon(reset)
		return protocol.Errorf(protocol.CodeBadRequest, "the prompt is empty")
	}
	s.Mu.Lock()
	sessionID := s.sessionID
	s.turnMessageID = "acp-" + cmd.ClientMessageID
	s.Mu.Unlock()
	if sessionID == "" {
		s.Abandon(reset)
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%s session is not open yet", s.profile.binName)
	}

	s.SetState(protocol.StateRunning)
	s.Publish(protocol.TurnStarted(s.ThreadID, cmd.ClientMessageID, started))
	clientMessageID := cmd.ClientMessageID
	s.Publish(protocol.UserMessage(s.ThreadID, "prompt-"+clientMessageID, protocol.EchoBlocks(cmd), &clientMessageID, nil))

	params := map[string]any{"sessionId": sessionID, "prompt": blocks}
	go func() {
		// ACP answers session/prompt only when the whole turn ends, so the
		// wait runs off the request path and settles the turn on return.
		raw, err := proc.request(context.Background(), turnTimeout, "session/prompt", params)
		s.finishTurn(clientMessageID, raw, err)
	}()
	return nil
}

func (s *session) finishTurn(clientMessageID string, raw json.RawMessage, err error) {
	var stopReason string
	if err == nil {
		var out struct {
			StopReason string `json:"stopReason"`
		}
		if json.Unmarshal(raw, &out) == nil {
			stopReason = out.StopReason
		}
	}
	s.cancelPending(s.Process())

	s.Mu.Lock()
	if s.TurnStarted.IsZero() || s.Turn != clientMessageID {
		s.Mu.Unlock()
		return
	}
	interrupted := s.Interrupted
	status := protocol.TurnCompleted
	failure := ""
	code := protocol.ErrOther
	switch {
	case interrupted || stopReason == "cancelled":
		status = protocol.TurnInterrupted
	case err != nil:
		status = protocol.TurnFailed
		failure = err.Error()
		code = harness.ClassifyError("", failure, 0)
	case stopReason == "refusal":
		status = protocol.TurnFailed
		failure = "the model refused the prompt"
	}
	turn, summary, ok := s.endTurnLocked(status, time.Now().UTC())
	s.Mu.Unlock()
	if !ok {
		return
	}
	if status == protocol.TurnFailed {
		s.Publish(protocol.StreamError(s.ThreadID, code, failure, false))
	}
	s.Publish(protocol.TurnFinished(s.ThreadID, turn, summary))
	s.SetState(protocol.StateIdle)
	s.Deps.Registry.Touch(s.ThreadID)
}

func (s *session) Interrupt(_ context.Context) error {
	s.Mu.Lock()
	proc, sessionID := s.Proc, s.sessionID
	running := !s.TurnStarted.IsZero()
	if running {
		s.Interrupted = true
	}
	s.Mu.Unlock()
	if proc == nil || !running || sessionID == "" {
		return nil
	}
	s.cancelPending(proc)
	err := proc.Send(map[string]any{
		"jsonrpc": "2.0", "method": "session/cancel",
		"params": map[string]any{"sessionId": sessionID},
	})
	if err != nil && !errors.Is(err, harness.ErrGone) {
		return protocol.Errorf(protocol.CodeAgentUnavailable, "cannot cancel %s turn: %v", s.profile.binName, err)
	}
	return nil
}

func (s *session) cancelPending(proc *process) {
	s.CancelPending(proc, func(p *process, _ string, item *pending) {
		_ = p.reply(item.rpcID, cancelledOutcome())
	})
}

// --- session/update mapping ---

func (s *session) onNotification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var note struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &note) != nil || note.SessionID == "" {
		return
	}
	var update sessionUpdate
	if json.Unmarshal(note.Update, &update) != nil {
		return
	}

	s.Mu.Lock()
	if s.loading || note.SessionID != s.sessionID {
		s.Mu.Unlock()
		return
	}
	s.LastActive = time.Now()
	running := !s.TurnStarted.IsZero()
	s.Mu.Unlock()

	switch update.SessionUpdate {
	case "current_mode_update", "mode_update":
		s.modeChanged(update.CurrentModeID)
		return
	case "model_update":
		s.modelChanged(update.CurrentModelID)
		return
	case "config_option_update":
		s.configOptionsChanged(update.ConfigOptions)
		return
	}
	if !running {
		return
	}

	switch update.SessionUpdate {
	case "agent_message_chunk":
		s.chunkEvent(&update, false)
	case "agent_thought_chunk":
		s.chunkEvent(&update, true)
	case "tool_call":
		s.toolCallEvent(&update)
	case "tool_call_update":
		s.toolCallUpdateEvent(&update)
	case "plan":
		s.planEvent(&update)
	}
}

func (s *session) modeChanged(mode string) {
	if mode == "" {
		return
	}
	s.Mu.Lock()
	changed := s.mode != mode
	s.mode = mode
	s.Mu.Unlock()
	if !changed {
		return
	}
	if rec, err := s.Deps.Registry.Get(s.ThreadID); err == nil && rec.Options.Setting("permission-mode") != mode {
		_, _ = s.Deps.Registry.Update(s.ThreadID, func(r *chat.ThreadRecord) {
			r.Options.Set("permission-mode", mode)
		})
	}
}

func (s *session) modelChanged(model string) {
	if model == "" {
		return
	}
	s.Mu.Lock()
	changed := s.model != model
	s.model = model
	s.Mu.Unlock()
	if !changed {
		return
	}
	if rec, err := s.Deps.Registry.Get(s.ThreadID); err == nil && (rec.Options.Model == nil || *rec.Options.Model != model) {
		_, _ = s.Deps.Registry.Update(s.ThreadID, func(r *chat.ThreadRecord) {
			r.Options.Model = &model
		})
	}
}

func (s *session) configOptionsChanged(options []acpConfigOption) {
	if len(options) == 0 {
		return
	}
	values := map[string]string{}
	model := ""
	s.Mu.Lock()
	if s.configValues == nil {
		s.configValues = map[string]string{}
	}
	for _, opt := range options {
		value, ok := rawString(opt.CurrentValue)
		if !ok {
			continue
		}
		s.configValues[opt.ID] = value
		values[opt.ID] = value
		if opt.ID == "model" {
			s.model = value
			model = value
		}
	}
	s.Mu.Unlock()
	rec, err := s.Deps.Registry.Get(s.ThreadID)
	if err != nil {
		return
	}
	changed := false
	for id, value := range values {
		if id == "model" {
			changed = changed || rec.Options.Model == nil || *rec.Options.Model != value
			continue
		}
		changed = changed || (rec.Options.Setting(id) != "" && rec.Options.Setting(id) != value)
	}
	if !changed {
		return
	}
	_, _ = s.Deps.Registry.Update(s.ThreadID, func(r *chat.ThreadRecord) {
		if model != "" {
			r.Options.Model = &model
		}
		for id, value := range values {
			if id != "model" && r.Options.Setting(id) != "" {
				r.Options.Set(id, value)
			}
		}
	})
}

func (s *session) messageIDLocked(update *sessionUpdate) string {
	if update.MessageID != "" {
		return update.MessageID
	}
	if raw, ok := update.Meta["codebuddy.ai/messageId"]; ok {
		if id, _ := rawString(raw); id != "" {
			return id
		}
	}
	return s.turnMessageID
}

// chunkIndexLocked returns the block a streaming chunk belongs to. A new
// message starts at block 0; switching between thinking and answer text
// allocates the next block, so both stay ordered in one assistant item.
func (s *session) chunkIndexLocked(messageID, kind string) int {
	blocks := s.blocks[messageID]
	if blocks == nil {
		blocks = &messageBlocks{}
		s.blocks[messageID] = blocks
	}
	if blocks.kind != kind {
		blocks.kind = kind
		blocks.index = blocks.next
		blocks.next++
	}
	return blocks.index
}

// nextBlockLocked reserves a fresh block in messageID for a tool call or plan.
func (s *session) nextBlockLocked(messageID string) int {
	blocks := s.blocks[messageID]
	if blocks == nil {
		blocks = &messageBlocks{}
		s.blocks[messageID] = blocks
	}
	blocks.kind = ""
	index := blocks.next
	blocks.next++
	return index
}

func (s *session) chunkEvent(update *sessionUpdate, thinking bool) {
	var content acpTextContent
	if json.Unmarshal(update.Content, &content) != nil || content.Type != "text" || content.Text == "" {
		return
	}
	kind := "text"
	if thinking {
		kind = "thinking"
	}
	s.Mu.Lock()
	if s.TurnStarted.IsZero() {
		s.Mu.Unlock()
		return
	}
	messageID := s.messageIDLocked(update)
	s.currentMessageID = messageID
	index := s.chunkIndexLocked(messageID, kind)
	s.Mu.Unlock()
	if thinking {
		s.Publish(protocol.AgentThoughtChunk(s.ThreadID, messageID, index, content.Text, nil))
		return
	}
	s.Publish(protocol.AgentMessageChunk(s.ThreadID, messageID, index, content.Text, nil))
}

func (s *session) toolCallEvent(update *sessionUpdate) {
	if update.ToolCallID == "" {
		return
	}
	name := metaToolName(update.Meta)
	title := update.Title
	if title == "" {
		title = name
	}
	if title == "" {
		title = "Tool call"
	}
	kindName := name
	if kindName == "" {
		kindName = title
	}
	s.Mu.Lock()
	if s.TurnStarted.IsZero() {
		s.Mu.Unlock()
		return
	}
	messageID := s.currentMessageID
	if messageID == "" {
		messageID = s.turnMessageID
	}
	index := s.nextBlockLocked(messageID)
	s.Mu.Unlock()

	kind := toolKindFor(kindName, update.Kind)
	s.Mu.Lock()
	s.tools[update.ToolCallID] = toolState{title: title, kind: kind}
	s.Mu.Unlock()
	s.Publish(protocol.ToolCall(s.ThreadID, messageID, index, update.ToolCallID, title, kind, nil))
	if len(update.RawInput) > 0 && string(update.RawInput) != "null" {
		s.Publish(protocol.ToolCallInput(s.ThreadID, update.ToolCallID, update.RawInput))
	}
}

func (s *session) toolCallUpdateEvent(update *sessionUpdate) {
	if update.ToolCallID == "" {
		return
	}
	s.Mu.Lock()
	running := !s.TurnStarted.IsZero()
	state, known := s.tools[update.ToolCallID]
	title := state.title
	if update.Title != "" {
		title = update.Title
	}
	kindName := update.Title
	if kindName == "" {
		kindName = title
	}
	kind := toolKindFor(kindName, update.Kind)
	// Doubao's later title updates describe the result and lose the shell
	// marker, so a kind already recognized as shell stays shell.
	if known && state.kind == protocol.ToolShell && (kind == protocol.ToolFileRead || kind == protocol.ToolOther) {
		kind = state.kind
	}
	changed := !known || title != state.title || kind != state.kind
	if changed && running {
		s.tools[update.ToolCallID] = toolState{title: title, kind: kind}
	}
	s.Mu.Unlock()
	if !running {
		return
	}
	if changed {
		s.Publish(protocol.ToolCallDetails(s.ThreadID, update.ToolCallID, title, kind))
	}
	if len(update.RawInput) > 0 && string(update.RawInput) != "null" {
		s.Publish(protocol.ToolCallInput(s.ThreadID, update.ToolCallID, update.RawInput))
	}
	switch update.Status {
	case "completed", "failed", "cancelled":
		var content []acpToolContent
		if len(update.Content) > 0 {
			_ = json.Unmarshal(update.Content, &content)
		}
		blocks := toolResultBlocks(content, update.RawOutput)
		s.Publish(protocol.ToolCallResult(s.ThreadID, update.ToolCallID, blocks, update.Status != "completed"))
	}
}

func (s *session) planEvent(update *sessionUpdate) {
	if len(update.Entries) == 0 {
		return
	}
	s.Mu.Lock()
	if s.TurnStarted.IsZero() {
		s.Mu.Unlock()
		return
	}
	messageID := s.currentMessageID
	if messageID == "" {
		messageID = s.turnMessageID
	}
	toolCallID := "plan-" + s.Turn
	input := planInput(update.Entries)
	first := !s.planSeen
	s.planSeen = true
	index := 0
	if first {
		index = s.nextBlockLocked(messageID)
	}
	s.Mu.Unlock()
	if first {
		s.Publish(protocol.ToolCall(s.ThreadID, messageID, index, toolCallID, "Plan", protocol.ToolTodo, nil))
	}
	s.Publish(protocol.ToolCallInput(s.ThreadID, toolCallID, input))
}
