package index

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func openTestDB(t *testing.T) (*state.Store, string) {
	t.Helper()
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st, home
}

func meta() runtime.SessionMetaData {
	return runtime.SessionMetaData{
		Name:            "Atlas",
		Role:            "implementer",
		Project:         "my-app",
		Backend:         "claude",
		Model:           "sonnet-4-6",
		Interface:       "chat",
		Group:           "auth",
		Cwd:             "/workspace/my-app",
		SystemPromptSHA: "sha256:abc",
		EnvKeys:         []string{"OPENAI_BASE_URL"},
		CreatedAt:       "2026-06-28T10:00:00Z",
		SessionID:       "sess-1",
	}
}

func ev(t *testing.T, seq int64, typ string, data any) runtime.Event {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal event data: %v", err)
	}
	return runtime.Event{
		AgentID: "a_index",
		Seq:     seq,
		Type:    typ,
		Data:    raw,
		Ts:      time.Date(2026, 6, 28, 10, 0, int(seq), 0, time.UTC).Format(time.RFC3339),
	}
}

func fixtureEvents(t *testing.T) []runtime.Event {
	m := meta()
	metaRaw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	return []runtime.Event{
		{AgentID: "a_index", Seq: 0, Type: runtime.EvSessionMeta, Data: metaRaw, Ts: m.CreatedAt},
		ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "distinctive quartz phrase"}),
		ev(t, 2, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "tc_edit", Name: "Edit", Args: json.RawMessage(`{"file_path":"/workspace/my-app/src/auth.ts"}`), Status: "in_progress"}),
		ev(t, 3, runtime.EvDiff, runtime.DiffData{ToolCallID: "tc_edit", Path: "/workspace/my-app/src/auth.ts", NewText: "package auth"}),
		ev(t, 4, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "tc_cmd", Name: "Bash", Args: json.RawMessage(`{"command":"go test ./..."}`), Status: "in_progress"}),
		ev(t, 5, runtime.EvToolResult, runtime.ToolResultData{ToolCallID: "tc_cmd", Status: "completed", Content: json.RawMessage(`"ok"`)}),
		ev(t, 6, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn", ContextPct: 0.42,
			ContextCounts: &state.ContextCounts{ContextUsed: 84000, ContextSize: 200000}}),
	}
}

// assertLastContextPair proves the session rollup keeps the exact pair with
// its percentage (TS-02.R39).
func assertLastContextPair(t *testing.T, db *sql.DB, wantUsed, wantSize int64) {
	t.Helper()
	var used, size sql.NullInt64
	if err := db.QueryRow(`SELECT last_context_used, last_context_size FROM sessions WHERE agent_id = 'a_index'`).Scan(&used, &size); err != nil {
		t.Fatalf("read last context pair: %v", err)
	}
	if !used.Valid || !size.Valid || used.Int64 != wantUsed || size.Int64 != wantSize {
		t.Fatalf("last context pair = %+v/%+v, want %d/%d", used, size, wantUsed, wantSize)
	}
}

func indexFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	ix := New(db)
	for _, e := range fixtureEvents(t) {
		if err := ix.OnEvent("a_index", e); err != nil {
			t.Fatalf("OnEvent seq %d: %v", e.Seq, err)
		}
		if e.Type == runtime.EvTurnEnd {
			var d runtime.TurnEndData
			_ = json.Unmarshal(e.Data, &d)
			if err := ix.OnTurnEnd("a_index", runtime.TurnRollup{LastSeq: e.Seq, LastContextPct: d.ContextPct, LastContext: d.ContextCounts, UpdatedAt: e.Ts}); err != nil {
				t.Fatalf("OnTurnEnd: %v", err)
			}
		}
	}
}

func TestIndexerFTSAndRollups(t *testing.T) {
	st, _ := openTestDB(t)
	indexFixture(t, st.DB())

	var turnCount, eventCount, lastSeq, filesTouched, commandsRun int
	var contextPct float64
	if err := st.DB().QueryRow(`
SELECT turn_count, event_count, last_seq, last_context_pct, files_touched, commands_run
FROM sessions WHERE agent_id = 'a_index'`).Scan(&turnCount, &eventCount, &lastSeq, &contextPct, &filesTouched, &commandsRun); err != nil {
		t.Fatalf("session rollup: %v", err)
	}
	if turnCount != 1 || eventCount != 6 || lastSeq != 6 || contextPct != 0.42 || filesTouched != 1 || commandsRun != 1 {
		t.Fatalf("rollup = turns:%d events:%d last:%d pct:%v files:%d commands:%d", turnCount, eventCount, lastSeq, contextPct, filesTouched, commandsRun)
	}
	assertLastContextPair(t, st.DB(), 84000, 200000)

	var path string
	var editCount, hasDiff int
	var diffRefs string
	if err := st.DB().QueryRow(`SELECT path, edit_count, has_diff, diff_refs FROM tracked_files WHERE agent_id = 'a_index'`).Scan(&path, &editCount, &hasDiff, &diffRefs); err != nil {
		t.Fatalf("tracked file: %v", err)
	}
	if path != "src/auth.ts" || editCount != 2 || hasDiff != 1 || diffRefs == "[]" {
		t.Fatalf("tracked file = path:%q edit:%d diff:%d refs:%s", path, editCount, hasDiff, diffRefs)
	}

	var command, status string
	if err := st.DB().QueryRow(`SELECT command, exit_status FROM tracked_commands WHERE agent_id = 'a_index'`).Scan(&command, &status); err != nil {
		t.Fatalf("tracked command: %v", err)
	}
	if command != "go test ./..." || status != "completed" {
		t.Fatalf("tracked command = %q/%q", command, status)
	}
}

