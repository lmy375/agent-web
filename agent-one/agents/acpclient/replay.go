package acpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Doubao keeps conversation history on its service and exposes it only as a
// stream of session/update notifications during session/load. The replay has
// no timestamps and tool_call entries already carry their completed result.

type doubaoHistoryStore struct {
	mu     sync.Mutex
	cached map[string]doubaoHistory
}

type doubaoHistory struct {
	nativeID  string
	updatedAt time.Time
	groups    []doubaoHistoryGroup
}

func (s *doubaoHistoryStore) forget(threadID string) {
	s.mu.Lock()
	delete(s.cached, threadID)
	s.mu.Unlock()
}

func (s *doubaoHistoryStore) load(threadID, nativeID string, updatedAt time.Time, fetch func() ([]doubaoHistoryGroup, error)) ([]doubaoHistoryGroup, error) {
	s.mu.Lock()
	if entry, ok := s.cached[threadID]; ok && entry.nativeID == nativeID && entry.updatedAt.Equal(updatedAt) {
		groups := entry.groups
		s.mu.Unlock()
		return groups, nil
	}
	s.mu.Unlock()
	groups, err := fetch()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.cached == nil {
		s.cached = map[string]doubaoHistory{}
	}
	s.cached[threadID] = doubaoHistory{nativeID: nativeID, updatedAt: updatedAt, groups: groups}
	s.mu.Unlock()
	return groups, nil
}

// doubaoHistoryGroup is the unit pagination keeps intact: a user message, an
// assistant text message, or one tool call together with its result. Cursors
// name the first group of the previous page.
type doubaoHistoryGroup struct {
	id      string
	entries []harness.Keyed
}

func (b *Backend) doubaoTranscript(ctx context.Context, rec chat.ThreadRecord, before string, limit int) (protocol.TranscriptPage, error) {
	groups, err := b.history.load(rec.ThreadID, rec.NativeID, rec.UpdatedAt, func() ([]doubaoHistoryGroup, error) {
		return b.replayDoubao(ctx, rec)
	})
	if err != nil {
		return protocol.TranscriptPage{}, err
	}
	return pageDoubaoHistory(groups, before, limit), nil
}

func (b *Backend) replayDoubao(ctx context.Context, rec chat.ThreadRecord) ([]doubaoHistoryGroup, error) {
	env, err := b.processEnv(protocol.ModelConfig{})
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var updates []sessionUpdate
	proc, err := start(harness.Spec{
		Name:         b.profile.binName + " replay",
		Bin:          b.opts.Bin,
		Args:         b.profile.args,
		Cwd:          rec.Cwd,
		Env:          env,
		MaxLineBytes: maxLineBytes,
	}, handlers{
		onNotification: func(method string, params json.RawMessage) {
			if method != "session/update" {
				return
			}
			var note struct {
				SessionID string          `json:"sessionId"`
				Update    json.RawMessage `json:"update"`
			}
			if json.Unmarshal(params, &note) != nil || note.SessionID != rec.NativeID {
				return
			}
			var update sessionUpdate
			if json.Unmarshal(note.Update, &update) != nil {
				return
			}
			mu.Lock()
			updates = append(updates, update)
			mu.Unlock()
		},
		onRequest: func(proc *process, _ string, rpcID, _ json.RawMessage) {
			_ = proc.replyError(rpcID, -32601, "not supported during replay")
		},
		onExit: func(*process, error) {},
	})
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%v", err)
	}
	defer proc.Stop()

	if _, err := proc.request(ctx, startupTimeout, "initialize", initializeParams()); err != nil {
		if isAuthError(err) {
			return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%s", b.profile.notSignedIn)
		}
		return nil, protocol.Errorf(protocol.CodeAgentUnavailable, "%s did not answer initialize: %v", b.profile.binName, err)
	}
	if _, err := proc.request(ctx, startupTimeout, "session/load", map[string]any{
		"sessionId": rec.NativeID, "cwd": rec.Cwd, "mcpServers": []any{},
	}); err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "cannot replay %s history: %v", b.profile.binName, err)
	}
	mu.Lock()
	recorded := append([]sessionUpdate(nil), updates...)
	mu.Unlock()
	return buildDoubaoHistory(rec.ThreadID, recorded), nil
}

// pageDoubaoHistory slices groups older than before, keeping each tool call
// and its result on the same page.
func pageDoubaoHistory(groups []doubaoHistoryGroup, before string, limit int) protocol.TranscriptPage {
	empty := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}
	end := len(groups)
	if before != "" {
		end = -1
		for i, group := range groups {
			if group.id == before {
				end = i
				break
			}
		}
		if end < 0 {
			return empty
		}
	}
	if limit < 1 {
		limit = 1
	}
	start := max(end-limit, 0)
	page := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}
	for _, group := range groups[start:end] {
		for _, entry := range group.entries {
			page.Entries = append(page.Entries, entry.Entry)
		}
	}
	if start > 0 {
		cursor := groups[start].id
		page.NextCursor = &cursor
	}
	return page
}

type doubaoHistoryBuilder struct {
	threadID string
	groups   []doubaoHistoryGroup
	byID     map[string]int
	tools    map[string]int
	results  map[string]bool
}

func buildDoubaoHistory(threadID string, updates []sessionUpdate) []doubaoHistoryGroup {
	b := &doubaoHistoryBuilder{
		threadID: threadID,
		byID:     map[string]int{},
		tools:    map[string]int{},
		results:  map[string]bool{},
	}
	for i := range updates {
		update := &updates[i]
		switch update.SessionUpdate {
		case "user_message_chunk":
			b.userChunk(update)
		case "agent_message_chunk":
			b.assistantChunk(update, false)
		case "agent_thought_chunk":
			b.assistantChunk(update, true)
		case "tool_call", "tool_call_update":
			b.toolCall(update)
		}
	}
	return b.groups
}

