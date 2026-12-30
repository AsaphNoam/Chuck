package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) handleSideChatPromote(w http.ResponseWriter, r *http.Request) {
	var request struct {
		CommandID   string `json:"command_id"`
		LinkVersion int64  `json:"link_version"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF ||
		!validRequestID(request.CommandID) || request.LinkVersion <= 0 {
		writeAPIError(w, apiError(runtime.CodeValidation, "command_id and link_version are required"))
		return
	}
	id := r.PathValue("id")
	link, err := s.stateStore.SideChatPromotion(id, request.CommandID, request.LinkVersion)
	if err == nil {
		writeJSON(w, http.StatusOK, s.sideChatContextProjection(r.Context(), link))
		return
	}
	if !errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, sideChatPromotionError(err))
		return
	}
	link, err = s.stateStore.ReadSideChatLink(id)
	if err != nil {
		writeAPIError(w, sideChatPromotionError(err))
		return
	}
	parent, project := link.ParentAgentID, link.Project
	release, ok := s.claimSideChatLifecycle([]string{id, parent})
	if !ok {
		writeAPIError(w, apiError(runtime.CodeConflict, "a lifecycle transition is already in progress"))
		return
	}
	defer release()
	if ae := s.acquireProjectStart(project); ae != nil {
		writeAPIError(w, ae)
		return
	}
	defer s.releaseProjectStart(project)
	link, err = s.stateStore.PromoteSideChat(id, parent, request.CommandID, request.LinkVersion)
	if err != nil {
		writeAPIError(w, sideChatPromotionError(err))
		return
	}
	_, _ = s.stateMgr.Touch(parent)
	_, _ = s.stateMgr.Touch(id)
	writeJSON(w, http.StatusOK, s.sideChatContextProjection(r.Context(), link))
}

func sideChatPromotionError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, state.ErrNotFound):
		return apiError(runtime.CodeNotFound, "Side Chat was not found")
	case errors.Is(err, state.ErrSideChatConflict), errors.Is(err, state.ErrSideChatContextChanged):
		return apiError(runtime.CodeConflict, "Side Chat selection or command changed. Refresh and try again.")
	default:
		return apiError(runtime.CodeInternal, "cannot promote Side Chat")
	}
}

func (s *Server) claimSideChatLifecycle(ids []string) (func(), bool) {
	ids = slices.Clone(ids)
	sort.Strings(ids)
	ids = slices.Compact(ids)
	claimed := 0
	release := func() {
		for i := claimed - 1; i >= 0; i-- {
			s.releaseLifecycle(ids[i])
		}
	}
	for _, id := range ids {
		if !s.claimLifecycle(id) {
			release()
			return nil, false
		}
		claimed++
	}
	return release, true
}

func (s *Server) sideChatTerminalGate(id string) *runtime.APIError {
	parent, err := s.stateStore.SideChatParentID(id)
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot check Side Chat membership")
	}
	children, err := s.stateStore.SideChatChildIDs(id, false)
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot check Side Chat membership")
	}
	if parent != "" {
		children = []string{id}
	}
	if len(children) == 0 {
		return nil
	}
	ae := apiError(runtime.CodeConflict, "Promote the linked Side Chats before switching to Terminal.")
	ae.Details = map[string]any{"child_agent_ids": children}
	return ae
}

func (s *Server) sideChatParentArchiveGate(id string) *runtime.APIError {
	children, err := s.stateStore.SideChatChildIDs(id, true)
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot check Side Chat membership")
	}
	if len(children) == 0 {
		return nil
	}
	ae := apiError(runtime.CodeConflict, "Archive or promote the active Side Chats before archiving their parent.")
	ae.Details = map[string]any{"child_agent_ids": children}
	return ae
}

// Links are one level deep. Preserve the existing order within each tier.
func (s *Server) sideChatArchiveOrder(ids []string) ([]string, bool, error) {
	children := make([]string, 0)
	others := make([]string, 0, len(ids))
	for _, id := range ids {
		parent, err := s.stateStore.SideChatParentID(id)
		if err != nil {
			return nil, false, err
		}
		if parent == "" {
			others = append(others, id)
		} else {
			children = append(children, id)
		}
	}
	return append(children, others...), len(children) != 0, nil
}
