package runtime

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// The release contract executes the pinned adapter and verifies this schema.
//
//go:embed testdata/codex-async-question-schema.json
var pinnedAsyncSchema string

var pinnedAsyncForm = `{"mode":"form","message":"Codex keeps working while you answer. Your answer continues the conversation.","requestedSchema":` +
	pinnedAsyncSchema + `,"_meta":{"codex":{"delivery":"async"}}}`

func TestAsyncQuestionFormUsesCodexNoteLinks(t *testing.T) {
	data, reason := normalizeAsyncQuestion(json.RawMessage(pinnedAsyncForm))
	if reason != "" || data.Delivery != "async" || len(data.Fields) != 5 ||
		data.Fields[1].NoteFor != "question_0" || data.Fields[3].NoteFor != "question_1" {
		t.Fatalf("normalized form = %#v, %s", data, reason)
	}
	text, _, err := encodeAsyncQuestionAnswer(data.Fields, map[string]json.RawMessage{
		"question_0": json.RawMessage(`"main"`), "question_0_note": json.RawMessage(`"keep clean"`),
		"question_1_note": json.RawMessage(`"only docs"`), "question_2": json.RawMessage(`"  "`),
	})
	want := "Answer to your questions:\n" + `[{"question":"Which branch?","answer":"main","note":"keep clean"},{"question":"What should I search?","note":"only docs"}]`
	if err != nil || text != want {
		t.Fatalf("answer = %q, %v", text, err)
	}
	if _, _, err := encodeAsyncQuestionAnswer(data.Fields, map[string]json.RawMessage{"question_2": json.RawMessage(`"  "`)}); err == nil {
		t.Fatal("accepted a blank answer")
	}
	for name, wire := range map[string]string{
		"secret":                       strings.Replace(pinnedAsyncForm, `"isSecret": false`, `"isSecret": true`, 1),
		"wrong note target":            strings.Replace(pinnedAsyncForm, `"questionId": "question_0"`, `"questionId": "question_2"`, 1),
		"duplicate note":               strings.Replace(pinnedAsyncForm, `"questionId": "question_1"`, `"questionId": "question_0"`, 1),
		"invalid custom answer marker": strings.Replace(pinnedAsyncForm, `"customAnswer": true`, `"customAnswer": false`, 1),
	} {
		if _, reason := normalizeAsyncQuestion(json.RawMessage(wire)); reason == "" {
			t.Fatalf("accepted %s", name)
		}
	}
}

type asyncQuestionRig struct {
	questionRig
	finish, ack, promptLog, steerLog string
}

func startAsyncQuestionAgent(t *testing.T, outcome string) asyncQuestionRig {
	t.Helper()
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	agent := state.Agent{AgentID: "a_async", Name: "Alex", Role: "impl", Project: "p", Backend: "codex",
		Model: "gpt-5", Interface: "chat", CreatedAt: time.Now().UTC()}
	if err := st.WriteAgent(agent); err != nil {
		t.Fatal(err)
	}
	c := NewChatRuntime(st)
	c.SetCommand(buildFakeACP(t))
	dir := t.TempDir()
	r := asyncQuestionRig{finish: filepath.Join(dir, "finish"), ack: filepath.Join(dir, "ack"),
		promptLog: filepath.Join(dir, "prompt.jsonl"), steerLog: filepath.Join(dir, "steer.jsonl")}
	replyLog := filepath.Join(dir, "replies.jsonl")
	h, err := c.Start(t.Context(), LaunchSpec{Agent: agent, BackendType: "codex-acp", Cwd: dir, Generation: "g_async",
		Env: []string{"HOME=" + home, "FAKEACP_SCENARIO=async_question", "FAKEACP_STEERING=1",
			"FAKEACP_QUESTION_ABANDON=1", "FAKEACP_SECOND_QUESTION=1", "FAKEACP_QUESTION=" + pinnedAsyncForm,
			"FAKEACP_QUESTION_LOG=" + replyLog, "FAKEACP_PROMPT_LOG=" + r.promptLog,
			"FAKEACP_STEER_LOG=" + r.steerLog, "FAKEACP_STEER_ACK_FILE=" + r.ack,
			"FAKEACP_STEER_OUTCOME=" + outcome, "FAKEACP_HOLD_FILE=" + r.finish}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), agent.AgentID) })
	if err := os.Remove(r.promptLog); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	as, _ := c.lookup(agent.AgentID)
	// This fixture exercises the managed protocol branch. The release
	// bundle contract separately qualifies the real digest.
	as.mu.Lock()
	as.adapterInfo.Artifact = backend.CodexACPPatchedSHA256
	as.questionGroupQualified = true
	as.mu.Unlock()
	ch, unsubscribe, err := c.Subscribe(agent.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unsubscribe)
	r.questionRig = questionRig{c: c, h: h, ch: ch, log: replyLog, home: home}
	return r
}

