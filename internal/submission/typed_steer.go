package submission

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type TypedSteer struct {
	MapAdmissionError func(error) *runtime.APIError
	Receipts          SteerReceipts
	SteerMessage      func(context.Context, string, runtime.Message) (runtime.SteerOutcome, error)
}

// Submit retains markers only after the new receipt owns the files. Runtime
// owns admission and delivery. HTTP uses the final disposition for cleanup.
func (op TypedSteer) Submit(ctx context.Context, id string, msg runtime.Message, retainFiles func()) (SteerResult, *runtime.APIError) {
	if msg.RequestID == "" {
		msg.RequestID = newRequestID()
	}
	prepared, ae := op.prepare(id, msg)
	if ae != nil || prepared.Receipt.RequestID != "" {
		return prepared, ae
	}
	retainFiles()
	outcome, err := op.SteerMessage(ctx, id, msg)
	return op.Receipts.finish(id, msg.RequestID, outcome, err, prepared.FilesTransferred)
}

// prepare creates a receipt for typed Steer or returns an existing replay.
func (op TypedSteer) prepare(id string, msg runtime.Message) (SteerResult, *runtime.APIError) {
	if ae := op.Receipts.checkAvailable(); ae != nil {
		return SteerResult{}, ae
	}
	store := op.Receipts.Store
	hash := MessagePayloadHash("steer", msg)
	old, err := store.ChatMessageReceipt(id, msg.RequestID)
	if err == nil {
		if old.PayloadHash != hash {
			return SteerResult{}, runtime.NewAPIError(runtime.CodeConflict, state.ErrChatSubmissionConflict.Error())
		}
		return SteerResult{Receipt: old, Replay: true}, nil
	}
	if !errors.Is(err, state.ErrNotFound) {
		return SteerResult{}, ChatSubmissionLookupError(err)
	}
	data, _ := json.Marshal(msg)
	receipt := state.AttachmentReceipt{AgentID: id, RequestID: msg.RequestID, PayloadHash: hash, MessageJSON: string(data), Action: "steer",
		OriginalJSON: OriginalRequestJSON("steer", "", msg)}
	if err := store.CreateAttachmentReceipt(receipt); err != nil {
		if errors.Is(err, state.ErrDraftSendRefused) {
			return SteerResult{}, DraftSendRefusedError()
		}
		replay, accepted, replayErr := ReplayConversationInput(store, receipt, err)
		if accepted {
			return SteerResult{Receipt: replay}, nil
		}
		return SteerResult{}, op.MapAdmissionError(replayErr)
	}
	return SteerResult{FilesTransferred: true}, nil
}
