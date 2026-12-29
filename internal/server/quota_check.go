package server

import (
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/quota"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaCheckEnv is a process's provider environment without hook, resource or
// coordination layers: the selection an isolated check may reuse.
func (s *Server) quotaCheckEnv(be config.Backend, model config.Model, providerEnv map[string]string) []string {
	return composeChildEnv(be.Type, s.configStore.Home(), be.Env, model.Env, nil, nil, providerEnv)
}

// quotaCheckSpec returns the selection the interrupted work's continuation
// would use (TS-04.R97, TS-10.R46): the live original process's frozen
// selection while it runs, otherwise what a resume derives from the catalog
// now. Backend Settings edits never retarget a running process, so the catalog
// is not consulted for a live one.
func (s *Server) quotaCheckSpec(agentID string) (runtime.QuotaCheckSpec, error) {
	a, err := s.stateStore.ReadAgent(agentID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			err = fmt.Errorf("%w: %w", quota.ErrCheckSelectionRead, err)
		}
		return runtime.QuotaCheckSpec{}, err
	}
	if _, err := s.stateStore.ReadRunning(agentID); err == nil {
		live, ok := s.registry.QuotaCheckSelection(agentID)
		if !ok {
			return runtime.QuotaCheckSpec{}, errors.New("quota check: live selection unknown")
		}
		live.Effort, live.Fast = a.Effort, a.Fast
		return live, nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return runtime.QuotaCheckSpec{}, fmt.Errorf("%w: %w", quota.ErrCheckSelectionRead, err)
	}
	snap, err := s.stateStore.ReadSession(agentID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			err = fmt.Errorf("%w: %w", quota.ErrCheckSelectionRead, err)
		}
		return runtime.QuotaCheckSpec{}, err
	}
	backends, err := s.resumeBackends()
	if err != nil {
		return runtime.QuotaCheckSpec{}, fmt.Errorf("%w: %w", quota.ErrCheckSelectionRead, err)
	}
	be, ok := backends.Backends[a.Backend]
	if !ok {
		return runtime.QuotaCheckSpec{}, errors.New("quota check: unknown backend")
	}
	model, ok := be.Models[a.Model]
	if !ok {
		return runtime.QuotaCheckSpec{}, errors.New("quota check: unknown model")
	}
	// Probe the selection the continuation would realize, not today's catalogue
	// value; an undecidable one refuses before any probe (FS-01.R53).
	contract, ae := continuedContract(snap, a, be, model, false)
	if ae != nil {
		return runtime.QuotaCheckSpec{}, ae
	}
	providerEnv, provider, ae := providerLaunchLayer(be, model)
	if ae != nil {
		return runtime.QuotaCheckSpec{}, ae
	}
	env := s.quotaCheckEnv(be, model, providerEnv)
	return runtime.QuotaCheckSpec{BackendType: be.Type, ModelID: contract.ProviderModelID(), Effort: a.Effort, Fast: a.Fast,
		ProviderExecutable: provider.Path, ProviderSource: provider.Source,
		Env: env, SourceCwd: snap.Cwd, Routing: runtime.QuotaCheckRouting(be.Type, env, snap.Cwd)}, nil
}

// quotaScope resolves a stopped agent's subscription quota scope from the
// selection its resume would use, so it shares its siblings' snapshot
// (FS-09.R83). A running agent's scope is frozen by the runtime at launch.
func (s *Server) quotaScope(agentID string) (backendID, backendType, routing string, ok bool) {
	a, err := s.stateStore.ReadAgent(agentID)
	if err != nil {
		return "", "", "", false
	}
	spec, err := s.quotaCheckSpec(agentID)
	if err != nil {
		return "", "", "", false
	}
	return a.Backend, spec.BackendType, spec.Routing, true
}
