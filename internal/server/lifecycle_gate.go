package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// lifecycleGate owns exclusive agent transitions and checkout reservations.
// The same mutex covers the Edit handoff and the checkout hold attached to a claim.
type lifecycleGate struct {
	lifecycleMu     sync.Mutex
	lifecycleBusy   map[string]chan struct{}
	lifecycleClosed bool
	lifecycleWG     sync.WaitGroup
	editControls    map[string]*editControl
	forkControls    map[string]*forkControl

	// A checkout hold lasts through durable registration and claim release.
	startCheckouts    map[string]checkoutLocation
	removingCheckouts map[checkoutLocation]bool
}

func newLifecycleGate() lifecycleGate {
	return lifecycleGate{
		lifecycleBusy:     map[string]chan struct{}{},
		editControls:      map[string]*editControl{},
		forkControls:      map[string]*forkControl{},
		startCheckouts:    map[string]checkoutLocation{},
		removingCheckouts: map[checkoutLocation]bool{},
	}
}

// claimLifecycle takes the exclusive per-agent lifecycle claim (TS-01.R16,
// INV §5). It is taken before any registration side effect because the artifacts
// minted during composition are keyed by agent_id alone: two concurrent composers
// would leave the second one's token/MCP/hook-settings in place of the first's,
// and the loser's teardown would then revoke the winner's (INV §4).
// acquireAgentStart is a counting archive lease and cannot serve this purpose.
//
// Stop takes the same claim, so start and stop are one exclusive transition per
// agent rather than two that can interleave: `Registry.Stop` cannot tell an
// in-progress resume's nil sentinel from "no handle", so an unclaimed Stop
// landing mid-wake tore down the wake's registration and reported success while
// the resume ran on.
func (g *lifecycleGate) claimLifecycle(agentID string) bool {
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	return g.claimLifecycleLocked(agentID)
}

// claimLifecycleLocked is claimLifecycle with lifecycleMu already held.
func (g *lifecycleGate) claimLifecycleLocked(agentID string) bool {
	if _, busy := g.lifecycleBusy[agentID]; g.lifecycleClosed || busy {
		return false
	}
	g.lifecycleBusy[agentID] = make(chan struct{})
	g.lifecycleWG.Add(1)
	return true
}

// waitLifecycle takes the same per-agent claim as claimLifecycle, but waits for
// its current owner. Unsolicited exit teardown uses this form because dropping
// cleanup when a short-lived activation owns the claim would leak registration
// artifacts, while racing a resume would delete the resumed generation's state.
func (g *lifecycleGate) waitLifecycle(agentID string) bool {
	for {
		g.lifecycleMu.Lock()
		if g.lifecycleClosed {
			g.lifecycleMu.Unlock()
			return false
		}
		if done, busy := g.lifecycleBusy[agentID]; busy {
			g.lifecycleMu.Unlock()
			<-done
			continue
		}
		g.lifecycleBusy[agentID] = make(chan struct{})
		g.lifecycleWG.Add(1)
		g.lifecycleMu.Unlock()
		return true
	}
}

// lifecycleInFlight reports whether an exclusive lifecycle transition currently
// owns this agent. It is a hint for callers that must not block on one (the
// nudger), never a substitute for claimLifecycle.
func (g *lifecycleGate) lifecycleInFlight(agentID string) bool {
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	_, busy := g.lifecycleBusy[agentID]
	return busy
}

func (g *lifecycleGate) releaseLifecycle(agentID string) {
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	g.releaseLifecycleLocked(agentID)
}

func (g *lifecycleGate) releaseLifecycleLocked(agentID string) {
	done := g.lifecycleBusy[agentID]
	delete(g.lifecycleBusy, agentID)
	delete(g.startCheckouts, agentID)
	if done != nil {
		close(done)
	}
	g.lifecycleWG.Done()
}

