package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/agentlife"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const releaseGroupWorkers = 4

type groupActionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type groupActionResult struct {
	AgentID string            `json:"agent_id"`
	OK      bool              `json:"ok"`
	Error   *groupActionError `json:"error,omitempty"`
}

type groupActionRequest struct {
	Group            *string   `json:"group"`
	ExpectedAgentIDs *[]string `json:"expected_agent_ids,omitempty"`
}
type groupActionResponse struct {
	Project string              `json:"project"`
	Group   string              `json:"group"`
	Results []groupActionResult `json:"results"`
}

var errGroupLifecycleBusy = errors.New("a lifecycle transition is already in progress")

// maxGroupRunes bounds a group label at every launch, identity and task
// ingress (TS-03.R56), matching the agent display-name bound.
const maxGroupRunes = 256

func normalizeGroup(raw string) (string, *runtime.APIError) {
	group := strings.TrimSpace(raw)
	if group == "" {
		return "", nil
	}
	if group == "_ungrouped" {
		return "", apiError(runtime.CodeInvalidGroupName, "invalid group name")
	}
	if utf8.RuneCountInString(group) > maxGroupRunes {
		return "", apiError(runtime.CodeInvalidGroupName, fmt.Sprintf("group name must be at most %d characters", maxGroupRunes))
	}
	return group, nil
}

func (s *Server) handleProjectGroupAction(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	if !config.ValidSlug(project) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	var body groupActionRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.Group == nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	group, ae := normalizeGroup(*body.Group)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	var ids []string
	for _, a := range agents {
		if a.Project == project && !a.Archived && strings.TrimSpace(a.Group) == group {
			ids = append(ids, a.AgentID)
		}
	}
	sort.Strings(ids)
	archive := strings.HasSuffix(r.URL.Path, "/archive")
	if body.ExpectedAgentIDs != nil {
		expected := *body.ExpectedAgentIDs
		sort.Strings(expected)
		if !archive || !slices.Equal(expected, ids) {
			writeAPIError(w, apiError(runtime.CodeConflict, "Group membership changed. Review the current group before confirming archive."))
			return
		}
	}
	if len(ids) == 0 {
		writeAPIError(w, apiError(runtime.CodeGroupNotFound, "no agents in group: "+group))
		return
	}

	results, err := s.groupAction(r.Context(), project, group, ids, archive)
	if errors.Is(err, errGroupLifecycleBusy) {
		// Release is all-or-none with respect to lifecycle contention: a 200
		// never leaves a claimed member running while its peers were stopped.
		writeAPIError(w, apiError(runtime.CodeConflict, err.Error()))
		return
	}
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, groupActionResponse{Project: project, Group: group, Results: results})
}

