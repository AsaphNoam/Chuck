package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	asyncQuestionLimit         = 16
	asyncAnswerDeadline        = 30 * time.Second
	asyncQuestionCloseDeadline = time.Second
)

func (c *ChatRuntime) SetQuestionActionsSink(notify func(string)) {
	c.mu.Lock()
	c.questionActions = notify
	c.mu.Unlock()
}

func (c *ChatRuntime) touchQuestionActions(agentID string) {
	c.mu.Lock()
	notify := c.questionActions
	c.mu.Unlock()
	if notify != nil {
		notify(agentID)
	}
}

// All mutable question and dispatch state belongs to agentState.mu.
type asyncQuestion struct {
	data   QuestionRequestData
	req    *IncomingRequest
	scope  activityScope
	order  uint64
	seq    int64
	closed string
}

type asyncAnswerDispatch struct {
	question        *asyncQuestion
	requestID, mode string
	committed       bool
	done            chan struct{}
	stopping        chan struct{}
	promptResult    chan bool
}

// QuestionActionConflict projects the action rendered by a refreshed card or
// a terminal outcome for a stale response. Neither carries submitted text.
type QuestionActionConflict struct {
	Message, AnswerMode, Outcome string
}

func (e *QuestionActionConflict) Error() string { return e.Message }

func (c *ChatRuntime) onAsyncQuestionRequest(as *agentState, req *IncomingRequest, mode string, sessionID *string) {
	refuse := func(scope activityScope, reason string) {
		slog.Warn("runtime: async question refused", "agent", as.agentID, "generation", as.generation, "reason", reason)
		// Any decline or cancel result can send model feedback (TS-04.R119).
		ctx, cancel := context.WithTimeout(context.Background(), asyncQuestionCloseDeadline)
		defer cancel()
		_ = req.respondBoundedError(ctx, -32602, "Chuck does not support async questions")
		c.noteQuestionNotShown(as, scope)
	}
	scope := activityScope{}
	known := false
	if sessionID != nil && *sessionID != "" {
		scope, known = as.scopeFor(*sessionID)
	}
	as.mu.Lock()
	if scope.ActivityID == "" {
		scope.TurnID = as.turn.execTurnID
	}
	as.mu.Unlock()
	if !known || scope.ActivityID != "" || mode != "form" || len(req.Params) > maxQuestionParams {
		refuse(scope, "unsupported_scope_or_form")
		return
	}
	if as.adapter == nil || as.adapter.Type() != "codex-acp" || as.adapterInfo.Artifact != backend.CodexACPPatchedSHA256 ||
		as.store == nil || as.processBirth.IsZero() {
		refuse(scope, "unverified_codex_session")
		return
	}
	data, reason := normalizeAsyncQuestion(req.Params)
	if reason != "" {
		refuse(scope, reason)
		return
	}
	turn, err := as.store.ReadConversationTurn(as.agentID, as.generation)
	if err != nil || turn.Kind != state.TurnOriginPerson || turn.TurnID != scope.TurnID || !as.unmanagedQuestionOwner() {
		refuse(scope, "noninteractive_turn")
		return
	}
	data.QuestionID, err = newQuestionID()
	if err != nil {
		refuse(scope, "question_id_unavailable")
		return
	}
	as.mu.Lock()
	if len(as.asyncQuestions) >= asyncQuestionLimit || as.loadReplay || !as.steering ||
		as.sessionID != *sessionID || !as.asyncQuestionTurnLocked(scope.TurnID) {
		as.mu.Unlock()
		refuse(scope, "stale_turn_or_question_limit")
		return
	}
	as.turn.pendingSeq++
	q := &asyncQuestion{data: data, req: req, scope: scope, order: as.turn.pendingSeq}
	if as.asyncQuestions == nil {
		as.asyncQuestions = map[string]*asyncQuestion{}
	}
	as.asyncQuestions[data.QuestionID] = q
	as.mu.Unlock()

	ev, retained := c.emitChecked(as, scope, EvQuestionRequest, data, true)
	as.mu.Lock()
	if !retained && as.asyncQuestions[data.QuestionID] == q {
		delete(as.asyncQuestions, data.QuestionID)
		as.mu.Unlock()
		refuse(scope, "question_commit_failed")
		return
	}
	if q.seq == 0 && as.asyncQuestions[data.QuestionID] == q {
		as.forgetAsyncQuestionLocked(q, QuestionCancelled)
		as.mu.Unlock()
		c.recordAsyncQuestionClose(as, q, ev.Seq, QuestionResolvedData{Outcome: QuestionCancelled}, true)
		return
	}
	as.mu.Unlock()
}

