package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type sideChatContextRequest struct {
	CommandID   string `json:"command_id"`
	LinkVersion int64  `json:"link_version"`
	Enabled     *bool  `json:"enabled,omitempty"`
}

func decodeSideChatContextRequest(w http.ResponseWriter, r *http.Request, operation string) (sideChatContextRequest, bool) {
	var req sideChatContextRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
		!validRequestID(req.CommandID) || req.LinkVersion <= 0 || (operation == "follow") != (req.Enabled != nil) {
		writeAPIError(w, apiError(runtime.CodeValidation, "Invalid Side Chat context command."))
		return req, false
	}
	return req, true
}

func (s *Server) authorizedSideChatContext(child string) (state.SideChatLink, error) {
	link, err := s.stateStore.ReadSideChatLink(child)
	if err != nil {
		return link, err
	}
	for _, id := range []string{child, link.ParentAgentID} {
		agent, err := s.stateStore.ReadAgent(id)
		if err != nil || agent.Project != link.Project {
			return link, state.ErrNotFound
		}
	}
	return link, nil
}

func sideChatContextError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, state.ErrNotFound):
		return apiError(runtime.CodeNotFound, "Side Chat was not found.")
	case errors.Is(err, state.ErrSideChatContextChanged):
		return apiError(runtime.CodeConflict, "The Side Chat link or parent history changed. Refresh and review Follow Parent.")
	case errors.Is(err, errSideChatEvidence):
		return apiError(runtime.CodeConflict, errSideChatEvidence.Error())
	default:
		return apiError(runtime.CodeInternal, "Could not read Side Chat context.")
	}
}

func (s *Server) handleSideChatFollow(w http.ResponseWriter, r *http.Request) {
	s.handleSideChatFollowCommand(w, r, "follow")
}

func (s *Server) handleSideChatAcceptRevision(w http.ResponseWriter, r *http.Request) {
	s.handleSideChatFollowCommand(w, r, "accept-revision")
}

func (s *Server) handleSideChatFollowCommand(w http.ResponseWriter, r *http.Request, operation string) {
	req, ok := decodeSideChatContextRequest(w, r, operation)
	if !ok {
		return
	}
	link, err := s.authorizedSideChatContext(r.PathValue("id"))
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	var revision int64
	enabled := true
	payload, _ := json.Marshal(req)
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else {
		replayed, found, err := s.stateStore.ReadSideChatFollowCommand(link.ChildAgentID, req.CommandID, operation, string(payload))
		if err != nil {
			writeAPIError(w, sideChatContextError(err))
			return
		}
		if found {
			writeJSON(w, http.StatusOK, s.sideChatContextProjection(r.Context(), replayed))
			return
		}
		if !link.Active || link.LinkVersion != req.LinkVersion {
			writeAPIError(w, sideChatContextError(state.ErrSideChatContextChanged))
			return
		}
		revision, err = s.stateStore.SettledHistoryRevision(link.ParentAgentID)
		if err != nil || revision == link.ParentRevision {
			writeAPIError(w, sideChatContextError(state.ErrSideChatContextChanged))
			return
		}
		current := link
		current.ParentRevision = revision
		current.CoveredSeq = 0
		ctx, cancel := context.WithTimeout(r.Context(), sideChatScanTimeout)
		_, err = s.readSideChatParent(ctx, current, 0, state.SideChatPosition{}, false)
		cancel()
		if err != nil {
			writeAPIError(w, sideChatContextError(err))
			return
		}
	}
	after, err := s.stateStore.SetSideChatFollow(link.ChildAgentID, req.CommandID, operation, string(payload), req.LinkVersion, revision, enabled)
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	if after.LinkVersion != link.LinkVersion {
		s.publishInputRecoveryChanged(link.ChildAgentID, "")
		_, _ = s.stateMgr.Touch(link.ChildAgentID)
	}
	writeJSON(w, http.StatusOK, s.sideChatContextProjection(r.Context(), after))
}

type sideChatContextProjection struct {
	state.SideChatLink
	Position          *state.SideChatPosition `json:"context,omitempty"`
	FollowState       string                  `json:"follow_state"`
	NewerActivity     bool                    `json:"newer_activity,omitempty"`
	PendingContext    bool                    `json:"context_pending,omitempty"`
	ContinuityChanged bool                    `json:"continuity_changed,omitempty"`
	ContinuityReason  string                  `json:"continuity_reason,omitempty"`
	Suspended         bool                    `json:"suspended,omitempty"`
	CoveredAt         string                  `json:"covered_at,omitempty"`
	Reason            string                  `json:"reason,omitempty"`
	Gaps              []string                `json:"gaps,omitempty"`
}

func (s *Server) sideChatContextProjection(ctx context.Context, link state.SideChatLink) sideChatContextProjection {
	out := sideChatContextProjection{SideChatLink: link, FollowState: "off"}
	if !link.Active {
		return out
	}
	pos, err := s.stateStore.ReadSideChatPosition(link.ChildAgentID)
	if err == nil {
		out.Position = &pos
		out.CoveredAt = pos.ObservedAt
		if pos.GapFrom != 0 {
			out.Gaps = append(out.Gaps, "Some parent evidence was omitted between events "+strconv.FormatInt(pos.GapFrom, 10)+" and "+strconv.FormatInt(pos.GapThrough, 10)+".")
		}
	}
	out.PendingContext, _ = s.stateStore.HasPendingSideChatContext(link.ChildAgentID)
	continuityChanged := false
	if out.Position != nil {
		child, sessionErr := s.stateStore.ReadSession(link.ChildAgentID)
		childRevision, revisionErr := s.stateStore.SettledHistoryRevision(link.ChildAgentID)
		continuityChanged = sessionErr == nil && revisionErr == nil &&
			(child.LastSessionID != pos.NativeSession || childRevision != pos.ChildRevision)
		if continuityChanged {
			out.Position, out.CoveredAt, out.Gaps, out.CoveredSeq = nil, "", nil, 0
		}
	}
	if continuityChanged {
		out.ContinuityChanged = true
		out.ContinuityReason = "The child conversation changed. Parent context will rebuild on the next eligible turn with following enabled."
		out.Reason = out.ContinuityReason
		out.FollowState = "continuity_changed"
	}
	if !link.FollowEnabled {
		return out
	}
	if !continuityChanged {
		out.FollowState = "following"
	}
	revision, err := s.stateStore.SettledHistoryRevision(link.ParentAgentID)
	switch {
	case err != nil:
		out.FollowState = "unavailable"
		out.Reason = "Parent history is temporarily unavailable."
	case revision != link.ParentRevision:
		out.FollowState = "revision_changed"
		out.Suspended = true
		out.Reason = "The parent conversation was revised."
	default:
		ctx, cancel := context.WithTimeout(ctx, sideChatScanTimeout)
		defer cancel()
		if _, err := s.checkedSideChatPrefix(ctx, link.ParentAgentID); err != nil {
			out.FollowState = "unavailable"
			out.Reason = "Parent history is missing or incomplete. Last reliable point: event " + strconv.FormatInt(out.CoveredSeq, 10) + ". Retry after it is restored, or turn Follow Parent off."
		} else if parent, err := s.stateStore.ReadSession(link.ParentAgentID); err == nil {
			out.NewerActivity = parent.LastSeq > link.CoveredSeq
		}
	}
	return out
}
