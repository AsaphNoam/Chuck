package followups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/AsaphNoam/Chuck/internal/submission"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Revisit admits commands and advances durable receipts.
type RevisitEffects struct {
	ReadItem         func(string) (state.FollowUp, state.FollowUpCollection, error)
	AgentCollection  func(string) (state.FollowUpCollection, error)
	ActiveCollection func(string) (state.FollowUpCollection, error)
	CanWake          func(string) bool

	Launch        func(context.Context, state.FollowUpRevisit) error
	DeliverPrompt func(context.Context, string, runtime.Message) (string, *runtime.APIError)
	CommitMail    func(state.FollowUpRevisit) (state.FollowUpRevisit, error)
	NotifyMail    func(string)
}

type Revisit struct {
	RevisitEffects
	store    *state.Store
	mu       sync.Mutex
	inFlight map[string]bool
}

func NewRevisit(store *state.Store, effects RevisitEffects) *Revisit {
	return &Revisit{store: store, RevisitEffects: effects, inFlight: make(map[string]bool)}
}

func RevisitPromptID(collectionID, requestID string) string {
	sum := sha256.Sum256([]byte(collectionID + "\x00" + requestID))
	return "followup-revisit-" + hex.EncodeToString(sum[:16])
}

func (op *Revisit) claim(key string) bool {
	op.mu.Lock()
	defer op.mu.Unlock()
	if op.inFlight[key] {
		return false
	}
	op.inFlight[key] = true
	return true
}

func (op *Revisit) release(key string) {
	op.mu.Lock()
	delete(op.inFlight, key)
	op.mu.Unlock()
}

func (op *Revisit) run(ctx context.Context, r state.FollowUpRevisit) (state.FollowUpRevisit, error) {
	key := r.CollectionID + "\x00" + r.RequestID
	if !op.claim(key) {
		return r, fmt.Errorf("%w: this revisit is already being sent", state.ErrFollowUpInvalid)
	}
	defer op.release(key)
	r, err := op.store.FollowUpRevisit(r.CollectionID, r.RequestID)
	if err != nil {
		return r, err
	}
	return op.advance(ctx, r)
}

// advance follows the durable receipt until delivery or a refusal.
// Each intermediate step reloads the receipt for the next decision.
func (op *Revisit) advance(ctx context.Context, r state.FollowUpRevisit) (state.FollowUpRevisit, error) {
	reload := func() (state.FollowUpRevisit, error) {
		return op.store.FollowUpRevisit(r.CollectionID, r.RequestID)
	}
	for range 4 {
		switch r.State {
		case state.RevisitDelivered, state.RevisitUncertain, state.RevisitDiscarded:
			return r, nil
		case state.RevisitPrepared, state.RevisitLaunched:
			if r.TargetKind == "new" && r.State == state.RevisitPrepared {
				if _, err := op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunching, "", "", "", state.RevisitPrepared); err != nil {
					return r, err
				}
				break
			}
			if r.TargetKind == "source" {
				return op.sendSourcePrompt(ctx, r)
			}
			if r.TargetKind == "new" && r.EffectID != RevisitPromptID(r.CollectionID, r.RequestID) {
				if err := op.ConfirmLaunch(r); err != nil {
					return r, err
				}
				break
			}
			committed, err := op.CommitMail(r)
			if err != nil {
				return r, err
			}
			op.NotifyMail(r.TargetAgentID)
			return committed, nil
		case state.RevisitLaunching:
			if err := op.Launch(ctx, r); err != nil {
				return r, err
			}
		case state.RevisitSending:
			if err := op.reconcileSourcePrompt(r, false); err != nil {
				return r, err
			}
		default:
			return r, fmt.Errorf("follow-ups: unknown revisit state %q", r.State)
		}
		var err error
		if r, err = reload(); err != nil {
			return r, err
		}
	}
	return r, nil
}

func (op *Revisit) ConfirmLaunch(r state.FollowUpRevisit) error {
	generation := RevisitPromptID(r.CollectionID, r.RequestID)
	running, err := op.store.ReadRunning(r.TargetAgentID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	if running.Generation != generation || running.SessionID == "" {
		_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitUncertain, "", "",
			"Chuck could not confirm that the reserved agent finished launching. Check the agent before discarding this revisit.", r.State)
		return err
	}
	_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitLaunched, "", generation, "", r.State)
	return err
}

