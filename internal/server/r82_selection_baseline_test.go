package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	r82Origin    = "a_111111"
	r82Recipient = "a_222222"
)

func r82SelectionFixture(t *testing.T) (*Server, state.FollowUpCollection) {
	t.Helper()
	cfg := config.NewWithHome(t.TempDir())
	r82Must(t, cfg.EnsureLayout())
	store, err := state.Open(cfg.Home())
	r82Must(t, err)
	t.Cleanup(func() { r82Must(t, store.Close()) })
	s := &Server{configStore: cfg, stateStore: store, log: slog.Default()}
	c := r82Project(t, s, "alpha-incarnation")
	r82Agent(t, s, c, r82Origin, "Origin", "chat", true)
	r82Agent(t, s, c, r82Recipient, "Recipient", "chat", true)
	// Cross the real handler and admission path. A refusal or settled replay
	// must leave every outward effect untouched.
	op := s.followUps().revisit
	op.Launch = func(context.Context, state.FollowUpRevisit) error {
		t.Error("unexpected launch")
		return errors.New("unexpected test launch")
	}
	op.DeliverPrompt = func(context.Context, string, runtime.Message) (string, *runtime.APIError) {
		t.Error("unexpected prompt")
		return "", runtime.NewAPIError(runtime.CodeInternal, "unexpected test prompt")
	}
	op.CommitMail = func(state.FollowUpRevisit) (state.FollowUpRevisit, error) {
		t.Error("unexpected mail")
		return state.FollowUpRevisit{}, errors.New("unexpected test mail")
	}
	op.NotifyMail = func(string) { t.Error("unexpected notification") }
	return s, c
}

func r82Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func r82Project(t *testing.T, s *Server, token string) state.FollowUpCollection {
	t.Helper()
	r82Must(t, s.configStore.WriteProject("alpha", config.Project{
		Title: "Alpha", Cwd: t.TempDir(), FollowUpToken: token,
	}))
	c, err := s.stateStore.EnsureFollowUpCollection("alpha", token, "Alpha")
	r82Must(t, err)
	return c
}

func r82Agent(t *testing.T, s *Server, c state.FollowUpCollection, id, name, iface string, running bool) {
	t.Helper()
	now := time.Now().UTC()
	r82Must(t, s.stateStore.WriteAgent(state.Agent{
		AgentID: id, Name: name, Project: c.ProjectSlug, Interface: iface, CreatedAt: now,
	}))
	bound, err := s.stateStore.BindFollowUpOrigin(id, c.CollectionID)
	if err != nil || bound != c.CollectionID {
		t.Fatalf("agent binding = %q, %v", bound, err)
	}
	if running {
		r82Must(t, s.stateStore.WriteRunning(state.RunningEntry{
			AgentID: id, Interface: iface, SessionID: "test-" + id, Generation: "test", StartedAt: now,
		}))
	}
}

func r82Item(t *testing.T, s *Server, c state.FollowUpCollection, id string, item state.FollowUp, sources ...state.FollowUpSource) state.FollowUp {
	t.Helper()
	f, _, err := s.stateStore.CreateFollowUp(state.FollowUpRequest{
		CollectionID: c.CollectionID, Caller: "operator", Op: "create", RequestID: id,
	}, item, sources, false)
	r82Must(t, err)
	return f
}

func r82Input(id, kind, target string, items ...state.FollowUp) followUpRevisitInput {
	in := followUpRevisitInput{RequestID: id}
	in.Target.Kind, in.Target.AgentID = kind, target
	for _, item := range items {
		in.Items = append(in.Items, followups.RevisitItem{ItemID: item.ItemID, ExpectedRevision: item.Revision})
	}
	return in
}

type r82WireError struct {
	Error struct {
		Message string `json:"message"`
		Details struct {
			Code    string                `json:"code"`
			Items   []state.FollowUp      `json:"items"`
			Revisit state.FollowUpRevisit `json:"revisit"`
		} `json:"details"`
	} `json:"error"`
}

