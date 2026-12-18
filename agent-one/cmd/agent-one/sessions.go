package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lmy375/agent-web/agent-one"
)

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
}

func runSessions(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("sessions", stderr)
	common := addCommonFlags(fs)
	jsonOut := fs.Bool("json", false, "print JSON")
	limit := fs.Int("limit", 100, "maximum number of sessions to list")
	if ok, code := parseFlags(fs, args); !ok {
		return code
	}
	svc, err := common.open()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer svc.Close()
	threads, nextCursor, err := listAll(svc, *limit)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *jsonOut {
		return writeJSON(stdout, stderr, agentone.ThreadList{Threads: threads, NextCursor: nextCursor})
	}
	table := newTable(stdout)
	fmt.Fprintln(table, "THREAD ID\tAGENT\tSTATE\tUPDATED\tTITLE\tCWD")
	for _, thread := range threads {
		title := "-"
		if thread.Title != nil && *thread.Title != "" {
			title = *thread.Title
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n",
			thread.ThreadID,
			thread.AgentKind,
			thread.RunState,
			thread.UpdatedAt.In(time.Local).Format("2006-01-02 15:04"),
			title,
			thread.Cwd,
		)
	}
	table.Flush()
	return 0
}

func listAll(svc *agentone.Service, limit int) ([]agentone.ThreadSummary, *string, error) {
	if limit <= 0 {
		limit = 100
	}
	threads := make([]agentone.ThreadSummary, 0, min(limit, 20))
	cursor := ""
	for len(threads) < limit {
		batch := min(100, limit-len(threads))
		list, err := svc.ListThreads(cursor, batch)
		if err != nil {
			return nil, nil, err
		}
		threads = append(threads, list.Threads...)
		if len(threads) >= limit {
			return threads, list.NextCursor, nil
		}
		if list.NextCursor == nil || *list.NextCursor == "" || len(list.Threads) == 0 {
			return threads, nil, nil
		}
		cursor = *list.NextCursor
	}
	return threads, nil, nil
}

func runShow(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("show", stderr)
	common := addCommonFlags(fs)
	jsonOut := fs.Bool("json", false, "print JSON")
	positionals, err := parseFlagsAndPositionals(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(positionals) != 1 {
		fmt.Fprintln(stderr, "usage: agent-one show <thread-id> [--json]")
		return 2
	}
	threadID := positionals[0]
	ctx, cancel := signalContext()
	defer cancel()
	svc, err := common.open()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer svc.Close()
	detail, err := svc.GetThread(threadID)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	transcript, err := loadTranscript(ctx, svc, threadID)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if *jsonOut {
		return writeJSON(stdout, stderr, struct {
			Detail     agentone.ThreadDetail      `json:"detail"`
			Transcript []agentone.TranscriptEntry `json:"transcript"`
		}{Detail: detail, Transcript: transcript})
	}
	fmt.Fprintf(stdout, "thread: %s\n", detail.Summary.ThreadID)
	fmt.Fprintf(stdout, "agent: %s\n", detail.Summary.AgentKind)
	fmt.Fprintf(stdout, "cwd: %s\n", detail.Summary.Cwd)
	fmt.Fprintf(stdout, "state: %s\n", detail.Summary.RunState)
	if detail.Summary.Title != nil {
		fmt.Fprintf(stdout, "title: %s\n", *detail.Summary.Title)
	}
	for _, pending := range detail.Pending {
		fmt.Fprintf(stdout, "pending interaction: %s (%s)\n", pending.RequestID, pending.Payload.Kind())
	}
	for _, entry := range transcript {
		printTranscriptEntry(stdout, entry)
	}
	return 0
}

func loadTranscript(ctx context.Context, svc *agentone.Service, threadID string) ([]agentone.TranscriptEntry, error) {
	var pages []agentone.TranscriptPage
	cursor := ""
	for {
		page, err := svc.Transcript(ctx, threadID, cursor, 200)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
		if page.NextCursor == nil || *page.NextCursor == "" || *page.NextCursor == cursor {
			break
		}
		cursor = *page.NextCursor
	}
	var entries []agentone.TranscriptEntry
	for i := len(pages) - 1; i >= 0; i-- {
		entries = append(entries, pages[i].Entries...)
	}
	return entries, nil
}

func printTranscriptEntry(w io.Writer, entry agentone.TranscriptEntry) {
	switch e := entry.(type) {
	case agentone.UserMessageEvent:
		fmt.Fprintf(w, "user: %s\n", userBlocksText(e.Blocks))
	case agentone.AssistantMessageEvent:
		fmt.Fprintf(w, "assistant: %s\n", contentBlocksText(e.Blocks))
	case agentone.ToolResultEvent:
		label := "tool_result"
		if e.Status == agentone.ToolCallFailed {
			label = "tool_error"
		}
		fmt.Fprintf(w, "%s[%s]: %s\n", label, e.ToolCallID, toolCallContentsText(e.Content))
	case agentone.ContextBoundaryEvent:
		fmt.Fprintf(w, "[context boundary: %s]\n", e.Reason)
	case agentone.BackgroundTaskFinishedEvent:
		fmt.Fprintf(w, "[background task %s %s: %s]\n", e.TaskID, e.Status, e.Summary)
	default:
		fmt.Fprintf(w, "[%s]\n", agentone.EventType(entry))
	}
}

func userBlocksText(blocks []agentone.UserBlock) string {
	var parts []string
	for _, block := range blocks {
		switch b := block.(type) {
		case agentone.TextBlock:
			parts = append(parts, b.Text)
		case agentone.ImageBlock:
			parts = append(parts, fmt.Sprintf("[image %s]", b.MediaType))
		}
	}
	return strings.Join(parts, "\n")
}

func contentBlocksText(blocks []agentone.ContentBlock) string {
	var parts []string
	for _, block := range blocks {
		switch b := block.(type) {
		case agentone.TextBlock:
			parts = append(parts, b.Text)
		case agentone.ThinkingBlock:
			parts = append(parts, "[thinking] "+b.Text)
		case agentone.ImageBlock:
			parts = append(parts, fmt.Sprintf("[image %s]", b.MediaType))
		case agentone.ToolUseBlock:
			parts = append(parts, fmt.Sprintf("[tool %s %s]", b.Name, string(b.Input)))
		case agentone.ToolResultBlock:
			parts = append(parts, fmt.Sprintf("[tool result %s] %s", b.ToolUseID, contentBlocksText(b.Content)))
		}
	}
	return strings.Join(parts, "\n")
}

func toolCallContentsText(contents []agentone.ToolCallContent) string {
	var parts []string
	for _, item := range contents {
		if item.Type != "content" || item.Content == nil {
			continue
		}
		switch item.Content.Type {
		case "text":
			parts = append(parts, item.Content.Text)
		case "image":
			parts = append(parts, fmt.Sprintf("[image %s]", item.Content.MimeType))
		}
	}
	return strings.Join(parts, "\n")
}
