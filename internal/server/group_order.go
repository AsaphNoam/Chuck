package server

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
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
	proj.PendingGroupOrder = nil
	if err := s.configStore.WriteProject(project, proj); err != nil {
		return apiError(runtime.CodeInternal, err.Error())
	}
	return nil
}

// resolveGroupOrder folds the staged order into the project only if the
// membership transaction committed. Callers hold configMu across the read.
func (s *Server) resolveGroupOrder(project string, proj *config.Project) error {
	if pending := proj.PendingGroupOrder; pending != nil {
		committed, err := s.stateStore.CommittedGroupOrder(project, pending.Token)
		if err != nil {
			return err
		}
		if committed {
			proj.GroupOrder = pending.Order
		}
		proj.PendingGroupOrder = nil
	}
	return nil
}

func (s *Server) renameProjectGroup(project, group string, ids []string, to string) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	proj, err := s.configStore.ReadProject(project)
	if err != nil && !errors.Is(err, config.ErrNotFound) {
		return err
	}
	if proj.Archived {
		return state.ErrGroupMembersChanged
	}
	if err := s.resolveGroupOrder(project, &proj); err != nil {
		return err
	}
	stage := func(destinationExists bool) (string, error) {
		order := slices.Clone(proj.GroupOrder)
		if !destinationExists {
			order = slices.DeleteFunc(order, func(label string) bool { return label == to })
		}
		at := slices.Index(order, group)
		if at < 0 && slices.Equal(order, proj.GroupOrder) {
			return "", nil
		}
		if at < 0 {
			// An unplaced source remains unplaced after removing a stale target.
		} else if destinationExists {
			order = slices.Delete(order, at, at+1)
		} else {
			order[at] = to
		}
		pending := &config.PendingGroupOrder{Token: rand.Text(), Order: order}
		proj.PendingGroupOrder = pending
		return pending.Token, s.writeProject(project, proj)
	}
	if err := s.stateStore.RenameProjectGroup(project, group, ids, to, stage); err != nil {
		return err
	}
	if pending := proj.PendingGroupOrder; pending != nil {
		proj.GroupOrder = pending.Order
		proj.PendingGroupOrder = nil
		if err := s.writeProject(project, proj); err != nil {
			// Readers and later writers resolve the durable staged order.
			s.log.Warn("group order finalization deferred", "project", project, "err", err)
		}
	}
	return nil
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
