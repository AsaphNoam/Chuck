package server

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// executionReplacement is a validated Switch: the source to restore, the target
// to install and the composition each start needs (TS-01.R64).
type executionReplacement struct {
	source   state.Agent
	previous state.RunningEntry
	snapshot state.SessionSnapshot
	target   state.Agent
	resumeID string
	// terminalCutover checkpoints the source durably and requires each side to
	// confirm the exact native conversation.
	terminalCutover bool
	// checks repeat the caller's admission under lockChecks through source stop.
	// A nil check has nothing to repeat.
	checks        []func(context.Context) error
	lockChecks    func() (release func())
	composeTarget func(context.Context) (runtime.LaunchSpec, *runtime.APIError)
	prepareTarget func(context.Context, *runtime.LaunchSpec) *runtime.APIError
	composeSource func(context.Context) (runtime.LaunchSpec, *runtime.APIError)
}

// replacementFailure is a refused or failed replacement. reason is the cause to
// log, which the reported error can wrap in its outcome.
type replacementFailure struct {
	api    *runtime.APIError
	reason string
}

// replaceClaimed stops the source, starts the target and commits the cutover
// under the caller's claim. checkCtx bounds the repeated admission checks and
// stopCtx the source stop. The target and any rollback start belong to the
// server lifetime. nil means the target is active.
func (l *agentLifecycle) replaceClaimed(checkCtx, stopCtx context.Context, r executionReplacement) *replacementFailure {
	id := r.source.AgentID
	if ae := l.stopReplacedSource(checkCtx, stopCtx, r); ae != nil {
		return &replacementFailure{api: ae, reason: ae.Message}
	}
	// Retire the source registration before installing the target.
	l.teardownAgentRegistration(id, "")

	// Any failure from here on happens AFTER the old runtime was stopped + cleaned,
	// so it must roll back to the previous identity (re-register + re-resume) rather
	// than leave the agent dead with no running row.
	ctx := l.lifetime
	ae, stopErr := l.startRuntimeClaimed(ctx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		return r.composeTarget(ctx)
	}, func(spec *runtime.LaunchSpec) *runtime.APIError {
		if ae := r.prepareTarget(ctx, spec); ae != nil {
			return ae
		}
		if spec.AntigravityConfig == nil {
			if err := l.store.WriteAgentRuntimeIdentity(r.target); err != nil {
				return apiError(runtime.CodeInternal, "persist identity: "+err.Error())
			}
		}
		return nil
	})
	if stopErr != nil {
		return l.failReplacement(id, "stop failed target: "+stopErr.Error())
	}
	if ae != nil {
		return l.rollbackReplacement(r, errors.New(ae.Message))
	}
	if r.terminalCutover && r.resumeID != "" {
		// Native history is claimed only for the exact requested conversation.
		if row, err := l.store.ReadRunning(id); err != nil || row.Interface != r.target.Interface || row.SessionID != r.resumeID {
			if stopErr := l.stopFailedStart(id); stopErr != nil {
				return l.failReplacement(id, "stop unconfirmed switch target: "+stopErr.Error())
			}
			return l.rollbackReplacement(r, errors.New("the target did not confirm the requested native conversation"))
		}
	}
	if r.terminalCutover {
		if err := l.store.DeleteTerminalSwitch(id); err != nil {
			if stopErr := l.stopFailedStart(id); stopErr != nil {
				return l.failReplacement(id, "stop unpublished switch target: "+stopErr.Error())
			}
			return l.rollbackReplacement(r, errors.New("could not commit terminal switch checkpoint"))
		}
	}
	return nil
}

// stopReplacedSource repeats admission, confirms the source execution is still
// the validated one, checkpoints a terminal cutover and ends the process.
func (l *agentLifecycle) stopReplacedSource(requestCtx, stopCtx context.Context, r executionReplacement) *runtime.APIError {
	agent, prev, snap := r.source, r.previous, r.snapshot
	for _, check := range r.checks {
		if check != nil {
			release := r.lockChecks()
			defer release()
			break
		}
	}
	for _, check := range r.checks {
		if check == nil {
			continue
		}
		if err := check(requestCtx); err != nil {
			var ae *runtime.APIError
			if errors.As(err, &ae) {
				return ae
			}
			return apiError(runtime.CodeConflict, "Antigravity Switch preflight was canceled.")
		}
	}
	id := agent.AgentID
	current, err := l.store.ReadRunning(id)
	if err != nil || current.Generation != prev.Generation || current.SessionID != prev.SessionID || current.Driver != prev.Driver {
		return apiError(runtime.CodeConflict, "source execution changed during switch preflight")
	}
	if requestCtx.Err() != nil || l.lifetime.Err() != nil {
		return apiError(runtime.CodeConflict, "Switch was canceled before source stop.")
	}
	if r.terminalCutover {
		if prev.SessionID != "" {
			snap.LastSessionID = prev.SessionID
		}
		snap.TerminalDriver = effectiveTerminalDriver(prev.Driver)
		if agent.Interface != "terminal" {
			snap.TerminalDriver = ""
		}
		if err := l.store.SaveTerminalSwitch(state.TerminalSwitchCheckpoint{
			Source: agent, Snapshot: snap, Generation: prev.Generation,
		}); err != nil {
			return apiError(runtime.CodeInternal, "could not record the source terminal switch checkpoint")
		}
	}
	orphan, err := l.endProcessClaimed(stopCtx, id)
	if err != nil {
		action := "stop current runtime: "
		if orphan {
			action = "reap orphan runtime: "
		}
		if r.terminalCutover && runtime.ProcessStopRefused(err) {
			if clearErr := l.store.DeleteTerminalSwitch(id); clearErr != nil {
				l.log.Error("clear refused terminal switch", "agent_id", id, "err", clearErr)
				return apiError(runtime.CodeInternal, "Switch was refused and its checkpoint could not be cleared. Use Stop to complete recovery.")
			}
		}
		return orphanReapAPIError(action, err)
	}
	return nil
}

