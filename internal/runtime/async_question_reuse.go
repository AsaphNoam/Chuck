package runtime

import (
	"context"
	"errors"
	"log/slog"
	"syscall"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

var ErrQuestionRetirement = NewAPIError(CodeConflict, "A previous answer may still be running. Stop the old session before reusing it.")

func (c *ChatRuntime) retireAsyncAnswer(as *agentState, d *asyncAnswerDispatch) {
	slog.Warn("runtime: retiring undrained question dispatch", "agent", as.agentID, "generation", as.generation,
		"question", d.question.data.QuestionID, "request_id", d.requestID)
	c.emit(as, EvNotice, NoticeData{Severity: "warning", Title: "Answer delivery could not be confirmed",
		Description: "Chuck is stopping the session to prevent the answer from reaching a later turn."})
	// A Stop already holding the generation acts immediately. Otherwise take
	// the same teardown path, scoped to this exact registered runtime.
	ctx, cancel := context.WithTimeout(context.Background(), 2*StopGrace+time.Second)
	defer cancel()
	err := c.stopChat(ctx, as.agentID, as)
	if err == nil {
		err = retireAgentQuestionFences(c.store, as.agentID, false, StopGrace)
		c.touchState(as.agentID)
	}
	if err != nil && !errors.Is(err, ErrNoHandle) {
		slog.Warn("runtime: question retirement unverified", "agent", as.agentID, "generation", as.generation)
	}
	if !errors.Is(err, ErrNoHandle) && c.onExit != nil {
		c.onExit(as.agentID, as.generation, TurnUnknown)
	}
}

// Qualification requires the pinned adapter's app-server child to inherit
// the adapter's dedicated process group. Require that group to be absent,
// including after leader exit. A reused leader or an unverified group stays
// fenced instead of allowing a second native-session owner.
func questionProcessRetired(owner state.QuestionDispatchOwner) bool {
	return owner.GroupQualified && owner.PID > 0 && !owner.Birth.IsZero() &&
		ClassifyProcess(owner.PID, owner.Birth) == ProcessExited &&
		errors.Is(syscall.Kill(-owner.PID, 0), syscall.ESRCH)
}

func CheckQuestionNativeReuse(store *state.Store, nativeSession string) error {
	if store == nil || nativeSession == "" {
		return nil
	}
	fences, err := store.QuestionReuseFences(nativeSession)
	if err != nil {
		return err
	}
	return clearRetiredQuestionFences(store, fences, false, StopGrace)
}

func retireAgentQuestionFences(store *state.Store, agentID string, stop bool, grace time.Duration) error {
	fences, err := store.AgentQuestionReuseFences(agentID)
	if err != nil {
		return err
	}
	return clearRetiredQuestionFences(store, fences, stop, grace)
}

// RetryQuestionRetirement covers stopped conversations whose running row was
// already reconciled. The receipt still owns the exact process identity.
func RetryQuestionRetirement(store *state.Store, agentID string) error {
	return retireAgentQuestionFences(store, agentID, true, StopGrace)
}

func clearRetiredQuestionFences(store *state.Store, fences []state.QuestionReuseFence, stop bool, grace time.Duration) error {
	for _, fence := range fences {
		if stop && !questionProcessRetired(fence.Owner) {
			if err := StopRecordedProcess(fence.Owner.PID, fence.Owner.Birth, grace); err != nil {
				return errors.Join(ErrQuestionRetirement, err)
			}
		}
		if !questionProcessRetired(fence.Owner) {
			return ErrQuestionRetirement
		}
		if err := store.ClearQuestionReuseFence(fence); err != nil {
			return err
		}
	}
	return nil
}
