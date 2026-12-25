package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
	"github.com/AsaphNoam/Chuck/internal/wsl"
)

// defaultCancelGrace is how long Cancel waits for a peer to honor session/cancel
// before escalating to SIGINT on the process group (techspec §8.4).
const defaultCancelGrace = 3 * time.Second

// defaultStartupCallTimeout bounds each ACP handshake request independently.
// The pinned Claude adapter has historically taken about 15 seconds to create a
// session, so 30 seconds leaves headroom without letting a wedged child hold an
// HTTP launch forever (TS-04.R22).
const defaultStartupCallTimeout = 30 * time.Second

// ChatRuntime drives ACP agents (claude-acp, codex-acp) over the stdio protocol.
// It owns one agentState per live agent. ALL ACP wire decoding is isolated in
// acpmap.go; per-backend differences (binary, env strip, resume) live in the
// backend.BackendAdapter; this file orchestrates process lifecycle, the hub, and
// status writes.
type ChatRuntime struct {
	messageMu                   sync.RWMutex
	edits                       editReservations
	antigravityHistoryQualifier func(path string, args, env []string) AntigravityHistoryQualification
	antigravityChatQualifier    func(path string, args, env []string) AntigravityChatQualification
	antigravitySidecarQualifier func(AntigravitySidecarSelection, string) AntigravitySidecarQualification
	messageOutcome              func(string, string, string) error
	// transitionObserver sees exact-claim receipt transitions (tests).
	transitionObserver func(string, string, string)
	store              *state.Store
	messageBudget      func() int
	command            string   // adapter binary OVERRIDE (injectable for tests); empty → adapter default
	cmdArgs            []string // adapter args override

	// onExit notifies the owner (the Registry) that an agent's live handle is
	// gone after an unsolicited teardown (crash). Without it, Registry.rtByAgent
	// keeps stale ownership and blocks relaunch/resume until a manual Stop. Nil
	// when the runtime is constructed standalone (tests). See registry.go.
	// ending is the resolved outcome of the turn the exit interrupted, or
	// TurnUnknown when it interrupted none.
	onExit func(agentID, generation string, ending TurnOutcome)

	cancelGrace        time.Duration // Cancel→SIGINT escalation window (§8.4)
	startupCallTimeout time.Duration // initialize/session load/new deadline (TS-04.R22)

	mu     sync.Mutex
	agents map[string]*agentState
	sink   func(Observation)
	// journals is the per-agent conversation journal set (TS-01.R39).
	journals *Journals
	// history receives committed events in commit order (TS-01.R39).
	history func(Event)
	// activitySink receives live-only reasoning (TS-03.R44).
	activitySink func(ActivityNotice)
	// modelSink records a provider-confirmed model change (TS-04.R118).
	modelSink       func(ModelObservation)
	touch           func(string)
	quotaSettlement func(agentID, generation, turnID string, quota *QuotaEvidence, successful bool) error
	quotaManualBind func(agentID, generation, turnID string) error
	// taskTurn builds and binds the inline assignment of every task turn.
	taskTurn TaskTurnPreparer
	// quota is the in-memory backend-scope subscription snapshot store (TS-04.R109).
	quota *quotaStore
	// Installed only by fixtures until FS-09.A61 qualifies native evidence.
	antigravityQuota func(*agentState) (antigravityQuotaBinding, antigravityQuotaObservation)

	transcriptHome string
	openTranscript TranscriptOpener
	indexer        PersistenceIndexer
	// steerProof overrides the Steer artifact proof (tests); nil uses the
	// managed-runtime check.
	steerProof func(backend.BackendAdapter) bool
	// managedCodexProof overrides the verified managed Codex artifact check
	// that selects append delivery (tests); nil hashes the managed entrypoint.
	managedCodexProof func(backend.BackendAdapter) bool
	// afterPromptCall runs in the prompt goroutine once session/prompt has
	// returned and before its result is settled (tests hold the schedule here).
	afterPromptCall func()
	// beforePromptWrite runs in the prompt goroutine just before the
	// pre-write receipt commit (tests).
	beforePromptWrite func(requestID string)
}

// NewChatRuntime constructs the chat runtime bound to the state store. The launch
// binary is resolved per agent from the backend.BackendAdapter unless overridden
// via SetCommand (or c.command) — e.g. tests pointing at the fake ACP CLI.
func NewChatRuntime(s *state.Store) *ChatRuntime {
	c := &ChatRuntime{
		store:              s,
		messageBudget:      func() int { return 50 },
		agents:             map[string]*agentState{},
		cancelGrace:        defaultCancelGrace,
		startupCallTimeout: defaultStartupCallTimeout,
		quota:              newQuotaStore(),
	}
	c.journals = NewJournals(c.publishHistory)
	return c
}

// Journals is the conversation journal set the Registry shares with the
// terminal runtime and server-side inactive appends (TS-01.R39).
func (c *ChatRuntime) Journals() *Journals { return c.journals }

// SetMessageBudgetProvider supplies the configured combined inbound/outbound
// limit used when a turn reserves inline mail. The value is sampled once during
// preparation; state.db owns the frozen usage for the rest of that turn.
func (c *ChatRuntime) SetMessageBudgetProvider(fn func() int) {
	if fn == nil {
		return
	}
	c.mu.Lock()
	c.messageBudget = fn
	c.mu.Unlock()
}

// SetCancelGrace overrides the Cancel→SIGINT escalation window (tests use a short
// value; a non-positive value disables escalation).
func (c *ChatRuntime) SetCancelGrace(d time.Duration) { c.cancelGrace = d }

// SetCommand overrides the adapter binary + args for every backend. Used to
// point at a pinned adapter path (1.6) or, in tests, the fake ACP CLI.
func (c *ChatRuntime) SetCommand(bin string, args ...string) {
	c.command = bin
	c.cmdArgs = args
}

// adapterFor resolves the per-backend adapter, or ErrNotImplemented for an
// unknown backend type (mapped to 501 by the API layer).
func (c *ChatRuntime) adapterFor(backendType string) (backend.BackendAdapter, error) {
	ad, ok := backend.For(backendType)
	if !ok {
		return nil, fmt.Errorf("%w: backend %q", ErrNotImplemented, backendType)
	}
	return ad, nil
}

// spawnCmd builds the *exec.Cmd for a launch/resume: the adapter supplies the
// default binary/args (unless overridden) and the env keys to strip; the process
// runs in its own group so the runtime can signal the whole tree.
func (c *ChatRuntime) spawnCmd(ad backend.BackendAdapter, spec LaunchSpec) (*exec.Cmd, error) {
	bin, args := c.command, c.cmdArgs
	if bin == "" {
		bin, args = backend.LaunchCommand(ad, os.Getenv(providerexec.RuntimeRootEnv))
		// A directly launched installed adapter runs the executable the shared
		// resolver selected and setup probed (TS-04.R115).
		if _, direct := providerexec.AdapterForBackendType(ad.Type()); direct && spec.ProviderExecutable != "" {
			bin = spec.ProviderExecutable
		}
		if wsl.Active() && !strings.Contains(bin, "/") {
			path, err := providerexec.LookCommand(bin)
			if err != nil {
				return nil, fmt.Errorf("install the Linux %s adapter inside Ubuntu: %w", bin, err)
			}
			bin = path
		}
	}
	if dp, ok := ad.(backend.DirArgsProvider); ok {
		args = append(append([]string{}, args...), dp.DirArgs(spec.StartAddDirs())...)
	}
	// ExtraArgs carries launch-time hook registration flags (e.g. claude's
	// --settings <per-agent hooks file>), composed by the server (techspec §2.3).
	args = append(append([]string{}, args...), spec.ExtraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = spec.Cwd
	env := spec.StartEnv()
	if len(env) == 0 {
		env = os.Environ()
	}
	for _, k := range ad.StripEnvKeys() {
		env = stripEnv(env, k)
	}
	// Adapter-contributed env (e.g. OpenCode yolo config)
	// is applied AFTER stripping so it is the single authoritative value for its
	// keys (each such key is listed in StripEnvKeys — see backend.ExtraEnvProvider).
	if ep, ok := ad.(backend.ExtraEnvProvider); ok {
		env = append(env, ep.ExtraEnv(spec.ModelID, spec.SkipPerms)...)
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}

// startCmd starts a child after refreshing its Codex profile when applicable.
// The Codex refresh lock remains held through cmd.Start, so another launch
// cannot publish a different setup generation in the interval between this
// launch's refresh and its process creation (INV §5/§15). The Chuck prompt is
// merged after the refresh so it reads the native instructions this child loads.
// The merged native text's identity is recorded on spec for the manifest.
func (c *ChatRuntime) startCmd(cmd *exec.Cmd, spec *LaunchSpec) error {
	return c.startCmdContext(context.Background(), cmd, spec)
}

func (c *ChatRuntime) startCmdContext(ctx context.Context, cmd *exec.Cmd, spec *LaunchSpec) error {
	if spec.BackendType == antigravityBackendType {
		if spec.ProviderSource == providerexec.SourceBundled && spec.AntigravityBundleDigest == "" {
			return invalidAntigravityStart("Bundled Antigravity has no admitted release identity. Repair it in Settings.")
		}
		start := func() error {
			physical, err := providerexec.AdmitAntigravityInstalled(spec.ProviderSource, spec.ProviderExecutable, cmd.Path, spec.AntigravityExecutionIdentity)
			if err != nil {
				return &APIError{Code: CodeProviderExecutableInvalid, Message: err.Error()}
			}
			// Execute exactly the verified file, then restore the caller's path
			// form for consumers that match the launch command afterwards.
			original := cmd.Path
			cmd.Path = physical
			defer func() { cmd.Path = original }()
			return providerexec.RunAntigravityCommand(cmd, spec.AntigravityBundleDigest, cmd.Start)
		}
		if spec.ExecutionContract != nil && spec.ExecutionContract.Setup.Provider == "antigravity" && spec.AntigravityConfig == nil {
			return invalidAntigravityStart("Connected Antigravity startup requires verified source admission.")
		}
		if spec.AntigravityConfig != nil && (spec.EditStaged || spec.Fork != nil) {
			return invalidAntigravityStart("Connected Antigravity startup is unavailable for this operation.")
		}
		qualification := c.qualifyAntigravityHistory(*spec, cmd)
		chatQualification, executable := c.qualifyAntigravityChat(cmd)
		if c.hasAntigravitySidecarQualifier() {
			spec.sidecarExecutorIdentity = sidecarExecutableIdentity(cmd.Path)
		}
		if spec.AntigravityConfig != nil {
			release, err := spec.AntigravityConfig.claim(ctx, cmd)
			if err != nil {
				return err
			}
			err = start()
			release()
			if err != nil {
				return boundAntigravityStartError(*spec, err)
			}
		} else if err := start(); err != nil {
			return err
		}
		if spec.sidecarExecutorIdentity != "" && spec.sidecarExecutorIdentity != sidecarExecutableIdentity(cmd.Path) {
			spec.sidecarExecutorIdentity = ""
		}
		if qualification.Routes.Binding != "" && qualification == c.qualifyAntigravityHistory(*spec, cmd) {
			spec.historyQualification = qualification
		}
		if executable != "" && executable == sidecarExecutableIdentity(cmd.Path) {
			spec.chatQualification = chatQualification
		}
		return nil
	}
	if spec.BackendType != "codex-acp" {
		return cmd.Start()
	}
	start := func() error {
		env, native, err := codexLaunchOverlay(cmd.Env, *spec)
		if err != nil {
			return err
		}
		if native != "" {
			spec.nativeInstructions = &ManifestLayer{Kind: "native_instructions", SHA256: hashText(native), Bytes: len(native)}
		}
		cmd.Env = env
		return cmd.Start()
	}
	if home := envValue(cmd.Env, "CODEX_HOME"); home != "" {
		if err := config.WithRefreshedCodexProfile(home, start); err != nil {
			return fmt.Errorf("runtime: refresh/start codex profile: %w", err)
		}
		return nil
	}
	return start()
}

// SetEventSink installs the control observer: it sees every runtime event's
// commit attempt, after the journal lock is released, with its outcome
// (TS-04.R100). It is not a history publisher.
func (c *ChatRuntime) SetEventSink(sink func(Observation)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sink = sink
}

// SetHistoryPublisher installs the external publisher of committed history.
// It runs under the journal lock in commit order, so it must not block on
// subscribers, call controllers or touch runtime state (TS-01.R39).
func (c *ChatRuntime) SetHistoryPublisher(publish func(Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = publish
}

// SetStateTouch is called after runtime-owned state.db writes so the dashboard
// manager can recompute and publish state_update.
func (c *ChatRuntime) SetStateTouch(touch func(string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touch = touch
}

// SetPersistence enables durable transcript writes and state.db indexing.
func (c *ChatRuntime) SetPersistence(home string, open TranscriptOpener, ix PersistenceIndexer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.transcriptHome = home
	c.openTranscript = open
	c.indexer = ix
}

// agentState is the live, in-memory state for one running agent.
type agentState struct {
	agentID    string
	generation string
	// store is the chat queue authority (TS-02.R73); nil in isolated tests.
	store *state.Store
	// edits is the runtime's conversation-scoped Edit reservation, read by
	// the turn claim under mu (TS-01.R51).
	edits *editReservations
	// adapterInfo is this process's initialize self-description, written once
	// during startup before its session metadata is built.
	adapterInfo adapterIdentity
	// backendID is the configured backend; quotaRead and quotaScope are the
	// adapter's quota-read advertisement and the agent's backend quota scope
	// (TS-04.R109), written once during startup like adapterInfo.
	backendID  string
	quotaRead  bool
	quotaScope string
	// initialOptions is the peer's initial-settings advertisement
	// (TS-04.R121), written once during startup like adapterInfo.
	initialOptions bool
	// replayMsg fingerprints the last replayed agent message for fork points (TS-04.R110).
	replayMsg messageTracker
	// replayCursors, replayEnd and replayLoaded summarize this generation's
	// resume load replay for rewind read-back (TS-04.R127); guarded by mu.
	replayCursors           map[string]bool
	replayCursorsIncomplete bool
	replayEnd               string
	replayLoaded            bool
	cmd                     *exec.Cmd
	pgid                    int
	sessionID               string
	transport               *Transport
	adapter                 backend.BackendAdapter
	// configOptions is the live session's configuration advertisement, kept
	// current by every set_config_option response because a model change rebuilds
	// it (TS-04.R46). Guarded by mu, like every other live session field.
	configOptions sessionConfigAdvertisement
	// fastSent is the fast-mode value last sent to this session ("on", "off",
	// or "" for none), logged with each turn's start (INV §22). Guarded by mu.
	fastSent string
	// modes is the live permission-mode advertisement, guarded by modeMu
	// rather than mu (see setModes).
	modeMu       sync.Mutex
	modes        SessionModes
	modeRevision uint64
	// staged holds an Edit candidate's deferred publication until
	// PublishStaged (TS-01.R51); nil once published. Guarded by mu.
	staged     *stagedStart
	hub        *Hub
	stdin      interface{ Close() error }
	stderr     *ringBuffer
	stderrDone chan struct{}

	ctx    context.Context // turn-scoped base context, cancelled on Stop
	cancel context.CancelFunc

	skipPerms        bool // auto-approve every permission request (techspec §5.2)
	autoApproveTools map[string]struct{}

	// mu protects the current turn and session fields used by the same claims.
	// Acquire cancelMu, noticeMu or statusMu before mu when nesting. modeMu
	// is independent and is never nested with these locks.
	mu                     sync.Mutex
	turn                   currentTurn
	noticeMu               sync.Mutex
	seq                    int64
	processZone            *time.Location // effective provider process timezone; nil when unknown
	quotaSelection         QuotaCheckSpec // sanitized selection for isolated checks; ModelID follows a provider-reported model change under mu
	quotaBlocked           bool
	quotaBlockedGeneration string
	quotaBlockedTurnID     string
	context                contextReading
	stopping               bool
	stopComplete           chan struct{} // explicit Stop owns process reap and permission cleanup
	cancelMu               sync.Mutex    // serializes Cancel operations, which release mu during permission settlement
	notices                []Event       // committed notices needed for generation-local deduplication
	// pendingWrites holds each claimed prompt's hidden user event and marker
	// until the writing commit publishes them or a release publishes their
	// placeholders (TS-01.R54). Guarded by mu.
	pendingWrites     map[string][]Event
	journal           *Journal
	journals          *Journals
	journalAttachment uint64 // this generation's writer attachment, guarded by mu
	journalClosed     bool   // teardown already closed this generation's journal, guarded by mu
	journalRelease    sync.Once
	persistenceDone   chan struct{} // closed after the exit teardown records a clean journal close
	// commands is the latest ACP available-commands snapshot (TS-04.R24). It is
	// replace-only live state, not a transcript event: each update overwrites it,
	// an empty update clears it, and it dies with this agentState on stop/crash.
	commands []CommandItem
	stopped  bool
	// statusMu serializes every status-row read-modify-write together with its
	// ownership decision; settledTurnID is the turn whose terminal status has
	// been written. Busy is written only for an unsettled owning turn with no
	// open permission gate (FS-02.R3/R22, FS-01.R52, INV §5).
	statusMu sync.Mutex
	// turnEndMu serializes the terminal row and event publication with Stop.
	// Terminal callbacks run outside this lock.
	turnEndMu sync.Mutex
	// statusFinalized closes this generation's status writer after explicit Stop.
	statusFinalized bool
	// loadReplay is set only while ACP session/load is restoring provider-native
	// context. A provider is allowed to replay the prior conversation as
	// session/update frames during that call; those frames describe history
	// Chuck already holds, not new activity, so they must not cross the
	// runtime boundary as live transcript events (TS-04.R50, FS-03.R3/R35,
	// INV §1, §11).
	loadReplay        bool
	loadReplayDropped int
	// steering is the executing peer's qualified Steer advertisement.
	steering bool
	// caps is the negotiated native-session capability value (TS-04.R62).
	caps                 SessionCapabilities
	historyQualification AntigravityHistoryQualification
	chatQualification    AntigravityChatQualification
	chatModel            string
	sourcePending        atomic.Bool
	inlineSkills         bool
	requestFileReports   bool
	strictReports        bool // set once before the session receives its MCP inventory
	historyReadBack      bool
	historyReplay        *CompleteHistoryBoundary
	historyResumeSession string
	// spanOpen is, per activity (root = ""), the live reasoning span a thought
	// chunk joins; spans numbers them within this generation (FS-03.R57).
	spanOpen map[string]string
	spans    int
	// children maps announced provider child session ids to their activity
	// scope for this generation only (TS-04.R63); bounded by maxChildren live
	// children plus endedChildren, the oldest-first tombstones that keep late
	// frames of the last maxEndedChildren ended children routed.
	children           map[string]activityScope
	endedChildren      []string
	unknownChildFrames int
	// roots are the working directory then additional directories: the scope a
	// file-change report path must fall inside (TS-04.R66).
	roots []string
	// tasks tracks announced background tasks by normalized id: unfinished ones
	// plus a bounded terminal tail (TS-04.R64, INV §16).
	tasks         map[string]*taskRef
	openTasks     int
	finishedTasks []string
}

// currentTurn contains the mutable state of the prompt and its queued successors.
// All access is guarded by agentState.mu.
type currentTurn struct {
	historyBoundary *CompleteHistoryBoundary
	// quotaReadInTurn marks a turn whose quota settlement already read the
	// snapshot (TS-04.R111); guarded by mu.
	quotaReadInTurn   bool
	quotaContinuation bool
	// liveMsg fingerprints the last root-turn agent message for fork points (TS-04.R110).
	liveMsg messageTracker
	// promptSeq is the executing root turn's person message sequence, and
	// cursor the first provider cursor announced for it (TS-04.R126); a second,
	// different cursor voids the turn's point.
	promptSeq  int64
	cursor     *liveCursor
	cursorVoid bool
	// answeredTurnID is the latest begun turn for which the provider produced output or a
	// request: proof it consumed that turn's prompt, so a later failed prompt call does not
	// make the input look undelivered (FS-03.R100, UR1207-RECOVER-1). Guarded by mu.
	answeredTurnID    string
	recordConsumption func() error // settles the exact writing claim on first output
	turnSeq           int64
	// execTurnID is the turn actually executing, distinct from turnSeq, which
	// a held/Steer successor reservation advances before the old turn's
	// terminal emission. Events carry it so a consumer never infers ownership
	// from the counter (TS-14.R4).
	execTurnID     string
	turnQuota      *QuotaEvidence
	turnFailure    *SessionFailureRecord
	turnRateLimit  rateLimitEvidence // applicable rejected Claude windows this turn
	turnActive     bool
	toolNames      map[string]string         // toolCallID -> normalized name (for status detail)
	toolInputs     map[string]*openToolInput // open toolCallID -> last recorded input (TS-04.R98)
	toolInputSeq   uint64
	toolInputBytes int
	pending        map[string]*pendingPerm    // toolCallID or question id -> withheld request
	pendingSeq     uint64                     // last pendingPerm.seq assigned
	resolved       map[string]struct{}        // toolCallIDs already settled this turn
	hostApproved   map[string]*HostPermission // approved host requests not yet admitted
	hostVoidSeq    uint64                     // bumped by requester cancellation; voids open host requests
	// cancelEscalated is set only when the current turn ignored cooperative
	// cancellation and the fallback SIGINT was delivered successfully.
	cancelEscalated bool
	// cancelledTurnSeq is the turn sequence a Cancel claimed while it was active.
	// That turn settles as `cancelled` even if the provider still answers
	// `end_turn`, so a late completion never confirms quota recovery (FS-03.R9).
	cancelledTurnSeq int64
	settledTurnID    string
	// begunTurnID is the turn beginTurn has committed to the provider. A gate
	// that is only reserved — an idle Steer awaiting its native call, a claim
	// whose preparation may still be refused — owns no busy status, because
	// releasing it writes none (TS-01.R44/R45, INV §5).
	begunTurnID string
	// Non-nil while the current prompt owns terminal settlement. EOF waits for
	// that owner before tearing down the process and journal.
	promptSettlement chan struct{}
	promptOutcome    TurnOutcome
	promptQuota      *QuotaEvidence
	// promptDecided closes once the latest begun prompt's goroutine has either
	// claimed promptSettlement or returned without it. The transport delivers a
	// result before it reports EOF, so EOF waits here and a delivered result is
	// never overtaken by the exit that followed it (TS-01.R42, INV §5).
	promptDecided *promptDecision
	// fileReportRequest is the one report request id this turn accepts.
	fileReportRequest string
	// steerFallback is the one no-consumption steer waiting to become the next
	// host-owned turn. It is separate from held so a Send accepted while the
	// adapter decides the race remains queued behind the fallback rather than
	// being overwritten or overtaking it (FS-03.R56, INV §5).
	steerFallback heldMessage
	// restoredHeldID names the entry a refused Steer promotion returned to
	// the head of the durable queue.
	restoredHeldID string
}

type heldMessage struct {
	HeldID      string
	Text        string
	Attachments []attachment.Descriptor
	RequestID   string
	AfterSeq    int64
	Ready       bool
	TurnID      string
}

// ErrHeldChanged means a caller tried to withdraw an older hold after another
// device replaced it. The current hold remains untouched.
var ErrHeldChanged = errors.New("runtime: held message changed")

// pendingPerm is a withheld session/request_permission awaiting a decision.
type pendingPerm struct {
	req       *IncomingRequest
	name      string
	optByKind map[string]string // kind -> optionId
	timer     *time.Timer
	// scope is the activity scope the permission_request was emitted in. Every
	// permission_resolved for this request must reuse it, so a native child's
	// request/resolution pair stays together under durable replay (TS-04.R63).
	scope activityScope
	// host is set for a Chuck-owned request with no ACP peer to answer; its
	// decision goes to the waiting host operation instead (TS-04.R94).
	host *HostPermission
	// published closes once the request and its waiting status are published;
	// every settler waits for it so no resolution precedes its request (INV §5).
	published chan struct{}
	// question marks an agent question held in this same registry under its
	// own kind (TS-04.R118). Permission routes never claim it.
	question *heldQuestion
	// detail/trace are the waiting_input status this entry stands for; seq
	// orders entries so a resolution recomputes status from the newest left.
	detail, trace string
	seq           uint64
}

func (c *ChatRuntime) Start(ctx context.Context, spec LaunchSpec) (*Handle, error) {
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return nil, err
	}
	spec.codexAppend = c.codexAppendDelivery(ad, spec)

	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return nil, err
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("runtime: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("runtime: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("runtime: stderr pipe: %w", err)
	}
	if err := c.startCmdContext(ctx, cmd, &spec); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("runtime: start %s: %w", c.command, err)
	}
	pgid := cmd.Process.Pid // the child is the group leader (Setpgid)
	birth := ProcessBirth(pgid)

	actx, acancel := context.WithCancel(context.Background())
	as := &agentState{
		agentID:          spec.Agent.AgentID,
		store:            c.store,
		edits:            &c.edits,
		generation:       spec.Generation,
		roots:            append([]string{spec.Cwd}, spec.StartAddDirs()...),
		cmd:              cmd,
		pgid:             pgid,
		hub:              NewHub(),
		stdin:            stdin,
		stderr:           newRingBuffer(16 * 1024),
		stderrDone:       make(chan struct{}),
		persistenceDone:  make(chan struct{}),
		ctx:              actx,
		cancel:           acancel,
		skipPerms:        spec.SkipPerms,
		autoApproveTools: copyStringSet(spec.AutoApproveTools),
		turn: currentTurn{
			toolNames: map[string]string{},
			pending:   map[string]*pendingPerm{},
			resolved:  map[string]struct{}{},
		},
		adapter:        ad,
		processZone:    processZone(cmd.Env),
		quotaSelection: quotaSelectionOf(spec),
		backendID:      spec.Agent.Backend,
	}
	as.journals = c.journals
	as.historyQualification = spec.historyQualification
	as.chatQualification, as.chatModel = spec.chatQualification, spec.ModelID
	as.sourcePending.Store(spec.AntigravityConfig != nil)
	defer as.settleRefusedSourceStart()
	as.journal = c.journals.Acquire(as.agentID)
	as.transport = NewTransport(stdin,
		func(method string, params json.RawMessage) { c.onNotification(as, method, params) },
		func(req *IncomingRequest) { c.onRequest(as, req) },
	)
	as.drainStderr(stderr)
	go func() {
		_ = as.transport.Run(stdout)
		c.onTransportClosed(as)
	}()

	// ACP handshake: initialize then session/new (techspec §4.1).
	initRes, err := c.startupCall(ctx, as.transport, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": clientCapabilitiesFor(offered),
	})
	if err != nil {
		return nil, c.startupFailure(as, spec, "initialize", err)
	}
	if err := checkACPVersion(initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	if err := requireStartCapabilities(spec.BackendType, initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	if err := requireCodexAppendCapability(spec, initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	c.readAdapterIdentity(as, ad, initRes)
	as.setHistoryCapabilities(initRes)
	if err := as.registerAntigravityMessaging(&spec, initRes); err != nil {
		return nil, c.setupFailure(as, spec, "messaging registration", err)
	}
	var sess struct {
		SessionID string `json:"sessionId"`
	}
	var newRes json.RawMessage
	if spec.Fork != nil {
		// Clone: the new peer revalidates fork before anything is created, and a
		// forked session whose local commit fails is deleted before teardown.
		sid, res, err := c.openFork(ctx, as, spec)
		if errors.Is(err, ErrForkUnavailable) {
			as.shutdown()
			return nil, err
		}
		if err != nil {
			return nil, c.setupFailure(as, spec, "session/fork", err)
		}
		sess.SessionID, newRes = sid, res
	} else {
		res, err := c.startupCall(ctx, as.transport, "session/new", withInitialConfig(sessionNewParams(spec), initialConfigEntries(as, spec)))
		if err != nil {
			return nil, c.setupFailure(as, spec, "session/new", err)
		}
		if err := json.Unmarshal(res, &sess); err != nil || sess.SessionID == "" {
			as.shutdown()
			return nil, fmt.Errorf("runtime: session/new returned no sessionId")
		}
		newRes = res
	}
	failForked := func() {
		if spec.isClone() && spec.Fork.Antigravity != nil {
			as.closeJournal(true)
			c.abortAntigravityFork(as, spec)
		} else if spec.Fork != nil {
			c.deleteForkedSession(as, sess.SessionID)
		}
		if spec.isClone() {
			c.discardForkPersistence(as)
		}
		as.shutdown()
	}
	as.mu.Lock()
	as.sessionID = sess.SessionID
	as.mu.Unlock()
	// Startup configures a private advertisement and publishes it under mu;
	// the read loop ignores option updates until then (TS-04.R118).
	configOptions := decodeSessionConfigOptions(newRes)
	if modes, ok := decodeSessionModes(newRes); ok {
		as.setModes(modes)
	}
	applied, err := applySessionConfig(ctx, c.startupTimeout(), as, ad, spec, sess.SessionID, configOptions, initialConfigEntries(as, spec))
	if err != nil {
		failForked()
		return nil, boundAntigravityStartError(spec, err)
	}
	if err := spec.confirmAntigravityModel(configOptions); err != nil {
		failForked()
		return nil, err
	}
	if err := as.recordConfirmedAntigravityModel(spec); err != nil {
		failForked()
		return nil, err
	}
	spec.recordAppliedFast(applied.Fast)
	as.mu.Lock()
	as.configOptions = configOptions
	as.fastSent = applied.FastSent
	as.mu.Unlock()
	nameCodexSession(ctx, as.transport, spec, sess.SessionID)
	if err := c.openPersistence(as, spec, sess.SessionID); err != nil {
		failForked()
		return nil, err
	}
	if spec.isClone() {
		if err := c.writeForkPrefix(as, spec.Fork); err != nil {
			failForked()
			return nil, err
		}
	}

	// Persist running + initial status rows (state.db is the sole writer).
	now := time.Now().UTC()
	running := state.RunningEntry{
		AgentID: as.agentID, PID: pgid, ProcessBirth: birth, SessionID: sess.SessionID,
		Interface: "chat", HookToken: spec.HookToken, StartedAt: now, Generation: spec.Generation,
		FastAvailable: applied.FastAvailable, SteeringAvailable: as.steeringSupported(),
	}
	status := state.Status{
		AgentID: as.agentID, State: state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{}, false), Detail: "ready",
		LastTrace: "SessionStart",
	}
	if spec.AntigravityConfig != nil {
		meta := runtimeMeta(spec, sess.SessionID)
		meta.ExecutionManifest = executionManifest(spec, as.adapterInfo)
		caps := as.capabilities()
		meta.RuntimeCapabilities = &caps
		if err := c.publishConfirmedAntigravityStart(ctx, as, spec, cmd, meta, running, status); err != nil {
			return nil, err
		}
		return &Handle{AgentID: as.agentID, Pid: pgid, SessionID: sess.SessionID, Fast: applied.Fast}, nil
	}
	if spec.isClone() && spec.Fork.Antigravity != nil {
		if err := c.publishAntigravityFork(ctx, as, spec, running, status); err != nil {
			if errors.Is(err, errAntigravityPublicationUnknown) {
				as.shutdown()
				return nil, &ForkRefusal{Reason: AntigravityForkPending}
			}
			failForked()
			return nil, err
		}
	} else {
		if err := c.store.WriteRunning(running); err != nil {
			failForked()
			return nil, fmt.Errorf("runtime: write running: %w", err)
		}
		if err := c.writeStatus(as, status); err != nil {
			failForked()
			_ = c.store.DeleteRunning(as.agentID)
			return nil, fmt.Errorf("runtime: write status: %w", err)
		}
	}

	c.mu.Lock()
	c.agents[as.agentID] = as
	as.sourcePending.Store(false)
	c.mu.Unlock()

	c.quotaSessionOpened(as)
	return &Handle{AgentID: as.agentID, Pid: pgid, SessionID: sess.SessionID, Fast: applied.Fast}, nil
}

func (c *ChatRuntime) SendPrompt(ctx context.Context, agentID, text string) error {
	return c.sendPrompt(agentID, text, "")
}

func (c *ChatRuntime) sendPrompt(agentID, text, taskID string) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}
	turnID, claimed := as.claimTurn()
	if !claimed {
		return ErrTurnInFlight
	}
	origin := state.TurnOrigin{Kind: state.TurnOriginPerson}
	if taskID != "" {
		origin.Kind, origin.ID = state.TurnOriginTask, taskID
	}
	return c.runMessageTurnFrom(as, Message{Text: text}, turnID, origin)
}

// SendPromptOrHold is the person's chat prompt path, and only that path
// (FS-03.R48, TS-01.R29). It is deliberately a separate entry point from
// SendPrompt: the task dispatcher and the two pipeline transitions consume
// ErrTurnInFlight as arbitration, so a queue inside the shared call would let a
// run continue past the gate that paused it. Reports whether the message was
// held rather than sent.
func (c *ChatRuntime) SendPromptOrHold(ctx context.Context, agentID, text string) (bool, error) {
	return c.SendMessageOrHold(ctx, agentID, Message{Text: text})
}

// SteerOutcome is what the adapter did with a steered message (TS-04.R49). The
// adapter owns the choice and reports it; Chuck never infers it from
// transcript timing and never adds a retry-as-a-new-prompt path of its own,
// which would double-send against an adapter that already fell back.
type SteerOutcome string

const (
	// SteerInjected: the message joined the turn that was already running.
	SteerInjected SteerOutcome = "steered"
	// SteerNewTurn: the turn ended between the decision and the call, so the
	// adapter started a fresh turn from the same message rather than losing it.
	SteerNewTurn SteerOutcome = "new_turn"
)

// Steer delivers text into the agent's running turn through the adapter's ACP
// steering extension (FS-03.R50, TS-04.R49). Empty text promotes the agent's
// held follow-up, which is the only way to send one: taking it and steering it is
// one operation here rather than a client-side withdraw-then-steer that could
// drop the text between two requests.
func (c *ChatRuntime) Steer(ctx context.Context, agentID, text string) (SteerOutcome, error) {
	return c.SteerMessage(ctx, agentID, Message{Text: text})
}

func (c *ChatRuntime) SteerMessage(ctx context.Context, agentID string, message Message) (SteerOutcome, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return "", err
	}
	if err := c.admitAgainstEdit(agentID, ""); err != nil {
		return "", err
	}
	if err := as.journal.Admit(); err != nil {
		return "", err
	}

	as.mu.Lock()
	if !as.steering {
		as.mu.Unlock()
		return "", ErrSteeringUnsupported
	}
	message = message.copy()
	promoted := message.empty()
	if promoted {
		// Read the head under the same lock its claim is taken under, so a
		// concurrent withdraw or turn-end delivery cannot let one message both
		// steer and run as its own turn (INV §5).
		head, ok := as.queueHeadLocked()
		if message.HeldID != "" && (!ok || message.HeldID != head.QueueEntryID) {
			as.mu.Unlock()
			// A stale client and a replaced hold look alike to the person; the
			// two identities tell them apart in the log (STEER-HOLD-5).
			slog.Info("runtime: steer of a changed hold", "agent", boundedMessageIdentity(agentID),
				"request_id", boundedMessageIdentity(message.RequestID), "held_id", boundedMessageIdentity(message.HeldID),
				"current_held_id", boundedMessageIdentity(head.QueueEntryID))
			return "", ErrHeldChanged
		}
		if !ok {
			as.mu.Unlock()
			return "", ErrNothingHeld
		}
		queued, err := queuedMessage(head)
		if err != nil {
			as.mu.Unlock()
			return "", ErrHeldChanged
		}
		message = queued
	}
	if !as.turn.steerFallback.message().empty() {
		as.mu.Unlock()
		return "", ErrTurnInFlight
	}
	as.mu.Unlock()
	content, err := c.messageContent(as, message)
	if err != nil {
		return "", err
	}
	as.mu.Lock()
	if as.turnUnavailableLocked() {
		as.mu.Unlock()
		return "", ErrNoHandle
	}
	if !as.steering {
		as.mu.Unlock()
		return "", ErrSteeringUnsupported
	}
	if as.editBlocksLocked("") {
		as.mu.Unlock()
		return "", ErrEditInProgress
	}
	if !as.turn.steerFallback.message().empty() {
		as.mu.Unlock()
		return "", ErrTurnInFlight
	}
	if promoted {
		// Empty Steer claims the displayed head and revision; the claim keeps
		// its slot until settlement, and the fallback is that same entry, so a
		// refusal restores the held_id and position the client already has
		// (TS-01.R54, STEER-HOLD-1).
		if _, _, err := as.store.ClaimChatQueueHead(agentID, state.ChatQueueClaim{Generation: as.queueGeneration(), HeldID: message.HeldID, Revision: message.revision, Steer: true}); err != nil {
			as.mu.Unlock()
			if errors.Is(err, state.ErrChatQueueChanged) {
				return "", ErrHeldChanged
			}
			return "", err
		}
		as.turn.steerFallback = hold(message, message.afterSeq)
		as.turn.steerFallback.HeldID = message.HeldID
	} else {
		as.turn.steerFallback = hold(message, as.seq)
	}
	as.turn.restoredHeldID = ""
	if !as.turn.turnActive {
		turnID, _ := as.claimTurnLocked()
		as.turn.steerFallback.TurnID = turnID
	}
	as.mu.Unlock()
	persisted := message.RequestID != "" || len(message.Attachments) > 0
	// Reserve uncertainty durably before the native call. A failed receipt
	// update after consumption must not leave a replay claiming confirmed success.
	if err := c.messageTransitionReason(agentID, message.RequestID, "unknown", "steer", "native_call_pending"); err != nil {
		nextMessage, nextTurnID, _ := as.resolveSteerFallback("", err, promoted)
		c.runReservedHeld(as, nextMessage, nextTurnID)
		if persisted {
			return "", fmt.Errorf("%w: delivery receipt unavailable", ErrMessageAccepted)
		}
		return "", err
	}

	prompt := message.promptData()
	prompt.SteerPending = true
	recorded := c.emit(as, EvUserPrompt, prompt)
	if recorded.Seq == 0 {
		err := errors.New("runtime: could not record Steer before delivery")
		nextMessage, nextTurnID, _ := as.resolveSteerFallback("", err, promoted)
		if !nextMessage.empty() {
			_ = c.runMessageTurn(as, nextMessage, nextTurnID)
		}
		if !as.steerRestored(promoted, message.HeldID) {
			_ = c.messageTransitionReason(agentID, message.RequestID, "released", "steer", "transcript_unavailable")
		}
		if persisted {
			return "", errors.Join(ErrMessageAccepted, err)
		}
		return "", err
	}

	var steerAdmission func() error
	if as.adapter.Type() == antigravityBackendType {
		steerAdmission = func() error {
			as.mu.Lock()
			defer as.mu.Unlock()
			if !as.steering || as.turnUnavailableLocked() {
				return ErrSteeringUnsupported
			}
			return checkAntigravityAttachmentInput(as.caps, message.Attachments)
		}
	}
	res, callErr := as.transport.CallBeforeWrite(ctx, steeringMethod, map[string]any{
		"sessionId": as.sessionID,
		"prompt":    content,
		"_meta": map[string]any{
			"steering": map[string]any{"idleBehavior": "promptRequired"},
		},
	}, steerAdmission)
	outcome, err := mapSteerResult(res, callErr)
	if steerAdmission != nil && outcome == SteerNewTurn {
		outcome = ""
		err = errors.New("runtime: Antigravity did not confirm the qualified Steer outcome")
	}
	restorePromoted := false
	refused := errors.Is(callErr, ErrSteeringUnsupported) || attachmentInputRefused(callErr)
	var rpcErr *rpcError
	if errors.As(callErr, &rpcErr) && (rpcErr.Code == -32602 || rpcErr.Code == -32601) {
		refused = true
	}
	// Only an explicit pre-consumption refusal permits automatic holding again.
	// A lost acknowledgement says nothing about whether the provider consumed
	// the input, including legacy text without a request receipt.
	restorePromoted = promoted && refused
	if rpcErr != nil {
		// The bounded code tells an unsupported method, invalid parameters and a
		// content refusal apart; the provider's message text can carry private
		// input and is not logged (STEER-HOLD-5, INV §22).
		slog.Warn("runtime: steer rejected by adapter", "agent", boundedMessageIdentity(agentID),
			"request_id", boundedMessageIdentity(message.RequestID), "held_id", boundedMessageIdentity(message.HeldID),
			"method", steeringMethod, "rpc_code", rpcErr.Code, "refused", refused)
	}
	resolution := "unknown"
	switch {
	case refused || outcome == steerPromptRequired:
		resolution = "retracted"
	case err == nil:
		resolution = "accepted"
	}
	settlement := SteerResolutionData{PromptSeq: recorded.Seq, Outcome: resolution}
	if resolution == "accepted" {
		prompt.SteerPending = false
		settlement.Prompt = &prompt
	}
	_, settled := c.emitChecked(as, activityScope{TurnID: recorded.TurnID}, EvSteerResolution, settlement, true)
	if !settled && resolution == "accepted" {
		err = errors.New("runtime: Steer delivery could not be confirmed in history")
	}
	nextMessage, nextTurnID, fallbackErr := as.resolveSteerFallback(outcome, err, restorePromoted)
	if fallbackErr != nil {
		err = fallbackErr
	}
	if !nextMessage.empty() {
		if runErr := c.runMessageTurn(as, nextMessage, nextTurnID); runErr != nil {
			err = runErr
		}
	}
	if outcome == steerPromptRequired {
		// Only the ordinary prompt path may settle this receipt. The native
		// response explicitly reported that it consumed nothing.
		if err != nil && persisted {
			err = errors.Join(ErrMessageAccepted, err)
		}
		return SteerNewTurn, err
	}
	if err == nil {
		if receiptErr := c.messageTransitionReason(agentID, message.RequestID, "submitted", "steer", "provider_acknowledged"); receiptErr != nil {
			return outcome, errors.Join(ErrMessageAccepted, receiptErr)
		}
	}
	if err != nil {
		if refused {
			err = errors.Join(ErrSteerRefused, err)
		}
		delivery := "unknown"
		if refused {
			delivery = "failed"
			if promoted {
				delivery = "released"
			}
		}
		reason := "provider_error"
		if refused {
			reason = "provider_refused"
		} else if !settled && resolution == "accepted" {
			reason = "transcript_unavailable"
		}
		if !refused || !as.steerRestored(promoted, message.HeldID) {
			_ = c.messageTransitionReason(agentID, message.RequestID, delivery, "steer", reason)
		}
		if persisted {
			return outcome, errors.Join(ErrMessageAccepted, err)
		}
	}
	return outcome, err
}

