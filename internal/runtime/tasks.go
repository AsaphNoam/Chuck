package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
)

// Background terminals are normalized async tasks, never Chuck durable
// tasks (FS-03.R59, TS-04.R64). The adapter announces a command that continues
// after its tool call and later reports one terminal state; its output stays
// with the related tool call. Runtime alone keeps the provider's session and
// task ids and resolves a targeted stop through them.

// EvBackgroundTaskState is one durable lifecycle record for a background task.
const EvBackgroundTaskState = "background_task_state"

const (
	asyncTaskStopMethod = "_session/async_task/stop"
	maxOpenTasks        = 128
	maxTerminalTasks    = 32
	maxTaskName         = 200
	taskStopTimeout     = 10 * time.Second
)

var (
	// ErrBackgroundTaskControlUnavailable: this session negotiated no targeted
	// background-task stop, or its runtime has none (TS-03.R44).
	ErrBackgroundTaskControlUnavailable = errors.New("runtime: background task control is not available for this agent")
	// ErrUnknownBackgroundTask: no running task of that id in this generation.
	ErrUnknownBackgroundTask = errors.New("runtime: no running background task with that id")
	// ErrBackgroundTaskStopRefused: the runtime declined or failed the stop; the
	// task keeps its last state and the request may be retried.
	ErrBackgroundTaskStopRefused = errors.New("runtime: the agent could not stop that background task")
)

// BackgroundTaskControlRefusal classifies a definitive lack of Stop support
// after this live session originally offered it.
type BackgroundTaskControlRefusal struct {
	Reason state.BackgroundTaskStopReason
}

func (e *BackgroundTaskControlRefusal) Error() string {
	if e.Reason == state.BackgroundTaskStopCodexCLIUnsupported {
		return "The installed Codex CLI does not support background Stop. Update Codex. Chuck checks again on the next start or resume."
	}
	return "This session's adapter does not support background Stop."
}

func (e *BackgroundTaskControlRefusal) Unwrap() error { return ErrBackgroundTaskControlUnavailable }

// BackgroundTaskData is a background task's lifecycle payload. TaskID and
// ToolCallID are Chuck-normalized (activity-scoped for a child).
type BackgroundTaskData struct {
	TaskID     string `json:"task_id"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Name       string `json:"name,omitempty"`
	State      string `json:"state"` // running | completed | failed | stopped
	CanStop    bool   `json:"can_stop,omitempty"`
	Generation string `json:"generation,omitempty"`
}

// taskRef keeps a task's raw provider id. Its announcing session (root or a
// child) is not kept: both pinned adapters register tasks per root session and
// stop only through it (TASK-STOP-1), so Stop always addresses as.sessionID.
type taskRef struct {
	rawID        string
	scope        activityScope
	running      bool
	canStop      bool
	stopping     bool
	terminalSeen bool
	done         chan struct{}
}

// onAsyncTaskUpdate handles async-task lifecycle updates, reporting whether
// params was one. A duplicate (replayed) announcement or terminal update is
// dropped so one provider task yields one row per state (INV §16, FS-05.R38).
func (c *ChatRuntime) onAsyncTaskUpdate(as *agentState, scope activityScope, params json.RawMessage) bool {
	var su struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			AsyncTaskID   string `json:"asyncTaskId"`
			ToolCallID    string `json:"toolCallId"`
			Name          string `json:"name"`
			State         string `json:"state"`
			CanStop       bool   `json:"canStop"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &su) != nil {
		return false
	}
	u := su.Update
	if u.SessionUpdate != "async_task_spawned" && u.SessionUpdate != "async_task_state_update" {
		return false
	}
	if u.AsyncTaskID == "" || len(u.AsyncTaskID) > 448 {
		return true
	}
	id := scope.toolCallID(u.AsyncTaskID)
	data := BackgroundTaskData{TaskID: id, ToolCallID: scope.toolCallID(u.ToolCallID)}

	as.mu.Lock()
	if as.stopping || as.stopped {
		as.mu.Unlock()
		return true
	}
	if as.adapter.Type() == antigravityBackendType {
		data.Generation = as.generation
	}
	ref, known := as.tasks[id]
	switch u.SessionUpdate {
	case "async_task_spawned":
		if known || as.openTasks >= maxOpenTasks {
			as.mu.Unlock()
			return true
		}
		if as.tasks == nil {
			as.tasks = map[string]*taskRef{}
		}
		as.tasks[id] = &taskRef{rawID: u.AsyncTaskID, scope: scope, running: true, canStop: u.CanStop, done: make(chan struct{})}
		as.openTasks++
		data.State, data.Name, data.CanStop = "running", strutil.ClipRunes(u.Name, maxTaskName), u.CanStop
	default:
		state, terminal := taskStateFor(u.State)
		if !known || !ref.running || ref.terminalSeen || !terminal {
			as.mu.Unlock()
			return true
		}
		ref.terminalSeen = true
		data.State = state
	}
	as.mu.Unlock()
	_, committed := c.emitChecked(as, scope, EvBackgroundTaskState, data, false)
	if ref != nil {
		as.mu.Lock()
		if committed || data.Generation == "" {
			ref.running = false
			as.openTasks--
			as.finishedTasks = append(as.finishedTasks, id)
			if len(as.finishedTasks) > maxTerminalTasks {
				delete(as.tasks, as.finishedTasks[0])
				as.finishedTasks = as.finishedTasks[1:]
			}
		}
		close(ref.done)
		as.mu.Unlock()
	}
	c.republishLive(as) // the card's running count (TS-04.R104)
	return true
}

