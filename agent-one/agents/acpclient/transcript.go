package acpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// deleteDoubaoSession removes a session from Doubao's server-side history.
// Doubao's ACP server has no session/delete method; the CLI's own delete
// command is the only way to clean up probe and discarded sessions.
func deleteDoubaoSession(bin, sessionID string) {
	if bin == "" || sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, bin, "delete", sessionID, "--yes").Run()
}

// codebuddyHome is where CodeBuddy keeps its projects directory. The CLI
// honours CODEBUDDY_CONFIG_DIR, which is also how isolated profiles separate
// their history.
func codebuddyHome() string {
	if dir := os.Getenv("CODEBUDDY_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codebuddy")
}

// compressWorkspacePath mirrors CodeBuddy's compressWorkspacePathName: every
// path separator and colon becomes a hyphen, leading and trailing hyphens are
// dropped, runs collapse, and over-long names are cut to 180 bytes plus a
// base36 hash suffix.
func compressWorkspacePath(path string) string {
	base := strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(path)
	base = strings.Trim(base, "-")
	for strings.Contains(base, "--") {
		base = strings.ReplaceAll(base, "--", "-")
	}
	if len(base) <= 255 {
		return base
	}
	var hash uint32 = 5381
	for _, unit := range utf16.Encode([]rune(base)) {
		hash = ((hash << 5) + hash) ^ uint32(unit)
	}
	cut := min(180, len(base))
	for cut > 0 && base[cut]&0xc0 == 0x80 {
		cut--
	}
	return base[:cut] + "-" + strconv.FormatUint(uint64(hash), 36)
}

func codebuddyTranscriptPath(cwd, sessionID string) string {
	home := codebuddyHome()
	if home == "" || sessionID == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	return filepath.Join(home, "projects", compressWorkspacePath(cwd), sessionID+".jsonl")
}

func removeCodebuddySession(cwd, sessionID string) {
	path := codebuddyTranscriptPath(cwd, sessionID)
	if path == "" {
		return
	}
	_ = os.Remove(path)
	_ = os.RemoveAll(strings.TrimSuffix(path, ".jsonl"))
}

