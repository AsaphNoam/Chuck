package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// recoverIncompleteLaunches runs before request handling and background starts.
func (l *agentLifecycle) recoverIncompleteLaunches() {
	l.recoverTerminalStarts()
	l.recoverTerminalSwitches()
	if pending, err := l.store.PendingAntigravityForks(); err == nil {
		for _, a := range pending {
			if err := runtime.StopRecordedProcess(a.PID, a.ProcessBirth, runtime.StopGrace); err != nil {
				l.log.Warn("reap unpublished Antigravity fork", "attempt", a.Attempt, "err", err)
				continue
			}
			l.teardownAgentRegistration(a.CandidateAgent, "")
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
		l.teardownAgentRegistration(id, "")
		if err := l.store.DeleteAgent(id); err != nil {
			l.log.Warn("delete incomplete launch", "agent_id", id, "err", err)
		}
	}
}

func (l *agentLifecycle) recoverTerminalStarts() {
	ids, err := l.store.ListTerminalStarts()
	if err != nil {
		l.log.Warn("read incomplete terminal starts", "err", err)
		return
	}
	for _, id := range ids {
		if !l.claimLifecycle(id) {
			continue
		}
		if err := l.reapOrphanRuntime(id); err != nil {
			l.log.Warn("terminal start cleanup pending", "agent_id", id, "err", err)
		}
		l.releaseLifecycle(id)
	}
}

// startRuntimeClaimed owns registration through the applied-field write.
// The origin retains its admission checks and holds its claim across this step
// and any origin-specific work before or after it.
func (l *agentLifecycle) startRuntimeClaimed(ctx context.Context, id string, fresh bool, compose func() (runtime.LaunchSpec, *runtime.APIError), prepare func(*runtime.LaunchSpec) *runtime.APIError) (*runtime.APIError, error) {
	if !l.lifecycleInFlight(id) {
		return apiError(runtime.CodeConflict, "agent start requires a lifecycle claim"), nil
	}
	spec, ae := compose()
	if ae != nil {
		return ae, nil
	}
	if spec.Agent.AgentID != id {
		return apiError(runtime.CodeInternal, "composed start does not match the claimed agent"), nil
	}
	if l.registry.Owns(id) {
		return apiError(runtime.CodeConflict, runtime.ErrAlreadyStarted.Error()), nil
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
			l.teardownAgentRegistration(id, spec.Generation)
			return ae, nil
		}
	}
	if ae := l.admitTerminal(&spec, fresh); ae != nil {
		l.teardownAgentRegistration(id, spec.Generation)
		if fresh {
			l.discardFreshLaunch(id)
		}
		return ae, nil
	}
	start, startError := l.registry.Resume, resumeStartError
	if fresh {
		start, startError = l.registry.Launch, launchStartError
	}
	handle, err := start(ctx, spec)
	if err != nil && spec.AntigravityConfig != nil {
		logAntigravitySourceRefusal(l.log, "start_candidate", spec.Agent.Backend, id, spec.Generation, startError(err))
	}
	if spec.AntigravityConfig != nil {
		if err != nil {
			l.teardownAgentRegistration(id, spec.Generation)
			if fresh {
				l.discardFreshLaunch(id)
			}
			return startError(err), nil
		}
		return nil, nil // The runtime committed the applied identity with admission.
	}
	if spec.Fork != nil && spec.Fork.Antigravity != nil {
		// Runtime commits the private prefix and applied identity together.
		// An exit after publication leaves that committed child discoverable.
		if err == nil {
			l.touch(id)
			return nil, nil
		}
		l.teardownAgentRegistration(id, spec.Generation)
		if _, readErr := l.store.ReadAgent(id); readErr == nil {
			l.touch(id)
			return nil, nil
		}
		return startError(err), nil
	}
	if err != nil {
		if spec.Agent.Interface == "terminal" {
			l.teardownAgentRegistration(id, spec.Generation)
			if errors.Is(err, runtime.ErrTerminalCleanupPending) {
				ae := apiError(runtime.CodeConflict, "Terminal startup cleanup is pending. Use Stop to retry.")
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
		l.teardownAgentRegistration(id, spec.Generation)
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
			} else if err := l.appendRestoredSessionMeta(*priorAgent, priorSession); err != nil {
				l.log.Warn("record restored archive", "agent_id", id, "err", err)
			}
			l.touch(id)
		}
		return apiError(runtime.CodeInternal, "write applied session configuration: "+err.Error()), stopErr
	}
	return nil, nil
}

// resumeOperation is what one origin brings to a stopped agent's resume. Each
// step runs at its fixed boundary under the caller's claim (TS-01.R62–R63).
type resumeOperation struct {
	// authorize is the origin's last decision before the first side effect. A
	// mail opportunity it spends stays spent if a later step fails. Optional.
	authorize func() error
	compose   func() (runtime.LaunchSpec, *runtime.APIError)
	// readBack settles a sent rewind whose answer was lost before any input
	// reaches the conversation (TS-04.R127).
	readBack func() *runtime.APIError
	// activate is the origin's work on the resumed generation. Optional.
	activate func(generation string) error
	// stop is ordinary claimed Stop, including the caller's quota cancellation.
	stop func() *runtime.APIError
}

