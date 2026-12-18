package harness

import (
	"context"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// sessions is a thread-id keyed map of live harness sessions with the shared
// reaping and shutdown bookkeeping.
type sessions[S any] struct {
	mu    sync.Mutex
	items map[string]S
}

func newSessions[S any]() *sessions[S] {
	return &sessions[S]{items: map[string]S{}}
}

func (s *sessions[S]) get(threadID string) (S, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[threadID]
	return v, ok
}

func (s *sessions[S]) orCreate(threadID string, create func() S) S {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.items[threadID]; ok {
		return v
	}
	v := create()
	s.items[threadID] = v
	return v
}

func (s *sessions[S]) delete(threadID string) (S, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[threadID]
	delete(s.items, threadID)
	return v, ok
}

func (s *sessions[S]) all() []S {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]S, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	return out
}

// takeAll empties the set and returns the sessions it held.
func (s *sessions[S]) takeAll() []S {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]S, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	s.items = map[string]S{}
	return out
}

// reap stops sessions that have been idle past timeout every interval until
// stop closes.
func (s *sessions[S]) reap(stop <-chan struct{}, interval, timeout time.Duration, idle func(S) (time.Duration, bool), stopOne func(S)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			for _, v := range s.all() {
				if d, ok := idle(v); ok && d > timeout {
					stopOne(v)
				}
			}
		}
	}
}

// SingleSession is the contract of a session owned by Single.
type SingleSession interface {
	RunState() protocol.ThreadRunState
	LiveState() chat.LiveState
	Interrupt(ctx context.Context) error
	Respond(ctx context.Context, requestID string, decision protocol.InteractionDecision) error
}

// Single is the shared skeleton of a backend that runs one subprocess per live
// thread: the session map, idle reaping and the backend methods that only look
// a live session up and delegate to it.
type Single[S SingleSession] struct {
	sessions *sessions[S]
	stop     chan struct{}
	stopOne  func(S)
}

func NewSingle[S SingleSession](idleTimeout time.Duration, idle func(S) (time.Duration, bool), stopOne func(S)) *Single[S] {
	if idleTimeout == 0 {
		idleTimeout = 15 * time.Minute
	}
	b := &Single[S]{sessions: newSessions[S](), stop: make(chan struct{}), stopOne: stopOne}
	go b.sessions.reap(b.stop, 30*time.Second, idleTimeout, idle, stopOne)
	return b
}

func (b *Single[S]) Get(threadID string) (S, bool) { return b.sessions.get(threadID) }

func (b *Single[S]) OrCreate(threadID string, create func() S) S {
	return b.sessions.orCreate(threadID, create)
}

// Stop removes one session and stops the process it held.
func (b *Single[S]) Stop(threadID string) {
	if s, ok := b.sessions.delete(threadID); ok {
		b.stopOne(s)
	}
}

func (b *Single[S]) RunState(threadID string) protocol.ThreadRunState {
	if s, ok := b.Get(threadID); ok {
		return s.RunState()
	}
	return protocol.StateIdle
}

func (b *Single[S]) LiveState(threadID string) chat.LiveState {
	if s, ok := b.Get(threadID); ok {
		return s.LiveState()
	}
	return chat.LiveState{}
}

// Interrupt stops a running turn on a live session; a thread with no process
// has nothing to interrupt.
func (b *Single[S]) Interrupt(ctx context.Context, threadID string) error {
	if s, ok := b.Get(threadID); ok {
		return s.Interrupt(ctx)
	}
	return nil
}

func (b *Single[S]) Respond(ctx context.Context, threadID, requestID string, decision protocol.InteractionDecision) error {
	s, ok := b.Get(threadID)
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	return s.Respond(ctx, requestID, decision)
}

func (b *Single[S]) Close() {
	close(b.stop)
	for _, s := range b.sessions.takeAll() {
		b.stopOne(s)
	}
}
