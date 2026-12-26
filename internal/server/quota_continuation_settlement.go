package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const quotaNoticeBatch = 8
const quotaRefusalBatch = 8

type quotaStartRefusal struct {
	agentID, episode, attempt, generation, turn, reason string
}

type quotaContinuationSettlement struct {
	store                 *state.Store
	log                   *slog.Logger
	persistNotice         func(state.QuotaIntent) error
	ownsGeneration        func(agentID, generation string) bool
	touch                 func(agentID string) error
	publishRecoveryChange func(agentID, requestID string)
	repairMu              sync.Mutex
	repairAfter           state.QuotaNoticeCursor
	refusalMu             sync.Mutex
	refusals              []quotaStartRefusal
}

// A single lock covers live-writer and stopped-writer retries and prevents
// receipt repair from racing the event-sink append.
var quotaNoticeAppendMu sync.Mutex

// recordRefusedStart owns settlement after StartActivation refused a durably
// admitted turn. No terminal callback will retry a failed hold.
func (c *quotaContinuationSettlement) recordRefusedStart(q state.QuotaIntent, generation, turn, reason string) {
	refusal := quotaStartRefusal{q.AgentID, q.EpisodeID, q.AttemptToken, generation, turn, reason}
	if _, err := c.holdRefusedStart(refusal); err != nil {
		c.refusalMu.Lock()
		c.refusals = append(c.refusals, refusal)
		c.refusalMu.Unlock()
		c.log.Warn("hold refused quota continuation", "agent", q.AgentID, "err", err)
	}
}

