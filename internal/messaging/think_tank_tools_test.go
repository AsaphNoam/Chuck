package messaging

import (
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func callRoomTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	assertWireChannelsEqual(t, name, res)
	return res.StructuredContent.(map[string]any), res.IsError
}

func wantRoomRefusal(t *testing.T, obj map[string]any, isErr bool, code, class string) {
	t.Helper()
	if !isErr || obj["error"] != code {
		t.Fatalf("refusal = %v (isError %v), want %s", obj, isErr, code)
	}
	if got := obj["retry"].(map[string]any)["class"]; got != class {
		t.Fatalf("%s retry class = %v, want %s", code, got, class)
	}
}

// FS-17.A12, FS-21.A28: real registered room tools with token-bound identity;
// every refusal is classified and changes nothing.
func TestThinkTankToolsOverMCP(t *testing.T) {
	store := newStore(t)
	srv := New(store, nil)
	srv.Register("tok-a", "a")
	srv.Register("tok-b", "b")
	srv.Register("tok-z", "z")
	a, b, z := connect(t, srv, "tok-a"), connect(t, srv, "tok-b"), connect(t, srv, "tok-z")
	noLeave := state.ThinkTankMember{AgentID: "b", AgentName: "Bea", Project: "p2", Cap: 3}
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		Members: []state.ThinkTankMember{{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 3, MayLeave: true}, noLeave}})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID

	obj, isErr := callRoomTool(t, a, "read_think_tank", map[string]any{})
	wantRoomRefusal(t, obj, isErr, "room_not_found", "never")
	obj, isErr = callRoomTool(t, z, "read_think_tank", map[string]any{"room_id": room})
	wantRoomRefusal(t, obj, isErr, "room_forbidden", "never")

	att, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "a", Turn: state.ThinkTankTurnDiscussion, Generation: "g", TurnID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", map[string]any{
		"turn_token": att.Token, "disposition": "reply", "message": "x", "read_receipt": "guess"})
	wantRoomRefusal(t, obj, isErr, "room_read_incomplete", "after_change")

	obj, isErr = callRoomTool(t, a, "read_think_tank", map[string]any{})
	if isErr || obj["goal"] != "Pick storage" || obj["turn_token"] != att.Token || obj["complete"] != true ||
		obj["read_receipt"] == nil || obj["turns_remaining"] != float64(3) {
		t.Fatalf("read = %v", obj)
	}
	guidance, _ := obj["guidance"].(string)
	if !strings.Contains(guidance, "maximum, not a quota") || !strings.Contains(guidance, "may leave") {
		t.Fatalf("guidance = %q", guidance)
	}
	receipt := obj["read_receipt"].(string)

	obj, isErr = callRoomTool(t, b, "submit_think_tank_turn", map[string]any{
		"turn_token": att.Token, "disposition": "reply", "message": "x", "read_receipt": receipt})
	wantRoomRefusal(t, obj, isErr, "room_forbidden", "never")
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", map[string]any{
		"turn_token": att.Token, "disposition": "decline_closing", "read_receipt": receipt})
	wantRoomRefusal(t, obj, isErr, "closing_only", "never")
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", map[string]any{
		"turn_token": att.Token, "disposition": "reply", "message": "   ", "read_receipt": receipt})
	wantRoomRefusal(t, obj, isErr, "validation", "never")

	args := map[string]any{"turn_token": att.Token, "disposition": "reply", "message": "Use SQLite", "read_receipt": receipt}
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", args)
	if isErr || obj["staged"] != true {
		t.Fatalf("stage = %v", obj)
	}
	again, isErr := callRoomTool(t, a, "submit_think_tank_turn", args)
	if isErr || again["receipt"] != obj["receipt"] {
		t.Fatalf("exact replay = %v", again)
	}
	args["message"] = "Use Postgres"
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", args)
	wantRoomRefusal(t, obj, isErr, "room_reply_conflict", "never")
	if _, err := store.FinalizeThinkTankAttempt("a", "g", "t1"); err != nil {
		t.Fatal(err)
	}
	obj, isErr = callRoomTool(t, a, "submit_think_tank_turn", args)
	wantRoomRefusal(t, obj, isErr, "stale_room_turn", "never")

	d, _ = store.ReadThinkTank(room)
	bt, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "b", Turn: state.ThinkTankTurnDiscussion, Generation: "g", TurnID: "t2"})
	if err != nil {
		t.Fatal(err)
	}
	obj, _ = callRoomTool(t, b, "read_think_tank", map[string]any{})
	entries := obj["entries"].([]any)
	first := entries[0].(map[string]any)
	if first["author"] != "Ari" || first["project"] != "p" || first["text"] != "Use SQLite" {
		t.Fatalf("b's read = %v", obj)
	}
	if g := obj["guidance"].(string); !strings.Contains(g, "not permitted to leave") || !strings.Contains(g, "disposition pass") {
		t.Fatalf("guidance = %v", obj["guidance"])
	}
	obj, isErr = callRoomTool(t, b, "submit_think_tank_turn", map[string]any{
		"turn_token": bt.Token, "disposition": "leave", "read_receipt": obj["read_receipt"]})
	wantRoomRefusal(t, obj, isErr, "leave_forbidden", "never")
	obj, isErr = callRoomTool(t, b, "read_think_tank", map[string]any{"cursor": "bogus"})
	wantRoomRefusal(t, obj, isErr, "invalid_cursor", "never")
	if entries, _ := store.ListThinkTankEntries(room, 0, 10); len(entries) != 1 {
		t.Fatalf("refusals mutated the room: %d entries", len(entries))
	}
	obj, isErr = callRoomTool(t, z, "read_think_tank", map[string]any{"room_id": room, "view": "activity"})
	wantRoomRefusal(t, obj, isErr, "room_forbidden", "never")
	obj, isErr = callRoomTool(t, a, "read_think_tank", map[string]any{"room_id": room, "view": "activity"})
	if isErr || obj["complete"] != true || len(obj["activity"].([]any)) != 0 {
		t.Fatalf("member activity read = %v", obj)
	}
}

