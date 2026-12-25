package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const quotaSettlementError = "Quota recovery state could not be saved. Retry after restoring local storage."

func (c *ChatRuntime) settleTurnQuota(as *agentState, turnID string, outcome TurnOutcome, quota *QuotaEvidence) error {
	c.mu.Lock()
	settle := c.quotaSettlement
	c.mu.Unlock()
	if settle == nil {
		return nil
	}
	return settle(as.agentID, as.generation, turnID, quota, outcome == TurnCompleted)
}

func boundRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// SetQuotaSettlement commits quota state before owner settlement and successor
// admission. The server resolves ownership; the runtime owns the exact turn.
func (c *ChatRuntime) SetQuotaSettlement(fn func(string, string, string, *QuotaEvidence, bool) error) {
	c.mu.Lock()
	c.quotaSettlement = fn
	c.mu.Unlock()
}

func (r *Registry) SetQuotaSettlement(fn func(string, string, string, *QuotaEvidence, bool) error) {
	if r != nil && r.chat != nil {
		r.chat.SetQuotaSettlement(fn)
	}
}

// RunQuotaCheck runs one isolated check on the chat runtime (TS-04.R97).
func (r *Registry) RunQuotaCheck(ctx context.Context, spec QuotaCheckSpec) QuotaCheckOutcome {
	if r == nil || r.chat == nil {
		return QuotaCheckOutcome{Outcome: "unsupported", Cleaned: true}
	}
	return r.chat.RunQuotaCheck(ctx, spec)
}

// CleanupQuotaCheckSession retries exact disposal of a recorded probe.
func (r *Registry) CleanupQuotaCheckSession(ctx context.Context, spec QuotaCheckSpec, sessionID string) error {
	if r == nil || r.chat == nil {
		return errQuotaCheckUnsupported
	}
	return r.chat.CleanupQuotaCheckSession(ctx, spec, sessionID)
}

// SetQuotaManualBind binds ordinary prompt turns to the current active quota
// episode before provider work begins.
func (c *ChatRuntime) SetQuotaManualBind(fn func(string, string, string) error) {
	c.mu.Lock()
	c.quotaManualBind = fn
	c.mu.Unlock()
}

// SetTaskTurnPreparer installs the server's assignment builder and execution
// binder for task launch prompts, dependency activations and same-execution
// continuations (TS-10.R63–R65).
func (c *ChatRuntime) SetTaskTurnPreparer(fn TaskTurnPreparer) {
	c.mu.Lock()
	c.taskTurn = fn
	c.mu.Unlock()
}

// prepareTaskTurn runs the installed preparer for this agent's claimed turn.
func (c *ChatRuntime) prepareTaskTurn(as *agentState, turnID string, launched bool) (TaskTurn, error) {
	if as.adapter.Type() == antigravityBackendType && !as.strictReports {
		return TaskTurn{}, errors.New("Antigravity coordinated work requires a qualified report registration")
	}
	c.mu.Lock()
	fn := c.taskTurn
	c.mu.Unlock()
	if fn == nil {
		return TaskTurn{}, errNoTaskPreparer
	}
	turn, err := fn(as.agentID, as.generation, turnID, launched)
	if err == nil && (turn.Prompt == "" || turn.Confirm == nil) {
		err = errors.New("runtime: incomplete task turn")
	}
	return turn, err
}

func (r *Registry) SetQuotaManualBind(fn func(string, string, string) error) {
	if r != nil && r.chat != nil {
		r.chat.SetQuotaManualBind(fn)
	}
}

// ClearQuotaBlock releases the in-memory hold after an owner control cancels
// the durable quota episode.
func (c *ChatRuntime) ClearQuotaBlock(agentID, generation, turnID string) {
	as, err := c.lookup(agentID)
	if err != nil {
		return
	}
	as.mu.Lock()
	if !as.quotaBlocked || as.quotaBlockedGeneration != generation || as.quotaBlockedTurnID != turnID {
		as.mu.Unlock()
		return
	}
	as.quotaBlocked = false
	as.quotaBlockedGeneration = ""
	as.quotaBlockedTurnID = ""
	var next Message
	var turn string
	if !as.turn.turnActive {
		next, turn = as.reserveHeldSuccessorLocked()
	}
	as.mu.Unlock()
	c.runReservedHeld(as, next, turn)
}