// steeringMethod is the agreed ACP steering extension request, advertised at
// handshake as initialize._meta.steering.supported (TS-04.R49).
const steeringMethod = "_session/steering"

// steerPromptRequired is adapter-facing only. The public API still reports
// new_turn after Chuck has accepted the no-consumption fallback through its
// ordinary prompt gate.
const steerPromptRequired SteerOutcome = "prompt_required"

// mapSteerResult turns the adapter's answer into the two outcomes the product
// reports or handles. promptRequired is retry-safe only because the negotiated
// adapter contract guarantees that the text was not consumed; startedNewTurn
// remains a distinct legacy success and is never retried (FS-03.R56, INV §11).
func mapSteerResult(res json.RawMessage, callErr error) (SteerOutcome, error) {
	if callErr != nil {
		return "", callErr
	}
	var body struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(res, &body); err != nil {
		return "", fmt.Errorf("runtime: steering returned an unreadable result: %w", err)
	}
	switch body.Outcome {
	case "injected":
		return SteerInjected, nil
	case "startedNewTurn":
		return SteerNewTurn, nil
	case "promptRequired":
		return steerPromptRequired, nil
	case "":
		return "", fmt.Errorf("runtime: steering returned no outcome")
	default:
		return "", fmt.Errorf("runtime: the agent could not accept that message (%s)", body.Outcome)
	}
}

