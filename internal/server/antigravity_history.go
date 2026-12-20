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
	if be.Type != antigravityHistoryBackend || s.registry == nil {
		return closed
	}
	if generation != "" {
		if live, ok := s.registry.Chat().LiveAntigravityHistory(snap.AgentID, snap.LastSessionID, generation); ok {
			return live
		}
		return closed
	}
	if saved == nil || saved.Binding == "" {
		return closed
	}
	selected, ok := be.Models[model]
	if !ok {
		return closed
	}
	contract, ae := continuedContract(snap, state.Agent{Backend: backend, Model: model}, be, selected, false)
	if ae != nil {
		return closed
	}
	env, provider, ae := providerLaunchLayer(be, selected)
	if ae != nil {
		return closed
	}
	snap.ExecutionContract = contract
	spec := s.launchSpecFromSelection(startSpec{session: snap, backend: be, model: selected,
		provider: provider, providerEnv: env, resourceDir: s.projectResourceDir(snap.Project)}, nil)
	selection := s.registry.Chat().AntigravityHistorySelection(spec)
	if selection.Binding != saved.Binding {
		return closed
	}
	selection.HeadFork = selection.HeadFork && saved.HeadFork
	selection.HistoricalFork = selection.HistoricalFork && saved.HistoricalFork
	selection.FirstEdit = selection.FirstEdit && saved.FirstEdit
	selection.LaterEdit = selection.LaterEdit && saved.LaterEdit
	return &selection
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

func (s *Server) projectAntigravityHistory(out *state.AgentState, session string) {
	snap, _ := s.stateStore.ReadSession(out.AgentID)
	routes := s.antigravityHistoryRoutes(snap, out.Backend, out.Model, out.Generation)
	if routes == nil {
		return
	}
	out.RuntimeCapabilities.AntigravityHistory = routes
	out.RuntimeCapabilities.SessionRewind = routes.LaterEdit
	out.Clone = state.CloneAvailability(out.Interface, out.Archived, out.RuntimeCapabilities, session, state.CloneBusyState(out.State))
	out.Edit = state.EditAvailability(*out, session, out.EditOperation != nil)
	historical := state.CloneAffordance{Reason: state.AntigravityHistoricalUnavailable}
	if routes.HistoricalFork {
		caps := out.RuntimeCapabilities
		yes := true
		caps.AntigravityHistory, caps.Fork = nil, &yes
		historical = state.CloneAvailability(out.Interface, out.Archived, caps, session, state.CloneBusyState(out.State))
	}
	if out.EditOperation != nil {
		out.Clone = state.CloneAffordance{Reason: state.EditReasonEditing}
		historical = out.Clone
		out.Clone.Historical = &historical
		return
	}
	out.Clone.Historical = &historical
	if out.Clone.Available {
		_, head, err := transcript.CloneCompletedPrefix(s.configStore.Home(), out.AgentID, 0)
		if _, ok := antigravityBoundary(head, session, routes.Binding); err != nil || !ok {
			out.Clone = state.CloneAffordance{Reason: state.AntigravityBoundaryUnavailable}
		}
	}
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
