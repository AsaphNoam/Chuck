package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	files, err := s.stateStore.ListTrackedFiles(r.Context(), id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	result := map[string]any{"agent_id": id, "files": files}
	if len(files) > 0 {
		// Use the same workspace root as a relative file read. Older sessions
		// without an available workspace can still list their tracked paths.
		session, err := s.stateStore.ReadSession(id)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
			return
		}
		if err == nil {
			if root, apiErr := resolveWorkspaceRoot(session.Cwd); apiErr == nil && filepath.IsAbs(root) {
				result["workspace_root"] = filepath.ToSlash(root)
			}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	cmds, err := s.stateStore.ListTrackedCommands(r.Context(), id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": id, "commands": cmds})
}

// handleFileSearch serves GET /api/sessions/{id}/file-search?q=<text> for the
// composer `@` picker (TS-03.R24, FS-03.R30/R32/R34). It resolves the known chat
// session's working directory on the server and returns bounded, ranked relative
// paths; the query is decoded as text, never joined as a caller-chosen path. An
// unknown agent is 404 and a non-chat agent is a typed conflict; a missing or
// unreadable working directory returns an empty list so the composer can still send.
func (s *Server) handleFileSearch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	agent, err := s.stateStore.ReadAgent(id)
	if err != nil {
		// As with the running read below, only a missing row means "no such
		// agent": a failing identity read is a storage fault, not a verdict that
		// the agent does not exist (TS-03.R24, INV §7).
		if !errors.Is(err, state.ErrNotFound) {
			writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
			return
		}
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	if agent.Interface != "chat" {
		writeAPIError(w, apiError(runtime.CodeConflict, "file search is only available for chat agents"))
		return
	}
	// A stopped chat agent keeps its durable session row, but the composer that
	// consumes this read exists only for a running agent. Gate on the running
	// record so a stopped agent yields the shared typed runtime error instead of
	// listing its former working directory (TS-03.R24, INV §1). Only a missing row
	// means "stopped": a storage failure is surfaced as such rather than reported
	// to the composer as a stopped agent (INV §7).
	if _, err := s.stateStore.ReadRunning(id); err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
			return
		}
		writeAPIError(w, apiError(runtime.CodeAgentNotRunning, "agent is not running"))
		return
	}
	query := r.URL.Query().Get("q")
	files := []string{}
	cwd := ""
	if snap, serr := s.stateStore.ReadSession(id); serr == nil {
		cwd = snap.Cwd
		if expanded, eerr := config.ExpandTilde(cwd); eerr == nil {
			cwd = expanded
		}
		files = searchWorkspaceFiles(cwd, query, fileSearchResultCap)
	}
	// The project's shared folder is a second confined root (TS-03.R96); any
	// failure there leaves only its group empty.
	shared := s.searchSharedFiles(r.Context(), agent.Project, cwd, query, fileSearchResultCap)
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": id, "files": files, "shared_files": shared})
}

// handleAvailableCommands serves GET /api/sessions/{id}/available-commands for the
// composer `#` picker (TS-03.R24, FS-03.R33). It returns the owning chat runtime's
// latest ACP command snapshot without asking the adapter to refresh and without
// creating any persisted row or transcript event. An unknown agent is 404; a
// stopped or non-chat agent yields the shared typed runtime/conflict error so the
// composer treats it as "no commands" and stays usable (FS-03.R32).
func (s *Server) handleAvailableCommands(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	cmds, adapterType, inlineSkills, err := s.registry.CommandSnapshot(id)
	if err != nil {
		writeAPIError(w, commandsSnapshotError(err))
		return
	}
	body := map[string]any{"agent_id": id, "commands": cmds}
	if r.URL.Query().Get("purpose") == "composer" {
		projected, inline := composerCommands(adapterType, cmds)
		body["commands"] = projected
		if inline || inlineSkills {
			body["inline_names"] = true
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// composerCommands projects a command snapshot for agent chat composers
// (TS-03.R95, FS-03.R122). Codex offers only its `$`-prefixed skills; Claude
// offers its combined list. Both report inline names. Other adapters keep the
// full snapshot without inline names.
func composerCommands(adapterType string, cmds []runtime.CommandItem) ([]runtime.CommandItem, bool) {
	switch adapterType {
	case "codex-acp":
		skills := []runtime.CommandItem{}
		for _, c := range cmds {
			if strings.HasPrefix(c.Name, "$") && len(c.Name) > 1 {
				skills = append(skills, c)
			}
		}
		return skills, true
	case "claude-acp":
		return cmds, true
	default:
		return cmds, false
	}
}

// commandsSnapshotError maps a command-snapshot read error to the typed API error
// (TS-03.R24): an agent with no live handle (never started, stopped, crashed) is
// agent_not_running, and a non-chat owner is a conflict.
func commandsSnapshotError(err error) *runtime.APIError {
	switch {
	case errors.Is(err, runtime.ErrNoHandle):
		return apiError(runtime.CodeAgentNotRunning, "agent is not running")
	case errors.Is(err, runtime.ErrNotImplemented):
		return apiError(runtime.CodeConflict, "available commands are only provided by chat agents")
	default:
		return apiError(runtime.CodeInternal, err.Error())
	}
}
