package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaCleanupRetry bounds how often an unresolved exact probe cleanup spawns
// another short-lived adapter process.
const quotaCleanupRetry = 10 * time.Minute

var errQuotaCheckSelectionRead = errors.New("read quota check selection")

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
			err = fmt.Errorf("%w: %w", errQuotaCheckSelectionRead, err)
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
		return runtime.QuotaCheckSpec{}, fmt.Errorf("%w: %w", errQuotaCheckSelectionRead, err)
	}
	snap, err := s.stateStore.ReadSession(agentID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			err = fmt.Errorf("%w: %w", errQuotaCheckSelectionRead, err)
		}
		return runtime.QuotaCheckSpec{}, err
	}
	backends, err := s.resumeBackends()
	if err != nil {
		return runtime.QuotaCheckSpec{}, fmt.Errorf("%w: %w", errQuotaCheckSelectionRead, err)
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
		AntigravityBundleDigest: provider.Digest,
		Env:                     env, SourceCwd: snap.Cwd, Routing: runtime.QuotaCheckRouting(be.Type, env, snap.Cwd)}, nil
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

// quotaSelectionKey fingerprints a check selection so a later continuation
// can prove it still targets the quota that was checked.
func quotaSelectionKey(spec runtime.QuotaCheckSpec) string {
	env := append([]string(nil), spec.Env...)
	sort.Strings(env)
	h := sha256.New()
	for _, part := range append([]string{spec.BackendType, spec.ModelID, spec.Effort, strconv.FormatBool(spec.Fast), spec.SourceCwd, spec.Routing}, env...) {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// quotaCheckStillMatches reports whether the continuation for a ready check
// would run under the exact selection that check used. A restart forgets the
// checked selection, so equivalence is then unprovable.
func (s *Server) quotaCheckStillMatches(q state.QuotaIntent) bool {
	spec, err := s.quotaCheckSpec(q.AgentID)
	if err != nil {
		return false
	}
	return s.quotaCheckSettlement.matches(q, spec)
}

// runQuotaCheck admits one claimed check before handing it to isolated execution.
func (s *Server) runQuotaCheck(ctx context.Context, q state.QuotaIntent) {
	defer func() { _, _ = s.stateMgr.Touch(q.AgentID) }()
	if !s.quotaCheckSettlement.reserve(q.AgentID) {
		s.deferQuotaBusy(q)
		return
	}
	spec, specErr := s.quotaCheckSpec(q.AgentID)
	if started, ok := s.admitQuotaCheck(q, spec, specErr); ok {
		s.quotaCheckSettlement.run(ctx, started, spec)
	} else {
		s.quotaCheckSettlement.release(q.AgentID)
	}
}

func (s *Server) deferQuotaBusy(q state.QuotaIntent) {
	if err := s.stateStore.DeferQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "busy"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
		s.log.Error("defer quota behind pending check", "agent", q.AgentID, "err", err)
	}
}

func watchUnstartedQuotaClaim(ctx context.Context, store *state.Store, q state.QuotaIntent, cancel context.CancelFunc) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			fresh, err := store.GetQuota(q.AgentID)
			if errors.Is(err, state.ErrNotFound) || err == nil &&
				(fresh.State != state.QuotaClaimed || fresh.EpisodeID != q.EpisodeID || fresh.AttemptToken != q.AttemptToken) {
				cancel()
				return
			}
			if err == nil && fresh.ProviderStarted {
				return
			}
		}
	}
}