type transcriptLine struct {
	Type         string            `json:"type"`
	Role         string            `json:"role"`
	Cwd          string            `json:"cwd"`
	CustomTitle  string            `json:"customTitle"`
	Summary      string            `json:"summary"`
	Subtype      string            `json:"subtype"`
	UUID         string            `json:"uuid"`
	ID           string            `json:"id"`
	Timestamp    json.RawMessage   `json:"timestamp"`
	IsSidechain  bool              `json:"isSidechain"`
	IsMeta       bool              `json:"isMeta"`
	Content      json.RawMessage   `json:"content"`
	RawContent   []transcriptBlock `json:"rawContent"`
	CallID       string            `json:"callId"`
	Name         string            `json:"name"`
	Arguments    json.RawMessage   `json:"arguments"`
	Output       json.RawMessage   `json:"output"`
	Status       string            `json:"status"`
	IsError      bool              `json:"isError"`
	ProviderData struct {
		MessageID string `json:"messageId"`
	} `json:"providerData"`
	Message struct {
		ID      string          `json:"id"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type transcriptBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Image     string          `json:"image"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

// at reads the timestamps the CLI has written over its versions: unix
// milliseconds in current records and RFC 3339 strings in older ones.
func (l *transcriptLine) at() time.Time {
	raw := bytes.TrimSpace(l.Timestamp)
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}
	}
	var ms float64
	if json.Unmarshal(raw, &ms) == nil {
		if ms > 1e12 {
			return time.UnixMilli(int64(ms)).UTC()
		}
		return time.Unix(int64(ms), 0).UTC()
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func (l *transcriptLine) entryID() string {
	if l.ID != "" {
		return l.ID
	}
	if l.UUID != "" {
		return l.UUID
	}
	return l.Message.ID
}

func (l *transcriptLine) messageID() string {
	if l.ProviderData.MessageID != "" {
		return l.ProviderData.MessageID
	}
	if l.ID != "" {
		return l.ID
	}
	return l.UUID
}

func parseBlocks(raw json.RawMessage) []transcriptBlock {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || string(trim) == "null" {
		return nil
	}
	if trim[0] == '[' {
		var blocks []transcriptBlock
		if json.Unmarshal(trim, &blocks) == nil {
			return blocks
		}
	}
	var one transcriptBlock
	if json.Unmarshal(trim, &one) == nil && one.Type != "" {
		return []transcriptBlock{one}
	}
	var text string
	if json.Unmarshal(trim, &text) == nil && text != "" {
		return []transcriptBlock{{Type: "text", Text: text}}
	}
	return nil
}

func (l *transcriptLine) blocks() []transcriptBlock {
	if blocks := parseBlocks(l.Content); len(blocks) > 0 {
		return blocks
	}
	return parseBlocks(l.Message.Content)
}

func imageBlock(block transcriptBlock) (protocol.ImageBlock, bool) {
	image := protocol.ImageBlock{Type: "image"}
	if block.Source != nil {
		image.MediaType, image.DataBase64 = block.Source.MediaType, block.Source.Data
	} else if strings.HasPrefix(block.Image, "data:") {
		meta, data, ok := strings.Cut(strings.TrimPrefix(block.Image, "data:"), ",")
		if !ok || !strings.HasSuffix(meta, ";base64") {
			return protocol.ImageBlock{}, false
		}
		image.MediaType = strings.TrimSuffix(meta, ";base64")
		image.DataBase64 = data
	}
	if !image.Valid() {
		return protocol.ImageBlock{}, false
	}
	return image, true
}

func resultBlocks(raw json.RawMessage) []protocol.ContentBlock {
	blocks := parseBlocks(raw)
	out := make([]protocol.ContentBlock, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text", "input_text", "output_text":
			if block.Text != "" {
				out = append(out, protocol.Text(block.Text))
			}
		case "image", "input_image", "output_image":
			if image, ok := imageBlock(block); ok {
				out = append(out, image)
			}
		}
	}
	return out
}

func assistantBlocks(blocks []transcriptBlock) []protocol.ContentBlock {
	out := make([]protocol.ContentBlock, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text", "input_text", "output_text":
			if block.Text != "" {
				out = append(out, protocol.Text(block.Text))
			}
		case "thinking", "reasoning_text":
			text := block.Thinking
			if text == "" {
				text = block.Text
			}
			if text != "" {
				out = append(out, protocol.Thinking(text))
			}
		case "image", "input_image", "output_image":
			if image, ok := imageBlock(block); ok {
				out = append(out, image)
			}
		case "tool_use":
			if block.ID == "" || block.Name == "" {
				continue
			}
			input := block.Input
			if len(input) == 0 || string(input) == "null" {
				input = json.RawMessage(`{}`)
			}
			out = append(out, protocol.ToolUseBlock{
				Type: "tool_use", ID: block.ID, Name: block.Name,
				ToolKind: toolKindFor(block.Name, ""), Input: input,
			})
		}
	}
	return out
}

func reasoningBlocks(blocks []transcriptBlock) []protocol.ContentBlock {
	out := make([]protocol.ContentBlock, 0, len(blocks))
	for _, block := range blocks {
		text := block.Thinking
		if text == "" {
			text = block.Text
		}
		if text != "" {
			out = append(out, protocol.Thinking(text))
		}
	}
	return out
}

func userBlocks(blocks []transcriptBlock) []protocol.UserBlock {
	out := make([]protocol.UserBlock, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text", "input_text", "output_text":
			if block.Text != "" {
				out = append(out, protocol.Text(block.Text))
			}
		case "image", "input_image", "output_image":
			if image, ok := imageBlock(block); ok {
				out = append(out, image)
			}
		}
	}
	return out
}

func toolUseInput(raw json.RawMessage) json.RawMessage {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || string(trim) == "null" {
		return json.RawMessage(`{}`)
	}
	if trim[0] == '"' {
		var text string
		if json.Unmarshal(trim, &text) == nil {
			trim = bytes.TrimSpace([]byte(text))
		}
	}
	if len(trim) == 0 || !json.Valid(trim) {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trim)
}

