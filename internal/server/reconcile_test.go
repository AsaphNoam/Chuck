package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func writeSessionTranscript(t *testing.T, srv *Server, agentID string, body string) {
	t.Helper()
	path := filepath.Join(srv.configStore.Home(), "sessions", agentID, transcript.LogFileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll transcript dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile transcript: %v", err)
	}
}

// transcriptEvent marshals a normalized runtime.Event into one NDJSON line.
func transcriptEvent(t *testing.T, agentID string, seq int, typ string, data any) string {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal event data: %v", err)
	}
	ev := runtime.Event{AgentID: agentID, Seq: int64(seq), Type: typ, Ts: "2026-07-02T00:00:00Z", Data: raw}
	line, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	return string(line) + "\n"
}

func TestLiveProcessProofSurvivesChatAndTerminalSweeps(t *testing.T) {
	s := testServer(t, true)
	if s.terminal == nil {
		t.Fatal("missing terminal reconciler")
	}
	id := seedHookAgent(t, s)
	birth := runtime.ProcessBirth(os.Getpid())
	if birth.IsZero() {
		t.Fatal("missing kernel birth")
	}
	for _, kind := range []string{"chat", "terminal"} {
		r := state.RunningEntry{AgentID: id, PID: os.Getpid(), Interface: kind, StartedAt: time.Now().Add(-time.Hour), ProcessBirth: birth}
		if err := s.stateStore.WriteRunning(r); err != nil {
			t.Fatal(err)
		}
		if n := s.pruneStaleRunning(); n != 0 {
			t.Fatalf("pruned live %s", kind)
		}
		if row, err := s.stateStore.ReadRunning(id); err != nil || row.ProcessBirth != birth {
			t.Fatalf("lost %s proof: %+v %v", kind, row, err)
		}
	}
}

func TestReconcileSessionsOnceAppliesStaleCorrection(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	old := time.Now().Add(-time.Hour).UnixMilli()
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: "old detail", LastTrace: "Stop",
		UpdatedAt: old,
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	body := transcriptEvent(t, agentID, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "the latest assistant "}) +
		transcriptEvent(t, agentID, 2, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "output line"}) +
		transcriptEvent(t, agentID, 3, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})

	writeSessionTranscript(t, srv, agentID, body)

	if got := srv.reconcileSessionsOnce(time.Now()); got != 1 {
		t.Fatalf("reconcile applied = %d, want 1", got)
	}
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Detail != "the latest assistant output line" {
		t.Fatalf("detail after reconcile = %q, want the joined assistant text", status.Detail)
	}
	// last_trace must stay within the §4.4 vocabulary — the sweep preserves the
	// prior trace rather than inventing an out-of-vocabulary "ReconcileSweep".
	if status.LastTrace != "Stop" {
		t.Fatalf("last_trace after reconcile = %q, want preserved %q", status.LastTrace, "Stop")
	}
}

