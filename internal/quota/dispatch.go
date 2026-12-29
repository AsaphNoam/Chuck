package quota

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

var errQuotaSelectionChanged = errors.New("quota continuation selection changed or unqualified")

func (o *Owner) Dispatch(ctx context.Context) {
	if o.effects.Generation == nil {
		return
	}
	o.checks.startCleanup(ctx)
	o.due.retryUnstarted(ctx)
	o.due.dispatchDueQuota(ctx, func(ctx context.Context, q state.QuotaIntent, precheck bool) {
		if precheck && o.postponeToSnapshotReset(q) {
			return
		}
		if q.NextAction == state.QuotaActionCheck {
			o.runQuotaCheck(ctx, q)
			return
		}
		o.StartContinuation(ctx, q)
	})
}

// deferQuotaPolicyFailure returns an unstarted claim to the due sweep with a
// visible reason when the live policy cannot be reread, rather than stranding
// it until restart (FS-01.R44, TS-10.R40/R43). Callers hold configMu.
func (o *Owner) deferQuotaPolicyFailure(q state.QuotaIntent, err error) {
	o.due.deferQuotaStoreFailure(q, "read automatic quota policy", err)
}

// returnDisabledQuotaClaim settles a claim the disabled policy stopped. Disabling
// cancels it in the same critical section, so this matters only when that
// cancellation failed: the row returns to the due sweep, where saving the
// setting again can cancel it or enabling can use it. Callers hold configMu.
func (o *Owner) returnDisabledQuotaClaim(q state.QuotaIntent) {
	if q.State == state.QuotaClaimed {
		o.deferQuotaBusy(q)
	}
}

