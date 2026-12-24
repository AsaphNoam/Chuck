package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AsaphNoam/Chuck/internal/agentknowledge"
	"github.com/AsaphNoam/Chuck/internal/backend/credcheck"
	"github.com/AsaphNoam/Chuck/internal/bus"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/hooks"
	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/remote"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// onboardingCacheEntry caches a cred-check result for the default backend/model
// to avoid re-probing on every /api/config poll. TTL is ~60s per §3.6.
type onboardingCacheEntry struct {
	result  credcheck.CredResult
	backend string
	model   string
	expires time.Time
}

const onboardingCacheTTL = 60 * time.Second

// ShutdownTimeout bounds graceful quiescence after the context is cancelled.
const ShutdownTimeout = 5 * time.Second

const shutdownTimeout = ShutdownTimeout

// Server owns the HTTP lifecycle and its dependencies.
type Server struct {
	// OnReady runs once the loopback listener is bound and required startup
	// recovery is complete; its error stops the server. OnClosing runs on
	// every listener close before the port is released (TS-01.R55).
	OnReady   func() error
	OnClosing func() error

	configStore *config.Store
	stateStore  *state.Store
	stateMgr    *state.Manager
	eventBus    *bus.Bus
	recencyScan chan struct{}
	registry    *runtime.Registry
	// lifetime ends when shutdown begins. It bounds background work, including
	// task starts that outlive the request that committed them (TS-10.R17).
	// End it through beginShutdown, never by calling cancelLifetime alone.
	lifetime       context.Context
	cancelLifetime context.CancelFunc
	// taskGeneration is the task dispatcher's generation lookup. Tests replace
	// it to cover a runtime disappearing between wake and durable confirmation.
	taskGeneration func(string) string
	terminal       *terminal.Runtime
	// antigravityTerminal is the one Antigravity terminal evidence source for
	// display, the lifecycle claim and execution. Production leaves it nil.
	antigravityTerminal  terminal.AntigravityEvidence
	cfg                  config.Config
	log                  *slog.Logger
	browserDiag          browserDiagLimiter
	knowledge            agentknowledge.Installation
	permissionMu         sync.Mutex
	permissionTools      map[string]string
	heldPermissions      map[string]runtime.Event // live requests whose record did not commit (TS-03.R73)
	peerStopMu           sync.Mutex
	peerStopRequesters   map[string]bool // requesters with an outstanding peer Stop (TS-04.R94)
	attachmentMu         sync.Mutex
	attachmentBusy       map[string]bool
	attachmentStartupErr error

	indexer           *persistindex.Indexer
	messaging         *messaging.Server
	sidecarRetrieval  *sidecarRetrieval // attempt-scoped read-only retrieval (TS-15.R4)
	pipelineMgr       *pipeline.Manager
	pipelineTemplates *pipeline.TemplateStore
	sourceMgr         *configsource.Manager
	activationCh      chan string
	// activationSlots bounds mail activations in flight across sweeps (TS-01.R20).
	activationSlots chan struct{}
	// taskStartSlots bounds task starts in flight across dispatch passes. The
	// budget bounds runtimes; this bounds workers (TS-10.R3, R17).
	taskStartSlots chan struct{}
	// ownerStallNudgeOff lets fixtures whose fake owners never report keep a
	// stage open; production always continues stalled owners (TS-09.R70).
	ownerStallNudgeOff bool
	// pipelineRecoveryAfter is the dispatcher's rotating visit cursor.
	pipelineRecoveryAfter string
	parkedTaskAfter       string // task dispatcher cursor
	roomPhaseAfter        string // room dispatcher cursor
	quotaStartSlots       chan struct{}
	quotaDueAfter         time.Time // task dispatcher cursor, advanced for each visited intent
	quotaDueAfterAgent    string
	quotaControlMu        sync.Mutex
	quotaActionMu         sync.Mutex
	quotaActions          map[string]bool
	// quotaChecks marks agents with an isolated check running in this process;
	// quotaCleanupTried rate-limits exact probe cleanup retries (TS-10.R47).
	// quotaChecked holds each agent's last ready check selection fingerprint
	// (by episode) for continuation revalidation; quotaCleanupSpecs keeps the
	// exact selection that created each probe session (TS-10.R46/R47).
	quotaCheckMu       sync.Mutex
	quotaChecks        map[string]bool
	quotaCleanupTried  map[string]time.Time
	quotaCleanupCursor string // last visited agent, including skipped/failed cleanup rows
	quotaCleanupBusy   bool   // a cleanup sweep runs off the shared dispatch loop
	quotaChecked       map[string]string
	quotaCleanupSpecs  map[string]runtime.QuotaCheckSpec
	// Fixture verifier for R131. A native verifier needs its own FS-09.A61
	// qualification for each route. Empty generation denotes frozen Resume.
	antigravityQuotaSelection func(agentID, generation, route string) state.AntigravityQuotaSelection
	// thinkTankKick nudges the Think Tank progression dispatcher.
	thinkTankKick chan struct{}
	// thinkTankSlots bounds rooms progressing at once; thinkTankRooms keeps
	// each room serial, and thinkTankMissed re-kicks after a skipped room.
	thinkTankSlots  chan struct{}
	thinkTankRoomMu sync.Mutex
	thinkTankRooms  map[string]struct{}
	thinkTankMissed bool
	// thinkTankOpeningSlots bounds concurrent opening starts process-wide
	// (TS-14.R23).
	thinkTankOpeningSlots chan struct{}
	// thinkTankCaptures maps an agent to its running room attempt capture.
	thinkTankCaptureMu sync.Mutex
	thinkTankCaptures  map[string]*thinkTankCapture
	// thinkTankFailures retains attempt failures whose transition has not
	// committed yet, also under thinkTankCaptureMu.
	thinkTankFailures map[thinkTankAttemptKey]string
	// taskStartMu protects taskStartLocks. The locks themselves are per task, so
	// unrelated task launches retain the configured concurrency (INV §5).
	taskStartMu    sync.Mutex
	taskStartLocks map[string]*taskStartLock
	// Recovery can wake waiters and request immediate dispatch before
	// the periodic dispatcher starts. Leave those rows ready until publication.
	recovering               atomic.Bool
	taskSweepMu              sync.Mutex
	taskSweepAfter           state.ReadyTaskCursor
	taskSweepCapacityBlocked bool
	mailSweepMu              sync.Mutex
	mailSweepAfter           state.Activation
	// startupStartRetries contains only reservations whose startup reap failed;
	// live admissions never enter this set.
	startupStartRetries    map[string]string
	startupStartRetryOrder []string

	hookMu      sync.Mutex
	hookTokens  map[string]string // agent_id -> per-launch hook token (Phase 2 persists these)
	mcpCleanups map[string]func()

	// switchMu guards switching: the set of agents with an in-flight
	// switch-runtime (techspec §5.4 per-agent switch lock). A concurrent switch
	// for the same agent → 409 switch_in_progress.
	switchMu  sync.Mutex
	switching map[string]bool

	// lifecycleMu guards lifecycleBusy: the set of agents with an in-flight
	// exclusive lifecycle transition (TS-01.R16). Explicit resume, both wake paths,
	// and Stop take it before any registration side effect, so a losing racer never
	// replaces or tears down the winner's agent-keyed artifacts. Stop belongs here
	// because the registry's in-progress nil sentinel is indistinguishable from
	// "no handle": without the claim, a Stop landing inside a wake tore down the
	// wake's hook token, MCP session, and hook-settings file while the resume ran
	// on to report success (INV §4).
	//
	// lifecycleClosed/lifecycleWG let shutdown quiesce this set: a mail activation
	// resumes a stopped recipient from a detached goroutine, so the registry must
	// not be snapshotted and cleared while such a transition is mid-flight (INV
	// §4/§9). Add happens only under lifecycleMu after the closed check.
	lifecycleMu   sync.Mutex
	lifecycleBusy map[string]chan struct{}
	// providerModels holds each agent's latest unrecorded provider model
	// report; one worker per agent drains it in order (TS-04.R118).
	providerModelMu sync.Mutex
	providerModels  map[string]runtime.ModelObservation
	lifecycleClosed bool
	lifecycleWG     sync.WaitGroup
	// editControls holds each running Edit's Stop/Cancel control until its
	// worker releases the lifecycle claim (TS-01.R51). Guarded by lifecycleMu.
	editControls map[string]*editControl
	forkControls map[string]*forkControl
	// startCheckouts names the canonical checkout each claimed start entered,
	// until its claim releases after durable registration; removingCheckouts
	// refuses new starts there while a removal runs (TS-12.R15, INV §5).
	startCheckouts    map[string]string
	removingCheckouts map[string]bool

	// pickerMu guards pickerBusy: the process-wide claim that keeps at most one
	// macOS folder panel open (TS-03.R26). It is a single flag, not a per-key
	// map, because the panel is a per-machine resource — a second one would
	// compete for the same screen and pointer.
	pickerMu   sync.Mutex
	pickerBusy bool

	archiveMu          sync.Mutex
	projectArchiving   map[string]bool
	projectStartLeases map[string]int
	agentArchiving     map[string]bool
	agentStartLeases   map[string]int
	projectTransitions map[string]int
	archiveChanged     chan struct{}

	// credCheck is the credential probe function; defaults to credcheck.Check.
	// Tests inject a stub so real network/CLI calls are avoided.
	credCheck func(ctx context.Context, bk config.Backend, model config.Model, mergedEnv map[string]string) credcheck.CredResult
	// writeProject is the final project-config publication seam. Archive tests
	// inject a failure here to verify exact SQLite compensation.
	writeProject func(string, config.Project) error
	// writeConfig is the global-config publication seam. Config endpoint tests
	// inject a failure here to verify an optimistic appearance choice is not
	// published durably when the atomic rewrite fails.
	writeConfig func(config.Config) error
	// setAgentsArchived is the durable archive-flag seam. Transition tests block
	// it to prove competing idempotent actions still join the exclusive claim.
	setAgentsArchived func([]string, bool) error
	// restoreAgentArchiveStates is the cross-store compensation seam. Tests
	// inject a second failure to verify the durable fallback is published and
	// both causes are reported.
	restoreAgentArchiveStates func(map[string]bool) error

	// pickDirectory is the folder-panel seam; it defaults to the real osascript
	// runner. Tests inject a deterministic stub so no suite ever opens a panel
	// and blocks on a human (TS-03.R26).
	pickDirectory func(ctx context.Context) (path string, cancelled bool, err error)

	// openBrowserFile lets route tests observe launches without opening native apps.
	openBrowserFile func(string) error
	// revealFile lets route tests observe Finder reveals without opening Finder.
	revealFile func(string) error
	// afterQuotaAdmission runs after a quota continuation's provider boundary
	// commits; tests race a Stop there. Nil in production.
	afterQuotaAdmission func(agentID string)
	// beforeFollowUpPublication lets tests change the origin or cancel the
	// attempt after the isolated runtime has returned and settled.
	beforeFollowUpPublication func(runtime.SidecarOutcome)

	// primerSummarizer is the one-shot target-backend summary seam for backend
	// switches. The default implementation is gated until live CLI invocation is
	// confirmed; tests inject deterministic behavior.
	primerSummarizer primerSummarizer

	// onboardingCacheMu guards onboardingCache.
	onboardingCacheMu sync.Mutex
	onboardingCache   *onboardingCacheEntry

	// worktreeMu guards worktreeLocks: the per-project claim on recreating a
	// missing owned checkout through setup completion. Starts join even after
	// the directory appears, and only one may run `git worktree add` at that path
	// (TS-12.R4, INV §5). The locks are per project so unrelated projects still
	// recreate in parallel.
	worktreeMu    sync.Mutex
	worktreeLocks map[string]*worktreeLock

	// repoBackedMu guards repoBackedCache: the memoized "is this cwd inside a Git
	// working tree" answer that keeps the projects list free of subprocesses
	// (TS-12.R6). Entries expire on a short TTL and are dropped when a project
	// definition is written.
	repoBackedMu    sync.Mutex
	repoBackedCache map[string]repoBackedEntry

	// catalogMu serializes every read-modify-write of backends.json: the
	// whole-document PUT, the item-scoped POST create, and an enabled source
	// bind's target-scoped model merge (TS-07.R17/R18). Without it a create and
	// a full save can each write a catalog that erases the other's entry.
	catalogMu                 sync.Mutex
	sourceCatalogItems        map[string]string // under catalogMu, for process-local preview consent
	antigravityConfigEvidence *antigravityConfigEvidence

	// providerObs holds the last accepted Refresh provider observation per
	// configured backend/model (TS-04.R72). Response metadata only: never
	// persisted, discarded on any catalog change.
	providerObsMu  sync.Mutex
	providerObs    map[string]providerObservation
	providerChecks map[string]bool

	// configMu serializes read-modify-write of config.json across PUT
	// /api/config and PUT /api/remote so neither erases the other's field.
	configMu sync.Mutex
	// Follow-up formulation state (TS-16.R7); created on first use.
	followUpOnce sync.Once
	followUpRT   *followUpRuntime

	// remote is the optional remote-control subsystem (TS-13.R1). newRemoteNode
	// is its node factory seam; tests inject a fake tailnet node.
	remote        *remote.Manager
	newRemoteNode func() (remote.Node, error)
	remoteDevices *remoteDevices
	remotePairing *remotePairing

	// keepAwake is the idle-sleep assertion owned by runKeepAwake (TS-13.R13).
	keepAwake      *remote.KeepAwake
	keepAwakeNudge chan struct{}
	// pushSend delivers one Web Push; tests inject a fake push service.
	pushSend pushSendFunc
}

