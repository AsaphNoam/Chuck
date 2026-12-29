package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-14.R6/R10. The room-turn service can seal a staged contribution using
// SQLite and observed execution facts alone. A missing canonical source
// fences the contribution even when its event type would normally be filtered.
func TestRoomTurnServiceSettlesOnlyCommittedSource(t *testing.T) {
	for _, tc := range []struct {
		name        string
		source      runtime.CommitOutcome
		wantState   string
		wantEntries int
	}{
		{"committed", runtime.CommitCommitted, state.ThinkTankAttemptFinalized, 1},
		{"uncommitted", runtime.CommitUncertain, state.ThinkTankAttemptFailed, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			turns := newRoomTurnService(store, slog.New(slog.DiscardHandler), nil,
				func(state.ThinkTankActivity) { t.Error("private prose was published") },
				func(state.ThinkTankDetail) { t.Error("settlement installed an unexpected recovery hold") })
			room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
				CommandID: "room-turn-service", Goal: "Choose", OriginProject: "alpha",
				Members: []state.ThinkTankMember{
					{AgentID: "a_one", AgentName: "One", Project: "alpha", Cap: 2},
					{AgentID: "a_two", AgentName: "Two", Project: "alpha", Cap: 2},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			attempt, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{
				RoomID: room.Room.RoomID, Revision: room.Room.Revision, AgentID: "a_one",
				Turn: state.ThinkTankTurnDiscussion, Generation: "g1", TurnID: "t1",
			})
			if err != nil {
				t.Fatal(err)
			}
			turns.beginThinkTankCapture("a_one", attempt, "One", "alpha")
			const contribution = "Use a durable queue."
			if _, err := store.StageThinkTankTurn("a_one", attempt.Token, state.ThinkTankReply,
				contribution, "ttr_"+strings.TrimPrefix(attempt.AttemptID, "tta_")+"_0"); err != nil {
				t.Fatal(err)
			}
			source := roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "private draft"})
			turns.captureThinkTankEvent(runtime.Observation{Event: source, Outcome: tc.source})
			end := roomEvent(t, "a_one", "g1", "t1", 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
			finish, ok := turns.settle(end)
			if !ok || finish.Attempt.AttemptID != attempt.AttemptID || finish.Attempt.State != tc.wantState {
				t.Fatalf("settlement = %+v, committed = %v", finish.Attempt, ok)
			}
			entries, err := store.ListThinkTankEntries(room.Room.RoomID, 0, 10)
			if err != nil || len(entries) != tc.wantEntries || (len(entries) == 1 && entries[0].Body != contribution) {
				t.Fatalf("retained entries = %+v, err = %v", entries, err)
			}
		})
	}
}

func roomEvent(t *testing.T, agentID, generation, turnID string, seq int64, typ string, data any) runtime.Event {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return runtime.Event{AgentID: agentID, Generation: generation, TurnID: turnID, Seq: seq, Type: typ, Data: raw, Ts: "2026-10-06T09:00:00Z"}
}

// beginCapturedTurn admits the next room turn for agentID with a recorded
// source cwd and starts its capture, as the engine's before callback does.
func beginCapturedTurn(t *testing.T, srv *Server, room, agentID, turnID, cwd string) state.ThinkTankAttempt {
	t.Helper()
	if _, err := srv.stateStore.DB().Exec(`
INSERT OR REPLACE INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at)
VALUES(?, ?, 'impl', 'alpha', 'claude', '', 'chat', ?, '', '2026-10-06T09:00:00Z', '2026-10-06T09:00:00Z')`,
		agentID, agentID, cwd); err != nil {
		t.Fatal(err)
	}
	d, err := srv.stateStore.ReadThinkTank(room)
	if err != nil {
		t.Fatal(err)
	}
	next, ok := state.NextThinkTankOpportunity(d)
	if !ok || next.AgentID != agentID {
		t.Fatalf("next = %+v, want %s", next, agentID)
	}
	a, err := srv.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: agentID, Turn: next.Turn, Generation: "g1", TurnID: turnID})
	if err != nil {
		t.Fatal(err)
	}
	srv.roomTurns.beginThinkTankCapture(agentID, a, agentID, "alpha")
	return a
}

