package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// The person's chat follow-ups wait in the durable receipt store, at most
// state.ChatQueueCapacity per conversation, and the per-agent turn gate drains
// them oldest first (FS-03.R132–R135, TS-01.R54, TS-02.R73). The live
// generation owns its entries: Stop, exit and replacement release them for
// individual recovery and a restarted dashboard starts with an empty queue.

func (as *agentState) queueGeneration() string {
	if as.generation != "" {
		return as.generation
	}
	return "g_live_" + as.agentID
}

// queueHeadLocked returns the oldest pending entry this generation owns.
func (as *agentState) queueHeadLocked() (state.AttachmentReceipt, bool) {
	if as.store == nil {
		return state.AttachmentReceipt{}, false
	}
	head, err := as.store.ChatQueueHead(as.agentID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			slog.Warn("runtime: read chat queue head", "agent", boundedMessageIdentity(as.agentID), "err", err)
		}
		return state.AttachmentReceipt{}, false
	}
	return head, head.QueueGeneration == as.queueGeneration()
}

func (as *agentState) queuePendingLocked() bool {
	_, ok := as.queueHeadLocked()
	return ok
}

// queuedMessage is the deliverable revision of a queue receipt.
func queuedMessage(rec state.AttachmentReceipt) (Message, error) {
	var m Message
	if err := json.Unmarshal([]byte(rec.MessageJSON), &m); err != nil {
		return Message{}, err
	}
	m.RequestID, m.HeldID, m.revision, m.afterSeq = rec.RequestID, rec.QueueEntryID, rec.Revision, rec.AfterSeq
	m.StatusCheck = rec.InputKind == state.SideChatStatusKind
	return m, nil
}

// ensureMessageReceipt gives a person's message a durable prepared receipt
// when its caller did not create one, so every queued entry has one owner.
func (c *ChatRuntime) ensureMessageReceipt(as *agentState, m *Message) error {
	if as.store == nil {
		return nil
	}
	if m.RequestID == "" {
		m.RequestID = "rt_" + rand.Text()
	} else if _, err := as.store.AttachmentReceipt(as.agentID, m.RequestID); err == nil {
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return as.store.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: as.agentID, RequestID: m.RequestID, PayloadHash: "runtime:" + m.RequestID, MessageJSON: string(data), Action: "prompt"})
}

// SendMessageOrHold is the person's chat Send (FS-03.R132). A free gate with
// no waiting entry starts the message at once; otherwise it joins the end of
// the queue within capacity. It reports whether the message was queued.
func (c *ChatRuntime) SendMessageOrHold(ctx context.Context, agentID string, message Message) (bool, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return false, err
	}
	message = message.copy()
	if _, err := c.messageContent(as, message); err != nil {
		return false, err
	}
	// Refuse before queueing too: a refused Send keeps the person's draft,
	// while a queued message would later fail out of sight (FS-03.R99).
	if err := c.admitAgainstEdit(agentID, message.RequestID); err != nil {
		return false, err
	}
	if err := as.journal.Admit(); err != nil {
		return false, err
	}
	if err := c.ensureMessageReceipt(as, &message); err != nil {
		return false, err
	}
	as.mu.Lock()
	if as.turnUnavailableLocked() {
		as.mu.Unlock()
		return false, ErrNoHandle
	}
	// Rechecked under the turn lock: an Edit reserved after the check above
	// refuses this input rather than queueing it (TS-01.R51).
	if as.editBlocksLocked(message.RequestID) {
		as.mu.Unlock()
		return false, ErrEditInProgress
	}
	if !as.queuePendingLocked() && as.turn.steerFallback.message().empty() {
		if turnID, claimed := as.claimTurnForLocked(message.RequestID); claimed {
			if err := as.claimDirectLocked(&message, turnID); err != nil {
				as.abandonReservationLocked()
				as.mu.Unlock()
				return false, err
			}
			as.mu.Unlock()
			if message.claimTurn != "" {
				// The receipt owns delivery from the claim forward. A slow or
				// failed marker must not hold the admission reply (TS-03.R99).
				go c.runReservedHeld(as, message, turnID)
				return false, nil
			}
			return false, c.runMessageTurn(as, message, turnID)
		}
	}
	if as.store == nil {
		as.mu.Unlock()
		return false, ErrTurnInFlight
	}
	manual := (as.quotaBlocked || as.turn.quotaContinuation) && (!as.turn.turnActive || as.turn.quotaContinuation) && !message.Recovery
	if _, err := as.store.QueueChatInput(agentID, message.RequestID, state.ChatEnqueue{Generation: as.queueGeneration(), AfterSeq: as.seq, Manual: manual}); err != nil {
		as.mu.Unlock()
		if errors.Is(err, state.ErrChatQueueFull) {
			return false, ErrChatQueueFull
		}
		return false, err
	}
	slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(agentID),
		"request_id", boundedMessageIdentity(message.RequestID), "operation", "queue", "delivery", "held", "reason", "accepted")
	// Waiting entries with a free gate: the blocker that stopped the drain has
	// cleared (history admitted above), or this is the person's manual retry
	// after a quota stop (FS-01.R43). The oldest entry starts, never this one
	// ahead of it.
	var next Message
	nextTurn := ""
	if !as.turn.turnActive && as.turn.steerFallback.message().empty() {
		next, nextTurn, _ = as.claimQueueEntryLocked(nil, false)
	}
	as.mu.Unlock()
	c.observeTransition(agentID, message.RequestID, "held")
	if !next.empty() {
		go c.runReservedHeld(as, next, nextTurn)
	}
	return true, nil
}

