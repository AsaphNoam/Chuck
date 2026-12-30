package agentlife

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// EditControl lets Stop and turn Cancel reach a running Edit, serialized
// against its commit decision (TS-01.R51).
type EditControl struct {
	source            PeerExecution
	sourceKnown       bool
	handoffToPeerStop bool // protected by lifecycleMu

	mu      sync.Mutex
	cancel  context.CancelFunc
	decided bool
	// sent: a rewind left Chuck; Cancel cannot withdraw it and Stop leaves
	// it to read-back (TS-04.R127).
	sent        bool
	readingBack bool
	stop        bool
	done        chan struct{}
}

// EditInterrupt is how a lifecycle action reaches a running Edit.
type EditInterrupt int

const (
	// EditCancel is turn Cancel: abort before the decision and restore the
	// source's running/stopped condition.
	EditCancel EditInterrupt = iota
	// EditStop is Stop and group release: abort before the decision and
	// leave the agent stopped; after it, release the undispatched replacement.
	EditStop
	// EditStopBeforeDecision is an approved peer Stop: it aborts like Stop
	// before the decision, but the revised run it was not approved for is
	// left to finish its handoff.
	EditStopBeforeDecision
)

// interrupt asks the edit to stop and reports whether the decision was still
// ahead.
func (c *EditControl) interrupt(mode EditInterrupt) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.interruptLocked(mode)
}

func (c *EditControl) interruptLocked(mode EditInterrupt) bool {
	if c.decided {
		if mode == EditStop {
			c.stop = true
		}
		return false
	}
	// A sent rewind is never aborted: Stop leaves it to read-back and reports
	// that it arrived before the decision; Cancel cannot withdraw it.
	if c.sent {
		if mode == EditCancel {
			return false
		}
		c.stop = true
		c.cancel()
		return true
	}
	if mode != EditCancel {
		c.stop = true
	}
	c.cancel()
	return true
}

// EditRunning reports whether an Edit holds the agent's lifecycle claim.
func (l *Owner) EditRunning(id string) bool {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	return l.editControls[id] != nil
}

// InterruptEdit interrupts the agent's running Edit, if any, and waits for
// its worker to release the lifecycle claim. handled is false when no edit
// runs; beforeDecision reports whether the edit was aborted.
func (l *Owner) InterruptEdit(ctx context.Context, id string, mode EditInterrupt) (handled, beforeDecision bool, ae *runtime.APIError) {
	l.lifecycleMu.Lock()
	ctl := l.editControls[id]
	l.lifecycleMu.Unlock()
	if ctl == nil {
		return false, false, nil
	}
	beforeDecision = ctl.interrupt(mode)
	l.log.Info("edit interrupted", "agent", id, "mode", int(mode), "before_decision", beforeDecision)
	select {
	case <-ctl.done:
		return true, beforeDecision, nil
	case <-ctx.Done():
		return true, beforeDecision, runtime.NewAPIError(runtime.CodeTransitionInProgress, "the edit is still finishing; try again")
	}
}

type ForkControl struct {
	mu         sync.Mutex
	cancel     context.CancelFunc
	done       chan struct{}
	committed  bool
	generation string
}

func (f *ForkControl) Publish(ctx context.Context, fn func() error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	err := fn()
	f.committed = err == nil
	return err
}

func (l *Owner) InterruptFork(ctx context.Context, id, generation string) (bool, *runtime.APIError) {
	l.lifecycleMu.Lock()
	ctl := l.forkControls[id]
	l.lifecycleMu.Unlock()
	if ctl == nil || generation != "" && ctl.generation != generation {
		return false, nil
	}
	ctl.mu.Lock()
	cancelled := !ctl.committed
	if cancelled {
		ctl.cancel()
	}
	ctl.mu.Unlock()
	select {
	case <-ctl.done:
		return cancelled, nil
	case <-ctx.Done():
		return cancelled, runtime.NewAPIError(runtime.CodeTransitionInProgress, "The fork is still settling.")
	}
}