func r82Refusal(t *testing.T, s *Server, in followUpRevisitInput, status int, code, message string) r82WireError {
	t.Helper()
	gotStatus, body := sendJSON(t, http.HandlerFunc(s.handleRevisitFollowUps), "POST", "/api/follow-ups/revisits", in)
	var got r82WireError
	if err := json.Unmarshal(body, &got); err != nil || gotStatus != status ||
		got.Error.Details.Code != code || !strings.Contains(got.Error.Message, message) {
		t.Fatalf("refusal = %d %s (%v), want %d, code %q, message containing %q",
			gotStatus, body, err, status, code, message)
	}
	return got
}

func r82ReceiptCount(t *testing.T, s *Server, want int) {
	t.Helper()
	var count int
	r82Must(t, s.stateStore.DB().QueryRow("SELECT COUNT(*) FROM follow_up_revisits").Scan(&count))
	if count != want {
		t.Fatalf("receipt count = %d, want %d", count, want)
	}
}

func TestR82SelectionRequiresVisibleClipping(t *testing.T) {
	s, c := r82SelectionFixture(t)
	const prose = "Must be marked when dropped"
	var items []state.FollowUp
	for _, id := range strings.Split("abcdefghij", "") {
		items = append(items, r82Item(t, s, c, id, state.FollowUp{
			Title: strings.Repeat(id, 120), Description: prose,
		}))
	}
	in := r82Input("clip", "new", "", items...)
	in.Launch = &launchRequest{Role: "reviewer"}
	in.Instructions = strings.Repeat("界", 1960)
	r82Refusal(t, s, in, http.StatusUnprocessableEntity, "", "Select fewer follow-ups or shorten the instructions")
	r82ReceiptCount(t, s, 0)

	in.Instructions = strings.Repeat("界", 1950)
	got, err := s.followUps().revisit.AcceptRevisit(in.decision())
	r82Must(t, err)
	body, instructions, found := strings.Cut(got.Body, "\nInstructions: ")
	if !found || instructions != in.Instructions+"\n" || len(got.Body) > 8000 || !utf8.ValidString(got.Body) {
		t.Fatalf("invalid body or instructions, %d bytes", len(got.Body))
	}
	remaining := body
	for _, item := range items {
		_, section, found := strings.Cut(remaining, "["+item.ItemID+", revision 1, open] — from the project\n")
		if !found {
			t.Fatalf("body lost item %s", item.ItemID)
		}
		part, _, _ := strings.Cut(section, "\n")
		if part != prose && !strings.Contains(part, "…") {
			t.Fatalf("item %s lost its prose without a marker: %q", item.ItemID, part)
		}
		remaining = section
	}
}

