package acp

import (
	"context"

	"github.com/lmy375/agent-web/agent-one"
)

func (s *session) sendCommands(commands []agentone.SlashCommandInfo) {
	if len(commands) == 0 {
		return
	}
	available := make([]availableCommand, 0, len(commands))
	for _, cmd := range commands {
		entry := availableCommand{Name: cmd.Name, Description: cmd.Description}
		if cmd.ArgumentHint != "" {
			entry.Input = &availableCommandInput{Hint: cmd.ArgumentHint}
		}
		available = append(available, entry)
	}
	s.bridge.notify(s.threadID, availableCommandsUpdate{
		SessionUpdate:     "available_commands_update",
		AvailableCommands: available,
	})
}

func (s *session) sendSessionInfo(summary agentone.ThreadSummary) {
	if summary.Title == nil {
		return
	}
	s.mu.Lock()
	s.lastTitle = *summary.Title
	s.mu.Unlock()
	title := *summary.Title
	s.bridge.notify(s.threadID, sessionInfoUpdate{
		SessionUpdate: "session_info_update",
		Title:         &title,
		UpdatedAt:     summary.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
	})
}

func (s *session) replayTranscript(ctx context.Context) error {
	var pages []agentone.TranscriptPage
	before := ""
	for {
		page, err := s.bridge.svc.Transcript(ctx, s.threadID, before, 200)
		if err != nil {
			return err
		}
		pages = append(pages, page)
		if page.NextCursor == nil || *page.NextCursor == "" || *page.NextCursor == before {
			break
		}
		before = *page.NextCursor
	}
	for i := len(pages) - 1; i >= 0; i-- {
		for _, entry := range pages[i].Entries {
			s.replayEntry(entry)
		}
	}
	return nil
}

func (s *session) replayEntry(entry agentone.TranscriptEntry) {
	switch e := entry.(type) {
	case agentone.UserMessageEvent:
		for _, chunk := range agentone.UserMessageChunks(s.threadID, e.MessageID, e.Blocks, e.ClientMessageID, e.ParentToolUseID) {
			s.bridge.notifyEvent(s.threadID, chunk)
		}
	case agentone.AssistantMessageEvent:
		s.expandAssistantBlocks(e.MessageID, e.Blocks, e.ParentToolUseID, nil)
	case agentone.ToolResultEvent:
		s.bridge.notifyEvent(s.threadID, e)
	}
}
