package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func questionServer(t *testing.T, env map[string]string) (*Server, *httptest.Server, <-chan sseFrame) {
	t.Helper()
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "question")
	for k, v := range env {
		t.Setenv(k, v)
	}
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	select {
	case <-frames:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial frame")
	}
	return srv, ts, frames
}

func askOverHTTP(t *testing.T, ts *httptest.Server, frames <-chan sseFrame) (string, runtime.QuestionRequestData) {
	t.Helper()
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "ask"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d: %s", resp.StatusCode, body)
	}
	ev := waitForEventType(t, frames, runtime.EvQuestionRequest)
	var q runtime.QuestionRequestData
	if err := json.Unmarshal(ev.Data, &q); err != nil {
		t.Fatal(err)
	}
	return agentID, q
}

func pendingOverHTTP(t *testing.T, ts *httptest.Server, agentID, query string) []runtime.QuestionRequestData {
	t.Helper()
	resp, body := getJSON(t, ts.URL+"/api/sessions/"+agentID+"/transcript"+query)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("transcript = %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Pending *[]runtime.QuestionRequestData `json:"pending_questions"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Pending == nil {
		t.Fatalf("transcript lacks pending_questions: %s", body)
	}
	return *out.Pending
}

func TestAsyncQuestionHistoryKeepsOutcomeOutsidePage(t *testing.T) {
	s := testServer(t, true)
	id := seedHookAgent(t, s)
	q := runtime.QuestionRequestData{QuestionID: "q_paged", Delivery: "async", Message: "Which files?"}
	writeSessionTranscript(t, s, id, transcriptEvent(t, id, 1, runtime.EvQuestionRequest, q)+
		transcriptEvent(t, id, 2, runtime.EvTurnEnd, runtime.TurnEndData{})+
		transcriptEvent(t, id, 3, runtime.EvQuestionResolved, runtime.QuestionResolvedData{QuestionID: q.QuestionID, Outcome: runtime.QuestionSkipped}))
	route := s.routes()
	url := "http://localhost/api/sessions/" + id
	read := func(path string) (int, []byte) {
		w := httptest.NewRecorder()
		route.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url+path, nil))
		return w.Code, w.Body.Bytes()
	}
	code, body := read("/question?question_id=" + q.QuestionID)
	var exact struct {
		Resolution runtime.QuestionResolvedData `json:"resolution"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &exact) != nil || exact.Resolution.Outcome != runtime.QuestionSkipped {
		t.Fatalf("exact question = %d: %s", code, body)
	}
	code, body = read("/transcript?limit=1&before_seq=2")
	var page struct {
		Events []runtime.Event `json:"events"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &page) != nil || len(page.Events) != 1 || page.Events[0].Seq != 1 {
		t.Fatalf("transcript page = %d: %s", code, body)
	}
	var card struct {
		Resolved string `json:"resolved"`
	}
	if err := json.Unmarshal(page.Events[0].Data, &card); err != nil || card.Resolved != exact.Resolution.Outcome {
		t.Fatalf("paged outcome = %q, exact = %q, unmarshal error = %v", card.Resolved, exact.Resolution.Outcome, err)
	}
}

