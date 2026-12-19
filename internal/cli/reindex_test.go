package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-05.A27: the actual command reports partial repair, preserves the failed
// conversation and repairs its healthy neighbor. Restoring the source permits
// the ordinary retry and completion message.
func TestReindexCommandPartialRepairAndRetry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CHUCK_HOME", home)
	cfg := config.NewWithHome(home)
	if err := cfg.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SeedIfAbsent(); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"a_bad", "b_good"} {
		m := runtime.SessionMetaData{Name: "Original", Backend: "claude", Interface: "chat", CreatedAt: "2026-10-22T10:00:00Z", Cwd: home, SessionID: "old-native"}
		if err := index.New(st.DB()).UpsertSessionMeta(id, m); err != nil {
			t.Fatal(err)
		}
		m.Name = "Repaired"
		w, err := transcript.Open(home, id, &m)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	badPath := filepath.Join(home, "sessions", "a_bad", "transcript.ndjson")
	backup, err := os.ReadFile(badPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	run := func() (string, error) {
		root := NewRootCmd()
		root.SetArgs([]string{"reindex"})
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		err := root.Execute()
		return out.String(), err
	}
	out, err := run()
	if err == nil || !strings.Contains(err.Error(), "a_bad") || !strings.Contains(err.Error(), "preserv") || strings.Contains(out, "reindexed archive") {
		t.Fatalf("partial repair: output=%q err=%v", out, err)
	}
	for id, want := range map[string]string{"a_bad": "Original", "b_good": "Repaired"} {
		snap, err := st.ReadSession(id)
		if err != nil || snap.Name != want || snap.LastSessionID != "old-native" {
			t.Fatalf("partial repair %s = %+v, %v", id, snap, err)
		}
	}
	if err := os.WriteFile(badPath, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run()
	if err != nil || !strings.Contains(out, "reindexed archive") {
		t.Fatalf("retry: output=%q err=%v", out, err)
	}
	snap, err := st.ReadSession("a_bad")
	if err != nil || snap.Name != "Repaired" {
		t.Fatalf("restored source = %+v, %v", snap, err)
	}
}

// ARCH-1: a corrupt or unreadable dashboard pidfile cannot prove that the
// server is absent. The command must refuse before opening its SQLite writer.
func TestReindexCommandRefusesUninspectablePidfile(t *testing.T) {
	tests := []struct {
		name       string
		unreadable bool
		setup      func(string) error
	}{
		{
			name: "malformed JSON",
			setup: func(home string) error {
				return os.WriteFile(pidfilePath(home), []byte("{"), 0o600)
			},
		},
		{
			name:       "unreadable file",
			unreadable: true,
			setup: func(home string) error {
				path := pidfilePath(home)
				if err := os.WriteFile(path, []byte(`{"pid":2000000000}`), 0o600); err != nil {
					return err
				}
				return os.Chmod(path, 0)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CHUCK_HOME", home)
			t.Setenv("CHUCK_RUNTIME_ROOT", "")
			cfg := config.NewWithHome(home)
			if err := cfg.EnsureLayout(); err != nil {
				t.Fatal(err)
			}
			if err := cfg.SeedIfAbsent(); err != nil {
				t.Fatal(err)
			}
			if err := tt.setup(home); err != nil {
				t.Fatal(err)
			}
			if tt.unreadable {
				if _, err := os.ReadFile(pidfilePath(home)); err == nil {
					t.Skip("the test process can read a mode-000 file")
				}
			}

			root := NewRootCmd()
			root.SetArgs([]string{"reindex"})
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			err := root.Execute()
			if err == nil || !strings.Contains(err.Error(), "dashboard pidfile") {
				t.Fatalf("reindex error = %v, want actionable pidfile inspection error; output=%q", err, out.String())
			}
			if strings.Contains(out.String(), "reindexed archive") {
				t.Fatalf("reindex reported success: %q", out.String())
			}
			if _, err := os.Stat(filepath.Join(home, "state.db")); !os.IsNotExist(err) {
				t.Fatalf("state.db stat error = %v, want no database writer opened", err)
			}
		})
	}
}

// CHAT-QUEUE-2 (TS-01.R54): the offline rebuild takes visibility from the
// receipt store. A claimed prompt whose marker reached disk stays out of
// search; once its receipt reaches writing the same rebuild indexes it.
func TestReindexCommandUsesReceiptAuthorityForPendingPrompts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CHUCK_HOME", home)
	cfg := config.NewWithHome(home)
	if err := cfg.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SeedIfAbsent(); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if mode, err := state.DetectSessionsFTS(st.DB()); err != nil || mode == state.SessionsFTSUnavailable {
		t.Skipf("search writes unavailable in this build (%v)", err)
	}
	const id, text = "a_claim", "zanzibarquokka pending prompt"
	m := runtime.SessionMetaData{Name: "Claimed", Backend: "claude", Interface: "chat", CreatedAt: "2026-12-19T10:00:00Z", Cwd: home}
	if err := index.New(st.DB()).UpsertSessionMeta(id, m); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteAgent(state.Agent{AgentID: id, Name: "Queue", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: id, RequestID: "r1", PayloadHash: "h", MessageJSON: `{"text":"x"}`, Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE attachment_receipts SET delivery='claimed',claim_turn_id='t1' WHERE agent_id=? AND request_id='r1'`, id); err != nil {
		t.Fatal(err)
	}
	w, err := transcript.Open(home, id, &m)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []struct {
		typ  string
		data any
	}{
		{runtime.EvUserPrompt, runtime.UserPromptData{Text: text, RequestID: "r1", Delivery: runtime.PromptPendingWrite}},
		{runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "r1"}},
	} {
		raw, _ := json.Marshal(ev.data)
		if err := w.Append(runtime.Event{AgentID: id, Seq: w.NextSeq(), Type: ev.typ, Data: raw, Ts: "2026-12-19T10:00:01Z"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	indexed := func() bool {
		t.Helper()
		root := NewRootCmd()
		root.SetArgs([]string{"reindex"})
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		if err := root.Execute(); err != nil {
			t.Fatalf("reindex: %v (%s)", err, out.String())
		}
		var n int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sessions_fts WHERE agent_id=? AND content LIKE '%zanzibarquokka%'`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	if indexed() {
		t.Fatal("reindex published a claimed prompt on its marker alone")
	}
	if _, err := st.DB().Exec(`UPDATE attachment_receipts SET delivery='writing' WHERE agent_id=? AND request_id='r1'`, id); err != nil {
		t.Fatal(err)
	}
	if !indexed() {
		t.Fatal("reindex omitted a prompt whose receipt reached writing")
	}
}