func (o *Owner) StartContinuation(ctx context.Context, q state.QuotaIntent) {
	if q.NextAction == state.QuotaActionCheck {
		return // a check never wakes the interrupted conversation
	}
	keys, err := o.due.quotaAdmissionKeys(q)
	if err != nil {
		if q.State == state.QuotaClaimed && errors.Is(err, state.ErrNotFound) {
			o.log.Error("read quota admission owner", "err", err)
			o.due.holdUnstarted(q, "owner_unavailable")
		} else {
			o.due.deferQuotaStoreFailure(q, "read quota admission owner", err)
		}
		return
	}
	release, ok := o.claimActions(keys)
	if !ok {
		if q.State == state.QuotaClaimed {
			o.deferQuotaBusy(q)
		}
		return
	}
	defer release()
	var releasePolicy func()
	lockPolicy := func() {
		releasePolicy = o.lockAutomaticPolicy()
	}
	unlockPolicy := func() {
		if releasePolicy != nil {
			releasePolicy()
			releasePolicy = nil
		}
	}
	// The live policy lock spans eligibility, claim, and the turn's durable
	// provider boundary. Disable/cancel and automatic admission have one winner.
	lockPolicy()
	defer unlockPolicy()
	cfg, err := o.effects.ReadPolicy()
	if err != nil {
		o.deferQuotaPolicyFailure(q, err)
		return
	}
	if !cfg.Enabled {
		o.returnDisabledQuotaClaim(q)
		return
	}
	if q.State != state.QuotaClaimed {
		q, ok = o.due.claimQuota(q)
	} else {
		q, ok = o.due.readUnstartedClaim(q, "reread claimed quota continuation")
	}
	if !ok || q.NextAction != state.QuotaActionContinue {
		return
	}
	defer func() { _ = o.effects.Touch(q.AgentID) }()
	var reservationGeneration, admittedTurn string
	hold := func(reason string) {
		if admittedTurn != "" {
			o.continuation.recordRefusedStart(q, reservationGeneration, admittedTurn, reason)
			return
		}
		o.due.holdUnstarted(q, reason)
	}
	deferBusy := func() { o.deferQuotaBusy(q) }
	a, err := o.stateStore.ReadAgent(q.AgentID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		o.due.deferQuotaStoreFailure(q, "read quota continuation agent", err)
		return
	}
	if err != nil || a.Archived || a.Interface != "chat" {
		hold("archived")
		return
	}
	if ae := o.effects.ProjectArchiveGate(a.Project, "project is archived"); ae != nil {
		hold("project_ineligible")
		return
	}
	if reason := o.quotaContinuationSelection(q, o.effects.Generation(q.AgentID)); reason != "" {
		hold(reason)
		return
	}
	if o.checks.owns(q.AgentID) || q.CheckSession != "" {
		o.deferQuotaBusy(q)
		return
	}
	started, passSettled := false, false
	defer func() {
		if !started && reservationGeneration != "" {
			unlockPolicy()
			o.effects.ReconsiderChatQueue(q.AgentID, reservationGeneration)
		}
	}()
	if eligible, err := o.quotaWorkEligible(q, cfg.TaskBudget); err != nil {
		if errors.Is(err, state.ErrQuotaOwner) {
			hold("owner_unavailable")
		} else {
			o.log.Error("read quota continuation eligibility", "agent", q.AgentID, "err", err)
			hold("store_failure")
		}
		return
	} else if !eligible {
		deferBusy()
		return
	}
	start := func() error {
		reservationGeneration = o.effects.Generation(q.AgentID)
		kind := state.ActivationKindQuotaContinue
		selectionRefusal := func() error {
			if reason := o.quotaContinuationSelection(q, reservationGeneration); reason != "" {
				hold(reason)
				passSettled = true
				return errQuotaSelectionChanged
			}
			return nil
		}
		before := func(turn string) error {
			if err := selectionRefusal(); err != nil {
				return err
			}
			if err := o.stateStore.AdmitQuotaTurn(q, reservationGeneration, turn); err != nil {
				return err
			}
			admittedTurn = turn
			if o.effects.AfterAdmission != nil {
				o.effects.AfterAdmission(q.AgentID)
			}
			return nil
		}
		if q.Owner.Kind == "room" {
			kind = state.ActivationKindQuotaThinkTank
		}
		var begun *state.ThinkTankAttempt
		if q.Owner.Kind == "room" {
			before = func(turn string) error {
				if err := selectionRefusal(); err != nil {
					return err
				}
				a, err := o.beginQuotaRoomTurn(q, reservationGeneration, turn)
				if err != nil {
					return err
				}
				begun, admittedTurn = &a, turn
				if o.effects.AfterAdmission != nil {
					o.effects.AfterAdmission(q.AgentID)
				}
				return nil
			}
		}
		var err error
		started, err = o.effects.StartActivation(ctx, q.AgentID, kind, before)
		if !started {
			o.effects.AbandonRoomStart(q.AgentID, begun, err)
		}
		if errors.Is(err, errQuotaSelectionChanged) {
			return nil
		}
		return err
	}
	if _, err := o.stateStore.ReadRunning(q.AgentID); err == nil {
		if !o.effects.ClaimLifecycle(q.AgentID) {
			deferBusy()
			return
		}
		defer o.effects.ReleaseLifecycle(q.AgentID)
		if ae := o.effects.AcquireAgentStart(a.Project, q.AgentID); ae != nil {
			deferBusy()
			return
		}
		defer o.effects.ReleaseAgentStart(a.Project, q.AgentID)
		if err := start(); err != nil {
			hold("owner_unavailable")
			return
		}
	} else if errors.Is(err, state.ErrNotFound) {
		if q.Owner.Kind == "task" {
			admitted, err := o.stateStore.AdmitQuotaTaskResume(q, cfg.TaskBudget)
			if err != nil {
				if errors.Is(err, state.ErrQuotaOwner) {
					hold("owner_unavailable")
				} else {
					hold("store_failure")
				}
				return
			}
			if !admitted {
				deferBusy()
				return
			}
			// The committed claim can take the last runtime slot before Resume
			// knows whether a process starts, so open Tasks views refetch now
			// (FS-16.R42, TS-10.R11).
			o.effects.PublishTaskCapacity()
		}
		unlockPolicy()
		resumeCtx := ctx
		if q.AntigravitySelection != "" {
			var cancel context.CancelFunc
			resumeCtx, cancel = context.WithCancel(ctx)
			defer cancel()
			go watchUnstartedQuotaClaim(resumeCtx, o.stateStore, q, cancel)
		}
		beforeResume := func(backendType string) error {
			if q.AntigravitySelection == "" {
				// Use the backend captured by Resume even if the catalog
				// changed after the dispatcher's earlier check.
				if backendType == "antigravity-acp" {
					lockPolicy()
					defer unlockPolicy()
					hold("selection_unavailable")
					passSettled = true
					return errQuotaSelectionChanged
				}
				return nil
			}
			lockPolicy()
			defer unlockPolicy()
			current, err := o.stateStore.GetQuota(q.AgentID)
			if err != nil && !errors.Is(err, state.ErrNotFound) {
				o.due.deferQuotaStoreFailure(q, "reread quota claim before resume", err)
			}
			if err != nil || current.Revision != q.Revision || current.AttemptToken != q.AttemptToken ||
				current.EpisodeID != q.EpisodeID || current.State != state.QuotaClaimed {
				passSettled = true
				return errQuotaSelectionChanged
			}
			if backendType != "antigravity-acp" {
				hold("selection_unavailable")
				passSettled = true
				return errQuotaSelectionChanged
			}
			if reason := o.quotaContinuationSelection(q, ""); reason != "" {
				hold(reason)
				passSettled = true
				return errQuotaSelectionChanged
			}
			return nil
		}
		if ae := o.effects.Resume(resumeCtx, q.AgentID, beforeResume, func(generation string) error {
			lockPolicy()
			cfg, err := o.effects.ReadPolicy()
			if err != nil {
				o.deferQuotaPolicyFailure(q, err)
				passSettled = true
				return nil
			}
			if !cfg.Enabled {
				passSettled = true
				o.returnDisabledQuotaClaim(q)
				if q.AntigravitySelection != "" {
					unlockPolicy()
					o.stopInvalidatedQuotaResume(q.AgentID, generation)
				}
				return nil
			}
			current, err := o.stateStore.GetQuota(q.AgentID)
			if err != nil && !errors.Is(err, state.ErrNotFound) {
				o.due.deferQuotaStoreFailure(q, "reread quota claim after resume", err)
			}
			if err != nil || current.Revision != q.Revision || current.EpisodeID != q.EpisodeID ||
				current.AttemptToken != q.AttemptToken || current.State != state.QuotaClaimed {
				passSettled = true // another action changed the episode
				if q.AntigravitySelection != "" {
					unlockPolicy()
					o.stopInvalidatedQuotaResume(q.AgentID, generation)
				}
				return nil
			}
			return start()
		}); ae != nil {
			if passSettled {
				return
			}
			if ae.Code == runtime.CodeConflict && admittedTurn == "" {
				deferBusy()
			} else {
				hold("provider_start_failed")
			}
			return
		}
	} else {
		hold("store_failure")
		return
	}
	if !started && !passSettled {
		if admittedTurn != "" {
			// The provider boundary committed but the runtime refused the turn
			// before any frame: the claim's revision moved on, so deferral can
			// no longer win, and no turn end will settle it (INV §18).
			hold("provider_start_failed")
			return
		}
		deferBusy()
	}
}