func TestAsyncQuestionHistoryBindsLegacyAnswerPromptByReceipt(t *testing.T) {
	s := testServer(t, true)
	id := seedHookAgent(t, s)
	receipt := state.AttachmentReceipt{AgentID: id, RequestID: "answer_legacy", Action: "prompt"}
	if ok, err := s.stateStore.ClaimQuestionInput(t.Context(), receipt, "q_legacy", "t_legacy"); err != nil || !ok {
		t.Fatalf("claim legacy receipt = %v, %v", ok, err)
	}
	if ok, err := s.stateStore.MarkChatInputWriting(id, receipt.RequestID, "t_legacy"); err != nil || !ok {
		t.Fatalf("mark legacy receipt = %v, %v", ok, err)
	}
	text := "Answer to your questions:\n[]"
	writeSessionTranscript(t, s, id, transcriptEvent(t, id, 1, runtime.EvUserPrompt, runtime.UserPromptData{
		RequestID: receipt.RequestID, Text: text, Delivery: runtime.PromptPendingWrite,
	})+transcriptEvent(t, id, 2, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: receipt.RequestID})+
		transcriptEvent(t, id, 3, runtime.EvUserPrompt, runtime.UserPromptData{RequestID: "answer_ordinary", Text: text}))
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/api/sessions/"+id+"/transcript?limit=3", nil))
	var page struct {
		Events []runtime.Event `json:"events"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("transcript = %d: %s", w.Code, w.Body.String())
	}
	got := make(map[string]string)
	for _, ev := range page.Events {
		if ev.Type == runtime.EvUserPrompt {
			var prompt runtime.UserPromptData
			if err := json.Unmarshal(ev.Data, &prompt); err != nil {
				t.Fatal(err)
			}
			got[prompt.RequestID] = prompt.QuestionID
		}
	}
	if len(got) != 2 || got["answer_legacy"] != "q_legacy" || got["answer_ordinary"] != "" {
		t.Fatalf("projected prompt question IDs = %v", got)
	}
}

// FS-03.A98/A100, TS-03.R97: status codes, projection in both reads and the
// single-winner claim at the HTTP boundary.
func TestQuestionRouteContract(t *testing.T) {
	_, ts, frames := questionServer(t, nil)
	agentID, q := askOverHTTP(t, ts, frames)
	url := ts.URL + "/api/sessions/" + agentID + "/question"

	for _, query := range []string{"", "?limit=5"} {
		if got := pendingOverHTTP(t, ts, agentID, query); len(got) != 1 || got[0].QuestionID != q.QuestionID {
			t.Fatalf("pending%s = %+v", query, got)
		}
	}
	var target struct {
		Question   runtime.QuestionRequestData   `json:"question"`
		Resolution *runtime.QuestionResolvedData `json:"resolution"`
	}
	if resp, raw := getJSON(t, url+"?question_id="+q.QuestionID); resp.StatusCode != http.StatusOK ||
		json.Unmarshal(raw, &target) != nil || target.Question.QuestionID != q.QuestionID || target.Resolution != nil {
		t.Fatalf("live exact question = %d: %s", resp.StatusCode, raw)
	}

	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader("{not json"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed = %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()
	if resp, _ := post(t, ts.URL+"/api/sessions/a_missing/question", map[string]any{"question_id": q.QuestionID, "action": "skip"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown agent = %d", resp.StatusCode)
	}
	for _, body := range []map[string]any{
		{"question_id": q.QuestionID, "action": "maybe"},
		{"question_id": q.QuestionID, "action": "answer", "answers": map[string]any{"nope": "x"}},
		{"question_id": q.QuestionID, "action": "answer", "answers": map[string]any{}},
		{"question_id": q.QuestionID, "action": "answer", "answers": map[string]any{"choice": "z"}},
	} {
		resp, raw := post(t, url, body)
		if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, raw) != runtime.CodeInvalidAnswer || !strings.Contains(string(raw), `"field"`) {
			t.Fatalf("invalid %v = %d %s", body, resp.StatusCode, raw)
		}
	}
	// A permission decision never claims a question.
	if resp, _ := post(t, ts.URL+"/api/sessions/"+agentID+"/permission", map[string]string{"tool_call_id": q.QuestionID, "decision": "approve"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("permission with question id = %d", resp.StatusCode)
	}

	// Two clients race to answer; exactly one wins.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Go(func() {
			resp, _ := post(t, url, map[string]any{"question_id": q.QuestionID, "action": "answer", "answers": map[string]any{"choice": "a"}})
			codes[i] = resp.StatusCode
		})
	}
	wg.Wait()
	if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
		t.Fatalf("racing answers = %v, want one 200 and one 409", codes)
	}
	ev := waitForEventType(t, frames, runtime.EvQuestionResolved)
	var d runtime.QuestionResolvedData
	_ = json.Unmarshal(ev.Data, &d)
	if d.Outcome != runtime.QuestionAnswered {
		t.Fatalf("resolved = %+v", d)
	}
	if got := pendingOverHTTP(t, ts, agentID, ""); len(got) != 0 {
		t.Fatalf("pending after answer = %+v", got)
	}
	if resp, raw := getJSON(t, url+"?question_id="+q.QuestionID); resp.StatusCode != http.StatusOK ||
		json.Unmarshal(raw, &target) != nil || target.Question.QuestionID != q.QuestionID ||
		target.Resolution == nil || target.Resolution.Outcome != runtime.QuestionAnswered {
		t.Fatalf("closed exact question = %d: %s", resp.StatusCode, raw)
	}
	if resp, _ := post(t, url, map[string]any{"question_id": q.QuestionID, "action": "skip"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("late skip = %d", resp.StatusCode)
	}
}

// A held question raises question_required naming only the agent; the
// question text never reaches the notification (FS-03.R128).
func TestQuestionNotificationCarriesNoQuestionText(t *testing.T) {
	_, ts, frames := questionServer(t, nil)
	_, question := askOverHTTP(t, ts, frames)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f := <-frames:
			if f.event != "notification" {
				continue
			}
			var env struct {
				Data map[string]any `json:"data"`
			}
			_ = json.Unmarshal(f.data, &env)
			if env.Data["notification_type"] != "question_required" {
				continue
			}
			if strings.Contains(string(f.data), "Pick one") || env.Data["body"] != "" || !strings.HasSuffix(env.Data["title"].(string), " has a question") {
				t.Fatalf("question notification = %s", f.data)
			}
			if env.Data["question_id"] != question.QuestionID {
				t.Fatalf("notification question ID = %v, want %s", env.Data["question_id"], question.QuestionID)
			}
			return
		case <-deadline:
			t.Fatal("no question_required notification")
		}
	}
}

// TS-13.R33/FS-03.R128: a held question is phone attention as "has a question",
// keeps the Mac awake, pushes without its text under the permission mute, and
// is answerable by a paired phone only, with the first answer winning.
func TestQuestionReachesPairedPhone(t *testing.T) {
	srv, ts, frames := questionServer(t, nil)
	agentID, q := askOverHTTP(t, ts, frames)

	var item attentionItem
	deadline := time.Now().Add(5 * time.Second)
	for {
		lists, err := srv.attention()
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range lists.NeedsYou {
			if it.ID == agentID {
				item = it
			}
		}
		if item.Reason == reasonAgentQuestion || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if item.Reason != reasonAgentQuestion || item.QuestionID != q.QuestionID {
		t.Fatalf("needs you item = %+v, want %q", item, reasonAgentQuestion)
	}
	if !srv.workActive() {
		t.Fatal("keep-awake ignores a pending question")
	}
	note := noteFor(item)
	if !strings.HasSuffix(note.Body, " has a question") || strings.Contains(note.Body, q.Message) || note.URL != "/agent/"+agentID {
		t.Fatalf("push note = %+v", note)
	}
	if pushMuteType(item) != "permission_required" {
		t.Fatalf("question mute type = %q", pushMuteType(item))
	}

	h := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, srv, "d1", "n")
	revoked := pairTestDevice(t, srv, "d2", "n")
	if err := srv.stateStore.DeleteRemoteDevice("d2"); err != nil {
		t.Fatal(err)
	}
	viaPhone := func(body, cookie string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, phoneRequest(http.MethodPost, "/api/sessions/"+agentID+"/question", body, cookie))
		return rec
	}
	skip := `{"question_id":"` + q.QuestionID + `","action":"skip"}`
	for name, cookie := range map[string]string{"unpaired": "", "revoked": revoked} {
		if rec := viaPhone(skip, cookie); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s phone = %d %s", name, rec.Code, rec.Body)
		}
	}
	for name, cookie := range map[string]string{"paired": token, "unpaired": "", "revoked": revoked} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, phoneRequest(http.MethodGet, "/api/sessions/"+agentID+"/question?question_id="+q.QuestionID, "", cookie))
		if name == "paired" {
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), q.QuestionID) {
				t.Fatalf("paired question read = %d %s", rec.Code, rec.Body)
			}
		} else if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s question read = %d %s", name, rec.Code, rec.Body)
		}
	}
	// The desktop answers first; the paired phone loses the race and claims nothing.
	if resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/question", map[string]any{"question_id": q.QuestionID, "action": "answer", "answers": map[string]any{"choice": "a"}}); resp.StatusCode != http.StatusOK {
		t.Fatalf("desktop answer = %d %s", resp.StatusCode, body)
	}
	if rec := viaPhone(skip, token); rec.Code != http.StatusConflict {
		t.Fatalf("phone after desktop = %d %s", rec.Code, rec.Body)
	}
	ev := waitForEventType(t, frames, runtime.EvQuestionResolved)
	var d runtime.QuestionResolvedData
	_ = json.Unmarshal(ev.Data, &d)
	if d.Outcome != runtime.QuestionAnswered {
		t.Fatalf("resolved = %+v, want the desktop's answer", d)
	}
}

// A paired phone's answer reaches the runtime through the same handler.
func TestPairedPhoneAnswersQuestion(t *testing.T) {
	srv, ts, frames := questionServer(t, nil)
	agentID, q := askOverHTTP(t, ts, frames)
	h := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, srv, "d1", "n")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, phoneRequest(http.MethodPost, "/api/sessions/"+agentID+"/question", `{"question_id":"`+q.QuestionID+`","action":"answer","answers":{"choice":"z"}}`, token))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("phone invalid answer = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, phoneRequest(http.MethodPost, "/api/sessions/"+agentID+"/question", `{"question_id":"`+q.QuestionID+`","action":"answer","answers":{"choice":"a"}}`, token))
	if rec.Code != http.StatusOK {
		t.Fatalf("phone answer = %d %s", rec.Code, rec.Body)
	}
	if got := pendingOverHTTP(t, ts, agentID, ""); len(got) != 0 {
		t.Fatalf("pending after phone answer = %+v", got)
	}
}