// resumeClaimed runs a validated resume from authorization through activation.
func (l *agentLifecycle) resumeClaimed(ctx context.Context, id string, op resumeOperation) *runtime.APIError {
	if op.authorize != nil {
		if err := op.authorize(); err != nil {
			var ae *runtime.APIError
			if errors.As(err, &ae) {
				return ae
			}
			return apiError(runtime.CodeInternal, err.Error())
		}
	}
	var generation string
	if ae, _ := l.startRuntimeClaimed(ctx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		spec, ae := op.compose()
		generation = spec.Generation
		return spec, ae
	}, nil); ae != nil {
		return ae
	}
	if ae := op.readBack(); ae != nil {
		return ae
	}
	if op.activate == nil {
		return nil
	}
	if err := op.activate(generation); err != nil {
		// The start already created the process, running row, hook token, MCP
		// registration and hook settings. Returning here would leave a running
		// agent whose activation was already retired as attempted, so end it
		// through ordinary Stop while the claim is still held (INV §4).
		if ae := op.stop(); ae != nil {
			l.log.Warn("stop after failed post-resume activation", "agent_id", id, "err", ae.Message)
		}
		return apiError(runtime.CodeInternal, err.Error())
	}
	return nil
}

type startSpec struct {
	checkout       checkoutLocation
	ctx            context.Context
	sourceRevision string
	agent          state.Agent
	session        state.SessionSnapshot
	backend        config.Backend
	model          config.Model
	provider       providerexec.Selection
	providerEnv    map[string]string
	resourceDir    string
	generation     string
	driver         string
	fork           *runtime.ForkPlan
}

// buildLaunchSpec assembles fresh or frozen inputs and preflights the child
// before any registration artifacts or credentials are installed.
func (s *Server) buildLaunchSpec(in startSpec) (runtime.LaunchSpec, *runtime.APIError) {
	agent := in.agent
	if _, err := s.stateStore.ReadTerminalStart(agent.AgentID); err == nil {
		return runtime.LaunchSpec{}, apiError(runtime.CodeConflict, "Terminal startup cleanup is pending. Use Stop to retry.")
	} else if !errors.Is(err, state.ErrNotFound) {
		return runtime.LaunchSpec{}, apiError(runtime.CodeInternal, "Could not read terminal startup ownership.")
	}
	token := mintHookToken()
	generation := in.generation
	if generation == "" {
		generation = token
	}
	spec := s.applyKnowledgeOverlay(s.launchSpecFromSelection(in, s.hookEnv(agent, token)))
	spec.Generation, spec.HookToken = generation, token
	if in.backend.Type == "antigravity-acp" && agent.Interface == "chat" {
		ctx := in.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		if ae := s.preflightAntigravityConfig(ctx, &spec, in.sourceRevision, in.backend, nil); ae != nil {
			return runtime.LaunchSpec{}, ae
		}
	}
	return spec, nil
}

// launchSpecFromSelection is also used for passive stopped-chat qualification,
// before a process generation, hook token or MCP registration exists.
func (s *Server) launchSpecFromSelection(in startSpec, hookEnv map[string]string) runtime.LaunchSpec {
	snap, backend, model := in.session, in.backend, in.model
	contract := snap.ExecutionContract
	var identity, admitted string
	if backend.Type == "antigravity-acp" {
		// One identity is recorded and rechecked at the final handoff. An
		// available Installed file whose bytes cannot be read is admitted as
		// unverifiable, which the final boundary refuses.
		identity = in.provider.AntigravityExecutionIdentity()
		admitted = identity
		if admitted == "" && in.provider.Available() && in.provider.Source != providerexec.SourceBundled {
			admitted = providerexec.AntigravityIdentityUnverifiable
		}
	}
	if backend.Type == "antigravity-acp" && contract != nil {
		updated := *contract
		updated.ProviderRuntimeSource = in.provider.Source
		updated.ProviderRuntimeIdentity = identity
		contract = &updated
	}
	return runtime.LaunchSpec{
		Agent:                        in.agent,
		Cwd:                          snap.Cwd,
		CheckoutPath:                 in.checkout.path,
		CheckoutIdentity:             in.checkout.identity,
		WorkspaceID:                  snap.WorkspaceID,
		AddDirs:                      snap.AddDirs,
		SystemPrompt:                 snap.SystemPrompt,
		HistoryPrimer:                snap.HistoryPrimer,
		ChuckAware:                   &snap.ChuckAware,
		BackendType:                  backend.Type,
		ModelID:                      snap.ExecutionContract.ProviderModelID(),
		Effort:                       snap.Effort,
		Fast:                         snap.Fast,
		Driver:                       in.driver,
		Env:                          composeChildEnv(backend.Type, s.configStore.Home(), backend.Env, model.Env, hookEnv, projectResourcesEnv(in.resourceDir), in.providerEnv),
		QuotaCheckEnv:                s.quotaCheckEnv(backend, model, in.providerEnv),
		ProviderExecutable:           in.provider.Path,
		ProviderSource:               in.provider.Source,
		AntigravityBundleDigest:      in.provider.Digest,
		AntigravityExecutionIdentity: admitted,
		SkipPerms:                    snap.SkipPermissions,
		LastSessionID:                snap.LastSessionID,
		LastContextPct:               snap.LastContextPct,
		LastContext:                  snap.LastContext,
		LaunchConfig:                 snap.LaunchConfig,
		ExecutionContract:            contract,
		Fork:                         in.fork,
	}
}
