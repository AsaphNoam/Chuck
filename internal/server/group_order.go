package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// handlePutProjectGroupOrder replaces a project's group order; an empty list
// returns it to alphabetical (FS-02.R94, TS-03.R102).
func (s *Server) handlePutProjectGroupOrder(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	if !config.ValidSlug(project) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	var body struct {
		Groups *[]string `json:"groups"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF || body.Groups == nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	order := make([]string, 0, len(*body.Groups))
	seen := make(map[string]bool, len(*body.Groups))
	for _, raw := range *body.Groups {
		group, ae := normalizeGroup(raw)
		if ae == nil && (group == "" || seen[group]) {
			ae = apiError(runtime.CodeValidation, "groups must be named once each")
		}
		if ae != nil {
			writeAPIError(w, ae)
			return
		}
		seen[group] = true
		order = append(order, group)
	}
	if ae := s.saveGroupOrder(project, order); ae != nil {
		writeAPIError(w, ae)
		return
	}
	s.touchProject(project)
	writeJSON(w, http.StatusOK, map[string]any{"project": project, "group_order": order})
}

func (s *Server) saveGroupOrder(project string, order []string) *runtime.APIError {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	proj, err := s.configStore.ReadProject(project)
	if errors.Is(err, config.ErrNotFound) {
		return apiError(runtime.CodeNotFound, "no such project: "+project)
	}
	if err != nil {
		return apiError(runtime.CodeInternal, err.Error())
	}
	if proj.Archived {
		return apiError(runtime.CodeConflict, "project is archived")
	}
	proj.GroupOrder = order
	if err := s.configStore.WriteProject(project, proj); err != nil {
		return apiError(runtime.CodeInternal, err.Error())
	}
	return nil
}

// renameInGroupOrder keeps a renamed group's place; merging into a placed
// group keeps that group's place instead. An unplaced group stays unplaced.
func (s *Server) renameInGroupOrder(project, group, to string) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	proj, err := s.configStore.ReadProject(project)
	if errors.Is(err, config.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	at := slices.Index(proj.GroupOrder, group)
	if at < 0 {
		return nil
	}
	if slices.Contains(proj.GroupOrder, to) {
		proj.GroupOrder = slices.Delete(proj.GroupOrder, at, at+1)
	} else {
		proj.GroupOrder[at] = to
	}
	return s.configStore.WriteProject(project, proj)
}

// touchProject republishes one active member: connected phones reread project
// configuration on live agent state, and there is no project event.
func (s *Server) touchProject(project string) {
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		s.log.Debug("list agents to publish project", "project", project, "err", err)
		return
	}
	for _, a := range agents {
		if a.Project == project && !a.Archived {
			s.touchState(a.AgentID)
			return
		}
	}
}
