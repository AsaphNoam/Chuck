package server

import (
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/coder/websocket"
)

// setAntigravityTerminalEvidence installs one evidence source for display,
// admission and the terminal runtime. Only fixtures call it.
func (s *Server) setAntigravityTerminalEvidence(e terminal.AntigravityEvidence) {
	s.antigravityTerminal = e
	if s.terminal != nil {
		s.terminal.SetAntigravityEvidence(e)
	}
}

func (s *Server) antigravityTerminalVerdict(item, model, driver string, operation terminal.Operation) terminal.Verdict {
	verdict, _ := terminal.Eligibility(s.antigravityTerminal, item, model, effectiveTerminalDriver(driver), operation)
	return verdict
}

func (s *Server) antigravityTerminalRefusal(item, model, driver string, operation terminal.Operation) *runtime.APIError {
	verdict := s.antigravityTerminalVerdict(item, model, driver, operation)
	if verdict.Available {
		return nil
	}
	return apiError(runtime.CodeTerminalUnavailable, verdict.Reason)
}

type terminalOperations map[terminal.Operation]terminal.Verdict

func (s *Server) antigravityTerminalOperations(item, model, driver string) terminalOperations {
	operations := terminalOperations{}
	for _, op := range []terminal.Operation{terminal.Launch, terminal.Resume, terminal.ChatToTerminal, terminal.TerminalToChat} {
		operations[op] = s.antigravityTerminalVerdict(item, model, driver, op)
	}
	return operations
}

func (s *Server) terminalAdmission(item, model, backendType string, operation terminal.Operation, driver string) *runtime.APIError {
	if backendType == "antigravity-acp" {
		if ae := s.antigravityTerminalRefusal(item, model, driver, operation); ae != nil {
			return ae
		}
		return validateTerminalDriver(effectiveTerminalDriver(driver))
	}
	if !backend.SupportsTerminal(backendType) {
		return apiError(runtime.CodeTerminalUnavailable, backendType+" terminal has no verified hook-registration or CLI launch path")
	}
	return validateTerminalDriver(driver)
}

// admitAntigravityTerminal is the lifecycle claim's verdict. It stamps the
// admitted operation and exact selection, which the runtime re-resolves
// from the same evidence before any process starts. A selection admitted by
// an earlier preflight must still be the current one.
func (s *Server) admitAntigravityTerminal(spec *runtime.LaunchSpec, fresh bool) *runtime.APIError {
	if spec.Agent.Interface != "terminal" || spec.BackendType != "antigravity-acp" {
		return nil
	}
	op := terminal.Operation(spec.TerminalOperation)
	if fresh {
		op = terminal.Launch
	} else if op == "" {
		op = terminal.Resume
	}
	driver := effectiveTerminalDriver(spec.Driver)
	verdict, selected := terminal.Eligibility(s.antigravityTerminal, spec.Agent.Backend, spec.Agent.Model, driver, op)
	if !verdict.Available {
		return apiError(runtime.CodeTerminalUnavailable, verdict.Reason)
	}
	key := terminal.AdmissionKey(op, selected)
	if spec.TerminalAdmission != "" && spec.TerminalAdmission != key {
		return apiError(runtime.CodeTerminalUnavailable, "The Antigravity terminal selection changed after preflight.")
	}
	spec.TerminalOperation, spec.TerminalAdmission = string(op), key
	return nil
}

// antigravitySwitchAdmission admits the exact Switch direction on the
// resolved drivers and the restore plan for an Antigravity terminal source.
// It returns the admitted target selection for the lifecycle claim.
func (s *Server) antigravitySwitchAdmission(source, target state.Agent, sourceDriver, targetDriver string, primer bool) (string, *runtime.APIError) {
	sourceTerminal := source.Interface == "terminal" && s.backendType(source.Backend) == "antigravity-acp"
	targetTerminal := target.Interface == "terminal" && s.backendType(target.Backend) == "antigravity-acp"
	if !sourceTerminal && !targetTerminal {
		return "", nil
	}
	// FS-09.R97: cross-backend or primer handoffs stay excluded.
	if source.Backend != target.Backend || primer {
		return "", apiError(runtime.CodeTerminalUnavailable, "An Antigravity terminal Switch keeps the same backend item and native conversation.")
	}
	var key string
	admit := func(item, model, driver string, op terminal.Operation) *runtime.APIError {
		verdict, selected := terminal.Eligibility(s.antigravityTerminal, item, model, effectiveTerminalDriver(driver), op)
		if !verdict.Available {
			return apiError(runtime.CodeTerminalUnavailable, verdict.Reason)
		}
		if op != terminal.TerminalToChat {
			key = terminal.AdmissionKey(op, selected)
		}
		return nil
	}
	switch {
	case sourceTerminal && target.Interface == "chat":
		if ae := admit(source.Backend, source.Model, sourceDriver, terminal.TerminalToChat); ae != nil {
			return "", ae
		}
	case targetTerminal && source.Interface == "chat":
		if ae := admit(target.Backend, target.Model, targetDriver, terminal.ChatToTerminal); ae != nil {
			return "", ae
		}
	case targetTerminal:
		if ae := admit(target.Backend, target.Model, targetDriver, terminal.Resume); ae != nil {
			return "", ae
		}
	}
	if sourceTerminal {
		// A failed cutover restores this source through a terminal Resume.
		target := key
		verdict, _ := terminal.Eligibility(s.antigravityTerminal, source.Backend, source.Model, effectiveTerminalDriver(sourceDriver), terminal.Resume)
		if !verdict.Available {
			return "", apiError(runtime.CodeTerminalUnavailable, "cannot restore source: "+verdict.Reason)
		}
		key = target
	}
	return key, nil
}

