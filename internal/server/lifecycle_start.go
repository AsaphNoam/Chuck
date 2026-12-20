package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// recoverIncompleteLaunches runs before request handling and background starts.
func (s *Server) recoverIncompleteLaunches() {
	s.recoverTerminalStarts()
	s.recoverTerminalSwitches()
	if pending, err := s.stateStore.PendingAntigravityForks(); err == nil {
		for _, a := range pending {
			if err := runtime.StopRecordedProcess(a.PID, a.ProcessBirth, runtime.StopGrace); err != nil {
				s.log.Warn("reap unpublished Antigravity fork", "attempt", a.Attempt, "err", err)
				continue
			}
			s.teardownAgentRegistration(a.CandidateAgent)
			if err := s.indexer.RemovePrivateAntigravityFork(s.configStore.Home(), a.CandidateAgent); err != nil {
				s.log.Warn("remove unpublished Antigravity fork", "attempt", a.Attempt, "err", err)
			}
		}
	} else {
		s.log.Warn("read interrupted Antigravity forks", "err", err)
	}
	if err := s.stateStore.RestoreInterruptedSwitches(); err != nil {
		s.log.Warn("recover interrupted switches", "err", err)
	}
	ids, err := s.stateStore.AgentsWithoutSession()
	if err != nil {
		s.log.Warn("read incomplete launches", "err", err)
		return
	}
	for _, id := range ids {
		if _, err := s.stateStore.ReadTerminalStart(id); !errors.Is(err, state.ErrNotFound) {
			continue
		}
		if row, err := s.stateStore.ReadRunning(id); err == nil {
			// A legacy live process can predate session snapshots. Preserve its
			// ownership and any process whose identity cannot be proved.
			if runtime.ClassifyProcess(row.PID, row.ProcessBirth) != runtime.ProcessExited || runtime.LeaderlessGroup(row.PID) {
				continue
			}
		} else if !errors.Is(err, state.ErrNotFound) {
			s.log.Warn("read incomplete launch process", "agent_id", id, "err", err)
			continue
		}
		s.teardownAgentRegistration(id)
		if err := s.stateStore.DeleteAgent(id); err != nil {
			s.log.Warn("delete incomplete launch", "agent_id", id, "err", err)
		}
	}
}

func (s *Server) recoverTerminalStarts() {
	ids, err := s.stateStore.ListTerminalStarts()
	if err != nil {
		s.log.Warn("read incomplete terminal starts", "err", err)
		return
	}
	for _, id := range ids {
		if !s.claimLifecycle(id) {
			continue
		}
		if err := s.reapOrphanRuntime(id); err != nil {
			s.log.Warn("terminal start cleanup pending", "agent_id", id, "err", err)
		}
		s.releaseLifecycle(id)
	}
}

// startRuntimeClaimed owns registration through the applied-field write.
// The origin retains its admission checks and holds its claim across this step
// and any origin-specific work before or after it.
func (s *Server) startRuntimeClaimed(ctx context.Context, fresh bool, compose func() (runtime.LaunchSpec, *runtime.APIError), prepare func(*runtime.LaunchSpec) *runtime.APIError) (*runtime.APIError, error) {
	spec, ae := compose()
	if ae != nil {
		return ae, nil // the composer owns partial registration
	}
	id := spec.Agent.AgentID
	// A terminal start commits its running row before the applied identity.
	// Keep the committed archive to restore if that last write fails.
	var priorAgent *state.Agent
	var priorSession state.SessionSnapshot
	if !fresh && spec.Agent.Interface == "terminal" {
		if a, err := s.stateStore.ReadAgent(id); err == nil {
			if snap, err := s.stateStore.ReadSession(id); err == nil {
				priorAgent, priorSession = &a, snap
			}
		}
	}
	if prepare != nil {
		if ae := prepare(&spec); ae != nil {
			s.teardownAgentRegistration(id)
			return ae, nil
		}
	}
	if ae := s.admitAntigravityTerminal(&spec, fresh); ae != nil {
		s.teardownAgentRegistration(id)
		if fresh {
			s.discardFreshLaunch(id)
		}
		return ae, nil
	}
	start, startError := s.registry.Resume, resumeStartError
	if fresh {
		start, startError = s.registry.Launch, launchStartError
	}
	handle, err := start(ctx, spec)
	if err != nil && spec.AntigravityConfig != nil {
		s.traceAntigravitySourceRefusal("start_candidate", spec.Agent.Backend, id, spec.Generation, startError(err))
	}
	if spec.AntigravityConfig != nil {
		if err != nil {
			s.teardownAgentRegistration(id)
			if fresh {
				s.discardFreshLaunch(id)
			}
			return startError(err), nil
		}
		return nil, nil // The runtime committed the applied identity with admission.
	}
	if spec.Fork != nil && spec.Fork.Antigravity != nil {
		// Runtime commits the private prefix and applied identity together.
		// An exit after publication leaves that committed child discoverable.
		if err == nil {
			s.touchState(id)
			return nil, nil
		}
		s.teardownAgentRegistration(id)
		if _, readErr := s.stateStore.ReadAgent(id); readErr == nil {
			s.touchState(id)
			return nil, nil
		}
		return startError(err), nil
	}
	if err != nil {
		if spec.Agent.Interface == "terminal" {
			s.teardownAgentRegistration(id)
			if errors.Is(err, runtime.ErrTerminalCleanupPending) {
				ae := apiError(runtime.CodeConflict, "Terminal startup cleanup is pending. Use Stop to retry.")
				// A fresh Launch keeps the agent that owns the cleanup; name it.
				ae.Details = map[string]any{"agent_id": id}
				s.touchState(id)
				return ae, err
			}
			if fresh {
				s.discardFreshLaunch(id)
			}
			return startError(err), nil
		}
		if fresh {
			_ = s.stateStore.DeleteRunning(id)
			_ = s.stateStore.DeleteStatus(id)
			_ = s.stateStore.DeleteAgent(id)
		}
		s.teardownAgentRegistration(id)
		return startError(err), nil
	}
	spec.Agent.Fast = handle.Fast
	if err := s.stateStore.WriteAgentRuntimeIdentity(spec.Agent); err != nil {
		stopErr := s.stopFailedStart(id)
		if fresh && stopErr == nil {
			s.discardFreshLaunch(id)
		}
		if priorAgent != nil && stopErr == nil {
			if err := s.stateStore.RestoreSwitchSource(*priorAgent, priorSession); err != nil {
				stopErr = fmt.Errorf("restore the committed archive: %w", err)
			} else if err := s.appendRestoredSessionMeta(*priorAgent, priorSession); err != nil {
				s.log.Warn("record restored archive", "agent_id", id, "err", err)
			}
			s.touchState(id)
		}
		return apiError(runtime.CodeInternal, "write applied session configuration: "+err.Error()), stopErr
	}
	return nil, nil
}

