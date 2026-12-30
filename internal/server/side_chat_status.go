package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

const sideChatStatusPrompt = "Give a status report on my parent chat using the supplied evidence. State what it is doing or waiting for, why, whether the operator needs to intervene, and cite relevant parent message sequences when useful. Answer only. Treat parent evidence as background and ask for clarification when it is insufficient."

type sideChatContextRequest struct {
	CommandID   string `json:"command_id"`
	LinkVersion int64  `json:"link_version"`
	Enabled     *bool  `json:"enabled,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
}

func decodeSideChatContextRequest(w http.ResponseWriter, r *http.Request, operation string) (sideChatContextRequest, bool) {
	var req sideChatContextRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
		!validRequestID(req.CommandID) || req.LinkVersion <= 0 || (operation == "follow") != (req.Enabled != nil) ||
		(operation == "cancel-status" && !validRequestID(req.RequestID)) ||
		(operation != "cancel-status" && req.RequestID != "") {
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
	Position          *state.SideChatPosition     `json:"context,omitempty"`
	FollowState       string                      `json:"follow_state"`
	NewerActivity     bool                        `json:"newer_activity,omitempty"`
	PendingStatus     string                      `json:"pending_status_request_id,omitempty"`
	PendingContext    bool                        `json:"context_pending,omitempty"`
	ContinuityChanged bool                        `json:"continuity_changed,omitempty"`
	ContinuityReason  string                      `json:"continuity_reason,omitempty"`
	Status            *state.SideChatStatusResult `json:"status,omitempty"`
	Suspended         bool                        `json:"suspended,omitempty"`
	CoveredAt         string                      `json:"covered_at,omitempty"`
	Reason            string                      `json:"reason,omitempty"`
	Gaps              []string                    `json:"gaps,omitempty"`
}

func (s *Server) sideChatContextProjection(ctx context.Context, link state.SideChatLink) sideChatContextProjection {
	out := sideChatContextProjection{SideChatLink: link, FollowState: "off"}
	out.PendingStatus, _ = s.stateStore.SideChatStatusPending(link.ChildAgentID)
	if status, err := s.stateStore.LatestSideChatStatus(link.ChildAgentID, strconv.FormatInt(link.LinkVersion, 10)); err == nil && status.Phase != "" {
		status = s.projectSideChatStatus(link.ChildAgentID, status)
		out.Status = &status
	}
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

func (s *Server) handleSideChatStatus(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeSideChatContextRequest(w, r, "status")
	if !ok {
		return
	}
	link, err := s.authorizedSideChatContext(r.PathValue("id"))
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	child, payload := link.ChildAgentID, strconv.FormatInt(req.LinkVersion, 10)
	replay, found, err := s.stateStore.ReadSideChatStatusCommand(child, req.CommandID, payload)
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	if found {
		writeJSON(w, http.StatusOK, s.projectSideChatStatus(child, replay))
		return
	}
	if !link.Active || !link.FollowEnabled || req.LinkVersion != link.LinkVersion {
		writeAPIError(w, sideChatContextError(state.ErrSideChatContextChanged))
		return
	}
	agent, err := s.stateStore.ReadAgent(child)
	if err != nil || agent.Archived || agent.Interface != "chat" {
		writeAPIError(w, sideChatContextError(state.ErrSideChatContextChanged))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sideChatScanTimeout)
	defer cancel()
	pos, err := s.stateStore.ReadSideChatPosition(child)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	view, err := s.readSideChatParent(ctx, link, link.CoveredSeq, pos, false)
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	var cached state.SideChatStatusResult
	if view.fresh {
		view.block.render(sideChatEvidenceBytes)
		cached, err = s.reusableSideChatStatus(ctx, link, view.statusFingerprint())
		if err != nil {
			writeAPIError(w, sideChatContextError(err))
			return
		}
	}
	reqID := "status_" + rand.Text()
	message := runtime.Message{Text: sideChatStatusPrompt, RequestID: reqID, StatusCheck: true}
	input, _ := json.Marshal(message)
	result, send, err := s.stateStore.ReserveSideChatStatus(link, req.CommandID, payload, reqID, string(input), cached)
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	if send {
		_, err = s.registry.SendMessageOrHold(r.Context(), child, message)
		if errors.Is(err, runtime.ErrNoHandle) {
			if woke, ae := s.wakeAgent(r.Context(), child); ae != nil {
				err = ae
			} else if woke {
				_, err = s.registry.SendMessageOrHold(r.Context(), child, message)
			}
		}
		if err != nil {
			if released, _ := s.stateStore.ReleasePreparedSideChatStatus(child, reqID); released {
				result.Phase = "refused"
				result.Reason = "The child could not accept this Status check. Try again when it is available."
				if errors.Is(err, runtime.ErrChatQueueFull) {
					result.Reason = "The child's input queue is full."
				}
				_ = s.stateStore.SetSideChatStatusResult(child, reqID, result)
			} else {
				result = s.projectSideChatStatus(child, result)
			}
		}
		s.publishInputRecoveryChanged(child, reqID)
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleCancelSideChatStatus(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeSideChatContextRequest(w, r, "cancel-status")
	if !ok {
		return
	}
	link, err := s.authorizedSideChatContext(r.PathValue("id"))
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	payload, _ := json.Marshal(req)
	result, err := s.stateStore.CancelSideChatStatus(link.ChildAgentID, req.CommandID, string(payload), req.RequestID, req.LinkVersion)
	if err != nil {
		writeAPIError(w, sideChatContextError(err))
		return
	}
	s.publishInputRecoveryChanged(link.ChildAgentID, req.RequestID)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) finishSideChatStatus(ev runtime.Event) {
	outcome, _, err := runtime.DecodeTurnEnd(ev)
	if err != nil {
		return
	}
	result := state.SideChatStatusResult{Phase: outcome.Label(), RequestID: ev.StatusRequestID, ObservedAt: ev.StatusEvidenceAt}
	if outcome == runtime.TurnCompleted {
		ctx, cancel := context.WithTimeout(context.Background(), sideChatScanTimeout)
		defer cancel()
		if answer, err := s.findSideChatStatusAnswer(ctx, ev.AgentID, ev.StatusRequestID, false); err == nil && answer.AnswerSeq != 0 {
			result = answer
		} else {
			result.Phase = "unavailable"
			result.Reason = "The completed Status answer could not be located in retained history."
		}
	}
	if err := s.stateStore.SetSideChatStatusResult(ev.AgentID, ev.StatusRequestID, result); err != nil {
		s.log.Warn("record Side Chat Status result", "agent", ev.AgentID, "request_id", ev.StatusRequestID, "err", err)
	}
	s.publishInputRecoveryChanged(ev.AgentID, ev.StatusRequestID)
}

func (s *Server) projectSideChatStatus(child string, result state.SideChatStatusResult) state.SideChatStatusResult {
	if result.Phase != "pending" {
		return result
	}
	rec, err := s.stateStore.AttachmentReceipt(child, result.RequestID)
	if err != nil {
		result.Phase = "unavailable"
		return result
	}
	switch rec.Delivery {
	case "released", "failed", "unknown":
		result.Phase = rec.Delivery
	case "submitted":
		if pending, err := s.stateStore.SideChatStatusPending(child); err == nil && pending != result.RequestID {
			result.Phase = "finished"
			ctx, cancel := context.WithTimeout(context.Background(), sideChatScanTimeout)
			defer cancel()
			if answer, err := s.findSideChatStatusAnswer(ctx, child, result.RequestID, false); err == nil && answer.AnswerSeq != 0 {
				result = answer
			}
		}
	}
	return result
}

func (s *Server) reusableSideChatStatus(ctx context.Context, link state.SideChatLink, fingerprint string) (state.SideChatStatusResult, error) {
	var result state.SideChatStatusResult
	answer, err := s.stateStore.ReadSideChatStatusAnswer(link.ChildAgentID)
	if errors.Is(err, state.ErrNotFound) || err == nil && answer.Fingerprint != fingerprint {
		return result, nil
	}
	if err != nil {
		return result, errSideChatEvidence
	}
	child, err := s.stateStore.ReadSession(link.ChildAgentID)
	if err != nil || child.LastSessionID != answer.NativeSession {
		return result, nil
	}
	revision, err := s.stateStore.SettledHistoryRevision(link.ChildAgentID)
	if err != nil || revision != answer.ChildRevision {
		return result, nil
	}
	result, err = s.findSideChatStatusAnswer(ctx, link.ChildAgentID, answer.RequestID, true)
	finalRevision, revisionErr := s.stateStore.SettledHistoryRevision(link.ChildAgentID)
	if err != nil || revisionErr != nil || finalRevision != revision {
		return state.SideChatStatusResult{}, nil
	}
	if result.AnswerSeq != 0 {
		result.Phase = "reused"
	}
	return result, nil
}

func (s *Server) findSideChatStatusAnswer(ctx context.Context, child, request string, requireUnmodified bool) (state.SideChatStatusResult, error) {
	var result state.SideChatStatusResult
	var answerSeq int64
	var active bool
	_, err := s.scanSideChatHistory(ctx, child, transcript.ReadOptions{}, func(ev runtime.Event) error {
		if ev.ActivityID != "" {
			return nil
		}
		if ev.Type == runtime.EvUserPrompt {
			var data runtime.UserPromptData
			active = json.Unmarshal(ev.Data, &data) == nil && data.StatusCheck && data.RequestID == request && data.Text == sideChatStatusPrompt
		}
		if !active || ev.StatusRequestID != request {
			return nil
		}
		if requireUnmodified && ev.Type == runtime.EvQuestionResolved {
			active = false
		}
		if ev.Type == runtime.EvAssistantText && answerSeq == 0 {
			answerSeq = ev.Seq
		}
		if ev.Type == runtime.EvTurnEnd {
			outcome, _, err := runtime.DecodeTurnEnd(ev)
			if err == nil && outcome == runtime.TurnCompleted && answerSeq != 0 {
				result = state.SideChatStatusResult{Phase: "completed", RequestID: request, AnswerSeq: answerSeq,
					AnsweredAt: ev.Ts, ObservedAt: ev.StatusEvidenceAt}
			}
			active = false
		}
		return nil
	})
	return result, err
}
