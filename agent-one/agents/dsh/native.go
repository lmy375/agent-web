package dsh

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// nativeMetaBytes bounds how much of the decompressed log is read for the
// header and the first user message; the rest of the log is conversation
// content the directory does not need.
const nativeMetaBytes = 512 << 10

type nativeHeader struct {
	Type            string `json:"type"`
	ID              string `json:"id"`
	CreatedAt       int64  `json:"createdAt"`
	Cwd             string `json:"cwd"`
	DelegationDepth int    `json:"delegationDepth"`
}

// NativeSessions lists the sessions stored under dsh's home directory,
// whether this UI or a terminal started them. Sub-agent sessions share the
// same layout and are listed too; their ids remain valid to hand back to dsh.
func (b *Backend) NativeSessions(_ context.Context) ([]chat.NativeSession, error) {
	home := dshHome()
	if home == "" {
		return nil, nil
	}
	dirs, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*"))
	if err != nil {
		return nil, err
	}
	sessions := []chat.NativeSession{}
	for _, dir := range dirs {
		stat, err := os.Stat(dir)
		if err != nil || !stat.IsDir() {
			continue
		}
		path := ""
		for _, name := range []string{"session.v4.jsonl.zstd", "session.v4.jsonl"} {
			candidate := filepath.Join(dir, name)
			if fileInfo, err := os.Stat(candidate); err == nil && !fileInfo.IsDir() {
				path = candidate
				break
			}
		}
		if path == "" {
			continue
		}
		if session, ok := readNativeSession(path); ok {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func readNativeSession(path string) (chat.NativeSession, bool) {
	file, err := os.Open(path)
	if err != nil {
		return chat.NativeSession{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return chat.NativeSession{}, false
	}
	var reader io.Reader = file
	if strings.HasSuffix(path, ".zstd") {
		decoder, err := zstd.NewReader(file)
		if err != nil {
			return chat.NativeSession{}, false
		}
		defer decoder.Close()
		reader = decoder
	}

	scanner := bufio.NewScanner(io.LimitReader(reader, nativeMetaBytes))
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	if !scanner.Scan() {
		return chat.NativeSession{}, false
	}
	var header nativeHeader
	if json.Unmarshal(scanner.Bytes(), &header) != nil || header.Type != "session" || header.ID == "" || header.Cwd == "" || header.DelegationDepth > 0 {
		return chat.NativeSession{}, false
	}
	title := ""
	for scanner.Scan() {
		var ev sessionEvent
		if json.Unmarshal(scanner.Bytes(), &ev) != nil || ev.Type != "user/message" {
			continue
		}
		var data userMessageData
		if json.Unmarshal(ev.Data, &data) != nil || data.ID == "" || data.Source.Kind != "user" {
			continue
		}
		for _, part := range data.Content {
			if part.Type != "text" {
				continue
			}
			if title = chat.TitleFrom(part.Text); title != "" {
				break
			}
		}
		if title != "" {
			break
		}
	}

	var titlePtr *string
	if title != "" {
		titlePtr = &title
	}
	created := time.Time{}
	if header.CreatedAt > 0 {
		created = time.UnixMilli(header.CreatedAt).UTC()
	} else {
		created = info.ModTime().UTC()
	}
	return chat.NativeSession{
		NativeID:  header.ID,
		ThreadID:  string(protocol.KindDSH) + ":" + header.ID,
		Cwd:       header.Cwd,
		Title:     titlePtr,
		CreatedAt: created,
		UpdatedAt: info.ModTime().UTC(),
	}, true
}
