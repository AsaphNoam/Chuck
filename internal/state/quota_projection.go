package state

import (
	"errors"
	"time"
)

// QuotaProjection is the only quota shape exposed through HTTP and SSE. Owner
// authority, provider data and attempt tokens stay inside the control plane.
type QuotaProjection struct {
	EpisodeID         string     `json:"episode_id"`
	Revision          int64      `json:"revision"`
	ObservedAt        time.Time  `json:"observed_at"`
	ResetAt           *time.Time `json:"reset_at"`
	DueAt             *time.Time `json:"due_at"`
	ContinuationState string     `json:"continuation_state"`
	ProgressConfirmed bool       `json:"progress_confirmed,omitempty"`
	ReasonCode        string     `json:"reason_code,omitempty"`
	// NextAction distinguishes an isolated check from continuing the work; a
	// check due time never fills reset_at (TS-03.R72).
	NextAction      string `json:"next_action"`
	ChecksRemaining int    `json:"checks_remaining"`
}

func (q *QuotaProjection) BlocksHistory() bool {
	return q != nil && (q.ContinuationState == QuotaScheduled || q.ContinuationState == "waiting" || q.ContinuationState == "starting")
}

func (s *Store) QuotaProjection(agentID string) (*QuotaProjection, error) {
	q, err := s.GetQuota(agentID)
	if errors.Is(err, ErrNotFound) || err == nil && q.State == QuotaContinued {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	state := q.State
	if state == QuotaDeferred {
		state = "waiting"
	} else if state == QuotaClaimed {
		state = "starting"
	}
	// The same claim still owns the running turn and blocks history edits.
	// Its notice receipt retires the banner without declaring success.
	progress := q.State == QuotaClaimed && q.NextAction == QuotaActionContinue && q.ProviderStarted && q.NoticeConfirmed
	return &QuotaProjection{EpisodeID: q.EpisodeID, Revision: q.Revision, ObservedAt: q.ObservedAt,
		ResetAt: q.ResetAt, DueAt: q.DueAt, ContinuationState: state, ReasonCode: q.ReasonCode,
		NextAction: q.NextAction, ChecksRemaining: MaxQuotaChecks - q.ChecksStarted, ProgressConfirmed: progress}, nil
}
