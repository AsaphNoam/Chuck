package terminal

import (
	"crypto/subtle"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	rt "github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// AntigravityEvent is Chuck's normalized evidence from a qualified per-launch
// carrier. Raw Antigravity hook names do not establish these claims.
type AntigravityEvent struct {
	Generation     string `json:"generation"`
	Kind           string `json:"kind"`
	ConversationID string `json:"conversationId"`
	ParentID       string `json:"parentId,omitempty"`
	RootProof      string `json:"rootProof"`
	InputProof     string `json:"inputProof,omitempty"`
	Sequence       uint64 `json:"sequence,omitempty"`
	TurnNumber     uint64 `json:"turnNumber,omitempty"`
	TurnID         string `json:"turnId,omitempty"`
	ApprovalID     string `json:"approvalId,omitempty"`
}

// antigravityProfile is the launch-scoped, effective provider contract. There
// is no shipped carrier. Fixtures supply evidence and verify their own child
// read-back via the same pending and live admission paths.
type antigravityProfile struct {
	tab              TabSpec
	selection        Selection
	operation        Operation
	evidence         AntigravityEvidence
	observeSelection func() Selection
	verifyRoot       func(AntigravityEvent) bool
}

type antigravityBinding struct {
	mu                           sync.Mutex
	generation, token, requested string
	profile                      antigravityProfile
	deadline                     time.Time
	ready                        chan struct{}
	candidate                    AntigravityEvent
	session                      string
	retired                      bool
	lastSequence                 uint64
	turnNumber                   uint64
	turn, approval               string
}

func (p antigravityProfile) eligible() bool {
	if p.observeSelection == nil || p.verifyRoot == nil || p.selection != p.observeSelection() {
		return false
	}
	verdict, current := Eligibility(p.evidence, p.selection.BackendID, p.selection.Model, p.selection.Driver, p.operation)
	return verdict.Available && current == p.selection
}

// resolveAntigravityProfile re-resolves the evidence the lifecycle claim
// admitted and refuses any other operation or selection.
func (r *Runtime) resolveAntigravityProfile(spec rt.LaunchSpec, sessionID, driver string) (antigravityProfile, error) {
	r.mu.Lock()
	evidence := r.antigravityEvidence
	r.mu.Unlock()
	op := Operation(spec.TerminalOperation)
	if evidence == nil || (sessionID == "" && op != Launch) || (sessionID != "" && op != Resume && op != ChatToTerminal) {
		return antigravityProfile{}, rt.ErrTerminalUnavailable
	}
	verdict, selected := Eligibility(evidence, spec.Agent.Backend, spec.Agent.Model, driver, op)
	if !verdict.Available || AdmissionKey(op, selected) != spec.TerminalAdmission {
		return antigravityProfile{}, rt.ErrTerminalUnavailable
	}
	carrier, err := evidence.Carrier(spec, sessionID, selected, op)
	if err != nil {
		return antigravityProfile{}, err
	}
	return antigravityProfile{tab: carrier.Tab, selection: selected, operation: op, evidence: evidence,
		observeSelection: carrier.ObserveSelection, verifyRoot: carrier.VerifyRoot}, nil
}

// SetAntigravityEvidence installs the shared eligibility source. Production
// leaves it unset.
func (r *Runtime) SetAntigravityEvidence(e AntigravityEvidence) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.antigravityEvidence = e
}

