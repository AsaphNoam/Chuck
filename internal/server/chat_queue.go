package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// Chat follow-up queue resource extensions (FS-03.R132–R135, TS-03.R99).

func heldChangedError() *runtime.APIError {
	return apiError(runtime.CodeHeldChanged, "This queued message changed or is no longer pending. Refresh the queue and try again.")
}

// handleSendNow admits the displayed head as an ordinary turn. A replay by its
// request ID projects the head receipt's current state.
func (s *Server) handleSendNow(w http.ResponseWriter, r *http.Request, id, requestID, heldID string, revision int64) {
	if head, admittedID, admittedRevision, err := s.stateStore.ChatQueueAdmission(id, requestID); err == nil {
		if admittedID != heldID || admittedRevision != revision {
			writeAPIError(w, apiError(runtime.CodeConflict, errRequestContentConflict.Error()))
			return
		}
		s.writeAttachmentReplay(w, head)
		return
	} else if !errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot read message receipt"))
		return
	}
	if _, err := s.stateStore.AttachmentReceipt(id, requestID); err == nil {
		writeAPIError(w, apiError(runtime.CodeConflict, errRequestContentConflict.Error()))
		return
	}
	err := s.registry.SendNow(r.Context(), id, requestID, heldID, revision)
	if errors.Is(err, runtime.ErrNoHandle) {
		// Send now addresses the live generation's head. Stop and exit release
		// that queue, so a stopped agent has no head to admit, and waking it
		// would undo Stop. A request that won before teardown still replays
		// its exact receipt (FS-03.R132/R134, TS-03.R99).
		if head, admittedID, admittedRevision, rerr := s.stateStore.ChatQueueAdmission(id, requestID); rerr == nil && admittedID == heldID && admittedRevision == revision {
			s.writeAttachmentReplay(w, head)
			return
		}
		err = runtime.ErrHeldChanged
	}
	if err != nil {
		switch {
		case errors.Is(err, runtime.ErrHeldChanged), errors.Is(err, runtime.ErrNothingHeld):
			writeAPIError(w, heldChangedError())
		default:
			writeAPIError(w, sessionOpError(err))
		}
		return
	}
	s.publishInputRecoveryChanged(id, requestID)
	head, _, _, err := s.stateStore.ChatQueueAdmission(id, requestID)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "message admitted; receipt temporarily unavailable"))
		return
	}
	s.writeAttachmentAcceptance(w, head)
}

// chatQueueBody projects the ordered queue for GET (TS-03.R99).
func chatQueueBody(queue []state.AttachmentReceipt) []map[string]any {
	out := make([]map[string]any, 0, len(queue))
	for _, rec := range queue {
		var m runtime.Message
		if json.Unmarshal([]byte(rec.MessageJSON), &m) != nil {
			continue
		}
		out = append(out, map[string]any{
			"held_id": rec.QueueEntryID, "request_id": rec.RequestID, "revision": rec.Revision, "after_seq": rec.AfterSeq,
			"text": m.Text, "attachments": append([]attachment.Descriptor{}, m.Attachments...),
			"delivery": rec.Delivery, "manual_admission": rec.ManualAdmissionRequestID != "",
		})
	}
	return out
}

func recoveriesBody(recs []state.AttachmentReceipt) []map[string]any {
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		var m runtime.Message
		if json.Unmarshal([]byte(rec.MessageJSON), &m) != nil {
			continue
		}
		out = append(out, map[string]any{
			"request_id": rec.RequestID, "text": m.Text, "attachments": append([]attachment.Descriptor{}, m.Attachments...),
			"delivery": rec.Delivery, "release_reason": rec.ReleaseReason,
		})
	}
	return out
}

// addChatQueueFields extends the GET prompt body with the queue, a recovery
// page and an exact draft admission decision.
func (s *Server) addChatQueueFields(r *http.Request, id string, body map[string]any) *runtime.APIError {
	queue, err := s.stateStore.ChatQueue(id)
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot read queued messages")
	}
	body["chat_queue"] = chatQueueBody(queue)
	cursor := int64(0)
	if raw := r.URL.Query().Get("recoveries_cursor"); raw != "" {
		cursor, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 0 {
			return apiError(runtime.CodeValidation, "invalid recoveries cursor")
		}
	}
	recoveries, next, err := s.stateStore.AttachmentRecoveries(id, cursor, 20)
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot read message recovery")
	}
	body["recoveries"] = recoveriesBody(recoveries)
	if next > 0 {
		body["recoveries_cursor"] = strconv.FormatInt(next, 10)
	}
	if recoveryID := r.URL.Query().Get("recovery_request_id"); recoveryID != "" {
		decision, err := s.stateStore.DraftSendDecision(id, recoveryID)
		if err != nil {
			return apiError(runtime.CodeInternal, "cannot read draft admission")
		}
		body["draft_admission"] = decision
	}
	return nil
}