// TT2-06, FS-21.R31: the judge's first page carries no participant turn
// ceiling, so its framing is only the synthesis guidance.
func TestThinkTankJudgeReadOmitsTurnCeiling(t *testing.T) {
	store := newStore(t)
	srv := New(store, nil)
	srv.Register("tok-j", "j")
	j := connect(t, srv, "tok-j")
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		JudgeConfig: `{"role":"impl","project":"p"}`, Members: []state.ThinkTankMember{
			{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 1}, {AgentID: "b", AgentName: "Bea", Project: "p", Cap: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID
	if _, err := store.EndThinkTank(room); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveThinkTankJudge(room, "j", "Judge", "p"); err != nil {
		t.Fatal(err)
	}
	d, err = store.MarkThinkTankJudgeLaunched(room, "Judge", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "j", Turn: state.ThinkTankTurnJudge, Generation: "g", TurnID: "t1"}); err != nil {
		t.Fatal(err)
	}
	obj, isErr := callRoomTool(t, j, "read_think_tank", map[string]any{})
	if isErr || obj["role"] != state.ThinkTankRoleJudge || obj["goal"] != "Pick storage" {
		t.Fatalf("judge read = %v", obj)
	}
	for _, key := range []string{"turn_limit", "turns_completed", "turns_remaining", "may_leave"} {
		if _, ok := obj[key]; ok {
			t.Fatalf("judge read carries %s: %v", key, obj)
		}
	}
	if guidance, _ := obj["guidance"].(string); !strings.Contains(guidance, "Discussion has ended") {
		t.Fatalf("guidance = %q", guidance)
	}
}

// FS-21.A39: goal files reach every member's first read as readable copies;
// synthesis instructions reach only the judge.
func TestThinkTankReadCarriesGoalFilesAndJudgeInstructions(t *testing.T) {
	home := t.TempDir()
	store, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	file, err := attachment.New(home).Put(state.ThinkTankAttachmentKey("c"), "brief.md", strings.NewReader("# Brief"))
	if err != nil {
		t.Fatal(err)
	}
	srv := New(store, nil)
	srv.Register("tok-a", "a")
	srv.Register("tok-j", "j")
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		JudgeConfig: `{"role":"impl","project":"p"}`, JudgeInstructions: "Answer as a ranked list.",
		Attachments: []attachment.Descriptor{file}, Members: []state.ThinkTankMember{
			{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 1}, {AgentID: "b", AgentName: "Bea", Project: "p", Cap: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID
	wantFile := func(obj map[string]any) {
		t.Helper()
		files, _ := obj["attachments"].([]any)
		if len(files) != 1 {
			t.Fatalf("attachments = %v", obj["attachments"])
		}
		f := files[0].(map[string]any)
		raw, err := os.ReadFile(f["path"].(string))
		if f["name"] != "brief.md" || err != nil || string(raw) != "# Brief" {
			t.Fatalf("file = %v (%v)", f, err)
		}
	}
	participant, isErr := callRoomTool(t, connect(t, srv, "tok-a"), "read_think_tank", map[string]any{"room_id": room})
	if isErr {
		t.Fatalf("participant read = %v", participant)
	}
	wantFile(participant)
	if _, ok := participant["judge_instructions"]; ok {
		t.Fatalf("participant read carries judge instructions: %v", participant)
	}
	if _, err := store.EndThinkTank(room); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveThinkTankJudge(room, "j", "Judge", "p"); err != nil {
		t.Fatal(err)
	}
	if d, err = store.MarkThinkTankJudgeLaunched(room, "Judge", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "j", Turn: state.ThinkTankTurnJudge, Generation: "g", TurnID: "t1"}); err != nil {
		t.Fatal(err)
	}
	judge, isErr := callRoomTool(t, connect(t, srv, "tok-j"), "read_think_tank", map[string]any{})
	if isErr || judge["judge_instructions"] != "Answer as a ranked list." {
		t.Fatalf("judge read = %v", judge)
	}
	wantFile(judge)
	if guidance, _ := judge["guidance"].(string); !strings.Contains(guidance, "judge_instructions") {
		t.Fatalf("judge guidance = %q", guidance)
	}
}

// FS-21.A45, TS-14.R32: each participant's instructions reach only its own
// running room attempt's first context page, never a turnless or history read.
func TestThinkTankParticipantInstructionsReachOnlyTheirOwnTurn(t *testing.T) {
	store := newStore(t)
	srv := New(store, nil)
	srv.Register("tok-a", "a")
	srv.Register("tok-b", "b")
	a, b := connect(t, srv, "tok-a"), connect(t, srv, "tok-b")
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		Openings: true, Members: []state.ThinkTankMember{
			{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 2, Instructions: "Argue for SQLite."},
			{AgentID: "b", AgentName: "Bea", Project: "p", Cap: 2, Instructions: "Argue for files."}}})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID
	if _, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "a", Turn: state.ThinkTankTurnOpening, Generation: "g", TurnID: "t1"}); err != nil {
		t.Fatal(err)
	}
	own, isErr := callRoomTool(t, a, "read_think_tank", map[string]any{})
	if isErr || own["participant_instructions"] != "Argue for SQLite." {
		t.Fatalf("own opening read = %v", own)
	}
	if guidance, _ := own["guidance"].(string); !strings.Contains(guidance, "participant_instructions") {
		t.Fatalf("guidance = %q", guidance)
	}
	history, _ := callRoomTool(t, a, "read_think_tank", map[string]any{"view": "history"})
	peer, _ := callRoomTool(t, b, "read_think_tank", map[string]any{"room_id": room})
	for name, obj := range map[string]map[string]any{"history": history, "turnless peer": peer} {
		if _, ok := obj["participant_instructions"]; ok {
			t.Fatalf("%s read carries instructions: %v", name, obj)
		}
	}
	if d, err = store.ReadThinkTank(room); err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: "b", Turn: state.ThinkTankTurnOpening, Generation: "g", TurnID: "t2"}); err != nil {
		t.Fatal(err)
	}
	if obj, _ := callRoomTool(t, b, "read_think_tank", map[string]any{}); obj["participant_instructions"] != "Argue for files." {
		t.Fatalf("second participant read = %v", obj)
	}
}