func (r *Registry) ClearQuotaBlock(agentID, generation, turnID string) {
	if r != nil && r.chat != nil {
		r.chat.ClearQuotaBlock(agentID, generation, turnID)
	}
}

// recoveredByTerminalSuccess reports a terminal end_turn without failure
// metadata. Both pinned providers clear an active streaming failure internally
// after a real model success; that recovery has no clear notification on the
// wire, so this result is the confirmation (TS-04.R86). Ordinary turns and
// isolated checks share it.
func recoveredByTerminalSuccess(provider TurnOutcome, hasResultFailure bool) bool {
	return !hasResultFailure && provider == TurnCompleted
}

type promptReceipts struct {
	requestID, carriedID, claimTurn string
}

func (c *ChatRuntime) settlePromptReceipts(as *agentState, turnID string, input promptReceipts, result json.RawMessage, promptErr error, carriedUncertain bool) {
	if input.requestID == "" && input.carriedID == "" {
		return
	}
	delivery, reason := writtenDelivery(as, turnID, result), "provider_result"
	if promptErr != nil {
		delivery, reason = "unknown", "provider_error"
		if as.turnAnswered(turnID) {
			delivery = "submitted"
			if errors.Is(promptErr, errTransportClosed) || as.isStopped() {
				reason = "provider_output"
			}
		}
		carriedUncertain = input.carriedID != "" && delivery == "unknown"
		if input.claimTurn == "" {
			_ = c.messageTransitionReason(as.agentID, input.requestID, delivery, "prompt", reason)
		}
	}
	if input.carriedID != "" {
		carriedDelivery := "submitted"
		if carriedUncertain {
			carriedDelivery = "unknown"
		}
		_ = c.settleWritten(as, input.carriedID, turnID, carriedDelivery, reason)
	}
	_ = c.settleWritten(as, input.requestID, input.claimTurn, delivery, reason)
}

