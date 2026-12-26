package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const quotaSettleAttempts = 3

// quotaTurnSettlement applies a turn's terminal quota evidence or outcome to
// its durable episode. The runtime correlates the evidence before calling it.
type quotaTurnSettlement struct {
	store        *state.Store
	continuation *quotaContinuationSettlement
	// lockPolicy returns the automatic continuation setting and holds it
	// steady until unlock, which is non-nil even when the read fails.
	lockPolicy       func() (enabled bool, err error, unlock func())
	currentSelection func(agentID, generation, route string) state.AntigravityQuotaSelection
	retireCapture    func(agentID, generation, turnID string)
	publishRoom      func(state.ThinkTankDetail)
	publishAgents    func([]string) error
}

// settleTurn runs under the runtime's executing turn gate, before the
// terminal event or any automatic successor. Config policy and owner state
// therefore become local truth before another provider frame is possible.
func (c *quotaTurnSettlement) settleTurn(agentID, generation, turnID string, evidence *runtime.QuotaEvidence, successful bool) error {
	if evidence != nil {
		return c.observeInterruption(agentID, generation, turnID, evidence)
	}
	// A due dispatch or quota Cancel can bump the revision between the read
	// and the write; re-read and decide again a bounded number of times
	// (TS-01.R49, INV §8) instead of reporting a storage failure.
	var err error
	for attempt := 0; attempt < quotaSettleAttempts; attempt++ {
		if err = c.settleOutcome(agentID, generation, turnID, successful); !errors.Is(err, state.ErrQuotaConflict) {
			return err
		}
	}
	return err
}

func (c *quotaTurnSettlement) settleOutcome(agentID, generation, turnID string, successful bool) error {
	q, err := c.store.GetQuota(agentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	admitted := quotaNoticeClaimMatches(q, generation, turnID)
	if successful {
		if admitted {
			return c.continuation.confirmSuccess(q)
		}
		if q.State == state.QuotaContinued {
			return nil
		}
		if err := c.store.ResolveQuota(agentID, generation, turnID); err != nil {
			return err
		}
		if q.Owner.Kind == "room" {
			return c.publishAgents([]string{agentID})
		}
		return nil
	}
	if admitted {
		return c.store.HoldQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, "non_quota_failure")
	}
	if q.ManualGeneration == generation && q.ManualTurn == turnID &&
		q.State != state.QuotaCancelled && q.State != state.QuotaDisabled && q.State != state.QuotaContinued {
		return c.store.HoldQuotaManualTurn(agentID, generation, turnID, q.Revision)
	}
	return nil
}

// observeInterruption holds the policy through the commit and room update, so
// a concurrent disable cannot miss the newly scheduled episode.
func (c *quotaTurnSettlement) observeInterruption(agentID, generation, turnID string, evidence *runtime.QuotaEvidence) error {
	enabled, err, unlock := c.lockPolicy()
	defer unlock()
	if err != nil {
		return err
	}
	q, err := c.store.ObserveOwnedQuota(c.observation(agentID, generation, turnID, evidence, enabled, time.Now().UTC()))
	if err != nil || q.Owner.Kind != "room" {
		return err
	}
	// SQLite has already failed the exact room attempt. Retire its
	// capture before refreshing detail, which can fail independently.
	c.retireCapture(agentID, generation, turnID)
	detail, err := c.store.ReadThinkTank(q.Owner.RoomID)
	if err != nil {
		return err
	}
	c.publishRoom(detail)
	return nil
}

// observation applies schedule policy to normalized evidence. The store
// resolves the owner when it commits the result.
func (c *quotaTurnSettlement) observation(agentID, generation, turnID string, evidence *runtime.QuotaEvidence, enabled bool, observed time.Time) state.QuotaObservation {
	status := state.QuotaUnknownReset
	selection := evidence.AntigravitySelection
	route := selection.Route()
	verified := selection == "" || route != "" && c.currentSelection(agentID, generation, route) == selection
	var resetAt, dueAt *time.Time
	if evidence.ResetAt != nil && evidence.ResetAt.After(observed) &&
		(selection == "" || verified && route == state.AntigravityQuotaKnownReset && !evidence.Intervention) {
		// Continuation waits past the displayed (rounded) reset minute (FS-01.R48).
		reset, due := evidence.ResetAt.UTC(), evidence.ResetAt.UTC().Add(state.QuotaResetBuffer)
		resetAt, dueAt = &reset, &due
		status = state.QuotaScheduled
	}
	if !enabled {
		status, dueAt = state.QuotaDisabled, nil
	}
	sum := sha256.Sum256([]byte(generation + "\x00" + turnID + "\x00" + evidence.FailureID))
	return state.QuotaObservation{
		AgentID: agentID, EpisodeID: "quota_" + hex.EncodeToString(sum[:]),
		SourceGeneration: generation, ExecutingTurn: turnID, ObservedAt: observed, State: status,
		ResetAt: resetAt, DueAt: dueAt, ResetSource: resetSource(resetAt, evidence.ResetSource),
		// Without a reliable reset, bounded isolated checks may authorize the
		// continuation; explicit credit/plan/spend-cap errors stay manual.
		Check: status == state.QuotaUnknownReset && !evidence.Intervention &&
			(selection == "" || verified && route == state.AntigravityQuotaIsolatedCheck && evidence.ResetAt == nil),
		SourceRequestIDs:     evidence.SourceRequestIDs,
		AntigravitySelection: selection,
	}
}

// resetSource keeps only the closed provenance enum of an accepted reset.
func resetSource(resetAt *time.Time, source string) string {
	if resetAt == nil || source != "structured" && source != "text" && source != "snapshot" {
		return ""
	}
	return source
}
