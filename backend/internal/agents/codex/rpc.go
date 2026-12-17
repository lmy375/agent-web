// Package codex drives `codex app-server`: one process for every thread, with
// JSON-RPC 2.0 over stdio. Unlike the Claude CLI, the server is multi-threaded,
// so notifications carry a threadId and the backend fans them out itself.
package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
)

const (
	requestTimeout = 120 * time.Second
	maxLineBytes   = 32 << 20
)

// message is any JSON-RPC frame. A request has an id and a method, a
// notification a method alone, and a response an id alone.
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e rpcError) Error() string { return fmt.Sprintf("codex error %d: %s", e.Code, e.Message) }

// rpcHandlers are what the backend plugs into the client.
type rpcHandlers struct {
	// onNotification receives a server-initiated message with no reply.
	onNotification func(method string, params json.RawMessage)
	// onRequest receives a server-initiated request the backend must answer
	// via client.respond, most importantly the approval prompts.
	onRequest func(id json.RawMessage, method string, params json.RawMessage)
	onExit    func(err error)
}

// client is one `codex app-server` process.
type client struct {
	*harness.Process
}

func dial(bin, cwd string, h rpcHandlers) (*client, error) {
	// Ask for summarized reasoning: the app-server otherwise streams none at
	// all and the UI has nothing to show. Claude's --thinking-display is the
	// same ask, and there is no per-turn knob for it.
	proc, err := harness.Start(harness.Spec{
		Name: "codex app-server", Bin: bin,
		Args: []string{"app-server", "-c", "model_reasoning_summary=detailed"},
		Cwd:  cwd, MaxLineBytes: maxLineBytes,
	}, harness.Handlers{
		OnLine: func(p *harness.Process, line json.RawMessage) {
			var msg message
			if json.Unmarshal(line, &msg) != nil {
				return
			}
			switch {
			case msg.Method != "" && len(msg.ID) > 0:
				h.onRequest(msg.ID, msg.Method, msg.Params)
			case msg.Method != "":
				h.onNotification(msg.Method, msg.Params)
			case len(msg.ID) > 0:
				key := strings.Trim(string(msg.ID), `"`)
				if msg.Error != nil {
					p.Resolve(key, nil, msg.Error.Error())
				} else {
					p.Resolve(key, msg.Result, "")
				}
			}
		},
		OnExit: h.onExit,
	})
	if err != nil {
		return nil, err
	}
	return &client{Process: proc}, nil
}

func (c *client) notify(method string, params any) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// call sends a request and decodes its result into out, which may be nil when
// the caller only needs to know the request succeeded.
func (c *client) call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.Request(ctx, requestTimeout, func(id string) any {
		return map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "method": method, "params": params}
	})
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// respond answers a request the server made of us.
func (c *client) respond(id json.RawMessage, result any) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}
