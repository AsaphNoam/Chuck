package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// sendSubmission sequences validated ordinary Sends. The execution owner
// reserves a turn or queues the message atomically and delivers it independently.
type sendSubmission struct {
	store                 *state.Store
	log                   *slog.Logger
	attachmentStartupErr  error
	admitConversation     func(context.Context, state.AttachmentReceipt, runtime.Message) (state.AttachmentReceipt, bool, error)
	continueQueuedInput   func()
	expireHandoffs        func() error
	notifyRecoveryChanged func(string, string)
	sendMessage           func(context.Context, string, runtime.Message) (bool, error)
	wake                  func(context.Context, string) (bool, *runtime.APIError)
}

type sendSubmissionResult struct {
	receipt          state.AttachmentReceipt
	replay           bool
	filesTransferred bool
}

func (op sendSubmission) submit(ctx context.Context, id string, msg runtime.Message, sourceID string, draftTracked bool, retainFiles func()) (sendSubmissionResult, *runtime.APIError) {
	if msg.RequestID == "" {
		// Legacy requests get a recovery identity without claiming replay.
		msg.RequestID = mintHookToken()
	}
	if op.attachmentStartupErr != nil {
		return sendSubmissionResult{}, apiError(runtime.CodeInternal, "attachment recovery is unavailable; restart after repairing storage")
	}
	hashAction := "prompt"
	if sourceID != "" {
		hashAction += "/recovery/" + sourceID
	}
	hash := messagePayloadHash(hashAction, msg)
	old, err := op.store.ChatMessageReceipt(id, msg.RequestID)
	if err == nil {
		return op.replay(id, sourceID, hash, old)
	}
	if !errors.Is(err, state.ErrNotFound) {
		return sendSubmissionResult{}, chatSubmissionLookupError(err)
	}
	if sourceID != "" {
		if err := op.expireHandoffs(); err != nil {
			return sendSubmissionResult{}, apiError(runtime.CodeInternal, "cannot claim message recovery")
		}
		claimed, err := op.store.ClaimAttachmentRecovery(id, sourceID, msg.RequestID, hash)
		if errors.Is(err, state.ErrChatSubmissionConflict) {
			return sendSubmissionResult{}, chatSubmissionLookupError(err)
		}
		if err != nil {
			return sendSubmissionResult{}, apiError(runtime.CodeInternal, "cannot claim message recovery")
		}
		if !claimed {
			// An exact retry may have won after our first receipt read.
			old, err := op.store.ChatMessageReceipt(id, msg.RequestID)
			if err == nil {
				return op.replay(id, sourceID, hash, old)
			}
			if !errors.Is(err, state.ErrNotFound) {
				return sendSubmissionResult{}, chatSubmissionLookupError(err)
			}
			return sendSubmissionResult{}, recoveryChangedError()
		}
		defer func() {
			finished, err := op.store.FinishAttachmentRecovery(id, sourceID, msg.RequestID, hash)
			if err != nil {
				op.log.Error("settle message recovery claim", "agent", id, "request_id", sourceID, "err", err)
			} else if finished {
				op.notifyRecoveryChanged(id, sourceID)
			}
		}()
	}
	data, _ := json.Marshal(msg)
	receipt := state.AttachmentReceipt{
		AgentID: id, RequestID: msg.RequestID, PayloadHash: hash, MessageJSON: string(data), Action: "prompt",
		OriginalJSON: originalRequestJSON("prompt", sourceID, msg), DraftTracked: draftTracked,
	}
	// An assignment needing to resume owns its input before runtime admission.
	admitted, queued, err := op.admitConversation(ctx, receipt, msg)
	if err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return sendSubmissionResult{filesTransferred: queued}, draftSendRefusedError()
		}
		return sendSubmissionResult{filesTransferred: queued}, pipelineAPIError(err)
	}
	if queued {
		retainFiles()
		op.continueQueuedInput()
		return sendSubmissionResult{receipt: admitted, filesTransferred: true}, nil
	}
	if err := op.store.CreateAttachmentReceipt(receipt); err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return sendSubmissionResult{}, draftSendRefusedError()
		}
		replay, accepted, replayErr := replayConversationInput(op.store, receipt, err)
		if accepted {
			return sendSubmissionResult{receipt: replay}, nil
		}
		return sendSubmissionResult{}, pipelineAPIError(replayErr)
	}
	// The receipt remains authoritative if marker retention fails.
	retainFiles()
	msg.Recovery = sourceID != ""
	_, err = op.sendMessage(ctx, id, msg)
	if errors.Is(err, runtime.ErrNoHandle) {
		woken, ae := op.wake(ctx, id)
		if ae != nil {
			err = ae
		} else if woken {
			_, err = op.sendMessage(ctx, id, msg)
		}
	}
	if err != nil {
		return op.settleRefusal(id, msg.RequestID, err)
	}
	current, err := op.store.AttachmentReceipt(id, msg.RequestID)
	if err != nil {
		return sendSubmissionResult{filesTransferred: true}, apiError(runtime.CodeInternal, "message accepted; receipt temporarily unavailable")
	}
	return sendSubmissionResult{receipt: current, filesTransferred: true}, nil
}

