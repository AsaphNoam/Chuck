package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const inputSnapshot = `{"version":2,"title":"x","orchestrator_role":"impl","inputs":[],"stages":[{"id":"stage","title":"Stage","objective":"work","inputs":[],"outputs":[]}]}`

func TestMissedAssignmentInputConsumedBeforeRestart(t *testing.T) {
	s, ts, log := activationTestServer(t)
	t.Setenv("FAKEACP_SCENARIO", "hold_turn")
	t.Setenv("FAKEACP_HOLD_FILE", filepath.Join(t.TempDir(), "hold"))
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	task := newAgentTask(t, s, id, "active")
	if _, err := s.stateStore.DB().Exec("UPDATE tasks SET state='running', assigned_agent_id=? WHERE task_id=?", id, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.BindAssignmentInput(state.AttachmentReceipt{AgentID: id, RequestID: "missed", PayloadHash: "hash", Action: "prompt", MessageJSON: `{"text":"missed input"}`}, task.TaskID); err != nil {
		t.Fatal(err)
	}
	ch, unsubscribe, err := s.registry.Chat().Subscribe(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	s.continueQueuedInput()
	waitPrompts(t, log, 1)
	waitFor(t, func() bool {
		select {
		case event := <-ch:
			return event.Type == runtime.EvAssistantText
		default:
			return false
		}
	})
	dir := t.TempDir()
	if _, err := s.stateStore.DB().Exec("VACUUM INTO ?", filepath.Join(dir, "state.db")); err != nil {
		t.Fatal(err)
	}
	restarted, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := restarted.ReleaseRestartedAttachments(); err != nil {
		t.Fatal(err)
	}
	rec, err := restarted.AttachmentReceipt(id, "missed")
	if err != nil || rec.Delivery != "submitted" {
		t.Fatalf("answered input after restart: %+v %v", rec, err)
	}
}

// TS-09.R69, TS-10.R29 — input accepted for a starting assignment stays bound
// to it when that start fails and the same assignment retries.
func TestQueuedInputSurvivesStartRetry(t *testing.T) {
	srv := testServer(t, true)
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "a_old", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	task := createPipelineSnapshotTask(t, srv, "pr_retry_input", "tk_retry_input", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='starting', assigned_agent_id='a_old', start_attempt_id='attempt', started_at=created_at WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := srv.stateStore.QueueAssignmentInput(state.AttachmentReceipt{AgentID: "a_old", RequestID: "retry-input", PayloadHash: "hash", Action: "prompt", MessageJSON: `{"text":"critical correction"}`}); err != nil || !ok {
		t.Fatalf("queue = %v %v", ok, err)
	}
	if _, ok, err := srv.stateStore.FailTaskStart(task.TaskID, "attempt", "temporary start failure"); err != nil || !ok {
		t.Fatalf("fail start = %v %v", ok, err)
	}
	if _, _, err := srv.stateStore.QueuedInputWork(); err != nil {
		t.Fatal(err)
	}
	if rec, err := srv.stateStore.AttachmentReceipt("a_old", "retry-input"); err != nil || rec.Delivery != "prepared" || rec.AssignmentTaskID != task.TaskID {
		t.Fatalf("receipt after start retry = %+v %v, want it still bound to the retrying assignment", rec, err)
	}
	// The retained input stays inspectable after navigation or restart,
	// apart from the transcript (TS-09.R71).
	rec := doJSON(t, srv.routes(), "GET", "/api/sessions/a_old/prompt", ``)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued":[{`) || !strings.Contains(rec.Body.String(), "critical correction") || !strings.Contains(rec.Body.String(), task.TaskID) {
		t.Fatalf("held prompt read = %d %s, want the queued correction", rec.Code, rec.Body.String())
	}
}

// TS-09.R69/R70 — a reply queued for a parked owner moves
// to the automatic replacement's assignment, and its new owner gets its own
// copy of the bytes when the message is delivered; it is never declared
// submitted without them.
func TestQueuedAttachmentFollowsReplacementOwner(t *testing.T) {
	srv := testServer(t, true)
	for _, id := range []string{"a_old", "a_new"} {
		if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat"}); err != nil {
			t.Fatal(err)
		}
	}
	store := attachment.New(srv.configStore.Home())
	descriptor, err := store.Put("a_old", "evidence.txt", strings.NewReader("required evidence"))
	if err != nil {
		t.Fatal(err)
	}
	message, _ := json.Marshal(runtime.Message{Text: "Use the attached evidence", Attachments: []attachment.Descriptor{descriptor}})
	task := createPipelineSnapshotTask(t, srv, "pr_attach", "tk_attach", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id='a_old', started_at=created_at WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BindPipelineStageTaskStandingAgent(task.TaskID, "a_old"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := srv.stateStore.QueueAssignmentInput(state.AttachmentReceipt{AgentID: "a_old", RequestID: "reply-with-attachment", PayloadHash: "hash", Action: "prompt", MessageJSON: string(message)}); err != nil || !ok {
		t.Fatalf("queue = %v %v", ok, err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='dependency_failed' WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	task, _ = srv.stateStore.ReadTask(task.TaskID)
	srv.recoverParkedStageTask(task)
	successor, err := srv.stateStore.LatestPipelineStageTask("pr_attach")
	if err != nil || successor.TaskID == task.TaskID {
		t.Fatalf("replacement = %+v %v", successor, err)
	}
	if rec, err := srv.stateStore.AttachmentReceipt("a_old", "reply-with-attachment"); err != nil || rec.Delivery != "prepared" || rec.AssignmentTaskID != successor.TaskID {
		t.Fatalf("receipt after replacement = %+v %v, want it pending for the successor", rec, err)
	}
	// The successor's new owner is executing: the queued message is claimed
	// for it, moved to its conversation, and its attachment cloned there.
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='running', assigned_agent_id='a_new' WHERE task_id=?`, successor.TaskID); err != nil {
		t.Fatal(err)
	}
	_, executing, err := srv.stateStore.QueuedInputWork()
	if err != nil || len(executing) != 1 || executing[0].AgentID != "a_new" || executing[0].SourceAgentID != "a_old" {
		t.Fatalf("executing input = %+v %v", executing, err)
	}
	rec, ok, err := srv.stateStore.ClaimQueuedInputForTurn("a_old", "reply-with-attachment")
	if err != nil || !ok || rec.AgentID != "a_new" || rec.SourceAgentID != "a_old" {
		t.Fatalf("claim = %+v %v %v", rec, ok, err)
	}
	var msg runtime.Message
	if err := json.Unmarshal([]byte(rec.MessageJSON), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Text != "Use the attached evidence" {
		t.Fatalf("replacement lost the text: %+v", msg)
	}
	if err := runtime.CloneQueuedAttachments(srv.configStore.Home(), rec, msg); err != nil {
		t.Fatal(err)
	}
	if f, _, err := store.Open("a_new", descriptor.ID); err != nil {
		t.Fatalf("new owner cannot open the attachment: %v", err)
	} else {
		f.Close()
	}
	if moved, err := srv.stateStore.AttachmentReceipt("a_new", "reply-with-attachment"); err != nil || moved.Delivery != "prepared" {
		t.Fatalf("moved receipt = %+v %v", moved, err)
	}
}

// FS-14.R99, TS-09.R69 — answering a paused run's question in its owner's
// conversation continues the same run on a new visit, as the run page does.
func TestConversationAnswerContinuesQuestionPause(t *testing.T) {
	for _, route := range []string{"prompt", "annotations"} {
		t.Run(route, func(t *testing.T) {
			srv, ts, promptLog := activationTestServer(t)
			// The fake owner ends its turn without reporting. Exercise answer
			// delivery here and leave owner-stall recovery to its own tests.
			srv.ownerStallNudgeOff = true
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			task := createQuestionPause(t, srv, id)
			answer := "Use SQLite"
			var command any
			var assetID string
			if route == "annotations" {
				command = runtime.AnnotationData{CommandID: "question-answer", Annotations: []runtime.Annotation{{Seq: 1, Excerpt: "database", Instruction: "Use SQLite"}}, Target: runtime.AnnotationTarget{Kind: "self"}}
			} else {
				asset, err := attachment.New(srv.configStore.Home()).Put(id, "evidence.txt", strings.NewReader("test evidence"))
				if err != nil {
					t.Fatal(err)
				}
				assetID = asset.ID
				answer += strings.Repeat(" scope", 1000)
				command = map[string]any{"text": answer, "request_id": "question-answer", "attachment_ids": []string{assetID}}
			}
			var logs bytes.Buffer
			var logMu sync.Mutex
			srv.log = slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil))
			url := ts.URL + "/api/sessions/" + id + "/" + route
			resp, body := post(t, url, command)
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("answer = %d %s", resp.StatusCode, body)
			}
			run, _ := srv.stateStore.ReadPipelineRun("pr_question")
			visit, _ := srv.stateStore.LatestPipelineStageTask("pr_question")
			next, _ := srv.stateStore.ReadTask(visit.TaskID)
			if run.State == "paused" || visit.TaskID == task.TaskID || !strings.Contains(next.Instruction, "Postgres or SQLite?") || strings.Contains(next.Instruction, "Use SQLite") {
				t.Fatalf("conversation answer did not continue the run: run=%s visit=%s", run.State, visit.TaskID)
			}
			// TS-02.R55: the accepting visit is traceable from logs without the words.
			logMu.Lock()
			logged := logs.String()
			logMu.Unlock()
			for _, want := range []string{"conversation input continued paused run", "question-answer", "run=pr_question", "visit=" + visit.TaskID, "surface=chat"} {
				if !strings.Contains(logged, want) {
					t.Fatalf("input transition log lacks %q:\n%s", want, logged)
				}
			}
			if strings.Contains(logged, "SQLite") {
				t.Fatalf("input transition log carries message text:\n%s", logged)
			}
			// A network replay returns the recorded acceptance and creates nothing.
			if resp, _ := post(t, url, command); resp.StatusCode != http.StatusAccepted {
				t.Fatalf("replay = %d", resp.StatusCode)
			}
			if again, _ := srv.stateStore.LatestPipelineStageTask("pr_question"); again.TaskID != visit.TaskID {
				t.Fatalf("replay created another visit: %s", again.TaskID)
			}
			srv.dispatchReadyTasks(context.Background())
			waitPrompts(t, promptLog, 1)
			running := waitTaskSettled(t, srv, visit.TaskID)
			waitStatus(t, srv, running.AssignedAgentID, "idle")
			waitTurnReleased(t, srv, running.AssignedAgentID)
			if got := promptCount(t, promptLog); got != 1 {
				t.Fatalf("provider prompts after turn settled = %d, want 1", got)
			}
			raw, err := os.ReadFile(promptLog)
			if err != nil {
				t.Fatal(err)
			}
			var frame struct {
				Prompt []struct{ Text, Name string }
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				t.Fatal(err)
			}
			var parts []string
			var hasAttachment bool
			for _, part := range frame.Prompt {
				parts = append(parts, part.Text)
				hasAttachment = hasAttachment || part.Name == "evidence.txt"
			}
			wire := strings.Join(parts, "\n")
			if strings.Count(wire, answer) != 1 || assetID != "" && !hasAttachment {
				t.Fatal("provider prompt did not carry the full reply and attachment exactly once")
			}
			response := doGET(t, srv.routes(), "/api/sessions/"+id+"/transcript")
			var history struct{ Events []runtime.Event }
			if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil {
				t.Fatal(err)
			}
			prompts := 0
			for _, event := range history.Events {
				var data runtime.UserPromptData
				if event.Type == runtime.EvUserPrompt && json.Unmarshal(event.Data, &data) == nil && strings.Contains(data.Text, answer) {
					prompts++
					if assetID != "" && (len(data.Attachments) != 1 || data.Attachments[0].ID != assetID) {
						t.Fatal("retained user message lost the attachment")
					}
				}
			}
			if prompts != 1 {
				t.Fatalf("retained user messages = %d, want one", prompts)
			}
		})
	}
}

func createQuestionPause(t *testing.T, srv *Server, id string) state.Task {
	t.Helper()
	task := createPipelineSnapshotTask(t, srv, "pr_question", "tk_question", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='finished', outcome='success', assigned_agent_id=?, started_at=created_at, finished_at=created_at WHERE task_id=?`, id, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BindPipelineStageTaskStandingAgent(task.TaskID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE pipeline_stage_tasks SET state='closed' WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE pipeline_runs SET state='paused', attention_reason='needs_input', pause_question='Postgres or SQLite?', current_agent_id=? WHERE run_id='pr_question'`, id); err != nil {
		t.Fatal(err)
	}
	return task
}

// An insertion failure must leave the original visit and question intact.
// The retry is the same command, so a partial commit would strand it or
// deliver it outside the paused run.
func TestConversationAnswerRollsBackOnReceiptFailure(t *testing.T) {
	srv := testServer(t, true)
	const id = "a_owner"
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	task := createQuestionPause(t, srv, id)
	db := srv.stateStore.DB()
	if _, err := db.Exec(`CREATE TRIGGER reject_answer BEFORE INSERT ON attachment_receipts
WHEN NEW.request_id = 'atomic-answer' BEGIN SELECT RAISE(ABORT, 'test receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	h := srv.routes()
	url := "/api/sessions/" + id + "/prompt"
	const body = `{"text":"Use SQLite","request_id":"atomic-answer"}`
	before, err := srv.stateStore.ReadPipelineRun("pr_question")
	if err != nil {
		t.Fatal(err)
	}
	oversized, err := json.Marshal(map[string]string{"text": strings.Repeat("a", 64_001), "request_id": "oversized-answer"})
	if err != nil {
		t.Fatal(err)
	}
	if resp := doJSON(t, h, http.MethodPost, url, string(oversized)); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("oversized answer = %d %s", resp.Code, resp.Body)
	}
	if _, err := srv.stateStore.AcceptedAttachmentReceipt(id, "oversized-answer"); err == nil {
		t.Fatal("refused answer has an acceptance receipt")
	}
	if resp := doJSON(t, h, http.MethodPost, url, body); resp.Code != http.StatusInternalServerError {
		t.Fatalf("failed answer = %d %s", resp.Code, resp.Body)
	}
	after, err := srv.stateStore.ReadPipelineRun("pr_question")
	if err != nil || after.State != "paused" || after.Revision != before.Revision {
		t.Fatalf("failed receipt changed the run: %+v, %v", after, err)
	}
	visit, err := srv.stateStore.LatestPipelineStageTask("pr_question")
	if err != nil || visit.TaskID != task.TaskID {
		t.Fatalf("failed receipt left a successor: %+v, %v", visit, err)
	}
	if _, err := db.Exec(`DROP TRIGGER reject_answer`); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			<-start
			results <- doJSON(t, h, http.MethodPost, url, body)
		}()
	}
	close(start)
	accepted := 0
	for range 2 {
		response := <-results
		switch response.Code {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			// The route's owner guard can refuse an overlapping command.
		default:
			t.Fatalf("retried answer = %d %s", response.Code, response.Body)
		}
	}
	if response := doJSON(t, h, http.MethodPost, url, body); accepted == 0 || response.Code != http.StatusAccepted {
		t.Fatalf("answer replays after concurrent admission: accepted=%d, replay=%d %s", accepted, response.Code, response.Body)
	}
	visits, err := srv.stateStore.ListPipelineStageTasks("pr_question")
	if err != nil || len(visits) != 2 {
		t.Fatalf("replayed answer created extra visits: %+v, %v", visits, err)
	}
	receipt, err := srv.stateStore.AcceptedAttachmentReceipt(id, "atomic-answer")
	if err != nil || receipt.AssignmentTaskID != visits[1].TaskID || receipt.Delivery != "prepared" ||
		receipt.OriginTaskID != task.TaskID || receipt.OriginQuestion != before.PauseQuestion {
		t.Fatalf("retried answer receipt = %+v, %v", receipt, err)
	}
}

// FS-14.R100 promises ordinary conversation input. A fresh client must be able
// to retrieve the accepted Send in queued input or in the durable transcript.
func TestConversationAnswerRetainsHumanReplyInHistory(t *testing.T) {
	srv := testServer(t, true)
	const id = "a_owner"
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	task := createQuestionPause(t, srv, id)
	h := srv.routes()
	resp := doJSON(t, h, http.MethodPost, "/api/sessions/"+id+"/prompt", `{"text":"Use SQLite","request_id":"question-answer"}`)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("answer = %d %s", resp.Code, resp.Body.String())
	}
	visit, err := srv.stateStore.LatestPipelineStageTask("pr_question")
	if err != nil || visit.TaskID == task.TaskID {
		t.Fatalf("accepted answer did not create a new visit: %s %v", visit.TaskID, err)
	}
	var acceptance struct {
		Delivery string `json:"delivery"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &acceptance); err != nil {
		t.Fatal(err)
	}
	if acceptance.Delivery == "queued" {
		response := doGET(t, h, "/api/sessions/"+id+"/prompt")
		var pending struct {
			Queued []struct {
				Text             string `json:"text"`
				RequestID        string `json:"request_id"`
				AssignmentTaskID string `json:"assignment_task_id"`
			} `json:"queued"`
		}
		if response.Code != http.StatusOK {
			t.Fatalf("read queued input = %d %s", response.Code, response.Body.String())
		}
		if err := json.Unmarshal(response.Body.Bytes(), &pending); err != nil {
			t.Fatal(err)
		}
		for _, message := range pending.Queued {
			if message.Text == "Use SQLite" && message.RequestID == "question-answer" && message.AssignmentTaskID == visit.TaskID {
				return
			}
		}
		t.Fatal("queued answer is absent from the new visit's pending input")
	}
	if acceptance.Delivery != "sent" {
		t.Fatalf("answer delivery = %q, want queued or sent", acceptance.Delivery)
	}
	response := doGET(t, h, "/api/sessions/"+id+"/transcript")
	var history struct {
		Events []runtime.Event `json:"events"`
	}
	if response.Code != http.StatusOK {
		t.Fatalf("read transcript = %d %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	for _, event := range history.Events {
		if event.Type != runtime.EvUserPrompt {
			continue
		}
		var prompt runtime.UserPromptData
		if err := json.Unmarshal(event.Data, &prompt); err != nil {
			t.Fatal(err)
		}
		if prompt.Text == "Use SQLite" && prompt.RequestID == "question-answer" {
			return
		}
	}
	t.Fatal("answer reported sent is absent from the owner's durable transcript")
}

// ARCH-NEXT-2, TS-09.R69 — after queued input moved to the assignment's new
// owner and was delivered there, replaying the original command to the
// conversation that accepted it returns that receipt; it is not a new turn.
func TestMovedInputReplayDoesNotSendAnotherProviderTurn(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	oldID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	newID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	// Keep the queued assignment out of unrelated automatic admission.
	for i := 0; i < cap(srv.taskAdmission.slots); i++ {
		srv.taskAdmission.slots <- struct{}{}
	}
	task := createPipelineSnapshotTask(t, srv, "pr_replay", "tk_replay", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id=? WHERE task_id=?`, oldID, task.TaskID); err != nil {
		t.Fatal(err)
	}
	command := map[string]string{"text": "Use SQLite", "request_id": "moved-input"}
	if resp, body := post(t, ts.URL+"/api/sessions/"+oldID+"/prompt", command); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("original acceptance: %d %s", resp.StatusCode, body)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='running', assigned_agent_id=? WHERE task_id=?`, newID, task.TaskID); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := srv.stateStore.TakeQueuedAssignmentInput(newID)
	if err != nil || !ok || rec.SourceAgentID != oldID {
		t.Fatalf("successor claim: %+v %v %v", rec, ok, err)
	}
	// Claimed but not yet recorded: a replay says queued, as the prompt
	// snapshot does, not that it may already have reached the agent (FS-03.R118).
	if resp, body := post(t, ts.URL+"/api/sessions/"+oldID+"/prompt", command); resp.StatusCode != http.StatusAccepted || !strings.Contains(string(body), `"delivery":"queued"`) {
		t.Fatalf("replay during claim: %d %s, want queued", resp.StatusCode, body)
	}
	before := promptCount(t, promptLog)
	if _, err := srv.registry.SendMessageOrHold(context.Background(), newID, runtime.Message{Text: "Use SQLite", RequestID: "moved-input"}); err != nil {
		t.Fatal(err)
	}
	waitPrompts(t, promptLog, before+1)
	resp, body := post(t, ts.URL+"/api/sessions/"+oldID+"/prompt", command)
	if resp.StatusCode != http.StatusAccepted || !strings.Contains(string(body), newID) {
		t.Fatalf("original replay: %d %s, want the moved receipt", resp.StatusCode, body)
	}
	if got := promptCount(t, promptLog); got != before+1 {
		t.Fatalf("original command replay crossed the provider wire again: %d prompts, want %d", got, before+1)
	}
	conflict := map[string]string{"text": "Use Postgres", "request_id": "moved-input"}
	if resp, body := post(t, ts.URL+"/api/sessions/"+oldID+"/prompt", conflict); resp.StatusCode != http.StatusConflict {
		t.Fatalf("different content under the moved request id: %d %s, want conflict", resp.StatusCode, body)
	}
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: oldID, RequestID: "remaining", PayloadHash: "remaining", Action: "prompt", MessageJSON: `{"text":"still held"}`,
	}); err != nil {
		t.Fatal(err)
	}
	head, err := srv.stateStore.QueueChatInput(oldID, "remaining", state.ChatEnqueue{Generation: srv.registry.Generation(oldID)})
	if err != nil {
		t.Fatal(err)
	}
	events, cancel := srv.eventBus.Subscribe()
	defer cancel()
	now := map[string]any{"request_id": "moved-input", "held_id": head.QueueEntryID, "expected_revision": 1, "admit": "head"}
	if resp, body := queueRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+oldID+"/prompt", now); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "conflict" {
		t.Fatalf("Send now with moved ID: %d %v", resp.StatusCode, body)
	}
	current, err := srv.stateStore.ChatQueueHead(oldID)
	if err != nil || current.QueueEntryID != head.QueueEntryID || current.Revision != head.Revision || current.ManualAdmissionRequestID != "" {
		t.Fatalf("collision changed the held head: %+v %v", current, err)
	}
	if got := promptCount(t, promptLog); got != before+1 {
		t.Fatalf("collision crossed the provider wire: %d prompts, want %d", got, before+1)
	}
	for len(events) > 0 {
		event := <-events
		if event.Type == "input_recovery_changed" && event.AgentID != nil && *event.AgentID == oldID {
			t.Fatalf("collision published a recovery change: %+v", event)
		}
	}
}

func TestMovedInputCannotReplayOverSuccessorsSendNow(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	source := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	successor := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	sourceURL := ts.URL + "/api/sessions/" + source + "/prompt"
	successorURL := ts.URL + "/api/sessions/" + successor + "/prompt"
	const sharedID = "shared-input"

	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: successor, RequestID: "held", PayloadHash: "held", Action: "prompt", MessageJSON: `{"text":"successor head"}`,
	}); err != nil {
		t.Fatal(err)
	}
	head, err := srv.stateStore.QueueChatInput(successor, "held", state.ChatEnqueue{Generation: srv.registry.Generation(successor)})
	if err != nil {
		t.Fatal(err)
	}
	now := map[string]any{"request_id": sharedID, "held_id": head.QueueEntryID, "expected_revision": 1, "admit": "head"}
	assertSendNow := func() {
		t.Helper()
		if resp, body := queueRequest(t, http.MethodPost, successorURL, now); resp.StatusCode != http.StatusAccepted || body["request_id"] != "held" {
			t.Fatalf("successor's Send now: %d %v", resp.StatusCode, body)
		}
	}
	assertSendNow()
	waitPrompts(t, promptLog, 1)
	waitTurnReleased(t, srv, successor)

	for i := 0; i < cap(srv.taskAdmission.slots); i++ {
		srv.taskAdmission.slots <- struct{}{}
	}
	task := createPipelineSnapshotTask(t, srv, "pr_successor_collision", "tk_successor_collision", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id=? WHERE task_id=?`, source, task.TaskID); err != nil {
		t.Fatal(err)
	}
	command := map[string]string{"text": "original assignment input", "request_id": sharedID}
	if resp, body := queueRequest(t, http.MethodPost, sourceURL, command); resp.StatusCode != http.StatusAccepted || body["delivery"] != "queued" {
		t.Fatalf("source acceptance: %d %v", resp.StatusCode, body)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='running', assigned_agent_id=? WHERE task_id=?`, successor, task.TaskID); err != nil {
		t.Fatal(err)
	}
	moved, ok, err := srv.stateStore.TakeQueuedAssignmentInput(successor)
	if err != nil || !ok || moved.SourceAgentID != source || moved.RequestID != sharedID {
		t.Fatalf("successor claim: %+v %v %v", moved, ok, err)
	}

	if resp, body := queueRequest(t, http.MethodPost, successorURL, command); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "conflict" {
		t.Errorf("ordinary Send under the successor's Send now ID: %d %v", resp.StatusCode, body)
	}
	if _, ae := resolveDraftRefusal(srv.stateStore, successor, sharedID, "message_too_large"); ae == nil || ae.Code != runtime.CodeConflict {
		t.Errorf("draft refusal lookup under the successor's Send now ID: %v", ae)
	}
	assertSendNow()
	if resp, body := queueRequest(t, http.MethodPost, sourceURL, command); resp.StatusCode != http.StatusAccepted || body["delivery"] != "queued" || body["agent_id"] != successor {
		t.Fatalf("source replay of the moved input: %d %v", resp.StatusCode, body)
	}
	if got := promptCount(t, promptLog); got != 1 {
		t.Fatalf("collision or replay delivered another prompt: got %d prompts, want 1", got)
	}
}

// ARCH-NEXT-2, TS-09.R69 — a restart between the claim that moves queued
// input to the new owner and the copy of its attachments still leaves the
// accepted recovery usable in the new owner's conversation.
func TestMovedAttachmentClaimRestartKeepsBytesRecoverable(t *testing.T) {
	srv := testServer(t, true)
	for _, id := range []string{"a_old", "a_new"} {
		if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat"}); err != nil {
			t.Fatal(err)
		}
	}
	files := attachment.New(srv.configStore.Home())
	d, err := files.Put("a_old", "instructions.txt", strings.NewReader("required correction"))
	if err != nil {
		t.Fatal(err)
	}
	// Leave the upload pending as after a failed Retain. Only the moved
	// receipt's source ownership can protect the original from pruning.
	raw, _ := json.Marshal(runtime.Message{Attachments: []attachment.Descriptor{d}})
	task := createPipelineSnapshotTask(t, srv, "pr_claim_crash", "tk_claim_crash", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id='a_old' WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := srv.stateStore.QueueAssignmentInput(state.AttachmentReceipt{AgentID: "a_old", RequestID: "crash-input", PayloadHash: "hash", MessageJSON: string(raw), Action: "prompt"}); err != nil || !ok {
		t.Fatalf("queue: %v %v", ok, err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='running', assigned_agent_id='a_new' WHERE task_id=?`, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := srv.stateStore.TakeQueuedAssignmentInput("a_new"); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	// Restart before CloneQueuedAttachments: run the startup recovery seams.
	if err := srv.stateStore.ReleaseRestartedAttachments(); err != nil {
		t.Fatal(err)
	}
	if err := srv.recoverAttachmentStorage(); err != nil {
		t.Fatal(err)
	}
	recovery, err := srv.stateStore.AttachmentRecovery("a_new")
	if err != nil || recovery.SourceAgentID != "a_old" || recovery.Delivery != "released" {
		t.Fatalf("recovery = %+v %v, want released with its durable source", recovery, err)
	}
	for _, owner := range []string{"a_new", "a_old"} {
		if f, _, err := files.Open(owner, d.ID); err != nil {
			t.Fatalf("%s cannot open the accepted attachment after restart: %v", owner, err)
		} else {
			f.Close()
		}
	}
	// A second startup finds nothing left to copy.
	if err := srv.recoverAttachmentStorage(); err != nil {
		t.Fatal(err)
	}
}
