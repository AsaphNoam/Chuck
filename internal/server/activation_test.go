package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/hooks"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// activationTestServer is wakeTestServer plus a provider prompt log, so a test
// can count how many model turns actually crossed the wire. FAKEACP_PROMPT_DUMP
// overwrites and therefore cannot distinguish one turn from five.
func activationTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	promptLog := filepath.Join(t.TempDir(), "prompts.log")
	t.Setenv("FAKEACP_PROMPT_LOG", promptLog)
	srv, ts := wakeTestServer(t)
	return srv, ts, promptLog
}

// promptCount is the number of session/prompt frames the fake adapter has seen.
func promptCount(t *testing.T, promptLog string) int {
	t.Helper()
	raw, err := os.ReadFile(promptLog)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("read prompt log: %v", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return 0
	}
	// The fake adapter writes one newline-free line per session/prompt frame.
	return len(strings.Split(trimmed, "\n"))
}

// promptTextAt decodes the n-th session/prompt frame the fake adapter logged
// and returns its first text block: the bytes the provider received.
func promptTextAt(t *testing.T, raw []byte, n int) string {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if n >= len(lines) {
		t.Fatalf("prompt %d not logged; have %d", n, len(lines))
	}
	var frame struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(lines[n]), &frame); err != nil || len(frame.Prompt) == 0 {
		t.Fatalf("decode prompt frame %q: %v", lines[n], err)
	}
	return frame.Prompt[0].Text
}

func firstPromptText(t *testing.T, raw []byte) string { return promptTextAt(t, raw, 0) }

// assignmentFacts checks that text opens with lead and ends with one labelled
// assignment-context JSON block, and decodes that block independently of the
// renderer (FS-16.A42, INV §17).
func assignmentFacts(t *testing.T, text, lead string) map[string]any {
	t.Helper()
	const label = "Chuck assignment context:\n"
	if !strings.HasPrefix(text, lead) {
		t.Fatalf("assignment prompt = %q, want it to open with %q", text, lead)
	}
	i := strings.LastIndex(text, label)
	if i < len(lead) || strings.Count(text, label) != 1 {
		t.Fatalf("assignment prompt has no single context block after its lead: %q", text)
	}
	var facts map[string]any
	if err := json.Unmarshal([]byte(text[i+len(label):]), &facts); err != nil {
		t.Fatalf("decode assignment context: %v in %q", err, text)
	}
	return facts
}