// handleWithdrawQueued withdraws one named entry, optionally as a draft
// handoff, or settles an earlier handoff (TS-03.R99). It reports false when
// the request is not addressed to the queue.
func (s *Server) handleWithdrawQueued(w http.ResponseWriter, r *http.Request, id string) bool {
	q := r.URL.Query()
	token, handoff := q.Get("handoff_token"), q.Get("handoff")
	if requestID := q.Get("recovery_request_id"); requestID != "" && token != "" {
		if !validRequestID(requestID) || !validHandoffToken(token) {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid handoff"))
			return true
		}
		if handoff != "" && handoff != "release" {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid handoff action"))
			return true
		}
		if err := s.publishExpiredChatHandoffs(); err != nil {
			writeAPIError(w, apiError(runtime.CodeInternal, "cannot expire withdrawn messages"))
			return true
		}
		if handoff == "release" {
			released, err := s.stateStore.ReleaseChatHandoff(id, requestID, token)
			if err != nil {
				writeAPIError(w, apiError(runtime.CodeInternal, "cannot release withdrawn message"))
				return true
			}
			if released {
				s.publishInputRecoveryChanged(id, requestID)
			}
			writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "agent_id": id, "delivery": "released"})
			return true
		}
		settled, err := s.stateStore.AcknowledgeChatHandoff(id, requestID, token, time.Now())
		if err != nil {
			if errors.Is(err, state.ErrChatHandoffExpired) {
				writeAPIError(w, apiError(runtime.CodeHandoffExpired, "This withdrawal expired; the message is available in recovery instead."))
				return true
			}
			writeAPIError(w, apiError(runtime.CodeInternal, "cannot acknowledge withdrawn message"))
			return true
		}
		if settled {
			s.publishInputRecoveryChanged(id, requestID)
		}
		writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "agent_id": id, "delivery": "dismissed"})
		return true
	}
	heldID := q.Get("held_id")
	if heldID == "" || (q.Get("revision") == "" && handoff == "") {
		return false
	}
	if !validRequestID(heldID) || handoff != "" && handoff != "draft" {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid withdrawal"))
		return true
	}
	revision := int64(0)
	if raw := q.Get("revision"); raw != "" {
		var err error
		if revision, err = strconv.ParseInt(raw, 10, 64); err != nil || revision <= 0 {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid revision"))
			return true
		}
	}
	entry, err := s.stateStore.ChatQueueEntry(id, heldID)
	if err != nil {
		writeAPIError(w, heldChangedError())
		return true
	}
	var m runtime.Message
	_ = json.Unmarshal([]byte(entry.MessageJSON), &m)
	rec, handoffToken, expires, err := s.stateStore.WithdrawChatQueueEntry(id, state.ChatWithdrawal{HeldID: heldID, Revision: revision, Handoff: handoff == "draft"}, len(m.Attachments) == 0)
	if errors.Is(err, state.ErrChatQueueChanged) {
		writeAPIError(w, heldChangedError())
		return true
	}
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot withdraw queued message"))
		return true
	}
	if err := json.Unmarshal([]byte(rec.MessageJSON), &m); err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot read withdrawn message"))
		return true
	}
	s.publishInputRecoveryChanged(id, rec.RequestID)
	body := map[string]any{"accepted": true, "agent_id": id, "delivery": "withdrawn", "withdrawn": true,
		"message": map[string]any{"held_id": heldID, "revision": rec.Revision, "text": m.Text, "attachments": append([]attachment.Descriptor{}, m.Attachments...), "request_id": rec.RequestID}}
	if handoffToken != "" {
		body["handoff_token"] = handoffToken
		body["handoff_expires_at"] = expires.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, body)
	return true
}

func validHandoffToken(token string) bool {
	return strings.HasPrefix(token, "hand_") && validRequestID(token)
}

func draftSendRefusedError() *runtime.APIError {
	return apiError(runtime.CodeConflict, "This Send was already refused; send the corrected draft with a new request.")
}

// resolveDraftRefusal returns the acceptance that won the race, a failure to
// verify the decision, or neither when the refusal is durable.
func resolveDraftRefusal(store *state.Store, agentID, requestID, reason string) (state.AttachmentReceipt, *runtime.APIError) {
	decision, err := store.RecordDraftSendRefusal(agentID, requestID, reason)
	if err == nil && decision == "refused" {
		return state.AttachmentReceipt{}, nil
	}
	if err == nil && decision == "accepted" {
		if rec, err := store.AcceptedAttachmentReceipt(agentID, requestID); err == nil {
			return rec, nil
		}
	}
	return state.AttachmentReceipt{}, apiError(runtime.CodeInternal, "cannot verify the Send decision; check its status before retrying")
}

