package quota

import (
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Manual controls reserve only their target agents/owner. The policy mutex is
// reserved for global disable versus automatic admission, never manual startup.
// Keys live only while an action is in flight, and a set is claimed atomically.
func (o *Owner) ClaimAgentActions(ids []string) (func(), bool) {
	return o.claimActions(agentKeys(ids))
}

func (o *Owner) claimActions(keys []string) (func(), bool) {
	o.actionMu.Lock()
	defer o.actionMu.Unlock()
	for _, key := range keys {
		if o.actions[key] {
			return nil, false
		}
	}
	if o.actions == nil {
		o.actions = make(map[string]bool)
	}
	for _, key := range keys {
		o.actions[key] = true
	}
	return func() {
		o.actionMu.Lock()
		defer o.actionMu.Unlock()
		for _, key := range keys {
			delete(o.actions, key)
		}
	}, true
}

func agentKeys(ids []string) []string {
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, "agent:"+id)
	}
	return keys
}

func quotaOwnerKeys(owner state.QuotaOwner) []string {
	var keys []string
	if owner.TaskID != "" {
		keys = append(keys, "task:"+owner.TaskID)
	}
	if owner.RunID != "" {
		keys = append(keys, "pipeline:"+owner.RunID)
	}
	if owner.RoomID != "" {
		keys = append(keys, "room:"+owner.RoomID)
	}
	return keys
}

type ControlScope string

const (
	ControlAgent    ControlScope = "agent"
	ControlProject  ControlScope = "project"
	ControlTask     ControlScope = "task"
	ControlPipeline ControlScope = "pipeline"
	ControlRoom     ControlScope = "room"
)

func (o *Owner) BeginManualControl(scope ControlScope, id string) ([]state.QuotaControlSnapshot, func(), *runtime.APIError) {
	return o.beginManualControl(string(scope)+":"+id, func() ([]state.QuotaControlSnapshot, error) {
		switch scope {
		case ControlAgent:
			return o.CaptureAgent(id)
		case ControlProject:
			return o.captureProject(id)
		case ControlTask, ControlPipeline, ControlRoom:
			return o.stateStore.SnapshotQuotaOwnerID(string(scope), id)
		default:
			return nil, state.ErrQuotaOwner
		}
	})
}

func (o *Owner) beginManualControl(key string, capture func() ([]state.QuotaControlSnapshot, error)) ([]state.QuotaControlSnapshot, func(), *runtime.APIError) {
	release, ok := o.claimActions([]string{key})
	if !ok {
		return nil, nil, runtime.NewAPIError(runtime.CodeConflict, "an action on this agent or owner is already in progress")
	}

	success := false
	defer func() {
		if !success {
			release()
		}
	}()
	snapshots, err := capture()
	if err != nil {
		return nil, nil, runtime.NewAPIError(runtime.CodeInternal, "quota owner could not be read")
	}
	var keys []string
	reserved := map[string]bool{key: true}
	for _, snapshot := range snapshots {
		if agentKey := "agent:" + snapshot.AgentID; agentKey != key {
			keys = append(keys, agentKey)
			reserved[agentKey] = true
		}
	}
	releaseAgents, ok := o.claimActions(keys)
	if !ok {
		return nil, nil, runtime.NewAPIError(runtime.CodeConflict, "an action on this agent or owner is already in progress")
	}

	defer func() {
		if !success {
			releaseAgents()
		}
	}()
	// An agent action may have completed while an owner captured its set.
	// Re-read the episodes after all target reservations are held.
	snapshots, err = capture()
	if err != nil {
		return nil, nil, runtime.NewAPIError(runtime.CodeInternal, "quota owner could not be read")
	}
	for _, snapshot := range snapshots {
		if !reserved["agent:"+snapshot.AgentID] {
			return nil, nil, runtime.NewAPIError(runtime.CodeConflict, "quota owner changed; refresh and try again")
		}
	}
	success = true
	return snapshots, func() {
		releaseAgents()
		release()
	}, nil
}

func (o *Owner) CaptureAgent(id string) ([]state.QuotaControlSnapshot, error) {
	snapshot, err := o.stateStore.SnapshotAgentQuota(id)
	if err != nil || snapshot == nil {
		return nil, err
	}
	return []state.QuotaControlSnapshot{*snapshot}, nil
}

func (o *Owner) captureProject(project string) ([]state.QuotaControlSnapshot, error) {
	agents, err := o.stateStore.ListAgents()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, agent := range agents {
		if agent.Project == project {
			ids = append(ids, agent.AgentID)
		}
	}
	return o.CaptureAgents(ids)
}

