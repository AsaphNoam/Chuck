package server

import (
	"context"
	"errors"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

const antigravityHistoryBackend = "antigravity-acp"
const freshEditCleanupPending = "Chuck could not confirm cleanup of the staged Antigravity conversation. Restore the original Antigravity setup and restart Chuck to retry. Your original conversation and replacement text are kept."

type forkControl struct {
	mu         sync.Mutex
	cancel     context.CancelFunc
	done       chan struct{}
	committed  bool
	generation string
}

func (f *forkControl) publish(ctx context.Context, fn func() error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	err := fn()
	f.committed = err == nil
	return err
}

func (s *Server) interruptFork(ctx context.Context, id, generation string) (bool, *runtime.APIError) {
	s.lifecycleMu.Lock()
	ctl := s.forkControls[id]
	s.lifecycleMu.Unlock()
	if ctl == nil || generation != "" && ctl.generation != generation {
		return false, nil
	}
	ctl.mu.Lock()
	cancelled := !ctl.committed
	if cancelled {
		ctl.cancel()
	}
	ctl.mu.Unlock()
	select {
	case <-ctl.done:
		return cancelled, nil
	case <-ctx.Done():
		return cancelled, apiError(runtime.CodeTransitionInProgress, "The Antigravity fork is still settling.")
	}
}

func (s *Server) antigravityHistoryRoutes(snap state.SessionSnapshot, backend, model, generation string) *state.AntigravityHistoryRoutes {
	backends, _ := s.configStore.ReadBackends()
	be := backends.Backends[backend]
	saved := snap.RuntimeCapabilities.AntigravityHistory
	wasAntigravity := snap.ExecutionContract != nil && snap.ExecutionContract.BackendType == antigravityHistoryBackend
	if saved == nil && !wasAntigravity && be.Type != antigravityHistoryBackend {
		return nil
	}
	closed := &state.AntigravityHistoryRoutes{}
	if s.registry == nil {
		return closed
	}
	if generation != "" {
		if be.Type != antigravityHistoryBackend {
			return closed
		}
		if live, ok := s.registry.Chat().LiveAntigravityHistory(snap.AgentID, snap.LastSessionID, generation); ok {
			return live
		}
		return closed
	}
	if saved == nil || saved.Binding == "" {
		return closed
	}
	spec, ok := s.antigravityHistorySpec(snap, backend, model)
	if !ok {
		return &state.AntigravityHistoryRoutes{ResumeRequired: true}
	}
	selection := s.registry.Chat().AntigravityHistorySelection(spec)
	if selection.Binding != saved.Binding {
		return &state.AntigravityHistoryRoutes{ResumeRequired: true}
	}
	selection.HeadFork = selection.HeadFork && saved.HeadFork
	selection.HistoricalFork = selection.HistoricalFork && saved.HistoricalFork
	selection.FirstEdit = selection.FirstEdit && saved.FirstEdit
	selection.LaterEdit = selection.LaterEdit && saved.LaterEdit
	return &selection
}

// antigravityHistorySpec resolves the frozen selection without registering
// tools or starting a chat. Cleanup uses the same selection as the passive read.
func (s *Server) antigravityHistorySpec(snap state.SessionSnapshot, backend, model string) (runtime.LaunchSpec, bool) {
	backends, err := s.configStore.ReadBackends()
	be := backends.Backends[backend]
	selected, ok := be.Models[model]
	if err != nil || !ok || be.Type != antigravityHistoryBackend {
		return runtime.LaunchSpec{}, false
	}
	contract, ae := continuedContract(snap, state.Agent{Backend: backend, Model: model}, be, selected, false)
	if ae != nil {
		return runtime.LaunchSpec{}, false
	}
	env, provider, ae := providerLaunchLayer(be, selected)
	if ae != nil {
		return runtime.LaunchSpec{}, false
	}
	snap.ExecutionContract = contract
	return s.launchSpecFromSelection(startSpec{session: snap, backend: be, model: selected,
		provider: provider, providerEnv: env, resourceDir: s.projectResourceDir(snap.Project)}, nil), true
}

func antigravityBoundary(ev runtime.Event, session, binding string) (runtime.CompleteHistoryBoundary, bool) {
	fp := ev.ForkPoint
	outcome, _, _ := runtime.DecodeTurnEnd(ev)
	if fp == nil || fp.Copied || fp.History == nil || binding == "" || fp.HistoryBinding != binding ||
		outcome != runtime.TurnCompleted || !fp.History.Valid(session) {
		return runtime.CompleteHistoryBoundary{}, false
	}
	return *fp.History, true
}

func antigravityFirstEditReason(routes *state.AntigravityHistoryRoutes, end runtime.Event, messageSeq int64, session string) string {
	if !routes.FirstEdit {
		return state.AntigravityFirstEditUnavailable
	}
	fp := end.ForkPoint
	if fp == nil || fp.Copied || fp.SessionID != session || fp.HistoryBinding != routes.Binding || end.TurnStartSeq != messageSeq {
		return editReasonNoContext
	}
	return ""
}

// historyOwnerReason is the passive durable-owner gate. Admission repeats
// it under the runtime reservation before accepting any history operation.
func (s *Server) historyOwnerReason(id string) (string, error) {
	if edit, err := s.stateStore.OpenEdit(id); err == nil {
		if edit.Phase == state.EditRewinding {
			return state.EditReasonRewinding, nil
		}
		if edit.Phase == state.EditPreparing && edit.Reason != "" {
			return edit.Reason, nil
		}
		return state.EditReasonEditing, nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return "", err
	}
	if reason, err := s.editTaskOwner(id); reason != "" || err != nil {
		return reason, err
	}
	quota, err := s.stateStore.QuotaProjection(id)
	if quota.BlocksHistory() {
		return state.EditReasonQuota, err
	}
	return "", err
}

func (s *Server) editTaskOwner(id string) (string, error) {
	// Waiting and ready continuations also own the next turn.
	if _, err := s.stateStore.TaskAssignment(id); !errors.Is(err, state.ErrNotFound) {
		return state.EditReasonTask, err
	}
	return "", nil
}

func antigravityRewindEvidence(routes *state.AntigravityHistoryRoutes, session string, prior, selected runtime.Event, cursor state.TurnCursor) (runtime.AntigravityRewind, bool) {
	cut, _ := antigravityBoundary(prior, session, routes.Binding)
	uncut, _ := antigravityBoundary(selected, session, routes.Binding)
	evidence := runtime.AntigravityRewind{Binding: routes.Binding, Cut: cut, Uncut: uncut}
	return evidence, routes.LaterEdit && cursor.Rewind && cursor.SessionID == session && cursor.PromptSeq == selected.TurnStartSeq &&
		prior.Seq < cursor.PromptSeq && evidence.Valid(session)
}

func (s *Server) recoverRunningAntigravityRewind(rec state.EditTransition) {
	id := rec.AgentID
	ctx, cancel := context.WithTimeout(context.Background(), editStartTimeout)
	defer cancel()
	if err := s.reapOrphanRuntime(id); err != nil {
		s.log.Warn("reap interrupted Antigravity rewind", "agent", id, "request_id", rec.RequestID, "err", err)
		return
	}
	if ae := s.resumeSession(ctx, id, resumeOverride{}); ae != nil {
		s.log.Warn("read back interrupted Antigravity rewind", "agent", id, "request_id", rec.RequestID, "code", ae.Code)
		_ = s.stateStore.DeferRewindToResume(id, rec.RequestID)
	}
}

func (s *Server) cleanupInterruptedFreshEdit(rec state.EditTransition) bool {
	if rec.FreshCandidate == "" {
		return true
	}
	try := func() error {
		if s.registry.Owns(rec.AgentID) {
			return errors.New("Antigravity Edit candidate is still running")
		}
		snap, err := s.stateStore.ReadSession(rec.AgentID)
		if err != nil {
			return err
		}
		if snap.LastSessionID != rec.OldSession {
			return errors.New("Antigravity Edit source selection changed")
		}
		spec, ok := s.antigravityHistorySpec(snap, snap.Backend, snap.Model)
		if !ok {
			return errors.New("Antigravity Edit cleanup selection is unavailable")
		}
		return s.registry.Chat().RecoverAntigravityFirstEdit(spec, rec)
	}
	if err := try(); err != nil {
		s.log.Warn("recover Antigravity Edit candidate", "agent", rec.AgentID, "request_id", rec.RequestID, "err", err)
		if err := s.stateStore.SetEditReason(rec.AgentID, rec.RequestID, freshEditCleanupPending); err != nil {
			s.log.Error("record Antigravity Edit cleanup status", "agent", rec.AgentID, "request_id", rec.RequestID, "err", err)
		}
		return false
	}
	s.teardownAgentRegistration(rec.AgentID, "")
	return true
}

// freshEditCleanupGate runs under the lifecycle claim. A retained cleanup
// obligation keeps the source selection frozen until startup settles it.
func (s *Server) freshEditCleanupGate(id string) *runtime.APIError {
	rec, err := s.stateStore.OpenEdit(id)
	if err == nil && rec.Phase == state.EditPreparing && rec.FreshCandidate != "" {
		return apiError(runtime.CodeTransitionInProgress, freshEditCleanupPending)
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeInternal, "read edit")
	}
	return nil
}

