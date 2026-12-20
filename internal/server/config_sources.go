package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/bus"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// newConfigSourceManager builds the federation SourceManager over the real user
// home so the resolvers read the CLI's native config, publishing changes onto
// the SSE bus as config_source_update events.
func newConfigSourceManager(store *config.Store, eventBus *bus.Bus) *configsource.Manager {
	userHome, _ := os.UserHomeDir()
	resolvers := map[string]configsource.Resolver{
		configsource.ProviderAntigravity: configsource.NewAntigravityResolver(userHome, nil),
		configsource.ProviderClaude:      configsource.NewClaudeResolver(userHome),
		configsource.ProviderCodex: configsource.NewCodexResolver(configsource.CodexOptions{
			UserHome: userHome, CodexHome: os.Getenv("CODEX_HOME"),
		}),
	}
	publish := func(u configsource.Update) {
		bid := u.BackendID
		eventBus.Publish("config_source_update", &bid, u)
	}
	return configsource.NewManager(store, resolvers, publish)
}

// configSourceBindingView is the redacted binding + health returned by GET.
type configSourceBindingView struct {
	Revision                string                  `json:"binding_revision,omitempty"`
	ModelOverrideAvailable  bool                    `json:"model_override_available,omitempty"`
	ModelOverrideIDs        []string                `json:"model_override_ids,omitempty"`
	LaunchUnavailableReason string                  `json:"launch_unavailable_reason,omitempty"`
	Effective               *configsource.Effective `json:"effective,omitempty"`
	Report                  *configsource.Report    `json:"report,omitempty"`
	BackendID               string                  `json:"backend_id"`
	Provider                string                  `json:"provider"`
	Mode                    string                  `json:"mode"`
	Root                    string                  `json:"root"`
	Profile                 string                  `json:"profile,omitempty"`
	Claims                  []string                `json:"claims"`
	Overrides               config.SourceOverrides  `json:"overrides,omitempty"`
	Approved                []string                `json:"approved_roots"`
	Health                  string                  `json:"health,omitempty"`
	Stale                   bool                    `json:"stale"`
	Generation              int                     `json:"generation,omitempty"`
}

type configSourcesResponse struct {
	Bindings   []configSourceBindingView `json:"bindings"`
	Candidates []configsource.Candidate  `json:"candidates"`
}

