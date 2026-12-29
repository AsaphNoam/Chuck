package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) RevisitFollowUps(ctx context.Context, in followUpRevisitInput) (state.FollowUpRevisit, error) {
	return s.followUps().revisit.Execute(ctx, in.decision())
}

// launchRevisitAgent uses the reserved identity and checks the same generation
// on recovery. An identity written before the handshake is ambiguous.
func (s *Server) launchRevisitAgent(ctx context.Context, r state.FollowUpRevisit) error {
	id := r.TargetAgentID
	if !s.claimLifecycle(id) {
		return fmt.Errorf("%w: the new agent is still launching; retry shortly", state.ErrFollowUpInvalid)
	}
	defer s.releaseLifecycle(id)
	if _, err := s.stateStore.ReadAgent(id); errors.Is(err, state.ErrNotFound) {
		var req launchRequest
		if err := json.Unmarshal([]byte(r.LaunchJSON), &req); err != nil {
			return err
		}
		collection, err := s.stateStore.FollowUpCollection(r.CollectionID)
		if err != nil {
			return err
		}
		if _, ae := s.launchAgent(ctx, req, launchOptions{
			AgentID: id, Generation: followups.RevisitPromptID(r.CollectionID, r.RequestID), FollowUpCollection: &collection,
		}); ae != nil {
			_, _ = s.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", ae.Message, state.RevisitLaunching)
			return ae
		}
	} else if err != nil {
		return err
	}
	return s.followUps().revisit.ConfirmLaunch(r)
}

func (s *Server) commitRevisitMail(r state.FollowUpRevisit) (state.FollowUpRevisit, error) {
	if r.TargetKind == "new" {
		c, err := s.stateStore.FollowUpCollection(r.CollectionID)
		if err != nil {
			return r, err
		}
		// Project archival and deletion wait for this delivery boundary.
		if ae := s.acquireProjectStart(c.ProjectSlug); ae != nil {
			return r, ae
		}
		defer s.releaseProjectStart(c.ProjectSlug)
		project, err := s.configStore.ReadProject(c.ProjectSlug)
		if err != nil || project.FollowUpToken != c.Token || project.Archived {
			return r, followups.Invalid("This project definition was removed, replaced or archived. Discard this revisit and choose an eligible recipient.")
		}
		bound, err := s.stateStore.FollowUpOrigin(r.TargetAgentID)
		if err != nil || bound != c.CollectionID {
			return r, followups.Invalid("The reserved agent does not belong to this follow-up collection.")
		}
	}
	return s.stateStore.CommitFollowUpRevisitMail(r.CollectionID, r.RequestID, state.Message{
		FromAgent: "user", FromAddress: "user@dashboard", FromName: "Dashboard user",
		ToAgent: r.TargetAgentID, Subject: "Follow-ups", Body: r.Body,
	})
}

func (s *Server) notifyRevisitMail(agentID string) {
	select {
	case s.activationCh <- agentID:
	default:
	}
	if _, err := s.stateMgr.Touch(agentID); err != nil {
		s.log.Debug("touch revisit recipient failed", "agent", agentID, "err", err)
	}
}

func (s *Server) deliverRevisitPrompt(ctx context.Context, agentID string, msg runtime.Message) (string, *runtime.APIError) {
	delivery, _, ae := s.deliverConversationPrompt(ctx, agentID, msg, false)
	return delivery, ae
}

func (s *Server) DiscardFollowUpRevisit(collectionID, requestID string) (state.FollowUpRevisit, error) {
	return s.followUps().revisit.Discard(collectionID, requestID)
}

// ---- HTTP (operator only; denied on the remote listener) ----

func (s *Server) writeRevisitError(w http.ResponseWriter, err error) {
	var pending followups.RevisitPending
	var stale followups.RevisitStale
	var ae *runtime.APIError
	switch {
	case errors.As(err, &pending):
		e := apiError(runtime.CodeConflict, "An earlier revisit of these follow-ups has not finished. Retry it or discard it first.")
		e.Details = map[string]any{"code": "revisit_pending", "revisit": pending.Receipt}
		writeAPIError(w, e)
	case errors.As(err, &stale):
		e := apiError(runtime.CodeConflict, "A selected follow-up changed since you opened Revisit. Review the current version and send again.")
		e.Details = map[string]any{"code": "revision_conflict", "items": stale.Current}
		writeAPIError(w, e)
	case errors.As(err, &ae):
		writeAPIError(w, ae)
	default:
		s.writeFollowUpError(w, err, nil)
	}
}

func (s *Server) handleRevisitFollowUps(w http.ResponseWriter, r *http.Request) {
	var in followUpRevisitInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	got, err := s.RevisitFollowUps(r.Context(), in)
	if err != nil {
		s.writeRevisitError(w, err)
		return
	}
	if got.State == state.RevisitUncertain {
		message := "This revisit may already have reached the source chat. Check its history; discard the revisit once you have."
		if got.TargetKind == "new" {
			message = got.Error
		}
		e := apiError(runtime.CodeDeliveryUncertain, message)
		e.Details = map[string]any{"code": "revisit_uncertain", "revisit": got}
		writeAPIError(w, e)
		return
	}
	if got.TargetKind == "new" && got.State == state.RevisitDelivered {
		if agent, err := s.stateStore.ReadAgent(got.TargetAgentID); err == nil {
			got.TargetName = agent.Name
		}
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleListFollowUpRevisits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, err := s.followUpScope(followUpCaller{}, q.Get("project"), q.Get("collection"))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	var list []state.FollowUpRevisit
	if id := q.Get("request_id"); id != "" {
		if !validRequestID(id) {
			s.writeRevisitError(w, followups.Invalid("Invalid revisit request ID."))
			return
		}
		list = make([]state.FollowUpRevisit, 0, 1)
		var receipt state.FollowUpRevisit
		receipt, err = s.stateStore.FollowUpRevisit(c.CollectionID, id)
		if err == nil {
			list = append(list, receipt)
		} else if errors.Is(err, state.ErrNotFound) {
			err = nil
		}
	} else {
		list, err = s.stateStore.UnsettledFollowUpRevisits(c.CollectionID)
	}
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collection_id": c.CollectionID, "revisits": list})
}

func (s *Server) handleDiscardFollowUpRevisit(w http.ResponseWriter, r *http.Request) {
	got, err := s.DiscardFollowUpRevisit(r.URL.Query().Get("collection"), r.PathValue("request_id"))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// FollowUpCollections lists every retained collection for operator discovery
// (TS-16.R4, FOLLOWUP-DESIGN-3). Active means the collection belongs to the
// project definition that currently uses its slug.
func (s *Server) FollowUpCollections() ([]map[string]any, error) {
	all, err := s.stateStore.FollowUpCollectionSummaries()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, c := range all {
		active := false
		if proj, err := s.configStore.ReadProject(c.ProjectSlug); err == nil {
			active = proj.FollowUpToken != "" && proj.FollowUpToken == c.Token
		}
		out = append(out, map[string]any{
			"collection_id": c.CollectionID, "project": c.ProjectSlug, "title": c.Title, "created_at": c.CreatedAt,
			"active": active, "open_total": c.OpenTotal, "item_total": c.ItemTotal,
		})
	}
	return out, nil
}

func (s *Server) handleListFollowUpCollections(w http.ResponseWriter, r *http.Request) {
	list, err := s.FollowUpCollections()
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": list})
}