// TS-14.R10/R17: overflow must bound the live state before SQLite clipping and
// withhold input and output even when the provider omits the tool name.
func TestThinkTankCaptureCorrelationOverflow(t *testing.T) {
	for _, tc := range []struct {
		name string
		fill int
		id   string
	}{
		{"ID bytes", 1, strings.Repeat("x", 4097)},
		{"ID count", 256, "one-too-many"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, h := roomRESTServer(t)
			var room thinkTankDetailWire
			if err := json.Unmarshal(doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two")).Body.Bytes(), &room); err != nil {
				t.Fatal(err)
			}
			a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", t.TempDir())
			var seq int64
			emit := func(typ string, data any) {
				t.Helper()
				seq++
				ev := roomEvent(t, a.AgentID, a.Generation, a.TurnID, seq, typ, data)
				srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: ev, Outcome: runtime.CommitCommitted})
			}
			call := func(id string) {
				emit(runtime.EvToolCall, runtime.ToolCallData{ToolCallID: id, Name: "read_think_tank",
					Args: json.RawMessage(`{"token":"private-room-token"}`)})
			}
			for i := 0; i < tc.fill; i++ {
				call(fmt.Sprintf("%04d", i) + strings.Repeat("x", 4092))
			}
			if got := len(srv.roomTurns.captures[a.AgentID].internal); got != tc.fill {
				t.Fatalf("at limit: retained %d IDs, want %d", got, tc.fill)
			}
			live, unsubscribe := srv.eventBus.Subscribe()
			defer unsubscribe()
			call(tc.id)
			emit(runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: tc.id,
				Args: json.RawMessage(`{"cursor":"private-room-cursor"}`)})
			emit(runtime.EvToolResult, runtime.ToolResultData{ToolCallID: tc.id, Status: "completed",
				Content: json.RawMessage(`"private-room-result"`)})
			if got := len(srv.roomTurns.captures[a.AgentID].internal); got != 0 {
				t.Errorf("after overflow: retained %d IDs, want zero", got)
			}
			rows, err := srv.stateStore.ListThinkTankActivity(room.RoomID, int64(tc.fill)+1, 10)
			if err != nil || len(rows) != 3 {
				t.Fatalf("overflow rows = %d, err = %v", len(rows), err)
			}
			for i, typ := range []string{runtime.EvToolCall, runtime.EvToolCallUpdate, runtime.EvToolResult} {
				wantSeq := int64(tc.fill + i + 1)
				check := func(surface string, truncated bool, sourceSeq int64, payload string) {
					t.Helper()
					if !truncated || sourceSeq != wantSeq || !strings.Contains(payload, `"type":"`+typ+`"`) ||
						strings.Contains(payload, "private-room-") {
						t.Errorf("%s: event %s seq=%d truncated=%v leaked=%v", surface, typ, sourceSeq, truncated, strings.Contains(payload, "private-room-"))
					}
				}
				check("SQLite", rows[i].Truncated, rows[i].SourceSeq, rows[i].Payload)
				select {
				case ev := <-live:
					wire, ok := ev.Data.(thinkTankActivityWire)
					if ev.Type != "think_tank_activity" || !ok {
						t.Fatalf("unexpected live event: %s (%T)", ev.Type, ev.Data)
					}
					check("SSE", wire.Truncated, wire.SourceSeq, string(wire.Event))
				default:
					t.Fatalf("missing live event %s", typ)
				}
			}
		})
	}
}

