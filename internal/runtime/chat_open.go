package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// prepareChatProcess owns the child through initialize and negotiated setup.
// The caller receives a private candidate and owns subsequent publication or
// discard. Resume supplies its replay gate and context before transport starts.
func (c *ChatRuntime) prepareChatProcess(ctx context.Context, spec *LaunchSpec, prior contextReading, suppressReplay bool) (*agentState, state.ProcessProof, error) {
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return nil, state.ProcessProof{}, err
	}
	spec.codexAppend = c.codexAppendDelivery(ad, *spec)

	cmd, err := c.spawnCmd(ad, *spec)
	if err != nil {
		return nil, state.ProcessProof{}, err
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, state.ProcessProof{}, fmt.Errorf("runtime: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, state.ProcessProof{}, fmt.Errorf("runtime: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, state.ProcessProof{}, fmt.Errorf("runtime: stderr pipe: %w", err)
	}
	if err := c.startCmdContext(ctx, cmd, spec); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, state.ProcessProof{}, fmt.Errorf("runtime: start %s: %w", c.command, err)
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
		processBirth:     birth,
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
		context: prior,
		// Install replay protection before starting the notification reader.
		loadReplay:     suppressReplay,
		adapter:        ad,
		startupPolicy:  chatStartupPolicyFor(ad.Type()),
		processZone:    processZone(cmd.Env),
		quotaSelection: quotaSelectionOf(*spec),
		backendID:      spec.Agent.Backend,
	}
	as.journals = c.journals
	as.historyQualification = spec.historyQualification
	as.chatQualification, as.chatModel = spec.chatQualification, spec.ModelID
	as.sourcePending.Store(spec.AntigravityConfig != nil || spec.SideChat != nil)
	as.privateSideChat = spec.SideChat != nil
	as.journal = c.journals.Acquire(as.agentID)
	as.transport = NewTransport(stdin,
		func(method string, params json.RawMessage) { c.onNotification(as, method, params) },
		func(req *IncomingRequest) { c.onRequest(as, req) },
	)
	as.drainStderr(stderr)
	initializeDone := make(chan struct{})
	go func() {
		_ = as.transport.Run(stdout)
		// The initializer owns failure and stderr collection until it returns.
		// The live exit handler can then reap or settle the transport.
		<-initializeDone
		c.onTransportClosed(as)
	}()

	if spec.SideChat != nil {
		err = spec.SideChat.RecordProcess(pgid, birth)
	}
	if err == nil {
		err = c.initializeChat(ctx, as, spec)
	}
	close(initializeDone)
	if err != nil {
		as.settleRefusedSourceStart()
		return nil, state.ProcessProof{}, err
	}
	return as, birth, nil
}

func (c *ChatRuntime) initializeChat(ctx context.Context, as *agentState, spec *LaunchSpec) error {
	initRes, err := c.startupCall(ctx, as.transport, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": clientCapabilitiesFor(offered),
	})
	if err != nil {
		return c.startupFailure(as, *spec, "initialize", err)
	}
	if err := checkACPVersion(initRes); err != nil {
		as.shutdown()
		return err
	}
	if validate := as.startupPolicy.validateInit; validate != nil {
		if err := validate(*spec, initRes); err != nil {
			as.shutdown()
			return err
		}
	}
	c.readAdapterIdentity(as, as.adapter, initRes)
	as.setHistoryCapabilities(initRes)
	if err := as.registerAntigravityMessaging(spec, initRes); err != nil {
		return c.setupFailure(as, *spec, "messaging registration", err)
	}
	return nil
}

func (c *ChatRuntime) openNewChat(ctx context.Context, as *agentState, spec LaunchSpec, params map[string]any) (string, json.RawMessage, error) {
	const method = "session/new"
	if spec.SideChat != nil {
		if err := spec.SideChat.BeginAllocation(); err != nil {
			return "", nil, err
		}
	}
	res, err := c.startupCall(ctx, as.transport, method, params)
	if err != nil {
		return "", nil, c.setupFailure(as, spec, method, err)
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &session); err != nil || session.SessionID == "" {
		as.shutdown()
		return "", nil, errors.New("runtime: session/new returned no sessionId")
	}
	return session.SessionID, res, nil
}

func (c *ChatRuntime) openLoadedChat(ctx context.Context, as *agentState, spec LaunchSpec, requested string) (string, sessionConfigAdvertisement, error) {
	const method = "session/load"
	if spec.BackendType == "codex-acp" {
		if err := CheckQuestionNativeReuse(c.store, requested); err != nil {
			as.shutdown()
			return "", sessionConfigAdvertisement{}, err
		}
	}
	res, err := c.startupCall(ctx, as.transport, method, withInitialConfig(as.startupPolicy.params(spec, chatLoad, requested), initialConfigEntries(as, spec)))
	if err != nil {
		return "", sessionConfigAdvertisement{}, c.setupFailure(as, spec, method, err)
	}
	if modes, ok := decodeSessionModes(res); ok {
		as.setModes(modes)
	}

	// Some adapters acknowledge Load without echoing the requested ID.
	resolved := requested
	var reply struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &reply) == nil && reply.SessionID != "" {
		resolved = reply.SessionID
	}
	if spec.BackendType == "codex-acp" && resolved != requested {
		if err := CheckQuestionNativeReuse(c.store, resolved); err != nil {
			as.shutdown()
			return "", sessionConfigAdvertisement{}, err
		}
	}
	if spec.AntigravityConfig != nil && resolved != requested {
		as.shutdown()
		return "", sessionConfigAdvertisement{}, invalidAntigravityStart("Antigravity opened a different conversation.")
	}
	if as.historyQualification.Routes.Binding != "" {
		if resolved != requested {
			as.shutdown()
			return "", sessionConfigAdvertisement{}, errors.New("runtime: Antigravity opened a different conversation")
		}
		receipt := readHistoryReceipt(res)
		as.mu.Lock()
		if as.historyReadBack && reply.SessionID == requested && receipt.Scope == as.historyQualification.Scope &&
			receipt.Boundary.Valid(requested) {
			as.historyResumeSession, as.historyReplay = requested, &receipt.Boundary
		}
		as.mu.Unlock()
	}
	return resolved, decodeSessionConfigOptions(res), nil
}

func (c *ChatRuntime) configureOpenedChat(ctx context.Context, as *agentState, spec *LaunchSpec, sessionID string, advertised sessionConfigAdvertisement) (sessionConfigResult, error) {
	applied, err := as.startupPolicy.applyConfig(ctx, c.startupTimeout(), as, as.adapter, *spec, sessionID, advertised, initialConfigEntries(as, *spec))
	if err != nil {
		return sessionConfigResult{}, boundAntigravityStartError(*spec, err)
	}
	if err := spec.confirmAntigravityModel(advertised); err != nil {
		return sessionConfigResult{}, err
	}
	if err := as.recordConfirmedAntigravityModel(*spec); err != nil {
		return sessionConfigResult{}, err
	}
	spec.recordAppliedFast(applied.Fast)
	as.mu.Lock()
	as.configOptions = advertised
	as.fastSent = applied.FastSent
	as.mu.Unlock()
	return applied, nil
}