// claimDirectLocked fences a direct Send's receipt to the turn it reserved.
// A receipt that is not prepared keeps the legacy transition path.
func (as *agentState) claimDirectLocked(m *Message, turnID string) error {
	if as.store == nil || m.RequestID == "" {
		return nil
	}
	ok, err := as.store.ClaimDirectChatInput(as.agentID, m.RequestID, turnID)
	if err != nil {
		return err
	}
	if ok {
		m.claimTurn = turnID
	} else if m.StatusCheck {
		return state.ErrSideChatContextChanged
	}
	return nil
}

// claimQueueEntryLocked reserves a fresh turn for the oldest waiting input.
// Manual admission must match the exact displayed head. Install the reservation
// only after the durable claim yields usable input (INV §§5, 19).
func (as *agentState) claimQueueEntryLocked(manual *state.ChatManualAdmission, pendingOnly bool) (Message, string, error) {
	if as.store == nil || as.turnUnavailableLocked() || as.asyncDispatch != nil {
		return Message{}, "", nil
	}
	candidate := as.prospectiveTurnIDLocked()
	for range state.ChatQueueCapacity + 1 {
		claim := state.ChatQueueClaim{Generation: as.queueGeneration(), TurnID: candidate, Manual: manual, QuotaBlocked: as.quotaBlocked, PendingManualOnly: pendingOnly}
		if manual != nil {
			claim.HeldID, claim.Revision = manual.HeldID, manual.Revision
		}
		rec, ok, err := as.store.ClaimChatQueueHead(as.agentID, claim)
		if err != nil {
			if manual == nil && !errors.Is(err, state.ErrChatQueueChanged) {
				slog.Warn("runtime: claim chat queue head", "agent", boundedMessageIdentity(as.agentID), "err", err)
			}
			return Message{}, "", err
		}
		if !ok {
			return Message{}, "", nil
		}
		m, err := queuedMessage(rec)
		if err != nil {
			_, _ = as.store.ReleaseChatInputUnsent(as.agentID, rec.RequestID, candidate)
			if manual != nil {
				return Message{}, "", nil
			}
			continue
		}
		as.installReservationLocked()
		as.turn.resolved = nil
		as.quotaBlocked = false
		as.quotaBlockedGeneration = ""
		as.quotaBlockedTurnID = ""
		m.claimTurn = candidate
		return m, candidate, nil
	}
	return Message{}, "", nil
}

// observeTransition reports a committed queue transition (writing, settled,
// released) so the server can republish the queue and recovery projections.
// Production state is already written by the compare-and-set itself.
func (c *ChatRuntime) observeTransition(agentID, requestID, delivery string) {
	c.messageMu.RLock()
	fn := c.transitionObserver
	c.messageMu.RUnlock()
	if fn != nil {
		fn(agentID, requestID, delivery)
	}
}

// SetMessageTransitionObserver observes committed queue transitions.
func (c *ChatRuntime) SetMessageTransitionObserver(fn func(agentID, requestID, delivery string)) {
	c.messageMu.Lock()
	c.transitionObserver = fn
	c.messageMu.Unlock()
}