func (as *agentState) unmanagedQuestionOwner() bool {
	decision, err := as.store.DecideTurnAdmission(state.TurnAdmissionRequest{
		AgentID: as.agentID, Check: state.AdmitQuotaUnassigned,
	})
	return err == nil && decision.Allowed
}

func (as *agentState) asyncQuestionTurnLocked(turnID string) bool {
	return as.hasBegunTurnLocked() && as.turn.execTurnID == turnID &&
		as.turn.promptSettlement == nil && as.turn.cancelledTurnSeq != as.turn.turnSeq &&
		!as.turnUnavailableLocked()
}

func (as *agentState) commitAsyncQuestion(questionID string, seq int64) bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	q := as.asyncQuestions[questionID]
	if q == nil || q.closed != "" || !as.asyncQuestionTurnLocked(q.scope.TurnID) {
		return false
	}
	q.seq = seq
	return true
}

func (as *agentState) asyncQuestionModeLocked(q *asyncQuestion) string {
	switch {
	case q.closed != "" || as.turnUnavailableLocked() || as.asyncDispatch != nil:
		return ""
	case as.asyncQuestionTurnLocked(q.scope.TurnID):
		return QuestionModeSteer
	case !as.turn.turnActive:
		return QuestionModeFollowUp
	default:
		return ""
	}
}

func (as *agentState) forgetAsyncQuestionLocked(q *asyncQuestion, outcome string) {
	id := q.data.QuestionID
	delete(as.asyncQuestions, id)
	q.closed = outcome
	if as.asyncQuestionResults == nil {
		as.asyncQuestionResults = map[string]string{}
	}
	as.asyncQuestionResults[id] = outcome
	as.asyncQuestionHistory = append(as.asyncQuestionHistory, id)
	if len(as.asyncQuestionHistory) > 64 {
		delete(as.asyncQuestionResults, as.asyncQuestionHistory[0])
		as.asyncQuestionHistory = as.asyncQuestionHistory[1:]
	}
}

func (c *ChatRuntime) recordAsyncQuestionClose(as *agentState, q *asyncQuestion, seq int64, data QuestionResolvedData, reply bool) {
	data.QuestionID = q.data.QuestionID
	if seq != 0 {
		c.emitChecked(as, q.scope, EvQuestionResolved, data, true)
	}
	c.touchQuestionActions(as.agentID)
	slog.Info("runtime: async question settled", "agent", as.agentID, "generation", as.generation,
		"turn", q.scope.TurnID, "question", data.QuestionID, "request_id", data.RequestID, "outcome", data.Outcome)
	if reply {
		ctx, cancel := context.WithTimeout(context.Background(), asyncQuestionCloseDeadline)
		defer cancel()
		code := -32602
		if data.Outcome == QuestionWithdrawn {
			code = -32800
		}
		_ = q.req.respondBoundedError(ctx, code, "Chuck closed the question")
	}
}