func (o *Owner) CaptureAgents(agentIDs []string) ([]state.QuotaControlSnapshot, error) {
	var snapshots []state.QuotaControlSnapshot
	for _, agentID := range agentIDs {
		snapshot, err := o.stateStore.SnapshotAgentQuota(agentID)
		if err != nil {
			return nil, err
		}
		if snapshot != nil {
			snapshots = append(snapshots, *snapshot)
		}
	}
	return snapshots, nil
}

func (o *Owner) CancelSnapshots(snapshots []state.QuotaControlSnapshot) error {
	changed, err := o.stateStore.CancelQuotaSnapshots(snapshots)
	if err != nil {
		return err
	}
	for _, snapshot := range snapshots {
		for _, id := range changed {
			if snapshot.AgentID == id {
				o.effects.ClearBlock(id, snapshot.SourceGeneration, snapshot.ExecutingTurn)
			}
		}
	}
	return o.publishAgents(changed)
}

func (o *Owner) publishAgents(ids []string) error {
	var failures []error
	rooms := make(map[string]bool)
	for _, id := range ids {
		if err := o.effects.Touch(id); err != nil {
			failures = append(failures, fmt.Errorf("publish %s: %w", id, err))
		}
		q, err := o.stateStore.GetQuota(id)
		if errors.Is(err, state.ErrNotFound) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if q.Owner.Kind == "room" && !rooms[q.Owner.RoomID] {
			rooms[q.Owner.RoomID] = true
			if d, err := o.stateStore.ReadThinkTank(q.Owner.RoomID); err == nil {
				o.effects.PublishRoom(d)
			} else if !errors.Is(err, state.ErrNotFound) {
				failures = append(failures, err)
			}
		}
	}
	if len(rooms) > 0 {
		o.effects.KickRooms()
	}
	return errors.Join(failures...)
}

// CancelContinuation applies an explicit episode and revision fence under the
// config lease used by turn settlement and automatic admission.
func (o *Owner) CancelContinuation(id, episodeID string, revision int64) (bool, *runtime.APIError) {
	release := o.effects.LockConfig()
	defer release()
	if _, err := o.stateStore.ReadAgent(id); err != nil {
		return false, runtime.NewAPIError(runtime.CodeNotFound, "no such agent: "+id)
	}
	q, err := o.stateStore.GetQuota(id)
	if episodeID == "" || revision < 1 {
		return false, runtime.NewAPIError(runtime.CodeInvalidField, "quota cancellation requires episode_id and revision")
	}
	if err == nil && q.EpisodeID == episodeID && q.State == state.QuotaCancelled && revision == q.Revision-1 {
		return false, nil
	}
	if errors.Is(err, state.ErrNotFound) || err == nil && (q.EpisodeID != episodeID || q.Revision != revision) {
		return false, runtime.NewAPIError(runtime.CodeConflict, "quota continuation changed; refresh and try again")
	}
	if err != nil {
		return false, runtime.NewAPIError(runtime.CodeInternal, "quota continuation could not be read")
	}
	cancelled := false
	if q.State != state.QuotaCancelled && !q.ProviderStarted && (q.State == state.QuotaScheduled || q.State == state.QuotaDeferred || q.State == state.QuotaClaimed) {
		if err := o.stateStore.CancelQuota(id, q.EpisodeID, q.Revision, q.AttemptToken); err != nil {
			return false, runtime.NewAPIError(runtime.CodeConflict, "quota continuation changed; refresh and try again")
		}
		o.effects.ClearBlock(id, q.SourceGeneration, q.ExecutingTurn)
		cancelled = true
		_ = o.effects.Touch(id)
	}
	return cancelled, nil
}

// SettleArchivedAgents cancels only the captured episodes of committed archive
// members. Each finished member is published once even if cancellation fails.
func (o *Owner) SettleArchivedAgents(stopped []string, captured []state.QuotaControlSnapshot) error {
	members := make(map[string]bool, len(stopped))
	for _, id := range stopped {
		members[id] = true
	}
	var settled []state.QuotaControlSnapshot
	for _, snapshot := range captured {
		if members[snapshot.AgentID] {
			settled = append(settled, snapshot)
		}
	}
	_, cancelErr := o.stateStore.CancelQuotaSnapshots(settled)
	return errors.Join(cancelErr, o.publishAgents(stopped))
}
