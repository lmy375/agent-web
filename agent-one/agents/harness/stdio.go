package harness

import (
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// Stdio is the per-thread state every stdio harness session shares on top of
// Live: the pending dialogs waiting on the owner and the turn operations that
// publish around them.
type Stdio[P any, T any] struct {
	Live[P]
	Pending map[string]T
}

func NewStdio[P any, T any](threadID string, deps chat.Deps) Stdio[P, T] {
	return Stdio[P, T]{Live: NewLive[P](threadID, deps), Pending: map[string]T{}}
}

// LiveView is the session's live snapshot: pending dialogs through request and
// the running turn's spend through usage. The caller holds no lock.
func (s *Stdio[P, T]) LiveView(request func(T) protocol.InteractionRequest, usage func() protocol.Usage) chat.LiveState {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Thread.Live(PendingRequests(s.Pending, request), s.TurnUsage(usage))
}

// BeginTurn claims the turn for clientMessageID and runs reset, which clears
// the adapter's per-turn fields, under the same lock. A busy thread refuses.
func (s *Stdio[P, T]) BeginTurn(clientMessageID string, reset func()) (time.Time, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if !s.ClaimTurn(clientMessageID) {
		return time.Time{}, protocol.Errorf(protocol.CodeThreadBusy, "a turn is already running")
	}
	reset()
	s.LastActive = time.Now()
	return s.TurnStarted, nil
}

// OpenTurn starts a turn the harness began on its own, such as a background
// task reporting back, and publishes it.
func (s *Stdio[P, T]) OpenTurn(reset func()) {
	s.Mu.Lock()
	if !s.ClaimTurn("") {
		s.Mu.Unlock()
		return
	}
	reset()
	s.LastActive = time.Now()
	started := s.TurnStarted
	s.Mu.Unlock()
	s.Publish(protocol.TurnStarted(s.ThreadID, "", started))
	s.SetState(protocol.StateRunning)
}

// Abandon releases a claimed turn the harness never accepted.
func (s *Stdio[P, T]) Abandon(reset func()) {
	s.Mu.Lock()
	s.AbandonTurn()
	reset()
	s.Mu.Unlock()
	s.SetState(protocol.StateIdle)
}

// Answer resolves one pending interaction, handing it to deliver while the
// process is alive, and reports the outcome to subscribers.
func (s *Stdio[P, T]) Answer(requestID string, decision protocol.InteractionDecision, deliver func(*P, T) error) error {
	s.Mu.Lock()
	item, ok := s.Pending[requestID]
	if ok {
		delete(s.Pending, requestID)
	}
	proc, running := s.Proc, !s.TurnStarted.IsZero()
	s.Mu.Unlock()
	if !ok {
		return protocol.Errorf(protocol.CodeInteractionNotPending, "no pending interaction %s", requestID)
	}
	if proc == nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return protocol.Errorf(protocol.CodeAgentUnavailable, "%v", ErrGone)
	}
	if err := deliver(proc, item); err != nil {
		s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, nil))
		return err
	}
	s.Publish(protocol.InteractionResolved(s.ThreadID, requestID, &decision))
	if running {
		s.SetState(protocol.StateRunning)
	}
	return nil
}

// CancelPending rejects every waiting interaction, telling the process through
// cancel when it is still alive, and publishes each resolution.
func (s *Stdio[P, T]) CancelPending(proc *P, cancel func(*P, string, T)) {
	s.Mu.Lock()
	waiting := s.Pending
	s.Pending = map[string]T{}
	s.Mu.Unlock()
	for id, item := range waiting {
		if proc != nil && cancel != nil {
			cancel(proc, id, item)
		}
		s.Publish(protocol.InteractionResolved(s.ThreadID, id, nil))
	}
}