func (o *Owner) stopInvalidatedQuotaResume(agentID, generation string) {
	if generation != "" {
		_ = o.effects.StopFailedResume(agentID, generation)
	}
}

// quotaContinuationSelection is used before wake and at the original-turn
// admission boundary. Each Antigravity route needs independent evidence.
func (o *Owner) quotaContinuationSelection(q state.QuotaIntent, generation string) string {
	if proof := q.AntigravitySelection; proof != "" {
		want := state.AntigravityQuotaKnownReset
		if q.CheckReady {
			want = state.AntigravityQuotaIsolatedCheck
			if q.CheckSession != "" || q.ChecksStarted == 0 {
				return "check_cleanup_failed"
			}
			if q.AntigravityCheckedSelection != proof {
				return "selection_unavailable"
			}
		}
		if proof.Route() != want || o.effects.CurrentSelection == nil ||
			o.effects.CurrentSelection(q.AgentID, generation, want) != proof {
			return "selection_unavailable"
		}
		return ""
	}
	// Legacy episodes have no Antigravity proof. For stopped work, the
	// current catalog determines the provider even with a frozen contract.
	if snap, err := o.stateStore.ReadSession(q.AgentID); err == nil &&
		snap.ExecutionContract != nil && snap.ExecutionContract.BackendType == "antigravity-acp" {
		return "selection_unavailable"
	}
	if generation == "" {
		agent, err := o.stateStore.ReadAgent(q.AgentID)
		backendType, catalogErr := o.effects.ResumeBackendType(agent.Backend)
		if err == nil && catalogErr == nil && backendType == "antigravity-acp" {
			return "selection_unavailable"
		}
	} else if live, ok := o.effects.LiveCheckSelection(q.AgentID); ok && live.BackendType == "antigravity-acp" {
		return "selection_unavailable"
	}
	// Existing Claude and Codex readiness remains bound to their check receipt.
	if q.CheckReady && !o.CheckStillMatches(q) {
		return "check_unsupported"
	}
	return ""
}

