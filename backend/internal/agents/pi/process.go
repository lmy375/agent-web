// Package pi drives the `pi` coding agent through its RPC mode: one subprocess
// per live thread, one JSON object per line on stdin and on stdout, and every
// command answered by a response line carrying the id the command was sent
// with. pi keeps stdout to JSON alone -- its own console output is redirected
// to stderr -- and exits cleanly when stdin closes.
package pi

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/lmy375/agent-web/backend/internal/agents/harness"
)

const (
	requestTimeout = 60 * time.Second
	// startupTimeout covers the first request after a launch: pi loads its
	// model catalog, extensions and the session file before it answers.
	startupTimeout = 120 * time.Second
	// maxLineBytes bounds one stdout line. pi echoes an owner prompt back as
	// one line, base64 images included, so this has to hold what the image
	// limits let through.
	maxLineBytes = 128 << 20
)

// response is the line pi writes for every command it was sent.
type response struct {
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
}

// handlers are what the owning session plugs into a process. All of them run
// on the reader goroutine, one line at a time, so none of them may wait for a
// response of its own.
type handlers struct {
	// onEvent receives every line that is neither a response nor an
	// extension dialog, still as raw JSON.
	onEvent func(kind string, raw json.RawMessage)
	// onUIRequest receives an extension_ui_request; answering, when the
	// method needs an answer, is the handler's job via process.send.
	onUIRequest func(raw json.RawMessage)
	// onExit fires once, after the process is gone for any reason.
	onExit func(err error)
}

// process is one `pi --mode rpc` subprocess.
type process struct {
	*harness.Process
}

type launch struct {
	bin  string
	args []string
	cwd  string
}

func start(spec launch, h handlers) (*process, error) {
	proc, err := harness.Start(harness.Spec{
		Name: "pi process", Bin: spec.bin, Args: spec.args, Cwd: spec.cwd,
		MaxLineBytes: maxLineBytes,
	}, harness.Handlers{
		OnLine: func(p *harness.Process, line json.RawMessage) {
			var head struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &head) != nil {
				return // A line we cannot even classify is not worth a stream error.
			}
			switch head.Type {
			case "response":
				var r response
				if json.Unmarshal(line, &r) != nil {
					return
				}
				if r.Success {
					p.Resolve(r.ID, r.Data, "")
				} else {
					p.Resolve(r.ID, nil, r.Error)
				}
			case "extension_ui_request":
				h.onUIRequest(line)
			default:
				h.onEvent(head.Type, line)
			}
		},
		OnExit: h.onExit,
	})
	if err != nil {
		return nil, err
	}
	return &process{Process: proc}, nil
}

// send writes one line pi will not answer, such as an extension_ui_response.
func (p *process) send(v any) error { return p.Send(v) }

// request sends one command and waits for its response. cmd must marshal to
// an object carrying at least {"type": ...}; the id is added here. A response
// with success:false is returned as an error carrying pi's message.
func (p *process) request(ctx context.Context, cmd map[string]any, timeout time.Duration) (json.RawMessage, error) {
	return p.Request(ctx, timeout, func(id string) any {
		line := maps.Clone(cmd)
		line["id"] = id
		return line
	})
}
