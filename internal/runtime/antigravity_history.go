package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os/exec"

	"github.com/AsaphNoam/Chuck/internal/state"
)

type AntigravityFirstEdit struct {
	Binding         string
	OriginalSession string
	RequestID       string
}

func (e AntigravityFirstEdit) allowed(routes *state.AntigravityHistoryRoutes) bool {
	return routes != nil && e.Binding != "" && routes.Binding == e.Binding && routes.FirstEdit
}

func (c *ChatRuntime) DecideAntigravityFirstEdit(id, session string, edit AntigravityFirstEdit, decide func() error) error {
	as, err := c.lookup(id)
	if err != nil {
		return err
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.stopped || as.stopping || as.staged == nil || as.sessionID != session ||
		as.staged.freshEdit == nil || *as.staged.freshEdit != edit || !edit.allowed(as.caps.AntigravityHistory) {
		return errors.New(state.AntigravityFirstEditUnavailable)
	}
	err = decide()
	if err == nil {
		as.staged.freshEdit = nil // the committed Edit now owns this session
		caps := as.caps
		as.staged.meta.RuntimeCapabilities = &caps
	}
	return err
}

func (c *ChatRuntime) DiscardAntigravityFirstEdit(id string) {
	as, err := c.lookup(id)
	if err != nil {
		return
	}
	as.mu.Lock()
	var requestID string
	if as.staged != nil && as.staged.freshEdit != nil {
		requestID = as.staged.freshEdit.RequestID
	}
	as.mu.Unlock()
	if requestID != "" {
		rec, err := c.store.ReadEdit(id, requestID)
		if err == nil && rec.Phase == state.EditPreparing {
			c.discardFreshEdit(as, rec)
		}
	}
}

type freshEditCandidate struct {
	Session, Attempt, Binding string
	PID                       int
	Birth                     state.ProcessProof
}

func (c *ChatRuntime) recordFreshEdit(as *agentState, edit AntigravityFirstEdit, session string, birth state.ProcessProof) (state.EditTransition, error) {
	candidate := freshEditCandidate{Session: session, Attempt: as.generation, Binding: edit.Binding, PID: as.pgid, Birth: birth}
	raw, err := json.Marshal(candidate)
	if err != nil {
		return state.EditTransition{}, err
	}
	rec := state.EditTransition{AgentID: as.agentID, RequestID: edit.RequestID, OldSession: edit.OriginalSession, FreshCandidate: string(raw)}
	err = c.store.RecordFreshEditCandidate(rec.AgentID, rec.RequestID, rec.OldSession, rec.FreshCandidate)
	if err != nil {
		// Allocation was proved on this transport even if the owner write
		// failed; try disposal before dropping the only surviving reference.
		if err := c.deleteFreshEdit(as, candidate); err != nil {
			slog.Warn("dispose unrecorded Antigravity Edit candidate", "agent", rec.AgentID, "request_id", rec.RequestID, "attempt", candidate.Attempt)
		}
	}
	return rec, err
}

func (c *ChatRuntime) freshEditProof(rec state.EditTransition) (freshEditCandidate, error) {
	var proof freshEditCandidate
	if json.Unmarshal([]byte(rec.FreshCandidate), &proof) != nil || proof.PID <= 0 ||
		rec.OldSession == "" || proof.Session == rec.OldSession || proof.Session == "" ||
		len(proof.Session) > state.MaxCursorBytes || proof.Attempt == "" || len(proof.Attempt) > 128 ||
		proof.Binding == "" || len(proof.Binding) > 128 || !c.store.NativeSessionUnused(proof.Session) {
		return proof, errors.New("could not verify the private Antigravity Edit candidate")
	}
	return proof, nil
}

func (c *ChatRuntime) discardFreshEdit(as *agentState, rec state.EditTransition) {
	proof, err := c.freshEditProof(rec)
	if err == nil && proof.Attempt == as.generation {
		err = c.finishFreshEditCleanup(as, rec, proof)
	}
	if err != nil {
		slog.Warn("Antigravity Edit candidate cleanup pending", "agent", rec.AgentID, "request_id", rec.RequestID, "attempt", as.generation)
	}
}

// RecoverAntigravityFirstEdit runs a cleanup-only peer. It registers no
// tools, opens no native conversation and refuses all peer requests.
func (c *ChatRuntime) RecoverAntigravityFirstEdit(spec LaunchSpec, rec state.EditTransition) error {
	proof, err := c.freshEditProof(rec)
	if err != nil {
		return err
	}
	if err := StopRecordedProcess(proof.PID, proof.Birth, StopGrace); err != nil {
		return err
	}
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return err
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return err
	}
	if c.qualifyAntigravityHistory(spec, cmd).Routes.Binding != proof.Binding {
		return errors.New("Antigravity Edit cleanup binding changed")
	}
	as, err := startIsolatedCommand(cmd, ad, func() error { return c.startCmd(cmd, &spec) },
		nil, func(req *IncomingRequest) {
			_ = req.RespondError(-32601, "Antigravity Edit cleanup has no client tools")
		})
	if err != nil {
		return err
	}
	defer as.shutdown()
	as.historyQualification = spec.historyQualification
	ctx, cancel := context.WithTimeout(context.Background(), forkDeleteTimeout)
	defer cancel()
	init, err := as.transport.Call(ctx, "initialize", map[string]any{"protocolVersion": 1})
	if err != nil {
		return errors.New("could not initialize Antigravity Edit cleanup")
	}
	caps, _ := as.historyCapabilities(init)
	if checkACPVersion(init) != nil || caps.AntigravityHistory == nil || caps.AntigravityHistory.Binding != proof.Binding {
		return errors.New("Antigravity Edit cleanup peer did not confirm the binding")
	}
	return c.finishFreshEditCleanup(as, rec, proof)
}