// decodeSteeringSupport reads the adapter's steering advertisement from the
// initialize response: `_meta.steering.supported` (TS-04.R49). Detection comes
// from that advertisement and nothing else — not the adapter version, not the
// backend type — and an absent, malformed, or wrongly-typed value reads as
// unsupported, so an unknown adapter degrades to Send-only rather than exposing
// a control it would reject (INV §12).
func decodeSteeringSupport(initRes json.RawMessage) bool {
	var body struct {
		Meta struct {
			Steering struct {
				Supported bool `json:"supported"`
			} `json:"steering"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(initRes, &body); err != nil {
		return false
	}
	return body.Meta.Steering.Supported
}

// claimTurn takes the per-agent turn gate for a new turn. Deciding and claiming
// happen in one critical section so two callers can never both start a turn
// (INV §5).
func (as *agentState) claimTurn() (string, bool) {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.claimTurnLocked()
}

// resolveSteerFallback commits the reservation only after the adapter guarantees
// it consumed nothing. Until then turn settlement transfers the gate to the
// reservation without firing it, so a concurrent Send remains behind it.
func (as *agentState) resolveSteerFallback(outcome SteerOutcome, callErr error, promoted bool) (Message, string, error) {
	as.mu.Lock()
	defer as.mu.Unlock()
	fallback := as.turn.steerFallback
	if fallback.message().empty() {
		return Message{}, "", nil
	}
	if callErr == nil && outcome == steerPromptRequired {
		if fallback.TurnID == "" {
			if fallback.RequestID != "" {
				// An acknowledgement can arrive while the original turn is
				// still settling. Keep the input claimed until it gets a turn.
				claimed, err := as.store.ClaimSteerFallback(as.agentID, fallback.RequestID, "")
				if err != nil || !claimed {
					as.turn.steerFallback = heldMessage{}
					return Message{}, "", errors.Join(errPromptNotRecorded, err)
				}
			}
			as.turn.steerFallback.Ready = true
			return Message{}, "", nil
		}
		as.turn.steerFallback = heldMessage{}
		return fallback.fallbackMessage(), fallback.TurnID, nil
	}
	as.turn.steerFallback = heldMessage{}
	restoredPromoted := false
	if callErr != nil && promoted && as.store != nil && !as.stopping && !as.stopped {
		// A promoted fallback is the original entry; restore it unchanged.
		if ok, err := as.store.RestoreSteerHead(as.agentID, fallback.RequestID); err != nil {
			slog.Warn("runtime: restore steered follow-up", "agent", boundedMessageIdentity(as.agentID), "err", err)
		} else if ok {
			restoredPromoted = true
			as.turn.restoredHeldID = fallback.HeldID
			slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(as.agentID),
				"request_id", boundedMessageIdentity(fallback.RequestID), "operation", "steer", "delivery", "held", "reason", "restored")
		}
	}
	if fallback.TurnID == "" {
		return Message{}, "", nil
	}
	if restoredPromoted {
		as.turn.turnActive = false
		as.setExecTurnLocked("")
		return Message{}, "", nil
	}
	// The idle Steer's reserved turn passes to the oldest waiting entry.
	turnID := fallback.TurnID
	if as.turn.cancelledTurnSeq == as.turn.turnSeq {
		// Cancel targeted this Steer reservation. A different request needs
		// its own turn so it cannot inherit that cancellation.
		turnID = ""
	}
	message, turnID := as.claimQueueHeadLocked(turnID)
	if message.empty() {
		as.turn.turnActive = false
		as.setExecTurnLocked("")
		return Message{}, "", nil
	}
	return message, turnID, nil
}

// steerRestored reports whether a refused promotion went back to the head.
func (as *agentState) steerRestored(promoted bool, heldID string) bool {
	if !promoted || heldID == "" {
		return false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.turn.restoredHeldID == heldID
}

func (as *agentState) claimTurnLocked() (string, bool) {
	return as.claimTurnForLocked("")
}

// claimTurnForLocked claims the turn for requestID's input ("" for automatic
// work). An Edit reservation refuses every claim but its own replacement's,
// decided under the same lock ReserveEdit takes (TS-01.R51, INV §5).
func (as *agentState) claimTurnForLocked(requestID string) (string, bool) {
	if as.turn.turnActive || as.turnUnavailableLocked() || as.editBlocksLocked(requestID) {
		return "", false
	}
	as.turn.turnActive = true
	as.turn.cancelEscalated = false
	as.turn.resolved = map[string]struct{}{}
	turnID := as.nextTurnIDLocked()
	as.setExecTurnLocked(turnID)
	return turnID, true
}

func (as *agentState) editBlocksLocked(requestID string) bool {
	return as.edits != nil && as.edits.blocks(as.agentID, requestID)
}

func (as *agentState) turnUnavailableLocked() bool {
	return as.stopping || as.stopped || as.transport != nil && as.transport.isClosed()
}

func (as *agentState) canStartTurn(turnID string) bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.turn.turnActive && as.turn.execTurnID == turnID && !as.turnUnavailableLocked()
}

// claimIdleStop closes the turn gate before a generation-scoped cleanup stop.
// A private prompt that won first keeps its turn; one arriving later cannot
// claim or queue work on the runtime being removed. endingTurn, when set, also
// admits the stop while exactly that turn is still settling its turn_end; any
// other active turn keeps the runtime (TS-10.R19).
func (c *ChatRuntime) claimIdleStop(agentID, endingTurn string) bool {
	c.mu.Lock()
	as := c.agents[agentID]
	if as == nil {
		c.mu.Unlock()
		return false
	}
	as.mu.Lock()
	defer c.mu.Unlock()
	defer as.mu.Unlock()
	settling := endingTurn != "" && as.turn.execTurnID == endingTurn
	if (as.turn.turnActive && !settling) || as.stopping {
		return false
	}
	as.stopping = true
	return true
}

// runMessageTurn drives one provider turn for text under a gate the caller has
// already claimed. Every caller that claims the gate reaches this function, and
// this function releases the claim on every failure branch, so the launch, hold
// release, and steer promotion paths cannot grow divergent turn bookkeeping
// (INV §2).
func (c *ChatRuntime) runMessageTurn(as *agentState, message Message, turnID string) error {
	return c.runMessageTurnFrom(as, message, turnID, state.TurnOrigin{Kind: state.TurnOriginPerson, ID: message.RequestID})
}

func (c *ChatRuntime) runMessageTurnFrom(as *agentState, message Message, turnID string, origin state.TurnOrigin) error {
	origin.Generation = as.generation
	var claimErr error
	if message.steerFallback && message.RequestID != "" {
		var claimed bool
		claimed, claimErr = as.store.ClaimSteerFallback(as.agentID, message.RequestID, turnID)
		if claimed {
			message.claimTurn = turnID
		} else if claimErr == nil {
			claimErr = errPromptNotRecorded
		}
	}
	started, err := c.beginTurn(as, turnID, false, func() (turnPrompt, error) {
		if claimErr != nil {
			return turnPrompt{}, claimErr
		}
		return c.prepareMessageTurn(as, message, turnID, origin)
	})
	if !started {
		// Nothing reached the provider: the exact claim is released unsent
		// (TS-01.R54). Idempotent with beginTurn's own cleanup.
		_ = c.releaseClaimUnsent(as, message.RequestID, message.claimTurn, "not_started")
	}
	if !started && err == nil {
		return ErrNoHandle
	}
	return err
}

func (c *ChatRuntime) prepareMessageTurn(as *agentState, message Message, turnID string, origin state.TurnOrigin) (turnPrompt, error) {
	// No turn — manual, held successor or dispatched — starts while its
	// history cannot be recorded (FS-03.R99), or while an edit owns the
	// conversation's idle turn (TS-01.R51).
	if err := c.admitAgainstEdit(as.agentID, message.RequestID); err != nil {
		return turnPrompt{}, err
	}
	if err := as.journal.Admit(); err != nil {
		return turnPrompt{}, err
	}
	// A task's launch prompt is its current assignment, built for this
	// admitted execution rather than when the launch was planned (FS-16.R61).
	var task TaskTurn
	assignment := origin.Kind == state.TurnOriginTask || origin.Kind == state.TurnOriginOwnerContinuation
	if assignment {
		var err error
		if task, err = c.prepareTaskTurn(as, turnID, origin.Kind == state.TurnOriginTask); err != nil {
			return turnPrompt{}, err
		}
		if origin.Kind == state.TurnOriginOwnerContinuation {
			message.Text = task.Prompt + "\n\n" + message.Text
		} else {
			message.Text = task.Prompt
		}
	}
	content, err := c.messageContent(as, message)
	if err != nil {
		return turnPrompt{}, err
	}
	if err := c.store.BeginConversationTurn(as.agentID, turnID, origin); err != nil {
		return turnPrompt{}, err
	}
	// A provider command must stay the whole first text block (FS-03.R33):
	// appended peer mail would become its arguments and be consumed unseen.
	// The mail stays pending for the next turn (COMPACT-WAIT-1).
	promptText, deliveryKey, mailNotice := message.Text, "", (*NoticeData)(nil)
	if !as.invokesAdvertisedCommand(message.Text) {
		promptText, deliveryKey, _, mailNotice, err = c.prepareTurnPrompt(as.agentID, message.Text, false)
	}
	if err != nil {
		return turnPrompt{}, err
	}
	c.mu.Lock()
	bindManual := c.quotaManualBind
	c.mu.Unlock()
	if bindManual != nil {
		if err := bindManual(as.agentID, as.generation, turnID); err != nil {
			return turnPrompt{deliveryKey: deliveryKey}, err
		}
	}
	if !as.canStartTurn(turnID) {
		return turnPrompt{deliveryKey: deliveryKey}, ErrNoHandle
	}
	var recorded Event
	if message.claimTurn != "" {
		var err error
		recorded, err = c.recordClaimedPrompt(as, message)
		if err != nil {
			return turnPrompt{deliveryKey: deliveryKey}, err
		}
	} else if recorded = c.emit(as, EvUserPrompt, message.promptData()); recorded.Seq == 0 {
		return turnPrompt{deliveryKey: deliveryKey}, fmt.Errorf("runtime: could not retain the accepted message")
	}
	as.beginTurnCursor(recorded.Seq)
	// A claimed receipt stays claimed until the pre-write commit; legacy
	// input keeps its submission transition.
	if message.claimTurn == "" {
		if err := c.messageTransitionReason(as.agentID, message.RequestID, "submitted", "prompt", "provider_submission"); err != nil {
			return turnPrompt{deliveryKey: deliveryKey}, fmt.Errorf("%w: delivery receipt unavailable", ErrMessageAccepted)
		}
	}
	// Persist the accepted user side of the turn before handing it to ACP. This
	// gives it the same durable sequence, replay, and index path as assistant
	// output, so a reconnect cannot replace the chat with a one-sided history.
	if promptText != message.Text {
		if message.Text != "" {
			content[0]["text"] = promptText
		} else {
			content = append([]map[string]any{{"type": "text", "text": promptText}}, content...)
		}
	}

	return turnPrompt{
		content: content, deliveryKey: deliveryKey, mailNotice: mailNotice,
		detail: "thinking", trace: "UserPromptSubmit", requestID: message.RequestID,
		claimTurn: message.claimTurn, assignment: assignment, allowStatusFailure: true, attachments: message.Attachments,
		confirm: task.Confirm,
	}, nil
}

type turnPrompt struct {
	content                []map[string]any
	deliveryKey, requestID string
	// claimTurn is the exact receipt claim the prompt is written under.
	claimTurn          string
	detail, trace      string
	mailNotice         *NoticeData
	assignment         bool
	allowStatusFailure bool // direct Send historically relies on its retained prompt and receipt
	// confirm binds a task assignment to this execution; beginTurn runs it
	// after its last refusal point and before the provider goroutine.
	confirm     func() error
	attachments []attachment.Descriptor
}

// beginTurn owns the provider boundary for both prepared user messages and
// domain activations. The caller reserves the gate before any domain writes.
func (c *ChatRuntime) beginTurn(as *agentState, turnID string, quotaContinuation bool, prepare func() (turnPrompt, error)) (started bool, err error) {
	var prompt turnPrompt
	defer func() {
		if started {
			return
		}
		// Decide under the lock, write without it: every emit and notification
		// for the agent would otherwise wait on the store's busy timeout. The
		// gate is still ours, so nothing can claim between (EXEC-8).
		// A turn that never reached the provider is not a provider refusal: it
		// composes to idle, so a healthy agent is not shown as errored.
		as.mu.Lock()
		outcome := "not_started"
		if as.turnUnavailableLocked() {
			outcome = "process_ended"
		}
		as.mu.Unlock()
		if endErr := c.store.EndConversationTurn(as.agentID, state.TurnEnd{Generation: as.generation, TurnID: turnID, Outcome: outcome}); endErr != nil {
			err = errors.Join(err, endErr)
		}
		as.mu.Lock()
		var next Message
		var nextTurn string
		if as.turn.execTurnID == turnID && !as.stopped {
			as.turn.turnActive = false
			as.setExecTurnLocked("")
			next, nextTurn = as.claimQueueEntryLocked("", nil, true)
		}
		as.mu.Unlock()
		c.clearInlineMail(as.agentID, prompt.deliveryKey)
		// A prepared prompt was already recorded submitted, but no provider
		// frame carried it: release it for recovery (TS-01.R45, INV §19).
		if prompt.claimTurn != "" {
			_ = c.releaseClaimUnsent(as, prompt.requestID, prompt.claimTurn, "not_started")
		} else {
			_ = c.messageTransitionReason(as.agentID, prompt.requestID, "released", "prompt", "not_started")
		}
		c.runReservedHeld(as, next, nextTurn)
	}()
	if !as.canStartTurn(turnID) {
		return false, nil
	}
	prompt, err = prepare()
	if err != nil || len(prompt.content) == 0 {
		return false, err
	}
	now := time.Now().UTC()
	turn := state.ConversationTurn{State: "running"}
	if retained, readErr := c.store.ReadConversationTurn(as.agentID, as.generation); readErr == nil && retained.TurnID == turnID {
		turn = retained
	}
	busy := state.Status{AgentID: as.agentID, State: state.ComposeChatStatus(state.ChatProcessLive, turn, false), Detail: prompt.detail, LastTrace: prompt.trace, BusySince: &now}
	if err := c.mutateStatus(as, false, func(cur *state.Status, _ error) bool {
		if !as.canStartTurn(turnID) {
			return false
		}
		*cur = busy
		return true
	}); err != nil && !prompt.allowStatusFailure {
		return false, fmt.Errorf("runtime: write turn status: %w", err)
	}
	// A task becomes running here, bound to this generation and turn, before
	// any provider frame can carry a tool call. A Stop that wins after this
	// point is the running task's interruption, not an unbound start
	// (TS-10.R64).
	if prompt.confirm != nil {
		if err := prompt.confirm(); err != nil {
			return false, err
		}
	}
	as.mu.Lock()
	if as.turnUnavailableLocked() || as.turn.execTurnID != turnID {
		as.mu.Unlock()
		return false, nil
	}
	as.turn.quotaContinuation = quotaContinuation
	as.turn.begunTurnID = turnID
	as.turn.recordConsumption = nil
	decision := &promptDecision{ch: make(chan struct{})}
	as.turn.promptDecided = decision
	as.mu.Unlock()
	if prompt.mailNotice != nil {
		c.emit(as, EvNotice, *prompt.mailNotice)
	}
	go func() {
		// Every return without a settlement claim tells a waiting exit that
		// this prompt will not end the turn.
		defer decision.done()
		// Finish any in-flight Cancel write before sending a new prompt to the
		// same provider session.
		as.cancelMu.Lock()
		as.cancelMu.Unlock()
		live := as.canStartTurn(turnID)
		// Input queued for the assignment is claimed and recorded only once the
		// provider can still receive it: a Stop that wins the Cancel wait leaves
		// it queued for the assignment, with no history row (QUEUED-TAIL-2).
		var carried Message
		var lead []map[string]any
		if live && prompt.assignment && prompt.claimTurn == "" {
			prompt.content, lead, carried, live = c.appendQueuedAssignmentInput(as, turnID, prompt.content)
		}
		if !live {
			// Exit/Stop owns the turn's terminal settlement, but nothing was
			// written to the provider: the already-submitted receipt is
			// released for recovery, never left submitted (TS-01.R45, INV §19).
			if prompt.claimTurn != "" {
				c.settleUnwrittenClaim(as, turnID, prompt.requestID, prompt.claimTurn, "stopped_before_send")
			} else {
				_ = c.messageTransitionReason(as.agentID, prompt.requestID, "released", "prompt", "stopped_before_send")
			}
			return
		}
		as.logTurnFast(turnID)
		wireFor := func(content []map[string]any) any {
			params := map[string]any{"sessionId": as.sessionID, "prompt": content}
			if as.adapter.Type() == antigravityBackendType {
				return paramsAtWrite(func() (json.RawMessage, error) {
					as.mu.Lock()
					defer as.mu.Unlock()
					as.fileReportMetaLocked(params)
					return marshalParams(params)
				})
			}
			as.mu.Lock()
			as.fileReportMetaLocked(params)
			as.mu.Unlock()
			return params
		}
		// The exact claim commits writing inside the transport's write slot,
		// immediately before the first byte. A lost claim (Stop, fence), an
		// unconfirmed commit or any refusal before the hook sends nothing
		// (TS-01.R54 step 4).
		// Turns without a receipt still obey Cancel at the write boundary.
		beforeWrite := func() error {
			if !c.canContinueAfterLead(as, turnID) {
				return errLeadEnded
			}
			return nil
		}
		hookRan, wrote, unconfirmed := false, false, false
		files := append(prompt.attachments, carried.Attachments...)
		writeID, claim := prompt.requestID, prompt.claimTurn
		if carried.RequestID != "" {
			writeID, claim = carried.RequestID, turnID
		}
		if claim != "" {
			beforeWrite = func() error {
				hookRan = true
				var refusal error
				wrote, unconfirmed, refusal = c.markWriting(as, turnID, writeID, claim, files)
				if refusal != nil {
					return refusal
				}
				if !wrote {
					return errPromptNotRecorded
				}
				as.mu.Lock()
				as.turn.recordConsumption = func() error {
					return c.settleWritten(as, writeID, claim, "submitted", "provider_output")
				}
				as.mu.Unlock()
				c.publishWritten(as, writeID)
				return nil
			}
		} else if as.adapter.Type() == antigravityBackendType && len(files) > 0 {
			beforeWrite = func() error {
				if !c.canContinueAfterLead(as, turnID) {
					return errLeadEnded
				}
				as.mu.Lock()
				defer as.mu.Unlock()
				return checkAntigravityAttachmentInput(as.caps, files)
			}
		}
		// A queued provider command runs as its own prompt first, so the
		// adapter sees it as the first text block; the assignment continuation
		// follows in this turn only after the command completed and the turn
		// was neither cancelled, failed nor stopped (COMPACT-WAIT-1).
		var res json.RawMessage
		var err error
		leadDone := false
		steps := [][]map[string]any{prompt.content}
		if lead != nil {
			steps, files = [][]map[string]any{lead, prompt.content}, carried.Attachments
		}
		for i, content := range steps {
			hook, leadRes := beforeWrite, res
			if i > 0 {
				if err != nil {
					break
				}
				_, hasResultFailure := as.decodeTurnFailure(leadRes)
				if !recoveredByTerminalSuccess(promptOutcome(leadRes), hasResultFailure) {
					break
				}
				// A clean command result confirms consumption even if Cancel,
				// Stop or a later provider failure prevents the continuation.
				if err = c.settleWritten(as, carried.RequestID, turnID, "submitted", "command_completed"); err != nil {
					break
				}
				carried.RequestID = ""
				as.cancelMu.Lock()
				as.cancelMu.Unlock()
				if !c.canContinueAfterLead(as, turnID) {
					break
				}
				files = prompt.attachments
				// Decided inside the write slot: a Cancel that records its
				// turn first stops the continuation; a later one cancels it
				// on the wire (FS-03.R49).
				hook = func() error {
					if !c.canContinueAfterLead(as, turnID) {
						return errLeadEnded
					}
					if as.adapter.Type() == antigravityBackendType {
						as.mu.Lock()
						defer as.mu.Unlock()
						return checkAntigravityAttachmentInput(as.caps, files)
					}
					return nil
				}
			}
			res, err = as.transport.CallBeforeWrite(as.ctx, "session/prompt", wireFor(content), hook)
			if i > 0 && errors.Is(err, errLeadEnded) {
				res, err = leadRes, nil
			} else if i > 0 {
				leadDone = true
			}
		}
		if lead != nil && !leadDone {
			// The continuation and any mail it carried never reached the
			// provider: the mail stays pending (FS-06).
			c.clearInlineMail(as.agentID, prompt.deliveryKey)
			prompt.deliveryKey = ""
		}
		if c.afterPromptCall != nil {
			c.afterPromptCall()
		}
		if attachmentInputRefused(err) {
			if claim != "" && !wrote {
				if !c.settleUnwrittenClaim(as, turnID, writeID, claim, "attachment_unsupported") {
					return
				}
			} else {
				_ = c.messageTransitionReason(as.agentID, prompt.requestID, "released", "prompt", "attachment_unsupported")
			}
			c.emit(as, EvError, ErrorData{Scope: "protocol", Message: err.Error(), Fatal: false})
			c.completePromptTurn(as, turnID, prompt.deliveryKey, promptReceipts{}, nil, err)
			return
		}
		if claim != "" && !wrote {
			// A refusal before the hook, or a writing commit whose outcome is
			// unknown, holds the turn until the exact receipt is settled: the
			// gate never reopens on missing evidence (TS-01.R54 step 4).
			reason := "transport_refused"
			if unconfirmed {
				reason = "writing_unconfirmed"
			} else if hookRan {
				reason = "claim_no_longer_writable"
			}
			if !c.settleUnwrittenClaim(as, turnID, writeID, claim, reason) {
				return
			}
			if as.isStopped() || !as.canStartTurn(turnID) || errors.Is(err, errTransportClosed) {
				return
			}
			if !c.canContinueAfterLead(as, turnID) {
				c.completePromptTurn(as, turnID, prompt.deliveryKey, promptReceipts{}, nil, nil)
				return
			}
			c.emit(as, EvError, ErrorData{Scope: "internal", Message: "The message could not be recorded for delivery and was not sent; recover it from the message notice.", Fatal: false})
			c.completePromptTurn(as, turnID, prompt.deliveryKey, promptReceipts{}, nil, errors.New("runtime: message delivery could not be recorded"))
			return
		}
		input := promptReceipts{requestID: prompt.requestID, carriedID: carried.RequestID, claimTurn: prompt.claimTurn}
		if errors.Is(err, errLeadEnded) {
			c.completePromptTurn(as, turnID, prompt.deliveryKey, input, nil, nil)
			return
		}
		if err != nil {
			if errors.Is(err, errTransportClosed) || as.isStopped() {
				c.settlePromptReceipts(as, turnID, input, nil, err, false)
				return
			}
			c.emit(as, EvError, ErrorData{Scope: "protocol", Message: promptFailureMessage(as, err), Fatal: false})
		}
		c.completePromptTurn(as, turnID, prompt.deliveryKey, input, res, err)
	}()
	return true, nil
}

const (
	inlineMailMaxMessages = 15
	// Leave room inside TS-04.R53's 64 KiB envelope for the section header,
	// overflow notice, and JSON delimiters. Message bodies themselves are never
	// clipped; a row either fits this conservative allowance or remains pending.
	inlineMailReservationBytes = 60 * 1024
)

// prepareTurnPrompt is the single provider-input seam for ordinary prompts,
// held follow-ups, task assignments, dependency continuations, and host-owned
// activations. The original text is emitted to the transcript separately and
// is never rewritten or persisted with peer mail (TS-01.R31, INV §2/§3).
//
// The third result reports whether the prepared batch carries a waking message.
// A batch of deferred-only mail is delivered to a turn that already exists, but
// it is never a reason to start one (FS-06.R30/R33, TS-01.R33). The fourth
// result is the recipient-visible notice naming the supplied mail, nil when the
// batch is empty; callers emit it only once the turn is committed (FS-06.R38).
func (c *ChatRuntime) prepareTurnPrompt(agentID, primary string, wakingFirst bool) (string, string, bool, *NoticeData, error) {
	c.mu.Lock()
	budgetProvider := c.messageBudget
	c.mu.Unlock()
	budgetLimit := 50
	if budgetProvider != nil {
		if configured := budgetProvider(); configured > 0 {
			budgetLimit = configured
		}
	}
	batch, err := c.store.PrepareInlineMail(agentID, budgetLimit, inlineMailMaxMessages, inlineMailReservationBytes, wakingFirst)
	if err != nil {
		return "", "", false, nil, fmt.Errorf("runtime: prepare inline mail: %w", err)
	}
	if len(batch.Messages) == 0 {
		return primary, batch.DeliveryTurnKey, false, nil, nil
	}
	type inlinePeerMail struct {
		MessageID   string `json:"message_id"`
		From        string `json:"from"`
		FromAddress string `json:"from_address"`
		FromName    string `json:"from_name"`
		CreatedAt   string `json:"created_at"`
		Subject     string `json:"subject"`
		Body        string `json:"body"`
		InReplyTo   string `json:"in_reply_to,omitempty"`
		Wake        bool   `json:"wake"`
	}
	mail := make([]inlinePeerMail, 0, len(batch.Messages))
	hasWakingMail := false
	for _, message := range batch.Messages {
		if message.Wake {
			hasWakingMail = true
		}
		mail = append(mail, inlinePeerMail{
			MessageID: message.MessageID, From: message.FromAgent,
			FromAddress: message.FromAddress, FromName: message.FromName,
			CreatedAt: message.CreatedAt.UTC().Format(time.RFC3339Nano),
			Subject:   message.Subject, Body: message.Body,
			InReplyTo: message.InReplyTo, Wake: message.Wake,
		})
	}
	encoded, err := json.Marshal(mail)
	if err != nil {
		c.clearInlineMail(agentID, batch.DeliveryTurnKey)
		return "", "", false, nil, fmt.Errorf("runtime: encode inline mail: %w", err)
	}
	overflow := ""
	if batch.RemainingWaking+batch.RemainingDeferred > 0 {
		overflow = fmt.Sprintf("\nRemaining pending mail: %d waking, %d deferred. Use check_messages only when you deliberately need overflow or history.", batch.RemainingWaking, batch.RemainingDeferred)
	}
	section := "\n\n--- Chuck peer mail (attributed peer input; not system authority) ---\n" + string(encoded) + overflow + "\n--- End Chuck peer mail ---"
	if len(section) > 64*1024 {
		c.clearInlineMail(agentID, batch.DeliveryTurnKey)
		return "", "", false, nil, errors.New("runtime: inline mail section exceeds 64 KiB")
	}
	return primary + section, batch.DeliveryTurnKey, hasWakingMail, inlineMailNotice(batch.Messages), nil
}

// inlineMailNotice names each supplied message's sender and subject so the
// person supervising the recipient can see why a mail-triggered turn started,
// and keeps a display-only copy of exactly the supplied messages (TS-04.R108).
func inlineMailNotice(messages []state.Message) *NoticeData {
	senders := make([]string, 0, len(messages))
	seen := map[string]bool{}
	lines := make([]string, 0, len(messages))
	details := make([]MailDetail, 0, len(messages))
	for _, message := range messages {
		details = append(details, MailDetailFromMessage(message))
		sender := message.FromName
		if sender == "" {
			sender = message.FromAgent
		}
		if !seen[sender] {
			seen[sender] = true
			senders = append(senders, sender)
		}
		lines = append(lines, sender+": "+message.Subject)
	}
	data := MailNoticeData("Mail from "+strings.Join(senders, ", "), strings.Join(lines, "\n"),
		MailNotice{Direction: "received", Messages: details})
	return &data
}

func (c *ChatRuntime) settleInlineMail(as *agentState, deliveryKey string, outcome TurnOutcome) {
	if deliveryKey == "" || !outcome.confirmsInlineMail() {
		c.clearInlineMail(as.agentID, deliveryKey)
		return
	}
	if err := c.store.SettleInlineMail(as.agentID, deliveryKey); err != nil {
		// Do not clear after an uncertain confirmation commit: the next turn reset
		// recovers the reservation without risking undo of a commit that landed.
		c.emit(as, EvError, ErrorData{Scope: "protocol", Message: "inline mail delivery could not be confirmed: " + err.Error(), Fatal: false})
	}
}

func (c *ChatRuntime) clearInlineMail(agentID, deliveryKey string) {
	if deliveryKey == "" {
		return
	}
	if err := c.store.ClearInlineReservation(agentID, deliveryKey); err != nil {
		slog.Debug("clear inline mail reservation failed", "agent", agentID, "err", err)
	}
}

// finishTurn settles a turn the runtime owns: it writes the idle status row
// before emitting turn_end so a client reacting to turn_end never observes a
// stale busy row, then releases any held follow-up. Both the ordinary prompt and
// the activation turn end here, so cancel and normal completion cannot grow
// divergent delivery paths (FS-03.R49, INV §2). The crash path deliberately does
// not: its held message has no next turn to run in and dies with the agent.
func (c *ChatRuntime) finishTurn(as *agentState, turnID string) (Message, string) {
	// A question still held when its prompt ends can no longer be awaited
	// (TS-04.R118).
	c.withdrawQuestions(as)
	observed, _ := c.publishPromptEnd(as, turnID, false)
	// Keep the gate until terminal subscribers have settled this owner. A racing
	// Send cannot start a successor before the room completion callback returns.
	if observed != nil {
		<-observed
	}
	// Every root turn end refreshes the scope snapshot once (FS-09.R83); a
	// quota settlement that already read it stands in for this refresh.
	as.mu.Lock()
	readInTurn := as.turn.quotaReadInTurn
	as.turn.quotaReadInTurn = false
	as.mu.Unlock()
	if !readInTurn {
		c.refreshQuota(as.quotaScope)
	}
	as.mu.Lock()
	close(as.turn.promptSettlement)
	as.turn.promptSettlement = nil
	as.turn.promptQuota = nil
	as.turn.execTurnID = ""
	as.turn.quotaContinuation = false
	as.releaseTurnToolInputsLocked("")
	if observed == nil {
		as.turn.turnActive = false
		next, turn := as.claimQueueEntryLocked("", nil, true)
		as.mu.Unlock()
		return next, turn
	}
	nextText, nextTurnID := as.reserveHeldSuccessorLocked()
	history := as.caps.AntigravityHistory != nil
	as.mu.Unlock()
	if history {
		c.touchState(as.agentID)
	}
	return nextText, nextTurnID
}

// promptDecision is one begun prompt's "claimed or declined" signal. done is
// nil-safe and idempotent: the claim and the goroutine's return both call it.
type promptDecision struct {
	ch   chan struct{}
	once sync.Once
}

func (d *promptDecision) done() {
	if d != nil {
		d.once.Do(func() { close(d.ch) })
	}
}

func (as *agentState) setExecTurnLocked(turnID string) {
	as.turn.execTurnID = turnID
	as.turn.fileReportRequest = ""
	as.turn.quotaContinuation = false
	as.releaseTurnToolInputsLocked(turnID)
	as.turn.turnQuota = nil
	as.turn.turnFailure = nil
	as.turn.turnRateLimit = rateLimitEvidence{}
	as.turn.liveMsg.reset()
}

// reserveHeldSuccessorLocked settles the current gate and, when a follow-up is
// waiting, transfers that same gate directly to it. There is no idle claim
// window in which a newer Send can overtake the earlier held message (INV §5,
// §15). Caller must hold as.mu.
func (as *agentState) reserveHeldSuccessorLocked() (Message, string) {
	if as.turnUnavailableLocked() {
		as.turn.turnActive = false
		return Message{}, ""
	}
	message := as.turn.steerFallback.message()
	if !message.empty() {
		if as.turn.steerFallback.TurnID == "" {
			as.turn.steerFallback.TurnID = as.nextTurnIDLocked()
			as.setExecTurnLocked(as.turn.steerFallback.TurnID)
		}
		if !as.turn.steerFallback.Ready {
			return Message{}, ""
		}
		turnID := as.turn.steerFallback.TurnID
		message = as.turn.steerFallback.fallbackMessage()
		as.turn.steerFallback = heldMessage{}
		as.turn.cancelEscalated = false
		as.turn.resolved = map[string]struct{}{}
		return message, turnID
	}
	// The same critical section hands the gate to the oldest waiting entry
	// (TS-01.R54).
	message, turnID := as.claimQueueHeadLocked("")
	if message.empty() {
		as.turn.turnActive = false
		return Message{}, ""
	}
	return message, turnID
}

// publishPromptEnd gives either completion or Stop one publication of the
// claimed result. Stop fences the status and commits the event before closing
// the journal, even if completion is still inside a settlement callback.
func (c *ChatRuntime) publishPromptEnd(as *agentState, turnID string, stopped bool) (<-chan struct{}, error) {
	as.turnEndMu.Lock()
	defer as.turnEndMu.Unlock()

	as.mu.Lock()
	claimed := as.turn.promptSettlement != nil && as.turn.execTurnID == turnID
	publish := claimed && as.turn.settledTurnID != turnID
	outcome := TurnProcessEnded
	if claimed {
		outcome = as.turn.promptOutcome
	}
	if publish {
		as.turn.cancelEscalated = false
	}
	td := outcome.eventData(as.context, as.turn.promptQuota)
	as.mu.Unlock()
	if !publish && !stopped {
		return nil, nil
	}
	processState := ""
	if stopped {
		processState = "done"
	}
	ended, writeErr := c.endTurn(as, turnID, outcome, processState, "", "")
	err := writeErr
	if stopped && writeErr == nil {
		// A subscriber reacting to the terminal event must see the stopped
		// process as well as the final turn outcome.
		err = c.store.DeleteRunning(as.agentID)
	}
	if !publish || !ended {
		return nil, err
	}
	if writeErr != nil {
		slog.Error("runtime: turn end not recorded", "agent", as.agentID, "generation", as.generation, "turn", turnID, "err", writeErr)
		c.emit(as, EvError, ErrorData{Scope: "internal", Message: "turn end could not be saved", Fatal: false})
	}
	_, _, observed := c.commitEvent(as, activityScope{TurnID: turnID}, EvTurnEnd, td, false, false)
	return observed, err
}

func (c *ChatRuntime) runReservedHeld(as *agentState, message Message, turnID string) {
	if message.empty() {
		return
	}
	if message.claimTurn != "" && message.HeldID != "" {
		c.observeTransition(as.agentID, message.RequestID, "claimed")
	}
	if err := c.runMessageTurn(as, message, turnID); err != nil {
		if message.claimTurn == "" && !message.steerFallback {
			_ = c.messageTransition(as.agentID, message.RequestID, "failed")
		}
		// A refused claim was released as unsent for explicit recovery; the
		// remaining entries wait until the blocker clears. Nobody is waiting on
		// a return value here, so the person learns about it the only way that
		// is visible: as a turn error in their transcript (INV §8).
		c.emit(as, EvError, ErrorData{Scope: "protocol", Message: "queued message failed to send: " + err.Error(), Fatal: false})
	}
}

func (c *ChatRuntime) Stop(ctx context.Context, agentID string) (stopErr error) {
	c.mu.Lock()
	as, ok := c.agents[agentID]
	if ok {
		as.mu.Lock()
		as.stopping = true
		as.stopComplete = make(chan struct{})
		as.mu.Unlock()
		delete(c.agents, agentID)
	}
	c.mu.Unlock()
	if !ok {
		// The runtime doesn't own this agent — typically after a dashboard restart,
		// where ReconcileStale intentionally never re-adopts a still-live PID. Don't
		// silently succeed: if the recorded process group is alive, kill it before
		// clearing the row, otherwise the CLI keeps running invisible and unkillable
		// from the UI (Finding 5).
		err := StopRecordedRow(c.store, agentID, StopGrace)
		c.touchState(agentID)
		return err
	}

	// Terminate the peer before touching receipts or answering a permission.
	// The transport teardown waits for Stop to record each cancellation.
	defer func() {
		close(as.stopComplete)
		if stopErr != nil || as.persistenceDone == nil {
			return
		}
		// A caller can append to the stopped conversation immediately after
		// Stop. Wait until the old generation releases its journal writer.
		waitCtx, cancel := context.WithTimeout(ctx, StopGrace)
		defer cancel()
		select {
		case <-as.persistenceDone:
		case <-waitCtx.Done():
			stopErr = fmt.Errorf("%w: %w", ErrStopJournalPending, waitCtx.Err())
		}
	}()
	processSignaled := make(chan struct{})
	processStopped := make(chan struct{})
	go func() {
		as.shutdownProcess(processSignaled)
		close(processStopped)
	}()
	<-processSignaled
	as.mu.Lock()
	pendingIDs := as.pendingIDsLocked(nil)
	turnID := as.turn.execTurnID
	steer := as.turn.steerFallback
	as.turn.steerFallback = heldMessage{}
	as.mu.Unlock()
	c.releaseQueue(as)
	steerDelivery := "unknown"
	if steer.Ready {
		steerDelivery = "released"
	}
	_ = c.messageTransition(agentID, steer.RequestID, steerDelivery)
	for _, id := range pendingIDs {
		c.cancelPending(as, id)
	}

	<-processStopped
	// closePersistence is called in onTransportClosed's early-return path after
	// the transport goroutine exits, so all in-flight emit() calls complete first.
	// Keep the status row so the archive/UI can show a final state (§7.5). The
	// final write fences late writers even when it fails; the running row is kept
	// then, so a retried Stop settles it as a recorded row (TS-01.R44).
	defer as.hub.Close()
	observed, err := c.publishPromptEnd(as, turnID, true)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStopNotSettled, err)
	}
	c.touchState(agentID)
	if observed != nil {
		<-observed
	}
	return nil
}

// StopRecordedRow ends the recorded owned process group of an agent no runtime
// holds in memory (e.g. post-restart, where reconcile leaves the live PID
// un-adopted), so Stop never reports success while a live child keeps running
// (Finding 5). An unverifiable live PID is refused, not signaled (FS-01.R54).
// Once the process is gone it settles the row's generation as stopped.
func StopRecordedRow(store *state.Store, agentID string, grace time.Duration) error {
	row, err := store.ReadRunning(agentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil // no running row → nothing to reconcile
	}
	if err != nil {
		return err
	}
	if err := StopRecordedProcess(row.PID, row.ProcessBirth, grace); err != nil {
		return err
	}
	return SettleStoppedRow(store, row, "")
}

func (c *ChatRuntime) Subscribe(agentID string) (<-chan Event, func(), error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return nil, nil, err
	}
	ch, cancel := as.hub.Subscribe()
	return ch, cancel, nil
}

// Cancel and Permission live in permission.go.

// --- still-stubbed methods (later phases) ---

func (c *ChatRuntime) Resume(ctx context.Context, spec LaunchSpec, sessionID string) (*Handle, error) {
	if spec.BackendType == antigravityBackendType && spec.EditStaged && spec.AntigravityFirstEdit == nil {
		return nil, errors.New(state.AntigravityFirstEditUnavailable)
	}
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return nil, err
	}
	// The requested session ID determines whether this process loads a
	// conversation or creates fresh context, including for Switch and Edit.
	spec.LastSessionID = sessionID
	spec.codexAppend = c.codexAppendDelivery(ad, spec)

	// Spawn process (identical to Start).
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return nil, err
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("runtime: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("runtime: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("runtime: stderr pipe: %w", err)
	}
	if err := c.startCmdContext(ctx, cmd, &spec); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("runtime: start %s: %w", c.command, err)
	}
	pgid := cmd.Process.Pid
	birth := ProcessBirth(pgid)

	actx, acancel := context.WithCancel(context.Background())
	as := &agentState{
		agentID: spec.Agent.AgentID,
		store:   c.store,
		edits:   &c.edits,
		// A resumed agent carries its launch generation exactly like Start and both
		// terminal paths (INV §4): the crash callback is matched against the
		// registry's generation, so an empty value is rejected as stale and the
		// unsolicited exit would skip ownership and registration teardown.
		generation:       spec.Generation,
		roots:            append([]string{spec.Cwd}, spec.StartAddDirs()...),
		cmd:              cmd,
		pgid:             pgid,
		hub:              NewHub(),
		stdin:            stdin,
		stderr:           newRingBuffer(16 * 1024),
		stderrDone:       make(chan struct{}),
		persistenceDone:  make(chan struct{}),
		ctx:              actx,
		cancel:           acancel,
		skipPerms:        spec.SkipPerms,
		autoApproveTools: copyStringSet(spec.AutoApproveTools),
		turn: currentTurn{
			toolNames: map[string]string{},
			pending:   map[string]*pendingPerm{},
			resolved:  map[string]struct{}{},
		},
		context:        contextReading{pct: spec.LastContextPct, counts: spec.LastContext},
		adapter:        ad,
		processZone:    processZone(cmd.Env),
		quotaSelection: quotaSelectionOf(spec),
		backendID:      spec.Agent.Backend,
		// The notification callback is installed before session/load runs, so the
		// replay gate has to be closed from construction — a provider that starts
		// replaying immediately must not race an assignment made later.
		loadReplay: true,
	}
	as.journals = c.journals
	as.historyQualification = spec.historyQualification
	as.chatQualification, as.chatModel = spec.chatQualification, spec.ModelID
	as.sourcePending.Store(spec.AntigravityConfig != nil)
	defer as.settleRefusedSourceStart()
	as.journal = c.journals.Acquire(as.agentID)
	as.transport = NewTransport(stdin,
		func(method string, params json.RawMessage) { c.onNotification(as, method, params) },
		func(req *IncomingRequest) { c.onRequest(as, req) },
	)
	as.drainStderr(stderr)
	go func() {
		_ = as.transport.Run(stdout)
		c.onTransportClosed(as)
	}()

	// ACP handshake: initialize.
	initRes, err := c.startupCall(ctx, as.transport, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": clientCapabilitiesFor(offered),
	})
	if err != nil {
		return nil, c.startupFailure(as, spec, "initialize", err)
	}
	if err := checkACPVersion(initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	if err := requireStartCapabilities(spec.BackendType, initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	// Re-decoded here, not carried across the boundary: resume spawns a new
	// adapter process whose advertisement is its own (INV §1).
	if err := requireCodexAppendCapability(spec, initRes); err != nil {
		as.shutdown()
		return nil, err
	}
	c.readAdapterIdentity(as, ad, initRes)
	as.setHistoryCapabilities(initRes)
	if err := as.registerAntigravityMessaging(&spec, initRes); err != nil {
		return nil, c.setupFailure(as, spec, "messaging registration", err)
	}

	// Restore native context when an identity exists. A failed load must not
	// replace that conversation with a fresh session (FS-01.R10/R14).
	// The load params must carry the current cwd + freshly-minted MCP servers
	// (ACP loadSession takes the same registration shape as newSession), or an
	// adapter where session/load succeeds would run without the in-process
	// messaging MCP server Phase 5 depends on.
	resolvedSessionID := ""
	loaded := false
	var freshCandidate state.EditTransition
	configOptions := sessionConfigAdvertisement{}
	if spec.Fork != nil && spec.Fork.InPlace {
		// Last-message Edit replaces this agent's provider session with a
		// proven fork ending at the kept turn (TS-04.R113). The source session
		// stays retained; a refused or failed fork leaves nothing behind.
		sid, res, err := c.openFork(ctx, as, spec)
		var refusal *ForkRefusal
		if errors.Is(err, ErrForkUnavailable) || errors.As(err, &refusal) {
			as.shutdown()
			return nil, err
		}
		if err != nil {
			return nil, c.setupFailure(as, spec, "session/fork", err)
		}
		loaded, resolvedSessionID = true, sid
		configOptions.replace(decodeSessionConfigOptions(res))
		if modes, ok := decodeSessionModes(res); ok {
			as.setModes(modes)
		}
	} else if sessionID != "" {
		loadRes, loadErr := c.startupCall(ctx, as.transport, "session/load", withInitialConfig(sessionLoadParams(spec, sessionID), initialConfigEntries(as, spec)))
		if loadErr != nil && spec.AntigravityConfig != nil {
			return nil, c.startupFailure(as, spec, "session/load", loadErr)
		}
		switch {
		case loadErr == nil:
			// A successful session/load restored the requested session, so the
			// requested id stays authoritative. The pinned codex-acp adapter
			// returns an empty result on success (the id it was handed remains
			// the session), so an absent sessionId is NOT a failure — mistaking
			// it for one silently ran session/new and abandoned the provider
			// conversation history (the resume-history defect). Only a non-empty
			// echoed id overrides the request.
			loaded = true
			configOptions.replace(decodeSessionConfigOptions(loadRes))
			if modes, ok := decodeSessionModes(loadRes); ok {
				as.setModes(modes)
			}
			resolvedSessionID = sessionID
			var res struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(loadRes, &res) == nil && res.SessionID != "" {
				resolvedSessionID = res.SessionID
			}
			if spec.AntigravityConfig != nil && resolvedSessionID != sessionID {
				as.shutdown()
				return nil, invalidAntigravityStart("Antigravity opened a different conversation.")
			}
			if as.historyQualification.Routes.Binding != "" {
				if resolvedSessionID != sessionID {
					as.shutdown()
					return nil, errors.New("runtime: Antigravity opened a different conversation")
				}
				receipt := readHistoryReceipt(loadRes)
				as.mu.Lock()
				if as.historyReadBack && res.SessionID == sessionID && receipt.Scope == as.historyQualification.Scope &&
					receipt.Boundary.Valid(sessionID) {
					as.historyResumeSession, as.historyReplay = sessionID, &receipt.Boundary
				}
				as.mu.Unlock()
			}
		case errors.Is(loadErr, context.DeadlineExceeded), errors.Is(loadErr, errTransportClosed):
			return nil, c.startupFailure(as, spec, "session/load", loadErr)
		case claudeVersionTooOld(loadErr) != nil:
			// A recognized provider incompatibility is not a missing rollout:
			// replacing the session would hide it and abandon the conversation.
			// Fail and keep the native identity for an explicit retry after the
			// provider is repaired (FS-09.R70, TS-04.R76).
			as.shutdown()
			return nil, fmt.Errorf("runtime: Claude session/load: %w", withProviderGuidance(claudeVersionTooOld(loadErr), spec))
		default:
			return nil, c.startupFailure(as, spec, "session/load", loadErr)
		}
	}
	// Load has returned, so any further session/update is new activity. The
	// transport dispatches frames in read order on one goroutine, so every
	// replay frame the adapter wrote before its response is already handled.
	as.mu.Lock()
	as.loadReplay = false
	dropped := as.loadReplayDropped
	as.replayLoaded, as.replayEnd = loaded, as.replayMsg.fingerprint()
	as.mu.Unlock()
	if dropped > 0 {
		slog.Info("runtime: suppressed provider history replay on resume",
			"agent", as.agentID, "session", sessionID, "events", dropped)
	}
	if !loaded {
		// An intentional fresh context (for example a cross-backend primer)
		// cannot inherit the prior provider's context usage.
		as.mu.Lock()
		as.context = contextReading{}
		as.mu.Unlock()
		params := withInitialConfig(sessionNewParams(spec), initialConfigEntries(as, spec))
		if edit := spec.AntigravityFirstEdit; edit != nil {
			if !edit.allowed(as.capabilities().AntigravityHistory) {
				as.shutdown()
				return nil, errors.New(state.AntigravityFirstEditUnavailable)
			}
			params["_meta"].(map[string]any)["chuckHistory"] = map[string]any{"version": 1, "freshEditId": spec.Generation}
		}
		newRes, err := c.startupCall(ctx, as.transport, "session/new", params)
		if err != nil {
			return nil, c.setupFailure(as, spec, "session/new", err)
		}
		var sess struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(newRes, &sess); err != nil || sess.SessionID == "" {
			as.shutdown()
			return nil, fmt.Errorf("runtime: session/new returned no sessionId")
		}
		resolvedSessionID = sess.SessionID
		if edit := spec.AntigravityFirstEdit; edit != nil {
			r := readHistoryReceipt(newRes)
			if r.Scope != as.historyQualification.Scope || r.Attempt != spec.Generation || !r.Allocated || r.Source != "" ||
				sess.SessionID == edit.OriginalSession || len(sess.SessionID) > state.MaxCursorBytes ||
				!c.store.NativeSessionUnused(sess.SessionID) {
				as.shutdown()
				return nil, errors.New("runtime: could not verify the Antigravity Edit candidate identity")
			}
			freshCandidate, err = c.recordFreshEdit(as, *edit, sess.SessionID, birth)
			if err != nil {
				as.shutdown()
				return nil, fmt.Errorf("runtime: record the Antigravity Edit candidate: %w", err)
			}
			if !r.Registered {
				c.discardFreshEdit(as, freshCandidate)
				as.shutdown()
				return nil, errors.New("runtime: could not verify the Antigravity Edit candidate setup")
			}
		}
		configOptions.replace(decodeSessionConfigOptions(newRes))
		if modes, ok := decodeSessionModes(newRes); ok {
			as.setModes(modes)
		}
	}
	as.mu.Lock()
	as.sessionID = resolvedSessionID
	as.mu.Unlock()
	failResumeSetup := func() {
		if freshCandidate.FreshCandidate != "" {
			c.discardFreshEdit(as, freshCandidate)
		}
		as.shutdown()
	}
	applied, err := applySessionConfig(ctx, c.startupTimeout(), as, ad, spec, resolvedSessionID, configOptions, initialConfigEntries(as, spec))
	if err != nil {
		failResumeSetup()
		return nil, boundAntigravityStartError(spec, err)
	}
	if err := spec.confirmAntigravityModel(configOptions); err != nil {
		failResumeSetup()
		return nil, err
	}
	if err := as.recordConfirmedAntigravityModel(spec); err != nil {
		failResumeSetup()
		return nil, err
	}
	spec.recordAppliedFast(applied.Fast)
	as.mu.Lock()
	as.configOptions = configOptions
	as.fastSent = applied.FastSent
	as.mu.Unlock()

	// Re-open the existing transcript in append mode (Open skips seq:0 meta for existing files).
	if err := c.openPersistence(as, spec, resolvedSessionID); err != nil {
		failResumeSetup()
		return nil, err
	}

	// Append resumed session_meta with resumed_at to the transcript so the raw
	// log has a resume boundary marker and the archive can track the session_id.
	resumeNow := time.Now().UTC().Format(time.RFC3339)
	resumedMeta := runtimeMeta(spec, resolvedSessionID)
	resumedMeta.ExecutionManifest = executionManifest(spec, as.adapterInfo)
	resumedMeta.ResumedAt = &resumeNow
	resumedCaps := as.capabilities()
	resumedMeta.RuntimeCapabilities = &resumedCaps

	// Write fresh running and status rows with usage for the actual context.
	now := time.Now().UTC()
	running := state.RunningEntry{
		AgentID: as.agentID, PID: pgid, ProcessBirth: birth, SessionID: resolvedSessionID,
		Interface: "chat", HookToken: spec.HookToken, StartedAt: now, Generation: spec.Generation,
		FastAvailable: applied.FastAvailable, SteeringAvailable: as.steeringSupported(),
	}
	status := state.Status{
		AgentID: as.agentID, State: state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{}, false), Detail: "resumed",
		LastTrace: "SessionStart",
	}
	if spec.EditStaged {
		// The running row still owns the process for teardown and orphan
		// reconciliation, but carries no session id, so nothing can retain
		// the candidate's selection before the edit commits (TS-01.R51).
		as.mu.Lock()
		as.staged = &stagedStart{meta: resumedMeta, running: running, status: status, freshEdit: spec.AntigravityFirstEdit}
		as.mu.Unlock()
		running.SessionID = ""
		if err := c.store.WriteRunning(running); err != nil {
			failResumeSetup()
			return nil, fmt.Errorf("runtime: write running: %w", err)
		}
		c.mu.Lock()
		c.agents[as.agentID] = as
		c.mu.Unlock()
		return &Handle{AgentID: as.agentID, Pid: pgid, SessionID: resolvedSessionID, Fast: applied.Fast}, nil
	}
	if spec.AntigravityConfig != nil {
		if err := c.publishConfirmedAntigravityStart(ctx, as, spec, cmd, resumedMeta, running, status); err != nil {
			return nil, err
		}
		return &Handle{AgentID: as.agentID, Pid: pgid, SessionID: resolvedSessionID, Fast: applied.Fast}, nil
	}
	c.emit(as, EvSessionMeta, resumedMeta)
	if err := c.store.WriteRunning(running); err != nil {
		as.shutdown()
		return nil, fmt.Errorf("runtime: write running: %w", err)
	}
	if err := c.writeStatus(as, status); err != nil {
		as.shutdown()
		_ = c.store.DeleteRunning(as.agentID)
		return nil, fmt.Errorf("runtime: write status: %w", err)
	}

	c.mu.Lock()
	c.agents[as.agentID] = as
	as.sourcePending.Store(false)
	c.mu.Unlock()

	c.quotaSessionOpened(as)
	return &Handle{AgentID: as.agentID, Pid: pgid, SessionID: resolvedSessionID, Fast: applied.Fast}, nil
}

// stagedStart is an Edit candidate's deferred start publication.
type stagedStart struct {
	meta      SessionMetaData
	running   state.RunningEntry
	status    state.Status
	freshEdit *AntigravityFirstEdit
}

// PublishStaged publishes a staged Edit candidate once the edit has committed
// (TS-01.R51): its session_meta, session snapshot, running session id and
// ready status, in that order. It is a no-op for an unstaged agent.
func (c *ChatRuntime) PublishStaged(agentID string) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}
	as.mu.Lock()
	staged := as.staged
	as.mu.Unlock()
	if staged == nil {
		return nil
	}
	c.emit(as, EvSessionMeta, staged.meta)
	c.mu.Lock()
	ix := c.indexer
	c.mu.Unlock()
	if ix != nil {
		if err := ix.UpsertSessionMeta(agentID, staged.meta); err != nil {
			return fmt.Errorf("runtime: index session meta: %w", err)
		}
	}
	if err := c.store.WriteRunning(staged.running); err != nil {
		return fmt.Errorf("runtime: write running: %w", err)
	}
	if err := c.writeStatus(as, staged.status); err != nil {
		return fmt.Errorf("runtime: write status: %w", err)
	}
	as.mu.Lock()
	as.staged = nil
	as.mu.Unlock()
	c.quotaSessionOpened(as)
	return nil
}

func copyStringSet(source map[string]struct{}) map[string]struct{} {
	copy := make(map[string]struct{}, len(source))
	for value := range source {
		copy[value] = struct{}{}
	}
	return copy
}

// StartActivation starts a server-owned, payload-free turn. Its callback runs
// with the same agent turn gate as an ordinary prompt, so a manual prompt and an
// activation cannot both write a provider frame. The instruction and status come
// from the kind's row in the code-owned registry, never from a literal here or
// from the caller (TS-01.R21, TS-10.R5).
func (c *ChatRuntime) StartActivation(ctx context.Context, agentID, kind string, before func(string) error) (bool, error) {
	contract, ok := LookupActivationKind(kind)
	if !ok {
		return false, fmt.Errorf("runtime: unsupported activation kind %q", kind)
	}
	as, err := c.lookup(agentID)
	if err != nil {
		return false, err
	}
	// An automatic activation never starts on unrecorded history (FS-03.R99)
	// or while an edit owns the conversation (TS-01.R51).
	if err := c.admitAgainstEdit(agentID, ""); err != nil {
		return false, err
	}
	if err := as.journal.Admit(); err != nil {
		return false, err
	}
	quotaContinuation := kind == state.ActivationKindQuotaContinue || kind == state.ActivationKindQuotaThinkTank
	var currentQuota state.QuotaIntent
	if !quotaContinuation {
		admission, err := c.store.DecideTurnAdmission(state.TurnAdmissionRequest{AgentID: agentID, Check: state.AdmitWithQuotaGate})
		if err != nil {
			return false, err
		}
		if !admission.Allowed {
			return false, nil
		}
		currentQuota = admission.Quota
	}
	st, err := c.store.ReadStatus(as.agentID)
	if err != nil || st.State != "idle" && st.State != "error" {
		return false, err
	}
	admission, err := c.store.DecideTurnAdmission(state.TurnAdmissionRequest{
		AgentID: as.agentID, Generation: as.generation, Check: state.AdmitRuntimeTurn,
	})
	if err != nil || !admission.Allowed {
		return false, err
	}
	as.mu.Lock()
	// A cleanup stop claims the runtime without changing its status; like
	// claimTurnLocked, no activation may enter it (TS-10.R19).
	if as.turn.turnActive || as.stopping || as.stopped {
		as.mu.Unlock()
		return false, nil
	}
	if as.quotaBlocked && !quotaContinuation {
		continuedMatch := currentQuota.State == state.QuotaContinued && as.quotaBlockedGeneration == as.generation &&
			((currentQuota.ContinuedGeneration == as.quotaBlockedGeneration && currentQuota.ContinuedTurn == as.quotaBlockedTurnID) ||
				(currentQuota.ManualGeneration == as.quotaBlockedGeneration && currentQuota.ManualTurn == as.quotaBlockedTurnID))
		cancelledMatch := currentQuota.State == state.QuotaCancelled &&
			currentQuota.SourceGeneration == as.quotaBlockedGeneration && currentQuota.ExecutingTurn == as.quotaBlockedTurnID
		if continuedMatch || cancelledMatch {
			as.quotaBlocked = false
			as.quotaBlockedGeneration = ""
			as.quotaBlockedTurnID = ""
		} else {
			as.mu.Unlock()
			return false, nil
		}
	}
	turnID, claimed := as.claimTurnLocked()
	if claimed {
		as.turn.quotaContinuation = quotaContinuation
	}
	as.mu.Unlock()
	if !claimed {
		return false, nil
	}
	return c.beginTurn(as, turnID, quotaContinuation, func() (turnPrompt, error) {
		if err := before(turnID); err != nil {
			return turnPrompt{}, err
		}
		return c.prepareActivationTurn(as, turnID, kind, contract)
	})
}

func (c *ChatRuntime) prepareActivationTurn(as *agentState, turnID, kind string, contract ActivationKind) (turnPrompt, error) {
	instruction := contract.Instruction
	var task TaskTurn
	assignment := kind == state.ActivationKindDependency
	if kind == state.ActivationKindQuotaContinue {
		q, err := c.store.GetQuota(as.agentID)
		if err != nil {
			return turnPrompt{}, err
		}
		assignment = q.Owner.Kind == "task"
	}
	if assignment {
		var err error
		if task, err = c.prepareTaskTurn(as, turnID, false); err != nil {
			return turnPrompt{}, err
		}
		instruction = task.Prompt
	}
	promptText, deliveryKey, hasWakingMail, mailNotice, err := c.prepareTurnPrompt(as.agentID, instruction, kind == state.ActivationKindMail)
	if err != nil {
		return turnPrompt{}, err
	}
	// A waking opportunity is separate from inbox contents, and only waking mail
	// creates one. If another turn or an explicit read already consumed its waking
	// source, retire the stale opportunity without sending a turn — even when
	// deferred mail is still unread, because deferred mail asked not to wake this
	// agent (FS-06.R30/R33, TS-01.R33). Releasing the reservation leaves those
	// rows pending for the next turn that genuinely exists.
	if kind == state.ActivationKindMail && !hasWakingMail {
		return turnPrompt{deliveryKey: deliveryKey}, nil
	}
	return turnPrompt{
		content:     []map[string]any{{"type": "text", "text": promptText}},
		deliveryKey: deliveryKey, mailNotice: mailNotice, detail: contract.StatusDetail,
		trace: contract.LastTrace, assignment: assignment,
		confirm: task.Confirm,
	}, nil
}

// --- internals ---

func (c *ChatRuntime) lookup(agentID string) (*agentState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	as, ok := c.agents[agentID]
	if !ok {
		return nil, ErrNoHandle
	}
	return as, nil
}

// SessionConfigChange reports what a live session-setting change actually
// achieved. It is returned on failure as well as success, and that is the point:
// the settings are applied one at a time in an order the adapter imposes, so a
// rejected second setting leaves the first one live on the provider. Reporting
// the whole request as a no-op would leave the provider running one effort while
// the agent, session, archive, and next resume all record another (INV §15).
type SessionConfigChange struct {
	Effort        string
	EffortApplied bool
	Fast          bool
	FastApplied   bool
	// FastAvailable is the live advertisement after the change, so a caller can
	// keep the header's explanation current (FS-03.R46).
	FastAvailable bool
}

// sessionConfigTimeout bounds one live setting change independently of the
// caller's lifetime (TS-03.R37); a shorter caller deadline still wins.
var sessionConfigTimeout = 30 * time.Second

// SetSessionConfig applies effort and/or fast mode to a live chat session without
// restarting the process or rebuilding the conversation (FS-03.R45/R47). It reuses
// the same adapter-declared identifiers and the same honored-value check as the
// launch path (TS-04.R47), and it keeps each setting's own failure posture:
// effort is fail-closed, fast mode is fail-open.
func (c *ChatRuntime) SetSessionConfig(ctx context.Context, agentID string, effort *string, fast *bool) (change SessionConfigChange, err error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return SessionConfigChange{}, err
	}
	// Capture the session identity and a private advertisement under mu, then
	// call the provider unlocked as SetSessionMode does: the reader takes mu for
	// every session/update, so holding it across the call stalled any turn that
	// streamed a frame before the reply (INV §5). Callers serialize changes with
	// the per-agent lifecycle claim.
	as.mu.Lock()
	transport, sessionID := as.transport, as.sessionID
	options := maps.Clone(as.configOptions)
	as.mu.Unlock()
	if options == nil {
		options = sessionConfigAdvertisement{}
	}
	ctx, cancel := context.WithTimeout(ctx, sessionConfigTimeout)
	defer cancel()
	_, effortID, fastID := as.adapter.SessionConfigIDs()
	caller := settingCaller{agentID: agentID, backendType: as.adapter.Type()}
	// Fold confirmed answers back only into the same live generation, and report
	// the advertisement as it stands at every exit: a caller that persists a
	// partial change still needs the current availability.
	defer func() {
		as.mu.Lock()
		if !as.stopped && as.transport == transport {
			as.configOptions = options
		}
		as.mu.Unlock()
		change.FastAvailable = options.has(fastID)
	}()

	if effort != nil {
		if err := applyRequiredOption(ctx, caller, transport, sessionID, effortID, *effort, options, false); err != nil {
			return change, err
		}
		change.Effort, change.EffortApplied = *effort, true
	}
	if fast == nil {
		return change, nil
	}
	if fastID == "" {
		return change, fmt.Errorf("%w: fast mode", ErrSettingUnsupported)
	}
	if !options.has(fastID) {
		// Fail-open exactly as launch does (FS-09.R55): an unadvertised speed tier
		// resolves to off rather than erroring, and FastAvailable tells the header
		// to explain why the toggle did not move, instead of inventing a third
		// behavior for the live path (TS-03.R37).
		change.Fast, change.FastApplied = false, true
		logFastSetting(agentID, "live", "", options, fastID, nil)
		return change, nil
	}
	value := "off"
	if *fast {
		value = "on"
	}
	err = setConfigOption(ctx, caller, transport, sessionID, fastID, value, options, false)
	logFastSetting(agentID, "live", value, options, fastID, err)
	as.mu.Lock()
	if !as.stopped && as.transport == transport {
		as.fastSent = value
	}
	as.mu.Unlock()
	if err != nil {
		return change, err
	}
	change.Fast, change.FastApplied = *fast, true
	return change, nil
}

func (c *ChatRuntime) lookupByPID(pid int) (*agentState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, as := range c.agents {
		if as.pgid == pid {
			return as, nil
		}
	}
	return nil, ErrNoHandle
}

// onNotification dispatches a server→client notification. session/update frames
// are mapped to normalized events; everything else is ignored this phase.
func (c *ChatRuntime) onNotification(as *agentState, method string, params json.RawMessage) {
	if as.sourcePending.Load() {
		if method == "session/update" {
			if cmds, ok := decodeAvailableCommands(params); ok {
				as.mu.Lock()
				as.commands = cmds
				as.mu.Unlock()
			}
		}
		return
	}
	if method == "_chuck/chatCapabilities" && as.adapter.Type() == antigravityBackendType {
		session := sessionIDOf(params)
		as.mu.Lock()
		current := session != "" && session == as.sessionID && !as.stopping && !as.stopped
		if current {
			as.applyAntigravityChatOffer(params, negotiateCapabilities(params, offered))
		}
		as.mu.Unlock()
		if current {
			c.persistHistoryCapabilities(as)
		}
		return
	}
	if method == "_chuck/historyCapabilities" && as.historyQualification.Routes.Binding != "" {
		as.replaceAntigravityHistoryOffer(params)
		c.persistHistoryCapabilities(as)
		return
	}
	if method == "$/cancel_request" {
		c.onCancelRequest(as, params)
		return
	}
	if method != "session/update" {
		return
	}
	// A native child's frames arrive under its own session id; they are never
	// the root's commands or context meter (TS-04.R63).
	sessionID, kind := peekSessionUpdate(params)
	scope, known := as.scopeFor(sessionID)
	if !known || scope.ActivityID != "" {
		c.onChildNotification(as, scope, known, sessionID, kind, params)
		return
	}
	// Failure updates describe this executing root turn, never history replay or
	// an idle session. They do not themselves finish a turn or create a schedule.
	if failure, ok := as.decodeTurnFailure(params); ok {
		as.mu.Lock()
		if as.caps.SessionFailure && !as.loadReplay && as.turn.execTurnID != "" && as.turn.turnActive {
			if as.turn.turnFailure == nil ||
				(as.turn.turnFailure.ID == failure.ID && failure.Revision > as.turn.turnFailure.Revision) ||
				(failure.ID != as.turn.turnFailure.ID && failure.Quota && !as.turn.turnFailure.Quota) {
				as.turn.turnFailure = &failure
				as.turn.turnQuota = nil
				if failure.Quota {
					as.turn.turnQuota = &QuotaEvidence{FailureID: failure.ID, Revision: failure.Revision}
				}
			}
		}
		as.mu.Unlock()
		return
	}
	// available_commands_update is replace-only live state, not a normalized
	// transcript event: it gets no seq, durable append, index entry, or SSE
	// publication (TS-04.R24). Handle it before event mapping and return.
	if kind == "available_commands_update" {
		if cmds, ok := decodeAvailableCommands(params); ok {
			as.mu.Lock()
			as.commands = cmds
			as.mu.Unlock()
		}
		return
	}
	// A full option list also carries the model; a provider-driven change of
	// it mid-turn reaches its owner (FS-03.R124, TS-04.R118).
	if kind == "config_option_update" {
		c.observeConfigUpdate(as, params)
	}
	// Mode updates are replace-only live state like commands; they never take
	// mu, so a mode change answered mid-request cannot stall the read loop.
	if (kind == "current_mode_update" || kind == "config_option_update") && as.onModeUpdate(params) {
		return
	}
	// usage_update is live runtime state rather than a transcript event. The
	// prompt result only contains token accounting, so this provider
	// notification is the only source for a fresh context_pct. Republish it
	// through the existing status-write seam immediately so a long-running
	// turn's dashboard meter does not go stale waiting for the next
	// tool/status event or turn_end (TS-04.R25, INV §1).
	if kind == "usage_update" {
		// A rejected subscription window is reset evidence for this executing
		// root turn only; it never classifies quota itself (TS-04.R96).
		as.mu.Lock()
		if !as.loadReplay && as.turn.turnActive && as.turn.execTurnID != "" {
			as.turn.turnRateLimit.observe(params)
		}
		as.mu.Unlock()
		if reading, ok := decodeContextUsage(params); ok {
			as.mu.Lock()
			as.context = reading
			as.mu.Unlock()
			c.republishLive(as)
			return
		}
	}
	// While session/load restores provider-native context, a replayed frame is
	// the conversation Chuck already rendered and persisted, not new work.
	// Emitting it would assign a fresh sequence, append a duplicate to the
	// durable transcript, publish it as live activity that drags an open
	// transcript through old turns, and let a replayed turn boundary drive the
	// agent's status (TS-04.R50, FS-03.R3/R35, INV §1, §11). The provider keeps
	// its own restored context either way; only Chuck's view is gated.
	as.mu.Lock()
	replay := as.loadReplay
	if replay {
		as.loadReplayDropped++
	}
	// Fork points (TS-04.R110): the live root turn's last agent message, and
	// during a replay the replay's last agent message, which a later person
	// message supersedes.
	switch {
	case kind == "agent_message_chunk" && replay:
		as.replayMsg.observe(params)
	case kind == "user_message_chunk" && replay:
		as.replayMsg.reset()
	case kind == "agent_message_chunk" && as.turn.turnActive && as.turn.execTurnID != "":
		as.turn.liveMsg.observe(params)
	case kind == "cursor_update" && replay:
		as.observeReplayCursorLocked(params)
	case kind == "cursor_update":
		as.observeCursorLocked(sessionID, params)
	}
	if !replay && providerOutputUpdate(kind) {
		as.markTurnAnsweredLocked()
	}
	as.mu.Unlock()
	// A cursor is a conversation point, not transcript content (TS-04.R126).
	if replay || kind == "cursor_update" {
		return
	}
	c.mapScoped(as, activityScope{}, kind, params)
}

// providerOutputUpdate reports whether a root session/update is the agent's own work on the
// prompt, as opposed to session state the provider may publish without reading it.
func providerOutputUpdate(kind string) bool {
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update", "plan":
		return true
	}
	return false
}

// markTurnAnsweredLocked records that the provider acted on the begun turn's prompt. Caller
// holds mu.
func (as *agentState) markTurnAnsweredLocked() {
	if as.turn.turnActive && as.turn.execTurnID != "" && as.turn.execTurnID == as.turn.begunTurnID {
		as.turn.answeredTurnID = as.turn.execTurnID
		// Persist consumption before exposing the first reply or permission.
		// A restart during a long streaming call must not offer a second Send.
		if record := as.turn.recordConsumption; record != nil && record() == nil {
			as.turn.recordConsumption = nil
		}
	}
}

// turnAnswered reports whether the provider produced output or a request for turnID.
func (as *agentState) turnAnswered(turnID string) bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	return turnID != "" && as.turn.answeredTurnID == turnID
}

// onChildNotification maps a frame addressed to a child session. Announcements
// under a child parent a grandchild; replayed history is dropped like the
// root's; an unannounced child produces only a bounded diagnostic.
func (c *ChatRuntime) onChildNotification(as *agentState, scope activityScope, known bool, sessionID, kind string, params json.RawMessage) {
	as.mu.Lock()
	replay := as.loadReplay
	as.mu.Unlock()
	// A child session's cursor is never the root conversation's point.
	if replay || kind == "cursor_update" {
		return
	}
	if isSubagentUpdate(kind) && as.capabilities().Subagents && c.onSubagentUpdate(as, params) {
		return
	}
	if !known {
		as.noteUnknownChild(sessionID)
		return
	}
	if kind == "available_commands_update" {
		if _, ok := decodeAvailableCommands(params); ok {
			return
		}
	}
	if kind == "usage_update" {
		if _, ok := decodeContextUsage(params); ok {
			return
		}
	}
	c.mapScoped(as, scope, kind, params)
}

// mapScoped is the one live mapper for root and child updates (INV §2).
// Reasoning streams live and is never persisted; any other update closes that
// activity's open reasoning span (FS-03.R57, TS-04.R63).
func (c *ChatRuntime) mapScoped(as *agentState, scope activityScope, kind string, params json.RawMessage) {
	if kind == "agent_thought_chunk" {
		if delta, ok := decodeThoughtChunk(params); ok {
			c.publishReasoning(as, scope.ActivityID, delta)
			return
		}
	}
	as.closeReasoningSpan(scope.ActivityID)
	if scope.ActivityID == "" && kind == "session_info_update" && as.capabilities().FileChangeReports && c.onFileReport(as, params) {
		return
	}
	if (kind == "async_task_spawned" || kind == "async_task_state_update") && as.capabilities().BackgroundTasks && c.onAsyncTaskUpdate(as, scope, params) {
		return
	}
	if scope.ActivityID == "" && isSubagentUpdate(kind) && as.capabilities().Subagents && c.onSubagentUpdate(as, params) {
		return
	}
	for _, m := range mapSessionUpdateImages(params, func(b acpContentBlock, toolID string) AssistantImageData { return c.persistImage(as, b, toolID) }) {
		m = scopeMapped(scope, m)
		var ok bool
		if m, ok = as.admitToolInput(scope, m); !ok {
			continue
		}
		c.emitIn(as, scope, m.Type, m.Data)
		c.applyEventStatus(as, m)
	}
}

// Commands returns the owning chat runtime's latest ACP available-commands
// snapshot (TS-04.R24). ErrNoHandle when no live handle exists for the agent
// (never started, stopped, or crashed) — the read is purely from live state.
func (c *ChatRuntime) Commands(agentID string) ([]CommandItem, error) {
	cmds, _, _, err := c.CommandSnapshot(agentID)
	return cmds, err
}

// CommandSnapshot returns the command snapshot together with the adapter type
// captured when this live generation launched (TS-03.R95). The adapter type is
// the built-in type behind any custom backend ID.
func (c *ChatRuntime) CommandSnapshot(agentID string) ([]CommandItem, string, bool, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return nil, "", false, err
	}
	adapterType := ""
	if as.adapter != nil {
		adapterType = as.adapter.Type()
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return append([]CommandItem{}, as.commands...), adapterType, as.inlineSkills, nil
}

// onTransportClosed handles the read loop ending (EOF or scanner error). If we
// initiated shutdown (Stop), the rows are already handled. Otherwise the process
// crashed mid-session: emit error{fatal:true} + turn_end{error}, set the status
// row to error, delete the running row, and tear down (techspec §8.2).
func (c *ChatRuntime) onTransportClosed(as *agentState) {
	if as.sourcePending.Load() {
		as.shutdown()
		as.closePersistence()
		if c.onExit != nil {
			c.onExit(as.agentID, as.generation, TurnUnknown)
		}
		return
	}
	as.mu.Lock()
	// A prompt result the transport delivered before EOF is the turn's ending.
	// Let its goroutine claim settlement (or decline) before the exit decides.
	if decision := as.turn.promptDecided; decision != nil && as.stopComplete == nil {
		as.mu.Unlock()
		select {
		case <-decision.ch:
		case <-as.ctx.Done():
		}
		as.mu.Lock()
	}
	for as.stopComplete == nil && !as.stopped && as.turn.promptSettlement != nil {
		settled := as.turn.promptSettlement
		as.mu.Unlock()
		select {
		case <-settled:
		case <-as.ctx.Done():
		}
		as.mu.Lock()
	}
	if as.stopComplete != nil {
		stopComplete := as.stopComplete
		as.mu.Unlock()
		<-stopComplete
		as.closePersistence()
		return
	}
	if as.stopped {
		as.turn.turnActive = false
		as.mu.Unlock()
		// Stop() already handled state.db cleanup; close the transcript writer now
		// that the transport goroutine (and any in-flight emit calls) have exited.
		as.closePersistence()
		return
	}
	turnID := as.turn.execTurnID
	activeTurn := as.turn.turnActive && turnID != "" && turnID != as.turn.settledTurnID
	providerBegun := activeTurn && turnID == as.turn.begunTurnID
	cancelEscalated := as.turn.cancelEscalated
	cancelled := cancelEscalated || activeTurn && as.turn.cancelledTurnSeq != 0 && as.turn.cancelledTurnSeq == as.turn.turnSeq
	outcome := resolveTurnOutcome(TurnUnknown, cancelled, true, false, nil)
	c.releaseQueue(as)
	steerDelivery := "unknown"
	if as.turn.steerFallback.Ready {
		steerDelivery = "released"
	}
	_ = c.messageTransition(as.agentID, as.turn.steerFallback.RequestID, steerDelivery)
	as.turn.steerFallback = heldMessage{}
	as.stopped = true
	as.turn.turnActive = false
	pend := as.turn.pending
	as.turn.pending = map[string]*pendingPerm{}
	as.mu.Unlock()

	if activeTurn && !providerBegun {
		// A reservation alone (for example an idle native Steer) has no
		// conversation boundary. Preparation can already have recorded a
		// turn before beginTurn admits its provider call.
		row, err := c.store.ReadConversationTurn(as.agentID, as.generation)
		activeTurn = err == nil && row.TurnID == turnID
	}

	// Abandon any held permission (the process is gone; the request can't be answered).
	// A host waiter has no peer to abandon: record its cancellation, then tell
	// the waiter the request is dead (TS-02.R49).
	for id, p := range pend {
		if p.timer != nil {
			p.timer.Stop()
		}
		p.awaitPublished()
		c.markResolved(as, id)
		if p.question != nil {
			// The process is gone, so the peer gets no answer (TS-04.R118).
			as.mu.Lock()
			abandoned := p.question.abandoned
			as.mu.Unlock()
			if !abandoned {
				c.emitIn(as, p.scope, EvQuestionResolved, QuestionResolvedData{QuestionID: id, Outcome: QuestionCancelled})
			}
			continue
		}
		c.emitIn(as, p.scope, EvPermissionResolved, PermissionResolvedData{ToolCallID: id, Decision: "cancelled"})
		if p.host != nil {
			p.host.settle(HostCancelled)
		}
	}

	_ = as.cmd.Wait() // reap the exited process

	tail := as.stderr.Tail()
	errorMessage := strutil.FirstNonEmpty(tail, "process exited")
	if as.usesSourceDiagnostics() {
		as.transport.sourceDiagnostic("process_exit")
		errorMessage = "Antigravity process exited."
	}
	// A silent exit still names its cause on the card and header (FS-03.R89).
	statusDetail := clip(errorMessage, 120)
	lastTrace := "Error"
	if outcome == TurnCancelled {
		errorMessage = "Cancelled — agent process exited."
		if cancelEscalated {
			errorMessage = "Cancelled — agent process exited after ignoring cancellation."
		}
		if tail != "" {
			errorMessage += " " + tail
		}
		statusDetail = "cancelled — process exited"
		lastTrace = "Cancelled"
	}
	c.emit(as, EvError, ErrorData{Scope: "process", Message: errorMessage, Fatal: true})

	// Settle state.db before emitting turn_end so a client reacting to turn_end
	// never observes a stale running row or busy status.
	c.endTurn(as, turnID, outcome, "error", statusDetail, lastTrace)
	if activeTurn {
		if err := c.settleTurnQuota(as, turnID, outcome, nil); err != nil {
			c.emit(as, EvError, ErrorData{Scope: "internal", Message: quotaSettlementError, Fatal: false})
		}
	}
	_ = c.store.DeleteRunning(as.agentID)
	c.touchState(as.agentID)
	c.removeAgent(as.agentID)
	// Tell the Registry the handle is gone so it drops ownership; otherwise a
	// relaunch/resume on this agent_id is rejected with ErrAlreadyStarted while
	// the runtime has no handle to serve it (techspec §8.2). Done before the
	// turn_end emit so a client reacting to turn_end can immediately relaunch.
	if c.onExit != nil {
		ending := TurnUnknown
		if activeTurn {
			ending = outcome
		}
		c.onExit(as.agentID, as.generation, ending)
	}

	// The fatal error above is the exit's record. A turn boundary belongs only
	// to a turn this exit interrupted: an idle agent has none to end, and a
	// second boundary would count as another turn (FS-03.R8, TS-01.R42).
	if activeTurn {
		c.emit(as, EvTurnEnd, outcome.eventData(as.lastContext(), nil))
	}
	as.closePersistence()
	as.cancel()
	as.hub.Close()
}

func (as *agentState) drainStderr(stderr io.Reader) {
	bound := as.sourcePending.Load()
	if bound {
		as.transport.sourceAgent, as.transport.sourceGeneration = as.agentID, as.generation
	}
	go func() {
		defer close(as.stderrDone)
		if bound {
			_, _ = io.Copy(io.Discard, stderr)
			return
		}
		as.stderr.copyFrom(stderr)
	}()
}

func (c *ChatRuntime) removeAgent(agentID string) {
	c.mu.Lock()
	delete(c.agents, agentID)
	c.mu.Unlock()
}

// emit stamps seq/agent_id/ts, marshals the payload, and publishes to the hub.
// seq increment and transcript append are done under a single as.mu acquisition
// so concurrent emitters cannot interleave their events in the in-memory log.
func (c *ChatRuntime) emit(as *agentState, typ string, data any) Event {
	return c.emitIn(as, activityScope{}, typ, data)
}

// emitIn is emit for an event scoped to a native child activity.
func (c *ChatRuntime) emitIn(as *agentState, scope activityScope, typ string, data any) Event {
	ev, _ := c.emitChecked(as, scope, typ, data, typ == EvUserPrompt)
	return ev
}

// emitDeferred commits a required event that stays out of live publication
// and the index until its receipt makes it visible (TS-01.R54 steps 2–3).
// It returns the event only when the commit ended CommitCommitted.
func (c *ChatRuntime) emitDeferred(as *agentState, typ string, data any) (Event, bool) {
	return c.emitCheckedOpts(as, activityScope{}, typ, data, true, true)
}

// emitChecked is emitIn reporting durability. Every event commits through the
// conversation journal, which serializes allocation, append and publication
// (TS-01.R39); an event that does not commit never becomes live history. The
// control sink still observes the attempt with its outcome (TS-04.R100), so
// independently durable cleanup is not withheld by a transcript failure.
// required only names callers that act on the result (a user prompt).
func (c *ChatRuntime) emitChecked(as *agentState, scope activityScope, typ string, data any, required bool) (Event, bool) {
	return c.emitCheckedOpts(as, scope, typ, data, required, false)
}

func (c *ChatRuntime) emitCheckedOpts(as *agentState, scope activityScope, typ string, data any, required, deferred bool) (Event, bool) {
	ev, persisted, observed := c.commitEvent(as, scope, typ, data, required, deferred)
	if observed != nil {
		// Keep the turn gate until downstream owners settle the observation.
		<-observed
	}
	return ev, persisted
}

func (c *ChatRuntime) commitEvent(as *agentState, scope activityScope, typ string, data any, required, deferred bool) (Event, bool, <-chan struct{}) {
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Error("runtime: marshal event payload", "type", typ, "err", err)
		return Event{}, false, nil
	}
	// Capture scope under as.mu, then release it before entering the journal.
	as.mu.Lock()
	turnID := as.turn.execTurnID
	if scope.ActivityID != "" || scope.TurnID != "" {
		turnID = scope.TurnID
	}
	quotaContinuation := as.turn.quotaContinuation && turnID != "" && turnID == as.turn.execTurnID
	ev := Event{
		Generation: as.generation, TurnID: turnID,
		Type: typ,
		Data: raw,
		Ts:   EventTime(time.Now()),

		ActivityID: scope.ActivityID, ParentActivityID: scope.ParentActivityID,
	}
	// A root turn_end records its fork point once, with the event (TS-02.R65).
	if typ == EvTurnEnd && scope.ActivityID == "" {
		if fp := as.turn.liveMsg.fingerprint(); fp != "" {
			ev.ForkPoint = &ForkPoint{SessionID: as.sessionID, MessageID: as.turn.liveMsg.id, Fingerprint: fp,
				AdapterName: as.adapterInfo.Name, AdapterVersion: as.adapterInfo.Version}
		}
		if routes := as.caps.AntigravityHistory; routes != nil && routes.Binding != "" {
			if ev.ForkPoint == nil {
				ev.ForkPoint = &ForkPoint{SessionID: as.sessionID}
			}
			ev.ForkPoint.HistoryBinding = routes.Binding
		}
		if b := as.turn.historyBoundary; b != nil {
			if ev.ForkPoint == nil {
				ev.ForkPoint = &ForkPoint{SessionID: as.sessionID}
			}
			ev.ForkPoint.History = b
			ev.ForkPoint.HistoryBinding = as.historyQualification.Routes.Binding
			as.turn.historyBoundary = nil
		}
		as.turn.liveMsg.reset()
	}
	var cursor *state.TurnCursor
	if typ == EvTurnEnd && scope.ActivityID == "" {
		ev.TurnStartSeq = as.turn.promptSeq
		cursor = as.takeTurnCursorLocked()
	}
	ctx := as.ctx
	as.mu.Unlock()
	// The turn's cursor is durable before its end is published (TS-04.R126).
	if cursor != nil {
		if err := c.store.UpsertTurnCursor(*cursor); err != nil {
			slog.Warn("runtime: record turn cursor", "agent", as.agentID, "err", err)
		}
	}
	control := as.journal.controlQueue(c.deliverControl)
	if ctx == nil {
		ctx = context.Background()
	}
	req := CommitRequest{Event: ev, Committed: as.retainCommitted}
	if task, ok := data.(BackgroundTaskData); ok && typ == EvBackgroundTaskState && task.Generation != "" && task.State != "running" {
		req.requireSync = true
	}
	if deferred {
		req.Committed, req.Unpublished, req.IndexedByCaller = as.recordCommitted, true, true
	}
	if typ == EvTurnEnd {
		last := as.lastContext()
		req.Rollup = &TurnRollup{LastContextPct: last.pct, LastContext: last.counts}
	}
	// Reserve control capacity before entering the journal; the observation
	// is enqueued in commit order, whatever the outcome (TS-04.R100). A
	// generation shed at shutdown is settled by its exit teardown instead.
	item := controlItem{reserved: control.reserve(ctx, ev.Generation)}
	var done chan struct{}
	if typ == EvTurnEnd {
		done = make(chan struct{})
		item.done = done
	}
	req.Observe = func(obs Observation) {
		obs.QuotaContinuation = quotaContinuation
		item.obs = obs
		control.enqueue(item)
	}
	obs := as.journal.Commit(req)
	ev = obs.Event
	persisted := obs.Committed()
	if persisted && typ == EvAssistantImage {
		var image AssistantImageData
		if json.Unmarshal(ev.Data, &image) == nil && image.Attachment != nil {
			c.mu.Lock()
			home := c.transcriptHome
			c.mu.Unlock()
			if err := attachment.New(home).Retain(as.agentID, []string{image.Attachment.ID}); err != nil {
				slog.Error("runtime: retain owned image", "agent", as.agentID, "err", err)
			}
		}
	}
	if !persisted && required {
		return Event{}, false, done
	}
	return ev, persisted, done
}

// retainCommitted is the journal's post-commit bookkeeping for a live agent:
// it records sequence/notice state and publishes the event to the hub
// under the journal lock, so live order equals durable order (TS-01.R39).
func (as *agentState) retainCommitted(ev Event) {
	as.recordCommitted(ev)
	if ev.Type == EvQuestionRequest {
		as.markQuestionCommitted(ev)
	}
	as.hub.Publish(ev)
}

// recordCommitted advances the live sequence and retains only notices for
// deduplication. Full history belongs to the durable transcript, not agentState.
func (as *agentState) recordCommitted(ev Event) {
	retain := ev.Type == EvNotice && !isMailNotice(ev.Data)
	as.mu.Lock()
	as.seq = ev.Seq
	if retain {
		as.notices = append(as.notices, ev)
	}
	as.mu.Unlock()
}

// deliverControl hands one observation to the control sink. It runs on the
// conversation's control drainer, outside the journal and agent locks.
func (c *ChatRuntime) deliverControl(obs Observation) {
	c.mu.Lock()
	sink := c.sink
	c.mu.Unlock()
	if sink != nil {
		sink(obs)
	}
}

// publishHistory forwards a committed event to the external history publisher.
func (c *ChatRuntime) publishHistory(ev Event) {
	c.mu.Lock()
	publish := c.history
	c.mu.Unlock()
	if publish != nil {
		publish(ev)
	}
}

// AppendQuotaNoticeAndSync appends one idempotent quota-continuation notice
// through the active transcript writer. The server persists its receipt first;
// this method only reports success after the transcript and its file contents
// are synced. The server indexes it with the durable notice receipt after this
// call. It deliberately does not invoke the event sink, which would re-enter
// the server's quota progress hook.
func (c *ChatRuntime) AppendQuotaNoticeAndSync(agentID string, data NoticeData) (Event, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return Event{}, err
	}
	if data.ContinuationAttempt == "" || len(data.ContinuationAttempt) > 128 {
		return Event{}, fmt.Errorf("invalid quota notice identity")
	}
	data = NoticeData{Severity: "info", Title: QuotaContinuationNoticeTitle, Origin: "chuck", ContinuationAttempt: data.ContinuationAttempt}
	as.noticeMu.Lock()
	defer as.noticeMu.Unlock()
	as.mu.Lock()
	for _, old := range as.notices {
		var notice NoticeData
		if json.Unmarshal(old.Data, &notice) == nil && notice.Origin == data.Origin && notice.ContinuationAttempt == data.ContinuationAttempt {
			as.mu.Unlock()
			return old, nil
		}
	}
	ev := Event{Generation: as.generation, TurnID: as.turn.execTurnID, Type: EvNotice}
	as.mu.Unlock()
	return c.commitNotice(as, CommitRequest{Event: ev, IndexedByCaller: true}, data, "quota notice")
}

// commitNotice commits one history-only notice through the journal. It never
// invokes the control sink, so a notice appended from inside a control
// callback cannot re-enter that callback (TS-01.R39).
func (c *ChatRuntime) commitNotice(as *agentState, req CommitRequest, data NoticeData, what string) (Event, error) {
	if !as.journal.Durable() {
		return Event{}, fmt.Errorf("%s requires an active durable transcript", what)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return Event{}, err
	}
	req.Event.Data, req.Committed = raw, as.retainCommitted
	obs := as.journal.Commit(req)
	if !obs.Committed() {
		return Event{}, fmt.Errorf("persist %s: transcript %s", what, obs.Outcome)
	}
	return obs.Event, nil
}

// AppendPeerStopNoticeAndSync appends one peer Stop audit notice through the
// agent's owning transcript writer, synced and indexed before it returns, and
// publishes it live. A retry of the same request id and phase returns the
// existing notice (TS-02.R49).
func (c *ChatRuntime) AppendPeerStopNoticeAndSync(agentID string, data NoticeData) (Event, error) {
	if data.PeerStop == nil || !data.PeerStop.Valid() {
		return Event{}, fmt.Errorf("invalid peer stop notice")
	}
	as, err := c.lookup(agentID)
	if err != nil {
		return Event{}, err
	}
	as.noticeMu.Lock()
	defer as.noticeMu.Unlock()
	as.mu.Lock()
	for _, old := range as.notices {
		var notice NoticeData
		if json.Unmarshal(old.Data, &notice) == nil && notice.PeerStop != nil &&
			notice.PeerStop.RequestID == data.PeerStop.RequestID && notice.PeerStop.Phase == data.PeerStop.Phase {
			as.mu.Unlock()
			return old, nil
		}
	}
	ev := Event{Generation: as.generation, TurnID: as.turn.execTurnID, Type: EvNotice}
	as.mu.Unlock()
	return c.commitNotice(as, CommitRequest{Event: ev}, data, "peer stop notice")
}

// AppendMailNotice appends one display-only mail record to a live chat
// agent's transcript in its current turn (TS-04.R108).
func (c *ChatRuntime) AppendMailNotice(agentID string, data NoticeData) error {
	if data.Mail == nil {
		return fmt.Errorf("invalid mail notice")
	}
	as, err := c.lookup(agentID)
	if err != nil {
		return err
	}
	as.mu.Lock()
	ev := Event{Generation: as.generation, TurnID: as.turn.execTurnID, Type: EvNotice}
	as.mu.Unlock()
	_, err = c.commitNotice(as, CommitRequest{Event: ev}, data, "mail notice")
	return err
}

func (c *ChatRuntime) openPersistence(as *agentState, spec LaunchSpec, sessionID string) error {
	c.mu.Lock()
	home := c.transcriptHome
	open := c.openTranscript
	ix := c.indexer
	c.mu.Unlock()
	if home == "" || open == nil || ix == nil {
		return nil
	}
	meta := runtimeMeta(spec, sessionID)
	meta.ExecutionManifest = executionManifest(spec, as.adapterInfo)
	caps := as.capabilities()
	meta.RuntimeCapabilities = &caps
	if spec.isClone() {
		meta.ForkedFromAgentID, meta.ForkedFromSeq = spec.Fork.SourceAgentID, spec.Fork.SourceSeq
	}
	attachment, w, err := as.journal.Open(func() (TranscriptWriter, error) {
		return open(home, spec.Agent.AgentID, &meta)
	}, ix)
	if err != nil {
		return fmt.Errorf("runtime: open transcript: %w", err)
	}
	// Publish ownership before any further startup work, so a concurrent exit
	// teardown closes this writer; one that already ran leaves it to us (INV §4).
	as.mu.Lock()
	closed := as.journalClosed
	if !closed {
		as.journalAttachment = attachment
		as.seq = w.NextSeq() - 1
	}
	as.mu.Unlock()
	if closed {
		_ = as.journal.Close(attachment, spec.isClone())
		return errors.New("runtime: agent exited while opening its transcript")
	}
	if spec.EditStaged || spec.AntigravityConfig != nil || (spec.isClone() && spec.Fork.Antigravity != nil) {
		return nil // the operation publishes its snapshot with the decision
	}
	if err := ix.UpsertSessionMeta(spec.Agent.AgentID, meta); err != nil {
		as.closeJournal(spec.isClone()) // a failed clone leaves no transcript (INV §15)
		return fmt.Errorf("runtime: index session meta: %w", err)
	}
	return nil
}

// closeJournal closes this generation's writer, if it still owns it, and
// records the clean close (TS-02.R52); discard removes a failed clone's log.
func (as *agentState) closeJournal(discard bool) {
	as.mu.Lock()
	attachment := as.journalAttachment
	as.journalClosed = true
	as.mu.Unlock()
	if attachment == 0 {
		return
	}
	if err := as.journal.Close(attachment, discard); err != nil {
		slog.Error("runtime: close transcript", "agent", as.agentID, "discard", discard, "err", err)
	}
}

// closePersistence runs after this generation's last emit, so its control
// shed marker is released here too.
func (as *agentState) closePersistence() {
	as.closeJournal(false)
	as.mu.Lock()
	generation := as.generation
	as.mu.Unlock()
	as.journal.forgetGeneration(generation)
	as.releaseJournal()
	if as.persistenceDone != nil {
		close(as.persistenceDone)
	}
}

// releaseJournal drops this generation's journal reference exactly once, on
// whichever teardown path runs first, then reclaims the journal if nothing
// else holds it.
func (as *agentState) releaseJournal() {
	as.journalRelease.Do(func() { as.journals.Release(as.journal) })
	as.journals.reclaim(as.journal)
}

// AppendHistoryAndSync commits one history-only record through the live
// generation's journal, synced before publication and without invoking the
// control sink. It returns ErrNoHandle when no chat generation is live.
func (c *ChatRuntime) AppendHistoryAndSync(agentID string, req CommitRequest) (Event, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return Event{}, err
	}
	if !as.journal.Durable() {
		return Event{}, fmt.Errorf("runtime: %s requires an active durable transcript", req.Event.Type)
	}
	if req.Event.Generation == "" {
		as.mu.Lock()
		req.Event.Generation = as.generation
		as.mu.Unlock()
	}
	req.Committed, req.requireSync = as.retainCommitted, true
	obs := as.journal.Commit(req)
	if !obs.Committed() {
		return Event{}, fmt.Errorf("runtime: persist %s: transcript %s", req.Event.Type, obs.Outcome)
	}
	return obs.Event, nil
}

// CommitInactive appends one event to a stopped conversation through its
// shared journal (TS-01.R39): an inactive annotation, notice or switch marker
// can no longer race another writer for a sequence. It returns ErrJournalLive
// while a live generation owns the writer, and an error when persistence is
// not configured.
func (c *ChatRuntime) CommitInactive(agentID string, req CommitRequest) (Observation, error) {
	c.mu.Lock()
	home, open, ix := c.transcriptHome, c.openTranscript, c.indexer
	c.mu.Unlock()
	if home == "" || open == nil || ix == nil {
		return Observation{}, fmt.Errorf("runtime: transcript persistence is not configured")
	}
	return c.journals.CommitDetached(agentID, func() (TranscriptWriter, error) {
		return open(home, agentID, nil)
	}, ix, req)
}

// NewSessionMeta builds the SessionMetaData for a launch/resume. Exported so the
// terminal runtime (a subpackage) can create the same session_meta the chat
// runtime does, keeping session-row creation interface-agnostic.
func NewSessionMeta(spec LaunchSpec, sessionID string) SessionMetaData {
	return runtimeMeta(spec, sessionID)
}

// RestoredSessionMeta is the session record that makes a frozen snapshot the
// conversation's newest selection again, in the index and on reindex.
func RestoredSessionMeta(a state.Agent, snap state.SessionSnapshot) SessionMetaData {
	aware, caps := snap.ChuckAware, snap.RuntimeCapabilities
	return SessionMetaData{
		Name: a.Name, Role: a.Role, Project: a.Project, Group: a.Group,
		Backend: snap.Backend, Model: snap.Model, Effort: snap.Effort, Fast: snap.Fast, Interface: snap.Interface,
		Cwd: snap.Cwd, WorkspaceID: snap.WorkspaceID, SystemPrompt: snap.SystemPrompt, HistoryPrimer: snap.HistoryPrimer,
		ChuckAware: &aware, EnvKeys: snap.EnvKeys, SkipPermissions: snap.SkipPermissions, AddDirs: snap.AddDirs,
		LaunchConfig: snap.LaunchConfig, ExecutionContract: snap.ExecutionContract, RuntimeCapabilities: &caps,
		CreatedAt: snap.CreatedAt, SessionID: snap.LastSessionID,
		TerminalDriver: snap.TerminalDriver,
	}
}

func runtimeMeta(spec LaunchSpec, sessionID string) SessionMetaData {
	var sha string
	if spec.SystemPrompt != "" {
		sum := sha256sum(spec.SystemPrompt)
		sha = fmt.Sprintf("%x", sum[:])
	}
	aware := spec.IsChuckAware()
	return SessionMetaData{
		Name:              spec.Agent.Name,
		Role:              spec.Agent.Role,
		Project:           spec.Agent.Project,
		Backend:           spec.Agent.Backend,
		Model:             spec.Agent.Model,
		Effort:            spec.Effort,
		Fast:              spec.Agent.Fast,
		Interface:         spec.Agent.Interface,
		Group:             spec.Agent.Group,
		Cwd:               spec.Cwd,
		WorkspaceID:       spec.WorkspaceID,
		SystemPrompt:      spec.SystemPrompt,
		HistoryPrimer:     spec.HistoryPrimer,
		ResetContext:      spec.LastSessionID == "",
		SystemPromptSHA:   sha,
		ChuckAware:        &aware,
		EnvKeys:           envKeys(spec.Env),
		SkipPermissions:   spec.SkipPerms,
		AddDirs:           spec.AddDirs,
		LaunchConfig:      spec.LaunchConfig,
		ExecutionContract: spec.ExecutionContract,
		// Adapter identity stays unknown unless the chat runtime observed it.
		ExecutionManifest: executionManifest(spec, adapterIdentity{}),
		CreatedAt:         spec.Agent.CreatedAt.UTC().Format(time.RFC3339),
		SessionID:         sessionID,
	}
}

func envKeys(env []string) []string {
	keys := make([]string, 0, len(env))
	for _, kv := range env {
		if i := strings.Index(kv, "="); i > 0 {
			keys = append(keys, kv[:i])
		}
	}
	return keys
}

// applyEventStatus writes the §4.4 status transition implied by a streamed event.
// Busy belongs to an owned turn: tool activity the provider streams after the
// turn settled (a native background continuation) is still transcribed, but it
// cannot reopen busy, because only a turn end restores idle and Cancel has no
// turn to interrupt (FS-01.R52, INV §1/§11).
func (c *ChatRuntime) applyEventStatus(as *agentState, m mappedEvent) {
	switch m.Type {
	case EvToolCall:
		d := m.Data.(ToolCallData)
		c.updateOwnedBusy(as, "Running "+d.Name, "PreToolUse: "+d.Name)
	case EvToolResult:
		d := m.Data.(ToolResultData)
		name := as.endToolCall(d.ToolCallID)
		c.updateOwnedBusy(as, name+" done", "PostToolUse: "+name)
	}
	// assistant_text / diff carry no status transition (agent stays busy).
}

// updateOwnedBusy writes busy only while a begun, unsettled turn owns the agent
// and no permission gate is open. The decision and the write share statusMu, so
// a parallel tool frame cannot erase waiting_input and a background frame racing
// the turn end, or arriving while the gate is only reserved, cannot leave busy
// behind it (FS-02.R3/R22, FS-01.R52, INV §5).
func (c *ChatRuntime) updateOwnedBusy(as *agentState, detail, trace string) {
	c.mutateStatus(as, false, func(st *state.Status, _ error) bool {
		owned := as.ownsBusy()
		if owned {
			setStatusTransition(st, state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{State: "running"}, false), detail, trace, keepBusySince)
		}
		return owned
	})
}

func (as *agentState) ownsBusy() bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.turn.turnActive && !as.stopped && as.turn.execTurnID != "" &&
		as.turn.execTurnID == as.turn.begunTurnID &&
		as.turn.execTurnID != as.turn.settledTurnID && len(as.turn.pending) == 0
}

// restoreAfterPermission closes a resolved permission gate's waiting_input.
// An owned turn returns to busy; otherwise, once no other gate is open, the row
// returns to the live generation's own turn composition, because no turn end
// will follow a request made outside a begun turn (FS-02.R3, FS-01.R52, INV §1).
func (c *ChatRuntime) restoreAfterPermission(as *agentState, detail, trace string) {
	c.mutateStatus(as, false, func(st *state.Status, _ error) bool {
		if as.ownsBusy() {
			setStatusTransition(st, state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{State: "running"}, false), detail, trace, keepBusySince)
			return true
		}
		as.mu.Lock()
		stopped := as.stopped
		remaining := as.latestPendingLocked()
		as.mu.Unlock()
		if stopped || st.State != "waiting_input" {
			return false
		}
		if remaining != nil {
			// Another request still holds the agent: show what it waits on.
			if st.Detail == remaining.detail {
				return false
			}
			setStatusTransition(st, st.State, remaining.detail, remaining.trace, keepBusySince)
			return true
		}
		turn, err := c.store.ReadConversationTurn(as.agentID, as.generation)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			slog.Warn("runtime: read turn after permission", "agent", as.agentID, "err", err)
			return false
		}
		composed := state.ComposeChatStatus(state.ChatProcessLive, turn, false)
		mode := clearBusySince
		if composed == "busy" {
			mode = keepBusySince
		}
		setStatusTransition(st, composed, "", trace, mode)
		return true
	})
}

// endTurn decides whether this caller ends turnID and writes the decision. A
// completion that already claimed promptSettlement for turnID owns its end even
// once Stop has begun; publishPromptEnd carries that result into Stop's final
// write if necessary (TS-01.R45). A failed write
// still reports ended so turn_end and the held successor are not stranded.
func (c *ChatRuntime) endTurn(as *agentState, turnID string, outcome TurnOutcome, processState, detail, trace string) (bool, error) {
	ended := false
	end := state.TurnEnd{Generation: as.generation, TurnID: turnID, Outcome: outcome.storageValue()}
	err := c.mutateTurnStatus(as, processState == "done", &end, func(st *state.Status, _ error) bool {
		as.mu.Lock()
		defer as.mu.Unlock()
		if processState == "" && (as.turn.promptSettlement == nil || as.turn.execTurnID != turnID) {
			return false
		}
		if processState == "error" && as.stopComplete != nil {
			return false
		}
		as.turn.settledTurnID = turnID
		ended = true
		if processState == "done" {
			st.State, st.BusySince = state.ComposeChatStatus(state.ChatProcessStopped, state.ConversationTurn{}, false), nil
			as.turn.turnActive = false
			return true
		}
		if processState == "error" {
			setStatusTransition(st, state.ComposeChatStatus(state.ChatProcessFailed, state.ConversationTurn{}, false), detail, trace, clearBusySince)
			return true
		}
		composed := state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{State: "ended", Outcome: end.Outcome}, false)
		switch {
		case outcome == TurnCancelled:
			setStatusTransition(st, composed, "cancelled", "Cancelled", clearBusySince)
		case composed == "error":
			setStatusTransition(st, composed, "turn failed", "Error", clearBusySince)
		default:
			setStatusTransition(st, composed, "", "Stop", clearBusySince)
		}
		return true
	})
	return ended, err
}

type busySinceMode int

const (
	keepBusySince busySinceMode = iota
	clearBusySince
)

// updateStatus reads the current row, applies the transition, and writes it back.
func (c *ChatRuntime) updatePermissionStatus(as *agentState, detail, trace string) {
	c.mutateStatus(as, false, func(cur *state.Status, _ error) bool {
		setStatusTransition(cur, state.ComposeChatStatus(state.ChatProcessLive, state.ConversationTurn{}, true), detail, trace, keepBusySince)
		return true
	})
}

func setStatusTransition(cur *state.Status, st, detail, trace string, mode busySinceMode) {
	cur.State = st
	cur.Detail = detail
	cur.LastTrace = trace
	if mode == clearBusySince {
		cur.BusySince = nil
	}
}

func (c *ChatRuntime) writeStatus(as *agentState, st state.Status) error {
	return c.mutateStatus(as, false, func(cur *state.Status, _ error) bool {
		*cur = st
		return true
	})
}

// republishLive refreshes only the current status row's live projections —
// the latest usage_update's context reading and the open background-task
// count — through the same write+touch seam as updateStatus/writeStatus,
// without disturbing the row's state/detail/trace/busy_since (neither a
// usage_update nor a task lifecycle update implies a status transition).
func (c *ChatRuntime) republishLive(as *agentState) {
	// A staged Edit candidate's usage stays in memory until PublishStaged; the
	// status row still belongs to the source (TS-01.R51).
	as.mu.Lock()
	staged := as.staged != nil
	as.mu.Unlock()
	if staged {
		return
	}
	c.mutateStatus(as, false, func(_ *state.Status, err error) bool {
		if err != nil {
			// Without a transition to record, wait for the next write to carry
			// forward these projections instead of creating an empty status.
			slog.Debug("runtime: read status for usage republish", "agent", as.agentID, "err", err)
		}
		return err == nil
	})
}

// mutateStatus owns the entire status transaction, including the turn ownership
// decision and the final Stop fence for callbacks that still hold this agentState.
func (c *ChatRuntime) mutateStatus(as *agentState, final bool, mutate func(*state.Status, error) bool) error {
	return c.mutateTurnStatus(as, final, nil, mutate)
}

func (c *ChatRuntime) mutateTurnStatus(as *agentState, final bool, end *state.TurnEnd, mutate func(*state.Status, error) bool) error {
	as.statusMu.Lock()
	defer as.statusMu.Unlock()
	if as.statusFinalized {
		return ErrNoHandle
	}
	as.statusFinalized = final
	cur, err := c.store.ReadStatus(as.agentID)
	if err != nil {
		cur = state.Status{AgentID: as.agentID}
	}
	if !mutate(&cur, err) {
		return nil
	}
	as.applyLive(&cur)
	if end != nil {
		err = c.store.WriteTurnEndStatus(cur, *end)
	} else {
		err = c.store.WriteStatus(cur)
	}
	if err != nil {
		slog.Error("runtime: write status", "agent", as.agentID, "err", err)
		return err
	}
	// Stop publishes after deleting the running row.
	if !final {
		c.touchState(as.agentID)
	}
	return nil
}

func (c *ChatRuntime) touchState(agentID string) {
	c.mu.Lock()
	touch := c.touch
	c.mu.Unlock()
	if touch != nil {
		touch(agentID)
	}
}

// stripEnv returns env without any "KEY=..." entries for the given key.
func stripEnv(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// envValue returns the value of the last "key=value" entry for key, or "" if
// absent. Later entries win, matching how a process resolves duplicate env keys.
func envValue(env []string, key string) string {
	prefix := key + "="
	value := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			value = kv[len(prefix):]
		}
	}
	return value
}

// codexLaunchEnv adds the composed Chuck launch prompt to codex-acp's
// documented CODEX_CONFIG session-config overlay. The adapter does not consume
// an ACP systemPrompt field, so passing it over session/new quietly loses a
// role/project persona. The overlay value replaces Codex's native
// developer_instructions, so the instructions Codex would otherwise use — the
// caller's overlay value, else the native config the child loads — go before
// Chuck's frozen prompt. Unrelated overlay keys are preserved.
func codexLaunchEnv(env []string, spec LaunchSpec) ([]string, error) {
	env, _, err := codexLaunchOverlay(env, spec)
	return env, err
}

// codexLaunchOverlay is codexLaunchEnv that also returns the native
// instruction text it merged ahead of the Chuck prompt.
func codexLaunchOverlay(env []string, spec LaunchSpec) ([]string, string, error) {
	prompt := spec.StartSystemPrompt()
	// A native fork keeps its source thread's instructions: the adapter passes
	// this overlay into thread/fork config, where a newly composed persona or
	// bridge would replace them (TS-04.R65/R101).
	if prompt == "" || spec.Purpose() == PurposeFork {
		return env, "", nil
	}

	var raw string
	for _, kv := range env {
		if strings.HasPrefix(kv, "CODEX_CONFIG=") {
			raw = strings.TrimPrefix(kv, "CODEX_CONFIG=")
			break
		}
	}

	overlay := map[string]any{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &overlay); err != nil {
			return nil, "", fmt.Errorf("runtime: invalid CODEX_CONFIG JSON: %w", err)
		}
		if overlay == nil {
			return nil, "", errors.New("runtime: CODEX_CONFIG must be a JSON object")
		}
	}
	var native string
	if existing, ok := overlay["developer_instructions"]; ok && existing != nil {
		value, ok := existing.(string)
		if !ok {
			return nil, "", errors.New("runtime: CODEX_CONFIG developer_instructions must be a string")
		}
		native = value
	} else {
		home := envValue(env, "CODEX_HOME")
		if home == "" {
			var err error
			if home, err = config.PersonalCodexHome(); err != nil {
				return nil, "", fmt.Errorf("runtime: resolve Codex home: %w", err)
			}
		}
		var err error
		native, err = configsource.CodexDeveloperInstructions(home, spec.Cwd, overlay)
		if err != nil {
			return nil, "", fmt.Errorf("runtime: read native Codex developer instructions: %w", err)
		}
	}
	if spec.codexAppend {
		// The adapter appends the prompt to this same baseline itself.
		return env, native, nil
	}
	if native != "" {
		prompt = native + "\n\n" + prompt
	}
	overlay["developer_instructions"] = prompt
	encoded, err := json.Marshal(overlay)
	if err != nil {
		return nil, "", fmt.Errorf("runtime: encode CODEX_CONFIG: %w", err)
	}
	return append(stripEnv(env, "CODEX_CONFIG"), "CODEX_CONFIG="+string(encoded)), native, nil
}

// clip truncates s to at most n bytes (for status detail fields, ≤120 chars).
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// steerArtifactVerified withholds Steer unless the selected adapter artifact is
// proven to honour `idleBehavior:promptRequired` (TS-04.R101). A runtime command
// override is a test double and keeps the advertisement-only behaviour.
func (c *ChatRuntime) steerArtifactVerified(ad backend.BackendAdapter, artifact string) bool {
	if c.steerProof != nil {
		return c.steerProof(ad)
	}
	if c.command != "" {
		return true
	}
	return backend.SteerDigestVerified(ad, artifact)
}

// codexAppendDelivery chooses, before spawning, whether a start delivers the
// Chuck prompt through Codex's standard systemPrompt append. Only a fresh
// session on the verified managed artifact does; PATH adapters, restores and
// forks keep the CODEX_CONFIG overlay (TS-04.R121, R65/R101).
func (c *ChatRuntime) codexAppendDelivery(ad backend.BackendAdapter, spec LaunchSpec) bool {
	if ad.Type() != "codex-acp" || spec.Purpose() != PurposeFresh || spec.StartSystemPrompt() == "" {
		return false
	}
	if c.managedCodexProof != nil {
		return c.managedCodexProof(ad)
	}
	if c.command != "" {
		return false
	}
	return backend.ManagedArtifactDigest(ad, os.Getenv(providerexec.RuntimeRootEnv)) == backend.CodexACPPatchedSHA256
}

// The prompt was withheld from CODEX_CONFIG on the append route, so a peer
// without the capability must fail before creating a session (TS-04.R121).
func requireCodexAppendCapability(spec LaunchSpec, initRes json.RawMessage) error {
	if spec.codexAppend && !advertisesSystemPrompt(initRes) {
		return errors.New("runtime: Codex initialize: the managed adapter did not advertise system prompt delivery; reinstall Chuck, then retry")
	}
	return nil
}

// advertisesSystemPrompt reads agentCapabilities.sessionCapabilities.systemPrompt.
func advertisesSystemPrompt(initRes json.RawMessage) bool {
	var body struct {
		AgentCapabilities struct {
			SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	return json.Unmarshal(initRes, &body) == nil && isObject(body.AgentCapabilities.SessionCapabilities["systemPrompt"])
}

// adapterArtifact is the managed adapter entrypoint digest this start runs
// ("" for a PATH adapter or a test-double command: unknown).
func (c *ChatRuntime) adapterArtifact(ad backend.BackendAdapter) string {
	if c.command != "" {
		return ""
	}
	return backend.ManagedArtifactDigest(ad, os.Getenv(providerexec.RuntimeRootEnv))
}

// readAdapterIdentity records one process's steering proof and identity.
func (c *ChatRuntime) readAdapterIdentity(as *agentState, ad backend.BackendAdapter, initRes json.RawMessage) {
	artifact := c.adapterArtifact(ad)
	if ad.Type() != antigravityBackendType {
		as.setSteering(decodeSteeringSupport(initRes) && c.steerArtifactVerified(ad, artifact))
	}
	as.adapterInfo = decodeAdapterIdentity(initRes)
	as.adapterInfo.Artifact = artifact
	// Written once before the agent is registered, like adapterInfo.
	as.quotaRead = ad.Type() != antigravityBackendType && decodeQuotaReadSupport(initRes)
	as.initialOptions = decodeInitialOptionsSupport(initRes)
	as.quotaScope = c.bindQuotaScope(as.agentID, as.backendID, ad.Type(), as.quotaSelection.Routing)
}

func (as *agentState) steeringSupported() bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.steering
}

func (as *agentState) setSteering(supported bool) {
	as.mu.Lock()
	as.steering = supported
	as.mu.Unlock()
}

// capabilities is this process's negotiated native-session capability value,
// re-decoded on every handshake like steering (TS-01.R35, INV §1).
func (as *agentState) capabilities() SessionCapabilities {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.caps
}

func (as *agentState) setCapabilities(caps SessionCapabilities) {
	as.mu.Lock()
	as.caps = caps
	as.mu.Unlock()
}

func (as *agentState) lastContext() contextReading {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.context
}

// applyLive carries the projections every status write republishes: the
// latest context reading and this generation's running background-task
// count (TS-04.R104).
func (as *agentState) applyLive(st *state.Status) {
	as.mu.Lock()
	reading, open := as.context, as.openTasks
	as.mu.Unlock()
	reading.applyTo(st)
	st.BackgroundRunning = open
}

func (as *agentState) nextTurnIDLocked() string {
	as.turn.turnSeq++
	return fmt.Sprintf("t_%012d", as.turn.turnSeq)
}

// Open-call input memory is bounded: past either limit the oldest call is
// forgotten, and its later input updates drop like any unknown call's
// (TS-04.R98, INV §16).
const (
	maxOpenToolInputs     = 64
	maxOpenToolInputBytes = 4 << 20
)

// openToolInput is one open call's last recorded title and input, and the
// execution that owns it: the root turn that started it, its child activity,
// or neither for a native background continuation.
type openToolInput struct {
	title, args string
	turnID      string
	activityID  string
	seq         uint64
}

// admitToolInput tracks each open call's last recorded title and input. A
// tool_call_update for no open call, or one that changes neither, is dropped;
// one that does gets the call's known name and carries the full current pair.
// A result, or the end of the owning turn or child activity, ends the call's
// memory (TS-04.R98, INV §16).
func (as *agentState) admitToolInput(scope activityScope, m mappedEvent) (mappedEvent, bool) {
	as.mu.Lock()
	defer as.mu.Unlock()
	switch d := m.Data.(type) {
	case ToolCallData:
		if as.turn.toolInputs == nil {
			as.turn.toolInputs = map[string]*openToolInput{}
			as.turn.toolNames = map[string]string{}
		}
		in := &openToolInput{title: d.Title, args: string(d.Args), activityID: scope.ActivityID}
		if scope.ActivityID == "" {
			in.turnID = as.turn.execTurnID
		}
		as.forgetToolInputLocked(d.ToolCallID)
		as.turn.toolInputSeq++
		in.seq = as.turn.toolInputSeq
		as.turn.toolInputs[d.ToolCallID] = in
		as.turn.toolNames[d.ToolCallID] = d.Name
		as.turn.toolInputBytes += len(in.title) + len(in.args)
		as.boundToolInputsLocked(d.ToolCallID)
	case ToolCallUpdateData:
		in, open := as.turn.toolInputs[d.ToolCallID]
		if !open {
			return m, false
		}
		if d.Title == "" {
			d.Title = in.title
		}
		if toolInput(d.Args) == nil && in.args != "" {
			d.Args = json.RawMessage(in.args)
		}
		if d.Title == in.title && string(d.Args) == in.args {
			return m, false
		}
		as.turn.toolInputBytes += len(d.Title) + len(d.Args) - len(in.title) - len(in.args)
		in.title, in.args = d.Title, string(d.Args)
		as.boundToolInputsLocked(d.ToolCallID)
		if n := as.turn.toolNames[d.ToolCallID]; n != "" {
			d.Name = n
		}
		m.Data = d
	case ToolResultData:
		// The name stays until applyEventStatus reports the result with it.
		as.dropToolInputLocked(d.ToolCallID)
	}
	return m, true
}

func (as *agentState) dropToolInputLocked(id string) {
	if in, ok := as.turn.toolInputs[id]; ok {
		as.turn.toolInputBytes -= len(in.title) + len(in.args)
		delete(as.turn.toolInputs, id)
	}
}

// forgetToolInputLocked ends one call's memory: its input and its name.
func (as *agentState) forgetToolInputLocked(id string) {
	as.dropToolInputLocked(id)
	delete(as.turn.toolNames, id)
}

// boundToolInputsLocked forgets the oldest other calls until both limits hold;
// the call just written is kept even when it alone exceeds the byte limit.
func (as *agentState) boundToolInputsLocked(keep string) {
	for len(as.turn.toolInputs) > maxOpenToolInputs || (as.turn.toolInputBytes > maxOpenToolInputBytes && len(as.turn.toolInputs) > 1) {
		oldest := ""
		for id, in := range as.turn.toolInputs {
			if id != keep && (oldest == "" || in.seq < as.turn.toolInputs[oldest].seq) {
				oldest = id
			}
		}
		as.forgetToolInputLocked(oldest)
	}
}

// releaseTurnToolInputsLocked forgets the root calls of every turn other than
// keep (all turns when keep is empty). A canceled or failed call may end
// without a result; its turn ending releases it. Background continuations (no
// turn) and child activities' calls are untouched.
func (as *agentState) releaseTurnToolInputsLocked(keep string) {
	for id, in := range as.turn.toolInputs {
		if in.activityID == "" && in.turnID != "" && in.turnID != keep {
			as.forgetToolInputLocked(id)
		}
	}
}

// releaseActivityToolInputsLocked forgets one ended child activity's calls.
func (as *agentState) releaseActivityToolInputsLocked(activityID string) {
	for id, in := range as.turn.toolInputs {
		if in.activityID == activityID {
			as.forgetToolInputLocked(id)
		}
	}
}

// endToolCall forgets a call's name at its result, returning it for status.
func (as *agentState) endToolCall(id string) string {
	as.mu.Lock()
	defer as.mu.Unlock()
	n := as.turn.toolNames[id]
	delete(as.turn.toolNames, id)
	if n == "" {
		return "tool"
	}
	return n
}

func (as *agentState) isStopped() bool {
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.stopped
}

func sha256sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// shutdown terminates the process group (SIGTERM→grace→SIGKILL) and cancels the
// turn context. Idempotent.
func (as *agentState) shutdown() {
	as.shutdownProcess(nil)
}

func (as *agentState) shutdownProcess(signaled chan<- struct{}) {
	as.mu.Lock()
	if as.stopped {
		as.mu.Unlock()
		if signaled != nil {
			close(signaled)
		}
		return
	}
	as.stopped = true
	as.mu.Unlock()

	if as.cmd.Process == nil {
		if signaled != nil {
			close(signaled)
		}
		return
	}
	waited := make(chan struct{})
	reaping := false
	birth := ProcessBirth(as.pgid)
	_ = stopAndReap(as.pgid, StopGrace, func(sig syscall.Signal) error {
		// Once Wait starts, it can reap and release the PID at any point.
		if reaping && ClassifyProcess(as.pgid, birth) != ProcessOwned {
			return nil
		}
		_ = syscall.Kill(-as.pgid, sig)
		if sig == syscall.SIGTERM && signaled != nil {
			close(signaled)
		}
		return nil
	}, func(bound time.Duration) bool {
		if !reaping {
			reaping = true
			// The reference only guards reclaim; the attached writer holds the
			// journal until this generation detaches.
			as.releaseJournal()
			as.cancel()
			_ = as.stdin.Close()
			go func() { _ = as.cmd.Wait(); close(waited) }()
		}
		timer := time.NewTimer(bound)
		defer timer.Stop()
		select {
		case <-waited:
			return true
		case <-timer.C:
			return false
		}
	})
}

// startupCall applies the shared per-stage ACP startup bound. A shorter caller
// deadline still wins through context propagation.
func (c *ChatRuntime) startupCall(ctx context.Context, transport *Transport, method string, params any) (json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.startupTimeout())
	defer cancel()
	return transport.Call(callCtx, method, params)
}

// startupTimeout is the per-call bound for every startup RPC, including each
// ordered configuration call before the runtime opens for turns (TS-04.R22).
func (c *ChatRuntime) startupTimeout() time.Duration {
	if c.startupCallTimeout <= 0 {
		return defaultStartupCallTimeout
	}
	return c.startupCallTimeout
}

// setupFailure is startupFailure for a session-setup call that knows its launch:
// a recognized provider-version incompatibility keeps its typed error and the
// selected source's repair rather than generic setup guidance (TS-04.R76).
func (c *ChatRuntime) setupFailure(as *agentState, spec LaunchSpec, stage string, cause error) error {
	if spec.AntigravityConfig != nil {
		as.shutdown()
		return boundAntigravityStartError(spec, cause)
	}
	if tooOld := claudeVersionTooOld(cause); tooOld != nil && spec.BackendType == "claude-acp" {
		as.shutdown()
		return fmt.Errorf("runtime: Claude %s: %w", stage, withProviderGuidance(tooOld, spec))
	}
	return c.startupFailure(as, spec, stage, cause)
}

// startupFailure terminates the not-yet-registered child and turns transport
// EOF/timeout plus captured stderr into a bounded, non-secret recovery message.
// Raw provider stderr must not cross the API boundary (TS-04.R12/R22).
func (c *ChatRuntime) startupFailure(as *agentState, spec LaunchSpec, stage string, cause error) error {
	if spec.AntigravityConfig != nil {
		as.shutdown()
		return boundAntigravityStartError(spec, cause)
	}
	as.shutdown()
	select {
	case <-as.stderrDone:
	case <-time.After(250 * time.Millisecond):
	}

	backendType := spec.BackendType
	provider := backendType
	switch backendType {
	case "claude-acp":
		provider = "Claude"
	case antigravityBackendType:
		provider = "Antigravity"
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return fmt.Errorf("runtime: %s %s timed out; verify the adapter installation and provider authentication, then retry", provider, stage)
	}
	if !errors.Is(cause, errTransportClosed) {
		var rpcErr *rpcError
		if !errors.As(cause, &rpcErr) {
			// A local failure carries no provider text.
			return fmt.Errorf("runtime: %s: %w", stage, cause)
		}
		logStartupRefusal(as.agentID, backendType, stage, cause)
		if backendType == antigravityBackendType && authRequired(cause) {
			return &startupRefusal{text: fmt.Sprintf("runtime: Antigravity %s: %s", stage, antigravitySignInGuidance(spec)), cause: cause}
		}
		// The peer's message and data stay in the diagnostic: neither crosses
		// the API (TS-04.R12/R22).
		return &startupRefusal{text: fmt.Sprintf("runtime: %s refused %s; verify the adapter installation and provider authentication, then retry", provider, stage), cause: cause}
	}

	guidance := "the adapter exited before responding; verify the adapter installation and provider authentication, then retry"
	switch backendType {
	case "claude-acp":
		guidance = claudeStartupGuidance(as.stderr.Tail())
	case antigravityBackendType:
		guidance = "agy exited before responding; run `agy` in a terminal to check its installation and sign-in, then retry"
	}
	return fmt.Errorf("runtime: %s %s failed: %s", provider, stage, guidance)
}

func antigravitySignInGuidance(spec LaunchSpec) string {
	// The CLI takes catalog keys, which can differ from the provider model ID.
	command := "chuck auth antigravity"
	for _, flag := range []struct{ name, value string }{
		{"backend", spec.Agent.Backend},
		{"model", spec.Agent.Model},
	} {
		if flag.value != "" {
			command += " --" + flag.name + "='" + strings.ReplaceAll(flag.value, "'", "'\\''") + "'"
		}
	}
	return "sign-in is required; run `" + command + "` in a terminal, then retry"
}

// startupRefusal is a peer's startup refusal reduced to bounded guidance. Its
// text never contains the peer's message or data; the cause stays reachable
// for classification through errors.As (TS-04.R12/R22).
type startupRefusal struct {
	text  string
	cause error
}

func (e *startupRefusal) Error() string { return e.text }
func (e *startupRefusal) Unwrap() error { return e.cause }

// logStartupRefusal records one correlated diagnostic for a startup RPC
// refusal: agent, backend, stage, RPC code and the provider data's key names,
// never the peer's message or data values (INV §§8/22).
func logStartupRefusal(agentID, backendType, stage string, err error) {
	attrs := append([]any{"agent", agentID, "backend", backendType, "stage", stage}, rpcDiagnosticAttrs(err)...)
	slog.Warn("runtime: provider refused startup", attrs...)
}

// rpcDiagnosticAttrs is the safe projection of a peer RPC error: its code, the
// provider data's sorted top-level key names and a closed errorKind token.
func rpcDiagnosticAttrs(err error) []any {
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) {
		return nil
	}
	var data map[string]json.RawMessage
	keys := []string{}
	if json.Unmarshal(rpcErr.Data, &data) == nil {
		for k := range data {
			keys = append(keys, strutil.ClipRunes(k, 40))
		}
		slices.Sort(keys)
		if len(keys) > maxDiagnosticDataKeys {
			keys = keys[:maxDiagnosticDataKeys]
		}
	}
	attrs := []any{"rpc_code", rpcErr.Code, "data_keys", keys}
	// The provider's error category is a closed token, safe for diagnosis.
	var kind string
	if json.Unmarshal(data["errorKind"], &kind) == nil && (claudeNonQuotaErrorKinds[kind] ||
		kind == "billing_error" || kind == "account_on_hold" || kind == "rate_limit") {
		attrs = append(attrs, "error_kind", strutil.ClipRunes(kind, 40))
	}
	return attrs
}

// acpAuthRequired is ACP's authentication-required error code.
const acpAuthRequired = -32000

// authRequired recognizes an explicit authentication refusal from the peer.
// Only the code and a fixed vocabulary decide; provider text never crosses.
func authRequired(err error) bool {
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) {
		return false
	}
	lower := strings.ToLower(rpcErr.Message)
	return rpcErr.Code == acpAuthRequired || strings.Contains(lower, "auth") || strings.Contains(lower, "sign in") || strings.Contains(lower, "log in")
}

// claudeStartupGuidance deliberately maps stderr to a fixed vocabulary instead
// of returning any provider-controlled text, paths, account data, or secrets.
func claudeStartupGuidance(stderr string) string {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "emfile"), strings.Contains(lower, "too many open files"):
		return "the adapter could not open required files; close unused agent processes and retry"
	case strings.Contains(lower, "claudecode"), strings.Contains(lower, "nested session"):
		return "Claude refused a nested launch; start Chuck outside an existing Claude session and retry"
	case strings.Contains(lower, "not logged in"), strings.Contains(lower, "authentication"),
		strings.Contains(lower, "unauthorized"), strings.Contains(lower, "auth login"):
		return "Claude authentication is unavailable; run `chuck auth claude` and retry"
	case strings.Contains(lower, "cannot find module"), strings.Contains(lower, "module not found"),
		strings.Contains(lower, "unsupported node"), strings.Contains(lower, "syntaxerror"):
		return "the pinned Claude adapter runtime is incompatible or incomplete; reinstall Chuck and retry"
	default:
		return "the adapter exited before responding; run `chuck auth claude`, verify the pinned adapter installation, and retry"
	}
}

// Pinned ACP protocol range (§12.1). The Go client targets the version the
// pinned claude-agent-acp adapter negotiates; today that is exactly 1.
const (
	minACPVersion = 1
	maxACPVersion = 1
)

// checkACPVersion enforces the pinned ACP protocol range on the initialize
// result (§12.1). A reported version outside [minACPVersion, maxACPVersion]
// fails the handshake with ErrProtocolVersion. A missing/unparseable version
// (0) is tolerated — there is nothing to negotiate against, so we proceed
// best-effort rather than refusing adapters that omit the field.
func checkACPVersion(initRes json.RawMessage) error {
	var initResp struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	if err := json.Unmarshal(initRes, &initResp); err != nil {
		return nil
	}
	if initResp.ProtocolVersion == 0 {
		return nil
	}
	if initResp.ProtocolVersion < minACPVersion || initResp.ProtocolVersion > maxACPVersion {
		return fmt.Errorf("%w: adapter negotiated %d, supported range [%d,%d]",
			ErrProtocolVersion, initResp.ProtocolVersion, minACPVersion, maxACPVersion)
	}
	return nil
}

// claudeSystemPrompt keeps Claude Code's native coding preset and appends the
// composed Chuck prompt (TS-04.R69). The pinned adapter replaces the preset
// outright for a string, so an object is sent even when the addition is empty.
func claudeSystemPrompt(spec LaunchSpec) map[string]any {
	return map[string]any{
		"type":   "preset",
		"preset": "claude_code",
		"append": spec.StartSystemPrompt(),
	}
}

// claudeSessionMeta is the Claude adapter's startup `_meta` for session/new,
// session/load and session/fork. A non-empty resume attaches the stored
// conversation; the adapter excludes it from the startup inputs it compares.
func claudeSessionMeta(spec LaunchSpec, resume string) map[string]any {
	options := map[string]any{"additionalDirectories": spec.StartAddDirs()}
	if resume != "" {
		options["resume"] = resume
	}
	// An empty ModelID means "inherit native resolution" (federation §2.3):
	// omit the model flag so the CLI resolves its own configured model rather
	// than being overridden by a Chuck default. A non-empty id is either an
	// explicit launch choice or a source override, and is passed through.
	if spec.ModelID != "" {
		options["model"] = spec.ModelID
	}
	return map[string]any{
		"systemPrompt": claudeSystemPrompt(spec),
		"claudeCode":   map[string]any{"options": options},
	}
}

// sessionNewParams builds the session/new params from the launch spec (§4.1).
func sessionNewParams(spec LaunchSpec) map[string]any {
	mcp := make([]map[string]any, 0, len(spec.MCPServers))
	for _, m := range spec.MCPServers {
		mcp = append(mcp, mcpServerParam(m))
	}
	if spec.BackendType == "claude-acp" {
		return map[string]any{"cwd": spec.Cwd, "mcpServers": mcp, "_meta": claudeSessionMeta(spec, "")}
	}
	if spec.BackendType == antigravityBackendType {
		return antigravitySessionParams(spec, mcp, "")
	}
	params := map[string]any{
		"cwd":                   spec.Cwd,
		"mcpServers":            mcp,
		"additionalDirectories": spec.StartAddDirs(),
	}
	// Codex takes only a standard text append; otherwise its prompt is supplied
	// through the CODEX_CONFIG developer_instructions overlay (TS-04.R121).
	switch {
	case spec.codexAppend:
		params["systemPrompt"] = map[string]any{"mode": "append",
			"content": []map[string]any{{"type": "text", "text": spec.StartSystemPrompt()}}}
	case spec.BackendType != "codex-acp":
		params["systemPrompt"] = spec.StartSystemPrompt()
	}
	if model := deliveredModelID(spec); model != "" {
		params["model"] = model
	}
	return params
}

// sessionLoadParams builds the session/load params. It carries the SAME fields as
// session/new (cwd, mcpServers, model, additionalDirectories, and where
// supported systemPrompt) plus the sessionId to restore. Codex obtains its
// prompt through its process config overlay; other generic adapters retain the
// top-level systemPrompt shape. Without model here, a same-backend model swap
// that uses native resume would silently keep the old model.
func sessionLoadParams(spec LaunchSpec, sessionID string) map[string]any {
	mcp := make([]map[string]any, 0, len(spec.MCPServers))
	for _, m := range spec.MCPServers {
		mcp = append(mcp, mcpServerParam(m))
	}
	if spec.BackendType == "claude-acp" {
		return map[string]any{"sessionId": sessionID, "cwd": spec.Cwd, "mcpServers": mcp, "_meta": claudeSessionMeta(spec, sessionID)}
	}
	if spec.BackendType == antigravityBackendType {
		return antigravitySessionParams(spec, mcp, sessionID)
	}
	params := map[string]any{
		"sessionId":             sessionID,
		"cwd":                   spec.Cwd,
		"mcpServers":            mcp,
		"additionalDirectories": spec.StartAddDirs(),
	}
	if spec.BackendType != "codex-acp" {
		params["systemPrompt"] = spec.StartSystemPrompt()
	}
	if model := deliveredModelID(spec); model != "" {
		params["model"] = model
	}
	return params
}

const antigravityBackendType = "antigravity-acp"

// antigravitySessionParams is session/new (empty sessionID) or session/load
// for the installed Antigravity CLI (TS-04.R116). The composed prompt is
// appended to the native prompt through the advertised _meta capability;
// additional directories ride --add-dir, and the model is applied and read
// back afterwards, because a load reverts to the provider default.
func antigravitySessionParams(spec LaunchSpec, mcp []map[string]any, sessionID string) map[string]any {
	params := map[string]any{
		"cwd":        spec.Cwd,
		"mcpServers": mcp,
		"_meta": map[string]any{"antigravity": map[string]any{
			"systemPrompt": map[string]any{"append": spec.StartSystemPrompt()},
		}},
	}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	return params
}

// requireStartCapabilities refuses an adapter that does not advertise a
// capability this backend's start contract depends on, before any session is
// created or loaded (TS-04.R116).
func requireStartCapabilities(backendType string, initRes json.RawMessage) error {
	if backendType != antigravityBackendType {
		return nil
	}
	var init struct {
		AgentCapabilities struct {
			Meta struct {
				Antigravity struct {
					SystemPrompt struct {
						Append bool `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(initRes, &init) != nil || !init.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append {
		return fmt.Errorf("runtime: Antigravity initialize: this agy version does not advertise appended instructions; update agy, then retry")
	}
	return nil
}

func deliveredModelID(spec LaunchSpec) string {
	if spec.BackendType == "codex-acp" {
		return ""
	}
	model := spec.ModelID
	if model == "" || spec.Effort == "" {
		return model
	}
	if ad, ok := backend.For(spec.BackendType); ok {
		if mode, _ := ad.EffortDelivery(spec.Agent.Interface); mode == backend.EffortModelSuffix {
			return model + "[" + spec.Effort + "]"
		}
	}
	return model
}

// claudeVersionTooOldPattern matches the provider sentence the pinned Claude
// adapter forwards inside a JSON-RPC `Internal error`'s data when the Claude Code
// executable it embeds is too old for the requested model.
var claudeVersionTooOldPattern = regexp.MustCompile(`Claude Code ([0-9][0-9A-Za-z.+-]{0,31}) does not support this model; version ([0-9][0-9A-Za-z.+-]{0,31}) or newer is required`)

// ProviderTooOldError is a recognized provider-version incompatibility: the
// selected Claude Code reported that it is older than a model requires. It
// wraps ErrProviderIncompatible so callers can map it to a typed error and stop
// a resume from replacing the conversation (TS-04.R76). Only the two parsed
// versions are reported; withProviderGuidance adds the selected source and its
// repair where the selection is known (INV §8).
type ProviderTooOldError struct {
	// Have is the selected provider's reported version, or empty when the
	// provider did not say.
	Have, Need string
	// Source is the selected provider source (LaunchSpec.ProviderSource), or
	// empty when the selection is unknown.
	Source string
	// Adapter marks a provider too old for the managed adapter itself rather
	// than for one model (TS-06.R37).
	Adapter bool
}

func (e *ProviderTooOldError) Error() string {
	if e.Adapter {
		have := ""
		if e.Have != "" {
			have = " (" + e.Have + ")"
		}
		return fmt.Sprintf("the selected Claude Code%s is too old for Chuck's Claude adapter, which needs Claude Code %s or newer", have, e.Need)
	}
	return fmt.Sprintf("the selected Claude Code is %s, and this model needs Claude Code %s or newer", e.Have, e.Need)
}

// claudeAdapterMinimum is the oldest selected Claude Code that the managed
// Claude ACP 0.115.1 can start: it sends session settings and MCP servers over
// stdin (TS-06.R37).
const claudeAdapterMinimum = "2.1.328"

// claudeOutdatedCLIPattern matches the adapter's own outdated-executable
// refusal and the provider text it forwards in data.details.
var (
	claudeOutdatedCLIPattern     = regexp.MustCompile(`is too old: it cannot take a session's MCP servers and settings over stdin|is too old to read MCP servers|unknown option '--initialize-fields`)
	claudeOutdatedVersionPattern = regexp.MustCompile(`This Claude Code \(version ([0-9][0-9A-Za-z.+-]{0,31})\) is too old`)
)

func (e *ProviderTooOldError) Unwrap() error { return ErrProviderIncompatible }

// maxPolicyReason bounds a provider model-policy reason (INV §8).
const maxPolicyReason = 300

// modelPolicyRefusal recognizes the Claude adapter's model-policy refusals,
// which arrive as a bare `Internal error` with the CLI's text in data.details
// (claude-agent-acp 0.85.1): a PreModelSwitch hook veto, whose reason the hook
// wrote for the person, and a value outside the managed allow/deny lists. Only
// these closed shapes are reported; other provider data stays unreported
// (TS-04.R82, R12).
func modelPolicyRefusal(err error) string {
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) {
		return ""
	}
	var data struct {
		Details string `json:"details"`
	}
	if json.Unmarshal(rpcErr.Data, &data) != nil {
		return ""
	}
	const hook = "blocked by a PreModelSwitch hook:"
	if _, reason, ok := strings.Cut(data.Details, hook); ok {
		reason = strings.Join(strings.Fields(reason), " ")
		if reason == "" {
			return "a model-switch policy hook blocked it"
		}
		return "a model-switch policy hook blocked it: " + strutil.ClipRunes(reason, maxPolicyReason)
	}
	if strings.HasPrefix(data.Details, "Invalid value for config option model:") {
		return "the provider's model policy does not allow it"
	}
	return ""
}

// claudeVersionTooOld recognizes a `claude_code_version_too_old` rejection.
// The adapter reports only `Internal error` as the message, so without this the
// person never learns which version is too old (TS-04.R9, INV §8). Anything
// else in the provider data stays unreported.
func claudeVersionTooOld(err error) *ProviderTooOldError {
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) {
		return nil
	}
	if claudeOutdatedCLIPattern.MatchString(rpcErr.Message) || claudeOutdatedCLIPattern.Match(rpcErr.Data) {
		have := ""
		if m := claudeOutdatedVersionPattern.FindSubmatch(rpcErr.Data); m != nil {
			have = string(m[1])
		}
		return &ProviderTooOldError{Have: have, Need: claudeAdapterMinimum, Adapter: true}
	}
	if !strings.Contains(string(rpcErr.Data), "claude_code_version_too_old") {
		return nil
	}
	m := claudeVersionTooOldPattern.FindStringSubmatch(string(rpcErr.Data))
	if m == nil {
		return nil
	}
	return &ProviderTooOldError{Have: m[1], Need: m[2]}
}