// quotaWorkEligible has no owner/runtime side effects. Both check admission
// and continuation use the same current owner, capacity and busy predicates.
func (o *Owner) quotaWorkEligible(q state.QuotaIntent, budget int) (bool, error) {
	if _, err := o.stateStore.ReadRunning(q.AgentID); err == nil {
		status, err := o.stateStore.ReadStatus(q.AgentID)
		if err != nil {
			return false, err
		}
		if status.State != "idle" && status.State != "error" {
			return false, nil
		}
	} else if !errors.Is(err, state.ErrNotFound) {
		return false, err
	}
	return o.stateStore.QuotaWorkEligible(q, budget)
}

func (o *Owner) beginQuotaRoomTurn(q state.QuotaIntent, generation, turn string) (state.ThinkTankAttempt, error) {
	d, err := o.stateStore.ReadThinkTank(q.Owner.RoomID)
	if err != nil {
		return state.ThinkTankAttempt{}, err
	}
	return o.effects.BeginRoomTurn(d, state.ThinkTankBegin{
		RoomID: q.Owner.RoomID, Revision: d.Room.Revision, AgentID: q.AgentID, Turn: q.Owner.Turn,
		Generation: generation, TurnID: turn,
		QuotaContinuation: &state.ThinkTankQuotaContinuation{EpisodeID: q.EpisodeID, Revision: q.Revision,
			AttemptToken: q.AttemptToken, SourceAttemptID: q.Owner.AttemptID},
	})
}

// postponeToSnapshotReset is TS-04.R111's pre-check: immediately before a
// claimed continuation or check starts, a fresh snapshot that still reports an
// applicable window exhausted with a strictly later reset moves the wait there,
// charging no check and waking nothing. Any other outcome changes nothing.
func (o *Owner) postponeToSnapshotReset(q state.QuotaIntent) bool {
	if q.AntigravitySelection != "" {
		// No independently qualified Antigravity snapshot reset source.
		return false
	}
	spec, err := o.effects.CheckSpec(q.AgentID)
	if err != nil {
		return false
	}
	reset := o.effects.SnapshotReset(q.AgentID, spec.ModelID, q.ObservedAt)
	if reset == nil || (q.ResetAt != nil && !reset.After(*q.ResetAt)) {
		return false
	}
	if err := o.stateStore.PostponeQuotaToSnapshotReset(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, *reset); err != nil {
		if !errors.Is(err, state.ErrQuotaConflict) {
			o.log.Error("postpone quota continuation to snapshot reset", "err", err)
		}
		return false
	}
	_ = o.effects.Touch(q.AgentID)
	if q.Owner.Kind == "room" {
		if detail, err := o.stateStore.ReadThinkTank(q.Owner.RoomID); err == nil {
			o.effects.PublishRoom(detail)
		}
	}
	return true
}
