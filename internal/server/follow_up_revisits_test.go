package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// FOLLOWUP-DESIGN-2 (TS-16.R10): every admitted selection fits the delivery
// budget. Maximum-size valid items are clipped visibly, keep their identity
// and leave the instructions whole; a fixed part over the budget is refused
// before any effect.
func TestRevisitBodyBoundsMaximumItems(t *testing.T) {
	items := make([]state.FollowUp, 20)
	for i := range items {
		sources := make([]state.FollowUpSource, followUpMaxSources)
		for j := range sources {
			sources[j] = state.FollowUpSource{Label: strings.Repeat("l", 500), Kind: "file", Path: "/p/x.go", LineFrom: 1, LineTo: 9, AgentID: "a_src"}
		}
		items[i] = state.FollowUp{ItemID: fmt.Sprintf("fu_%02d", i), Revision: 3, Status: "open", OriginAgentID: "a_origin",
			OriginName: strings.Repeat("n", 256), Title: strings.Repeat("t", followups.MaxTitle),
			Description: strings.Repeat("d", followups.MaxDescription), CaptureSelection: strings.Repeat("s", followups.MaxSelection),
			CaptureInput: strings.Repeat("i", 16000), Sources: sources}
	}
	instructions := strings.Repeat("x", followups.RevisitMaxInstructions)
	body, err := followups.RevisitBody(items, instructions)
	if err != nil {
		t.Fatalf("maximum valid selection refused: %v", err)
	}
	if len(body) > maxAnnotationMailBytes {
		t.Fatalf("body is %d bytes, over %d", len(body), maxAnnotationMailBytes)
	}
	for _, f := range items {
		if !strings.Contains(body, "["+f.ItemID+", revision 3, open]") {
			t.Fatalf("item %s lost its identity line", f.ItemID)
		}
	}
	if !strings.Contains(body, "Instructions: "+instructions) || !strings.Contains(body, "…") {
		t.Fatal("instructions were cut or clipping was not marked")
	}
	// A single maximum item still fits and marks where it was clipped.
	one, err := followups.RevisitBody(items[:1], "")
	if err != nil || len(one) > maxAnnotationMailBytes || !strings.Contains(one, " … [clipped; read the full follow-up]") {
		t.Fatalf("single item = %d bytes, %v", len(one), err)
	}
	// Clipping multi-byte prose lands on a rune boundary at every share size.
	for n := 1; n <= 12; n++ {
		mixed := append([]state.FollowUp(nil), items[:n]...)
		for i := range mixed {
			mixed[i].Description = strings.Repeat("é界😀", followups.MaxDescription/9)
			mixed[i].CaptureSelection = strings.Repeat("界", followups.MaxSelection/3)
			mixed[i].Sources = nil
		}
		got, err := followups.RevisitBody(mixed, "")
		if err != nil || len(got) > maxAnnotationMailBytes || !utf8.ValidString(got) {
			t.Fatalf("%d multi-byte items = %d bytes, valid %v, %v", n, len(got), utf8.ValidString(got), err)
		}
	}
	// Wide multi-byte titles can push the fixed part over the budget.
	wide := make([]state.FollowUp, 20)
	for i := range wide {
		wide[i] = state.FollowUp{ItemID: fmt.Sprintf("fu_%02d", i), Revision: 1, Status: "open",
			Title: strings.Repeat("界", 200), OriginName: strings.Repeat("界", 100), OriginAgentID: "a_origin"}
	}
	if _, err := followups.RevisitBody(wide, strings.Repeat("界", followups.RevisitMaxInstructions)); err == nil {
		t.Fatal("oversized fixed part admitted")
	} else if _, ok := err.(followups.Validation); !ok {
		t.Fatalf("refusal is not an editable validation: %T %v", err, err)
	}
}

func agentItem(t *testing.T, srv *Server, agentID, req string) state.FollowUp {
	t.Helper()
	created, _, err := srv.AgentCreateFollowUp(agentID, messaging.AgentFollowUpCreate{RequestID: req, Title: "Check " + req, Description: "Decide " + req + "."})
	if err != nil {
		t.Fatal(err)
	}
	return created.(state.FollowUp)
}