func (s *Server) recordDraftRefusal(w http.ResponseWriter, agentID, requestID, reason string) bool {
	rec, ae := resolveDraftRefusal(s.stateStore, agentID, requestID, reason)
	switch {
	case ae != nil:
		writeAPIError(w, ae)
	case rec.RequestID == "":
		return false
	case reason == "message_too_large":
		// This body was never admitted. Replay the earlier request.
		s.writeAttachmentReplay(w, rec)
	default:
		s.writeAttachmentAcceptance(w, rec)
	}
	return true
}

// handleEditQueued implements PATCH /api/sessions/{id}/prompt: one queued
// entry's revision saved in place (FS-03.R135, TS-03.R99).
func (s *Server) handleEditQueued(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ae := s.knownAttachmentSession(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	claimed := isMultipartEditRoute(r)
	if claimed && !s.claimAttachmentUpload(id) {
		writeAPIError(w, apiError(runtime.CodeConflict, "another message is being prepared; retry shortly"))
		return
	}
	defer func() {
		if claimed {
			s.releaseAttachmentUpload(id)
		}
	}()
	var req messageRequest
	msg, created, err := s.parseQueuedEdit(w, r, &claimed, &req)
	owned := false
	defer func() {
		if !owned {
			for _, assetID := range created {
				_ = attachment.New(s.configStore.Home()).Remove(id, assetID)
			}
		}
	}()
	if err != nil {
		if errors.Is(err, state.ErrChatQueueChanged) {
			writeAPIError(w, heldChangedError())
			return
		}
		s.refuseMessage(w, id, "queue_edit", req.RequestID, err)
		return
	}
	if !validRequestID(req.HeldID) || req.ExpectedRevision <= 0 || !validRequestID(msg.RequestID) || req.RecoveryRequestID != "" || req.Admit != "" || req.TrackDraftAdmission {
		writeAPIError(w, apiError(runtime.CodeValidation, "edit requires held_id, expected_revision and request_id"))
		return
	}
	if strings.TrimSpace(msg.Text) == "" && len(msg.Attachments) == 0 {
		writeAPIError(w, apiError(runtime.CodeValidation, "text or attachments are required"))
		return
	}
	deliverable := runtime.Message{Text: msg.Text, Attachments: msg.Attachments}
	data, err := json.Marshal(deliverable)
	if err != nil || len(data) > 96<<10 {
		writeAPIError(w, attachmentAdmissionError(attachment.ErrTotalTooLarge))
		return
	}
	rec, replay, err := s.stateStore.ReviseChatQueueEntry(id, req.HeldID, req.ExpectedRevision, msg.RequestID, messagePayloadHash("edit/"+req.HeldID, deliverable), string(data))
	switch {
	case errors.Is(err, state.ErrChatQueueRequestConflict):
		writeAPIError(w, apiError(runtime.CodeConflict, errRequestContentConflict.Error()))
		return
	case errors.Is(err, state.ErrChatQueueChanged):
		writeAPIError(w, heldChangedError())
		return
	case err != nil:
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot save queued message"))
		return
	}
	owned = !replay
	if owned {
		if err := attachment.New(s.configStore.Home()).Retain(id, created); err != nil {
			s.log.Error("retain edited attachment markers", "agent", id, "err", err)
		}
		s.publishInputRecoveryChanged(id, rec.RequestID)
	}
	var saved runtime.Message
	_ = json.Unmarshal([]byte(rec.MessageJSON), &saved)
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "agent_id": id, "held_id": rec.QueueEntryID, "revision": rec.Revision,
		"request_id": msg.RequestID, "text": saved.Text, "attachments": append([]attachment.Descriptor{}, saved.Attachments...)})
}

func isMultipartEditRoute(r *http.Request) bool {
	return r.Method == http.MethodPatch && isMultipartMessageRoute(r)
}

