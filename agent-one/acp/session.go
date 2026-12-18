package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lmy375/agent-web/agent-one"
)

type session struct {
	bridge   *bridge
	threadID string
	kind     agentone.AgentKind
	cwd      string

	events <-chan agentone.ServerEvent
	unsub  func()
	closed chan struct{}
	once   sync.Once

	mu        sync.Mutex
	active    *turn
	lastTitle string
}

type turn struct {
	clientMessageID string
	ctx             context.Context
	cancel          context.CancelFunc
	done            chan struct{}
	once            sync.Once
	cancelled       atomic.Bool
	stopReason      string
	err             error
	lastError       string

	// Event loop owned state.
	deltasByMessage map[string]bool
	tools           map[string]bool
	outputs         map[string]*strings.Builder
}

func newSession(b *bridge, threadID string, kind agentone.AgentKind, cwd string) *session {
	return &session{
		bridge:   b,
		threadID: threadID,
		kind:     kind,
		cwd:      cwd,
		closed:   make(chan struct{}),
	}
}

func (s *session) start() {
	s.events, s.unsub = s.bridge.svc.Hub().Subscribe(s.threadID)
	go s.loop()
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.closed)
		if s.unsub != nil {
			s.unsub()
		}
	})
}

func (s *session) loop() {
	for {
		select {
		case <-s.closed:
			return
		case event, ok := <-s.events:
			if !ok {
				return
			}
			s.handleEvent(event)
		}
	}
}

func (s *session) handleEvent(event agentone.ServerEvent) {
	if event == nil {
		return
	}
	if updated, ok := event.(agentone.ThreadUpdatedEvent); ok {
		s.handleThreadUpdated(updated)
		return
	}
	s.mu.Lock()
	current := s.active
	s.mu.Unlock()
	if current == nil {
		return
	}
	switch e := event.(type) {
	case agentone.TextDeltaEvent:
		current.deltasByMessage[e.MessageID] = true
		s.bridge.notify(s.threadID, agentMessageChunkUpdate{
			SessionUpdate: "agent_message_chunk",
			Content:       contentBlock{Type: "text", Text: e.Text},
		})
	case agentone.ThinkingDeltaEvent:
		current.deltasByMessage[e.MessageID] = true
		s.bridge.notify(s.threadID, agentThoughtChunkUpdate{
			SessionUpdate: "agent_thought_chunk",
			Content:       contentBlock{Type: "text", Text: e.Text},
		})
	case agentone.AssistantMessageEvent:
		if current.deltasByMessage[e.MessageID] {
			return
		}
		for _, block := range e.Blocks {
			switch b := block.(type) {
			case agentone.TextBlock:
				if b.Text != "" {
					s.bridge.notify(s.threadID, agentMessageChunkUpdate{
						SessionUpdate: "agent_message_chunk",
						Content:       contentBlock{Type: "text", Text: b.Text},
					})
				}
			case agentone.ThinkingBlock:
				if b.Text != "" {
					s.bridge.notify(s.threadID, agentThoughtChunkUpdate{
						SessionUpdate: "agent_thought_chunk",
						Content:       contentBlock{Type: "text", Text: b.Text},
					})
				}
			case agentone.ToolUseBlock:
				if !current.tools[b.ID] {
					current.tools[b.ID] = true
					s.bridge.notify(s.threadID, toolCallNotification{
						SessionUpdate: "tool_call",
						ToolCallID:    b.ID,
						Title:         b.Name,
						Kind:          mapToolKind(b.ToolKind),
						Status:        "completed",
						RawInput:      rawJSONObject(b.Input),
					})
				}
			}
		}
	case agentone.ToolUseStartEvent:
		current.tools[e.ToolUseID] = true
		s.bridge.notify(s.threadID, toolCallNotification{
			SessionUpdate: "tool_call",
			ToolCallID:    e.ToolUseID,
			Title:         e.Name,
			Kind:          mapToolKind(e.ToolKind),
			Status:        "pending",
		})
	case agentone.ToolUseEndEvent:
		s.bridge.notify(s.threadID, toolCallUpdateNotification{
			SessionUpdate: "tool_call_update",
			ToolCallID:    e.ToolUseID,
			RawInput:      rawJSONObject(e.Input),
		})
	case agentone.ToolOutputDeltaEvent:
		builder := current.outputs[e.ToolUseID]
		if builder == nil {
			builder = &strings.Builder{}
			current.outputs[e.ToolUseID] = builder
		}
		builder.WriteString(e.Text)
		text := builder.String()
		block := contentBlock{Type: "text", Text: text}
		s.bridge.notify(s.threadID, toolCallUpdateNotification{
			SessionUpdate: "tool_call_update",
			ToolCallID:    e.ToolUseID,
			Content:       []toolCallContent{{Type: "content", Content: &block}},
		})
	case agentone.ToolResultEvent:
		status := "completed"
		if e.IsError {
			status = "failed"
		}
		s.bridge.notify(s.threadID, toolCallUpdateNotification{
			SessionUpdate: "tool_call_update",
			ToolCallID:    e.ToolUseID,
			Status:        status,
			Content:       toolCallContents(e.Content),
		})
	case agentone.InteractionRequestEvent:
		go s.answerInteraction(current, e.Request)
	case agentone.ErrorEvent:
		current.lastError = e.Message
		if e.Fatal {
			current.finish("", errors.New(e.Message))
		}
	case agentone.TurnFinishedEvent:
		if e.ClientMessageID != current.clientMessageID {
			return
		}
		switch e.Summary.Status {
		case agentone.TurnCompleted:
			current.finish("end_turn", nil)
		case agentone.TurnInterrupted:
			current.finish("cancelled", nil)
		case agentone.TurnFailed:
			if current.cancelled.Load() {
				current.finish("cancelled", nil)
				return
			}
			message := current.lastError
			if message == "" {
				message = "turn failed"
			}
			current.finish("", errors.New(message))
		}
	}
}

