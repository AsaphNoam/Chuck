package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Follow-up revisit (FS-23.R5, TS-16.R10/R11). One collection-scoped receipt
// owns each command: the frozen bounded payload, one explicitly chosen
// recipient and, for New agent, the identity reserved before its launch. The
// operator recovers an unsettled command by listing the collection's receipts,
// never by remembering a request id (FOLLOWUP-DESIGN-1).

const (
	revisitMaxItems        = maxAnnotationCount
	revisitMaxInstructions = maxAnnotationChars
	revisitBudget          = maxAnnotationMailBytes
	revisitTitleRunes      = 120
	revisitNameRunes       = 60
	revisitClipMarker      = " … [clipped; read the full follow-up]"
)

type followUpRevisitItem struct {
	ItemID           string `json:"item_id"`
	ExpectedRevision int64  `json:"expected_revision"`
}

type followUpRevisitInput struct {
	RequestID    string                `json:"request_id"`
	CollectionID string                `json:"collection_id,omitempty"`
	Items        []followUpRevisitItem `json:"items,omitempty"`
	Instructions string                `json:"instructions,omitempty"`
	Target       struct {
		Kind    string `json:"kind"` // source | agent | new
		AgentID string `json:"agent_id,omitempty"`
	} `json:"target"`
	Launch *launchRequest `json:"launch,omitempty"`
	// Resume continues an existing receipt by request id alone: the reopened
	// composer retries the recorded command without restating it.
	Resume bool `json:"resume,omitempty"`
}

// errRevisitPending refuses a new command while an earlier one for the same
// items is unsettled; the operator retries or discards it first.
type errRevisitPending struct{ receipt state.FollowUpRevisit }

func (e errRevisitPending) Error() string { return "follow-ups: an earlier revisit is unsettled" }

// errRevisitStale refuses a selection whose items changed since review.
type errRevisitStale struct{ current []state.FollowUp }

func (e errRevisitStale) Error() string { return "follow-ups: selected items changed" }

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// clipBytes cuts s to at most n bytes on a rune boundary, marking the cut.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	marker := revisitClipMarker
	if n < len(marker)+16 {
		marker = "…"
	}
	if n < len(marker) {
		return ""
	}
	cut := n - len(marker)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + marker
}

func revisitLocator(src state.FollowUpSource) string {
	var parts []string
	switch {
	case src.Path != "" && src.LineFrom > 0:
		parts = append(parts, fmt.Sprintf("%s:%d-%d", src.Path, src.LineFrom, src.LineTo))
	case src.Path != "":
		parts = append(parts, src.Path)
	}
	if src.SeqFrom > 0 {
		parts = append(parts, fmt.Sprintf("events %d-%d", src.SeqFrom, src.SeqTo))
	}
	if src.AgentID != "" {
		parts = append(parts, "chat "+src.AgentID)
	}
	label := src.Label
	if label == "" {
		label = src.Kind
	}
	return "- " + clipRunes(label, 80) + " — " + strings.Join(parts, ", ")
}

