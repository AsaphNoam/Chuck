package quota

import (
	"context"
	"errors"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaCleanupRetry bounds how often an unresolved exact probe cleanup spawns
// another short-lived adapter process.
const quotaCleanupRetry = 10 * time.Minute

var ErrCheckSelectionRead = errors.New("read quota check selection")

// CheckStillMatches reports whether the continuation for a ready check
// would run under the exact selection that check used. A restart forgets the
// checked selection, so equivalence is then unprovable.
func (o *Owner) CheckStillMatches(q state.QuotaIntent) bool {
	spec, err := o.effects.CheckSpec(q.AgentID)
	if err != nil {
		return false
	}
	return o.checks.matches(q, spec)
}

// runQuotaCheck admits one claimed check before handing it to isolated execution.
func (o *Owner) runQuotaCheck(ctx context.Context, q state.QuotaIntent) {
	defer func() { _ = o.effects.Touch(q.AgentID) }()
	if !o.checks.reserve(q.AgentID) {
		o.deferQuotaBusy(q)
		return
	}
	spec, specErr := o.effects.CheckSpec(q.AgentID)
	if started, ok := o.AdmitCheck(q, spec, specErr); ok {
		o.checks.run(ctx, started, spec)
	} else {
		o.checks.release(q.AgentID)
	}
}

func (o *Owner) deferQuotaBusy(q state.QuotaIntent) {
	o.due.deferUnstarted(q, "busy", o.busyRetry)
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

func (o *Owner) AdmitCheck(q state.QuotaIntent, spec runtime.QuotaCheckSpec, specErr error) (state.QuotaIntent, bool) {
	keys, err := o.due.quotaAdmissionKeys(q)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			o.due.holdUnstarted(q, "owner_unavailable")
		} else {
			o.due.deferQuotaStoreFailure(q, "read quota check owner", err)
		}
		return state.QuotaIntent{}, false
	}
	release, ok := o.claimActions(keys)
	if !ok {
		// A busy deferral creates no provider check and spends no allowance.
		o.deferQuotaBusy(q)
		return state.QuotaIntent{}, false
	}
	defer release()
	unlockPolicy := o.lockAutomaticPolicy()
	defer unlockPolicy()
	cfg, err := o.effects.ReadPolicy()
	if err != nil {
		o.deferQuotaPolicyFailure(q, err)
		return state.QuotaIntent{}, false
	}
	if !cfg.Enabled {
		o.returnDisabledQuotaClaim(q)
		return state.QuotaIntent{}, false
	}
	fresh, ok := o.due.readUnstartedClaim(q, "read claimed quota check")
	if !ok || fresh.NextAction != state.QuotaActionCheck {
		return state.QuotaIntent{}, false
	}
	hold := func(reason string) (state.QuotaIntent, bool) {
		o.due.holdUnstarted(fresh, reason)
		return state.QuotaIntent{}, false
	}
	a, err := o.stateStore.ReadAgent(q.AgentID)
	deferStoreFailure := func(operation string, err error) (state.QuotaIntent, bool) {
		o.due.deferQuotaStoreFailure(fresh, operation, err)
		return state.QuotaIntent{}, false
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return deferStoreFailure("read quota check agent", err)
	}
	if err != nil || a.Archived || a.Interface != "chat" {
		return hold("archived")
	}
	if ae := o.effects.ProjectArchiveGate(a.Project, "project is archived"); ae != nil {
		if ae.Code != runtime.CodeProjectArchived {
			return deferStoreFailure("read quota check project policy", ae)
		}
		return hold("project_ineligible")
	}
	if fresh.AntigravitySelection != "" {
		// The Claude/Codex probe has no Antigravity isolation or disposal proof.
		return hold("check_unsupported")
	}
	if errors.Is(specErr, ErrCheckSelectionRead) {
		return deferStoreFailure("resolve quota check selection", specErr)
	}
	if specErr != nil || spec.BackendType != "claude-acp" && spec.BackendType != "codex-acp" {
		return hold("check_unsupported")
	}
	deferBusy := func() (state.QuotaIntent, bool) {
		o.deferQuotaBusy(fresh)
		return state.QuotaIntent{}, false
	}
	// Hold the lifecycle and archive gates only through eligibility/charging,
	// never during the isolated provider request.
	if !o.effects.ClaimLifecycle(q.AgentID) {
		return deferBusy()
	}
	defer o.effects.ReleaseLifecycle(q.AgentID)
	if ae := o.effects.AcquireAgentStart(a.Project, q.AgentID); ae != nil {
		return deferBusy()
	}
	defer o.effects.ReleaseAgentStart(a.Project, q.AgentID)
	if eligible, err := o.quotaWorkEligible(fresh, cfg.TaskBudget); err != nil {
		if errors.Is(err, state.ErrQuotaOwner) {
			return hold("owner_unavailable")
		}
		return deferStoreFailure("read quota check eligibility", err)
	} else if !eligible {
		return deferBusy()
	}
	if fresh.CheckSession != "" {
		// One exact cleanup reference at a time; the cleanup pass resolves it.
		o.due.deferUnstarted(fresh, "busy", quotaCleanupRetry)
		return state.QuotaIntent{}, false
	}
	started, eligible, err := o.stateStore.StartEligibleQuotaCheck(fresh, spec.BackendType, cfg.TaskBudget)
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
