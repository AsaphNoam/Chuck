package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// --- normalization and validation (TS-04.R118) ---

// claudeAsk is the claude-agent-acp 0.85.1 AskUserQuestion form for one single-
// and one multi-select question: multi-select items carry no `type`, and each
// question has an optional "Other" text field.
const claudeAsk = `{"mode":"form","sessionId":"s","toolCallId":"tc_ask","message":"Please answer the following questions.",
"requestedSchema":{"type":"object","properties":{
"question_0":{"type":"string","title":"DB","description":"Which database?","oneOf":[{"const":"Postgres","title":"Postgres","description":"relational"},{"const":"Redis","title":"Redis"}]},
"question_0_custom":{"type":"string","title":"Other","description":"Type your own answer (optional)."},
"question_1":{"type":"array","title":"Features","items":{"anyOf":[{"const":"auth","title":"auth"},{"const":"search","title":"search"}]}},
"question_1_custom":{"type":"string","title":"Other"}}}}`

// codexAsk is the codex-acp 2.1.1 request_user_input form: every question is
// required and `_meta.codex.isSecret` rides on every field.
const codexAsk = `{"mode":"form","sessionId":"s","toolCallId":"item_1","message":"Codex needs input",
"requestedSchema":{"type":"object","properties":{
"pick":{"type":"string","title":"Which branch?","oneOf":[{"const":"main","title":"main"}],"_meta":{"codex":{"isOther":true,"isSecret":true}}},
"pick__note":{"type":"string","title":"Additional answer or note","_meta":{"codex":{"questionId":"pick","role":"user_note","isSecret":false}}},
"token":{"type":"string","title":"API token","default":"leaked-default","_meta":{"codex":{"isOther":false,"isSecret":true}}}},
"required":["pick","token"]}}`

func TestNormalizeQuestionPinnedAdapterShapes(t *testing.T) {
	q, reason := normalizeQuestion(json.RawMessage(claudeAsk))
	if reason != "" {
		t.Fatalf("claude form unrenderable: %s", reason)
	}
	if got := fieldKeys(q.Fields); strings.Join(got, ",") != "question_0,question_0_custom,question_1,question_1_custom" {
		t.Fatalf("field order = %v", got)
	}
	if f := q.Fields[0]; f.Kind != QuestionKindSingle || f.Required || len(f.Options) != 2 || f.Options[0].Description != "relational" || f.Description != "Which database?" {
		t.Fatalf("single field = %+v", f)
	}
	if f := q.Fields[2]; f.Kind != QuestionKindMulti || len(f.Options) != 2 {
		t.Fatalf("multi field = %+v", f)
	}
	if q.ToolCallID != "tc_ask" {
		t.Fatalf("tool call = %q", q.ToolCallID)
	}

	q, reason = normalizeQuestion(json.RawMessage(codexAsk))
	if reason != "" {
		t.Fatalf("codex form unrenderable: %s", reason)
	}
	byKey := map[string]QuestionField{}
	for _, f := range q.Fields {
		byKey[f.Key] = f
	}
	if f := byKey["pick"]; f.Kind != QuestionKindSingle || f.Secret || !f.Required {
		t.Fatalf("choice field must ignore isSecret: %+v", f)
	}
	if f := byKey["pick__note"]; f.Secret || f.Required {
		t.Fatalf("note field = %+v", f)
	}
	if f := byKey["token"]; !f.Secret || f.Default != nil || !f.Required {
		t.Fatalf("secret field = %+v", f)
	}
	raw, _ := json.Marshal(q)
	if bytes.Contains(raw, []byte("leaked-default")) {
		t.Fatalf("secret default retained: %s", raw)
	}
}