func effectiveTerminalDriver(driver string) string {
	if driver == "" {
		return "xterm"
	}
	return driver
}

// validateTerminalDriver returns a 422 terminal_unavailable APIError when an
// explicitly requested terminal driver is unavailable on this host (§3.5). The
// empty driver (the always-available xterm default) passes. Used by both the
// launch and switch-runtime paths so the two agree on driver honesty.
func validateTerminalDriver(driver string) *runtime.APIError {
	caps := terminal.Probe()
	if caps.DriverAvailable(driver) {
		return nil
	}
	return apiError(runtime.CodeTerminalUnavailable, terminalDriverReason(caps, driver))
}

// terminalDriverReason returns the UI-facing reason an unavailable driver was
// rejected, preferring the capability probe's own reason for iterm2 (§3.5).
func terminalDriverReason(caps terminal.Capabilities, driver string) string {
	switch driver {
	case "iterm2":
		if r := caps.Terminal.Drivers.ITerm2.Reason; r != "" {
			return r
		}
		return "iTerm2 driver is not available on this host"
	case "tmux":
		return "tmux is not installed on this host"
	default:
		return "unknown terminal driver: " + driver
	}
}

// handleCapabilities implements GET /api/capabilities (techspec §8.5): which
// terminal drivers this host can use. The xterm default is always available, so
// the terminal interface is never globally disabled; tmux/iTerm2 are reported
// per-host so the UI can disable unavailable optional drivers.
// It also reports the local Finder reveal host action (TS-03.R94).
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		terminal.Capabilities
		AntigravityTerminal map[string]terminalOperations `json:"antigravity_terminal"`
		RevealInFinder      bool                          `json:"reveal_in_finder"`
	}{
		Capabilities: terminal.Probe(), RevealInFinder: revealSupported,
		AntigravityTerminal: map[string]terminalOperations{
			"xterm":  s.antigravityTerminalOperations("", "", "xterm"),
			"tmux":   s.antigravityTerminalOperations("", "", "tmux"),
			"iterm2": s.antigravityTerminalOperations("", "", "iterm2"),
		},
	})
}

// handleTerminalWS implements GET /api/sessions/{id}/terminal/ws (techspec
// §3.4): the PTY↔WebSocket bridge for a terminal agent's xterm.js panel.
// Keystrokes flow browser→PTY master, PTY output flows back as frames, and
// {cols,rows} control frames resize the PTY.
func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.terminal == nil {
		writeAPIError(w, apiError(runtime.CodeNotImplemented, "terminal runtime unavailable"))
		return
	}
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	// Resolve the agent's live PTY before upgrading, so a non-terminal or
	// stopped agent gets a clean JSON error instead of a half-open socket.
	conn, err := s.terminal.Bridge(id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no terminal bridge for agent: "+id))
		return
	}

	// Origin enforcement happens in the localOnly guard (security.go) that
	// wraps the whole mux: a cross-origin handshake is rejected with 403 before
	// this handler runs. Skip the library's own check, which compares the
	// Origin host to r.Host and would wrongly reject the allowed local Vite
	// dev origin (localhost:5173 vs 127.0.0.1:4317).
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		s.log.Debug("terminal ws accept failed", "agent", id, "err", err)
		_ = conn.Close() // unsubscribe from the hub so the accept-error path leaks no subscriber
		return           // Accept already wrote the failure response
	}
	// Bridge owns the conn for its lifetime and closes it on return.
	_ = terminal.ServeWS(r.Context(), ws, conn)
}
