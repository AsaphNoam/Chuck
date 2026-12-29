package quota

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaCheckSettlement owns live probe receipts and exact-session cleanup.
// The durable quota row remains the authority for admitting and settling work.
type quotaCheckSettlement struct {
	store          *state.Store
	log            *slog.Logger
	checkSpec      func(string) (runtime.QuotaCheckSpec, error)
	runCheck       func(context.Context, runtime.QuotaCheckSpec) runtime.QuotaCheckOutcome
	disposeSession func(context.Context, runtime.QuotaCheckSpec, string) error
	touch          func(string)

	mu            sync.Mutex
	running       map[string]bool
	pending       map[string]*quotaProbeResult
	checked       map[string]string                 // ready check selection, scoped to its episode
	cleanupSpecs  map[string]runtime.QuotaCheckSpec // selection that created an exact probe
	cleanupTried  map[string]quotaCleanupAttempt
	cleanupCursor string // last visited agent, including skipped or failed rows
	cleanupBusy   bool
}

type quotaCleanupAttempt struct {
	at       time.Time
	disposed bool
}

type quotaProbeResult struct {
	started      state.QuotaIntent
	spec         runtime.QuotaCheckSpec
	out          runtime.QuotaCheckOutcome
	recorded     bool
	disposeAfter time.Time
}

func (r *quotaProbeResult) ownsClaim(q state.QuotaIntent) bool {
	return q.State == state.QuotaClaimed && q.CheckStarted &&
		q.EpisodeID == r.started.EpisodeID && q.AttemptToken == r.started.AttemptToken
}

func (r *quotaProbeResult) canRetainCleanup(q state.QuotaIntent) bool {
	return q.AgentID == r.started.AgentID &&
		(q.State != state.QuotaClaimed || !q.ProviderStarted && (!q.CheckStarted || r.ownsClaim(q)))
}

func (c *quotaCheckSettlement) matches(q state.QuotaIntent, spec runtime.QuotaCheckSpec) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checked[q.AgentID] == q.EpisodeID+"\x00"+runtime.QuotaSelectionKey(spec)
}

// Reserve before charging the check. Completed checks awaiting SQLite still
// occupy this bounded allowance, but release the shared quota dispatch slot.
func (c *quotaCheckSettlement) reserve(agentID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[agentID] || len(c.running) >= state.MaxQuotaDueBatch {
		return false
	}
	if c.running == nil {
		c.running = map[string]bool{}
	}
	c.running[agentID] = true
	return true
}

func (c *quotaCheckSettlement) release(agentID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, agentID)
	delete(c.pending, agentID)
}

func (c *quotaCheckSettlement) owns(agentID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running[agentID]
}

// run settles an admitted check. Admission has released the policy and lifecycle
// guards before the provider request begins.
func (c *quotaCheckSettlement) run(ctx context.Context, started state.QuotaIntent, spec runtime.QuotaCheckSpec) {
	checkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Any accepted cancellation, disable, supersession or deletion moves the
	// row off this exact claim; stop the provider check promptly when it does.
	go watchUnstartedQuotaClaim(checkCtx, c.store, started, cancel)
	result := &quotaProbeResult{started: started, spec: spec}
	spec.OnSessionCreated = func(sessionID string) error {
		err := c.store.RecordQuotaCheckSession(started.AgentID, started.EpisodeID, started.Revision, started.AttemptToken, sessionID)
		result.recorded = err == nil
		if err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			c.log.Error("record quota probe session", "agent", started.AgentID, "err", err)
		}
		if errors.Is(err, state.ErrQuotaConflict) {
			// Cancellation can win while session/new is in flight. Persist
			// disposal ownership before the runtime attempts native cleanup,
			// while returning the original refusal to prompt.
			current, retainErr := c.store.GetQuota(started.AgentID)
			if retainErr == nil && current.CheckSession == "" && result.canRetainCleanup(current) {
				retainErr = c.store.RetainQuotaCheckCleanup(current, started, sessionID)
				result.recorded = retainErr == nil
			}
			if retainErr != nil && !errors.Is(retainErr, state.ErrNotFound) && !errors.Is(retainErr, state.ErrQuotaConflict) {
				c.log.Error("retain refused quota probe session", "agent", started.AgentID, "err", retainErr)
			}
		}
		return err
	}
	result.out = c.runCheck(checkCtx, spec)
	cancel()
	if c.settleResult(ctx, result) {
		return
	}
	c.mu.Lock()
	if c.pending == nil {
		c.pending = map[string]*quotaProbeResult{}
	}
	c.pending[started.AgentID] = result
	c.mu.Unlock()
}