// ClaimPeerStop either takes an idle lifecycle claim or inherits it from an
// Edit of the approved source. Keep control lookup and handoff under the
// lifecycle lock, with the interruption serialized against the Edit decision.
func (l *Owner) ClaimPeerStop(id, requestID string, approved PeerExecution) (bool, messaging.PeerStopResult) {
	l.lifecycleMu.Lock()
	if l.claimLifecycleLocked(id) {
		l.lifecycleMu.Unlock()
		return true, messaging.PeerStopResult{}
	}
	ctl := l.editControls[id]
	if l.lifecycleClosed || ctl == nil || ctl.handoffToPeerStop || !ctl.sourceKnown {
		l.lifecycleMu.Unlock()
		return false, PeerStopUnchanged(requestID, "Another lifecycle action on the target is in progress. Nothing was stopped.")
	}
	if !ctl.source.Matches(approved) {
		l.lifecycleMu.Unlock()
		return false, PeerStopMismatch(requestID, ctl.source, approved)
	}
	ctl.mu.Lock()
	switch {
	case ctl.decided:
		ctl.mu.Unlock()
		l.lifecycleMu.Unlock()
		<-ctl.done
		return false, PeerStopRevised(requestID)
	case ctl.readingBack:
		ctl.mu.Unlock()
		l.lifecycleMu.Unlock()
		return false, PeerStopUnchanged(requestID, "The target is verifying the rewind. Nothing was stopped.")
	}
	ctl.handoffToPeerStop = true
	ctl.interruptLocked(EditStopBeforeDecision)
	ctl.mu.Unlock()
	l.lifecycleMu.Unlock()
	<-ctl.done
	return true, messaging.PeerStopResult{}
}

func (exec PeerExecution) Matches(other PeerExecution) bool {
	return exec.Revision == other.Revision && exec.Generation == other.Generation &&
		exec.PID == other.PID && exec.StartedAt.Equal(other.StartedAt)
}

func PeerStopMismatch(requestID string, now, approved PeerExecution) messaging.PeerStopResult {
	if now.Revision != approved.Revision {
		return PeerStopRevised(requestID)
	}
	return messaging.PeerStopResult{Code: "peer_stop_stale", RequestID: requestID,
		Message: "The target restarted after the request; the approval does not cover the new run. Nothing was stopped."}
}

// PeerExecution is the target execution a peer Stop approval is bound to. It
// is read from the durable running row and the conversation's history
// revision, never from tool arguments. An in-place rewind Edit keeps the
// process but advances the revision (TS-04.R127).
type PeerExecution struct {
	Generation string
	PID        int
	StartedAt  time.Time
	Revision   int64
}

// PeerExecution resolves the target's current execution identity. A missing
// running row with no owned runtime is stopped; an owned runtime without a
// matching row is conflicting state that refuses rather than kills.
func (l *Owner) PeerExecution(agentID string) (PeerExecution, bool, error) {
	live := l.registry.Generation(agentID)
	row, err := l.store.ReadRunning(agentID)
	if errors.Is(err, state.ErrNotFound) {
		if live != "" {
			return PeerExecution{}, false, fmt.Errorf("owned runtime has no running row")
		}
		return PeerExecution{}, true, nil
	}
	if err != nil {
		return PeerExecution{}, false, err
	}
	if live != "" && live != row.Generation {
		return PeerExecution{}, false, fmt.Errorf("owned generation differs from running row")
	}
	// An orphan's PID alone may name a later, unrelated process: Stop would
	// kill it, so it must carry the recorded birth (TS-04.R94, FS-01.R54).
	if live == "" && runtime.ClassifyProcess(row.PID, row.ProcessBirth) == runtime.ProcessUnverified {
		return PeerExecution{}, false, fmt.Errorf("orphan process identity is unverifiable")
	}
	revision, err := l.store.HistoryRevision(agentID)
	if err != nil {
		return PeerExecution{}, false, err
	}
	return PeerExecution{Generation: row.Generation, PID: row.PID, StartedAt: row.StartedAt, Revision: revision}, false, nil
}