func (r asyncQuestionRig) askAsync(t *testing.T) (QuestionRequestData, QuestionRequestData) {
	t.Helper()
	if err := r.c.SendPrompt(t.Context(), r.h.AgentID, "ask while working"); err != nil {
		t.Fatal(err)
	}
	var a, b QuestionRequestData
	for _, out := range []*QuestionRequestData{&a, &b} {
		if err := json.Unmarshal(waitForEvent(t, r.ch, EvQuestionRequest).Data, out); err != nil {
			t.Fatal(err)
		}
		if out.Delivery != "async" || out.ExpiresAt != "" {
			t.Fatalf("async form has blocking wire shape: %+v", out)
		}
	}
	waitForEvent(t, r.ch, EvAssistantText)
	return a, b
}

func signalAsyncFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitAsyncFixtureWire(t *testing.T, path string) string {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return string(data)
		}
	}
	t.Fatalf("no wire record in %s", path)
	return ""
}

func TestAsyncAnswerDispatchSurvivesDisconnectAndFencesSuccessor(t *testing.T) {
	r := startAsyncQuestionAgent(t, "injected")
	first, second := r.askAsync(t)
	id := r.h.AgentID
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	returned := make(chan error, 1)
	go func() {
		_, err := r.c.AnswerQuestion(ctx, id, first.QuestionID, "answer",
			map[string]json.RawMessage{"question_1_note": json.RawMessage(`"only docs"`)}, QuestionModeSteer)
		returned <- err
	}()
	steer := waitAsyncFixtureWire(t, r.steerLog)
	if !strings.Contains(steer, `"idleBehavior":"promptRequired"`) || !strings.Contains(steer, "only docs") {
		t.Fatalf("steer = %s", steer)
	}
	cancel()
	if err := <-returned; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller returned %v", err)
	}
	signalAsyncFixture(t, r.finish)
	waitForEvent(t, r.ch, EvTurnEnd)
	waitTurnSettled(t, r.c, id)
	if held, err := r.c.SendMessageOrHold(t.Context(), id, Message{Text: "next questionless turn"}); err != nil || !held {
		t.Fatalf("successor admission = %v, %v", held, err)
	}
	if wire := waitAsyncFixtureWire(t, r.promptLog); strings.Contains(wire, "next questionless turn") {
		t.Fatalf("successor reached the wire before answer settlement: %s", wire)
	}
	if _, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "skip", nil); err == nil {
		t.Fatal("second client skipped an answer already owned by the dispatch")
	}
	signalAsyncFixture(t, r.ack)
	got := map[string]string{}
	for len(got) < 2 {
		closed := r.resolved(t)
		got[closed.QuestionID] = closed.Outcome
	}
	if got[first.QuestionID] != QuestionAnswered || got[second.QuestionID] != QuestionSuperseded {
		t.Fatalf("outcomes = %v", got)
	}
	waitForEvent(t, r.ch, EvTurnEnd)
	if wire, _ := os.ReadFile(r.promptLog); strings.Count(string(wire), "\n") != 2 || strings.Contains(string(wire), "only docs") {
		t.Fatalf("prompt log = %s", wire)
	}
	for _, reply := range r.replies(t, 2) {
		if !strings.Contains(reply, `"code":-32602`) {
			t.Fatalf("form was answered through ACP: %s", reply)
		}
	}
}

