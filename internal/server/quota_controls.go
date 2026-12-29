package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	quotaControlRequestLimit  = 1 << 20
	quotaControlResponseLimit = 2 << 20
)

// quotaControlResponse buffers the small JSON response until its owner mutation
// and the captured quota CAS have both completed.
type quotaControlResponse struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	tooLarge bool
	// replay marks an answer for input an earlier request already accepted. It
	// is not a new manual instruction, so whatever that input's delivery reads
	// as now, it supersedes no schedule (FS-01.R43).
	replay bool
}

func newQuotaControlResponse() *quotaControlResponse {
	return &quotaControlResponse{header: make(http.Header)}
}

func (w *quotaControlResponse) Header() http.Header { return w.header }
func (w *quotaControlResponse) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *quotaControlResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.body.Len()+len(p) > quotaControlResponseLimit {
		w.tooLarge = true
		return len(p), nil
	}
	return w.body.Write(p)
}
func (w *quotaControlResponse) flush(dst http.ResponseWriter) {
	for key, values := range w.header {
		for _, value := range values {
			dst.Header().Add(key, value)
		}
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	dst.WriteHeader(status)
	_, _ = dst.Write(w.body.Bytes())
}

type quotaControlCapture func(*http.Request) ([]state.QuotaControlSnapshot, error)

func (s *Server) quotaControlHandler(capture quotaControlCapture, next http.Handler, ownerScope ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, id := "agent", r.PathValue("id")
		if len(ownerScope) > 0 {
			scope = ownerScope[0]
			if scope == "project" {
				id = r.PathValue("project")
			}
		}
		snapshots, release, ae := s.quota.BeginManualControl(scope, id, func() ([]state.QuotaControlSnapshot, error) {
			return capture(r)
		})
		if ae != nil {
			writeAPIError(w, ae)
			return
		}
		defer release()
		buffer := newQuotaControlResponse()
		next.ServeHTTP(buffer, r)
		if buffer.status >= 200 && buffer.status < 300 {
			if buffer.replay {
				snapshots = nil
			}
			if err := s.quota.CancelSnapshots(snapshots); err != nil {
				writeAPIError(w, apiError(runtime.CodeInternal, fmt.Sprintf("action applied but quota schedule could not be invalidated: %v", err)))
				return
			}
			if buffer.tooLarge {
				writeAPIError(w, apiError(runtime.CodeInternal, "action applied but response exceeded the buffered response limit"))
				return
			}
		}
		buffer.flush(w)
	})
}

func (s *Server) quotaAgentCapture(r *http.Request) ([]state.QuotaControlSnapshot, error) {
	return s.quota.CaptureAgent(r.PathValue("id"))
}

func (s *Server) quotaProjectCapture(r *http.Request) ([]state.QuotaControlSnapshot, error) {
	return s.quota.CaptureProject(r.PathValue("project"))
}

func (s *Server) quotaOwnerCapture(owner func(*http.Request) state.QuotaOwner) quotaControlCapture {
	return func(r *http.Request) ([]state.QuotaControlSnapshot, error) {
		return s.quota.CaptureOwner(owner(r))
	}
}

func (s *Server) wrapQuotaControl(pattern string, next http.Handler) http.Handler {
	var capture quotaControlCapture
	var scope []string
	switch pattern {
	case "POST /api/sessions/{id}/prompt", "POST /api/sessions/{id}/steer",
		"POST /api/sessions/{id}/resume", "POST /api/sessions/{id}/switch-runtime", "POST /api/sessions/{id}/archive":
		capture = s.quotaAgentCapture
	case "POST /api/sessions/{id}/cancel":
		turnControl := s.quotaControlHandler(s.quotaAgentCapture, next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(io.LimitReader(r.Body, quotaControlRequestLimit+1))
			if err != nil {
				writeAPIError(w, apiError(runtime.CodeValidation, "cancel body could not be read"))
				return
			}
			if len(body) > quotaControlRequestLimit {
				writeAPIError(w, apiError(runtime.CodeValidation, "request body exceeds size limit"))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var request struct {
				Target string `json:"target"`
			}
			if json.Unmarshal(body, &request) == nil && request.Target == "turn" {
				turnControl.ServeHTTP(w, r)
				return
			}
			// The explicit quota target already arbitrates by exact episode
			// and revision under configMu. Let it invalidate a pending Resume.
			next.ServeHTTP(w, r)
		})
	case "POST /api/projects/{project}/archive":
		capture = s.quotaProjectCapture
		scope = []string{"project"}
	case "DELETE /api/tasks/{id}", "POST /api/tasks/{id}/cancel", "POST /api/tasks/{id}/result", "POST /api/tasks/{id}/retry", "POST /api/tasks/{id}/rearm":
		scope = []string{"task"}
		capture = s.quotaOwnerCapture(func(r *http.Request) state.QuotaOwner {
			return state.QuotaOwner{Kind: "task", TaskID: r.PathValue("id")}
		})
	case "DELETE /api/pipeline-runs/{id}", "POST /api/pipeline-runs/{id}/stop", "POST /api/pipeline-runs/{id}/continue",
		"POST /api/pipeline-runs/{id}/retry", "POST /api/pipeline-runs/{id}/replace":
		scope = []string{"pipeline"}
		capture = func(r *http.Request) ([]state.QuotaControlSnapshot, error) {
			return s.stateStore.SnapshotQuotaOwnerID("pipeline", "run_id", r.PathValue("id"))
		}
	case "DELETE /api/think-tanks/{id}", "POST /api/think-tanks/{id}/pause",
		"POST /api/think-tanks/{id}/resume", "POST /api/think-tanks/{id}/end", "POST /api/think-tanks/{id}/retry":
		scope = []string{"room"}
		capture = func(r *http.Request) ([]state.QuotaControlSnapshot, error) {
			return s.stateStore.SnapshotQuotaOwnerID("room", "room_id", r.PathValue("id"))
		}
	default:
		return next
	}
	return s.quotaControlHandler(capture, next, scope...)
}
