package runtime

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

func TestChatPromptEvidenceGatesQuotaAndRetainsFailure(t *testing.T) {
	warning := &SessionFailureRecord{ID: "f", Revision: 2, Severity: "warning"}
	quota := &SessionFailureRecord{ID: "f", Revision: 1, Severity: "error", Quota: true}
	rpc := &rpcError{Code: -32603, Data: json.RawMessage(`{"codexErrorInfo":"usageLimitExceeded"}`)}
	for _, tc := range []struct {
		name, backend         string
		evidence              promptEvidence
		negotiated, cancelled bool
		failure               *SessionFailureRecord
		quotaID               string
		terminal              bool
	}{
		{"clean recovery", "codex-acp", promptEvidence{current: warning, provider: TurnCompleted}, true, false, nil, "", false},
		{"retained failure suppresses RPC", "codex-acp", promptEvidence{current: warning, err: rpc}, true, false, warning, "", false},
		{"RPC without AIR evidence", "codex-acp", promptEvidence{err: rpc}, false, false, nil, "rpc:turn", false},
		{"older result leaves warning", "codex-acp", promptEvidence{current: warning, result: quota, provider: TurnCompleted}, true, false, warning, "", false},
		{"unnegotiated result", "codex-acp", promptEvidence{result: quota}, false, false, quota, "", false},
		{"unqualified Antigravity quota", antigravityBackendType, promptEvidence{result: quota}, true, false, quota, "", true},
		{"accepted cancel", "codex-acp", promptEvidence{result: quota}, true, true, quota, "", false},
		{"negotiated result", "codex-acp", promptEvidence{result: quota}, true, false, quota, "f", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := interpretChatPrompt(tc.backend, "turn", tc.evidence, tc.negotiated, tc.cancelled, rateLimitEvidence{}, time.Time{}, nil)
			var quotaID string
			if got.quota != nil {
				quotaID = got.quota.FailureID
			}
			if got.failure != tc.failure || got.terminalFailure != tc.terminal || quotaID != tc.quotaID {
				t.Fatalf("failure=%+v quota=%q terminal=%v; want %+v %q %v", got.failure, quotaID, got.terminalFailure, tc.failure, tc.quotaID, tc.terminal)
			}
		})
	}
}

// TS-04.R105 and R140. Cross-feed the provider carriers to every registered
// adapter, including the adapters without a qualified terminal quota carrier.
func TestPromptRPCCarrierByRegisteredAdapter(t *testing.T) {
	claude := &rpcError{Code: -32603, Data: json.RawMessage(`{"errorKind":"billing_error"}`)}
	codex := &rpcError{Code: -32603, Data: json.RawMessage(`{"codexErrorInfo":"usageLimitExceeded"}`)}
	want := map[string][2]bool{
		"claude-acp":      {true, false},
		"codex-acp":       {false, true},
		"opencode-acp":    {},
		"antigravity-acp": {},
	}
	for _, kind := range backend.Types() {
		t.Run(kind, func(t *testing.T) {
			expected, ok := want[kind]
			if !ok {
				t.Fatal("registered adapter needs a reviewed RPC-carrier expectation")
			}
			actual := [2]bool{rpcQuotaRefusal(kind, claude), rpcQuotaRefusal(kind, codex)}
			if actual != expected {
				t.Fatalf("Claude and Codex carriers = %v, want %v", actual, expected)
			}
		})
	}
}

