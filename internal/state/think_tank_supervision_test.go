package state

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/attachment"
)

func TestThinkTankRoomListHeadStaysFixedAcrossReplacement(t *testing.T) {
	st, _ := newTestStore(t)
	makeRoom := func(key string) string {
		t.Helper()
		d, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: key, Goal: "Decide", OriginProject: "p",
			Members: []ThinkTankMember{ttMember("a", 1), ttMember("b", 1)}})
		if err != nil {
			t.Fatal(err)
		}
		return d.Room.RoomID
	}
	first, last, removed := makeRoom("first"), makeRoom("last"), makeRoom("removed")
	head, err := st.ThinkTankRoomListHead()
	if err != nil {
		t.Fatal(err)
	}
	page, err := st.ListThinkTankSupervisionRooms("p", 0, head, 1)
	if err != nil || len(page) != 1 || page[0].Room.RoomID != first {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if _, err := st.EndThinkTank(removed); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(removed); err != nil {
		t.Fatal(err)
	}
	replacement := makeRoom("replacement")
	rest, err := st.ListThinkTankSupervisionRooms("p", page[0].Position, head, 10)
	if err != nil || len(rest) != 1 || rest[0].Room.RoomID != last {
		t.Fatalf("continuation obtained replacement %s or lost a room: %+v, %v", replacement, rest, err)
	}
}

func TestThinkTankBriefProvenanceSurvivesReorderAndRoomCapture(t *testing.T) {
	st, _ := newTestStore(t)
	writer := ThinkTankActor{Kind: "agent", ID: "writer", Name: "Writer"}
	editor := ThinkTankActor{Kind: "agent", ID: "editor", Name: "Editor"}
	launch := &ThinkTankLaunchChoice{Role: "review", Backend: "claude"}
	first, err := st.SaveThinkTankTemplate(ThinkTankTemplateSave{CommandID: "original", Name: "Original", Actor: writer,
		Draft: &ThinkTankTemplateDraft{Judge: launch, JudgeInstructions: "Original judge", Participants: []ThinkTankTemplateDraftRow{
			{Launch: launch, Limit: 1, Instructions: "First"},
			{Launch: launch, Limit: 2, Instructions: "Second"},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	zero, one := 0, 1
	room, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: "room", Actor: editor, CallerIntent: []byte("edited setup"),
		Goal: "Decide", OriginProject: "p", JudgeConfig: `{"backend":"claude"}`, JudgeInstructions: "Edited judge",
		JudgeBriefSource: &ThinkTankBriefRef{TemplateID: first.ID, Judge: true},
		Members: []ThinkTankMember{
			{Cap: 2, SetupConfig: `{"backend":"claude"}`, Instructions: "Second", BriefSource: &ThinkTankBriefRef{TemplateID: first.ID, Row: &one}},
			{Cap: 1, SetupConfig: `{"backend":"claude"}`, Instructions: "Edited first", BriefSource: &ThinkTankBriefRef{TemplateID: first.ID, Row: &zero}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if room.Room.JudgeBriefActor == nil || *room.Room.JudgeBriefActor != editor ||
		room.Members[0].BriefActor == nil || *room.Members[0].BriefActor != writer ||
		room.Members[1].BriefActor == nil || *room.Members[1].BriefActor != editor {
		t.Fatalf("room brief attribution was lost: %+v", room)
	}
	saved, err := st.SaveThinkTankTemplate(ThinkTankTemplateSave{CommandID: "capture", Name: "Captured", RoomID: room.Room.RoomID})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.ReadThinkTankTemplate(saved.ID)
	if err != nil || tpl.Actor.Kind != "human" || tpl.Setup.Participants[0].Instructions != "Second" ||
		tpl.Setup.Participants[0].BriefActor == nil || *tpl.Setup.Participants[0].BriefActor != writer ||
		tpl.Setup.JudgeBriefActor == nil || *tpl.Setup.JudgeBriefActor != editor {
		t.Fatalf("captured template = %+v, %v", tpl, err)
	}
}

func TestThinkTankGoalCleanupRunsAfterCommitAndRetriesExactCopy(t *testing.T) {
	st, home := newTestStore(t)
	blobs := attachment.New(home)
	key := ThinkTankAttachmentKey("cleanup")
	retained, err := blobs.Put(key, "retained.txt", strings.NewReader("retained"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := blobs.Put(key, "other.txt", strings.NewReader("other request"))
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: "cleanup", Goal: "Decide", OriginProject: "p",
		Members: []ThinkTankMember{ttMember("a", 1), ttMember("b", 1)}, Attachments: []attachment.Descriptor{retained}})
	if err != nil {
		t.Fatal(err)
	}
	id := d.Room.RoomID
	if _, err := st.EndThinkTank(id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`
CREATE TABLE room_delete_probe (id TEXT REFERENCES think_tanks(room_id) DEFERRABLE INITIALLY DEFERRED);
INSERT INTO room_delete_probe VALUES (?)`, id); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(id); err == nil {
		t.Fatal("delete committed despite deferred constraint")
	}
	if _, err := st.ThinkTankAttachmentPath(d.Room, retained.ID); err != nil {
		t.Fatalf("failed commit lost goal file: %v", err)
	}
	if _, err := st.db.Exec(`DROP TABLE room_delete_probe;
CREATE TRIGGER keep_room_cleanup BEFORE DELETE ON think_tank_blob_cleanup
BEGIN SELECT RAISE(FAIL, 'interrupted cleanup'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteThinkTank(id); !errors.Is(err, ErrThinkTankBlobCleanup) {
		t.Fatalf("delete with interrupted cleanup = %v", err)
	}
	if _, err := st.ReadThinkTank(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("committed deletion still exposes room: %v", err)
	}
	if _, err := st.db.Exec(`DROP TRIGGER keep_room_cleanup`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := restarted.DrainThinkTankBlobCleanup(""); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := restarted.db.QueryRow(`SELECT COUNT(*) FROM think_tank_blob_cleanup`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("cleanup pending = %d, %v", pending, err)
	}
	if _, err := blobs.Path(key, retained.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted goal file = %v", err)
	}
	if _, err := blobs.Path(key, other.ID); err != nil {
		t.Fatalf("another request lost its file: %v", err)
	}
}
