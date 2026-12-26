package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type typedSteerSubmission struct {
	receipts     steerReceiptOperation
	steerMessage func(context.Context, string, runtime.Message) (runtime.SteerOutcome, error)
}

// submit retains markers only after the new receipt owns the files. Runtime
// owns admission and delivery. HTTP uses the final disposition for cleanup.
func (op typedSteerSubmission) submit(ctx context.Context, id string, msg runtime.Message, retainFiles func()) (steerSubmissionResult, *runtime.APIError) {
	if msg.RequestID == "" {
		msg.RequestID = mintHookToken()
	}
	prepared, ae := op.prepare(id, msg)
	if ae != nil || prepared.receipt.RequestID != "" {
		return prepared, ae
	}
	retainFiles()
	outcome, err := op.steerMessage(ctx, id, msg)
	return op.receipts.finish(id, msg.RequestID, outcome, err, prepared.filesTransferred)
}

// prepare creates a receipt for typed Steer or returns an existing replay.
func (op typedSteerSubmission) prepare(id string, msg runtime.Message) (steerSubmissionResult, *runtime.APIError) {
	if ae := op.receipts.checkAvailable(); ae != nil {
		return steerSubmissionResult{}, ae
	}
	store := op.receipts.store
	hash := messagePayloadHash("steer", msg)
	old, err := store.AcceptedAttachmentReceipt(id, msg.RequestID)
	if err == nil {
		if old.PayloadHash != hash {
			return steerSubmissionResult{}, apiError(runtime.CodeConflict, errRequestContentConflict.Error())
		}
		return steerSubmissionResult{receipt: old, replay: true}, nil
	}
	if !errors.Is(err, state.ErrNotFound) {
		return steerSubmissionResult{}, apiError(runtime.CodeInternal, "cannot read message receipt")
	}
	data, _ := json.Marshal(msg)
	receipt := state.AttachmentReceipt{AgentID: id, RequestID: msg.RequestID, PayloadHash: hash, MessageJSON: string(data), Action: "steer",
		OriginalJSON: originalRequestJSON("steer", "", msg)}
	if err := store.CreateAttachmentReceipt(receipt); err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return steerSubmissionResult{}, draftSendRefusedError()
		}
		replay, accepted, replayErr := replayConversationInput(store, receipt, err)
		if accepted {
			return steerSubmissionResult{receipt: replay}, nil
		}
		return steerSubmissionResult{}, pipelineAPIError(replayErr)
	}
	return steerSubmissionResult{filesTransferred: true}, nil
}