// revisitBody renders the bounded delivery representation (TS-16.R10,
// FOLLOWUP-DESIGN-2). Each item's identity line is fixed; its description,
// pinned excerpt, note and source locators share what remains of the budget
// and are clipped visibly. A selection whose fixed part alone exceeds the
// budget is refused before any effect.
func revisitBody(items []state.FollowUp, instructions string) (string, error) {
	noun := "this follow-up"
	if len(items) > 1 {
		noun = fmt.Sprintf("these %d follow-ups", len(items))
	}
	preamble := "Revisit " + noun + ". Each summary is bounded; read the full item and its evidence with your follow-up tools, using the item id.\n"
	tail := ""
	if instructions != "" {
		tail = "\nInstructions: " + instructions + "\n"
	}
	headers := make([]string, len(items))
	optional := make([]string, len(items))
	fixed := len(preamble) + len(tail)
	for i, f := range items {
		title := f.Title
		if title == "" {
			title = "Untitled follow-up"
		}
		origin := f.OriginName
		if origin == "" {
			origin = f.OriginAgentID
		}
		from := "the project"
		if origin != "" {
			from = fmt.Sprintf("%s (%s)", clipRunes(origin, revisitNameRunes), f.OriginAgentID)
		}
		headers[i] = fmt.Sprintf("\n%d. %s [%s, revision %d, %s] — from %s\n", i+1,
			clipRunes(title, revisitTitleRunes), f.ItemID, f.Revision, f.Status, from)
		fixed += len(headers[i])
		var lines []string
		if f.Description != "" {
			lines = append(lines, f.Description)
		} else if f.CaptureInput != "" {
			lines = append(lines, "Note: "+f.CaptureInput)
		}
		if f.CaptureSelection != "" {
			lines = append(lines, "Pinned: “"+f.CaptureSelection+"”")
		}
		if f.CaptureInstruction != "" {
			lines = append(lines, "Annotation instruction: "+f.CaptureInstruction)
		}
		if len(f.Sources) > 0 {
			lines = append(lines, "Sources:")
			for _, src := range f.Sources {
				lines = append(lines, revisitLocator(src))
			}
		}
		if len(lines) > 0 {
			optional[i] = strings.Join(lines, "\n") + "\n"
		}
	}
	if fixed > revisitBudget {
		return "", invalidFollowUp("These follow-ups and instructions need %d bytes, over the %d-byte delivery limit. Select fewer follow-ups or shorten the instructions.", fixed, revisitBudget)
	}
	// Share the remainder fairly: short parts keep everything and their
	// unused allowance passes to longer ones.
	remaining := revisitBudget - fixed
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return len(optional[order[a]]) < len(optional[order[b]]) })
	for k, i := range order {
		allowance := remaining / (len(order) - k)
		optional[i] = clipBytes(optional[i], allowance)
		remaining -= len(optional[i])
	}
	var b strings.Builder
	b.WriteString(preamble)
	for i := range items {
		b.WriteString(headers[i])
		b.WriteString(optional[i])
	}
	b.WriteString(tail)
	return b.String(), nil
}

// revisitPromptID is the durable chat-input identity of a source delivery.

// RevisitFollowUps validates, records and carries out one revisit command.
// Replays of the same request return the recorded outcome; nothing is
// launched or delivered twice.
func (s *Server) RevisitFollowUps(ctx context.Context, in followUpRevisitInput) (state.FollowUpRevisit, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if !validRequestID(in.RequestID) {
		return state.FollowUpRevisit{}, invalidFollowUp("request_id is required (letters, digits, - and _; at most 128).")
	}
	var r state.FollowUpRevisit
	if in.Resume {
		if in.CollectionID == "" {
			return r, invalidFollowUp("collection_id is required to resume a revisit.")
		}
		var err error
		if r, err = s.stateStore.FollowUpRevisit(in.CollectionID, in.RequestID); err != nil {
			return r, err
		}
	} else {
		var err error
		if r, err = s.acceptRevisit(in); err != nil {
			return r, err
		}
	}
	return s.followUps().revisit.run(ctx, r)
}