func TestIsolatedPromptEvidencePrecedence(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	service := &SessionFailureRecord{ID: "same", Revision: 2, Category: "service", Severity: "error", ObservedAt: now}
	quota := &SessionFailureRecord{ID: "same", Revision: 1, Category: "limit", Severity: "error", Quota: true, ObservedAt: now}
	equalService, otherService := *service, *service
	equalService.Revision = quota.Revision
	otherService.ID = "other"
	rpc := &rpcError{Code: -32603, Data: json.RawMessage(`{"codexErrorInfo":"usageLimitExceeded"}`)}
	for _, tc := range []struct {
		name     string
		input    promptEvidence
		tool     bool
		hasReply bool
		check    string
		sidecar  SidecarStatus
	}{
		{"older quota result replaces non-quota update", promptEvidence{current: service, result: quota, provider: TurnCompleted}, false, true, "quota", SidecarQuota},
		{"newer non-quota result replaces quota update", promptEvidence{current: quota, result: service, provider: TurnCompleted}, false, true, "failed", SidecarFailed},
		{"equal non-quota result replaces quota update", promptEvidence{current: quota, result: &equalService, provider: TurnCompleted}, false, true, "failed", SidecarFailed},
		{"higher revision from another ID cannot clear quota", promptEvidence{current: quota, result: &otherService, provider: TurnCompleted}, false, true, "quota", SidecarQuota},
		{"quota from another ID displaces non-quota", promptEvidence{current: &otherService, result: quota, provider: TurnCompleted}, false, true, "quota", SidecarQuota},
		{"retained non-quota update with quota RPC", promptEvidence{current: service, err: rpc}, false, true, "failed", SidecarQuota},
		{"tool and quota RPC", promptEvidence{err: rpc}, true, true, "quota", SidecarIsolation},
		{"clean recovery", promptEvidence{current: quota, provider: TurnCompleted}, false, true, "ready", SidecarSucceeded},
		{"clean recovery without reply", promptEvidence{current: quota, provider: TurnCompleted}, false, false, "failed", SidecarFailed},
		{"unknown reason", promptEvidence{provider: TurnUnknown}, false, true, "failed", SidecarFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := interpretQuotaCheck("codex-acp", tc.input, tc.tool, tc.hasReply, rateLimitEvidence{}, now, time.UTC)
			sidecar, _ := interpretSidecarPrompt("codex-acp", tc.input, tc.tool, tc.hasReply)
			if check.Outcome != tc.check || sidecar != tc.sidecar {
				t.Fatalf("check = %q, sidecar = %q, want %q and %q", check.Outcome, sidecar, tc.check, tc.sidecar)
			}
		})
	}
}

func TestPromptFailureObservationAtEqualRevision(t *testing.T) {
	first := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	later := first.Add(time.Minute)
	update := &SessionFailureRecord{ID: "same", Revision: 1, ObservedAt: first}
	failure := &SessionFailureRecord{ID: "same", Revision: 1, Quota: true, ObservedAt: later}
	for _, tc := range []struct {
		name     string
		result   bool
		isolated bool
		quota    bool
		observed time.Time
	}{
		{"chat update preserves current", false, false, false, first},
		{"chat result preserves first arrival", true, false, true, first},
		{"isolated update retains quota arrival", false, true, true, later},
		{"isolated result retains result arrival", true, true, true, later},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := selectPromptFailure(update, failure, tc.result, tc.isolated)
			if got.Quota != tc.quota || !got.ObservedAt.Equal(tc.observed) {
				t.Fatalf("selected %+v, want quota=%v observed=%v", got, tc.quota, tc.observed)
			}
		})
	}
}

func TestIsolatedCallersAcceptOlderQuotaResult(t *testing.T) {
	env := []string{
		"FAKEACP_FAILURE_UPDATE=" + quotaFailure("same", 2, "service", "error"),
		"FAKEACP_FAILURE_RESULT=" + quotaFailure("same", 1, "limit", "error"),
	}
	t.Run("check", func(t *testing.T) {
		h := newQuotaCheckHarness(t)
		spec, sessions := h.spec("claude-acp", env...)
		out := h.c.RunQuotaCheck(t.Context(), spec)
		if out.Outcome != "quota" || !out.Cleaned || len(*sessions) != 1 || (*sessions)[0] != out.SessionID {
			t.Fatalf("check = %+v, sessions = %v, want quota and exact session cleanup", out, *sessions)
		}
	})
	t.Run("sidecar", func(t *testing.T) {
		h := newQuotaCheckHarness(t)
		spec, sessions := h.sidecar("claude-acp", env...)
		out := h.c.RunSidecar(t.Context(), spec)
		if out.Status != SidecarQuota || out.Text != "" || len(*sessions) != 1 || (*sessions)[0] != out.SessionID {
			t.Fatalf("sidecar = %+v, sessions = %v, want quota without a reply", out, *sessions)
		}
		h.assertDisposed(t, h.newDump, out, h.closeLog)
	})
}

func TestIsolatedPromptUpdatesRequireTheExactSession(t *testing.T) {
	raw := json.RawMessage(codexQuotaUpdate)
	probe := &quotaCheckProbe{sessionID: "current"}
	sink := &sidecarSink{sessionID: "current"}
	probe.onNotification("session/update", raw)
	sink.onNotification("session/update", raw)
	if probe.failure != nil || sink.failure != nil {
		t.Fatalf("wrong session contributed failure evidence: check %+v, sidecar %+v", probe.failure, sink.failure)
	}
	probe.sessionID, sink.sessionID = "s1", "s1"
	probe.onNotification("session/update", raw)
	sink.onNotification("session/update", raw)
	for _, failure := range []*SessionFailureRecord{probe.failure, sink.failure} {
		if failure == nil || failure.ID != "turn-2:error" || !failure.Quota {
			t.Fatalf("exact session failure = %+v, want recognized quota", failure)
		}
	}
}
