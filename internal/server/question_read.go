package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// Older prompts did not retain question provenance in the event itself.
// Resolve only answer-shaped receipt IDs, and bind only a positive receipt
// match. User-supplied request IDs and message text cannot identify an answer.
func (s *Server) bindLegacyQuestionPrompts(agentID string, events []runtime.Event) {
	for i, ev := range events {
		if ev.Type != runtime.EvUserPrompt || !bytes.Contains(ev.Data, []byte(`"answer_`)) {
			continue
		}
		var prompt runtime.UserPromptData
		if json.Unmarshal(ev.Data, &prompt) != nil || prompt.QuestionID != "" || !strings.HasPrefix(prompt.RequestID, "answer_") {
			continue
		}
		questionID, err := s.stateStore.QuestionForPrompt(agentID, prompt.RequestID)
		if err != nil {
			s.log.Warn("read question prompt provenance", "agent", agentID, "err", err)
			continue
		}
		if questionID != "" {
			prompt.QuestionID = questionID
			events[i].Data, _ = json.Marshal(prompt)
		}
	}
}

// handleReadQuestion returns authoritative actions without reading chat
// history. An exact link falls back to its recorded card and outcome.
func (s *Server) handleReadQuestion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "No such agent"))
		return
	}
	pending := s.pendingQuestions(id)
	questionID := r.URL.Query().Get("question_id")
	if questionID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"pending_questions": pending})
		return
	}
	if len(questionID) > 128 {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "Invalid question ID"))
		return
	}
	for _, question := range pending {
		if question.QuestionID == questionID {
			writeJSON(w, http.StatusOK, map[string]any{"question": question})
			return
		}
	}
	question, resolved, err := s.readQuestionHistory(r, id, questionID)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not read the question"))
		return
	}
	if question.QuestionID == "" {
		writeAPIError(w, apiError(runtime.CodeNotFound, "This question is no longer available"))
		return
	}
	if resolved.Outcome == "" {
		resolved.QuestionID = questionID
		resolved.Outcome = runtime.QuestionCancelled
		if question.Delivery == "async" {
			fallback, err := s.asyncQuestionResolution(id, questionID)
			if err != nil {
				writeAPIError(w, apiError(runtime.CodeInternal, "Could not read the answer receipt"))
				return
			}
			resolved = fallback
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"question": question, "resolution": resolved})
}

func (s *Server) readQuestionHistory(r *http.Request, agentID, questionID string) (runtime.QuestionRequestData, runtime.QuestionResolvedData, error) {
	var question runtime.QuestionRequestData
	var resolved runtime.QuestionResolvedData
	journals := s.registry.Journals()
	journal := journals.Acquire(agentID)
	defer journals.Release(journal)
	err := transcript.ForEachFileContext(r.Context(), s.configStore.Home(), agentID,
		transcript.ReadOptions{UnconfirmedSeq: journal.UnconfirmedSeq}, func(ev runtime.Event) error {
			switch ev.Type {
			case runtime.EvQuestionRequest:
				var found runtime.QuestionRequestData
				if json.Unmarshal(ev.Data, &found) == nil && found.QuestionID == questionID {
					question = found
				}
			case runtime.EvQuestionResolved:
				var found runtime.QuestionResolvedData
				if json.Unmarshal(ev.Data, &found) == nil && found.QuestionID == questionID {
					resolved = found
				}
			}
			return nil
		})
	return question, resolved, err
}

func (s *Server) asyncQuestionResolution(agentID, questionID string) (runtime.QuestionResolvedData, error) {
	resolved := runtime.QuestionResolvedData{QuestionID: questionID}
	if chat := s.registry.Chat(); chat != nil {
		resolved.Outcome = chat.AsyncQuestionOutcome(agentID, questionID)
	}
	receipt, err := s.stateStore.QuestionInputOutcome(agentID, questionID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if resolved.Outcome == "" {
			resolved.Outcome = runtime.QuestionCancelled
		}
		return resolved, nil
	case err != nil:
		return resolved, err
	case receipt.Delivery == "submitted":
		resolved.Outcome = runtime.QuestionAnswered
		resolved.RequestID = receipt.RequestID
		if receipt.OriginalJSON != "" {
			err = json.Unmarshal([]byte(receipt.OriginalJSON), &resolved.Answers)
		}
	default:
		resolved.Outcome = runtime.QuestionDeliveryUnknown
		resolved.RequestID = receipt.RequestID
	}
	return resolved, err
}

func asyncQuestionRequest(ev runtime.Event) (runtime.QuestionRequestData, bool) {
	var request runtime.QuestionRequestData
	ok := ev.Type == runtime.EvQuestionRequest && json.Unmarshal(ev.Data, &request) == nil && request.Delivery == "async"
	return request, ok
}

// Apply recorded outcomes beyond the page before consulting the orphan
// fallback. A live claim stays actionable only via the pending projection.
func (s *Server) decorateAsyncQuestions(agentID string, events []runtime.Event, pending []runtime.QuestionRequestData, later map[string]runtime.QuestionResolvedData) (addedBytes int) {
	known := make(map[string]bool, len(pending))
	for _, question := range pending {
		known[question.QuestionID] = true
	}
	for _, ev := range events {
		if ev.Type == runtime.EvQuestionResolved {
			var result runtime.QuestionResolvedData
			if json.Unmarshal(ev.Data, &result) == nil {
				known[result.QuestionID] = true
			}
		}
	}
	for i, ev := range events {
		request, ok := asyncQuestionRequest(ev)
		if !ok || known[request.QuestionID] {
			continue
		}
		result, found := later[request.QuestionID]
		if !found {
			var err error
			result, err = s.asyncQuestionResolution(agentID, request.QuestionID)
			if err != nil {
				s.log.Warn("read orphaned question outcome", "agent", agentID, "question", request.QuestionID)
				continue
			}
		}
		events[i].Data, _ = json.Marshal(struct {
			runtime.QuestionRequestData
			Resolved  string         `json:"resolved"`
			Answers   map[string]any `json:"answers,omitempty"`
			RequestID string         `json:"request_id,omitempty"`
		}{request, result.Outcome, result.Answers, result.RequestID})
		addedBytes += len(events[i].Data) - len(ev.Data)
	}
	return addedBytes
}
