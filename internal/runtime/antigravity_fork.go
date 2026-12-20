package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/state"
)

const AntigravityForkPending = "An earlier Antigravity fork still needs cleanup. Chuck could not confirm whether a child was created."

// AntigravityForkPlan binds the selected complete boundary to the current
// source head. The provider checks the head when it executes the fork.
type AntigravityForkPlan struct {
	Binding        string
	Generation     string
	Revision       int64
	Head, Boundary CompleteHistoryBoundary
	Historical     bool
	Recheck        func() bool
	Publish        func(context.Context, func() error) error
}

func (p AntigravityForkPlan) allowed(routes *state.AntigravityHistoryRoutes) bool {
	return routes != nil && routes.Binding == p.Binding && p.Binding != "" &&
		(p.Historical && routes.HistoricalFork || !p.Historical && routes.HeadFork)
}

func (c *ChatRuntime) openAntigravityFork(ctx context.Context, as *agentState, spec LaunchSpec) (string, json.RawMessage, error) {
	fork, plan := spec.Fork, spec.Fork.Antigravity
	if plan == nil || plan.Recheck == nil || plan.Publish == nil || !plan.allowed(as.capabilities().AntigravityHistory) || !plan.Recheck() ||
		(!plan.Historical && !plan.Head.Valid(fork.SourceSessionID)) || !plan.Boundary.Valid(fork.SourceSessionID) ||
		plan.Historical != (fork.CursorID != "") {
		return "", nil, ErrForkUnavailable
	}
	old, err := c.store.ReadAntigravityFork(fork.SourceAgentID)
	if err == nil {
		if old.Binding != plan.Binding || StopRecordedProcess(old.PID, old.ProcessBirth, StopGrace) != nil ||
			!c.reconcileAntigravityFork(as, old) {
			return "", nil, &ForkRefusal{Reason: AntigravityForkPending}
		}
	} else if !errors.Is(err, state.ErrNotFound) {
		return "", nil, err
	}
	attempt := state.AntigravityForkAttempt{
		SourceAgent: fork.SourceAgentID, SourceSession: fork.SourceSessionID, SourceGeneration: plan.Generation,
		SourceRevision: plan.Revision, SourceSeq: fork.SourceSeq, Binding: plan.Binding, Attempt: spec.Generation,
		CandidateAgent: as.agentID, PID: as.pgid, ProcessBirth: ProcessBirth(as.pgid),
	}
	if err := c.store.BeginAntigravityFork(attempt); err != nil {
		return "", nil, err
	}
	params := sessionLoadParams(spec, fork.SourceSessionID)
	proofRequest := map[string]any{"version": 1, "attemptId": attempt.Attempt, "expectedBoundary": plan.Boundary}
	params["_meta"].(map[string]any)["chuckHistory"] = proofRequest
	if plan.Historical {
		params["cursorId"] = fork.CursorID
	} else {
		proofRequest["expectedHead"] = plan.Head
	}
	call := func(method string, params map[string]any) (json.RawMessage, error) {
		as.mu.Lock()
		as.loadReplay = true
		as.mu.Unlock()
		reply, err := c.startupCall(ctx, as.transport, method, params)
		as.mu.Lock()
		as.loadReplay = false
		as.replayMsg.reset()
		as.mu.Unlock()
		return reply, err
	}
	fail := func(reason string) (string, json.RawMessage, error) {
		if !c.reconcileAntigravityFork(as, attempt) {
			reason = AntigravityForkPending
		}
		slog.Warn("Antigravity fork aborted", "agent", fork.SourceAgentID, "attempt", attempt.Attempt, "reason", reason)
		return "", nil, &ForkRefusal{Reason: reason}
	}
	if !plan.allowed(as.capabilities().AntigravityHistory) || !plan.Recheck() || ctx.Err() != nil {
		_ = c.store.ClearAntigravityFork(attempt.Attempt)
		return "", nil, ErrForkUnavailable
	}
	res, err := call("session/fork", params)
	if err != nil {
		return fail(ForkReasonProofFailed)
	}
	receipt := readHistoryReceipt(res)
	child := historySessionID(res)
	if !as.ownsAntigravityChild(attempt, receipt, child) || c.store.RecordAntigravityChild(attempt.Attempt, child) != nil {
		return fail(ForkReasonProofFailed)
	}
	load, err := call("session/load", sessionLoadParams(spec, child))
	if err != nil {
		return fail(ForkReasonProofFailed)
	}
	proof := readHistoryReceipt(load)
	expected := plan.Boundary
	expected.Session = child
	if historySessionID(load) != child || proof.Scope != as.historyQualification.Scope || proof.Source != attempt.SourceSession ||
		proof.Attempt != attempt.Attempt || proof.Boundary != expected || !proof.Registered {
		return fail(ForkReasonProofFailed)
	}
	return child, load, nil
}