func TestNormalizeQuestionRefusesUnrenderable(t *testing.T) {
	form := func(props, extra string) string {
		return `{"mode":"form","sessionId":"s","message":"m","requestedSchema":{"type":"object","properties":{` + props + `}` + extra + `}}`
	}
	many := func(n int, item func(i int) string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = item(i)
		}
		return strings.Join(parts, ",")
	}
	long := strings.Repeat("x", maxQuestionText+1)
	cases := map[string]string{
		"pattern":            form(`"a":{"type":"string","pattern":"^x$"}`, ""),
		"unknown type":       form(`"a":{"type":"object"}`, ""),
		"unknown required":   form(`"a":{"type":"string"}`, `,"required":["b"]`),
		"duplicate option":   form(`"a":{"type":"string","enum":["x","x"]}`, ""),
		"default breaks":     form(`"a":{"type":"integer","minimum":5,"default":2}`, ""),
		"default wrong type": form(`"a":{"type":"boolean","default":"yes"}`, ""),
		"choice default":     form(`"a":{"type":"string","enum":["x"],"default":"y"}`, ""),
		"too many fields":    form(many(maxQuestionFields+1, func(i int) string { return `"f` + string(rune('a'+i)) + `":{"type":"boolean"}` }), ""),
		"too many options":   form(`"a":{"type":"string","enum":[`+many(maxQuestionOptions+1, func(i int) string { return `"o` + string(rune('A'+i)) + `"` })+`]}`, ""),
		"long title":         form(`"a":{"type":"string","title":"`+long+`"}`, ""),
		"long message":       `{"mode":"form","sessionId":"s","message":"` + strings.Repeat("m", maxQuestionMessage+1) + `","requestedSchema":{"type":"object","properties":{}}}`,
		"array without enum": form(`"a":{"type":"array","items":{"type":"string"}}`, ""),
		"inverted bounds":    form(`"a":{"type":"string","minLength":3,"maxLength":1}`, ""),
	}
	for name, params := range cases {
		if _, reason := normalizeQuestion(json.RawMessage(params)); reason == "" {
			t.Errorf("%s: rendered, want unrenderable", name)
		}
	}
	// null means omitted (ACP), so these render.
	for name, params := range map[string]string{
		"null optional members": form(`"a":{"type":"string","title":null,"format":null,"default":null}`, `,"required":null`),
		"message only":          form(``, ""),
	} {
		if _, reason := normalizeQuestion(json.RawMessage(params)); reason != "" {
			t.Errorf("%s: unrenderable (%s), want rendered", name, reason)
		}
	}
}

