package server

import (
	"context"
	"errors"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

var errQuotaSelectionChanged = errors.New("quota continuation selection changed or unqualified")

func (s *Server) dispatchQuotaContinuations(ctx context.Context) {
	if s.registry == nil {
		return
	}
	s.startQuotaCleanup(ctx)
	due, err := s.stateStore.DueQuotaIntentsAfter(time.Now().UTC(), s.quotaDueAfter, s.quotaDueAfterAgent, taskDispatchBatch)
	if err != nil {
		s.log.Error("read due quota continuations", "err", err)
		return
	}
	for _, q := range due {
		select {
		case s.quotaStartSlots <- struct{}{}:
		default:
			return
		}
		s.quotaDueAfter, s.quotaDueAfterAgent = *q.DueAt, q.AgentID
		claimed, ok := s.claimDueQuota(q)
		if !ok {
			<-s.quotaStartSlots
			continue
		}
		// Only admission from the schedule reads the snapshot; a deferred
		// retry (busy, store failure) re-claims every dispatch tick and must
		// not poll the provider (TS-04.R111, FS-09.R83).
		precheck := q.State == state.QuotaScheduled
		go func(q state.QuotaIntent) {
			defer func() { <-s.quotaStartSlots }()
			if precheck && s.postponeToSnapshotReset(q) {
				return
			}
			if q.NextAction == state.QuotaActionCheck {
				s.runQuotaCheck(ctx, q)
				return
			}
			s.startQuotaContinuation(ctx, q)
		}(claimed)
	}
	if len(due) < taskDispatchBatch {
		s.quotaDueAfter, s.quotaDueAfterAgent = time.Time{}, ""
	}
}

// Claims follow the indexed due order; provider/resume work uses bounded worker
// slots after this short admission, as ordinary task dispatch does.
func (s *Server) claimDueQuota(q state.QuotaIntent) (state.QuotaIntent, bool) {
	keys, err := s.quotaAdmissionKeys(q)
	if err != nil {
		s.log.Error("read quota admission owner", "err", err)
		if errors.Is(err, state.ErrNotFound) {
			if err := s.stateStore.HoldDueQuotaWithoutOwner(q); err == nil {
				_, _ = s.stateMgr.Touch(q.AgentID)
			} else if !errors.Is(err, state.ErrQuotaConflict) {
				s.log.Error("hold due quota continuation with unavailable owner", "err", err)
			}
		}
		return state.QuotaIntent{}, false
	}
	release, ok := s.claimQuotaActions(keys)
	if !ok {
		return state.QuotaIntent{}, false
	}
	defer release()
	s.quotaControlMu.Lock()
	defer s.quotaControlMu.Unlock()
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := s.configStore.ReadConfig()
	if err != nil || !cfg.AutoContinue {
		return state.QuotaIntent{}, false
	}
	if err := s.stateStore.ClaimQuota(q.AgentID, q.EpisodeID, q.Revision, mintHookToken()); err != nil {
		return state.QuotaIntent{}, false
	}
	fresh, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil {
		s.log.Error("read admitted quota continuation", "err", err)
		return state.QuotaIntent{}, false
	}
	return fresh, true
}

// deferQuotaPolicyFailure returns an unstarted claim to the due sweep with a
// visible reason when the live policy cannot be reread, rather than stranding
// it until restart (FS-01.R44, TS-10.R40/R43). Callers hold configMu.
func (s *Server) deferQuotaPolicyFailure(q state.QuotaIntent, err error) {
	s.deferQuotaStoreFailure(q, "read quota continuation policy", err)
}

// deferQuotaStoreFailure returns an unstarted claim whose read failed this pass
// to the due sweep; `claimed` is not in the due scan, so only startup would
// otherwise see it again (TS-01.R49, INV §18). A lost compare-and-swap means
// another owner already moved the intent.
func (s *Server) deferQuotaStoreFailure(q state.QuotaIntent, operation string, err error) {
	s.log.Error(operation, "err", err)
	if q.State != state.QuotaClaimed {
		return
	}
	if deferErr := s.stateStore.DeferQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "store_failure"); deferErr != nil && !errors.Is(deferErr, state.ErrQuotaConflict) {
		s.log.Error("defer quota claim after store failure", "operation", operation, "err", deferErr)
	}
	_, _ = s.stateMgr.Touch(q.AgentID)
}