// waitPrompts blocks until exactly want prompts have been seen, failing if more
// arrive or the count never reaches want.
func waitPrompts(t *testing.T, promptLog string, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := promptCount(t, promptLog)
		if got == want {
			return
		}
		if got > want {
			t.Fatalf("provider prompts = %d, want %d", got, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d provider prompts, saw %d", want, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// holdPrompts asserts the count stays at want across repeated executor sweeps and
// a simulated dashboard restart, which is what "never replayed" has to mean.
func holdPrompts(t *testing.T, srv *Server, promptLog string, want int) {
	t.Helper()
	for i := 0; i < 3; i++ {
		srv.executePendingMailActivations(context.Background(), "")
		time.Sleep(150 * time.Millisecond)
	}
	if err := srv.stateStore.RecoverMailActivations(); err != nil {
		t.Fatalf("RecoverMailActivations (restart): %v", err)
	}
	srv.executePendingMailActivations(context.Background(), "")
	time.Sleep(300 * time.Millisecond)
	if got := promptCount(t, promptLog); got != want {
		t.Fatalf("provider prompts after sweeps and restart = %d, want %d", got, want)
	}
}

func insertMail(t *testing.T, srv *Server, to string, bodies ...string) {
	t.Helper()
	for _, body := range bodies {
		if _, err := srv.stateStore.InsertMessage(state.Message{
			FromAgent: "a_sender", FromAddress: "impl@tmpproj", FromName: "Atlas",
			ToAgent: to, Body: body,
		}); err != nil {
			t.Fatalf("InsertMessage %q: %v", body, err)
		}
	}
}

// CR-A2-5 / TS-10.R29: waking mail prepares a waiting assignment and cannot
// resume the conversation directly. The later dispatcher admission owns the
// first continuation turn.
func TestWakingMailUsesWaitingAssignmentContinuation(t *testing.T) {
	for _, mode := range []string{"borrowed", "stopped", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			srv, ts, promptLog := activationTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			generation := srv.taskGeneration(id)
			if mode != "borrowed" {
				if err := srv.StopStage(context.Background(), id); err != nil {
					t.Fatal(err)
				}
			}
			// Hold dispatch before admission, while allowing the real mail executor
			// to prepare the continuation. A direct mail wake would still bypass this.
			for i := 0; i < cap(srv.taskAdmission.slots); i++ {
				srv.taskAdmission.slots <- struct{}{}
			}
			taskID, err := srv.stateStore.NewTaskID()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.CreateTaskWithAttachments(state.Task{TaskID: taskID, Project: "tmpproj", DisplayName: "waiting", Instruction: "continue", TargetKind: state.TargetAgent, TargetAgentID: id, CreatedByKind: "person"}, nil, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = ?, started_at=created_at WHERE task_id = ?`, state.TaskWaiting, id, generation, taskID); err != nil {
				t.Fatal(err)
			}
			insertMail(t, srv, id, "wake")
			pending := pendingActivations(t, srv, id)
			if len(pending) != 1 {
				t.Fatal("missing waking opportunity")
			}
			srv.executeMailActivation(context.Background(), pending[0])
			task, err := srv.stateStore.ReadTask(taskID)
			if err != nil || task.State != state.TaskReady || !task.ContinuationPending {
				t.Fatalf("mail bypassed waiting assignment: %+v %v", task, err)
			}
			if got := promptCount(t, promptLog); got != 0 {
				t.Fatalf("mail produced %d prompts before continuation admission", got)
			}
			// Manual input is retained for the continuation, not refused and not
			// delivered around it (TS-09.R69, WAIT-PROMPT-1).
			var logs bytes.Buffer
			var logMu sync.Mutex
			srv.log = slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil))
			resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "manual wake", "request_id": "req-manual-wake"})
			if resp.StatusCode != http.StatusAccepted || !strings.Contains(string(body), `"delivery":"queued"`) {
				t.Fatalf("manual input was not queued for the continuation: %d %s", resp.StatusCode, body)
			}
			// INV §22: which assignment took the Send, and in what state, is
			// traceable from the log without the words.
			logMu.Lock()
			logged := logs.String()
			logMu.Unlock()
			for _, want := range []string{"conversation input queued for assignment", "agent=" + id, "request_id=req-manual-wake", "task=" + taskID, "task_state=ready"} {
				if !strings.Contains(logged, want) {
					t.Fatalf("queued input log lacks %q:\n%s", want, logged)
				}
			}
			if strings.Contains(logged, "manual wake") {
				t.Fatalf("queued input log carries message text:\n%s", logged)
			}
			if got := promptCount(t, promptLog); got != 0 {
				t.Fatalf("manual input produced %d prompts before continuation admission", got)
			}
			for i := 0; i < cap(srv.taskAdmission.slots); i++ {
				<-srv.taskAdmission.slots
			}
			if mode == "cancelled" {
				if _, err := srv.stateStore.CancelTask(taskID); err != nil {
					t.Fatal(err)
				}
				srv.dispatchReadyTasks(context.Background())
				srv.continueQueuedInput()
				if srv.registry.Owns(id) || promptCount(t, promptLog) != 0 {
					t.Fatal("cancelled continuation woke runtime")
				}
				// Input for ended work is offered back, never redirected.
				if rec, err := srv.stateStore.AttachmentReceipt(id, "req-manual-wake"); err != nil || rec.Delivery != "released" || rec.AssignmentTaskID != "" {
					t.Fatalf("queued input for cancelled work = %+v %v, want released for recovery", rec, err)
				}
				return
			}
			if mode == "stopped" {
				cfg, err := srv.configStore.ReadConfig()
				if err != nil {
					t.Fatal(err)
				}
				cfg.TaskConcurrency = 1
				if err := srv.configStore.WriteConfig(cfg); err != nil {
					t.Fatal(err)
				}
				occupant := newLaunchTask(t, srv, "capacity occupant")
				if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state=?, runtime_claim=?, pending_release=1, assigned_agent_id='a_occupant' WHERE task_id=?`, state.TaskFinished, state.ClaimCreated, occupant.TaskID); err != nil {
					t.Fatal(err)
				}
				srv.dispatchReadyTasks(context.Background())
				srv.executeMailActivation(context.Background(), pending[0])
				if srv.registry.Owns(id) || promptCount(t, promptLog) != 0 {
					t.Fatal("mail bypassed full runtime budget")
				}
				if err := srv.stateStore.CompleteTaskRelease(occupant.TaskID); err != nil {
					t.Fatal(err)
				}
			}
			srv.dispatchReadyTasks(context.Background())
			running := dispatchUntilTaskState(t, srv, taskID, state.TaskRunning)
			waitPrompts(t, promptLog, 1)
			// A logged prompt can still be awaiting provider settlement.
			waitTurnReleased(t, srv, id)
			if got := promptCount(t, promptLog); got != 1 {
				t.Fatalf("provider prompts after continuation = %d, want 1", got)
			}
			if running.AssignedAgentID != id || running.ExecutionHandle == "" || running.RuntimeClaim == "" {
				t.Fatalf("mail did not use admitted assignment: %+v", running)
			}
			if raw, err := os.ReadFile(promptLog); err != nil || !strings.Contains(string(raw), "manual wake") {
				t.Fatalf("continuation did not carry the queued input: %s %v", raw, err)
			}
			if rec, err := srv.stateStore.AttachmentReceipt(id, "req-manual-wake"); err != nil || rec.Delivery != "submitted" {
				t.Fatalf("queued input receipt = %+v %v, want submitted", rec, err)
			}
		})
	}
}

