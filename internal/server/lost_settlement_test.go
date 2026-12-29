package server

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/mattn/go-sqlite3"
)

func execSQL(t *testing.T, s *Server, query string, args ...any) {
	t.Helper()
	if _, err := s.stateStore.DB().Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// refuseWrites makes SQLite abort matching updates until the returned func runs.
func refuseWrites(t *testing.T, s *Server, table, column, when string) (restore func()) {
	t.Helper()
	execSQL(t, s, fmt.Sprintf(`CREATE TRIGGER refuse_writes BEFORE UPDATE OF %s ON %s WHEN %s
BEGIN SELECT RAISE(ABORT, 'write refused'); END`, column, table, when))
	return func() { execSQL(t, s, `DROP TRIGGER refuse_writes`) }
}

func reserveWake(t *testing.T, s *Server, task state.Task, attempt string) state.Task {
	t.Helper()
	admitted, ok, _, err := s.stateStore.AdmitReadyTask(task.TaskID, state.TaskReservation{
		AttemptID: attempt, AgentID: task.TargetAgentID, Generation: attempt, Claim: state.ClaimWoke,
	}, 10)
	if err != nil || !ok {
		t.Fatalf("reserve %s: ok=%t err=%v", attempt, ok, err)
	}
	return admitted
}

func readTaskRow(t *testing.T, s *Server, id string) state.Task {
	t.Helper()
	task, err := s.stateStore.ReadTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// FS-16.R4/R17, TS-10.R15, INV §23: a refused restart settlement is retried
// after a person resumed the conversation. Their execution is not the task's.
func TestStartRecoveryRetrySparesLaterResume(t *testing.T) {
	s, ts, _ := activationTestServer(t)
	id := launchThenStop(t, s, ts)
	task := newAgentTask(t, s, id, "review")
	reserveWake(t, s, task, "ta_old")
	restore := refuseWrites(t, s, "tasks", "state", "OLD.state='starting'")
	if err := s.tasks.RecoverTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	restore()
	if ae := s.resumeSession(t.Context(), id, resumeOverride{}); ae != nil {
		t.Fatal(ae)
	}
	resumed := s.registry.Generation(id)
	s.recoverStartingTasks(t.Context())
	if now := s.registry.Generation(id); now != resumed || now == "" {
		t.Errorf("retry replaced the person's generation %q with %q", resumed, now)
	}
	if _, err := s.stateStore.ReadRunning(id); err != nil {
		t.Errorf("resumed running row: %v", err)
	}
	if row := readTaskRow(t, s, task.TaskID); row.State != state.TaskReady || row.RuntimeClaim != "" || row.StartAttemptCount != 1 {
		t.Errorf("interrupted start = %s claim=%q attempts=%d, want ready, released, one attempt", row.State, row.RuntimeClaim, row.StartAttemptCount)
	}
}

// After a crash the recorded generation decides which orphan the reservation
// owns. The reserved one is reaped. Another start's is neither ended nor
// forgotten: the task keeps its reservation until that process is gone.
func TestStartRecoveryReapsOnlyReservedOrphan(t *testing.T) {
	for _, tc := range []struct {
		generation string
		reaped     bool
	}{{"ta_old", true}, {"later", false}} {
		t.Run(tc.generation, func(t *testing.T) {
			s, ts, _ := activationTestServer(t)
			id := launchThenStop(t, s, ts)
			task := newAgentTask(t, s, id, "review")
			reserveWake(t, s, task, "ta_old")
			cmd := exec.Command("sleep", "60")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan struct{})
			go func() { _ = cmd.Wait(); close(exited) }()
			t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
			if err := s.stateStore.WriteRunning(state.RunningEntry{AgentID: id, PID: cmd.Process.Pid, Interface: "chat",
				Generation: tc.generation, ProcessBirth: runtime.ProcessBirth(cmd.Process.Pid), StartedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			if err := s.tasks.RecoverTasks(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := s.stateStore.ReadRunning(id)
			if gone := errors.Is(err, state.ErrNotFound); gone != tc.reaped {
				t.Errorf("running row gone=%t err=%v, want %t", gone, err, tc.reaped)
			}
			if tc.reaped {
				<-exited
			} else if !runtime.PidAlive(cmd.Process.Pid) {
				t.Error("recovery ended a later start's process")
			}
			if !tc.reaped {
				s.recoverStartingTasks(t.Context())
				if row := readTaskRow(t, s, task.TaskID); row.State != state.TaskStarting || row.StartAttemptCount != 0 {
					t.Errorf("task beside an unattributed process = %s, %d attempts; want starting, 0", row.State, row.StartAttemptCount)
				}
				_ = cmd.Process.Kill()
				<-exited
				s.recoverStartingTasks(t.Context())
				// This row stands in for an execution without its status.
				if err := s.stateStore.DeleteRunning(id); err != nil {
					t.Fatal(err)
				}
			}
			if row := readTaskRow(t, s, task.TaskID); row.State != state.TaskReady || row.StartAttemptCount != 1 {
				t.Errorf("task = %s, %d attempts; want ready, 1", row.State, row.StartAttemptCount)
			}
		})
	}
}

// The process a wake starts must already be the one its reservation names, or a
// crash before confirmation leaves an orphan recovery cannot attribute.
func TestWokenTaskRunsUnderItsReservedGeneration(t *testing.T) {
	s, ts, _ := activationTestServer(t)
	id := launchThenStop(t, s, ts)
	task := newAgentTask(t, s, id, "review")
	var atStart, reserved string
	execSQL(t, s, `CREATE TABLE seen(generation TEXT, reserved TEXT)`)
	execSQL(t, s, `CREATE TRIGGER see_start AFTER INSERT ON running BEGIN
INSERT INTO seen SELECT NEW.generation, assigned_generation FROM tasks WHERE assigned_agent_id=NEW.agent_id AND state='starting'; END`)
	s.dispatchReadyTasks(t.Context())
	s.tasks.WaitForStarts()
	if err := s.stateStore.DB().QueryRow(`SELECT generation, reserved FROM seen`).Scan(&atStart, &reserved); err != nil {
		t.Fatal(err)
	}
	if atStart == "" || atStart != reserved {
		t.Errorf("process started as %q under reservation %q", atStart, reserved)
	}
	if row := readTaskRow(t, s, task.TaskID); row.AssignedGeneration != atStart {
		t.Errorf("confirmed generation %q, started %q", row.AssignedGeneration, atStart)
	}
}

// FS-16.R7/R25, INV §18: each live disposition survives one refused write and
// then applies exactly once.
func TestLiveStartSettlementSurvivesRefusedWrite(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settle   func(*Server, state.Task)
		state    string
		attempts int
	}{
		{"liveness changed", func(s *Server, task state.Task) { s.tasks.StartAdmittedTask(t.Context(), task) }, state.TaskReady, 0},
		{"failed", func(s *Server, task state.Task) { s.tasks.FailTaskStart(task, "launch failed") }, state.TaskReady, 1},
		{"parked", func(s *Server, task state.Task) { s.tasks.ParkTaskStart(task, "archived") }, state.TaskDependencyFailed, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ts, _ := activationTestServer(t)
			id := launchThenStop(t, s, ts)
			task := newAgentTask(t, s, id, "work")
			admitted := reserveWake(t, s, task, "ta_live")
			if tc.name == "liveness changed" {
				if ae := s.resumeSession(t.Context(), id, resumeOverride{}); ae != nil {
					t.Fatal(ae)
				}
			}
			restore := refuseWrites(t, s, "tasks", "state", "OLD.state='starting'")
			tc.settle(s, admitted)
			s.recoverStartingTasks(t.Context())
			if row := readTaskRow(t, s, task.TaskID); row.State != state.TaskStarting {
				t.Fatalf("refused settlement changed the row: %s", row.State)
			}
			restore()
			s.recoverStartingTasks(t.Context())
			s.recoverStartingTasks(t.Context())
			row := readTaskRow(t, s, task.TaskID)
			if row.State != tc.state || row.RuntimeClaim != "" || row.StartAttemptCount != tc.attempts {
				t.Errorf("settled = %s claim=%q attempts=%d, want %s, released, %d", row.State, row.RuntimeClaim, row.StartAttemptCount, tc.state, tc.attempts)
			}
		})
	}
}

func TestSupersededStartSettlementHasNoEffect(t *testing.T) {
	s, ts, _ := activationTestServer(t)
	id := launchThenStop(t, s, ts)
	task := newAgentTask(t, s, id, "work")
	first := reserveWake(t, s, task, "ta_first")
	restore := refuseWrites(t, s, "tasks", "state", "OLD.state='starting'")
	s.tasks.FailTaskStart(first, "launch failed")
	restore()
	if _, ok, err := s.stateStore.AbandonTaskStart(task.TaskID, "ta_first"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	second := reserveWake(t, s, task, "ta_second")
	s.recoverStartingTasks(t.Context())
	if row := readTaskRow(t, s, task.TaskID); row.StartAttemptID != "ta_second" || row.Revision != second.Revision || row.StartAttemptCount != 0 {
		t.Errorf("superseded settlement changed the replacement: %+v", row)
	}
}

// The reservation can commit and its read-back fail. No worker will start it.
func TestAdmissionReadBackFailureReturnsReservation(t *testing.T) {
	s := testServer(t, true)
	task := newLaunchTask(t, s, "work")
	execSQL(t, s, `CREATE TRIGGER break_read_back AFTER UPDATE OF state ON tasks WHEN NEW.state='starting'
BEGIN UPDATE tasks SET updated_at='invalid' WHERE task_id=NEW.task_id; END`)
	s.dispatchReadyTasks(t.Context())
	s.tasks.WaitForStarts()
	if row := readTaskRow(t, s, task.TaskID); row.State != state.TaskReady || row.RuntimeClaim != "" || row.StartAttemptCount != 0 {
		t.Errorf("unread reservation = %s claim=%q attempts=%d", row.State, row.RuntimeClaim, row.StartAttemptCount)
	}
}

func claimDueQuotaHTTP(t *testing.T, s *Server, id string) state.QuotaIntent {
	t.Helper()
	q := seedQuotaHTTP(t, s, id)
	claimed, ok := s.quotaDue.claimDueQuota(q)
	if !ok {
		t.Fatal("claim due quota")
	}
	return claimed
}

// TS-01.R49/R80, TS-10.R40: a claim that lost the action lease returns to the
// due sweep even when the first deferral is refused, unless someone else has
// since decided it.
func TestRefusedBusyDeferralReturnsToDueSweep(t *testing.T) {
	for _, after := range []string{"nothing", "disabled", "admitted"} {
		t.Run(after, func(t *testing.T) {
			s := testServer(t, true)
			q := claimDueQuotaHTTP(t, s, "busy")
			release, ok := s.claimQuotaActions([]string{"agent:" + q.AgentID})
			if !ok {
				t.Fatal("take manual action lease")
			}
			restore := refuseWrites(t, s, "quota_intents", "state", "NEW.state='deferred'")
			s.startQuotaContinuation(t.Context(), q)
			release()
			restore()
			want := state.QuotaDeferred
			switch after {
			case "disabled":
				want = state.QuotaCancelled
				if _, err := s.stateStore.CancelPendingQuotas(); err != nil {
					t.Fatal(err)
				}
			case "admitted":
				want = state.QuotaClaimed
				if err := s.stateStore.MarkQuotaProviderStarted(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, "g", "turn"); err != nil {
					t.Fatal(err)
				}
			}
			s.quotaDue.retryUnstarted(t.Context())
			got, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || got.State != want || got.ProviderStarted != (after == "admitted") {
				t.Fatalf("after retry: state=%s started=%t err=%v, want %s", got.State, got.ProviderStarted, err, want)
			}
			if due, err := s.stateStore.DueQuotaIntents(time.Now().Add(time.Hour), 8); err != nil || (len(due) == 1) != (after == "nothing") {
				t.Errorf("due rows = %d, %v", len(due), err)
			}
		})
	}
}

func TestRefusedUnstartedHoldIsRetried(t *testing.T) {
	s := testServer(t, true)
	q := claimDueQuotaHTTP(t, s, "held")
	restore := refuseWrites(t, s, "quota_intents", "state", "NEW.state='needs_attention'")
	s.quotaDue.holdUnstarted(q, "owner_unavailable")
	restore()
	s.dispatchQuotaContinuations(t.Context())
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.State != state.QuotaNeedsAttention || got.ReasonCode != "owner_unavailable" {
		t.Fatalf("retried hold = %s/%s, %v", got.State, got.ReasonCode, err)
	}
}

// TS-01.R49/R76, INV §7: a full page of unreadable rows is passed, and a
// repaired row is visited again.
func TestUnreadableRowsDoNotPinTaskTick(t *testing.T) {
	s := testServer(t, true)
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	for i := range state.MaxQuotaDueBatch {
		seedQuotaHTTP(t, s, fmt.Sprintf("bad-%d", i))
	}
	execSQL(t, s, `UPDATE quota_intents SET owner_json='{}'`)
	seedQuotaHTTP(t, s, "last")
	const missingOwner = `{"kind":"room","room_id":"missing","attempt_id":"source","turn":"discussion"}`
	execSQL(t, s, `UPDATE quota_intents SET owner_json=? WHERE agent_id='last'`, missingOwner)
	execSQL(t, s, `UPDATE quota_intents SET due_at=?`, past)
	held := func(id string) bool {
		t.Helper()
		var got string
		if err := s.stateStore.DB().QueryRow(`SELECT state FROM quota_intents WHERE agent_id=?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got == state.QuotaNeedsAttention
	}
	s.dispatchQuotaContinuations(t.Context())
	s.dispatchQuotaContinuations(t.Context())
	if !held("last") {
		t.Error("a full unreadable page hid the next due intent")
	}
	execSQL(t, s, `UPDATE quota_intents SET owner_json=? WHERE agent_id='bad-3'`, missingOwner)
	s.dispatchQuotaContinuations(t.Context())
	if !held("bad-3") {
		t.Error("a repaired row was not visited again")
	}

	for i := range taskDispatchBatch {
		newLaunchTask(t, s, fmt.Sprintf("bad %d", i))
	}
	execSQL(t, s, `UPDATE tasks SET created_at='invalid'`)
	good := newLaunchTask(t, s, "good")
	unlock := s.tasks.LockStart(good.TaskID)
	defer func() {
		unlock()
		s.tasks.WaitForStarts()
	}()
	s.dispatchReadyTasks(t.Context())
	s.dispatchReadyTasks(t.Context())
	planned, err := s.stateStore.ReadTask(good.TaskID)
	if err != nil || planned.State != state.TaskStarting || planned.StartAttemptID == "" {
		t.Errorf("good task was not admitted after a full unreadable page: %+v, %v", planned, err)
	}
}

// TS-01.R82, TS-16.R7–R8: a lost terminal write or claim read-back leaves the
// item retryable without another provider prompt, and never undoes an edit.
func TestLostFormulationOutcomeBecomesRetryable(t *testing.T) {
	for _, lost := range []string{"outcome", "claim read-back"} {
		t.Run(lost, func(t *testing.T) {
			s, _, origin, before := followUpServer(t, nil)
			item, _, err := s.CreateFollowUp(followUpCaller{}, followUpCreateInput{RequestID: "one", OriginAgentID: origin, Input: "saved"})
			if err != nil {
				t.Fatal(err)
			}
			prompts := *before
			g := &s.followUps().generation
			restore := func() {}
			if lost == "outcome" {
				prompts++
				restore = refuseWrites(t, s, "follow_ups", "gen_state", "OLD.gen_state='running'")
			} else {
				execSQL(t, s, `CREATE TRIGGER break_read_back AFTER UPDATE OF gen_state ON follow_ups WHEN NEW.gen_state='running'
BEGIN UPDATE follow_ups SET gen_provenance_json='{' WHERE item_id=NEW.item_id; END`)
			}
			s.dispatchFollowUpGenerations(t.Context())
			waitFor(t, func() bool { g.mu.Lock(); defer g.mu.Unlock(); return len(g.running) == 0 })
			restore()
			execSQL(t, s, `UPDATE follow_ups SET gen_provenance_json=''`)
			s.dispatchFollowUpGenerations(t.Context())
			row, err := s.stateStore.ReadFollowUp(item.ItemID)
			if err != nil || row.Generation.State != "interrupted" || row.Generation.Error == "" ||
				row.Revision != item.Revision || row.Title != item.Title {
				t.Fatalf("lost %s left %+v (%v)", lost, row, err)
			}
			if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != prompts {
				t.Errorf("provider prompts = %d, want %d", got, prompts)
			}
			if _, _, err := s.UpdateFollowUp(followUpCaller{}, item.ItemID, followUpUpdateInput{
				RequestID: "retry", ExpectedRevision: row.Revision, Retry: true}); err != nil {
				t.Errorf("retry: %v", err)
			}
		})
	}
}

func TestAbandonedFormulationKeepsNewerWork(t *testing.T) {
	s, _, origin, _ := followUpServer(t, nil)
	item, _, err := s.CreateFollowUp(followUpCaller{}, followUpCreateInput{RequestID: "one", OriginAgentID: origin, Input: "saved"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := s.stateStore.ClaimFollowUpGeneration(item.ItemID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	g := &s.followUps().generation
	restore := refuseWrites(t, s, "follow_ups", "gen_state", "OLD.gen_state='running'")
	g.abandon(item.ItemID, claimed.Generation.Attempt)
	restore()
	title := "Mine"
	edited, _, err := s.UpdateFollowUp(followUpCaller{}, item.ItemID, followUpUpdateInput{
		RequestID: "edit", ExpectedRevision: item.Revision, Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	g.retryAbandoned()
	row, err := s.stateStore.ReadFollowUp(item.ItemID)
	if err != nil || row.Title != title || row.Revision != edited.Revision || row.Generation.State != edited.Generation.State {
		t.Fatalf("abandoned attempt changed an edited item: %+v (%v)", row, err)
	}
	if len(g.abandoned) != 0 {
		t.Errorf("settled attempt still retained: %v", g.abandoned)
	}
}

// TS-01.R49/R76/R82: a full page of refused claims does not hide the next item,
// and the pass returns to the page once claims work again.
func TestRefusedFormulationClaimsDoNotPinQueue(t *testing.T) {
	s, _, origin, _ := followUpServer(t, nil)
	for i := range followUpDispatchBatch + 1 {
		if _, _, err := s.CreateFollowUp(followUpCaller{}, followUpCreateInput{RequestID: fmt.Sprint(i), OriginAgentID: origin, Input: "saved"}); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := s.stateStore.PendingFollowUpGenerations(followUpDispatchBatch+1, state.PendingFollowUp{})
	if err != nil || len(ids) != followUpDispatchBatch+1 {
		t.Fatalf("pending = %d, %v", len(ids), err)
	}
	first, last := ids[0].ItemID, ids[followUpDispatchBatch].ItemID
	restore := refuseWrites(t, s, "follow_ups", "gen_state", "OLD.gen_state='pending' AND OLD.item_id<>'"+last+"'")
	s.dispatchFollowUpGenerations(t.Context())
	s.dispatchFollowUpGenerations(t.Context())
	row, err := s.stateStore.ReadFollowUp(last)
	if err != nil || row.Generation.State == "pending" {
		t.Fatalf("item past a refused page = %s, %v", row.Generation.State, err)
	}
	restore()
	waitFollowUp(t, s, first, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
}

// INV §16: while the store refuses settlements, new claims stop at the bound and
// start again once it recovers.
func TestRefusedSettlementsBoundNewClaims(t *testing.T) {
	const passes = maxRefusedSettlements + 8
	t.Run("task starts", func(t *testing.T) {
		s := testServer(t, true)
		task := newLaunchTask(t, s, "work")
		s.stateStore.DB().SetMaxOpenConns(1)
		execSQL(t, s, "PRAGMA query_only=ON")
		for range passes {
			s.recoverStartingTasks(t.Context())
			s.dispatchReadyTasks(t.Context())
		}
		if n := s.tasks.PendingStartSettlements(); n != maxRefusedSettlements {
			t.Errorf("retained %d starts, want %d", n, maxRefusedSettlements)
		}
		execSQL(t, s, "PRAGMA query_only=OFF")
		for range maxRefusedSettlements/taskDispatchBatch + 1 {
			s.recoverStartingTasks(t.Context())
		}
		unlock := s.tasks.LockStart(task.TaskID)
		defer func() {
			unlock()
			s.tasks.WaitForStarts()
		}()
		s.dispatchReadyTasks(t.Context())
		admitted, err := s.stateStore.ReadTask(task.TaskID)
		if n := s.tasks.PendingStartSettlements(); n != 0 || err != nil || admitted.State != state.TaskStarting {
			t.Errorf("after recovery: retained %d, admission %+v, %v", n, admitted, err)
		}
	})
	t.Run("quota claims", func(t *testing.T) {
		s := testServer(t, true)
		restore := refuseWrites(t, s, "quota_intents", "state", "NEW.state='deferred'")
		for i := range maxRefusedSettlements {
			q := claimDueQuotaHTTP(t, s, fmt.Sprint("held-", i))
			s.quotaDue.deferUnstarted(q, "busy", 0)
		}
		q := seedQuotaHTTP(t, s, "next")
		if _, ok := s.quotaDue.claimQuota(q); ok {
			t.Error("claimed past the bound")
		}
		restore()
		s.quotaDue.retryUnstarted(t.Context())
		if _, ok := s.quotaDue.claimQuota(q); !ok {
			t.Error("claims stayed paused after a settlement committed")
		}
	})
	t.Run("formulations", func(t *testing.T) {
		s, _, origin, _ := followUpServer(t, nil)
		restore := refuseWrites(t, s, "follow_ups", "gen_state", "OLD.gen_state='running'")
		defer restore()
		execSQL(t, s, `CREATE TRIGGER break_read_back AFTER UPDATE OF gen_state ON follow_ups WHEN NEW.gen_state='running'
BEGIN UPDATE follow_ups SET gen_provenance_json='{' WHERE item_id=NEW.item_id; END`)
		for i := range passes {
			if _, _, err := s.CreateFollowUp(followUpCaller{}, followUpCreateInput{RequestID: fmt.Sprint(i), OriginAgentID: origin, Input: "saved"}); err != nil {
				t.Fatal(err)
			}
		}
		for range 4 {
			s.dispatchFollowUpGenerations(t.Context())
		}
		if n := len(s.followUps().generation.abandoned); n != maxRefusedSettlements {
			t.Errorf("retained %d attempts, want %d", n, maxRefusedSettlements)
		}
	})
}

// TS-01.R49: one failed read does not decide that the agent is archived.
func TestUnreadableQuotaAgentReturnsToDueSweep(t *testing.T) {
	s := testServer(t, true)
	q := claimDueQuotaHTTP(t, s, "read")
	denied := false
	quotaTestAuthorizer(t, s, func(op int, table, column, _ string) int {
		if !denied && op == sqlite3.SQLITE_READ && table == "agents" && column == "name" {
			denied = true
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})
	s.startQuotaContinuation(t.Context(), q)
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || !denied || got.State != state.QuotaDeferred || got.ReasonCode != "store_failure" {
		t.Fatalf("after a failed agent read: %s/%s, denied=%t, %v", got.State, got.ReasonCode, denied, err)
	}
}

// TS-01.R49, INV §7: SQLite accepts a NULL id in these tables. Such a row must
// not hide the healthy one after it.
func TestRowsWithoutIDDoNotHideNeighbors(t *testing.T) {
	s, _, origin, _ := followUpServer(t, nil)
	seedQuotaHTTP(t, s, "first")
	seedQuotaHTTP(t, s, "last")
	execSQL(t, s, `UPDATE quota_intents SET due_at=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339))
	execSQL(t, s, `UPDATE quota_intents SET agent_id=NULL WHERE agent_id='first'`)
	due, err := s.stateStore.DueQuotaIntentsAfter(time.Now(), state.DueQuotaCursor{}, 8)
	if err != nil || len(due) != 2 || due[0].Err == nil || due[1].Intent.AgentID != "last" {
		t.Errorf("due page = %+v, %v", due, err)
	}
	item, _, err := s.CreateFollowUp(followUpCaller{}, followUpCreateInput{RequestID: "one", OriginAgentID: origin, Input: "saved"})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, s, `INSERT INTO follow_ups(collection_id,origin_agent_id,revision,status,created_by,created_at,updated_at,gen_state,gen_updated_at)
SELECT collection_id,origin_agent_id,revision,status,created_by,created_at,updated_at,gen_state,gen_updated_at FROM follow_ups`)
	s.dispatchFollowUpGenerations(t.Context())
	if row, err := s.stateStore.ReadFollowUp(item.ItemID); err != nil || row.Generation.State == "pending" {
		t.Errorf("healthy formulation = %s, %v", row.Generation.State, err)
	}
}
