package submission

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Send sequences validated ordinary Sends. The execution owner
// reserves a turn or queues the message atomically and delivers it independently.
type Send struct {
	MapAdmissionError     func(error) *runtime.APIError
	Store                 *state.Store
	Log                   *slog.Logger
	AttachmentStartupErr  error
	AdmitConversation     func(context.Context, state.AttachmentReceipt, runtime.Message) (state.AttachmentReceipt, bool, error)
	ContinueQueuedInput   func()
	ExpireHandoffs        func() error
	NotifyRecoveryChanged func(string, string)
	SendMessage           func(context.Context, string, runtime.Message) (bool, error)
	Wake                  func(context.Context, string) (bool, *runtime.APIError)
}

type SendResult struct {
	Receipt          state.AttachmentReceipt
	Replay           bool
	FilesTransferred bool
}

func (op Send) Submit(ctx context.Context, id string, msg runtime.Message, sourceID string, draftTracked bool, retainFiles func()) (SendResult, *runtime.APIError) {
	if msg.RequestID == "" {
		// Legacy requests get a recovery identity without claiming replay.
		msg.RequestID = newRequestID()
	}
	if op.AttachmentStartupErr != nil {
		return SendResult{}, runtime.NewAPIError(runtime.CodeInternal, "attachment recovery is unavailable; restart after repairing storage")
	}
	hashAction := "prompt"
	if sourceID != "" {
		hashAction += "/recovery/" + sourceID
	}
	hash := MessagePayloadHash(hashAction, msg)
	old, err := op.Store.ChatMessageReceipt(id, msg.RequestID)
	if err == nil {
		return op.replayReceipt(id, sourceID, hash, old)
	}
	if !errors.Is(err, state.ErrNotFound) {
		return SendResult{}, ChatSubmissionLookupError(err)
	}
	if sourceID != "" {
		if err := op.ExpireHandoffs(); err != nil {
			return SendResult{}, runtime.NewAPIError(runtime.CodeInternal, "cannot claim message recovery")
		}
		claimed, err := op.Store.ClaimAttachmentRecovery(id, sourceID, msg.RequestID, hash)
		if errors.Is(err, state.ErrChatSubmissionConflict) {
			return SendResult{}, ChatSubmissionLookupError(err)
		}
		if err != nil {
			return SendResult{}, runtime.NewAPIError(runtime.CodeInternal, "cannot claim message recovery")
		}
		if !claimed {
			// An exact retry may have won after our first receipt read.
			old, err := op.Store.ChatMessageReceipt(id, msg.RequestID)
			if err == nil {
				return op.replayReceipt(id, sourceID, hash, old)
			}
			if !errors.Is(err, state.ErrNotFound) {
				return SendResult{}, ChatSubmissionLookupError(err)
			}
			return SendResult{}, RecoveryChangedError()
		}
		defer func() {
			finished, err := op.Store.FinishAttachmentRecovery(id, sourceID, msg.RequestID, hash)
			if err != nil {
				op.Log.Error("settle message recovery claim", "agent", id, "request_id", sourceID, "err", err)
			} else if finished {
				op.NotifyRecoveryChanged(id, sourceID)
			}
		}()
	}
	data, _ := json.Marshal(msg)
	receipt := state.AttachmentReceipt{
		AgentID: id, RequestID: msg.RequestID, PayloadHash: hash, MessageJSON: string(data), Action: "prompt",
		OriginalJSON: OriginalRequestJSON("prompt", sourceID, msg), DraftTracked: draftTracked,
	}
	// An assignment needing to resume owns its input before runtime admission.
	admitted, queued, err := op.AdmitConversation(ctx, receipt, msg)
	if err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return SendResult{FilesTransferred: queued}, DraftSendRefusedError()
		}
		return SendResult{FilesTransferred: queued}, op.MapAdmissionError(err)
	}
	if queued {
		retainFiles()
		op.ContinueQueuedInput()
		return SendResult{Receipt: admitted, FilesTransferred: true}, nil
	}
	if err := op.Store.CreateAttachmentReceipt(receipt); err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return SendResult{}, DraftSendRefusedError()
		}
		replay, accepted, replayErr := ReplayConversationInput(op.Store, receipt, err)
		if accepted {
			return SendResult{Receipt: replay}, nil
		}
		return SendResult{}, op.MapAdmissionError(replayErr)
	}
	// The receipt remains authoritative if marker retention fails.
	retainFiles()
	msg.Recovery = sourceID != ""
	_, err = op.SendMessage(ctx, id, msg)
	if errors.Is(err, runtime.ErrNoHandle) {
		woken, ae := op.Wake(ctx, id)
		if ae != nil {
			err = ae
		} else if woken {
			_, err = op.SendMessage(ctx, id, msg)
		}
	}
	if err != nil {
		return op.settleRefusal(id, msg.RequestID, err)
	}
	current, err := op.Store.AttachmentReceipt(id, msg.RequestID)
	if err != nil {
		return SendResult{FilesTransferred: true}, runtime.NewAPIError(runtime.CodeInternal, "message accepted; receipt temporarily unavailable")
	}
	return SendResult{Receipt: current, FilesTransferred: true}, nil
}

