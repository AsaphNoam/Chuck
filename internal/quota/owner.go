// Package quota owns automatic quota recovery and manual supersession.
package quota

import (
	"context"
	"log/slog"
	"sync"
	"time"

	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type Policy struct {
	Enabled    bool
	TaskBudget int
}

// Effects connect quota decisions to the owners of config, runtime, rooms and
// publication. LockConfig returns a release function for the current lease.
type Effects struct {
	LockConfig          func() func()
	ReadPolicy          func() (Policy, error)
	ProjectArchiveGate  func(project, message string) *runtime.APIError
	ClaimLifecycle      func(string) bool
	ReleaseLifecycle    func(string)
	AcquireAgentStart   func(project, agent string) *runtime.APIError
	ReleaseAgentStart   func(project, agent string)
	Resume              func(context.Context, string, func(backendType string) error, func(string) error) *runtime.APIError
	StopFailedResume    func(agent, generation string) error
	ResumeBackendType   func(backendID string) (string, error)
	Generation          func(string) string
	Owns                func(string) bool
	StartActivation     func(context.Context, string, string, func(string) error) (bool, error)
	ReconsiderChatQueue func(agent, generation string)
	CurrentSelection    func(agent, generation, route string) state.AntigravityQuotaSelection
	CheckSpec           func(string) (runtime.QuotaCheckSpec, error)
	LiveCheckSelection  func(string) (runtime.QuotaCheckSpec, bool)
	SnapshotReset       func(agent, model string, since time.Time) *time.Time
	RunCheck            func(context.Context, runtime.QuotaCheckSpec) runtime.QuotaCheckOutcome
	DisposeCheck        func(context.Context, runtime.QuotaCheckSpec, string) error
	BeginRoomTurn       func(state.ThinkTankDetail, state.ThinkTankBegin) (state.ThinkTankAttempt, error)
	AbandonRoomStart    func(string, *state.ThinkTankAttempt, error)
	RetireCapture       func(agent, generation, turn string)
	ClearBlock          func(agent, generation, turn string)
	Touch               func(string) error
	PublishRoom         func(state.ThinkTankDetail)
	KickRooms           func()
	PublishTaskCapacity func()
	PublishRecovery     func(agent, request string)
	AppendNotice        func(agent, generation, turn string, notice runtime.NoticeData) (runtime.Event, error)
	CommitInactive      func(string, runtime.CommitRequest) (runtime.Observation, error)
	IndexNotice         func(state.QuotaIntent, runtime.Event) error
	ReconcileNotice     func(state.QuotaIntent, runtime.Event, persistindex.TranscriptCounters) error
	AfterAdmission      func(string)
}

type Owner struct {
	stateStore *state.Store
	home       string
	log        *slog.Logger
	busyRetry  time.Duration
	effects    Effects

	policyMu     sync.Mutex
	actionMu     sync.Mutex
	actions      map[string]bool
	due          quotaDueDispatch
	checks       quotaCheckSettlement
	continuation quotaContinuationSettlement
	turns        quotaTurnSettlement
}

func New(store *state.Store, home string, log *slog.Logger, busyRetry time.Duration, effects Effects) *Owner {
	o := &Owner{stateStore: store, home: home, log: log, busyRetry: busyRetry, effects: effects}
	touch := func(id string) { _ = effects.Touch(id) }
	o.due = quotaDueDispatch{
		store: store, log: log, touch: touch, claimActions: o.claimActions, busyRetry: busyRetry,
		slots: make(chan struct{}, state.MaxQuotaDueBatch),
		lockAutomaticPolicy: func() (bool, error, func()) {
			release := o.lockAutomaticPolicy()
			policy, err := effects.ReadPolicy()
			return policy.Enabled, err, release
		},
	}
	o.checks = quotaCheckSettlement{
		store: store, log: log, touch: touch,
		checkSpec: effects.CheckSpec, runCheck: effects.RunCheck, disposeSession: effects.DisposeCheck,
	}
	o.continuation = quotaContinuationSettlement{
		store: store, log: log, touch: effects.Touch,
		persistNotice: o.persistQuotaNotice,
		ownsGeneration: func(agentID, generation string) bool {
			return effects.Owns != nil && effects.Owns(agentID) && effects.Generation(agentID) == generation
		},
		publishRecoveryChange: effects.PublishRecovery,
	}
	o.turns = quotaTurnSettlement{
		store: store, continuation: &o.continuation,
		// Terminal settlement already holds the runtime turn gate.
		lockPolicy: func() (bool, error, func()) {
			release := effects.LockConfig()
			policy, err := effects.ReadPolicy()
			return policy.Enabled, err, release
		},
		currentSelection: effects.CurrentSelection, retireCapture: effects.RetireCapture,
		publishRoom: effects.PublishRoom, publishAgents: o.publishAgents,
	}
	return o
}

func (o *Owner) lockAutomaticPolicy() func() {
	o.policyMu.Lock()
	unlockConfig := o.effects.LockConfig()
	return func() {
		unlockConfig()
		o.policyMu.Unlock()
	}
}

// WithPolicyChange serializes a settings save with automatic admission.
func (o *Owner) WithPolicyChange(change func()) {
	o.policyMu.Lock()
	defer o.policyMu.Unlock()
	change()
}

// CancelDisabled runs while WithPolicyChange holds the policy lease.
func (o *Owner) CancelDisabled() (cancelErr, publishErr error) {
	ids, err := o.stateStore.CancelPendingQuotas()
	if err != nil {
		return err, nil
	}
	return nil, o.publishAgents(ids)
}

func (o *Owner) BlocksAgent(agentID string) (bool, error) {
	decision, err := o.stateStore.DecideTurnAdmission(state.TurnAdmissionRequest{AgentID: agentID, Check: state.AdmitWithQuotaGate})
	return err == nil && !decision.Allowed, err
}

func (o *Owner) SettleTurn(agentID, generation, turnID string, evidence *runtime.QuotaEvidence, successful bool) error {
	return o.turns.settleTurn(agentID, generation, turnID, evidence, successful)
}

func (o *Owner) ConfirmProgress(ev runtime.Event) error {
	return o.continuation.confirmProgress(ev)
}

func (o *Owner) Repair(ctx context.Context) error {
	return o.continuation.repair(ctx)
}

func (o *Owner) Recover(ctx context.Context) error {
	return o.continuation.recoverQuotaAtStartup(ctx)
}

// ClaimDue validates and claims a due intent before a continuation or check.
func (o *Owner) ClaimDue(intent state.QuotaIntent) (state.QuotaIntent, bool) {
	return o.due.claimDueQuota(intent)
}
