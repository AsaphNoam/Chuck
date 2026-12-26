package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const quotaNoticeBatch = 8

type quotaContinuationSettlement struct {
	store                 *state.Store
	log                   *slog.Logger
	persistNotice         func(state.QuotaIntent) error
	ownsGeneration        func(agentID, generation string) bool
	touch                 func(agentID string) error
	publishRecoveryChange func(agentID, requestID string)
	repairMu              sync.Mutex
	repairAfter           state.QuotaNoticeCursor
}

// A single lock covers live-writer and stopped-writer retries and prevents
// receipt repair from racing the event-sink append.
var quotaNoticeAppendMu sync.Mutex

// holdRefusedStart settles admission when StartActivation did not hand off a
// turn and no terminal callback will do so. Admission advanced the revision.
func (c *quotaContinuationSettlement) holdRefusedStart(q state.QuotaIntent, generation, turn, reason string) error {
	current, err := c.store.GetQuota(q.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.EpisodeID != q.EpisodeID || current.AttemptToken != q.AttemptToken ||
		!quotaNoticeClaimMatches(current, generation, turn) {
		return nil
	}
	return c.store.HoldQuota(current.AgentID, current.EpisodeID, current.Revision, current.AttemptToken, reason)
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

// repair visits each pending attempt in cursor order, including writers
// that failed on the previous pass. After the tail, it wraps to retry them.
func (c *quotaContinuationSettlement) repair(ctx context.Context) error {
	c.repairMu.Lock()
	defer c.repairMu.Unlock()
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