func (b *doubaoHistoryBuilder) userChunk(update *sessionUpdate) {
	var content acpTextContent
	if json.Unmarshal(update.Content, &content) != nil || content.Type != "text" || content.Text == "" {
		return
	}
	id := update.MessageID
	if id == "" {
		id = fmt.Sprintf("user-%d", len(b.groups))
	}
	key := "user:" + id
	if index, ok := b.byID[key]; ok {
		event := b.groups[index].entries[0].Entry.(protocol.UserMessageEvent)
		event.Blocks = append(event.Blocks, protocol.Text(content.Text))
		b.groups[index].entries[0].Entry = event
		return
	}
	event := protocol.UserMessage(b.threadID, id, []protocol.UserBlock{protocol.Text(content.Text)}, nil, nil)
	b.byID[key] = len(b.groups)
	b.groups = append(b.groups, doubaoHistoryGroup{
		id:      "user:" + id,
		entries: []harness.Keyed{{ID: id, Entry: event}},
	})
}

func (b *doubaoHistoryBuilder) assistantChunk(update *sessionUpdate, thinking bool) {
	var content acpTextContent
	if json.Unmarshal(update.Content, &content) != nil || content.Type != "text" || content.Text == "" {
		return
	}
	id := update.MessageID
	if id == "" {
		id = fmt.Sprintf("assistant-%d", len(b.groups))
	}
	key := "assistant:" + id
	index, ok := b.byID[key]
	if !ok {
		index = len(b.groups)
		b.byID[key] = index
		b.groups = append(b.groups, doubaoHistoryGroup{
			id:      "assistant:" + id,
			entries: []harness.Keyed{{ID: id, Entry: protocol.AssistantMessage(b.threadID, id, nil, nil)}},
		})
	}
	event := b.groups[index].entries[0].Entry.(protocol.AssistantMessageEvent)
	var block protocol.ContentBlock
	if thinking {
		block = protocol.Thinking(content.Text)
	} else {
		block = protocol.Text(content.Text)
	}
	if n := len(event.Blocks); n > 0 {
		switch last := event.Blocks[n-1].(type) {
		case protocol.TextBlock:
			if text, ok := block.(protocol.TextBlock); ok {
				last.Text += text.Text
				event.Blocks[n-1] = last
				b.groups[index].entries[0].Entry = event
				return
			}
		case protocol.ThinkingBlock:
			if thought, ok := block.(protocol.ThinkingBlock); ok {
				last.Text += thought.Text
				event.Blocks[n-1] = last
				b.groups[index].entries[0].Entry = event
				return
			}
		}
	}
	event.Blocks = append(event.Blocks, block)
	b.groups[index].entries[0].Entry = event
}

func (b *doubaoHistoryBuilder) toolCall(update *sessionUpdate) {
	id := update.ToolCallID
	if id == "" {
		return
	}
	index, exists := b.tools[id]
	if !exists {
		block := replayToolUse(id, update)
		messageID := "doubao-tool-" + id
		event := protocol.AssistantMessage(b.threadID, messageID, []protocol.ContentBlock{block}, nil)
		index = len(b.groups)
		b.tools[id] = index
		b.groups = append(b.groups, doubaoHistoryGroup{
			id:      "tool:" + id,
			entries: []harness.Keyed{{ID: "tool:" + id, Entry: event}},
		})
	} else {
		event := b.groups[index].entries[0].Entry.(protocol.AssistantMessageEvent)
		existing, _ := event.Blocks[0].(protocol.ToolUseBlock)
		block := existing
		if update.Title != "" {
			block.Name = update.Title
		}
		if name := metaToolName(update.Meta); name != "" {
			block.Name = name
		}
		if update.Title != "" || update.Kind != "" {
			kindName := block.Name
			if name := metaToolName(update.Meta); name != "" {
				kindName = name
			}
			if kind := toolKindFor(kindName, update.Kind); kind != protocol.ToolOther || existing.ToolKind == "" {
				block.ToolKind = kind
			}
		}
		if len(update.RawInput) > 0 && string(update.RawInput) != "null" {
			block.Input = update.RawInput
		}
		event.Blocks[0] = block
		b.groups[index].entries[0].Entry = event
	}
	if update.Status != "completed" && update.Status != "failed" && update.Status != "cancelled" {
		return
	}
	if b.results[id] {
		return
	}
	var content []acpToolContent
	if len(update.Content) > 0 {
		_ = json.Unmarshal(update.Content, &content)
	}
	blocks := toolResultBlocks(content, update.RawOutput)
	result := protocol.ToolCallResult(b.threadID, id, blocks, update.Status != "completed")
	b.results[id] = true
	b.groups[index].entries = append(b.groups[index].entries, harness.Keyed{
		ID:    "tool-result:" + id,
		Entry: result,
	})
}

func replayToolUse(toolCallID string, update *sessionUpdate) protocol.ToolUseBlock {
	name := metaToolName(update.Meta)
	if name == "" {
		name = update.Title
	}
	if name == "" {
		name = "Tool"
	}
	input := update.RawInput
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage(`{}`)
	}
	return protocol.ToolUseBlock{
		Type: "tool_use", ID: toolCallID, Name: name, ToolKind: toolKindFor(name, update.Kind), Input: input,
	}
}
