// Package codex drives `codex app-server`: one process for every thread, with
// JSON-RPC 2.0 over stdio. Unlike the Claude CLI, the server is multi-threaded,
// so notifications carry a threadId and the backend fans them out itself.
package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
	"github.com/lmy375/agent-web/backend/internal/protocol"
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
	// exited closes after OnExit has finished, so stop can wait until the
	// backend has forgotten the process before a replacement starts.
	exited chan struct{}
}

// stop ends the process and waits for its exit bookkeeping to finish.
func (c *client) stop() {
	c.Stop()
	<-c.exited
}

func dial(bin, cwd string, cfg protocol.ModelConfig, h rpcHandlers) (*client, error) {
	// Ask for summarized reasoning: the app-server otherwise streams none at
	// all and the UI has nothing to show. Claude's --thinking-display is the
	// same ask, and there is no per-turn knob for it.
	args := []string{"app-server", "-c", "model_reasoning_summary=detailed"}
	var env []string
	if cfg.Active() {
		// --config overrides the owner's config.toml provider so Codex talks to
		// the configured endpoint whatever model_provider it names there.
		args = append(args,
			"-c", `model_provider="agent_web"`,
			"-c", `model_providers.agent_web.name="agent-web"`,
			"-c", "model_providers.agent_web.base_url="+strconv.Quote(cfg.BaseURL),
			"-c", `model_providers.agent_web.env_key="OPENAI_API_KEY"`,
			"-c", `model_providers.agent_web.wire_api="responses"`,
			"-c", "model="+strconv.Quote(cfg.Model),
		)
		env = append(env, "OPENAI_API_KEY="+cfg.Credential(), "OPENAI_BASE_URL="+cfg.BaseURL)
	}
	exited := make(chan struct{})
	proc, err := harness.Start(harness.Spec{
		Name: "codex app-server", Bin: bin,
		Args: args, Cwd: cwd, Env: env, MaxLineBytes: maxLineBytes,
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
		OnExit: func(err error) {
			h.onExit(err)
			close(exited)
		},
	})
	if err != nil {
		return nil, err
	}
	return &client{Process: proc, exited: exited}, nil
}

func (c *client) notify(method string, params any) error {
	return c.Send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// call sends a request and decodes its result into out, which may be nil when
// the caller only needs to know the request succeeded.
func (c *client) call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.Request(ctx, requestTimeout, func(id string) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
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
