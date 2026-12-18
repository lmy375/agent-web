package harness

import (
	"sync"
	"time"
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