// A failed clone's rollback removes every index row the agent had, leaving other
// agents' rows alone (TS-02.R35, INV §15).
func TestRemoveAgentDropsOnlyThatAgentsRows(t *testing.T) {
	st, _ := openTestDB(t)
	indexFixture(t, st.DB())
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_other", meta()); err != nil {
		t.Fatalf("upsert other: %v", err)
	}
	if err := ix.RemoveAgent("a_index"); err != nil {
		t.Fatalf("RemoveAgent: %v", err)
	}
	for _, table := range []string{"sessions", "tracked_files", "tracked_commands", "sessions_fts"} {
		var n int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE agent_id = 'a_index'`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("%s kept %d rows for the removed agent", table, n)
		}
	}
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions WHERE agent_id = 'a_other'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("other agent's session row = %d, %v", n, err)
	}
}

// FS-13.A5: annotation excerpts and instructions join archive search even
// though a dashboard annotation does not finish an ACP turn.
func TestAnnotationFlushesSearchableContent(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	if err := ix.UpsertSessionMeta("a_index", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	annotation := ev(t, 1, runtime.EvAnnotation, runtime.AnnotationData{Annotations: []runtime.Annotation{{
		Seq: 7, Excerpt: "suspect boundary condition", Instruction: "add a regression test for the annotation path",
	}}, Target: runtime.AnnotationTarget{Kind: "self", AgentID: "a_index"}})
	if err := ix.OnEvent("a_index", annotation); err != nil {
		t.Fatalf("OnEvent annotation: %v", err)
	}
	if err := ix.FlushContent("a_index", annotation.Seq, annotation.Ts); err != nil {
		t.Fatalf("FlushContent: %v", err)
	}
	var content string
	if err := st.DB().QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = ? AND document_id = 'flush:1'`, "a_index").Scan(&content); err != nil {
		t.Fatalf("read indexed annotation: %v", err)
	}
	if !strings.Contains(content, "regression test for the annotation path") {
		t.Fatalf("annotation instruction not indexed: %q", content)
	}
}

// TS-02.R16 / INV §2+§5: the boundary event and its immutable-document flush
// are one sequence-aware critical section. A later event cannot leak backward
// into the document even when it arrives while the flush is paused.
func TestTurnEndBoundaryCannotCaptureNextEvent(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_index", meta()); err != nil {
		t.Fatal(err)
	}
	if err := ix.OnEvent("a_index", ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "prior turn marker"})); err != nil {
		t.Fatal(err)
	}
	assertAtomicBoundary(t, ix,
		func() error {
			boundary := ev(t, 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn", ContextPct: 0.4})
			return ix.OnEventAndTurnEnd("a_index", boundary, runtime.TurnRollup{LastSeq: 2, LastContextPct: 0.4, UpdatedAt: boundary.Ts})
		},
		"turn:2",
	)
}

func TestAnnotationBoundaryCannotCaptureNextEvent(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_index", meta()); err != nil {
		t.Fatal(err)
	}
	if err := ix.OnEvent("a_index", ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "prior annotation marker"})); err != nil {
		t.Fatal(err)
	}
	assertAtomicBoundary(t, ix,
		func() error {
			boundary := ev(t, 2, runtime.EvAnnotation, runtime.AnnotationData{Annotations: []runtime.Annotation{{Instruction: "review this boundary"}}})
			return ix.OnEventAndFlushContent("a_index", boundary, boundary.Seq, boundary.Ts)
		},
		"flush:2",
	)
}

func assertAtomicBoundary(t *testing.T, ix *Indexer, boundary func() error, documentID string) {
	t.Helper()
	entered := make(chan struct{})
	release := make(chan struct{})
	ix.beforeBoundaryFlush = func() {
		close(entered)
		<-release
	}
	boundaryDone := make(chan error, 1)
	go func() { boundaryDone <- boundary() }()
	<-entered

	nextEvent := ev(t, 3, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "next document marker"})
	nextDone := make(chan error, 1)
	go func() {
		nextDone <- ix.OnEvent("a_index", nextEvent)
	}()
	select {
	case err := <-nextDone:
		t.Fatalf("next event entered the paused boundary: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	if err := <-boundaryDone; err != nil {
		t.Fatal(err)
	}
	if err := <-nextDone; err != nil {
		t.Fatal(err)
	}
	ix.beforeBoundaryFlush = nil

	var content string
	if err := ix.db.QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = ? AND document_id = ?`, "a_index", documentID).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "next document marker") {
		t.Fatalf("later event leaked into %s: %q", documentID, content)
	}
	if err := ix.OnTurnEnd("a_index", runtime.TurnRollup{LastSeq: 3, UpdatedAt: nextEvent.Ts}); err != nil {
		t.Fatal(err)
	}
	var next string
	if err := ix.db.QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = ? AND document_id = 'turn:3'`, "a_index").Scan(&next); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, "next document marker") {
		t.Fatalf("later event missing from next document: %q", next)
	}
}

func TestResumeAfterRestartPreservesFTSContent(t *testing.T) {
	st, _ := openTestDB(t)
	db := st.DB()

	// First process: index a session and flush a turn into an immutable document.
	indexFixture(t, db)
	var before string
	if err := db.QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:6'`).Scan(&before); err != nil {
		t.Fatalf("read fts content before restart: %v", err)
	}
	if !strings.Contains(before, "distinctive quartz") {
		t.Fatalf("pre-restart content missing original phrase: %q", before)
	}

	// Second process (restart/resume): a brand-new Indexer with an empty
	// in-memory buffer over the same DB. A resumed turn brings new content.
	ix2 := New(db)
	if err := ix2.OnEvent("a_index", ev(t, 7, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "post restart marker"})); err != nil {
		t.Fatalf("OnEvent after restart: %v", err)
	}
	if err := ix2.OnTurnEnd("a_index", runtime.TurnRollup{LastSeq: 7, UpdatedAt: "2026-06-28T11:00:00Z"}); err != nil {
		t.Fatalf("OnTurnEnd after restart: %v", err)
	}

	var original, resumed string
	if err := db.QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:6'`).Scan(&original); err != nil {
		t.Fatalf("read original document after restart: %v", err)
	}
	if err := db.QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:7'`).Scan(&resumed); err != nil {
		t.Fatalf("read resumed document: %v", err)
	}
	if original != before {
		t.Fatalf("original document changed after resume: before %q after %q", before, original)
	}
	if !strings.Contains(resumed, "post restart marker") {
		t.Fatalf("new phrase missing after resume: %q", resumed)
	}
}