func PeerStopUnchanged(requestID, message string) messaging.PeerStopResult {
	return messaging.PeerStopResult{Code: "peer_stop_failed", RequestID: requestID, Effect: "unchanged", Message: message}
}

// PeerStopRevised refuses an approval whose target conversation was edited
// after the request (TS-04.R127).
func PeerStopRevised(requestID string) messaging.PeerStopResult {
	return messaging.PeerStopResult{Code: "peer_stop_stale", RequestID: requestID,
		Message: "The target's conversation was edited after the request; the approval does not cover the revised run. Nothing was stopped."}
}

func (l *Owner) BeginEdit(id string, cancel context.CancelFunc) (*EditControl, bool) {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	if !l.claimLifecycleLocked(id) {
		return nil, false
	}
	// A staged candidate can replace the live generation before the
	// decision. Peer Stop approvals belong to the source execution.
	source, stopped, err := l.PeerExecution(id)
	ctl := &EditControl{cancel: cancel, done: make(chan struct{}), source: source, sourceKnown: err == nil && !stopped}
	l.editControls[id] = ctl
	return ctl, true
}

func (l *Owner) FinishEdit(id string, ctl *EditControl) {
	l.lifecycleMu.Lock()
	delete(l.editControls, id)
	if !ctl.handoffToPeerStop {
		l.releaseLifecycleLocked(id)
	}
	l.lifecycleMu.Unlock()
	close(ctl.done)
}

func (l *Owner) AttachFork(id, generation string, cancel context.CancelFunc) *ForkControl {
	ctl := &ForkControl{cancel: cancel, done: make(chan struct{}), generation: generation}
	l.lifecycleMu.Lock()
	l.forkControls[id] = ctl
	l.lifecycleMu.Unlock()
	return ctl
}

// ClaimFork installs the Stop interruption owner atomically with the lifecycle claim.
func (l *Owner) ClaimFork(id, generation string, cancel context.CancelFunc) bool {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	if !l.claimLifecycleLocked(id) {
		return false
	}
	l.forkControls[id] = &ForkControl{cancel: cancel, done: make(chan struct{}), generation: generation}
	return true
}

func (l *Owner) ReleaseFork(id string) {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	ctl := l.forkControls[id]
	delete(l.forkControls, id)
	l.releaseLifecycleLocked(id)
	if ctl != nil {
		close(ctl.done)
	}
}

func (c *EditControl) StopRequested() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stop
}

func (c *EditControl) Decide(ctx context.Context, commit func() error) (cancelled bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return true, err
	}
	err = commit()
	c.decided = err == nil
	return false, err
}

func (c *EditControl) BeginRewind(ctx context.Context, persist func() error) (cancelled bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return true, err
	}
	if err := persist(); err != nil {
		return false, err
	}
	c.sent = true
	return false, nil
}

func (c *EditControl) DeferStoppedRewind(hasHistory bool, persist func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deferStoppedRewindLocked(hasHistory, persist)
}

func (c *EditControl) deferStoppedRewindLocked(hasHistory bool, persist func()) bool {
	if !c.stop || !hasHistory {
		return false
	}
	persist()
	return true
}

func (c *EditControl) BeginRewindReadBack() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readingBack = !c.stop
	return c.readingBack
}

func (c *EditControl) SettleRewind(hasHistory bool, deferToResume func(), settle func() bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.deferStoppedRewindLocked(hasHistory, deferToResume) {
		return false
	}
	c.decided = settle()
	return true
}

func (c *EditControl) FinishRewindDecision() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.decided = true
}

func (l *Owner) AdmitFollowUpSidecar(id string, admit func(busy bool) error) error {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	return admit(l.lifecycleBusy[id] != nil)
}

func (l *Owner) PublishFollowUpResult(id string, publish func(busy bool) bool) bool {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()
	return publish(l.lifecycleBusy[id] != nil)
}
