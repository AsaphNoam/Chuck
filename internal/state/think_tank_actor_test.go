package state

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

// TS-14.R36–R37. The same request may race, outlive its source and
// caller generation, or arrive after deletion. Its first commit owns identity.
func TestThinkTankAgentCreateReceipt(t *testing.T) {
	st, home := newTestStore(t)
	actor := ThinkTankActor{Kind: "agent", ID: "a_creator", Name: "Original"}
	req := ThinkTankCreate{CommandID: "shared", Actor: actor, CallerIntent: []byte("caller selects two new chats"),
		Goal: "Decide", OriginProject: "p", Members: []ThinkTankMember{
			{Cap: 1, SetupConfig: `{"backend":"codex","project":"p"}`},
			{Cap: 1, SetupConfig: `{"backend":"claude","project":"p"}`},
		}}
	unresolved := req
	unresolved.Members = nil
	if _, _, err := st.CommitThinkTankCreate(unresolved); !errors.Is(err, ErrThinkTankInvalid) {
		t.Fatalf("refused setup: %v", err)
	}
	if _, err := st.ReplayAgentThinkTankCreate(actor, req.CommandID, req.CallerIntent); !errors.Is(err, ErrNotFound) {
		t.Fatalf("refused setup consumed its key: %v", err)
	}

	type result struct {
		room     ThinkTankDetail
		inserted bool
		err      error
	}
	results := make(chan result, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			ready.Done()
			<-start
			room, inserted, err := st.CommitThinkTankCreate(req)
			results <- result{room, inserted, err}
		}()
	}
	ready.Wait()
	close(start)
	first, second := <-results, <-results
	roomID := first.room.Room.RoomID
	if first.err != nil || second.err != nil || roomID == "" || roomID != second.room.Room.RoomID {
		t.Fatalf("concurrent creates = %q %v, %q %v", roomID, first.err, second.room.Room.RoomID, second.err)
	}
	if first.inserted == second.inserted {
		t.Fatal("exactly one concurrent caller must own post-commit effects")
	}
	if first.room.Members[0].AgentID == "" || first.room.Members[0].AgentID != second.room.Members[0].AgentID {
		t.Fatal("retry replaced the reserved participant")
	}

	human := req
	human.Actor, human.CallerIntent = ThinkTankActor{}, nil
	h, _, err := st.CommitThinkTankCreate(human)
	if err != nil || h.Room.RoomID == roomID || h.Room.Actor.Kind != "human" {
		t.Fatalf("same human key = %+v, %v", h.Room, err)
	}
	other := req
	other.Actor.ID = "a_other"
	b, _, err := st.CommitThinkTankCreate(other)
	if err != nil || b.Room.RoomID == roomID || b.Room.RoomID == h.Room.RoomID {
		t.Fatalf("same key from another agent = %+v, %v", b.Room, err)
	}

	unresolved.Actor.Name = "Renamed after replacement"
	early, err := st.ReplayAgentThinkTankCreate(unresolved.Actor, req.CommandID, req.CallerIntent)
	if err != nil || early.Room.RoomID != roomID || early.Room.Actor != actor {
		t.Fatalf("early replay = %+v, %v", early.Room, err)
	}
	late, _, err := st.CommitThinkTankCreate(unresolved)
	if err != nil || late.Room.RoomID != roomID || late.Room.Actor != actor {
		t.Fatalf("atomic replay = %+v, %v", late.Room, err)
	}
	unresolved.CallerIntent = []byte("caller selects a different roster")
	if _, _, err := st.CommitThinkTankCreate(unresolved); !errors.Is(err, ErrThinkTankConflict) {
		t.Fatalf("changed caller intent = %v", err)
	}
	if _, err := st.EndThinkTank(roomID); err != nil {
		t.Fatal(err)
	}
	// Force Commit itself to fail after the receipt and deletion statements.
	if _, err := st.db.Exec(`
CREATE TABLE room_delete_probe (id TEXT REFERENCES think_tanks(room_id) DEFERRABLE INITIALLY DEFERRED);
INSERT INTO room_delete_probe VALUES (?)`, roomID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(roomID); err == nil {
		t.Fatal("deletion committed despite deferred constraint")
	}
	if replay, err := st.ReplayAgentThinkTankCreate(actor, req.CommandID, req.CallerIntent); err != nil || replay.Room.RoomID != roomID {
		t.Fatalf("failed deletion spent the retry key: %+v, %v", replay.Room, err)
	}
	if _, err := st.db.Exec(`DROP TABLE room_delete_probe`); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(roomID); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.ReadThinkTank(roomID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted room read = %v", err)
	}
	if _, err := reopened.ReplayAgentThinkTankCreate(actor, req.CommandID, req.CallerIntent); !errors.Is(err, ErrThinkTankGone) {
		t.Fatalf("deleted room early replay = %v", err)
	}
	if _, _, err := reopened.CommitThinkTankCreate(req); !errors.Is(err, ErrThinkTankGone) {
		t.Fatalf("deleted room was recreated: %v", err)
	}
}