func TestAsyncAnswerRequiresFreshConsentAfterPromptRequired(t *testing.T) {
	r := startAsyncQuestionAgent(t, "promptRequired")
	first, second := r.askAsync(t)
	id := r.h.AgentID
	values := map[string]json.RawMessage{"question_0": json.RawMessage(`"main"`)}
	signalAsyncFixture(t, r.ack)
	_, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer", values, QuestionModeSteer)
	var conflict *QuestionActionConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("active submit = %v", err)
	}
	waitForEvent(t, r.ch, EvTurnEnd)
	waitTurnSettled(t, r.c, id)
	for _, q := range r.c.PendingQuestions(id) {
		if q.AnswerMode != QuestionModeFollowUp {
			t.Fatalf("idle mode = %q", q.AnswerMode)
		}
	}
	if _, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer", values, QuestionModeSteer); !errors.As(err, &conflict) || conflict.AnswerMode != QuestionModeFollowUp {
		t.Fatalf("stale active mode = %v", err)
	}
	if _, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer", nil, QuestionModeFollowUp); err == nil {
		t.Fatal("blank answer started work")
	}
	if out, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer", values, QuestionModeFollowUp); err != nil || out != QuestionAnswered {
		t.Fatalf("follow-up = %q, %v", out, err)
	}
	var prompt UserPromptData
	if err := json.Unmarshal(waitForEvent(t, r.ch, EvUserPrompt).Data, &prompt); err != nil || prompt.QuestionID != first.QuestionID || prompt.RequestID == "" {
		t.Fatalf("follow-up prompt provenance = %+v, %v", prompt, err)
	}
	got := map[string]string{}
	for len(got) < 2 {
		closed := r.resolved(t)
		if closed.QuestionID == first.QuestionID && closed.RequestID != prompt.RequestID {
			t.Fatalf("answered card receipt = %q, prompt receipt = %q", closed.RequestID, prompt.RequestID)
		}
		got[closed.QuestionID] = closed.Outcome
	}
	if got[first.QuestionID] != QuestionAnswered || got[second.QuestionID] != QuestionSuperseded {
		t.Fatalf("outcomes = %v", got)
	}
	if wire, _ := os.ReadFile(r.promptLog); strings.Count(string(wire), "\n") != 2 || !strings.Contains(string(wire), "Which branch?") {
		t.Fatalf("prompt log = %s", wire)
	}
}

func TestAsyncFollowUpWithdrawalBeforePromptWrite(t *testing.T) {
	r := startAsyncQuestionAgent(t, "injected")
	first, second := r.askAsync(t)
	id := r.h.AgentID
	signalAsyncFixture(t, r.finish)
	waitForEvent(t, r.ch, EvTurnEnd)
	waitTurnSettled(t, r.c, id)
	as, _ := r.c.lookup(id)
	as.mu.Lock()
	cancel, err := json.Marshal(map[string]json.RawMessage{"requestId": as.asyncQuestions[first.QuestionID].req.ID})
	as.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	attempt := make(chan string, 1)
	r.c.beforePromptWrite = func(requestID string) {
		attempt <- requestID
		r.c.onCancelRequest(as, cancel)
	}
	_, err = r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer",
		map[string]json.RawMessage{"question_1_note": json.RawMessage(`"only docs"`)}, QuestionModeFollowUp)
	var conflict *QuestionActionConflict
	if !errors.As(err, &conflict) || conflict.Outcome != QuestionWithdrawn {
		t.Fatalf("follow-up = %v, want withdrawn", err)
	}
	requestID := <-attempt
	if closed := r.resolved(t); closed.QuestionID != first.QuestionID || closed.Outcome != QuestionWithdrawn || closed.RequestID != requestID {
		t.Fatalf("resolution = %+v", closed)
	}
	if wire := waitAsyncFixtureWire(t, r.promptLog); strings.Count(wire, "\n") != 1 || strings.Contains(wire, "only docs") {
		t.Fatalf("withdrawn answer reached the wire: %s", wire)
	}
	if receipt, err := as.store.AttachmentReceipt(id, requestID); err != nil || receipt.Delivery != "failed" {
		t.Fatalf("withdrawn receipt = %q, %v", receipt.Delivery, err)
	}
	if claimed, err := as.store.ClaimAttachmentRecovery(id, requestID, "replay", "hash"); err != nil || claimed {
		t.Fatalf("withdrawn receipt recovery = %v, %v", claimed, err)
	}
	if pending := r.c.PendingQuestions(id); len(pending) != 1 || pending[0].QuestionID != second.QuestionID || pending[0].AnswerMode != QuestionModeFollowUp {
		t.Fatalf("sibling state = %+v", pending)
	}
}

func TestAsyncAnswerPreWriteFinishReopensWithoutSteer(t *testing.T) {
	r := startAsyncQuestionAgent(t, "injected")
	first, _ := r.askAsync(t)
	id := r.h.AgentID
	as, _ := r.c.lookup(id)
	as.transport.writeSlot <- struct{}{}
	held := true
	defer func() {
		if held {
			<-as.transport.writeSlot
		}
	}()
	result := make(chan error, 1)
	go func() {
		_, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer",
			map[string]json.RawMessage{"question_0": json.RawMessage(`"main"`)}, QuestionModeSteer)
		result <- err
	}()
	for until := time.Now().Add(4 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if pending := r.c.PendingQuestions(id); len(pending) == 2 && pending[0].Claimed {
			break
		}
		if time.Now().After(until) {
			t.Fatal("answer did not claim the card while the write slot was held")
		}
	}
	signalAsyncFixture(t, r.finish)
	waitForEvent(t, r.ch, EvTurnEnd)
	waitTurnSettled(t, r.c, id)
	<-as.transport.writeSlot
	held = false
	var conflict *QuestionActionConflict
	if err := <-result; !errors.As(err, &conflict) || conflict.AnswerMode != QuestionModeFollowUp {
		t.Fatalf("pre-write refusal = %v", err)
	}
	if wire, _ := os.ReadFile(r.steerLog); len(wire) != 0 {
		t.Fatalf("stale frame reached adapter: %s", wire)
	}
	if fences, err := as.store.QuestionReuseFences(as.sessionID); err != nil || len(fences) != 0 {
		t.Fatalf("pre-write refusal left a fence: %v, %v", fences, err)
	}
}

