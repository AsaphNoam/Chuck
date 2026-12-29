package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/credcheck"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// providerRuntime is one backend/model's next-start provider metadata
// (TS-03.R52). Version and CheckedAt appear only for a fresh observation of the
// same executable; an available path with no version is unverified, not
// incompatible.
type providerRuntime struct {
	Source    string `json:"source"`
	State     string `json:"state"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

// providerObservation is a version a Refresh provider accepted for one
// executable identity.
type providerObservation struct {
	identity    string
	version     string
	checkedAt   time.Time
	catalog     string
	credentials credcheck.CredResult
}

// providerObservationTTL bounds how long a GET reuses an observation (TS-04.R72).
const providerObservationTTL = 60 * time.Second

// providerRefreshSlots caps concurrent refreshes process-wide, with no waiting
// queue (TS-03.R53).
var providerRefreshSlots = make(chan struct{}, 2)

func providerObsKey(backendID, modelID string) string { return backendID + "\x00" + modelID }

// executableIdentity names the selection and the file it reaches, so an
// observation is never reused after a symlink retarget or in-place update.
func executableIdentity(sel providerexec.Selection) string {
	id := sel.Source + "\x00" + sel.Path
	if target, err := filepath.EvalSymlinks(sel.Path); err == nil {
		id += "\x00" + target
		if info, err := os.Stat(target); err == nil {
			id += fmt.Sprintf("\x00%d\x00%d", info.Size(), info.ModTime().UnixNano())
		}
	}
	return id
}

func (s *Server) discardProviderObservations() {
	s.providerObsMu.Lock()
	s.providerObs = nil
	s.providerObsMu.Unlock()
}

func (s *Server) publishProviderObservation(backendID, modelID string, obs providerObservation) {
	s.providerObsMu.Lock()
	if s.providerObs == nil {
		s.providerObs = map[string]providerObservation{}
	}
	for key := range s.providerObs {
		if strings.HasPrefix(key, backendID+"\x00") {
			delete(s.providerObs, key)
		}
	}
	s.providerObs[providerObsKey(backendID, modelID)] = obs
	s.providerObsMu.Unlock()
}

// providerRuntimeFor projects one selection, attaching a fresh matching
// observation. It only resolves and stats: no provider command runs.
func (s *Server) providerRuntimeFor(backendID, modelID string, sel providerexec.Selection) providerRuntime {
	out := providerRuntime{Source: sel.Source, State: sel.State, Path: sel.Path, Problem: sel.Problem}
	if !sel.Available() {
		return out
	}
	s.providerObsMu.Lock()
	obs, ok := s.providerObs[providerObsKey(backendID, modelID)]
	s.providerObsMu.Unlock()
	if ok && time.Since(obs.checkedAt) <= providerObservationTTL && obs.identity == executableIdentity(sel) {
		out.Version = obs.version
		out.CheckedAt = obs.checkedAt.UTC().Format(time.RFC3339)
	}
	return out
}

func supportsProviderRefresh(backendType string) bool {
	_, managed := providerexec.ForBackendType(backendType)
	_, direct := providerexec.AdapterForBackendType(backendType)
	return managed || direct
}

// providerRuntimes is the GET/PUT projection for every checkable
// backend/model. Empty maps are {} (INV §11).
func (s *Server) providerRuntimes(b config.BackendsConfig) map[string]map[string]providerRuntime {
	out := map[string]map[string]providerRuntime{}
	for backendID, be := range b.Backends {
		if !supportsProviderRefresh(be.Type) {
			continue
		}
		models := map[string]providerRuntime{}
		for modelID, model := range be.Models {
			sel, _ := providerexec.ForBackend(be, model)
			models[modelID] = s.providerRuntimeFor(backendID, modelID, sel)
		}
		out[backendID] = models
	}
	return out
}

type refreshCatalogResult struct {
	Status     string `json:"status"` // added | unchanged | disabled | unavailable
	AddedCount int    `json:"added_count"`
}

type refreshProviderResponse struct {
	Runtime     *providerRuntime      `json:"runtime,omitempty"`
	Credentials *credcheck.CredResult `json:"credentials,omitempty"`
	Catalog     *refreshCatalogResult `json:"catalog,omitempty"`
	Backend     *config.Backend       `json:"backend,omitempty"`
	CheckError  *runtime.APIError     `json:"check_error,omitempty"`
}

// handleRefreshProvider implements POST /api/backends/{id}/refresh-provider
// (FS-09.R72, TS-03.R53): recheck one saved backend/model's selected provider,
// its readiness and, when autosync is on, the add-only local model import.
// Provider execution happens outside the catalog lock; under it the original
// catalog is revalidated before anything is written or published.
func (s *Server) handleRefreshProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ModelID   string          `json:"model_id"`
		CheckOnly bool            `json:"check_only"`
		Backend   *config.Backend `json:"backend"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "request body too large or unreadable"))
		return
	}
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid provider check request"))
			return
		}
	}
	if (req.CheckOnly && req.Backend != nil) || (req.Backend == nil && len(raw) > 4<<10) {
		writeAPIError(w, apiError(runtime.CodeValidation, "check_only and backend are mutually exclusive; checks are limited to 4 KiB"))
		return
	}

	backendID := r.PathValue("id")
	current, err := s.configStore.ReadBackends()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			current = config.DefaultBackends()
		} else {
			writeAPIError(w, apiError(runtime.CodeInternal, "internal error"))
			return
		}
	}
	be, ok := current.Backends[backendID]
	if !ok {
		writeAPIError(w, apiError(runtime.CodeNotFound, "unknown backend: "+backendID))
		return
	}
	if !supportsProviderRefresh(be.Type) {
		writeAPIError(w, apiError(runtime.CodeValidation, "this backend type does not support provider refresh"))
		return
	}
	var committed *config.Backend
	if req.Backend != nil {
		s.catalogMu.Lock()
		latest, readErr := s.configStore.ReadBackends()
		if readErr != nil || backendCatalogETag(latest) != r.Header.Get("If-Match") {
			s.catalogMu.Unlock()
			writeAPIError(w, apiError(runtime.CodeBackendCatalogChanged, "backend catalog changed; reload before saving"))
			return
		}
		current = latest
		latest.Backends = maps.Clone(latest.Backends)
		for targetID, target := range latest.Backends {
			target.Models = maps.Clone(target.Models)
			latest.Backends[targetID] = target
		}
		be, ok = latest.Backends[backendID]
		if !ok {
			s.catalogMu.Unlock()
			writeAPIError(w, apiError(runtime.CodeNotFound, "backend was removed"))
			return
		}
		if req.Backend.Type != be.Type || req.Backend.Default != be.Default {
			s.catalogMu.Unlock()
			writeAPIError(w, apiError(runtime.CodeValidation, "item save cannot change backend type or default"))
			return
		}
		latest.Backends[backendID] = *req.Backend
		if validation := config.ValidateBackendsConfig(&latest); validation != nil {
			s.catalogMu.Unlock()
			writeValidationError(w, validation)
			return
		}
		if fieldErr := config.BackendNameError("backend.name", req.Backend.Name); fieldErr != nil {
			s.catalogMu.Unlock()
			writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{*fieldErr}})
			return
		}
		writeErr := s.configStore.WriteBackends(latest)
		if writeErr == nil {
			if pruneErr := s.pruneIncompatibleConfigSources(latest); pruneErr != nil {
				writeErr = pruneErr
				if restoreErr := s.configStore.WriteBackends(current); restoreErr != nil {
					s.log.Error("backends: item restore", "err", restoreErr)
				}
			}
		}
		s.catalogMu.Unlock()
		if writeErr != nil {
			if durable, readErr := s.configStore.ReadBackends(); readErr == nil && backendCatalogETag(durable) != backendCatalogETag(current) {
				saved := durable.Backends[backendID]
				s.logProviderCheckFailure(backendID, "", saved.DefaultModel, true, runtime.CodeInternal)
				s.invalidateOnboardingCache()
				w.Header().Set("ETag", backendCatalogETag(durable))
				writeJSON(w, http.StatusOK, refreshProviderResponse{Backend: &saved, CheckError: apiError(runtime.CodeInternal, "backend settings changed but the save could not finish; reload before checking")})
				return
			}
			writeAPIError(w, apiError(runtime.CodeInternal, "could not save backend"))
			return
		}
		s.invalidateOnboardingCache()
		current, be = latest, latest.Backends[backendID]
		committed = &be
		req.ModelID = be.DefaultModel
	}
	var checkedRuntime *providerRuntime
	var checkedCredentials *credcheck.CredResult
	failCheck := func(code, message string) {
		s.logProviderCheckFailure(backendID, req.ModelID, be.DefaultModel, committed != nil, code)
		if committed == nil {
			writeAPIError(w, apiError(code, message))
			return
		}
		responseETag := backendCatalogETag(current)
		if latest, readErr := s.configStore.ReadBackends(); readErr == nil {
			responseETag = backendCatalogETag(latest)
		}
		w.Header().Set("ETag", responseETag)
		writeJSON(w, http.StatusOK, refreshProviderResponse{Backend: committed, CheckError: apiError(code, message), Runtime: checkedRuntime, Credentials: checkedCredentials})
	}
	modelID := req.ModelID
	if modelID == "" {
		modelID = be.DefaultModel
	}
	model, ok := be.Models[modelID]
	if !ok {
		writeAPIError(w, apiError(runtime.CodeNotFound, "unknown model: "+modelID))
		return
	}
	original := backendCatalogETag(current)
	if committed == nil && r.Header.Get("If-Match") != original {
		writeAPIError(w, apiError(runtime.CodeBackendCatalogChanged, "backend catalog changed; reload it before refreshing"))
		return
	}
	claim := providerObsKey(backendID, modelID)
	s.providerObsMu.Lock()
	if s.providerChecks == nil {
		s.providerChecks = map[string]bool{}
	}
	if s.providerChecks[claim] {
		s.providerObsMu.Unlock()
		failCheck(runtime.CodeProviderCheckBusy, "this provider is already checking; retry in a moment")
		return
	}
	s.providerChecks[claim] = true
	s.providerObsMu.Unlock()
	defer func() { s.providerObsMu.Lock(); delete(s.providerChecks, claim); s.providerObsMu.Unlock() }()
	select {
	case providerRefreshSlots <- struct{}{}:
		defer func() { <-providerRefreshSlots }()
	default:
		failCheck(runtime.CodeProviderCheckBusy, "provider checks are already running; retry in a moment")
		return
	}

	// Bounded checks, outside the lock, sharing readiness's deadline.
	ctx, cancel := context.WithTimeout(r.Context(), credcheck.DefaultTimeout)
	defer cancel()
	sel, _ := providerexec.ForBackend(be, model)
	env := composeEnv(os.Environ(), be.Env, model.Env)
	obs := providerObservation{identity: executableIdentity(sel), checkedAt: time.Now()}
	importAntigravity := sel.Provider.ID == "antigravity" && !req.CheckOnly && committed == nil
	var importIdentity, incarnation string
	if importAntigravity {
		s.catalogMu.Lock()
		latest, err := s.configStore.ReadBackends()
		if err == nil && backendCatalogETag(latest) == original {
			incarnation = s.catalogItemIncarnation(backendID)
		}
		s.catalogMu.Unlock()
		if incarnation == "" {
			failCheck(runtime.CodeBackendCatalogChanged, "backend catalog changed; reload before importing")
			return
		}
	}
	if importAntigravity && sel.Available() {
		importIdentity = sel.AntigravityExecutionIdentity()
		if importIdentity == "" {
			failCheck(runtime.CodeBackendCatalogChanged, "Antigravity changed or could not be verified; reload before importing")
			return
		}
	}
	if sel.Available() {
		obs.version = providerexec.ProbeSelectedVersion(ctx, sel, env)
	}
	antigravity := sel.Provider.ID == "antigravity"
	var credentials credcheck.CredResult
	if antigravity {
		credentials = credcheck.AntigravityStatus(ctx, sel, env)
	} else {
		credentials = s.credCheck(ctx, be, model, credcheck.MergeEnv(be.Env, model.Env))
	}
	var modelIDs []string
	var modelsAvailable bool
	if importAntigravity && sel.Available() && credentials.Detail != "not_logged_in" {
		var format, outcome string
		modelIDs, format, outcome = providerexec.AntigravityModels(ctx, sel, env)
		modelsAvailable = outcome == "listed" && ctx.Err() == nil
		if ctx.Err() != nil {
			outcome = "interrupted"
		}
		level := slog.LevelInfo
		if !modelsAvailable {
			level = slog.LevelWarn
		}
		s.log.Log(r.Context(), level, "Antigravity model listing", "operation", "refresh-provider", "request_id", rand.Text(), "backend", backendID,
			"model", modelID, "format", format, "count", len(modelIDs), "outcome", outcome)
	}
	observedRuntime := s.providerRuntimeFor(backendID, modelID, sel)
	observedRuntime.Version, observedRuntime.CheckedAt = obs.version, obs.checkedAt.UTC().Format(time.RFC3339)
	checkedRuntime, checkedCredentials = &observedRuntime, &credentials

	s.catalogMu.Lock()
	latest, err := s.configStore.ReadBackends()
	if !importAntigravity && (errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt)) {
		latest, err = config.DefaultBackends(), nil
	}
	latestSelection, _ := providerexec.ForBackend(latest.Backends[backendID], latest.Backends[backendID].Models[modelID])
	if err != nil || backendCatalogETag(latest) != original || executableIdentity(latestSelection) != obs.identity ||
		(importAntigravity && s.sourceCatalogItems[backendID] != incarnation) ||
		(importIdentity != "" && importIdentity != latestSelection.AntigravityExecutionIdentity()) {
		s.catalogMu.Unlock()
		failCheck(runtime.CodeBackendCatalogChanged, "backend catalog changed during the check; reload and retry")
		return
	}
	catalog := refreshCatalogResult{Status: "disabled"}
	enabled, available, added := false, false, 0
	if importAntigravity {
		enabled, available = true, modelsAvailable
		if modelsAvailable && ctx.Err() == nil {
			added = config.ImportAntigravityModels(&be, model, modelIDs)
			latest.Backends[backendID] = be
		} else {
			available = false
		}
	} else if !antigravity && !req.CheckOnly {
		enabled, available, added = config.RefreshBackendModels(&latest, backendID)
	}
	switch {
	case !enabled:
	case !available:
		catalog.Status = "unavailable"
	case added == 0:
		catalog.Status = "unchanged"
	default:
		if importAntigravity {
			// Validation may normalize legacy fields. Publish only the merge.
			candidate := latest
			candidate.Backends = maps.Clone(latest.Backends)
			for id, entry := range candidate.Backends {
				entry.Models = maps.Clone(entry.Models)
				candidate.Backends[id] = entry
			}
			if config.ValidateBackendsConfig(&candidate) != nil {
				s.catalogMu.Unlock()
				failCheck(runtime.CodeInternal, "provider checked; imported models could not be saved to this catalog")
				return
			}
		}
		if err := s.configStore.WriteBackends(latest); err != nil {
			s.catalogMu.Unlock()
			s.log.Error("backends: refresh import", "err", err)
			failCheck(runtime.CodeInternal, "provider checked; model import failed")
			return
		}
		catalog = refreshCatalogResult{Status: "added", AddedCount: added}
	}
	if added > 0 {
		s.invalidateOnboardingCache() // a catalog write: also discards observations
	} else {
		s.onboardingCacheMu.Lock()
		s.onboardingCache = nil // readiness was rechecked
		s.onboardingCacheMu.Unlock()
	}
	etag := backendCatalogETag(latest)
	obs.catalog, obs.credentials = etag, credentials
	s.publishProviderObservation(backendID, modelID, obs)
	s.catalogMu.Unlock()

	w.Header().Set("ETag", etag)
	projected := s.providerRuntimeFor(backendID, modelID, sel)
	writeJSON(w, http.StatusOK, refreshProviderResponse{
		Runtime:     &projected,
		Credentials: &credentials,
		Catalog:     &catalog,
		Backend:     committed,
	})
}