// FS-23.R5 / TS-16.R10–R11. Refusals are observable at the HTTP writer
// and must leave no receipt or effect, even for a New agent request.
func TestR82SelectionRefusals(t *testing.T) {
	s, c := r82SelectionFixture(t)
	origin := r82Item(t, s, c, "origin", state.FollowUp{Title: "From origin", OriginAgentID: r82Origin})
	second := r82Item(t, s, c, "second", state.FollowUp{Title: "From second chat", OriginAgentID: r82Recipient})
	project := r82Item(t, s, c, "project", state.FollowUp{Title: "Project-wide"})
	other, err := s.stateStore.EnsureFollowUpCollection("other", "other-token", "Other")
	r82Must(t, err)
	foreign := r82Item(t, s, other, "foreign", state.FollowUp{Title: "Other collection"})
	wide := make([]state.FollowUp, 21)
	for i := range wide {
		wide[i] = r82Item(t, s, c, fmt.Sprintf("wide-%d", i), state.FollowUp{
			Title: strings.Repeat("界", 200), OriginName: strings.Repeat("界", 100), OriginAgentID: r82Origin,
		})
	}
	const stopped = "a_333333"
	const terminal = "a_444444"
	r82Agent(t, s, c, stopped, "Stopped", "chat", false)
	r82Agent(t, s, c, terminal, "Terminal", "terminal", true)
	stoppedItem := r82Item(t, s, c, "stopped", state.FollowUp{Title: "From stopped", OriginAgentID: stopped})

	for _, tc := range []struct {
		name, kind, target string
		items              []state.FollowUp
		collection, text   string
		status             int
		message            string
	}{
		{name: "empty", kind: "new", message: "Select 1 to 20"},
		{name: "too-many", kind: "new", items: wide, message: "Select 1 to 20"},
		{name: "duplicate", kind: "new", items: []state.FollowUp{origin, origin}, message: "selected twice"},
		{name: "missing", kind: "new", items: []state.FollowUp{{ItemID: "missing", Revision: 1}}, status: 404, message: "No such follow-up"},
		{name: "cross-collection", kind: "new", items: []state.FollowUp{origin, foreign}, message: "one project at a time"},
		{name: "wrong-scope", kind: "new", items: []state.FollowUp{origin}, collection: other.CollectionID, message: "requested follow-up collection"},
		{name: "multi-origin-source", kind: "source", items: []state.FollowUp{origin, second}, message: "several chats"},
		{name: "project-source", kind: "source", items: []state.FollowUp{project, origin}, message: "no source agent"},
		{name: "source-with-project", kind: "source", items: []state.FollowUp{origin, project}, message: "choose one recipient"},
		{name: "non-wakeable-source", kind: "source", items: []state.FollowUp{stoppedItem}, message: "cannot be woken"},
		{name: "stopped-alternate", kind: "agent", target: stopped, items: []state.FollowUp{origin}, message: "is not running"},
		{name: "terminal-alternate", kind: "agent", target: terminal, items: []state.FollowUp{origin}, message: "running chat agent"},
		{name: "implicit-target", items: []state.FollowUp{origin}, message: "Choose Source agent"},
		{name: "too-long", kind: "new", items: []state.FollowUp{origin}, text: strings.Repeat("界", 2001), message: "at most 2000 characters"},
		{name: "fixed-part-over-budget", kind: "new", items: wide[:20], text: strings.Repeat("界", 2000), message: "Select fewer follow-ups or shorten"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := r82Input(tc.name, tc.kind, tc.target, tc.items...)
			in.CollectionID, in.Instructions = tc.collection, tc.text
			if tc.kind == "new" {
				in.Launch = &launchRequest{Role: "reviewer"}
			}
			status := tc.status
			if status == 0 {
				status = http.StatusUnprocessableEntity
			}
			r82Refusal(t, s, in, status, "", tc.message)
			r82ReceiptCount(t, s, 0)
		})
	}
	missing := r82Input("missing-settings", "new", "", origin)
	r82Refusal(t, s, missing, 422, "", "Choose the new agent's settings")
	r82ReceiptCount(t, s, 0)
	missing.Launch = &launchRequest{Role: "  "}
	r82Refusal(t, s, missing, 422, "", "Choose the new agent's settings")
	r82ReceiptCount(t, s, 0)
}

