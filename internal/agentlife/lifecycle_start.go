package agentlife

import (
	"context"
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// RecoverIncompleteLaunches runs before request handling and background starts.
func (l *Owner) RecoverIncompleteLaunches() {
	l.RecoverTerminalStarts()
	l.recoverTerminalSwitches()
	l.recoverSideChatStarts()
	if pending, err := l.store.PendingAntigravityForks(); err == nil {
		for _, a := range pending {
			if err := runtime.StopRecordedProcess(a.PID, a.ProcessBirth, runtime.StopGrace); err != nil {
				l.log.Warn("reap unpublished Antigravity fork", "attempt", a.Attempt, "err", err)
				continue
			}
			l.TeardownAgentRegistration(a.CandidateAgent, "")
			if err := l.indexer.RemovePrivateAntigravityFork(l.home, a.CandidateAgent); err != nil {
				l.log.Warn("remove unpublished Antigravity fork", "attempt", a.Attempt, "err", err)
			}
		}
	} else {
		l.log.Warn("read interrupted Antigravity forks", "err", err)
	}
	if err := l.store.RestoreInterruptedSwitches(); err != nil {
		l.log.Warn("recover interrupted switches", "err", err)
	}
	ids, err := l.store.AgentsWithoutSession()
	if err != nil {
		l.log.Warn("read incomplete launches", "err", err)
		return
	}
	for _, id := range ids {
		if _, err := l.store.ReadTerminalStart(id); !errors.Is(err, state.ErrNotFound) {
			continue
		}
		if row, err := l.store.ReadRunning(id); err == nil {
			// A legacy live process can predate session snapshots. Preserve its
			// ownership and any process whose identity cannot be proved.
			if runtime.ClassifyProcess(row.PID, row.ProcessBirth) != runtime.ProcessExited || runtime.LeaderlessGroup(row.PID) {
				continue
			}
		} else if !errors.Is(err, state.ErrNotFound) {
			l.log.Warn("read incomplete launch process", "agent_id", id, "err", err)
			continue
		}
		l.TeardownAgentRegistration(id, "")
		if err := l.store.DeleteAgent(id); err != nil {
			l.log.Warn("delete incomplete launch", "agent_id", id, "err", err)
		}
	}
}

func (l *Owner) recoverSideChatStarts() {
	pending, err := l.store.PendingSideChatProcesses()
	if err != nil {
		l.log.Warn("read interrupted side chats", "err", err)
		return
	}
	for _, p := range pending {
		if p.PID != 0 {
			if err := runtime.StopRecordedProcess(p.PID, p.Birth, runtime.StopGrace); err != nil {
				l.log.Warn("reap unpublished side chat", "agent", p.ChildAgentID, "err", err)
			} else if err := l.store.ClearSideChatProcess(p.ChildAgentID, p.PID, p.Birth); err != nil {
				l.log.Warn("settle unpublished side chat process", "agent", p.ChildAgentID, "err", err)
			}
		}
		err := l.store.FailSideChat(p.ChildAgentID, "Chuck restarted during creation. Check the outcome before starting again.", false)
		if err != nil && !errors.Is(err, state.ErrEditConflict) {
			l.log.Warn("settle interrupted side chat", "agent", p.ChildAgentID, "err", err)
		}
	}
}

func (l *Owner) RecoverTerminalStarts() {
	ids, err := l.store.ListTerminalStarts()
	if err != nil {
		l.log.Warn("read incomplete terminal starts", "err", err)
		return
	}
	for _, id := range ids {
		if !l.ClaimLifecycle(id) {
			continue
		}
		if err := l.ReapOrphanRuntime(id); err != nil {
			l.log.Warn("terminal start cleanup pending", "agent_id", id, "err", err)
		}
		l.ReleaseLifecycle(id)
	}
}

// StartRuntimeClaimed owns registration through the applied-field write.
// The origin retains its admission checks and holds its claim across this step
// and any origin-specific work before or after it.
func (l *Owner) StartRuntimeClaimed(ctx context.Context, id string, fresh bool, compose func() (runtime.LaunchSpec, *runtime.APIError), prepare func(*runtime.LaunchSpec) *runtime.APIError) (*runtime.APIError, error) {
	if !l.LifecycleInFlight(id) {
		return runtime.NewAPIError(runtime.CodeConflict, "agent start requires a lifecycle claim"), nil
	}
	spec, ae := compose()
	if ae != nil {
		return ae, nil
	}
	if spec.Agent.AgentID != id {
		return runtime.NewAPIError(runtime.CodeInternal, "composed start does not match the claimed agent"), nil
	}
	if l.registry.Owns(id) {
		return runtime.NewAPIError(runtime.CodeConflict, runtime.ErrAlreadyStarted.Error()), nil
	}
	if ae := l.registerStart(&spec); ae != nil {
		return ae, nil
	}
	// A terminal start commits its running row before the applied identity.
	// Keep the committed archive to restore if that last write fails.
	var priorAgent *state.Agent
	var priorSession state.SessionSnapshot
	if !fresh && spec.Agent.Interface == "terminal" {
		if a, err := l.store.ReadAgent(id); err == nil {
			if snap, err := l.store.ReadSession(id); err == nil {
				priorAgent, priorSession = &a, snap
			}
		}
	}
	if prepare != nil {
		if ae := prepare(&spec); ae != nil {
			l.TeardownAgentRegistration(id, spec.Generation)
			return ae, nil
		}
	}
	if ae := l.admitTerminal(&spec, fresh); ae != nil {
		l.TeardownAgentRegistration(id, spec.Generation)
		if fresh {
			l.discardFreshLaunch(id)
		}
		return ae, nil
	}
	start, startError := l.registry.Resume, l.resumeStartError
	if fresh {
		start, startError = l.registry.Launch, l.launchStartError
	}
	handle, err := start(ctx, spec)
	if err != nil && spec.AntigravityConfig != nil {
		l.traceSourceRefusal("start_candidate", spec.Agent.Backend, id, spec.Generation, startError(err))
	}
	if spec.AntigravityConfig != nil && spec.SideChat == nil {
		if err != nil {
			l.TeardownAgentRegistration(id, spec.Generation)
			if fresh {
				l.discardFreshLaunch(id)
			}
			return startError(err), nil
		}
		return nil, nil // The runtime committed the applied identity with admission.
	}
	if spec.SideChat != nil || (spec.Fork != nil && spec.Fork.Antigravity != nil) {
		// Runtime commits the private prefix and applied identity together.
		// An exit after publication leaves that committed child discoverable.
		if err == nil {
			l.touch(id)
			return nil, nil
		}
		l.TeardownAgentRegistration(id, spec.Generation)
		if _, readErr := l.store.ReadAgent(id); readErr == nil {
			l.touch(id)
			return nil, nil
		}
		return startError(err), nil
	}
	if err != nil {
		if spec.Agent.Interface == "terminal" {
			l.TeardownAgentRegistration(id, spec.Generation)
			if errors.Is(err, runtime.ErrTerminalCleanupPending) {
				ae := runtime.NewAPIError(runtime.CodeConflict, "Terminal startup cleanup is pending. Use Stop to retry.")
				// A fresh Launch keeps the agent that owns the cleanup; name it.
				ae.Details = map[string]any{"agent_id": id}
				l.touch(id)
				return ae, err
			}
			if fresh {
				l.discardFreshLaunch(id)
			}
			return startError(err), nil
		}
		if fresh {
			_ = l.store.DeleteRunning(id)
			_ = l.store.DeleteStatus(id)
			_ = l.store.DeleteAgent(id)
		}
		l.TeardownAgentRegistration(id, spec.Generation)
		return startError(err), nil
	}
	spec.Agent.Fast = handle.Fast
	if err := l.store.WriteAgentRuntimeIdentity(spec.Agent); err != nil {
		stopErr := l.stopFailedStart(id)
		if fresh && stopErr == nil {
			l.discardFreshLaunch(id)
		}
		if priorAgent != nil && stopErr == nil {
			if err := l.store.RestoreSwitchSource(*priorAgent, priorSession); err != nil {
				stopErr = fmt.Errorf("restore the committed archive: %w", err)
			} else if err := l.AppendRestoredSessionMeta(*priorAgent, priorSession); err != nil {
				l.log.Warn("record restored archive", "agent_id", id, "err", err)
			}
			l.touch(id)
		}
		return runtime.NewAPIError(runtime.CodeInternal, "write applied session configuration: "+err.Error()), stopErr
	}
	return nil, nil
}

// ResumeOperation is what one origin brings to a stopped agent's resume. Each
// step runs at its fixed boundary under the caller's claim (TS-01.R62–R63).
type ResumeOperation struct {
	// authorize is the origin's last decision before the first side effect. A
	// mail opportunity it spends stays spent if a later step fails. Optional.
	Authorize func() error
	Compose   func() (runtime.LaunchSpec, *runtime.APIError)
	// readBack settles a sent rewind whose answer was lost before any input
	// reaches the conversation (TS-04.R127).
	ReadBack func() *runtime.APIError
	// activate is the origin's work on the resumed generation. Optional.
	Activate func(generation string) error
	// stop is ordinary claimed Stop, including the caller's quota cancellation.
	Stop func() *runtime.APIError
}

// ResumeClaimed runs a validated resume from authorization through activation.
func (l *Owner) ResumeClaimed(ctx context.Context, id string, op ResumeOperation) *runtime.APIError {
	if op.Authorize != nil {
		if err := op.Authorize(); err != nil {
			var ae *runtime.APIError
			if errors.As(err, &ae) {
				return ae
			}
			return runtime.NewAPIError(runtime.CodeInternal, err.Error())
		}
	}
	var generation string
	if ae, _ := l.StartRuntimeClaimed(ctx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		spec, ae := op.Compose()
		generation = spec.Generation
		return spec, ae
	}, nil); ae != nil {
		return ae
	}
	if ae := op.ReadBack(); ae != nil {
		return ae
	}
	if op.Activate == nil {
		return nil
	}
	if err := op.Activate(generation); err != nil {
		// The start already created the process, running row, hook token, MCP
		// registration and hook settings. Returning here would leave a running
		// agent whose activation was already retired as attempted, so end it
		// through ordinary Stop while the claim is still held (INV §4).
		if ae := op.Stop(); ae != nil {
			l.log.Warn("stop after failed post-resume activation", "agent_id", id, "err", ae.Message)
		}
		return runtime.NewAPIError(runtime.CodeInternal, err.Error())
	}
	return nil
}