type taskStartLock struct {
	mu   sync.Mutex
	refs int
}

// New constructs a Server. The config supplies the port; the stores back the data
// handlers; the registry drives agent runtimes; the logger is used by middleware.
func New(cfgStore *config.Store, stateStore *state.Store, registry *runtime.Registry, cfg config.Config, log *slog.Logger, knowledge ...agentknowledge.Installation) *Server {
	if log == nil {
		log = slog.Default()
	}
	eventBus := bus.New()
	stateMgr := state.NewManager(stateStore, eventBus)
	ix := persistindex.New(stateStore.DB())
	msg := messaging.New(stateStore, log)
	messageBudgetProvider := func() int {
		current, err := cfgStore.ReadConfig()
		if err != nil || current.MessageBudgetPerTurn <= 0 {
			return config.DefaultConfig().MessageBudgetPerTurn
		}
		return current.MessageBudgetPerTurn
	}
	msg.SetBudgetProvider(messageBudgetProvider)
	activationCh := make(chan string, 32)
	touch := func(agentID string) {
		if _, err := stateMgr.Touch(agentID); err != nil {
			log.Debug("state touch failed", "agent", agentID, "err", err)
		}
	}
	var term *terminal.Runtime
	if registry != nil {
		registry.SetMessageBudgetProvider(messageBudgetProvider)
		registry.SetPersistence(cfgStore.Home(), func(home, agentID string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
			return transcript.Open(home, agentID, meta)
		}, ix)
		registry.SetStateTouch(touch)
		stateMgr.SetSubscriptionQuotaProvider(func(agentID, _ string) *state.SubscriptionQuota {
			return registry.SubscriptionQuota(agentID)
		})
		// History health is persisted outside the transcript and surfaced by
		// the agent's state_update, never by appending to the failing log
		// (FS-03.R99, TS-03.R73).
		registry.Journals().SetHealth(historyHealthStore{stateStore}, func(agentID string, _ runtime.HistoryHealth) {
			touch(agentID)
		})
		// Construct + register the terminal runtime here (it lives in a subpackage
		// that imports runtime, so the Registry can't build it without an import
		// cycle — see Registry.SetTerminalRuntime). Wire its state-touch the same
		// way the chat runtime is wired.
		term = terminal.New(stateStore)
		term.SetStateTouch(touch)
		// Wire durable persistence the same way the chat runtime is wired (above), so
		// a terminal agent gets a sessions row + transcript on Start/Resume and is a
		// first-class archive/resume citizen (Finding 7).
		term.SetPersistence(cfgStore.Home(), func(home, agentID string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
			return transcript.Open(home, agentID, meta)
		}, ix)
		registry.SetTerminalRuntime(term)
	}
	msg.SetMessageInsertedSink(func(fromAgentID, toAgentID string, wake bool) {
		if wake {
			select {
			case activationCh <- toAgentID:
			default:
			}
		}
		// Touch publishes a state_update (via the manager's bus publisher) for
		// both ends, carrying the recipient's recomputed unread_messages badge.
		if _, err := stateMgr.Touch(toAgentID); err != nil {
			log.Debug("touch recipient failed", "agent", toAgentID, "err", err)
		}
		if update, err := stateMgr.Touch(fromAgentID); err == nil {
			// Re-publish the sender with the outbound-pulse timestamp, which
			// recompute does not persist.
			update.LastSentAt = time.Now().UTC().Format(time.RFC3339)
			eventBus.PublishStateUpdate(update)
		}
	})
	// When an agent reads/deletes its mail, recompute + publish its state so the
	// unread_messages badge clears immediately (mirrors the send-side touch).
	msg.SetMessagesReadSink(touch)
	// Route budget breaches through the bus so the toast names the agent
	// (agent_name/address) like every other notification type.
	msg.SetBudgetExceededSink(eventBus.PublishBudgetExceeded)
	sourceMgr := newConfigSourceManager(cfgStore, eventBus)
	installedKnowledge := agentknowledge.Installation{}
	if len(knowledge) > 0 {
		installedKnowledge = knowledge[0]
	}
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	s := &Server{
		lifetime:                  lifetime,
		cancelLifetime:            cancelLifetime,
		configStore:               cfgStore,
		stateStore:                stateStore,
		stateMgr:                  stateMgr,
		eventBus:                  eventBus,
		recencyScan:               make(chan struct{}, 1),
		registry:                  registry,
		taskGeneration:            registry.Generation,
		terminal:                  term,
		indexer:                   ix,
		messaging:                 msg,
		sidecarRetrieval:          newSidecarRetrieval(contextref.New(stateStore, cfgStore.Home())),
		sourceMgr:                 sourceMgr,
		activationCh:              activationCh,
		activationSlots:           make(chan struct{}, messaging.ActivationBatch),
		taskStartSlots:            make(chan struct{}, taskDispatchBatch),
		quotaStartSlots:           make(chan struct{}, taskDispatchBatch),
		thinkTankKick:             make(chan struct{}, 1),
		thinkTankSlots:            make(chan struct{}, thinkTankProgressBatch),
		thinkTankRooms:            map[string]struct{}{},
		thinkTankOpeningSlots:     make(chan struct{}, thinkTankOpeningStartsTotal),
		thinkTankCaptures:         map[string]*thinkTankCapture{},
		thinkTankFailures:         map[thinkTankAttemptKey]string{},
		taskStartLocks:            map[string]*taskStartLock{},
		startupStartRetries:       map[string]string{},
		cfg:                       cfg,
		log:                       log,
		knowledge:                 installedKnowledge,
		permissionTools:           map[string]string{},
		heldPermissions:           map[string]runtime.Event{},
		peerStopRequesters:        map[string]bool{},
		hookTokens:                map[string]string{},
		mcpCleanups:               map[string]func(){},
		switching:                 map[string]bool{},
		lifecycleBusy:             map[string]chan struct{}{},
		editControls:              map[string]*editControl{},
		forkControls:              map[string]*forkControl{},
		startCheckouts:            map[string]string{},
		removingCheckouts:         map[string]bool{},
		projectArchiving:          map[string]bool{},
		projectStartLeases:        map[string]int{},
		agentArchiving:            map[string]bool{},
		agentStartLeases:          map[string]int{},
		projectTransitions:        map[string]int{},
		archiveChanged:            make(chan struct{}),
		credCheck:                 credcheck.Check,
		writeProject:              cfgStore.WriteProject,
		writeConfig:               cfgStore.WriteConfig,
		setAgentsArchived:         stateStore.SetAgentsArchived,
		restoreAgentArchiveStates: stateStore.RestoreAgentArchiveStates,
		pickDirectory:             pickDirectoryViaOSAScript,
		primerSummarizer:          defaultPrimerSummarizer,
		worktreeLocks:             map[string]*worktreeLock{},
		repoBackedCache:           map[string]repoBackedEntry{},
	}
	s.newRemoteNode = func() (remote.Node, error) {
		return remote.NewTSNetNode(filepath.Join(cfgStore.Home(), "remote", "tailscale"), remoteHostname, log)
	}
	stateMgr.SetHistoryActions(s.projectAntigravityHistory)
	if devRemoteNodeFactory != nil {
		s.newRemoteNode = devRemoteNodeFactory
	}
	s.remoteDevices = newRemoteDevices()
	s.remotePairing = &remotePairing{failures: map[string]*peerFailures{}}
	s.keepAwake = remote.NewKeepAwake(nil)
	s.keepAwakeNudge = make(chan struct{}, 1)
	s.pushSend = remote.SendPush
	s.remote = s.newRemoteManager()
	s.pipelineTemplates = pipeline.NewTemplateStore(cfgStore)
	s.pipelineMgr = pipeline.NewManager(stateStore, s.pipelineTemplates, s, s)
	msg.SetPipelineManager(s.pipelineMgr)
	// list_agents and send_message resolution both answer from the dashboard's
	// addressable set, which adds the stopped chat agents a message can wake
	// (FS-06.R22) to the running registry.
	msg.SetAddressableAgents(s.addressableAgents)
	msg.SetProjectAvailable(func(projectID string) (bool, error) {
		project, err := cfgStore.ReadProject(projectID)
		if err != nil {
			return false, err
		}
		return !project.Archived, nil
	})
	// Context links are their own plane: one in-process service over the same
	// state store and transcript home, supplied to the existing MCP server. It
	// gets no runtime, bus, or lifecycle handle, so no context operation can
	// start a model turn (TS-01.R22, FS-15.R10).
	msg.SetContextService(contextref.New(stateStore, cfgStore.Home()))
	// An accepted task result releases the arms waiting on it. The registration is
	// already committed when this fires, so a dropped notification only delays the
	// dependent's start until the next dispatch sweep (TS-10.R2, R3).
	msg.SetTaskResultSink(s.evaluateTaskResult)
	// The task tools own identity, resolution, and shape; validating a target and
	// committing the record stay here, with the plane that owns them (TS-10.R13).
	msg.SetTaskControl(s)
	msg.SetPeerControl(s)
	msg.SetFollowUpControl(s)
	if registry != nil {
		msg.SetMailRecordSink(s.recordMail)
		registry.SetQuotaSettlement(s.settleQuotaTurn)
		registry.SetMessageOutcomeHandler(s.stateStore.SetAttachmentDelivery)
		// Queue and recovery projections change with every committed
		// transition, including Stop and exit releases (TS-03.R99).
		registry.SetMessageTransitionObserver(func(agentID, requestID, _ string) { s.publishInputRecoveryChanged(agentID, requestID) })
		s.attachmentStartupErr = s.stateStore.ReleaseRestartedAttachments()
		if s.attachmentStartupErr == nil {
			s.attachmentStartupErr = s.recoverAttachmentStorage()
		}
		// Pending-write prompts follow their receipt in every transcript
		// reader, and prompts whose index publication was interrupted are
		// repaired before readers depend on search (TS-01.R54).
		transcript.SetPromptVisibility(s.stateStore.ChatPromptVisibility)
		s.repairChatIndexPending()
		if s.attachmentStartupErr != nil {
			s.log.Error("release held attachments after restart", "err", s.attachmentStartupErr)
		}
		registry.SetQuotaManualBind(s.stateStore.BindQuotaManualTurn)
		registry.SetTaskTurnPreparer(s.prepareTaskTurn)
		registry.SetQuotaScopeResolver(s.quotaScope)
		registry.SetModelSink(s.queueProviderModel)
		registry.SetActivitySink(func(notice runtime.ActivityNotice) {
			agentID := notice.AgentID
			eventBus.Publish("runtime_activity", &agentID, notice)
		})
		// Committed history reaches SSE in commit order from inside the journal;
		// the observer below is control only and checks each consumer's own
		// authority against the commit outcome (TS-01.R39, TS-04.R100).
		registry.SetHistoryPublisher(s.publishHistory)
		registry.SetEventSink(func(obs runtime.Observation) {
			ev := obs.Event
			if !obs.Committed() {
				s.log.Error("runtime event not retained in history", "agent", ev.AgentID, "seq", ev.Seq, "type", ev.Type, "outcome", obs.Outcome)
				// Approvals stay reachable without a history record.
				s.holdUnretainedPermission(ev)
				// An unrecorded question is declined at once, never offered
				// (TS-04.R118); only permissions stay reachable.
				if ev.Type == runtime.EvPermissionRequest {
					eventBus.PublishPermissionNotification(ev)
				}
			}
			if obs.QuotaContinuation {
				if err := s.confirmQuotaProgress(ev); err != nil {
					s.log.Error("confirm quota continuation progress", "agent", ev.AgentID, "err", err)
				}
			}
			s.captureThinkTankEvent(obs)
			if ev.Type == runtime.EvPermissionRequest || ev.Type == runtime.EvPermissionResolved {
				s.handlePermissionEvent(ev)
			}
			if (ev.Type == runtime.EvQuestionRequest && obs.Committed()) || ev.Type == runtime.EvQuestionResolved {
				s.handleQuestionEvent(ev)
			}
			if ev.Type == runtime.EvTurnEnd {
				outcome, _, _ := runtime.DecodeTurnEnd(ev)
				if outcome == runtime.TurnQuotaBlocked {
					return // its exact owner was preserved by settleQuotaTurn
				}
				// The observation's own generation and turn, never the current
				// one: a delayed callback settles only its reporting execution.
				go s.dispatchTurnEnd(ev.AgentID, ev.Generation, ev.TurnID)
				// Seal room authority before the runtime releases this turn to a
				// private/held successor (TS-14.R6).
				s.finishThinkTankTurn(ev)
			}
		})
	}
	// Tear down per-agent registration artifacts on the runtime crash path too,
	// not only on solicited stop/switch — otherwise a crashed agent leaves a live
	// hook token + MCP session (a spoofable messaging identity) and leaked files.
	if registry != nil {
		registry.SetExitHook(s.handleAgentExit)
	}
	return s
}

