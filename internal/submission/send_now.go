package submission

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// SendNow admits the displayed head as an ordinary turn. Runtime owns
// the claim and delivery, and the admission row points to the original receipt.
type SendNow struct {
	Store                  *state.Store
	AdmitHead              func(context.Context, string, string, string, int64) error
	PublishRecoveryChanged func(string, string)
}

type SendNowResult struct {
	Receipt state.AttachmentReceipt
	Replay  bool
}

func (op SendNow) Submit(ctx context.Context, id, requestID, heldID string, revision int64) (SendNowResult, *runtime.APIError) {
	if result, ae := op.replayReceipt(id, requestID, heldID, revision); ae != nil || result.Replay {
		return result, ae
	}
	if err := op.Store.CheckSendNowID(id, requestID); err != nil {
		return SendNowResult{}, ChatSubmissionLookupError(err)
	}
	err := op.AdmitHead(ctx, id, requestID, heldID, revision)
	if err != nil {
		// A competing admission may have won before Stop, a changed head or
		// another turn made this attempt ineligible (TS-03.R99).
		if result, ae := op.replayReceipt(id, requestID, heldID, revision); ae != nil || result.Replay {
			return result, ae
		}
		if checkErr := op.Store.CheckSendNowID(id, requestID); checkErr != nil {
			return SendNowResult{}, ChatSubmissionLookupError(checkErr)
		}
		if errors.Is(err, runtime.ErrNoHandle) || errors.Is(err, runtime.ErrHeldChanged) || errors.Is(err, runtime.ErrNothingHeld) {
			return SendNowResult{}, HeldChangedError()
		}
		if errors.Is(err, state.ErrChatSubmissionConflict) {
			return SendNowResult{}, ChatSubmissionLookupError(err)
		}
		return SendNowResult{}, SessionOpError(err)
	}
	op.PublishRecoveryChanged(id, requestID)
	head, _, _, err := op.Store.ChatQueueAdmission(id, requestID)
	if err != nil {
		return SendNowResult{}, runtime.NewAPIError(runtime.CodeInternal, "message admitted; receipt temporarily unavailable")
	}
	return SendNowResult{Receipt: head}, nil
}

func (op SendNow) replayReceipt(id, requestID, heldID string, revision int64) (SendNowResult, *runtime.APIError) {
	head, admittedID, admittedRevision, err := op.Store.ChatQueueAdmission(id, requestID)
	if errors.Is(err, state.ErrNotFound) {
		return SendNowResult{}, nil
	}
	if err != nil {
		return SendNowResult{}, ChatSubmissionLookupError(err)
	}
	if admittedID != heldID || admittedRevision != revision {
		return SendNowResult{}, ChatSubmissionLookupError(state.ErrChatSubmissionConflict)
	}
	return SendNowResult{Receipt: head, Replay: true}, nil
}
