package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-02.A74, TS-13.R36 — a paired phone opening the chat clears the marker the
// desktop snapshot carries; bad input and unknown agents change nothing.
func TestOpenedRoute(t *testing.T) {
	s := testServer(t, true)
	now := time.Now()
	if err := s.stateStore.WriteAgent(state.Agent{AgentID: "a_1", Name: "Atlas", Role: "r", Project: "my-app", Backend: "claude", Model: "m", Interface: "chat", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.BeginConversationTurn("a_1", "t1", state.TurnOrigin{Generation: "g", Kind: state.TurnOriginPerson}); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.EndConversationTurn("a_1", state.TurnEnd{Generation: "g", TurnID: "t1", Outcome: "completed"}); err != nil {
		t.Fatal(err)
	}
	marked, err := s.stateMgr.Touch("a_1")
	if err != nil || marked.NewReplyAt == 0 {
		t.Fatalf("no marker to open: %+v %v", marked.NewReplyAt, err)
	}
	phone := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, s, "d1", "n")
	post := func(id, body string) int {
		rec := httptest.NewRecorder()
		phone.ServeHTTP(rec, phoneRequest(http.MethodPost, "/api/sessions/"+id+"/opened", body, token))
		return rec.Code
	}
	for _, c := range []struct {
		id, body string
		want     int
	}{{"a_1", `{}`, 422}, {"a_1", `{"replied_at":-1}`, 422}, {"a_1", `{"replied_at":1,"name":"x"}`, 400}, {"gone", `{"replied_at":1}`, 404}} {
		if got := post(c.id, c.body); got != c.want {
			t.Errorf("opened %s %s = %d, want %d", c.id, c.body, got, c.want)
		}
	}
	published := func() int64 {
		for _, update := range s.eventBus.Snapshot() {
			if update.AgentID == "a_1" {
				return update.NewReplyAt
			}
		}
		return -1
	}
	if published() != marked.NewReplyAt {
		t.Fatal("a refused request changed the marker")
	}
	body, _ := json.Marshal(map[string]int64{"replied_at": marked.NewReplyAt})
	if got := post("a_1", string(body)); got != http.StatusNoContent || published() != 0 {
		t.Fatalf("opened = %d, marker %d", got, published())
	}
}

// FS-02.R91 — only text a person sent counts, whatever carried it.
func TestLastUserMessage(t *testing.T) {
	long := strings.Repeat("é", 300)
	for name, c := range map[string]struct{ typ, data, activity, want string }{
		"prompt":         {runtime.EvUserPrompt, `{"text":" Fix\n  this "}`, "", "Fix this"},
		"legacy Status":  {runtime.EvUserPrompt, `{"text":"Report progress","status_check":true}`, "", ""},
		"bounded":        {runtime.EvUserPrompt, `{"text":"` + long + `"}`, "", long[:240*len("é")]},
		"unsettled":      {runtime.EvUserPrompt, `{"text":"x","steer_pending":true}`, "", ""},
		"answer":         {runtime.EvUserPrompt, `{"text":"x","question_id":"q"}`, "", ""},
		"child activity": {runtime.EvUserPrompt, `{"text":"x"}`, "act", ""},
		"steer accepted": {runtime.EvSteerResolution, `{"outcome":"accepted","prompt":{"text":"Also this"}}`, "", "Also this"},
		"steer refused":  {runtime.EvSteerResolution, `{"outcome":"rejected","prompt":{"text":"x"}}`, "", ""},
		"agent text":     {runtime.EvAssistantText, `{"delta":"x"}`, "", ""},
	} {
		got := lastUserMessage(runtime.Event{Type: c.typ, ActivityID: c.activity, Data: json.RawMessage(c.data)})
		if got != c.want {
			t.Errorf("%s = %q, want %q", name, got, c.want)
		}
	}
}

func TestHistoryRecencyIgnoresLegacyStatus(t *testing.T) {
	s := testServer(t, true)
	w, err := transcript.Open(s.configStore.Home(), "a_legacy", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`{"text":"Repair the card"}`, `{"text":"Report progress","status_check":true}`} {
		if err := w.Append(runtime.Event{Type: runtime.EvUserPrompt, Data: json.RawMessage(data)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_, text := s.historyRecency(context.Background(), "a_legacy")
	if text != "Repair the card" {
		t.Fatalf("replayed card text = %q", text)
	}
}
