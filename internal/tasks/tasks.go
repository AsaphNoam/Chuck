package tasks

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	DispatchInterval = 2 * time.Second

	// DispatchBatch bounds the ready scan and admitted workers.
	DispatchBatch       = 8
	MaxNameRunes        = 200
	MaxInstructionRunes = 16000
	MaxAttachments      = 32
)

// TargetWorkspaceMismatch is the bounded refusal for run work aimed at an agent
// in another checkout, with both recoveries (FS-14.R95, TS-09.R63).
const TargetWorkspaceMismatch = "that agent works in a different checkout than this pipeline run; launch a new agent for this run by naming a role, or choose an agent in the run's checkout"

type taskStartLock struct {
	mu   sync.Mutex
	refs int
}

// Owner holds the task decision cycle and its admission and task-start guards.
type Owner struct {
	taskAdmission
	taskProgression
	taskStartRecovery
	taskCleanup
	taskExits
	store          *state.Store
	log            *slog.Logger
	effects        Effects
	taskStartMu    sync.Mutex
	taskStartLocks map[string]*taskStartLock
}

type Dependencies struct {
	Store   *state.Store
	Log     *slog.Logger
	Effects Effects
}

// Effects supplies task-scoped execution, settings and publication operations.
type Effects struct {
	Budget                   func() int
	LockSettings             func() func()
	BeforeAdmission          func()
	NewAttemptID             func() string
	QuotaBlocksAgent         func(string) (bool, error)
	Generation               func(string) string
	ClaimLifecycle           func(string) bool
	ReleaseLifecycle         func(string)
	OrchestratorInstructions func(state.Task) (string, error)
	Launch                   func(context.Context, state.Task, string, string) *runtime.APIError
	StartAssignment          func(string, string) error
	StopClaimed              func(context.Context, string) error
	StopExecution            func(context.Context, string, string, bool, string) (bool, error)
	ReportMode               func(string, string) (bool, bool)
	Activate                 func(context.Context, state.Activation, string) (bool, bool)
	WakeCandidate            func(string) (bool, *runtime.APIError)
	Wake                     func(context.Context, state.Activation, string, string) (bool, bool, *runtime.APIError)
	AssignmentContext        func(state.Task) (map[string]any, error)
	BorrowedSettled          func(string, string, string) (bool, error)
	CancelBorrowed           func(context.Context, string, string, string) (bool, error)
	Reap                     func(context.Context, string, string) error
	Publish                  func(state.Task)
	PublishPipelineOwner     func(string)
	RecoverParkedStage       func(state.Task)
	DispatchCommitted        func()
	ReconcilePipeline        func(state.Task)
	HasPipeline              func() bool
	RecoverStage             func(string, string, bool)
	PauseInterruptedOwner    func(string, string)
}

func New(d Dependencies) *Owner {
	s := &Owner{store: d.Store, log: d.Log, effects: d.Effects, taskStartLocks: make(map[string]*taskStartLock)}
	s.taskAdmission = taskAdmission{
		store: d.Store, log: d.Log,
		budget: d.Effects.Budget, plan: s.PlanTaskStart, admit: s.admitReadyTask, publish: d.Effects.Publish,
		start: s.StartAdmittedTask, abandon: func(task state.Task) { s.deferTaskStart(task, "read back admission") },
		saturated: s.startsSaturated, slots: make(chan struct{}, DispatchBatch),
	}
	s.taskProgression = taskProgression{
		store: d.Store, log: d.Log, publish: d.Effects.Publish,
		recoverParkedStage: d.Effects.RecoverParkedStage, dispatchCommitted: d.Effects.DispatchCommitted,
		tryLockStart: s.tryLockTaskStart, stopOwned: s.StopTaskRuntime,
	}
	s.taskStartRecovery = taskStartRecovery{
		store: d.Store, log: d.Log, tryLockStart: s.tryLockTaskStart, reap: d.Effects.Reap,
		publishInterruption: s.publishRestartInterruption, publishUnsuccessfulStart: s.taskProgression.publishUnsuccessfulStart,
	}
	s.taskCleanup = taskCleanup{
		store: d.Store, log: d.Log, lockStart: s.LockStart, stopOwned: s.StopTaskRuntime,
		borrowedSettled: d.Effects.BorrowedSettled, cancelBorrowed: d.Effects.CancelBorrowed, publish: d.Effects.Publish,
		publishRelease: func(task state.Task) { d.Effects.Publish(s.Reread(task)) },
		publishYield:   s.publishAndDispatchReady, reconcilePipeline: d.Effects.ReconcilePipeline,
	}
	return s
}

// RetryStarts settles what earlier starts and exits still owe before the tick
// admits new work against the capacity they hold.
func (s *Owner) RetryStarts(ctx context.Context) {
	s.taskStartRecovery.retry(ctx)
	s.retryTaskStarts(ctx)
	s.retryTaskExits(ctx)
}

func (s *Owner) WaitForStarts()       { s.workers.Wait() }
func (s *Owner) StartsInFlight() bool { return len(s.slots) != 0 }

func (s *Owner) PendingStartSettlements() int {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return len(s.unsettledStarts)
}

// rereadTask re-reads a task after an effect that may have changed it, falling
// back to what the caller already holds.
func (s *Owner) Reread(task state.Task) state.Task {
	if fresh, err := s.store.ReadTask(task.TaskID); err == nil {
		return fresh
	}
	return task
}

// StartClaimants counts the current holder and callers waiting for a task start.
func (s *Owner) StartClaimants(taskID string) int {
	s.taskStartMu.Lock()
	defer s.taskStartMu.Unlock()
	if lock := s.taskStartLocks[taskID]; lock != nil {
		return lock.refs
	}
	return 0
}

// WaitForTasks records the watch and yield together in the state transaction.
func (s *Owner) WaitForTasks(agentID, generation, executionHandle string, observations []state.TaskWaitObservation) ([]state.TaskWaitChange, state.Task, error) {
	return s.store.WaitForTasks(agentID, generation, executionHandle, observations)
}