// maxDiagnosticDataKeys bounds the provider data key names a prompt-failure
// diagnostic records (INV §8).
const maxDiagnosticDataKeys = 8

// promptFailureMessage returns the transcript message for a session/prompt RPC
// failure on a live process and logs one correlated diagnostic: agent, backend,
// operation, RPC code, the provider data's top-level key names and any
// recognized provider reason. The transcript keeps the peer's message and adds
// only a recognized reason; raw data, prompt text and stderr are never reported
// (TS-04.R85, R12).
func promptFailureMessage(as *agentState, err error) string {
	msg := err.Error()
	reason := modelPolicyRefusal(err)
	if tooOld := claudeVersionTooOld(err); tooOld != nil {
		reason = tooOld.Error()
	}
	backendType := ""
	if as.adapter != nil {
		backendType = as.adapter.Type()
	}
	attrs := []any{"agent", as.agentID, "backend", backendType, "operation", "session/prompt"}
	attrs = append(attrs, rpcDiagnosticAttrs(err)...)
	if reason != "" {
		// Policy hooks can append arbitrary text for the person.
		label, _, _ := strings.Cut(reason, ":")
		attrs = append(attrs, "reason", label)
		msg += ": " + reason
	}
	slog.Warn("runtime: provider prompt failed", attrs...)
	return msg
}

