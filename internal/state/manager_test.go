package state

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

type capturePublisher struct {
	updates []AgentStateUpdate
}

func (p *capturePublisher) PublishStateUpdate(update AgentStateUpdate) {
	p.updates = append(p.updates, update)
}

func withFixedNow(t *testing.T, now time.Time) {
	t.Helper()
	original := timeNow
	timeNow = func() time.Time { return now.UTC() }
	t.Cleanup(func() { timeNow = original })
}

func TestManagerRecomputesEffectiveAgentState(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-06-22T10:01:00Z"))
	st, _ := newTestStore(t)
	pub := &capturePublisher{}
	mgr := NewManager(st, pub)

	created := mustTime(t, "2026-06-22T10:00:00Z")
	started := mustTime(t, "2026-06-22T10:00:01Z")
	busy := mustTime(t, "2026-06-22T10:00:05Z")
	agent := testAgent("a_8f3c12", created)
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 48213, SessionID: "claude-sess-xyz",
		Interface: "chat", StartedAt: started,
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	if err := st.WriteStatus(Status{
		AgentID: agent.AgentID, State: "busy", Detail: "Editing src/auth.ts",
		LastTrace: "PostToolUse: Edit", BusySince: &busy, ContextPct: 0.42,
	}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}

	update, err := mgr.Touch(agent.AgentID)
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}
	want := AgentStateUpdate{AgentState: AgentState{
		AgentID: agent.AgentID, Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "auth-migration",
		CreatedAt: formatTime(created), Running: true, PID: 48213, SessionID: "claude-sess-xyz",
		StartedAt: formatTime(started), State: "busy", Detail: "Editing src/auth.ts",
		LastTrace: "PostToolUse: Edit", BusySince: formatTime(busy), ContextPct: 0.42,
		UpdatedAt:              mustTime(t, "2026-06-22T10:01:00Z").UnixMilli(),
		StateSince:             mustTime(t, "2026-06-22T10:01:00Z").UnixMilli(),
		Clone:                  CloneAffordance{Reason: CloneReasonForkUnknown},
		Edit:                   CloneAffordance{Reason: EditReasonBusy},
		AttachmentCapabilities: &AttachmentCapabilities{Files: true, MaxFiles: 10, MaxFileBytes: 10 << 20, MaxTotalBytes: 25 << 20, MaxPixels: 40_000_000},
	}}
	if !reflect.DeepEqual(update, want) {
		t.Fatalf("update = %+v, want %+v", update, want)
	}
	if len(pub.updates) != 1 || !reflect.DeepEqual(pub.updates[0], want) {
		t.Fatalf("published = %+v, want one %+v", pub.updates, want)
	}
}

func TestManagerIncludesUnreadMessageCount(t *testing.T) {
	st, _ := newTestStore(t)
	pub := &capturePublisher{}
	mgr := NewManager(st, pub)
	agent := testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))
	sender := testAgent("a_sender", mustTime(t, "2026-06-22T10:00:00Z"))
	for _, a := range []Agent{agent, sender} {
		if err := st.WriteAgent(a); err != nil {
			t.Fatalf("WriteAgent: %v", err)
		}
	}
	if _, err := st.InsertMessage(Message{
		FromAgent: sender.AgentID, FromAddress: "implementer@my-app", FromName: sender.Name,
		ToAgent: agent.AgentID, Body: "hello",
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	update, err := mgr.Touch(agent.AgentID)
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if update.UnreadMessages != 1 {
		t.Fatalf("UnreadMessages = %d, want 1", update.UnreadMessages)
	}
}

func TestManagerRecomputeRunningFalseAndRemovalTombstone(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-06-22T10:01:00Z"))
	st, _ := newTestStore(t)
	pub := &capturePublisher{}
	mgr := NewManager(st, pub)

	agent := testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 1, SessionID: "s", Interface: "chat",
		StartedAt: mustTime(t, "2026-06-22T10:00:01Z"),
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	if _, err := mgr.Touch(agent.AgentID); err != nil {
		t.Fatalf("initial Touch: %v", err)
	}
	if err := st.DeleteRunning(agent.AgentID); err != nil {
		t.Fatalf("DeleteRunning: %v", err)
	}
	stopped, err := mgr.Touch(agent.AgentID)
	if err != nil {
		t.Fatalf("Touch after DeleteRunning: %v", err)
	}
	if stopped.Running {
		t.Fatalf("Running = true after DeleteRunning, want false")
	}
	if stopped.State != "unknown" {
		t.Fatalf("State = %q, want unknown without status row", stopped.State)
	}

	if err := st.DeleteAgent(agent.AgentID); err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}
	tombstone, err := mgr.Touch(agent.AgentID)
	if err != nil {
		t.Fatalf("Touch after DeleteAgent: %v", err)
	}
	if !tombstone.Removed || tombstone.AgentID != agent.AgentID {
		t.Fatalf("tombstone = %+v, want removed %s", tombstone, agent.AgentID)
	}
	if !pub.updates[len(pub.updates)-1].Removed {
		t.Fatalf("last published update = %+v, want removed tombstone", pub.updates[len(pub.updates)-1])
	}
}