// discardFreshLaunch removes what a refused fresh launch persisted, once its
// process is confirmed stopped: a retry must not find a second agent or archive
// session (FS-01.R28). A process that could not be stopped keeps its records.
func (s *Server) discardFreshLaunch(id string) {
	if err := s.indexer.RemoveAgent(id); err != nil {
		s.log.Warn("remove failed launch session", "agent_id", id, "err", err)
	}
	_ = s.stateStore.DeleteRunning(id)
	_ = s.stateStore.DeleteStatus(id)
	if err := s.stateStore.DeleteAgent(id); err != nil {
		s.log.Warn("delete failed launch identity", "agent_id", id, "err", err)
	}
	// After the identity's attachments, so the session directory empties.
	if err := transcript.Remove(s.configStore.Home(), id); err != nil {
		s.log.Warn("remove failed launch transcript", "agent_id", id, "err", err)
	}
}

type startSpec struct {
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

// buildLaunchSpec registers the process and assembles the fresh or frozen
// inputs selected by its origin.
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
	if in.backend.Type == "antigravity-acp" && agent.Interface == "chat" {
		spec := s.applyKnowledgeOverlay(s.launchSpecFromSelection(in, s.hookEnv(agent, token)))
		spec.Generation, spec.HookToken = generation, token
		ctx := in.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		if ae := s.preflightAntigravityConfig(ctx, &spec, in.sourceRevision, in.backend, nil); ae != nil {
			return runtime.LaunchSpec{}, ae
		}
		s.rememberHookToken(agent.AgentID, token)
		spec.RegisterAntigravityMessaging = func(strict bool) (runtime.MCPServerSpec, error) {
			return s.registerMessagingIdentity(agent, messaging.SessionIdentity{
				AgentID: agent.AgentID, Generation: generation, StrictReports: strict,
			})
		}
		return spec, nil
	}
	s.rememberHookToken(agent.AgentID, token)
	if agent.Interface == "terminal" && in.backend.Type == "antigravity-acp" {
		// The terminal profile owns launch-scoped delivery when qualified.
		// Registration here carries no Claude settings or chat MCP authority.
		spec := s.launchSpecFromSelection(in, s.hookEnv(agent, token))
		spec.Generation, spec.HookToken = generation, token
		return s.applyKnowledgeOverlay(spec), nil
	}
	args, err := s.composeHookRegistration(agent, in.backend.Type)
	if err != nil {
		s.teardownAgentRegistration(agent.AgentID)
		return runtime.LaunchSpec{}, apiError(runtime.CodeInternal, err.Error())
	}
	spec := s.launchSpecFromSelection(in, s.hookEnv(agent, token))
	spec.Generation = generation
	spec.HookToken = token
	mcp, err := s.registerMessagingMCP(agent, generation)
	if err != nil {
		s.teardownAgentRegistration(agent.AgentID)
		return runtime.LaunchSpec{}, apiError(runtime.CodeInternal, err.Error())
	}
	spec.MCPServers = []runtime.MCPServerSpec{mcp}
	spec.ExtraArgs = args
	return s.applyKnowledgeOverlay(spec), nil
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
