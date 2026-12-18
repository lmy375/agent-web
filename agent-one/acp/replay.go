package acp

import (
	"context"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

func (s *session) sendCommands(commands []protocol.SlashCommandInfo) {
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

func (s *session) sendSessionInfo(summary protocol.ThreadSummary) {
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
		UpdatedAt:     summary.UpdatedAt.UTC().Format(sessionTimeFormat),
	})
}

func (s *session) replayTranscript(ctx context.Context) error {
	entries, err := s.bridge.svc.TranscriptAll(ctx, s.threadID)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		s.replayEntry(entry)
	}
	return nil
}

func (s *session) replayEntry(entry protocol.TranscriptEntry) {
	switch e := entry.(type) {
	case protocol.UserMessageEvent:
		s.emitUserMessage(e)
	case protocol.AssistantMessageEvent:
		s.expandAssistantBlocks(e.MessageID, e.Blocks, e.ParentToolUseID, nil)
	case protocol.ToolResultEvent:
		s.bridge.notifyEvent(s.threadID, e)
	}
}