func pendingActivations(t *testing.T, srv *Server, agentID string) []state.Activation {
	t.Helper()
	pending, err := srv.stateStore.PendingActivations(state.ActivationKindMail, agentID, messaging.ActivationBatch)
	if err != nil {
		t.Fatalf("PendingMailActivations: %v", err)
	}
	return pending
}

// FS-06.A20/A22 — several messages waiting before the opportunity is claimed
// produce exactly one provider turn containing the bounded whole-message batch.
// Confirmed inline receipt does not re-arm across sweeps, idle transitions, or
// restart; mail inserted after the claim produces exactly one later turn.
func TestCoalescedMailProducesOnePromptAndIsNeverReplayed(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	insertMail(t, srv, id, "first", "second", "third")
	if pending := pendingActivations(t, srv, id); len(pending) != 1 {
		t.Fatalf("activations for three messages = %+v, want one coalesced opportunity", pending)
	}

	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 1)

	// Inline peer mail is attributed and needs no mandatory mailbox round trip.
	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatalf("read prompt log: %v", err)
	}
	for _, body := range []string{"first", "second", "third"} {
		if !strings.Contains(string(raw), body) {
			t.Fatalf("activation prompt omitted message body %q: %s", body, raw)
		}
	}
	if strings.Contains(string(raw), "Call the check_messages") {
		t.Fatalf("activation prompt requires a redundant mailbox fetch: %s", raw)
	}

	// Provider completion confirms delivery and projects the ordinary read state.
	// The prompt is logged before the turn's completion is processed, so wait
	// for the confirmation rather than racing it under load.
	deadline := time.Now().Add(5 * time.Second)
	for {
		msgs, err := srv.stateStore.ListMessages(id, true, 0)
		if err == nil && len(msgs) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ListMessages unread = %d, %v; want confirmed inline mail read", len(msgs), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	holdPrompts(t, srv, promptLog, 1)

	// New mail after the claim is a new opportunity — exactly one more turn.
	insertMail(t, srv, id, "fourth")
	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 2)
	holdPrompts(t, srv, promptLog, 2)
}

