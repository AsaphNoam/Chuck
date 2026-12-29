package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"slices"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

func (s *Server) antigravityBindingView(id, projectID string, binding config.SourceBinding, backend config.Backend) configSourceBindingView {
	effective, report, health, stale, generation := s.sourceMgr.AntigravityDisplay(id, projectID, binding.Revision)
	view := configSourceBindingView{
		BackendID: id, Provider: binding.Provider, Mode: binding.Mode, Claims: binding.Claims,
		Root: "~/.gemini/antigravity-cli", Approved: []string{}, Revision: binding.Revision,
		Health: health, Stale: stale, Generation: generation, Overrides: binding.Overrides,
	}
	view.ModelOverrideIDs = s.antigravityOverrideIDs(backend)
	view.ModelOverrideAvailable = len(view.ModelOverrideIDs) != 0
	if s.antigravityConfigEvidence == nil {
		view.LaunchUnavailableReason = "Connected Antigravity chats require signed-in runtime verification. Unlink to use ordinary chat."
	}
	if effective.Antigravity != nil {
		view.Effective, view.Report = &effective, publicAntigravityReport(&report)
	}
	return view
}

func publicAntigravityReport(rep *configsource.Report) *configsource.Report {
	out := *rep
	out.ApprovedRoots = []string{}
	return &out
}

func (s *Server) traceAntigravitySourceRefusal(operation, backendID, agentID, generation string, refusal *runtime.APIError) {
	logAntigravitySourceRefusal(s.log, operation, backendID, agentID, generation, refusal)
}

func logAntigravitySourceRefusal(log *slog.Logger, operation, backendID, agentID, generation string, refusal *runtime.APIError) {
	if refusal != nil {
		log.Warn("Antigravity configuration refused", "operation", operation,
			"backend_id", boundedLogID(backendID), "agent_id", boundedLogID(agentID),
			"generation", boundedLogID(generation), "reason", refusal.Code)
	}
}

// sourceTarget is always called under catalogMu. The identity is scoped to
// the lifetime of a saved catalog item, independent of any source binding.
func (s *Server) sourceTarget(id string, backends config.BackendsConfig, sources config.ConfigSources) (configsource.AntigravityTarget, *runtime.APIError) {
	if backend, ok := backends.Backends[id]; !ok || backend.Type != "antigravity-acp" {
		return configsource.AntigravityTarget{}, apiError(runtime.CodeApprovalRequired, "Select a saved Antigravity backend and preview again.")
	}
	return configsource.AntigravityTarget{BackendID: id, Incarnation: s.catalogItemIncarnation(id), Revision: sources.Sources[id].Revision}, nil
}

// catalogItemIncarnation is called under catalogMu with an existing saved ID.
func (s *Server) catalogItemIncarnation(id string) string {
	if s.sourceCatalogItems == nil {
		s.sourceCatalogItems = map[string]string{}
	}
	if s.sourceCatalogItems[id] == "" {
		s.sourceCatalogItems[id] = rand.Text()
	}
	return s.sourceCatalogItems[id]
}

func (s *Server) currentSourceTarget(id string) (configsource.AntigravityTarget, *runtime.APIError) {
	backends, ae := s.readBackendsForWrite()
	if ae != nil {
		return configsource.AntigravityTarget{}, ae
	}
	sources, err := s.readConfigSources()
	if err != nil {
		return configsource.AntigravityTarget{}, s.internalSourceError("config source: read preview target", err)
	}
	return s.sourceTarget(id, backends, sources)
}

func (s *Server) previewAntigravity(ctx context.Context, req previewRequest) (previewResponse, *runtime.APIError) {
	if req.Mode != configsource.ModeLinked || req.Profile != "" || (req.Root != "" && req.Root != "auto") ||
		(len(req.Claims) != 0 && !slices.Equal(req.Claims, []string{"setup"})) {
		return previewResponse{}, apiError(runtime.CodeSourceInvalid, "Choose the standard personal Linked configuration.")
	}
	s.catalogMu.Lock()
	target, ae := s.currentSourceTarget(req.BackendID)
	s.catalogMu.Unlock()
	if ae != nil {
		return previewResponse{}, ae
	}
	project, ok := s.readProjectOptional(req.Project)
	if req.Project != "" && !ok {
		return previewResponse{}, apiError(runtime.CodeInvalidField, "Choose an existing project.")
	}
	if req.Project != "" && project.Archived {
		return previewResponse{}, apiError(runtime.CodeApprovalRequired, "Choose an active project.")
	}
	candidates, err := s.sourceMgr.Discover(ctx, configsource.ProviderAntigravity, config.Project{})
	if err != nil || len(candidates) == 0 {
		return previewResponse{}, apiError(runtime.CodeSourceInvalid, "The personal Antigravity setup location is unavailable.")
	}
	binding := config.SourceBinding{Provider: configsource.ProviderAntigravity, Mode: configsource.ModeLinked, Root: candidates[0].Root, Claims: []string{"setup"}}
	eff, rep, err := s.sourceMgr.InspectAntigravity(ctx, binding, project)
	if err != nil {
		return previewResponse{}, sourceAPIError(err)
	}
	release, ae := s.claimAntigravityConsentProject(req.Project)
	if ae != nil {
		return previewResponse{}, ae
	}
	defer release()
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	current, ae := s.currentSourceTarget(req.BackendID)
	if ae != nil {
		return previewResponse{}, ae
	}
	if current != target {
		return previewResponse{}, apiError(runtime.CodeApprovalRequired, "The backend or binding changed. Preview again.")
	}
	if req.Project != "" {
		current, ok := s.readProjectOptional(req.Project)
		if !ok || !configsource.SameAntigravityProjectScope(current, project) {
			return previewResponse{}, sourceAPIError(configsource.ErrSourceChanged)
		}
	}
	if ctx.Err() != nil {
		return previewResponse{}, apiError(runtime.CodeConflict, "Preview was canceled.")
	}
	token, expires, err := s.sourceMgr.IssueAntigravityConsent(target, binding, req.Project, rep)
	if err != nil {
		return previewResponse{}, sourceAPIError(err)
	}
	return previewResponse{PreviewToken: token, ExpiresAt: expires, Effective: eff, Report: *publicAntigravityReport(&rep)}, nil
}