func TestAsyncAnswerTimeoutAndStopNeverReleaseToRecovery(t *testing.T) {
	for _, name := range []string{"deadline", "stop", "unverified retirement"} {
		t.Run(name, func(t *testing.T) {
			r := startAsyncQuestionAgent(t, "injected")
			if name != "stop" {
				r.c.asyncAnswerTimeout = 800 * time.Millisecond
			}
			id := r.h.AgentID
			as, _ := r.c.lookup(id)
			if name == "unverified retirement" {
				as.mu.Lock()
				as.questionGroupQualified = false
				as.mu.Unlock()
			}
			first, _ := r.askAsync(t)
			result := make(chan error, 1)
			go func() {
				_, err := r.c.AnswerQuestion(t.Context(), id, first.QuestionID, "answer",
					map[string]json.RawMessage{"question_0": json.RawMessage(`"main"`)}, QuestionModeSteer)
				result <- err
			}()
			waitAsyncFixtureWire(t, r.steerLog)
			fences, err := as.store.QuestionReuseFences(as.sessionID)
			if err != nil || len(fences) != 1 {
				t.Fatalf("fence at the wire = %+v, %v", fences, err)
			}
			if err := CheckQuestionNativeReuse(as.store, as.sessionID); !errors.Is(err, ErrQuestionRetirement) {
				t.Fatalf("reuse while native peer lives = %v", err)
			}
			if name == "stop" {
				if err := r.c.Stop(t.Context(), id); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-result:
				var conflict *QuestionActionConflict
				if !errors.As(err, &conflict) || conflict.Outcome != QuestionDeliveryUnknown {
					t.Fatalf("undrained delivery = %v", err)
				}
			case <-time.After(2*StopGrace + 2*time.Second):
				t.Fatal("answer did not settle during bounded retirement")
			}
			rec, err := as.store.AttachmentReceipt(id, fences[0].RequestID)
			if err != nil || rec.Delivery != "unknown" {
				t.Fatalf("receipt = %s, %v", rec.Delivery, err)
			}
			if ok, err := as.store.ClaimAttachmentRecovery(id, rec.RequestID, "replay", "hash"); err != nil || ok {
				t.Fatalf("generic recovery accepted answer: %v, %v", ok, err)
			}
			err = CheckQuestionNativeReuse(as.store, as.sessionID)
			if name == "unverified retirement" {
				if !errors.Is(err, ErrQuestionRetirement) {
					t.Fatalf("unverified retirement allowed native reuse: %v", err)
				}
			} else if err != nil {
				t.Fatalf("verified process retirement did not release reuse: %v", err)
			}
		})
	}
}

func TestAsyncAnswerFailedReplyDrainsWithoutGuessingConsumption(t *testing.T) {
	r := startAsyncQuestionAgent(t, "failed")
	first, second := r.askAsync(t)
	signalAsyncFixture(t, r.ack)
	_, err := r.c.AnswerQuestion(t.Context(), r.h.AgentID, first.QuestionID, "answer",
		map[string]json.RawMessage{"question_0": json.RawMessage(`"main"`)}, QuestionModeSteer)
	var conflict *QuestionActionConflict
	if !errors.As(err, &conflict) || conflict.Outcome != QuestionDeliveryUnknown {
		t.Fatalf("matching failed response = %v", err)
	}
	if pending := r.c.PendingQuestions(r.h.AgentID); len(pending) != 1 || pending[0].QuestionID != second.QuestionID || pending[0].AnswerMode != QuestionModeSteer {
		t.Fatalf("failed answer interrupted the sibling card or original turn: %+v", pending)
	}
	as, _ := r.c.lookup(r.h.AgentID)
	if fences, err := as.store.QuestionReuseFences(as.sessionID); err != nil || len(fences) != 0 {
		t.Fatalf("finished adapter reply left a reuse fence: %v, %v", fences, err)
	}
}
