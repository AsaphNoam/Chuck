package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// cloneResponse is the ordinary new-session envelope plus the fork lineage
// (TS-03.R43).
type cloneResponse struct {
	sessionResponse
	HistoryHandoff    string `json:"history_handoff"`
	ForkedFromAgentID string `json:"forked_from_agent_id"`
	ForkedFromSeq     int64  `json:"forked_from_seq"`
	// ComposeText is Edit's message text for the new agent's composer, unsent
	// (TS-03.R86); absent for Clone and Fork from here.
	ComposeText string `json:"compose_text,omitempty"`
}

// handleClone implements POST /api/sessions/{id}/clone: a new agent whose
// provider conversation is a native fork of the source's at its latest
// completed turn (FS-01.R36). The request carries no provider or session id;
// every setting and the native source id come from the stored source.
func (s *Server) handleClone(w http.ResponseWriter, r *http.Request) {
	var req cloneRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid clone body"))
			return
		}
	}
	if req.ThroughSeq < 0 || req.ComposeFromSeq < 0 || req.ComposeFromSeq != 0 && req.ThroughSeq == 0 {
		writeAPIError(w, apiError(runtime.CodeValidation, "compose_from_seq requires through_seq"))
		return
	}
	resp, ae := s.cloneAgent(r.Context(), r.PathValue("id"), req)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) cloneAgent(ctx context.Context, sourceID string, req cloneRequest) (cloneResponse, *runtime.APIError) {
	source, err := s.stateStore.ReadAgent(sourceID)
	if err != nil {
		return cloneResponse{}, apiError(runtime.CodeNotFound, "no such agent: "+sourceID)
	}
	// One exclusive lifecycle claim over the source: resume, switch, stop and
	// a second clone cannot move it while its conversation point is copied.
	if !s.claimLifecycle(sourceID) {
		return cloneResponse{}, apiError(runtime.CodeTransitionInProgress, "another lifecycle change is in progress for this agent")
	}
	var ctl *forkControl
	defer func() {
		s.lifecycleMu.Lock()
		delete(s.forkControls, sourceID)
		s.releaseLifecycleLocked(sourceID)
		if ctl != nil {
			close(ctl.done)
		}
		s.lifecycleMu.Unlock()
	}()
	if ae := s.rewindingGate(sourceID); ae != nil {
		return cloneResponse{}, ae
	}

	snap, err := s.stateStore.ReadSession(sourceID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return cloneResponse{}, apiError(runtime.CodeInternal, "read source session")
	}
	running, _ := s.stateStore.ReadRunning(sourceID)
	routes := s.antigravityHistoryRoutes(snap, source.Backend, source.Model, running.Generation)
	busy := false
	if status, err := s.stateStore.ReadStatus(sourceID); err == nil {
		busy = state.CloneBusyState(status.State)
	}
	if busy && source.Interface == "chat" && !source.Archived {
		return cloneResponse{}, apiError(runtime.CodeAgentBusy, state.CloneReasonBusy)
	}
	caps := snap.RuntimeCapabilities
	if routes != nil {
		// Antigravity's point-specific decision runs after the common gates.
		yes := true
		caps.Fork, caps.AntigravityHistory = &yes, nil
	}
	if aff := state.CloneAvailability(source.Interface, source.Archived, caps, snap.LastSessionID, busy); !aff.Available {
		return cloneResponse{}, cloneUnavailable(aff.Reason)
	}
	if routes != nil {
		if s.registry == nil {
			return cloneResponse{}, cloneUnavailable(state.AntigravityHeadUnavailable)
		}
		forkCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		ctl = &forkControl{cancel: cancel, done: make(chan struct{}), generation: running.Generation}
		s.lifecycleMu.Lock()
		s.forkControls[sourceID] = ctl
		s.lifecycleMu.Unlock()
		ctx = forkCtx
		reservation := mintHookToken()
		chat := s.registry.Chat()
		if err := chat.ReserveEdit(sourceID, reservation); err != nil {
			return cloneResponse{}, apiError(runtime.CodeAgentBusy, state.CloneReasonBusy)
		}
		defer chat.ReleaseEdit(sourceID, reservation)
		if _, err := s.stateStore.TaskAssignment(sourceID); !errors.Is(err, state.ErrNotFound) {
			return cloneResponse{}, cloneUnavailable(state.EditReasonTask)
		}
		if _, err := s.stateStore.OpenEdit(sourceID); !errors.Is(err, state.ErrNotFound) {
			return cloneResponse{}, cloneUnavailable(state.EditReasonEditing)
		}
		quota, err := s.stateStore.QuotaProjection(sourceID)
		if err != nil {
			return cloneResponse{}, apiError(runtime.CodeInternal, "read source quota")
		}
		if quota != nil && (quota.ContinuationState == state.QuotaScheduled || quota.ContinuationState == "waiting" || quota.ContinuationState == "starting") {
			return cloneResponse{}, cloneUnavailable(state.EditReasonQuota)
		}
	}

	// The fork boundary is the named completed turn, or the source's latest; the
	// clone gets a durable copy of the visible transcript through it.
	prefix, boundary, err := transcript.CloneCompletedPrefix(s.configStore.Home(), sourceID, req.ThroughSeq)
	if err != nil {
		return cloneResponse{}, apiError(runtime.CodeInternal, "read source transcript")
	}
	if boundary.Seq == 0 {
		if req.ThroughSeq != 0 {
			return cloneResponse{}, cloneUnavailable(runtime.ForkReasonNotTurnBoundary)
		}
		return cloneResponse{}, cloneUnavailable(state.CloneReasonNoSession)
	}
	plan := &runtime.ForkPlan{
		SourceAgentID: sourceID, SourceSessionID: snap.LastSessionID, SourceSeq: boundary.Seq, Prefix: prefix,
		HistoryPrimer: snap.HistoryPrimer,
	}
	if routes != nil {
		if ae := s.forkAntigravityHistory(source, snap, routes, running.Generation, boundary, plan); ae != nil {
			return cloneResponse{}, ae
		}
		plan.Antigravity.Publish = ctl.publish
	}
	composeText := ""
	if req.ThroughSeq != 0 {
		// Fork from here ends only at a completed turn, by the same gate the
		// transcript's markers show (TS-03.R91).
		if target := forkTarget(boundary); !target.Plain.Available {
			return cloneResponse{}, cloneUnavailable(target.Plain.Reason)
		}
		after, err := transcript.ReadFile(s.configStore.Home(), sourceID, transcript.ReadOptions{SinceSeq: boundary.Seq})
		if err != nil {
			return cloneResponse{}, apiError(runtime.CodeInternal, "read source transcript")
		}
		if routes == nil {
			if ae := s.planTurnFork(sourceID, snap, boundary, after, plan); ae != nil {
				return cloneResponse{}, ae
			}
		}
		if req.ComposeFromSeq != 0 {
			text, ok := composeTextAfter(after, boundary.Seq, req.ComposeFromSeq)
			if !ok {
				return cloneResponse{}, cloneUnavailable(runtime.ForkReasonInjectedMessage)
			}
			composeText = text
		}
	}

	resp, ae := s.launchClaimed(ctx, launchRequest{
		Name: cloneName(source.Name), Role: source.Role, Project: source.Project, Backend: source.Backend, Model: source.Model,
		Effort: source.Effort, Fast: source.Fast, Interface: source.Interface, Group: source.Group,
	}, launchOptions{ChuckAware: &snap.ChuckAware, Source: &snap, Fork: plan})
	if ae != nil {
		return cloneResponse{}, ae
	}
	return cloneResponse{sessionResponse: resp, HistoryHandoff: "native_fork", ForkedFromAgentID: sourceID,
		ForkedFromSeq: boundary.Seq, ComposeText: composeText}, nil
}