// acceptRevisit returns the existing receipt for an identical replay, or
// validates a new command against current records and records its receipt.
// A replay is answered before current admission is checked, so the original
// request still finds its receipt after the items or recipient change.
func (s *Server) acceptRevisit(in followUpRevisitInput) (state.FollowUpRevisit, error) {
	var zero state.FollowUpRevisit
	if len(in.Items) == 0 || len(in.Items) > revisitMaxItems {
		return zero, invalidFollowUp("Select 1 to %d follow-ups to revisit.", revisitMaxItems)
	}
	in.Instructions = strings.TrimSpace(in.Instructions)
	if utf8.RuneCountInString(in.Instructions) > revisitMaxInstructions {
		return zero, invalidFollowUp("Instructions can be at most %d characters.", revisitMaxInstructions)
	}
	items := make([]state.FollowUp, 0, len(in.Items))
	ids := make([]string, 0, len(in.Items))
	expected := make(map[string]int64, len(in.Items))
	var c state.FollowUpCollection
	stale := false
	for _, sel := range in.Items {
		if _, dup := expected[sel.ItemID]; dup {
			return zero, invalidFollowUp("A follow-up is selected twice.")
		}
		expected[sel.ItemID] = sel.ExpectedRevision
		f, fc, err := s.followUpItem(followUpCaller{}, sel.ItemID)
		if err != nil {
			return zero, err
		}
		if c.CollectionID == "" {
			c = fc
		} else if fc.CollectionID != c.CollectionID {
			return zero, invalidFollowUp("Revisit follow-ups from one project at a time.")
		}
		if f.Revision != sel.ExpectedRevision {
			stale = true
		}
		items, ids = append(items, f), append(ids, f.ItemID)
	}
	if in.CollectionID != "" && in.CollectionID != c.CollectionID {
		return zero, invalidFollowUp("The selected items do not belong to the requested follow-up collection.")
	}
	r := state.FollowUpRevisit{CollectionID: c.CollectionID, RequestID: in.RequestID, ItemIDs: ids,
		Instructions: in.Instructions, TargetKind: in.Target.Kind}
	// The request identity uses only the submission and facts that never
	// change for an item: its collection's project slug and its origin.
	switch in.Target.Kind {
	case "source":
		r.TargetAgentID = items[0].OriginAgentID
	case "agent":
		r.TargetAgentID = in.Target.AgentID
	case "new":
		if in.Launch != nil {
			launch := *in.Launch
			launch.Project, launch.Interface, launch.Driver = c.ProjectSlug, "chat", ""
			raw, _ := json.Marshal(launch)
			r.LaunchJSON, r.TargetName = string(raw), strings.TrimSpace(launch.Name)
		}
	}
	r.PayloadHash = payloadHash(struct {
		Items        []followUpRevisitItem
		Instructions string
		Kind, Agent  string
		Launch       string
	}{in.Items, in.Instructions, r.TargetKind, r.TargetAgentID, r.LaunchJSON})
	if existing, err := s.stateStore.FollowUpRevisit(c.CollectionID, in.RequestID); err == nil {
		if existing.PayloadHash != r.PayloadHash {
			return zero, state.ErrFollowUpRequestConflict
		}
		return existing, nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return zero, err
	}
	if stale {
		return zero, errRevisitStale{current: items}
	}
	switch in.Target.Kind {
	case "source":
		origin := items[0].OriginAgentID
		if origin == "" {
			return zero, invalidFollowUp("A project follow-up has no source agent; choose another or a new agent.")
		}
		for _, f := range items[1:] {
			if f.OriginAgentID != origin {
				return zero, invalidFollowUp("These follow-ups come from several chats; choose one recipient.")
			}
		}
		agent, err := s.stateStore.ReadAgent(origin)
		if err != nil || agent.Interface != "chat" {
			return zero, invalidFollowUp("The source chat is no longer available; choose another or a new agent.")
		}
		if _, err := s.stateStore.ReadRunning(origin); err != nil {
			if _, ok, ae := s.wakeCandidate(origin); ae != nil || !ok {
				return zero, invalidFollowUp("The source agent is not running and cannot be woken; choose another or a new agent.")
			}
		}
		r.TargetName = agent.Name
	case "agent":
		agent, err := s.stateStore.ReadAgent(in.Target.AgentID)
		if err != nil || agent.Interface != "chat" {
			return zero, invalidFollowUp("Choose a running chat agent in this project.")
		}
		if ac, err := s.followUpCollectionForAgent(agent.AgentID); err != nil || ac.CollectionID != c.CollectionID {
			return zero, invalidFollowUp("%s is not in this project.", agent.Name)
		}
		if _, err := s.stateStore.ReadRunning(agent.AgentID); err != nil {
			return zero, invalidFollowUp("%s is not running.", agent.Name)
		}
		r.TargetName = agent.Name
	case "new":
		if in.Launch == nil || strings.TrimSpace(in.Launch.Role) == "" {
			return zero, invalidFollowUp("Choose the new agent's settings.")
		}
		active, err := s.activeFollowUpCollection(c.ProjectSlug)
		if err != nil || active.CollectionID != c.CollectionID {
			return zero, invalidFollowUp("This project definition was removed or replaced; send to an existing agent instead.")
		}
	default:
		return zero, invalidFollowUp("Choose Source agent, Another agent or New agent.")
	}
	body, err := revisitBody(items, in.Instructions)
	if err != nil {
		return zero, err
	}
	r.Body = body
	if r.TargetKind == "new" {
		// The identity is reserved and recorded before any launch effect.
		if r.TargetAgentID, err = s.stateStore.NewAgentID(); err != nil {
			return zero, err
		}
	}
	// Admission rechecks every expected revision in the receipt transaction:
	// an edit or formulation that won after the reads above refuses the
	// command with no receipt and no effect.
	got, err := s.stateStore.AdmitFollowUpRevisit(r, expected)
	if errors.Is(err, state.ErrRevisitSelectionChanged) {
		current := make([]state.FollowUp, 0, len(ids))
		for _, id := range ids {
			f, err := s.stateStore.ReadFollowUp(id)
			if err != nil {
				return zero, err
			}
			current = append(current, f)
		}
		return zero, errRevisitStale{current: current}
	}
	if err != nil {
		return zero, err
	}
	if got.RequestID != r.RequestID {
		return zero, errRevisitPending{receipt: got}
	}
	if got.PayloadHash != r.PayloadHash {
		return zero, state.ErrFollowUpRequestConflict
	}
	return got, nil
}