func (s *Server) claimAntigravityConsentProject(project string) (func(), *runtime.APIError) {
	if project == "" {
		return func() {}, nil
	}
	if ae := s.acquireProjectStart(project); ae != nil {
		return nil, sourceAPIError(configsource.ErrSourceChanged)
	}
	s.configMu.Lock()
	return func() {
		s.configMu.Unlock()
		s.releaseProjectStart(project)
	}, nil
}

func (s *Server) commitAntigravityProjectScope(project string, write func() error) error {
	if s.sourceMgr == nil {
		return write()
	}
	return s.sourceMgr.CommitProjectScope(project, write)
}

func (s *Server) mutateAntigravity(ctx context.Context, id, operation string, raw json.RawMessage) (configSourceBindingView, *runtime.APIError) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return configSourceBindingView{}, apiError(runtime.CodeInvalidField, "Invalid source operation.")
	}
	var token, revision string
	var model *string
	switch operation {
	case "connect":
		if len(fields) != 2 || json.Unmarshal(fields["preview_token"], &token) != nil || token == "" {
			return configSourceBindingView{}, apiError(runtime.CodeInvalidField, "Connect requires only the preview token.")
		}
	case "set_model_override":
		if len(fields) != 3 || json.Unmarshal(fields["binding_revision"], &revision) != nil || revision == "" ||
			json.Unmarshal(fields["model"], &model) != nil || (model != nil && *model == "") ||
			(model == nil && !bytes.Equal(bytes.TrimSpace(fields["model"]), []byte("null"))) {
			return configSourceBindingView{}, apiError(runtime.CodeInvalidField, "Provide the binding revision and a provider model ID or null.")
		}
	default:
		return configSourceBindingView{}, apiError(runtime.CodeInvalidField, "Unknown source operation.")
	}
	binding, backend, ae := s.commitAntigravityOperation(ctx, id, token, revision, model)
	if ae != nil {
		return configSourceBindingView{}, ae
	}
	// Keep the committed authority if first resolution fails. A concurrent
	// edit owns its own refresh and response.
	s.sourceMgr.ResolveAntigravityRevision(context.WithoutCancel(ctx), id, binding.Revision)
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	current, ae := s.currentSourceTarget(id)
	if ae != nil {
		return configSourceBindingView{}, ae
	}
	if current.Revision != binding.Revision {
		return configSourceBindingView{}, apiError(runtime.CodeApprovalRequired, "The binding changed. Reload the current setup.")
	}
	return s.antigravityBindingView(id, "", binding, backend), nil
}

func (s *Server) commitAntigravityOperation(ctx context.Context, id, token, revision string, model *string) (config.SourceBinding, config.Backend, *runtime.APIError) {
	if token != "" {
		release, ae := s.claimAntigravityConsentProject(s.sourceMgr.AntigravityConsentProject(token))
		if ae != nil {
			return config.SourceBinding{}, config.Backend{}, ae
		}
		defer release()
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	backends, ae := s.readBackendsForWrite()
	if ae != nil {
		return config.SourceBinding{}, config.Backend{}, ae
	}
	sources, err := s.readConfigSources()
	if err != nil {
		return config.SourceBinding{}, config.Backend{}, s.internalSourceError("config source: read Antigravity binding", err)
	}
	target, ae := s.sourceTarget(id, backends, sources)
	if ae != nil {
		return config.SourceBinding{}, config.Backend{}, ae
	}
	binding := sources.Sources[id]
	backend := backends.Backends[id]
	if token != "" {
		proposed, err := s.sourceMgr.RecheckAntigravityConsent(ctx, target, token)
		if err != nil {
			return config.SourceBinding{}, config.Backend{}, sourceAPIError(err)
		}
		proposed.Approval, proposed.Overrides = rand.Text(), binding.Overrides
		binding = proposed
	} else {
		if binding.Revision != revision {
			return config.SourceBinding{}, config.Backend{}, apiError(runtime.CodeApprovalRequired, "The binding changed. Reload it before applying an override.")
		}
		if model != nil && !s.antigravityOverrideQualified(backend, *model) {
			return config.SourceBinding{}, config.Backend{}, apiError(runtime.CodeSourceInvalid, "This model has no qualified Antigravity override route.")
		}
		binding.Overrides.Model = model
	}
	binding.Revision = rand.Text()
	sources.Sources[id] = binding
	if config.ValidateConfigSources(&sources, backends) != nil {
		return config.SourceBinding{}, config.Backend{}, apiError(runtime.CodeSourceInvalid, "The source binding is invalid.")
	}
	err = s.sourceMgr.CommitAntigravity([]string{id}, true, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.configStore.WriteConfigSources(sources)
	})
	if err != nil {
		return config.SourceBinding{}, config.Backend{}, s.internalSourceError("config source: write Antigravity binding", err)
	}
	if token != "" {
		s.sourceMgr.DiscardAntigravityConsent(token)
	}
	return binding, backend, nil
}
