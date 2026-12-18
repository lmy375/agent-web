package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lmy375/agent-web/agent-one"
)

// Options configures the ACP bridge.
type Options struct {
	// DefaultAgent is used when a client creates a session without choosing
	// one in _meta.agent-one.agent. Empty picks the first available kind.
	DefaultAgent agentone.AgentKind
	// Version is reported as agentInfo.version.
	Version string
}

// Serve speaks ACP over in and out until in reaches EOF or ctx is cancelled.
// stdout of the process should be reserved for out; diagnostics go to stderr.
func Serve(ctx context.Context, svc *agentone.Service, opts Options, in io.Reader, out io.Writer) error {
	if opts.Version == "" {
		opts.Version = agentone.Version
	}
	bridgeCtx, cancel := context.WithCancel(ctx)
	b := &bridge{
		svc:      svc,
		opts:     opts,
		ctx:      bridgeCtx,
		cancel:   cancel,
		out:      out,
		sessions: map[string]*session{},
		pending:  map[string]chan rpcResponse{},
	}
	err := b.readLoop(in)
	cancel()
	b.wg.Wait()
	b.closeSessions()
	return err
}

type bridge struct {
	svc    *agentone.Service
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	out    io.Writer
	wg     sync.WaitGroup

	writeMu sync.Mutex
	nextID  atomic.Int64

	mu       sync.Mutex
	sessions map[string]*session
	pending  map[string]chan rpcResponse
}

func (b *bridge) readLoop(in io.Reader) error {
	reader := bufio.NewReaderSize(in, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			b.handleLine(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (b *bridge) handleLine(line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		b.writeErrorResponse(json.RawMessage("null"), &rpcError{Code: codeParseError, Message: "invalid JSON: " + err.Error()})
		return
	}
	if msg.JSONRPC != "2.0" {
		id := msg.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		b.writeErrorResponse(id, &rpcError{Code: codeInvalidRequest, Message: "jsonrpc must be 2.0"})
		return
	}
	if msg.Method == "" {
		b.handleResponse(msg)
		return
	}
	if len(msg.ID) == 0 {
		b.handleNotification(msg)
		return
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		result, after, rpcErr := b.dispatch(b.ctx, msg.Method, msg.Params)
		if rpcErr != nil {
			b.writeErrorResponse(msg.ID, rpcErr)
			return
		}
		raw, err := json.Marshal(result)
		if err != nil {
			b.writeErrorResponse(msg.ID, &rpcError{Code: codeInternalError, Message: err.Error()})
			return
		}
		b.writeResponse(msg.ID, raw)
		if after != nil {
			after()
		}
	}()
}

func (b *bridge) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, func(), *rpcError) {
	switch method {
	case "initialize":
		return b.handleInitialize(raw)
	case "authenticate":
		return struct{}{}, nil, nil
	case "session/new":
		return b.handleNewSession(ctx, raw)
	case "session/load":
		return b.handleLoadSession(ctx, raw)
	case "session/resume":
		return b.handleResumeSession(ctx, raw)
	case "session/list":
		return b.handleListSessions(ctx, raw)
	case "session/prompt":
		return b.handlePrompt(ctx, raw)
	case "session/set_config_option":
		return b.handleSetConfigOption(ctx, raw)
	default:
		return nil, nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + method}
	}
}

func (b *bridge) handleNotification(msg rpcMessage) {
	switch msg.Method {
	case "session/cancel":
		var params cancelParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return
		}
		if s := b.session(params.SessionID); s != nil {
			s.cancel()
		}
	default:
		log.Printf("agent-one acp: ignoring notification %q", msg.Method)
	}
}

func (b *bridge) handleInitialize(raw json.RawMessage) (any, func(), *rpcError) {
	var params initializeParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, nil, invalidParams(err)
		}
	}
	return initializeResult{
		ProtocolVersion: protocolVersion,
		AgentCapabilities: agentCapabilities{
			LoadSession:        true,
			PromptCapabilities: promptCapabilities{Image: true},
			SessionCapabilities: sessionCapabilities{
				List:   &struct{}{},
				Resume: &struct{}{},
			},
			Meta: map[string]any{
				"agent-one": map[string]any{
					"version":           1,
					"eventNotification": extensionEventMethod,
					"extensionEvents":   extensionEventTypes,
					"metaNamespace":     "agent-one",
				},
			},
		},
		AgentInfo:   implementation{Name: "agent-one", Title: "agent-one", Version: b.opts.Version},
		AuthMethods: []json.RawMessage{},
	}, nil, nil
}

func (b *bridge) session(threadID string) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[threadID]
}

func (b *bridge) attachSession(threadID string, kind agentone.AgentKind, cwd string) *session {
	b.mu.Lock()
	if existing := b.sessions[threadID]; existing != nil {
		b.mu.Unlock()
		return existing
	}
	s := newSession(b, threadID, kind, cwd)
	b.sessions[threadID] = s
	b.mu.Unlock()
	s.start()
	return s
}

func (b *bridge) closeSessions() {
	b.mu.Lock()
	sessions := make([]*session, 0, len(b.sessions))
	for _, s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.sessions = map[string]*session{}
	b.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}