// completePromptTurn is shared by user prompts and every owned activation.
// Streaming failure metadata becomes terminal evidence only at completion.
func (c *ChatRuntime) completePromptTurn(as *agentState, turnID, deliveryKey string, input promptReceipts, result json.RawMessage, promptErr error) {
	provider := promptOutcome(result)
	resultFailure, hasResultFailure := as.decodeTurnFailure(result)
	as.mu.Lock()
	if as.stopped || as.stopping || !as.turn.turnActive || as.turn.execTurnID != turnID || as.turn.promptSettlement != nil {
		as.mu.Unlock()
		c.settlePromptReceipts(as, turnID, input, result, promptErr, writtenDelivery(as, turnID, result) == "unknown")
		return
	}
	as.turn.promptSettlement = make(chan struct{})
	as.turn.promptDecided.done() // the claim is visible in this critical section; EOF now waits on it
	cancelled := provider == TurnCancelled ||
		as.turn.cancelledTurnSeq != 0 && turnID == fmt.Sprintf("t_%012d", as.turn.cancelledTurnSeq)
	backendType := ""
	if as.adapter != nil {
		backendType = as.adapter.Type()
	}
	evidence := promptEvidence{current: as.turn.turnFailure, provider: provider, err: promptErr}
	if hasResultFailure {
		evidence.result = &resultFailure
	}
	interpreted := interpretChatPrompt(backendType, turnID, evidence, as.caps.SessionFailure, cancelled,
		as.turn.turnRateLimit, promptErrorArrival(promptErr), as.processZone)
	as.turn.turnFailure = interpreted.failure
	td := TurnEndData{Quota: interpreted.quota}
	if td.Quota != nil {
		for _, id := range []string{input.requestID, input.carriedID} {
			if id != "" {
				td.Quota.SourceRequestIDs = append(td.Quota.SourceRequestIDs, id)
			}
		}
		as.quotaBlocked = true
		as.quotaBlockedGeneration = as.generation
		as.quotaBlockedTurnID = turnID
	}
	// A prompt result carrying a current error-severity failure is a terminal
	// provider failure (e.g. exhausted 429 retries) despite its end_turn: it is
	// neither a successful completion nor an inline-mail receipt (FS-03.R8).
	var terminal, failed *SessionFailureRecord
	if interpreted.terminalFailure {
		terminal = interpreted.failure
		if td.Quota == nil {
			failed = terminal
		}
	}
	outcome := resolveTurnOutcome(provider, cancelled, false, promptErr != nil || failed != nil || provider == TurnUnknown, td.Quota)
	as.turn.promptOutcome = outcome
	as.turn.promptQuota = td.Quota
	carriedUncertain := input.carriedID != "" && outcome != TurnCompleted && outcome != TurnProviderTruncated &&
		as.turn.answeredTurnID != turnID
	if outcome == TurnCompleted {
		as.turn.historyBoundary = as.historyTurnBoundary(result)
	}
	as.mu.Unlock()
	if outcome != TurnCompleted && outcome != TurnProviderTruncated && promptErr != errAsyncFollowUpUnsent {
		c.closeAsyncQuestions(as, QuestionCancelled, "", true)
	}
	if td.Quota == nil {
		c.settlePromptReceipts(as, turnID, input, result, promptErr, carriedUncertain)
	}
	// TS-04.R111: with no structured or text reset, one snapshot read on this
	// still-live process may supply the latest exhausted applicable reset. It
	// stands in for this turn end's ordinary refresh, so the turn reads once.
	if td.Quota != nil && td.Quota.ResetAt == nil && !td.Quota.Intervention && as.quotaScope != "" {
		if reset := c.quotaSnapshotReset(as.quotaScope, as, as.quotaModelID(), time.Now()); reset != nil {
			enriched := *td.Quota
			enriched.ResetAt, enriched.ResetSource = reset, "snapshot"
			td.Quota = &enriched
		}
		as.mu.Lock()
		as.turn.promptQuota = td.Quota
		as.turn.quotaReadInTurn = true
		as.mu.Unlock()
	}
	if terminal != nil && as.usesSourceDiagnostics() {
		as.transport.sourceDiagnostic("turn_failed", "turn", turnID)
	} else if terminal != nil {
		// TS-04.R85: safe correlation only, never provider text.
		slog.Warn("runtime: provider turn failed", "agent", as.agentID, "backend", backendType,
			"generation", as.generation, "turn", turnID, "operation", "session/prompt",
			"failure_id", terminal.ID, "revision", terminal.Revision,
			"category", terminal.Category, "severity", terminal.Severity, "quota", terminal.Quota)
	}
	successful := outcome == TurnCompleted
	settlementErr := c.settleTurnQuota(as, turnID, outcome, td.Quota)
	if td.Quota != nil {
		// Bind the chain before any unknown receipt can invite a duplicate
		// Send. A failed quota commit still leaves the input recoverable.
		c.settlePromptReceipts(as, turnID, input, result, promptErr, carriedUncertain)
	}
	if settlementErr != nil {
		as.mu.Lock()
		as.quotaBlocked = true
		as.quotaBlockedGeneration = as.generation
		as.quotaBlockedTurnID = turnID
		as.mu.Unlock()
		c.emit(as, EvError, ErrorData{Scope: "internal", Message: quotaSettlementError, Fatal: false})
	}
	c.settleInlineMail(as, deliveryKey, outcome)
	if failed != nil {
		c.emit(as, EvError, ErrorData{Scope: "protocol", Message: failed.Text, Fatal: false})
	}
	if successful && settlementErr == nil {
		as.mu.Lock()
		as.quotaBlocked = false
		as.quotaBlockedGeneration = ""
		as.quotaBlockedTurnID = ""
		as.mu.Unlock()
	}
	nextText, nextTurnID := c.finishTurn(as, turnID)
	c.runReservedHeld(as, nextText, nextTurnID)
}
