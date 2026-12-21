package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// Browser diagnostics carry only allowlisted words: no console text, path,
// stack or page content ever reaches the log (TS-03.R92, INV §22).
var (
	browserDiagReasons = map[string]bool{"error": true, "unhandled_rejection": true, "render_error": true, "shell_missing": true,
		"attachment_refused": true, "send_failed": true}
	// Typed detail is required by, and allowed only with, the reason it names.
	browserDiagFailures = map[string]map[string]bool{
		"attachment_refused": {"directory": true, "unreadable": true},
		"send_failed":        {"attachment_unreadable": true, "transport": true},
	}
	browserDiagOperations = map[string]bool{"prompt": true, "steer": true, "queue_edit": true}
	browserDiagRoutes  = map[string]bool{
		"dashboard": true, "project": true, "agent": true, "think_tank": true, "archive": true,
		"pipelines": true, "tasks": true, "settings": true, "other": true,
	}
	browserDiagMounts = map[string]bool{"mounted": true, "missing": true}
	browserDiagVisit  = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
)

// browserDiagPerMinute bounds what a misbehaving page can write to the log.
const browserDiagPerMinute = 30

type browserDiagLimiter struct {
	mu     sync.Mutex
	window time.Time
	count  int
}

func (l *browserDiagLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.window) >= time.Minute {
		l.window, l.count = now, 0
	}
	l.count++
	return l.count <= browserDiagPerMinute
}

type browserDiagnostic struct {
	Reason     string `json:"reason"`
	RouteKind  string `json:"route_kind"`
	MountState string `json:"mount_state"`
	VisitID    string `json:"visit_id"`
	Failure    string `json:"failure"`
	Operation  string `json:"operation"`
	RequestID  string `json:"request_id"`
}

func (d browserDiagnostic) valid() bool {
	if !browserDiagReasons[d.Reason] || !browserDiagRoutes[d.RouteKind] || !browserDiagMounts[d.MountState] || !browserDiagVisit.MatchString(d.VisitID) {
		return false
	}
	failures, typed := browserDiagFailures[d.Reason]
	if !typed {
		return d.Failure == "" && d.Operation == "" && d.RequestID == ""
	}
	if !failures[d.Failure] || d.RequestID != "" && !validRequestID(d.RequestID) {
		return false
	}
	if d.Reason == "send_failed" {
		return browserDiagOperations[d.Operation]
	}
	return d.Operation == "" && d.RequestID == ""
}

// handleBrowserDiagnostic records one desktop browser failure in the dashboard
// log (TS-01.R15). Desktop-only: the phone allowlist does not name it.
func (s *Server) handleBrowserDiagnostic(w http.ResponseWriter, r *http.Request) {
	var body browserDiagnostic
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid diagnostic")
		return
	}
	if !body.valid() {
		writeError(w, http.StatusBadRequest, "invalid diagnostic")
		return
	}
	if s.browserDiag.allow(time.Now()) {
		attrs := []any{"reason", body.Reason, "route_kind", body.RouteKind, "mount_state", body.MountState, "visit_id", body.VisitID}
		if body.Failure != "" {
			attrs = append(attrs, "failure", body.Failure)
		}
		if body.Operation != "" {
			attrs = append(attrs, "operation", body.Operation)
		}
		if body.RequestID != "" {
			attrs = append(attrs, "request_id", body.RequestID)
		}
		s.log.Warn("browser diagnostic", attrs...)
	}
	w.WriteHeader(http.StatusNoContent)
}
