package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// trackedFile is one row from tracked_files, as returned by GET /api/sessions/{id}/files.
type trackedFile struct {
	Path      string `json:"path"`
	EditCount int    `json:"edit_count"`
	FirstSeq  int64  `json:"first_seq"`
	LastSeq   int64  `json:"last_seq"`
	FirstTs   string `json:"first_ts"`
	LastTs    string `json:"last_ts"`
	HasDiff   bool   `json:"has_diff"`
	DiffRefs  any    `json:"diff_refs"` // []{"seq":N,"tool_call_id":"tc_3"}
}

// trackedCommand is one row from tracked_commands, as returned by GET /api/sessions/{id}/commands.
type trackedCommand struct {
	Command    string `json:"command"`
	Seq        int64  `json:"seq"`
	Ts         string `json:"ts"`
	ToolCallID string `json:"tool_call_id"`
	ExitStatus string `json:"exit_status"`
	ExitError  string `json:"exit_error"`
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	files, err := queryTrackedFiles(s.stateStore.DB(), id)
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
	cmds, err := queryTrackedCommands(s.stateStore.DB(), id)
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

func queryTrackedFiles(db *sql.DB, agentID string) ([]trackedFile, error) {
	rows, err := db.Query(`
SELECT path, edit_count, first_seq, last_seq, first_ts, last_ts, has_diff, diff_refs
FROM tracked_files
WHERE agent_id = ?
ORDER BY last_ts DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("files: query: %w", err)
	}
	defer rows.Close()
	var out []trackedFile
	for rows.Next() {
		var f trackedFile
		var hasDiff int
		var diffRefsRaw string
		if err := rows.Scan(&f.Path, &f.EditCount, &f.FirstSeq, &f.LastSeq, &f.FirstTs, &f.LastTs, &hasDiff, &diffRefsRaw); err != nil {
			return nil, fmt.Errorf("files: scan: %w", err)
		}
		f.HasDiff = hasDiff == 1
		var diffRefs []map[string]any
		if err := json.Unmarshal([]byte(diffRefsRaw), &diffRefs); err != nil || diffRefs == nil {
			diffRefs = []map[string]any{}
		}
		f.DiffRefs = diffRefs
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("files: rows: %w", err)
	}
	if out == nil {
		out = []trackedFile{}
	}
	return out, nil
}

func queryTrackedCommands(db *sql.DB, agentID string) ([]trackedCommand, error) {
	rows, err := db.Query(`
SELECT command, seq, ts, tool_call_id, exit_status, exit_error
FROM tracked_commands
WHERE agent_id = ?
ORDER BY seq DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("commands: query: %w", err)
	}
	defer rows.Close()
	var out []trackedCommand
	for rows.Next() {
		var c trackedCommand
		if err := rows.Scan(&c.Command, &c.Seq, &c.Ts, &c.ToolCallID, &c.ExitStatus, &c.ExitError); err != nil {
			return nil, fmt.Errorf("commands: scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("commands: rows: %w", err)
	}
	if out == nil {
		out = []trackedCommand{}
	}
	return out, nil
}
