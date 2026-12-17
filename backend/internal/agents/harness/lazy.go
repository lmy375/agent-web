package harness

import (
	"context"
	"sync"
)

// Lazy owns one shared child process started on first use. The starting mutex
// means a burst of callers produces one process, not several.
type Lazy[T any] struct {
	mu       sync.Mutex
	starting sync.Mutex
	value    *T
}

// Get returns the running value, calling start when there is none. A failure
// from start is returned without caching anything.
func (l *Lazy[T]) Get(ctx context.Context, start func(context.Context) (*T, error)) (*T, error) {
	if v := l.Current(); v != nil {
		return v, nil
	}
	l.starting.Lock()
	defer l.starting.Unlock()
	if v := l.Current(); v != nil {
		return v, nil
	}
	v, err := start(ctx)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.value = v
	l.mu.Unlock()
	return v, nil
}

func (l *Lazy[T]) Current() *T {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.value
}

func (l *Lazy[T]) Clear() {
	l.mu.Lock()
	l.value = nil
	l.mu.Unlock()
}

// Take clears the slot and returns the value it held.
func (l *Lazy[T]) Take() *T {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.value
	l.value = nil
	return v
}