func TestManagerStartPublishesExistingAgents(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-06-22T10:01:00Z"))
	st, _ := newTestStore(t)
	pub := &capturePublisher{}
	mgr := NewManager(st, pub)

	if err := st.WriteAgent(testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))); err != nil {
		t.Fatalf("WriteAgent first: %v", err)
	}
	if err := st.WriteAgent(testAgent("a_123abc", mustTime(t, "2026-06-22T10:00:01Z"))); err != nil {
		t.Fatalf("WriteAgent second: %v", err)
	}

	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(pub.updates) != 2 {
		t.Fatalf("published %d updates, want 2: %+v", len(pub.updates), pub.updates)
	}
	if pub.updates[0].AgentID != "a_8f3c12" || pub.updates[1].AgentID != "a_123abc" {
		t.Fatalf("published order = %+v, want created_at order", pub.updates)
	}
}

// TestContextCountsPersistProjectAndClear covers TS-02.R39 and TS-03.R50: the
// exact pair round-trips with the percentage, projects into AgentState JSON
// only when known, survives a hook without context, and is cleared by a newer
// percentage-only hook report.
func TestContextCountsPersistProjectAndClear(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-06-22T10:01:00Z"))
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})
	agent := testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 48213, SessionID: "sess", Interface: "chat",
		HookToken: "tok_live", StartedAt: mustTime(t, "2026-06-22T10:00:01Z"),
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}

	projected := func() map[string]any {
		t.Helper()
		update, err := mgr.Touch(agent.AgentID)
		if err != nil {
			t.Fatalf("Touch: %v", err)
		}
		raw, err := json.Marshal(update)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return out
	}

	// No pair: both keys are absent, not zero.
	if err := st.WriteStatus(Status{AgentID: agent.AgentID, State: "idle", ContextPct: 0.06}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	if got := projected(); got["context_used"] != nil || got["context_size"] != nil || got["context_pct"] != 0.06 {
		t.Fatalf("percentage-only projection = %v", got)
	}

	// Known pair, including a zero count, round-trips and projects together.
	status := Status{AgentID: agent.AgentID, State: "idle", ContextPct: 0,
		ContextCounts: &ContextCounts{ContextUsed: 0, ContextSize: 200000}, UpdatedAt: 1}
	if err := st.WriteStatus(status); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	if got, err := st.ReadStatus(agent.AgentID); err != nil || !reflect.DeepEqual(got, status) {
		t.Fatalf("ReadStatus = %+v err %v, want %+v", got, err, status)
	}
	if got := projected(); got["context_used"] != 0.0 || got["context_size"] != 200000.0 {
		t.Fatalf("pair projection = %v", got)
	}

	// A hook without a context field preserves the pair.
	if _, err := mgr.ApplyHook("tok_live", HookPayload{AgentID: agent.AgentID, Event: "status", State: "busy"}); err != nil {
		t.Fatalf("ApplyHook: %v", err)
	}
	if got, _ := st.ReadStatus(agent.AgentID); got.ContextCounts == nil || got.ContextCounts.ContextSize != 200000 {
		t.Fatalf("pair after context-free hook = %+v, want preserved", got.ContextCounts)
	}

	// A newer percentage-only report makes the pair unknown.
	pct := 0.5
	if _, err := mgr.ApplyHook("tok_live", HookPayload{AgentID: agent.AgentID, Event: "status", State: "busy", ContextPct: &pct}); err != nil {
		t.Fatalf("ApplyHook pct: %v", err)
	}
	if got, _ := st.ReadStatus(agent.AgentID); got.ContextCounts != nil || got.ContextPct != 0.5 {
		t.Fatalf("status after pct-only hook = %+v, want pct 0.5 and no pair", got)
	}
}

