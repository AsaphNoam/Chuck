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
	head, admittedID, admittedRevision, err := op.store.ChatQueueAdmission(id, requestID)
	if err == nil {
		if admittedID != heldID || admittedRevision != revision {
			return sendNowSubmissionResult{}, apiError(runtime.CodeConflict, errRequestContentConflict.Error())
		}
		return sendNowSubmissionResult{receipt: head, replay: true}, nil
	}
	if !errors.Is(err, state.ErrNotFound) {
		return sendNowSubmissionResult{}, apiError(runtime.CodeInternal, "cannot read message receipt")
	}
	if _, err := op.store.AttachmentReceipt(id, requestID); err == nil {
		return sendNowSubmissionResult{}, apiError(runtime.CodeConflict, errRequestContentConflict.Error())
	}
	err = op.admitHead(ctx, id, requestID, heldID, revision)
	if errors.Is(err, runtime.ErrNoHandle) {
		// Stop and exit release the live queue. A competing admission that won
		// before teardown can still replay its exact receipt (TS-03.R99).
		head, admittedID, admittedRevision, lookupErr := op.store.ChatQueueAdmission(id, requestID)
		if lookupErr == nil && admittedID == heldID && admittedRevision == revision {
			return sendNowSubmissionResult{receipt: head, replay: true}, nil
		}
		return sendNowSubmissionResult{}, heldChangedError()
	}
	if errors.Is(err, runtime.ErrHeldChanged) || errors.Is(err, runtime.ErrNothingHeld) {
		return sendNowSubmissionResult{}, heldChangedError()
	}
	if err != nil {
		return sendNowSubmissionResult{}, sessionOpError(err)
	}
	op.publishRecoveryChanged(id, requestID)
	head, _, _, err = op.store.ChatQueueAdmission(id, requestID)
	if err != nil {
		return sendNowSubmissionResult{}, apiError(runtime.CodeInternal, "message admitted; receipt temporarily unavailable")
	}
	return sendNowSubmissionResult{receipt: head}, nil
}