// handleGetConfigSources implements GET /api/config-sources?project=<id>. It
// returns discovery candidates for the federation-capable backends plus the
// active bindings and their display health. It never returns secrets.
func (s *Server) handleGetConfigSources(w http.ResponseWriter, r *http.Request) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	projectID := r.URL.Query().Get("project")
	project, _ := s.readProjectOptional(projectID)

	backends, err := s.readBackendsOrDefault()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "read backends: "+err.Error()))
		return
	}
	sources, err := s.readConfigSources()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "read config sources: "+err.Error()))
		return
	}

	resp := configSourcesResponse{Bindings: []configSourceBindingView{}, Candidates: []configsource.Candidate{}}
	seenProvider := map[string]bool{}
	for backendID, backend := range backends.Backends {
		provider, ok := config.ProviderForBackendType(backend.Type)
		if !ok {
			continue
		}
		if !seenProvider[provider] {
			seenProvider[provider] = true
			if candidates, derr := s.sourceMgr.Discover(r.Context(), provider, project); derr == nil {
				if provider == configsource.ProviderAntigravity {
					for i := range candidates {
						candidates[i].Root = "~/.gemini/antigravity-cli"
					}
				}
				resp.Candidates = append(resp.Candidates, candidates...)
			}
		}
		binding, bound := sources.Sources[backendID]
		if !bound {
			continue
		}
		if binding.Provider == configsource.ProviderAntigravity {
			resp.Bindings = append(resp.Bindings, s.antigravityBindingView(backendID, projectID, binding, backend))
			continue
		}
		health, stale, gen, _ := s.sourceMgr.Status(backendID, projectID)
		resp.Bindings = append(resp.Bindings, configSourceBindingView{
			BackendID: backendID, Provider: binding.Provider, Mode: binding.Mode,
			Root: binding.Root, Profile: binding.Profile, Claims: binding.Claims,
			Overrides: binding.Overrides, Approved: binding.Approved,
			Health: health, Stale: stale, Generation: gen,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

type previewRequest struct {
	BackendID string   `json:"backend_id"`
	Provider  string   `json:"provider"`
	Root      string   `json:"root"` // "auto" | absolute path
	Profile   string   `json:"profile"`
	Mode      string   `json:"mode"`
	Claims    []string `json:"claims"`
	Project   string   `json:"project"`
}

type previewResponse struct {
	PreviewToken string                 `json:"preview_token"`
	ExpiresAt    time.Time              `json:"expires_at"`
	Effective    configsource.Effective `json:"effective"`
	Report       configsource.Report    `json:"report"`
}

// handlePreviewConfigSource implements POST /api/config-sources/preview. It
// resolves read-only and mints a preview token the client echoes back on PUT.
func (s *Server) handlePreviewConfigSource(w http.ResponseWriter, r *http.Request) {
	var req previewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "invalid JSON body"))
		return
	}
	if req.Provider == configsource.ProviderAntigravity {
		resp, ae := s.previewAntigravity(r.Context(), req)
		if ae != nil {
			s.traceAntigravitySourceRefusal("preview", req.BackendID, "", "", ae)
			writeAPIError(w, ae)
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if req.Provider != configsource.ProviderClaude && req.Provider != configsource.ProviderCodex {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "provider must be claude-code or codex"))
		return
	}
	if req.Mode != configsource.ModeLinked && req.Mode != configsource.ModeMirrored {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "mode must be linked or mirrored"))
		return
	}
	// An omitted project previews the provider's user-level source only
	// (TS-03.R22). The persisted binding is backend-global either way: a later
	// launch still resolves against its own actual project.
	var project config.Project
	if req.Project != "" {
		var perr error
		if project, perr = s.configStore.ReadProject(req.Project); perr != nil {
			writeAPIError(w, apiError(runtime.CodeInvalidField, "unknown project: "+req.Project))
			return
		}
	}

	root := req.Root
	if root == "" || root == "auto" {
		candidates, derr := s.sourceMgr.Discover(r.Context(), req.Provider, project)
		if derr != nil || len(candidates) == 0 || candidates[0].Root == "" {
			writeAPIError(w, apiError(runtime.CodeSourceNotFound, "no native configuration found for "+req.Provider))
			return
		}
		root = candidates[0].Root
	}

	binding := configsource.Binding{
		Provider: req.Provider, Mode: req.Mode, Root: root,
		Profile: req.Profile, Claims: req.Claims,
	}
	effective, report, token, expires, err := s.sourceMgr.Preview(r.Context(), binding, req.Project, project)
	if err != nil {
		writeAPIError(w, sourceAPIError(err))
		return
	}
	writeJSON(w, http.StatusOK, previewResponse{
		PreviewToken: token, ExpiresAt: expires, Effective: effective, Report: report,
	})
}

type bindRequest struct {
	PreviewToken string                 `json:"preview_token"`
	Overrides    config.SourceOverrides `json:"overrides"`
	// EnableModelSync opts the bind into FS-09.R47's target-only model import.
	// Existing preview/override/compatibility callers omit it and keep the
	// source-only path byte-for-byte.
	EnableModelSync bool `json:"enable_model_sync"`
}

// bindResponse is the bind body: the redacted binding, plus the non-secret
// model-sync outcome when the caller enabled it (TS-03.R22).
type bindResponse struct {
	configSourceBindingView
	ModelSyncEnabled bool `json:"model_sync_enabled,omitempty"`
	ModelsAdded      int  `json:"models_added,omitempty"`
}

// handleBindConfigSource implements PUT /api/config-sources/{backend_id}. It
// rebuilds the binding from the preview token (never trusting client paths after
// preview), validates it against the backend, persists, and resolves fresh so
// the generation + SSE reflect the new binding.
func (s *Server) handleBindConfigSource(w http.ResponseWriter, r *http.Request) {
	backendID := r.PathValue("backend_id")
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "invalid JSON body"))
		return
	}
	var operation struct {
		Operation *string `json:"operation"`
	}
	if err := json.Unmarshal(raw, &operation); err != nil {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "invalid configuration operation"))
		return
	}
	if operation.Operation != nil {
		view, ae := s.mutateAntigravity(r.Context(), backendID, *operation.Operation, raw)
		if ae != nil {
			s.traceAntigravitySourceRefusal("change_binding", backendID, "", "", ae)
			writeAPIError(w, ae)
			return
		}
		writeJSON(w, http.StatusOK, view)
		return
	}
	var req bindRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "invalid JSON body"))
		return
	}
	view, added, aerr := s.bindConfigSource(r.Context(), backendID, req)
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, bindResponse{
		configSourceBindingView: view,
		ModelSyncEnabled:        req.EnableModelSync,
		ModelsAdded:             added,
	})
}