func (c *quotaCheckSettlement) settleResult(ctx context.Context, result *quotaProbeResult) bool {
	agentID := result.started.AgentID
	if err := c.settle(ctx, result); err != nil {
		if !errors.Is(err, state.ErrQuotaConflict) {
			c.log.Error("settle quota probe; will retry", "agent", agentID, "err", err)
		}
		return false
	}
	c.release(agentID)
	return true
}

func (c *quotaCheckSettlement) settle(ctx context.Context, result *quotaProbeResult) error {
	started, out := result.started, &result.out
	// Resolve a disposed probe first so its result never appears beside a
	// stale cleanup reference.
	if result.recorded && out.Cleaned && out.SessionID != "" {
		if err := c.resolveCleanup(started.AgentID, out.SessionID); err != nil {
			return fmt.Errorf("resolve cleanup: %w", err)
		}
		out.SessionID = ""
	}

	fresh, err := c.store.GetQuota(started.AgentID)
	missing := errors.Is(err, state.ErrNotFound)
	if err != nil && !missing {
		return fmt.Errorf("refresh started check: %w", err)
	}
	if !out.Cleaned && out.SessionID != "" {
		ownsReceipt := result.recorded && fresh.CheckSession == out.SessionID
		if !ownsReceipt && (!result.canRetainCleanup(fresh) || fresh.CheckSession != "") {
			// A deleted owner or an occupied receipt cannot take this ID.
			// Keep it with the creating selection until exact disposal succeeds.
			if time.Now().Before(result.disposeAfter) {
				return state.ErrQuotaConflict
			}
			result.disposeAfter = time.Now().Add(quotaCleanupRetry)
			if err := c.disposeSession(ctx, result.spec, out.SessionID); err != nil {
				return fmt.Errorf("dispose unrecorded session: %w", err)
			}
			out.SessionID = ""
		} else if !ownsReceipt {
			if err := c.store.RetainQuotaCheckCleanup(fresh, started, out.SessionID); err != nil {
				return fmt.Errorf("retain cleanup: %w", err)
			}
			fresh.Revision++
			result.recorded = true
		}
		if out.SessionID != "" {
			c.mu.Lock()
			if c.cleanupSpecs == nil {
				c.cleanupSpecs = map[string]runtime.QuotaCheckSpec{}
			}
			c.cleanupSpecs[started.AgentID+"\x00"+out.SessionID] = result.spec
			c.mu.Unlock()
		}
	}
	if !result.ownsClaim(fresh) {
		return nil
	}
	if out.Outcome == state.QuotaCheckReady && out.Cleaned {
		// A continuation may claim the row as soon as Finish commits.
		c.mu.Lock()
		if c.checked == nil {
			c.checked = map[string]string{}
		}
		c.checked[started.AgentID] = started.EpisodeID + "\x00" + runtime.QuotaSelectionKey(result.spec)
		c.mu.Unlock()
	}
	if err := c.store.FinishQuotaCheck(started.AgentID, started.EpisodeID, fresh.Revision, started.AttemptToken, state.QuotaCheckResult{
		Outcome: out.Outcome, ResetAt: out.ResetAt, ResetSource: out.ResetSource, Intervention: out.Intervention, Cleaned: out.Cleaned,
	}); err != nil {
		return fmt.Errorf("finish check: %w", err)
	}
	return nil
}