func (s *Server) providerReady(backendID string, catalog config.BackendsConfig, selection providerexec.Selection) bool {
	target := catalog.Backends[backendID]
	s.providerObsMu.Lock()
	defer s.providerObsMu.Unlock()
	observation, exists := s.providerObs[providerObsKey(backendID, target.DefaultModel)]
	return exists && selection.Available() && observation.catalog == backendCatalogETag(catalog) && observation.identity == executableIdentity(selection) && time.Since(observation.checkedAt) <= providerObservationTTL && observation.credentials.Status == "ok"
}

func (s *Server) promoteFirstChatBackend(backendID, etag string) error {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	catalog, err := s.configStore.ReadBackends()
	if err != nil {
		return err
	}
	if backendCatalogETag(catalog) != etag {
		return nil
	}
	target, exists := catalog.Backends[backendID]
	if !exists || target.Default {
		return nil
	}
	seeded := config.DefaultBackends()
	for currentID, backend := range catalog.Backends {
		if backend.Default && !seeded.Backends[currentID].Default {
			return nil
		}
	}
	for currentID, backend := range catalog.Backends {
		backend.Default = currentID == backendID
		catalog.Backends[currentID] = backend
	}
	if err := s.configStore.WriteBackends(catalog); err != nil {
		return err
	}
	s.invalidateOnboardingCache()
	return nil
}

// logProviderCheckFailure records one bounded decision for a provider check
// that was refused or only partly finished, including a committed save whose
// HTTP 200 carries check_error (INV §22). It logs identities and the typed
// code only, never backend settings or credentials.
func (s *Server) logProviderCheckFailure(backendID, modelID, defaultModel string, saved bool, code string) {
	if modelID == "" {
		modelID = defaultModel
	}
	operation := "check"
	if saved {
		operation = "save_and_check"
	}
	s.log.Warn("provider check: not completed", "backend", backendID, "model", modelID, "operation", operation, "reason", code)
}