// bindConfigSource consumes a preview token and persists its binding, returning
// the redacted binding view and how many models an enabled bind imported. It is
// the one bind seam: the PUT route and the item-scoped create's orchestrated
// connection (TS-03.R23) both go through it, so consent, TOCTOU re-checking, and
// persistence ordering cannot drift between them.
//
// Persistence order for an enabled bind is deliberate (TS-07.R17): the merged
// catalog is written first and the source manifest second, so an interruption
// can only leave an *unbound* backend carrying add-only models — never a binding
// that claims a connection the catalog does not reflect. The generation and its
// SSE are installed only after both writes succeed.
func (s *Server) bindConfigSource(ctx context.Context, backendID string, req bindRequest) (configSourceBindingView, int, *runtime.APIError) {
	// Preflight with the strict catalog read: a corrupt durable catalog must reject
	// the bind before the preview token is consumed, rather than substituting seed
	// defaults and spending consent against a catalog strict persistence then
	// refuses (FS-08.R5, TS-07.R17, INV §15).
	backends, aerr := s.readBackendsForWrite()
	if aerr != nil {
		return configSourceBindingView{}, 0, aerr
	}
	backend, ok := backends.Backends[backendID]
	if !ok {
		return configSourceBindingView{}, 0, apiError(runtime.CodeSourceNotFound, "unknown backend: "+backendID)
	}
	// Validate the named backend before spending consent (FS-08.R5).
	provider, supported := config.ProviderForBackendType(backend.Type)
	if !supported {
		return configSourceBindingView{}, 0, apiError(runtime.CodeInvalidField, "backend does not support configuration sources")
	}
	if provider == configsource.ProviderAntigravity {
		return configSourceBindingView{}, 0, apiError(runtime.CodeInvalidField, "choose Connect or set_model_override")
	}
	binding, projectID, project, err := s.sourceMgr.ConsumeBind(ctx, req.PreviewToken, req.Overrides)
	if err != nil {
		return configSourceBindingView{}, 0, sourceAPIError(err)
	}
	if provider != binding.Provider {
		return configSourceBindingView{}, 0, apiError(runtime.CodeInvalidField, "backend does not support this provider")
	}

	added, aerr := s.persistBinding(backendID, binding, req.EnableModelSync)
	if aerr != nil {
		return configSourceBindingView{}, 0, aerr
	}

	// Populate the generation + emit SSE. A resolve failure here does not undo the
	// persisted binding; it surfaces as stale/invalid health the UI can repair.
	_, _, _, _ = s.sourceMgr.ResolveFresh(ctx, backendID, projectID, project)
	health, stale, gen, _ := s.sourceMgr.Status(backendID, projectID)
	return configSourceBindingView{
		BackendID: backendID, Provider: binding.Provider, Mode: binding.Mode,
		Root: binding.Root, Profile: binding.Profile, Claims: binding.Claims,
		Overrides: binding.Overrides, Approved: binding.Approved,
		Health: health, Stale: stale, Generation: gen,
	}, added, nil
}

