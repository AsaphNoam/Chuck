package index

import (
	"encoding/json"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

func orderedAgents(t *testing.T, ix *Indexer) []string {
	t.Helper()
	rows, err := ix.db.Query(`SELECT agent_id FROM sessions ORDER BY updated_at DESC, agent_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

func updatedAt(t *testing.T, ix *Indexer, id string) string {
	t.Helper()
	var s string
	if err := ix.db.QueryRow(`SELECT updated_at FROM sessions WHERE agent_id=?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMillisecondEventAdvancesWholeSecondSessionRecency(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	m.CreatedAt = "2026-01-01T10:00:00Z"
	for _, id := range []string{"a_first", "a_second"} {
		if err := ix.UpsertSessionMeta(id, m); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(runtime.AssistantTextData{Delta: "work"})
	e := runtime.Event{AgentID: "a_second", Seq: 1, Type: runtime.EvAssistantText, Data: raw, Ts: "2026-01-01T10:00:00.750Z"}
	if err := ix.OnEvent("a_second", e); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_second"); got != "2026-01-01T10:00:00.750Z" {
		t.Fatalf("updated_at = %q, want millisecond event time", got)
	}
	if got := orderedAgents(t, ix); got[0] != "a_second" {
		t.Fatalf("order = %v, want a_second first", got)
	}
	// A later whole-second metadata upsert must not regress recency.
	if err := ix.UpsertSessionMeta("a_second", m); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_second"); got != "2026-01-01T10:00:00.750Z" {
		t.Fatalf("updated_at regressed to %q", got)
	}
}

func TestLegacyWholeSecondRowsCompareChronologically(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	m.CreatedAt = "2026-01-01T10:00:00Z"
	if err := ix.UpsertSessionMeta("a_old", m); err != nil {
		t.Fatal(err)
	}
	// Simulate a row stored before normalization.
	if _, err := ix.db.Exec(`UPDATE sessions SET updated_at='2026-01-01T10:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(runtime.AssistantTextData{Delta: "work"})
	if err := ix.OnEvent("a_old", runtime.Event{AgentID: "a_old", Seq: 1, Type: runtime.EvAssistantText, Data: raw, Ts: "2026-01-01T10:00:00.750Z"}); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_old"); got != "2026-01-01T10:00:00.750Z" {
		t.Fatalf("legacy row updated_at = %q", got)
	}
}

func TestReplayFlushAndQuotaRepairNormalizeTimestamps(t *testing.T) {
	st, _ := openTestDB(t)
	ix := New(st.DB())
	m := meta()
	m.CreatedAt = "2026-01-01T10:00:00Z"
	if err := ix.UpsertSessionMeta("a_one", m); err != nil {
		t.Fatal(err)
	}
	// Replay/turn rollup path.
	if err := ix.OnTurnEnd("a_one", runtime.TurnRollup{LastSeq: 1, UpdatedAt: "2026-01-01T10:00:00.750Z"}); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_one"); got != "2026-01-01T10:00:00.750Z" {
		t.Fatalf("rollup updated_at = %q", got)
	}
	// Quota counter repair with both formats, over a legacy whole-second row.
	if _, err := ix.db.Exec(`UPDATE sessions SET updated_at='2026-01-01T10:00:01Z'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repairTranscriptCounters(ix.db, "a_one", TranscriptCounters{EventCount: 2, LastSeq: 2, UpdatedAt: "2026-01-01T10:00:01.250Z"}); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_one"); got != "2026-01-01T10:00:01.250Z" {
		t.Fatalf("repair (ms over whole-second) = %q", got)
	}
	if _, err := repairTranscriptCounters(ix.db, "a_one", TranscriptCounters{EventCount: 3, LastSeq: 3, UpdatedAt: "2026-01-01T10:00:01Z"}); err != nil {
		t.Fatal(err)
	}
	if got := updatedAt(t, ix, "a_one"); got != "2026-01-01T10:00:01.250Z" {
		t.Fatalf("repair regressed to %q", got)
	}
}
