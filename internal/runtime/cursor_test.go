package runtime

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// TS-04.R126: Chuck offers cursors and the AIR rewind, and records rewind
// support only from the peer's own advertisement.
func TestRewindCapabilityIsOfferedAndNegotiated(t *testing.T) {
	caps, _ := json.Marshal(clientCapabilitiesFor(offered))
	if !strings.Contains(string(caps), `"cursors":{}`) || !strings.Contains(string(caps), `"sessionRewind"`) {
		t.Fatalf("client capabilities = %s", caps)
	}
	advertised := json.RawMessage(`{"agentCapabilities":{},"_meta":{"jetbrains":{"air":{"version":1,"capabilities":["sessionRewind"]}}}}`)
	if !negotiateCapabilities(advertised, offered).SessionRewind {
		t.Fatal("advertised rewind not recorded")
	}
	if negotiateCapabilities(advertised, clientOffer{}).SessionRewind {
		t.Fatal("rewind recorded without being offered")
	}
	for _, raw := range []string{`{}`, `{"_meta":{"jetbrains":{"air":{"version":0,"capabilities":["sessionRewind"]}}}}`, `{"_meta":{"jetbrains":{"air":{"capabilities":"sessionRewind"}}}}`} {
		if negotiateCapabilities(json.RawMessage(raw), offered).SessionRewind {
			t.Fatalf("rewind inferred from %s", raw)
		}
	}
}

func cursorFrame(session, id string, rewind bool) json.RawMessage {
	caps := `{"fork":{}}`
	if rewind {
		caps = `{"fork":{},"rewind":{}}`
	}
	return json.RawMessage(`{"sessionId":"` + session + `","update":{"sessionUpdate":"cursor_update","cursorId":"` + id + `","capabilities":` + caps + `}}`)
}

// TS-04.R126: the first cursor on the current session after a root prompt is
// the turn's point; a second, different one voids it; other sessions, turns
// without a prompt and repeats of the same cursor change nothing.
func TestTurnCursorAttribution(t *testing.T) {
	newState := func() *agentState { return &agentState{agentID: "a1", sessionID: "s1"} }
	t.Run("first cursor", func(t *testing.T) {
		as := newState()
		as.beginTurnCursor(7)
		as.observeCursorLocked("s1", cursorFrame("s1", "before:x", true))
		as.observeCursorLocked("s1", cursorFrame("s1", "before:x", true))
		as.observeCursorLocked("other", cursorFrame("other", "before:y", true))
		got := as.takeTurnCursorLocked()
		if got == nil || got.CursorID != "before:x" || !got.Fork || !got.Rewind || got.PromptSeq != 7 || got.SessionID != "s1" {
			t.Fatalf("cursor = %+v", got)
		}
		if as.takeTurnCursorLocked() != nil {
			t.Fatal("cursor survived its turn")
		}
	})
	t.Run("second cursor voids", func(t *testing.T) {
		as := newState()
		as.beginTurnCursor(7)
		as.observeCursorLocked("s1", cursorFrame("s1", "before:x", true))
		as.observeCursorLocked("s1", cursorFrame("s1", "before:y", true))
		as.observeCursorLocked("s1", cursorFrame("s1", "before:x", true))
		if got := as.takeTurnCursorLocked(); got != nil {
			t.Fatalf("voided cursor = %+v", got)
		}
	})
	t.Run("no root prompt", func(t *testing.T) {
		as := newState()
		as.observeCursorLocked("s1", cursorFrame("s1", "before:x", true))
		if got := as.takeTurnCursorLocked(); got != nil {
			t.Fatalf("cursor without a turn = %+v", got)
		}
	})
	t.Run("oversized id", func(t *testing.T) {
		as := newState()
		as.beginTurnCursor(7)
		as.observeCursorLocked("s1", cursorFrame("s1", strings.Repeat("x", 257), true))
		if got := as.takeTurnCursorLocked(); got != nil {
			t.Fatalf("oversized cursor = %+v", got)
		}
	})
}

// TS-04.R127's outcome table.
func TestClassifyRewind(t *testing.T) {
	for _, tc := range []struct {
		res     string
		err     error
		outcome RewindOutcome
		reason  string
	}{
		{`{"rewound":true}`, nil, RewindApplied, ""},
		{`{"rewound":false,"reason":"busy"}`, nil, RewindRefused, RewindReasonBusy},
		{`{"rewound":false,"reason":"backgroundWork"}`, nil, RewindRefused, RewindReasonBusy},
		{`{"rewound":false,"reason":"beforeCompaction"}`, nil, RewindRefused, RewindReasonCompaction},
		{`{"rewound":false,"reason":"clearedContext"}`, nil, RewindRefused, RewindReasonCompaction},
		{`{"rewound":false,"reason":"persistFailed"}`, nil, RewindRefused, RewindReasonRefused},
		{``, &rpcError{Code: -32601}, RewindRefused, RewindReasonUnsupported},
		{``, &rpcError{Code: -32602}, RewindRefused, RewindReasonStalePoint},
		{``, &rpcError{Code: -32002}, RewindRefused, RewindReasonRefused},
		{``, &rpcError{Code: -32603}, RewindUnknown, ""},
		{``, errors.New("transport closed"), RewindUnknown, ""},
		{`{}`, nil, RewindUnknown, ""},
	} {
		got := classifyRewind(json.RawMessage(tc.res), tc.err)
		if got.Outcome != tc.outcome || got.Reason != tc.reason {
			t.Errorf("%s %v = %+v", tc.res, tc.err, got)
		}
	}
}