func (s *session) handleThreadUpdated(updated agentone.ThreadUpdatedEvent) {
	summary := updated.Summary
	if summary.Title == nil {
		return
	}
	s.mu.Lock()
	changed := *summary.Title != s.lastTitle
	if changed {
		s.lastTitle = *summary.Title
	}
	s.mu.Unlock()
	if !changed {
		return
	}
	title := *summary.Title
	s.bridge.notify(s.threadID, sessionInfoUpdate{
		SessionUpdate: "session_info_update",
		Title:         &title,
		UpdatedAt:     summary.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
	})
}

func (t *turn) finish(stopReason string, err error) {
	t.once.Do(func() {
		t.stopReason = stopReason
		t.err = err
		close(t.done)
		t.cancel()
	})
}

func (s *session) beginTurn(clientMessageID string) *turn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(s.bridge.ctx)
	t := &turn{
		clientMessageID: clientMessageID,
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
		deltasByMessage: map[string]bool{},
		tools:           map[string]bool{},
		outputs:         map[string]*strings.Builder{},
	}
	s.active = t
	return t
}

func (s *session) clearTurn(t *turn) {
	s.mu.Lock()
	if s.active == t {
		s.active = nil
	}
	s.mu.Unlock()
}

func (s *session) cancel() {
	s.mu.Lock()
	current := s.active
	s.mu.Unlock()
	if current != nil {
		current.cancelled.Store(true)
		go func() {
			_ = s.bridge.svc.Handle(s.bridge.ctx, s.threadID, agentone.ClientCommand{Type: agentone.CmdInterrupt})
		}()
	}
}

func (b *bridge) handlePrompt(ctx context.Context, raw json.RawMessage) (any, func(), *rpcError) {
	var params promptParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, nil, invalidParams(err)
	}
	s := b.session(params.SessionID)
	if s == nil {
		return nil, nil, &rpcError{Code: codeResourceNotFound, Message: "unknown session: " + params.SessionID}
	}
	cmd, err := promptCommand(params.Prompt)
	if err != nil {
		return nil, nil, invalidParams(err)
	}
	cmd.Type = agentone.CmdPrompt
	cmd.ClientMessageID = agentone.NewClientMessageID()
	current := s.beginTurn(cmd.ClientMessageID)
	if current == nil {
		return nil, nil, rpcErrorFrom(agentone.Errorf(agentone.CodeThreadBusy, "session is already running a turn"))
	}
	if err := b.svc.Handle(b.ctx, s.threadID, cmd); err != nil {
		s.clearTurn(current)
		current.finish("cancelled", nil)
		return nil, nil, rpcErrorFrom(err)
	}
	select {
	case <-current.done:
		s.clearTurn(current)
		if current.err != nil {
			return nil, nil, &rpcError{Code: codeInternalError, Message: current.err.Error()}
		}
		return promptResult{StopReason: current.stopReason}, nil, nil
	case <-ctx.Done():
		s.clearTurn(current)
		current.finish("cancelled", nil)
		return promptResult{StopReason: "cancelled"}, nil, nil
	}
}

func promptCommand(blocks []contentBlock) (agentone.ClientCommand, error) {
	var cmd agentone.ClientCommand
	var texts []string
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				texts = append(texts, block.Text)
			}
		case "image":
			if block.Data == "" || block.MimeType == "" {
				return cmd, fmt.Errorf("image content block needs data and mimeType")
			}
			cmd.Images = append(cmd.Images, agentone.ImageBlock{
				Type: "image", MediaType: block.MimeType, DataBase64: block.Data,
			})
		case "resource":
			if block.Resource == nil {
				return cmd, fmt.Errorf("resource content block is missing resource")
			}
			switch {
			case block.Resource.Text != "":
				texts = append(texts, block.Resource.Text)
			case strings.HasPrefix(block.Resource.MimeType, "image/") && block.Resource.Blob != "":
				cmd.Images = append(cmd.Images, agentone.ImageBlock{
					Type: "image", MediaType: block.Resource.MimeType, DataBase64: block.Resource.Blob,
				})
			case block.Resource.Blob != "":
				return cmd, fmt.Errorf("unsupported embedded resource type %q", block.Resource.MimeType)
			case block.Resource.URI != "":
				texts = append(texts, "[resource: "+block.Resource.URI+"]")
			}
		case "resource_link":
			label := block.Name
			if label == "" {
				label = block.URI
			}
			texts = append(texts, fmt.Sprintf("[%s](%s)", label, block.URI))
		case "audio":
			return cmd, fmt.Errorf("audio content blocks are not supported")
		default:
			return cmd, fmt.Errorf("unsupported content block type %q", block.Type)
		}
	}
	if len(texts) > 0 {
		cmd.Text = strings.Join(texts, "\n\n")
	}
	if cmd.Text == "" && len(cmd.Images) == 0 {
		return cmd, fmt.Errorf("prompt is empty")
	}
	return cmd, nil
}