// handleAgentExit is the one teardown every exit path runs, generation-scoped so
// a late crash of launch N cannot clear launch N+1's state (INV §4).
func (s *Server) handleAgentExit(agentID, generation, cause string, ending runtime.TurnOutcome) {
	if cause == "process_exit" {
		// Registry.handleAgentExit has already admitted this generation and dropped
		// its ownership before calling us. Join the same lifecycle claim as resume
		// so teardown of N finishes before N+1 can register; after waiting, recheck
		// the registry because N+1 may already have completed before this callback
		// reached the claim (TS-01.R16, TS-04.R7, INV §4/§5).
		if s.waitLifecycle(agentID) {
			current := s.registry.Generation(agentID)
			if current == "" || current == generation {
				s.teardownAgentRegistration(agentID)
			}
			s.releaseLifecycle(agentID)
		}
	} else {
		// Requested stops already run inside their caller's lifecycle claim.
		s.teardownAgentRegistration(agentID)
	}
	s.interruptTaskOnExit(agentID, generation, cause)
	s.interruptThinkTankOnExit(agentID, generation, cause, ending)
	s.clearPermissionTools(agentID, generation)
	if s.pipelineMgr != nil {
		s.pipelineMgr.ClearPermissionAttention(agentID, generation)
	}
}

