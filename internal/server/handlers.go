package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/version"
)

// HTTP handlers. All are GET-only; the 1.22 mux enforces the method, returning
// 405 for non-GET requests to a registered GET route.

// healthResponse is the GET /api/health body.
type healthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Time    string `json:"time"`
}

// handleHealth always returns 200 if the process is up. It performs no store reads.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{
		Status:  "ok",
		Version: version.Version,
		Time:    time.Now().UTC().Format(time.RFC3339),
	})
}

// sessionEntry is one element of GET /api/sessions: an agent identity with its
// matched running entry (omitted if the agent has none).
type sessionEntry struct {
	state.Agent
	Running           *runningView             `json:"running,omitempty"`
	Quota             *state.QuotaProjection   `json:"quota,omitempty"`
	SubscriptionQuota *state.SubscriptionQuota `json:"subscription_quota,omitempty"`
}

// runningView is the running sub-object embedded in a session entry. AgentID is
// dropped (already present on the parent agent) to match the documented shape.
type runningView struct {
	PID       int       `json:"pid"`
	SessionID string    `json:"session_id"`
	Interface string    `json:"interface"`
	TTY       string    `json:"tty,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// handleSessions joins running rows with agent identity rows. Only agents that have a
// running entry are returned. An empty store yields [] (never null).
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	if remoteFrom(r.Context()) == nil && r.URL.Query().Get("view") == "state" {
		type entry struct {
			ID    string `json:"agent_id"`
			Name  string `json:"name"`
			State string `json:"state"`
		}
		out := []entry{}
		for _, agent := range s.eventBus.Snapshot() {
			if agent.Archived {
				continue
			}
			status := agent.State
			if !agent.Running {
				status = "stopped"
			}
			out = append(out, entry{ID: agent.AgentID, Name: agent.Name, State: status})
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	running, err := s.stateStore.ListRunning()
	if err != nil {
		s.log.Error("sessions: list running", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		s.log.Error("sessions: list agents", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	byID := make(map[string]state.Agent, len(agents))
	for _, a := range agents {
		byID[a.AgentID] = a
	}

	out := []sessionEntry{}
	for _, r := range running {
		a, ok := byID[r.AgentID]
		if !ok {
			// running entry with no identity: skip (orphan).
			continue
		}
		quota, err := s.stateStore.QuotaProjection(r.AgentID)
		if err != nil {
			writeAPIError(w, apiError("internal", "quota state could not be read"))
			return
		}
		out = append(out, sessionEntry{
			Agent:             a,
			Quota:             quota,
			SubscriptionQuota: s.stateMgr.SubscriptionQuota(a.AgentID, a.Backend),
			Running: &runningView{
				PID:       r.PID,
				SessionID: r.SessionID,
				Interface: r.Interface,
				TTY:       r.TTY,
				StartedAt: r.StartedAt,
			},
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRoles returns the role map. Corrupt entries are already skipped by the store.
func (s *Server) handleRoles(w http.ResponseWriter, _ *http.Request) {
	roles, err := s.configStore.ListRoles()
	if err != nil {
		s.log.Error("roles: list", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	writeJSON(w, http.StatusOK, roles)
}

// handleProjects returns the project map, each value enriched with the
// server-computed read-only resource_dir path (TS-03.R12).
func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	s.configMu.Lock()
	projects, err := s.configStore.ListProjects()
	if err == nil {
		for id, p := range projects {
			if err = s.resolveGroupOrder(id, &p); err != nil {
				break
			}
			projects[id] = p
		}
	}
	s.configMu.Unlock()
	if err != nil {
		s.log.Error("projects: list", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	// One ownership read for the whole list, and a memoized repo-backed probe per
	// cwd: the list path spawns no Git subprocess (TS-12.R6). An unreadable
	// ownership table degrades the enrichment for every project rather than
	// failing the list (INV §7).
	owned, err := s.stateStore.ListProjectWorktrees()
	if err != nil {
		s.log.Error("projects: list worktree ownership", "err", err)
		owned = map[string]state.ProjectWorktree{}
	}
	out := make(map[string]projectResponse, len(projects))
	for id, p := range projects {
		out[id] = s.enrichProjectResponse(r.Context(), s.toProjectResponse(id, p, nil), owned)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleBackends returns backends.json, falling back to the in-memory default on
// missing/corrupt (still 200), per §6/§7.
func (s *Server) handleBackends(w http.ResponseWriter, _ *http.Request) {
	b, err := s.configStore.ReadBackends()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			s.log.Warn("backends: falling back to default", "err", err)
			b = config.DefaultBackends()
			w.Header().Set("ETag", backendCatalogETag(b))
			writeJSON(w, http.StatusOK, s.newBackendsResponse(b, nil))
			return
		}
		s.log.Error("backends: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	w.Header().Set("ETag", backendCatalogETag(b))
	writeJSON(w, http.StatusOK, s.newBackendsResponse(b, nil))
}

// handleLayout returns layout.json, falling back to the default on missing/corrupt.
func (s *Server) handleLayout(w http.ResponseWriter, _ *http.Request) {
	l, err := s.configStore.ReadLayout()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			s.log.Warn("layout: falling back to default", "err", err)
			writeJSON(w, http.StatusOK, layoutFromConfig(config.DefaultLayout()))
			return
		}
		s.log.Error("layout: read", "err", err)
		writeAPIError(w, apiError("internal", "internal error"))
		return
	}
	writeJSON(w, http.StatusOK, layoutFromConfig(l))
}

type layoutResponse struct {
	Order         []string                          `json:"order"`
	Density       layoutDensity                     `json:"density"`
	Groups        map[string]layoutGroup            `json:"groups,omitempty"`
	ProjectGroups map[string]map[string]layoutGroup `json:"projectGroups,omitempty"`
	Expanded      []string                          `json:"expanded"`
}

type layoutGroup struct {
	Collapsed bool `json:"collapsed"`
}

type layoutDensity struct {
	PerRow int `json:"perRow"`
	Gap    int `json:"gap"`
}

func layoutFromConfig(l config.Layout) layoutResponse {
	groups := map[string]layoutGroup{}
	for name, g := range l.Groups {
		groups[name] = layoutGroup{Collapsed: g.Collapsed}
	}
	var projectGroups map[string]map[string]layoutGroup
	if len(l.ProjectGroups) > 0 {
		projectGroups = map[string]map[string]layoutGroup{}
		for project, labels := range l.ProjectGroups {
			projectGroups[project] = map[string]layoutGroup{}
			for name, g := range labels {
				projectGroups[project][name] = layoutGroup{Collapsed: g.Collapsed}
			}
		}
	}
	order := append([]string{}, l.Order...)
	expanded := append([]string{}, l.Expanded...)
	return layoutResponse{
		Order:         order,
		Density:       layoutDensity{PerRow: l.Density.CardsPerRow, Gap: l.Density.Gap},
		Groups:        groups,
		ProjectGroups: projectGroups,
		Expanded:      expanded,
	}
}

func (l layoutResponse) toConfig() config.Layout {
	groups := map[string]config.GroupLayout{}
	for name, g := range l.Groups {
		groups[name] = config.GroupLayout{Collapsed: g.Collapsed}
	}
	var projectGroups map[string]map[string]config.GroupLayout
	if len(l.ProjectGroups) > 0 {
		projectGroups = map[string]map[string]config.GroupLayout{}
		for project, labels := range l.ProjectGroups {
			projectGroups[project] = map[string]config.GroupLayout{}
			for name, g := range labels {
				projectGroups[project][name] = config.GroupLayout{Collapsed: g.Collapsed}
			}
		}
	}
	order := append([]string{}, l.Order...)
	expanded := append([]string{}, l.Expanded...)
	return config.Layout{
		Order:         order,
		Density:       config.Density{CardsPerRow: l.Density.PerRow, Gap: l.Density.Gap},
		Groups:        groups,
		ProjectGroups: projectGroups,
		Expanded:      expanded,
	}
}

func (s *Server) handlePutLayout(w http.ResponseWriter, r *http.Request) {
	var body layoutResponse
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeHookError(w, http.StatusBadRequest, "bad_request", "malformed JSON")
		return
	}
	// Keep the response shape stable for clients while allowing older request
	// bodies to omit the additive field; omission means an empty preference.
	if body.Expanded == nil {
		body.Expanded = []string{}
	}
	if body.Density.PerRow < 1 || body.Density.PerRow > 8 || body.Density.Gap < 0 || body.Density.Gap > 48 {
		writeHookError(w, http.StatusBadRequest, "bad_request", "density out of range")
		return
	}
	for _, id := range body.Order {
		if id == "" {
			writeHookError(w, http.StatusBadRequest, "bad_request", "order contains empty id")
			return
		}
	}
	if len(body.Expanded) > 4 {
		writeHookError(w, http.StatusBadRequest, "bad_request", "expanded contains more than four ids")
		return
	}
	for _, id := range body.Expanded {
		if id == "" {
			writeHookError(w, http.StatusBadRequest, "bad_request", "expanded contains empty id")
			return
		}
	}
	if err := s.configStore.WriteLayout(body.toConfig()); err != nil {
		s.log.Error("layout: write", "err", err)
		writeHookError(w, http.StatusInternalServerError, "internal", "write layout")
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// handleAPINotFound is the catch-all for unmatched /api/* paths → 404 JSON.
func (s *Server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}