// launchRevisitAgent uses the reserved identity and checks the same generation
// on recovery. An identity written before the handshake is ambiguous.
func (s *Server) launchRevisitAgent(ctx context.Context, r state.FollowUpRevisit) error {
	id := r.TargetAgentID
	if !s.claimLifecycle(id) {
		return fmt.Errorf("%w: the new agent is still launching; retry shortly", state.ErrFollowUpInvalid)
	}
	defer s.releaseLifecycle(id)
	if _, err := s.stateStore.ReadAgent(id); errors.Is(err, state.ErrNotFound) {
		var req launchRequest
		if err := json.Unmarshal([]byte(r.LaunchJSON), &req); err != nil {
			return err
		}
		collection, err := s.stateStore.FollowUpCollection(r.CollectionID)
		if err != nil {
			return err
		}
		if _, ae := s.launchAgent(ctx, req, launchOptions{
			AgentID: id, Generation: revisitPromptID(r.CollectionID, r.RequestID), FollowUpCollection: &collection,
		}); ae != nil {
			_, _ = s.stateStore.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", ae.Message, state.RevisitLaunching)
			return ae
		}
	} else if err != nil {
		return err
	}
	return s.followUps().revisit.confirmLaunch(r)
}

func (s *Server) commitRevisitMail(r state.FollowUpRevisit) (state.FollowUpRevisit, error) {
	if r.TargetKind == "new" {
		c, err := s.stateStore.FollowUpCollection(r.CollectionID)
		if err != nil {
			return r, err
		}
		// Project archival and deletion wait for this delivery boundary.
		if ae := s.acquireProjectStart(c.ProjectSlug); ae != nil {
			return r, ae
		}
		defer s.releaseProjectStart(c.ProjectSlug)
		project, err := s.configStore.ReadProject(c.ProjectSlug)
		if err != nil || project.FollowUpToken != c.Token || project.Archived {
			return r, invalidFollowUp("This project definition was removed, replaced or archived. Discard this revisit and choose an eligible recipient.")
		}
		bound, err := s.stateStore.FollowUpOrigin(r.TargetAgentID)
		if err != nil || bound != c.CollectionID {
			return r, invalidFollowUp("The reserved agent does not belong to this follow-up collection.")
		}
	}
	return s.stateStore.CommitFollowUpRevisitMail(r.CollectionID, r.RequestID, state.Message{
		FromAgent: "user", FromAddress: "user@dashboard", FromName: "Dashboard user",
		ToAgent: r.TargetAgentID, Subject: "Follow-ups", Body: r.Body,
	})
}

func (s *Server) notifyRevisitMail(agentID string) {
	select {
	case s.activationCh <- agentID:
	default:
	}
	if _, err := s.stateMgr.Touch(agentID); err != nil {
		s.log.Debug("touch revisit recipient failed", "agent", agentID, "err", err)
	}
}

func (s *Server) deliverRevisitPrompt(ctx context.Context, agentID string, msg runtime.Message) (string, *runtime.APIError) {
	delivery, _, ae := s.deliverConversationPrompt(ctx, agentID, msg, false)
	return delivery, ae
}

