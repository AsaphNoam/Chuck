package followups

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestSidecarWriteAdmissionFencesReplacementAndRetry(t *testing.T) {
	for _, retry := range []bool{false, true} {
		name := "replacement"
		if retry {
			name = "retry after replacement"
		}
		t.Run(name, func(t *testing.T) {
			store, err := state.Open(t.TempDir())
			mustFollowUp(t, err)
			defer store.Close()
			collection, err := store.EnsureFollowUpCollection("alpha", "token", "Alpha")
			mustFollowUp(t, err)
			req := state.FollowUpRequest{CollectionID: collection.CollectionID, Caller: "operator", Op: "create", RequestID: "capture"}
			owner := NewGeneration(store, slog.New(slog.DiscardHandler))
			item, _, err := owner.Capture(req, state.FollowUp{Title: "Saved", OriginAgentID: "source"}, nil, true)
			mustFollowUp(t, err)
			claimed, ok, err := store.ClaimFollowUpGeneration(item.ItemID)
			mustFollowUp(t, err)
			if !ok {
				t.Fatal("attempt was not claimed")
			}
			held := false
			guard := func(id string, admit func(bool) error) error {
				if id != item.OriginAgentID {
					t.Fatalf("guarded %q", id)
				}
				held = true
				defer func() { held = false }()
				return admit(false)
			}
			writes := 0
			admit := func() error {
				return owner.AdmitSidecar(claimed, guard, func() bool {
					if !held {
						t.Error("origin checked outside the lifecycle lease")
					}
					return true
				}, func() error {
					writes++
					return nil
				})
			}
			mustFollowUp(t, admit())
			req.Op, req.RequestID = "update", "replace"
			title := "Operator title"
			edited, _, err := owner.Mutate(req, item.ItemID, claimed.Revision, state.FollowUpMutation{Title: &title})
			mustFollowUp(t, err)
			if retry {
				req.RequestID = "retry"
				_, _, err = owner.Mutate(req, item.ItemID, edited.Revision, state.FollowUpMutation{Retry: true})
				mustFollowUp(t, err)
			}
			if err := admit(); !errors.Is(err, state.ErrFollowUpConflict) || writes != 1 {
				t.Fatalf("stale admission = %v, total writes = %d", err, writes)
			}
		})
	}
}

func mustFollowUp(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAbandonedFormulationKeepsNewerWork(t *testing.T) {
	store, err := state.Open(t.TempDir())
	mustFollowUp(t, err)
	defer store.Close()
	collection, err := store.EnsureFollowUpCollection("alpha", "token", "Alpha")
	mustFollowUp(t, err)
	req := state.FollowUpRequest{CollectionID: collection.CollectionID, Caller: "operator", Op: "create", RequestID: "capture"}
	owner := NewGeneration(store, slog.New(slog.DiscardHandler))
	item, _, err := owner.Capture(req, state.FollowUp{Title: "Saved", OriginAgentID: "source"}, nil, true)
	mustFollowUp(t, err)
	claimed, ok, err := store.ClaimFollowUpGeneration(item.ItemID)
	mustFollowUp(t, err)
	if !ok {
		t.Fatal("attempt was not claimed")
	}
	_, err = store.DB().Exec("CREATE TRIGGER refuse_interruption BEFORE UPDATE OF gen_state ON follow_ups WHEN OLD.gen_state='running' BEGIN SELECT RAISE(ABORT, 'write refused'); END")
	mustFollowUp(t, err)
	owner.abandon(item.ItemID, claimed.Generation.Attempt)
	if owner.PendingInterrupted() != 1 {
		t.Fatal("the refused interruption was not retained")
	}
	_, err = store.DB().Exec("DROP TRIGGER refuse_interruption")
	mustFollowUp(t, err)
	title := "Operator title"
	req.Op, req.RequestID = "update", "replace"
	edited, _, err := owner.Mutate(req, item.ItemID, claimed.Revision, state.FollowUpMutation{Title: &title})
	mustFollowUp(t, err)
	owner.retryAbandoned()
	got, err := store.ReadFollowUp(item.ItemID)
	mustFollowUp(t, err)
	if got.Title != title || got.Revision != edited.Revision || got.Generation.State != edited.Generation.State || owner.PendingInterrupted() != 0 {
		t.Fatalf("abandoned attempt changed a replacement: %+v", got)
	}
}