// errPromptNotRecorded is the pre-write hook's refusal: the writing commit
// did not succeed, so no byte of the prompt frame was written.
var errPromptNotRecorded = errors.New("runtime: prompt delivery not recorded")

// releaseClaimUnsent releases an exact claim nothing was written for, and
// appends a prompt_unsent settlement when the journal accepts it so
// transcript-only readers also hide the claim's hidden event (TS-01.R54).
func (c *ChatRuntime) releaseClaimUnsent(as *agentState, requestID, claimTurn, reason string) error {
	if as.store == nil || claimTurn == "" {
		return nil
	}
	ok, err := as.store.ReleaseChatInputUnsent(as.agentID, requestID, claimTurn)
	if err != nil {
		slog.Warn("runtime: release unsent chat input", "agent", boundedMessageIdentity(as.agentID), "request_id", boundedMessageIdentity(requestID), "err", err)
		return err
	}
	if ok {
		slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(as.agentID),
			"request_id", boundedMessageIdentity(requestID), "operation", "prompt", "delivery", "released", "reason", reason)
		hidden := as.takePendingWrite(requestID)
		if unsent, ok := c.emitCheckedOpts(as, activityScope{}, EvPromptUnsent, PromptReceiptData{RequestID: requestID}, false, true); ok {
			hidden = append(hidden, unsent)
		}
		if len(hidden) > 0 && as.journal != nil {
			for i := range hidden {
				hidden[i] = sequencePlaceholder(hidden[i])
			}
			as.journal.PublishDeferred(hidden, as.hub.Publish)
		}
		c.observeTransition(as.agentID, requestID, "released")
	}
	return nil
}

// claimSettleRetry bounds the wait between attempts to establish an
// unconfirmed claim's outcome; claimRepairWindow bounds how long a claim whose
// turn Stop or exit took is still repaired live before restart repair owns it.
const (
	claimSettleInitial = 50 * time.Millisecond
	claimSettleMax     = 2 * time.Second
	claimRepairWindow  = 10 * time.Minute
)

// settleUnwrittenClaim establishes which state an unwritten claim reached
// before its turn may end (TS-01.R54 step 4). A surviving writing receipt is
// a possible write and settles unknown; a surviving claimed receipt is
// released as unsent; any other state was settled by its owner. While the
// receipt cannot be read or settled the turn stays fenced, so no following
// turn starts on missing evidence. It reports false when Stop, exit or a
// fence took the turn first; that owner settles the turn, and the claim keeps
// being repaired after it so recovery does not wait for a restart.
func (c *ChatRuntime) settleUnwrittenClaim(as *agentState, turnID, requestID, claimTurn, reason string) bool {
	if as.store == nil || claimTurn == "" {
		return true
	}
	wait := claimSettleInitial
	for {
		if c.trySettleUnwrittenClaim(as, requestID, claimTurn, reason) {
			return true
		}
		if as.isStopped() || !as.canStartTurn(turnID) {
			go c.repairStrandedClaim(as, requestID, claimTurn, reason)
			return false
		}
		select {
		case <-as.ctx.Done():
			go c.repairStrandedClaim(as, requestID, claimTurn, reason)
			return false
		case <-as.transport.Done():
			go c.repairStrandedClaim(as, requestID, claimTurn, reason)
			return false
		case <-time.After(wait):
		}
		wait = min(wait*2, claimSettleMax)
	}
}

// trySettleUnwrittenClaim makes one attempt and reports whether the exact
// claim's outcome is now durable.
func (c *ChatRuntime) trySettleUnwrittenClaim(as *agentState, requestID, claimTurn, reason string) bool {
	for attempt := 0; attempt < 2; attempt++ {
		rec, err := as.store.AttachmentReceipt(as.agentID, requestID)
		switch {
		case errors.Is(err, state.ErrNotFound):
			return true
		case err != nil:
			slog.Warn("runtime: reread unconfirmed chat claim", "agent", boundedMessageIdentity(as.agentID), "request_id", boundedMessageIdentity(requestID), "err", err)
			return false
		case rec.ClaimTurnID != claimTurn:
			return true
		case rec.Delivery == "writing":
			if c.settleWritten(as, requestID, claimTurn, "unknown", reason) != nil {
				return false
			}
			// Reread before publication in case the exact update lost.
		case rec.Delivery == "unknown":
			// The unknown receipt makes the prompt visible with its duplicate
			// warning (FS-03.R100).
			c.publishWritten(as, requestID)
			return true
		case rec.Delivery == "claimed":
			if c.releaseClaimUnsent(as, requestID, claimTurn, reason) != nil {
				return false
			}
			// Reread: the release, or a concurrent owner, settled it.
		default:
			return true
		}
	}
	return false
}