// FS-05.A11: later turns append documents and metadata updates replace only
// the metadata document.
func TestTurnsAppendWithoutRewritingEarlierDocuments(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_index", meta()); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	if err := ix.OnEvent("a_index", ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "first immutable marker"})); err != nil {
		t.Fatalf("first OnEvent: %v", err)
	}
	if err := ix.OnTurnEnd("a_index", runtime.TurnRollup{LastSeq: 2, UpdatedAt: "2026-06-28T10:00:02Z"}); err != nil {
		t.Fatalf("first OnTurnEnd: %v", err)
	}
	if len(ix.content) != 0 {
		t.Fatalf("turn buffer retained after flush: %+v", ix.content)
	}
	var first string
	if err := st.DB().QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:2'`).Scan(&first); err != nil {
		t.Fatalf("read first document: %v", err)
	}

	if err := ix.OnEvent("a_index", ev(t, 3, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "second separate marker"})); err != nil {
		t.Fatalf("second OnEvent: %v", err)
	}
	if err := ix.OnTurnEnd("a_index", runtime.TurnRollup{LastSeq: 4, UpdatedAt: "2026-06-28T10:00:04Z"}); err != nil {
		t.Fatalf("second OnTurnEnd: %v", err)
	}
	var after string
	if err := st.DB().QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:2'`).Scan(&after); err != nil {
		t.Fatalf("reread first document: %v", err)
	}
	if after != first {
		t.Fatalf("first document rewritten: before %q after %q", first, after)
	}
	var transcriptDocuments int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE agent_id = 'a_index' AND document_id <> 'metadata'`).Scan(&transcriptDocuments); err != nil {
		t.Fatalf("count transcript documents: %v", err)
	}
	if transcriptDocuments != 2 {
		t.Fatalf("transcript document count = %d, want 2", transcriptDocuments)
	}
}

func TestReindexRebuildsFromRawLogs(t *testing.T) {
	st, home := openTestDB(t)
	w, err := transcript.Open(home, "a_index", nil)
	if err != nil {
		t.Fatalf("transcript.Open: %v", err)
	}
	for _, e := range fixtureEvents(t) {
		if err := w.Append(e); err != nil {
			t.Fatalf("Append seq %d: %v", e.Seq, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close writer: %v", err)
	}

	if _, err := st.DB().Exec(`INSERT INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at) VALUES ('stale','stale','r','p','b','m','chat','','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert stale row: %v", err)
	}
	if err := Reindex(home, st.DB()); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("Reindex error = %v, want missing-source identity", err)
	}
	var count int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions WHERE agent_id = 'stale'`).Scan(&count); err != nil {
		t.Fatalf("count stale: %v", err)
	}
	if count != 1 {
		t.Fatalf("source-absent sessions count = %d, want 1 (not a pruning operation)", count)
	}
	var agentID string
	if err := st.DB().QueryRow(`SELECT agent_id FROM sessions_fts WHERE content LIKE ?`, `%distinctive quartz%`).Scan(&agentID); err != nil {
		t.Fatalf("fts content after reindex: %v", err)
	}
	if agentID != "a_index" {
		t.Fatalf("fts after reindex agent = %q, want a_index", agentID)
	}
	assertLastContextPair(t, st.DB(), 84000, 200000)
}

// TestReindexIsolatesBadAgent guards the BLOCKING finding that Reindex wiped
// every agent's index up front and then aborted on the FIRST bad transcript,
// leaving the archive partially destroyed. A good agent must remain fully
// reindexed even when another agent's transcript is unreadable, and Reindex
// must report the skipped agent via a non-nil aggregated error.
func TestReindexIsolatesBadAgent(t *testing.T) {
	st, home := openTestDB(t)

	// Good agent: a real, replayable transcript.
	w, err := transcript.Open(home, "a_index", nil)
	if err != nil {
		t.Fatalf("transcript.Open good: %v", err)
	}
	for _, e := range fixtureEvents(t) {
		if err := w.Append(e); err != nil {
			t.Fatalf("Append seq %d: %v", e.Seq, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close writer: %v", err)
	}

	// Bad agent: its transcript.ndjson is a directory, so ReadAll fails. This
	// is the "one bad transcript" that must not abort the whole reindex.
	badDir := filepath.Join(home, "sessions", "a_bad")
	if err := os.MkdirAll(filepath.Join(badDir, "transcript.ndjson"), 0o755); err != nil {
		t.Fatalf("make bad transcript dir: %v", err)
	}

	err = Reindex(home, st.DB())
	if err == nil {
		t.Fatalf("Reindex returned nil, want aggregated error naming skipped agent")
	}
	if !strings.Contains(err.Error(), "a_bad") {
		t.Fatalf("Reindex error = %v, want it to name a_bad", err)
	}

	// The good agent must still be fully in the index despite the bad one.
	var agentID string
	if err := st.DB().QueryRow(`SELECT agent_id FROM sessions WHERE agent_id = 'a_index'`).Scan(&agentID); err != nil {
		t.Fatalf("good agent missing from sessions after reindex: %v", err)
	}
	if agentID != "a_index" {
		t.Fatalf("sessions agent = %q, want a_index", agentID)
	}
	var ftsAgent string
	if err := st.DB().QueryRow(`SELECT agent_id FROM sessions_fts WHERE content LIKE ?`, `%distinctive quartz%`).Scan(&ftsAgent); err != nil {
		t.Fatalf("good agent fts content missing after reindex: %v", err)
	}
	if ftsAgent != "a_index" {
		t.Fatalf("fts agent = %q, want a_index", ftsAgent)
	}
}

// TestReindexPreservesFinalPartialTurn guards the BLOCKING finding that
// reindexAgent's post-loop flush only ran when NO turn_end was ever seen. A
// transcript with one completed turn followed by a crash mid-later-turn left
// the final assistant text sitting only in the in-memory buffer, so reindex
// silently dropped the most recent partial turn's searchable content.
func TestReindexPreservesFinalPartialTurn(t *testing.T) {
	st, home := openTestDB(t)
	w, err := transcript.Open(home, "a_index", nil)
	if err != nil {
		t.Fatalf("transcript.Open: %v", err)
	}
	m := meta()
	metaRaw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	events := []runtime.Event{
		{AgentID: "a_index", Seq: 0, Type: runtime.EvSessionMeta, Data: metaRaw, Ts: m.CreatedAt},
		// Turn 1: completed (has a turn_end).
		ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "turnone_alpha_phrase"}),
		ev(t, 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn", ContextPct: 0.3}),
		// Turn 2: partial — crash before a turn_end.
		ev(t, 3, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "turntwo_partial_bravo_phrase"}),
	}
	for _, e := range events {
		if err := w.Append(e); err != nil {
			t.Fatalf("Append seq %d: %v", e.Seq, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close writer: %v", err)
	}

	if err := Reindex(home, st.DB()); err != nil {
		t.Fatalf("Reindex: %v", err)
	}

	// The completed turn's phrase is searchable (never in question) ...
	var agentID string
	if err := st.DB().QueryRow(`SELECT agent_id FROM sessions_fts WHERE content LIKE ?`, `%turnone_alpha_phrase%`).Scan(&agentID); err != nil {
		t.Fatalf("completed-turn phrase missing after reindex: %v", err)
	}
	// ... and so must the partial (unterminated) turn's phrase.
	if err := st.DB().QueryRow(`SELECT agent_id FROM sessions_fts WHERE content LIKE ?`, `%turntwo_partial_bravo_phrase%`).Scan(&agentID); err != nil {
		t.Fatalf("partial-turn phrase dropped by reindex (BLOCKING regression): %v", err)
	}
	if agentID != "a_index" {
		t.Fatalf("fts agent = %q, want a_index", agentID)
	}
}

func TestReindexPreservesAnnotationFlushBoundary(t *testing.T) {
	st, home := openTestDB(t)
	w, err := transcript.Open(home, "a_index", nil)
	if err != nil {
		t.Fatalf("transcript.Open: %v", err)
	}
	m := meta()
	metaRaw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	events := []runtime.Event{
		{AgentID: "a_index", Seq: 0, Type: runtime.EvSessionMeta, Data: metaRaw, Ts: m.CreatedAt},
		ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "before annotation marker"}),
		ev(t, 2, runtime.EvAnnotation, runtime.AnnotationData{OverallInstruction: "review this annotation boundary"}),
		ev(t, 3, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "after annotation marker"}),
		ev(t, 4, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn", ContextPct: 0.2}),
	}
	for _, event := range events {
		if err := w.Append(event); err != nil {
			t.Fatalf("append seq %d: %v", event.Seq, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close transcript: %v", err)
	}
	if err := Reindex(home, st.DB()); err != nil {
		t.Fatalf("Reindex: %v", err)
	}

	var flushed, completed string
	if err := st.DB().QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'flush:2'`).Scan(&flushed); err != nil {
		t.Fatalf("read annotation flush document: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT content FROM sessions_fts WHERE agent_id = 'a_index' AND document_id = 'turn:4'`).Scan(&completed); err != nil {
		t.Fatalf("read post-annotation turn document: %v", err)
	}
	if !strings.Contains(flushed, "before annotation marker") || !strings.Contains(flushed, "annotation boundary") {
		t.Fatalf("annotation flush content = %q", flushed)
	}
	if strings.Contains(completed, "before annotation marker") || !strings.Contains(completed, "after annotation marker") {
		t.Fatalf("post-annotation turn content = %q", completed)
	}
}

