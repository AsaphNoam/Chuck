package runtime

import (
	"encoding/json"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	maxSessionFailureBytes = 16 * 1024
	maxSessionFailureID    = 256
	maxSessionFailureText  = 2048
)

// QuotaEvidence is the bounded, typed evidence attached to a provider turn end.
// ResetAt is a verified applicable reset (TS-04.R96); it and Intervention are
// server-side recovery inputs, never part of the turn_end wire shape.
type QuotaEvidence struct {
	FailureID    string     `json:"failure_id"`
	Revision     int64      `json:"revision"`
	ResetAt      *time.Time `json:"-"`
	ResetSource  string     `json:"-"` // structured or text when ResetAt is set
	Intervention bool       `json:"-"`
	// SourceRequestIDs are the exact person input receipts the interrupted
	// prompt carried. They bind to the recovery chain, never to the transcript.
	SourceRequestIDs []string `json:"-"`
	// A qualified Antigravity terminal decoder also supplies the operation
	// and durable selection digest. The display projection cannot set this.
	AntigravitySelection state.AntigravityQuotaSelection `json:"-"`
}

// SessionFailureRecord is the safe correlation subset of an AIR failure. A
// later revision with the same ID can supersede an earlier quota failure.
// Text is the bounded title/details pair, used only for reset extraction after
// independent quota classification and as a terminal failure's visible reason;
// ObservedAt is when its frame arrived. Category/Severity are the validated
// AIR policy values, safe for diagnostics.
type SessionFailureRecord struct {
	ID         string
	Revision   int64
	Quota      bool
	Category   string
	Severity   string
	Text       string
	ObservedAt time.Time
}

type airSessionFailurePayload struct {
	ID       string   `json:"id"`
	Revision int64    `json:"revision"`
	Category string   `json:"category"`
	Severity string   `json:"severity"`
	Title    string   `json:"title"`
	Details  *string  `json:"details"`
	Reason   *string  `json:"reason"`
	Actions  []string `json:"actions"`
}

const boundAntigravityTurnFailure = "Antigravity reported a turn failure."

func (as *agentState) decodeTurnFailure(raw json.RawMessage) (SessionFailureRecord, bool) {
	failure, ok := decodeSessionFailureRecord(raw)
	if ok && as.usesSourceDiagnostics() {
		// The opaque ID still correlates updates with the terminal result
		// inside the turn. Only fixed feedback crosses the transcript boundary.
		failure.Text = boundAntigravityTurnFailure
	}
	return failure, ok
}

// decodeSessionFailureRecord recognizes either a prompt result's _meta or the
// session_info_update notification params. It accepts only the complete AIR
// envelope emitted by the pinned Claude and Codex adapters. Quota is the shared
// terminal policy (error + limit + empty actions); a valid later record with the
// same ID can supersede an earlier revision.
func decodeSessionFailureRecord(raw json.RawMessage) (SessionFailureRecord, bool) {
	if len(raw) == 0 || len(raw) > maxSessionFailureBytes {
		return SessionFailureRecord{}, false
	}
	var envelope struct {
		Meta   json.RawMessage `json:"_meta"`
		Update struct {
			SessionUpdate string          `json:"sessionUpdate"`
			Meta          json.RawMessage `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return SessionFailureRecord{}, false
	}
	meta := envelope.Meta
	if envelope.Update.SessionUpdate != "" {
		if envelope.Update.SessionUpdate != "session_info_update" {
			return SessionFailureRecord{}, false
		}
		meta = envelope.Update.Meta
	}
	var extensions struct {
		JetBrains struct {
			Air struct {
				Version        int                       `json:"version"`
				SessionFailure *airSessionFailurePayload `json:"sessionFailure"`
			} `json:"air"`
		} `json:"jetbrains"`
	}
	if len(meta) == 0 || json.Unmarshal(meta, &extensions) != nil || extensions.JetBrains.Air.Version < airVersion {
		return SessionFailureRecord{}, false
	}
	f := extensions.JetBrains.Air.SessionFailure
	if f == nil || f.ID == "" || len([]rune(f.ID)) > maxSessionFailureID || f.Revision < 1 ||
		!validSessionFailureCategory(f.Category) || (f.Severity != "error" && f.Severity != "warning") || f.Title == "" || f.Actions == nil {
		return SessionFailureRecord{}, false
	}
	if (f.Details != nil && len([]rune(*f.Details)) > maxSessionFailureText) || (f.Reason != nil && len([]rune(*f.Reason)) > maxSessionFailureText) || len([]rune(f.Title)) > maxSessionFailureText {
		return SessionFailureRecord{}, false
	}
	for _, action := range f.Actions {
		if action != "retry" && action != "login" && action != "new_session" {
			return SessionFailureRecord{}, false
		}
	}
	text := f.Title
	if f.Details != nil {
		text += "\n" + *f.Details
	}
	return SessionFailureRecord{ID: f.ID, Revision: f.Revision, Quota: f.Category == "limit" && f.Severity == "error" && len(f.Actions) == 0,
		Category: f.Category, Severity: f.Severity, Text: text, ObservedAt: time.Now().UTC()}, true
}

func validSessionFailureCategory(category string) bool {
	switch category {
	case "connection", "access", "limit", "request", "service", "unknown":
		return true
	default:
		return false
	}
}

func decodeSessionFailure(raw json.RawMessage) (QuotaEvidence, bool) {
	record, ok := decodeSessionFailureRecord(raw)
	if !ok || !record.Quota {
		return QuotaEvidence{}, false
	}
	return QuotaEvidence{FailureID: record.ID, Revision: record.Revision}, true
}
