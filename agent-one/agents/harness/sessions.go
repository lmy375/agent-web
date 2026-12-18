package harness

import (
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Sessions is a thread-id keyed map of live harness sessions with the shared
// reaping and shutdown bookkeeping.
type Sessions[S any] struct {
	mu    sync.Mutex
	items map[string]S
}

func NewSessions[S any]() *Sessions[S] {
	return &Sessions[S]{items: map[string]S{}}
}

func (s *Sessions[S]) Get(threadID string) (S, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[threadID]
	return v, ok
}

func (s *Sessions[S]) OrCreate(threadID string, create func() S) S {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.items[threadID]; ok {
		return v
	}
	v := create()
	s.items[threadID] = v
	return v
}

func (s *Sessions[S]) Delete(threadID string) (S, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[threadID]
	delete(s.items, threadID)
	return v, ok
}

func (s *Sessions[S]) All() []S {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]S, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	return out
}

// TakeAll empties the set and returns the sessions it held.
func (s *Sessions[S]) TakeAll() []S {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]S, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	s.items = map[string]S{}
	return out
}

// Reap stops sessions that have been idle past timeout every interval until
// stop closes.
func (s *Sessions[S]) Reap(stop <-chan struct{}, interval, timeout time.Duration, idle func(S) (time.Duration, bool), stopOne func(S)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			for _, v := range s.All() {
				if d, ok := idle(v); ok && d > timeout {
					stopOne(v)
				}
			}
		}
	}
}

// SingleSession is the read-side contract of a session owned by Single.
type SingleSession interface {
	RunState() protocol.ThreadRunState
	LiveState() chat.LiveState
}

// Single is the shared skeleton of a backend that runs one subprocess per live
// thread: the session map, idle reaping and the read-only backend methods.
type Single[S SingleSession] struct {
	sessions *Sessions[S]
	stop     chan struct{}
	stopOne  func(S)
}

func NewSingle[S SingleSession](idleTimeout time.Duration, idle func(S) (time.Duration, bool), stopOne func(S)) *Single[S] {
	if idleTimeout == 0 {
		idleTimeout = 15 * time.Minute
	}
	b := &Single[S]{sessions: NewSessions[S](), stop: make(chan struct{}), stopOne: stopOne}
	go b.sessions.Reap(b.stop, 30*time.Second, idleTimeout, idle, stopOne)
	return b
}

func (b *Single[S]) Get(threadID string) (S, bool) { return b.sessions.Get(threadID) }

func (b *Single[S]) OrCreate(threadID string, create func() S) S {
	return b.sessions.OrCreate(threadID, create)
}

// Stop removes one session and stops the process it held.
func (b *Single[S]) Stop(threadID string) bool {
	s, ok := b.sessions.Delete(threadID)
	if ok {
		b.stopOne(s)
	}
	return ok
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

func (b *Single[S]) Close() {
	close(b.stop)
	for _, s := range b.sessions.TakeAll() {
		b.stopOne(s)
	}
}