// repairStrandedClaim keeps settling a claim after Stop or exit took its turn,
// so the message reaches recovery once the store recovers (FS-03.R134).
func (c *ChatRuntime) repairStrandedClaim(as *agentState, requestID, claimTurn, reason string) {
	deadline := time.Now().Add(claimRepairWindow)
	wait := claimSettleInitial
	for time.Now().Before(deadline) {
		if c.trySettleUnwrittenClaim(as, requestID, claimTurn, reason) {
			return
		}
		time.Sleep(wait)
		wait = min(wait*2, claimSettleMax)
	}
	slog.Warn("runtime: unsettled chat claim left for restart repair", "agent", boundedMessageIdentity(as.agentID), "request_id", boundedMessageIdentity(requestID))
}

func (as *agentState) addPendingWrite(requestID string, ev Event) {
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.pendingWrites == nil {
		as.pendingWrites = map[string][]Event{}
	}
	as.pendingWrites[requestID] = append(as.pendingWrites[requestID], ev)
}

func (as *agentState) takePendingWrite(requestID string) []Event {
	as.mu.Lock()
	defer as.mu.Unlock()
	events := as.pendingWrites[requestID]
	delete(as.pendingWrites, requestID)
	return events
}

// sequencePlaceholder is the content-free record readers substitute for a
// hidden prompt or delivery marker, keeping live sequence continuity.
func sequencePlaceholder(ev Event) Event {
	ev.Type, ev.Data = EvSteerResolution, nil
	return ev
}

// publishWritten makes a claimed prompt's hidden user event and marker live
// and searchable after the writing commit. index_pending clears only after
// the index accepted the prompt; startup repair retries otherwise.
func (c *ChatRuntime) publishWritten(as *agentState, requestID string) {
	events := as.takePendingWrite(requestID)
	if len(events) == 0 || as.journal == nil {
		return
	}
	for i, ev := range events {
		if ev.Type == EvUserPrompt {
			var prompt UserPromptData
			if json.Unmarshal(ev.Data, &prompt) == nil {
				prompt.Delivery = ""
				events[i].Data, _ = json.Marshal(prompt)
			}
			continue
		}
		events[i] = sequencePlaceholder(ev)
	}
	if as.journal.PublishDeferred(events, as.hub.Publish) && as.store != nil {
		if err := as.store.ClearChatIndexPending(as.agentID, requestID); err != nil {
			slog.Warn("runtime: clear chat index pending", "agent", boundedMessageIdentity(as.agentID), "request_id", boundedMessageIdentity(requestID), "err", err)
		}
	}
}

// settleWritten settles an exact writing receipt from the turn classifier.
func (c *ChatRuntime) settleWritten(as *agentState, requestID, claimTurn, delivery, reason string) error {
	if as.store == nil || claimTurn == "" {
		return nil
	}
	ok, err := as.store.SettleChatInputWritten(as.agentID, requestID, claimTurn, delivery)
	if err != nil {
		slog.Warn("runtime: settle chat input", "agent", boundedMessageIdentity(as.agentID), "request_id", boundedMessageIdentity(requestID), "err", err)
		return err
	}
	if ok {
		slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(as.agentID),
			"request_id", boundedMessageIdentity(requestID), "operation", "prompt", "delivery", delivery, "reason", reason)
		c.observeTransition(as.agentID, requestID, delivery)
	}
	return nil
}

