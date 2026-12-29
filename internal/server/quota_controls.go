package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/quota"
	"github.com/AsaphNoam/Chuck/internal/runtime"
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

func (s *Server) quotaControlHandler(scope quota.ControlScope, pathField string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snapshots, release, ae := s.quota.BeginManualControl(scope, r.PathValue(pathField))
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

func (s *Server) wrapQuotaControl(pattern string, next http.Handler) http.Handler {
	switch pattern {
	case "POST /api/sessions/{id}/prompt", "POST /api/sessions/{id}/steer",
		"POST /api/sessions/{id}/resume", "POST /api/sessions/{id}/switch-runtime", "POST /api/sessions/{id}/archive":
		return s.quotaControlHandler(quota.ControlAgent, "id", next)
	case "POST /api/sessions/{id}/cancel":
		turnControl := s.quotaControlHandler(quota.ControlAgent, "id", next)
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
		return s.quotaControlHandler(quota.ControlProject, "project", next)
	case "DELETE /api/tasks/{id}", "POST /api/tasks/{id}/cancel", "POST /api/tasks/{id}/result", "POST /api/tasks/{id}/retry", "POST /api/tasks/{id}/rearm":
		return s.quotaControlHandler(quota.ControlTask, "id", next)
	case "DELETE /api/pipeline-runs/{id}", "POST /api/pipeline-runs/{id}/stop", "POST /api/pipeline-runs/{id}/continue",
		"POST /api/pipeline-runs/{id}/retry", "POST /api/pipeline-runs/{id}/replace":
		return s.quotaControlHandler(quota.ControlPipeline, "id", next)
	case "DELETE /api/think-tanks/{id}", "POST /api/think-tanks/{id}/pause",
		"POST /api/think-tanks/{id}/resume", "POST /api/think-tanks/{id}/end", "POST /api/think-tanks/{id}/retry":
		return s.quotaControlHandler(quota.ControlRoom, "id", next)
	default:
		return next
	}
}