// FS-06.R25 / INV §5/§15 — a mailbox drained before the pending opportunity is
// claimed retires it deterministically instead of starting an empty model turn.
// The availability test and the claim used to be separate database operations, so
// a concurrent check_messages between them still crossed the non-replayable
// attempt boundary and prompted with nothing to read.
func TestDrainedMailboxRetiresActivationWithoutPrompting(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	insertMail(t, srv, id, "read me before the executor gets here")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations = %+v, want one", pending)
	}
	// The drain a check_messages call or a dashboard mailbox read performs.
	if _, err := srv.stateStore.DB().Exec(`UPDATE messages SET read = 1 WHERE to_agent = ?`, id); err != nil {
		t.Fatalf("drain mailbox: %v", err)
	}

	srv.executePendingMailActivations(context.Background(), id)
	time.Sleep(400 * time.Millisecond)

	if got := promptCount(t, promptLog); got != 0 {
		t.Fatalf("provider prompts = %d, want none for a drained mailbox", got)
	}
	if left := pendingActivations(t, srv, id); len(left) != 0 {
		t.Fatalf("activations after drain = %+v, want retired", left)
	}
}

// TS-01.R21 / FS-06.R26 (INV §5) — a stopped recipient can retain a frozen
// session that references a backend removed in Settings. That validation fails
// before resume creates any registration artifact, so mail's opportunity remains
// pending for the repaired configuration instead of being irreversibly attempted.
func TestStoppedActivationKeepsPendingWhenBackendIsMissing(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchThenStop(t, srv, ts)

	if _, err := srv.stateStore.DB().Exec(`UPDATE agents SET backend = ? WHERE agent_id = ?`, "removed", id); err != nil {
		t.Fatalf("set removed backend: %v", err)
	}
	insertMail(t, srv, id, "wait for settings to be repaired")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations before resume = %+v, want one", pending)
	}

	srv.executeMailActivation(context.Background(), pending[0])

	if left := pendingActivations(t, srv, id); len(left) != 1 || left[0].State != state.ActivationPending {
		t.Fatalf("activations after missing backend = %+v, want one pending opportunity", left)
	}
	msgs, err := srv.stateStore.ListMessages(id, true, 0)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages unread = %d, %v; want retained mail", len(msgs), err)
	}
	if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("ReadRunning after failed validation = %v, want no runtime", err)
	}
}