func (c *quotaCheckSettlement) resolveCleanup(agentID, sessionID string) error {
	if err := c.store.ResolveQuotaCheckCleanup(agentID, sessionID); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.cleanupSpecs, agentID+"\x00"+sessionID)
	delete(c.cleanupTried, agentID+"\x00"+sessionID)
	c.mu.Unlock()
	return nil
}

// startCleanup runs one cleanup sweep outside the shared dispatch loop,
// so a stalled provider cleanup cannot delay unrelated quota, task, pipeline
// or timed-start admission (TS-10.R47). A sweep still running skips this tick.
func (c *quotaCheckSettlement) startCleanup(ctx context.Context) {
	c.mu.Lock()
	if c.cleanupBusy {
		c.mu.Unlock()
		return
	}
	c.cleanupBusy = true
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			c.cleanupBusy = false
			c.mu.Unlock()
		}()
		c.cleanup(ctx)
	}()
}

// cleanup retries exact disposal of recorded probe sessions that no
// running check owns, never loading, prompting or scanning other history.
func (c *quotaCheckSettlement) cleanup(ctx context.Context) {
	c.mu.Lock()
	results := make([]*quotaProbeResult, 0, len(c.pending))
	for _, result := range c.pending {
		results = append(results, result)
	}
	cursor := c.cleanupCursor
	c.mu.Unlock()
	for _, result := range results {
		if c.settleResult(ctx, result) && c.touch != nil {
			c.touch(result.started.AgentID)
		}
	}
	pending, err := c.store.PendingQuotaCheckCleanupsAfter(state.MaxQuotaDueBatch, cursor)
	c.mu.Lock()
	if err == nil {
		if len(pending) == 0 {
			c.cleanupCursor = ""
		} else {
			c.cleanupCursor = pending[len(pending)-1].AgentID
		}
	}
	c.mu.Unlock()
	if err != nil {
		c.log.Error("read pending quota check cleanups", "err", err)
		return
	}
	now := time.Now()
	for _, row := range pending {
		if row.Err != nil {
			c.log.Error("skip unreadable quota check cleanup", "agent", row.AgentID, "err", row.Err)
			continue
		}
		q := row.Intent
		c.mu.Lock()
		if c.cleanupTried == nil {
			c.cleanupTried = map[string]quotaCleanupAttempt{}
		}
		key := q.AgentID + "\x00" + q.CheckSession
		attempt := c.cleanupTried[key]
		skip := c.running[q.AgentID] || !attempt.disposed && now.Sub(attempt.at) < quotaCleanupRetry
		c.mu.Unlock()
		if skip {
			continue
		}
		fresh, err := c.store.GetQuota(q.AgentID)
		if err != nil {
			if !errors.Is(err, state.ErrNotFound) {
				c.log.Error("refresh quota check cleanup", "agent", q.AgentID, "err", err)
			}
			continue
		}
		if fresh.Revision != q.Revision || fresh.EpisodeID != q.EpisodeID || fresh.CheckSession != q.CheckSession {
			continue
		}
		if !attempt.disposed {
			c.mu.Lock()
			c.cleanupTried[key] = quotaCleanupAttempt{at: now}
			spec, known := c.cleanupSpecs[key]
			c.mu.Unlock()
			if !known {
				// A restart leaves the exact reference and provider. Resolve
				// selection again for the recorded conversation.
				if spec, err = c.checkSpec(q.AgentID); err != nil {
					c.log.Warn("resolve quota check cleanup selection", "agent", q.AgentID, "err", err)
					continue
				}
			}
			spec.BackendType = q.CheckBackend
			if err := c.disposeSession(ctx, spec, q.CheckSession); err != nil {
				c.log.Warn("quota check cleanup failed; will retry", "agent", q.AgentID, "err", err)
				continue
			}
			c.mu.Lock()
			c.cleanupTried[key] = quotaCleanupAttempt{at: now, disposed: true}
			c.mu.Unlock()
		}
		if err := c.resolveCleanup(q.AgentID, q.CheckSession); err != nil {
			c.log.Error("resolve quota check cleanup", "agent", q.AgentID, "err", err)
			continue
		}
		c.touch(q.AgentID)
	}
}
