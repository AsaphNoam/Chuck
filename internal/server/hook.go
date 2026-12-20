package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type hookRequest struct {
	state.HookPayload
	Token       string                     `json:"token,omitempty"`
	Antigravity *terminal.AntigravityEvent `json:"antigravity,omitempty"`
}

type hookErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request) {
	var req hookRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeHookError(w, http.StatusBadRequest, "bad_request", "malformed JSON")
		return
	}

	token := r.Header.Get(messaging.TokenHeader)
	if token == "" {
		token = req.Token
	}
	if req.Antigravity != nil {
		err := state.ErrTokenMismatch
		if s.terminal != nil {
			err = s.terminal.ApplyAntigravityEvent(req.AgentID, token, *req.Antigravity)
		}
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, state.ErrTokenMismatch):
			writeHookError(w, http.StatusUnauthorized, "bad_token", "invalid or stale token")
		case errors.Is(err, state.ErrInvalidHook):
			writeHookError(w, http.StatusBadRequest, "bad_request", "unmatched terminal evidence")
		default:
			s.log.Warn("write terminal evidence", "agent_id", req.AgentID, "err", err)
			writeHookError(w, http.StatusInternalServerError, "internal", "terminal evidence could not be recorded")
		}
		return
	}
	if token == "" {
		writeHookError(w, http.StatusUnauthorized, "bad_token", "missing token")
		return
	}

	// file_edit and command events are routed to the indexer for file/command
	// tracking; they do not touch the state manager.
	if req.Event == "file_edit" || req.Event == "command" {
		if err := s.applyTrackingHook(token, req.HookPayload); err != nil {
			switch {
			case errors.Is(err, state.ErrInvalidHook):
				writeHookError(w, http.StatusBadRequest, "bad_request", err.Error())
			case errors.Is(err, state.ErrTokenMismatch):
				writeHookError(w, http.StatusForbidden, "forbidden", "token mismatch")
			case errors.Is(err, state.ErrNotFound):
				writeHookError(w, http.StatusNotFound, "not_found", "unknown agent")
			default:
				s.log.Error("hook: tracking", "err", err)
				writeHookError(w, http.StatusInternalServerError, "internal", err.Error())
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if _, err := s.stateMgr.ApplyHook(token, req.HookPayload); err != nil {
		switch {
		case errors.Is(err, state.ErrInvalidHook):
			writeHookError(w, http.StatusBadRequest, "bad_request", err.Error())
		case errors.Is(err, state.ErrTokenMismatch):
			// Missing/stale per-launch token (§8.6): 401 so a lingering hook from a
			// stopped launch can't spoof status.
			writeHookError(w, http.StatusUnauthorized, "bad_token", "invalid or stale token")
		case errors.Is(err, state.ErrNotFound):
			writeHookError(w, http.StatusNotFound, "agent_not_found", "unknown agent")
		default:
			s.log.Error("hook: apply", "err", err)
			writeHookError(w, http.StatusInternalServerError, "internal", err.Error())
		}
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// applyTrackingHook validates the token via the running row and writes
// file_edit / command rows into the index tables.
func (s *Server) applyTrackingHook(token string, payload state.HookPayload) error {
	if strings.TrimSpace(payload.AgentID) == "" {
		return fmt.Errorf("%w: agent_id is required", state.ErrInvalidHook)
	}
	// Validate the token against the running row (same guard as ApplyHook).
	if err := s.stateStore.ValidateHookToken(payload.AgentID, token); err != nil {
		return err
	}
	ts := payload.Timestamp
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	switch payload.Event {
	case "file_edit":
		if strings.TrimSpace(payload.Path) == "" {
			return fmt.Errorf("%w: path is required for file_edit", state.ErrInvalidHook)
		}
		return s.indexer.CaptureHookFile(payload.AgentID, payload.Path, ts, payload.Seq)
	case "command":
		if strings.TrimSpace(payload.Command) == "" {
			return fmt.Errorf("%w: command is required for command event", state.ErrInvalidHook)
		}
		return s.indexer.CaptureHookCommand(payload.AgentID, payload.Command, ts, payload.ToolCallID, payload.Seq)
	default:
		return fmt.Errorf("%w: invalid event", state.ErrInvalidHook)
	}
}

func writeHookError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, hookErrorBody{Error: code, Message: message})
}