// clearPermissionTools drops the tool names held for a generation's still-pending
// requests. They are written when a request is raised and deleted when it
// resolves, but a crashed process abandons its pending requests without ever
// resolving them, so this exit path is the only teardown they get (INV §4).
func (s *Server) clearPermissionTools(agentID, generation string) {
	prefix := permissionToolKey(agentID, generation, "")
	s.permissionMu.Lock()
	for key := range s.permissionTools {
		if strings.HasPrefix(key, prefix) {
			delete(s.permissionTools, key)
		}
	}
	for key := range s.heldPermissions {
		if strings.HasPrefix(key, prefix) {
			delete(s.heldPermissions, key)
		}
	}
	s.permissionMu.Unlock()
}

// permissionToolKey scopes a pending request's tool name to the launch that
// raised it. Called with an empty toolCallID it is the generation's prefix, so
// the write and its teardown cannot disagree about the key shape (INV §2).
func permissionToolKey(agentID, generation, toolCallID string) string {
	return agentID + "\x00" + generation + "\x00" + toolCallID
}

func (s *Server) handlePermissionEvent(ev runtime.Event) {
	if ev.Type == runtime.EvPermissionResolved {
		s.dropUnretainedPermission(ev)
	}
	if s.pipelineMgr == nil {
		return
	}
	if ev.Type == runtime.EvPermissionRequest {
		var data runtime.PermissionRequestData
		if json.Unmarshal(ev.Data, &data) != nil || data.AutoApproved {
			return
		}
		s.permissionMu.Lock()
		s.permissionTools[permissionToolKey(ev.AgentID, ev.Generation, data.ToolCallID)] = data.Name
		s.permissionMu.Unlock()
		if err := s.pipelineMgr.OnPermissionEvent(ev.AgentID, ev.Generation, data.ToolCallID, true); err != nil {
			s.log.Warn("pipeline permission attention", "agent_id", ev.AgentID, "err", err)
		}
		return
	}
	var data runtime.PermissionResolvedData
	if json.Unmarshal(ev.Data, &data) != nil {
		return
	}
	key := permissionToolKey(ev.AgentID, ev.Generation, data.ToolCallID)
	s.permissionMu.Lock()
	name := s.permissionTools[key]
	delete(s.permissionTools, key)
	s.permissionMu.Unlock()
	if data.Decision == "deny" || data.Decision == "timeout" || data.Decision == "cancelled" {
		s.log.Warn("permission withheld tool", "agent_id", ev.AgentID, "tool", name, "decision", data.Decision)
	}
	if err := s.pipelineMgr.OnPermissionEvent(ev.AgentID, ev.Generation, data.ToolCallID, false); err != nil {
		s.log.Warn("pipeline permission attention", "agent_id", ev.AgentID, "err", err)
	}
}

