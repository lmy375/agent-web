package pi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

const (
	// A pi session file grows with the whole conversation, but the directory
	// only needs the header, the first user message and the latest rename.
	nativeHeadBytes = 1 << 20
	nativeTailBytes = 128 << 10
)

type nativeHeader struct {
	Type      string    `json:"type"`
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Cwd       string    `json:"cwd"`
}

type nativeEntry struct {
	Type    string       `json:"type"`
	Name    string       `json:"name"`
	Message agentMessage `json:"message"`
}

// NativeSessions lists the pi conversations in pi's own agent directory and in
// the generated agent directory used while a model override is active. Both
// use the same layout: sessions/<encoded cwd>/<timestamp>_<uuid>.jsonl.
func (b *Backend) NativeSessions(_ context.Context) ([]chat.NativeSession, error) {
	roots := []string{}
	if env := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); env != "" {
		if env == "~" || strings.HasPrefix(env, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				env = filepath.Join(home, env[1:])
			}
		}
		roots = append(roots, filepath.Join(env, "sessions"))
	} else if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".pi", "agent", "sessions"))
	}
	roots = append(roots, filepath.Join(b.agentDir(), "sessions"))

	seen := map[string]bool{}
	sessions := []chat.NativeSession{}
	for _, root := range roots {
		projects, err := os.ReadDir(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, project := range projects {
			if !project.IsDir() {
				continue
			}
			dir := filepath.Join(root, project.Name())
			files, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, file := range files {
				if file.IsDir() || !strings.HasSuffix(file.Name(), ".jsonl") {
					continue
				}
				info, err := file.Info()
				if err != nil {
					continue
				}
				session, ok := readNativeSession(filepath.Join(dir, file.Name()), info)
				if !ok || seen[session.ThreadID] {
					continue
				}
				seen[session.ThreadID] = true
				sessions = append(sessions, session)
			}
		}
	}
	return sessions, nil
}

func readNativeSession(path string, info os.FileInfo) (chat.NativeSession, bool) {
	file, err := os.Open(path)
	if err != nil {
		return chat.NativeSession{}, false
	}
	defer file.Close()

	head := bufio.NewReader(io.LimitReader(file, nativeHeadBytes))
	headerLine, err := head.ReadBytes('\n')
	if err != nil && len(headerLine) == 0 {
		return chat.NativeSession{}, false
	}
	var header nativeHeader
	if json.Unmarshal(headerLine, &header) != nil || header.Type != "session" || header.ID == "" || header.Cwd == "" {
		return chat.NativeSession{}, false
	}

	firstUser := ""
	name := ""
	readNativeEntries(head, func(entry nativeEntry) {
		if entry.Type == "session_info" {
			name = strings.TrimSpace(entry.Name)
			return
		}
		if entry.Type != "message" || entry.Message.Role != "user" || firstUser != "" {
			return
		}
		var text strings.Builder
		for _, part := range entry.Message.Content {
			if part.Type == "text" {
				text.WriteString(part.Text)
				text.WriteString(" ")
			}
		}
		firstUser = chat.TitleFrom(text.String())
	})
	if info.Size() > nativeHeadBytes {
		if _, err := file.Seek(info.Size()-nativeTailBytes, io.SeekStart); err == nil {
			tail := bufio.NewReader(file)
			// The window starts mid-line; drop that fragment before scanning.
			if _, err := tail.ReadBytes('\n'); err == nil {
				readNativeEntries(tail, func(entry nativeEntry) {
					if entry.Type == "session_info" {
						name = strings.TrimSpace(entry.Name)
					}
				})
			}
		}
	}

	title := name
	if title == "" {
		title = firstUser
	}
	var titlePtr *string
	if title != "" {
		titlePtr = &title
	}
	created := header.Timestamp
	if created.IsZero() {
		created = info.ModTime()
	}
	return chat.NativeSession{
		NativeID:  path,
		ThreadID:  string(protocol.KindPi) + ":" + header.ID,
		Cwd:       header.Cwd,
		Title:     titlePtr,
		CreatedAt: created.UTC(),
		UpdatedAt: info.ModTime().UTC(),
	}, true
}

func readNativeEntries(reader io.Reader, visit func(nativeEntry)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var entry nativeEntry
		if json.Unmarshal(scanner.Bytes(), &entry) != nil {
			continue
		}
		visit(entry)
	}
}
