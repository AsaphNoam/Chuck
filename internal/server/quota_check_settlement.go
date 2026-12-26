package server

import (
	"context"
	"errors"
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
	checked       map[string]string                 // ready check selection, scoped to its episode
	cleanupSpecs  map[string]runtime.QuotaCheckSpec // selection that created an exact probe
	cleanupTried  map[string]time.Time
	cleanupCursor string // last visited agent, including skipped or failed rows
	cleanupBusy   bool
}

func (c *quotaCheckSettlement) matches(q state.QuotaIntent, spec runtime.QuotaCheckSpec) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checked[q.AgentID] == q.EpisodeID+"\x00"+quotaSelectionKey(spec)
}

func (c *quotaCheckSettlement) markRunning(agentID string, running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		c.running = map[string]bool{}
	}
	if running {
		c.running[agentID] = true
	} else {
		delete(c.running, agentID)
	}
}

// run settles an admitted check. Admission has released the policy and lifecycle
// guards before the provider request begins.
func (c *quotaCheckSettlement) run(ctx context.Context, started state.QuotaIntent, spec runtime.QuotaCheckSpec) {
	agentID := started.AgentID
	c.markRunning(agentID, true)
	defer c.markRunning(agentID, false)
	checkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Any accepted cancellation, disable, supersession or deletion moves the
	// row off this exact claim; stop the provider check promptly when it does.
	go watchUnstartedQuotaClaim(checkCtx, c.store, started, cancel)
	cleanupSpec := spec
	spec.OnSessionCreated = func(sessionID string) error {
		fresh, err := c.store.GetQuota(agentID)
		if err != nil || fresh.AttemptToken != started.AttemptToken || fresh.State != state.QuotaClaimed {
			return state.ErrQuotaConflict
		}
		c.mu.Lock()
		if c.cleanupSpecs == nil {
			c.cleanupSpecs = map[string]runtime.QuotaCheckSpec{}
		}
		c.cleanupSpecs[agentID+"\x00"+sessionID] = cleanupSpec
		c.mu.Unlock()
		return c.store.RecordQuotaCheckSession(agentID, fresh.EpisodeID, fresh.Revision, fresh.AttemptToken, sessionID)
	}
	out := c.runCheck(checkCtx, spec)
	// Resolve a disposed probe first so its result never appears beside a
	// stale cleanup reference.
	if out.Cleaned && out.SessionID != "" {
		c.resolveCleanup(agentID, out.SessionID)
	}
	fresh, err := c.store.GetQuota(agentID)
	if err == nil && fresh.AttemptToken == started.AttemptToken {
		if out.Outcome == state.QuotaCheckReady {
			c.mu.Lock()
			if c.checked == nil {
				c.checked = map[string]string{}
			}
			c.checked[agentID] = fresh.EpisodeID + "\x00" + quotaSelectionKey(spec)
			c.mu.Unlock()
		}
		if err := c.store.FinishQuotaCheck(agentID, fresh.EpisodeID, fresh.Revision, fresh.AttemptToken, state.QuotaCheckResult{
			Outcome: out.Outcome, ResetAt: out.ResetAt, ResetSource: out.ResetSource, Intervention: out.Intervention, Cleaned: out.Cleaned,
		}); err != nil && !errors.Is(err, state.ErrQuotaConflict) {
			c.log.Error("record quota check", "err", err)
		}
	}
}

func (c *quotaCheckSettlement) resolveCleanup(agentID, sessionID string) {
	if err := c.store.ResolveQuotaCheckCleanup(agentID, sessionID); err != nil {
		c.log.Error("resolve quota check cleanup", "err", err)
		return
	}
	c.mu.Lock()
	delete(c.cleanupSpecs, agentID+"\x00"+sessionID)
	delete(c.cleanupTried, agentID+"\x00"+sessionID)
	c.mu.Unlock()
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
	pending, err := c.store.PendingQuotaCheckCleanupsAfter(state.MaxQuotaDueBatch, c.cleanupCursor)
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
	for _, q := range pending {
		c.mu.Lock()
		if c.cleanupTried == nil {
			c.cleanupTried = map[string]time.Time{}
		}
		key := q.AgentID + "\x00" + q.CheckSession
		skip := c.running[q.AgentID] || now.Sub(c.cleanupTried[key]) < quotaCleanupRetry
		if !skip {
			c.cleanupTried[key] = now
		}
		spec, known := c.cleanupSpecs[key]
		c.mu.Unlock()
		if skip {
			continue
		}
		if !known {
			// After a restart the creating selection is gone; the current one
			// can still dispose the exact recorded session or fail visibly.
			var err error
			if spec, err = c.checkSpec(q.AgentID); err != nil {
				continue
			}
		}
		spec.BackendType = q.CheckBackend
		if err := c.disposeSession(ctx, spec, q.CheckSession); err != nil {
			c.log.Warn("quota check cleanup failed; will retry", "agent", q.AgentID, "err", err)
			continue
		}
		c.resolveCleanup(q.AgentID, q.CheckSession)
		c.touch(q.AgentID)
	}
}