// The alternate is one explicit same-collection recipient, including for
// mixed-origin and project-wide items. The receipt freezes caller order,
// revision and attribution while preserving the original items.
func TestR82SelectionFrozenReceiptAndStaleReply(t *testing.T) {
	s, c := r82SelectionFixture(t)
	first := r82Item(t, s, c, "first", state.FollowUp{
		Title: "Review parser", OriginAgentID: r82Origin, OriginName: "Origin",
		Description: "Keep the parser behavior.", CaptureSelection: "pinned excerpt",
	}, state.FollowUpSource{Kind: "file", Label: "Parser", Path: "parser.go", LineFrom: 3, LineTo: 7})
	second := r82Item(t, s, c, "second", state.FollowUp{Title: "Second origin", OriginAgentID: r82Recipient})
	project := r82Item(t, s, c, "project", state.FollowUp{Title: "Project-wide", Description: strings.Repeat("界", 3000)})
	resolved := "resolved"
	current, _, err := s.UpdateFollowUp(followUpCaller{}, second.ItemID, followUpUpdateInput{
		RequestID: "resolve", ExpectedRevision: second.Revision, Status: resolved,
	})
	r82Must(t, err)
	stale := r82Input("mixed", "agent", r82Recipient, project, second, first)
	reply := r82Refusal(t, s, stale, 409, "revision_conflict", "Review the current version")
	items := reply.Error.Details.Items
	if len(items) != 3 || items[0].ItemID != project.ItemID || items[1].ItemID != second.ItemID ||
		items[1].Revision != current.Revision || items[1].Status != resolved || items[2].ItemID != first.ItemID {
		t.Fatalf("stale response did not return the current selection in caller order: %+v", items)
	}
	r82ReceiptCount(t, s, 0)

	in := r82Input("mixed", "agent", r82Recipient, project, current, first)
	instructions := "Check the saved sources. " + strings.Repeat("界", 1975)
	in.Instructions = "  " + instructions + "  " // 2,000 characters after trimming, over 2,000 bytes
	receipt, err := s.followUps().revisit.AcceptRevisit(in.decision())
	r82Must(t, err)
	saved, err := s.stateStore.FollowUpRevisit(c.CollectionID, "mixed")
	r82Must(t, err)
	if !reflect.DeepEqual(receipt, saved) || saved.State != "prepared" || saved.EffectID != "" ||
		saved.Delivery != "" || saved.TargetAgentID != r82Recipient || saved.TargetName != "Recipient" ||
		saved.TargetKind != "agent" || saved.Instructions != instructions ||
		!slices.Equal(saved.ItemIDs, []string{project.ItemID, second.ItemID, first.ItemID}) {
		t.Fatalf("wrong frozen receipt: %+v", saved)
	}
	tokens := []string{
		"Project-wide [" + project.ItemID + ", revision 1, open] — from the project",
		"[clipped; read the full follow-up]",
		"Second origin [" + second.ItemID + ", revision 2, resolved]",
		"Review parser [" + first.ItemID + ", revision 1, open] — from Origin (" + r82Origin + ")",
		"Keep the parser behavior.", "pinned excerpt", "parser.go:3-7", "Instructions: " + instructions + "\n",
	}
	remaining := saved.Body
	for _, token := range tokens {
		_, rest, found := strings.Cut(remaining, token)
		if !found {
			t.Fatalf("frozen body missing ordered fragment %q", token)
		}
		remaining = rest
	}
	if !utf8.ValidString(saved.Body) || len(saved.Body) > 8000 {
		t.Fatalf("invalid bounded body, %d bytes", len(saved.Body))
	}
	for _, want := range []state.FollowUp{project, current, first} {
		got, err := s.stateStore.ReadFollowUp(want.ItemID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("admission altered item %s: %v", want.ItemID, err)
		}
	}

	// Reusing the request ID cannot redirect an accepted selection.
	redirect := in
	redirect.Target.AgentID = r82Origin
	r82Refusal(t, s, redirect, 409, "request_conflict", "already used")

	// Partial overlap must return the existing whole command.
	extra := r82Item(t, s, c, "extra", state.FollowUp{Title: "Disjoint item", OriginAgentID: r82Origin})
	overlap := r82Input("overlap", "agent", r82Recipient, extra, first)
	pending := r82Refusal(t, s, overlap, 409, "revisit_pending", "Retry it or discard it")
	if pending.Error.Details.Revisit.RequestID != "mixed" ||
		!slices.Equal(pending.Error.Details.Revisit.ItemIDs, saved.ItemIDs) {
		t.Fatalf("overlap did not point to the existing command: %+v", pending)
	}
	r82ReceiptCount(t, s, 1)
	// Multiple items can go to Source when they share one eligible origin.
	peer := r82Item(t, s, c, "peer", state.FollowUp{Title: "Same chat", OriginAgentID: r82Origin})
	source, err := s.followUps().revisit.AcceptRevisit(r82Input("disjoint", "source", "", extra, peer).decision())
	r82Must(t, err)
	if source.TargetKind != "source" || source.TargetAgentID != r82Origin ||
		!slices.Equal(source.ItemIDs, []string{extra.ItemID, peer.ItemID}) {
		t.Fatalf("wrong shared source receipt: %+v", source)
	}
	r82ReceiptCount(t, s, 2)
}