func historySessionID(raw json.RawMessage) string {
	var body struct {
		Session string `json:"sessionId"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	return body.Session
}

func (as *agentState) ownsAntigravityChild(a state.AntigravityForkAttempt, r antigravityHistoryReceipt, session string) bool {
	return r.Scope == as.historyQualification.Scope && r.Attempt == a.Attempt && r.Source == a.SourceSession &&
		r.Allocated && session != a.SourceSession && session != "" && len(session) <= state.MaxCursorBytes
}

func (c *ChatRuntime) reconcileAntigravityFork(as *agentState, a state.AntigravityForkAttempt) bool {
	ctx, cancel := context.WithTimeout(context.Background(), forkDeleteTimeout)
	defer cancel()
	params := map[string]any{"sourceSessionId": a.SourceSession, "attemptId": a.Attempt}
	raw, err := as.transport.Call(ctx, "_chuck/historyForkLookup", params)
	receipt := readHistoryReceipt(raw)
	if err != nil || receipt.Scope != as.historyQualification.Scope || receipt.Source != a.SourceSession || receipt.Attempt != a.Attempt {
		return false
	}
	if !receipt.NoEffect {
		child := historySessionID(raw)
		if !as.ownsAntigravityChild(a, receipt, child) || c.store.RecordAntigravityChild(a.Attempt, child) != nil {
			return false
		}
		params["sessionId"] = child
		raw, err = as.transport.Call(ctx, "session/delete", params)
		receipt = readHistoryReceipt(raw)
		if err != nil || !receipt.NoEffect || receipt.Scope != as.historyQualification.Scope ||
			receipt.Attempt != a.Attempt || receipt.Source != a.SourceSession {
			return false
		}
	}
	// Retain the ledger until the private transcript and attachments are gone.
	// Offline reindex must never mistake an interrupted candidate for a child.
	return c.removePrivateFork(a.CandidateAgent) && c.store.ClearAntigravityFork(a.Attempt) == nil
}

type antigravityForkIndexer interface {
	PublishAntigravityFork(home, attempt string, agent state.Agent, running state.RunningEntry, status state.Status) error
	RemovePrivateAntigravityFork(home, id string) error
}

var errAntigravityPublicationUnknown = errors.New("runtime: could not determine whether the Antigravity fork published")

func (c *ChatRuntime) publishAntigravityFork(ctx context.Context, as *agentState, spec LaunchSpec, r state.RunningEntry, st state.Status) error {
	c.mu.Lock()
	home, ix := c.transcriptHome, c.indexer
	c.mu.Unlock()
	publisher, ok := ix.(antigravityForkIndexer)
	if !ok {
		return errors.New("runtime: Antigravity fork persistence is unavailable")
	}
	plan := spec.Fork.Antigravity
	if ctx.Err() != nil || !plan.Recheck() {
		return ErrForkUnavailable
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.stopping || as.stopped || !plan.allowed(as.caps.AntigravityHistory) || ctx.Err() != nil {
		return ErrForkUnavailable
	}
	return plan.Publish(ctx, func() error {
		err := publisher.PublishAntigravityFork(home, spec.Generation, spec.Agent, r, st)
		if err == nil {
			return nil
		}
		// An uncertain commit must never authorize deleting a published child.
		if _, readErr := c.store.ReadAgent(as.agentID); readErr == nil {
			return nil
		} else if !errors.Is(readErr, state.ErrNotFound) {
			return errAntigravityPublicationUnknown
		}
		return err
	})
}

func (c *ChatRuntime) abortAntigravityFork(as *agentState, spec LaunchSpec) {
	attempt, err := c.store.ReadAntigravityFork(spec.Fork.SourceAgentID)
	if err == nil && attempt.Attempt == spec.Generation && !c.reconcileAntigravityFork(as, attempt) {
		slog.Warn("Antigravity fork cleanup pending", "agent", attempt.SourceAgent, "attempt", attempt.Attempt)
	}
}

func (c *ChatRuntime) removePrivateFork(id string) bool {
	c.mu.Lock()
	home, ix := c.transcriptHome, c.indexer
	c.mu.Unlock()
	if publisher, ok := ix.(antigravityForkIndexer); ok {
		if err := publisher.RemovePrivateAntigravityFork(home, id); err != nil {
			slog.Warn("remove private Antigravity fork", "agent", id, "err", err)
			return false
		}
		return true
	}
	return false
}
