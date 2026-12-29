package submission

import (
	"context"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Promotion resolves the receipt for an empty Steer. Runtime owns
// claiming the selected queue entry and settling its delivery.
type Promotion struct {
	Receipts     SteerReceipts
	HeldMessage  func(string) (runtime.Message, int64, error)
	SteerMessage func(context.Context, string, runtime.Message) (runtime.SteerOutcome, error)
}

func (op Promotion) Submit(ctx context.Context, id string, msg runtime.Message, heldID string, revision int64) (SteerResult, *runtime.APIError) {
	held, _, err := op.HeldMessage(id)
	if heldID != "" && heldID != held.HeldID ||
		heldID == "" && msg.RequestID != "" && msg.RequestID != held.RequestID {
		// Keep the requested and current identities for a stale-hold report.
		slog.Info("server: steer of a changed hold", "agent", id, "request_id", msg.RequestID,
			"held_id", heldID, "current_held_id", held.HeldID)
		return SteerResult{}, SteerError(runtime.ErrHeldChanged)
	}
	if err != nil {
		held = msg
	}
	requestID := ""
	if held.HeldID != "" {
		if ae := op.Receipts.checkAvailable(); ae != nil {
			return SteerResult{}, ae
		}
		// A queue entry already owns a Send receipt. A competing claim may
		// have advanced it since the snapshot, making this selection stale.
		saved, err := op.Receipts.Store.AttachmentReceipt(id, held.RequestID)
		if errors.Is(err, state.ErrNotFound) {
			return SteerResult{}, SteerError(runtime.ErrHeldChanged)
		}
		if err != nil {
			return SteerResult{}, runtime.NewAPIError(runtime.CodeInternal, "cannot read message receipt")
		}
		if saved.Delivery != "held" || saved.QueueEntryID != held.HeldID {
			return SteerResult{}, SteerError(runtime.ErrHeldChanged)
		}
		requestID = held.RequestID
	}

	// Keep an omitted held ID omitted. Runtime uses that distinction to
	// enforce the legacy single-entry condition at claim time.
	selector := runtime.Message{RequestID: held.RequestID, HeldID: heldID, ExpectedRevision: revision}
	outcome, err := op.SteerMessage(ctx, id, selector)
	// Only this Steer's runtime result can establish acceptance. The Send
	// receipt can still be held when runtime refuses before claiming it.
	if err != nil && !errors.Is(err, runtime.ErrMessageAccepted) && !errors.Is(err, runtime.ErrSteerRefused) {
		return SteerResult{}, steerSubmissionError(err)
	}
	return op.Receipts.finish(id, requestID, outcome, err, false)
}

// SteerReceipts shares receipt decisions with typed Steer. The caller
// owns command dispatch and any newly uploaded files.
type SteerReceipts struct {
	Store                *state.Store
	AttachmentStartupErr error
}

type SteerResult struct {
	Receipt          state.AttachmentReceipt
	Replay           bool
	Outcome          runtime.SteerOutcome
	FilesTransferred bool
}

func (op SteerReceipts) checkAvailable() *runtime.APIError {
	if op.AttachmentStartupErr != nil {
		return runtime.NewAPIError(runtime.CodeInternal, "attachment recovery is unavailable; restart after repairing storage")
	}
	return nil
}

// An empty requestID here means there was no receipt to project or settle.
func (op SteerReceipts) finish(id, requestID string, outcome runtime.SteerOutcome, err error, filesTransferred bool) (SteerResult, *runtime.APIError) {
	result := SteerResult{Outcome: outcome, FilesTransferred: filesTransferred}
	if err == nil {
		if requestID == "" {
			return result, nil
		}
		if outcome != "" {
			_ = op.Store.SetAttachmentOutcome(id, requestID, string(outcome))
		}
		rec, readErr := op.Store.AttachmentReceipt(id, requestID)
		if readErr != nil {
			return result, runtime.NewAPIError(runtime.CodeInternal, "message accepted; receipt temporarily unavailable")
		}
		rec.Action = "steer"
		result.Receipt = rec
		return result, nil
	}
	// The existing receipt cannot turn a stale promotion into acceptance.
	if errors.Is(err, runtime.ErrHeldChanged) || errors.Is(err, runtime.ErrNothingHeld) {
		return result, SteerError(err)
	}
	if requestID != "" {
		rec, readErr := op.Store.AttachmentReceipt(id, requestID)
		if errors.Is(err, runtime.ErrSteerRefused) || readErr == nil && rec.Delivery == "failed" {
			return result, runtime.NewAPIError(runtime.CodeInternal, SteerRefusalText(err))
		}
		if readErr != nil {
			return result, runtime.NewAPIError(runtime.CodeInternal, "cannot verify message acceptance")
		}
		if errors.Is(err, runtime.ErrMessageAccepted) || rec.Delivery != "prepared" {
			result.Receipt = rec
			return result, nil
		}
		if rec.DraftProvisional && (errors.Is(err, runtime.ErrChatQueueFull) || errors.Is(err, runtime.ErrAttachmentCapability) || errors.Is(err, runtime.ErrEditInProgress)) {
			accepted, ae := ResolveDraftRefusal(op.Store, id, requestID, "admission_refused")
			if ae != nil || accepted.RequestID != "" {
				result.Receipt = accepted
				return result, ae
			}
		}
		if removeErr := op.Store.RemoveAttachmentReceipt(id, requestID); removeErr != nil {
			if rec.DraftProvisional {
				return result, runtime.NewAPIError(runtime.CodeInternal, "cannot verify message acceptance")
			}
			result.Receipt = rec
			return result, nil
		}
		result.FilesTransferred = false
	}
	return result, steerSubmissionError(err)
}

func steerSubmissionError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, state.ErrDraftSendRefused):
		return DraftSendRefusedError()
	case errors.Is(err, runtime.ErrAttachmentCapability):
		return runtime.NewAPIError(runtime.CodeAttachmentCapability, "This agent does not support native image input; select an image-capable runtime or remove the image")
	default:
		if ae, ok := err.(*runtime.APIError); ok {
			return ae
		}
		return SteerError(err)
	}
}
