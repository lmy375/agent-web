package harness

import (
	"context"
	"sync"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// SharedSession is the contract of a thread owned by Shared.
type SharedSession interface {
	RunState() protocol.ThreadRunState
	LiveState() chat.LiveState
	Busy() bool
	SetState(protocol.ThreadRunState) bool
}

// Shared owns the one server process a multi-thread harness hosts, the live
// thread table and the native-id index events are resolved through. The server
// is matched against the model configuration it was started with.
type Shared[T any, S SharedSession] struct {
	deps chat.Deps

	sessions *sessions[S]
	// byNative maps a harness-native id to its thread id; guarded by sessions.mu.
	byNative map[string]string

	serverMu  sync.Mutex
	server    Lazy[T]
	serverKey protocol.ModelConfig
}

func NewShared[T any, S SharedSession](deps chat.Deps) *Shared[T, S] {
	return &Shared[T, S]{
		deps: deps, sessions: newSessions[S](), byNative: map[string]string{},
	}
}

// EnsureServer returns the running server when it was started with cfg,
// replacing one started with a different configuration.
func (h *Shared[T, S]) EnsureServer(ctx context.Context, cfg protocol.ModelConfig, start func(context.Context) (*T, error), stop func(*T)) (*T, error) {
	h.serverMu.Lock()
	defer h.serverMu.Unlock()
	if current := h.server.Current(); current != nil {
		if h.serverKey == cfg {
			return current, nil
		}
		if old := h.server.Take(); old != nil {
			stop(old)
		}
	}
	server, err := h.server.Get(ctx, start)
	if err != nil {
		return nil, err
	}
	h.serverKey = cfg
	return server, nil
}

func (h *Shared[T, S]) CurrentServer() *T { return h.server.Current() }

func (h *Shared[T, S]) CloseServer(stop func(*T)) {
	if server := h.server.Take(); server != nil {
		stop(server)
	}
}

// ServerExited forgets the server slot and every live thread, ends turns that
// were still running, and lets their rows republish.
func (h *Shared[T, S]) ServerExited(err error, fallback string) {
	h.server.Clear()
	h.sessions.mu.Lock()
	threads := h.sessions.items
	h.sessions.items = map[string]S{}
	h.byNative = map[string]string{}
	h.sessions.mu.Unlock()

	message := fallback
	if err != nil {
		message = err.Error()
	}
	for id, t := range threads {
		if t.Busy() {
			h.deps.Publish(protocol.StreamError(id, protocol.ErrHarnessExited, message, true))
		}
		h.deps.StateChanged(id)
	}
}

func (h *Shared[T, S]) Thread(threadID string) (S, bool) {
	return h.sessions.get(threadID)
}

func (h *Shared[T, S]) AddThread(threadID, nativeID string, t S) {
	h.sessions.mu.Lock()
	h.sessions.items[threadID] = t
	h.byNative[nativeID] = threadID
	h.sessions.mu.Unlock()
}

func (h *Shared[T, S]) RemoveThread(threadID, nativeID string) {
	h.sessions.mu.Lock()
	delete(h.sessions.items, threadID)
	delete(h.byNative, nativeID)
	h.sessions.mu.Unlock()
}

func (h *Shared[T, S]) Resolve(nativeID string) (string, bool) {
	if nativeID == "" {
		return "", false
	}
	h.sessions.mu.Lock()
	defer h.sessions.mu.Unlock()
	threadID, ok := h.byNative[nativeID]
	return threadID, ok
}

func (h *Shared[T, S]) ThreadIDs() []string {
	h.sessions.mu.Lock()
	defer h.sessions.mu.Unlock()
	ids := make([]string, 0, len(h.sessions.items))
	for id := range h.sessions.items {
		ids = append(ids, id)
	}
	return ids
}

func (h *Shared[T, S]) RunState(threadID string) protocol.ThreadRunState {
	if t, ok := h.Thread(threadID); ok {
		return t.RunState()
	}
	return protocol.StateIdle
}

func (h *Shared[T, S]) LiveState(threadID string) chat.LiveState {
	if t, ok := h.Thread(threadID); ok {
		return t.LiveState()
	}
	return chat.LiveState{}
}

func (h *Shared[T, S]) SetState(threadID string, state protocol.ThreadRunState) {
	if t, ok := h.Thread(threadID); ok && t.SetState(state) {
		h.deps.StateChanged(threadID)
	}
}

// QuestionOptionInput is one option a harness reports for a question.
type QuestionOptionInput struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

func QuestionOptions(options []QuestionOptionInput) []protocol.QuestionOption {
	out := make([]protocol.QuestionOption, 0, len(options))
	for _, o := range options {
		option := protocol.QuestionOption{Label: o.Label}
		if o.Description != "" {
			description := o.Description
			option.Description = &description
		}
		out = append(out, option)
	}
	return out
}