func (c *ChatRuntime) finishFreshEditCleanup(as *agentState, rec state.EditTransition, proof freshEditCandidate) error {
	if err := c.deleteFreshEdit(as, proof); err != nil {
		return err
	}
	return c.store.ClearFreshEditCandidate(rec.AgentID, rec.RequestID, rec.FreshCandidate)
}

func (c *ChatRuntime) deleteFreshEdit(as *agentState, proof freshEditCandidate) error {
	if as.historyQualification.Routes.Binding != proof.Binding {
		return errors.New("Antigravity Edit cleanup binding changed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), forkDeleteTimeout)
	defer cancel()
	raw, err := as.transport.Call(ctx, "session/delete", map[string]any{"sessionId": proof.Session, "freshEditId": proof.Attempt})
	receipt := readHistoryReceipt(raw)
	if err != nil || !receipt.NoEffect || receipt.Attempt != proof.Attempt || receipt.Scope != as.historyQualification.Scope || receipt.Source != "" {
		return errors.New("Antigravity did not confirm disposal of the Edit candidate")
	}
	return nil
}

// AntigravityHistoryQualification binds one executable, ACP interface and
// auth scope to independently qualified operations. Only tests install a
// qualifier until the separate packaged receipts in FS-09.A62 exist.
type AntigravityHistoryQualification struct {
	Routes   state.AntigravityHistoryRoutes
	Scope    string
	ReadBack bool
}

func (c *ChatRuntime) SetAntigravityHistoryQualifier(fn func(path string, args, env []string) AntigravityHistoryQualification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.antigravityHistoryQualifier = fn
}

func (c *ChatRuntime) qualifyAntigravityHistory(spec LaunchSpec, cmd *exec.Cmd) AntigravityHistoryQualification {
	if spec.BackendType == antigravityBackendType {
		c.mu.Lock()
		qualify := c.antigravityHistoryQualifier
		c.mu.Unlock()
		if qualify != nil {
			q := qualify(cmd.Path, cmd.Args[1:], cmd.Env)
			if q.Routes.Binding != "" && len(q.Routes.Binding) <= 128 && q.Scope != "" && len(q.Scope) <= 128 {
				// Binding is opaque outside this boundary. Include the qualified
				// account so a profile ID cannot authorize a different scope.
				identity, _ := json.Marshal([]string{q.Routes.Binding, q.Scope})
				key := sha256.Sum256(identity)
				q.Routes.Binding = hex.EncodeToString(key[:])
				return q
			}
		}
	}
	return AntigravityHistoryQualification{}
}

// AntigravityHistorySelection checks a stopped snapshot against the current
// Resume selection without starting a process or registering tools.
func (c *ChatRuntime) AntigravityHistorySelection(spec LaunchSpec) state.AntigravityHistoryRoutes {
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return state.AntigravityHistoryRoutes{}
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return state.AntigravityHistoryRoutes{}
	}
	return c.qualifyAntigravityHistory(spec, cmd).Routes
}

// LiveAntigravityHistory reports only the named live native session. A
// runtime that exited or changed session cannot lend authority to a snapshot.
func (c *ChatRuntime) LiveAntigravityHistory(id, session, generation string) (*state.AntigravityHistoryRoutes, bool) {
	as, err := c.lookup(id)
	if err != nil {
		return nil, false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.stopping || as.stopped || as.sessionID != session || as.generation != generation {
		return nil, false
	}
	return as.caps.AntigravityHistory, as.caps.AntigravityHistory != nil
}

func (as *agentState) historyCapabilities(raw json.RawMessage) (SessionCapabilities, bool) {
	caps := negotiateCapabilities(raw, offered)
	if as.adapter.Type() != antigravityBackendType {
		return caps, false
	}
	caps.AntigravityHistory = &state.AntigravityHistoryRoutes{}
	var init struct {
		AgentCapabilities struct {
			Load bool `json:"loadSession"`
		} `json:"agentCapabilities"`
		Meta struct {
			History struct {
				Version  int    `json:"version"`
				Scope    string `json:"scope"`
				Head     bool   `json:"head"`
				Cursor   bool   `json:"cursor"`
				Fresh    bool   `json:"fresh"`
				ReadBack bool   `json:"readBack"`
			} `json:"chuckHistory"`
		} `json:"_meta"`
	}
	q := as.historyQualification
	if q.Routes.Binding == "" || q.Scope == "" || json.Unmarshal(raw, &init) != nil {
		return caps, false
	}
	ad := init.Meta.History
	if ad.Version != 1 || ad.Scope != q.Scope {
		return caps, false
	}
	appendSetup := antigravityAppendSupported(raw)
	load := q.ReadBack && ad.ReadBack && init.AgentCapabilities.Load
	caps.AntigravityHistory = &state.AntigravityHistoryRoutes{
		Binding:        q.Routes.Binding,
		HeadFork:       caps.CanFork() && q.Routes.HeadFork && ad.Head && init.AgentCapabilities.Load && appendSetup,
		HistoricalFork: caps.CanFork() && q.Routes.HistoricalFork && ad.Cursor && init.AgentCapabilities.Load && appendSetup,
		FirstEdit:      caps.CanFork() && q.Routes.FirstEdit && ad.Fresh && appendSetup,
		LaterEdit:      caps.CanFork() && q.Routes.LaterEdit && caps.SessionRewind && load,
	}
	return caps, load
}

// CompleteHistoryBoundary is the bounded, versioned provider attestation of
// the whole ordered native prefix, including the root's trailing tool effects.
// Prefix and Root are stable native identities, never reply fingerprints.
type CompleteHistoryBoundary struct {
	Version  int    `json:"version"`
	Session  string `json:"sessionId"`
	Root     string `json:"root"`
	Prefix   string `json:"prefix"`
	Complete bool   `json:"complete"`
}

// AntigravityRewind matches the same native session on both sides of the
// intended cut. The transition retains the two positive proofs across restart.
type AntigravityRewind struct {
	Binding string                  `json:"binding"`
	Uncut   CompleteHistoryBoundary `json:"uncut"`
	Cut     CompleteHistoryBoundary `json:"cut"`
}

func (r AntigravityRewind) Valid(session string) bool {
	return r.Binding != "" && len(r.Binding) <= state.MaxCursorBytes && r.Uncut.Valid(session) &&
		r.Cut.Valid(session) && r.Cut.Prefix != r.Uncut.Prefix && r.Cut.Root != r.Uncut.Root
}

func (c *ChatRuntime) AntigravityRewindReadBack(id, session string, evidence AntigravityRewind) (uncut, cut bool) {
	as, err := c.lookup(id)
	if err != nil || !evidence.Valid(session) {
		return false, false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	routes, observed := as.caps.AntigravityHistory, as.historyReplay
	if as.stopped || as.stopping || as.sessionID != session || as.historyResumeSession != session ||
		!as.historyReadBack || routes == nil || routes.Binding != evidence.Binding || observed == nil {
		return false, false
	}
	return *observed == evidence.Uncut, *observed == evidence.Cut
}

func (b CompleteHistoryBoundary) Valid(session string) bool {
	return b.Version == 1 && b.Complete && session != "" && b.Session == session && len(session) <= state.MaxCursorBytes &&
		b.Root != "" && len(b.Root) <= state.MaxCursorBytes && b.Prefix != "" && len(b.Prefix) <= state.MaxCursorBytes
}

type antigravityHistoryReceipt struct {
	Scope      string                  `json:"scope"`
	Boundary   CompleteHistoryBoundary `json:"boundary"`
	Source     string                  `json:"sourceSessionId"`
	Attempt    string                  `json:"attemptId"`
	Allocated  bool                    `json:"allocated"`
	Registered bool                    `json:"registered"`
	NoEffect   bool                    `json:"noEffect"`
}

func (r antigravityHistoryReceipt) matches(scope, attempt, source string) bool {
	return r.Scope == scope && r.Attempt == attempt && r.Source == source
}

func (r antigravityHistoryReceipt) provesFreshEdit(scope, attempt, candidate, original string) bool {
	return r.matches(scope, attempt, "") && r.Allocated &&
		candidate != "" && candidate != original && len(candidate) <= state.MaxCursorBytes
}

func (r antigravityHistoryReceipt) provesForkLoad(scope string, attempt state.AntigravityForkAttempt, candidate string, boundary CompleteHistoryBoundary) bool {
	boundary.Session = candidate
	return r.matches(scope, attempt.Attempt, attempt.SourceSession) && r.Boundary == boundary && r.Registered
}

func readHistoryReceipt(raw json.RawMessage) antigravityHistoryReceipt {
	var body struct {
		Meta struct {
			History antigravityHistoryReceipt `json:"chuckHistory"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return antigravityHistoryReceipt{}
	}
	return body.Meta.History
}

func (as *agentState) historyTurnBoundary(raw json.RawMessage) *CompleteHistoryBoundary {
	routes := as.caps.AntigravityHistory
	if routes == nil || routes.Binding == "" {
		return nil
	}
	receipt := readHistoryReceipt(raw)
	if receipt.Scope == as.historyQualification.Scope && receipt.Boundary.Valid(as.sessionID) {
		return &receipt.Boundary
	}
	return nil
}

func (as *agentState) setHistoryCapabilities(raw json.RawMessage) {
	caps, load := as.historyCapabilities(raw)
	as.mu.Lock()
	as.caps, as.historyReadBack = caps, load
	if as.adapter.Type() == antigravityBackendType {
		as.applyAntigravityChatOffer(raw, caps)
	}
	if !load {
		as.historyReplay = nil
	}
	as.mu.Unlock()
}

func (as *agentState) replaceAntigravityHistoryOffer(raw json.RawMessage) {
	caps, load := as.historyCapabilities(raw)
	as.mu.Lock()
	defer as.mu.Unlock()
	as.caps.AntigravityHistory = caps.AntigravityHistory
	as.caps.Fork, as.caps.CompleteTurnFork, as.caps.SessionRewind = caps.Fork, caps.CompleteTurnFork, caps.SessionRewind
	as.historyReadBack = load
	if !load {
		as.historyReplay = nil
	}
}

func (c *ChatRuntime) persistHistoryCapabilities(as *agentState) {
	as.mu.Lock()
	caps, session, staged, steering := as.caps, as.sessionID, as.staged != nil, as.steering
	as.mu.Unlock()
	if session == "" || staged {
		return
	}
	if err := c.store.ReplaceRuntimeCapabilities(as.agentID, as.generation, session, caps, steering); err != nil {
		slog.Warn("publish Antigravity history capability update", "agent", as.agentID, "generation", as.generation, "err", err)
	}
	c.touchState(as.agentID)
}