func (s *Server) projectAntigravityHistory(out *state.AgentState, session string) {
	snap, _ := s.stateStore.ReadSession(out.AgentID)
	routes := s.antigravityHistoryRoutes(snap, out.Backend, out.Model, out.Generation)
	if routes == nil {
		return
	}
	out.RuntimeCapabilities.AntigravityHistory = routes
	out.RuntimeCapabilities.SessionRewind = routes.LaterEdit
	caps := out.RuntimeCapabilities
	yes := true
	caps.AntigravityHistory, caps.Fork = nil, &yes
	common := state.CloneAvailability(out.Interface, out.Archived, caps, session, state.CloneBusyState(out.State))
	out.Clone = common
	out.Edit = state.EditAvailability(*out, session, false)
	owner, err := s.historyOwnerReason(out.AgentID)
	if err != nil {
		s.log.Warn("read Antigravity history owner", "agent", out.AgentID, "err", err)
		owner = state.AntigravityOwnerUnavailable
	}
	historical := common
	if common.Available {
		switch {
		case owner != "":
			out.Clone = state.CloneAffordance{Reason: owner}
			historical = out.Clone
		case routes.ResumeRequired:
			out.Clone = state.CloneAffordance{Reason: state.AntigravityResumeRequired}
			historical = out.Clone
		default:
			if !routes.HeadFork {
				out.Clone = state.CloneAffordance{Reason: state.AntigravityHeadUnavailable}
			}
			if !routes.HistoricalFork {
				historical = state.CloneAffordance{Reason: state.AntigravityHistoricalUnavailable}
			}
		}
	}
	if out.Edit.Available {
		if owner != "" {
			out.Edit = state.CloneAffordance{Reason: owner}
		} else if routes.ResumeRequired {
			out.Edit = state.CloneAffordance{Reason: state.AntigravityResumeRequired}
		}
	}
	if out.Clone.Available {
		_, head, err := transcript.CloneCompletedPrefix(s.configStore.Home(), out.AgentID, 0)
		if _, ok := antigravityBoundary(head, session, routes.Binding); err != nil || !ok {
			out.Clone = state.CloneAffordance{Reason: state.AntigravityBoundaryUnavailable}
		}
	}
	out.Clone.Historical = &historical
}

