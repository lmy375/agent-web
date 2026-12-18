package dsh

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// dshHome mirrors dsh's own home resolution: $DSH_HOME, else ~/.dsh.
func dshHome() string {
	home := os.Getenv("DSH_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(user, ".dsh")
	}
	if strings.HasPrefix(home, "~/") {
		if user, err := os.UserHomeDir(); err == nil {
			return filepath.Join(user, home[2:])
		}
	}
	return home
}

// sessionDirs finds every stored directory for a session id. dsh files
// sessions under a project key derived from the working directory, and the
// same session id never lives under two projects, so globbing the project key
// avoids re-deriving dsh's escaping of the cwd.
func sessionDirs(sessionID string) []string {
	home := dshHome()
	if home == "" || sessionID == "" || sessionID == "." || sessionID == ".." || strings.ContainsAny(sessionID, `/\`) {
		return nil
	}
	matches, err := filepath.Glob(filepath.Join(home, "sessions", "*", sessionID))
	if err != nil {
		return nil
	}
	dirs := make([]string, 0, len(matches))
	for _, match := range matches {
		if stat, err := os.Stat(match); err == nil && stat.IsDir() {
			dirs = append(dirs, match)
		}
	}
	return dirs
}

func findSessionFile(sessionID string) string {
	for _, dir := range sessionDirs(sessionID) {
		for _, name := range []string{"session.v4.jsonl.zstd", "session.v4.jsonl"} {
			path := filepath.Join(dir, name)
			if stat, err := os.Stat(path); err == nil && !stat.IsDir() {
				return path
			}
		}
	}
	return ""
}

func sessionExists(sessionID string) bool { return findSessionFile(sessionID) != "" }

// removeSessionState deletes a session's log directory and its projection
// cache entry. Missing pieces are not an error: a thread that never ran has no
// state to delete.
func removeSessionState(sessionID string) error {
	if sessionID == "" {
		return nil
	}
	for _, dir := range sessionDirs(sessionID) {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if home := dshHome(); home != "" {
		cache := filepath.Join(home, "storages", "session_projcache", "sessions", sessionID+".json")
		if err := os.Remove(cache); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// readTranscript folds the dsh session log into the protocol's settled entry
// types so history and a live stream render identically.
func readTranscript(threadID, sessionID, before string, limit int) (protocol.TranscriptPage, error) {
	empty := protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}
	path := findSessionFile(sessionID)
	if path == "" {
		return empty, nil
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return empty, nil
	}
	if err != nil {
		return protocol.TranscriptPage{}, protocol.Errorf(protocol.CodeInternal, "cannot read dsh session log: %v", err)
	}
	defer file.Close()

	var reader io.Reader = file
	if strings.HasSuffix(path, ".zstd") {
		decoder, err := zstd.NewReader(file)
		if err != nil {
			return protocol.TranscriptPage{}, protocol.Errorf(protocol.CodeInternal, "cannot read dsh session log: %v", err)
		}
		defer decoder.Close()
		reader = decoder
	}

	settled := []harness.Keyed{}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), maxLineBytes)
	for scanner.Scan() {
		var ev sessionEvent
		if json.Unmarshal(scanner.Bytes(), &ev) != nil || ev.Type == "" || ev.Type == "session" {
			continue
		}
		if keyed, ok := transcriptEntry(threadID, ev); ok {
			settled = append(settled, keyed)
		}
	}
	if err := scanner.Err(); err != nil {
		return protocol.TranscriptPage{}, protocol.Errorf(protocol.CodeInternal, "cannot read dsh session log: %v", err)
	}
	return harness.PageEntries(settled, before, limit), nil
}

func transcriptEntry(threadID string, ev sessionEvent) (harness.Keyed, bool) {
	at := eventTime(ev)
	switch ev.Type {
	case "user/message":
		var data userMessageData
		if json.Unmarshal(ev.Data, &data) != nil || data.ID == "" || data.Source.Kind != "user" {
			return harness.Keyed{}, false
		}
		blocks := userBlocks(data.Content)
		if len(blocks) == 0 {
			return harness.Keyed{}, false
		}
		return harness.Keyed{
			ID:    data.ID,
			Entry: protocol.UserMessage(threadID, data.ID, blocks, nil, nil).At(at),
		}, true
	case "assistant/message":
		var data assistantMessageData
		if json.Unmarshal(ev.Data, &data) != nil || data.Message.ID == "" {
			return harness.Keyed{}, false
		}
		blocks := assistantBlocks(data.Message.Content)
		if len(blocks) == 0 {
			return harness.Keyed{}, false
		}
		return harness.Keyed{
			ID:    data.Message.ID,
			Entry: protocol.AssistantMessage(threadID, data.Message.ID, blocks, nil).At(at),
		}, true
	case "tool/result":
		var data toolResultData
		if json.Unmarshal(ev.Data, &data) != nil || data.Message.ToolCallID == "" {
			return harness.Keyed{}, false
		}
		blocks := resultBlocks(data.Message.Content)
		isError := data.Message.IsError
		if len(blocks) == 0 && data.Error != nil && data.Error.Reason != "" {
			blocks = append(blocks, protocol.Text(data.Error.Reason))
		}
		if data.Error != nil {
			isError = true
		}
		key := data.Message.ID
		if key == "" {
			key = fmt.Sprintf("tool-%d", ev.Seq)
		}
		return harness.Keyed{
			ID:    key,
			Entry: protocol.ToolResult(threadID, data.Message.ToolCallID, blocks, isError).At(at),
		}, true
	case "compaction/summary":
		var data compactionSummaryData
		if json.Unmarshal(ev.Data, &data) != nil {
			return harness.Keyed{}, false
		}
		reason := protocol.CompactAuto
		if data.SourceCommandID != "" {
			reason = protocol.CompactManual
		}
		return harness.Keyed{
			ID:    fmt.Sprintf("compaction-%d", ev.Seq),
			Entry: protocol.ContextBoundary(threadID, reason, protocol.Ptr(data.ShadowedTokenCount)).At(at),
		}, true
	}
	return harness.Keyed{}, false
}
