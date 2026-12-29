package quota

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// quotaDueDispatch owns the task tick's due cursor and the worker slots shared
// across ticks. The server supplies the existing policy lease and execution.
const maxRefusedSettlements = 32

type quotaDueDispatch struct {
	store               *state.Store
	busyRetry           time.Duration
	log                 *slog.Logger
	touch               func(string)
	claimActions        func([]string) (func(), bool)
	lockAutomaticPolicy func() (bool, error, func())
	slots               chan struct{}
	quotaDueAfter       state.DueQuotaCursor

	unsettledMu sync.Mutex
	unsettled   []quotaUnstarted
}

// quotaUnstarted is the settlement owed to one claim that started nothing: a
// hold, or without one a return to the due sweep after delay.
type quotaUnstarted struct {
	agentID, episode, token string
	revision                int64
	hold                    bool
	reason                  string
	delay                   time.Duration
}

func (d *quotaDueDispatch) dispatchDueQuota(ctx context.Context, run func(ctx context.Context, claimed state.QuotaIntent, precheck bool)) {
	due, err := d.store.DueQuotaIntentsAfter(time.Now().UTC(), d.quotaDueAfter, state.MaxQuotaDueBatch)
	if err != nil {
		d.log.Error("read due quota continuations", "err", err)
		return
	}
	for _, row := range due {
		if row.Err != nil {
			d.quotaDueAfter = row.Cursor
			d.log.Error("skip unreadable due quota intent", "err", row.Err)
			continue
		}
		q := row.Intent
		select {
		case d.slots <- struct{}{}:
		default:
			return
		}
		d.quotaDueAfter = row.Cursor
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
		d.quotaDueAfter = state.DueQuotaCursor{}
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
	enabled, err, unlock := d.lockAutomaticPolicy()
	defer unlock()
	if err != nil {
		d.log.Error("read due quota policy", "agent", q.AgentID, "err", err)
		return state.QuotaIntent{}, false
	}
	if !enabled {
		return state.QuotaIntent{}, false
	}
	return d.claimQuota(q)
}

func (d *quotaDueDispatch) claimQuota(q state.QuotaIntent) (state.QuotaIntent, bool) {
	d.unsettledMu.Lock()
	saturated := len(d.unsettled) >= maxRefusedSettlements
	d.unsettledMu.Unlock()
	if saturated {
		d.log.Error("quota claims paused; the store is refusing claim settlements", "agent", q.AgentID)
		return state.QuotaIntent{}, false
	}
	var random [16]byte
	_, _ = rand.Read(random[:])
	token := hex.EncodeToString(random[:])
	if err := d.store.ClaimQuota(q.AgentID, q.EpisodeID, q.Revision, token); err != nil {
		if !errors.Is(err, state.ErrQuotaConflict) {
			d.log.Error("claim quota intent", "agent", q.AgentID, "err", err)
		}
		return state.QuotaIntent{}, false
	}
	q.State, q.Revision, q.AttemptToken = state.QuotaClaimed, q.Revision+1, token
	return d.readUnstartedClaim(q, "read admitted quota intent")
}

func (d *quotaDueDispatch) readUnstartedClaim(q state.QuotaIntent, operation string) (state.QuotaIntent, bool) {
	fresh, err := d.store.GetQuota(q.AgentID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			d.deferQuotaStoreFailure(q, operation, err)
		}
		return state.QuotaIntent{}, false
	}
	if fresh.State != state.QuotaClaimed || fresh.EpisodeID != q.EpisodeID ||
		fresh.Revision != q.Revision || fresh.AttemptToken != q.AttemptToken ||
		fresh.ProviderStarted || fresh.CheckStarted {
		return state.QuotaIntent{}, false
	}
	return fresh, true
}

// Return an unstarted claim to the due sweep after a store or policy failure.
func (d *quotaDueDispatch) deferQuotaStoreFailure(q state.QuotaIntent, operation string, err error) {
	d.log.Error(operation, "agent", q.AgentID, "err", err)
	if q.State == state.QuotaClaimed {
		d.deferUnstarted(q, "store_failure", d.busyRetry)
	}
}