// handleQuestionEvent mirrors a held question into pipeline attention like a
// permission (FS-03.R128). Callers pass only a recorded request: an unrecorded
// one is declined at once and never offered to the person.
func (s *Server) handleQuestionEvent(ev runtime.Event) {
	if s.pipelineMgr == nil {
		return
	}
	pending := ev.Type == runtime.EvQuestionRequest
	var questionID string
	if pending {
		var data runtime.QuestionRequestData
		if json.Unmarshal(ev.Data, &data) != nil {
			return
		}
		questionID = data.QuestionID
	} else {
		var data runtime.QuestionResolvedData
		if json.Unmarshal(ev.Data, &data) != nil {
			return
		}
		questionID = data.QuestionID
	}
	if err := s.pipelineMgr.OnQuestionEvent(ev.AgentID, ev.Generation, questionID, pending); err != nil {
		s.log.Warn("pipeline question attention", "agent_id", ev.AgentID, "err", err)
	}
}

// Serve closes its listener even on unexpected Accept failures. Revoke
// publication first and retain the result even if net/http ignores Close.
type dashboardListener struct {
	net.Listener
	closeOnce func() error
}

func (l *dashboardListener) Close() error { return l.closeOnce() }

func publishedListener(ln net.Listener, withdraw func() error) *dashboardListener {
	return &dashboardListener{ln, sync.OnceValue(func() error {
		var err error
		if withdraw != nil {
			err = withdraw()
		}
		return errors.Join(err, ln.Close())
	})}
}