func (s *Server) groupAction(ctx context.Context, project, group string, ids []string, archive bool) ([]groupActionResult, error) {
	release, ok := s.quota.ClaimAgentActions(ids)
	if !ok {
		return nil, errGroupLifecycleBusy
	}
	defer release()
	projects := make(map[string]string, len(ids))
	archiveClaimed := make([]string, 0, len(ids))
	if archive {
		for _, id := range ids {
			agent, err := s.stateStore.ReadAgent(id)
			if err != nil || agent.Archived || s.execution.BeginAgentArchive(ctx, agent.Project, id) != nil {
				for _, claimed := range archiveClaimed {
					s.execution.EndAgentArchive(projects[claimed], claimed)
				}
				return nil, errGroupLifecycleBusy
			}
			projects[id] = agent.Project
			archiveClaimed = append(archiveClaimed, id)
		}
	}
	claimed := make([]string, 0, len(ids))
	startLeased := make([]string, 0, len(ids))
	busy := func() ([]groupActionResult, error) {
		for _, claimedID := range claimed {
			s.releaseLifecycle(claimedID)
		}
		for _, archivedID := range archiveClaimed {
			s.execution.EndAgentArchive(projects[archivedID], archivedID)
		}
		return nil, errGroupLifecycleBusy
	}
	// A member's running Edit holds its claim. Stop it as the Stop route
	// would, but only once every other member is claimed, so contention
	// elsewhere still changes nothing (TS-01.R51).
	var editing []string
	for _, id := range ids {
		if s.claimLifecycle(id) {
			claimed = append(claimed, id)
		} else if s.execution.EditRunning(id) {
			editing = append(editing, id)
		} else {
			return busy()
		}
	}
	for _, id := range editing {
		if archive {
			// A parent's Edit owns its lifecycle. Interrupting it here would
			// stop the parent before the selected children are archived.
			children, err := s.stateStore.SideChatChildIDs(id, true)
			if err != nil || len(children) != 0 {
				return busy()
			}
		}
		if _, _, ae := s.execution.InterruptEdit(ctx, id, agentlife.EditStop); ae != nil || !s.claimLifecycle(id) {
			return busy()
		}
		claimed = append(claimed, id)
	}
	if !archive {
		for _, id := range ids {
			agent, err := s.stateStore.ReadAgent(id)
			if err != nil {
				for _, leased := range startLeased {
					s.releaseAgentStart(projects[leased], leased)
				}
				for _, claimedID := range claimed {
					s.releaseLifecycle(claimedID)
				}
				return nil, errGroupLifecycleBusy
			}
			if ae := s.acquireAgentStart(agent.Project, id); ae != nil {
				for _, leased := range startLeased {
					s.releaseAgentStart(projects[leased], leased)
				}
				for _, claimedID := range claimed {
					s.releaseLifecycle(claimedID)
				}
				return nil, errGroupLifecycleBusy
			}
			projects[id] = agent.Project
			startLeased = append(startLeased, id)
		}
	}
	for _, id := range ids {
		agent, err := s.stateStore.ReadAgent(id)
		if err != nil || agent.Project != project || agent.Archived || strings.TrimSpace(agent.Group) != group {
			for _, leased := range startLeased {
				s.releaseAgentStart(projects[leased], leased)
			}
			for _, claimedID := range claimed {
				s.releaseLifecycle(claimedID)
			}
			for _, archivedID := range archiveClaimed {
				s.execution.EndAgentArchive(projects[archivedID], archivedID)
			}
			return nil, errGroupLifecycleBusy
		}
	}
	var quotaSnapshots []state.QuotaControlSnapshot
	if archive {
		var err error
		quotaSnapshots, err = s.quota.CaptureAgents(ids)
		if err != nil {
			for _, leased := range startLeased {
				s.releaseAgentStart(projects[leased], leased)
			}
			for _, claimedID := range claimed {
				s.releaseLifecycle(claimedID)
			}
			for _, archivedID := range archiveClaimed {
				s.execution.EndAgentArchive(projects[archivedID], archivedID)
			}
			return nil, errGroupLifecycleBusy
		}
	}
	defer func() {
		for _, id := range startLeased {
			s.releaseAgentStart(projects[id], id)
		}
		for _, id := range claimed {
			s.releaseLifecycle(id)
		}
		for _, id := range archiveClaimed {
			s.execution.EndAgentArchive(projects[id], id)
		}
	}()
	if archive {
		agents, err := s.stateStore.ListAgents()
		if err != nil {
			return nil, err
		}
		var current []string
		for _, agent := range agents {
			if agent.Project == project && !agent.Archived && strings.TrimSpace(agent.Group) == group {
				current = append(current, agent.AgentID)
			}
		}
		sort.Strings(current)
		if !slices.Equal(current, ids) {
			return nil, errGroupLifecycleBusy
		}
		ordered, linked, err := s.sideChatArchiveOrder(ids)
		if err != nil {
			return nil, err
		}
		if linked {
			return s.archiveLinkedGroup(ctx, ordered, quotaSnapshots), nil
		}
	}
	results := make([]groupActionResult, len(ids))
	jobs := make(chan int)
	workers := len(ids)
	if workers > releaseGroupWorkers {
		workers = releaseGroupWorkers
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				id := ids[idx]
				var ae *runtime.APIError
				if ctx.Err() != nil {
					ae = apiError(runtime.CodeConflict, "group action was cancelled")
				}
				if ae == nil && archive {
					ae = s.sideChatParentArchiveGate(id)
					if ae == nil {
						ae = s.prepareArchiveMember(ctx, id)
					}
				} else if ae == nil {
					ae = s.stopAgentClaimed(ctx, id)
				}
				result := groupActionResult{AgentID: id, OK: ae == nil}
				if ae != nil {
					result.Error = &groupActionError{Code: ae.Code, Message: ae.Message}
				}
				results[idx] = result
			}
		}()
	}
	for i := range ids {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if archive {
		stopped := make([]string, 0, len(ids))
		for i, result := range results {
			if result.OK {
				stopped = append(stopped, ids[i])
			}
		}
		if len(stopped) > 0 {
			if err := s.setAgentsArchived(stopped, true); err != nil {
				for _, id := range stopped {
					_, _ = s.stateMgr.Touch(id)
					for i := range ids {
						if ids[i] == id {
							results[i] = groupActionResult{AgentID: id, Error: &groupActionError{Code: runtime.CodeInternal, Message: "stopped but could not be archived: " + err.Error()}}
						}
					}
				}
			} else {
				stoppedSet := make(map[string]bool, len(stopped))
				for _, id := range stopped {
					stoppedSet[id] = true
				}
				if err := s.quota.SettleArchivedAgents(stopped, quotaSnapshots); err != nil {
					for i := range ids {
						if stoppedSet[ids[i]] {
							results[i] = groupActionResult{AgentID: ids[i], Error: &groupActionError{Code: runtime.CodeInternal, Message: "archived but quota cancellation or live publication failed: " + err.Error()}}
						}
					}
				}
			}
		}
	}
	return results, nil
}

