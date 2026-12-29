package submission

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func OriginalRequestJSON(action, recoverySource string, msg runtime.Message) string {
	data, err := json.Marshal(OriginalRequest{Action: action, RecoveryRequestID: recoverySource, Text: msg.Text, Attachments: msg.Attachments})
	if err != nil {
		return ""
	}
	return string(data)
}

func ChatSubmissionLookupError(err error) *runtime.APIError {
	if errors.Is(err, state.ErrChatSubmissionConflict) {
		return runtime.NewAPIError(runtime.CodeConflict, state.ErrChatSubmissionConflict.Error())
	}
	return runtime.NewAPIError(runtime.CodeInternal, "cannot read message receipt")
}

func MessagePayloadHash(action string, msg runtime.Message) string {
	// Opaque ids differ on a multipart retry; hashes and ordered metadata define
	// the payload. The action prevents reusing Send's receipt for Steer.
	type item struct {
		Name, MIME, Hash, Kind string
		Size                   int64
	}
	files := []item{}
	for _, d := range msg.Attachments {
		files = append(files, item{d.Name, d.MIMEType, d.SHA256, d.Kind, d.Size})
	}
	data, _ := json.Marshal(struct {
		Action, Text string
		Files        []item
	}{action, msg.Text, files})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func AcceptedInputOutcome(in state.AttachmentReceipt) (outcome, delivery string) {
	switch {
	case in.Delivery == "failed":
		return InputRefused, ""
	case in.Delivery == "prepared" && (in.AssignmentTaskID != "" || in.ClaimedTaskID != ""):
		return InputAccepted, "queued"
	case in.Delivery == "unknown" || in.Delivery == "prepared":
		return InputUncertain, ""
	default:
		return InputAccepted, ReceiptDelivery(in.Delivery)
	}
}

func ReceiptDelivery(delivery string) string {
	switch delivery {
	case "claimed", "writing", "submitted":
		// Admitted to a provider turn; never a claim of consumption (TS-03.R99).
		return "sent"
	case "withdrawing":
		return "released"
	}
	return delivery
}

func SteerRefusalText(err error) string {
	reason := ""
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			if !errors.Is(e, runtime.ErrMessageAccepted) {
				reason = e.Error()
			}
		}
	}
	if reason == "" && err != nil && !errors.Is(err, runtime.ErrMessageAccepted) {
		reason = err.Error()
	}
	text := "The agent refused this steered message; nothing was delivered."
	if reason != "" {
		text += " " + reason
	}
	return text
}

func HeldChangedError() *runtime.APIError {
	return runtime.NewAPIError(runtime.CodeHeldChanged, "This queued message changed or is no longer pending. Refresh the queue and try again.")
}

func DraftSendRefusedError() *runtime.APIError {
	return runtime.NewAPIError(runtime.CodeConflict, "This Send was already refused; send the corrected draft with a new request.")
}

func ResolveDraftRefusal(store *state.Store, agentID, requestID, reason string) (state.AttachmentReceipt, *runtime.APIError) {
	decision, err := store.RecordDraftSendRefusal(agentID, requestID, reason)
	if errors.Is(err, state.ErrChatSubmissionConflict) {
		return state.AttachmentReceipt{}, ChatSubmissionLookupError(err)
	}
	if err == nil && decision == "refused" {
		return state.AttachmentReceipt{}, nil
	}
	if err == nil && decision == "accepted" {
		if rec, err := store.ChatMessageReceipt(agentID, requestID); err == nil {
			return rec, nil
		} else if errors.Is(err, state.ErrChatSubmissionConflict) {
			return state.AttachmentReceipt{}, ChatSubmissionLookupError(err)
		}
	}
	return state.AttachmentReceipt{}, runtime.NewAPIError(runtime.CodeInternal, "cannot verify the Send decision; check its status before retrying")
}