func (s *Server) startQuotaContinuation(ctx context.Context, q state.QuotaIntent) {
	if q.NextAction == state.QuotaActionCheck {
		return // a check never wakes the interrupted conversation
	}
	keys, err := s.quotaAdmissionKeys(q)
	if err != nil {
		if q.State == state.QuotaClaimed && errors.Is(err, state.ErrNotFound) {
			s.log.Error("read quota admission owner", "err", err)
			if holdErr := s.stateStore.HoldQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, "owner_unavailable"); holdErr != nil && !errors.Is(holdErr, state.ErrQuotaConflict) {
				s.log.Error("hold quota continuation with unavailable owner", "err", holdErr)
			}
		} else {
			s.deferQuotaStoreFailure(q, "read quota admission owner", err)
		}
		return
	}
	release, ok := s.claimQuotaActions(keys)
	if !ok {
		if q.State == state.QuotaClaimed {
			if err := s.stateStore.DeferQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "busy"); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
				s.log.Error("defer quota continuation behind manual action", "err", err)
			}
		}
		return
	}
	defer release()
	policyLocked := false
	lockPolicy := func() {
		s.quotaControlMu.Lock()
		s.configMu.Lock()
		policyLocked = true
	}
	unlockPolicy := func() {
		if policyLocked {
			policyLocked = false
			s.configMu.Unlock()
			s.quotaControlMu.Unlock()
		}
	}
	// The live policy lock spans eligibility, claim, and the turn's durable
	// provider boundary. Disable/cancel and automatic admission have one winner.
	lockPolicy()
	defer unlockPolicy()
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		s.deferQuotaPolicyFailure(q, err)
		return
	}
	if !cfg.AutoContinue {
		return
	}
	normalizeTaskConcurrency(&cfg)
	if q.State != state.QuotaClaimed {
		token := mintHookToken()
		if err := s.stateStore.ClaimQuota(q.AgentID, q.EpisodeID, q.Revision, token); err != nil {
			return
		}
		claimed := q
		claimed.State, claimed.Revision, claimed.AttemptToken = state.QuotaClaimed, q.Revision+1, token
		q, err = s.stateStore.GetQuota(q.AgentID)
		if err != nil {
			s.deferQuotaStoreFailure(claimed, "read claimed quota", err)
			return
		}
	} else {
		fresh, err := s.stateStore.GetQuota(q.AgentID)
		if err != nil {
			s.deferQuotaStoreFailure(q, "reread claimed quota", err)
			return
		}
		if fresh.State != state.QuotaClaimed || fresh.EpisodeID != q.EpisodeID || fresh.Revision != q.Revision || fresh.AttemptToken != q.AttemptToken {
			return
		}
		q = fresh
	}
	if q.ProviderStarted || q.NextAction != state.QuotaActionContinue {
		return
	}
	defer func() { _, _ = s.stateMgr.Touch(q.AgentID) }()
	hold := func(reason string) {
		fresh, err := s.stateStore.GetQuota(q.AgentID)
		if err == nil && fresh.EpisodeID == q.EpisodeID && fresh.AttemptToken == q.AttemptToken {
			if err := s.stateStore.HoldQuota(q.AgentID, q.EpisodeID, fresh.Revision, q.AttemptToken, reason); err != nil {
				s.log.Error("hold quota continuation", "err", err)
			}
		}
	}
	deferBusy := func() {
		if err := s.stateStore.DeferQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, time.Now().UTC().Add(taskDispatchInterval), "busy"); err != nil {
			s.log.Error("defer quota continuation", "err", err)
		}
	}
	a, err := s.stateStore.ReadAgent(q.AgentID)
	if err != nil || a.Archived || a.Interface != "chat" {
		hold("archived")
		return
	}
	if ae := s.projectArchiveGate(a.Project, "project is archived"); ae != nil {
		hold("project_ineligible")
		return
	}
	if reason := s.quotaContinuationSelection(q, s.registry.Generation(q.AgentID)); reason != "" {
		hold(reason)
		return
	}
	started, passSettled, admitted := false, false, false
	var reservationGeneration string
	defer func() {
		if !started && reservationGeneration != "" {
			unlockPolicy()
			s.registry.ReconsiderQuotaChatQueue(q.AgentID, reservationGeneration)
		}
	}()
	if eligible, err := s.quotaWorkEligible(q, cfg.TaskConcurrency); err != nil {
		if errors.Is(err, state.ErrQuotaOwner) {
			hold("owner_unavailable")
		} else {
			s.log.Error("read quota continuation eligibility", "agent", q.AgentID, "err", err)
			hold("store_failure")
		}
		return
	} else if !eligible {
		deferBusy()
		return
	}
	start := func() error {
		reservationGeneration = s.registry.Generation(q.AgentID)
		kind := state.ActivationKindQuotaContinue
		selectionRefusal := func() error {
			if reason := s.quotaContinuationSelection(q, reservationGeneration); reason != "" {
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
			if err := s.stateStore.AdmitQuotaTurn(q, reservationGeneration, turn); err != nil {
				return err
			}
			admitted = true
			if s.afterQuotaAdmission != nil {
				s.afterQuotaAdmission(q.AgentID)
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
				a, err := s.beginQuotaRoomTurn(q, reservationGeneration, turn)
				if err != nil {
					return err
				}
				begun, admitted = &a, true
				if s.afterQuotaAdmission != nil {
					s.afterQuotaAdmission(q.AgentID)
				}
				return nil
			}
		}
		var err error
		started, err = s.registry.StartActivation(ctx, q.AgentID, kind, before)
		if !started {
			s.roomTurns.abandonThinkTankStart(q.AgentID, begun, err)
		}
		if errors.Is(err, errQuotaSelectionChanged) {
			return nil
		}
		return err
	}
	if _, err := s.stateStore.ReadRunning(q.AgentID); err == nil {
		if !s.claimLifecycle(q.AgentID) {
			deferBusy()
			return
		}
		defer s.releaseLifecycle(q.AgentID)
		if ae := s.acquireAgentStart(a.Project, q.AgentID); ae != nil {
			deferBusy()
			return
		}
		defer s.releaseAgentStart(a.Project, q.AgentID)
		if err := start(); err != nil {
			hold("owner_unavailable")
			return
		}
	} else if errors.Is(err, state.ErrNotFound) {
		if q.Owner.Kind == "task" {
			admitted, err := s.stateStore.AdmitQuotaTaskResume(q, cfg.TaskConcurrency)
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
			s.eventBus.Publish("task_capacity_update", nil, nil)
		}
		unlockPolicy()
		resumeCtx := ctx
		if q.AntigravitySelection != "" {
			var cancel context.CancelFunc
			resumeCtx, cancel = context.WithCancel(ctx)
			defer cancel()
			go s.watchUnstartedQuotaClaim(resumeCtx, q, cancel)
		}
		beforeResume := func(backend config.Backend) error {
			if q.AntigravitySelection == "" {
				// Use the backend captured by Resume even if the catalog
				// changed after the dispatcher's earlier check.
				if backend.Type == "antigravity-acp" {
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
			current, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || current.Revision != q.Revision || current.AttemptToken != q.AttemptToken ||
				current.EpisodeID != q.EpisodeID || current.State != state.QuotaClaimed {
				passSettled = true
				return errQuotaSelectionChanged
			}
			if backend.Type != "antigravity-acp" {
				hold("selection_unavailable")
				passSettled = true
				return errQuotaSelectionChanged
			}
			if reason := s.quotaContinuationSelection(q, ""); reason != "" {
				hold(reason)
				passSettled = true
				return errQuotaSelectionChanged
			}
			return nil
		}
		if ae := s.resumeSessionWithSelection(resumeCtx, q.AgentID, resumeOverride{}, beforeResume, func(generation string) error {
			lockPolicy()
			cfg, err := s.configStore.ReadConfig()
			if err != nil {
				s.deferQuotaPolicyFailure(q, err)
				passSettled = true
				return nil
			}
			if !cfg.AutoContinue {
				passSettled = true // disabling automatic continuation owns settlement
				if q.AntigravitySelection != "" {
					unlockPolicy()
					s.stopInvalidatedQuotaResume(q.AgentID, generation)
				}
				return nil
			}
			current, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || current.Revision != q.Revision || current.EpisodeID != q.EpisodeID ||
				current.AttemptToken != q.AttemptToken || current.State != state.QuotaClaimed {
				passSettled = true // another action changed the episode
				if q.AntigravitySelection != "" {
					unlockPolicy()
					s.stopInvalidatedQuotaResume(q.AgentID, generation)
				}
				return nil
			}
			return start()
		}, nil); ae != nil {
			if passSettled {
				return
			}
			if ae.Code == runtime.CodeConflict {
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
		if admitted {
			// The provider boundary committed but the runtime refused the turn
			// before any frame: the claim's revision moved on, so deferral can
			// no longer win, and no turn end will settle it (INV §18).
			hold("provider_start_failed")
			return
		}
		deferBusy()
	}
}

func (s *Server) stopInvalidatedQuotaResume(agentID, generation string) {
	if generation != "" {
		_ = s.stopFailedStartGeneration(agentID, generation)
	}
}

// quotaContinuationSelection is used before wake and at the original-turn
// admission boundary. Each Antigravity route needs independent evidence.
func (s *Server) quotaContinuationSelection(q state.QuotaIntent, generation string) string {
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
		if proof.Route() != want || s.antigravityQuotaSelection == nil ||
			s.antigravityQuotaSelection(q.AgentID, generation, want) != proof {
			return "selection_unavailable"
		}
		return ""
	}
	// Legacy episodes have no Antigravity proof. For stopped work, the
	// current catalog determines the provider even with a frozen contract.
	if snap, err := s.stateStore.ReadSession(q.AgentID); err == nil &&
		snap.ExecutionContract != nil && snap.ExecutionContract.BackendType == "antigravity-acp" {
		return "selection_unavailable"
	}
	if generation == "" {
		agent, err := s.stateStore.ReadAgent(q.AgentID)
		backends, catalogErr := s.resumeBackends()
		if err == nil && catalogErr == nil && backends.Backends[agent.Backend].Type == "antigravity-acp" {
			return "selection_unavailable"
		}
	} else if live, ok := s.registry.QuotaCheckSelection(q.AgentID); ok && live.BackendType == "antigravity-acp" {
		return "selection_unavailable"
	}
	// Existing Claude and Codex readiness remains bound to their check receipt.
	if q.CheckReady && !s.quotaCheckStillMatches(q) {
		return "check_unsupported"
	}
	return ""
}

// quotaWorkEligible has no owner/runtime side effects. Both check admission
// and continuation use the same current owner, capacity and busy predicates.
func (s *Server) quotaWorkEligible(q state.QuotaIntent, budget int) (bool, error) {
	if _, err := s.stateStore.ReadRunning(q.AgentID); err == nil {
		status, err := s.stateStore.ReadStatus(q.AgentID)
		if err != nil {
			return false, err
		}
		if status.State != "idle" && status.State != "error" {
			return false, nil
		}
	} else if !errors.Is(err, state.ErrNotFound) {
		return false, err
	}
	return s.stateStore.QuotaWorkEligible(q, budget)
}

func (s *Server) beginQuotaRoomTurn(q state.QuotaIntent, generation, turn string) (state.ThinkTankAttempt, error) {
	d, err := s.stateStore.ReadThinkTank(q.Owner.RoomID)
	if err != nil {
		return state.ThinkTankAttempt{}, err
	}
	a, err := s.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{
		RoomID: q.Owner.RoomID, Revision: d.Room.Revision, AgentID: q.AgentID, Turn: q.Owner.Turn,
		Generation: generation, TurnID: turn,
		QuotaContinuation: &state.ThinkTankQuotaContinuation{EpisodeID: q.EpisodeID, Revision: q.Revision,
			AttemptToken: q.AttemptToken, SourceAttemptID: q.Owner.AttemptID},
	})
	if err != nil {
		return state.ThinkTankAttempt{}, err
	}
	name, project := "", ""
	for _, m := range d.Members {
		if m.AgentID == q.AgentID {
			name, project = m.AgentName, m.Project
		}
	}
	s.roomTurns.beginThinkTankCapture(q.AgentID, a, name, project)
	return a, nil
}

// postponeToSnapshotReset is TS-04.R111's pre-check: immediately before a
// claimed continuation or check starts, a fresh snapshot that still reports an
// applicable window exhausted with a strictly later reset moves the wait there,
// charging no check and waking nothing. Any other outcome changes nothing.
func (s *Server) postponeToSnapshotReset(q state.QuotaIntent) bool {
	if q.AntigravitySelection != "" {
		// No independently qualified Antigravity snapshot reset source.
		return false
	}
	spec, err := s.quotaCheckSpec(q.AgentID)
	if err != nil {
		return false
	}
	reset := s.registry.QuotaSnapshotReset(q.AgentID, spec.ModelID, q.ObservedAt)
	if reset == nil || (q.ResetAt != nil && !reset.After(*q.ResetAt)) {
		return false
	}
	if err := s.stateStore.PostponeQuotaToSnapshotReset(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, *reset); err != nil {
		if !errors.Is(err, state.ErrQuotaConflict) {
			s.log.Error("postpone quota continuation to snapshot reset", "err", err)
		}
		return false
	}
	_, _ = s.stateMgr.Touch(q.AgentID)
	if q.Owner.Kind == "room" {
		if detail, err := s.stateStore.ReadThinkTank(q.Owner.RoomID); err == nil {
			s.publishThinkTankUpdate(detail)
		}
	}
	return true
}