// readTranscript maps WorkBuddy's JSONL transcript onto the protocol's settled
// entry types. Doubao never reaches here: its history lives on the service and
// has no local file.
func readTranscript(threadID, cwd, sessionID string, before string, limit int) (protocol.TranscriptPage, error) {
	path := codebuddyTranscriptPath(cwd, sessionID)
	if path == "" {
		return protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}, nil
	}
	file, err := harness.OpenTranscript(path, "transcript")
	if err != nil || file == nil {
		return protocol.TranscriptPage{Entries: []protocol.TranscriptEntry{}}, err
	}
	defer file.Close()

	entries := []harness.Keyed{}
	// One model step can span a reasoning record, a function_call record and
	// an assistant text record under one provider message id; they grow the
	// assistant entry the first record opened.
	assistantAt := map[string]int{}
	appendAssistant := func(msgID, keyID string, blocks []protocol.ContentBlock, at time.Time) {
		if len(blocks) == 0 {
			return
		}
		if at, opened := assistantAt[msgID]; opened && msgID != "" {
			grown := entries[at].Entry.(protocol.AssistantMessageEvent)
			grown.Blocks = append(grown.Blocks, blocks...)
			entries[at].Entry = grown
			return
		}
		if keyID == "" {
			keyID = msgID
		}
		assistantAt[msgID] = len(entries)
		message := protocol.AssistantMessage(threadID, msgID, blocks, nil).At(at)
		entries = append(entries, harness.Keyed{ID: keyID, Entry: message})
	}

	err = harness.ScanLines(file, "transcript", maxLineBytes, func(raw []byte) {
		var line transcriptLine
		if json.Unmarshal(raw, &line) != nil || line.IsSidechain || line.IsMeta {
			return
		}
		at := line.at()
		switch line.Type {
		case "message":
			blocks := line.blocks()
			switch line.Role {
			case "assistant":
				appendAssistant(line.messageID(), line.messageID(), assistantBlocks(blocks), at)
			case "user":
				if visible := userBlocks(blocks); len(visible) > 0 {
					entry := protocol.UserMessage(threadID, line.entryID(), visible, nil, nil).At(at)
					entries = append(entries, harness.Keyed{ID: line.entryID(), Entry: entry})
				}
			}
		case "reasoning":
			appendAssistant(line.messageID(), line.messageID(), reasoningBlocks(line.RawContent), at)
		case "function_call":
			if line.CallID == "" || line.Name == "" {
				return
			}
			block := protocol.ToolUseBlock{
				Type: "tool_use", ID: line.CallID, Name: line.Name,
				ToolKind: toolKindFor(line.Name, ""), Input: toolUseInput(line.Arguments),
			}
			appendAssistant(line.messageID(), line.messageID(), []protocol.ContentBlock{block}, at)
		case "function_call_result":
			if line.CallID == "" {
				return
			}
			isError := line.IsError || (line.Status != "" && line.Status != "completed")
			entry := protocol.ToolCallResult(threadID, line.CallID, resultBlocks(line.Output), isError).At(at)
			entries = append(entries, harness.Keyed{ID: line.entryID(), Entry: entry})
		case "assistant":
			appendAssistant(line.Message.ID, line.UUID, assistantBlocks(line.blocks()), at)
		case "user":
			blocks := line.blocks()
			out := []protocol.TranscriptEntry{}
			for _, block := range blocks {
				if block.Type == "tool_result" {
					out = append(out, protocol.ToolCallResult(threadID, block.ToolUseID,
						resultBlocks(block.Content), block.IsError).At(at))
				}
			}
			if visible := userBlocks(blocks); len(visible) > 0 {
				out = append(out, protocol.UserMessage(threadID, line.UUID, visible, nil, nil).At(at))
			}
			for _, entry := range out {
				entries = append(entries, harness.Keyed{ID: line.UUID, Entry: entry})
			}
		case "system":
			if line.Subtype == "compact_boundary" {
				boundary := protocol.ContextBoundary(threadID, protocol.CompactAuto, nil).At(at)
				entries = append(entries, harness.Keyed{ID: line.entryID(), Entry: boundary})
			}
		}
	})
	if err != nil {
		return protocol.TranscriptPage{}, err
	}
	return harness.PageEntries(entries, before, limit), nil
}