// persistBinding writes the (optionally model-merged) catalog and the source
// manifest under the shared catalog lock, restoring the catalog preimage when
// the manifest write returns an error. It returns the number of models imported.
func (s *Server) persistBinding(backendID string, binding config.SourceBinding, enableModelSync bool) (int, *runtime.APIError) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()

	added := 0
	var preimage config.BackendsConfig
	backends, aerr := s.readBackendsForWrite()
	if aerr != nil {
		return 0, aerr
	}
	if enableModelSync {
		// Re-read under the lock: the catalog may have changed since the
		// pre-consent check, and the preimage must be an independent document
		// (the merge mutates the target's model map in place).
		preimage, aerr = s.readBackendsForWrite()
		if aerr != nil {
			return 0, aerr
		}
		if _, still := backends.Backends[backendID]; !still {
			return 0, apiError(runtime.CodeSourceNotFound, "unknown backend: "+backendID)
		}
		added = config.ImportConfiguredModels(&backends, backendID)
		if verr := config.ValidateBackendsConfig(&backends); verr != nil {
			return 0, apiError(runtime.CodeSourceInvalid, "imported models are not a valid catalog")
		}
		if werr := s.configStore.WriteBackends(backends); werr != nil {
			return 0, s.internalSourceError("config source: write catalog for enabled bind", werr)
		}
		s.invalidateOnboardingCache()
	}

	sources, serr := s.readConfigSources()
	if serr != nil {
		return 0, s.restoreCatalog(preimage, enableModelSync,
			s.internalSourceError("config source: read manifest for bind", serr))
	}
	sources.Sources[backendID] = binding
	if verr := config.ValidateConfigSources(&sources, backends); verr != nil {
		return 0, s.restoreCatalog(preimage, enableModelSync,
			apiError(runtime.CodeSourceInvalid, "binding is not valid for this backend"))
	}
	if werr := s.configStore.WriteConfigSources(sources); werr != nil {
		return 0, s.restoreCatalog(preimage, enableModelSync,
			s.internalSourceError("config source: write manifest for bind", werr))
	}
	return added, nil
}

// restoreCatalog attempts to undo an enabled bind's catalog write after the
// source manifest failed, so a failed connection does not silently keep the
// autosync flag it turned on. A failed restoration is the accepted add-only
// unbound residue of TS-07.R17, not a second reported failure: the backend stays
// valid, no entry was overwritten, and the stable id makes retry converge.
func (s *Server) restoreCatalog(preimage config.BackendsConfig, attempted bool, cause *runtime.APIError) *runtime.APIError {
	if attempted {
		if err := s.configStore.WriteBackends(preimage); err != nil {
			s.log.Error("config source: catalog restoration failed", "err", err)
		}
		s.invalidateOnboardingCache()
	}
	return cause
}

// handleRefreshConfigSource implements POST /api/config-sources/{backend_id}/refresh.
// It re-resolves synchronously (the same path launch uses) so a manual refresh
// cannot serve stale cache.
func (s *Server) handleRefreshConfigSource(w http.ResponseWriter, r *http.Request) {
	backendID := r.PathValue("backend_id")
	projectID := r.URL.Query().Get("project")
	// An omitted project refreshes the user-level view of a backend-global
	// binding (TS-03.R22); an explicit one keeps the project-aware behavior.
	var project config.Project
	if projectID != "" {
		var perr error
		if project, perr = s.configStore.ReadProject(projectID); perr != nil {
			writeAPIError(w, apiError(runtime.CodeInvalidField, "unknown project: "+projectID))
			return
		}
	}
	effective, _, binding, rerr := s.sourceMgr.ResolveFresh(r.Context(), backendID, projectID, project)
	if rerr != nil {
		ae := sourceAPIError(rerr)
		if binding.Provider == configsource.ProviderAntigravity {
			s.traceAntigravitySourceRefusal("refresh", backendID, "", "", ae)
		}
		writeAPIError(w, ae)
		return
	}
	if binding.Provider == configsource.ProviderAntigravity {
		s.catalogMu.Lock()
		defer s.catalogMu.Unlock()
		sources, err := s.readConfigSources()
		if err != nil {
			writeAPIError(w, s.internalSourceError("config source: refresh binding", err))
			return
		}
		if sources.Sources[backendID].Revision != binding.Revision {
			writeAPIError(w, sourceAPIError(configsource.ErrSourceChanged))
			return
		}
		backends, ae := s.readBackendsForWrite()
		if ae != nil {
			writeAPIError(w, ae)
			return
		}
		view := s.antigravityBindingView(backendID, projectID, binding, backends.Backends[backendID])
		writeJSON(w, http.StatusOK, struct {
			Binding   configSourceBindingView `json:"binding"`
			Effective *configsource.Effective `json:"effective"`
			Report    *configsource.Report    `json:"report,omitempty"`
		}{view, view.Effective, view.Report})
		return
	}
	health, stale, gen, _ := s.sourceMgr.Status(backendID, projectID)
	writeJSON(w, http.StatusOK, struct {
		Binding   configSourceBindingView `json:"binding"`
		Effective configsource.Effective  `json:"effective"`
	}{
		Binding: configSourceBindingView{
			BackendID: backendID, Provider: binding.Provider, Mode: binding.Mode,
			Root: binding.Root, Profile: binding.Profile, Claims: binding.Claims,
			Overrides: binding.Overrides, Approved: binding.Approved,
			Health: health, Stale: stale, Generation: gen,
		},
		Effective: effective,
	})
}