// Model an edit between the selection reads and the receipt transaction.
// The first item is still current, so the store must check the full selection.
func TestR82SelectionTransactionRejectsChangedSecondItem(t *testing.T) {
	s, c := r82SelectionFixture(t)
	first := r82Item(t, s, c, "first", state.FollowUp{Title: "Current first item"})
	second := r82Item(t, s, c, "second", state.FollowUp{Title: "Reviewed second item"})
	title := "Edited second item"
	current, _, err := s.UpdateFollowUp(followUpCaller{}, second.ItemID, followUpUpdateInput{
		RequestID: "edit-second", ExpectedRevision: second.Revision, Title: &title,
	})
	r82Must(t, err)
	candidate := state.FollowUpRevisit{
		CollectionID: c.CollectionID, RequestID: "both", ItemIDs: []string{first.ItemID, second.ItemID},
		TargetKind: "agent", TargetAgentID: r82Recipient, Body: "Frozen before the second item changed",
	}
	expected := map[string]int64{first.ItemID: first.Revision, second.ItemID: second.Revision}
	if _, err := s.stateStore.AdmitFollowUpRevisit(candidate, expected); !errors.Is(err, state.ErrRevisitSelectionChanged) {
		t.Fatalf("stale second revision reached the receipt transaction: %v", err)
	}
	r82ReceiptCount(t, s, 0)
	expected[second.ItemID] = current.Revision
	candidate.Body = "Frozen after reviewing the edit"
	saved, err := s.stateStore.AdmitFollowUpRevisit(candidate, expected)
	if err != nil || saved.State != "prepared" || saved.Body != candidate.Body ||
		!slices.Equal(saved.ItemIDs, candidate.ItemIDs) {
		t.Fatalf("reviewed retry = %+v, %v", saved, err)
	}
	r82ReceiptCount(t, s, 1)
}