func (b *bridge) handleResponse(msg rpcMessage) {
	key := idKey(msg.ID)
	b.mu.Lock()
	waiting, ok := b.pending[key]
	b.mu.Unlock()
	if !ok {
		return
	}
	select {
	case waiting <- rpcResponse{Result: msg.Result, Error: msg.Error}:
	default:
	}
}

func (b *bridge) request(ctx context.Context, method string, params any) (json.RawMessage, *rpcError) {
	id := b.nextID.Add(1)
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, &rpcError{Code: codeInternalError, Message: err.Error()}
	}
	waiting := make(chan rpcResponse, 1)
	key := fmt.Sprintf("n:%d", id)
	b.mu.Lock()
	b.pending[key] = waiting
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, key)
		b.mu.Unlock()
	}()
	b.writeMessage(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int64           `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}{JSONRPC: "2.0", ID: id, Method: method, Params: rawParams})
	select {
	case response := <-waiting:
		return response.Result, response.Error
	case <-ctx.Done():
		return nil, &rpcError{Code: codeInternalError, Message: "request cancelled"}
	}
}

func (b *bridge) writeMessage(message any) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if err := json.NewEncoder(b.out).Encode(message); err != nil {
		log.Printf("agent-one acp: write failed: %v", err)
		b.cancel()
	}
}

type responseMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (b *bridge) writeResponse(id, result json.RawMessage) {
	b.writeMessage(responseMessage{JSONRPC: "2.0", ID: id, Result: result})
}

func (b *bridge) writeErrorResponse(id json.RawMessage, rpcErr *rpcError) {
	b.writeMessage(responseMessage{JSONRPC: "2.0", ID: id, Error: rpcErr})
}

func (b *bridge) notify(sessionID string, update any) {
	raw, err := json.Marshal(update)
	if err != nil {
		log.Printf("agent-one acp: encode update failed: %v", err)
		return
	}
	b.writeMessage(struct {
		JSONRPC string             `json:"jsonrpc"`
		Method  string             `json:"method"`
		Params  updateNotification `json:"params"`
	}{JSONRPC: "2.0", Method: "session/update", Params: updateNotification{SessionID: sessionID, Update: raw}})
}

// notifyEvent serializes an agent-one session update event directly as ACP's
// update object: type becomes sessionUpdate, the envelope fields are dropped,
// and every payload field including _meta is carried over unchanged.
func (b *bridge) notifyEvent(sessionID string, event agentone.ServerEvent) {
	payload, err := json.Marshal(event)
	if err != nil {
		log.Printf("agent-one acp: encode event failed: %v", err)
		return
	}
	var update map[string]json.RawMessage
	if err := json.Unmarshal(payload, &update); err != nil {
		log.Printf("agent-one acp: decode event failed: %v", err)
		return
	}
	delete(update, "type")
	delete(update, "ts")
	delete(update, "thread_id")
	kind, _ := json.Marshal(agentone.EventType(event))
	update["sessionUpdate"] = kind
	b.notify(sessionID, update)
}

// notifyExtension sends an agent-one event that ACP has no session update
// variant for as an underscore-prefixed custom notification. ACP clients that
// do not know the method ignore it.
func (b *bridge) notifyExtension(sessionID string, event agentone.ServerEvent) {
	payload, err := json.Marshal(event)
	if err != nil {
		log.Printf("agent-one acp: encode extension event failed: %v", err)
		return
	}
	b.writeMessage(struct {
		JSONRPC string                `json:"jsonrpc"`
		Method  string                `json:"method"`
		Params  extensionNotification `json:"params"`
	}{JSONRPC: "2.0", Method: extensionEventMethod, Params: extensionNotification{SessionID: sessionID, Event: payload}})
}

func idKey(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, `"`) {
		var value string
		if err := json.Unmarshal(raw, &value); err == nil {
			return "s:" + value
		}
	}
	return "n:" + trimmed
}

func invalidParams(err error) *rpcError {
	return &rpcError{Code: codeInvalidParams, Message: err.Error()}
}

func rpcErrorFrom(err error) *rpcError {
	var appErr *agentone.Error
	if errors.As(err, &appErr) {
		code := codeInternalError
		switch appErr.Code {
		case agentone.CodeBadRequest, agentone.CodeCwdInvalid, agentone.CodeOptionInvalid,
			agentone.CodeTooManyImages, agentone.CodeImageTooLarge, agentone.CodeCursorInvalid:
			code = codeInvalidParams
		case agentone.CodeThreadNotFound, agentone.CodeTaskNotFound:
			code = codeResourceNotFound
		case agentone.CodeThreadBusy, agentone.CodeAgentUnavailable, agentone.CodeCapabilityUnsupported,
			agentone.CodeNoRunningTurn, agentone.CodeInteractionNotPending, agentone.CodeDecisionMismatch,
			agentone.CodeClientMessageConflict:
			code = codeAuthRequired
		}
		return &rpcError{Code: code, Message: appErr.Message}
	}
	return &rpcError{Code: codeInternalError, Message: err.Error()}
}
