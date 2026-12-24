package claudecode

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
	// A Claude transcript can grow to megabytes, but the fields the directory
	// needs sit at the two ends: cwd and the first user message near the top,
	// a rename near the bottom.
	metaHeadBytes = 1 << 20
	metaTailBytes = 128 << 10
)

// nativeMetaLine is the subset of a transcript line that supplies directory
// metadata. The reader ignores everything else in the file.
type nativeMetaLine struct {
	Type        string     `json:"type"`
	Cwd         string     `json:"cwd"`
	Timestamp   time.Time  `json:"timestamp"`
	IsSidechain bool       `json:"isSidechain"`
	IsMeta      bool       `json:"isMeta"`
	CustomTitle string     `json:"customTitle"`
	Summary     string     `json:"summary"`
	AgentName   string     `json:"agentName"`
	Message     rawMessage `json:"message"`
}

// NativeSessions lists the Claude Code conversations stored under
// ~/.claude/projects, including ones started in a terminal. The registry skips
// any session it already has a row for.
func (b *Backend) NativeSessions(_ context.Context) ([]chat.NativeSession, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil, err
	}
	return listNativeSessions(filepath.Join(home, ".claude", "projects"))
}

func listNativeSessions(projectsDir string) ([]chat.NativeSession, error) {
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
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			sessionID := strings.TrimSuffix(name, ".jsonl")
			if sessionID == "" {
				continue
			}
			meta := readNativeMeta(filepath.Join(dir, name), info.Size())
			if meta.cwd == "" {
				continue
			}
			title := strings.TrimSpace(meta.custom)
			if title == "" {
				title = strings.TrimSpace(meta.summary)
			}
			if title == "" {
				title = strings.TrimSpace(meta.agent)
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
			sessions = append(sessions, chat.NativeSession{
				NativeID:  sessionID,
				ThreadID:  string(protocol.KindClaudeCode) + ":" + sessionID,
				Cwd:       meta.cwd,
				Title:     titlePtr,
				CreatedAt: created.UTC(),
				UpdatedAt: info.ModTime().UTC(),
			})
		}
	}
	return sessions, nil
}

type nativeMeta struct {
	cwd       string
	firstUser string
	custom    string
	summary   string
	agent     string
	created   time.Time
}

func readNativeMeta(path string, size int64) nativeMeta {
	var meta nativeMeta
	file, err := os.Open(path)
	if err != nil {
		return meta
	}
	defer file.Close()

	readNativeLines(io.LimitReader(file, metaHeadBytes), func(line nativeMetaLine) {
		if meta.cwd == "" && line.Cwd != "" {
			meta.cwd = line.Cwd
		}
		if meta.created.IsZero() && !line.Timestamp.IsZero() {
			meta.created = line.Timestamp
		}
		if line.CustomTitle != "" {
			meta.custom = line.CustomTitle
		}
		if line.Summary != "" {
			meta.summary = line.Summary
		}
		if line.AgentName != "" {
			meta.agent = line.AgentName
		}
		if meta.firstUser == "" {
			meta.firstUser = nativeUserTitle(line)
		}
	})
	if size > metaHeadBytes {
		if _, err := file.Seek(size-metaTailBytes, io.SeekStart); err == nil {
			reader := bufio.NewReader(file)
			// The window starts mid-line; drop that fragment before scanning.
			if _, err := reader.ReadBytes('\n'); err == nil {
				readNativeLines(reader, func(line nativeMetaLine) {
					if line.CustomTitle != "" {
						meta.custom = line.CustomTitle
					}
					if line.Summary != "" {
						meta.summary = line.Summary
					}
					if line.AgentName != "" {
						meta.agent = line.AgentName
					}
				})
			}
		}
	}
	return meta
}

func readNativeLines(reader io.Reader, visit func(nativeMetaLine)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var line nativeMetaLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		visit(line)
	}
}

func nativeUserTitle(line nativeMetaLine) string {
	if line.Type != "user" || line.IsSidechain || line.IsMeta {
		return ""
	}
	for _, block := range line.Message.blocks() {
		if block.Type != "text" {
			continue
		}
		text := strings.TrimSpace(block.Text)
		if text == "" {
			continue
		}
		if localCommandCaveat.MatchString(text) || localCommandPrompt.MatchString(text) ||
			localCommandOutput.MatchString(text) || taskNotification.MatchString(text) {
			continue
		}
		return chat.TitleFrom(text)
	}
	return ""
}
