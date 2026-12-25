package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const pendingQuestionFixture = `{"agent_id":"a","events":[],"pending_questions":[{"question_id":"q_1","message":"m","expires_at":"t",
"fields":[{"key":"choice","kind":"single","required":true,"secret":false},{"key":"tags","kind":"multi","required":false,"secret":false},
{"key":"n","kind":"integer","required":false,"secret":false},{"key":"ok","kind":"boolean","required":false,"secret":false},
{"key":"token","kind":"text","required":false,"secret":true}]}]}`

// questionDashboard answers the windowed transcript read with one pending
// question and records each POST /question body.
func questionDashboard(t *testing.T, status int, reply string) (*[]map[string]any, func()) {
	return questionDashboardWithFixture(t, status, reply, pendingQuestionFixture)
}

func questionDashboardWithFixture(t *testing.T, status int, reply, fixture string) (*[]map[string]any, func()) {
	t.Helper()
	var posts []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/sessions/a/transcript" && r.URL.Query().Get("limit") == "1":
			_, _ = w.Write([]byte(fixture))
		case r.Method == "POST" && r.URL.Path == "/api/sessions/a/question":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			posts = append(posts, body)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(reply))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(500)
		}
	}))
	old := operatorClientFactory
	operatorClientFactory = func() (*operatorClient, error) {
		return &operatorClient{HTTP: server.Client(), BaseURL: server.URL}, nil
	}
	return &posts, func() { operatorClientFactory = old; server.Close() }
}

func TestOperatorAsyncQuestionModeIsExplicit(t *testing.T) {
	const fixture = `{"agent_id":"a","events":[],"pending_questions":[{"question_id":"q_1","delivery":"async","answer_mode":"follow_up","fields":[{"key":"choice","kind":"text"}]}]}`
	posts, done := questionDashboardWithFixture(t, 200, `{"question_id":"q_1","outcome":"answered"}`, fixture)
	defer done()
	args := []string{"answer", "a", "--question-id", "q_1", "--field", "choice=x"}
	if _, err := runAgentCmd("", args...); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCmd("", append(args, "--start-follow-up")...); err != nil {
		t.Fatal(err)
	}
	if len(*posts) != 2 || (*posts)[0]["answer_mode"] != "steer" || (*posts)[1]["answer_mode"] != "follow_up" {
		t.Fatalf("posted modes = %#v", *posts)
	}
}

func runAgentCmd(stdin string, args ...string) (string, error) {
	cmd := newOperatorAgentCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(append(args, "--json"))
	err := cmd.Execute()
	return out.String(), err
}

// FS-22.A11: list, answer with typed --field values, answer a secret from
// stdin, skip, and refuse a secret on the command line before any POST.
func TestOperatorQuestionCommands(t *testing.T) {
	posts, done := questionDashboard(t, 200, `{"question_id":"q_1","outcome":"answered"}`)
	defer done()

	out, err := runAgentCmd("", "questions", "a")
	if err != nil || !strings.Contains(out, `"q_1"`) {
		t.Fatalf("questions = %s, %v", out, err)
	}
	if _, err := runAgentCmd("", "answer", "a", "--question-id", "q_1", "--field", "choice=x", "--field", "tags=a", "--field", "tags=b", "--field", "n=3", "--field", "ok=true"); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCmd(`{"token":"s3cret"}`, "answer", "a", "--question-id", "q_1", "--answers-file", "-", "--field", "choice=x"); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCmd("", "skip-question", "a", "--question-id", "q_1"); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"question_id": "q_1", "action": "answer", "answers": map[string]any{"choice": "x", "tags": []any{"a", "b"}, "n": float64(3), "ok": true}},
		{"question_id": "q_1", "action": "answer", "answers": map[string]any{"choice": "x", "token": "s3cret"}},
		{"question_id": "q_1", "action": "skip"},
	}
	if !reflect.DeepEqual(*posts, want) {
		t.Fatalf("posts = %#v", *posts)
	}

	n := len(*posts)
	for _, args := range [][]string{
		{"answer", "a", "--question-id", "q_1", "--field", "token=s3cret"},
		{"answer", "a", "--question-id", "q_1", "--field", "nope=1"},
		{"answer", "a", "--question-id", "q_1", "--field", "n=three"},
		{"answer", "a", "--field", "choice=x"},
		{"skip-question", "a"},
	} {
		if _, err := runAgentCmd("", args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if len(*posts) != n {
		t.Fatalf("refused input still posted: %#v", (*posts)[n:])
	}
}

// A 409 or 422 exits nonzero, and a 422 names the field.
func TestOperatorQuestionRefusalsExitNonzero(t *testing.T) {
	for status, reply := range map[int]string{
		409: `{"error":{"code":"conflict","message":"that question is no longer pending"}}`,
		422: `{"error":{"code":"invalid_answer","message":"choice: not an offered option","details":{"field":"choice"}}}`,
	} {
		_, done := questionDashboard(t, status, reply)
		_, err := runAgentCmd("", "skip-question", "a", "--question-id", "q_1")
		done()
		var op *operatorError
		if !errors.As(err, &op) || op.ExitCode == 0 {
			t.Fatalf("%d: err = %v", status, err)
		}
		if status == 422 && !strings.Contains(op.Message, "choice") {
			t.Fatalf("422 message does not name the field: %q", op.Message)
		}
	}
}
