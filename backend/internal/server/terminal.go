package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// The origin check already ran in guard, which knows about the Vite dev proxy
// and configured origins. The library's own same-host rule cannot see either.
var terminalUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 32 << 10,
	CheckOrigin:     func(*http.Request) bool { return true },
}

// terminalMessage is the JSON text frame spoken in both directions. PTY output
// travels as binary frames so arbitrary bytes reach xterm untouched.
type terminalMessage struct {
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Code    *int   `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// terminalSocket runs one shell per WebSocket connection: opening the socket
// starts the shell in cwd, closing it ends the whole process group.
func (s *Server) terminalSocket(w http.ResponseWriter, r *http.Request) {
	cwd := r.URL.Query().Get("cwd")
	if cwd == "" {
		cwd = s.cfg.RootDir
	}
	resolved, err := chat.ValidateCwd(cwd)
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	cols := intParam(r, "cols", 80, 10, 500)
	rows := intParam(r, "rows", 24, 5, 200)

	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Dir = resolved
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		_ = conn.WriteJSON(terminalMessage{Type: "error", Message: "cannot start shell: " + err.Error()})
		return
	}

	var writeMu sync.Mutex
	send := func(messageType int, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteMessage(messageType, data)
	}
	sendJSON := func(message terminalMessage) error {
		raw, err := json.Marshal(message)
		if err != nil {
			return err
		}
		return send(websocket.TextMessage, raw)
	}

	var exited atomic.Bool
	processDone := make(chan struct{})

	// PTY output to the browser, then one exit frame once the shell is reaped.
	go func() {
		defer close(processDone)
		buf := make([]byte, 32<<10)
		for {
			n, readErr := ptmx.Read(buf)
			if n > 0 {
				if err := send(websocket.BinaryMessage, buf[:n]); err != nil {
					break
				}
			}
			if readErr != nil {
				break
			}
		}
		waitErr := cmd.Wait()
		exited.Store(true)
		code := 0
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = -1
			}
		}
		_ = sendJSON(terminalMessage{Type: "exit", Code: &code})
		_ = conn.Close()
	}()

read:
	for {
		messageType, data, readErr := conn.ReadMessage()
		if readErr != nil {
			break
		}
		if messageType != websocket.TextMessage {
			continue
		}
		var message terminalMessage
		if err := json.Unmarshal(data, &message); err != nil {
			continue
		}
		switch message.Type {
		case "input":
			if message.Data == "" {
				continue
			}
			if _, err := ptmx.Write([]byte(message.Data)); err != nil {
				break read
			}
		case "resize":
			if message.Cols <= 0 || message.Rows <= 0 {
				continue
			}
			size := &pty.Winsize{
				Rows: uint16(clamp(message.Rows, 5, 200)),
				Cols: uint16(clamp(message.Cols, 10, 500)),
			}
			_ = pty.Setsize(ptmx, size)
		}
	}

	// The shell started its own session, so the negative pid reaches every
	// process it spawned. A shell that already exited must not be signalled.
	if !exited.Load() && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
	}
	_ = ptmx.Close()
	<-processDone
}