// TS-16.R1/R11. Slug reuse neither authorizes a replacement's agent nor
// invalidates a settled receipt. New admission freezes normalized launch
// settings and reserves an identity without creating an agent.
func TestR82SelectionNewRecipientAndReplayAcrossIncarnations(t *testing.T) {
	s, old := r82SelectionFixture(t)
	item := r82Item(t, s, old, "retained", state.FollowUp{Title: "Retained", OriginAgentID: r82Origin})
	in := r82Input("reserve", "new", "", item)
	in.Launch = &launchRequest{Role: "reviewer", Name: "  Review chat  ", Project: "other", Interface: "terminal", Driver: "tmux", Model: "review-model"}
	saved, err := s.followUps().revisit.AcceptRevisit(in.decision())
	r82Must(t, err)
	persisted, err := s.stateStore.FollowUpRevisit(old.CollectionID, "reserve")
	r82Must(t, err)
	if !reflect.DeepEqual(saved, persisted) || saved.CollectionID != old.CollectionID || saved.State != "prepared" ||
		saved.TargetAgentID == "" || saved.TargetName != "Review chat" {
		t.Fatalf("reservation not frozen: %+v", saved)
	}
	var launch launchRequest
	r82Must(t, json.Unmarshal([]byte(saved.LaunchJSON), &launch))
	if launch.Project != "alpha" || launch.Interface != "chat" || launch.Driver != "" ||
		launch.Role != "reviewer" || launch.Model != "review-model" {
		t.Fatalf("unexpected launch settings: %+v", launch)
	}
	if _, err := s.stateStore.ReadAgent(saved.TargetAgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("admission created an agent or could not verify absence: %v", err)
	}
	moved, err := s.stateStore.AdvanceFollowUpRevisit(old.CollectionID, "reserve", state.RevisitDiscarded, "", "", "", state.RevisitPrepared)
	if err != nil || !moved {
		t.Fatalf("settle fixture: %v, %v", moved, err)
	}

	r82Must(t, s.configStore.DeleteProject("alpha"))
	replacement := r82Project(t, s, "replacement-incarnation")
	const replacementAgent = "a_555555"
	r82Agent(t, s, replacement, replacementAgent, "Replacement", "chat", true)
	r82Refusal(t, s, r82Input("replacement-agent", "agent", replacementAgent, item), 422, "", "not in this project")
	fresh := in
	fresh.RequestID = "replacement-new"
	r82Refusal(t, s, fresh, 422, "", "removed or replaced")

	replacementItem := r82Item(t, s, replacement, "replacement-item", state.FollowUp{Title: "Replacement item"})
	sameKey, err := s.followUps().revisit.AcceptRevisit(r82Input("reserve", "agent", replacementAgent, replacementItem).decision())
	if err != nil || sameKey.CollectionID != replacement.CollectionID || sameKey.TargetAgentID != replacementAgent {
		t.Fatalf("same request ID in the replacement collection = %+v, %v", sameKey, err)
	}

	// Existing running recipient in the original collection remains eligible.
	retained, err := s.followUps().revisit.AcceptRevisit(r82Input("old-recipient", "agent", r82Recipient, item).decision())
	if err != nil || retained.CollectionID != old.CollectionID || retained.TargetAgentID != r82Recipient {
		t.Fatalf("retained recipient = %+v, %v", retained, err)
	}
	changed := "Retained, now edited"
	edited, _, err := s.UpdateFollowUp(followUpCaller{}, item.ItemID, followUpUpdateInput{
		RequestID: "edit-retained", ExpectedRevision: item.Revision, Title: &changed,
	})
	r82Must(t, err)

	// Project/interface/driver are forced to the same values, so a retry
	// that restates those fields differently still identifies the command.
	replay := in
	canonical := *in.Launch
	canonical.Project, canonical.Interface, canonical.Driver = "alpha", "chat", ""
	replay.Launch = &canonical
	status, body := sendJSON(t, http.HandlerFunc(s.handleRevisitFollowUps), "POST", "/api/follow-ups/revisits", replay)
	var got state.FollowUpRevisit
	if err := json.Unmarshal(body, &got); err != nil || status != 200 || got.State != "discarded" ||
		got.TargetAgentID != saved.TargetAgentID || got.Body != saved.Body || got.CollectionID != old.CollectionID {
		t.Fatalf("settled replay = %d %s (%v)", status, body, err)
	}
	// Change one submitted field at a time. A new revision or model is
	// a different command even when the item and request IDs are unchanged.
	revised := r82Input("reserve", "new", "", edited)
	revised.Launch = replay.Launch
	t.Run("changed-revision", func(t *testing.T) {
		r82Refusal(t, s, revised, 409, "request_conflict", "already used")
	})
	t.Run("changed-model", func(t *testing.T) {
		other := replay
		settings := canonical
		settings.Model = "other-model"
		other.Launch = &settings
		r82Refusal(t, s, other, 409, "request_conflict", "already used")
	})
	replay.Instructions = "Different submitted content."
	r82Refusal(t, s, replay, 409, "request_conflict", "already used")
	r82ReceiptCount(t, s, 3)
}
