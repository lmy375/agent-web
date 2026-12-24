package acpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

const (
	// sessionListTimeout bounds one session/list call; initialize keeps the
	// longer startup timeout because the CLI may be busy loading its account.
	sessionListTimeout = 30 * time.Second
	workBuddyHeadBytes = 1 << 20
	workBuddyTailBytes = 128 << 10
)

// NativeSessions lists the conversations the CLI recorded, through ACP's
// session/list when the CLI serves it and, for WorkBuddy, also through its
// local JSONL transcripts because older accounts may have only files.
func (b *Backend) NativeSessions(ctx context.Context) ([]chat.NativeSession, error) {
	if !harness.OnPath(b.opts.Bin) {
		if b.profile.kind == protocol.KindWorkBuddy {
			return listWorkBuddyFiles()
		}
		return nil, nil
	}
	sessions, acpErr := b.listACPSessions(ctx)
	if b.profile.kind != protocol.KindWorkBuddy {
		return sessions, acpErr
	}
	files, fileErr := listWorkBuddyFiles()
	if fileErr == nil {
		seen := map[string]bool{}
		merged := make([]chat.NativeSession, 0, len(sessions)+len(files))
		for _, session := range sessions {
			if seen[session.NativeID] {
				continue
			}
			seen[session.NativeID] = true
			merged = append(merged, session)
		}
		for _, session := range files {
			if seen[session.NativeID] {
				continue
			}
			seen[session.NativeID] = true
			merged = append(merged, session)
		}
		return merged, nil
	}
	if acpErr != nil {
		return nil, errors.Join(acpErr, fileErr)
	}
	log.Printf("agent-web: cannot scan WorkBuddy transcripts: %v", fileErr)
	return sessions, nil
}

