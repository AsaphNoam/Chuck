package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

type windowBody struct {
	Events            []runtime.Event `json:"events"`
	HasMore           *bool           `json:"has_more"`
	PendingPermission *runtime.Event  `json:"pending_permission"`
	LatestAssistant   string          `json:"latest_assistant"`
}

// seedWindowTranscript writes an agent whose transcript is far larger than a
// window: the pending permission and the latest reply sit before it, and
// filler events of fillerBytes each follow.
func seedWindowTranscript(t *testing.T, s *Server, id string, filler, fillerBytes int) {
	t.Helper()
	if err := s.stateStore.WriteAgent(state.Agent{AgentID: id, Role: "implementer", Project: "demo", Backend: "claude", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	w, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	add := func(typ, activity string, data any) {
		raw, _ := json.Marshal(data)
		if err := w.Append(runtime.Event{Type: typ, Data: raw, ActivityID: activity}); err != nil {
			t.Fatal(err)
		}
	}
	add(runtime.EvPermissionRequest, "", runtime.PermissionRequestData{ToolCallID: "p1", Name: "Bash"})
	add(runtime.EvPermissionRequest, "", runtime.PermissionRequestData{ToolCallID: "p2", Name: "Edit"})
	add(runtime.EvPermissionResolved, "", runtime.PermissionResolvedData{ToolCallID: "p1", Decision: "approve"})
	add(runtime.EvAssistantText, "", runtime.AssistantTextData{Delta: "Latest "})
	add(runtime.EvAssistantText, "", runtime.AssistantTextData{Delta: "reply"})
	add(runtime.EvAssistantText, "child-1", runtime.AssistantTextData{Delta: "child text"})
	for i := 0; i < filler; i++ {
		add(runtime.EvToolCall, "", map[string]string{"tool_call_id": fmt.Sprint("c", i), "title": strings.Repeat("x", fillerBytes)})
	}
}

func getWindow(t *testing.T, h http.Handler, r *http.Request) windowBody {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d %s", r.URL, rec.Code, rec.Body)
	}
	var body windowBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

// A windowed read returns a bounded tail with continuation, and still reports
// the pending permission and latest reply that fall before it (FS-20.R13).
func TestTranscriptWindowBoundsAndContinues(t *testing.T) {
	s := testServer(t, false)
	h := s.routes()
	seedWindowTranscript(t, s, "a_long", 1800, 10)
	const total = 1806

	full := getWindow(t, h, newLocalRequest(http.MethodGet, "/api/sessions/a_long/transcript", nil))
	if len(full.Events) != total || full.HasMore != nil {
		t.Fatalf("unwindowed read = %d events, has_more %v; want the whole transcript in the old shape", len(full.Events), full.HasMore)
	}

	page := getWindow(t, h, newLocalRequest(http.MethodGet, "/api/sessions/a_long/transcript?limit=100", nil))
	if len(page.Events) != 100 || page.Events[0].Seq != total-99 || page.Events[99].Seq != total || page.HasMore == nil || !*page.HasMore {
		t.Fatalf("latest window = %d events from seq %d, has_more %v", len(page.Events), page.Events[0].Seq, page.HasMore)
	}
	if page.PendingPermission == nil || !strings.Contains(string(page.PendingPermission.Data), `"p2"`) {
		t.Fatalf("pending_permission = %+v, want the unresolved p2 outside the window", page.PendingPermission)
	}
	if page.LatestAssistant != "Latest reply" {
		t.Fatalf("latest_assistant = %q", page.LatestAssistant)
	}

	// Walking before_seq back to the start covers every event exactly once.
	seen := map[int64]bool{}
	for _, ev := range page.Events {
		seen[ev.Seq] = true
	}
	for more := true; more; {
		before := page.Events[0].Seq
		page = getWindow(t, h, newLocalRequest(http.MethodGet, fmt.Sprintf("/api/sessions/a_long/transcript?limit=100&before_seq=%d", before), nil))
		if len(page.Events) == 0 || page.Events[len(page.Events)-1].Seq != before-1 {
			t.Fatalf("page before %d does not adjoin it: %d events", before, len(page.Events))
		}
		for _, ev := range page.Events {
			if seen[ev.Seq] {
				t.Fatalf("seq %d returned twice", ev.Seq)
			}
			seen[ev.Seq] = true
		}
		more = *page.HasMore
	}
	if len(seen) != total {
		t.Fatalf("continuation covered %d events, want %d", len(seen), total)
	}

	clamped := getWindow(t, h, newLocalRequest(http.MethodGet, "/api/sessions/a_long/transcript?limit=100000", nil))
	if len(clamped.Events) != transcriptWindowMax {
		t.Fatalf("clamped window = %d events, want %d", len(clamped.Events), transcriptWindowMax)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/sessions/a_long/transcript?limit=-1", nil))
	if errorCode(t, rec) != runtime.CodeValidation {
		t.Fatalf("negative limit = %d %s, want a validation error", rec.Code, rec.Body)
	}
}

func TestTranscriptWindowBoundsBytes(t *testing.T) {
	s := testServer(t, false)
	seedWindowTranscript(t, s, "a_big", 40, 100_000)
	page := getWindow(t, s.routes(), newLocalRequest(http.MethodGet, "/api/sessions/a_big/transcript?limit=500", nil))
	size := 0
	for _, ev := range page.Events {
		size += eventSize(ev)
	}
	if size > transcriptWindowMaxBytes || len(page.Events) >= 40 || !*page.HasMore {
		t.Fatalf("byte-bounded window = %d events, %d bytes, has_more %v", len(page.Events), size, *page.HasMore)
	}
	if page.PendingPermission == nil || page.LatestAssistant != "Latest reply" {
		t.Fatalf("byte-bounded window lost pending %v or latest %q", page.PendingPermission, page.LatestAssistant)
	}
}

// The tailnet listener windows a transcript read even when the phone names no
// limit, so no phone request can read the whole session (FS-20.R13).
func TestRemoteTranscriptIsAlwaysWindowed(t *testing.T) {
	s := testServer(t, true)
	seedWindowTranscript(t, s, "a_phone", 1800, 10)
	h := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	token := pairTestDevice(t, s, "d1", "node-phone")
	page := getWindow(t, h, phoneRequest(http.MethodGet, "/api/sessions/a_phone/transcript", "", token))
	if len(page.Events) != transcriptWindowDefault || page.HasMore == nil || !*page.HasMore {
		t.Fatalf("phone read = %d events, has_more %v; want the default window", len(page.Events), page.HasMore)
	}
}

// A phone page counts whole messages and starts at one, however many streamed
// fragments each holds; loopback readers keep every durable event (TS-13.R18).
func TestRemoteTranscriptPagesHoldWholeMessages(t *testing.T) {
	s := testServer(t, true)
	const id = "a_stream"
	seedWindowTranscript(t, s, id, 0, 0)
	w, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Latest reply", "child text"}
	for reply := 0; reply < 5; reply++ {
		// Two adjoining activities, then a tool call: fragments join only
		// within one activity's uninterrupted run.
		for _, activity := range []string{"", "child-2"} {
			text := ""
			for i := 0; i < 700; i++ {
				delta := fmt.Sprintf("%s%d.%d <é\n", activity, reply, i)
				text += delta
				raw, _ := json.Marshal(runtime.AssistantTextData{Delta: delta})
				if err := w.Append(runtime.Event{Type: runtime.EvAssistantText, Data: raw, ActivityID: activity}); err != nil {
					t.Fatal(err)
				}
			}
			want = append(want, text)
		}
		if err := w.Append(runtime.Event{Type: runtime.EvToolCall, Data: json.RawMessage(`{"tool_call_id":"c"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	h := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	token := pairTestDevice(t, s, "d1", "node-phone")
	texts := func(events []runtime.Event) (out []string) {
		for _, ev := range events {
			var d runtime.AssistantTextData
			if ev.Type == runtime.EvAssistantText && json.Unmarshal(ev.Data, &d) == nil {
				out = append(out, d.Delta)
			}
		}
		return out
	}

	// A two-event page always starts inside a fragment run in the raw log.
	var got []string
	query := "limit=2"
	for more := true; more; {
		page := getWindow(t, h, phoneRequest(http.MethodGet, "/api/sessions/"+id+"/transcript?"+query, "", token))
		if len(page.Events) == 0 || len(page.Events) > 2 {
			t.Fatalf("page %s = %d events", query, len(page.Events))
		}
		got = append(texts(page.Events), got...)
		// Reading on from a page's own start returns its first message whole.
		if first := page.Events[0]; first.Seq > 1 {
			again := getWindow(t, h, phoneRequest(http.MethodGet,
				fmt.Sprintf("/api/sessions/%s/transcript?since_seq=%d&before_seq=%d", id, first.Seq-1, page.Events[len(page.Events)-1].Seq+1), "", token))
			if again.Events[0].Seq != first.Seq || (len(page.Events) > 1 && string(again.Events[0].Data) != string(first.Data)) {
				t.Fatalf("reread from seq %d changed its first message", first.Seq)
			}
		}
		query = fmt.Sprintf("limit=2&before_seq=%d", page.Events[0].Seq)
		more = *page.HasMore
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pages held %d messages, want the %d whole ones", len(got), len(want))
	}

	raw := getWindow(t, s.routes(), newLocalRequest(http.MethodGet, "/api/sessions/"+id+"/transcript?limit=100", nil))
	if len(raw.Events) != 100 || raw.Events[98].Seq != raw.Events[99].Seq-1 {
		t.Fatalf("loopback window merged durable events: %d", len(raw.Events))
	}
}

// Escaped streamed text stays inside the wire budget and rejoins across
// durable cursors without losing or duplicating fragments (TS-13.R18).
func TestTranscriptWindowBoundsMergedText(t *testing.T) {
	s := testServer(t, true)
	const id = "a_escaped"
	seedWindowTranscript(t, s, id, 0, 0)
	w, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for i := range 200 {
		delta := fmt.Sprintf("%03d%s", i, strings.Repeat("<>&\n", 2500))
		want.WriteString(delta)
		raw, err := json.Marshal(runtime.AssistantTextData{Delta: delta})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Append(runtime.Event{Type: runtime.EvAssistantText, ActivityID: "stream", Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	h := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	token := pairTestDevice(t, s, "d1", "node-phone")
	var chunks []string
	for before := int64(0); ; {
		rec := httptest.NewRecorder()
		path := "/api/sessions/" + id + "/transcript?limit=500"
		if before > 0 {
			path += fmt.Sprintf("&before_seq=%d", before)
		}
		h.ServeHTTP(rec, phoneRequest(http.MethodGet, path, "", token))
		if rec.Code != http.StatusOK || rec.Body.Len() > 2<<20+1024 {
			t.Fatalf("page before %d: status %d, encoded size %d", before, rec.Code, rec.Body.Len())
		}
		var page windowBody
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Events) == 0 || page.HasMore == nil || (before > 0 && page.Events[0].Seq >= before) {
			t.Fatalf("invalid continuation before %d", before)
		}
		for i := len(page.Events) - 1; i >= 0; i-- {
			event := page.Events[i]
			if event.Type != runtime.EvAssistantText || event.ActivityID != "stream" {
				continue
			}
			var text runtime.AssistantTextData
			if err := json.Unmarshal(event.Data, &text); err != nil {
				t.Fatal(err)
			}
			chunks = append(chunks, text.Delta)
		}
		if !*page.HasMore {
			break
		}
		before = page.Events[0].Seq
	}
	slices.Reverse(chunks)
	if len(chunks) < 2 || strings.Join(chunks, "") != want.String() {
		t.Fatalf("%d chunks did not reassemble the original stream", len(chunks))
	}
}

// Keep the transcript and selected page fixed while growing the cursor table.
// Materializing all cursor rows makes either boundary's allocations scale.
func TestTurnDecorationDoesNotLoadUnrelatedCursors(t *testing.T) {
	s := testServer(t, true)
	const id = "a_cursor_history"
	seedWindowTranscript(t, s, id, 0, 0)
	meta := runtime.SessionMetaData{Role: "implementer", Project: "demo", Backend: "claude", Interface: "chat", SessionID: "native"}
	if err := s.indexer.UpsertSessionMeta(id, meta); err != nil {
		t.Fatal(err)
	}
	w, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	const firstEnd, lastEnd = 8, 4102
	addCursor := func(seq int64) {
		t.Helper()
		if err := s.stateStore.UpsertTurnCursor(state.TurnCursor{
			AgentID: id, PromptSeq: seq, SessionID: "native", CursorID: fmt.Sprintf("cursor-%d", seq), Fork: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	end := runtime.Event{AgentID: id, Type: runtime.EvTurnEnd, Data: json.RawMessage(`{"stop_reason":"end_turn"}`)}
	for seq := int64(firstEnd); seq <= lastEnd; seq += 2 {
		if err := w.Append(runtime.Event{Seq: seq - 1, Type: runtime.EvUserPrompt, Data: json.RawMessage(`{"text":"go"}`)}); err != nil {
			t.Fatal(err)
		}
		end.Seq, end.TurnStartSeq = seq, seq-1
		if err := w.Append(end); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	addCursor(firstEnd - 1)
	addCursor(lastEnd - 1)

	live, unsubscribe := s.eventBus.Subscribe()
	defer unsubscribe()
	publish := func() {
		s.publishHistory(end)
		ev := (<-live).Data.(runtime.Event)
		if ev.Outcome == "" || ev.Point == nil || !ev.Point.Fork.Available {
			t.Fatalf("live event lost its point or outcome: %+v", ev)
		}
	}
	const page = "/api/sessions/" + id + "/transcript?limit=1&before_seq=9"
	local := s.routes()
	remote := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	token := pairTestDevice(t, s, "d1", "node-phone")
	phonePage := func() {
		body := getWindow(t, remote, phoneRequest(http.MethodGet, page, "", token))
		if len(body.Events) != 1 || body.Events[0].Seq != firstEnd || body.Events[0].Outcome == "" {
			t.Fatalf("older phone page lost its event or outcome: %+v", body)
		}
	}
	liveBefore := testing.AllocsPerRun(5, publish)
	phoneBefore := testing.AllocsPerRun(5, phonePage)
	for seq := int64(firstEnd + 1); seq < lastEnd-1; seq += 2 {
		addCursor(seq)
	}
	liveAfter := testing.AllocsPerRun(5, publish)
	phoneAfter := testing.AllocsPerRun(5, phonePage)
	t.Logf("allocations with 2 then 2048 cursor rows: live %.0f -> %.0f, older phone page %.0f -> %.0f",
		liveBefore, liveAfter, phoneBefore, phoneAfter)
	if liveAfter > liveBefore+100 || phoneAfter > phoneBefore+100 {
		t.Fatal("decoration allocations grew with unrelated cursor rows")
	}

	desktop := getWindow(t, local, newLocalRequest(http.MethodGet, page, nil)).Events[0]
	phone := getWindow(t, remote, phoneRequest(http.MethodGet, page, "", token)).Events[0]
	if desktop.Point == nil || !desktop.Point.Fork.Available || desktop.Outcome != phone.Outcome {
		t.Fatalf("desktop point or common outcome changed: %+v", desktop)
	}
	if phone.Point != nil || phone.Fork != nil || phone.Target != nil {
		t.Fatalf("phone received unused fork affordances: %+v", phone)
	}
}

// TS-04.R94: a host-owned peer Stop request from an ended generation is never
// offered as actionable, while an ordinary request keeps its existing shape.
func TestTranscriptWindowFoldsEndedHostRequests(t *testing.T) {
	request := func(id, origin string) runtime.Event {
		raw, _ := json.Marshal(runtime.PermissionRequestData{ToolCallID: id, Name: "x", Origin: origin})
		return runtime.Event{Type: runtime.EvPermissionRequest, Data: raw}
	}
	live := map[string]bool{"chuck_peer_stop_live": true}
	tw := &transcriptWindow{limit: 10, hostPending: func(id string) bool { return live[id] }}
	for i, ev := range []runtime.Event{
		request("acp-1", ""),
		request("chuck_peer_stop_old", runtime.PermissionOriginPeerStop),
	} {
		ev.Seq = int64(i + 1)
		_ = tw.visit(ev)
	}
	got := tw.response("a")["pending_permission"].(*runtime.Event)
	if got == nil || !strings.Contains(string(got.Data), "acp-1") {
		t.Fatalf("pending = %v, want the ordinary request", got)
	}
	_ = tw.visit(request("chuck_peer_stop_live", runtime.PermissionOriginPeerStop))
	got = tw.response("a")["pending_permission"].(*runtime.Event)
	if got == nil || !strings.Contains(string(got.Data), "chuck_peer_stop_live") {
		t.Fatalf("pending = %v, want the live host request", got)
	}
	live = map[string]bool{}
	if got := tw.response("a")["pending_permission"].(*runtime.Event); got != nil && strings.Contains(string(got.Data), "peer_stop") {
		t.Fatalf("stopped requester still offers a host request: %s", got.Data)
	}
}
