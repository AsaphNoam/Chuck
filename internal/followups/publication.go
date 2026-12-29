package followups

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Formulation settles one claimed attempt against the captured origin.
// The execution worker supplies provider identity and native-turn checks.
type Formulation struct {
	store *state.Store
	log   *slog.Logger
	guard func(string, func(bool) bool) bool
	item  state.FollowUp
}

const MaxTitle = 200
const MaxDescription = 8000

func NewFormulation(store *state.Store, log *slog.Logger, guard func(string, func(bool) bool) bool, item state.FollowUp) Formulation {
	return Formulation{store: store, log: log, guard: guard, item: item}
}

func (p Formulation) Settle(result state.FollowUpGenerationResult) {
	if _, err := p.store.FinishFollowUpGeneration(p.item.ItemID, p.item.Generation.Attempt, result); err != nil {
		p.log.Error("follow-ups: Settle formulation", "item", p.item.ItemID, "err", err)
	}
}

// Publish reports whether a settled native result needs the fresh continuation.
// withNativeOrigin runs its callback only while the idle native head is current.
func (p Formulation) Publish(ctx context.Context, out runtime.SidecarOutcome, antigravity bool,
	matchesOrigin func() bool, withNativeOrigin func(func()) bool) bool {
	attempt := p.item.Generation.Attempt
	p.log.Debug("follow-ups: sidecar finished", "item", p.item.ItemID, "attempt", attempt,
		"status", out.Status, "route", out.Route, "native_failure", out.NativeFailure, "backend", out.Backend,
		"model", out.ModelID, "provenance", out.Provenance, "usage", out.Usage, "cleaned", out.Cleaned)
	if out.Cleaned && !antigravity {
		if err := p.store.ResolveSidecarAttempt(attempt); err != nil {
			p.log.Error("follow-ups: Settle formulation cleanup", "item", p.item.ItemID, "err", err)
		}
	}
	route := out.Route
	if out.Status != runtime.SidecarSucceeded {
		p.Settle(state.FollowUpGenerationResult{Route: route, Error: out.Reason})
		return false
	}
	// Serialize the final identity check and result commit with Edit, rewind
	// and switch admission. The store independently fences item mutations.
	return p.guard(p.item.OriginAgentID, func(busy bool) bool {
		finishExpired := func() {
			reason := "The formulation was cancelled."
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				reason = "The formulation did not finish within its time bound."
			}
			p.Settle(state.FollowUpGenerationResult{Route: route, Error: reason})
		}
		if ctx.Err() != nil {
			finishExpired()
			return false
		}
		if busy || !matchesOrigin() {
			p.Settle(state.FollowUpGenerationResult{Route: route, Error: "The originating conversation changed. Retry to use its current context."})
			return false
		}
		publish := func() {
			if ctx.Err() != nil {
				finishExpired()
				return
			}
			title, desc, err := parseFollowUpProse(out.Text)
			if err != nil {
				p.Settle(state.FollowUpGenerationResult{Route: route, Error: err.Error()})
				return
			}
			result := state.FollowUpGenerationResult{Title: title, Description: desc, Route: route}
			if antigravity {
				result.Provenance = &state.FollowUpProvenance{Revision: out.Provenance.Revision, Head: out.Provenance.Head,
					Backend: out.Backend, ModelID: out.ModelID}
			}
			if _, err := p.store.FinishFollowUpGenerationContext(ctx, p.item.ItemID, attempt, result); err != nil {
				if ctx.Err() != nil {
					finishExpired()
				} else {
					p.log.Error("follow-ups: Publish formulation", "item", p.item.ItemID, "err", err)
				}
			}
		}
		if antigravity && out.Route == runtime.SidecarRouteNative {
			return !withNativeOrigin(publish)
		}
		publish()
		return false
	})
}

// parseFollowUpProse validates the sidecar's reply as the typed result.
// Anything else is a failure; model text never selects another action.
func parseFollowUpProse(text string) (string, string, error) {
	text = strings.TrimSpace(text)
	if i, j := strings.Index(text, "{"), strings.LastIndex(text, "}"); i >= 0 && j > i {
		text = text[i : j+1]
	}
	var out struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return "", "", errors.New("The formulation was not in the expected form.")
	}
	out.Title, out.Description = strings.TrimSpace(out.Title), strings.TrimSpace(out.Description)
	if out.Title == "" || out.Description == "" || len(out.Title) > MaxTitle || len(out.Description) > MaxDescription {
		return "", "", errors.New("The formulation was empty or too long.")
	}
	return out.Title, out.Description, nil
}
