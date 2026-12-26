package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaDueDispatch owns the task tick's due cursor and the worker slots shared
// across ticks. The server supplies the existing policy lease and execution.
type quotaDueDispatch struct {
	store               *state.Store
	log                 *slog.Logger
	touch               func(string)
	claimActions        func([]string) (func(), bool)
	lockAutomaticPolicy func() (bool, func())
	slots               chan struct{}
	quotaDueAfter       time.Time
	quotaDueAfterAgent  string
}

func (d *quotaDueDispatch) dispatchDueQuota(ctx context.Context, run func(ctx context.Context, claimed state.QuotaIntent, precheck bool)) {
	due, err := d.store.DueQuotaIntentsAfter(time.Now().UTC(), d.quotaDueAfter, d.quotaDueAfterAgent, state.MaxQuotaDueBatch)
	if err != nil {
		d.log.Error("read due quota continuations", "err", err)
		return
	}
	for _, q := range due {
		select {
		case d.slots <- struct{}{}:
		default:
			return
		}
		d.quotaDueAfter, d.quotaDueAfterAgent = *q.DueAt, q.AgentID
		claimed, ok := d.claimDueQuota(q)
		if !ok {
			<-d.slots
			continue
		}
		// Only admission from the schedule reads the snapshot; a deferred
		// retry (busy, store failure) re-claims every dispatch tick and must
		// not poll the provider (TS-04.R111, FS-09.R83).
		precheck := q.State == state.QuotaScheduled
		go func(q state.QuotaIntent) {
			defer func() { <-d.slots }()
			run(ctx, q, precheck)
		}(claimed)
	}
	if len(due) < state.MaxQuotaDueBatch {
		d.quotaDueAfter, d.quotaDueAfterAgent = time.Time{}, ""
	}
}

// Claims follow the indexed due order; provider/resume work uses bounded worker
// slots after this short admission, as ordinary task dispatch does.
func (d *quotaDueDispatch) claimDueQuota(q state.QuotaIntent) (state.QuotaIntent, bool) {
	keys, err := d.quotaAdmissionKeys(q)
	if err != nil {
		d.log.Error("read quota admission owner", "err", err)
		if errors.Is(err, state.ErrNotFound) {
			if err := d.store.HoldDueQuotaWithoutOwner(q); err == nil {
				d.touch(q.AgentID)
			} else if !errors.Is(err, state.ErrQuotaConflict) {
				d.log.Error("hold due quota continuation with unavailable owner", "err", err)
			}
		}
		return state.QuotaIntent{}, false
	}
	release, ok := d.claimActions(keys)
	if !ok {
		return state.QuotaIntent{}, false
	}
	defer release()
	enabled, unlock := d.lockAutomaticPolicy()
	defer unlock()
	if !enabled {
		return state.QuotaIntent{}, false
	}
	if err := d.store.ClaimQuota(q.AgentID, q.EpisodeID, q.Revision, mintHookToken()); err != nil {
		return state.QuotaIntent{}, false
	}
	fresh, err := d.store.GetQuota(q.AgentID)
	if err != nil {
		d.log.Error("read admitted quota continuation", "err", err)
		return state.QuotaIntent{}, false
	}
	return fresh, true
}

func (d *quotaDueDispatch) quotaAdmissionKeys(q state.QuotaIntent) ([]string, error) {
	keys := append(quotaAgentKeys([]string{q.AgentID}), quotaOwnerKeys(q.Owner)...)
	// A pipeline Stop also owns its borrowed tasks and room-backed stage.
	// Include that durable parent even before it has a cancellable snapshot.
	if q.Owner.Kind == "task" {
		lineage, err := d.store.ReadTaskLineage(q.Owner.TaskID)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			return nil, err
		}
		if lineage.PipelineRunID != "" {
			keys = append(keys, "pipeline:"+lineage.PipelineRunID)
		}
	}
	if q.Owner.Kind == "room" {
		detail, err := d.store.ReadThinkTank(q.Owner.RoomID)
		if err != nil {
			return nil, err
		}
		if detail.Room.PipelineRunID != "" {
			keys = append(keys, "pipeline:"+detail.Room.PipelineRunID)
		}
	}
	return keys, nil
}