func (s *Server) archiveLinkedGroup(ctx context.Context, ids []string, quotaSnapshots []state.QuotaControlSnapshot) []groupActionResult {
	results := make([]groupActionResult, 0, len(ids))
	var archived []string
	for _, id := range ids {
		var ae *runtime.APIError
		if ctx.Err() != nil {
			ae = apiError(runtime.CodeConflict, "group action was cancelled")
		} else {
			ae = s.archiveAgentClaimed(ctx, id)
		}
		result := groupActionResult{AgentID: id, OK: ae == nil}
		if ae != nil {
			result.Error = &groupActionError{Code: ae.Code, Message: ae.Message}
		} else {
			archived = append(archived, id)
		}
		results = append(results, result)
	}
	if err := s.quota.SettleArchivedAgents(archived, quotaSnapshots); err != nil {
		for i := range results {
			if results[i].OK {
				results[i].OK = false
				results[i].Error = &groupActionError{Code: runtime.CodeInternal, Message: "archived but quota cancellation or live publication failed: " + err.Error()}
			}
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].AgentID < results[j].AgentID })
	return results
}

// releaseAgents reserves every member before stopping any of them. This keeps
// Release group faithful to its all-members contract when another lifecycle
// transition is in progress: it returns conflict with no partial release.

type groupRenameRequest struct {
	Group *string `json:"group"`
	To    *string `json:"to"`
}

type groupRenameResponse struct {
	Project  string   `json:"project"`
	Group    string   `json:"group"`
	To       string   `json:"to"`
	AgentIDs []string `json:"agent_ids"`
}

// handleProjectGroupRename relabels every active member of one project group
// at once, or none of them (FS-02.R87, TS-03.R98).
func (s *Server) handleProjectGroupRename(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	if !config.ValidSlug(project) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	var body groupRenameRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF || body.Group == nil || body.To == nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	group, ae := normalizeGroup(*body.Group)
	if ae == nil && group == "" {
		ae = apiError(runtime.CodeValidation, "only a named group can be renamed")
	}
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	to, ae := normalizeGroup(*body.To)
	if ae == nil && to == "" {
		ae = apiError(runtime.CodeValidation, "new group name is required")
	}
	if ae == nil && to == group {
		ae = apiError(runtime.CodeValidation, "new group name matches the current name")
	}
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	var ids []string
	for _, a := range agents {
		if a.Project == project && !a.Archived && strings.TrimSpace(a.Group) == group {
			ids = append(ids, a.AgentID)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		writeAPIError(w, apiError(runtime.CodeGroupNotFound, "no agents in group: "+group))
		return
	}
	// Claim every member before changing any, as the identity route does for
	// one (TS-03.R56), so contention changes nothing.
	allIDs := append([]string{}, ids...)
	for _, id := range ids {
		children, err := s.stateStore.SideChatChildIDs(id, false)
		if err != nil {
			writeAPIError(w, apiError(runtime.CodeInternal, "cannot check Side Chat membership"))
			return
		}
		allIDs = append(allIDs, children...)
	}
	sort.Strings(allIDs)
	allIDs = slices.Compact(allIDs)
	var claimed, leased []string
	defer func() {
		for _, id := range leased {
			s.releaseAgentStart(project, id)
		}
		for _, id := range claimed {
			s.releaseLifecycle(id)
		}
	}()
	conflict := func() {
		writeAPIError(w, apiError(runtime.CodeConflict, "a lifecycle transition is already in progress for a group member"))
	}
	for _, id := range allIDs {
		if !s.claimLifecycle(id) {
			conflict()
			return
		}
		claimed = append(claimed, id)
	}
	if s.beforeGroupRenameLeases != nil {
		s.beforeGroupRenameLeases()
	}
	for _, id := range allIDs {
		if ae := s.acquireAgentStart(project, id); ae != nil {
			conflict()
			return
		}
		leased = append(leased, id)
	}
	for _, id := range ids {
		agent, err := s.stateStore.ReadAgent(id)
		if err != nil || agent.Project != project || agent.Archived || strings.TrimSpace(agent.Group) != group {
			conflict()
			return
		}
	}
	// The transaction rechecks the complete source set, so a concurrent rename
	// or a member joining after selection is a conflict, not a split.
	if err := s.stateStore.RenameProjectGroup(project, group, ids, to); errors.Is(err, state.ErrGroupMembersChanged) {
		conflict()
		return
	} else if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	// Before the members publish, so whoever rereads the project sees the place kept.
	if err := s.renameInGroupOrder(project, group, to); err != nil {
		s.log.Warn("group rename kept no place in the group order", "project", project, "err", err)
	}
	for _, id := range allIDs {
		if _, err := s.stateMgr.Touch(id); err != nil {
			s.log.Debug("group rename state touch failed", "agent", id, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, groupRenameResponse{Project: project, Group: group, To: to, AgentIDs: ids})
}