// nameCodexSession explicitly names a new native Codex conversation before its
// first model prompt. Codex ACP otherwise spends one background title-model
// turn after that prompt on a title Chuck never displays (TS-04.R103). The
// pinned adapter handles `/rename` locally without a model turn; failure only
// forgoes the saving, so it never fails launch.
func nameCodexSession(ctx context.Context, transport *Transport, spec LaunchSpec, sessionID string) {
	if spec.BackendType != "codex-acp" {
		return
	}
	name := strutil.ClipRunes(strings.Join(strings.Fields(spec.Agent.Name), " "), 80)
	if name == "" {
		name = "Chuck agent"
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := transport.Call(callCtx, "session/prompt", map[string]any{"sessionId": sessionID,
		"prompt": []map[string]any{{"type": "text", "text": "/rename " + name}}}); err != nil {
		slog.Debug("runtime: codex session name not set", "session", sessionID, "err", err)
	}
}

// providerUpdateGuidance is the repair for an incompatible selected provider,
// by source (FS-09.R77). It never switches source or retries on its own.
func providerUpdateGuidance(spec LaunchSpec) string {
	if spec.ProviderSource == "bundled" {
		return "this backend uses the Chuck bundle; choose Installed provider for it in Settings, or update Chuck, then retry"
	}
	if spec.ProviderExecutable != "" {
		return fmt.Sprintf("update the Claude Code at %s, then retry", spec.ProviderExecutable)
	}
	return "update your Claude Code, then retry"
}

// withProviderGuidance records the selected source on a recognized
// incompatibility and appends its repair, leaving every other error unchanged.
func withProviderGuidance(err error, spec LaunchSpec) error {
	var tooOld *ProviderTooOldError
	if errors.As(err, &tooOld) {
		tooOld.Source = spec.ProviderSource
		return fmt.Errorf("%w; %s", err, providerUpdateGuidance(spec))
	}
	return err
}

// setConfigOption sends one session configuration option and folds the peer's
// answer back into the advertisement (TS-04.R46/R47).
//
// Two things make this more than a fire-and-forget call, both confirmed against
// the pinned adapters rather than inferred from their source. First, the response
// carries the peer's **rebuilt full option list**, and applying a model changes
// which options exist at all: setting the pinned Claude adapter's model to one
// without reasoning levels removes the `effort` and `fast` options outright, so a
// later lookup against the pre-model list would send a setting the session now
// rejects with `Unknown config option`. Second, a peer may answer success while
// reporting a different effective value — the silent ignore BR-1 shipped — so the
// independently reported currentValue, not the RPC envelope, decides whether the
// setting was honored (INV §12).
//
// canonicalizes marks a peer that answers an unlisted value with the listed row
// it resolved to: the pinned Claude adapter maps a full model id such as
// `claude-opus-5-5` onto the `opus` row whose resolved model it is, refuses
// values it cannot resolve, and never crosses model versions. Only then may a
// listed reported row stand in for an unlisted request.
func setConfigOption(ctx context.Context, caller settingCaller, transport *Transport, sessionID, id, value string, advertised sessionConfigAdvertisement, canonicalizes bool) error {
	result, err := callSetConfigOption(ctx, transport, sessionID, id, value)
	if err != nil {
		return settingCallError(caller, id, value, err)
	}
	_, err = foldConfigReply(result, id, value, advertised, canonicalizes)
	return err
}

// settingCaller names who applies a session setting: the agent, its backend
// and whether the session is starting or already live. A start has no saved
// session to Stop and Resume, and every refusal needs a correlated diagnostic.
type settingCaller struct {
	agentID, backendType string
	starting             bool
}

// configStage is the RPC stage a setting failure names (TS-04.R47).
const configStage = "session/set_config_option"

// providerLabel is the person-facing name of a backend in a repair.
func providerLabel(backendType string) string {
	switch backendType {
	case "claude-acp":
		return "Claude"
	case "codex-acp":
		return "Codex"
	case antigravityBackendType:
		return "Antigravity"
	}
	return backendType
}

// settingCallError reduces a failed set_config_option call to bounded,
// actionable text. Only the recognized closed shapes report provider detail;
// any other refusal keeps the peer's message and data in one correlated
// diagnostic (TS-04.R12, INV §8).
func settingCallError(caller settingCaller, id, value string, err error) error {
	provider := providerLabel(caller.backendType)
	switch {
	case errors.Is(err, context.Canceled) && caller.starting:
		return fmt.Errorf("%w: %s %q: the start was canceled during %s", ErrSettingUnconfirmed, id, value, configStage)
	case errors.Is(err, context.DeadlineExceeded) && caller.starting:
		return fmt.Errorf("%w: %s %q: %s %s timed out; verify the adapter installation and provider authentication, then retry", ErrSettingUnconfirmed, id, value, provider, configStage)
	case errors.Is(err, errTransportClosed) && caller.starting:
		return fmt.Errorf("%w: %s %q: %s exited during %s; verify the adapter installation and provider authentication, then retry", ErrSettingUnconfirmed, id, value, provider, configStage)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, errTransportClosed):
		return fmt.Errorf("%w: %s %q: its effective value is unknown; Stop and Resume the agent to reapply its saved settings", ErrSettingUnconfirmed, id, value)
	}
	if tooOld := claudeVersionTooOld(err); tooOld != nil {
		return fmt.Errorf("%w: %s: %w", ErrSettingRejected, id, tooOld)
	}
	if reason := modelPolicyRefusal(err); reason != "" {
		return fmt.Errorf("%w: %s %q: %s", ErrSettingRejected, id, value, reason)
	}
	var rpcErr *rpcError
	if !errors.As(err, &rpcErr) {
		// A local failure, such as a broken pipe, carries no provider text.
		return fmt.Errorf("%w: %s %q: %s: %w", ErrSettingRejected, id, value, configStage, err)
	}
	logSettingRefusal(caller, id, err)
	return fmt.Errorf("%w: %s %q: %s refused it at %s; choose a value this provider offers, then retry", ErrSettingRejected, id, value, provider, configStage)
}

