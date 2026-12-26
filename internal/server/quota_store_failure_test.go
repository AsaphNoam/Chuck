package server

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/mattn/go-sqlite3"
)

func TestQuotaDueReportsAdmissionErrors(t *testing.T) {
	for _, boundary := range []string{"read due quota policy", "claim quota intent"} {
		t.Run(boundary, func(t *testing.T) {
			s := testServer(t, true)
			q := seedQuotaHTTP(t, s, "failed-admission")
			var logs bytes.Buffer
			s.quotaDue.log = slog.New(slog.NewTextHandler(&logs, nil))
			if boundary == "read due quota policy" {
				if err := os.WriteFile(filepath.Join(s.configStore.Home(), "config.json"), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				quotaTestAuthorizer(t, s, func(op int, table, column, _ string) int {
					if op == sqlite3.SQLITE_UPDATE && table == "quota_intents" && column == "attempt_token" {
						return sqlite3.SQLITE_DENY
					}
					return sqlite3.SQLITE_OK
				})
			}
			if _, ok := s.quotaDue.claimDueQuota(q); ok || !strings.Contains(logs.String(), boundary) || !strings.Contains(logs.String(), "err=") {
				t.Fatalf("admitted=%t logs=%q; want surfaced %s failure", ok, logs.String(), boundary)
			}
			got, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || got.State != state.QuotaScheduled || got.Revision != q.Revision {
				t.Fatalf("failed admission changed schedule: %+v, %v", got, err)
			}
		})
	}
}

// The state DB uses a single connection. Fail one statement at SQLite while
// leaving the subsequent fenced write and due reads available.
func quotaTestAuthorizer(t *testing.T, s *Server, authorize func(int, string, string, string) int) {
	t.Helper()
	set := func(callback func(int, string, string, string) int) {
		t.Helper()
		conn, err := s.stateStore.DB().Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.Raw(func(driver any) error {
			driver.(*sqlite3.SQLiteConn).RegisterAuthorizer(callback)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(authorize)
	t.Cleanup(func() { set(nil) })
}

func TestQuotaUnstartedStoreFailureReturnsToDueSweep(t *testing.T) {
	for _, boundary := range []string{"due refresh", "check refresh", "check owner", "check start receipt"} {
		t.Run(boundary, func(t *testing.T) {
			s := testServer(t, true)
			q := seedQuotaHTTP(t, s, "store-failure")
			db := s.stateStore.DB()
			if _, err := db.Exec(`UPDATE quota_intents SET next_action='check', due_at=? WHERE agent_id=?`,
				time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), q.AgentID); err != nil {
				t.Fatal(err)
			}
			if boundary == "check owner" {
				task := newAgentTask(t, s, q.AgentID, "quota owner")
				if _, err := db.Exec(`UPDATE tasks SET state='running', assigned_agent_id=?, assigned_generation=?, runtime_claim=? WHERE task_id=?`,
					q.AgentID, q.SourceGeneration, state.ClaimBorrowed, task.TaskID); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`UPDATE quota_intents SET owner_json=json_object('kind','task','task_id',?) WHERE agent_id=?`, task.TaskID, q.AgentID); err != nil {
					t.Fatal(err)
				}
			}
			read := func() state.QuotaIntent {
				t.Helper()
				got, err := s.stateStore.GetQuota(q.AgentID)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			q = read()
			if boundary != "due refresh" {
				var ok bool
				q, ok = s.quotaDue.claimDueQuota(q)
				if !ok {
					t.Fatal("initial claim refused")
				}
			}
			armed := boundary == "check refresh" || boundary == "check owner"
			injected := false
			quotaTestAuthorizer(t, s, func(op int, table, column, _ string) int {
				if op == sqlite3.SQLITE_UPDATE && table == "quota_intents" &&
					(boundary == "due refresh" && column == "attempt_token" || boundary == "check start receipt" && column == "check_started") {
					armed = true
				}
				if !injected && armed && op == sqlite3.SQLITE_READ &&
					(table == "quota_intents" && column == "owner_json" || boundary == "check owner" && table == "task_lineage") {
					injected = true
					return sqlite3.SQLITE_DENY
				}
				return sqlite3.SQLITE_OK
			})
			spec := runtime.QuotaCheckSpec{BackendType: "codex-acp"}
			if boundary == "due refresh" {
				if _, ok := s.quotaDue.claimDueQuota(q); ok {
					t.Fatal("due dispatch admitted an unreadable claim")
				}
			} else if _, ok := s.admitQuotaCheck(q, spec, nil); ok {
				t.Fatal("check admitted with an unreadable claim or owner")
			}
			if !injected {
				t.Fatal("SQLite failure did not reach the intended boundary")
			}
			got := read()
			if got.State != state.QuotaDeferred || got.ReasonCode != "store_failure" ||
				got.CheckStarted || got.ChecksStarted != 0 || got.ProviderStarted || got.AttemptToken == "" {
				t.Fatalf("failed admission = %+v; want deferred without spending allowance", got)
			}
			due, err := s.stateStore.DueQuotaIntents(time.Now().UTC().Add(time.Hour), 8)
			if err != nil || len(due) != 1 || due[0].Revision != got.Revision {
				t.Fatalf("retry missing from due sweep: %+v, %v", due, err)
			}
			if _, err := db.Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`,
				time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), q.AgentID); err != nil {
				t.Fatal(err)
			}
			retry, ok := s.quotaDue.claimDueQuota(read())
			if !ok || retry.EpisodeID != got.EpisodeID || retry.AttemptToken == got.AttemptToken {
				t.Fatalf("retry did not reclaim the same episode with a new token: %+v", retry)
			}
			if started, ok := s.admitQuotaCheck(retry, spec, nil); !ok || !started.CheckStarted || started.ChecksStarted != 1 {
				t.Fatalf("retry did not charge exactly one check: %+v", started)
			}
		})
	}
}

func TestQuotaDueRejectsReplacementAfterClaim(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaHTTP(t, s, "claim-replaced")
	// Replace the row at the commit boundary, before the dispatcher can read
	// back the claim. The old worker must never take the new tuple.
	if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER replace_quota_claim AFTER UPDATE OF attempt_token ON quota_intents
		WHEN NEW.state='claimed' BEGIN
			UPDATE quota_intents SET episode_id='replacement', revision=NEW.revision+1,
				attempt_token='replacement-token', next_action='check' WHERE agent_id=NEW.agent_id;
		END`); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.quotaDue.claimDueQuota(q); ok {
		t.Error("dispatcher admitted a replacement claim")
	}
	replacement, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || replacement.EpisodeID != "replacement" || replacement.AttemptToken != "replacement-token" || replacement.Revision != q.Revision+2 {
		t.Fatalf("replacement claim = %+v, %v", replacement, err)
	}
	stale := replacement
	stale.Revision--
	if _, ok := s.admitQuotaCheck(stale, runtime.QuotaCheckSpec{BackendType: "codex-acp"}, nil); ok {
		t.Error("check admitted a stale revision")
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || !reflect.DeepEqual(got, replacement) {
		t.Fatalf("stale admission changed the replacement: %+v, %v", got, err)
	}
}

func TestQuotaCleanupReturnsInvalidatedClaimToDueSweep(t *testing.T) {
	for _, action := range []string{state.QuotaActionCheck, state.QuotaActionContinue} {
		t.Run(action, func(t *testing.T) {
			testQuotaCleanupInvalidation(t, action)
		})
	}
}

func testQuotaCleanupInvalidation(t *testing.T, action string) {
	t.Helper()
	s := testServer(t, true)
	q := seedQuotaHTTP(t, s, "cleanup-before-admission")
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET next_action=?,
		check_session='old-probe', check_backend='codex-acp' WHERE agent_id=?`, action, q.AgentID); err != nil {
		t.Fatal(err)
	}
	claimed, ok := s.quotaDue.claimDueQuota(q)
	if !ok {
		t.Fatal("initial claim refused")
	}
	if err := s.stateStore.ResolveQuotaCheckCleanup(q.AgentID, "old-probe"); err != nil {
		t.Fatal(err)
	}
	spec := runtime.QuotaCheckSpec{BackendType: "codex-acp"}
	if action == state.QuotaActionContinue {
		s.startQuotaContinuation(t.Context(), claimed)
	} else if _, ok := s.admitQuotaCheck(claimed, spec, nil); ok {
		t.Fatal("invalidated worker admitted a check")
	}
	due, err := s.stateStore.DueQuotaIntents(time.Now().UTC(), 8)
	if err != nil || len(due) != 1 || due[0].State != state.QuotaDeferred ||
		due[0].Revision != claimed.Revision+1 || due[0].NextAction != action ||
		due[0].CheckSession != "" || due[0].ChecksStarted != 0 || due[0].ProviderStarted {
		t.Fatalf("cleanup did not leave the unstarted %s claim due: %+v, %v", action, due, err)
	}
	retry, ok := s.quotaDue.claimDueQuota(due[0])
	if !ok || retry.EpisodeID != claimed.EpisodeID || retry.AttemptToken == claimed.AttemptToken {
		t.Fatalf("retry did not reclaim the episode: %+v", retry)
	}
	if action == state.QuotaActionCheck {
		if started, ok := s.admitQuotaCheck(retry, spec, nil); !ok || started.ChecksStarted != 1 {
			t.Fatalf("retry did not charge exactly one check: %+v", started)
		}
	}
}

func TestQuotaCleanupPreservesStartedContinuation(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaHTTP(t, s, "cleanup-after-provider-start")
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET check_session='old-probe',
		check_backend='codex-acp' WHERE agent_id=?`, q.AgentID); err != nil {
		t.Fatal(err)
	}
	claimed, ok := s.quotaDue.claimDueQuota(q)
	if !ok {
		t.Fatal("initial claim refused")
	}
	if err := s.stateStore.MarkQuotaProviderStarted(q.AgentID, q.EpisodeID, claimed.Revision,
		claimed.AttemptToken, "continued-generation", "continued-turn"); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.ResolveQuotaCheckCleanup(q.AgentID, "old-probe"); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.CheckSession != "" || got.State != state.QuotaClaimed ||
		got.AttemptToken != claimed.AttemptToken || !got.ProviderStarted ||
		got.ContinuedGeneration != "continued-generation" || got.ContinuedTurn != "continued-turn" {
		t.Fatalf("cleanup changed the started continuation: %+v, %v", got, err)
	}
}
