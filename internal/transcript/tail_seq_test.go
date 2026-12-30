package transcript

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// The physical tail counts records that replay hides or skips, so a folded or
// oversized final record is never mistaken for lost history.
func TestPrefixTailSeqSeesHiddenAndOversizedRecords(t *testing.T) {
	home := t.TempDir()
	w, err := Open(home, "a_tail", &runtime.SessionMetaData{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	check := func(want int64) {
		t.Helper()
		prefix, err := CompletePrefix(home, "a_tail")
		if err != nil {
			t.Fatal(err)
		}
		var scanned bytes.Buffer
		if got, err := PrefixTailSeq(home, "a_tail", prefix, &scanned); err != nil || got != want {
			t.Fatalf("tail = %d, %v, want %d", got, err, want)
		}
	}
	check(0)
	big, _ := json.Marshal(strings.Repeat("x", maxRecordSize))
	for _, ev := range []runtime.Event{
		{Seq: 1, Type: runtime.EvAssistantText, Data: json.RawMessage(`{"delta":"one"}`)},
		{Seq: 2, Type: runtime.EvSessionMeta, Data: json.RawMessage(`{"resumed_at":"2026-12-30T00:00:00Z"}`)},
		{Seq: 3, Type: "fixture", Data: big},
	} {
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
		check(ev.Seq)
	}
	// A torn append after the captured prefix is not part of it.
	f, err := os.OpenFile(w.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"agent_id":"a_tail","seq":4`); err != nil {
		t.Fatal(err)
	}
	check(3)
	if got, err := PrefixTailSeq(home, "missing", 10, &bytes.Buffer{}); err == nil {
		t.Fatalf("missing file tail = %d, want an error", got)
	}
}