func (c *ChatRuntime) closeAsyncQuestions(as *agentState, outcome, keepTurn string, reply bool) bool {
	as.mu.Lock()
	var closed []*asyncQuestion
	for _, q := range as.asyncQuestions {
		if keepTurn != "" && (q.scope.TurnID == keepTurn ||
			as.asyncDispatch != nil && as.asyncDispatch.question == q && as.asyncDispatch.mode == QuestionModeFollowUp) {
			continue
		}
		if d := as.asyncDispatch; d != nil && d.question == q {
			// Before write, a close fences the worker. After write, the
			// receipt decides whether the answer actually arrived.
			if q.closed == "" {
				q.closed = outcome
			}
			continue
		}
		as.forgetAsyncQuestionLocked(q, outcome)
		closed = append(closed, q)
	}
	as.mu.Unlock()
	for _, q := range closed {
		c.recordAsyncQuestionClose(as, q, q.seq, QuestionResolvedData{Outcome: outcome}, reply)
	}
	return len(closed) != 0
}

func (c *ChatRuntime) supersedeAsyncQuestions(as *agentState, keepTurn string) {
	c.closeAsyncQuestions(as, QuestionSuperseded, keepTurn, true)
}

func (c *ChatRuntime) withdrawAsyncQuestion(as *agentState, requestID json.RawMessage) {
	as.mu.Lock()
	for _, q := range as.asyncQuestions {
		if !jsonEqual(q.req.ID, requestID) {
			continue
		}
		if d := as.asyncDispatch; d != nil && d.question == q {
			if q.closed == "" {
				q.closed = QuestionWithdrawn
			}
			as.mu.Unlock()
			return
		}
		as.forgetAsyncQuestionLocked(q, QuestionWithdrawn)
		as.mu.Unlock()
		c.recordAsyncQuestionClose(as, q, q.seq, QuestionResolvedData{Outcome: QuestionWithdrawn}, true)
		return
	}
	as.mu.Unlock()
}