func (op sendSubmission) replay(id, sourceID, hash string, old state.AttachmentReceipt) (sendSubmissionResult, *runtime.APIError) {
	if old.PayloadHash != hash {
		return sendSubmissionResult{}, apiError(runtime.CodeConflict, errRequestContentConflict.Error())
	}
	if sourceID != "" {
		repaired, err := op.store.RepairAttachmentRecovery(id, sourceID, old.RequestID, hash)
		if err != nil {
			op.log.Error("repair message recovery claim", "agent", id, "request_id", sourceID, "err", err)
		} else if repaired {
			op.notifyRecoveryChanged(id, sourceID)
		}
	}
	return sendSubmissionResult{receipt: old, replay: true}, nil
}

func (op sendSubmission) settleRefusal(id, requestID string, cause error) (sendSubmissionResult, *runtime.APIError) {
	rec, err := op.store.AttachmentReceipt(id, requestID)
	if err != nil {
		return sendSubmissionResult{filesTransferred: true}, apiError(runtime.CodeInternal, "cannot verify message acceptance")
	}
	if rec.Delivery == "failed" {
		// Definite provider refusal keeps the receipt and assets for recovery.
		if ae, ok := cause.(*runtime.APIError); ok {
			return sendSubmissionResult{filesTransferred: true}, ae
		}
		return sendSubmissionResult{filesTransferred: true}, sessionOpError(cause)
	}
	if errors.Is(cause, runtime.ErrMessageAccepted) || rec.Delivery != "prepared" {
		return sendSubmissionResult{receipt: rec, filesTransferred: true}, nil
	}
	if rec.DraftProvisional && (errors.Is(cause, runtime.ErrChatQueueFull) || errors.Is(cause, runtime.ErrAttachmentCapability) || errors.Is(cause, runtime.ErrEditInProgress)) {
		accepted, ae := resolveDraftRefusal(op.store, id, requestID, "admission_refused")
		if ae != nil || accepted.RequestID != "" {
			return sendSubmissionResult{receipt: accepted, filesTransferred: true}, ae
		}
	}
	if err := op.store.RemoveAttachmentReceipt(id, requestID); err != nil {
		if rec.DraftProvisional {
			return sendSubmissionResult{filesTransferred: true}, apiError(runtime.CodeInternal, "cannot verify message acceptance")
		}
		return sendSubmissionResult{receipt: rec, filesTransferred: true}, nil
	}
	switch {
	case errors.Is(cause, state.ErrDraftSendRefused):
		return sendSubmissionResult{}, draftSendRefusedError()
	case errors.Is(cause, runtime.ErrAttachmentCapability):
		return sendSubmissionResult{}, apiError(runtime.CodeAttachmentCapability, "This agent does not support native image input; select an image-capable runtime or remove the image")
	default:
		if ae, ok := cause.(*runtime.APIError); ok {
			return sendSubmissionResult{}, ae
		}
		return sendSubmissionResult{}, sessionOpError(cause)
	}
}