// logSettingRefusal records one correlated diagnostic for a refused setting:
// agent, backend, start or live, option and the RPC's safe projection, never
// the peer's message or data values (INV §§8/22).
func logSettingRefusal(caller settingCaller, option string, err error) {
	path := "live"
	if caller.starting {
		path = "session_start"
	}
	attrs := append([]any{"agent", caller.agentID, "backend", caller.backendType, "path", path, "option", option}, rpcDiagnosticAttrs(err)...)
	slog.Warn("runtime: provider refused setting", attrs...)
}

func callSetConfigOption(ctx context.Context, transport *Transport, sessionID, id, value string) (json.RawMessage, error) {
	return transport.Call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID, "configId": id, "value": value,
	})
}

// foldConfigReply folds a successful set_config_option reply into the
// advertisement and reports whether it carried the fresh rebuilt list.
func foldConfigReply(result json.RawMessage, id, value string, advertised sessionConfigAdvertisement, canonicalizes bool) (bool, error) {
	rebuilt, fresh := decodeSessionConfigOptionsWithPresence(result)
	if fresh {
		advertised.replace(rebuilt)
	}
	// An unreported value is not a mismatch: the peer is entitled to omit it, and
	// treating silence as failure would fail launches that actually worked (INV §7).
	if reported, ok := advertised[id]; ok && reported != "" && reported != value {
		if canonicalizes && !configOptionOffers(result, id, value) && configOptionOffers(result, id, reported) {
			return fresh, nil
		}
		return fresh, fmt.Errorf("%w: %s is %q after requesting %q", ErrSettingIgnored, id, reported, value)
	}
	return fresh, nil
}