// TestReindexRetainsSQLiteOnlySessionFields guards META-1: a terminal agent's
// native ID is learned by the authenticated SessionStart hook and the live
// effort/fast settings are committed only to SQLite, so neither is in the
// transcript. Offline reindex must carry them across, including for an agent
// whose replay fails, while an empty retained ID keeps the transcript's.
func TestReindexRetainsSQLiteOnlySessionFields(t *testing.T) {
	st, home := openTestDB(t)
	open := func(id string, m runtime.SessionMetaData) {
		t.Helper()
		if err := st.WriteAgent(state.Agent{AgentID: id, Name: m.Name, Role: m.Role, Project: m.Project,
			Backend: m.Backend, Model: m.Model, Interface: m.Interface, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		w, err := transcript.Open(home, id, &m)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := New(st.DB()).UpsertSessionMeta(id, m); err != nil {
			t.Fatal(err)
		}
	}

	term := meta()
	term.Interface, term.SessionID = "terminal", ""
	open("a_term", term)
	if err := st.WriteRunning(state.RunningEntry{AgentID: "a_term", PID: os.Getpid(), Interface: "terminal",
		HookToken: "meta-token", Generation: "g_meta", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := state.NewManager(st, nil).ApplyHook("meta-token", state.HookPayload{
		AgentID: "a_term", Event: "SessionStart", State: "idle", SessionID: "native-learned-after-start"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRunningRetainingSession("a_term", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateAgentSessionSettings("a_term", "high", true, true); err != nil {
		t.Fatal(err)
	}

	// Legacy chat row: no retained ID beyond the transcript's own.
	open("a_chat", meta())

	// An agent whose transcript later becomes unreadable keeps its retained ID
	// on the partially replayed row rather than losing it with the error.
	bad := meta()
	bad.SessionID = ""
	open("a_bad", bad)
	if _, err := st.DB().Exec(`UPDATE sessions SET last_session_id = 'native-bad' WHERE agent_id = 'a_bad'`); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(home, "sessions", "a_bad", "transcript.ndjson"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"seq":1,"type":"session_meta","data":"not metadata","ts":"2026-06-28T10:01:00Z"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if err := Reindex(home, st.DB()); err == nil || !strings.Contains(err.Error(), "a_bad") {
		t.Fatalf("Reindex error = %v, want it to name a_bad", err)
	}
	got, err := st.ReadSession("a_term")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSessionID != "native-learned-after-start" || got.Effort != "high" || !got.Fast {
		t.Fatalf("terminal snapshot after reindex = id %q effort %q fast %v", got.LastSessionID, got.Effort, got.Fast)
	}
	if chat, err := st.ReadSession("a_chat"); err != nil || chat.LastSessionID != "sess-1" {
		t.Fatalf("chat snapshot after reindex = %+v, %v", chat, err)
	}
	if b, err := st.ReadSession("a_bad"); err != nil || b.LastSessionID != "native-bad" {
		t.Fatalf("failed-replay snapshot after reindex = %+v, %v", b, err)
	}
}

func TestReindexMissingSessionsDirIsNoop(t *testing.T) {
	st, home := openTestDB(t)
	if err := os.RemoveAll(filepath.Join(home, "sessions")); err != nil {
		t.Fatalf("remove sessions dir: %v", err)
	}
	if err := Reindex(home, st.DB()); err != nil {
		t.Fatalf("Reindex missing sessions: %v", err)
	}
	var rows []string
	got, err := st.DB().Query(`SELECT agent_id FROM sessions`)
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	defer got.Close()
	for got.Next() {
		var id string
		if err := got.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		rows = append(rows, id)
	}
	if !reflect.DeepEqual(rows, []string(nil)) {
		t.Fatalf("sessions rows = %+v, want empty", rows)
	}
}

// TestLaunchConfigRoundTrips proves the frozen federation launch object survives
// UpsertSessionMeta → sessions.launch_config_json → state.ReadSession, and that
// an empty object normalizes to nil (migration v8).
func TestLaunchConfigRoundTrips(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())

	m := meta()
	m.LaunchConfig = json.RawMessage(`{"version":1,"binding":{"backend":"claude","provider":"claude-code"},"resolved":{"model":"user-model"}}`)
	if err := ix.UpsertSessionMeta("a_lc", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	snap, err := st.ReadSession("a_lc")
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(snap.LaunchConfig, &decoded); err != nil {
		t.Fatalf("launch config did not round-trip: %v (raw=%q)", err, snap.LaunchConfig)
	}
	if decoded["version"] != float64(1) {
		t.Fatalf("launch config = %+v", decoded)
	}

	// A meta with no binding stores the default object and reads back as nil.
	empty := meta()
	if err := ix.UpsertSessionMeta("a_empty", empty); err != nil {
		t.Fatalf("UpsertSessionMeta empty: %v", err)
	}
	snap2, err := st.ReadSession("a_empty")
	if err != nil {
		t.Fatalf("ReadSession empty: %v", err)
	}
	if snap2.LaunchConfig != nil {
		t.Fatalf("empty launch config = %q, want nil", snap2.LaunchConfig)
	}
}

// TS-02.R48/FS-01.A7: the bridge is independently durable and replayable.
func TestHistoryPrimerRoundTripAndReindex(t *testing.T) {
	st, home := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	m.SystemPrompt = "clean persona"
	m.HistoryPrimer = "user: preserve staging constraints"
	m.SessionID = "native-target"
	w, err := transcript.Open(home, "a_bridge", &m)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ix.UpsertSessionMeta("a_bridge", m); err != nil {
		t.Fatal(err)
	}
	for _, reindex := range []bool{false, true} {
		if reindex {
			if _, err := st.DB().Exec(`UPDATE sessions SET history_primer = '' WHERE agent_id = 'a_bridge'`); err != nil {
				t.Fatal(err)
			}
			if err := Reindex(home, st.DB()); err != nil {
				t.Fatal(err)
			}
		}
		snap, err := st.ReadSession("a_bridge")
		if err != nil || snap.HistoryPrimer != m.HistoryPrimer || snap.SystemPrompt != "clean persona" || snap.LastSessionID != "native-target" {
			t.Fatalf("reindex=%v: %+v, %v", reindex, snap, err)
		}
	}
	m.HistoryPrimer = strings.Repeat("x", 32001)
	if err := ix.UpsertSessionMeta("a_bridge", m); err == nil {
		t.Fatal("unbounded bridge admitted")
	}
}

// TS-02.R48: replay must not restore usage from a source turn after a fresh handoff.
func TestFreshContextMetadataResetsUsageThroughReindex(t *testing.T) {
	st, home := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	w, err := transcript.Open(home, "a_reset", &m)
	if err != nil {
		t.Fatal(err)
	}
	oldUsage, _ := json.Marshal(runtime.TurnEndData{ContextPct: .73, ContextCounts: &state.ContextCounts{ContextUsed: 146000, ContextSize: 200000}})
	if err := w.Append(runtime.Event{Type: runtime.EvTurnEnd, Data: oldUsage, Ts: "2026-10-14T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	m.ResetContext = true
	m.SessionID = "new-context"
	reset, _ := json.Marshal(m)
	if err := w.Append(runtime.Event{Type: runtime.EvSessionMeta, Data: reset, Ts: "2026-10-14T10:01:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ix.UpsertSessionMeta("a_reset", meta()); err != nil {
		t.Fatal(err)
	}
	if err := ix.OnTurnEnd("a_reset", runtime.TurnRollup{LastContextPct: .73, LastContext: &state.ContextCounts{ContextUsed: 146000, ContextSize: 200000}}); err != nil {
		t.Fatal(err)
	}
	if err := ix.UpsertSessionMeta("a_reset", m); err != nil {
		t.Fatal(err)
	}
	for _, replay := range []bool{false, true} {
		if replay {
			if err := Reindex(home, st.DB()); err != nil {
				t.Fatal(err)
			}
		}
		snap, err := st.ReadSession("a_reset")
		if err != nil || snap.LastContextPct != 0 || snap.LastContext != nil || snap.LastSessionID != "new-context" {
			t.Fatalf("replay=%v restored source usage: %+v %v", replay, snap, err)
		}
	}
}

// FS-18.A16: replay/reindex preserves legacy on and explicit opt-out metadata.
func TestAwarenessDefaultsAndFalseRoundTripThroughReindex(t *testing.T) {
	st, home := openTestDB(t)
	legacy, err := transcript.Open(home, "a_legacy", nil)
	if err != nil {
		t.Fatalf("transcript.Open legacy: %v", err)
	}
	legacyData := json.RawMessage(`{"name":"Legacy","role":"r","project":"p","backend":"claude","model":"m","interface":"chat","cwd":"/tmp","created_at":"2026-01-01T00:00:00Z","session_id":"legacy"}`)
	if err := legacy.Append(runtime.Event{Type: runtime.EvSessionMeta, Data: legacyData, Ts: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatalf("append legacy metadata: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy transcript: %v", err)
	}

	aware := false
	current := meta()
	current.ChuckAware = &aware
	current.Name = "Unaware"
	current.SessionID = "unaware"
	currentData, err := json.Marshal(current)
	if err != nil {
		t.Fatalf("marshal false metadata: %v", err)
	}
	currentWriter, err := transcript.Open(home, "a_unaware", nil)
	if err != nil {
		t.Fatalf("transcript.Open false: %v", err)
	}
	if err := currentWriter.Append(runtime.Event{Type: runtime.EvSessionMeta, Data: currentData, Ts: current.CreatedAt}); err != nil {
		t.Fatalf("append false metadata: %v", err)
	}
	if err := currentWriter.Close(); err != nil {
		t.Fatalf("close false transcript: %v", err)
	}

	if err := Reindex(home, st.DB()); err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	legacySnapshot, err := st.ReadSession("a_legacy")
	if err != nil {
		t.Fatalf("read legacy snapshot: %v", err)
	}
	if !legacySnapshot.ChuckAware {
		t.Fatal("legacy metadata resolved to unaware")
	}
	falseSnapshot, err := st.ReadSession("a_unaware")
	if err != nil {
		t.Fatalf("read false snapshot: %v", err)
	}
	if falseSnapshot.ChuckAware {
		t.Fatal("explicit false metadata lost during reindex")
	}
	inactive, err := st.ListInactiveSessions("", "")
	if err != nil {
		t.Fatalf("list inactive sessions: %v", err)
	}
	for _, snapshot := range inactive {
		if snapshot.AgentID == "a_unaware" && snapshot.ChuckAware {
			t.Fatal("explicit false metadata lost from inactive-session listing")
		}
	}
	if _, err := st.DB().Exec(`UPDATE sessions SET chuck_aware = 2 WHERE agent_id = 'a_unaware'`); err == nil {
		t.Fatal("invalid awareness value accepted by boolean CHECK")
	}
}

// TestUpsertSessionMetaTransactionAtomicity verifies that session row and
// metadata document are updated atomically: both succeed or both roll back
// (TS-02.R16, INV §15).
func TestUpsertSessionMetaTransactionAtomicity(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())

	m := meta()
	m.Name = "First"
	if err := ix.UpsertSessionMeta("a_atomic", m); err != nil {
		t.Fatalf("first UpsertSessionMeta: %v", err)
	}

	var firstName string
	if err := st.DB().QueryRow(`SELECT name FROM sessions WHERE agent_id = ?`, "a_atomic").Scan(&firstName); err != nil {
		t.Fatalf("read session after first upsert: %v", err)
	}
	if firstName != "First" {
		t.Fatalf("name = %q, want First", firstName)
	}

	var metaCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE agent_id = ? AND document_id = ?`, "a_atomic", "metadata").Scan(&metaCount); err != nil {
		t.Fatalf("count metadata documents: %v", err)
	}
	if metaCount != 1 {
		t.Fatalf("metadata document count = %d, want 1", metaCount)
	}

	// Update with a different name and verify both writes succeeded together.
	m.Name = "Second"
	if err := ix.UpsertSessionMeta("a_atomic", m); err != nil {
		t.Fatalf("second UpsertSessionMeta: %v", err)
	}

	var secondName string
	if err := st.DB().QueryRow(`SELECT name FROM sessions WHERE agent_id = ?`, "a_atomic").Scan(&secondName); err != nil {
		t.Fatalf("read session after second upsert: %v", err)
	}
	if secondName != "Second" {
		t.Fatalf("name = %q, want Second", secondName)
	}

	// Metadata document should still exist and be unique.
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE agent_id = ? AND document_id = ?`, "a_atomic", "metadata").Scan(&metaCount); err != nil {
		t.Fatalf("count metadata documents after update: %v", err)
	}
	if metaCount != 1 {
		t.Fatalf("metadata document count after update = %d, want 1 (not 2)", metaCount)
	}
}

// FS-01.A13 / TS-02.R10: a database whose FTS virtual table cannot be loaded
// must not turn a derived-index failure into a launch or turn-rollup failure.
func TestIndexerDegradesWhenFTS5WritesAreUnavailable(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	ix.ftsWritable = func(*sql.Tx) (bool, error) { return false, nil }

	m := meta()
	m.Name = "Downgraded home"
	if err := ix.UpsertSessionMeta("a_downgraded", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	event := ev(t, 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "still durable"})
	if err := ix.OnEvent("a_downgraded", event); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if err := ix.OnTurnEnd("a_downgraded", runtime.TurnRollup{LastSeq: 1, UpdatedAt: event.Ts}); err != nil {
		t.Fatalf("OnTurnEnd: %v", err)
	}

	var name string
	var turns int
	if err := st.DB().QueryRow(`SELECT name, turn_count FROM sessions WHERE agent_id = 'a_downgraded'`).Scan(&name, &turns); err != nil {
		t.Fatal(err)
	}
	if name != "Downgraded home" || turns != 1 {
		t.Fatalf("authoritative session = name %q turns %d", name, turns)
	}
	var documents int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE agent_id = 'a_downgraded'`).Scan(&documents); err != nil {
		t.Fatal(err)
	}
	if documents != 0 {
		t.Fatalf("derived documents = %d, want 0", documents)
	}
}

// Each handshake replaces the frozen capability snapshot; a record without one
// (a terminal, an old transcript) stores unknown image input and false operation
// flags, and the agent projection
// always carries the decoded value (TS-02.R35, TS-03.R44).
func TestSessionMetaFreezesRuntimeCapabilities(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := st.WriteAgent(state.Agent{AgentID: "a_caps", Name: "Atlas", Role: "r", Project: "p", Backend: "codex", Interface: "chat", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	readCaps := func() (string, state.RuntimeCapabilities) {
		t.Helper()
		var raw string
		if err := st.DB().QueryRow(`SELECT runtime_capabilities_json FROM sessions WHERE agent_id = ?`, "a_caps").Scan(&raw); err != nil {
			t.Fatalf("read capabilities: %v", err)
		}
		update, err := state.NewManager(st, nil).Touch("a_caps")
		if err != nil {
			t.Fatalf("Touch: %v", err)
		}
		return raw, update.RuntimeCapabilities
	}

	m := meta()
	m.RuntimeCapabilities = &runtime.SessionCapabilities{Fork: new(true), BackgroundTasks: true}
	if err := ix.UpsertSessionMeta("a_caps", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	if _, got := readCaps(); !reflect.DeepEqual(got, state.RuntimeCapabilities{Fork: new(true), BackgroundTasks: true}) {
		t.Fatalf("projected capabilities = %+v", got)
	}

	m.RuntimeCapabilities = nil
	if err := ix.UpsertSessionMeta("a_caps", m); err != nil {
		t.Fatalf("UpsertSessionMeta without capabilities: %v", err)
	}
	if raw, got := readCaps(); raw != "{}" || got != (state.RuntimeCapabilities{}) {
		t.Fatalf("reset capabilities = %s / %+v", raw, got)
	}
	encoded, _ := json.Marshal(state.AgentState{})
	var projection struct {
		Capabilities *state.RuntimeCapabilities `json:"runtime_capabilities"`
	}
	if err := json.Unmarshal(encoded, &projection); err != nil || projection.Capabilities == nil || *projection.Capabilities != (state.RuntimeCapabilities{}) {
		t.Fatalf("projection omits non-null runtime_capabilities: %s", encoded)
	}
}

// Codex 1.12's canonical command name classifies a command the ACP kind alone
// ("execute") never did (FS-05.R38).
func TestCanonicalExecCommandIsTracked(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_exec", meta()); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	data, _ := json.Marshal(runtime.ToolCallData{ToolCallID: "c1", Name: "exec_command", Title: "ls", Args: json.RawMessage(`{"command":"ls -la","cwd":"/w"}`)})
	if err := ix.OnEvent("a_exec", runtime.Event{AgentID: "a_exec", Seq: 1, Type: runtime.EvToolCall, Data: data, Ts: "2026-09-22T10:00:00Z"}); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	var command string
	if err := st.DB().QueryRow(`SELECT command FROM tracked_commands WHERE agent_id = 'a_exec'`).Scan(&command); err != nil || command != "ls -la" {
		t.Fatalf("tracked command = %q, %v", command, err)
	}
}

// TS-04.R98, FS-05.R38: a streamed Claude call starts with empty input; its
// later update names the file and command once, however often it repeats.
func TestToolCallUpdateTracksLaterInputOnce(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	if err := ix.UpsertSessionMeta("a_upd", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	event := func(seq int64, typ string, data any) runtime.Event {
		raw, _ := json.Marshal(data)
		return runtime.Event{AgentID: "a_upd", Seq: seq, Type: typ, Data: raw, Ts: "2026-10-17T10:00:00Z"}
	}
	for _, ev := range []runtime.Event{
		event(1, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c1", Name: "execute", Args: json.RawMessage(`{}`)}),
		event(2, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "c1", Name: "execute", Args: json.RawMessage(`{"command":"go"}`)}),
		event(3, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "c1", Name: "execute", Args: json.RawMessage(`{"command":"go test","description":"t"}`)}),
		event(4, runtime.EvToolResult, runtime.ToolResultData{ToolCallID: "c1", Status: "completed"}),
		event(5, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c2", Name: "edit", Args: json.RawMessage(`{}`)}),
		event(6, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "c2", Name: "edit", Args: json.RawMessage(`{"file_path":"` + m.Cwd + `/a.go"}`)}),
		event(7, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "c2", Name: "edit", Title: "Edit a.go", Args: json.RawMessage(`{"file_path":"` + m.Cwd + `/a.go","new_string":"x"}`)}),
	} {
		if err := ix.OnEvent("a_upd", ev); err != nil {
			t.Fatalf("OnEvent %d: %v", ev.Seq, err)
		}
	}
	var commands int
	var command, status string
	if err := st.DB().QueryRow(`SELECT COUNT(*), MAX(command), MAX(exit_status) FROM tracked_commands WHERE agent_id = 'a_upd'`).Scan(&commands, &command, &status); err != nil {
		t.Fatalf("commands: %v", err)
	}
	if commands != 1 || command != "go test" || status != "completed" {
		t.Fatalf("commands = %d %q %q, want one completed %q", commands, command, status, "go test")
	}
	var path string
	var edits int
	if err := st.DB().QueryRow(`SELECT path, edit_count FROM tracked_files WHERE agent_id = 'a_upd'`).Scan(&path, &edits); err != nil || path != "a.go" || edits != 1 {
		t.Fatalf("tracked file = %q %d, %v", path, edits, err)
	}
}

// TS-04.R98, FS-05.R15/R17: distinct streamed calls that each name the same
// file later count one edit apiece and move its recency; one call's repeated
// updates do not. A turn end releases an unfinished call's memory, and a
// later call reusing that id counts again.
func TestToolCallUpdateCountsOneEditPerCall(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	if err := ix.UpsertSessionMeta("a_calls", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	event := func(seq int64, typ string, data any) runtime.Event {
		raw, _ := json.Marshal(data)
		return runtime.Event{AgentID: "a_calls", Seq: seq, Type: typ, Data: raw, Ts: "2026-10-17T10:00:0" + strconv.FormatInt(seq, 10) + "Z"}
	}
	edit := func(seq int64, id, args string) runtime.Event {
		return event(seq, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: id, Name: "edit", Args: json.RawMessage(args)})
	}
	file := func() (edits int, lastSeq int64, lastTs string) {
		t.Helper()
		if err := st.DB().QueryRow(`SELECT edit_count, last_seq, last_ts FROM tracked_files WHERE agent_id = 'a_calls' AND path = 'a.go'`).Scan(&edits, &lastSeq, &lastTs); err != nil {
			t.Fatalf("tracked file: %v", err)
		}
		return
	}
	for _, ev := range []runtime.Event{
		event(1, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c1", Name: "edit", Args: json.RawMessage(`{}`)}),
		edit(2, "c1", `{"file_path":"a.go"}`),
		event(3, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c2", Name: "edit", Args: json.RawMessage(`{}`)}),
		edit(4, "c2", `{"file_path":"a.go"}`),
		edit(5, "c2", `{"file_path":"`+m.Cwd+`/a.go","new_string":"x"}`),
	} {
		if err := ix.OnEvent("a_calls", ev); err != nil {
			t.Fatalf("OnEvent %d: %v", ev.Seq, err)
		}
	}
	if edits, lastSeq, lastTs := file(); edits != 2 || lastSeq != 4 || lastTs != "2026-10-17T10:00:04Z" {
		t.Fatalf("a.go = %d edits, last_seq %d, last_ts %s; want 2, 4, :04", edits, lastSeq, lastTs)
	}
	if err := ix.OnEvent("a_calls", event(6, runtime.EvToolResult, runtime.ToolResultData{ToolCallID: "c1", Status: "completed"})); err != nil {
		t.Fatalf("OnEvent 6: %v", err)
	}
	if _, open := ix.fileCalls["a_calls"]["c1"]; open || len(ix.fileCalls["a_calls"]) != 1 {
		t.Fatalf("open file calls after c1 result = %v, want only c2", ix.fileCalls)
	}
	// c2 was canceled without a result; its turn ending releases it.
	if err := ix.OnEventAndTurnEnd("a_calls", event(7, runtime.EvTurnEnd, runtime.TurnEndData{}), runtime.TurnRollup{LastSeq: 7}); err != nil {
		t.Fatalf("turn end: %v", err)
	}
	if len(ix.fileCalls) != 0 {
		t.Fatalf("open file calls after turn end = %v, want none", ix.fileCalls)
	}
}

// A native child's file and command events roll up under the parent agent,
// and its lifecycle records stay out of prose search (FS-05.A21, TS-02.R35).
func TestChildActivityRollsUpUnderTheParent(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	if err := ix.UpsertSessionMeta("a_kids", meta()); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	event := func(seq int64, typ string, data any) runtime.Event {
		raw, _ := json.Marshal(data)
		return runtime.Event{AgentID: "a_kids", Seq: seq, Type: typ, Data: raw, Ts: "2026-09-22T10:00:00Z", ActivityID: "act_c"}
	}
	for _, ev := range []runtime.Event{
		event(1, runtime.EvActivityStarted, runtime.ActivityStartedData{Name: "zebraresearcher"}),
		event(2, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "act_c/tc_1", Name: "exec_command", Args: json.RawMessage(`{"command":"go vet"}`)}),
		event(3, runtime.EvDiff, runtime.DiffData{ToolCallID: "act_c/tc_2", Path: "child.go", NewText: "b"}),
		event(4, runtime.EvActivityState, runtime.ActivityStateData{State: "completed"}),
	} {
		if err := ix.OnEvent("a_kids", ev); err != nil {
			t.Fatalf("OnEvent %s: %v", ev.Type, err)
		}
	}
	if err := ix.OnTurnEnd("a_kids", runtime.TurnRollup{LastSeq: 4, UpdatedAt: "2026-09-22T10:00:00Z"}); err != nil {
		t.Fatalf("OnTurnEnd: %v", err)
	}
	var files, commands int
	if err := st.DB().QueryRow(`SELECT files_touched, commands_run FROM sessions WHERE agent_id = 'a_kids'`).Scan(&files, &commands); err != nil || files != 1 || commands != 1 {
		t.Fatalf("rollup files=%d commands=%d err=%v", files, commands, err)
	}
	text, err := searchableText(event(1, runtime.EvActivityStarted, runtime.ActivityStartedData{Name: "zebraresearcher"}))
	if err != nil || text != "" {
		t.Fatalf("lifecycle search text = %q, %v", text, err)
	}
}

// A report adds only paths nothing else tracked, never bumps an edit a diff
// already counted, and never claims an inspectable patch (FS-05.A21).
func TestFileReportSupplementsTrackingOnly(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	if err := ix.UpsertSessionMeta("a_rep", m); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
	event := func(seq int64, typ string, data any) runtime.Event {
		raw, _ := json.Marshal(data)
		return runtime.Event{AgentID: "a_rep", Seq: seq, Type: typ, Data: raw, Ts: "2026-09-22T10:00:00Z"}
	}
	for _, ev := range []runtime.Event{
		event(1, runtime.EvDiff, runtime.DiffData{ToolCallID: "tc_1", Path: m.Cwd + "/a.go", NewText: "x"}),
		event(2, runtime.EvFileReport, runtime.FileReportData{RequestID: "fcr-1", Status: "reported", Paths: []string{m.Cwd + "/a.go", m.Cwd + "/b.go"}}),
		event(3, runtime.EvFileReport, runtime.FileReportData{RequestID: "fcr-2", Status: "reported", Paths: []string{m.Cwd + "/b.go"}}),
	} {
		if err := ix.OnEvent("a_rep", ev); err != nil {
			t.Fatalf("OnEvent: %v", err)
		}
	}
	rows, err := st.DB().Query(`SELECT path, edit_count, has_diff FROM tracked_files WHERE agent_id = 'a_rep' ORDER BY path`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var path string
		var edits, diff int
		_ = rows.Scan(&path, &edits, &diff)
		got = append(got, path+":"+strconv.Itoa(edits)+":"+strconv.Itoa(diff))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tracked files: %v", err)
	}
	if strings.Join(got, ",") != "a.go:1:1,b.go:1:0" {
		t.Fatalf("tracked = %q", got)
	}
}

// FS-05.A21: rebuilding from the raw log rolls child and background-task
// activity up once under the parent, and lifecycle, task and report records
// add nothing to prose search; a summary-only report creates no patch.
func TestReindexRollsUpNativeActivityOnce(t *testing.T) {
	st, home := openTestDB(t)
	m := meta()
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	w, err := transcript.Open(home, "a_native", &m)
	if err != nil {
		t.Fatalf("transcript.Open: %v", err)
	}
	for _, e := range []runtime.Event{
		{Seq: 1, Type: runtime.EvUserPrompt, Data: raw(runtime.UserPromptData{Text: "delegate"})},
		{Seq: 2, Type: runtime.EvActivityStarted, ActivityID: "act_c", Data: raw(runtime.ActivityStartedData{Name: "zebraresearcher"})},
		{Seq: 3, Type: runtime.EvToolCall, ActivityID: "act_c", Data: raw(runtime.ToolCallData{ToolCallID: "act_c/tc_1", Name: "exec_command", Args: json.RawMessage(`{"command":"npm run dev"}`)})},
		{Seq: 4, Type: runtime.EvBackgroundTaskState, ActivityID: "act_c", Data: raw(runtime.BackgroundTaskData{TaskID: "act_c/task_1", ToolCallID: "act_c/tc_1", Name: "quokkaserver", State: "running"})},
		{Seq: 5, Type: runtime.EvBackgroundTaskState, ActivityID: "act_c", Data: raw(runtime.BackgroundTaskData{TaskID: "act_c/task_1", State: "stopped"})},
		{Seq: 6, Type: runtime.EvDiff, ActivityID: "act_c", Data: raw(runtime.DiffData{ToolCallID: "act_c/tc_2", Path: m.Cwd + "/a.go", NewText: "x"})},
		{Seq: 7, Type: runtime.EvActivityState, ActivityID: "act_c", Data: raw(runtime.ActivityStateData{State: "completed"})},
		{Seq: 8, Type: runtime.EvFileReport, Data: raw(runtime.FileReportData{RequestID: "fcr-1", Status: "reported", Paths: []string{m.Cwd + "/a.go", m.Cwd + "/summary.go"}})},
		{Seq: 9, Type: runtime.EvTurnEnd, Data: raw(runtime.TurnEndData{StopReason: "end_turn"})},
	} {
		if err := w.Append(e); err != nil {
			t.Fatalf("Append seq %d: %v", e.Seq, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := Reindex(home, st.DB()); err != nil {
			t.Fatalf("Reindex %d: %v", i, err)
		}
	}
	var files, commands int
	if err := st.DB().QueryRow(`SELECT files_touched, commands_run FROM sessions WHERE agent_id = 'a_native'`).Scan(&files, &commands); err != nil || files != 2 || commands != 1 {
		t.Fatalf("rollup files=%d commands=%d err=%v", files, commands, err)
	}
	var patchless int
	if err := st.DB().QueryRow(`SELECT has_diff FROM tracked_files WHERE agent_id = 'a_native' AND path = 'summary.go'`).Scan(&patchless); err != nil || patchless != 0 {
		t.Fatalf("summary-only file has_diff=%d err=%v", patchless, err)
	}
	for _, term := range []string{"zebraresearcher", "quokkaserver"} {
		var n int
		_ = st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE content LIKE ?`, "%"+term+"%").Scan(&n)
		if n != 0 {
			t.Fatalf("%s reached prose search", term)
		}
	}
}
