package server

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// sendNowSubmission admits the displayed head as an ordinary turn. Runtime owns
// the claim and delivery, and the admission row points to the original receipt.
type sendNowSubmission struct {
	store                  *state.Store
	admitHead              func(context.Context, string, string, string, int64) error
	publishRecoveryChanged func(string, string)
}

type sendNowSubmissionResult struct {
	receipt state.AttachmentReceipt
	replay  bool
}

func (op sendNowSubmission) submit(ctx context.Context, id, requestID, heldID string, revision int64) (sendNowSubmissionResult, *runtime.APIError) {
	if result, ae := op.replay(id, requestID, heldID, revision); ae != nil || result.replay {
		return result, ae
	}
	if err := op.store.CheckSendNowID(id, requestID); err != nil {
		return sendNowSubmissionResult{}, chatSubmissionLookupError(err)
	}
	err := op.admitHead(ctx, id, requestID, heldID, revision)
	if err != nil {
		// A competing admission may have won before Stop, a changed head or
		// another turn made this attempt ineligible (TS-03.R99).
		if result, ae := op.replay(id, requestID, heldID, revision); ae != nil || result.replay {
			return result, ae
		}
		if checkErr := op.store.CheckSendNowID(id, requestID); checkErr != nil {
			return sendNowSubmissionResult{}, chatSubmissionLookupError(checkErr)
		}
		if errors.Is(err, runtime.ErrNoHandle) || errors.Is(err, runtime.ErrHeldChanged) || errors.Is(err, runtime.ErrNothingHeld) {
			return sendNowSubmissionResult{}, heldChangedError()
		}
		if errors.Is(err, state.ErrChatSubmissionConflict) {
			return sendNowSubmissionResult{}, chatSubmissionLookupError(err)
		}
		return sendNowSubmissionResult{}, sessionOpError(err)
	}
	op.publishRecoveryChanged(id, requestID)
	head, _, _, err := op.store.ChatQueueAdmission(id, requestID)
	if err != nil {
		return sendNowSubmissionResult{}, apiError(runtime.CodeInternal, "message admitted; receipt temporarily unavailable")
	}
	return sendNowSubmissionResult{receipt: head}, nil
}

func (op sendNowSubmission) replay(id, requestID, heldID string, revision int64) (sendNowSubmissionResult, *runtime.APIError) {
	head, admittedID, admittedRevision, err := op.store.ChatQueueAdmission(id, requestID)
	if errors.Is(err, state.ErrNotFound) {
		return sendNowSubmissionResult{}, nil
	}
	if err != nil {
		return sendNowSubmissionResult{}, chatSubmissionLookupError(err)
	}
	if admittedID != heldID || admittedRevision != revision {
		return sendNowSubmissionResult{}, chatSubmissionLookupError(errRequestContentConflict)
	}
	return sendNowSubmissionResult{receipt: head, replay: true}, nil
}
