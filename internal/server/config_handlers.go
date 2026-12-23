package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/credcheck"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// validationFailedBody is the §5.6 error envelope for 400 validation failures.
type validationFailedBody struct {
	Error  string              `json:"error"`
	Errors []config.FieldError `json:"errors"`
}

func writeValidationError(w http.ResponseWriter, ve *config.ValidationErrors) {
	writeJSON(w, http.StatusBadRequest, validationFailedBody{
		Error:  "validation_failed",
		Errors: ve.Errors,
	})
}

// inUseBody is the §5.1/§5.2 409 in-use envelope.
type inUseBody struct {
	Error   string   `json:"error"`
	Message string   `json:"message"`
	Agents  []string `json:"agents"`
	Hint    string   `json:"hint"`
}

// runningAgentsForRole returns agent IDs of running agents that reference the given role.
func (s *Server) runningAgentsForRole(role string) ([]string, error) {
	return s.runningAgentsMatching(func(a state.Agent) bool { return a.Role == role })
}

// runningAgentsForProject returns agent IDs of running agents that reference the given project.
func (s *Server) runningAgentsForProject(project string) ([]string, error) {
	return s.runningAgentsMatching(func(a state.Agent) bool { return a.Project == project })
}

func (s *Server) runningAgentsMatching(match func(state.Agent) bool) ([]string, error) {
	running, err := s.stateStore.ListRunning()
	if err != nil {
		return nil, err
	}
	if len(running) == 0 {
		return nil, nil
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]state.Agent, len(agents))
	for _, a := range agents {
		byID[a.AgentID] = a
	}
	var ids []string
	for _, r := range running {
		if a, ok := byID[r.AgentID]; ok && match(a) {
			ids = append(ids, r.AgentID)
		}
	}
	return ids, nil
}

// ---- Role request/response bodies ----

type roleCreateBody struct {
	ChuckAware      *bool  `json:"chuck_aware"`
	RoleID          string `json:"role"`
	Title           string `json:"title"`
	SystemPrompt    string `json:"system_prompt"`
	SkipPermissions *bool  `json:"skip_permissions"`
}

func (b roleCreateBody) toRole() config.Role {
	return config.Role{
		ChuckAware:      b.ChuckAware,
		Title:           b.Title,
		SystemPrompt:    b.SystemPrompt,
		SkipPermissions: b.SkipPermissions,
	}
}

type rolePutBody struct {
	ChuckAware      *bool   `json:"chuck_aware"`
	RoleID          *string `json:"role"` // optional; must match path if present
	Title           string  `json:"title"`
	SystemPrompt    string  `json:"system_prompt"`
	SkipPermissions *bool   `json:"skip_permissions"`
}

func (b rolePutBody) toRole() config.Role {
	return config.Role{
		ChuckAware:      b.ChuckAware,
		Title:           b.Title,
		SystemPrompt:    b.SystemPrompt,
		SkipPermissions: b.SkipPermissions,
	}
}

type roleResponse struct {
	ChuckAware      *bool  `json:"chuck_aware,omitempty"`
	RoleID          string `json:"role"`
	Title           string `json:"title"`
	SystemPrompt    string `json:"system_prompt"`
	SkipPermissions *bool  `json:"skip_permissions"`
}

func toRoleResponse(id string, r config.Role) roleResponse {
	return roleResponse{
		ChuckAware:      r.ChuckAware,
		RoleID:          id,
		Title:           r.Title,
		SystemPrompt:    r.SystemPrompt,
		SkipPermissions: r.SkipPermissions,
	}
}