func revisitRequest(req string, items []state.FollowUp, kind, agentID string) map[string]any {
	sel := []map[string]any{}
	for _, f := range items {
		sel = append(sel, map[string]any{"item_id": f.ItemID, "expected_revision": f.Revision})
	}
	body := map[string]any{"request_id": req, "items": sel, "instructions": "Answer these.", "target": map[string]any{"kind": kind, "agent_id": agentID}}
	if kind == "new" {
		body["launch"] = map[string]any{"role": "furole", "name": "Revisitor"}
	}
	return body
}

func projectAgents(t *testing.T, srv *Server) int {
	t.Helper()
	all, err := srv.stateStore.ListAgents()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range all {
		if a.Project == "fuproj" {
			n++
		}
	}
	return n
}

// FOLLOWUP-DESIGN-1 (TS-16.R11): New agent reserves its identity in the
// receipt before launch. After the launch stands and the response is lost,
// the reopened composer finds the receipt by listing, sees the same recipient
// and finishes delivery once, without launching a second agent.
func TestFollowUpRevisitNewAgentRecoversAfterLostResponse(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "n1")
	r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest("rv-new", []state.FollowUp{f}, "new", "")).decision())
	if err != nil || r.TargetAgentID == "" || r.State != state.RevisitPrepared {
		t.Fatalf("accept = %+v %v", r, err)
	}
	reserved := r.TargetAgentID
	// The launch stands, then the process loses its place before confirmation.
	if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", "", state.RevisitPrepared); err != nil {
		t.Fatal(err)
	}
	r.State = state.RevisitLaunching
	if err := srv.launchRevisitAgent(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	agentsAfterLaunch := projectAgents(t, srv)
	if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", "", state.RevisitLaunched); err != nil {
		t.Fatal(err)
	}
	// A fresh composer with no saved id lists the collection's unsettled receipts.
	code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups/revisits?collection="+f.CollectionID, nil)
	var listed struct{ Revisits []state.FollowUpRevisit }
	_ = json.Unmarshal(body, &listed)
	if code != http.StatusOK || len(listed.Revisits) != 1 || listed.Revisits[0].TargetAgentID != reserved || listed.Revisits[0].State != state.RevisitLaunching {
		t.Fatalf("unsettled list = %d %s", code, body)
	}
	// A new command for the same item is refused until this one settles.
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-other", []state.FollowUp{f}, "new", ""))
	if code != http.StatusConflict || !strings.Contains(string(body), "revisit_pending") {
		t.Fatalf("second command = %d %s", code, body)
	}
	// Retry resumes by request id: the reserved agent exists, so it is not relaunched.
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", map[string]any{"request_id": "rv-new", "collection_id": f.CollectionID, "resume": true})
	var got state.FollowUpRevisit
	_ = json.Unmarshal(body, &got)
	if code != http.StatusOK || got.State != state.RevisitDelivered || got.TargetAgentID != reserved {
		t.Fatalf("resume = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups/revisits?collection="+f.CollectionID+"&request_id=rv-new", nil)
	_ = json.Unmarshal(body, &listed)
	if code != http.StatusOK || len(listed.Revisits) != 1 || listed.Revisits[0].State != state.RevisitDelivered {
		t.Fatalf("terminal lookup = %d %s", code, body)
	}
	if n := projectAgents(t, srv); n != agentsAfterLaunch {
		t.Fatalf("retry launched another agent: %d -> %d", agentsAfterLaunch, n)
	}
	// Replaying the original full request returns the settled receipt.
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-new", []state.FollowUp{f}, "new", ""))
	if code != http.StatusOK || !strings.Contains(string(body), `"state":"delivered"`) {
		t.Fatalf("replay = %d %s", code, body)
	}
	mail, err := srv.stateStore.ListMessages(reserved, false, 50)
	if err != nil || len(mail) != 1 || !strings.Contains(mail[0].Body, f.ItemID) || !strings.Contains(mail[0].Body, "Instructions: Answer these.") {
		t.Fatalf("recipient mail = %+v %v", mail, err)
	}
	if cur, _ := srv.stateStore.ReadFollowUp(f.ItemID); cur.Revision != f.Revision || cur.Status != "open" {
		t.Fatalf("revisit changed the item: %+v", cur)
	}
}

