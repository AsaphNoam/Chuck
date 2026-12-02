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
	if resp, _ := post(t, url, map[string]any{"question_id": q.QuestionID, "action": "skip"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("late skip = %d", resp.StatusCode)
	}
}

// A held question raises question_required naming only the agent; the
// question text never reaches the notification (FS-03.R128).
func TestQuestionNotificationCarriesNoQuestionText(t *testing.T) {
	_, ts, frames := questionServer(t, nil)
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "ask"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d: %s", resp.StatusCode, body)
	}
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
			return
		case <-deadline:
			t.Fatal("no question_required notification")
		}
	}
}
