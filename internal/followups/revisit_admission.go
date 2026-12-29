package followups

import (
	"context"
	"errors"
	"fmt"
	"github.com/AsaphNoam/Chuck/internal/submission"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// Follow-up revisit (FS-23.R5, TS-16.R10/R11). One collection-scoped receipt
// owns each command: the frozen bounded payload, one explicitly chosen
// recipient and, for New agent, the identity reserved before its launch. The
// operator recovers an unsettled command by listing the collection's receipts,
// never by remembering a request id (FOLLOWUP-DESIGN-1).

const (
	revisitMaxItems        = 20
	RevisitMaxInstructions = 2000
	revisitBudget          = 8000
	revisitTitleRunes      = 120
	revisitNameRunes       = 60
	revisitClipMarker      = " … [clipped; read the full follow-up]"
)

type RevisitItem struct {
	ItemID           string `json:"item_id"`
	ExpectedRevision int64  `json:"expected_revision"`
}

type RevisitInput struct {
	RequestID    string        `json:"request_id"`
	CollectionID string        `json:"collection_id,omitempty"`
	Items        []RevisitItem `json:"items,omitempty"`
	Instructions string        `json:"instructions,omitempty"`
	Target       struct {
		Kind    string `json:"kind"` // source | agent | new
		AgentID string `json:"agent_id,omitempty"`
	} `json:"target"`
	LaunchRole   string
	FreezeLaunch func(project string) (raw, name string)
	// Resume continues an existing receipt by request id alone: the reopened
	// composer retries the recorded command without restating it.
	Resume bool `json:"resume,omitempty"`
}

// RevisitPending refuses a new command while an earlier one for the same
// items is unsettled; the operator retries or discards it first.
type RevisitPending struct{ Receipt state.FollowUpRevisit }

func (e RevisitPending) Error() string { return "follow-ups: an earlier revisit is unsettled" }

// RevisitStale refuses a selection whose items changed since review.
type RevisitStale struct{ Current []state.FollowUp }

func (e RevisitStale) Error() string { return "follow-ups: selected items changed" }

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// clipBytes cuts s on a rune boundary. If clipping is needed, the caller
// provides enough room for at least an ellipsis.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	marker := revisitClipMarker
	if n < len(marker)+16 {
		marker = "…"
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

// RevisitBody renders the bounded delivery representation (TS-16.R10,
// FOLLOWUP-DESIGN-2). Each item's identity line is fixed; its description,
// pinned excerpt, note and source locators share what remains of the budget
// and are clipped visibly. A selection whose fixed part alone exceeds the
// budget is refused before any effect.
func RevisitBody(items []state.FollowUp, instructions string) (string, error) {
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
		return "", Invalid("These follow-ups and instructions need %d bytes, over the %d-byte delivery limit. Select fewer follow-ups or shorten the instructions.", fixed, revisitBudget)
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
		if len(optional[i]) > allowance && allowance < len("…") {
			return "", Invalid("The %d-byte delivery limit leaves no room to mark every clipped follow-up. Select fewer follow-ups or shorten the instructions.", revisitBudget)
		}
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

// Execute validates, records and carries out one revisit command.
// Replays of the same request return the recorded outcome; nothing is
// launched or delivered twice.
func (op *Revisit) Execute(ctx context.Context, in RevisitInput) (state.FollowUpRevisit, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if !submission.ValidRequestID(in.RequestID) {
		return state.FollowUpRevisit{}, Invalid("request_id is required (letters, digits, - and _; at most 128).")
	}
	var r state.FollowUpRevisit
	if in.Resume {
		if in.CollectionID == "" {
			return r, Invalid("collection_id is required to resume a revisit.")
		}
		var err error
		if r, err = op.store.FollowUpRevisit(in.CollectionID, in.RequestID); err != nil {
			return r, err
		}
	} else {
		var err error
		if r, err = op.AcceptRevisit(in); err != nil {
			return r, err
		}
	}
	return op.run(ctx, r)
}

// AcceptRevisit returns the existing receipt for an identical replay, or
// validates a new command against current records and records its receipt.
// A replay is answered before current admission is checked, so the original
// request still finds its receipt after the items or recipient change.
func (op *Revisit) AcceptRevisit(in RevisitInput) (state.FollowUpRevisit, error) {
	var zero state.FollowUpRevisit
	if len(in.Items) == 0 || len(in.Items) > revisitMaxItems {
		return zero, Invalid("Select 1 to %d follow-ups to revisit.", revisitMaxItems)
	}
	in.Instructions = strings.TrimSpace(in.Instructions)
	if utf8.RuneCountInString(in.Instructions) > RevisitMaxInstructions {
		return zero, Invalid("Instructions can be at most %d characters.", RevisitMaxInstructions)
	}
	items := make([]state.FollowUp, 0, len(in.Items))
	ids := make([]string, 0, len(in.Items))
	expected := make(map[string]int64, len(in.Items))
	var c state.FollowUpCollection
	stale := false
	for _, sel := range in.Items {
		if _, dup := expected[sel.ItemID]; dup {
			return zero, Invalid("A follow-up is selected twice.")
		}
		expected[sel.ItemID] = sel.ExpectedRevision
		f, fc, err := op.ReadItem(sel.ItemID)
		if err != nil {
			return zero, err
		}
		if c.CollectionID == "" {
			c = fc
		} else if fc.CollectionID != c.CollectionID {
			return zero, Invalid("Revisit follow-ups from one project at a time.")
		}
		if f.Revision != sel.ExpectedRevision {
			stale = true
		}
		items, ids = append(items, f), append(ids, f.ItemID)
	}
	if in.CollectionID != "" && in.CollectionID != c.CollectionID {
		return zero, Invalid("The selected items do not belong to the requested follow-up collection.")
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
		if in.FreezeLaunch != nil {
			r.LaunchJSON, r.TargetName = in.FreezeLaunch(c.ProjectSlug)
		}
	}
	r.PayloadHash = PayloadHash(struct {
		Items        []RevisitItem
		Instructions string
		Kind, Agent  string
		Launch       string
	}{in.Items, in.Instructions, r.TargetKind, r.TargetAgentID, r.LaunchJSON})
	if existing, err := op.store.FollowUpRevisit(c.CollectionID, in.RequestID); err == nil {
		if existing.PayloadHash != r.PayloadHash {
			return zero, state.ErrFollowUpRequestConflict
		}
		return existing, nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return zero, err
	}
	if stale {
		return zero, RevisitStale{Current: items}
	}
	switch in.Target.Kind {
	case "source":
		origin := items[0].OriginAgentID
		if origin == "" {
			return zero, Invalid("A project follow-up has no source agent; choose another or a new agent.")
		}
		for _, f := range items[1:] {
			if f.OriginAgentID != origin {
				return zero, Invalid("These follow-ups come from several chats; choose one recipient.")
			}
		}
		agent, err := op.store.ReadAgent(origin)
		if err != nil || agent.Interface != "chat" {
			return zero, Invalid("The source chat is no longer available; choose another or a new agent.")
		}
		if _, err := op.store.ReadRunning(origin); err != nil && !op.CanWake(origin) {
			return zero, Invalid("The source agent is not running and cannot be woken; choose another or a new agent.")
		}
		r.TargetName = agent.Name
	case "agent":
		agent, err := op.store.ReadAgent(in.Target.AgentID)
		if err != nil || agent.Interface != "chat" {
			return zero, Invalid("Choose a running chat agent in this project.")
		}
		if ac, err := op.AgentCollection(agent.AgentID); err != nil || ac.CollectionID != c.CollectionID {
			return zero, Invalid("%s is not in this project.", agent.Name)
		}
		if _, err := op.store.ReadRunning(agent.AgentID); err != nil {
			return zero, Invalid("%s is not running.", agent.Name)
		}
		r.TargetName = agent.Name
	case "new":
		if in.FreezeLaunch == nil || strings.TrimSpace(in.LaunchRole) == "" {
			return zero, Invalid("Choose the new agent's settings.")
		}
		active, err := op.ActiveCollection(c.ProjectSlug)
		if err != nil || active.CollectionID != c.CollectionID {
			return zero, Invalid("This project definition was removed or replaced; send to an existing agent instead.")
		}
	default:
		return zero, Invalid("Choose Source agent, Another agent or New agent.")
	}
	body, err := RevisitBody(items, in.Instructions)
	if err != nil {
		return zero, err
	}
	r.Body = body
	// Admission rechecks every expected revision in the receipt transaction:
	// an edit or formulation that won after the reads above refuses the
	// command with no receipt and no effect.
	got, err := op.store.AdmitFollowUpRevisit(r, expected)
	if errors.Is(err, state.ErrRevisitSelectionChanged) {
		current := make([]state.FollowUp, 0, len(ids))
		for _, id := range ids {
			f, err := op.store.ReadFollowUp(id)
			if err != nil {
				return zero, err
			}
			current = append(current, f)
		}
		return zero, RevisitStale{Current: current}
	}
	if err != nil {
		return zero, err
	}
	if got.RequestID != r.RequestID {
		return zero, RevisitPending{Receipt: got}
	}
	if got.PayloadHash != r.PayloadHash {
		return zero, state.ErrFollowUpRequestConflict
	}
	return got, nil
}
