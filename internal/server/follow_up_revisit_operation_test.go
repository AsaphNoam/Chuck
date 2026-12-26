package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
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
	op := followUpRevisitOperation{
		store: store,
		readItem: func(id string) (state.FollowUp, state.FollowUpCollection, error) {
			f, err := store.ReadFollowUp(id)
			return f, collection, err
		},
		activeCollection: func(slug string) (state.FollowUpCollection, error) {
			if slug != "alpha" {
				t.Fatalf("project lookup = %q, want alpha", slug)
			}
			return collection, nil
		},
	}
	in := r82Input("reserve", "new", "", item)
	in.Launch = &launchRequest{Role: "reviewer", Project: "other", Interface: "terminal"}
	got, err := op.acceptRevisit(in)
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

// TS-16.R11: a failure after conversation admission leaves the Revisit
// recoverable from SQLite, with one recipient and one input effect.
func TestFollowUpRevisitRecoversAfterSettlementWriteFails(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	collection, err := store.EnsureFollowUpCollection("alpha", "alpha-token", "Alpha")
	if err != nil {
		t.Fatal(err)
	}
	const agent = "a_revisit"
	if err := store.WriteAgent(state.Agent{
		AgentID: agent, Name: "Source", Project: "alpha", Interface: "chat", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	item, _, err := store.CreateFollowUp(state.FollowUpRequest{
		CollectionID: collection.CollectionID, Caller: "operator", Op: "create", RequestID: "capture",
	}, state.FollowUp{OriginAgentID: agent, Title: "Review notes"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.AdmitFollowUpRevisit(state.FollowUpRevisit{
		CollectionID: collection.CollectionID, RequestID: "revisit", ItemIDs: []string{item.ItemID},
		TargetKind: "source", TargetAgentID: agent, Body: "Review the saved notes.",
	}, map[string]int64{item.ItemID: item.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`CREATE TRIGGER fail_revisit_settlement BEFORE UPDATE ON follow_up_revisits
		WHEN NEW.state = 'delivered' BEGIN SELECT RAISE(ABORT, 'settlement failed'); END`); err != nil {
		t.Fatal(err)
	}

	var promptID string
	op := followUpRevisitOperation{store: store, inFlight: make(map[string]bool)}
	op.deliverPrompt = func(_ context.Context, recipient string, msg runtime.Message) (string, *runtime.APIError) {
		current, err := store.FollowUpRevisit(receipt.CollectionID, receipt.RequestID)
		if err != nil || current.State != state.RevisitSending || recipient != agent || msg.Text != receipt.Body ||
			msg.RequestID == "" || promptID != "" {
			t.Fatalf("unexpected delivery: receipt=%+v, recipient=%q, message=%+v (%v)", current, recipient, msg, err)
		}
		if _, err := op.discard(receipt.CollectionID, receipt.RequestID); !errors.Is(err, state.ErrFollowUpInvalid) {
			t.Fatalf("discard during delivery = %v, want active-command refusal", err)
		}
		promptID = msg.RequestID
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateAttachmentReceipt(state.AttachmentReceipt{
			AgentID: recipient, RequestID: msg.RequestID, MessageJSON: string(raw), Action: "prompt",
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetAttachmentDelivery(recipient, msg.RequestID, "submitted"); err != nil {
			t.Fatal(err)
		}
		return "sent", nil
	}
	if _, err := op.run(t.Context(), receipt); err == nil || !strings.Contains(err.Error(), "settlement failed") {
		t.Fatalf("initial send ended with %v, want settlement failure", err)
	}
	if _, err := store.DB().Exec(`DROP TRIGGER fail_revisit_settlement`); err != nil {
		t.Fatal(err)
	}
	restarted := followUpRevisitOperation{
		store: store, inFlight: make(map[string]bool),
		deliverPrompt: func(context.Context, string, runtime.Message) (string, *runtime.APIError) {
			t.Fatal("recovery tried to send the prompt again")
			return "", nil
		},
	}
	for range 2 {
		got, err := restarted.run(t.Context(), receipt)
		if err != nil || got.State != state.RevisitDelivered || got.TargetAgentID != agent ||
			got.Delivery != "sent" || got.EffectID != promptID {
			t.Fatalf("recovered receipt = %+v (%v)", got, err)
		}
	}
}