func (c *ChatRuntime) answerAsyncQuestion(ctx context.Context, as *agentState, q *asyncQuestion, outcome, action, mode string, answers map[string]json.RawMessage) (string, error) {
	stale := func(outcome string) (string, error) {
		return "", &QuestionActionConflict{Message: "That question is no longer pending", Outcome: outcome}
	}
	if q == nil {
		return stale(outcome)
	}
	var text string
	var recorded map[string]any
	switch action {
	case "answer":
		var invalid *InvalidAnswerError
		text, recorded, invalid = encodeAsyncQuestionAnswer(q.data.Fields, answers)
		if invalid != nil {
			return "", invalid
		}
		if !as.unmanagedQuestionOwner() {
			return "", &QuestionActionConflict{Message: "A managed run now owns this chat"}
		}
		if err := as.journal.Admit(); err != nil {
			return "", err
		}
	case "skip":
	default:
		return "", &InvalidAnswerError{Field: "action", Reason: "must be answer or skip"}
	}
	as.mu.Lock()
	id := q.data.QuestionID
	if as.asyncQuestions[id] != q || q.closed != "" || q.seq == 0 || as.turnUnavailableLocked() {
		outcome := as.asyncQuestionResults[id]
		as.mu.Unlock()
		return stale(outcome)
	}
	if action == "skip" {
		if as.asyncDispatch != nil && as.asyncDispatch.question == q {
			as.mu.Unlock()
			return "", &QuestionActionConflict{Message: "An answer is already being sent"}
		}
		as.forgetAsyncQuestionLocked(q, QuestionSkipped)
		as.mu.Unlock()
		c.recordAsyncQuestionClose(as, q, q.seq, QuestionResolvedData{Outcome: QuestionSkipped}, true)
		return QuestionSkipped, nil
	}
	current := as.asyncQuestionModeLocked(q)
	if current == "" || mode != current || as.editBlocksLocked("") || as.quotaBlocked || as.turn.quotaContinuation || len(as.turn.pending) != 0 {
		as.mu.Unlock()
		return "", &QuestionActionConflict{Message: "The question action changed or the chat is busy settling input. Refresh the card and try again.", AnswerMode: current}
	}
	if mode == QuestionModeFollowUp && !as.turn.steerFallback.message().empty() {
		as.mu.Unlock()
		return "", &QuestionActionConflict{Message: "Send or withdraw queued input before starting a follow-up", AnswerMode: current}
	}
	d := &asyncAnswerDispatch{question: q, mode: mode, done: make(chan struct{}), stopping: make(chan struct{})}
	as.asyncDispatch = d
	as.mu.Unlock()
	worker := as.ctx
	cancel := func() {}
	if mode == QuestionModeSteer {
		worker, cancel = context.WithTimeout(worker, c.asyncAnswerTimeout)
	}
	result := make(chan error, 1)
	go func() {
		defer cancel()
		result <- c.dispatchAsyncAnswer(worker, as, d, text, recorded)
	}()
	c.touchQuestionActions(as.agentID)
	select {
	case err := <-result:
		if err != nil {
			return "", err
		}
		return QuestionAnswered, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (c *ChatRuntime) dispatchAsyncAnswer(ctx context.Context, as *agentState, d *asyncAnswerDispatch, text string, recorded map[string]any) error {
	q := d.question
	if d.mode == QuestionModeFollowUp {
		return c.dispatchAsyncFollowUp(ctx, as, d, text, recorded)
	}
	requestID, err := newQuestionID()
	if err != nil {
		return c.settleAsyncAnswer(as, d, "failed", nil, true, false)
	}
	d.requestID = "answer_" + strings.TrimPrefix(requestID, "q_")
	raw, _ := json.Marshal(Message{Text: text})
	answers, _ := json.Marshal(recorded)
	receipt := state.AttachmentReceipt{AgentID: as.agentID, RequestID: d.requestID, MessageJSON: string(raw), OriginalJSON: string(answers), Action: "steer"}
	claimed, err := as.store.ClaimQuestionInput(ctx, receipt, q.data.QuestionID, q.scope.TurnID)
	if err != nil || !claimed {
		return c.refuseAsyncAnswer(as, d, err)
	}
	c.touchState(as.agentID)
	owner := state.QuestionDispatchOwner{Generation: as.generation, ProviderScope: as.quotaScope,
		PID: as.pgid, Birth: as.processBirth, GroupQualified: as.questionGroupQualified}
	beforeWrite := func() error {
		ok, err := as.store.MarkQuestionDispatch(ctx, as.agentID, d.requestID, as.sessionID, owner)
		if err != nil || !ok {
			return errPromptNotRecorded
		}
		as.mu.Lock()
		defer as.mu.Unlock()
		if as.asyncDispatch != d || q.closed != "" || ctx.Err() != nil ||
			as.asyncQuestions[q.data.QuestionID] != q || !as.asyncQuestionTurnLocked(q.scope.TurnID) ||
			as.quotaBlocked || len(as.turn.pending) != 0 || as.editBlocksLocked("") {
			return ErrTurnInFlight
		}
		d.committed = true
		return nil
	}
	res, callErr := as.transport.callWithWriteDeadline(ctx, steeringMethod, map[string]any{
		"sessionId": as.sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": text}},
		"_meta":     map[string]any{"steering": map[string]any{"idleBehavior": "promptRequired"}},
	}, beforeWrite)
	steered, _ := mapSteerResult(res, callErr)
	var rpcErr *rpcError
	peerError := errors.As(callErr, &rpcErr)
	var peerResult struct {
		Outcome string `json:"outcome"`
	}
	peerFailed := callErr == nil && json.Unmarshal(res, &peerResult) == nil && peerResult.Outcome == "failed"
	as.mu.Lock()
	teardownWon := d.committed && (as.stopping || as.stopped)
	as.mu.Unlock()
	switch {
	case teardownWon:
		return c.settleAsyncAnswer(as, d, "unknown", nil, false, true)
	case !d.committed, steered == steerPromptRequired:
		return c.settleAsyncAnswer(as, d, "failed", nil, true, true)
	case steered == SteerInjected:
		return c.settleAsyncAnswer(as, d, "submitted", recorded, true, true)
	case peerError && (rpcErr.Code == -32601 || rpcErr.Code == -32602):
		return c.settleAsyncAnswer(as, d, "failed", nil, true, true)
	case peerError || peerFailed:
		return c.settleAsyncAnswer(as, d, "unknown", nil, true, true)
	default:
		return c.settleAsyncAnswer(as, d, "unknown", nil, false, true)
	}
}

func (c *ChatRuntime) refuseAsyncAnswer(as *agentState, d *asyncAnswerDispatch, cause error) error {
	// An interrupted receipt commit can report failure after retention. A
	// reread of this attempt can settle it as refused before any frame exists.
	var claimed bool
	if d.requestID != "" && cause != nil {
		receipt, err := as.store.AttachmentReceipt(as.agentID, d.requestID)
		claimed = err == nil && receipt.Delivery == "claimed"
	}
	err := c.settleAsyncAnswer(as, d, "failed", nil, true, claimed)
	var conflict *QuestionActionConflict
	if !errors.As(err, &conflict) || conflict.Outcome != "" {
		return err
	}
	switch {
	case errors.Is(cause, state.ErrQuotaConflict):
		conflict.Message = "Quota is blocking this chat. Your answer is still in the card."
	case errors.Is(cause, state.ErrQuestionQueuePending):
		conflict.Message = "Queued chat input has the next turn. Your answer is still in the card."
	case errors.Is(cause, state.ErrQuotaOwner):
		conflict.Message = "A managed run now owns this chat. Your answer is still in the card."
	}
	return err
}

func (c *ChatRuntime) settleAsyncAnswer(as *agentState, d *asyncAnswerDispatch, delivery string, recorded map[string]any, drained, claimed bool) error {
	q := d.question
	if claimed {
		saved, err := as.store.SettleQuestionInput(as.agentID, d.requestID, delivery, drained)
		if err != nil || !saved {
			drained = false
			delivery = "unknown"
			recorded = nil
		}
	}
	as.mu.Lock()
	outcome := q.closed
	switch delivery {
	case "submitted":
		outcome = QuestionAnswered
	case "unknown":
		outcome = QuestionDeliveryUnknown
	}
	if outcome == "" && (as.stopping || as.stopped) {
		outcome = QuestionCancelled
	}
	if outcome != "" {
		as.forgetAsyncQuestionLocked(q, outcome)
	}
	as.mu.Unlock()
	if outcome != "" {
		c.recordAsyncQuestionClose(as, q, q.seq, QuestionResolvedData{Outcome: outcome, RequestID: d.requestID, Answers: recorded}, drained)
	}
	if !drained {
		c.retireAsyncAnswer(as, d)
	}
	as.mu.Lock()
	if as.asyncDispatch == d && drained {
		as.asyncDispatch = nil
	}
	var next Message
	var nextTurn string
	if drained && !as.turn.turnActive {
		next, nextTurn = as.reserveHeldSuccessorLocked()
	}
	if drained {
		close(d.done)
	}
	mode := as.asyncQuestionModeLocked(q)
	as.mu.Unlock()
	c.touchQuestionActions(as.agentID)
	c.touchState(as.agentID)
	if !next.empty() {
		go c.runReservedHeld(as, next, nextTurn)
	}
	switch outcome {
	case QuestionAnswered:
		return nil
	case QuestionDeliveryUnknown:
		return &QuestionActionConflict{Message: "Chuck could not confirm delivery of your answer", Outcome: outcome}
	case "":
		return &QuestionActionConflict{Message: "Your answer was not sent. Review the current action and try again.", AnswerMode: mode}
	default:
		return &QuestionActionConflict{Message: "That question is no longer pending", Outcome: outcome}
	}
}
