package server

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func (s *Server) antigravityFollowUpPlan(ctx context.Context, f state.FollowUp, origin followUpOrigin, spec runtime.SidecarSpec,
	matchesOrigin, nativeHeadCurrent func() bool) *runtime.AntigravitySidecarPlan {
	chat := s.registry.Chat()
	if origin.generation != "" && spec.Selection.ExecutorIdentity == "" {
		return nil
	}
	native, fresh := chat.AntigravitySidecarBindings(spec.Selection)
	if native == "" && fresh == "" {
		return nil
	}
	plan := &runtime.AntigravitySidecarPlan{
		FreshBinding: fresh, NativeBinding: native,
		Cleanup: state.SidecarCleanup{Attempt: f.Generation.Attempt, Consumer: "follow-up", OwnerID: f.ItemID,
			BackendType: spec.Selection.BackendType, BackendID: origin.backend, ModelKey: origin.model, SourceCwd: spec.Selection.SourceCwd},
		Reserve: s.stateStore.ReserveFollowUpSidecar, RecordChild: s.stateStore.RecordSidecarAllocationChild,
		Update: s.stateStore.UpdateSidecarAllocation, VerifyChild: s.stateStore.VerifySidecarAllocation,
		Settle: func(a state.SidecarCleanup) error {
			return s.stateStore.ResolveSidecarCleanup(a.Attempt, a.Session)
		},
	}
	if native != "" && spec.Origin != nil && nativeHeadCurrent() {
		plan.SourceCut = s.antigravityFollowUpCut(ctx, f.OriginAgentID, spec.Provenance)
	}
	rt := s.followUps()
	plan.Admit = func(native bool, effect func() error) error {
		// This is the isolated transport's pre-write commit point. Mutations
		// may supersede an admitted effect, then cancel its context without
		// releasing allocation ownership. Native compare-and-fork additionally
		// checks the exact provider head after these local locks are released.
		s.lifecycleMu.Lock()
		defer s.lifecycleMu.Unlock()
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if s.lifecycleBusy[f.OriginAgentID] != nil || !matchesOrigin() || native && !nativeHeadCurrent() {
			return state.ErrFollowUpConflict
		}
		current, err := s.stateStore.ReadFollowUp(f.ItemID)
		if err != nil {
			return err
		}
		if current.Status != "open" || current.Generation.State != "running" ||
			current.Generation.Attempt != f.Generation.Attempt || current.Revision != f.Generation.ExpectedRevision {
			return state.ErrFollowUpConflict
		}
		return effect()
	}
	return plan
}

// Find the last complete root boundary in the frozen folded prefix. Local
// evidence is only an expected cut: the qualified fork must atomically match
// it against the provider's source head and prove the same cut on its child.
func (s *Server) antigravityFollowUpCut(ctx context.Context, agentID string, p runtime.SidecarProvenance) runtime.CompleteHistoryBoundary {
	var end runtime.Event
	err := transcript.ForEachFilePrefixContext(ctx, s.configStore.Home(), agentID, p.Head, transcript.ReadOptions{
		OnOversized: func(int64) error { return errors.New("incomplete native boundary evidence") },
	}, func(ev runtime.Event) error {
		if ev.Type == runtime.EvTurnEnd && ev.ActivityID == "" {
			end = ev
		}
		return nil
	})
	if err != nil || end.ForkPoint == nil {
		return runtime.CompleteHistoryBoundary{}
	}
	boundary, _ := antigravityBoundary(end, p.SessionID, end.ForkPoint.HistoryBinding)
	return boundary
}