// FS-06.R10/R27 / INV §1/§6 — mail inserted before a recipient is switched or
// archived cannot keep re-claiming forever. A durable
// exclusion discards the opportunity while retaining the unread mail.
func TestIneligibleMailActivationIsDiscarded(t *testing.T) {
	for _, tc := range []struct {
		name           string
		makeIneligible func(t *testing.T, srv *Server, id string)
	}{
		{
			name: "terminal interface",
			makeIneligible: func(t *testing.T, srv *Server, id string) {
				t.Helper()
				if _, err := srv.stateStore.DB().Exec(`UPDATE agents SET interface = 'terminal' WHERE agent_id = ?`, id); err != nil {
					t.Fatalf("set terminal interface: %v", err)
				}
			},
		},
		{
			name: "archived agent",
			makeIneligible: func(t *testing.T, srv *Server, id string) {
				t.Helper()
				if _, err := srv.stateStore.DB().Exec(`UPDATE agents SET archived = 1 WHERE agent_id = ?`, id); err != nil {
					t.Fatalf("archive agent: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, ts := wakeTestServer(t)
			id := launchThenStop(t, srv, ts)
			insertMail(t, srv, id, "retain this mail")
			pending := pendingActivations(t, srv, id)
			if len(pending) != 1 {
				t.Fatalf("activations before exclusion = %+v, want one", pending)
			}
			tc.makeIneligible(t, srv, id)
			srv.executeMailActivation(context.Background(), pending[0])
			if left := pendingActivations(t, srv, id); len(left) != 0 {
				t.Fatalf("activations after durable exclusion = %+v, want none", left)
			}
			msgs, err := srv.stateStore.ListMessages(id, true, 0)
			if err != nil || len(msgs) != 1 {
				t.Fatalf("ListMessages unread = %d, %v; want retained mail", len(msgs), err)
			}
		})
	}
}

// FS-07 §6 / FS-06.R10 (INV §6) — a running recipient can keep a pending
// activation while being switched from chat to terminal. The executor discards
// it before it reaches terminal.Runtime.StartActivation.
func TestRunningTerminalRecipientDiscardsPendingActivation(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	insertMail(t, srv, id, "already pending before switch")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations before switch = %+v, want one", pending)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE agents SET interface = 'terminal' WHERE agent_id = ?`, id); err != nil {
		t.Fatalf("set terminal interface: %v", err)
	}
	srv.executeMailActivation(context.Background(), pending[0])
	if left := pendingActivations(t, srv, id); len(left) != 0 {
		t.Fatalf("activations after terminal switch = %+v, want none", left)
	}
	if got := promptCount(t, promptLog); got != 0 {
		t.Fatalf("provider prompts = %d, want none for terminal recipient", got)
	}
}

// FS-06.R37, FS-14.R74 — pipeline history never gates mail. A running agent
// that has run a stage stays addressable, so mail sent to it must still start
// exactly one activation turn. A former running-branch pipeline gate silently
// swallowed every such activation for the rest of the agent's life, because the
// attempt row is never cleared.
func TestRunningPipelineAgentStillActivatesForMail(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	associatePipeline(t, srv, id)

	addressable, err := srv.addressableAgents()
	if err != nil {
		t.Fatalf("addressableAgents: %v", err)
	}
	found := false
	for _, a := range addressable {
		if a.AgentID == id {
			found = true
		}
	}
	if !found {
		t.Fatalf("running pipeline-associated agent is not addressable: %+v", addressable)
	}

	insertMail(t, srv, id, "peer needs the stage output")
	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 1)
	if left := pendingActivations(t, srv, id); len(left) != 0 {
		t.Fatalf("activations after the turn = %+v, want none", left)
	}
}

// TS-01.R21 / INV §5 — an exclusive lifecycle transition already owns the agent
// while its runtime is registered and idle: a pipeline stage composes its first
// durable assignment inside that claim. A mail activation starting in that window
// won the runtime turn gate and made the stage's own prompt fail with
// ErrTurnInFlight. The opportunity must stay pending and send nothing.
func TestMailActivationDefersWhileLifecycleClaimIsHeld(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	if !srv.claimLifecycle(id) {
		t.Fatal("claimLifecycle: could not take the transition claim")
	}
	insertMail(t, srv, id, "arrives mid-stage-launch")
	srv.executePendingMailActivations(context.Background(), id)
	time.Sleep(400 * time.Millisecond)

	if got := promptCount(t, promptLog); got != 0 {
		t.Fatalf("provider prompts = %d, want none while a lifecycle claim is held", got)
	}
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 || pending[0].State != state.ActivationPending {
		t.Fatalf("activations under lifecycle claim = %+v, want one still pending", pending)
	}

	// Once the transition settles, the same durable opportunity activates.
	srv.releaseLifecycle(id)
	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 1)
}

// TS-01.R21 / INV §5 — the claim the test above holds before the executor runs was
// only ever sampled, and the sample is not the race. A stage Continue that takes
// the exclusive claim *after* the executor read the hint and claimed its mail row
// used to find the activation already holding the runtime turn, so its own
// assignment failed with ErrTurnInFlight and the run paused. Arbitration has to
// happen on the claim, at the turn start.
func TestMailActivationDefersToALifecycleClaimTakenAfterTheHint(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	insertMail(t, srv, id, "arrives just as the stage continues")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations for one message = %+v, want one", pending)
	}

	// Replay the interleaving exactly: the executor has already read the hint as
	// false and taken its mail claim, and only then does the stage claim.
	token, claimed, err := srv.stateStore.ClaimMailActivation(pending[0].ActivationID)
	if err != nil || !claimed {
		t.Fatalf("ClaimMailActivation = %v, %v; want a claim", claimed, err)
	}
	if !srv.claimLifecycle(id) {
		t.Fatal("claimLifecycle: could not take the transition claim")
	}
	srv.startRunningMailActivation(context.Background(), pending[0], token)

	if got := promptCount(t, promptLog); got != 0 {
		t.Fatalf("provider prompts = %d, want none; the activation raced the transition", got)
	}
	// The stage's own assignment is what the deferral exists to protect.
	if err := srv.registry.SendPrompt(context.Background(), id, "stage assignment"); err != nil {
		t.Fatalf("stage assignment inside its own claim: %v", err)
	}
	srv.releaseLifecycle(id)
	waitPrompts(t, promptLog, 1)

	if left := pendingActivations(t, srv, id); len(left) != 1 {
		t.Fatalf("activations after the deferral = %+v, want the opportunity still pending", left)
	}
}