func TestFollowUpRevisitRejectsPreHandshakeIdentity(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "pre-handshake")
	r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest("rv-before-ready", []state.FollowUp{f}, "new", "")).decision())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", "", state.RevisitPrepared); err != nil {
		t.Fatal(err)
	}
	origin, err := srv.stateStore.ReadAgent(agentID)
	if err != nil {
		t.Fatal(err)
	}
	origin.AgentID, origin.Name = r.TargetAgentID, "Interrupted"
	if err := srv.stateStore.WriteAgent(origin); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", map[string]any{
		"request_id": r.RequestID, "collection_id": r.CollectionID, "resume": true,
	})
	if code == http.StatusOK || !strings.Contains(string(body), "revisit_uncertain") {
		t.Fatalf("resume = %d %s", code, body)
	}
	mail, err := srv.stateStore.ListMessages(r.TargetAgentID, false, 50)
	if err != nil || len(mail) != 0 || srv.registry.Generation(r.TargetAgentID) != "" {
		t.Fatalf("unexpected mail or launch for unconfirmed recipient: %+v %v", mail, err)
	}
}

func TestFollowUpRevisitRefusesReplacementProjectOnResume(t *testing.T) {
	for _, launched := range []bool{false, true} {
		t.Run(fmt.Sprintf("launched=%t", launched), func(t *testing.T) {
			srv, h, agentID, _ := followUpServer(t, nil)
			f := agentItem(t, srv, agentID, "replacement")
			r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest("rv-replacement", []state.FollowUp{f}, "new", "")).decision())
			if err != nil {
				t.Fatal(err)
			}
			if launched {
				if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", "", state.RevisitPrepared); err != nil {
					t.Fatal(err)
				}
				r.State = state.RevisitLaunching
				if err := srv.launchRevisitAgent(context.Background(), r); err != nil {
					t.Fatal(err)
				}
			}
			project, err := srv.configStore.ReadProject("fuproj")
			if err != nil {
				t.Fatal(err)
			}
			code, body := sendJSON(t, h, http.MethodDelete, "/api/projects/fuproj?force=true", nil)
			if code != http.StatusNoContent {
				t.Fatalf("delete = %d %s", code, body)
			}
			project.FollowUpToken = ""
			if err := srv.configStore.WriteProject("fuproj", project); err != nil {
				t.Fatal(err)
			}
			before := projectAgents(t, srv)
			code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", map[string]any{
				"request_id": r.RequestID, "collection_id": r.CollectionID, "resume": true,
			})
			if code == http.StatusOK || !strings.Contains(string(body), "replaced") {
				t.Fatalf("resume = %d %s", code, body)
			}
			mail, err := srv.stateStore.ListMessages(r.TargetAgentID, false, 50)
			if err != nil || len(mail) != 0 || projectAgents(t, srv) != before {
				t.Fatalf("replacement caused a launch or delivery: %+v %v", mail, err)
			}
		})
	}
}

func TestFollowUpRevisitOverlapBeyondRecoveryPage(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "buried")
	for i := range 101 {
		itemID := fmt.Sprintf("filler-%d", i)
		if i == 100 {
			itemID = f.ItemID
		}
		// Filler receipts name items that do not exist, so they are written
		// directly rather than through revision-checked admission.
		_, err := srv.stateStore.DB().Exec(`INSERT INTO follow_up_revisits (collection_id, request_id, payload_hash, item_ids,
 instructions, target_kind, target_agent_id, target_name, launch_json, body, state, delivery, effect_id, error, created_at, updated_at)
 VALUES (?, ?, '', ?, '', 'new', '', '', '', '', 'prepared', '', '', '', ?, ?)`,
			f.CollectionID, fmt.Sprintf("rv-%03d", i), `["`+itemID+`"]`, fmt.Sprintf("2026-01-01T00:00:%02dZ", i%60), fmt.Sprintf("2026-01-01T00:%02d:00Z", i/60))
		if err != nil {
			t.Fatal(err)
		}
	}
	list, err := srv.stateStore.UnsettledFollowUpRevisits(f.CollectionID)
	if err != nil || len(list) != 100 || list[len(list)-1].RequestID == "rv-100" {
		t.Fatalf("test needs the overlapping receipt hidden beyond the listing page: %d %v", len(list), err)
	}
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-blocked", []state.FollowUp{f}, "new", ""))
	if code != http.StatusConflict || !strings.Contains(string(body), `"request_id":"rv-100"`) {
		t.Fatalf("overlap = %d %s", code, body)
	}
}