// markWriting is the pre-write commit (TS-01.R54 step 4). It reports
// whether the exact claim reached writing. A false result with unconfirmed
// set means the commit outcome is unknown; the caller establishes it with
// settleUnwrittenClaim after leaving the write slot, and no byte is sent.
func (c *ChatRuntime) markWriting(as *agentState, turnID, requestID, claimTurn string, files []attachment.Descriptor, answer *asyncAnswerDispatch) (wrote, unconfirmed bool, refusal error) {
	if c.beforePromptWrite != nil {
		c.beforePromptWrite(requestID)
	}
	// The final check: a Cancel, Stop, exit or fence that won first leaves the claim
	// unwritten.
	as.mu.Lock()
	if !as.turn.turnActive || as.turn.execTurnID != turnID || as.turnUnavailableLocked() ||
		as.turn.cancelledTurnSeq != 0 && as.turn.cancelledTurnSeq == as.turn.turnSeq {
		as.mu.Unlock()
		return false, false, nil
	}
	// A close that won the exact follow-up claim before this point leaves
	// the receipt claimed, so the unsent path can settle it as failed.
	if answer != nil && (as.asyncDispatch != answer || answer.requestID != requestID ||
		as.asyncQuestions[answer.question.data.QuestionID] != answer.question || answer.question.closed != "") {
		as.mu.Unlock()
		return false, false, nil
	}
	if as.adapter.Type() == antigravityBackendType {
		if err := checkAntigravityAttachmentInput(as.caps, files); err != nil {
			as.mu.Unlock()
			return false, false, err
		}
	}
	as.mu.Unlock()
	ok, err := as.store.MarkChatInputWriting(as.agentID, requestID, claimTurn)
	if err != nil {
		return false, true, nil
	}
	if ok {
		c.observeTransition(as.agentID, requestID, "writing")
	}
	return ok, false, nil
}

// writtenDelivery classifies a written prompt's result: correlated output or
// a successful completion proves consumption; anything else is uncertain
// (TS-01.R54, FS-03.R100).
func writtenDelivery(as *agentState, turnID string, result json.RawMessage) string {
	if as.turnAnswered(turnID) {
		return "submitted"
	}
	_, failed := decodeSessionFailureRecord(result)
	if promptOutcome(result) == TurnCompleted && !failed {
		return "submitted"
	}
	return "unknown"
}

// canContinueAfterLead checks whether a turn can still send its continuation
// after a successful command result (COMPACT-WAIT-1).
func (c *ChatRuntime) canContinueAfterLead(as *agentState, turnID string) bool {
	as.mu.Lock()
	cancelled := as.turn.cancelledTurnSeq != 0 && turnID == fmt.Sprintf("t_%012d", as.turn.cancelledTurnSeq)
	as.mu.Unlock()
	return !cancelled && as.canStartTurn(turnID)
}

// errLeadEnded refuses a continuation write after its command ended the turn.
var errLeadEnded = errors.New("runtime: turn ended with its queued command")

// releaseQueue releases every waiting entry of this generation for
// individual recovery after admission closed (FS-03.R134).
func (c *ChatRuntime) releaseQueue(as *agentState) {
	if as.store == nil {
		return
	}
	ids, err := as.store.ReleaseChatQueue(as.agentID, as.queueGeneration())
	if err != nil {
		slog.Warn("runtime: release chat queue", "agent", boundedMessageIdentity(as.agentID), "err", err)
		return
	}
	for _, id := range ids {
		slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(as.agentID),
			"request_id", boundedMessageIdentity(id), "operation", "queue", "delivery", "released", "reason", "teardown")
		c.observeTransition(as.agentID, id, "released")
	}
}

// WithdrawHeld drops the agent's only waiting follow-up, if any.
func (c *ChatRuntime) WithdrawHeld(agentID string) error {
	_, _, err := c.WithdrawHeldExpected(agentID, "")
	return err
}

// WithdrawHeldExpected withdraws one waiting entry for recovery. A legacy
// call without an ID refuses when more than one entry could be meant
// (TS-03.R99).
func (c *ChatRuntime) WithdrawHeldExpected(agentID, expectedID string) (Message, bool, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return Message{}, false, err
	}
	if as.store == nil {
		return Message{}, false, nil
	}
	if expectedID == "" {
		queue, err := as.store.ChatQueue(agentID)
		if err != nil {
			return Message{}, false, err
		}
		pending := []state.AttachmentReceipt{}
		for _, rec := range queue {
			if rec.Delivery == "held" {
				pending = append(pending, rec)
			}
		}
		if len(pending) == 0 {
			return Message{}, false, nil
		}
		if len(pending) > 1 {
			return Message{}, false, ErrHeldChanged
		}
		expectedID = pending[0].QueueEntryID
	}
	rec, _, _, err := as.store.WithdrawChatQueueEntry(agentID, state.ChatWithdrawal{HeldID: expectedID}, false)
	if errors.Is(err, state.ErrChatQueueChanged) {
		return Message{}, false, ErrHeldChanged
	}
	if err != nil {
		return Message{}, false, err
	}
	slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(agentID),
		"request_id", boundedMessageIdentity(rec.RequestID), "operation", "withdraw", "delivery", "released", "reason", "withdrawn")
	m, err := queuedMessage(rec)
	return m, err == nil, err
}