// TS-14.R10, R12, FS-21.A15, A19, A29: room-turn activity is copied with
// provenance, Chuck's own tool calls become receipts, unrelated turns are not
// imported, and equal relative paths in two workspaces stay distinct.
func TestThinkTankCaptureProjectsRoomActivity(t *testing.T) {
	srv, h := roomRESTServer(t)
	rec := doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two"))
	var room thinkTankDetailWire
	_ = json.Unmarshal(rec.Body.Bytes(), &room)
	cwdA, cwdB := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(cwdA, "notes.md"), []byte("from A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwdB, "notes.md"), []byte("from B"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", cwdA)
	events := []runtime.Event{
		roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvUserPrompt, runtime.UserPromptData{Text: "private instruction"}),
		roomEvent(t, "a_one", "g1", "t1", 2, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c1", Name: "mcp__chuck-messaging__read_think_tank", Args: json.RawMessage(`{"cursor":"secret-cursor"}`)}),
		roomEvent(t, "a_one", "g1", "t1", 3, runtime.EvToolResult, runtime.ToolResultData{ToolCallID: "c1", Status: "completed", Content: json.RawMessage(`"turn_token ttk_secret"`)}),
		roomEvent(t, "a_one", "g1", "t1", 4, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c2", Name: "Bash", Args: json.RawMessage(`{"command":"go test ./..."}`)}),
		roomEvent(t, "a_one", "g1", "t1", 5, runtime.EvToolResult, runtime.ToolResultData{ToolCallID: "c2", Status: "completed"}),
		roomEvent(t, "a_one", "g1", "t1", 6, runtime.EvDiff, runtime.DiffData{ToolCallID: "c3", Path: "notes.md", NewText: "x"}),
		roomEvent(t, "a_one", "g1", "t0", 7, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c4", Name: "Bash", Args: json.RawMessage(`{"command":"private"}`)}),
		roomEvent(t, "a_two", "g1", "t1", 8, runtime.EvDiff, runtime.DiffData{ToolCallID: "c5", Path: "other.md"}),
		// TS-08.R161/TS-14.R10: the participant's mail detail never enters the room.
		roomEvent(t, "a_one", "g1", "t1", 9, runtime.EvNotice, runtime.MailNoticeData("Mail to b", "", runtime.MailNotice{
			Direction: "sent", Messages: []runtime.MailDetail{{ToAddress: "b", Subject: "s", Body: "private mail body"}}})),
	}
	for _, ev := range events {
		srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: ev, Outcome: runtime.CommitCommitted, IndexOK: true})
	}
	if _, err := srv.stateStore.StageThinkTankTurn("a_one", a.Token, state.ThinkTankReply, "A", "ttr_"+strings.TrimPrefix(a.AttemptID, "tta_")+"_0"); err != nil {
		t.Fatal(err)
	}
	srv.finishThinkTankTurn(roomEvent(t, "a_one", "g1", "t1", 10, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"}))
	beginCapturedTurn(t, srv, room.RoomID, "a_two", "t2", cwdB)
	srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: roomEvent(t, "a_two", "g1", "t2", 1, runtime.EvDiff, runtime.DiffData{ToolCallID: "d1", Path: "notes.md"}), Outcome: runtime.CommitCommitted, IndexOK: true})

	base := "/api/think-tanks/" + room.RoomID
	act := doJSON(t, h, http.MethodGet, base+"/activity", "")
	body := act.Body.String()
	for _, leaked := range []string{"private instruction", "secret-cursor", "ttk_secret", `"private"`, "other.md", "private mail body"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("activity leaked %q: %s", leaked, body)
		}
	}
	if !strings.Contains(body, "Read the room") || !strings.Contains(body, "go test ./...") {
		t.Fatalf("activity = %s", body)
	}
	var page struct {
		Activity []thinkTankActivityWire `json:"activity"`
	}
	_ = json.Unmarshal(act.Body.Bytes(), &page)
	if len(page.Activity) != 8 || page.Activity[0].AgentName != "a_one" || page.Activity[1].SourceSeq != 2 {
		t.Fatalf("activity rows = %+v", page.Activity)
	}
	if !page.Activity[0].Published || page.Activity[len(page.Activity)-1].Published {
		t.Fatalf("activity publication state = %+v", page.Activity)
	}

	var files struct {
		Sources []thinkTankSourceWire `json:"sources"`
		Files   []thinkTankFileWire   `json:"files"`
	}
	_ = json.Unmarshal(doJSON(t, h, http.MethodGet, base+"/files", "").Body.Bytes(), &files)
	if len(files.Files) != 2 || files.Files[0].SourceID == files.Files[1].SourceID {
		t.Fatalf("equal relative paths conflated: %+v", files.Files)
	}
	for i, want := range []string{"from A", "from B"} {
		got := doJSON(t, h, http.MethodGet, base+"/sources/"+files.Files[i].SourceID+"/file?path=notes.md", "")
		if !strings.Contains(got.Body.String(), want) {
			t.Fatalf("source %d file = %s", i, got.Body.String())
		}
	}
	cmds := doJSON(t, h, http.MethodGet, base+"/commands", "").Body.String()
	if !strings.Contains(cmds, `"command":"go test ./..."`) || !strings.Contains(cmds, `"status":"completed"`) || strings.Contains(cmds, "private") {
		t.Fatalf("commands = %s", cmds)
	}
	// TS-04.R98: a streamed call's later input is captured; Chuck's own stays a
	// receipt even when only the title names the tool. a_two's turn t2 is open.
	for _, ev := range []runtime.Event{
		roomEvent(t, "a_two", "g1", "t2", 2, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "s1", Name: "other", Title: "mcp__chuck-messaging__read_think_tank", Args: json.RawMessage(`{}`)}),
		roomEvent(t, "a_two", "g1", "t2", 3, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "s1", Name: "other", Args: json.RawMessage(`{"cursor":"streamed-secret"}`)}),
		roomEvent(t, "a_two", "g1", "t2", 4, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "s2", Name: "execute", Args: json.RawMessage(`{}`)}),
		roomEvent(t, "a_two", "g1", "t2", 5, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "s2", Name: "execute", Args: json.RawMessage(`{"command":"make"}`)}),
		roomEvent(t, "a_two", "g1", "t2", 6, runtime.EvToolCallUpdate, runtime.ToolCallUpdateData{ToolCallID: "s2", Name: "execute", Args: json.RawMessage(`{"command":"make test"}`)}),
	} {
		srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: ev, Outcome: runtime.CommitCommitted, IndexOK: true})
	}
	if body := doJSON(t, h, http.MethodGet, base+"/activity", "").Body.String(); strings.Contains(body, "streamed-secret") {
		t.Fatalf("activity leaked streamed Chuck input: %s", body)
	}
	streamed := doJSON(t, h, http.MethodGet, base+"/commands", "").Body.String()
	if !strings.Contains(streamed, `"command":"make test"`) || strings.Contains(streamed, `"command":"make"`) {
		t.Fatalf("streamed commands = %s", streamed)
	}
	// Retained activity survives the source agent's deletion.
	if err := srv.stateStore.DeleteAgent("a_one"); err != nil {
		t.Fatal(err)
	}
	if again := doJSON(t, h, http.MethodGet, base+"/activity", ""); !strings.Contains(again.Body.String(), "go test ./...") {
		t.Fatal("retained activity lost with its agent")
	}
}