func TestValidateAnswers(t *testing.T) {
	min, max := 1.0, 10.0
	two := int64(2)
	fields := []QuestionField{
		{Key: "name", Kind: QuestionKindText, Required: true, MaxLength: &two},
		{Key: "mail", Kind: QuestionKindText, Format: "email"},
		{Key: "n", Kind: QuestionKindInteger, Minimum: &min, Maximum: &max},
		{Key: "pick", Kind: QuestionKindMulti, Options: []QuestionOption{{Value: "a"}, {Value: "b"}}, MaxItems: &two},
		{Key: "ok", Kind: QuestionKindBoolean},
		{Key: "secret", Kind: QuestionKindText, Secret: true},
	}
	ans := func(s string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	bad := map[string]string{
		`{"name":"ab","zzz":1}`:              "zzz",
		`{"mail":"a@b.co"}`:                  "name",
		`{"name":""}`:                        "name",
		`{"name":"abc"}`:                     "name",
		`{"name":"ab","mail":"nope"}`:        "mail",
		`{"name":"ab","n":11}`:               "n",
		`{"name":"ab","n":2.5}`:              "n",
		`{"name":"ab","n":"3"}`:              "n",
		`{"name":"ab","pick":["c"]}`:         "pick",
		`{"name":"ab","pick":["a","a"]}`:     "pick",
		`{"name":"ab","ok":"true"}`:          "ok",
		`{"name":"ab","pick":["a","b","a"]}`: "pick",
	}
	for body, field := range bad {
		_, _, err := validateAnswers(fields, ans(body))
		if err == nil || err.Field != field {
			t.Errorf("%s: err = %v, want field %q", body, err, field)
		}
	}
	content, recorded, err := validateAnswers(fields, ans(`{"name":"ab","mail":"","n":3,"pick":["b"],"ok":false,"secret":"hunter2"}`))
	if err != nil {
		t.Fatalf("valid answers refused: %v", err)
	}
	if _, ok := content["mail"]; ok {
		t.Fatalf("empty optional field sent: %v", content)
	}
	if content["n"] != int64(3) || content["ok"] != false || content["secret"] != "hunter2" {
		t.Fatalf("content = %#v", content)
	}
	raw, _ := json.Marshal(recorded)
	if bytes.Contains(raw, []byte("hunter2")) || !bytes.Contains(raw, []byte(`"secret":{"hidden":true}`)) {
		t.Fatalf("recorded = %s", raw)
	}
}

func TestQuotaCheckOfferExcludesQuestions(t *testing.T) {
	for _, o := range []clientOffer{{}, {SessionFailure: true}} {
		if _, ok := clientCapabilitiesFor(o)["elicitation"]; ok {
			t.Fatalf("offer %+v advertises elicitation", o)
		}
	}
	got, _ := json.Marshal(clientCapabilitiesFor(offered)["elicitation"])
	if string(got) != `{"form":{}}` {
		t.Fatalf("chat elicitation offer = %s, want form only", got)
	}
}

// --- fake-ACP journeys ---

type questionRig struct {
	c    *ChatRuntime
	h    *Handle
	ch   <-chan Event
	log  string // peer replies, one JSON line each
	home string // state root
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func startQuestionAgent(t *testing.T, scenario string, skip bool, env ...string) questionRig {
	t.Helper()
	bin := buildFakeACP(t)
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	agent := state.Agent{AgentID: "a_q01", Name: "Quill", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC()}
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	log := filepath.Join(t.TempDir(), "replies.jsonl")
	c := NewChatRuntime(st)
	c.command = bin
	spec := LaunchSpec{Agent: agent, Cwd: t.TempDir(), BackendType: "claude-acp", ModelID: "claude-sonnet-4-6",
		SkipPerms: skip, Generation: "g_q",
		Env: append([]string{"FAKEACP_SCENARIO=" + scenario, "FAKEACP_QUESTION_LOG=" + log, "HOME=" + t.TempDir()}, env...)}
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(unsub)
	return questionRig{c: c, h: h, ch: ch, log: log, home: home}
}

func (r questionRig) ask(t *testing.T) QuestionRequestData {
	t.Helper()
	if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	ev := waitForEvent(t, r.ch, EvQuestionRequest)
	var q QuestionRequestData
	if err := json.Unmarshal(ev.Data, &q); err != nil {
		t.Fatal(err)
	}
	return q
}

func (r questionRig) resolved(t *testing.T) QuestionResolvedData {
	t.Helper()
	ev := waitForEvent(t, r.ch, EvQuestionResolved)
	var d QuestionResolvedData
	if err := json.Unmarshal(ev.Data, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// replies waits for n peer replies and returns them.
func (r questionRig) replies(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, _ := os.ReadFile(r.log)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(raw) > 0 && len(lines) >= n {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("peer replies = %q, want %d", raw, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r questionRig) status(t *testing.T) state.Status {
	t.Helper()
	st, err := r.c.store.ReadStatus(r.h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// FS-03.A98: a held question pauses the agent in waiting_input; an answer
// reaches the peer once, and every later claim is a 409-class refusal.
// skip_permissions never answers a question (FS-03.R127).
func TestQuestionAnswerReachesPeerOnce(t *testing.T) {
	r := startQuestionAgent(t, "question", true, "PERMISSION_TIMEOUT=20ms")
	t.Setenv("PERMISSION_TIMEOUT", "20ms")
	q := r.ask(t)
	if !strings.HasPrefix(q.QuestionID, "q_") || len(q.QuestionID) != 34 || q.ExpiresAt == "" {
		t.Fatalf("question = %+v", q)
	}
	expires, err := time.Parse(time.RFC3339Nano, q.ExpiresAt)
	if err != nil || time.Until(expires) < 4*time.Minute {
		t.Fatalf("expires_at = %q, want five minutes out", q.ExpiresAt)
	}
	// waiting_input follows the request's commit, so it can trail the event
	// (ARCH-POST027-2).
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		st := r.status(t)
		if st.State == "waiting_input" && strings.HasPrefix(st.Detail, "Question") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q/%q, want waiting_input/Question", st.State, st.Detail)
		}
	}
	time.Sleep(60 * time.Millisecond) // past PERMISSION_TIMEOUT: it never resolves a question
	if got := r.c.PendingQuestions(r.h.AgentID); len(got) != 1 || got[0].QuestionID != q.QuestionID {
		t.Fatalf("pending = %+v", got)
	}
	// A permission route never claims a question.
	if err := r.c.Permission(context.Background(), r.h.AgentID, q.QuestionID, "approve"); !errors.Is(err, ErrNoPendingPermission) {
		t.Fatalf("Permission(question id) = %v", err)
	}
	// An invalid submission leaves it pending and untouched.
	var invalid *InvalidAnswerError
	if _, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"z"`)}); !errors.As(err, &invalid) || invalid.Field != "choice" {
		t.Fatalf("invalid answer = %v", err)
	}
	if _, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "maybe", nil); !errors.As(err, &invalid) || invalid.Field != "action" {
		t.Fatalf("bad action = %v", err)
	}
	outcome, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"b"`)})
	if err != nil || outcome != QuestionAnswered {
		t.Fatalf("answer = %q, %v", outcome, err)
	}
	if d := r.resolved(t); d.Outcome != QuestionAnswered || d.Answers["choice"] != "b" {
		t.Fatalf("resolved = %+v", d)
	}
	waitForEvent(t, r.ch, EvTurnEnd)
	if got := r.replies(t, 1); got[0] != `{"error":null,"result":{"action":"accept","content":{"choice":"b"}}}` {
		t.Fatalf("peer reply = %s", got[0])
	}
	if _, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "skip", nil); !errors.Is(err, ErrQuestionAlreadyResolved) && !errors.Is(err, ErrNoPendingQuestion) {
		t.Fatalf("late answer = %v", err)
	}
	if len(r.c.PendingQuestions(r.h.AgentID)) != 0 {
		t.Fatal("question still projected after resolution")
	}
}

// FS-03.A99: Skip, the five-minute timer, Cancel, the peer's own withdrawal
// and a turn that ends while the question is held each resolve it once with
// the specified peer answer.
func TestQuestionResolutionPaths(t *testing.T) {
	cases := []struct {
		name    string
		env     []string
		act     func(r questionRig, q QuestionRequestData) error
		outcome string
		reply   string
	}{
		{"skip", nil, func(r questionRig, q QuestionRequestData) error {
			_, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "skip", nil)
			return err
		}, QuestionSkipped, `{"error":null,"result":{"action":"decline"}}`},
		{"timeout", []string{"CHUCK_QUESTION_TIMEOUT=50ms"}, nil, QuestionTimedOut, `{"error":null,"result":{"action":"decline"}}`},
		{"cancel", nil, func(r questionRig, q QuestionRequestData) error {
			_, err := r.c.Cancel(context.Background(), r.h.AgentID)
			return err
		}, QuestionCancelled, `{"error":null,"result":{"action":"cancel"}}`},
		{"peer withdrawal", []string{"FAKEACP_QUESTION_WITHDRAW=30ms"}, nil, QuestionWithdrawn, `{"error":{"code":-32800,"message":"request cancelled"},"result":null}`},
		{"turn ends while held", []string{"FAKEACP_QUESTION_ABANDON=1"}, nil, QuestionWithdrawn, `{"error":null,"result":{"action":"cancel"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, kv := range tc.env {
				if k, v, _ := strings.Cut(kv, "="); k == "CHUCK_QUESTION_TIMEOUT" {
					t.Setenv(k, v)
				}
			}
			r := startQuestionAgent(t, "question", false, tc.env...)
			q := r.ask(t)
			if tc.act != nil {
				if err := tc.act(r, q); err != nil {
					t.Fatalf("act: %v", err)
				}
			}
			if d := r.resolved(t); d.QuestionID != q.QuestionID || d.Outcome != tc.outcome || d.Answers != nil {
				t.Fatalf("resolved = %+v, want %s", d, tc.outcome)
			}
			waitForEvent(t, r.ch, EvTurnEnd)
			if got := r.replies(t, 1); got[0] != tc.reply {
				t.Fatalf("peer reply = %s, want %s", got[0], tc.reply)
			}
			waitTurnSettled(t, r.c, r.h.AgentID)
			if st := r.status(t); st.State == "waiting_input" {
				t.Fatalf("status still waiting_input after %s", tc.name)
			}
			if _, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "skip", nil); err == nil {
				t.Fatal("resolved question accepted a late skip")
			}
		})
	}
}

// Answer and timeout race for the same question: exactly one outcome is
// recorded and the peer receives exactly one reply (INV §5).
func TestQuestionAnswerTimeoutRaceHasOneWinner(t *testing.T) {
	for i := range 8 {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			t.Setenv("CHUCK_QUESTION_TIMEOUT", "40ms")
			r := startQuestionAgent(t, "question", false)
			q := r.ask(t)
			time.Sleep(time.Duration(30+i*2) * time.Millisecond)
			_, answerErr := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"a"`)})
			d := r.resolved(t)
			waitForEvent(t, r.ch, EvTurnEnd)
			switch d.Outcome {
			case QuestionAnswered:
				if answerErr != nil {
					t.Fatalf("answered but submit failed: %v", answerErr)
				}
			case QuestionTimedOut:
				if answerErr == nil {
					t.Fatal("timed out but submit reported success")
				}
			default:
				t.Fatalf("outcome = %s", d.Outcome)
			}
			time.Sleep(20 * time.Millisecond)
			if got := r.replies(t, 1); len(got) != 1 {
				t.Fatalf("peer got %d replies: %v", len(got), got)
			}
		})
	}
}

