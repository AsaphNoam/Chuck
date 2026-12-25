package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
)

func permissionTimeout() time.Duration {
	if v := os.Getenv("PERMISSION_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

// onRequest handles a server→client JSON-RPC request. Only
// session/request_permission is meaningful this phase; the pause is achieved by
// withholding the response (techspec §5.1).
func (c *ChatRuntime) onRequest(as *agentState, req *IncomingRequest) {
	if as.sourcePending.Load() {
		_ = req.RespondError(-32000, "Antigravity setup is still being verified.")
		return
	}
	if req.Method == "elicitation/create" {
		c.onQuestionRequest(as, req)
		return
	}
	if req.Method != "session/request_permission" {
		_ = req.RespondError(-32601, "method not found: "+req.Method)
		return
	}

	// A child's request arrives under its own session id and resolves through
	// this same single-winner gate under its composite tool-call id (TS-04.R63).
	scope, known := as.scopeFor(sessionIDOf(req.Params))
	if !known {
		as.noteUnknownChild(sessionIDOf(req.Params))
		_ = req.Respond(cancelledOutcome())
		return
	}

	identity := permissionToolIdentity(req.Params)
	_, chuckTool := as.autoApproveTools[identity]
	if as.adapter != nil && as.adapter.Type() == antigravityBackendType {
		// Antigravity reports a flattened tool name and a display title; neither
		// proves the request came from Chuck's registered server, so its actions
		// stay on the ordinary approval path (TS-04.R117).
		chuckTool = false
	}
	autoData, autoKinds := mapPermissionRequest(req.Params, "", true)
	autoData.ToolCallID = scope.toolCallID(autoData.ToolCallID)
	_, hasAllowOnce := autoKinds["allow_once"]
	// skip_permissions auto-approves any tool. Chuck-owned actions use the
	// same recorded shape, but only when an allow-once option is available.
	if as.skipPerms || (chuckTool && hasAllowOnce) {
		c.emitIn(as, scope, EvPermissionRequest, autoData)
		optID, ok := selectOption(autoKinds, "approve")
		if chuckTool && !as.skipPerms {
			optID, ok = autoKinds["allow_once"]
		}
		if !ok {
			_ = req.Respond(cancelledOutcome())
			c.emit(as, EvError, ErrorData{Scope: "tool", Message: "no allow option offered"})
			return
		}
		c.emitIn(as, scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: autoData.ToolCallID, Decision: "auto_approve"})
		_ = req.Respond(selectedOutcome(optID))
		return
	}

	timeout := permissionTimeout()
	expiresAt := ""
	if timeout > 0 {
		expiresAt = time.Now().UTC().Add(timeout).Format(time.RFC3339)
	}
	data, byKind := mapPermissionRequest(req.Params, expiresAt, false)
	data.ToolCallID = scope.toolCallID(data.ToolCallID)

	p := &pendingPerm{req: req, name: data.Name, optByKind: byKind, scope: scope, published: make(chan struct{}),
		detail: "Permission: " + data.Name, trace: permissionTracePrefix + data.Name}
	toolCallID := data.ToolCallID
	if timeout > 0 {
		p.timer = time.AfterFunc(timeout, func() { c.onPermissionTimeout(as, toolCallID) })
	}

	as.mu.Lock()
	as.addPendingLocked(toolCallID, p)
	as.mu.Unlock()

	// waiting_input while withheld (techspec §4.4). A settler that claims the
	// request in this gap waits on published, so the request and its waiting
	// status precede any resolution (INV §5).
	c.updatePermissionStatus(as, p.detail, p.trace)
	c.emitIn(as, scope, EvPermissionRequest, data)
	close(p.published)
	// NB: no req.Respond here — withholding the response IS the pause.
}

// Permission relays an approve/deny decision for a pending request (techspec §5).
func (c *ChatRuntime) Permission(ctx context.Context, agentID, toolCallID, decision string) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}

	p, err := c.takePending(as, toolCallID)
	if err != nil {
		return err
	}
	p.awaitPublished()

	optID, ok := selectOption(p.optByKind, decision)
	if !ok {
		// Either an invalid decision or the adapter offered no usable option.
		if decision != "approve" && decision != "deny" {
			c.restorePending(as, toolCallID, p)
			return ErrInvalidDecision
		}
		// Settle the exact request once as cancelled, recorded like any other
		// resolution, so no actionable card survives it (FS-03.R9, INV §8).
		c.markResolved(as, toolCallID)
		c.restoreAfterPermission(as, "thinking", "PermissionResolved")
		c.emitIn(as, p.scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: toolCallID, Decision: "cancelled"})
		c.emit(as, EvError, ErrorData{Scope: "tool", Message: "adapter offered no usable permission option"})
		p.resolve("cancelled", "")
		return nil
	}

	c.markResolved(as, toolCallID)
	// Write the resolved-but-active state before releasing the ACP peer. A peer
	// may finish session/prompt as soon as it receives this response; writing busy
	// afterwards could then overwrite the prompt goroutine's final idle status.
	c.restoreAfterPermission(as, "thinking", "PermissionResolved")
	resolved := PermissionResolvedData{ToolCallID: toolCallID, Decision: decision}
	if p.host != nil {
		// The host waiter acts on this decision, so it is released only after the
		// decision is durably recorded; an unrecorded decision ends the request
		// without effect (TS-02.R49, INV §15).
		if _, ok := c.emitChecked(as, p.scope, EvPermissionResolved, resolved, true); !ok {
			c.emitIn(as, p.scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: toolCallID, Decision: "cancelled"})
			p.resolve("cancelled", "")
			return ErrPermissionNotRecorded
		}
		if decision == "approve" {
			// Hold the approval where requester cancellation can still void it
			// until the stop is admitted (TS-04.R95).
			p.host.approved(as)
		}
		p.resolve("selected", optID)
		return nil
	}
	c.emitIn(as, p.scope, EvPermissionResolved, resolved)
	p.resolve("selected", optID)
	return nil
}