func (s *Server) DiscardFollowUpRevisit(collectionID, requestID string) (state.FollowUpRevisit, error) {
	return s.followUps().revisit.discard(collectionID, requestID)
}

// ---- HTTP (operator only; denied on the remote listener) ----

func (s *Server) writeRevisitError(w http.ResponseWriter, err error) {
	var pending errRevisitPending
	var stale errRevisitStale
	var ae *runtime.APIError
	switch {
	case errors.As(err, &pending):
		e := apiError(runtime.CodeConflict, "An earlier revisit of these follow-ups has not finished. Retry it or discard it first.")
		e.Details = map[string]any{"code": "revisit_pending", "revisit": pending.receipt}
		writeAPIError(w, e)
	case errors.As(err, &stale):
		e := apiError(runtime.CodeConflict, "A selected follow-up changed since you opened Revisit. Review the current version and send again.")
		e.Details = map[string]any{"code": "revision_conflict", "items": stale.current}
		writeAPIError(w, e)
	case errors.As(err, &ae):
		writeAPIError(w, ae)
	default:
		s.writeFollowUpError(w, err, nil)
	}
}

func (s *Server) handleRevisitFollowUps(w http.ResponseWriter, r *http.Request) {
	var in followUpRevisitInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	got, err := s.RevisitFollowUps(r.Context(), in)
	if err != nil {
		s.writeRevisitError(w, err)
		return
	}
	if got.State == state.RevisitUncertain {
		message := "This revisit may already have reached the source chat. Check its history; discard the revisit once you have."
		if got.TargetKind == "new" {
			message = got.Error
		}
		e := apiError(runtime.CodeDeliveryUncertain, message)
		e.Details = map[string]any{"code": "revisit_uncertain", "revisit": got}
		writeAPIError(w, e)
		return
	}
	if got.TargetKind == "new" && got.State == state.RevisitDelivered {
		if agent, err := s.stateStore.ReadAgent(got.TargetAgentID); err == nil {
			got.TargetName = agent.Name
		}
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleListFollowUpRevisits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, err := s.followUpScope(followUpCaller{}, q.Get("project"), q.Get("collection"))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	var list []state.FollowUpRevisit
	if id := q.Get("request_id"); id != "" {
		if !validRequestID(id) {
			s.writeRevisitError(w, invalidFollowUp("Invalid revisit request ID."))
			return
		}
		list = make([]state.FollowUpRevisit, 0, 1)
		var receipt state.FollowUpRevisit
		receipt, err = s.stateStore.FollowUpRevisit(c.CollectionID, id)
		if err == nil {
			list = append(list, receipt)
		} else if errors.Is(err, state.ErrNotFound) {
			err = nil
		}
	} else {
		list, err = s.stateStore.UnsettledFollowUpRevisits(c.CollectionID)
	}
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collection_id": c.CollectionID, "revisits": list})
}

func (s *Server) handleDiscardFollowUpRevisit(w http.ResponseWriter, r *http.Request) {
	got, err := s.DiscardFollowUpRevisit(r.URL.Query().Get("collection"), r.PathValue("request_id"))
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// FollowUpCollections lists every retained collection for operator discovery
// (TS-16.R4, FOLLOWUP-DESIGN-3). Active means the collection belongs to the
// project definition that currently uses its slug.
func (s *Server) FollowUpCollections() ([]map[string]any, error) {
	all, err := s.stateStore.FollowUpCollectionSummaries()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	for _, c := range all {
		active := false
		if proj, err := s.configStore.ReadProject(c.ProjectSlug); err == nil {
			active = proj.FollowUpToken != "" && proj.FollowUpToken == c.Token
		}
		out = append(out, map[string]any{
			"collection_id": c.CollectionID, "project": c.ProjectSlug, "title": c.Title, "created_at": c.CreatedAt,
			"active": active, "open_total": c.OpenTotal, "item_total": c.ItemTotal,
		})
	}
	return out, nil
}

func (s *Server) handleListFollowUpCollections(w http.ResponseWriter, r *http.Request) {
	list, err := s.FollowUpCollections()
	if err != nil {
		s.writeFollowUpError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": list})
}