// Start binds 127.0.0.1:{cfg.Port}, asserts the listener is loopback, serves
// until ctx is cancelled, then shuts down gracefully. It blocks until shutdown
// completes or a fatal serve error occurs.
func (s *Server) Start(ctx context.Context) error {
	s.recovering.Store(true)
	if err := s.stateMgr.Start(); err != nil {
		return err
	}
	addr, err := LocalAddr(s.cfg.Port)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	// Defense in depth: refuse anything that is not loopback.
	if err := assertLoopback(ln.Addr()); err != nil {
		ln.Close()
		return err
	}

	// Derive every request context from a cancelable base so shutdown can actively
	// end long-lived streaming handlers. http.Server.Shutdown waits for in-flight
	// requests to return but never cancels their contexts, and the /api/events SSE
	// handler blocks until its request context is Done — so without this, a single
	// open dashboard tab kept Shutdown blocked for the full timeout, then the CLI
	// fell back to an ungraceful kill. Cancelling baseCtx at shutdown unblocks the
	// SSE select (`<-ctx.Done()`) so the stream returns and Shutdown completes.
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Handler:     s.routes(),
		BaseContext: func(net.Listener) context.Context { return baseCtx },
	}
	s.log.Info("dashboard listening", "addr", "http://"+ln.Addr().String())

	serveErr := make(chan error, 1)
	sweepCtx, stopSweep := s.lifetime, s.beginShutdown
	defer stopSweep()
	defer context.AfterFunc(ctx, stopSweep)()
	if err := s.recoverAndPublish(sweepCtx); err != nil {
		ln.Close()
		stopSweep()
		// Startup read-back of an interrupted edit can already own a runtime.
		shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		s.shutdownAgents(shutCtx)
		return err
	}
	s.recovering.Store(false)
	listener := publishedListener(ln, s.OnClosing)
	go s.runActivationExecutor(sweepCtx)
	go s.runMessageJanitor(sweepCtx)
	s.startTaskDispatcher(sweepCtx)
	s.startThinkTanks(sweepCtx)
	go s.runKeepAwake(sweepCtx)
	go s.runPushSender(sweepCtx)
	go s.runChatHandoffExpiry(sweepCtx)
	s.startFollowUpWorker(sweepCtx)
	defer s.keepAwake.Close()
	if s.sourceMgr != nil {
		// Hydrate persisted bindings so the watcher detects external edits (invariant §1).
		projects, _ := s.configStore.ListProjects()
		s.sourceMgr.HydrateBindings(ctx, projects)
		go s.sourceMgr.Watch(sweepCtx)
	}

	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()
	// Remote control rejoins on its own at every start while it stays on
	// (FS-20.R1); its failure never blocks the loopback server (TS-13.R1).
	if current, err := s.configStore.ReadConfig(); err == nil && current.RemoteEnabled {
		s.remote.Enable()
	}
	var cause error
	select {
	case cause = <-serveErr:
	case <-ctx.Done():
	}
	stopSweep()
	s.log.Info("dashboard shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	s.shutdownAgents(shutCtx)
	s.remote.Disable()
	// End open streaming handlers (SSE) so Shutdown doesn't block on them.
	cancelBase()
	if err := listener.Close(); err != nil {
		s.log.Error("close dashboard listener", "err", err)
		cause = errors.Join(cause, err)
	}
	if err := srv.Shutdown(shutCtx); err != nil {
		return errors.Join(cause, fmt.Errorf("shutdown: %w", err))
	}
	return cause
}