// seedRetainedAgent seeds one more running agent with a stale status row, so a
// reconcile bound can be measured against several retained sessions rather than
// the single agent seedHookAgent provides.
func seedRetainedAgent(t *testing.T, srv *Server, agentID, detail string) {
	t.Helper()
	if err := srv.stateStore.WriteAgent(state.Agent{
		AgentID: agentID, Name: agentID, Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat",
		CreatedAt: time.Date(2026, 6, 22, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("WriteAgent %s: %v", agentID, err)
	}
	if err := srv.stateStore.WriteRunning(state.RunningEntry{
		AgentID: agentID, PID: 1, SessionID: "sess-" + agentID, Interface: "chat",
		HookToken: "tok_" + agentID, StartedAt: time.Date(2026, 6, 22, 10, 0, 1, 0, time.UTC),
	}); err != nil {
		t.Fatalf("WriteRunning %s: %v", agentID, err)
	}
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: detail, LastTrace: "Stop",
		UpdatedAt: time.Now().Add(-time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatalf("WriteStatus %s: %v", agentID, err)
	}
}

// The debounced per-path reconcile exists so a write to one transcript does not
// re-read every retained session. This pins that claim rather than only asserting
// the changed agent was corrected: several retained sessions are seeded stale,
// many deltas are streamed into one of them, and every other agent's status row
// must come back byte-identical afterwards. The contrast at the end is what makes
// the bound load-bearing — the whole-tree sweep corrects all of them from the same
// state, so a change that restored the walk inside reconcileSessionPath would be
// caught here instead of leaving a green test behind (FS-14.R16, INV §7/§10).
func TestReconcileSessionPathTouchesOnlyChangedTranscript(t *testing.T) {
	srv := testServer(t, true)
	changedID := seedHookAgent(t, srv)
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: changedID, State: "idle", Detail: "stale changed detail", LastTrace: "Stop",
		UpdatedAt: time.Now().Add(-time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	retained := []string{"a_other1", "a_other2", "a_other3"}
	for _, id := range retained {
		seedRetainedAgent(t, srv, id, "untouched detail "+id)
		writeSessionTranscript(t, srv, id,
			transcriptEvent(t, id, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "unrelated " + id}))
	}
	before := map[string]state.Status{}
	for _, id := range retained {
		status, err := srv.stateStore.ReadStatus(id)
		if err != nil {
			t.Fatalf("ReadStatus %s: %v", id, err)
		}
		before[id] = status
	}

	path := filepath.Join(srv.configStore.Home(), "sessions", changedID, transcript.LogFileName)
	body := ""
	for seq := 1; seq <= 200; seq++ {
		body += transcriptEvent(t, changedID, seq, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "d"})
		writeSessionTranscript(t, srv, changedID, body)
		srv.reconcileSessionPath(path, time.Now())
	}

	changed, err := srv.stateStore.ReadStatus(changedID)
	if err != nil {
		t.Fatalf("ReadStatus changed: %v", err)
	}
	if changed.Detail == "stale changed detail" {
		t.Fatal("the changed agent was never corrected")
	}
	for _, id := range retained {
		after, err := srv.stateStore.ReadStatus(id)
		if err != nil {
			t.Fatalf("ReadStatus %s: %v", id, err)
		}
		if after != before[id] {
			t.Fatalf("reconcileSessionPath touched %s: before=%+v after=%+v", id, before[id], after)
		}
	}

	// Same tree, same staleness: the whole-tree sweep does reach every retained
	// session, so the assertions above are measuring a real bound.
	if applied := srv.reconcileSessionsOnce(time.Now()); applied < len(retained) {
		t.Fatalf("whole-tree sweep applied = %d, want at least %d", applied, len(retained))
	}
}

// The card preview keeps the END of a long assistant message on both paths that
// build it (INV §2). The client's live preview keeps the tail, so a reload or a
// reconcile sweep must not flip the card to the head of the same message. Rune
// safety is asserted at the same boundary: a clip that cut bytes or UTF-16 code
// units would split the emoji and render a replacement character (FS-02.R9).
func TestReconcilePreviewKeepsMessageTailByCodePoint(t *testing.T) {
	if got := clipPreview("abcdef", 3); got != "def" {
		t.Fatalf("clipPreview kept %q, want the tail %q", got, "def")
	}
	// The 3-code-point tail of a string whose boundary falls inside an emoji.
	if got := clipPreview("ab😀cd", 3); got != "😀cd" {
		t.Fatalf("clipPreview kept %q, want %q", got, "😀cd")
	}
	if got := clipPreview("short", 10); got != "short" {
		t.Fatalf("clipPreview altered a string under the limit: %q", got)
	}

	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: "old detail", LastTrace: "Stop",
		UpdatedAt: time.Now().Add(-time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	long := strings.Repeat("h", 200) + "the tail the reader wants"
	writeSessionTranscript(t, srv, agentID,
		transcriptEvent(t, agentID, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: long})+
			transcriptEvent(t, agentID, 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"}))

	if got := srv.reconcileSessionsOnce(time.Now()); got != 1 {
		t.Fatalf("reconcile applied = %d, want 1", got)
	}
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if !strings.HasSuffix(status.Detail, "the tail the reader wants") {
		t.Fatalf("detail = %q, want the end of the message", status.Detail)
	}
	if utf8.RuneCountInString(status.Detail) != detailPreviewLimit {
		t.Fatalf("detail is %d runes, want the %d-rune bound", utf8.RuneCountInString(status.Detail), detailPreviewLimit)
	}
}

// Regression for the BLOCKING finding: a live idle agent whose transcript ends
// in a raw turn_end envelope must NOT have that raw JSON written into its
// status detail (which the card renders as its preview).
func TestReconcileSessionsOnceDoesNotWriteRawJSON(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	old := time.Now().Add(-time.Hour).UnixMilli()
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: "human readable", LastTrace: "Stop",
		UpdatedAt: old,
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	body := transcriptEvent(t, agentID, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "done thinking"}) +
		transcriptEvent(t, agentID, 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
	writeSessionTranscript(t, srv, agentID, body)

	srv.reconcileSessionsOnce(time.Now())
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if len(status.Detail) == 0 || status.Detail[0] == '{' {
		t.Fatalf("detail is raw JSON envelope: %q", status.Detail)
	}
	if status.Detail != "done thinking" {
		t.Fatalf("detail = %q, want the assistant text preview", status.Detail)
	}
}

// A transcript with no assistant text at all leaves the existing detail intact
// instead of clobbering it with a raw non-text envelope.
func TestReconcileSessionsOncePreservesDetailWithoutAssistantText(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	old := time.Now().Add(-time.Hour).UnixMilli()
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: "keep me", LastTrace: "Stop",
		UpdatedAt: old,
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	body := transcriptEvent(t, agentID, 1, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "t1", Name: "Bash"}) +
		transcriptEvent(t, agentID, 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
	writeSessionTranscript(t, srv, agentID, body)

	srv.reconcileSessionsOnce(time.Now())
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Detail != "keep me" {
		t.Fatalf("detail = %q, want preserved %q", status.Detail, "keep me")
	}
}

// CR-A7-4 (INV §16): the periodic sweep reads only transcripts whose stale
// correction could apply. A stopped agent's retained history is a FIFO here,
// so any read of it blocks the sweep; the live stale agent is still repaired.
func TestReconcileSweepSkipsIneligibleRetainedHistory(t *testing.T) {
	srv := testServer(t, true)
	live := seedHookAgent(t, srv)
	stopped := state.Agent{AgentID: "a_stopped1", Name: "Stopped", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteAgent(stopped); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	old := time.Now().Add(-time.Hour).UnixMilli()
	for id, st := range map[string]string{live: "idle", stopped.AgentID: "done"} {
		if err := srv.stateStore.WriteStatus(state.Status{AgentID: id, State: st, Detail: "old", LastTrace: "Stop", UpdatedAt: old}); err != nil {
			t.Fatalf("WriteStatus: %v", err)
		}
	}
	writeSessionTranscript(t, srv, live,
		transcriptEvent(t, live, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "live reply"}))
	fifo := filepath.Join(srv.configStore.Home(), "sessions", stopped.AgentID, transcript.LogFileName)
	if err := os.MkdirAll(filepath.Dir(fifo), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}

	applied := make(chan int, 1)
	go func() { applied <- srv.reconcileSessionsOnce(time.Now()) }()
	select {
	case got := <-applied:
		if got != 1 {
			t.Fatalf("reconcile applied = %d, want only the live stale agent", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("periodic sweep read a stopped agent's retained transcript")
	}
	if status, err := srv.stateStore.ReadStatus(stopped.AgentID); err != nil || status.Detail != "old" {
		t.Fatalf("stopped agent status = %+v, %v; want untouched", status, err)
	}
}

func TestReconcileSessionsOnceDoesNotOverrideFreshHook(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	fresh := time.Now().Add(time.Hour).UnixMilli()
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "busy", Detail: "fresh hook detail", LastTrace: "PostToolUse: Edit",
		UpdatedAt: fresh,
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	writeSessionTranscript(t, srv, agentID,
		transcriptEvent(t, agentID, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "stale transcript line"}))

	if got := srv.reconcileSessionsOnce(time.Now()); got != 0 {
		t.Fatalf("reconcile applied = %d, want 0", got)
	}
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Detail != "fresh hook detail" || status.LastTrace != "PostToolUse: Edit" {
		t.Fatalf("fresh status was overwritten: %+v", status)
	}
}

// ASRD-5: only the canonical transcript is fallback truth (TS-01.R8). An uploaded
// NDJSON attachment beside it whose records look like assistant text must not
// replace a stale card preview, and the sweep must not read it.
func TestReconcileIgnoresNonTranscriptSessionArtifacts(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	if err := srv.stateStore.WriteStatus(state.Status{
		AgentID: agentID, State: "idle", Detail: "real detail", LastTrace: "Stop",
		UpdatedAt: time.Now().Add(-time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	upload := filepath.Join(srv.configStore.Home(), "sessions", agentID, "attachments", "att_1", "log.ndjson")
	if err := os.MkdirAll(filepath.Dir(upload), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	body := transcriptEvent(t, agentID, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "unrelated upload"})
	if err := os.WriteFile(upload, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if got := srv.reconcileSessionsOnce(time.Now()); got != 0 {
		t.Fatalf("reconcile applied = %d, want 0 for a non-transcript artifact", got)
	}
	if srv.reconcileSessionPath(upload, time.Now()) {
		t.Fatal("watcher path accepted a non-transcript artifact")
	}
	status, err := srv.stateStore.ReadStatus(agentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.Detail != "real detail" {
		t.Fatalf("detail = %q, want the untouched real detail", status.Detail)
	}
}

// ASRD-5: a long streamed reply is previewed from a bounded tail rather than by
// retaining every delta; the preview is still the message's final 120 runes.
func TestLastAssistantPreviewBoundsRetainedReply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, transcript.LogFileName)
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		b.WriteString(transcriptEvent(t, "a_x", i, runtime.EvAssistantText, runtime.AssistantTextData{Delta: strings.Repeat("x", 99) + "y"}))
	}
	b.WriteString(transcriptEvent(t, "a_x", 5001, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "END"}))
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	var retained int
	got, err := lastAssistantPreviewFrom(path, func(n int) { retained = max(retained, n) })
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !strings.HasSuffix(got, "yEND") || utf8.RuneCountInString(got) != detailPreviewLimit {
		t.Fatalf("preview = %q, want the final %d runes", got, detailPreviewLimit)
	}
	if retained > previewRetainBytes+256 {
		t.Fatalf("retained %d bytes of reply, want at most about %d", retained, previewRetainBytes)
	}
	if _, err := lastAssistantPreviewFrom(filepath.Join(dir, "missing", transcript.LogFileName), nil); err != nil {
		t.Fatalf("missing transcript should be empty, not an error: %v", err)
	}
}

// OUTCOME-5 (INV §2, §7, §24): a retained turn end whose payload has the wrong
// shape is still the turn boundary; only its outcome is unknown. The card
// preview is the last reply, never the previous reply joined to it.
func TestLastAssistantPreviewKeepsBoundaryAtMalformedTurnEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), transcript.LogFileName)
	log := transcriptEvent(t, "a_x", 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "old turn"}) +
		transcriptEvent(t, "a_x", 2, runtime.EvTurnEnd, map[string]any{"stop_reason": 7}) +
		transcriptEvent(t, "a_x", 3, runtime.EvAssistantText, runtime.AssistantTextData{Delta: " new turn"})
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	if outcome, _, err := runtime.DecodeTurnEnd(runtime.Event{Type: runtime.EvTurnEnd, Data: []byte(`{"stop_reason":7}`)}); err == nil || outcome != runtime.TurnUnknown {
		t.Fatalf("fixture boundary decoded as %v, %v; want an undecodable payload", outcome, err)
	}
	got, err := lastAssistantPreviewFrom(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) != "new turn" {
		t.Fatalf("preview = %q, want only the last reply", got)
	}
}
