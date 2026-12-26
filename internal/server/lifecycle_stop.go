package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// stopExecutionClaimed settles an execution-specific stop under the lifecycle
// claim. After restart, the durable generation must match before orphan proof
// can authorize stopping a process.
func (l *agentLifecycle) stopExecutionClaimed(ctx context.Context, agentID, generation string, idleOnly bool, endingTurn string) (bool, error) {
	current := l.registry.Generation(agentID)
	if current == "" {
		running, err := l.store.ReadRunning(agentID)
		if errors.Is(err, state.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if running.Generation != generation {
			return true, nil
		}
		return true, l.stopRuntimeClaimed(ctx, agentID)
	}
	if current != generation {
		return true, nil
	}
	if !idleOnly {
		// A person-recorded result or cancel stops its own generation
		// immediately; it has no turn to wait for (R19).
		return true, l.stopRuntimeClaimed(ctx, agentID)
	}
	stopped, err := l.registry.StopGuardedIdle(ctx, agentID, generation, endingTurn)
	return stopped && err == nil, err
}

// reapInterruptedStart ends what an interrupted task start left behind, and
// nothing a later start brought up. With no execution recorded at all it only
// retires leftover registration. A live process recorded under another generation
// may be this start's own, from a version that did not bind the two, or a person's
// later one. Neither ending it nor calling the start finished is safe, so it is an
// error until the process exits or a person stops or resumes the agent (FS-16.R25).
func (l *agentLifecycle) reapInterruptedStart(ctx context.Context, agentID, generation string) error {
	if !l.claimLifecycle(agentID) {
		return errors.New("a lifecycle transition is already in progress")
	}
	defer l.releaseLifecycle(agentID)
	if l.registry.Generation(agentID) == "" {
		running, err := l.store.ReadRunning(agentID)
		if errors.Is(err, state.ErrNotFound) {
			return l.stopRuntimeClaimed(ctx, agentID)
		}
		if err != nil {
			return err
		}
		if running.Generation != generation &&
			runtime.ClassifyProcess(running.PID, running.ProcessBirth) != runtime.ProcessExited {
			return fmt.Errorf("a process from another start (%s) may still be running", running.Generation)
		}
	}
	_, err := l.stopExecutionClaimed(ctx, agentID, generation, false, "")
	return err
}

// stopRuntimeClaimed performs the stop + teardown. The caller must already hold the
// lifecycle claim for the agent.
func (l *agentLifecycle) stopRuntimeClaimed(ctx context.Context, agentID string) error {
	if _, err := l.endProcessClaimed(ctx, agentID); err != nil {
		return err
	}
	l.teardownAgentRegistration(agentID, "")
	return runtime.RetryQuestionRetirement(l.store, agentID)
}

// endProcessClaimed stops the owned runtime or, without one, reaps the proven
// orphan of an earlier dashboard. orphan reports which path decided the result.
// The registration is the caller's to retire.
func (l *agentLifecycle) endProcessClaimed(ctx context.Context, agentID string) (orphan bool, err error) {
	if err := l.registry.Stop(ctx, agentID); !errors.Is(err, runtime.ErrNoHandle) {
		return false, err
	}
	return true, l.reapOrphanRuntime(agentID)
}

// stopForArchiveClaimed treats a pending journal release as stopped: the process
// has ended and archive never appends to the conversation, so a client that
// leaves during that wait cannot strand an unarchived agent with a live quota
// schedule (ARCH-POST025-1).
func (l *agentLifecycle) stopForArchiveClaimed(ctx context.Context, agentID string) *runtime.APIError {
	orphan, err := l.endProcessClaimed(ctx, agentID)
	if err != nil {
		if orphan {
			return orphanReapAPIError("reap orphan agent: ", err)
		}
		if !errors.Is(err, runtime.ErrStopJournalPending) {
			return orphanReapAPIError("stop agent: ", err)
		}
	}
	l.teardownAgentRegistration(agentID, "")
	return nil
}

// stopManuallyClaimed is the ordinary Stop of an agent a person or peer named.
// journalPending reports that the process ended and its running row settled
// while its history was still closing: manual control takes effect even if the
// caller left during that wait, so the caller finishes its own cancellation
// before reporting it (ARCH-POST025-1).
func (l *agentLifecycle) stopManuallyClaimed(ctx context.Context, agentID string) (journalPending bool, ae *runtime.APIError) {
	err := l.registry.Stop(ctx, agentID)
	journalPending = errors.Is(err, runtime.ErrStopJournalPending)
	if err != nil && !journalPending {
		if !errors.Is(err, runtime.ErrNoHandle) {
			return false, orphanReapAPIError("", err)
		}
		// Not currently running. If the identity still exists, the agent is
		// already stopped — make stop idempotent so a double-click or a
		// lost-response retry reads as success, not a phantom "unknown agent".
		if _, err := l.store.ReadAgent(agentID); err != nil {
			return false, apiError(runtime.CodeNotFound, "no such agent: "+agentID)
		}
		// Check for orphan runtimes left by a prior crash (invariant §4).
		// An unreaped orphan keeps its row and registration (FS-01.R54).
		if err := l.reapOrphanRuntime(agentID); err != nil {
			return false, orphanReapAPIError("reap orphan agent: ", err)
		}
	}
	l.teardownAgentRegistration(agentID, "")
	if err := runtime.RetryQuestionRetirement(l.store, agentID); err != nil {
		return false, orphanReapAPIError("settle question dispatch: ", err)
	}
	l.touch(agentID)
	if err := l.recoverTerminalSwitch(agentID); err != nil {
		return false, orphanReapAPIError("recover terminal switch: ", err)
	}
	return journalPending, nil
}

// stopIdleClaimed ends the current execution only while no turn runs on it.
func (l *agentLifecycle) stopIdleClaimed(ctx context.Context, agentID string) error {
	_, err := l.registry.StopGuardedIdle(ctx, agentID, l.registry.Generation(agentID), "")
	return err
}

// retireExitedRegistration tears down the registration of an execution that
// ended. The registry has already admitted this generation and dropped its
// ownership. A requested stop runs inside its caller's claim. An unexpected exit
// takes the claim, so teardown of N finishes before N+1 can register, and the
// exact generation is checked after the wait because N+1 may already have
// completed by then (TS-01.R16, TS-04.R7, INV §4/§5).
func (l *agentLifecycle) retireExitedRegistration(agentID, generation string, unexpected bool) {
	if unexpected {
		if !l.waitLifecycle(agentID) {
			return
		}
		defer l.releaseLifecycle(agentID)
	}
	l.teardownAgentRegistration(agentID, generation)
}

// stopFailedStart runs independently of the request that failed. Retain the
// registration if the process cannot be stopped and surface the stop error.
func (l *agentLifecycle) stopFailedStart(id string) error {
	return l.stopFailedStartGeneration(id, "")
}

// stopFailedStartGeneration runs while the caller owns the lifecycle claim.
// For a generation-specific discard, confirm any orphan belongs to that start
// before invoking the existing process-proof cleanup.
func (l *agentLifecycle) stopFailedStartGeneration(id, generation string) error {
	if current := l.registry.Generation(id); generation != "" && current != "" && current != generation {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), switchRollbackTimeout)
	defer cancel()
	if err := l.registry.Stop(ctx, id); err != nil {
		if !errors.Is(err, runtime.ErrNoHandle) {
			l.log.Warn("stop after failed start", "agent_id", id, "err", err)
			return err
		}
		if generation != "" {
			row, err := l.store.ReadRunning(id)
			switch {
			case errors.Is(err, state.ErrNotFound):
				l.teardownAgentRegistration(id, generation)
				return nil
			case err != nil:
				l.log.Warn("read failed start ownership", "agent_id", id, "generation", generation, "err", err)
				return err
			case row.Generation != generation:
				return nil
			}
		}
		if err := l.reapOrphanRuntime(id); err != nil {
			l.log.Warn("reap after failed start", "agent_id", id, "err", err)
			return err
		}
	}
	l.teardownAgentRegistration(id, generation)
	return nil
}