// onPermissionTimeout auto-denies a request that was never decided (techspec §5.4).
func (c *ChatRuntime) onPermissionTimeout(as *agentState, toolCallID string) {
	p, err := c.takePending(as, toolCallID)
	if err != nil {
		return
	}
	p.awaitPublished()
	optID, found := selectOption(p.optByKind, "deny")
	c.markResolved(as, toolCallID)
	// As with a user decision, write busy before answering the peer so a fast
	// prompt completion is the final owner of the idle transition.
	c.restoreAfterPermission(as, "thinking", "PermissionResolved")
	c.emitIn(as, p.scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: toolCallID, Decision: "timeout"})
	c.emit(as, EvError, ErrorData{Scope: "tool", Message: "permission timed out"})
	if p.host != nil {
		p.host.settle(HostTimeout)
		return
	}
	if found {
		p.resolve("selected", optID)
	} else {
		p.resolve("cancelled", "")
	}
}

// Cancel interrupts the in-progress turn. Any pending permission is first
// resolved as cancelled (freeing the agent), then an ACP session/cancel
// notification is sent (techspec §8.4). When idle it is a no-op and reports
// false. If the turn was active it also arms a grace-then-SIGINT escalation so a
// peer that ignores session/cancel does not stay busy until a hard Stop.
func (c *ChatRuntime) Cancel(ctx context.Context, agentID string) (bool, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return false, err
	}
	return c.cancel(as, "", "")
}

// CancelGuarded interrupts only the expected launch generation and active turn.
// It is the task-cleanup path: a stale task must leave a resumed generation or
// later human turn untouched. The captured turn is rechecked under the turn
// lock before the ACP cancel notification.
func (c *ChatRuntime) CancelGuarded(ctx context.Context, agentID, expectedGeneration, expectedTurn string) (bool, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return false, err
	}
	return c.cancel(as, expectedGeneration, expectedTurn)
}

