package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/config"
	"github.com/lmy375/agent-web/backend/internal/server"
)

func TestTerminalSocketRunsCommands(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	work := t.TempDir()
	ts := newFileServer(t, work)
	endpoint := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/terminal?cwd=" + url.QueryEscape(work) + "&cols=80&rows=24"

	conn, _, err := websocket.DefaultDialer.Dial(endpoint, nil)
	if err != nil {
		t.Fatalf("dial terminal: %v", err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	if err := conn.WriteJSON(map[string]any{"type": "input", "data": "echo AGENTWEB_$((21+21))\n"}); err != nil {
		t.Fatalf("send input: %v", err)
	}
	if err := conn.WriteJSON(map[string]any{"type": "resize", "cols": 100, "rows": 30}); err != nil {
		t.Fatalf("send resize: %v", err)
	}

	output := readTerminalUntil(t, conn, "AGENTWEB_42")
	if !strings.Contains(output, "AGENTWEB_42") {
		t.Fatalf("output did not contain command result: %q", output)
	}

	if err := conn.WriteJSON(map[string]any{"type": "input", "data": "exit 7\n"}); err != nil {
		t.Fatalf("send exit: %v", err)
	}
	code := readTerminalExit(t, conn)
	if code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
}

func TestTerminalRequiresAuthWhenPasswordSet(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	work := t.TempDir()
	cfg := config.Config{RootDir: work, DataDir: t.TempDir(), Password: "secret", AuthTTLS: 60}
	registry, err := chat.NewRegistry(filepath.Join(cfg.DataDir, "threads.db"))
	if err != nil {
		t.Fatalf("open registry: %v", err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	svc := chat.NewService(registry, chat.NewHub())
	t.Cleanup(svc.Close)
	ts := httptest.NewServer(server.New(cfg, svc))
	t.Cleanup(ts.Close)

	endpoint := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/terminal?cwd=" + url.QueryEscape(work)
	_, response, err := websocket.DefaultDialer.Dial(endpoint, nil)
	if err == nil {
		t.Fatal("unauthenticated terminal connection was accepted")
	}
	if response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %v, err = %v", response, err)
	}
}

// readTerminalUntil accumulates binary PTY output until want appears.
func readTerminalUntil(t *testing.T, conn *websocket.Conn, want string) string {
	t.Helper()
	var output strings.Builder
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read terminal output (have %q): %v", output.String(), err)
		}
		if messageType == websocket.BinaryMessage {
			output.Write(data)
			if strings.Contains(output.String(), want) {
				return output.String()
			}
			continue
		}
		if messageType == websocket.TextMessage {
			var message struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &message)
			if message.Type == "error" {
				t.Fatalf("terminal error: %s", message.Message)
			}
		}
	}
}

func readTerminalExit(t *testing.T, conn *websocket.Conn) int {
	t.Helper()
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read terminal exit: %v", err)
		}
		if messageType != websocket.TextMessage {
			continue
		}
		var message struct {
			Type string `json:"type"`
			Code *int   `json:"code"`
		}
		if err := json.Unmarshal(data, &message); err != nil {
			t.Fatalf("decode terminal frame %s: %v", data, err)
		}
		if message.Type == "exit" && message.Code != nil {
			return *message.Code
		}
	}
}