func (op Send) replayReceipt(id, sourceID, hash string, old state.AttachmentReceipt) (SendResult, *runtime.APIError) {
	if old.PayloadHash != hash {
		return SendResult{}, runtime.NewAPIError(runtime.CodeConflict, state.ErrChatSubmissionConflict.Error())
	}
	if sourceID != "" {
		repaired, err := op.Store.RepairAttachmentRecovery(id, sourceID, old.RequestID, hash)
		if err != nil {
			op.Log.Error("repair message recovery claim", "agent", id, "request_id", sourceID, "err", err)
		} else if repaired {
			op.NotifyRecoveryChanged(id, sourceID)
		}
	}
	return SendResult{Receipt: old, Replay: true}, nil
}

func (op Send) settleRefusal(id, requestID string, cause error) (SendResult, *runtime.APIError) {
	rec, err := op.Store.AttachmentReceipt(id, requestID)
	if err != nil {
		return SendResult{FilesTransferred: true}, runtime.NewAPIError(runtime.CodeInternal, "cannot verify message acceptance")
	}
	if rec.Delivery == "failed" {
		// Definite provider refusal keeps the receipt and assets for recovery.
		if ae, ok := cause.(*runtime.APIError); ok {
			return SendResult{FilesTransferred: true}, ae
		}
		return SendResult{FilesTransferred: true}, SessionOpError(cause)
	}
	if errors.Is(cause, runtime.ErrMessageAccepted) || rec.Delivery != "prepared" {
		return SendResult{Receipt: rec, FilesTransferred: true}, nil
	}
	if rec.DraftProvisional && (errors.Is(cause, runtime.ErrChatQueueFull) || errors.Is(cause, runtime.ErrAttachmentCapability) || errors.Is(cause, runtime.ErrEditInProgress)) {
		accepted, ae := ResolveDraftRefusal(op.Store, id, requestID, "admission_refused")
		if ae != nil || accepted.RequestID != "" {
			return SendResult{Receipt: accepted, FilesTransferred: true}, ae
		}
	}
	if err := op.Store.RemoveAttachmentReceipt(id, requestID); err != nil {
		if rec.DraftProvisional {
			return SendResult{FilesTransferred: true}, runtime.NewAPIError(runtime.CodeInternal, "cannot verify message acceptance")
		}
		return SendResult{Receipt: rec, FilesTransferred: true}, nil
	}
	switch {
	case errors.Is(cause, state.ErrDraftSendRefused):
		return SendResult{}, DraftSendRefusedError()
	case errors.Is(cause, runtime.ErrAttachmentCapability):
		return SendResult{}, runtime.NewAPIError(runtime.CodeAttachmentCapability, "This agent does not support native image input; select an image-capable runtime or remove the image")
	default:
		if ae, ok := cause.(*runtime.APIError); ok {
			return SendResult{}, ae
		}
		return SendResult{}, SessionOpError(cause)
	}
}