func (s *Server) admitQuotaCheck(q state.QuotaIntent, spec runtime.QuotaCheckSpec, specErr error) (state.QuotaIntent, bool) {
	keys, err := s.quotaDue.quotaAdmissionKeys(q)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			if err := s.stateStore.HoldQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, "owner_unavailable"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
				s.log.Error("hold quota check with unavailable owner", "err", err)
			}
		} else {
			s.quotaDue.deferQuotaStoreFailure(q, "read quota check owner", err)
		}
		return state.QuotaIntent{}, false
	}
	release, ok := s.claimQuotaActions(keys)
	if !ok {
		// A busy deferral creates no provider check and spends no allowance.
		if err := s.stateStore.DeferQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "busy"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			s.log.Error("defer quota check behind manual action", "err", err)
		}
		return state.QuotaIntent{}, false
	}
	defer release()
	s.quotaControlMu.Lock()
	defer s.quotaControlMu.Unlock()
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		s.deferQuotaPolicyFailure(q, err)
		return state.QuotaIntent{}, false
	}
	if !cfg.AutoContinue {
		return state.QuotaIntent{}, false
	}
	normalizeTaskConcurrency(&cfg)
	fresh, ok := s.quotaDue.readUnstartedClaim(q, "read claimed quota check")
	if !ok || fresh.NextAction != state.QuotaActionCheck {
		return state.QuotaIntent{}, false
	}
	hold := func(reason string) (state.QuotaIntent, bool) {
		if err := s.stateStore.HoldQuota(fresh.AgentID, fresh.EpisodeID, fresh.Revision, fresh.AttemptToken, reason); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			s.log.Error("hold quota check", "err", err)
		}
		return state.QuotaIntent{}, false
	}
	a, err := s.stateStore.ReadAgent(q.AgentID)
	deferStoreFailure := func(operation string, err error) (state.QuotaIntent, bool) {
		s.quotaDue.deferQuotaStoreFailure(fresh, operation, err)
		return state.QuotaIntent{}, false
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return deferStoreFailure("read quota check agent", err)
	}
	if err != nil || a.Archived || a.Interface != "chat" {
		return hold("archived")
	}
	if ae := s.projectArchiveGate(a.Project, "project is archived"); ae != nil {
		if ae.Code != runtime.CodeProjectArchived {
			return deferStoreFailure("read quota check project policy", ae)
		}
		return hold("project_ineligible")
	}
	if fresh.AntigravitySelection != "" {
		// The Claude/Codex probe has no Antigravity isolation or disposal proof.
		return hold("check_unsupported")
	}
	if errors.Is(specErr, errQuotaCheckSelectionRead) {
		return deferStoreFailure("resolve quota check selection", specErr)
	}
	if specErr != nil || spec.BackendType != "claude-acp" && spec.BackendType != "codex-acp" {
		return hold("check_unsupported")
	}
	deferBusy := func() (state.QuotaIntent, bool) {
		if err := s.stateStore.DeferQuota(fresh.AgentID, fresh.EpisodeID, fresh.Revision, fresh.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "busy"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			s.log.Error("defer ineligible quota check", "err", err)
		}
		return state.QuotaIntent{}, false
	}
	// Hold the lifecycle and archive gates only through eligibility/charging,
	// never during the isolated provider request.
	if !s.claimLifecycle(q.AgentID) {
		return deferBusy()
	}
	defer s.releaseLifecycle(q.AgentID)
	if ae := s.acquireAgentStart(a.Project, q.AgentID); ae != nil {
		return deferBusy()
	}
	defer s.releaseAgentStart(a.Project, q.AgentID)
	if eligible, err := s.quotaWorkEligible(fresh, cfg.TaskConcurrency); err != nil {
		if errors.Is(err, state.ErrQuotaOwner) {
			return hold("owner_unavailable")
		}
		return deferStoreFailure("read quota check eligibility", err)
	} else if !eligible {
		return deferBusy()
	}
	if fresh.CheckSession != "" {
		// One exact cleanup reference at a time; the cleanup pass resolves it.
		if err := s.stateStore.DeferQuota(fresh.AgentID, fresh.EpisodeID, fresh.Revision, fresh.AttemptToken, time.Now().UTC().Add(quotaCleanupRetry), "busy"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			s.log.Error("defer quota check behind cleanup", "err", err)
		}
		return state.QuotaIntent{}, false
	}
	started, eligible, err := s.stateStore.StartEligibleQuotaCheck(fresh, spec.BackendType, cfg.TaskConcurrency)
	if err != nil {
		if errors.Is(err, state.ErrQuotaOwner) {
			return hold("owner_unavailable")
		}
		if !errors.Is(err, state.ErrQuotaConflict) {
			return deferStoreFailure("admit quota check", err)
		}
		return state.QuotaIntent{}, false
	} else if !eligible {
		return deferBusy()
	}
	return started, true
}
