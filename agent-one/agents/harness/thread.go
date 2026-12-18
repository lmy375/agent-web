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

// TurnUsage is what the running turn has spent so far, or nil when none is
// running. The caller holds Mu.
func (t *Thread) TurnUsage(spent func() protocol.Usage) *protocol.Usage {
	if t.TurnStarted.IsZero() {
		return nil
	}
	usage := spent()
	return &usage
}

// PendingRequests collects a thread's unanswered requests into the slice the
// live view carries.
func PendingRequests[V any](pending map[string]V, request func(V) protocol.InteractionRequest) []protocol.InteractionRequest {
	out := make([]protocol.InteractionRequest, 0, len(pending))
	for _, item := range pending {
		out = append(out, request(item))
	}
	return out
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

// ClaimTurn claims the running turn for clientMessageID, reporting false when
// another turn is already running. The caller holds Mu.
func (t *Thread) ClaimTurn(clientMessageID string) bool {
	if !t.TurnStarted.IsZero() {
		return false
	}
	t.Turn, t.Interrupted = clientMessageID, false
	t.TurnStarted = time.Now().UTC()
	return true
}

// AbandonTurn releases a claimed turn the harness never accepted. The caller
// holds Mu.
func (t *Thread) AbandonTurn() {
	t.Turn, t.Interrupted = "", false
	t.TurnStarted = time.Time{}
}

// EndTurn stores the finished turn's summary and releases the claim. The
// caller holds Mu.
func (t *Thread) EndTurn(summary protocol.TurnSummary, finished time.Time) (string, protocol.TurnSummary, bool) {
	if t.TurnStarted.IsZero() {
		return "", protocol.TurnSummary{}, false
	}
	turn := t.Turn
	summary.StartedAt, summary.FinishedAt = t.TurnStarted, finished
	t.LastTurn = &summary
	t.Turn, t.Interrupted = "", false
	t.TurnStarted = time.Time{}
	return turn, summary, true
}

// Busy reports whether a turn is claimed.
func (t *Thread) Busy() bool {
	t.Mu.Lock()
	defer t.Mu.Unlock()
	return !t.TurnStarted.IsZero()
}