// handlePostRole implements POST /api/roles (§5.1).
func (s *Server) handlePostRole(w http.ResponseWriter, r *http.Request) {
	var body roleCreateBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}
	role := body.toRole()
	if ve := config.ValidateRole(body.RoleID, role, true); ve != nil {
		writeValidationError(w, ve)
		return
	}
	// 409 if already exists.
	if _, err := s.configStore.ReadRole(body.RoleID); err == nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "already_exists",
			"message": fmt.Sprintf("role '%s' exists", body.RoleID),
		})
		return
	}
	if err := s.configStore.WriteRole(body.RoleID, role); err != nil {
		s.log.Error("roles: write", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	writeJSON(w, http.StatusCreated, toRoleResponse(body.RoleID, role))
}

// handlePutRole implements PUT /api/roles/{role} (§5.1).
func (s *Server) handlePutRole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("role")
	if !config.ValidSlug(id) {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "role", Code: "invalid_slug", Message: "must match ^[a-z0-9][a-z0-9-]{0,62}$"},
		}})
		return
	}
	var body rolePutBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}
	if body.RoleID != nil && *body.RoleID != id {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "role", Code: "mismatch", Message: "role in body must match path"},
		}})
		return
	}
	role := body.toRole()
	if ve := config.ValidateRole(id, role, false); ve != nil {
		writeValidationError(w, ve)
		return
	}
	// 404 if absent.
	if _, err := s.configStore.ReadRole(id); err != nil {
		if errors.Is(err, config.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		s.log.Error("roles: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	if err := s.configStore.WriteRole(id, role); err != nil {
		s.log.Error("roles: write", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	writeJSON(w, http.StatusOK, toRoleResponse(id, role))
}

// handleDeleteRole implements DELETE /api/roles/{role} (§5.1).
func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("role")
	if !config.ValidSlug(id) {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "role", Code: "invalid_slug", Message: "must match ^[a-z0-9][a-z0-9-]{0,62}$"},
		}})
		return
	}
	force := r.URL.Query().Get("force") == "true"
	// 404 if absent.
	if _, err := s.configStore.ReadRole(id); err != nil {
		if errors.Is(err, config.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		s.log.Error("roles: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	if !force {
		agents, err := s.runningAgentsForRole(id)
		if err != nil {
			s.log.Error("roles: in-use check", "err", err)
			writeAPIError(w, apiError("internal", "internal error"))
			return
		}
		if len(agents) > 0 {
			writeJSON(w, http.StatusConflict, inUseBody{
				Error:   "in_use",
				Message: fmt.Sprintf("role '%s' is used by %d running agent(s)", id, len(agents)),
				Agents:  agents,
				Hint:    "retry with ?force=true to delete the definition; running agents are unaffected",
			})
			return
		}
	}
	if err := s.configStore.DeleteRole(id); err != nil {
		s.log.Error("roles: delete", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Project request/response bodies ----

type projectCreateBody struct {
	ProjectID     string   `json:"project"`
	Title         string   `json:"title"`
	Color         [3]int   `json:"color"`
	Cwd           string   `json:"cwd"`
	AddDirs       []string `json:"add_dirs"`
	ContextPrompt string   `json:"context_prompt"`
	Archived      bool     `json:"archived"`
	BaseBranch    string   `json:"base_branch"`
	SetupCommand  string   `json:"setup_command"`
	// RequireCwd refuses a folder that is not an existing absolute directory before anything is
	// created, instead of R7's non-blocking warning. The first-chat form sets it (FS-04.R64).
	RequireCwd bool `json:"require_cwd"`
}

func (b projectCreateBody) toProject() config.Project {
	// Color is stored verbatim (zeros preserved — a user may intentionally want
	// black); the UI sends [128,128,128] explicitly when it wants the default.
	color := b.Color
	addDirs := b.AddDirs
	if addDirs == nil {
		addDirs = []string{}
	}
	return config.Project{
		Title:         b.Title,
		Color:         color,
		Cwd:           b.Cwd,
		AddDirs:       addDirs,
		ContextPrompt: b.ContextPrompt,
		Archived:      b.Archived,
		BaseBranch:    strings.TrimSpace(b.BaseBranch),
		SetupCommand:  strings.TrimSpace(b.SetupCommand),
	}
}

type projectPutBody struct {
	ProjectID     *string  `json:"project"` // optional; must match path if present
	Title         string   `json:"title"`
	Color         [3]int   `json:"color"`
	Cwd           string   `json:"cwd"`
	AddDirs       []string `json:"add_dirs"`
	ContextPrompt string   `json:"context_prompt"`
	Archived      bool     `json:"archived"`
	BaseBranch    string   `json:"base_branch"`
	SetupCommand  string   `json:"setup_command"`
}

func (b projectPutBody) toProject() config.Project {
	addDirs := b.AddDirs
	if addDirs == nil {
		addDirs = []string{}
	}
	return config.Project{
		Title:         b.Title,
		Color:         b.Color,
		Cwd:           b.Cwd,
		AddDirs:       addDirs,
		ContextPrompt: b.ContextPrompt,
		Archived:      b.Archived,
		BaseBranch:    strings.TrimSpace(b.BaseBranch),
		SetupCommand:  strings.TrimSpace(b.SetupCommand),
	}
}

type projectResponse struct {
	ProjectID     string   `json:"project"`
	Title         string   `json:"title"`
	Color         [3]int   `json:"color"`
	Cwd           string   `json:"cwd"`
	AddDirs       []string `json:"add_dirs"`
	ContextPrompt string   `json:"context_prompt"`
	// ResourceDir is the server-computed, read-only absolute path to the project's
	// Chuck-owned shared-resources directory (TS-03.R12). It is derived from the
	// immutable id, never stored in projects/{id}.json, and ignores any client value.
	ResourceDir string              `json:"resource_dir"`
	Warnings    []config.FieldError `json:"warnings,omitempty"`
	Archived    bool                `json:"archived"`
	// BaseBranch and SetupCommand round-trip like every other project field
	// (FS-04.R45); both are always present so the form reads "" rather than
	// undefined for a legacy file that never had them.
	BaseBranch   string `json:"base_branch"`
	SetupCommand string `json:"setup_command"`
	// Worktree and RepoBacked are the read-only dashboard enrichment (TS-12.R6).
	// Both are computed without a Git subprocess on the list path: ownership
	// comes from the database, repo-backedness from a memoized probe. Worktree is
	// absent for a project that owns no checkout.
	Worktree   *worktreeSummary `json:"worktree,omitempty"`
	RepoBacked bool             `json:"repo_backed"`
}

// worktreeSummary is the cheap per-project ownership projection: enough for the
// dashboard to show a branch and offer deletion, nothing that costs a
// subprocess (TS-12.R6).
type worktreeSummary struct {
	Owned  bool   `json:"owned"`
	Branch string `json:"branch"`
}

func (s *Server) toProjectResponse(id string, p config.Project, warnings []config.FieldError) projectResponse {
	addDirs := p.AddDirs
	if addDirs == nil {
		addDirs = []string{}
	}
	return projectResponse{
		ProjectID:     id,
		Title:         p.Title,
		Color:         p.Color,
		Cwd:           p.Cwd,
		AddDirs:       addDirs,
		ContextPrompt: p.ContextPrompt,
		ResourceDir:   s.projectResourceDir(id),
		Warnings:      warnings,
		Archived:      p.Archived,
		BaseBranch:    p.BaseBranch,
		SetupCommand:  p.SetupCommand,
	}
}

// handlePostProject implements POST /api/projects (§5.2).
func (s *Server) handlePostProject(w http.ResponseWriter, r *http.Request) {
	var body projectCreateBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}
	proj := body.toProject()
	// Project ids are normally server-derived from the title (FS-04.R31): the UI
	// no longer asks the user for one. An explicitly supplied id is still honored
	// and validated below. A derived id needs no slug check (it is well-formed by
	// construction) but the title is still required for it to be meaningful.
	id := body.ProjectID
	checkSlug := true
	if id == "" {
		// No id supplied: derive one from the title. The derived id is well-formed
		// by construction, so skip the slug check — an empty title still fails the
		// title-required check below with a clear message (not a cryptic slug error).
		id = config.GenerateProjectID(proj.Title, time.Now())
		checkSlug = false
	}
	ve, warnings := config.ValidateProject(id, proj, checkSlug)
	if ve == nil && body.RequireCwd && !config.UsableProjectFolder(proj.Cwd) {
		ve = &config.ValidationErrors{Errors: []config.FieldError{{Field: "cwd", Code: "cwd_unusable", Message: "Choose an existing folder by its full path, such as ~/Projects/my-app."}}}
	}
	if ve != nil {
		writeValidationError(w, ve)
		return
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	// 409 if already exists.
	if _, err := s.configStore.ReadProject(id); err == nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "already_exists",
			"message": fmt.Sprintf("project '%s' exists", id),
		})
		return
	}
	// Ensure the shared-resources directory before writing the definition so a
	// resource-creation failure leaves no new project behind (FS-11.R6).
	if _, err := s.configStore.EnsureProjectResources(id); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "project", Code: "resource_dir_unavailable", Message: "cannot create project resources: " + err.Error()},
		}})
		return
	}
	if err := s.configStore.WriteProject(id, proj); err != nil {
		s.log.Error("projects: write", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	s.invalidateProjectRepoBacked(proj.Cwd)
	writeJSON(w, http.StatusCreated, s.enrichProjectResponse(r.Context(), s.toProjectResponse(id, proj, warnings), nil))
}

// handlePutProject implements PUT /api/projects/{p} (§5.2).
func (s *Server) handlePutProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("project")
	if !config.ValidSlug(id) {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "project", Code: "invalid_slug", Message: "must match ^[a-z0-9][a-z0-9-]{0,62}$"},
		}})
		return
	}
	var body projectPutBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}
	if body.ProjectID != nil && *body.ProjectID != id {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "project", Code: "mismatch", Message: "project in body must match path"},
		}})
		return
	}
	proj := body.toProject()
	ve, warnings := config.ValidateProject(id, proj, false)
	if ve != nil {
		writeValidationError(w, ve)
		return
	}
	// configMu orders this read-modify-write with a follow-up token mint, so an
	// edit cannot drop a token minted meanwhile (TS-16.R1).
	s.configMu.Lock()
	defer s.configMu.Unlock()
	// 404 if absent.
	existing, err := s.configStore.ReadProject(id)
	if err != nil {
		if errors.Is(err, config.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		s.log.Error("projects: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	// Archive/restore is a lifecycle transition with stop/compensation semantics;
	// ordinary project edits must not bypass it.
	proj.Archived = existing.Archived
	proj.FollowUpToken = existing.FollowUpToken
	write := func() error { return s.configStore.WriteProject(id, proj) }
	if !configsource.SameAntigravityProjectScope(existing, proj) {
		save := write
		write = func() error { return s.commitAntigravityProjectScope(id, save) }
	}
	if err := write(); err != nil {
		s.log.Error("projects: write", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	s.invalidateProjectRepoBacked(existing.Cwd)
	s.invalidateProjectRepoBacked(proj.Cwd)
	writeJSON(w, http.StatusOK, s.enrichProjectResponse(r.Context(), s.toProjectResponse(id, proj, warnings), nil))
}

// handleDeleteProject implements DELETE /api/projects/{p} (§5.2).
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("project")
	if !config.ValidSlug(id) {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "project", Code: "invalid_slug", Message: "must match ^[a-z0-9][a-z0-9-]{0,62}$"},
		}})
		return
	}
	force := r.URL.Query().Get("force") == "true"
	// delete_checkout is honored only for a Chuck-owned checkout and is
	// never defaulted on (FS-19.R8, TS-03.R33).
	deleteCheckout := r.URL.Query().Get("delete_checkout") == "true"
	var expectedDirty *bool
	if r.URL.Query().Get("dirty_known") == "true" {
		dirty := r.URL.Query().Get("dirty") == "true"
		expectedDirty = &dirty
	}
	// 404 if absent.
	if _, err := s.configStore.ReadProject(id); err != nil {
		if errors.Is(err, config.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		s.log.Error("projects: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	checkRunning := func() bool {
		agents, err := s.runningAgentsForProject(id)
		if err != nil {
			s.log.Error("projects: in-use check", "err", err)
			writeAPIError(w, apiError("internal", "internal error"))
			return false
		}
		if len(agents) > 0 {
			hint := "retry with ?force=true to delete the definition; running agents are unaffected"
			if deleteCheckout {
				hint = "stop the running agents before deleting their checkout"
			}
			writeJSON(w, http.StatusConflict, inUseBody{
				Error:   "in_use",
				Message: fmt.Sprintf("project '%s' is used by %d running agent(s)", id, len(agents)),
				Agents:  agents,
				Hint:    hint,
			})
			return false
		}
		return true
	}
	if (!force || deleteCheckout) && !checkRunning() {
		return
	}
	// Keep the project definition stable while a launch is in progress.
	if ae := s.beginProjectArchive(r.Context(), id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	defer s.endProjectArchive(id)
	if (!force || deleteCheckout) && !checkRunning() {
		return
	}
	if deleteCheckout {
		// The checkout goes before the definition: the reverse order would leave an
		// owned checkout whose project no longer exists, which nothing can reclaim.
		if _, err := s.deleteOwnedCheckout(r.Context(), id, expectedDirty); err != nil {
			s.log.Error("worktree: delete checkout on project delete", "project", id, "err", err)
			writeAPIError(w, apiError(runtime.CodeInternal, "delete checkout: "+err.Error()))
			return
		}
	}
	s.configMu.Lock()
	err := s.commitAntigravityProjectScope(id, func() error { return s.configStore.DeleteProject(id) })
	s.configMu.Unlock()
	if err != nil {
		s.log.Error("projects: delete", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Backends PUT handler ----

// backendsResponse is the §5.3 200 body: normalized doc + cred results, plus
// the read-only adapter launch support (TS-03.R47). BackendSupport lives on the
// response wrapper only, so it is never persisted, validated or hashed into
// the catalog ETag; a client echoing it on PUT is ignored by the decoder.
type backendsResponse struct {
	config.BackendsConfig
	Credentials        map[string]credcheck.CredResult             `json:"credentials,omitempty"`
	CodexRuntime       config.CodexRuntime                         `json:"codex_runtime"`
	BackendSupport     map[string]map[string]backend.LaunchSupport `json:"backend_support"`
	TerminalOperations map[string]terminalOperations               `json:"terminal_operations,omitempty"`
	// TerminalSelections is the same verdict per item, catalog model and
	// driver, so a control reflects the exact selection it would submit.
	TerminalSelections map[string]map[string]map[string]terminalOperations `json:"terminal_selections,omitempty"`
	// ProviderRuntimes is read-only next-start metadata (TS-03.R52); like
	// BackendSupport it is never persisted or hashed into the ETag.
	ProviderRuntimes map[string]map[string]providerRuntime `json:"provider_runtimes"`
}

// newBackendsResponse is the one builder for every GET (normal and fallback)
// and successful PUT backends body, so the support projection cannot drift.
func (s *Server) newBackendsResponse(b config.BackendsConfig, credentials map[string]credcheck.CredResult) backendsResponse {
	support := make(map[string]map[string]backend.LaunchSupport, len(backend.Types()))
	operations := make(map[string]terminalOperations)
	selections := make(map[string]map[string]map[string]terminalOperations)
	for _, typ := range backend.Types() {
		byInterface := make(map[string]backend.LaunchSupport, len(backend.Interfaces))
		for _, agentInterface := range backend.Interfaces {
			byInterface[agentInterface] = backend.Support(typ, agentInterface)
		}
		support[typ] = byInterface
	}
	for id, item := range b.Backends {
		if item.Type == "antigravity-acp" {
			operations[id] = s.antigravityTerminalOperations(id, item.DefaultModel, "")
			byModel := map[string]map[string]terminalOperations{}
			for model := range item.Models {
				byModel[model] = map[string]terminalOperations{}
				for _, driver := range []string{"xterm", "tmux", "iterm2"} {
					byModel[model][driver] = s.antigravityTerminalOperations(id, model, driver)
				}
			}
			selections[id] = byModel
		}
	}
	return backendsResponse{
		BackendsConfig:     b,
		Credentials:        credentials,
		CodexRuntime:       config.CurrentCodexRuntime(),
		BackendSupport:     support,
		TerminalOperations: operations,
		TerminalSelections: selections,
		ProviderRuntimes:   s.providerRuntimes(b),
	}
}

// handlePutBackends implements PUT /api/backends (§5.3).
func (s *Server) handlePutBackends(w http.ResponseWriter, r *http.Request) {
	var body config.BackendsConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}

	// Validate + auto-promote defaults (mutates body in place for normalized form).
	ve := config.ValidateBackendsConfig(&body)
	ids := make([]string, 0, len(body.Backends))
	for id := range body.Backends {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if fe := config.BackendNameError("backends."+id+".name", body.Backends[id].Name); fe != nil {
			if ve == nil {
				ve = &config.ValidationErrors{}
			}
			ve.Errors = append(ve.Errors, *fe)
		}
	}
	if ve != nil {
		writeValidationError(w, ve)
		return
	}

	// Serialize against item creates and source-bind catalog merges. A complete
	// replacement must also match the catalog snapshot the editor loaded: the
	// ETag check rejects a stale draft instead of erasing an item another tab
	// committed after that snapshot (TS-07.R18, INV §15).
	s.catalogMu.Lock()
	// Capture the durable catalog first: the new catalog is written before the
	// source manifest is pruned, so a failed prune must be compensated to avoid
	// returning an error while durable state holds the changed backend beside an
	// incompatible binding (TS-07.R15, INV §15). A preimage is only meaningful
	// when the current catalog was readable; an unreadable/absent one has no
	// consistent state to restore.
	preimage, preErr := s.configStore.ReadBackends()
	current := preimage
	if errors.Is(preErr, config.ErrNotFound) || errors.Is(preErr, config.ErrCorrupt) {
		current = config.DefaultBackends()
	} else if preErr != nil {
		s.catalogMu.Unlock()
		s.log.Error("backends: read before save", "err", preErr)
		writeAPIError(w, apiError(runtime.CodeInternal, "internal error"))
		return
	}
	if r.Header.Get("If-Match") != backendCatalogETag(current) {
		s.catalogMu.Unlock()
		writeAPIError(w, apiError(runtime.CodeBackendCatalogChanged,
			"backend catalog changed; reload it before saving"))
		return
	}
	body.RetainAntigravitySelections(current)
	err := s.configStore.WriteBackends(body)
	if err == nil {
		restoreProved := false
		// A whole-catalog save can remove a backend or change its provider type.
		// Drop any now-meaningless source binding before it can poison a future
		// bind through whole-manifest validation.
		if perr := s.pruneIncompatibleConfigSources(body); perr != nil {
			err = perr
			if preErr == nil {
				if rerr := s.configStore.WriteBackends(preimage); rerr != nil {
					s.log.Error("backends: catalog restoration after failed prune", "err", rerr)
				} else {
					restoreProved = true
				}
			}
		}
		if !restoreProved {
			for id := range s.sourceCatalogItems {
				before, existed := preimage.Backends[id]
				after, exists := body.Backends[id]
				if !existed || !exists || before.Type != after.Type {
					delete(s.sourceCatalogItems, id)
				}
			}
		}
	}
	s.catalogMu.Unlock()
	if err != nil {
		s.log.Error("backends: save", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}

	s.invalidateOnboardingCache()

	// Run cred checks for the default model of each backend (best-effort, bounded).
	credentials := make(map[string]credcheck.CredResult, len(body.Backends))
	for id, bk := range body.Backends {
		model, ok := bk.Models[bk.DefaultModel]
		if !ok {
			credentials[id] = credcheck.CredResult{Status: "skipped", Detail: "no_default_model"}
			continue
		}
		merged := credcheck.MergeEnv(bk.Env, model.Env)
		credentials[id] = s.credCheck(context.Background(), bk, model, merged)
	}

	w.Header().Set("ETag", backendCatalogETag(body))
	writeJSON(w, http.StatusOK, s.newBackendsResponse(body, credentials))
}

// ---- Config GET/PUT handlers + onboarding gate ----

// onboardingStep is the per-step status in the GET /api/config onboarding block.
type onboardingStep struct {
	Done   bool   `json:"done"`
	Detail string `json:"detail,omitempty"`
}

// onboardingBlock is the computed onboarding status returned by GET /api/config.
type onboardingBlock struct {
	Satisfied          bool     `json:"satisfied"`
	FirstChat          bool     `json:"first_chat,omitempty"`
	LaunchableProjects []string `json:"launchable_projects"`
	Steps              struct {
		Backend onboardingStep `json:"backend"`
		Project onboardingStep `json:"project"`
		Role    onboardingStep `json:"role"`
	} `json:"steps"`
}

// configResponse is the GET /api/config body (config fields + onboarding block).
type configResponse struct {
	config.Config
	Onboarding            onboardingBlock `json:"onboarding"`
	AppearanceSkinWarning string          `json:"appearance_skin_warning,omitempty"`
}

// computeOnboarding computes the min-viable-config onboarding status.
// The backend cred-check result is cached for ~60s per §3.6.
func (s *Server) computeOnboarding(ctx context.Context) onboardingBlock {
	ob := onboardingBlock{LaunchableProjects: []string{}}
	cfg, _ := s.configStore.ReadConfig()
	ob.FirstChat = cfg.FirstChatEligible && !cfg.OnboardingComplete

	// Role step: ≥1 role exists.
	roles, err := s.configStore.ListRoles()
	if err == nil && len(roles) > 0 {
		ob.Steps.Role = onboardingStep{Done: true, Detail: fmt.Sprintf("%d roles", len(roles))}
	} else {
		ob.Steps.Role = onboardingStep{Done: false, Detail: "no roles defined"}
	}

	// Project step: ≥1 active project exists. Archived projects remain durable
	// preferences, but cannot satisfy a setup that has no eligible launch target.
	projects, err := s.configStore.ListProjects()
	activeProjects := 0
	for projectID, project := range projects {
		if !project.Archived {
			activeProjects++
			if ob.FirstChat && s.firstChatProjectLaunchable(ctx, projectID, project) {
				ob.LaunchableProjects = append(ob.LaunchableProjects, projectID)
			}
		}
	}
	if err == nil && activeProjects > 0 {
		ob.Steps.Project = onboardingStep{Done: true, Detail: fmt.Sprintf("%d active projects", activeProjects)}
	} else {
		ob.Steps.Project = onboardingStep{Done: false, Detail: "no active projects defined"}
	}

	// Backend step: backends.json parses, version==2, default backend + model with ok creds.
	if ob.FirstChat {
		sort.Strings(ob.LaunchableProjects)
		ob.Steps.Backend = onboardingStep{Detail: "checking providers"}
		if catalog, readErr := s.configStore.ReadBackends(); readErr == nil {
			for backendID, target := range catalog.Backends {
				model, exists := target.Models[target.DefaultModel]
				if !exists {
					continue
				}
				selection, supported := providerexec.ForBackend(target, model)
				if supported && s.providerReady(backendID, catalog, selection) {
					ob.Steps.Backend = onboardingStep{Done: true, Detail: backendID + " ready"}
					break
				}
			}
		}
		ob.Steps.Project.Done = len(ob.LaunchableProjects) > 0
		if !ob.Steps.Project.Done {
			ob.Steps.Project.Detail = "choose an existing project folder"
		}
	} else {
		ob.Steps.Backend = s.computeBackendStep(ctx)
	}

	ob.Satisfied = ob.Steps.Backend.Done && ob.Steps.Project.Done && ob.Steps.Role.Done
	return ob
}

// defaultProjectUsable reports whether cfg's stored default names an active
// project, and during an incomplete first-chat setup one that setup could
// launch. Callers hold configMu so the answer and the write see one state.
func (s *Server) defaultProjectUsable(ctx context.Context, cfg config.Config) bool {
	if cfg.DefaultProject == "" {
		return false
	}
	project, err := s.configStore.ReadProject(cfg.DefaultProject)
	if err != nil || project.Archived {
		return false
	}
	return !(cfg.FirstChatEligible && !cfg.OnboardingComplete) || s.firstChatProjectLaunchable(ctx, cfg.DefaultProject, project)
}

func (s *Server) firstChatProjectLaunchable(ctx context.Context, projectID string, project config.Project) bool {
	cwd, err := config.ExpandTilde(project.Cwd)
	if err != nil || project.Archived {
		return false
	}
	s.lifecycleMu.Lock()
	removing := s.removingCheckouts[canonicalCheckoutPath(cwd)]
	s.lifecycleMu.Unlock()
	if removing {
		return false
	}
	owned, exists, err := s.readOwnedWorktree(projectID)
	if err != nil {
		return false
	}
	ownsPath := exists && sameCheckoutPath(owned.CheckoutPath, cwd)
	if !isExistingDir(cwd) {
		// A lost owned checkout is launchable when the start path would rebuild
		// it (FS-19.R7); this check is read-only and recreates nothing.
		if _, err := os.Lstat(cwd); !ownsPath || !os.IsNotExist(err) {
			return false
		}
		leaf, err := s.configStore.WorktreePath(projectID)
		return err == nil && sameCheckoutPath(leaf, cwd) && s.ownedCheckoutRecreatable(ctx, projectID, owned) == nil
	}
	if ownsPath {
		return s.configStore.ValidateOwnedWorktreePath(projectID, cwd) == nil && s.verifyOwnedCheckoutRepo(ctx, projectID, owned) == nil
	}
	return true
}

// backfillOnboardingCompletion records onboarding_complete once for a home that
// was used before the wizard gate depended on that flag alone (FS-04.R67).
// Durable evidence of use is any agent record, live or archived. It is a
// merge-preserving read-modify-write under configMu like PUT /api/config
// (INV §3); an absent or unreadable config.json is left untouched (INV §7).
func (s *Server) backfillOnboardingCompletion() error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := s.configStore.ReadConfig()
	if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
		return nil
	}
	if err != nil || cfg.OnboardingComplete || cfg.FirstChatEligible {
		return err
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil || len(agents) == 0 {
		return err
	}
	cfg.OnboardingComplete = true
	if err := s.writeConfig(cfg); err != nil {
		return err
	}
	s.onboardingCacheMu.Lock()
	s.onboardingCache = nil
	s.onboardingCacheMu.Unlock()
	return nil
}

func (s *Server) computeBackendStep(ctx context.Context) onboardingStep {
	backends, err := s.configStore.ReadBackends()
	if err != nil || backends.Version != 2 || len(backends.Backends) == 0 {
		return onboardingStep{Done: false, Detail: "no valid backends configured"}
	}

	// Find the default backend.
	var defaultBK config.Backend
	var defaultBKID string
	for id, bk := range backends.Backends {
		if bk.Default {
			defaultBK = bk
			defaultBKID = id
			break
		}
	}
	if defaultBKID == "" {
		return onboardingStep{Done: false, Detail: "no default backend set"}
	}
	defaultModel, ok := defaultBK.Models[defaultBK.DefaultModel]
	if !ok {
		return onboardingStep{Done: false, Detail: "default model not found"}
	}

	// Check cache.
	result := s.cachedCredCheck(ctx, defaultBK, defaultModel, defaultBKID)
	if result.Status == "ok" {
		return onboardingStep{Done: true, Detail: fmt.Sprintf("%s default model creds ok", defaultBKID)}
	}
	detail := result.Detail
	if detail == "" {
		detail = result.Status
	}
	return onboardingStep{Done: false, Detail: fmt.Sprintf("cred check %s: %s", result.Status, detail)}
}

// cachedCredCheck returns the cached cred result if still valid, otherwise runs the probe.
// The credential probe runs outside the mutex to avoid blocking concurrent GET /api/config
// requests for the full probe duration (up to 6 s).
func (s *Server) cachedCredCheck(ctx context.Context, bk config.Backend, model config.Model, backendID string) credcheck.CredResult {
	s.onboardingCacheMu.Lock()
	if s.onboardingCache != nil &&
		s.onboardingCache.backend == backendID &&
		s.onboardingCache.model == bk.DefaultModel &&
		time.Now().Before(s.onboardingCache.expires) {
		result := s.onboardingCache.result
		s.onboardingCacheMu.Unlock()
		return result
	}
	s.onboardingCacheMu.Unlock()

	merged := credcheck.MergeEnv(bk.Env, model.Env)
	result := s.credCheck(ctx, bk, model, merged)

	s.onboardingCacheMu.Lock()
	s.onboardingCache = &onboardingCacheEntry{
		result:  result,
		backend: backendID,
		model:   bk.DefaultModel,
		expires: time.Now().Add(onboardingCacheTTL),
	}
	s.onboardingCacheMu.Unlock()
	return result
}

// handleGetConfig implements GET /api/config (§5.4).
func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.configStore.ReadConfig()
	var appearanceWarning string
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			cfg = config.DefaultConfig()
			if errors.Is(err, config.ErrCorrupt) {
				appearanceWarning = "config_unreadable"
			}
		} else {
			s.log.Error("config: read", "err", err)
			writeAPIError(w, apiError("internal", "internal error"))
			return
		}
	}
	if cfg.AppearanceSkin != "" && !config.ValidAppearanceSkin(cfg.AppearanceSkin) {
		appearanceWarning = "unsupported"
	}

	ob := s.computeOnboarding(r.Context())
	// If onboarding_complete is already set, gate is satisfied regardless.
	if cfg.OnboardingComplete {
		ob.Satisfied = true
	}
	normalizeNotifications(&cfg)
	normalizeTaskConcurrency(&cfg)
	normalizeMessageBudget(&cfg)

	writeJSON(w, http.StatusOK, configResponse{
		Config:                cfg,
		Onboarding:            ob,
		AppearanceSkinWarning: appearanceWarning,
	})
}

func normalizeNotifications(cfg *config.Config) {
	def := config.DefaultConfig().Notifications
	if len(cfg.Notifications.Muted) == 0 && !cfg.Notifications.DesktopEnabled {
		cfg.Notifications.DesktopEnabled = def.DesktopEnabled
	}
	if cfg.Notifications.Muted == nil {
		cfg.Notifications.Muted = map[string]bool{}
	}
	for k, v := range def.Muted {
		if _, ok := cfg.Notifications.Muted[k]; !ok {
			cfg.Notifications.Muted[k] = v
		}
	}
}

func normalizeTaskConcurrency(cfg *config.Config) {
	if cfg.TaskConcurrency <= 0 {
		cfg.TaskConcurrency = config.DefaultConfig().TaskConcurrency
	}
}

func normalizeMessageBudget(cfg *config.Config) {
	if cfg.MessageBudgetPerTurn <= 0 {
		cfg.MessageBudgetPerTurn = config.DefaultConfig().MessageBudgetPerTurn
	}
}

// configPutBody is the request body for PUT /api/config (§5.5).
// Only the user-editable subset; version and port are rejected.
type configPutBody struct {
	OnboardingComplete    *bool  `json:"onboarding_complete"`
	OnboardingBackend     string `json:"onboarding_backend"`
	OnboardingCatalogETag string `json:"onboarding_catalog_etag"`
	// OnboardingDefaultProject is a completion's candidate default: applied only
	// when the stored default_project is unset or unusable (FS-04.R20/R64).
	OnboardingDefaultProject *string                  `json:"onboarding_default_project"`
	SkipPermissions          *bool                    `json:"skip_permissions"`
	DefaultProject           *string                  `json:"default_project"`
	DefaultRole              *string                  `json:"default_role"`
	AppearanceSkin           *string                  `json:"appearance_skin"`
	AutoContinue             json.RawMessage          `json:"auto_continue"`
	Notifications            *notificationConfigPatch `json:"notifications"`
	TaskConcurrency          *int                     `json:"task_concurrency"`
	MessageBudgetPerTurn     *int                     `json:"message_budget_per_turn"`
	// Sentinel fields: reject if present.
	Version *int `json:"version"`
	Port    *int `json:"port"`
}

type notificationConfigPatch struct {
	DesktopEnabled *bool           `json:"desktop_enabled"`
	Muted          map[string]bool `json:"muted"`
}

// handlePutConfig implements PUT /api/config partial merge (§5.5).
func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var body configPutBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "", Code: "bad_request", Message: "malformed JSON"},
		}})
		return
	}
	var autoContinue *bool
	if len(body.AutoContinue) != 0 {
		var value bool
		if string(body.AutoContinue) == "null" || json.Unmarshal(body.AutoContinue, &value) != nil {
			writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{{Field: "auto_continue", Code: "invalid", Message: "auto_continue must be a boolean"}}})
			return
		}
		autoContinue = &value
	}
	// Reject attempts to change immutable fields.
	if body.Version != nil || body.Port != nil {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "version/port", Code: "immutable", Message: "version and port are not user-editable via PUT /api/config"},
		}})
		return
	}
	if body.AppearanceSkin != nil && !config.ValidAppearanceSkin(*body.AppearanceSkin) {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "appearance_skin", Code: "unsupported", Message: "unsupported appearance skin: " + *body.AppearanceSkin},
		}})
		return
	}
	if body.TaskConcurrency != nil && *body.TaskConcurrency <= 0 {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
			{Field: "task_concurrency", Code: "invalid", Message: "task concurrency must be a positive integer"},
		}})
		return
	}
	if body.MessageBudgetPerTurn != nil && *body.MessageBudgetPerTurn <= 0 {
		writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{{Field: "message_budget_per_turn", Code: "invalid", Message: "message budget per turn must be a positive integer"}}})
		return
	}

	s.quotaControlMu.Lock()
	defer s.quotaControlMu.Unlock()
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			cfg = config.DefaultConfig()
		} else {
			s.log.Error("config: read", "err", err)
			writeAPIError(w, apiError("internal", "internal error"))
			return
		}
	}
	normalizeMessageBudget(&cfg)

	// Completion fills the default only when the stored one is unusable, decided
	// here under configMu so a default saved meanwhile survives (FS-04.R20/R64).
	// An unused candidate is not validated, so it cannot fail completion.
	fillDefault := body.DefaultProject == nil && body.OnboardingDefaultProject != nil &&
		*body.OnboardingDefaultProject != "" && !s.defaultProjectUsable(r.Context(), cfg)
	candidate := body.OnboardingDefaultProject
	if !fillDefault {
		candidate = nil
	}
	// Validate that referenced defaults exist (a dangling default would surface as
	// a broken pre-selection in the launch modal / onboarding).
	for _, ref := range []struct {
		field string
		value *string
	}{{"default_project", body.DefaultProject}, {"onboarding_default_project", candidate}} {
		field, value := ref.field, ref.value
		if value == nil || *value == "" {
			continue
		}
		project, err := s.configStore.ReadProject(*value)
		if err != nil {
			writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
				{Field: field, Code: "not_found", Message: "no such project: " + *value},
			}})
			return
		}
		if project.Archived {
			writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
				{Field: field, Code: "project_archived", Message: "default project is archived"},
			}})
			return
		}
	}
	if body.DefaultRole != nil && *body.DefaultRole != "" {
		if _, err := s.configStore.ReadRole(*body.DefaultRole); err != nil {
			writeValidationError(w, &config.ValidationErrors{Errors: []config.FieldError{
				{Field: "default_role", Code: "not_found", Message: "no such role: " + *body.DefaultRole},
			}})
			return
		}
	}

	// Merge provided fields.
	if body.OnboardingComplete != nil && *body.OnboardingComplete && cfg.FirstChatEligible && !cfg.OnboardingComplete && body.OnboardingBackend != "" {
		if err := s.promoteFirstChatBackend(body.OnboardingBackend, body.OnboardingCatalogETag); err != nil {
			writeAPIError(w, apiError(runtime.CodeInternal, "chat started; could not save the default backend; retry completion"))
			return
		}
	}
	if body.OnboardingComplete != nil {
		cfg.OnboardingComplete = *body.OnboardingComplete
		// Invalidate the onboarding cred-check cache so the next GET re-evaluates.
		s.onboardingCacheMu.Lock()
		s.onboardingCache = nil
		s.onboardingCacheMu.Unlock()
	}
	if body.SkipPermissions != nil {
		cfg.SkipPermissions = *body.SkipPermissions
	}
	if body.DefaultProject != nil {
		cfg.DefaultProject = *body.DefaultProject
	} else if fillDefault {
		cfg.DefaultProject = *body.OnboardingDefaultProject
	}
	if body.DefaultRole != nil {
		cfg.DefaultRole = *body.DefaultRole
	}
	if body.AppearanceSkin != nil {
		cfg.AppearanceSkin = *body.AppearanceSkin
	}
	if autoContinue != nil {
		cfg.AutoContinue = *autoContinue
	}
	if body.Notifications != nil {
		normalizeNotifications(&cfg)
		if body.Notifications.DesktopEnabled != nil {
			cfg.Notifications.DesktopEnabled = *body.Notifications.DesktopEnabled
		}
		for kind, muted := range body.Notifications.Muted {
			cfg.Notifications.Muted[kind] = muted
		}
	}
	if body.TaskConcurrency != nil {
		cfg.TaskConcurrency = *body.TaskConcurrency
	}
	if body.MessageBudgetPerTurn != nil {
		cfg.MessageBudgetPerTurn = *body.MessageBudgetPerTurn
	}

	if err := s.writeConfig(cfg); err != nil {
		s.log.Error("config: write", "err", err)
		if cfg.FirstChatEligible && body.OnboardingComplete != nil && *body.OnboardingComplete && body.OnboardingBackend != "" {
			writeAPIError(w, apiError(runtime.CodeInternal, "chat started; could not finish setup; retry completion"))
			return
		}
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	if body.TaskConcurrency != nil {
		s.eventBus.Publish("task_capacity_update", nil, nil)
	}
	if autoContinue != nil && !cfg.AutoContinue {
		ids, err := s.stateStore.CancelPendingQuotas()
		if err != nil {
			s.log.Error("cancel disabled quota continuations", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"auto_continue": false, "error": map[string]string{"code": "internal", "message": "Auto continue is off, but pending continuations could not be cancelled. Restore local storage and save again."}})
			return
		}
		if err := s.publishQuotaAgents(ids); err != nil {
			s.log.Error("publish disabled quota continuations", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"auto_continue": false, "error": map[string]string{"code": "internal", "message": "Auto continue is off and pending continuations are cancelled, but live state could not be refreshed. Restore local storage and save again."}})
			return
		}
	}
	writeJSON(w, http.StatusOK, cfg)
}