func TestThinkTankAgentTemplateReplayAfterSourceDeletion(t *testing.T) {
	st, _ := newTestStore(t)
	creator := ThinkTankActor{Kind: "agent", ID: "a_creator", Name: "Creator"}
	saver := ThinkTankActor{Kind: "agent", ID: "a_saver", Name: "Saver"}
	room, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: "same", Actor: creator, CallerIntent: []byte("room setup"),
		Goal: "Decide", OriginProject: "p", Members: []ThinkTankMember{
			{Cap: 1, SetupConfig: `{"backend":"claude"}`}, {Cap: 2, SetupConfig: `{"backend":"codex"}`},
		}})
	if err != nil {
		t.Fatal(err)
	}
	save := ThinkTankTemplateSave{CommandID: "same", Name: "From room", RoomID: room.Room.RoomID, Actor: saver}
	saved, err := st.SaveThinkTankTemplate(save)
	if err != nil || saved.Actor != saver {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	creatorSave := save
	creatorSave.Actor = creator
	c, err := st.SaveThinkTankTemplate(creatorSave)
	if err != nil || c.ID == saved.ID || c.Actor != creator {
		t.Fatalf("room creator reusing its creation key for a save = %+v, %v", c, err)
	}
	human := save
	human.Actor = ThinkTankActor{}
	h, err := st.SaveThinkTankTemplate(human)
	if err != nil || h.ID == saved.ID || h.Actor.Kind != "human" {
		t.Fatalf("same key from the operator = %+v, %v", h, err)
	}
	if _, err := st.EndThinkTank(room.Room.RoomID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(room.Room.RoomID); err != nil {
		t.Fatal(err)
	}
	save.Actor.Name = "Renamed"
	replay, err := st.SaveThinkTankTemplate(save)
	if err != nil || replay != saved {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	template, err := st.ReadThinkTankTemplate(saved.ID)
	if err != nil || template.Actor != saver || len(template.Setup.Participants) != 2 {
		t.Fatalf("saved template = %+v, %v", template, err)
	}
	save.Name = "Changed"
	if _, err := st.SaveThinkTankTemplate(save); !errors.Is(err, ErrThinkTankConflict) {
		t.Fatalf("changed save after source deletion = %v", err)
	}
}

func TestThinkTankActorMigrationFromV110(t *testing.T) {
	home := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.version > 110 {
			break
		}
		if m.apply != nil {
			err = m.apply(tx)
		} else {
			_, err = tx.Exec(m.sql)
		}
		if err != nil {
			t.Fatalf("v%d: %v", m.version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations VALUES (?, '2026-10-01')`, m.version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`
INSERT INTO think_tanks(room_id, command_id, goal, origin_project, openings, phase, control, title, created_at, updated_at, pipeline_run_id)
VALUES ('tt_old', 'old', 'Decide', 'p', 0, 'discussion', 'running', 'Decide', '2026-10-01T00:00:00Z', '2026-10-01T00:00:00Z', ''),
       ('tt_pipeline', 'stage', 'Decide', 'p', 0, 'discussion', 'running', 'Decide', '2026-10-01T00:00:00Z', '2026-10-01T00:00:00Z', 'plr_old');
INSERT INTO think_tank_members(room_id, agent_id, agent_name, project, role, ord, cap, may_leave, state, setup_state, setup_config)
VALUES ('tt_old', 'a', 'a', 'p', 'participant', 0, 1, 0, 'active', 'ready', ''),
       ('tt_old', 'b', 'b', 'p', 'participant', 1, 1, 0, 'active', 'ready', '');
INSERT INTO think_tank_templates(template_id, command_id, name, intent, setup, created_at)
VALUES ('ttt_old', 'old-save', 'Original setup', 'old fingerprint', '{"participants":[]}', '2026-10-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	human, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: "old", Goal: "Decide", OriginProject: "p",
		Members: []ThinkTankMember{{AgentID: "a", Cap: 1}, {AgentID: "b", Cap: 1}}})
	if err != nil || human.Room.RoomID != "tt_old" || human.Room.Actor != (ThinkTankActor{Kind: "human", Name: "You"}) {
		t.Fatalf("legacy replay = %+v, %v", human.Room, err)
	}
	pipeline, err := st.ReadThinkTank("tt_pipeline")
	if err != nil || pipeline.Room.Actor != (ThinkTankActor{Kind: "pipeline", ID: "plr_old", Name: "Pipeline"}) {
		t.Fatalf("legacy pipeline = %+v, %v", pipeline.Room, err)
	}
	template, err := st.ReadThinkTankTemplate("ttt_old")
	if err != nil || template.Name != "Original setup" || template.Actor != (ThinkTankActor{Kind: "human", Name: "You"}) {
		t.Fatalf("legacy template = %+v, %v", template, err)
	}
}