func TestFollowUpRevisitConcurrentOverlapAdmitsOneCommand(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "concurrent")
	start := make(chan struct{})
	results := make(chan string, 2)
	for _, requestID := range []string{"rv-concurrent-1", "rv-concurrent-2"} {
		input := revisitRequest(requestID, []state.FollowUp{f}, "new", "")
		// Keep the winner unsettled through both attempts.
		input["launch"] = map[string]any{"role": "missing-role"}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			req := httptest.NewRequest(http.MethodPost, "http://localhost/api/follow-ups/revisits", strings.NewReader(string(raw)))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			results <- w.Body.String()
		}()
	}
	close(start)
	first, second := <-results, <-results
	if strings.Contains(first, "revisit_pending") == strings.Contains(second, "revisit_pending") {
		t.Fatalf("expected one overlap refusal: %s / %s", first, second)
	}
	list, err := srv.stateStore.UnsettledFollowUpRevisits(f.CollectionID)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected one receipt: %+v %v", list, err)
	}
}

// TS-16.R11: a reserved identity whose launch was rolled back is relaunched
// under the same id by the full ordinary path.
func TestFollowUpRevisitNewAgentLaunchesAndDeliversOnce(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "n2")
	before := projectAgents(t, srv)
	request := revisitRequest("rv-launch", []state.FollowUp{f}, "new", "")
	delete(request["launch"].(map[string]any), "name")
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", request)
	var got state.FollowUpRevisit
	_ = json.Unmarshal(body, &got)
	if code != http.StatusOK || got.State != state.RevisitDelivered {
		t.Fatalf("revisit = %d %s", code, body)
	}
	agent, err := srv.stateStore.ReadAgent(got.TargetAgentID)
	if err != nil || agent.Name == "" || got.TargetName != agent.Name || agent.Project != "fuproj" || projectAgents(t, srv) != before+1 {
		t.Fatalf("launched = %+v %v", agent, err)
	}
	if c, err := srv.followUpCollectionForAgent(agent.AgentID); err != nil || c.CollectionID != f.CollectionID {
		t.Fatalf("new agent cannot read the full item: %+v %v", c, err)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", request)
	var replay state.FollowUpRevisit
	if err := json.Unmarshal(body, &replay); code != http.StatusOK || err != nil || replay.TargetName != agent.Name || replay.TargetAgentID != agent.AgentID {
		t.Fatalf("replay = %d %s", code, body)
	}
	if projectAgents(t, srv) != before+1 {
		t.Fatal("replay launched another agent")
	}
}