func (s *Server) recoverAndPublish(ctx context.Context) error {
	s.recoverIncompleteLaunches()
	// A home already in use is not sent back through first-run setup (FS-04.R67).
	if err := s.backfillOnboardingCompletion(); err != nil {
		s.log.Warn("backfill onboarding completion", "err", err)
	}
	// Open edits settle before ordinary reconciliation admits work (TS-02.R69).
	if s.registry != nil {
		s.recoverEdits()
	}
	s.startReconciliationSweep(ctx)
	if err := s.stateStore.RecoverQuotaClaims(); err != nil {
		return fmt.Errorf("recover quota continuation: %w", err)
	}
	if err := s.repairQuotaNotices(ctx); err != nil {
		return fmt.Errorf("recover quota continuation notices: %w", err)
	}
	if err := s.stateStore.RecoverMailActivations(); err != nil {
		return fmt.Errorf("recover mail activations: %w", err)
	}
	s.reconcileRemovingWorkspaces()
	if err := s.recoverTasks(ctx); err != nil {
		return fmt.Errorf("recover dependent work: %w", err)
	}
	if err := s.recoverThinkTanks(ctx); err != nil {
		return fmt.Errorf("recover think tanks: %w", err)
	}
	if s.pipelineMgr != nil {
		if err := s.pipelineMgr.Startup(ctx); err != nil {
			return fmt.Errorf("pipeline startup recovery: %w", err)
		}
	}

	// Neither HTTP nor background dispatch may launch work until the
	// recovered dashboard is published successfully.
	if s.OnReady != nil {
		if err := s.OnReady(); err != nil {
			return fmt.Errorf("announce dashboard: %w", err)
		}
	}
	return nil
}

func (s *Server) shutdownAgents(shutCtx context.Context) {
	// Let every in-flight lifecycle transition finish and refuse new ones before
	// snapshotting the registry, so a detached activation resume cannot register
	// a live agent after Shutdown already walked past it (INV §4/§9).
	s.quiesceLifecycle(shutCtx)
	// Stop every live agent so no orphaned CLI process groups survive (§8.5).
	if s.registry != nil {
		s.registry.Shutdown(shutCtx)
	}
	s.cleanupAllMessagingMCP()
	if err := hooks.RemoveAllAgentSettings(s.configStore.Home()); err != nil {
		s.log.Warn("cleanup hook settings dir", "err", err)
	}
}