// TestBackgroundRunningProjectsOnlyWhileRunning covers TS-02.R59: the count
// round-trips with the status row and projects only with a running row, so a
// stopped or archived agent reads none whatever the stale column holds.
func TestBackgroundRunningProjectsOnlyWhileRunning(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-06-22T10:01:00Z"))
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})
	agent := testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 48213, SessionID: "sess", Interface: "chat",
		HookToken: "tok_live", StartedAt: mustTime(t, "2026-06-22T10:00:01Z"),
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	status := Status{AgentID: agent.AgentID, State: "idle", BackgroundRunning: 2, UpdatedAt: 1}
	if err := st.WriteStatus(status); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	if got, err := st.ReadStatus(agent.AgentID); err != nil || !reflect.DeepEqual(got, status) {
		t.Fatalf("ReadStatus = %+v err %v, want %+v", got, err, status)
	}
	projected := func() int {
		t.Helper()
		update, err := mgr.Touch(agent.AgentID)
		if err != nil {
			t.Fatalf("Touch: %v", err)
		}
		return update.BackgroundRunning
	}
	if got := projected(); got != 2 {
		t.Fatalf("running projection = %d, want 2", got)
	}
	if err := st.DeleteRunning(agent.AgentID); err != nil {
		t.Fatalf("DeleteRunning: %v", err)
	}
	if got := projected(); got != 0 {
		t.Fatalf("stopped projection = %d, want 0", got)
	}
	if err := st.SetAgentsArchived([]string{agent.AgentID}, true); err != nil {
		t.Fatalf("SetAgentsArchived: %v", err)
	}
	if got := projected(); got != 0 {
		t.Fatalf("archived projection = %d, want 0", got)
	}
}

