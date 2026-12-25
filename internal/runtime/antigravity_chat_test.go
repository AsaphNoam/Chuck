package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
)

func newAntigravityChatFixture(t *testing.T, scenario string, proof AntigravityChatQualification, env ...string) (*ChatRuntime, LaunchSpec) {
	t.Helper()
	c, spec, _ := newAntigravityTest(t, env...)
	c.SetMessageOutcomeHandler(c.store.SetAttachmentDelivery)
	spec.Env = append(stripEnv(spec.Env, "FAKEACP_SCENARIO"), "FAKEACP_SCENARIO="+scenario,
		"FAKEACP_AGY_CHAT=1", "FAKEACP_CAPS=1", "FAKEACP_STEERING=1", "FAKEACP_IMAGE_INPUT=1")
	proof.Contract = "fake-acp-chat-v1"
	c.SetAntigravityChatQualifier(func(path string, _, _ []string) AntigravityChatQualification {
		if path == c.command {
			return proof
		}
		return AntigravityChatQualification{}
	})
	t.Cleanup(func() { _ = c.Stop(context.Background(), spec.Agent.AgentID) })
	return c, spec
}

func TestAntigravityChatSteerProofAndWithdrawal(t *testing.T) {
	for _, mode := range []string{"unqualified", "withdrawn", "reconnected"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			hold, steerLog, prompts := filepath.Join(dir, "hold"), filepath.Join(dir, "steer"), filepath.Join(dir, "prompts")
			c, spec := newAntigravityChatFixture(t, "hold_turn", AntigravityChatQualification{Steer: mode != "unqualified", InlineSkills: true},
				"FAKEACP_HOLD_FILE="+hold, "FAKEACP_STEER_LOG="+steerLog, "FAKEACP_PROMPT_LOG="+prompts,
				`FAKEACP_COMMANDS=[{"name":"fixture-skill","description":"Fixture skill"}]`)
			id := spec.Agent.AgentID
			if _, err := c.Start(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			if mode != "unqualified" {
				as, _ := c.lookup(id)
				if !as.steeringSupported() {
					t.Fatal("qualified, advertised Steer was unavailable")
				}
			}
			switch mode {
			case "withdrawn":
				ch, unsub, _ := c.Subscribe(id)
				defer unsub()
				if err := os.WriteFile(hold, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := c.SendPrompt(t.Context(), id, "withdraw fixture controls"); err != nil {
					t.Fatal(err)
				}
				drainTurn(t, ch)
				waitTurnSettled(t, c, id)
				if err := os.Remove(hold); err != nil {
					t.Fatal(err)
				}
				if snapshot, _, inline, err := c.CommandSnapshot(id); err != nil || len(snapshot) != 0 || inline {
					t.Fatalf("withdrawal left stale commands: %v %v %v", snapshot, inline, err)
				}
			case "reconnected":
				if err := c.Stop(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				spec.Generation = "g_reconnected"
				spec.Env = stripEnv(spec.Env, "FAKEACP_STEERING")
				if _, err := c.Resume(t.Context(), spec, "fake-sess-1"); err != nil {
					t.Fatal(err)
				}
			}
			n := len(promptTexts(t, prompts))
			if err := c.SendPrompt(t.Context(), id, "ordinary work"); err != nil {
				t.Fatal(err)
			}
			if held, err := c.SendMessageOrHold(t.Context(), id, Message{Text: "queued Send", RequestID: "queued-send"}); err != nil || !held {
				t.Fatalf("hold = %v %v", held, err)
			}
			if _, err := c.Steer(t.Context(), id, ""); !errors.Is(err, ErrSteeringUnsupported) {
				t.Fatalf("promote = %v", err)
			}
			if _, err := os.Stat(steerLog); !os.IsNotExist(err) {
				t.Fatalf("unavailable Steer reached the wire: %v", err)
			}
			queued, err := c.store.ChatQueue(id)
			if err != nil || len(queued) != 1 || queued[0].RequestID != "queued-send" {
				t.Fatalf("refusal changed queue ownership: %+v %v", queued, err)
			}
			if err := os.WriteFile(hold, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := waitForPrompts(t, prompts, n+2); got[n+1] != "queued Send" {
				t.Fatalf("queue did not deliver: %v", got)
			}
		})
	}
}

func TestAntigravityChatQualifiedSteerSettlesOneConsumption(t *testing.T) {
	for _, outcome := range []string{"promptRequired", "lost"} {
		t.Run(outcome, func(t *testing.T) {
			dir := t.TempDir()
			steer, prompts, hold, ack := filepath.Join(dir, "steer"), filepath.Join(dir, "prompts"), filepath.Join(dir, "hold"), filepath.Join(dir, "ack")
			env := []string{"FAKEACP_STEER_LOG=" + steer, "FAKEACP_PROMPT_LOG=" + prompts, "FAKEACP_HOLD_FILE=" + hold}
			if outcome == "lost" {
				env = append(env, "FAKEACP_STEER_ACK_FILE="+ack)
			} else {
				env = append(env, "FAKEACP_STEER_OUTCOME=promptRequired", "FAKEACP_PROMPT_END_FILE="+filepath.Join(dir, "ended"))
			}
			c, spec := newAntigravityChatFixture(t, "hold_turn", AntigravityChatQualification{Steer: true}, env...)
			id := spec.Agent.AgentID
			if _, err := c.Start(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			if err := c.SendPrompt(t.Context(), id, "original turn"); err != nil {
				t.Fatal(err)
			}
			// SendPrompt starts the wire call asynchronously. The fake must receive
			// it before the Steer handler can wait for that prompt's completion.
			if got := waitForPrompts(t, prompts, 1); got[0] != "original turn" {
				t.Fatalf("initial provider prompt = %v", got)
			}
			if held, err := c.SendMessageOrHold(t.Context(), id, Message{Text: "one correction", RequestID: "correction"}); err != nil || !held {
				t.Fatalf("held = %v %v", held, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() { _, err := c.Steer(ctx, id, ""); result <- err }()
			waitForPrompts(t, steer, 1)
			if outcome == "lost" {
				cancel()
				if err := <-result; !errors.Is(err, context.Canceled) {
					t.Fatalf("Steer with withheld acknowledgement = %v, want cancellation", err)
				}
				receipt, err := c.store.AttachmentReceipt(id, "correction")
				if err != nil || receipt.Delivery != "unknown" {
					t.Fatalf("uncertain receipt = %+v %v", receipt, err)
				}
				if err := os.WriteFile(ack, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := <-result; err != nil {
					t.Fatal(err)
				}
				waitForPrompts(t, prompts, 2)
			}
			if err := os.WriteFile(hold, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitForRuntimeStatus(t, c, id, "idle")
			got := promptTexts(t, prompts)
			if outcome == "lost" && len(got) != 1 || outcome == "promptRequired" && (len(got) != 2 || got[1] != "one correction") {
				t.Fatalf("%s provider prompt delivery = %v", outcome, got)
			}
		})
	}
}

func TestAntigravityChatAttachmentLimitsUseExecutingModel(t *testing.T) {
	c, spec := newAntigravityChatFixture(t, "stream_text", AntigravityChatQualification{Images: true, Files: true})
	home := t.TempDir()
	c.transcriptHome = home
	id := spec.Agent.AgentID
	if _, err := c.Start(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	put := func(name string, data []byte) attachment.Descriptor {
		t.Helper()
		file, err := attachment.New(home).Put(id, name, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	image := put("small.png", imageBytes(t))
	notes := put("notes.txt", []byte("ordinary local reference"))
	large := put("large.png", append(imageBytes(t), make([]byte, 1024)...))
	other := put("unsupported.pdf", []byte("%PDF-1.7\nfixture"))
	as, _ := c.lookup(id)
	if content, err := c.messageContent(as, Message{Attachments: []attachment.Descriptor{image}}); err != nil || len(content) != 1 || content[0]["type"] != "image" {
		t.Fatalf("qualified image = %v %v", content, err)
	}
	if content, err := c.messageContent(as, Message{Attachments: []attachment.Descriptor{notes}}); err != nil || len(content) != 2 || content[0]["type"] != "resource_link" {
		t.Fatalf("qualified file link = %v %v", content, err)
	}
	for _, file := range []attachment.Descriptor{large, other} {
		if _, err := c.SendMessageOrHold(t.Context(), id, Message{Attachments: []attachment.Descriptor{file}}); !attachmentInputRefused(err) {
			t.Fatalf("unadvertised MIME or size reached admission: %v", err)
		}
	}
	as.mu.Lock()
	as.updateAttachmentModelLocked("another-model")
	as.mu.Unlock()
	if _, err := c.SendMessageOrHold(t.Context(), id, Message{Attachments: []attachment.Descriptor{image}}); !attachmentInputRefused(err) {
		t.Fatalf("previous model's offer admitted image: %v", err)
	}
	if content, err := c.messageContent(as, Message{Attachments: []attachment.Descriptor{notes}}); err != nil ||
		len(content) != 2 || content[0]["type"] != "resource_link" || content[1]["type"] != "text" {
		t.Fatalf("ordinary fallback file reference = %v %v", content, err)
	}
}

func TestAntigravityChatFormAnswerAndCancel(t *testing.T) {
	for _, answer := range []bool{true, false} {
		name := "cancel"
		if answer {
			name = "answer"
		}
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "question-reply")
			c, spec := newAntigravityChatFixture(t, "question", AntigravityChatQualification{}, "FAKEACP_QUESTION_LOG="+log)
			h, err := c.Start(t.Context(), spec)
			if err != nil {
				t.Fatal(err)
			}
			ch, unsub, err := c.Subscribe(h.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			defer unsub()
			rig := questionRig{c: c, h: h, ch: ch, log: log}
			q := rig.ask(t)
			want := QuestionCancelled
			if answer {
				if _, err := c.AnswerQuestion(t.Context(), h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"b"`)}); err != nil {
					t.Fatal(err)
				}
				want = QuestionAnswered
			} else if cancelled, err := c.Cancel(t.Context(), h.AgentID); err != nil || !cancelled {
				t.Fatalf("cancel = %v %v", cancelled, err)
			}
			if resolution := rig.resolved(t); resolution.Outcome != want {
				t.Fatalf("resolution = %+v", resolution)
			}
			waitForEvent(t, ch, EvTurnEnd)
			if answer && rig.replies(t, 1)[0] != `{"error":null,"result":{"action":"accept","content":{"choice":"b"}}}` {
				t.Fatal("form answer did not reach the originating request")
			}
		})
	}
}

func TestAntigravityChatScopedActivityAndFileReport(t *testing.T) {
	c, spec := newAntigravityChatFixture(t, "subagent_flow", AntigravityChatQualification{FileReports: true},
		"FAKEACP_CHILD_PERMISSION=1", "FAKEACP_FILE_REPORT=1")
	h, err := c.Start(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	activity := activityIDFor("th_child_1")
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	if err := c.SendPrompt(t.Context(), h.AgentID, "collect fixture activity"); err != nil {
		t.Fatal(err)
	}
	var diff, childText, permitted, report bool
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-ch:
			if strings.Contains(string(event.Data), "orphan") || strings.Contains(string(event.Data), "child thinks") {
				t.Fatalf("a foreign session or ephemeral thought reached durable activity: %s", event.Data)
			}
			switch event.Type {
			case EvAssistantText:
				childText = childText || event.ActivityID == activity && strings.Contains(string(event.Data), "child says")
			case EvDiff:
				diff = event.ActivityID == activity && strings.Contains(string(event.Data), activity+"/tc_1")
			case EvPermissionRequest:
				var request PermissionRequestData
				_ = json.Unmarshal(event.Data, &request)
				if request.ToolCallID != activity+"/tc_1" || request.AutoApproved {
					t.Fatalf("child permission = %+v", request)
				}
				if err := c.Permission(t.Context(), h.AgentID, request.ToolCallID, "deny"); err != nil {
					t.Fatal(err)
				}
				permitted = true
			case EvFileReport:
				var files FileReportData
				_ = json.Unmarshal(event.Data, &files)
				if report || len(files.Paths) != 1 || files.Paths[0] != filepath.Join(spec.Cwd, "main.go") {
					t.Fatalf("unexpected file report: %+v", files)
				}
				report = true
			case EvTurnEnd:
				status, err := c.store.ReadStatus(h.AgentID)
				if !diff || !childText || !permitted || !report || err != nil || status.ContextPct < 0.219 || status.ContextPct > 0.221 {
					t.Fatalf("missing verified activity: diff %v child %v permission %v report %v context %v (%v)", diff, childText, permitted, report, status.ContextPct, err)
				}
				return
			}
		case <-deadline:
			t.Fatal("fixture turn did not settle")
		}
	}
}

func TestAntigravityChatFileReportWithdrawalBeforeWrite(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "provider-prompt.json")
	c, spec := newAntigravityChatFixture(t, "stream_text", AntigravityChatQualification{FileReports: true},
		"FAKEACP_PROMPT_DUMP="+dump)
	h, err := c.Start(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendPrompt(t.Context(), h.AgentID, "qualified input"); err != nil {
		t.Fatal(err)
	}
	drainTurn(t, events)
	waitTurnSettled(t, c, h.AgentID)
	wire, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	var initial struct {
		Meta struct {
			JetBrains struct {
				Air struct {
					Request struct {
						ID string `json:"requestId"`
					} `json:"agentFileChangeReportRequest"`
				} `json:"air"`
			} `json:"jetbrains"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(wire, &initial); err != nil || initial.Meta.JetBrains.Air.Request.ID == "" {
		t.Fatalf("qualified prompt did not request a report: %s (%v)", wire, err)
	}
	as.transport.writeSlot <- struct{}{}
	held := true
	defer func() {
		if held {
			<-as.transport.writeSlot
		}
	}()
	if err := c.SendPrompt(t.Context(), h.AgentID, "ordinary input"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		as.transport.mu.Lock()
		pending := len(as.transport.pending)
		as.transport.mu.Unlock()
		if pending == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prompt did not reach the pre-write barrier")
		}
	}
	offer, err := json.Marshal(map[string]string{"sessionId": h.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	c.onNotification(as, "_chuck/chatCapabilities", offer)
	late := json.RawMessage(fmt.Sprintf(`{"sessionId":%q,"update":{"sessionUpdate":"session_info_update","_meta":{"jetbrains":{"air":{"agentFileChangeReport":{"version":1,"requestId":%q,"status":"reported","paths":["previous.go"]}}}}}}`,
		h.SessionID, initial.Meta.JetBrains.Air.Request.ID))
	c.onNotification(as, "session/update", late)
	<-as.transport.writeSlot
	held = false
	for _, event := range drainTurn(t, events) {
		if event.Type == EvFileReport {
			t.Errorf("previous turn's report was accepted: %s", event.Data)
		}
	}
	wire, err = os.ReadFile(dump)
	if err != nil || !bytes.Contains(wire, []byte("ordinary input")) {
		t.Fatalf("ordinary prompt was lost: %s %v", wire, err)
	}
	if bytes.Contains(wire, []byte("agentFileChangeReportRequest")) {
		t.Fatalf("withdrawn file-report request reached the provider: %s", wire)
	}
}

type stopJournalWriter struct {
	*messageTestWriter
	fault            string
	terminalAppended bool
	settled          chan struct{}
}

func (w *stopJournalWriter) Append(event Event) error {
	var task BackgroundTaskData
	if event.Type != EvBackgroundTaskState || json.Unmarshal(event.Data, &task) != nil ||
		task.TaskID != "task_1" || task.State != "stopped" {
		return w.messageTestWriter.Append(event)
	}
	if w.fault == "append" {
		close(w.settled)
		return errors.New("fixture terminal append failure")
	}
	w.terminalAppended = true
	return w.messageTestWriter.Append(event)
}

func (w *stopJournalWriter) Sync() error {
	if w.terminalAppended {
		close(w.settled)
		w.terminalAppended = false
		if w.fault == "sync" {
			return errors.New("fixture terminal sync failure")
		}
	}
	return w.messageTestWriter.Sync()
}

func TestAntigravityChatStopRequiresDurableTerminal(t *testing.T) {
	for _, fault := range []string{"none", "append", "sync"} {
		t.Run(fault, func(t *testing.T) {
			home := t.TempDir()
			wire := filepath.Join(home, "stop.ndjson")
			c, spec := newAntigravityChatFixture(t, "task_flow", AntigravityChatQualification{Stop: true}, "FAKEACP_STOP_LOG="+wire)
			file, err := os.Create(filepath.Join(home, "fixture.ndjson"))
			if err != nil {
				t.Fatal(err)
			}
			writer := &stopJournalWriter{messageTestWriter: &messageTestWriter{file: file}, fault: fault, settled: make(chan struct{})}
			c.SetPersistence(home, func(string, string, *SessionMetaData) (TranscriptWriter, error) {
				return writer, nil
			}, &removalIndexer{})
			h, err := c.Start(t.Context(), spec)
			if err != nil {
				t.Fatal(err)
			}
			events, unsubscribe, err := c.Subscribe(h.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			defer unsubscribe()
			if err := c.SendPrompt(t.Context(), h.AgentID, "start fixture command"); err != nil {
				t.Fatal(err)
			}
			drainTurn(t, events)
			as, err := c.lookup(h.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			as.mu.Lock()
			before := as.openTasks
			as.mu.Unlock()
			if before == 0 {
				t.Fatal("fixture did not announce running work")
			}
			target := BackgroundTaskTarget{TaskID: "task_1", Generation: spec.Generation}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err = c.StopBackgroundTaskTarget(ctx, h.AgentID, target)
			select {
			case <-writer.settled:
			default:
				t.Fatal("Stop returned before attempting the required terminal append/sync")
			}
			wantRetry, terminals, running := ErrBackgroundTaskStopRefused, 0, before
			if fault == "none" {
				if err != nil {
					t.Fatalf("Stop with synced evidence: %v", err)
				}
				wantRetry, terminals, running = ErrUnknownBackgroundTask, 1, before-1
			} else if !errors.Is(err, ErrBackgroundTaskStopRefused) || ctx.Err() != nil {
				t.Fatalf("Stop after %s failure: %v (deadline: %v)", fault, err, ctx.Err())
			}
			if err := c.StopBackgroundTaskTarget(ctx, h.AgentID, target); !errors.Is(err, wantRetry) {
				t.Fatalf("Retry: %v, want %v", err, wantRetry)
			}
			raw, err := os.ReadFile(wire)
			if err != nil || bytes.Count(raw, []byte("\n")) != 1 {
				t.Fatalf("expected exactly one provider Stop: %s %v", raw, err)
			}
			as.mu.Lock()
			open := as.openTasks
			as.mu.Unlock()
			if open != running {
				t.Fatalf("running count = %d, want %d", open, running)
			}
			var published int
		drain:
			for {
				select {
				case event := <-events:
					var task BackgroundTaskData
					if event.Type == EvBackgroundTaskState && json.Unmarshal(event.Data, &task) == nil &&
						task.TaskID == target.TaskID && task.State == "stopped" {
						published++
					}
				default:
					break drain
				}
			}
			if published != terminals {
				t.Fatalf("published %d terminal events, want %d", published, terminals)
			}
		})
	}
}

func TestAntigravityChatStopBindsGenerationAndTarget(t *testing.T) {
	const taskFlowChild = "th_child_1"
	const childRunningTask = "th_child_1:tc_long"
	ctx := context.Background()
	dir := t.TempDir()
	wire, terminal := filepath.Join(dir, "stop.ndjson"), filepath.Join(dir, "terminal")
	c, spec := newAntigravityChatFixture(t, "task_flow", AntigravityChatQualification{Stop: true},
		"FAKEACP_STOP_LOG="+wire, "FAKEACP_STOP_TERMINAL_GATE="+terminal,
		"FAKEACP_TASK_NON_STOPPABLE=1", "FAKEACP_CHILD_TASK=running")
	run := func(resume bool) string {
		t.Helper()
		if !resume {
			if _, err := c.Start(ctx, spec); err != nil {
				t.Fatal(err)
			}
		} else if _, err := c.Resume(ctx, spec, "fake-sess-1"); err != nil {
			t.Fatal(err)
		}
		ch, unsub, err := c.Subscribe(spec.Agent.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		defer unsub()
		if err := c.SendPrompt(ctx, spec.Agent.AgentID, "serve"); err != nil {
			t.Fatal(err)
		}
		for _, event := range drainTurn(t, ch) {
			if event.Type == EvBackgroundTaskState && event.ActivityID == activityIDFor(taskFlowChild) {
				var task BackgroundTaskData
				_ = json.Unmarshal(event.Data, &task)
				if task.State == "running" && strings.HasSuffix(task.TaskID, childRunningTask) {
					return task.Generation
				}
			}
		}
		t.Fatal("missing live child task")
		return ""
	}
	old := run(false)
	if err := c.Stop(ctx, spec.Agent.AgentID); err != nil {
		t.Fatal(err)
	}
	spec.Generation = "g_replacement"
	current := run(true)
	child := activityIDFor(taskFlowChild)
	childTask := child + "/" + childRunningTask
	for _, target := range []BackgroundTaskTarget{
		{TaskID: childTask, ActivityID: child, Generation: old},
		{TaskID: childTask, ActivityID: child},
		{TaskID: childTask, Generation: current},
		{TaskID: child + "/task_1", ActivityID: child, Generation: current},
		{TaskID: "task_1", Generation: current},
		{TaskID: "unknown", Generation: current},
	} {
		if err := c.StopBackgroundTaskTarget(ctx, spec.Agent.AgentID, target); !errors.Is(err, ErrUnknownBackgroundTask) {
			t.Errorf("ineligible target %+v = %v", target, err)
		}
	}
	if _, err := os.Stat(wire); !os.IsNotExist(err) {
		t.Fatalf("ineligible Stop reached the wire: %v", err)
	}
	target := BackgroundTaskTarget{TaskID: childTask, ActivityID: child, Generation: current}
	settled := make(chan error, 1)
	go func() { settled <- c.StopBackgroundTaskTarget(ctx, spec.Agent.AgentID, target) }()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if raw, err := os.ReadFile(wire); err == nil && len(raw) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Stop never reached the wire")
		}
	}
	select {
	case err := <-settled:
		t.Fatalf("Stop settled without terminal evidence: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if err := os.WriteFile(terminal, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-settled; err != nil {
		t.Fatal(err)
	}
	if err := c.StopBackgroundTaskTarget(ctx, spec.Agent.AgentID, target); !errors.Is(err, ErrUnknownBackgroundTask) {
		t.Fatalf("terminal Stop = %v", err)
	}
	raw, err := os.ReadFile(wire)
	if err != nil || strings.TrimSpace(string(raw)) != `{"asyncTaskId":"th_child_1:tc_long","sessionId":"fake-sess-1"}` {
		t.Fatalf("Stop wire = %q, %v", raw, err)
	}
}

func TestAntigravityChatStopRefusalAndMissingEvidenceStayRetryable(t *testing.T) {
	for _, behavior := range []string{"unqualified", "refuse", "no-evidence"} {
		t.Run(behavior, func(t *testing.T) {
			wire := filepath.Join(t.TempDir(), "stop.ndjson")
			c, spec := newAntigravityChatFixture(t, "task_flow", AntigravityChatQualification{Stop: behavior != "unqualified"},
				"FAKEACP_TASK_STOP="+behavior, "FAKEACP_STOP_LOG="+wire)
			id := spec.Agent.AgentID
			if _, err := c.Start(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			ch, unsub, _ := c.Subscribe(id)
			defer unsub()
			if err := c.SendPrompt(t.Context(), id, "serve"); err != nil {
				t.Fatal(err)
			}
			if events := drainTurn(t, ch); len(taskStates(events)) == 0 {
				t.Fatal("the independent inbound activity advertisement did not publish tasks")
			}
			want := ErrBackgroundTaskStopRefused
			if behavior == "unqualified" {
				want = ErrBackgroundTaskControlUnavailable
			}
			for range 2 {
				ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
				err := c.StopBackgroundTaskTarget(ctx, id, BackgroundTaskTarget{TaskID: "task_1", Generation: spec.Generation})
				cancel()
				if !errors.Is(err, want) {
					t.Fatalf("Stop = %v", err)
				}
			}
			raw, err := os.ReadFile(wire)
			if behavior == "unqualified" && os.IsNotExist(err) {
				return
			}
			if err != nil || strings.Count(string(raw), "\n") != 2 {
				t.Fatalf("Stop was not retried on the same running task: %q, %v", raw, err)
			}
		})
	}
}
