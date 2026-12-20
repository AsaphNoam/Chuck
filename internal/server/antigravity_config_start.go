package server

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Production initializes no qualifier. A signed-in FS-09.A66 receipt must
// qualify the exact Launch/Resume route and its child discovery footprint.
// The disposable ACP fixtures supply a qualifier directly.
type antigravityConfigEvidence struct {
	modelDelivery func(config.Backend, string) bool
	qualify       func(antigravityConfigInput) (antigravityConfigRoute, bool)
}

type antigravityConfigInput struct {
	Path           string
	Args           []string
	Env            []string
	Cwd            string
	Operation      string
	PersonalRoot   string
	TrustedProject bool
}

type antigravityConfigRoute struct {
	// Keys are native settings labels and values are the available provider
	// IDs for this exact route. Presence of two IDs is ambiguous.
	Labels map[string][]string
}

func (s *Server) antigravityOverrideQualified(backend config.Backend, id string) bool {
	evidence := s.antigravityConfigEvidence
	return evidence != nil && evidence.modelDelivery != nil && evidence.modelDelivery(backend, id)
}

func (s *Server) antigravityOverrideIDs(backend config.Backend) []string {
	var ids []string
	for _, model := range backend.Models {
		if s.antigravityOverrideQualified(backend, model.Model) {
			ids = append(ids, model.Model)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func staleAntigravityBinding() *runtime.APIError {
	return apiError(runtime.CodeApprovalRequired, "Connected configuration changed. Reload the current setup and retry.")
}

func scopeAntigravityProject(project config.Project, cwd string) config.Project {
	// Add directories grant no reader authority. The actual --add-dir
	// flags are checked by the selected operation's child qualifier.
	return config.Project{Cwd: cwd, FollowUpToken: project.FollowUpToken}
}

func (s *Server) composeAntigravityFederation(ctx context.Context, backendID string, req launchRequest, backend config.Backend, project config.Project, modelKey string) (_ json.RawMessage, _ *federationModel, refusal *runtime.APIError) {
	defer func() { s.traceAntigravitySourceRefusal("resolve_for_start", backendID, "", "", refusal) }()
	if backend.Type != "antigravity-acp" {
		return nil, nil, staleAntigravityBinding()
	}
	if s.sourceMgr == nil {
		if req.ConfigSourceRevision != "" {
			return nil, nil, staleAntigravityBinding()
		}
		return nil, nil, nil
	}
	s.catalogMu.Lock()
	sources, err := s.readConfigSources()
	s.catalogMu.Unlock()
	if err != nil {
		return nil, nil, s.internalSourceError("config source: read Antigravity start", err)
	}
	binding, bound := sources.Sources[backendID]
	if req.ConfigSourceRevision != "" && (!bound || binding.Revision != req.ConfigSourceRevision) {
		return nil, nil, staleAntigravityBinding()
	}
	if !bound {
		return nil, nil, nil
	}
	if binding.Provider != configsource.ProviderAntigravity {
		return nil, nil, staleAntigravityBinding()
	}
	if s.antigravityConfigEvidence == nil {
		return nil, nil, apiError(runtime.CodeSourceInvalid, "Connected Antigravity startup needs signed-in runtime verification. Unlink to use ordinary chat.")
	}
	eff, report, owner, err := s.sourceMgr.ResolveAntigravityStart(ctx, backendID, req.Project, scopeAntigravityProject(project, project.Cwd), binding.Revision)
	if errors.Is(err, configsource.ErrNoBinding) || (err == nil && owner.Revision != binding.Revision) {
		return nil, nil, staleAntigravityBinding()
	}
	if err != nil {
		return nil, nil, sourceAPIError(err)
	}
	if eff.Antigravity.ReservedMCP {
		return nil, nil, apiError(runtime.CodeSourceConflict, "Native configuration declares Chuck's reserved messaging server.")
	}
	override := nonEmpty(binding.Overrides.Model)
	inherited := req.Model == "" && override == nil
	b := launchConfigBinding{BackendID: backendID, Provider: binding.Provider, Mode: binding.Mode}
	raw, err := json.Marshal(launchConfigDoc{Version: 1, Binding: b, RequestedModel: modelKey, NativeInherited: inherited})
	if err != nil {
		return nil, nil, apiError(runtime.CodeInternal, "Could not encode source provenance.")
	}
	_, digest, _ := report.AntigravitySetup()
	fed := &federationModel{inherit: inherited, setup: boundSetup(b), revision: binding.Revision}
	fed.setup.Antigravity = &state.AntigravitySetup{Approval: binding.Approval, Digest: digest}
	if req.Model == "" {
		fed.override = override
	}
	return raw, fed, nil
}

func (s *Server) preflightAntigravityConfig(ctx context.Context, spec *runtime.LaunchSpec, revision string, backend config.Backend, cutover *func(context.Context) error) (refusal *runtime.APIError) {
	if s.sourceMgr == nil || spec.BackendType != "antigravity-acp" {
		return nil
	}
	contract := spec.ExecutionContract
	if contract == nil || contract.Setup.Provider != configsource.ProviderAntigravity {
		return nil
	}
	defer func() {
		s.traceAntigravitySourceRefusal("start_preflight", spec.Agent.Backend, spec.Agent.AgentID, spec.Generation, refusal)
	}()
	setup := contract.Setup.Antigravity
	evidence := s.antigravityConfigEvidence
	if spec.Agent.Interface != "chat" || spec.Fork != nil || spec.EditStaged {
		return apiError(runtime.CodeSourceInvalid, "Connected Antigravity startup is available only for verified chat Launch and Resume.")
	}
	if evidence == nil || evidence.qualify == nil {
		return apiError(runtime.CodeSourceInvalid, "Connected Antigravity startup needs signed-in runtime verification. Unlink to use ordinary chat.")
	}
	if setup == nil || setup.Approval == "" || setup.Digest == "" {
		return apiError(runtime.CodeApprovalRequired, "The recorded setup cannot be verified. Resume with latest setup.")
	}
	operation := "launch"
	if spec.LastSessionID != "" {
		operation = "resume"
	}
	if spec.ModelID != "" && !s.antigravityOverrideQualified(backend, spec.ModelID) {
		return apiError(runtime.CodeSourceInvalid, "The selected Antigravity model has no qualified delivery route.")
	}
	p := &runtime.AntigravityConfigStart{Lock: s.lockAntigravityStartAuthority}
	expected := spec.ModelID
	if expected == "" {
		expected = setup.ConfirmedModel
	}
	claimedRevision := revision
	initialized := false
	p.Validate = func(ctx context.Context, cmd *exec.Cmd) error {
		observed, model, ae := s.claimAntigravityChild(ctx, *spec, setup, claimedRevision, operation, expected, cmd, evidence, backend)
		if ae != nil {
			return ae
		}
		if initialized && p.ExpectedModel != model {
			return staleAntigravityBinding()
		}
		if !initialized {
			claimedRevision, p.ExpectedModel, initialized = observed, model, true
		}
		return ctx.Err()
	}
	spec.AntigravityConfig = p
	cmd, err := s.registry.Chat().PreflightAntigravityConfig(ctx, *spec)
	if err != nil {
		var ae *runtime.APIError
		if errors.As(err, &ae) {
			return ae
		}
		return apiError(runtime.CodeSourceInvalid, "Antigravity startup could not be verified.")
	}
	if cutover != nil {
		*cutover = func(ctx context.Context) error { return p.CheckClaimed(ctx, cmd) }
	}
	return nil
}

func (s *Server) lockAntigravityStartAuthority() func() {
	// First-chat completion also takes configMu before catalogMu.
	s.configMu.Lock()
	s.catalogMu.Lock()
	return func() { s.catalogMu.Unlock(); s.configMu.Unlock() }
}

func (s *Server) claimAntigravityChild(ctx context.Context, spec runtime.LaunchSpec, setup *state.AntigravitySetup, revision, operation, expected string, cmd *exec.Cmd, evidence *antigravityConfigEvidence, backend config.Backend) (string, string, *runtime.APIError) {
	sources, err := s.readConfigSources()
	if err != nil {
		return "", "", s.internalSourceError("config source: read start authority", err)
	}
	binding := sources.Sources[spec.Agent.Backend]
	if binding.Provider != configsource.ProviderAntigravity || binding.Approval != setup.Approval {
		return "", "", apiError(runtime.CodeApprovalRequired, "Source approval changed. Resume with latest setup or preview and reconnect.")
	}
	if revision != "" && binding.Revision != revision {
		return "", "", staleAntigravityBinding()
	}
	backends, ae := s.readBackendsForWrite()
	if ae != nil {
		return "", "", ae
	}
	if !reflect.DeepEqual(backends.Backends[spec.Agent.Backend], backend) {
		return "", "", staleAntigravityBinding()
	}
	project, err := s.configStore.ReadProject(spec.Agent.Project)
	if err != nil || project.Archived {
		return "", "", apiError(runtime.CodeApprovalRequired, "The project scope is no longer available.")
	}
	cwd, err := filepath.EvalSymlinks(cmd.Dir)
	if err != nil || cwd != cmd.Dir || cwd != spec.Cwd || cmd.Path != spec.ProviderExecutable {
		return "", "", apiError(runtime.CodeSourceInvalid, "The startup path or executable cannot be verified.")
	}
	eff, rep, err := s.sourceMgr.InspectAntigravity(ctx, binding, scopeAntigravityProject(project, cwd))
	if err != nil {
		return "", "", sourceAPIError(err)
	}
	home, digest, label := rep.AntigravitySetup()
	if digest != setup.Digest {
		return "", "", apiError(runtime.CodeApprovalRequired, "Native setup changed. Resume with latest setup or reload your Launch selection.")
	}
	if eff.Antigravity.ReservedMCP {
		return "", "", apiError(runtime.CodeSourceConflict, "Native configuration declares Chuck's reserved messaging server.")
	}
	if childEnvValue(cmd.Env, "HOME") != home {
		return "", "", apiError(runtime.CodeSourceInvalid, "Antigravity would use a different personal setup. Check backend and model environment settings.")
	}
	route, qualified := evidence.qualify(antigravityConfigInput{
		Path: cmd.Path, Args: cmd.Args[1:], Env: cmd.Env, Cwd: cwd, Operation: operation,
		PersonalRoot: binding.Root, TrustedProject: eff.Antigravity.ProjectStatus == "trusted",
	})
	if !qualified {
		return "", "", apiError(runtime.CodeSourceInvalid, "The Antigravity process inputs have no verified native setup route.")
	}
	if spec.ModelID == "" && label != "" {
		ids := route.Labels[label]
		if len(ids) != 1 || ids[0] == "" || (expected != "" && ids[0] != expected) {
			return "", "", apiError(runtime.CodeSourceInvalid, "The configured native model is unavailable or ambiguous. Check Antigravity settings or choose a catalog model.")
		}
		expected = ids[0]
	}
	return binding.Revision, expected, nil
}

func childEnvValue(env []string, key string) string {
	var found string
	for _, item := range env {
		if k, value, ok := strings.Cut(item, "="); ok && k == key {
			found = value
		}
	}
	return found
}