// handleDeleteConfigSource implements DELETE /api/config-sources/{backend_id}.
// detach=false unbinds the source. detach=true (materialize under Chuck
// ownership) is gated: no Claude/Codex asset has a verified launch-injection copy
// path yet, so materialization is not implemented and returns 501 rather than
// silently dropping the copy promise.
func (s *Server) handleDeleteConfigSource(w http.ResponseWriter, r *http.Request) {
	backendID := r.PathValue("backend_id")
	if r.URL.Query().Get("detach") == "true" {
		writeAPIError(w, apiError(runtime.CodeNotImplemented,
			"detached import is not yet available: no verified launch-injection path exists for Claude/Codex setup assets"))
		return
	}
	if aerr := s.unbindConfigSource(backendID); aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unbindConfigSource removes a single binding under the shared catalog lock. An
// unlocked read-modify-write of config-sources.json could lose a concurrent
// bind's committed entry: unlink A reads {A}, another tab binds B and writes
// {A,B}, then unlink writes its stale {} snapshot and drops B (TS-07.R17,
// INV §15). Every manifest mutation — bind, prune, and unlink — takes catalogMu.
func (s *Server) unbindConfigSource(backendID string) *runtime.APIError {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()

	sources, err := s.readConfigSources()
	if err != nil {
		return s.internalSourceError("config source: read manifest for unlink", err)
	}
	binding, ok := sources.Sources[backendID]
	if !ok {
		return apiError(runtime.CodeSourceNotFound, "no configuration source bound to "+backendID)
	}
	delete(sources.Sources, backendID)
	if binding.Provider == configsource.ProviderAntigravity {
		if err := s.sourceMgr.CommitAntigravity([]string{backendID}, false, func() error {
			return s.configStore.WriteConfigSources(sources)
		}); err != nil {
			return s.internalSourceError("config source: write manifest for unlink", err)
		}
		return nil
	}
	if werr := s.configStore.WriteConfigSources(sources); werr != nil {
		return s.internalSourceError("config source: write manifest for unlink", werr)
	}
	s.sourceMgr.ForgetBackend(backendID)
	return nil
}

// readConfigSources reads config-sources.json, treating a missing document as an
// empty (normalized) manifest so callers can amend and write it back.
func (s *Server) readConfigSources() (config.ConfigSources, error) {
	sources, err := s.configStore.ReadConfigSources()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) {
			return config.ConfigSources{Version: 1, Sources: map[string]config.SourceBinding{}}, nil
		}
		return config.ConfigSources{}, err
	}
	if sources.Version == 0 {
		sources.Version = 1
	}
	if sources.Sources == nil {
		sources.Sources = map[string]config.SourceBinding{}
	}
	return sources, nil
}

// pruneIncompatibleConfigSources removes bindings whose backend was deleted or
// retargeted to another provider. A binding has no valid meaning without the
// backend it names; keeping it would block later binds when the manifest is
// validated as a whole.
func (s *Server) pruneIncompatibleConfigSources(backends config.BackendsConfig) error {
	sources, err := s.readConfigSources()
	if err != nil {
		return err
	}

	removed := make([]string, 0)
	var retired []string
	for backendID, binding := range sources.Sources {
		backend, exists := backends.Backends[backendID]
		provider, supported := config.ProviderForBackendType(backend.Type)
		if exists && supported && binding.Provider == provider {
			continue
		}
		delete(sources.Sources, backendID)
		if binding.Provider == configsource.ProviderAntigravity {
			retired = append(retired, backendID)
		} else {
			removed = append(removed, backendID)
		}
	}
	if len(removed)+len(retired) == 0 {
		return nil
	}
	write := func() error { return s.configStore.WriteConfigSources(sources) }
	if err := s.sourceMgr.CommitAntigravity(retired, false, write); err != nil {
		return err
	}
	for _, backendID := range removed {
		s.sourceMgr.ForgetBackend(backendID)
	}
	return nil
}

