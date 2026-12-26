package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// startEditCandidateClaimed ends the current execution and starts a staged
// replacement under the same identity (TS-01.R51, R58). Nothing selects the
// candidate until the caller commits its decision. It returns the candidate's
// native session for that decision.
func (l *agentLifecycle) startEditCandidateClaimed(ctx context.Context, id string, compose func() (runtime.LaunchSpec, *runtime.APIError)) (string, error) {
	if orphan, err := l.endProcessClaimed(ctx, id); err != nil {
		if orphan {
			return "", fmt.Errorf("reap orphan runtime: %w", err)
		}
		return "", fmt.Errorf("stop the current runtime: %w", err)
	}
	l.teardownAgentRegistration(id, "")
	ae, stopErr := l.startRuntimeClaimed(ctx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		spec, ae := compose()
		spec.EditStaged = true
		return spec, ae
	}, nil)
	if stopErr != nil {
		return "", fmt.Errorf("stop the failed candidate: %w", stopErr)
	}
	if ae != nil {
		return "", errors.New(ae.Message)
	}
	session, ok := l.registry.StagedSession(id)
	if !ok {
		return "", errors.New("the prepared session is no longer running")
	}
	return session, nil
}

// stopEditExecutionClaimed ends an Edit's candidate or rewound runtime, best
// effort: the edit's own recovery decides what the conversation becomes, so a
// missing runtime is settled and any other failure is only recorded.
func (l *agentLifecycle) stopEditExecutionClaimed(ctx context.Context, id string) {
	if err := l.registry.Stop(ctx, id); err != nil && !errors.Is(err, runtime.ErrNoHandle) {
		l.log.Error("stop edit runtime", "agent", id, "err", err)
	}
	l.teardownAgentRegistration(id, "")
}
