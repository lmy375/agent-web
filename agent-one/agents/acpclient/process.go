package acpclient

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
)

const (
	requestTimeout = 60 * time.Second
	// startupTimeout covers initialize and session/new: the CLI may load its
	// plugin set and reach the account service before answering.
	startupTimeout = 120 * time.Second
	// turnTimeout is how long session/prompt may stay open. ACP answers the
	// request when the whole turn ends, and turns can run for hours; the
	// pending request is also failed as soon as the process exits.
	turnTimeout  = 24 * time.Hour
	maxLineBytes = 64 << 20
)

// handlers are what the owning session plugs into a process. All of them run
// on the reader goroutine, one line at a time, so none of them may wait for a
// response of its own.
type handlers struct {
	// onNotification receives every notification frame.
	onNotification func(method string, params json.RawMessage)
	// onRequest receives a server-to-client request; replying is the handler's
	// job through process.reply.
	onRequest func(proc *process, method string, rpcID, params json.RawMessage)
	// onExit fires once, after the process is gone for any reason.
	onExit func(proc *process, err error)
}

// process is one ACP CLI subprocess. ready lets the reader goroutine see the
// wrapper pointer before handing it to callbacks, so an exit before start
// returns still names the same process.
type process struct {
	*harness.Process
	ready chan struct{}
	// settled closes once the session has finished handling this process's
	// exit, so tests and teardown can wait for the reader goroutine.
	settled    chan struct{}
	settleOnce sync.Once
}

func (p *process) markSettled() { p.settleOnce.Do(func() { close(p.settled) }) }

func start(spec harness.Spec, h handlers) (*process, error) {
	proc := &process{ready: make(chan struct{}), settled: make(chan struct{})}
	hp, err := harness.Start(spec, harness.Handlers{
		OnLine: func(_ *harness.Process, line json.RawMessage) {
			<-proc.ready
			routeLine(proc, line, h)
		},
		OnExit: func(err error) {
			<-proc.ready
			h.onExit(proc, err)
		},
	})
	if err != nil {
		close(proc.ready)
		return nil, err
	}
	proc.Process = hp
	close(proc.ready)
	return proc, nil
}

// routeLine tells a server request, a notification and a response apart. A
// frame with both method and id is a request; with only method it is a
// notification; with only id it answers one of our requests.
func routeLine(proc *process, line json.RawMessage, h handlers) {
	var frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &frame) != nil {
		return
	}
	hasID := len(frame.ID) > 0 && string(frame.ID) != "null"
	switch {
	case frame.Method != "" && hasID:
		h.onRequest(proc, frame.Method, frame.ID, frame.Params)
	case frame.Method != "":
		h.onNotification(frame.Method, frame.Params)
	case hasID:
		var id string
		if json.Unmarshal(frame.ID, &id) != nil {
			return
		}
		if frame.Error != nil {
			proc.Resolve(id, nil, frame.Error.Message)
			return
		}
		proc.Resolve(id, frame.Result, "")
	}
}

// request sends one JSON-RPC call and waits for its response.
func (p *process) request(ctx context.Context, timeout time.Duration, method string, params any) (json.RawMessage, error) {
	return p.Request(ctx, timeout, func(id string) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	})
}

// reply answers a server-to-client request, keeping the request's own id value
// (the CLIs send both string and numeric ids).
func (p *process) reply(rpcID json.RawMessage, result any) error {
	return p.Send(map[string]any{"jsonrpc": "2.0", "id": rpcID, "result": result})
}

func (p *process) replyError(rpcID json.RawMessage, code int, message string) error {
	return p.Send(map[string]any{
		"jsonrpc": "2.0", "id": rpcID,
		"error": map[string]any{"code": code, "message": message},
	})
}