// readBackendsForWrite reads the catalog for a read-modify-write. Unlike
// readBackendsOrDefault it never substitutes the seeded catalog for an
// unreadable one: an item create or a model merge that fell back to the default
// document would overwrite a hand-broken backends.json with four invented
// backends (INV §7). A missing document is an empty catalog, which is the state
// a first create legitimately amends.
func (s *Server) readBackendsForWrite() (config.BackendsConfig, *runtime.APIError) {
	backends, err := s.configStore.ReadBackends()
	switch {
	case err == nil:
		if backends.Backends == nil {
			backends.Backends = map[string]config.Backend{}
		}
		return backends, nil
	case errors.Is(err, config.ErrNotFound):
		return config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{}}, nil
	case errors.Is(err, config.ErrCorrupt):
		return config.BackendsConfig{}, apiError(runtime.CodeInternal,
			"the backend catalog is unreadable; repair backends.json before changing it")
	default:
		return config.BackendsConfig{}, apiError(runtime.CodeInternal, "read backends: "+err.Error())
	}
}

func (s *Server) readBackendsOrDefault() (config.BackendsConfig, error) {
	backends, err := s.configStore.ReadBackends()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			return config.DefaultBackends(), nil
		}
		return config.BackendsConfig{}, err
	}
	return backends, nil
}

// readProjectOptional resolves a project by id, returning a zero Project when the
// id is empty or unknown (GET tolerates a missing project for user-layer preview).
func (s *Server) readProjectOptional(projectID string) (config.Project, bool) {
	if projectID == "" {
		return config.Project{}, false
	}
	project, err := s.configStore.ReadProject(projectID)
	if err != nil {
		return config.Project{}, false
	}
	return project, true
}

// launchConfigDoc is the redacted, versioned federation launch object frozen into
// sessions.launch_config_json (§2.5). It records the binding, the model Chuck
// requested vs what the source resolved, the source generation + fingerprints, and
// whether the model was left to native resolution. It carries no secret values:
// the effective model/effort/provider are display-safe and fingerprints are only
// path + hash + size.
type launchConfigDoc struct {
	Version              int                        `json:"version"`
	Binding              launchConfigBinding        `json:"binding"`
	RequestedModel       string                     `json:"requested_model"`
	Resolved             launchConfigResolved       `json:"resolved"`
	Generation           string                     `json:"generation"`
	Fingerprints         []configsource.Fingerprint `json:"fingerprints"`
	NativeInherited      bool                       `json:"native_inherited"`
	CurrentModelExplicit bool                       `json:"current_model_explicit,omitempty"`
}

type launchConfigBinding struct {
	BackendID string `json:"backend_id"`
	Provider  string `json:"provider"`
	Profile   string `json:"profile,omitempty"`
	Mode      string `json:"mode"`
}

type launchConfigResolved struct {
	Model    *string `json:"model,omitempty"`
	Effort   *string `json:"effort,omitempty"`
	Provider *string `json:"provider,omitempty"`
}

// federationModel carries a bound source's model-composition decision back to the
// launch composer (§2.3/§2.4). Exactly one of the intents applies per launch:
//   - inherit: the user chose no model and the binding has no override, so the
//     model flag is OMITTED over ACP and the CLI resolves its own native model.
//   - override != nil: the binding carries a Chuck source override, applied
//     when the user chose no explicit model.
//   - neither: an explicit launch model was chosen and wins over the source.
type federationModel struct {
	inherit        bool
	override       *string
	effortOverride *string
	setup          state.SetupChoice
	revision       string
}

