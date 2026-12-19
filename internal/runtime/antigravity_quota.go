package runtime

import (
	"fmt"
	"hash/maphash"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// These are qualified inputs to Chuck's projection, independent of the
// provider wire format. Selection must come from current ACP evidence and
// Scope from positive account and quota-route equivalence. A new binding
// revision fences late observations even if the selection changes back.
type antigravityQuotaBinding struct {
	Generation, Scope, Model, Group string
	Revision                        uint64
}

type antigravityQuotaObservation struct {
	Binding antigravityQuotaBinding
	Groups  []antigravityQuotaGroup
	At      time.Time
	Failure string
}

type antigravityQuotaGroup struct {
	ID, Label string
	Models    []string
	FiveHour  antigravityQuotaWindow
	Weekly    antigravityQuotaWindow
}

type antigravityQuotaWindow struct {
	UsedPercent      *float64
	Remaining, Limit *int64
	Reset            time.Time
}

func (c *ChatRuntime) antigravitySubscriptionQuota(agentID string) state.SubscriptionQuota {
	unavailable := state.SubscriptionQuota{Provider: "antigravity", Availability: "unavailable", ReasonCode: state.QuotaReasonUnqualified}
	if c.antigravityQuota == nil {
		return unavailable
	}
	as, err := c.lookup(agentID)
	if err != nil {
		// Stopped work has no current proof. A future native source may
		// establish continuity with attributable in-memory evidence.
		return unavailable
	}
	live, observation := c.antigravityQuota(as)
	current, err := c.lookup(agentID)
	as.mu.Lock()
	valid := !as.stopped && !as.stopping && live.Generation == as.generation
	as.mu.Unlock()
	if err != nil || current != as || !valid {
		return unavailable
	}
	return projectAntigravityQuota(unavailable, c.quota.scopeSeed, as.backendID, live, observation)
}

func projectAntigravityQuota(out state.SubscriptionQuota, seed maphash.Seed, backendID string, live antigravityQuotaBinding, observation antigravityQuotaObservation) state.SubscriptionQuota {
	if live != observation.Binding || live.Generation == "" || live.Revision == 0 ||
		live.Scope == "" || live.Model == "" || live.Group == "" || observation.At.IsZero() {
		return out
	}
	var group *antigravityQuotaGroup
	matchingGroupIDs := 0
	for i := range observation.Groups {
		candidate := &observation.Groups[i]
		if candidate.ID == live.Group {
			matchingGroupIDs++
		}
		if !slices.Contains(candidate.Models, live.Model) {
			continue
		}
		if group != nil {
			return out
		}
		group = candidate
	}
	if group == nil || group.ID != live.Group || matchingGroupIDs != 1 ||
		!validQuotaGroupText(group.ID) || !validQuotaGroupText(group.Label) {
		return out
	}
	out.ScopeID = fmt.Sprintf("%016x", maphash.String(seed, backendID+"\x00"+live.Scope))
	out.ModelGroup = &state.SubscriptionQuotaModelGroup{ID: group.ID, Label: group.Label}
	out.CheckedAt = observation.At.UTC().Format(time.RFC3339)
	out.ReasonCode = ""
	if observation.Failure == state.QuotaReasonReadFailed || observation.Failure == state.QuotaReasonReadTimeout {
		out.ReasonCode = observation.Failure
	}
	five, weekly := group.FiveHour.window(out.CheckedAt), group.Weekly.window(out.CheckedAt)
	out.Windows = state.SubscriptionQuotaWindows{FiveHour: five, Weekly: weekly}
	switch {
	case five.ObservedAt != "" && weekly.ObservedAt != "":
		out.Availability = "complete"
	case five.ObservedAt != "" || weekly.ObservedAt != "":
		out.Availability = "partial"
	}
	return out
}

func validQuotaGroupText(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 128 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) == -1
}

func (w antigravityQuotaWindow) window(at string) state.SubscriptionQuotaWindow {
	var out state.SubscriptionQuotaWindow
	if w.Remaining != nil && *w.Remaining >= 0 && *w.Remaining <= 1<<53-1 &&
		(w.Limit == nil || *w.Limit > 0 && *w.Remaining <= *w.Limit) {
		count := *w.Remaining
		out.RemainingCount = &count
		if w.Limit != nil {
			used := 100 * (1 - float64(count)/float64(*w.Limit))
			out.UsedPercent = &used
		}
	}
	if w.UsedPercent != nil && *w.UsedPercent >= 0 && *w.UsedPercent <= 100 {
		used := *w.UsedPercent
		out.UsedPercent = &used
	}
	if !w.Reset.IsZero() {
		out.ResetAt = w.Reset.UTC().Format(time.RFC3339)
	}
	if out.UsedPercent != nil || out.RemainingCount != nil || out.ResetAt != "" {
		out.ObservedAt = at
	}
	return out
}
