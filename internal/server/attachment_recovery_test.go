package server

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestAttachmentRecoveryKeepsCommittedThinkTankBlobs(t *testing.T) {
	srv := testServer(t, true)
	store := attachment.New(srv.configStore.Home())
	descriptor, err := store.Put(state.ThinkTankAttachmentKey("room-command"), "goal.txt", strings.NewReader("keep me"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "room-command", Goal: "Decide", OriginProject: "alpha", Attachments: []attachment.Descriptor{descriptor},
		Members: []state.ThinkTankMember{{AgentID: "one", Cap: 1}, {AgentID: "two", Cap: 1}},
	}); err != nil {
		t.Fatal(err)
	}

	orphan, err := store.Put(state.ThinkTankAttachmentKey("orphan-command"), "orphan.txt", strings.NewReader("remove me"))
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.recoverAttachmentStorage(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(srv.configStore.Home(), "sessions", state.ThinkTankAttachmentKey("room-command"), "attachments", descriptor.ID)); err != nil {
		t.Fatalf("committed room blob removed: %v", err)
	}
	f, _, err := store.Open(state.ThinkTankAttachmentKey("room-command"), descriptor.ID)
	if err != nil {
		t.Fatalf("committed room blob unreadable: %v", err)
	}
	contents, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(contents) != "keep me" {
		t.Fatalf("committed room blob contents = %q, err=%v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(srv.configStore.Home(), "sessions", state.ThinkTankAttachmentKey("orphan-command"), "attachments", orphan.ID)); !os.IsNotExist(err) {
		t.Fatalf("orphan room blob still present: %v", err)
	}
}

func TestAttachmentRecoveryPreservesConversationWithCorruptReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, message, original string
	}{
		{name: "current message", message: "{", original: "{}"},
		{name: "superseded original", message: "{}", original: "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testServer(t, true)
			store := attachment.New(srv.configStore.Home())
			const corrupt, healthy = "a_corrupt", "a_healthy"
			for _, id := range []string{corrupt, healthy} {
				if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat"}); err != nil {
					t.Fatal(err)
				}
			}
			atRisk, err := store.Put(corrupt, "at-risk.txt", strings.NewReader("possibly owned"))
			if err != nil {
				t.Fatal(err)
			}
			orphan, err := store.Put(healthy, "orphan.txt", strings.NewReader("abandoned upload"))
			if err != nil {
				t.Fatal(err)
			}
			if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
				AgentID: corrupt, RequestID: "revised-input", PayloadHash: "hash",
				MessageJSON: tc.message, OriginalJSON: tc.original, Action: "prompt",
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.DB().Exec(`UPDATE attachment_receipts SET revision=2, queue_entry_id='held' WHERE agent_id=? AND request_id=?`,
				corrupt, "revised-input"); err != nil {
				t.Fatal(err)
			}

			if err := srv.recoverAttachmentStorage(); err != nil {
				t.Fatalf("conversation corruption blocked startup recovery: %v", err)
			}
			if _, err := store.Path(corrupt, atRisk.ID); err != nil {
				t.Fatalf("attachment in corrupt conversation was lost: %v", err)
			}
			if _, err := store.Path(healthy, orphan.ID); !os.IsNotExist(err) {
				t.Fatalf("abandoned upload in healthy conversation was not pruned: %v", err)
			}
		})
	}
}