// TS-01.R20 / INV §9 — admission is bounded across sweeps, not only within one.
// An activation that wakes a stopped recipient outlives the two-second tick, so
// the executor used to stack one goroutine per backlogged agent on every tick
// with nothing counting them. A sweep that finds no free slot must leave the row
// exactly as it found it.
func TestMailActivationDefersWhenNoAdmissionSlotIsFree(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	for i := 0; i < messaging.ActivationBatch; i++ {
		srv.activationSlots <- struct{}{}
	}
	insertMail(t, srv, id, "arrives behind a full backlog")
	srv.executePendingMailActivations(context.Background(), id)
	time.Sleep(400 * time.Millisecond)

	if got := promptCount(t, promptLog); got != 0 {
		t.Fatalf("provider prompts = %d, want none while every admission slot is taken", got)
	}
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 || pending[0].State != state.ActivationPending {
		t.Fatalf("activations at the bound = %+v, want one untouched pending row", pending)
	}

	// Freeing one slot admits the same durable opportunity on the next sweep.
	<-srv.activationSlots
	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 1)
}

// INV §4 / TS-01.R16 — a post-resume activation hook that fails runs after the
// registry has already created the process, running row, hook token, MCP
// registration, and hook-settings file. Returning the error without teardown left
// a live agent nobody asked for, whose activation had already been retired as
// attempted. Every artifact must be gone.
func TestPostResumeActivationFailureLeavesNoRegistration(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchThenStop(t, srv, ts)

	ae := srv.resumeSessionWithHooks(context.Background(), id, resumeOverride{}, nil, func() error {
		return errors.New("injected post-resume activation failure")
	})
	if ae == nil {
		t.Fatal("resumeSessionWithHooks = nil, want the injected failure surfaced")
	}

	waitRunning(t, srv, id, false)
	if srv.registry.Owns(id) {
		t.Fatal("registry still owns a runtime after a failed post-resume activation")
	}
	srv.hookMu.Lock()
	_, tokenLeft := srv.hookTokens[id]
	_, mcpLeft := srv.registrations[id]
	srv.hookMu.Unlock()
	if tokenLeft || mcpLeft {
		t.Fatalf("registration leaked: token=%v mcp=%v", tokenLeft, mcpLeft)
	}
	settingsPath := filepath.Join(hooks.Dir(srv.configStore.Home()), "agents", id+".json")
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("hook-settings file leaked: stat err = %v (%s)", err, settingsPath)
	}
	if _, err := os.Stat(filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("mcp config leaked: stat err = %v", err)
	}
}