// An answer racing Cancel, the peer's withdrawal or process exit records one
// outcome, and the peer never gets two replies (TS-04.R118, INV §5).
func TestQuestionAnswerRacesHaveOneWinner(t *testing.T) {
	kill := func(r questionRig) {
		as, err := r.c.lookup(r.h.AgentID)
		if err != nil {
			return
		}
		as.mu.Lock()
		proc := as.cmd.Process
		as.mu.Unlock()
		_ = proc.Kill()
	}
	cases := []struct {
		name  string
		env   []string
		race  func(r questionRig)
		loser string
	}{
		{"cancel", nil, func(r questionRig) { _, _ = r.c.Cancel(context.Background(), r.h.AgentID) }, QuestionCancelled},
		{"withdrawal", []string{"FAKEACP_QUESTION_WITHDRAW=40ms"}, func(questionRig) {}, QuestionWithdrawn},
		{"process exit", nil, kill, QuestionCancelled},
	}
	for _, tc := range cases {
		for i := range 4 {
			t.Run(tc.name+"/"+string(rune('a'+i)), func(t *testing.T) {
				r := startQuestionAgent(t, "question", false, tc.env...)
				q := r.ask(t)
				time.Sleep(time.Duration(34+i*3) * time.Millisecond)
				var wg sync.WaitGroup
				wg.Go(func() { tc.race(r) })
				_, answerErr := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"a"`)})
				wg.Wait()
				var outcomes []string
				for _, ev := range drainTurn(t, r.ch) {
					if ev.Type == EvQuestionResolved {
						var d QuestionResolvedData
						_ = json.Unmarshal(ev.Data, &d)
						outcomes = append(outcomes, d.Outcome)
					}
				}
				if len(outcomes) != 1 || (outcomes[0] != QuestionAnswered && outcomes[0] != tc.loser) {
					t.Fatalf("outcomes = %v", outcomes)
				}
				if (outcomes[0] == QuestionAnswered) != (answerErr == nil) {
					t.Fatalf("outcome %s with submit error %v", outcomes[0], answerErr)
				}
				time.Sleep(20 * time.Millisecond)
				raw, _ := os.ReadFile(r.log)
				if n := bytes.Count(raw, []byte("\n")); n > 1 {
					t.Fatalf("peer got %d replies: %s", n, raw)
				}
			})
		}
	}
}

// Stop and process exit resolve a held question as cancelled (TS-02.R71).
func TestQuestionCancelledByStopAndExit(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		r := startQuestionAgent(t, "question", false)
		q := r.ask(t)
		if err := r.c.Stop(context.Background(), r.h.AgentID); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if d := r.resolved(t); d.QuestionID != q.QuestionID || d.Outcome != QuestionCancelled {
			t.Fatalf("resolved = %+v", d)
		}
	})
	t.Run("process exit", func(t *testing.T) {
		r := startQuestionAgent(t, "question", false)
		q := r.ask(t)
		as, err := r.c.lookup(r.h.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		as.mu.Lock()
		proc := as.cmd.Process
		as.mu.Unlock()
		_ = proc.Kill()
		if d := r.resolved(t); d.QuestionID != q.QuestionID || d.Outcome != QuestionCancelled {
			t.Fatalf("resolved = %+v", d)
		}
	})
}

// FS-03.R125: an unrenderable form is declined with exactly one notice and no
// card, and the agent never waits on it.
func TestUnrenderableQuestionDeclinedWithOneNotice(t *testing.T) {
	r := startQuestionAgent(t, "question", false,
		`FAKEACP_QUESTION={"mode":"form","message":"m","requestedSchema":{"type":"object","properties":{"a":{"type":"string","pattern":"^x"}}}}`)
	if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
		t.Fatal(err)
	}
	evs := drainTurn(t, r.ch)
	notices := 0
	for _, ev := range evs {
		switch ev.Type {
		case EvQuestionRequest:
			t.Fatal("unrenderable question projected")
		case EvNotice:
			var n NoticeData
			_ = json.Unmarshal(ev.Data, &n)
			if n.Title != "Question not shown" || n.Severity != "info" || n.Description != "This agent asked for input Chuck cannot display." {
				t.Fatalf("notice = %+v", n)
			}
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("notices = %d, want 1", notices)
	}
	if got := r.replies(t, 1); got[0] != `{"error":null,"result":{"action":"decline"}}` {
		t.Fatalf("peer reply = %s", got[0])
	}
}

// TS-04.R119: Codex ACP 2.13.0 sends async questions through the ordinary form
// capability. A decline or cancel would become model feedback, so even a
// renderable async form gets a -32602 error, one notice, and no card or waiter.
func TestAsyncQuestionRefusedWithError(t *testing.T) {
	asyncAsk := `{"sessionId":"s","mode":"form","message":"Codex keeps working while you answer. Your answer continues the conversation.",
"requestedSchema":{"type":"object","properties":{"pick":{"type":"string","title":"Which branch?","oneOf":[{"const":"main","title":"main"}]}}},
"_meta":{"codex":{"delivery":"async"}}}`
	r := startQuestionAgent(t, "question", false, "FAKEACP_QUESTION="+asyncAsk)
	if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
		t.Fatal(err)
	}
	notices := 0
	for _, ev := range drainTurn(t, r.ch) {
		switch ev.Type {
		case EvQuestionRequest:
			t.Fatal("async question projected")
		case EvNotice:
			var n NoticeData
			_ = json.Unmarshal(ev.Data, &n)
			if n.Title != "Question not shown" {
				t.Fatalf("notice = %+v", n)
			}
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("notices = %d, want 1", notices)
	}
	if got := r.replies(t, 1); got[0] != `{"error":{"code":-32602,"message":"Chuck does not support async questions"},"result":null}` {
		t.Fatalf("peer reply = %s", got[0])
	}
	if pending := r.c.PendingQuestions(r.h.AgentID); len(pending) != 0 {
		t.Fatalf("pending questions = %+v", pending)
	}
}

// TS-04.R118/R119: only the exact async marker is refused; other optional
// metadata shapes leave a blocking form renderable.
func TestQuestionMetadataOtherThanAsyncIsIgnored(t *testing.T) {
	for _, meta := range []string{`{"codex":{"delivery":false}}`, `{"codex":{"delivery":"sync"}}`, `{"codex":"x"}`, `"x"`, `null`} {
		t.Run(meta, func(t *testing.T) {
			ask := `{"sessionId":"s","mode":"form","message":"m",
"requestedSchema":{"type":"object","properties":{"pick":{"type":"string","title":"Which branch?","oneOf":[{"const":"main","title":"main"}]}}},
"_meta":` + meta + `}`
			r := startQuestionAgent(t, "question", false, "FAKEACP_QUESTION="+ask)
			if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
				t.Fatal(err)
			}
			waitForEvent(t, r.ch, EvQuestionRequest)
			if pending := r.c.PendingQuestions(r.h.AgentID); len(pending) != 1 {
				t.Fatalf("pending questions = %+v", pending)
			}
		})
	}
}

// A URL-mode request is declined with no card and no notice.
func TestURLElicitationDeclinedSilently(t *testing.T) {
	r := startQuestionAgent(t, "question", false,
		`FAKEACP_QUESTION={"mode":"url","message":"sign in","url":"https://example.com","elicitationId":"e1"}`)
	if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
		t.Fatal(err)
	}
	for _, ev := range drainTurn(t, r.ch) {
		if ev.Type == EvQuestionRequest || ev.Type == EvNotice {
			t.Fatalf("url elicitation produced %s", ev.Type)
		}
	}
	if got := r.replies(t, 1); got[0] != `{"error":null,"result":{"action":"decline"}}` {
		t.Fatalf("peer reply = %s", got[0])
	}
}

// A native child's question is held under the child's scope with its
// composite tool-call id (TS-04.R63/R118).
func TestChildQuestionIsHeldInChildScope(t *testing.T) {
	r := startQuestionAgent(t, "subagent_flow", false, "FAKEACP_CAPS=1", "FAKEACP_CHILD_QUESTION=1")
	if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "spawn"); err != nil {
		t.Fatal(err)
	}
	ev := waitForEvent(t, r.ch, EvQuestionRequest)
	var q QuestionRequestData
	_ = json.Unmarshal(ev.Data, &q)
	if ev.ActivityID == "" || q.ToolCallID != ev.ActivityID+"/tc_1" {
		t.Fatalf("child question activity=%q tool_call=%q", ev.ActivityID, q.ToolCallID)
	}
	if _, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{"choice": json.RawMessage(`"a"`)}); err != nil {
		t.Fatal(err)
	}
	res := waitForEvent(t, r.ch, EvQuestionResolved)
	if res.ActivityID != ev.ActivityID {
		t.Fatalf("resolution scope %q, request scope %q", res.ActivityID, ev.ActivityID)
	}
	waitForEvent(t, r.ch, EvTurnEnd)
}

// FS-03.R129: a secret value reaches the peer and nowhere else — not the
// journal, the published events, the pending projection or the log.
func TestSecretAnswerReachesOnlyThePeer(t *testing.T) {
	logs := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	r := startQuestionAgent(t, "question", false, "FAKEACP_QUESTION="+codexAsk)
	q := r.ask(t)
	raw, _ := json.Marshal(r.c.PendingQuestions(r.h.AgentID))
	if bytes.Contains(raw, []byte("leaked-default")) {
		t.Fatalf("pending projection carries secret default: %s", raw)
	}
	const secret = "s3cr3t-value-xyz"
	_, err := r.c.AnswerQuestion(context.Background(), r.h.AgentID, q.QuestionID, "answer", map[string]json.RawMessage{
		"pick": json.RawMessage(`"main"`), "token": json.RawMessage(`"` + secret + `"`)})
	if err != nil {
		t.Fatal(err)
	}
	d := r.resolved(t)
	if hidden, _ := d.Answers["token"].(map[string]any); hidden["hidden"] != true {
		t.Fatalf("recorded token = %#v", d.Answers["token"])
	}
	waitForEvent(t, r.ch, EvTurnEnd)
	if got := r.replies(t, 1); !strings.Contains(got[0], secret) {
		t.Fatalf("peer did not receive the secret: %s", got[0])
	}
	_ = r.c.Stop(context.Background(), r.h.AgentID)
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), "leaked-default") {
		t.Fatal("secret reached the log")
	}
	if !strings.Contains(logs.String(), "question resolved") {
		t.Fatalf("no resolution log line: %s", logs.String())
	}
	_ = filepath.WalkDir(r.home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(path)
		if bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte("leaked-default")) {
			t.Errorf("secret persisted in %s", path)
		}
		return nil
	})
}

// heldQuestionWriter holds the question_request append until released, then
// fails it or lets it through; every other event appends normally.
type heldQuestionWriter struct {
	entered chan struct{}
	release chan error
}

func (w *heldQuestionWriter) Append(ev Event) error {
	if ev.Type != EvQuestionRequest {
		return nil
	}
	close(w.entered)
	return <-w.release
}
func (w *heldQuestionWriter) Sync() error    { return nil }
func (w *heldQuestionWriter) Close() error   { return nil }
func (w *heldQuestionWriter) NextSeq() int64 { return 1 }
func (w *heldQuestionWriter) Discard() error { return nil }

// QUESTION-PUBLISHED-1 (TS-03.R97, TS-04.R118, INV §15): a question whose
// request is still being written, or failed to be written, is never in the
// pending projection; a committed request is pending by the time its event
// is published.
func TestQuestionPendingOnlyAfterCommit(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail error
	}{{"commit fails", errors.New("disk full")}, {"commit succeeds", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			r := startQuestionAgent(t, "question", false)
			r.c.mu.Lock()
			as := r.c.agents[r.h.AgentID]
			r.c.mu.Unlock()
			w := &heldQuestionWriter{entered: make(chan struct{}), release: make(chan error, 1)}
			as.journal.Attach(w, &removalIndexer{})
			// Release the held append on any early failure so Stop can drain.
			t.Cleanup(func() {
				select {
				case w.release <- errors.New("test ended"):
				default:
				}
			})
			if err := r.c.SendPrompt(context.Background(), r.h.AgentID, "ask me"); err != nil {
				t.Fatalf("SendPrompt: %v", err)
			}
			select {
			case <-w.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("question append never started")
			}
			if got := r.c.PendingQuestions(r.h.AgentID); len(got) != 0 {
				t.Fatalf("pending during held append = %+v", got)
			}
			// ARCH-POST027-2: no waiting status (and so no attention or
			// auto-open) before the request commits.
			if st := r.status(t); st.State == "waiting_input" {
				t.Fatalf("status during held append = %+v", st)
			}
			w.release <- tc.fail
			if tc.fail != nil {
				if got := r.replies(t, 1); got[0] != `{"error":null,"result":{"action":"decline"}}` {
					t.Fatalf("peer reply = %s", got[0])
				}
				if got := r.c.PendingQuestions(r.h.AgentID); len(got) != 0 {
					t.Fatalf("pending after failed append = %+v", got)
				}
				if st := r.status(t); st.State == "waiting_input" || IsGateTrace(st.LastTrace) {
					t.Fatalf("status after declined question = %+v", st)
				}
				return
			}
			ev := waitForEvent(t, r.ch, EvQuestionRequest)
			var q QuestionRequestData
			_ = json.Unmarshal(ev.Data, &q)
			if got := r.c.PendingQuestions(r.h.AgentID); len(got) != 1 || got[0].QuestionID != q.QuestionID {
				t.Fatalf("pending after published request = %+v", got)
			}
			// The committed question's waiting status carries the gate trace
			// the bus uses to withhold the generic notification.
			deadline := time.Now().Add(3 * time.Second)
			for st := r.status(t); st.State != "waiting_input" || !IsGateTrace(st.LastTrace); st = r.status(t) {
				if time.Now().After(deadline) {
					t.Fatalf("status after committed question = %+v", st)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
