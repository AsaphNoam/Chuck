package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// The actual HTTP list must preserve archived-origin evidence, canonical counts
// and a default-page cursor, without requiring an active project or provider.
func TestFollowUpHTTPListEvidenceAndDefaultPaging(t *testing.T) {
	srv := testServer(t, true)
	c, err := srv.stateStore.EnsureFollowUpCollection("deleted-project", "retained-token", "Retained")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 201; i++ {
		origin := "archived-origin"
		if i == 200 {
			origin = "other-origin"
		}
		f, _, err := srv.stateStore.CreateFollowUp(state.FollowUpRequest{Caller: "operator", CollectionID: c.CollectionID, Op: "create", RequestID: fmt.Sprint(i), PayloadHash: fmt.Sprint(i)},
			state.FollowUp{OriginAgentID: origin, Title: fmt.Sprint(i)},
			[]state.FollowUpSource{{Kind: "passage", AgentID: origin, SeqFrom: 17, Excerpt: "saved exact evidence"}}, false)
		if err != nil {
			t.Fatal(err)
		}
		if i == 200 {
			_, _, _, err = srv.stateStore.MutateFollowUp(state.FollowUpRequest{Caller: "operator", CollectionID: c.CollectionID, Op: "update", RequestID: "resolve", PayloadHash: "resolve"}, f.ItemID, f.Revision, state.FollowUpMutation{Status: "resolved"})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	h := srv.routes()
	type page struct {
		Items      []state.FollowUp `json:"items"`
		Next       string           `json:"next_after"`
		OpenTotal  int              `json:"open_total"`
		OpenCounts map[string]int   `json:"open_counts"`
	}
	code, body := sendJSON(t, h, "GET", "/api/follow-ups?collection="+c.CollectionID, nil)
	var first page
	if code != http.StatusOK || json.Unmarshal(body, &first) != nil || len(first.Items) != 200 || first.Next == "" {
		t.Fatalf("first page: %d %s", code, body)
	}
	if first.OpenTotal != 200 || first.OpenCounts["archived-origin"] != 200 {
		t.Fatalf("canonical counts: %+v", first)
	}
	if len(first.Items[0].Sources) != 1 || first.Items[0].Sources[0].Excerpt != "saved exact evidence" || first.Items[0].Sources[0].SeqFrom != 17 {
		t.Fatalf("source evidence: %+v", first.Items[0])
	}
	code, body = sendJSON(t, h, "GET", "/api/follow-ups?collection="+c.CollectionID+"&after="+first.Next, nil)
	var second page
	if code != http.StatusOK || json.Unmarshal(body, &second) != nil || len(second.Items) != 1 || len(second.Items[0].Sources) != 1 {
		t.Fatalf("next page: %d %s", code, body)
	}
}