// Admission advanced the revision. Check the original execution before each
// write and use the current revision to fence replacement or progress.
func (c *quotaContinuationSettlement) holdRefusedStart(refusal quotaStartRefusal) (bool, error) {
	current, err := c.store.GetQuota(refusal.agentID)
	if errors.Is(err, state.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if current.EpisodeID != refusal.episode || current.AttemptToken != refusal.attempt ||
		!quotaNoticeClaimMatches(current, refusal.generation, refusal.turn) ||
		current.NoticeKey != "" || current.NoticeConfirmed || current.SuccessConfirmed {
		return false, nil
	}
	err = c.store.HoldQuota(current.AgentID, current.EpisodeID, current.Revision, current.AttemptToken, refusal.reason)
	return err == nil, err
}

// repair serializes these passes. Put failed writes behind unvisited receipts
// so a persistent failure cannot starve later work.
func (c *quotaContinuationSettlement) retryRefusedStarts(ctx context.Context) {
	c.refusalMu.Lock()
	n := min(len(c.refusals), quotaRefusalBatch)
	batch := slices.Clone(c.refusals[:n])
	clear(c.refusals[:n])
	c.refusals = c.refusals[n:]
	if len(c.refusals) == 0 {
		c.refusals = nil
	}
	c.refusalMu.Unlock()

	var pending []quotaStartRefusal
	for i, refusal := range batch {
		if ctx.Err() != nil {
			pending = append(pending, batch[i:]...)
			break
		}
		held, err := c.holdRefusedStart(refusal)
		if err != nil {
			pending = append(pending, refusal)
			c.log.Warn("retry refused quota continuation hold", "agent", refusal.agentID, "err", err)
		} else if held {
			if err := c.touch(refusal.agentID); err != nil {
				c.log.Warn("publish refused quota continuation hold", "agent", refusal.agentID, "err", err)
			}
		}
	}
	if len(pending) > 0 {
		c.refusalMu.Lock()
		c.refusals = append(c.refusals, pending...)
		c.refusalMu.Unlock()
	}
}

func (c *quotaContinuationSettlement) confirmProgress(ev runtime.Event) error {
	if !qualifyingQuotaProgress(ev) || c.store == nil {
		return nil
	}
	q, err := c.store.GetQuota(ev.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !quotaNoticeClaimMatches(q, ev.Generation, ev.TurnID) || q.NoticeConfirmed {
		return nil
	}
	latest, err := c.reconcileNotice(q)
	if err != nil || !sameQuotaContinuation(latest, q) {
		return err
	}
	// The journal publishes the notice, but a long-running turn may produce
	// no further agent state change until it finishes.
	return c.touch(q.AgentID)
}

func qualifyingQuotaProgress(ev runtime.Event) bool {
	if ev.AgentID == "" || ev.Generation == "" || ev.TurnID == "" || ev.ActivityID != "" {
		return false
	}
	switch ev.Type {
	case runtime.EvAssistantText:
		var data runtime.AssistantTextData
		return json.Unmarshal(ev.Data, &data) == nil && data.Delta != ""
	case runtime.EvToolCall:
		var data runtime.ToolCallData
		return json.Unmarshal(ev.Data, &data) == nil && data.ToolCallID != "" && data.Name != "" && data.Status == "in_progress"
	case runtime.EvToolResult:
		var data runtime.ToolResultData
		return json.Unmarshal(ev.Data, &data) == nil && data.ToolCallID != "" && (data.Status == "completed" || data.Status == "failed")
	case runtime.EvTurnEnd:
		outcome, _, err := runtime.DecodeTurnEnd(ev)
		return err == nil && outcome == runtime.TurnCompleted
	default:
		return false
	}
}

func (c *quotaContinuationSettlement) reconcileNotice(q state.QuotaIntent) (state.QuotaIntent, error) {
	quotaNoticeAppendMu.Lock()
	defer quotaNoticeAppendMu.Unlock()
	return c.reconcileNoticeLocked(q)
}

func (c *quotaContinuationSettlement) reconcileNoticeLocked(q state.QuotaIntent) (state.QuotaIntent, error) {
	current, err := c.store.GetQuota(q.AgentID)
	if err != nil || !sameQuotaContinuationIdentity(current, q) || current.NoticeConfirmed {
		return current, err
	}
	key := state.QuotaNoticeKey(current)
	if current.NoticeKey != "" && current.NoticeKey != key {
		return current, state.ErrQuotaConflict
	}
	if current.NoticeKey == "" {
		if current.State != state.QuotaClaimed && !current.SuccessConfirmed {
			return current, nil
		}
		if err := c.store.MarkQuotaNotice(current.AgentID, current.EpisodeID, current.Revision, current.AttemptToken, key); err != nil {
			return current, err
		}
		current, err = c.store.GetQuota(current.AgentID)
		if err != nil || !sameQuotaContinuationIdentity(current, q) {
			return current, err
		}
		if current.NoticeKey != key {
			return current, state.ErrQuotaConflict
		}
	}
	if err := c.persistNotice(current); err != nil {
		return current, err
	}
	return c.store.GetQuota(current.AgentID)
}

func (c *quotaContinuationSettlement) confirmSuccess(q state.QuotaIntent) error {
	quotaNoticeAppendMu.Lock()
	defer quotaNoticeAppendMu.Unlock()
	current, err := c.store.GetQuota(q.AgentID)
	if err != nil || !sameQuotaContinuationIdentity(current, q) {
		return err
	}
	if !current.SuccessConfirmed {
		if current.State != state.QuotaClaimed {
			return nil
		}
		if err := c.store.ConfirmQuotaSuccess(current.AgentID, current.EpisodeID, current.Revision, current.AttemptToken, current.ContinuedGeneration, current.ContinuedTurn, state.QuotaNoticeKey(current)); err != nil {
			return err
		}
	}
	current, err = c.reconcileNoticeLocked(q)
	if err != nil || !sameQuotaContinuationIdentity(current, q) || !quotaSuccessCanComplete(current) {
		return err
	}
	if current.NoticeKey == "" || !current.NoticeConfirmed {
		return state.ErrQuotaConflict
	}
	settled, err := c.store.CompleteQuota(current.AgentID, current.EpisodeID, current.Revision, current.AttemptToken, current.ContinuedGeneration, current.ContinuedTurn)
	if err != nil {
		latest, readErr := c.store.GetQuota(q.AgentID)
		if readErr != nil || latest.State != state.QuotaContinued || !sameQuotaContinuationIdentity(latest, q) ||
			latest.NoticeKey != current.NoticeKey || !latest.NoticeConfirmed || !latest.SuccessConfirmed {
			return err
		}
	}
	for _, requestID := range settled {
		c.publishRecoveryChange(q.AgentID, requestID)
	}
	return nil
}

func quotaNoticeClaimMatches(q state.QuotaIntent, generation, turn string) bool {
	return q.State == state.QuotaClaimed && q.ProviderStarted && q.ContinuedGeneration == generation && q.ContinuedTurn == turn
}

func sameQuotaContinuation(current, original state.QuotaIntent) bool {
	return current.State == state.QuotaClaimed && sameQuotaContinuationIdentity(current, original)
}

func quotaSuccessCanComplete(q state.QuotaIntent) bool {
	return q.SuccessConfirmed && (q.State == state.QuotaClaimed ||
		q.State == state.QuotaNeedsAttention && q.ReasonCode == "uncertain_delivery")
}

func sameQuotaContinuationIdentity(current, original state.QuotaIntent) bool {
	return current.ProviderStarted && current.AgentID == original.AgentID && current.EpisodeID == original.EpisodeID &&
		current.AttemptToken == original.AttemptToken && current.ContinuedGeneration == original.ContinuedGeneration &&
		current.ContinuedTurn == original.ContinuedTurn
}

func (c *quotaContinuationSettlement) recoverQuotaAtStartup(ctx context.Context) error {
	if err := c.store.RecoverQuotaClaims(); err != nil {
		return fmt.Errorf("recover quota continuation: %w", err)
	}
	if err := c.repair(ctx); err != nil {
		return fmt.Errorf("recover quota continuation notices: %w", err)
	}
	return nil
}

// repair visits each pending attempt in cursor order, including writers
// that failed on the previous pass. After the tail, it wraps to retry them.
func (c *quotaContinuationSettlement) repair(ctx context.Context) error {
	c.repairMu.Lock()
	defer c.repairMu.Unlock()
	c.retryRefusedStarts(ctx)
	items, err := c.store.PendingQuotaNotices(c.repairAfter, quotaNoticeBatch)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.repairAfter = item.QuotaNoticeCursor
		if err := c.repairNotice(item); err != nil {
			c.log.Warn("repair quota continuation notice", "agent", item.AgentID, "err", err)
		}
	}
	if len(items) < quotaNoticeBatch {
		c.repairAfter = state.QuotaNoticeCursor{}
	}
	return nil
}

func (c *quotaContinuationSettlement) repairNotice(item state.QuotaNoticeWork) error {
	q := state.QuotaIntent{
		AgentID: item.AgentID, EpisodeID: item.EpisodeID, AttemptToken: item.AttemptToken,
		ContinuedGeneration: item.Generation, ContinuedTurn: item.Turn, NoticeKey: item.Key,
	}
	if item.Retired {
		quotaNoticeAppendMu.Lock()
		defer quotaNoticeAppendMu.Unlock()
		return c.persistNotice(q)
	}
	current, err := c.store.GetQuota(item.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil || !sameQuotaContinuationIdentity(current, q) {
		return err
	}
	if quotaSuccessCanComplete(current) {
		if err := c.confirmSuccess(current); err != nil {
			return err
		}
		return c.touch(item.AgentID)
	}
	if current.NoticeConfirmed && (current.State != state.QuotaClaimed || c.ownsGeneration(current.AgentID, current.ContinuedGeneration)) {
		return nil
	}
	latest, err := c.reconcileNotice(current)
	if err != nil || !sameQuotaContinuationIdentity(latest, current) || !latest.NoticeConfirmed {
		return err
	}
	if latest.State == state.QuotaClaimed && !latest.SuccessConfirmed && !c.ownsGeneration(latest.AgentID, latest.ContinuedGeneration) {
		if err := c.store.HoldQuota(latest.AgentID, latest.EpisodeID, latest.Revision, latest.AttemptToken, "uncertain_delivery"); err != nil {
			return err
		}
	}
	return c.touch(item.AgentID)
}
