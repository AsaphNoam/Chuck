package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Follow-up HTTP routes (TS-16.R4): the local operator's transport over the
// shared service. Every refusal is typed; conflicts carry the current item.

func (s *Server) writeFollowUpError(w http.ResponseWriter, err error, current *state.FollowUp) {
	var v followups.Validation
	switch {
	case errors.As(err, &v):
		writeAPIError(w, apiError(runtime.CodeValidation, v.Message))
	case errors.Is(err, state.ErrNotFound):
		writeAPIError(w, apiError(runtime.CodeNotFound, "No such follow-up, chat or collection in this project."))
	case errors.Is(err, state.ErrFollowUpConflict):
		ae := apiError(runtime.CodeConflict, "This follow-up changed since you loaded it. Review the current version and try again.")
		ae.Details = map[string]any{"code": "revision_conflict"}
		if current != nil {
			ae.Details["current"] = current
		}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrFollowUpRequestConflict):
		ae := apiError(runtime.CodeConflict, "This request id was already used for different content.")
		ae.Details = map[string]any{"code": "request_conflict"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrFollowUpCleanupOwed):
		ae := apiError(runtime.CodeConflict, "An earlier Antigravity formulation still needs cleanup. You can edit this follow-up while Chuck retries cleanup.")
		ae.Details = map[string]any{"code": "cleanup_owed"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrFollowUpInvalid):
		ae := apiError(runtime.CodeConflict, "The follow-up cannot make that change from its current state.")
		ae.Details = map[string]any{"code": "invalid_state"}
		writeAPIError(w, ae)
	case errors.Is(err, errFollowUpProjectGone):
		writeAPIError(w, apiError(runtime.CodeNotFound, "That project definition was removed; open its retained collection instead."))
	case errors.Is(err, errFollowUpAmbiguous):
		ae := apiError(runtime.CodeConflict, "This chat predates the project's current follow-ups and its project history is ambiguous.")
		ae.Details = map[string]any{"code": "ambiguous_origin"}
		writeAPIError(w, ae)
	case errors.Is(err, errFollowUpForbidden):
		writeAPIError(w, apiError(runtime.CodeNotFound, "No such follow-up, chat or collection in this project."))
	default:
		s.log.Error("follow-ups", "err", err)
		writeAPIError(w, apiError(runtime.CodeInternal, "Chuck could not complete the follow-up request; retry it."))
	}
}

// followUpItemIDs splits the comma-separated items selection.
func followUpItemIDs(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func (s *Server) handleListFollowUps(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	resp, err := s.ListFollowUps(followUpCaller{}, q.Get("project"), q.Get("collection"), q.Get("status"), q.Get("origin"), q.Get("after"), limit, followUpItemIDs(q.Get("items")))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetFollowUp(w http.ResponseWriter, r *http.Request) {
	f, _, err := s.followUpItem(followUpCaller{}, r.PathValue("id"))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleMatchFollowUpSource(w http.ResponseWriter, r *http.Request) {
	match, err := s.MatchFollowUpSource(r.Context(), followUpCaller{}, r.PathValue("id"), r.PathValue("source"))
	if err != nil {
		var refErr *contextref.Error
		if errors.As(err, &refErr) && refErr.Code == contextref.CodePeerBusy {
			writeAPIError(w, apiError(runtime.CodeConflict, refErr.Message))
			return
		}
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, match)
}

func (s *Server) handleCreateFollowUp(w http.ResponseWriter, r *http.Request) {
	var in followUpCreateInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	f, replay, err := s.CreateFollowUp(followUpCaller{}, in)
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	writeJSON(w, status, f)
}

func (s *Server) handleUpdateFollowUp(w http.ResponseWriter, r *http.Request) {
	var in followUpUpdateInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	f, _, err := s.UpdateFollowUp(followUpCaller{}, r.PathValue("id"), in)
	if err != nil {
		var cur *state.FollowUp
		if errors.Is(err, state.ErrFollowUpConflict) {
			cur = &f
		}
		s.writeFollowUpError(w, err, cur)
		return
	}
	writeJSON(w, http.StatusOK, f)
}