func taskStateFor(state string) (string, bool) {
	switch state {
	case "completed", "failed", "stopped":
		return state, true
	}
	return "", false
}

type BackgroundTaskTarget struct {
	TaskID        string `json:"task_id"`
	ActivityID    string `json:"activity_id"`
	Generation    string `json:"generation"`
	QualifiedOnly bool   `json:"-"` // paired phones use only the TS-04.R134 route
}

func (c *ChatRuntime) StopBackgroundTask(ctx context.Context, agentID, taskID string) error {
	return c.StopBackgroundTaskTarget(ctx, agentID, BackgroundTaskTarget{TaskID: taskID})
}

// StopBackgroundTaskTarget uses the captured transport. On Antigravity, both
// an accepted response and correlated durable terminal evidence settle Stop.
func (c *ChatRuntime) StopBackgroundTaskTarget(ctx context.Context, agentID string, target BackgroundTaskTarget) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}
	strict := as.adapter.Type() == antigravityBackendType
	if target.QualifiedOnly && !strict {
		return ErrBackgroundTaskControlUnavailable
	}
	check := func(ref *taskRef) error {
		if as.stopping || as.stopped || (strict && (target.Generation == "" || target.Generation != as.generation)) {
			return ErrUnknownBackgroundTask
		}
		if !as.caps.BackgroundTaskStop {
			if reason := as.caps.BackgroundTaskStopReason; reason != "" {
				return &BackgroundTaskControlRefusal{Reason: reason}
			}
			return ErrBackgroundTaskControlUnavailable
		}
		if ref == nil || !ref.running || (strict && (!ref.canStop || ref.scope.ActivityID != target.ActivityID)) {
			return ErrUnknownBackgroundTask
		}
		// The provider already reported a terminal state. If its journal
		// write did not commit, preserve the projection and never resend Stop.
		if ref.terminalSeen {
			return ErrBackgroundTaskStopRefused
		}
		return nil
	}
	as.mu.Lock()
	ref := as.tasks[target.TaskID]
	err = check(ref)
	session, transport := as.sessionID, as.transport
	as.mu.Unlock()
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, taskStopTimeout)
	defer cancel()
	claimed := false
	if strict {
		defer func() {
			if claimed {
				as.mu.Lock()
				ref.stopping = false
				as.mu.Unlock()
			}
		}()
	}
	beforeWrite := func() error {
		as.mu.Lock()
		defer as.mu.Unlock()
		if as.tasks[target.TaskID] != ref || as.sessionID != session || as.transport != transport {
			return ErrUnknownBackgroundTask
		}
		if err := check(ref); err != nil {
			return err
		}
		if strict {
			if ref.stopping {
				return ErrBackgroundTaskStopRefused
			}
			ref.stopping, claimed = true, true
		}
		return nil
	}
	res, err := transport.CallBeforeWrite(callCtx, asyncTaskStopMethod, map[string]any{"sessionId": session, "asyncTaskId": ref.rawID}, beforeWrite)
	if err != nil {
		if errors.Is(err, ErrUnknownBackgroundTask) || errors.Is(err, ErrBackgroundTaskControlUnavailable) {
			return err
		}
		var refusal *rpcError
		if !strict && errors.As(err, &refusal) && refusal.Code == -32601 {
			reason := state.BackgroundTaskStopAdapterUnsupported
			var data struct {
				Method string                         `json:"method"`
				Reason state.BackgroundTaskStopReason `json:"chuckReason"`
			}
			if as.adapter.Type() == "codex-acp" && json.Unmarshal(refusal.Data, &data) == nil &&
				data.Method == asyncTaskStopMethod && data.Reason == state.BackgroundTaskStopCodexCLIUnsupported {
				reason = data.Reason
			}
			as.mu.Lock()
			ownsSession := as.sessionID == session && as.transport == transport && !as.stopping && !as.stopped
			withdraw := ownsSession && as.caps.BackgroundTaskStop
			if withdraw {
				as.caps.BackgroundTaskStop = false
				as.caps.BackgroundTaskStopReason = reason
			}
			reason = as.caps.BackgroundTaskStopReason
			as.mu.Unlock()
			if withdraw {
				slog.Warn("runtime: background Stop unsupported", "agent", boundedMessageIdentity(agentID),
					"generation", as.generation, "method", asyncTaskStopMethod, "rpc_code", refusal.Code, "reason", reason)
				if updated, err := c.store.DisableRunningBackgroundTaskStop(agentID, as.generation, session, reason); err != nil {
					slog.Warn("runtime: publish unavailable background task control", "agent", boundedMessageIdentity(agentID), "err", err)
				} else if updated {
					c.touchState(agentID)
				}
			}
			if ownsSession && reason != "" {
				return &BackgroundTaskControlRefusal{Reason: reason}
			}
			return ErrBackgroundTaskControlUnavailable
		}
		return fmt.Errorf("%w: %v", ErrBackgroundTaskStopRefused, err)
	}
	var body struct {
		Stopped bool `json:"stopped"`
	}
	if json.Unmarshal(res, &body) != nil || !body.Stopped {
		return ErrBackgroundTaskStopRefused
	}
	if strict {
		select {
		case <-ref.done:
			as.mu.Lock()
			running := ref.running
			as.mu.Unlock()
			if running {
				return ErrBackgroundTaskStopRefused
			}
		case <-as.ctx.Done():
			return ErrBackgroundTaskStopRefused
		case <-callCtx.Done():
			return ErrBackgroundTaskStopRefused
		}
	}
	return nil
}