// TS-16.R10/R11: source delivery uses the chat-input path once; a replay is
// answered from the receipt, and a lost outcome is reconciled from the
// chat-input receipt rather than prompting again.
func TestFollowUpRevisitSourceDeliversOnce(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "s1")
	req := revisitRequest("rv-src", []state.FollowUp{f}, "source", "")
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", req)
	if code != http.StatusOK || !strings.Contains(string(body), `"state":"delivered"`) {
		t.Fatalf("source revisit = %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")) != *before+1 {
		if time.Now().After(deadline) {
			t.Fatalf("prompts = %d, want %d", promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")), *before+1)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitStatus(t, srv, agentID, "idle")
	sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", req)
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+1 {
		t.Fatalf("replay prompted again: %d", got-*before)
	}
	// A crash after the prompt call leaves the receipt sending; the retained
	// chat-input receipt settles it without another prompt.
	g := agentItem(t, srv, agentID, "s2")
	r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest("rv-lost", []state.FollowUp{g}, "source", "")).decision())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitSending, "", "", "", state.RevisitPrepared); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: agentID, RequestID: followups.RevisitPromptID(r.CollectionID, r.RequestID),
		PayloadHash: "h", MessageJSON: "{}", Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(agentID, followups.RevisitPromptID(r.CollectionID, r.RequestID), "unknown"); err != nil {
		t.Fatal(err)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", map[string]any{"request_id": "rv-lost", "collection_id": r.CollectionID, "resume": true})
	if code != http.StatusConflict || !strings.Contains(string(body), "revisit_uncertain") {
		t.Fatalf("lost outcome = %d %s", code, body)
	}
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+1 {
		t.Fatalf("uncertain receipt was replayed: %d", got-*before)
	}
	// The operator discards it after checking history; the item is free again.
	if code, body = sendJSON(t, h, http.MethodDelete, "/api/follow-ups/revisits/rv-lost?collection="+r.CollectionID, nil); code != http.StatusOK || !strings.Contains(string(body), "discarded") {
		t.Fatalf("discard = %d %s", code, body)
	}
}