// INV §4/§9 — a stopped activation resumes in a detached executor goroutine, and
// ChatRuntime.Resume writes the durable running/status rows before it inserts the
// runtime into its agent map. Shutdown that snapshotted the registry inside that
// window walked past the agent entirely and let the resume register a live orphan
// into an already-cleared registry. Shutdown must quiesce lifecycle work first.
func TestShutdownWaitsForActivationResumeAndLeavesNoOrphan(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchThenStop(t, srv, ts)
	// A launcher that stalls before exec'ing the adapter makes the window this
	// test needs wide and deterministic rather than timing-dependent.
	srv.registry.Chat().SetCommand(slowACP(t, "1", 0))

	insertMail(t, srv, id, "wake me")
	go srv.executePendingMailActivations(context.Background(), id)

	// Wait until the executor actually owns the lifecycle claim, then shut down.
	waitLifecycleClaim(t, srv, id)

	shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	srv.quiesceLifecycle(shutCtx)
	if srv.lifecycleInFlight(id) {
		t.Fatal("quiesceLifecycle returned while a lifecycle transition was still in flight")
	}
	// A transition starting after the gate closes is refused, so nothing can
	// register behind Shutdown's back.
	if srv.claimLifecycle(id) {
		t.Fatal("claimLifecycle succeeded after quiesce; shutdown can be raced")
	}
	srv.registry.Shutdown(shutCtx)

	if srv.registry.Owns(id) {
		t.Fatal("registry owns a runtime after Shutdown")
	}
	if _, err := srv.stateStore.ReadRunning(id); err == nil {
		t.Fatal("running row survived Shutdown; an orphan process is registered")
	} else if !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("ReadRunning after Shutdown: %v", err)
	}
}

// INV §9/§15 — the executor only ever lists `pending` rows, so a claimed
// pre-attempt row that startup recovery failed to release is invisible for the
// life of the process. Recovery failure must fail startup, not be logged past.
func TestStartupFailsWhenMailRecoveryFails(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchThenStop(t, srv, ts)
	insertMail(t, srv, id, "claimed before the crash")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations = %+v, want one", pending)
	}
	if _, claimed, err := srv.stateStore.ClaimMailActivation(pending[0].ActivationID); err != nil || !claimed {
		t.Fatalf("ClaimMailActivation = %v, %v; want a claim", claimed, err)
	}
	// Recovery releases a pre-attempt claim by updating it back to pending; fail
	// that write the way a transient storage fault would.
	if _, err := srv.stateStore.DB().Exec(`
CREATE TRIGGER inject_recovery_failure BEFORE UPDATE ON activations
BEGIN SELECT RAISE(ABORT, 'injected recovery failure'); END`); err != nil {
		t.Fatalf("install recovery trigger: %v", err)
	}

	srv.cfg.Port = freePort(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err == nil || !strings.Contains(err.Error(), "injected recovery failure") {
		t.Fatalf("startup = %v; want mail recovery failure", err)
	}
	// The row really is stranded: nothing lists it, so silently continuing would
	// have lost this mail for the life of the process.
	if left := pendingActivations(t, srv, id); len(left) != 0 {
		t.Fatalf("pending activations = %+v, want none (the row is still claimed)", left)
	}
}

// FS-06.A15 (R26–R27) — a stopped wakeable recipient is resumed once for its
// claimed opportunity and receives exactly one activation turn. Repeated sweeps
// and a restart never repeat it, and new mail re-arms a later opportunity.
func TestStoppedMailActivationResumesOnceAndIsNeverReplayed(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchThenStop(t, srv, ts)

	insertMail(t, srv, id, "first", "second")
	srv.executePendingMailActivations(context.Background(), id)
	waitRunning(t, srv, id, true)
	waitPrompts(t, promptLog, 1)
	holdPrompts(t, srv, promptLog, 1)

	insertMail(t, srv, id, "third")
	srv.executePendingMailActivations(context.Background(), id)
	waitPrompts(t, promptLog, 2)
	holdPrompts(t, srv, promptLog, 2)
}

// FS-06.A15 — a launch that fails after the attempt boundary is not retried, and
// the durable mail survives for the human and for a later opportunity.
func TestFailedStoppedActivationIsNotRetriedAfterRestart(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	id := launchThenStop(t, srv, ts)
	srv.registry.Chat().SetCommand("/nonexistent/chuck-no-such-binary")

	insertMail(t, srv, id, "please pick this up")
	srv.executePendingMailActivations(context.Background(), id)
	waitRunning(t, srv, id, false)

	holdPrompts(t, srv, promptLog, 0)
	if left := pendingActivations(t, srv, id); len(left) != 0 {
		t.Fatalf("activations after an attempted failure = %+v, want none re-armed", left)
	}
	msgs, err := srv.stateStore.ListMessages(id, true, 0)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListMessages unread = %d, %v; want the mail retained", len(msgs), err)
	}
}