// planTurnFork chooses how Fork from here ends at a completed turn
// (TS-04.R128): the latest turn forks plainly, an earlier one at the next
// turn's standard cursor, and a turn recorded before cursors at its R110 fork
// point when that point's identity gate accepts it. The fork's replay must
// still end at the boundary's recorded reply.
func (s *Server) planTurnFork(sourceID string, snap state.SessionSnapshot, boundary runtime.Event, after []runtime.Event, plan *runtime.ForkPlan) *runtime.APIError {
	next, ok := nextRootPrompt(after, boundary.Seq)
	if !ok {
		return nil
	}
	cursor, err := s.stateStore.ActiveTurnCursor(sourceID, next.Seq)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeInternal, "read conversation point")
	}
	if err == nil && cursor.Fork && cursor.SessionID == snap.LastSessionID {
		if target := forkTarget(boundary); !target.Cursor.Available {
			return cloneUnavailable(target.Cursor.Reason)
		}
		plan.ForkPoint, plan.CursorID, plan.SourceSessionID = boundary.ForkPoint, cursor.CursorID, snap.LastSessionID
		return nil
	}
	if aff := forkAffordance(boundary, s.forkSessionsFor(sourceID, snap.LastSessionID)); !aff.Available {
		reason := aff.Reason
		if reason == runtime.ForkReasonNoForkPoint || reason == runtime.ForkReasonUnverifiedAdapter {
			reason = runtime.ForkReasonNoCursor
		}
		return cloneUnavailable(reason)
	}
	plan.ForkPoint = boundary.ForkPoint
	plan.SourceSessionID = forkSource(boundary.ForkPoint, snap.LastSessionID)
	return nil
}

// cloneName names a clone after its source, shortening the source name so the
// result stays within the display-name limit; an unnamed source gets the
// curated suggestion (FS-01.R39).
func cloneName(source string) string {
	const suffix = " Copy"
	source = strings.TrimSpace(source)
	if source == "" {
		return ""
	}
	return strutil.ClipRunes(source, maxAgentNameRunes-utf8.RuneCountInString(suffix)) + suffix
}

func cloneUnavailable(reason string) *runtime.APIError {
	code := runtime.CodeCloneUnavailable
	if reason == state.CloneReasonForkUnknown {
		code = runtime.CodeForkSupportUnknown
	}
	ae := apiError(code, reason)
	ae.Details = map[string]any{"reason": reason}
	return ae
}
