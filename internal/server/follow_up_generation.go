package server

import (
	"context"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

const followUpHostConcurrency = 2

// followUpGeneration owns the durable scheduling transitions and the live
// attempt slots. Server supplies the isolated provider execution.
type followUpGeneration struct {
	store    *state.Store
	log      *slog.Logger
	mu       sync.Mutex
	running  map[string]context.CancelFunc // attempt -> cancel
	byOrigin map[string]bool
	wake     chan struct{}
	// pendingAfter is where the next pass resumes; mu guards it.
	pendingAfter state.PendingFollowUp
	// abandoned maps an attempt without a worker to its item until the store
	// records that it ended; mu guards it.
	abandoned map[string]string
}

const followUpDispatchBatch = followUpHostConcurrency * 8

func (g *followUpGeneration) poke() {
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

func (g *followUpGeneration) capture(req state.FollowUpRequest, item state.FollowUp, sources []state.FollowUpSource, generate bool) (state.FollowUp, bool, error) {
	f, replay, err := g.store.CreateFollowUp(req, item, sources, generate)
	if err == nil && !replay && generate {
		g.poke()
	}
	return f, replay, err
}

func (g *followUpGeneration) mutate(req state.FollowUpRequest, itemID string, revision int64, mutation state.FollowUpMutation) (state.FollowUp, bool, error) {
	g.mu.Lock()
	f, replay, superseded, err := g.store.MutateFollowUp(req, itemID, revision, mutation)
	if cancel := g.running[superseded]; cancel != nil {
		cancel()
	}
	g.mu.Unlock()
	if err != nil {
		return f, false, err
	}
	if mutation.Retry && !replay {
		g.poke()
	}
	return f, replay, nil
}

func (g *followUpGeneration) recoverInterrupted() bool {
	// Owed disposals have their own durable records.
	if _, err := g.store.InterruptFollowUpGenerations(); err != nil {
		g.log.Error("follow-ups: fence interrupted formulations", "err", err)
		return false
	}
	return true
}

func (g *followUpGeneration) cancelRunning() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, cancel := range g.running {
		cancel()
	}
}

func (g *followUpGeneration) isRunning(attempt string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, running := g.running[attempt]
	return running
}

// admitSidecar serializes the provider pre-write check with item mutations.
// The caller holds the origin lifecycle guard.
func (g *followUpGeneration) admitSidecar(claimed state.FollowUp, matchesOrigin func() bool, effect func() error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !matchesOrigin() {
		return state.ErrFollowUpConflict
	}
	current, err := g.store.ReadFollowUp(claimed.ItemID)
	if err != nil {
		return err
	}
	if current.Status != "open" || current.Generation.State != "running" ||
		current.Generation.Attempt != claimed.Generation.Attempt || current.Revision != claimed.Generation.ExpectedRevision {
		return state.ErrFollowUpConflict
	}
	return effect()
}

// abandon makes an attempt nobody runs retryable, or remembers it until the
// store accepts that. Without this the item would claim to be running, and
// refuse Retry, until a restart (TS-16.R7, INV §18). Nothing is run again.
func (g *followUpGeneration) abandon(itemID, attempt string) {
	err := g.store.AbandonFollowUpGeneration(itemID, attempt)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		delete(g.abandoned, attempt)
		return
	}
	g.log.Error("follow-ups: end abandoned formulation; will retry", "item", itemID, "attempt", attempt, "err", err)
	if g.abandoned == nil {
		g.abandoned = map[string]string{}
	}
	g.abandoned[attempt] = itemID
}

// retryAbandoned makes one bounded pass. Map order varies between passes, so a
// lasting refusal cannot hide the rest.
func (g *followUpGeneration) retryAbandoned() {
	batch := map[string]string{}
	g.mu.Lock()
	for attempt, itemID := range g.abandoned {
		if len(batch) == followUpDispatchBatch {
			break
		}
		batch[attempt] = itemID
	}
	g.mu.Unlock()
	for attempt, itemID := range batch {
		g.abandon(itemID, attempt)
	}
}

// dispatch runs one bounded pass on the server's worker loop. The cursor moves
// only past a page visited in full: a pass that fills its slots took rows out of
// that page, so the next one makes progress from the same place, and rows that
// keep being skipped cannot hold back the page after them (TS-01.R49).
func (g *followUpGeneration) dispatch(ctx context.Context, run func(context.Context, state.FollowUp)) {
	g.retryAbandoned()
	g.mu.Lock()
	free := followUpHostConcurrency - len(g.running)
	after := g.pendingAfter
	g.mu.Unlock()
	if free <= 0 || ctx.Err() != nil {
		return
	}
	pending, err := g.store.PendingFollowUpGenerations(followUpDispatchBatch, after)
	if err != nil {
		g.log.Error("follow-ups: list pending formulations", "err", err)
		return
	}
	for _, item := range pending {
		g.mu.Lock()
		saturated := len(g.abandoned) >= maxRefusedSettlements
		g.mu.Unlock()
		if saturated {
			g.log.Error("follow-ups: formulation paused; the store is refusing attempt settlements")
			return
		}
		if free == 0 {
			return
		}
		f, err := g.store.ReadFollowUp(item.ItemID)
		if err != nil {
			g.log.Error("follow-ups: read pending formulation", "item", item.ItemID, "err", err)
			continue
		}
		g.mu.Lock()
		busy := g.byOrigin[f.OriginAgentID]
		g.mu.Unlock()
		if busy {
			continue // one attempt per origin at a time; the item stays pending
		}
		claimed, ok, err := g.store.ClaimFollowUpGeneration(item.ItemID)
		if err != nil {
			g.log.Error("follow-ups: claim formulation", "item", item.ItemID, "err", err)
			if claimed.Generation.Attempt != "" {
				g.abandon(claimed.ItemID, claimed.Generation.Attempt)
			}
			continue
		}
		if !ok {
			continue
		}
		if g.startClaimed(ctx, claimed, run) {
			free--
		} else {
			g.abandon(claimed.ItemID, claimed.Generation.Attempt)
		}
	}
	next := state.PendingFollowUp{}
	if len(pending) == followUpDispatchBatch {
		next = pending[len(pending)-1]
	}
	g.mu.Lock()
	g.pendingAfter = next
	g.mu.Unlock()
}

// Register against the durable claim under the same lock used by mutations.
// A mutation either makes the claim stale here or cancels the registered worker.
func (g *followUpGeneration) startClaimed(ctx context.Context, claimed state.FollowUp, run func(context.Context, state.FollowUp)) bool {
	attempt := claimed.Generation.Attempt
	g.mu.Lock()
	defer g.mu.Unlock()
	current, err := g.store.ReadFollowUp(claimed.ItemID)
	if err != nil {
		g.log.Error("follow-ups: verify formulation claim", "item", claimed.ItemID, "err", err)
		return false
	}
	if current.Generation.State != "running" || current.Generation.Attempt != attempt {
		return false
	}
	attemptCtx, cancel := context.WithCancel(ctx)
	g.running[attempt] = cancel
	g.byOrigin[claimed.OriginAgentID] = true
	go func() {
		defer func() {
			cancel()
			// A no-op unless the attempt's own settlement was lost.
			g.abandon(claimed.ItemID, attempt)
			g.mu.Lock()
			delete(g.running, attempt)
			delete(g.byOrigin, claimed.OriginAgentID)
			g.mu.Unlock()
			g.poke()
		}()
		run(attemptCtx, claimed)
	}()
	return true
}
