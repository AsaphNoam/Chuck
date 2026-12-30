package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// AntigravityConfigStart carries the server's admission claim through the
// actual command start and the private ACP setup. The returned lease covers
// spawn or publication, never the asynchronous provider handshake.
type AntigravityConfigStart struct {
	Lock          func() func()
	Validate      func(context.Context, *exec.Cmd) error // called while Lock is held
	ExpectedModel string
	executable    string
}

var safeAntigravityModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

func (c *ChatRuntime) PreflightAntigravityConfig(ctx context.Context, spec LaunchSpec) (*exec.Cmd, error) {
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return nil, err
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return nil, err
	}
	p := spec.AntigravityConfig
	p.executable = sidecarExecutableIdentity(cmd.Path)
	if p.executable == "" {
		return nil, invalidAntigravityStart("The Antigravity executable could not be verified.")
	}
	release, err := p.claim(ctx, cmd)
	if err == nil {
		release()
	}
	return cmd, err
}

func (p *AntigravityConfigStart) claim(ctx context.Context, cmd *exec.Cmd) (func(), error) {
	release := p.Lock()
	if err := p.CheckClaimed(ctx, cmd); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// CheckClaimed rechecks the exact command under the caller's ownership lease.
func (p *AntigravityConfigStart) CheckClaimed(ctx context.Context, cmd *exec.Cmd) error {
	if ctx.Err() != nil {
		return invalidAntigravityStart("Antigravity startup was canceled.")
	}
	if err := p.Validate(ctx, cmd); err != nil {
		return err
	}
	if p.executable == "" || sidecarExecutableIdentity(cmd.Path) != p.executable {
		return invalidAntigravityStart("The Antigravity executable changed. Check the installed runtime and retry.")
	}
	return nil
}

func invalidAntigravityStart(message string) error {
	return &APIError{Code: CodeSourceInvalid, Message: message}
}

// Only evidence from this reply can confirm the requested model. Repeated
// selection fields are ambiguous, even if the last one would match.
func antigravityModelReply(result json.RawMessage) sessionConfigAdvertisement {
	fields := antigravityReplyFields(result, "configOptions")
	var options []json.RawMessage
	if json.Unmarshal(fields["configOptions"], &options) != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, raw := range options {
		fields := antigravityReplyFields(raw, "id", "configId", "currentValue")
		if fields == nil {
			return nil
		}
		id, configID := antigravityReplyString(fields["id"]), antigravityReplyString(fields["configId"])
		if id == "" {
			id = configID
		}
		if id != "model" && id != "thought_level" && configID != "model" && configID != "thought_level" {
			continue
		}
		if seen[id] || (fields["configId"] != nil && configID != id) ||
			(fields["id"] != nil && antigravityReplyString(fields["id"]) != id) ||
			!unambiguousAntigravityValue(fields["currentValue"]) {
			return nil
		}
		seen[id] = true
	}
	return decodeSessionConfigOptions(result)
}

// Inspect the wire fields before encoding/json can collapse duplicate keys.
// Match the same case-insensitive field names as the shared struct decoder.
func antigravityReplyFields(raw json.RawMessage, names ...string) map[string]json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage, len(names))
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil
		}
		for _, name := range names {
			if strings.EqualFold(key.(string), name) {
				if fields[name] != nil {
					return nil
				}
				fields[name] = value
				break
			}
		}
	}
	return fields
}

func antigravityReplyString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func unambiguousAntigravityValue(raw json.RawMessage) bool {
	if antigravityReplyString(raw) != "" {
		return true
	}
	fields := antigravityReplyFields(raw, "id", "value")
	id, value := antigravityReplyString(fields["id"]), antigravityReplyString(fields["value"])
	if fields["id"] != nil && fields["value"] != nil {
		return id != "" && id == value
	}
	return id != "" || value != ""
}

// agy lists variants as one ID, but can acknowledge the selection as two
// options. Compare the complete pair without changing the peer's option map.
func antigravityModelMatches(ad sessionConfigAdvertisement, requested string) bool {
	model := ad["model"]
	if model == "" {
		return false
	}
	if model == requested {
		return true
	}
	switch level := ad["thought_level"]; level {
	case "low", "medium", "high", "xhigh":
		return model+"-"+level == requested
	}
	return false
}

