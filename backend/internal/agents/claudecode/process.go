// Package claudecode drives the `claude` CLI over the same stream-json stdio
// protocol the official SDKs speak: newline-delimited JSON out of the process
// for transcript messages, and a request/response control channel multiplexed
// onto the same two pipes for everything interactive (initialize, interrupt,
// set_model, get_context_usage, and the CLI's own can_use_tool prompts).
package claudecode

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
)

// controlTimeout bounds a control round-trip. initialize is slower than the
// rest because the CLI starts MCP servers before answering it.
const (
	controlTimeout    = 60 * time.Second
	initializeTimeout = 120 * time.Second
	maxLineBytes      = 32 << 20
)

// envelope is the shape shared by everything on the CLI's stdout.
type envelope struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
	Response  json.RawMessage `json:"response"`
}

type controlResponse struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response"`
	Error     string          `json:"error"`
}

// handlers are what the owning session plugs into a process.
type handlers struct {
	// onMessage receives every non-control line, still as raw JSON.
	onMessage func(kind string, raw json.RawMessage)
	// onControlRequest receives a request the CLI made of us -- in practice
	// can_use_tool. Replying is the handler's job, via process.reply.
	onControlRequest func(requestID, subtype string, payload json.RawMessage)
	// onExit fires once, after the process is gone for any reason.
	onExit func(err error)
}

// process is one `claude` subprocess.
type process struct {
	*harness.Process
}

type launch struct {
	bin  string
	args []string
	cwd  string
	env  []string
}

func start(spec launch, h handlers) (*process, error) {
	proc, err := harness.Start(harness.Spec{
		Name: "claude process", Bin: spec.bin, Args: spec.args, Cwd: spec.cwd, Env: spec.env,
		MaxLineBytes: maxLineBytes,
	}, harness.Handlers{
		OnLine: func(p *harness.Process, line json.RawMessage) { dispatch(p, line, h) },
		OnExit: h.onExit,
	})
	if err != nil {
		return nil, err
	}
	return &process{Process: proc}, nil
}

func dispatch(p *harness.Process, line json.RawMessage, h handlers) {
	var env envelope
	if json.Unmarshal(line, &env) != nil {
		return // A line we cannot even classify is not worth a stream error.
	}
	switch env.Type {
	case "control_response":
		var response controlResponse
		if json.Unmarshal(env.Response, &response) != nil {
			return
		}
		if response.Subtype == "error" {
			p.Resolve(response.RequestID, nil, response.Error)
		} else {
			p.Resolve(response.RequestID, response.Response, "")
		}
	case "control_request":
		var req struct {
			Subtype string `json:"subtype"`
		}
		_ = json.Unmarshal(env.Request, &req)
		h.onControlRequest(env.RequestID, req.Subtype, env.Request)
	case "control_cancel_request":
		// The CLI abandoned a request it made of us; the pending decision
		// simply stops mattering and its answer is dropped on write.
	default:
		h.onMessage(env.Type, line)
	}
}

// initializeRequest switches the CLI into the control protocol; until it
// answers, can_use_tool prompts would have nowhere to go. perTaskStop adds the
// client's per-task stop affordance, which keeps an interrupt aimed at the
// running turn instead of killing every background agent with it.
func initializeRequest(perTaskStop bool) map[string]any {
	request := map[string]any{"subtype": "initialize", "hooks": nil}
	if perTaskStop {
		request["perTaskStopAffordance"] = true
	}
	return request
}

// control sends one control request and waits for its response. request must
// marshal to an object carrying at least {"subtype": ...}.
func (p *process) control(ctx context.Context, request any, timeout time.Duration) (json.RawMessage, error) {
	return p.Request(ctx, timeout, func(id string) any {
		return map[string]any{"type": "control_request", "request_id": id, "request": request}
	})
}

// reply answers a control request the CLI made of us.
func (p *process) reply(requestID string, payload any) error {
	return p.Send(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype": "success", "request_id": requestID, "response": payload,
		},
	})
}

func (p *process) replyError(requestID string, message string) error {
	return p.Send(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype": "error", "request_id": requestID, "error": message,
		},
	})
}