// TS-14.R12/R17: first-record clipping preserves progress and a contribution
// with no tools keeps its workspace after its agent is deleted.
func TestThinkTankActivityFirstRecordBoundAndSource(t *testing.T) {
	srv, h := roomRESTServer(t)
	var room thinkTankDetailWire
	_ = json.Unmarshal(doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two")).Body.Bytes(), &room)
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "notes.md"), []byte("retained workspace"), 0600); err != nil {
		t.Fatal(err)
	}
	a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", cwd)
	base := "/api/think-tanks/" + room.RoomID
	var files struct {
		Sources []thinkTankSourceWire `json:"sources"`
	}
	_ = json.Unmarshal(doJSON(t, h, http.MethodGet, base+"/files", "").Body.Bytes(), &files)
	if len(files.Sources) != 1 || len(files.Sources[0].AttemptIDs) != 1 || files.Sources[0].AttemptIDs[0] != a.AttemptID {
		t.Fatalf("sources = %+v", files)
	}
	if _, err := srv.stateStore.DB().Exec(`DELETE FROM sessions WHERE agent_id = 'a_one'`); err != nil {
		t.Fatal(err)
	}
	if got := doJSON(t, h, http.MethodGet, base+"/sources/"+files.Sources[0].SourceID+"/file?path=notes.md", ""); got.Code != 200 || !strings.Contains(got.Body.String(), "retained workspace") {
		t.Fatalf("retained file = %s", got.Body.String())
	}
	annotation, _ := json.Marshal(map[string]any{"command_id": "retained-file", "target": map[string]string{"kind": "room"}, "annotations": []map[string]any{{"anchor": "file", "source_id": files.Sources[0].SourceID, "path": "notes.md", "excerpt": "retained workspace", "instruction": "Check this"}}})
	if got := doJSON(t, h, http.MethodPost, base+"/annotations", string(annotation)); got.Code != 200 {
		t.Fatalf("retained annotation: %d %s", got.Code, got.Body.String())
	}
	payload, _ := json.Marshal(map[string]any{"type": "tool_result", "data": map[string]any{"content": strings.Repeat("x", 2<<20)}})
	big, err := srv.stateStore.AppendThinkTankActivity(state.ThinkTankActivity{RoomID: room.RoomID, AttemptID: a.AttemptID, AgentID: "a_one", Cwd: cwd, Payload: string(payload)}, runtime.EvToolResult)
	if err != nil {
		t.Fatal(err)
	}
	small, err := srv.stateStore.AppendThinkTankActivity(state.ThinkTankActivity{RoomID: room.RoomID, AttemptID: a.AttemptID, AgentID: "a_one", Cwd: cwd, Payload: `{"type":"diff","data":{"path":"later.md"}}`}, runtime.EvDiff)
	if err != nil {
		t.Fatal(err)
	}
	response := doJSON(t, h, http.MethodGet, base+"/activity?after=1", "")
	if response.Body.Len() > thinkTankActivityBytes {
		t.Fatalf("response bytes = %d", response.Body.Len())
	}
	var page struct {
		Activity []thinkTankActivityWire `json:"activity"`
		Complete bool                    `json:"complete"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &page)
	if len(page.Activity) != 2 || !page.Activity[0].Truncated || page.Activity[0].Seq != big.Seq || page.Activity[1].Seq != small.Seq || !page.Complete {
		t.Fatalf("page = %+v", page)
	}
}

// TS-14.R16/R17: projections use recent records and identify omitted history.
func TestThinkTankRecentProjectionsExposeClipping(t *testing.T) {
	srv, h := roomRESTServer(t)
	var room thinkTankDetailWire
	_ = json.Unmarshal(doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two")).Body.Bytes(), &room)
	a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", t.TempDir())
	tx, err := srv.stateStore.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for seq := 2; seq <= thinkTankScanLimit+4; seq++ {
		payload := `{"type":"session_meta"}`
		if seq == thinkTankScanLimit+3 {
			payload = `{"type":"diff","data":{"path":"recent.md"}}`
		}
		if seq == thinkTankScanLimit+4 {
			payload = `{"type":"tool_call","data":{"tool_call_id":"late","args":{"command":"recent command"}}}`
		}
		_, err = tx.Exec(`INSERT INTO think_tank_activity(room_id,seq,attempt_id,agent_id,agent_name,project,cwd,generation,turn_id,source_seq,payload,truncated,created_at) VALUES(?,?,?,'a_one','A','alpha','','g1','t1',0,?,0,'2026-10-06T09:00:00Z')`, room.RoomID, seq, a.AttemptID, payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for route, late := range map[string]string{"files": "recent.md", "commands": "recent command"} {
		response := doJSON(t, h, http.MethodGet, "/api/think-tanks/"+room.RoomID+"/"+route, "")
		if !strings.Contains(response.Body.String(), late) || !strings.Contains(response.Body.String(), `"clipped":true`) {
			t.Fatalf("%s = %s", route, response.Body.String())
		}
	}
}

// FS-21.A20, FS-13.R26–R27: Room delivery is shared input refused after the
// discussion ends; selected-agent delivery records the attributed batch in
// room history first and then delivers it as ordinary annotation mail.
func TestThinkTankAnnotationDestinations(t *testing.T) {
	srv, h := roomRESTServer(t)
	rec := doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two"))
	var room thinkTankDetailWire
	_ = json.Unmarshal(rec.Body.Bytes(), &room)
	base := "/api/think-tanks/" + room.RoomID
	doJSON(t, h, http.MethodPost, base+"/messages", `{"command_id":"m1","body":"Consider eviction"}`)
	batch := func(cmd, target string) string {
		return `{"command_id":"` + cmd + `","annotations":[{"anchor":"entry","seq":1,"excerpt":"eviction","instruction":"expand on this"}],"target":` + target + `}`
	}
	if rec := doJSON(t, h, http.MethodPost, base+"/annotations", batch("a1", `{"kind":"room"}`)); rec.Code != http.StatusOK {
		t.Fatalf("room annotation = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, base+"/annotations",
		`{"command_id":"bad","annotations":[{"anchor":"entry","seq":99,"excerpt":"x","instruction":"y"}],"target":{"kind":"room"}}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown anchor = %d", rec.Code)
	}
	doJSON(t, h, http.MethodPost, base+"/end", "")
	if rec := doJSON(t, h, http.MethodPost, base+"/annotations", batch("a2", `{"kind":"room"}`)); rec.Code != http.StatusConflict {
		t.Fatalf("room annotation after end = %d", rec.Code)
	}
	if err := srv.stateStore.WriteRunning(state.RunningEntry{AgentID: "a_two", PID: 1, SessionID: "s", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, h, http.MethodPost, base+"/annotations", batch("a3", `{"kind":"agent","agent_id":"a_two"}`)); rec.Code != http.StatusOK {
		t.Fatalf("agent annotation after end = %d %s", rec.Code, rec.Body.String())
	}
	// A lost response can be retried after mail has already been accepted.
	if rec := doJSON(t, h, http.MethodPost, base+"/annotations", batch("a3", `{"kind":"agent","agent_id":"a_two"}`)); rec.Code != http.StatusOK {
		t.Fatalf("agent annotation replay = %d %s", rec.Code, rec.Body.String())
	}
	entries, _ := srv.stateStore.ListThinkTankEntries(room.RoomID, 0, 10)
	if len(entries) != 3 || entries[1].Kind != state.ThinkTankEntryAnnotation ||
		!strings.Contains(entries[1].Body, "Room entry 1 by the user") || !strings.Contains(entries[2].Context, `"recipient":"Bea"`) {
		t.Fatalf("entries = %+v", entries)
	}
	mail, err := srv.stateStore.ListMessages("a_two", false, 10)
	if err != nil || len(mail) != 1 || !strings.Contains(mail[0].Body, "expand on this") {
		t.Fatalf("delivered mail = %+v %v", mail, err)
	}
}