// composeFederation resolves a backend's active source binding fresh at launch and
// returns the frozen launch-config JSON plus the source's model-composition
// decision. It returns (nil, nil, nil) when the backend is not federation-capable
// or has no binding (a plain launch). A stale/invalid/unapproved source returns an
// APIError so the launch is blocked, never composed from cache (§2.5).
//
// Model composition (§2.4) layers explicit launch choice / source override above
// native resolution: when neither an explicit model nor an override applies the
// model flag is omitted so the CLI applies its own native config via cwd/home
// pass-through, rather than Chuck forcing its backend default over ACP. The
// resolved high-level model is still recorded as redacted provenance.
func (s *Server) composeFederation(ctx context.Context, backendID string, req launchRequest, backend config.Backend, project config.Project, requestedModelID string) (json.RawMessage, *federationModel, *runtime.APIError) {
	if backend.Type == "antigravity-acp" || req.ConfigSourceRevision != "" {
		return s.composeAntigravityFederation(ctx, backendID, req, backend, project, requestedModelID)
	}
	if s.sourceMgr == nil {
		return nil, nil, nil
	}
	if _, ok := config.ProviderForBackendType(backend.Type); !ok {
		return nil, nil, nil
	}
	eff, rep, binding, err := s.sourceMgr.ResolveFresh(ctx, backendID, req.Project, project)
	if errors.Is(err, configsource.ErrNoBinding) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, sourceAPIError(err)
	}
	if ae := s.preflightSourceSetup(ctx, binding, project); ae != nil {
		return nil, nil, ae
	}
	// Reserved messaging-MCP collision preflight (§2.4): Chuck injects an MCP
	// server with the reserved id messagingMCPName. If the native config already
	// declares that exact id, injecting ours would shadow/duplicate it, so block
	// the launch with 409 source_conflict rather than silently colliding.
	for _, name := range eff.MCPServers {
		if name == messagingMCPName {
			return nil, nil, apiError(runtime.CodeSourceConflict,
				"native configuration already declares the reserved MCP server id "+messagingMCPName)
		}
	}
	// An explicit empty override is a reset to inheritance (config.SourceOverrides):
	// normalize it here, before precedence, so an empty model means native and
	// an empty effort falls through to the catalogue default (FS-08.R37, TS-07.R19).
	modelOverride, effortOverride := nonEmpty(binding.Overrides.Model), nonEmpty(binding.Overrides.Effort)
	inherited := req.Model == "" && modelOverride == nil
	doc := launchConfigDoc{
		Version:         1,
		Binding:         launchConfigBinding{BackendID: backendID, Provider: binding.Provider, Profile: binding.Profile, Mode: binding.Mode},
		RequestedModel:  requestedModelID,
		Resolved:        launchConfigResolved{Model: eff.Model, Effort: eff.Effort, Provider: eff.Provider},
		Generation:      rep.SourceDigest,
		Fingerprints:    rep.Fingerprints,
		NativeInherited: inherited,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, apiError(runtime.CodeInternal, "marshal launch config: "+err.Error())
	}
	fed := &federationModel{inherit: inherited, setup: boundSetup(doc.Binding)}
	if req.Model == "" {
		fed.override = modelOverride
	}
	if req.Effort == "" {
		fed.effortOverride = effortOverride
	}
	return data, fed, nil
}

// preflightSourceSetup refuses a binding the child cannot actually receive
// (FS-08.R37, TS-07.R19). The proven matrix is the provider's personal native
// setup root without a selected profile: a child loads that setup (Claude
// directly, Codex mirrored into its private home), so the resolved provenance
// is realizable. A distinct root or a named profile has no verified setup-only
// delivery route; launching would run another setup than the one recorded.
// The binding itself stays inspectable and repairable.
func (s *Server) preflightSourceSetup(ctx context.Context, binding configsource.Binding, project config.Project) *runtime.APIError {
	if binding.Profile != "" {
		return apiError(runtime.CodeSourceInvalid,
			"the selected profile "+binding.Profile+" cannot be delivered to agents yet; clear the profile or unlink the source")
	}
	candidates, err := s.sourceMgr.Discover(ctx, binding.Provider, project)
	if err != nil || len(candidates) == 0 {
		return apiError(runtime.CodeSourceInvalid, "the personal setup location for this source cannot be determined")
	}
	if samePath(candidates[0].Root, binding.Root) {
		return nil
	}
	return apiError(runtime.CodeSourceInvalid,
		"agents can only use the personal setup at "+candidates[0].Root+"; this source is bound to "+binding.Root)
}