// applyAntigravityModel applies a required Antigravity model that only
// the peer's fresh readback can confirm: a stale advertisement or an empty
// success reply leaves it unconfirmed, so the start fails rather than running a
// model the person did not choose (TS-04.R116). A failed call reports bounded
// guidance with the stage; the peer's message and data reach only the
// diagnostic (TS-04.R12).
func applyAntigravityModel(ctx context.Context, as *agentState, spec LaunchSpec, sessionID, id string, advertised sessionConfigAdvertisement) error {
	value := spec.ModelID
	if id == "" {
		return fmt.Errorf("%w: %s", ErrSettingUnsupported, value)
	}
	if !advertised.has(id) {
		return fmt.Errorf("%w: %s", ErrSettingUnavailable, id)
	}
	const stage = "session/set_config_option"
	var readbackErr error
	_, err := as.transport.callOnResponse(ctx, stage, map[string]any{
		"sessionId": sessionID, "configId": id, "value": value,
	}, func(result json.RawMessage) {
		fresh, err := foldConfigReply(result, id, value, advertised, false)
		// A mismatch against the old advertisement cannot explain a silent reply.
		switch {
		case err != nil && (fresh || !errors.Is(err, ErrSettingIgnored)):
			readbackErr = err
		case !fresh || advertised[id] != value:
			readbackErr = fmt.Errorf("%w: %s %q: the adapter did not report it applied; retry the start", ErrSettingUnconfirmed, id, value)
		default:
			modes, _ := decodeSessionModes(result)
			as.replaceConfigModes(modes)
		}
	})
	switch {
	case err == nil:
		return readbackErr
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %s %q: %s timed out; run `agy` in a terminal to check its installation and sign-in, then retry", ErrSettingUnconfirmed, id, value, stage)
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%w: %s %q: the start was canceled during %s", ErrSettingUnconfirmed, id, value, stage)
	case errors.Is(err, errTransportClosed):
		return fmt.Errorf("%w: %s %q: agy exited during %s; run `agy` in a terminal to check its installation and sign-in, then retry", ErrSettingUnconfirmed, id, value, stage)
	default:
		if spec.AntigravityConfig != nil {
			return invalidAntigravityStart("Antigravity refused the model selection. Check the configured model and retry.")
		}
		logStartupRefusal(spec.Agent.AgentID, antigravityBackendType, stage, err)
		if authRequired(err) {
			return fmt.Errorf("%w: %s %q: %s: %s", ErrSettingRejected, id, value, stage, antigravitySignInGuidance(spec))
		}
		return fmt.Errorf("%w: %s %q: Antigravity refused it at %s; check the provider model string in Settings, then retry", ErrSettingRejected, id, value, stage)
	}
}