// Held returns the head's text and the transcript sequence it followed.
func (c *ChatRuntime) Held(agentID string) (string, int64, error) {
	m, seq, err := c.HeldMessage(agentID)
	return m.Text, seq, err
}

func (c *ChatRuntime) HeldMessage(agentID string) (Message, int64, error) {
	m, seq, _, err := c.HeldSnapshot(agentID)
	return m, seq, err
}

// HeldSnapshot projects the oldest waiting entry for legacy single-hold
// readers (TS-03.R99).
func (c *ChatRuntime) HeldSnapshot(agentID string) (Message, int64, string, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return Message{}, 0, "", err
	}
	head, ok := as.queueHeadLocked()
	if !ok {
		return Message{}, 0, "", nil
	}
	m, err := queuedMessage(head)
	if err != nil {
		return Message{}, 0, "", nil
	}
	return m, head.AfterSeq, head.QueueEntryID, nil
}

// SendNow starts the displayed head as an ordinary turn when no turn holds the
// gate, without capacity or steering capability (FS-03.R132, TS-01.R54). The
// admission row lets a replay of requestID find the head it admitted. A turn
// holding the gate refuses with ErrTurnActive; a stale head with
// ErrHeldChanged.
func (c *ChatRuntime) SendNow(ctx context.Context, agentID, requestID, heldID string, revision int64) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}
	if as.store == nil {
		return ErrNothingHeld
	}
	if err := c.admitAgainstEdit(agentID, ""); err != nil {
		return err
	}
	if err := as.journal.Admit(); err != nil {
		return err
	}
	as.mu.Lock()
	if as.turnUnavailableLocked() {
		as.mu.Unlock()
		return ErrNoHandle
	}
	head, err := as.store.ChatQueueHead(agentID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		as.mu.Unlock()
		return err
	}
	if errors.Is(err, state.ErrNotFound) || head.QueueGeneration != as.queueGeneration() || head.QueueEntryID != heldID || head.Revision != revision {
		as.mu.Unlock()
		return ErrHeldChanged
	}
	if as.turn.turnActive && !as.turn.quotaContinuation || !as.turn.steerFallback.message().empty() {
		as.mu.Unlock()
		return ErrTurnActive
	}
	manual := state.ChatManualAdmission{RequestID: requestID, Generation: as.queueGeneration(), HeldID: heldID, Revision: revision, SendNow: true}
	if as.turn.turnActive {
		_, err := as.store.RequestChatManualAdmission(agentID, manual)
		as.mu.Unlock()
		if errors.Is(err, state.ErrChatQueueChanged) {
			return ErrHeldChanged
		}
		return err
	}
	next, nextTurn, err := as.claimQueueEntryLocked(&manual, false)
	as.mu.Unlock()
	if errors.Is(err, state.ErrChatQueueChanged) {
		return ErrHeldChanged
	}
	if err != nil {
		return err
	}
	if next.empty() {
		_, _, _, err := as.store.ChatQueueAdmission(agentID, requestID)
		if err == nil {
			return nil
		}
		if !errors.Is(err, state.ErrNotFound) {
			return err
		}
		return ErrHeldChanged
	}
	go c.runReservedHeld(as, next, nextTurn)
	return nil
}

// ReconsiderQuotaChatQueue handles a dispatcher settlement that follows a
// declined start, after the runtime has released its reservation.
func (r *Registry) ReconsiderQuotaChatQueue(agentID, generation string) {
	if r.chat == nil {
		return
	}
	as, err := r.chat.lookup(agentID)
	if err != nil || as.generation != generation {
		return
	}
	as.mu.Lock()
	var next Message
	var turn string
	if !as.turn.turnActive && as.turn.steerFallback.message().empty() {
		next, turn, _ = as.claimQueueEntryLocked(nil, true)
	}
	as.mu.Unlock()
	r.chat.runReservedHeld(as, next, turn)
}