func (s *Server) forkAntigravityHistory(source state.Agent, snap state.SessionSnapshot, routes *state.AntigravityHistoryRoutes, generation string,
	boundary runtime.Event, plan *runtime.ForkPlan) *runtime.APIError {
	after, err := transcript.ReadFile(s.configStore.Home(), source.AgentID, transcript.ReadOptions{SinceSeq: boundary.Seq})
	if err != nil {
		return apiError(runtime.CodeInternal, "read source head")
	}
	var next *runtime.Event
	for i := range after {
		if after[i].Type == runtime.EvTurnEnd && after[i].ActivityID == "" && after[i].Seq > boundary.Seq {
			next = &after[i]
			break
		}
	}
	historical := next != nil
	if historical {
		if !routes.HistoricalFork {
			return cloneUnavailable(state.AntigravityHistoricalUnavailable)
		}
		cursor, err := s.stateStore.ActiveTurnCursor(source.AgentID, next.TurnStartSeq)
		if errors.Is(err, state.ErrNotFound) || err == nil && (!cursor.Fork || cursor.SessionID != snap.LastSessionID) {
			return cloneUnavailable(runtime.ForkReasonNoCursor)
		}
		if err != nil {
			return apiError(runtime.CodeInternal, "read Antigravity historical fork cursor")
		}
		plan.CursorID = cursor.CursorID
	} else if !routes.HeadFork {
		return cloneUnavailable(state.AntigravityHeadUnavailable)
	}
	nativeBoundary, ok := antigravityBoundary(boundary, snap.LastSessionID, routes.Binding)
	if !ok {
		return cloneUnavailable(state.AntigravityBoundaryUnavailable)
	}
	revision, err := s.stateStore.HistoryRevision(source.AgentID)
	if err != nil {
		return apiError(runtime.CodeInternal, "read history revision")
	}
	plan.Antigravity = &runtime.AntigravityForkPlan{Binding: routes.Binding, Generation: generation, Historical: historical,
		Revision: revision, Boundary: nativeBoundary, Recheck: func() bool {
			if s.registry.Chat().OwnsWork(source.AgentID) {
				return false
			}
			current, err := s.stateStore.ReadSession(source.AgentID)
			if err != nil || current.LastSessionID != snap.LastSessionID {
				return false
			}
			running, err := s.stateStore.ReadRunning(source.AgentID)
			if err != nil && !errors.Is(err, state.ErrNotFound) || running.Generation != generation {
				return false
			}
			now, err := s.stateStore.HistoryRevision(source.AgentID)
			if err != nil || now != revision {
				return false
			}
			live := s.antigravityHistoryRoutes(current, source.Backend, source.Model, generation)
			return live != nil && live.Binding == routes.Binding && (historical && live.HistoricalFork || !historical && live.HeadFork)
		}}
	if !historical {
		plan.Antigravity.Head = nativeBoundary
	}
	return nil
}