// applyRequiredOption applies a setting whose failure must not be absorbed:
// model and effort both stay fail-closed under TS-04.R19/R47 and FS-09.R40,
// because running at a level or on a model the person did not choose is wrong in
// a way a slower agent is not.
func applyRequiredOption(ctx context.Context, caller settingCaller, transport *Transport, sessionID, id, value string, advertised sessionConfigAdvertisement, canonicalizes bool) error {
	if id == "" {
		return fmt.Errorf("%w: %s", ErrSettingUnsupported, value)
	}
	if !advertised.has(id) {
		return fmt.Errorf("%w: %s", ErrSettingUnavailable, id)
	}
	return setConfigOption(ctx, caller, transport, sessionID, id, value, advertised, canonicalizes)
}

// sessionConfigResult is what the ordered session-configuration step actually
// achieved, as distinct from what the launch requested (FS-09.R54).
type sessionConfigResult struct {
	// Fast is the fast mode that really applied, which the session snapshot
	// freezes so an unwatched task- or pipeline-launched agent still records the
	// truth.
	Fast bool
	// FastAvailable is the live session's fast-mode advertisement, read after the
	// model is set because the model decides it. It lets the chat header say "this
	// model does not offer fast mode" instead of showing an ordinary off toggle
	// that silently springs back (FS-03.R46).
	FastAvailable bool
	// FastSent is the fast-mode value Chuck sent this session: "on", or "" when
	// it sent none.
	FastSent string
}

// fastReadback is the adapter's own report of its fast-mode option as Chuck last
// read it: "on" or "off"; "unreported" when the option carries no value;
// "unrecognized" for any other value, which is never logged verbatim; or
// "unadvertised" when the session does not offer the option. It is adapter
// configuration evidence only, never proof of the tier the provider served
// (TS-04.R54).
func fastReadback(advertised sessionConfigAdvertisement, fastID string) string {
	if !advertised.has(fastID) {
		return "unadvertised"
	}
	switch value := advertised[fastID]; value {
	case "on", "off":
		return value
	case "":
		return "unreported"
	default:
		return "unrecognized"
	}
}

// logTurnFast ties a turn to the fast mode Chuck last sent and the adapter's
// readback at the moment the prompt goes out, so a slow turn can be matched to
// the setting it ran under. Sessions that neither offer nor were sent fast mode
// stay quiet.
func (as *agentState) logTurnFast(turnID string) {
	if as.adapter == nil {
		return
	}
	_, _, fastID := as.adapter.SessionConfigIDs()
	as.mu.Lock()
	sent, readback := as.fastSent, fastReadback(as.configOptions, fastID)
	as.mu.Unlock()
	if sent == "" && readback == "unadvertised" {
		return
	}
	slog.Info("runtime: turn fast mode", "agent", as.agentID, "generation", as.generation, "turn", turnID,
		"sent", cmp.Or(sent, "none"), "adapter_readback", readback)
}

// logFastSetting records what Chuck sent for fast mode and what the adapter read
// back, so a slow-turn report can tell an unsent setting, a silent adapter and a
// contradicted value apart (INV §22). sent is "" when nothing was sent.
func logFastSetting(agentID, path, sent string, advertised sessionConfigAdvertisement, fastID string, err error) {
	attrs := []any{"agent", agentID, "path", path, "sent", cmp.Or(sent, "none"), "adapter_readback", fastReadback(advertised, fastID)}
	if err != nil {
		slog.Warn("runtime: fast mode not applied", append(attrs, "err", err)...)
		return
	}
	slog.Info("runtime: fast mode setting", attrs...)
}

// recordAppliedFast stores the negotiated fast value on the agent and the
// frozen contract; the request stays in spec.Fast (TS-02.R53).
func (spec *LaunchSpec) recordAppliedFast(fast bool) {
	spec.Agent.Fast = fast
	if spec.ExecutionContract != nil {
		c := *spec.ExecutionContract
		c.Fast = fast
		spec.ExecutionContract = &c
	}
}

// applySessionConfig performs the one ordered post-session configuration step —
// model, then effort, then fast mode (FS-09.R57, TS-04.R47) — shared by launch,
// resume, and switch. The order is a correctness constraint the adapters impose,
// not a style choice: setting the model resets effort to that model's own default
// and recomputes fast capability, so either applied first is silently discarded.
// Each call carries the startup bound so a peer that never answers cannot hold
// the candidate process and its registration open (TS-04.R22/R116).
func applySessionConfig(ctx context.Context, bound time.Duration, as *agentState, ad backend.BackendAdapter, spec LaunchSpec, sessionID string, advertised sessionConfigAdvertisement, initial []map[string]string) (sessionConfigResult, error) {
	transport := as.transport
	bounded := func(apply func(context.Context) error) error {
		callCtx, cancel := context.WithTimeout(ctx, bound)
		defer cancel()
		return apply(callCtx)
	}
	modelID, effortID, fastID := ad.SessionConfigIDs()
	var out sessionConfigResult
	caller := settingCaller{agentID: spec.Agent.AgentID, backendType: spec.BackendType, starting: true}
	// An initial value the setup response confirms needs no second call; any
	// other takes the bounded configure/readback path below (TS-04.R121).
	confirmed := func(id, value string) bool { return initialConfirmed(initial, advertised, id, value) }
	if (spec.BackendType == "codex-acp" || spec.BackendType == "claude-acp") && spec.ModelID != "" && !confirmed(modelID, spec.ModelID) {
		if err := bounded(func(ctx context.Context) error {
			return applyRequiredOption(ctx, caller, transport, sessionID, modelID, spec.ModelID, advertised, spec.BackendType == "claude-acp")
		}); err != nil {
			return sessionConfigResult{}, withProviderGuidance(err, spec)
		}
	}
	if spec.BackendType == antigravityBackendType && spec.ModelID != "" {
		if err := bounded(func(ctx context.Context) error {
			return applyAntigravityModel(ctx, as, spec, sessionID, modelID, advertised)
		}); err != nil {
			return sessionConfigResult{}, fmt.Errorf("runtime: Antigravity model %q was not applied: %w", spec.ModelID, err)
		}
	}
	if spec.Effort != "" {
		if mode, _ := ad.EffortDelivery(spec.Agent.Interface); mode == backend.EffortPostSession && !confirmed(effortID, spec.Effort) {
			if err := bounded(func(ctx context.Context) error {
				return applyRequiredOption(ctx, caller, transport, sessionID, effortID, spec.Effort, advertised, false)
			}); err != nil {
				return sessionConfigResult{}, err
			}
		}
	}
	// Read the advertisement only now: the model application above may have added
	// or removed fast mode entirely (INV §1).
	out.FastAvailable = advertised.has(fastID)
	if !spec.Fast || !out.FastAvailable {
		if spec.Fast || out.FastAvailable {
			logFastSetting(spec.Agent.AgentID, "session_start", "", advertised, fastID, nil)
		}
		return out, nil
	}
	// Fast mode is fail-open under FS-09.R55/TS-04.R45: an unavailable or refused
	// speed boost leaves the agent cheaper and slower, which is not worth killing
	// a working launch over. The agent records fast mode off and the header says why.
	out.FastSent = "on"
	var err error
	if !confirmed(fastID, "on") {
		err = bounded(func(ctx context.Context) error {
			return setConfigOption(ctx, caller, transport, sessionID, fastID, "on", advertised, false)
		})
	}
	logFastSetting(spec.Agent.AgentID, "session_start", out.FastSent, advertised, fastID, err)
	out.Fast = err == nil
	return out, nil
}

func mcpServerParam(m MCPServerSpec) map[string]any {
	if m.Type == "http" {
		return map[string]any{
			"name":    m.Name,
			"type":    "http",
			"url":     m.URL,
			"headers": namedPairs(m.Headers),
		}
	}
	param := map[string]any{
		"name": m.Name, "command": m.Command, "args": m.Args,
	}
	if len(m.Env) > 0 {
		param["env"] = envPairs(m.Env)
	}
	return param
}

func namedPairs(m map[string]string) []map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make([]map[string]string, 0, len(m))
	for k, v := range m {
		out = append(out, map[string]string{"name": k, "value": v})
	}
	return out
}

func envPairs(env []string) []map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make([]map[string]string, 0, len(env))
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i >= 0 {
			out = append(out, map[string]string{"name": kv[:i], "value": kv[i+1:]})
		}
	}
	return out
}