func TestManagerApplyHookStatusAndStopped(t *testing.T) {
	now := mustTime(t, "2026-06-22T10:01:00Z")
	withFixedNow(t, now)
	st, _ := newTestStore(t)
	pub := &capturePublisher{}
	mgr := NewManager(st, pub)

	agent := testAgent("a_8f3c12", mustTime(t, "2026-06-22T10:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 48213, SessionID: "claude-sess-xyz",
		Interface: "chat", HookToken: "tok_live",
		StartedAt: mustTime(t, "2026-06-22T10:00:01Z"),
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	pct := 0.42
	update, err := mgr.ApplyHook("tok_live", HookPayload{
		AgentID: agent.AgentID, Event: "status", State: "busy",
		Detail: "Editing src/auth.ts", LastTrace: "PostToolUse: Edit", ContextPct: &pct,
	})
	if err != nil {
		t.Fatalf("ApplyHook status: %v", err)
	}
	if update.State != "busy" || update.Detail != "Editing src/auth.ts" || update.ContextPct != 0.42 {
		t.Fatalf("status update = %+v", update)
	}
	if update.BusySince != formatTime(now) {
		t.Fatalf("BusySince = %q, want %q", update.BusySince, formatTime(now))
	}

	status, err := st.ReadStatus(agent.AgentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.UpdatedAt != now.UnixMilli() {
		t.Fatalf("status.UpdatedAt = %d, want %d", status.UpdatedAt, now.UnixMilli())
	}

	stopped, err := mgr.ApplyHook("tok_live", HookPayload{AgentID: agent.AgentID, Event: "stopped"})
	if err != nil {
		t.Fatalf("ApplyHook stopped: %v", err)
	}
	if stopped.Running {
		t.Fatalf("stopped update Running = true")
	}
	if _, err := st.ReadRunning(agent.AgentID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReadRunning after stopped err = %v, want ErrNotFound", err)
	}
	if len(pub.updates) != 2 {
		t.Fatalf("published updates = %d, want 2", len(pub.updates))
	}
}

// Regression (review fix): a terminal agent's UserPromptSubmit hook must reset the
// messaging turn budget. Without it the terminal agent rides the implicit
// t_000000000000 row forever and locks out with message_budget_exceeded after
// MessageBudgetPerTurn lifetime actions (chat resets in the runtime; terminal had
// no turn boundary that reset it).
func TestManagerTerminalUserPromptResetsBudget(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-07-01T10:00:00Z"))
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})

	created := mustTime(t, "2026-07-01T09:00:00Z")
	agent := testAgent("a_term01", created)
	agent.Interface = "terminal"
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := st.WriteRunning(RunningEntry{
		AgentID: agent.AgentID, PID: 4242, SessionID: "sess", Interface: "terminal",
		Driver: "xterm", TTY: "/dev/ttys001", HookToken: "tok_term", StartedAt: created,
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}

	const limit = 15
	consume := func() bool {
		_, breached, err := st.ConsumeTurnBudget(agent.AgentID, 0, 1, limit)
		if err != nil {
			t.Fatalf("ConsumeTurnBudget: %v", err)
		}
		return breached
	}
	promptSubmit := func(turn int) {
		if _, err := mgr.ApplyHook("tok_term", HookPayload{
			AgentID: agent.AgentID, Event: "UserPromptSubmit", State: "busy",
		}); err != nil {
			t.Fatalf("ApplyHook UserPromptSubmit (turn %d): %v", turn, err)
		}
	}

	// Turn 1: exhaust the per-turn budget.
	promptSubmit(1)
	for i := 0; i < limit; i++ {
		if consume() {
			t.Fatalf("consume %d breached before the limit", i+1)
		}
	}
	if !consume() {
		t.Fatalf("action %d should breach the per-turn budget", limit+1)
	}

	// Turn 2: the new turn boundary must reset the budget so sending resumes.
	promptSubmit(2)
	if consume() {
		t.Fatalf("first action of the new terminal turn should not be blocked")
	}
}

// TS-02.R54 (ASRB-1): the token-bound SessionStart makes the native ID durable;
// a later empty ID or an empty running row never erases it.
func TestSessionStartPersistsNativeIDAndTeardownRetainsIt(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-10-19T10:00:00Z"))
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})
	agent := testAgent("a_term", mustTime(t, "2026-10-19T09:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at)
VALUES ('a_term', 'T', 'r', 'p', 'b', 'm', 'terminal', '/tmp', '', '2026-10-19T09:00:00Z', '2026-10-19T09:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	saved := func() string {
		snap, err := st.ReadSession("a_term")
		if err != nil {
			t.Fatal(err)
		}
		return snap.LastSessionID
	}
	if err := st.WriteRunning(RunningEntry{AgentID: "a_term", PID: 1, Interface: "terminal", HookToken: "tok", StartedAt: timeNow()}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ApplyHook("tok", HookPayload{AgentID: "a_term", Event: "SessionStart", State: "idle", SessionID: "native-1"}); err != nil {
		t.Fatal(err)
	}
	if got := saved(); got != "native-1" {
		t.Fatalf("after SessionStart saved = %q, want native-1", got)
	}
	if _, err := mgr.ApplyHook("tok", HookPayload{AgentID: "a_term", Event: "SessionStart", State: "idle"}); err != nil {
		t.Fatal(err)
	}
	if got := saved(); got != "native-1" {
		t.Fatalf("empty SessionStart replaced saved id with %q", got)
	}
	if _, err := mgr.ApplyHook("wrong", HookPayload{AgentID: "a_term", Event: "SessionStart", State: "idle", SessionID: "spoof"}); !errors.Is(err, ErrTokenMismatch) {
		t.Fatalf("stale token = %v, want mismatch", err)
	}

	// A running row that never learned an ID is deleted without erasing it.
	if err := st.WriteRunning(RunningEntry{AgentID: "a_term", PID: 1, Interface: "terminal", HookToken: "tok2", StartedAt: timeNow()}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRunningRetainingSession("a_term", ""); err != nil {
		t.Fatal(err)
	}
	if got := saved(); got != "native-1" {
		t.Fatalf("empty running row erased saved id: %q", got)
	}
	if _, err := st.ReadRunning("a_term"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("running row kept: %v", err)
	}
}

// TestManagerProjectsSubscriptionQuotaForStoppedAgents: the scope snapshot is
// projected whether or not the agent runs, serialized under the TS-03.R85 shape
// with no scope or routing member.
func TestManagerProjectsSubscriptionQuotaForStoppedAgents(t *testing.T) {
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})
	agent := testAgent("a_stopped", mustTime(t, "2026-06-22T10:00:00Z"))
	if err := st.WriteAgent(agent); err != nil {
		t.Fatal(err)
	}
	pct := 42.0
	mgr.SetSubscriptionQuotaProvider(func(agentID, backend string) *SubscriptionQuota {
		if agentID != agent.AgentID || backend != agent.Backend {
			t.Fatalf("provider asked for %s/%s", agentID, backend)
		}
		return &SubscriptionQuota{Provider: "claude", Availability: "partial",
			Windows: SubscriptionQuotaWindows{FiveHour: SubscriptionQuotaWindow{UsedPercent: &pct}}}
	})
	update, err := mgr.Touch(agent.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(update)
	var body struct {
		Running bool                       `json:"running"`
		Quota   map[string]json.RawMessage `json:"subscription_quota"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.Running || string(body.Quota["windows"]) != `{"five_hour":{"used_percent":42},"weekly":{}}` {
		t.Fatalf("stopped agent projection = %s", raw)
	}
	for key := range body.Quota {
		if key != "provider" && key != "availability" && key != "windows" {
			t.Fatalf("unexpected subscription_quota member %q", key)
		}
	}
}

// EDIT-EDGE-2 (TS-01.R51): a preparing Edit candidate's SessionStart writes
// neither its session nor its status over the source's.
func TestSessionStartDuringPreparingEditChangesNothing(t *testing.T) {
	withFixedNow(t, mustTime(t, "2026-11-20T10:00:00Z"))
	st, _ := newTestStore(t)
	mgr := NewManager(st, &capturePublisher{})
	if err := st.WriteAgent(testAgent("a_edit", mustTime(t, "2026-11-20T09:00:00Z"))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, last_session_id, created_at, updated_at)
VALUES ('a_edit', 'E', 'r', 'p', 'b', 'm', 'chat', '/tmp', '', 'source', '2026-11-20T09:00:00Z', '2026-11-20T09:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteStatus(Status{AgentID: "a_edit", State: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteRunning(RunningEntry{AgentID: "a_edit", PID: 1, Interface: "chat", HookToken: "tok", StartedAt: timeNow()}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateEdit(EditTransition{AgentID: "a_edit", RequestID: "edit-1", PayloadHash: "h", MessageJSON: "{}", MessageSeq: 1}); err != nil {
		t.Fatal(err)
	}
	hook := HookPayload{AgentID: "a_edit", Event: "SessionStart", State: "idle", SessionID: "candidate"}
	if _, err := mgr.ApplyHook("tok", hook); err != nil {
		t.Fatal(err)
	}
	snap, _ := st.ReadSession("a_edit")
	status, _ := st.ReadStatus("a_edit")
	if snap.LastSessionID != "source" || status.State != "stopped" {
		t.Fatalf("preparing edit: session %q status %q", snap.LastSessionID, status.State)
	}
	if err := st.AbortEdit("a_edit", "edit-1", "aborted"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ApplyHook("tok", hook); err != nil {
		t.Fatal(err)
	}
	snap, _ = st.ReadSession("a_edit")
	status, _ = st.ReadStatus("a_edit")
	if snap.LastSessionID != "candidate" || status.State != "idle" {
		t.Fatalf("after abort: session %q status %q", snap.LastSessionID, status.State)
	}
}