// TS-14.R16, FS-21.A3: an opening's activity is withheld until publication.
func TestThinkTankOpeningActivityIsWithheld(t *testing.T) {
	srv, h := roomRESTServer(t)
	body := strings.Replace(roomBody("a_one", "a_two"), `"participants"`, `"openings":true,"participants"`, 1)
	rec := doJSON(t, h, http.MethodPost, "/api/think-tanks", body)
	var room thinkTankDetailWire
	_ = json.Unmarshal(rec.Body.Bytes(), &room)
	beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", t.TempDir())
	srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c", Name: "Bash", Args: json.RawMessage(`{"command":"opening secret"}`)}), Outcome: runtime.CommitCommitted, IndexOK: true})
	if got := doJSON(t, h, http.MethodGet, "/api/think-tanks/"+room.RoomID+"/activity", "").Body.String(); strings.Contains(got, "opening secret") {
		t.Fatalf("withheld opening activity offered: %s", got)
	}
}

// TS-01.R39 / TS-04.R100 / FS-03.A78: room output needs a committed canonical
// source. An uncommitted event of the attempt's turn — here the turn_end itself —
// fails the exact attempt instead of finalizing a staged reply as accepted.
func TestThinkTankUncommittedSourceFailsAttempt(t *testing.T) {
	srv, h := roomRESTServer(t)
	rec := doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two"))
	var room thinkTankDetailWire
	_ = json.Unmarshal(rec.Body.Bytes(), &room)
	a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", t.TempDir())
	srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvToolCall,
		runtime.ToolCallData{ToolCallID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"ls"}`)}), Outcome: runtime.CommitCommitted, IndexOK: true})
	if _, err := srv.stateStore.StageThinkTankTurn("a_one", a.Token, state.ThinkTankReply, "A", "ttr_"+strings.TrimPrefix(a.AttemptID, "tta_")+"_0"); err != nil {
		t.Fatal(err)
	}
	end := roomEvent(t, "a_one", "g1", "t1", 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
	srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: end, Outcome: runtime.CommitUncertain, IndexOK: true})
	srv.finishThinkTankTurn(end)

	d, err := srv.stateStore.ReadThinkTank(room.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range d.Attempts {
		if got.AttemptID == a.AttemptID {
			if got.State != state.ThinkTankAttemptFailed {
				t.Fatalf("attempt state = %q, want failed for an uncommitted source", got.State)
			}
			return
		}
	}
	t.Fatalf("attempt %s not found in %+v", a.AttemptID, d.Attempts)
}

// TS-14.R6, R10: a capture failure whose failure and hold writes both fail is
// retained for exactly its attempt. Once SQLite works again, the room sweep or
// a repeated terminal settlement commits that failure; neither finalizes the
// staged contribution.
func TestThinkTankFailedSettlementRetainsCaptureFailure(t *testing.T) {
	for _, retry := range []string{"terminal", "sweep"} {
		t.Run(retry, func(t *testing.T) {
			srv, h := roomRESTServer(t)
			rec := doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two"))
			var room thinkTankDetailWire
			if err := json.Unmarshal(rec.Body.Bytes(), &room); err != nil {
				t.Fatal(err)
			}
			a := beginCapturedTurn(t, srv, room.RoomID, "a_one", "t1", t.TempDir())
			exec := func(sql string) {
				t.Helper()
				if _, err := srv.stateStore.DB().Exec(sql); err != nil {
					t.Fatal(err)
				}
			}
			exec(`CREATE TRIGGER fail_activity BEFORE INSERT ON think_tank_activity BEGIN SELECT RAISE(ABORT, 'activity write failure'); END`)
			srv.roomTurns.captureThinkTankEvent(runtime.Observation{Event: roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "c1", Name: "Bash"}), Outcome: runtime.CommitCommitted, IndexOK: true})
			exec(`DROP TRIGGER fail_activity`)
			if _, err := srv.stateStore.StageThinkTankTurn("a_one", a.Token, state.ThinkTankReply, "A", "ttr_"+strings.TrimPrefix(a.AttemptID, "tta_")+"_0"); err != nil {
				t.Fatal(err)
			}
			end := roomEvent(t, "a_one", "g1", "t1", 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
			exec(`CREATE TRIGGER fail_attempt BEFORE UPDATE ON think_tank_attempts BEGIN SELECT RAISE(ABORT, 'attempt write failure'); END`)
			exec(`CREATE TRIGGER fail_hold BEFORE UPDATE ON think_tanks BEGIN SELECT RAISE(ABORT, 'hold write failure'); END`)
			srv.finishThinkTankTurn(end)
			exec(`DROP TRIGGER fail_attempt`)
			exec(`DROP TRIGGER fail_hold`)
			if retry == "terminal" {
				srv.finishThinkTankTurn(end)
			} else {
				srv.progressThinkTanks(context.Background())
			}
			var got string
			if err := srv.stateStore.DB().QueryRow(`SELECT state FROM think_tank_attempts WHERE attempt_id = ?`, a.AttemptID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != state.ThinkTankAttemptFailed {
				t.Fatalf("attempt with an unsaved capture is %q after %s retry, want failed", got, retry)
			}
			var replayed int
			if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM think_tank_activity WHERE attempt_id = ? AND source_seq = 1`, a.AttemptID).Scan(&replayed); err != nil || replayed != 0 {
				t.Fatalf("failed activity replayed: %d, %v", replayed, err)
			}
			if _, ok := srv.roomTurns.retainedThinkTankFailure("a_one", "g1", "t1"); ok {
				t.Fatal("committed failure is still retained")
			}
		})
	}
}
