package server

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-16.R10–R11: admission alone reserves and records a New recipient.
func TestR82SelectionAdmissionWithoutServer(t *testing.T) {
	store, err := state.Open(t.TempDir())
	r82Must(t, err)
	defer store.Close()
	collection, err := store.EnsureFollowUpCollection("alpha", "alpha-token", "Alpha")
	r82Must(t, err)
	item, _, err := store.CreateFollowUp(state.FollowUpRequest{
		CollectionID: collection.CollectionID, Caller: "operator", Op: "create", RequestID: "capture",
	}, state.FollowUp{Title: "Review notes"}, nil, false)
	r82Must(t, err)
	op := followups.NewRevisit(store, followups.RevisitEffects{
		ReadItem: func(id string) (state.FollowUp, state.FollowUpCollection, error) {
			f, err := store.ReadFollowUp(id)
			return f, collection, err
		},
		ActiveCollection: func(slug string) (state.FollowUpCollection, error) {
			if slug != "alpha" {
				t.Fatalf("project lookup = %q, want alpha", slug)
			}
			return collection, nil
		},
	})
	in := r82Input("reserve", "new", "", item)
	in.Launch = &launchRequest{Role: "reviewer", Project: "other", Interface: "terminal"}
	got, err := op.AcceptRevisit(in.decision())
	r82Must(t, err)
	saved, err := store.FollowUpRevisit(collection.CollectionID, "reserve")
	r82Must(t, err)
	var launch launchRequest
	r82Must(t, json.Unmarshal([]byte(saved.LaunchJSON), &launch))
	if saved.State != state.RevisitPrepared || saved.TargetAgentID == "" || saved.TargetAgentID != got.TargetAgentID ||
		saved.EffectID != "" || launch.Role != "reviewer" || launch.Project != "alpha" || launch.Interface != "chat" {
		t.Fatalf("unexpected reserved receipt: %+v", saved)
	}
	if _, err := store.ReadAgent(saved.TargetAgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("agent lookup after admission = %v, want no agent", err)
	}
}
