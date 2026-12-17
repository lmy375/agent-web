package harness

import (
	"sync"
	"time"

	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// Live is the per-thread state every stdio harness session shares: the one
// subprocess slot, run state, turn timing and idle bookkeeping. Adapters embed
// it with their process type and guard their own fields with Mu.
type Live[P any] struct {
	ThreadID string
	Deps     chat.Deps

	Mu          sync.Mutex
	Proc        *P
	State       protocol.ThreadRunState
	Turn        string
	TurnStarted time.Time
	Running     bool
	Interrupted bool
	LastActive  time.Time
}

func NewLive[P any](threadID string, deps chat.Deps) Live[P] {
	return Live[P]{
		ThreadID: threadID, Deps: deps,
		State: protocol.StateIdle, LastActive: time.Now(),
	}
}

func (l *Live[P]) Publish(e protocol.ServerEvent) { l.Deps.Publish(e) }

// SetState stores the run state and republishes the row when it moved.
func (l *Live[P]) SetState(state protocol.ThreadRunState) {
	l.Mu.Lock()
	changed := l.State != state
	l.State = state
	l.Mu.Unlock()
	if changed {
		l.Deps.StateChanged(l.ThreadID)
	}
}

func (l *Live[P]) RunState() protocol.ThreadRunState {
	l.Mu.Lock()
	defer l.Mu.Unlock()
	return l.State
}

// IdleSince reports how long the session has had no process work, and whether
// it is safe to reap: a thread waiting on the owner is not idle.
func (l *Live[P]) IdleSince() (time.Duration, bool) {
	l.Mu.Lock()
	defer l.Mu.Unlock()
	if l.Proc == nil || l.State != protocol.StateIdle {
		return 0, false
	}
	return time.Since(l.LastActive), true
}

// StopProcess clears the slot and stops the process without holding Mu.
func (l *Live[P]) StopProcess(stop func(*P)) {
	l.Mu.Lock()
	proc := l.Proc
	l.Proc = nil
	l.Mu.Unlock()
	if proc != nil {
		stop(proc)
	}
}

// ResetTurn forgets the process that just exited and the turn it was carrying,
// reporting whether a turn was running.
func (l *Live[P]) ResetTurn() bool {
	l.Mu.Lock()
	defer l.Mu.Unlock()
	wasRunning := l.Running
	l.Proc = nil
	l.Turn, l.Running, l.Interrupted = "", false, false
	l.TurnStarted = time.Time{}
	return wasRunning
}