// R82-DISCARD-1 (TS-16.R11): DELETE settles a stranded send from durable
// input evidence. Its success releases overlap and never dispatches a prompt.
func TestFollowUpRevisitDiscardSettlesStrandedSource(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	for _, tc := range []struct {
		name, inputDelivery, state, delivery string
	}{
		{"submitted", "submitted", state.RevisitDelivered, "sent"},
		{"missing", "", state.RevisitDiscarded, ""},
		{"uncertain", "unknown", state.RevisitDiscarded, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := agentItem(t, srv, agentID, tc.name)
			items := []state.FollowUp{item}
			r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest(tc.name, items, "source", "")).decision())
			if err != nil {
				t.Fatal(err)
			}
			if moved, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitSending, "", "", "", state.RevisitPrepared); err != nil || !moved {
				t.Fatalf("stage stranded send = %v (%v)", moved, err)
			}
			promptID := followups.RevisitPromptID(r.CollectionID, r.RequestID)
			if tc.inputDelivery != "" {
				if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
					AgentID: agentID, RequestID: promptID, MessageJSON: "{}", Action: "prompt",
				}); err != nil {
					t.Fatal(err)
				}
				if err := srv.stateStore.SetAttachmentDelivery(agentID, promptID, tc.inputDelivery); err != nil {
					t.Fatal(err)
				}
			}
			path := "/api/follow-ups/revisits/" + r.RequestID + "?collection=" + r.CollectionID
			if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER fail_revisit_discard BEFORE UPDATE ON follow_up_revisits
				WHEN OLD.state = 'sending' BEGIN SELECT RAISE(ABORT, 'discard write failed'); END`); err != nil {
				t.Fatal(err)
			}
			code, body := sendJSON(t, h, http.MethodDelete, path, nil)
			if _, err := srv.stateStore.DB().Exec(`DROP TRIGGER fail_revisit_discard`); err != nil {
				t.Fatal(err)
			}
			if code != http.StatusInternalServerError {
				t.Errorf("discard with failed write = %d %s", code, body)
			}
			wantEffect := ""
			if tc.state == state.RevisitDelivered {
				wantEffect = promptID
			}
			for range 2 {
				code, body := sendJSON(t, h, http.MethodDelete, path, nil)
				var got state.FollowUpRevisit
				if err := json.Unmarshal(body, &got); err != nil || code != http.StatusOK ||
					got.State != tc.state || got.Delivery != tc.delivery || got.EffectID != wantEffect || got.TargetAgentID != agentID {
					t.Fatalf("discard = %d %s (%v)", code, body, err)
				}
			}
			next, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest(tc.name+"-next", items, "source", "")).decision())
			if err != nil || next.RequestID != tc.name+"-next" {
				t.Fatalf("admit fresh overlapping command = %+v (%v)", next, err)
			}
			input, err := srv.stateStore.AcceptedAttachmentReceipt(agentID, promptID)
			if tc.inputDelivery == "" {
				if !errors.Is(err, state.ErrNotFound) {
					t.Fatalf("discard admitted a prompt: %+v (%v)", input, err)
				}
			} else if err != nil || input.Delivery != tc.inputDelivery {
				t.Fatalf("discard changed accepted input: %+v (%v)", input, err)
			}
			if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before {
				t.Fatalf("discard dispatched %d provider prompts", got-*before)
			}
		})
	}
}

func TestFollowUpRevisitWakesStoppedSourceAndRefusesArchivedSource(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "stopped-source")
	path := "/api/sessions/" + agentID
	code, body := sendJSON(t, h, http.MethodPost, path+"/stop", nil)
	if code != http.StatusOK {
		t.Fatalf("stop: %d %s", code, body)
	}
	if _, err := srv.stateStore.ReadRunning(agentID); err == nil {
		t.Fatal("test requires a stopped source")
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-wake", []state.FollowUp{f}, "source", ""))
	if code != http.StatusOK || !strings.Contains(string(body), `"state":"delivered"`) || srv.registry.Generation(agentID) == "" {
		t.Fatalf("wake revisit = %d %s", code, body)
	}
	waitStatus(t, srv, agentID, "idle")
	code, body = sendJSON(t, h, http.MethodPost, path+"/archive", nil)
	if code != http.StatusOK {
		t.Fatalf("archive: %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-archived", []state.FollowUp{f}, "source", ""))
	if code == http.StatusOK || srv.registry.Generation(agentID) != "" {
		t.Fatalf("archived source accepted or woke: %d %s", code, body)
	}
}

// TS-16.R11: selections are checked against current revisions before any
// effect, and recipients must belong to the same collection.
func TestFollowUpRevisitRefusesStaleSelectionAndOutsideRecipient(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "v1")
	title := "Changed"
	if _, _, err := srv.UpdateFollowUp(followUpCaller{}, f.ItemID, followUpUpdateInput{RequestID: "e1", ExpectedRevision: f.Revision, Title: &title}); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-stale", []state.FollowUp{f}, "source", ""))
	if code != http.StatusConflict || !strings.Contains(string(body), "revision_conflict") || !strings.Contains(string(body), "Changed") {
		t.Fatalf("stale = %d %s", code, body)
	}
	if list, _ := srv.stateStore.UnsettledFollowUpRevisits(f.CollectionID); len(list) != 0 {
		t.Fatalf("stale selection left a receipt: %+v", list)
	}
	outsider := state.Agent{AgentID: "a_out01", Name: "Outsider", Project: "other", Backend: "claude", Interface: "chat", CreatedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteAgent(outsider); err != nil {
		t.Fatal(err)
	}
	cur, _ := srv.stateStore.ReadFollowUp(f.ItemID)
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-out", []state.FollowUp{cur}, "agent", "a_out01"))
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "not in this project") {
		t.Fatalf("outside recipient = %d %s", code, body)
	}
}

// FOLLOWUP-DESIGN-3 (TS-16.R4): after the project is removed and recreated
// with the same slug, a fresh operator session finds the old collection by
// listing, opens its item by the listed id, and the new incarnation's agents
// still cannot read it.
func TestFollowUpCollectionsDiscoverRetainedHistory(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	old := agentItem(t, srv, agentID, "h1")
	if err := srv.configStore.DeleteProject("fuproj"); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Recreated", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil); code != http.StatusOK {
		t.Fatalf("new incarnation = %d %s", code, body)
	}
	code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups/collections", nil)
	var listed struct {
		Collections []struct {
			CollectionID string `json:"collection_id"`
			Project      string `json:"project"`
			Title        string `json:"title"`
			Active       bool   `json:"active"`
			OpenTotal    int    `json:"open_total"`
			ItemTotal    int    `json:"item_total"`
		}
	}
	if err := json.Unmarshal(body, &listed); err != nil || code != http.StatusOK || len(listed.Collections) != 2 {
		t.Fatalf("collections = %d %s", code, body)
	}
	var retained string
	for _, c := range listed.Collections {
		if c.Project != "fuproj" {
			t.Fatalf("unexpected collection %+v", c)
		}
		if c.Active {
			if c.Title != "Recreated" || c.ItemTotal != 0 {
				t.Fatalf("active = %+v", c)
			}
		} else {
			retained = c.CollectionID
			if c.Title != "Follow-ups" || c.OpenTotal != 1 || c.ItemTotal != 1 {
				t.Fatalf("retained = %+v", c)
			}
		}
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?collection="+retained, nil)
	if code != http.StatusOK || !strings.Contains(string(body), old.ItemID) {
		t.Fatalf("open retained = %d %s", code, body)
	}
	fresh := state.Agent{AgentID: "a_fresh1", Name: "Fresh", Project: "fuproj", Backend: "claude", Interface: "chat", CreatedAt: time.Now().UTC().Add(time.Second)}
	if err := srv.stateStore.WriteAgent(fresh); err != nil {
		t.Fatal(err)
	}
	srv.bindFollowUpOriginAtLaunch(fresh)
	if _, err := srv.AgentReadFollowUp("a_fresh1", old.ItemID); err == nil {
		t.Fatal("new incarnation agent read the retained item")
	}
}

func decodeRevisitInput(t *testing.T, body map[string]any) followUpRevisitInput {
	t.Helper()
	raw, _ := json.Marshal(body)
	var in followUpRevisitInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	return in
}

// ARCH-POST028-4 (TS-16.R11, INV §§5/15): admission rechecks every expected
// revision in the receipt transaction. An edit that won after the server's
// reads refuses the command with no receipt, so nothing launches or sends.
func TestFollowUpRevisitAdmissionRefusesSupersededRevisionAtomically(t *testing.T) {
	srv, _, agentID, _ := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "race")
	title := "Edited after review"
	if _, _, err := srv.UpdateFollowUp(followUpCaller{}, f.ItemID, followUpUpdateInput{RequestID: "race-edit", ExpectedRevision: f.Revision, Title: &title}); err != nil {
		t.Fatal(err)
	}
	// The receipt was rendered from f.Revision; the edit committed in between.
	_, err := srv.stateStore.AdmitFollowUpRevisit(state.FollowUpRevisit{
		CollectionID: f.CollectionID, RequestID: "rv-race", ItemIDs: []string{f.ItemID}, TargetKind: "source",
		TargetAgentID: agentID, Body: "superseded " + f.Title,
	}, map[string]int64{f.ItemID: f.Revision})
	if !errors.Is(err, state.ErrRevisitSelectionChanged) {
		t.Fatalf("admission of superseded content = %v", err)
	}
	if _, err := srv.stateStore.FollowUpRevisit(f.CollectionID, "rv-race"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("refused admission left a receipt: %v", err)
	}
	if list, _ := srv.stateStore.UnsettledFollowUpRevisits(f.CollectionID); len(list) != 0 {
		t.Fatalf("refused admission left receipts: %+v", list)
	}
}

// ARCH-POST028-4 (TS-16.R11): the original request replays its settled
// receipt after the selected item changed and the recipient stopped; it is
// answered from the receipt, not refused by current admission, and sends
// nothing again.
func TestFollowUpRevisitReplaysSettledReceiptAfterLaterChanges(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	f := agentItem(t, srv, agentID, "replay-later")
	req := revisitRequest("rv-replay-later", []state.FollowUp{f}, "source", "")
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", req)
	if code != http.StatusOK || !strings.Contains(string(body), `"state":"delivered"`) {
		t.Fatalf("revisit = %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")) != *before+1 {
		if time.Now().After(deadline) {
			t.Fatal("revisit prompt never arrived")
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitStatus(t, srv, agentID, "idle")
	title := "Changed after delivery"
	if _, _, err := srv.UpdateFollowUp(followUpCaller{}, f.ItemID, followUpUpdateInput{RequestID: "later-edit", ExpectedRevision: f.Revision, Title: &title}); err != nil {
		t.Fatal(err)
	}
	if code, body := sendJSON(t, h, http.MethodPost, "/api/sessions/"+agentID+"/archive", nil); code != http.StatusOK {
		t.Fatalf("archive = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", req)
	if code != http.StatusOK || !strings.Contains(string(body), `"state":"delivered"`) || !strings.Contains(string(body), `"request_id":"rv-replay-later"`) {
		t.Fatalf("replay after changes = %d %s", code, body)
	}
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+1 {
		t.Fatalf("replay prompted again: %d", got-*before)
	}
	// A different request for the changed item is still checked currently.
	other := revisitRequest("rv-replay-other", []state.FollowUp{f}, "source", "")
	if code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", other); code != http.StatusConflict || !strings.Contains(string(body), "revision_conflict") {
		t.Fatalf("new command with stale revision = %d %s", code, body)
	}
}

// ARCH-POST028-5 (TS-16.R11, TS-09.R69, INV §§2/15/19): a source Revisit
// whose prompt was admitted as assignment input, then moved by handoff to the
// assignment's new owner and delivered there, is reconciled from that moved
// receipt. A retry after the lost settlement records the delivery and never
// sends to either agent again.
func TestFollowUpRevisitReconcilesInputMovedByAssignmentHandoff(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	srv.recovering.Store(true)
	f := agentItem(t, srv, agentID, "handoff")
	r, err := srv.followUps().revisit.AcceptRevisit(decodeRevisitInput(t, revisitRequest("rv-handoff", []state.FollowUp{f}, "source", "")).decision())
	if err != nil {
		t.Fatal(err)
	}
	task := createPipelineSnapshotTask(t, srv, "pr_revisit", "tk_revisit", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id=? WHERE task_id=?`, agentID, task.TaskID); err != nil {
		t.Fatal(err)
	}
	// The send is admitted as assignment input, then settlement is lost: the
	// receipt stays sending as after a crash.
	if _, err := srv.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitSending, "", "", "", state.RevisitPrepared); err != nil {
		t.Fatal(err)
	}
	promptID := followups.RevisitPromptID(r.CollectionID, r.RequestID)
	delivery, _, ae := srv.deliverConversationPrompt(context.Background(), agentID, runtime.Message{Text: r.Body, RequestID: promptID}, false)
	if ae != nil || delivery != "queued" {
		t.Fatalf("admission = %q %v", delivery, ae)
	}
	// Handoff moves the accepted input to the assignment's new owner, which delivers it.
	successor := "a_succ01"
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: successor, Name: "Successor", Project: "fuproj", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='running', assigned_agent_id=? WHERE task_id=?`, successor, task.TaskID); err != nil {
		t.Fatal(err)
	}
	moved, ok, err := srv.stateStore.TakeQueuedAssignmentInput(successor)
	if err != nil || !ok || moved.RequestID != promptID || moved.SourceAgentID != agentID {
		t.Fatalf("handoff claim = %+v %v %v", moved, ok, err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(successor, promptID, "submitted"); err != nil {
		t.Fatal(err)
	}
	// The original recipient has since taken another assignment, so a replay
	// that missed the moved receipt would be admitted there as new input.
	next := createPipelineSnapshotTask(t, srv, "pr_revisit_next", "tk_revisit_next", inputSnapshot)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id=? WHERE task_id=?`, agentID, next.TaskID); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", map[string]any{"request_id": r.RequestID, "collection_id": r.CollectionID, "resume": true})
	var got state.FollowUpRevisit
	_ = json.Unmarshal(body, &got)
	if code != http.StatusOK || got.State != state.RevisitDelivered || got.Delivery != "sent" || got.EffectID != promptID {
		t.Fatalf("retry after handoff = %d %s", code, body)
	}
	time.Sleep(100 * time.Millisecond)
	if n := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); n != *before {
		t.Fatalf("retry sent %d provider prompts", n-*before)
	}
	if _, err := srv.stateStore.AttachmentReceipt(agentID, promptID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("retry admitted a second input on the original recipient: %v", err)
	}
	var rows int
	if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM attachment_receipts WHERE request_id = ?`, promptID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("input receipts for the revisit = %d %v, want 1", rows, err)
	}
}
