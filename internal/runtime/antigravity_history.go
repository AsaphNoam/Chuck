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
	session := as.sessionID
	private := as.staged != nil && as.staged.freshEdit != nil
	as.mu.Unlock()
	if private {
		c.deleteAntigravityFirstEdit(as, session)
	}
}

func (c *ChatRuntime) deleteAntigravityFirstEdit(as *agentState, session string) {
	ctx, cancel := context.WithTimeout(context.Background(), forkDeleteTimeout)
	defer cancel()
	_, err := as.transport.Call(ctx, "session/delete", map[string]any{"sessionId": session, "freshEditId": as.generation})
	if err != nil {
		slog.Warn("discard Antigravity Edit candidate", "agent", as.agentID, "generation", as.generation, "err", err)
	}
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
	appendSetup := requireStartCapabilities(antigravityBackendType, raw) == nil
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
	if !load {
		as.historyReplay = nil
	}
	as.mu.Unlock()
}

func (c *ChatRuntime) persistHistoryCapabilities(as *agentState) {
	as.mu.Lock()
	caps, session, staged := as.caps, as.sessionID, as.staged != nil
	as.mu.Unlock()
	if session == "" || staged {
		return
	}
	if err := c.store.ReplaceRuntimeCapabilities(as.agentID, as.generation, session, caps); err != nil {
		slog.Warn("publish Antigravity history capability update", "agent", as.agentID, "generation", as.generation, "err", err)
	}
	c.touchState(as.agentID)
}
