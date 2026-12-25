package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// promotionSubmission resolves the receipt for an empty Steer. Runtime owns
// claiming the selected queue entry and settling its delivery.
type promotionSubmission struct {
	receipts     steerReceiptOperation
	heldMessage  func(string) (runtime.Message, int64, error)
	steerMessage func(context.Context, string, runtime.Message) (runtime.SteerOutcome, error)
}

func (op promotionSubmission) submit(ctx context.Context, id string, msg runtime.Message, heldID string, revision int64) (steerSubmissionResult, *runtime.APIError) {
	held, _, err := op.heldMessage(id)
	if heldID != "" && heldID != held.HeldID ||
		heldID == "" && msg.RequestID != "" && msg.RequestID != held.RequestID {
		// Keep the requested and current identities for a stale-hold report.
		slog.Info("server: steer of a changed hold", "agent", id, "request_id", msg.RequestID,
			"held_id", heldID, "current_held_id", held.HeldID)
		return steerSubmissionResult{}, steerError(runtime.ErrHeldChanged)
	}
	if err != nil {
		held = msg
	}
	requestID := ""
	if held.Text != "" || len(held.Attachments) > 0 {
		if held.RequestID == "" {
			held.RequestID = mintHookToken()
		}
		prepared, ae := op.receipts.prepare(id, held, true)
		if ae != nil || prepared.receipt.RequestID != "" {
			return prepared, ae
		}
		requestID = held.RequestID
	}

	// Keep an omitted held ID omitted. Runtime uses that distinction to
	// enforce the legacy single-entry condition at claim time.
	selector := runtime.Message{RequestID: held.RequestID, HeldID: heldID, ExpectedRevision: revision}
	outcome, err := op.steerMessage(ctx, id, selector)
	return op.receipts.finish(id, requestID, outcome, err, false)
}

// steerReceiptOperation shares receipt decisions with typed Steer. The caller
// owns command dispatch and any newly uploaded files.
type steerReceiptOperation struct {
	store                *state.Store
	attachmentStartupErr error
}

type steerSubmissionResult struct {
	receipt          state.AttachmentReceipt
	replay           bool
	outcome          runtime.SteerOutcome
	filesTransferred bool
}

// prepare returns an existing receipt on replay. A local held receipt is
// already prepared for promotion and keeps its original fingerprint.
func (op steerReceiptOperation) prepare(id string, msg runtime.Message, promoting bool) (steerSubmissionResult, *runtime.APIError) {
	if op.attachmentStartupErr != nil {
		return steerSubmissionResult{}, apiError(runtime.CodeInternal, "attachment recovery is unavailable; restart after repairing storage")
	}
	hash := messagePayloadHash("steer", msg)
	old, err := op.store.AcceptedAttachmentReceipt(id, msg.RequestID)
	if err == nil {
		if promoting && old.Delivery == "held" && old.AgentID == id {
			return steerSubmissionResult{}, nil
		}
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
	if err := op.store.CreateAttachmentReceipt(receipt); err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return steerSubmissionResult{}, draftSendRefusedError()
		}
		replay, accepted, replayErr := replayConversationInput(op.store, receipt, err)
		if accepted {
			return steerSubmissionResult{receipt: replay}, nil
		}
		return steerSubmissionResult{}, pipelineAPIError(replayErr)
	}
	return steerSubmissionResult{filesTransferred: !promoting}, nil
}

// An empty requestID here means there was no receipt to project or settle.
func (op steerReceiptOperation) finish(id, requestID string, outcome runtime.SteerOutcome, err error, filesTransferred bool) (steerSubmissionResult, *runtime.APIError) {
	result := steerSubmissionResult{outcome: outcome, filesTransferred: filesTransferred}
	if err == nil {
		if requestID == "" {
			return result, nil
		}
		if outcome != "" {
			_ = op.store.SetAttachmentOutcome(id, requestID, string(outcome))
		}
		rec, readErr := op.store.AttachmentReceipt(id, requestID)
		if readErr != nil {
			return result, apiError(runtime.CodeInternal, "message accepted; receipt temporarily unavailable")
		}
		rec.Action = "steer"
		result.receipt = rec
		return result, nil
	}
	// The existing receipt cannot turn a stale promotion into acceptance.
	if errors.Is(err, runtime.ErrHeldChanged) || errors.Is(err, runtime.ErrNothingHeld) {
		return result, steerError(err)
	}
	if requestID != "" {
		rec, readErr := op.store.AttachmentReceipt(id, requestID)
		if errors.Is(err, runtime.ErrSteerRefused) || readErr == nil && rec.Delivery == "failed" {
			return result, apiError(runtime.CodeInternal, steerRefusalText(err))
		}
		if readErr != nil {
			return result, apiError(runtime.CodeInternal, "cannot verify message acceptance")
		}
		if errors.Is(err, runtime.ErrMessageAccepted) || rec.Delivery != "prepared" {
			result.receipt = rec
			return result, nil
		}
		if rec.DraftProvisional && (errors.Is(err, runtime.ErrChatQueueFull) || errors.Is(err, runtime.ErrAttachmentCapability) || errors.Is(err, runtime.ErrEditInProgress)) {
			accepted, ae := resolveDraftRefusal(op.store, id, requestID, "admission_refused")
			if ae != nil || accepted.RequestID != "" {
				result.receipt = accepted
				return result, ae
			}
		}
		if removeErr := op.store.RemoveAttachmentReceipt(id, requestID); removeErr != nil {
			if rec.DraftProvisional {
				return result, apiError(runtime.CodeInternal, "cannot verify message acceptance")
			}
			result.receipt = rec
			return result, nil
		}
		result.filesTransferred = false
	}
	switch {
	case errors.Is(err, state.ErrDraftSendRefused):
		return result, draftSendRefusedError()
	case errors.Is(err, runtime.ErrAttachmentCapability):
		return result, apiError(runtime.CodeAttachmentCapability, "This agent does not support native image input; select an image-capable runtime or remove the image")
	default:
		if ae, ok := err.(*runtime.APIError); ok {
			return result, ae
		}
		return result, steerError(err)
	}
}