// deferUnstarted gives a claim that started nothing back to the due sweep.
func (d *quotaDueDispatch) deferUnstarted(q state.QuotaIntent, reason string, delay time.Duration) {
	d.settleUnstarted(quotaUnstarted{agentID: q.AgentID, episode: q.EpisodeID, token: q.AttemptToken,
		revision: q.Revision, reason: reason, delay: delay})
}

// holdUnstarted ends a claim that started nothing with a reason a person can act on.
func (d *quotaDueDispatch) holdUnstarted(q state.QuotaIntent, reason string) {
	d.settleUnstarted(quotaUnstarted{agentID: q.AgentID, episode: q.EpisodeID, token: q.AttemptToken,
		revision: q.Revision, hold: true, reason: reason})
}

// settleUnstarted keeps a settlement the store refused. Neither the due query
// nor admitted-refusal repair reaches an unstarted claim, so dropping it would
// strand the claim until restart (TS-01.R49, INV §18).
func (d *quotaDueDispatch) settleUnstarted(u quotaUnstarted) {
	err := d.writeUnstarted(u, u.revision)
	if errors.Is(err, state.ErrQuotaConflict) {
		err = d.resettleUnstarted(u)
	}
	if err == nil {
		d.touch(u.agentID)
		return
	}
	d.log.Error("settle unstarted quota claim; will retry", "agent", u.agentID, "reason", u.reason, "err", err)
	d.unsettledMu.Lock()
	d.unsettled = append(d.unsettled, u)
	d.unsettledMu.Unlock()
}

func (d *quotaDueDispatch) writeUnstarted(u quotaUnstarted, revision int64) error {
	if u.hold {
		return d.store.HoldQuota(u.agentID, u.episode, revision, u.token, u.reason)
	}
	return d.store.DeferQuota(u.agentID, u.episode, revision, u.token, time.Now().UTC().Add(u.delay), u.reason)
}

// resettleUnstarted rereads the claim before writing. The attempt token names
// one claim, so a replacement, a disabled policy's cancellation or an admitted
// start ends the obligation, while a probe receipt only moves its revision.
func (d *quotaDueDispatch) resettleUnstarted(u quotaUnstarted) error {
	current, err := d.store.GetQuota(u.agentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.State != state.QuotaClaimed || current.EpisodeID != u.episode || current.AttemptToken != u.token ||
		current.ProviderStarted || current.CheckStarted {
		return nil
	}
	return d.writeUnstarted(u, current.Revision)
}

// retryUnstarted makes one bounded pass over refused settlements. Failures go
// behind unvisited ones so a lasting refusal cannot starve the rest.
func (d *quotaDueDispatch) retryUnstarted(ctx context.Context) {
	d.unsettledMu.Lock()
	n := min(len(d.unsettled), state.MaxQuotaDueBatch)
	batch := slices.Clone(d.unsettled[:n])
	d.unsettled = slices.Delete(d.unsettled, 0, n)
	d.unsettledMu.Unlock()
	var pending []quotaUnstarted
	for i, u := range batch {
		if ctx.Err() != nil {
			pending = append(pending, batch[i:]...)
			break
		}
		if err := d.resettleUnstarted(u); err != nil {
			d.log.Error("retry unstarted quota settlement", "agent", u.agentID, "reason", u.reason, "err", err)
			pending = append(pending, u)
			continue
		}
		d.touch(u.agentID)
	}
	d.unsettledMu.Lock()
	d.unsettled = append(d.unsettled, pending...)
	d.unsettledMu.Unlock()
}

func (d *quotaDueDispatch) quotaAdmissionKeys(q state.QuotaIntent) ([]string, error) {
	keys := append(agentKeys([]string{q.AgentID}), quotaOwnerKeys(q.Owner)...)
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
