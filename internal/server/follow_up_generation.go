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
}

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

// dispatch runs one bounded pass on the server's worker loop.
func (g *followUpGeneration) dispatch(ctx context.Context, run func(context.Context, state.FollowUp)) {
	g.mu.Lock()
	free := followUpHostConcurrency - len(g.running)
	g.mu.Unlock()
	if free <= 0 || ctx.Err() != nil {
		return
	}
	pending, err := g.store.PendingFollowUpGenerations(followUpHostConcurrency * 8)
	if err != nil {
		g.log.Error("follow-ups: list pending formulations", "err", err)
		return
	}
	for _, itemID := range pending {
		if free == 0 {
			return
		}
		f, err := g.store.ReadFollowUp(itemID)
		if err != nil {
			continue
		}
		g.mu.Lock()
		busy := g.byOrigin[f.OriginAgentID]
		g.mu.Unlock()
		if busy {
			continue // one attempt per origin at a time; the item stays pending
		}
		claimed, ok, err := g.store.ClaimFollowUpGeneration(itemID)
		if err != nil || !ok {
			continue
		}
		if g.startClaimed(ctx, claimed, run) {
			free--
		}
	}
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
