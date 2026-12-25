package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/state"
)

var errAsyncFollowUpUnsent = errors.New("runtime: question follow-up was not sent")

func (c *ChatRuntime) dispatchAsyncFollowUp(ctx context.Context, as *agentState, d *asyncAnswerDispatch, text string, recorded map[string]any) error {
	refuse := func() error { return c.settleAsyncAnswer(as, d, "failed", nil, true, false) }
	as.mu.Lock()
	if as.asyncDispatch != d || d.question.closed != "" || as.turn.turnActive ||
		as.turnUnavailableLocked() || as.quotaBlocked || as.editBlocksLocked("") ||
		len(as.turn.pending) != 0 || !as.turn.steerFallback.message().empty() {
		as.mu.Unlock()
		return refuse()
	}
	d.requestID = "answer_" + rand.Text()
	d.promptResult = make(chan bool, 2)
	turnID := as.installReservationLocked()
	as.mu.Unlock()
	message := Message{Text: text, RequestID: d.requestID, claimTurn: turnID, questionAnswer: d}
	raw, _ := json.Marshal(message)
	answers, _ := json.Marshal(recorded)
	receipt := state.AttachmentReceipt{AgentID: as.agentID, RequestID: d.requestID, MessageJSON: string(raw), OriginalJSON: string(answers), Action: "prompt"}
	claimed, err := as.store.ClaimQuestionInput(ctx, receipt, d.question.data.QuestionID, turnID)
	if err != nil || !claimed {
		as.mu.Lock()
		if as.turn.execTurnID == turnID {
			as.abandonReservationLocked()
		}
		as.mu.Unlock()
		return c.refuseAsyncAnswer(as, d, err)
	}
	as.mu.Lock()
	if as.turn.execTurnID == turnID {
		as.turn.resolved = nil
	}
	as.mu.Unlock()
	if err := c.runMessageTurn(as, message, turnID); err != nil {
		slog.Warn("runtime: question follow-up could not start", "agent", as.agentID, "generation", as.generation,
			"question", d.question.data.QuestionID, "request_id", d.requestID)
		rec, err := as.store.AttachmentReceipt(as.agentID, d.requestID)
		if err == nil && rec.Delivery == "failed" {
			return refuse()
		}
		return c.settleAsyncAnswer(as, d, "unknown", nil, true, true)
	}
	for {
		finished := true
		select {
		case finished = <-d.promptResult:
		case <-ctx.Done():
		}
		rec, err := as.store.AttachmentReceipt(as.agentID, d.requestID)
		if err == nil {
			switch rec.Delivery {
			case "submitted":
				return c.settleAsyncAnswer(as, d, rec.Delivery, recorded, true, false)
			case "failed":
				return refuse()
			case "unknown":
				return c.settleAsyncAnswer(as, d, rec.Delivery, nil, true, false)
			}
		}
		if finished {
			return c.settleAsyncAnswer(as, d, "unknown", nil, true, true)
		}
	}
}

func (d *asyncAnswerDispatch) observePrompt(finished bool) {
	d.promptResult <- finished
}