func (b *antigravityBinding) apply(r *Runtime, agentID, token string, event AntigravityEvent) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retired || b.generation != event.Generation || b.token == "" ||
		subtle.ConstantTimeCompare([]byte(b.token), []byte(token)) != 1 {
		return state.ErrTokenMismatch
	}
	if !validAntigravityEvent(event) {
		return state.ErrInvalidHook
	}
	if event.Kind == "root_started" {
		if b.candidate == event && (b.session != "" || time.Now().Before(b.deadline)) {
			return nil
		}
		if b.session != "" || !time.Now().Before(b.deadline) || b.candidate.Kind != "" ||
			(b.requested != "" && b.requested != event.ConversationID) || !b.profile.verifyRoot(event) {
			return state.ErrInvalidHook
		}
		b.candidate = event
		close(b.ready)
		return nil
	}
	if b.session == "" || event.ConversationID != b.session || event.RootProof != b.candidate.RootProof {
		return state.ErrInvalidHook
	}
	if event.Kind == "PreInvocation" || (event.Sequence > 0 && event.Sequence <= b.lastSequence) {
		return nil
	}
	if event.Sequence == 0 || event.TurnID == "" {
		return state.ErrInvalidHook
	}
	turn, approval := b.turn, b.approval
	number := b.turnNumber
	var status, prompt string
	switch event.Kind {
	case "prompt_accepted":
		if turn != "" || event.TurnNumber == 0 || event.TurnNumber != number+1 {
			return state.ErrInvalidHook
		}
		turn, status = event.TurnID, "busy"
		number = event.TurnNumber
		// The wrapper's sequence spans the entire generation, so repeated
		// invocation hooks cannot create another reset for this prompt.
		prompt = "terminal:" + b.generation + ":" + strconv.FormatUint(number, 10)
	case "approval_waiting":
		if turn != event.TurnID || event.TurnNumber != number || approval != "" || event.ApprovalID == "" {
			return state.ErrInvalidHook
		}
		approval, status = event.ApprovalID, "waiting_input"
	case "approval_resolved":
		if turn != event.TurnID || event.TurnNumber != number || approval == "" || approval != event.ApprovalID {
			return state.ErrInvalidHook
		}
		approval, status = "", "busy"
	case "turn_completed", "turn_interrupted":
		if turn != event.TurnID || event.TurnNumber != number {
			return state.ErrInvalidHook
		}
		turn, approval, status = "", "", "idle"
	default:
		return state.ErrInvalidHook
	}
	if err := r.store.WriteTerminalTurn(agentID, b.generation, b.session, prompt, status, event.Kind); err != nil {
		return err
	}
	b.lastSequence, b.turn, b.approval = event.Sequence, turn, approval
	b.turnNumber = number
	return nil
}

func validAntigravityEvent(e AntigravityEvent) bool {
	if e.ParentID != "" || strings.TrimSpace(e.ConversationID) == "" || strings.TrimSpace(e.RootProof) == "" {
		return false
	}
	for _, field := range []string{e.Generation, e.ConversationID, e.RootProof, e.InputProof, e.TurnID, e.ApprovalID, e.Kind} {
		if len(field) > 512 || strings.ContainsRune(field, 0) {
			return false
		}
	}
	return true
}

func (r *Runtime) ApplyAntigravityEvent(agentID, token string, event AntigravityEvent) error {
	r.mu.Lock()
	b := r.antigravityBindings[agentID]
	r.mu.Unlock()
	if b == nil {
		return state.ErrTokenMismatch
	}
	if err := b.apply(r, agentID, token, event); err != nil {
		return err
	}
	if event.Kind != "root_started" && event.Kind != "PreInvocation" {
		r.touchState(agentID)
	}
	return nil
}

func (r *Runtime) retireAntigravityBinding(agentID, generation string) {
	r.mu.Lock()
	b := r.antigravityBindings[agentID]
	if b == nil || b.generation != generation {
		r.mu.Unlock()
		return
	}
	b.mu.Lock()
	b.retired = true
	delete(r.antigravityBindings, agentID)
	r.mu.Unlock()
	b.mu.Unlock()
}

func (r *Runtime) reserveAntigravityBinding(spec rt.LaunchSpec, sessionID string, profile antigravityProfile) (*antigravityBinding, error) {
	if spec.HookToken == "" || spec.Generation == "" || !profile.eligible() {
		return nil, rt.ErrTerminalUnavailable
	}
	b := &antigravityBinding{
		generation: spec.Generation, token: spec.HookToken, requested: sessionID,
		profile: profile, ready: make(chan struct{}), deadline: time.Now().Add(15 * time.Second),
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.antigravityBindings[spec.Agent.AgentID]; exists {
		return nil, fmt.Errorf("%w: terminal startup already owns this agent", rt.ErrAlreadyStarted)
	}
	r.antigravityBindings[spec.Agent.AgentID] = b
	return b, nil
}