func (s *LaunchSpec) confirmAntigravityModel(ad sessionConfigAdvertisement) error {
	p := s.AntigravityConfig
	if p == nil {
		return nil
	}
	model := ad["model"]
	if s.ModelID != "" && antigravityModelMatches(ad, s.ModelID) {
		model = s.ModelID
	}
	if !safeAntigravityModel.MatchString(model) || (p.ExpectedModel != "" && model != p.ExpectedModel) {
		return invalidAntigravityStart("Antigravity did not confirm the expected model. Check native settings or choose a catalog model.")
	}
	contract := *s.ExecutionContract
	setup := *contract.Setup.Antigravity
	setup.ConfirmedModel = model
	contract.Setup.Antigravity = &setup
	s.ExecutionContract = &contract
	return nil
}

func (as *agentState) recordConfirmedAntigravityModel(spec LaunchSpec) error {
	if spec.AntigravityConfig == nil {
		return nil
	}
	if as.transport.isClosed() {
		return invalidAntigravityStart("Antigravity exited before completing setup.")
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	as.chatModel = spec.ExecutionContract.Setup.Antigravity.ConfirmedModel
	as.quotaSelection.ModelID = as.chatModel
	return nil
}

type confirmedChatStartIndexer interface {
	PublishConfirmedChatStart(state.Agent, SessionMetaData, state.RunningEntry, state.Status, func(func() error) error) error
}

func (c *ChatRuntime) publishConfirmedAntigravityStart(ctx context.Context, as *agentState, spec LaunchSpec, cmd *exec.Cmd, meta SessionMetaData, running state.RunningEntry, status state.Status) error {
	c.mu.Lock()
	publisher, ok := c.indexer.(confirmedChatStartIndexer)
	c.mu.Unlock()
	if !ok || spec.admitConfirmedStart == nil {
		return invalidAntigravityStart("Antigravity startup persistence is unavailable.")
	}
	as.applyLive(&status)
	releaseProof := spec.AntigravityConfig.Lock()
	err := publisher.PublishConfirmedChatStart(spec.Agent, meta, running, status, func(commit func() error) error {
		if err := spec.AntigravityConfig.CheckClaimed(ctx, cmd); err != nil {
			return err
		}
		// The read loop records closure at this same boundary. Database work
		// before this callback can block, fail, or lose the candidate.
		as.transport.mu.Lock()
		defer as.transport.mu.Unlock()
		if as.transport.closed || ClassifyProcess(running.PID, running.ProcessBirth) == ProcessExited {
			return invalidAntigravityStart("Antigravity exited before completing setup.")
		}
		if ctx.Err() != nil {
			return invalidAntigravityStart("Antigravity startup was canceled.")
		}
		if err := spec.admitConfirmedStart(commit, func() {
			c.mu.Lock()
			c.agents[as.agentID] = as
			as.sourcePending.Store(false)
			c.mu.Unlock()
		}); err != nil {
			return err
		}
		if meta.ResumedAt != nil {
			c.emit(as, EvSessionMeta, meta)
		}
		return nil
	})
	releaseProof()
	if err != nil {
		return boundAntigravityStartError(spec, err)
	}
	c.touchState(as.agentID)
	c.quotaSessionOpened(as)
	return nil
}

func (as *agentState) settleRefusedSourceStart() {
	if as.sourcePending.Load() {
		as.shutdown()
		<-as.persistenceDone
	}
}

func (as *agentState) usesSourceDiagnostics() bool {
	return as.transport != nil && as.transport.sourceAgent != ""
}

func boundAntigravityStartError(spec LaunchSpec, cause error) error {
	if spec.AntigravityConfig == nil {
		return cause
	}
	var ae *APIError
	if errors.As(cause, &ae) {
		return ae
	}
	return invalidAntigravityStart("Antigravity setup could not be confirmed. Check the installed runtime, sign-in and native settings.")
}
