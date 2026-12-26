package server

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R82 / TS-16.R8. Start at a settled provider outcome and observe
// what actually commits in SQLite under the server's lifecycle exclusion.
func TestFollowUpPublicationSettlesCurrentAttempt(t *testing.T) {
	for _, tc := range []struct {
		name, wantState, wantError string
	}{
		{name: "current", wantState: "completed"},
		{name: "lifecycle claim", wantState: "failed", wantError: "originating conversation changed"},
		{name: "origin replaced", wantState: "failed", wantError: "originating conversation changed"},
		{name: "cancelled", wantState: "failed", wantError: "cancelled"},
		{name: "deadline", wantState: "failed", wantError: "time bound"},
		{name: "resolved", wantState: "superseded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			srv := &Server{stateStore: store, agentLifecycle: agentLifecycle{lifecycleGate: newLifecycleGate()}, log: slog.New(slog.DiscardHandler)}
			collection, err := store.EnsureFollowUpCollection("project", "token", "Project")
			if err != nil {
				t.Fatal(err)
			}
			request := state.FollowUpRequest{
				Caller: "operator", CollectionID: collection.CollectionID, Op: "create", RequestID: "capture", PayloadHash: "capture-content",
			}
			const agent = "a_origin"
			source := state.FollowUpSource{Label: "Pin", Kind: "passage", AgentID: agent, SeqFrom: 5, SeqTo: 5, Excerpt: "keep this exact text"}
			saved, _, err := store.CreateFollowUp(request, state.FollowUp{
				OriginAgentID: agent, OriginName: "Origin", Title: "Raw capture", CaptureInput: "keep this note",
			}, []state.FollowUpSource{source}, true)
			if err != nil {
				t.Fatal(err)
			}
			claimed, ok, err := store.ClaimFollowUpGeneration(saved.ItemID)
			if err != nil || !ok {
				t.Fatalf("claim: ok=%v err=%v", ok, err)
			}
			ctx := t.Context()
			switch tc.name {
			case "lifecycle claim":
				if !srv.claimLifecycle(agent) {
					t.Fatal("could not claim origin lifecycle")
				}
				defer srv.releaseLifecycle(agent)
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "deadline":
				expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
				ctx = expired
			case "resolved":
				request.Op, request.RequestID, request.PayloadHash = "resolve", "resolution", "resolution-content"
				saved, _, _, err = store.MutateFollowUp(request, saved.ItemID, saved.Revision, state.FollowUpMutation{Status: "resolved"})
				if err != nil {
					t.Fatal(err)
				}
			}
			matchesOrigin := func() bool {
				if srv.lifecycleMu.TryLock() {
					srv.lifecycleMu.Unlock()
					t.Error("origin was checked outside lifecycle exclusion")
				}
				return tc.name != "origin replaced"
			}
			outcome := runtime.SidecarOutcome{
				Status: runtime.SidecarSucceeded, Route: runtime.SidecarRouteFresh,
				Text: `{"title":"Formulated title","description":"Formulated description"}`,
			}
			formulation := followUpFormulation{store: store, log: srv.log, lifecycle: &srv.lifecycleGate, item: claimed}
			if formulation.publish(ctx, outcome, false, matchesOrigin, nil) {
				t.Fatal("fresh result asked for a continuation")
			}
			got, err := store.ReadFollowUp(saved.ItemID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Generation.State != tc.wantState || !strings.Contains(got.Generation.Error, tc.wantError) ||
				got.Generation.Attempt != claimed.Generation.Attempt || got.Status != saved.Status ||
				got.CaptureInput != saved.CaptureInput || len(got.Sources) != 1 || got.Sources[0].Excerpt != source.Excerpt {
				t.Fatalf("unexpected durable outcome: %+v", got)
			}
			if tc.name == "current" {
				if got.Title != "Formulated title" || got.Description != "Formulated description" ||
					got.Revision != saved.Revision+1 || got.Generation.Route != "fresh" {
					t.Fatalf("publication did not commit once: %+v", got)
				}
			} else if got.Title != saved.Title || got.Description != saved.Description || got.Revision != saved.Revision {
				t.Fatalf("ineligible result changed the capture: %+v", got)
			}
		})
	}
}