func (c *ChatRuntime) cancel(as *agentState, expectedGeneration, expectedTurn string) (bool, error) {
	as.cancelMu.Lock()
	defer as.cancelMu.Unlock()
	guarded := expectedGeneration != "" || expectedTurn != ""

	as.mu.Lock()
	if guarded && (as.generation != expectedGeneration || !as.turn.turnActive || expectedTurn != fmt.Sprintf("t_%012d", as.turn.turnSeq)) {
		as.mu.Unlock()
		return false, nil
	}
	ids := as.pendingIDsLocked(nil)
	as.voidHostApprovalsLocked()
	active := as.turn.turnActive && as.turn.promptSettlement == nil
	armedTurn := as.turn.turnSeq
	cancelled := active || len(ids) > 0
	if active {
		as.turn.cancelledTurnSeq = armedTurn
	}
	as.mu.Unlock()

	for _, id := range ids {
		c.cancelPending(as, id)
	}
	cancelled = c.closeAsyncQuestions(as, QuestionCancelled, "", true) || cancelled
	// A cooperative peer can finish immediately on session/cancel. Record and
	// answer permissions first, then recheck the captured turn under its lock so
	// a successor cannot receive the old turn's cancellation.
	if active {
		c.escalateCancel(as, armedTurn)
	}
	as.mu.Lock()
	send := active && as.turn.turnActive && as.turn.turnSeq == armedTurn && !as.stopping && !as.stopped
	as.mu.Unlock()
	if send {
		_ = as.transport.Notify("session/cancel", map[string]any{"sessionId": as.sessionID})
	}
	return cancelled, nil
}

// escalateCancel sends SIGINT to the agent's process group if the turn is still
// active after the cancel grace window — a fallback for an ACP peer that ignores
// session/cancel (techspec §8.4). It stops short of a hard kill (SIGTERM/SIGKILL);
// that remains Stop's job. A non-positive grace disables escalation.
//
// armedTurn is the turn generation captured when the escalation was armed. At fire
// time we SIGINT only if that generation is STILL the current turn — a peer that
// honored the cancel quickly (turn ends) followed by a fresh re-prompt increments
// turnSeq, so this stale escalation is a no-op against the healthy next turn rather
// than interrupting it (review Finding 11).
func (c *ChatRuntime) escalateCancel(as *agentState, armedTurn int64) {
	grace := c.cancelGrace
	if grace <= 0 {
		return
	}
	go func() {
		select {
		case <-as.ctx.Done():
			return
		case <-time.After(grace):
		}
		as.mu.Lock()
		// Only escalate if the SAME turn we armed against is still active. A new
		// turn (re-prompt) bumped turnSeq, making this escalation stale.
		stillBusy := as.turn.turnActive && as.turn.promptSettlement == nil && !as.stopped && as.turn.turnSeq == armedTurn
		pgid := as.pgid
		hasProc := as.cmd != nil && as.cmd.Process != nil
		if stillBusy && hasProc && pgid > 0 {
			if err := syscall.Kill(-pgid, syscall.SIGINT); err == nil {
				as.turn.cancelEscalated = true
			}
		}
		as.mu.Unlock()
	}()
}

// resolvePending answers a withheld permission request as cancelled and removes
// it. Like the approve/deny and timeout paths, it emits and persists a
// permission_resolved (decision "cancelled") before releasing the ACP peer, so
// the live UI and the durable transcript both learn the prompt is dead and render
// a resolved chip instead of leaving Approve/Deny actionable forever (FS-03.R9,
// R14–R16). Returns false if no such pending request remains.
func (c *ChatRuntime) resolvePending(as *agentState, toolCallID, outcome, optionID string) bool {
	p, err := c.takePending(as, toolCallID)
	if err != nil {
		return false
	}
	p.awaitPublished()
	c.markResolved(as, toolCallID)
	c.restoreAfterPermission(as, "thinking", "PermissionResolved")
	c.emitIn(as, p.scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: toolCallID, Decision: "cancelled"})
	p.resolve(outcome, optionID)
	return true
}

// cancelPending resolves one held entry as cancelled by its kind: a question
// answers {action:"cancel"}, a permission the cancelled outcome (TS-04.R118).
func (c *ChatRuntime) cancelPending(as *agentState, id string) {
	as.mu.Lock()
	p, ok := as.turn.pending[id]
	as.mu.Unlock()
	if !ok {
		return
	}
	if p.question != nil {
		_ = c.resolveQuestion(as, id, questionResolution{outcome: QuestionCancelled})
		return
	}
	c.resolvePending(as, id, "cancelled", "")
}