// FS-21.A34, TS-14.R25: a selected mention is shared with every participant
// and explicitly identifies the addressee on its next room turn read.
func TestThinkTankMentionAddressesParticipant(t *testing.T) {
	store := newStore(t)
	srv := New(store, nil)
	srv.Register("tok-a", "a")
	srv.Register("tok-b", "b")
	a, b := connect(t, srv, "tok-a"), connect(t, srv, "tok-b")
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		Members: []state.ThinkTankMember{{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 3}, {AgentID: "b", AgentName: "Bea", Project: "p", Cap: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	body := "@Bea what about cost?"
	if _, _, err := store.AddThinkTankMessage(d.Room.RoomID, "m1", body, []state.ThinkTankMention{{AgentID: "b", Start: 0, End: 4}}); err != nil {
		t.Fatal(err)
	}
	read := func(cs *mcp.ClientSession, agent, turn string) map[string]any {
		cur, _ := store.ReadThinkTank(d.Room.RoomID)
		if _, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: d.Room.RoomID, Revision: cur.Room.Revision,
			AgentID: agent, Turn: state.ThinkTankTurnDiscussion, Generation: "g", TurnID: turn}); err != nil {
			t.Fatal(err)
		}
		obj, isErr := callRoomTool(t, cs, "read_think_tank", map[string]any{})
		if isErr {
			t.Fatalf("read = %v", obj)
		}
		return obj
	}
	obj := read(a, "a", "t1")
	entry := obj["entries"].([]any)[0].(map[string]any)
	if entry["addresses_you"] != nil || obj["addressed"] != nil || entry["addressed_to"].([]any)[0] != "Bea" {
		t.Fatalf("unaddressed reader sees %v", obj)
	}
	if _, err := store.StageThinkTankTurn("a", tokenOf(t, store, "a"), state.ThinkTankReply, "SQLite", obj["read_receipt"].(string)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinalizeThinkTankAttempt("a", "g", "t1"); err != nil {
		t.Fatal(err)
	}
	obj = read(b, "b", "t2")
	entry = obj["entries"].([]any)[0].(map[string]any)
	if entry["addresses_you"] != true || obj["addressed"] == nil {
		t.Fatalf("addressee read = %v", obj)
	}
}

func tokenOf(t *testing.T, store *state.Store, agent string) string {
	t.Helper()
	running, err := store.RunningThinkTankAttempts(agent, "g")
	if err != nil {
		t.Fatal(err)
	}
	return running[0].Token
}

func TestThinkTankQueuedMentionsRetainActorThroughMCP(t *testing.T) {
	st := newStore(t)
	srv := New(st, nil)
	srv.Register("tok-b", "b")
	client := connect(t, srv, "tok-b")
	if err := st.WriteAgent(state.Agent{AgentID: "b", Name: "Bea", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	d, _, err := st.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "openings", Goal: "Pick storage", OriginProject: "p", Openings: true,
		Members: []state.ThinkTankMember{{AgentID: "a", AgentName: "Ari", Cap: 3}, {AgentID: "b", AgentName: "Bea", Cap: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID
	mentions := []state.ThinkTankMention{{AgentID: "b", Start: 0, End: 4}}
	command := state.ThinkTankAgentCommand{RoomID: room, Actor: state.ThinkTankActor{Kind: state.ThinkTankActorAgent, ID: "outside", Name: "user"},
		RequestID: "mention", Operation: "message", Intent: []byte("agent mention")}
	if in, _, err := st.CommitAgentThinkTankMessage(command, "@Bea compare SQLite", mentions); err != nil || in.EntrySeq != 0 {
		t.Fatalf("queued agent mention = %+v, %v", in, err)
	}
	if in, _, err := st.AddThinkTankMessage(room, "human-mention", "@Bea compare files", mentions); err != nil || in.EntrySeq != 0 {
		t.Fatalf("queued human mention = %+v, %v", in, err)
	}
	for _, agent := range []string{"a", "b"} {
		cur, err := st.ReadThinkTank(room)
		if err != nil {
			t.Fatal(err)
		}
		attempt, err := st.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: cur.Room.Revision,
			AgentID: agent, Turn: state.ThinkTankTurnOpening, Generation: "g", TurnID: agent})
		if err != nil {
			t.Fatal(err)
		}
		page, err := st.ReadThinkTankPage(state.ThinkTankReadRequest{CallerAgentID: agent})
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("opening saw withheld entries = %+v, %v", page.Items, err)
		}
		if _, err := st.StageThinkTankTurn(agent, attempt.Token, state.ThinkTankReply, "An opening", page.ReadReceipt); err != nil {
			t.Fatal(err)
		}
		if _, err := st.FinalizeThinkTankAttempt(agent, "g", agent); err != nil {
			t.Fatal(err)
		}
	}
	out, failed := callRoomTool(t, client, "read_think_tank", map[string]any{"room_id": room, "view": "history"})
	if failed {
		t.Fatalf("history = %v", out)
	}
	entries := out["entries"].([]any)
	if len(entries) != 4 {
		t.Fatalf("published entries = %v", entries)
	}
	for i, want := range []struct{ kind, id, name string }{{"agent", "outside", "user"}, {"human", "", "You"}} {
		entry := entries[i+2].(map[string]any)
		actor, ok := entry["actor"].(map[string]any)
		if !ok || actor["kind"] != want.kind || actor["name"] != want.name || (want.id != "" && actor["id"] != want.id) ||
			entry["addresses_you"] != true {
			t.Fatalf("mention lacks its original actor or target: %v", entry)
		}
	}
	guidance, _ := out["addressed"].(string)
	if !strings.Contains(guidance, "actor") || strings.Contains(guidance, "The user addressed you") {
		t.Fatalf("mixed mention guidance = %q", guidance)
	}
}

// FS-21.R16, R52: a participant without leave permission can decline a
// discussion turn with pass instead of manufacturing a reply.
func TestThinkTankNonLeaverCanPassDiscussionTurn(t *testing.T) {
	store := newStore(t)
	srv := New(store, nil)
	srv.Register("tok-b", "b")
	b := connect(t, srv, "tok-b")
	d, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "c", Goal: "Pick storage", OriginProject: "p",
		Members: []state.ThinkTankMember{
			{AgentID: "b", AgentName: "Bea", Project: "p", Cap: 3},
			{AgentID: "a", AgentName: "Ari", Project: "p", Cap: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	bt, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: d.Room.RoomID, Revision: d.Room.Revision,
		AgentID: "b", Turn: state.ThinkTankTurnDiscussion, Generation: "g", TurnID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	obj, _ := callRoomTool(t, b, "read_think_tank", map[string]any{})
	obj, isErr := callRoomTool(t, b, "submit_think_tank_turn", map[string]any{
		"turn_token": bt.Token, "disposition": "pass", "read_receipt": obj["read_receipt"]})
	if isErr || obj["staged"] != true {
		t.Fatalf("non-leaver pass = %v (isError %v); the only accepted option is a filler reply", obj, isErr)
	}
}
