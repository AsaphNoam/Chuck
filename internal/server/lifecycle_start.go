package server

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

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
		CheckoutPath:                 in.checkout.Path,
		CheckoutIdentity:             in.checkout.Identity,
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