func (c *ChatRuntime) takePending(as *agentState, toolCallID string) (*pendingPerm, error) {
	return c.takePendingKind(as, toolCallID, false)
}

// takePendingKind claims an entry only of the requested kind. An id of the
// other kind is refused without being claimed (TS-04.R118).
func (c *ChatRuntime) takePendingKind(as *agentState, id string, question bool) (*pendingPerm, error) {
	notPending, alreadyResolved := ErrNoPendingPermission, ErrPermissionAlreadyResolved
	if question {
		notPending, alreadyResolved = ErrNoPendingQuestion, ErrQuestionAlreadyResolved
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	p, ok := as.turn.pending[id]
	if ok {
		if (p.question != nil) != question {
			return nil, notPending
		}
		delete(as.turn.pending, id)
		return p, nil
	}
	if _, resolved := as.turn.resolved[id]; resolved {
		return nil, alreadyResolved
	}
	return nil, notPending
}

// addPendingLocked registers a held request with the next arrival sequence.
func (as *agentState) addPendingLocked(id string, p *pendingPerm) {
	as.turn.pendingSeq++
	p.seq = as.turn.pendingSeq
	as.turn.pending[id] = p
	as.markTurnAnsweredLocked()
}

// pendingIDsLocked lists held entries; question filters by kind when non-nil.
func (as *agentState) pendingIDsLocked(question *bool) []string {
	ids := make([]string, 0, len(as.turn.pending))
	for id, p := range as.turn.pending {
		if question == nil || (p.question != nil) == *question {
			ids = append(ids, id)
		}
	}
	return ids
}

func (as *agentState) pendingIDs(question bool) []string {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.pendingIDsLocked(&question)
}

// latestPendingLocked is the newest held entry, whose waiting status a
// resolution of another entry restores.
func (as *agentState) latestPendingLocked() *pendingPerm {
	var latest *pendingPerm
	for _, p := range as.turn.pending {
		if latest == nil || p.seq > latest.seq {
			latest = p
		}
	}
	return latest
}

func (c *ChatRuntime) restorePending(as *agentState, toolCallID string, p *pendingPerm) {
	as.mu.Lock()
	defer as.mu.Unlock()
	if _, exists := as.turn.pending[toolCallID]; exists {
		return
	}
	as.turn.pending[toolCallID] = p // keeps its original seq
}

func (c *ChatRuntime) markResolved(as *agentState, toolCallID string) {
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.turn.resolved == nil {
		as.turn.resolved = map[string]struct{}{}
	}
	as.turn.resolved[toolCallID] = struct{}{}
}

func (p *pendingPerm) resolve(outcome, optionID string) {
	if p.timer != nil {
		p.timer.Stop()
	}
	if p.host != nil {
		p.host.settle(hostDecision(outcome, optionID))
		return
	}
	if outcome == "selected" {
		_ = p.req.Respond(selectedOutcome(optionID))
		return
	}
	_ = p.req.Respond(cancelledOutcome())
}

func selectedOutcome(optionID string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optionID}})
	return b
}

func cancelledOutcome() json.RawMessage {
	b, _ := json.Marshal(map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
	return b
}

// StopAll stops every live agent. The server calls this on shutdown so no
// orphaned CLI process groups survive (techspec §8.5). Even if an individual
// Stop fails, wait for its journal close (bounded by ctx) so the next start
// does not report a false history gap.
func (c *ChatRuntime) StopAll(ctx context.Context) {
	c.mu.Lock()
	ids := make([]string, 0, len(c.agents))
	closed := make([]chan struct{}, 0, len(c.agents))
	for id, as := range c.agents {
		ids = append(ids, id)
		if as.persistenceDone != nil {
			closed = append(closed, as.persistenceDone)
		}
	}
	c.mu.Unlock()
	StopAgents(ctx, ids, c.Stop)
	for _, done := range closed {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

// StopAgents starts every owned stop before waiting for any one grace period.
func StopAgents(ctx context.Context, ids []string, stop func(context.Context, string) error) {
	var done sync.WaitGroup
	for _, id := range ids {
		done.Go(func() { _ = stop(ctx, id) })
	}
	done.Wait()
}