// sendSourcePrompt delivers to the source chat through the annotation
// self-prompt path. The receipt is marked sending before the prompt call, so
// a crash after it is reconciled from the chat-input receipt, never replayed.
func (op *Revisit) sendSourcePrompt(ctx context.Context, r state.FollowUpRevisit) (state.FollowUpRevisit, error) {
	moved, err := op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitSending, "", "", "", state.RevisitPrepared)
	if err != nil {
		return r, err
	}
	if !moved {
		return op.store.FollowUpRevisit(r.CollectionID, r.RequestID)
	}
	msg := runtime.Message{Text: r.Body, RequestID: RevisitPromptID(r.CollectionID, r.RequestID)}
	delivery, ae := op.DeliverPrompt(ctx, r.TargetAgentID, msg)
	switch {
	case ae == nil:
		_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitDelivered, delivery, msg.RequestID, "", state.RevisitSending)
	case ae.Code == runtime.CodeDeliveryUncertain:
		_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitUncertain, "", msg.RequestID, ae.Message, state.RevisitSending)
	default:
		// Nothing reached the agent; the same command stays retryable.
		_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, state.RevisitPrepared, "", "", ae.Message, state.RevisitSending)
	}
	if err != nil {
		return r, err
	}
	got, err := op.store.FollowUpRevisit(r.CollectionID, r.RequestID)
	if err != nil {
		return got, err
	}
	if ae != nil && got.State == state.RevisitPrepared {
		return got, ae
	}
	return got, nil
}

// reconcileSourcePrompt settles a source delivery whose outcome was lost.
// The chat-input receipt is written before the prompt call and removed only
// when the call took no effect. It is found by the identity of the chat that
// accepted it, including after assignment handoff moved it to another agent,
// and classified by the same rule as every other recovered chat input.
// Explicit Discard settles an unconfirmed outcome in the same transition.
func (op *Revisit) reconcileSourcePrompt(r state.FollowUpRevisit, Discard bool) error {
	id := RevisitPromptID(r.CollectionID, r.RequestID)
	in, err := op.store.AcceptedAttachmentReceipt(r.TargetAgentID, id)
	next, delivery, effect := state.RevisitPrepared, "", ""
	switch {
	case errors.Is(err, state.ErrNotFound):
	case err != nil:
		return err
	default:
		switch outcome, accepted := submission.AcceptedInputOutcome(in); outcome {
		case submission.InputAccepted:
			next, delivery, effect = state.RevisitDelivered, accepted, id
		case submission.InputUncertain:
			next, effect = state.RevisitUncertain, id
		}
	}
	if Discard && next != state.RevisitDelivered {
		next, effect = state.RevisitDiscarded, ""
	}
	_, err = op.store.AdvanceFollowUpRevisit(r.CollectionID, r.RequestID, next, delivery, effect, "", state.RevisitSending)
	return err
}

// Discard settles an unsettled command deliberately. It never
// stops or removes an agent the command launched.
func (op *Revisit) Discard(collectionID, requestID string) (state.FollowUpRevisit, error) {
	key := collectionID + "\x00" + requestID
	if !op.claim(key) {
		return state.FollowUpRevisit{}, fmt.Errorf("%w: this revisit is being sent", state.ErrFollowUpInvalid)
	}
	defer op.release(key)
	r, err := op.store.FollowUpRevisit(collectionID, requestID)
	if err != nil {
		return r, err
	}
	switch r.State {
	case state.RevisitDelivered, state.RevisitDiscarded:
		return r, nil
	case state.RevisitSending:
		err = op.reconcileSourcePrompt(r, true)
	default:
		_, err = op.store.AdvanceFollowUpRevisit(collectionID, requestID, state.RevisitDiscarded, "", "", "",
			state.RevisitPrepared, state.RevisitLaunching, state.RevisitLaunched, state.RevisitUncertain)
	}
	if err != nil {
		return r, err
	}
	r, err = op.store.FollowUpRevisit(collectionID, requestID)
	if err == nil && r.State != state.RevisitDelivered && r.State != state.RevisitDiscarded {
		err = fmt.Errorf("follow-ups: Discard left revisit unsettled in state %q", r.State)
	}
	return r, err
}