// parseQueuedEdit parses an edit: retained attachment IDs must come from the
// addressed entry's current revision; new uploads arrive as multipart files.
func (s *Server) parseQueuedEdit(w http.ResponseWriter, r *http.Request, claimed *bool, req *messageRequest) (runtime.Message, []string, error) {
	id := r.PathValue("id")
	msg, created, err := s.parseMessageParts(w, r, req, true)
	if err != nil {
		return msg, created, err
	}
	entry, err := s.stateStore.ChatQueueEntry(id, req.HeldID)
	if err != nil {
		return msg, created, state.ErrChatQueueChanged
	}
	var current runtime.Message
	if err := json.Unmarshal([]byte(entry.MessageJSON), &current); err != nil {
		return msg, created, state.ErrChatQueueChanged
	}
	retained := map[string]attachment.Descriptor{}
	for _, d := range current.Attachments {
		retained[d.ID] = d
	}
	kept := []attachment.Descriptor{}
	for _, assetID := range req.AttachmentIDs {
		d, ok := retained[assetID]
		if !ok {
			return msg, created, errors.New("an attachment is not part of this queued message")
		}
		kept = append(kept, d)
		delete(retained, assetID)
	}
	msg.Attachments = append(kept, msg.Attachments...)
	if len(msg.Attachments) > attachment.MaxFiles {
		return msg, created, attachment.ErrTooManyFiles
	}
	var total int64
	for _, d := range msg.Attachments {
		total += d.Size
	}
	if total > attachment.MaxTotalBytes {
		return msg, created, attachment.ErrTotalTooLarge
	}
	_ = claimed
	return msg, created, nil
}

// publishExpiredChatHandoffs owns the live expiry transition and its peer
// notification. Each batch publishes only rows that it changed and committed.
func (s *Server) publishExpiredChatHandoffs() error {
	const batchSize = 100
	now := time.Now()
	for {
		expired, err := s.stateStore.ExpireChatHandoffs(now, batchSize)
		if err != nil {
			return err
		}
		for _, rec := range expired {
			s.publishInputRecoveryChanged(rec.AgentID, rec.RequestID)
		}
		if len(expired) < batchSize {
			return nil
		}
	}
}

// runChatHandoffExpiry offers lapsed handoffs even without HTTP activity.
func (s *Server) runChatHandoffExpiry(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.publishExpiredChatHandoffs(); err != nil {
				s.log.Warn("expire chat handoffs", "err", err)
			}
		}
	}
}

// repairChatIndexPending repairs each conversation through the same transcript
// fold that serves history and search (TS-01.R54, TS-02.R73).
func (s *Server) repairChatIndexPending() {
	const pageSize = 1000
	var after int64
	for {
		pending, next, err := s.stateStore.IndexPendingChatInputs(after, pageSize)
		if err != nil {
			s.log.Error("list chat prompts awaiting index", "err", err)
			return
		}
		byAgent := map[string][]state.AttachmentReceipt{}
		for _, rec := range pending {
			byAgent[rec.AgentID] = append(byAgent[rec.AgentID], rec)
		}
		for agentID, receipts := range byAgent {
			if err := s.repairChatPromptHistory(agentID, receipts); err != nil {
				s.log.Error("repair chat prompt history", "agent", agentID, "err", err)
				continue
			}
			for _, rec := range receipts {
				if err := s.stateStore.ClearChatIndexPending(rec.AgentID, rec.RequestID); err != nil {
					s.log.Error("clear chat prompt index repair", "agent", rec.AgentID, "err", err)
				}
			}
		}
		if len(pending) < pageSize {
			return
		}
		after = next
	}
}

func (s *Server) repairChatPromptHistory(agentID string, receipts []state.AttachmentReceipt) error {
	unsent := map[string]bool{}
	for _, rec := range receipts {
		if rec.Delivery == "released" && rec.ReleaseReason == "unsent" {
			unsent[rec.RequestID] = false
		}
	}
	home := s.configStore.Home()
	if len(unsent) > 0 {
		err := transcript.ForEachFile(home, agentID, transcript.ReadOptions{Raw: true, OnOversized: func(int64) error {
			return errors.New("cannot inspect oversized prompt markers")
		}}, func(ev runtime.Event) error {
			if ev.Type != runtime.EvPromptWritten && ev.Type != runtime.EvPromptUnsent {
				return nil
			}
			var marker runtime.PromptReceiptData
			if err := json.Unmarshal(ev.Data, &marker); err != nil {
				return err
			}
			if _, repairing := unsent[marker.RequestID]; repairing {
				if ev.Type == runtime.EvPromptUnsent {
					delete(unsent, marker.RequestID)
				} else {
					unsent[marker.RequestID] = true
				}
			}
			return nil
		})
		if errors.Is(err, os.ErrNotExist) {
			// A claim can be interrupted before any transcript record exists.
			return nil
		}
		if err != nil {
			return err
		}
		for _, rec := range receipts {
			if !unsent[rec.RequestID] {
				continue
			}
			data, _ := json.Marshal(runtime.PromptReceiptData{RequestID: rec.RequestID})
			_, err := s.registry.Chat().CommitInactive(agentID, runtime.CommitRequest{
				Event: runtime.Event{Type: runtime.EvPromptUnsent, Data: data}, Unpublished: true, IndexedByCaller: true,
			})
			if err != nil {
				return err
			}
		}
	}
	return s.indexer.ReindexAgent(home, agentID)
}