func SessionOpError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, runtime.ErrNoHandle):
		return runtime.NewAPIError(runtime.CodeNotFound, "agent not started")
	case errors.Is(err, runtime.ErrTurnInFlight):
		return runtime.NewAPIError(runtime.CodeConflict, "a turn is already in flight")
	case errors.Is(err, runtime.ErrChatQueueFull):
		// Refused before acceptance: the draft and the five entries stay (FS-03.R132).
		return runtime.NewAPIError(runtime.CodeQueueFull, "Queue full (5 of 5). Your message is kept; send it after a queued message goes out or withdraw one.")
	case errors.Is(err, runtime.ErrTurnActive):
		return runtime.NewAPIError(runtime.CodeTurnActive, "A turn is running. The oldest queued message sends when it ends, or Steer it in.")
	case errors.Is(err, runtime.ErrHeldChanged):
		return HeldChangedError()
	case errors.Is(err, runtime.ErrEditInProgress):
		// Refused before acceptance: the draft stays with the person (TS-01.R51).
		return runtime.NewAPIError(runtime.CodeEditInProgress, "Nothing was sent: this conversation is being edited. Your message is kept — send it once the edit finishes.")
	case errors.Is(err, runtime.ErrHistoryUnavailable):
		// A definite refusal: nothing reached the agent and the draft stays
		// with the person; Stop and approvals remain available (FS-03.R99).
		return runtime.NewAPIError(runtime.CodeConflict, "Nothing was sent: this conversation's history can't be saved right now. Your message is kept — try again once storage is available.")
	default:
		return runtime.NewAPIError(runtime.CodeInternal, err.Error())
	}
}

func SteerError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, runtime.ErrNoHandle):
		return runtime.NewAPIError(runtime.CodeNotFound, "agent not started")
	case errors.Is(err, runtime.ErrSteeringUnsupported):
		return runtime.NewAPIError(runtime.CodeConflict, "this agent's adapter does not support steering")
	case errors.Is(err, runtime.ErrNothingHeld):
		return runtime.NewAPIError(runtime.CodeConflict, "no message is held for this agent")
	case errors.Is(err, runtime.ErrHeldChanged):
		return runtime.NewAPIError(runtime.CodeHeldChanged, "held message changed; reload before steering")
	case errors.Is(err, runtime.ErrHistoryUnavailable), errors.Is(err, runtime.ErrTurnInFlight), errors.Is(err, runtime.ErrEditInProgress):
		// The same recoverable refusals Send reports: nothing reached the agent.
		return SessionOpError(err)
	default:
		return runtime.NewAPIError(runtime.CodeInternal, err.Error())
	}
}

func RecoveryChangedError() *runtime.APIError {
	return runtime.NewAPIError(runtime.CodeRecoveryChanged, "This recovered message is no longer available for this action. Refresh its delivery status.")
}

func ReplayConversationInput(store *state.Store, receipt state.AttachmentReceipt, cause error) (state.AttachmentReceipt, bool, error) {
	previous, err := store.ChatMessageReceipt(receipt.AgentID, receipt.RequestID)
	if errors.Is(err, state.ErrChatSubmissionConflict) || errors.Is(cause, state.ErrChatSubmissionConflict) {
		return state.AttachmentReceipt{}, false, ChatSubmissionLookupError(state.ErrChatSubmissionConflict)
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return state.AttachmentReceipt{}, false, ChatSubmissionLookupError(err)
	}
	if err != nil {
		return state.AttachmentReceipt{}, false, cause
	}
	if previous.PayloadHash != receipt.PayloadHash {
		return state.AttachmentReceipt{}, false, runtime.NewAPIError(runtime.CodeConflict, "request id already belongs to different content")
	}
	return previous, true, nil
}

type OriginalRequest struct {
	Action            string                  `json:"action"`
	RecoveryRequestID string                  `json:"recovery_request_id,omitempty"`
	Text              string                  `json:"text"`
	Attachments       []attachment.Descriptor `json:"attachments,omitempty"`
}

const (
	InputAccepted  = "accepted"  // the conversation or its assignment owns it
	InputUncertain = "uncertain" // it may have reached the provider; never replayed
	InputRefused   = "refused"   // refused before any effect; a deliberate resend is safe
)

func ValidRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