func (b *Backend) listACPSessions(ctx context.Context) ([]chat.NativeSession, error) {
	cfg := protocol.ModelConfig{}
	if b.profile.supportsModelOverride {
		cfg = b.deps.ModelConfig()
	}
	env, err := b.processEnv(cfg)
	if err != nil {
		return nil, err
	}
	proc, err := start(harness.Spec{
		Name:         b.profile.binName + " list",
		Bin:          b.opts.Bin,
		Args:         b.profile.args,
		Cwd:          harness.DefaultCwd(b.opts.DefaultCwd),
		Env:          env,
		MaxLineBytes: maxLineBytes,
	}, handlers{
		onNotification: func(string, json.RawMessage) {},
		onRequest: func(proc *process, method string, rpcID, params json.RawMessage) {
			if method == "session/request_permission" {
				_ = proc.reply(rpcID, cancelledOutcome())
				return
			}
			_ = proc.replyError(rpcID, -32601, "method not found: "+method)
		},
		onExit: func(*process, error) {},
	})
	if err != nil {
		return nil, err
	}
	defer proc.Stop()

	if _, err := proc.request(ctx, startupTimeout, "initialize", initializeParams()); err != nil {
		return nil, err
	}
	sessions := []chat.NativeSession{}
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		requestCtx, cancel := context.WithTimeout(ctx, sessionListTimeout)
		raw, err := proc.request(requestCtx, sessionListTimeout, "session/list", params)
		cancel()
		if err != nil {
			return nil, err
		}
		var page struct {
			Sessions []struct {
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
				Title     string `json:"title"`
				UpdatedAt string `json:"updatedAt"`
			} `json:"sessions"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("%s returned a session list this build cannot read: %w", b.profile.binName, err)
		}
		for _, entry := range page.Sessions {
			if entry.SessionID == "" || entry.Cwd == "" {
				continue
			}
			var updated time.Time
			if entry.UpdatedAt != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, entry.UpdatedAt); err == nil {
					updated = parsed.UTC()
				}
			}
			var titlePtr *string
			if title := strings.TrimSpace(entry.Title); title != "" {
				titlePtr = &title
			}
			sessions = append(sessions, chat.NativeSession{
				NativeID:  entry.SessionID,
				ThreadID:  string(b.profile.kind) + ":" + entry.SessionID,
				Cwd:       entry.Cwd,
				Title:     titlePtr,
				CreatedAt: updated,
				UpdatedAt: updated,
			})
		}
		if page.NextCursor == nil || *page.NextCursor == "" || *page.NextCursor == cursor {
			break
		}
		cursor = *page.NextCursor
	}
	return sessions, nil
}

func listWorkBuddyFiles() ([]chat.NativeSession, error) {
	home := codebuddyHome()
	if home == "" {
		return nil, nil
	}
	projectsDir := filepath.Join(home, "projects")
	projects, err := os.ReadDir(projectsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sessions := []chat.NativeSession{}
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		dir := filepath.Join(projectsDir, project.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			name := file.Name()
			if file.IsDir() || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			sessionID := strings.TrimSuffix(name, ".jsonl")
			if sessionID == "" {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			if session, ok := readWorkBuddySession(filepath.Join(dir, name), sessionID, info); ok {
				sessions = append(sessions, session)
			}
		}
	}
	return sessions, nil
}

type workBuddyMeta struct {
	cwd       string
	created   time.Time
	custom    string
	summary   string
	firstUser string
}

func readWorkBuddySession(path, sessionID string, info os.FileInfo) (chat.NativeSession, bool) {
	file, err := os.Open(path)
	if err != nil {
		return chat.NativeSession{}, false
	}
	defer file.Close()

	var meta workBuddyMeta
	collect := func(line transcriptLine) {
		if meta.cwd == "" && line.Cwd != "" {
			meta.cwd = line.Cwd
		}
		if meta.created.IsZero() {
			if at := line.at(); !at.IsZero() {
				meta.created = at
			}
		}
		if line.CustomTitle != "" {
			meta.custom = line.CustomTitle
		}
		if line.Summary != "" {
			meta.summary = line.Summary
		}
		if meta.firstUser != "" || line.IsSidechain || line.IsMeta {
			return
		}
		if line.Type != "user" && !(line.Type == "message" && line.Role == "user") {
			return
		}
		for _, block := range line.blocks() {
			if block.Type != "text" && block.Type != "input_text" && block.Type != "output_text" {
				continue
			}
			text := strings.TrimSpace(block.Text)
			if text == "" || strings.HasPrefix(text, "<local-command") ||
				strings.HasPrefix(text, "<command-") || strings.HasPrefix(text, "<system-reminder") {
				continue
			}
			if meta.firstUser = chat.TitleFrom(text); meta.firstUser != "" {
				break
			}
		}
	}
	readWorkBuddyLines(io.LimitReader(file, workBuddyHeadBytes), collect)
	if info.Size() > workBuddyHeadBytes {
		if _, err := file.Seek(info.Size()-workBuddyTailBytes, io.SeekStart); err == nil {
			reader := bufio.NewReader(file)
			// The window starts mid-line; drop that fragment before scanning.
			if _, err := reader.ReadBytes('\n'); err == nil {
				readWorkBuddyLines(reader, func(line transcriptLine) {
					if line.CustomTitle != "" {
						meta.custom = line.CustomTitle
					}
					if line.Summary != "" {
						meta.summary = line.Summary
					}
				})
			}
		}
	}
	if meta.cwd == "" {
		return chat.NativeSession{}, false
	}
	title := strings.TrimSpace(meta.custom)
	if title == "" {
		title = strings.TrimSpace(meta.summary)
	}
	if title == "" {
		title = meta.firstUser
	}
	var titlePtr *string
	if title != "" {
		titlePtr = &title
	}
	created := meta.created
	if created.IsZero() {
		created = info.ModTime()
	}
	return chat.NativeSession{
		NativeID:  sessionID,
		ThreadID:  string(protocol.KindWorkBuddy) + ":" + sessionID,
		Cwd:       meta.cwd,
		Title:     titlePtr,
		CreatedAt: created.UTC(),
		UpdatedAt: info.ModTime().UTC(),
	}, true
}

func readWorkBuddyLines(reader io.Reader, visit func(transcriptLine)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var line transcriptLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		visit(line)
	}
}
