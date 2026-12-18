package harness

import (
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Thread is the per-thread state a harness that runs one shared server process
// keeps: the run state, the claim of the running turn, and the last context
// numbers. Adapters embed it in their own thread struct and guard their extra
// fields with the same Mu.
type Thread struct {
	Mu           sync.Mutex
	State        protocol.ThreadRunState
	Turn         string
	TurnStarted  time.Time
	Interrupted  bool
	ContextUsage *protocol.ContextUsage
	LastTurn     *protocol.TurnSummary
}

func NewThread() Thread { return Thread{State: protocol.StateIdle} }

// RunState returns the stored run state.
func (t *Thread) RunState() protocol.ThreadRunState {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	return t.State
}

// SetState stores a new run state and reports whether it moved, which is when
// the directory row needs republishing. The caller holds no lock.
func (t *Thread) SetState(state protocol.ThreadRunState) bool {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	changed := t.State != state
	t.State = state
	return changed
}

// RunningTurn describes the claimed turn, or nil when none is running. The
// caller holds Mu.
func (t *Thread) RunningTurn(usage *protocol.Usage) *protocol.RunningTurn {
	if t.TurnStarted.IsZero() {
		return nil
	}
	return &protocol.RunningTurn{ClientMessageID: t.Turn, StartedAt: t.TurnStarted, Usage: usage}
}

// Live composes the live view of one thread. The caller holds Mu.
func (t *Thread) Live(pending []protocol.InteractionRequest, usage *protocol.Usage) chat.LiveState {
	return chat.LiveState{
		Pending:      pending,
		ContextUsage: t.ContextUsage,
		CurrentTurn:  t.RunningTurn(usage),
		LastTurn:     t.LastTurn,
	}
}

// Busy reports whether a turn is claimed.
func (t *Thread) Busy() bool {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	return t.Turn != ""
}