// preflightClaudeChildProfile refuses a bound Claude start whose child
// environment would select another configuration root than the personal root
// the source was resolved and preflighted against (FS-08.R37, TS-07.R19).
// CLAUDE_CONFIG_DIR, or HOME when it is unset, redirects Claude Code's user
// configuration, so an ambient, backend or model value could otherwise run a
// different setup, authentication and session store than the one recorded.
// childEnv is the composed provider environment; an unbound start keeps
// whatever that environment selects.
func (s *Server) preflightClaudeChildProfile(ctx context.Context, backendType string, launchConfig json.RawMessage, childEnv []string) *runtime.APIError {
	if provider, _ := config.ProviderForBackendType(backendType); provider != configsource.ProviderClaude || s.sourceMgr == nil || len(launchConfig) == 0 {
		return nil
	}
	var doc launchConfigDoc
	if err := json.Unmarshal(launchConfig, &doc); err != nil || doc.Binding.Provider != configsource.ProviderClaude {
		return nil
	}
	values := map[string]string{}
	for _, kv := range childEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			values[k] = v
		}
	}
	root := values["CLAUDE_CONFIG_DIR"]
	if root == "" && values["HOME"] != "" {
		root = filepath.Join(values["HOME"], ".claude")
	}
	candidates, err := s.sourceMgr.Discover(ctx, configsource.ProviderClaude, config.Project{})
	if err != nil || len(candidates) == 0 || root == "" {
		return apiError(runtime.CodeSourceInvalid, "the Claude Code setup this agent would use cannot be determined")
	}
	if samePath(root, candidates[0].Root) {
		return nil
	}
	return apiError(runtime.CodeSourceInvalid,
		"this backend's environment points Claude Code at "+root+", but its linked source is "+candidates[0].Root+
			"; remove the CLAUDE_CONFIG_DIR or HOME override, or unlink the source")
}

func samePath(a, b string) bool {
	canon := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	return canon(a) == canon(b)
}

func nonEmpty(v *string) *string {
	if v == nil || *v == "" {
		return nil
	}
	return v
}

// frozenModelInherited reports whether a frozen federation launch object marks the
// model as native-inherited — i.e. launch composition omitted the model over ACP so
// the CLI resolves its own. Resume and same-identity switch honor this so a launch
// that deferred to native config does not silently regain a Chuck default. A
// missing/malformed doc means "not inherited" (send the model normally).
func frozenModelInherited(launchConfig json.RawMessage) bool {
	if len(launchConfig) == 0 {
		return false
	}
	var doc launchConfigDoc
	if err := json.Unmarshal(launchConfig, &doc); err != nil {
		return false
	}
	return doc.NativeInherited && !doc.CurrentModelExplicit
}

// explicitModelConfig preserves source provenance while recording the current choice.
func explicitModelConfig(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, fmt.Errorf("invalid launch configuration")
	}
	doc["current_model_explicit"] = json.RawMessage(`true`)
	return json.Marshal(doc)
}

// internalSourceError logs the underlying storage cause and returns a fixed,
// path-free message, so a permission or I/O failure in the item-create/bind/
// unlink paths never leaks local filesystem paths or OS details to the API
// client (INV §13, TS-03.R3).
func (s *Server) internalSourceError(logMsg string, err error) *runtime.APIError {
	s.log.Error(logMsg, "err", err)
	return apiError(runtime.CodeInternal, "internal error")
}

// sourceAPIError maps a configsource error to the §2.7 API envelope. Resolver
// errors already carry only path + error-class (no secret values or raw source),
// so their message is safe to surface.
func sourceAPIError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, configsource.ErrNoBinding):
		return apiError(runtime.CodeSourceNotFound, "no configuration source bound")
	case errors.Is(err, configsource.ErrSourceChanged):
		return apiError(runtime.CodeSourceChanged, "source changed since preview; re-preview and try again")
	case errors.Is(err, configsource.ErrApprovalRequired):
		return apiError(runtime.CodeApprovalRequired, err.Error())
	case errors.Is(err, configsource.ErrInvalidSource):
		return apiError(runtime.CodeSourceInvalid, err.Error())
	case errors.Is(err, os.ErrNotExist):
		return apiError(runtime.CodeSourceNotFound, "configuration source not found")
	default:
		return apiError(runtime.CodeInternal, "config source error")
	}
}