// discardFreshLaunch removes what a refused fresh launch persisted, once its
// process is confirmed stopped: a retry must not find a second agent or archive
// session (FS-01.R28). A process that could not be stopped keeps its records.
func (l *agentLifecycle) discardFreshLaunch(id string) {
	if err := l.indexer.RemoveAgent(id); err != nil {
		l.log.Warn("remove failed launch session", "agent_id", id, "err", err)
	}
	_ = l.store.DeleteRunning(id)
	_ = l.store.DeleteStatus(id)
	if err := l.store.DeleteAgent(id); err != nil {
		l.log.Warn("delete failed launch identity", "agent_id", id, "err", err)
	}
	// After the identity's attachments, so the session directory empties.
	if err := transcript.Remove(l.home, id); err != nil {
		l.log.Warn("remove failed launch transcript", "agent_id", id, "err", err)
	}
}

// orphanStopGrace is how long an orphan group has to exit after SIGTERM.
var orphanStopGrace = 5 * time.Second

// orphanReapAPIError maps a failed orphan reap or owned Stop: an unverifiable
// process is an actionable conflict, anything else an internal failure.
func orphanReapAPIError(prefix string, err error) *runtime.APIError {
	if errors.Is(err, runtime.ErrProcessUnverified) || errors.Is(err, runtime.ErrTerminalCleanupPending) || errors.Is(err, runtime.ErrQuestionRetirement) {
		return apiError(runtime.CodeConflict, err.Error())
	}
	return apiError(runtime.CodeInternal, prefix+err.Error())
}

// reapOrphanRuntime ends a running row's orphan process (one that survived a
// dashboard crash) and deletes the row. Called when registry.Stop returns
// ErrNoHandle. Only a corroborated owned group is signaled; an unverifiable
// live PID returns runtime.ErrProcessUnverified and keeps the row (FS-01.R54).
func (l *agentLifecycle) reapOrphanRuntime(agentID string) error {
	running, err := l.store.ReadRunning(agentID)
	if errors.Is(err, state.ErrNotFound) {
		start, err := l.store.ReadTerminalStart(agentID)
		if errors.Is(err, state.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if l.terminal == nil {
			return runtime.ErrTerminalCleanupPending
		}
		l.teardownAgentRegistration(agentID, "")
		if err := l.terminal.Stop(context.Background(), agentID); err != nil {
			return err
		}
		if start.Fresh {
			l.discardFreshLaunch(agentID)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if running.Interface == "terminal" {
		if l.terminal == nil {
			return runtime.ErrTerminalCleanupPending
		}
		return l.terminal.Stop(context.Background(), agentID)
	}
	if err := runtime.StopRecordedProcess(running.PID, running.ProcessBirth, orphanStopGrace); err != nil {
		l.log.Warn("orphan runtime not reaped", "agent_id", agentID, "pid", running.PID, "err", err)
		return err
	}

	// Settle the reaped generation as stopped, then delete its running row.
	if err := runtime.SettleStoppedRow(l.store, running, ""); err != nil {
		l.log.Warn("settle reaped running row", "agent_id", agentID, "err", err)
		return err
	}
	l.touch(agentID)
	return nil
}