// quiesce closes admission before waiting for every granted claim to leave.
func (g *lifecycleGate) quiesce(ctx context.Context) bool {
	g.lifecycleMu.Lock()
	g.lifecycleClosed = true
	g.lifecycleMu.Unlock()
	done := make(chan struct{})
	go func() {
		g.lifecycleWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// quiesceLifecycle drains the server's transitions before Registry.Shutdown
// can snapshot the running agents (INV §4/§9).
func (s *Server) quiesceLifecycle(ctx context.Context) {
	if !s.lifecycleGate.quiesce(ctx) {
		s.log.Warn("shutdown timed out waiting for lifecycle transitions")
	}
}

// holdStartCheckout records the checkout agentID's claimed start enters,
// refusing it while that checkout is being removed. A caller without a claimed
// agent id (composition tests) records nothing.
func (g *lifecycleGate) holdStartCheckout(agentID, cwd string) *runtime.APIError {
	if agentID == "" || cwd == "" {
		return nil
	}
	location := locateCheckout(cwd)
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	if g.removingCheckoutLocked(location) {
		return apiError(runtime.CodeConflict, "this checkout is being removed; start the agent again once removal finishes")
	}
	g.startCheckouts[agentID] = location
	return nil
}

// readyStartCheckout captures the actual directory after readiness, which may
// have recreated a missing checkout. The pre-readiness path claim stays in
// force until this replacement is made under the same mutex.
func (g *lifecycleGate) readyStartCheckout(agentID, cwd string) (checkoutLocation, *runtime.APIError) {
	location := locateCheckout(cwd)
	if location.identity == "" {
		return checkoutLocation{}, apiError(runtime.CodeConflict, "the checkout could not be verified after preparation; try again")
	}
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	if held, ok := g.startCheckouts[agentID]; ok {
		if !held.matches(location) || (held.identity != "" && held.identity != location.identity) {
			return checkoutLocation{}, apiError(runtime.CodeConflict, "the checkout changed during preparation; try again")
		}
	}
	if g.removingCheckoutLocked(location) {
		return checkoutLocation{}, apiError(runtime.CodeConflict, "this checkout is being removed; start the agent again once removal finishes")
	}
	if agentID != "" {
		g.startCheckouts[agentID] = location
	}
	return location, nil
}

// checkCheckoutUsers also serves the advisory detail read. A mutation calls
// it with a removal reservation so no start can enter between read and remove.
func (g *lifecycleGate) checkCheckoutUsers(store *state.Store, path, workspaceID string) *runtime.APIError {
	location := locateCheckout(path)
	g.lifecycleMu.Lock()
	inUse := g.startsInCheckoutLocked(location)
	g.lifecycleMu.Unlock()
	running, err := store.RunningCheckouts()
	if err != nil {
		return apiError(runtime.CodeInternal, err.Error())
	}
	for _, row := range running {
		owner := checkoutLocation{path: row.CheckoutPath, identity: row.CheckoutIdentity}
		if (workspaceID != "" && row.WorkspaceID == workspaceID) || owner.matches(location) ||
			(owner.identity == "" && row.Cwd != "" && locateCheckout(row.Cwd).matches(location)) {
			// Durable owners remain blockers until lifecycle settlement, including
			// terminal cleanup and orphans that the live registry cannot see.
			inUse++
			continue
		}
		if (owner.identity == "" || location.identity == "") &&
			(row.Interface == "terminal" || row.PID <= 0 ||
				runtime.ClassifyProcess(row.PID, row.Birth) != runtime.ProcessExited ||
				runtime.LeaderlessGroup(row.PID)) {
			return apiError(runtime.CodeConflict, "a running agent's checkout could not be verified; stop the agent before removing this checkout")
		}
	}
	if inUse > 0 {
		return checkoutInUse(inUse)
	}
	return nil
}

func (g *lifecycleGate) checkoutRemovalInFlight(path string) bool {
	location := locateCheckout(path)
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	return g.removingCheckoutLocked(location)
}

func (g *lifecycleGate) removingCheckoutLocked(location checkoutLocation) bool {
	for held := range g.removingCheckouts {
		if held.matches(location) {
			return true
		}
	}
	return false
}

func (g *lifecycleGate) startsInCheckoutLocked(location checkoutLocation) int {
	n := 0
	for _, held := range g.startCheckouts {
		if held.matches(location) {
			n++
		}
	}
	return n
}

// beginCheckoutRemoval refuses new starts in path until the returned release,
// unless a claimed start or another removal already entered it.
func (g *lifecycleGate) beginCheckoutRemoval(path string) (func(), *runtime.APIError) {
	location := locateCheckout(path)
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	if n := g.startsInCheckoutLocked(location); n > 0 {
		return nil, checkoutInUse(n)
	}
	if g.removingCheckoutLocked(location) {
		return nil, apiError(runtime.CodeConflict, "this checkout is already being removed")
	}
	g.removingCheckouts[location] = true
	return func() {
		g.lifecycleMu.Lock()
		delete(g.removingCheckouts, location)
		g.lifecycleMu.Unlock()
	}, nil
}

type checkoutLocation struct {
	path     string
	identity string
}

func (c checkoutLocation) matches(other checkoutLocation) bool {
	if c.identity != "" && c.identity == other.identity {
		return true
	}
	// A missing path has no inode. Retain a conservative name reservation
	// across recreation, including case aliases on case-insensitive volumes.
	return c.path != "" && other.path != "" &&
		(c.path == other.path || ((c.identity == "" || other.identity == "") && strings.EqualFold(c.path, other.path)))
}

func locateCheckout(path string) checkoutLocation {
	if path == "" {
		return checkoutLocation{}
	}
	location := checkoutLocation{path: canonicalCheckoutPath(path)}
	location.identity = runtime.CheckoutIdentity(location.path)
	return location
}

// Resolve the nearest existing ancestor when the checkout is missing.
func canonicalCheckoutPath(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if parent := filepath.Dir(path); parent != path && parent != "." {
		return filepath.Join(canonicalCheckoutPath(parent), filepath.Base(path))
	}
	return path
}

func checkoutInUse(n int) *runtime.APIError {
	return apiError(runtime.CodeConflict, fmt.Sprintf("%d agent(s) are still running in this checkout; stop them first", n))
}