// rollbackReplacement re-launches the previous identity after a failed target
// (§5.4). If rollback also fails, it leaves the status row at error and reports
// switch_failed.
//
// A terminal cutover reports a rollback only after the exact source returns:
// the same interface, native conversation and driver on a fresh generation
// (FS-01.R26/R28, TS-04.R135). Anything else is settled and the original
// archive kept with the failure reason.
func (l *agentLifecycle) rollbackReplacement(r executionReplacement, cause error) *replacementFailure {
	id, sessionID := r.source.AgentID, r.previous.SessionID
	rollbackCtx, cancel := context.WithTimeout(l.lifetime, switchRollbackTimeout)
	defer cancel()
	// A target that got as far as its transcript replaced the session snapshot.
	// Put the previous selection and native session back together before the
	// rollback start, which may fail before it writes a snapshot of its own.
	restored := r.snapshot
	if r.source.Interface == "terminal" {
		restored.TerminalDriver = effectiveTerminalDriver(r.previous.Driver)
	}
	if sessionID != "" {
		restored.LastSessionID = sessionID // the ID the rollback start resumes
	}
	if err := l.store.RestoreSwitchSource(r.source, restored); err != nil {
		return l.failReplacement(id, "restore identity: "+err.Error())
	}
	// The transcript's last session record rebuilds the row on reindex and
	// carries the search metadata; supersede the target's there too.
	if err := l.appendRestoredSessionMeta(r.source, restored); err != nil {
		l.log.Warn("record restored switch source", "agent_id", id, "err", err)
	}
	ae, stopErr := l.startRuntimeClaimed(rollbackCtx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		spec, ae := r.composeSource(rollbackCtx)
		if ae != nil {
			return runtime.LaunchSpec{}, apiError(ae.Code, "recompose previous: "+ae.Message)
		}
		if r.source.Interface == "terminal" {
			spec.Driver = effectiveTerminalDriver(r.previous.Driver)
		}
		return spec, nil
	}, nil)
	if stopErr != nil {
		return l.failReplacement(id, "stop failed rollback: "+stopErr.Error())
	}
	if ae != nil {
		return l.failReplacement(id, ae.Message)
	}
	if r.terminalCutover || frozenSwitchRuntime(r.snapshot).source != "" {
		row, err := l.store.ReadRunning(id)
		if err != nil || row.Interface != r.source.Interface || row.SessionID != sessionID ||
			row.Generation == "" || row.Generation == r.previous.Generation ||
			(r.source.Interface == "terminal" && row.Driver != restored.TerminalDriver) {
			if err := l.stopFailedStart(id); err != nil {
				return l.failReplacement(id, "stop unconfirmed rollback: "+err.Error())
			}
			if err := l.store.RestoreSwitchSource(r.source, restored); err != nil {
				return l.failReplacement(id, "restore archive after unconfirmed rollback: "+err.Error())
			}
			if err := l.appendRestoredSessionMeta(r.source, restored); err != nil {
				l.log.Warn("record restored switch source", "agent_id", id, "err", err)
			}
			if err := l.store.DeleteTerminalSwitch(id); err != nil {
				l.log.Warn("commit restored switch archive", "agent_id", id, "err", err)
			}
			return l.failReplacement(id, "rollback did not confirm the source interface, driver and conversation; the original conversation is kept: "+cause.Error())
		}
	}
	if err := l.store.DeleteTerminalSwitch(id); err != nil {
		return l.failReplacement(id, "could not commit the restored switch checkpoint")
	}
	return &replacementFailure{
		api:    apiError(runtime.CodeSwitchFailedRolledBack, "switch failed, rolled back to previous runtime: "+cause.Error()),
		reason: cause.Error(),
	}
}

// failReplacement records the unrecoverable state (status error); the agent is
// recoverable via archive resume (§5.4).
func (l *agentLifecycle) failReplacement(agentID, detail string) *replacementFailure {
	if st, err := l.store.ReadStatus(agentID); err == nil {
		st.State = state.ComposeChatStatus(state.ChatProcessFailed, state.ConversationTurn{}, false)
		st.Detail = "switch failed: " + clipDetail(detail)
		st.BusySince = nil
		_ = l.store.WriteStatus(st)
		l.touch(agentID)
	}
	return &replacementFailure{api: apiError(runtime.CodeSwitchFailed, detail), reason: detail}
}
