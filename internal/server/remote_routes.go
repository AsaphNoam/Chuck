package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/remote"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"golang.org/x/sys/unix"
)

// remoteAllowed is the tailnet listener's allowlist over the loopback route
// inventory (TS-13.R5). A value lists the only JSON body fields the phone may
// send (TS-13.R6); nil means the body is not filtered.
var remoteAllowed = map[string][]string{
	"GET /api/health":         nil,
	"GET /api/capabilities":   nil,
	"GET /api/events":         nil,
	"GET /api/config":         nil,
	"PUT /api/config":         {"appearance_skin"},
	"GET /api/projects":       nil,
	"GET /api/roles":          nil,
	"GET /api/pipelines":      nil,
	"GET /api/pipelines/{id}": nil,

	"GET /api/sessions":                 nil,
	"POST /api/sessions":                {"role", "project", "name", "group", "backend", "model", "effort", "fast"},
	"GET /api/sessions/{id}":            nil,
	"GET /api/sessions/{id}/transcript": nil,
	"POST /api/sessions/{id}/prompt":    nil,
	"GET /api/sessions/{id}/prompt":     nil,
	"DELETE /api/sessions/{id}/prompt":  nil,
	// Paired phones edit queued chat entries (TS-13.R34).
	"PATCH /api/sessions/{id}/prompt":                               nil,
	"POST /api/sessions/{id}/steer":                                 nil,
	"POST /api/sessions/{id}/cancel":                                nil,
	"POST /api/sessions/{id}/stop":                                  nil,
	"POST /api/sessions/{id}/rename":                                {"name"},
	"POST /api/sessions/{id}/opened":                                {"replied_at"},
	"POST /api/sessions/{id}/clone":                                 nil,
	"GET /api/sessions/{id}/side-chats":                             nil,
	"GET /api/sessions/{id}/side-chats/preflight":                   nil,
	"POST /api/sessions/{id}/side-chats":                            {"command_id", "plan_id", "route", "message", "start_with_status", "annotation"},
	"GET /api/sessions/{id}/side-chats/commands/{command}":          nil,
	"POST /api/sessions/{id}/side-chats/commands/{command}/dismiss": nil,
	"GET /api/sessions/{id}/side-chat":                              nil,
	"POST /api/sessions/{id}/side-chat/follow":                      {"command_id", "link_version", "enabled"},
	"POST /api/sessions/{id}/side-chat/accept-revision":             {"command_id", "link_version"},
	"POST /api/sessions/{id}/side-chat/status":                      {"command_id", "link_version"},
	"POST /api/sessions/{id}/side-chat/cancel-status":               {"command_id", "link_version", "request_id"},
	"POST /api/sessions/{id}/side-chat/promote":                     {"command_id", "link_version"},
	"POST /api/sessions/{id}/archive":                               nil,
	"POST /api/sessions/{id}/switch-runtime":                        {"backend", "model", "effort"},
	"POST /api/sessions/{id}/session-config":                        {"effort", "fast"},
	"GET /api/sessions/{id}/files":                                  nil,
	"GET /api/sessions/{id}/commands":                               nil,
	// Live command suggestions for the phone composer (FS-20.R57, TS-13.R32).
	"GET /api/sessions/{id}/available-commands":          nil,
	"GET /api/sessions/{id}/file":                        nil,
	"GET /api/sessions/{id}/image":                       nil,
	"GET /api/sessions/{id}/attachments/{attachment_id}": nil,
	"POST /api/sessions/{id}/resume":                     nil,
	"POST /api/sessions/{id}/permission":                 nil,
	// Agent questions under the same guard as approvals (TS-13.R33).
	"POST /api/sessions/{id}/question":             nil,
	"GET /api/sessions/{id}/question":              nil,
	"POST /api/sessions/{id}/background-task-stop": {"task_id", "activity_id", "generation"},
	"POST /api/sessions/{id}/identity":             {"group"},
	// Diff-line annotate-and-assign (FS-20.R32, TS-13.R16); nested anchors,
	// limits, and targets are validated by the shared FS-13 handler.
	"POST /api/sessions/{id}/annotations":          {"annotations", "overall_instruction", "target", "command_id", "omit_source_record"},
	"POST /api/sessions/{id}/annotations/validate": {"annotations", "overall_instruction", "target", "command_id", "omit_source_record"},

	"GET /api/pipeline-runs":                      nil,
	"POST /api/pipeline-runs":                     {"request_id", "template_id", "display_name", "project", "goal", "inputs", "orchestrator", "dedicated_assignments", "think_tank_assignments", "acknowledge_shared_workspace", "workspace"},
	"GET /api/pipeline-runs/{id}":                 nil,
	"POST /api/pipeline-runs/{id}/continue":       nil,
	"POST /api/pipeline-runs/{id}/retry":          nil,
	"POST /api/pipeline-runs/{id}/replace":        {"revision", "orchestrator"},
	"POST /api/pipeline-runs/{id}/repair-cleanup": nil,
	"POST /api/pipeline-runs/{id}/stop":           nil,
	"POST /api/projects/{project}/groups/stop":    {"group"},
	"POST /api/projects/{project}/groups/archive": {"group", "expected_agent_ids"},
}

// remoteDenied names every loopback route deliberately unreachable from a
// phone. The inventory test fails when a route is in neither set (INV §10).
var remoteDenied = map[string]bool{
	"PUT /api/sessions/{id}/file": true,
	// Last-message Edit belongs to the local operator; the phone gains no
	// message actions (FS-01.R61, TS-03.R90).
	"POST /api/sessions/{id}/edit-last": true, "GET /api/sessions/{id}/edit-last/{request_id}": true,
	"POST /api/sessions/{id}/edit-last/{request_id}/acknowledge":       true,
	"PUT /api/think-tanks/{id}/sources/{source_id}/file":               true,
	"POST /api/sessions/{id}/file/open-browser":                        true,
	"POST /api/think-tanks/{id}/sources/{source_id}/file/open-browser": true,
	// Group rename and order are desktop header actions (TS-03.R98, R102).
	"POST /api/projects/{project}/groups/rename": true, "PUT /api/projects/{project}/groups/order": true,
	// The project file browser is desktop-only (FS-11.R13, TS-05.R30).
	"GET /api/projects/{project}/resource-files": true, "GET /api/projects/{project}/resource-file": true,
	// Finder reveal acts on the Mac; only a local menu selection invokes it (TS-05.R31).
	"POST /api/projects/{project}/resource-file/reveal-in-finder": true,
	"POST /api/sessions/{id}/file/reveal-in-finder":               true,
	"POST /api/roles": true, "PUT /api/roles/{role}": true, "DELETE /api/roles/{role}": true,
	"POST /api/projects": true, "PUT /api/projects/{project}": true, "DELETE /api/projects/{project}": true,
	// The backend catalog carries backend and model env, which may hold keys.
	"GET /api/backends": true, "POST /api/backends": true, "PUT /api/backends": true,
	// Provider refresh executes a desktop CLI and reports paths (TS-03.R53).
	"POST /api/backends/{id}/refresh-provider": true,
	"GET /api/remote":                          true, "PUT /api/remote": true,
	// Think Tank rooms have no phone UI (FS-21.R40, TS-14.R11).
	"GET /api/think-tanks": true, "POST /api/think-tanks": true, "GET /api/think-tanks/{id}": true,
	"DELETE /api/think-tanks/{id}": true, "GET /api/think-tanks/{id}/entries": true,
	"GET /api/think-tanks/{id}/activity": true, "GET /api/think-tanks/{id}/files": true,
	"GET /api/think-tanks/{id}/commands": true, "GET /api/think-tanks/{id}/sources/{source_id}/file": true,
	"POST /api/think-tanks/{id}/messages": true, "POST /api/think-tanks/{id}/annotations": true,
	"POST /api/think-tanks/{id}/pause": true, "POST /api/think-tanks/{id}/resume": true,
	"POST /api/think-tanks/{id}/end": true, "POST /api/think-tanks/{id}/retry": true,
	"POST /api/think-tanks/{id}/participants/{agent_id}/turn-limit": true,
	"GET /api/think-tank-templates":                                 true, "POST /api/think-tank-templates": true,
	"GET /api/think-tank-templates/{id}":        true,
	"GET /api/sessions/{id}/think-tank-results": true,
	// Retained pipeline workspace management and checkout removal are desktop
	// actions (FS-14.R96, TS-09.R65); run detail carries status to the phone.
	"GET /api/pipeline-workspaces": true, "GET /api/pipeline-workspaces/{id}": true,
	"POST /api/pipeline-workspaces/{id}/remove": true, "POST /api/pipeline-workspaces/preview": true,
	// Follow-ups are desktop-only in their first delivery (TS-16.R9).
	"GET /api/follow-ups": true, "POST /api/follow-ups": true,
	"GET /api/follow-ups/{id}": true, "PATCH /api/follow-ups/{id}": true,
	"GET /api/follow-ups/{id}/sources/{source}/match": true,
	"GET /api/follow-ups/collections":                 true, "GET /api/follow-ups/revisits": true,
	"POST /api/follow-ups/revisits": true, "DELETE /api/follow-ups/revisits/{request_id}": true,
	// Permission modes are a desktop chat-header control (FS-03.R88).
	"GET /api/sessions/{id}/modes": true, "POST /api/sessions/{id}/mode": true,
	"POST /api/remote/pairings": true, "POST /api/remote/pairings/{id}/allow": true,
	"POST /api/remote/pairings/{id}/decline": true, "GET /api/remote/devices": true,
	"PATCH /api/remote/devices/{id}": true, "DELETE /api/remote/devices/{id}": true,
	"GET /api/layout": true, "PUT /api/layout": true,
	"POST /api/directory-picker": true, "POST /api/hook": true, "POST /api/diagnostics/browser": true,
	"GET /api/archive": true, "GET /api/archive/projects/{project}": true,
	"GET /api/sessions/{id}/search-match":  true,
	"POST /api/projects/{project}/archive": true, "POST /api/projects/{project}/restore": true,
	"POST /api/projects/{project}/worktree-fork": true, "GET /api/projects/{project}/worktree": true,
	"GET /api/pipeline-proposals": true, "POST /api/pipeline-proposals/{id}/decline": true,
	"DELETE /api/pipeline-proposals/{id}": true,
	"POST /api/pipelines":                 true, "POST /api/pipelines/validate": true,
	"PUT /api/pipelines/{id}": true, "DELETE /api/pipelines/{id}": true,
	"DELETE /api/pipeline-runs/{id}": true,
	"GET /api/tasks":                 true, "POST /api/tasks": true, "GET /api/tasks/{id}": true,
	"DELETE /api/tasks/{id}": true, "POST /api/tasks/{id}/cancel": true,
	"POST /api/tasks/{id}/result": true, "POST /api/tasks/{id}/retry": true,
	"POST /api/tasks/{id}/rearm": true,
	"POST /api/signals":          true,
	// Schedules have no phone UI (FS-16.R56; ready-change scope).
	"GET /api/schedules": true, "POST /api/schedules": true, "GET /api/schedules/{id}": true,
	"PUT /api/schedules/{id}": true, "DELETE /api/schedules/{id}": true,
	"POST /api/schedules/{id}/pause": true, "POST /api/schedules/{id}/resume": true,
	"POST /api/sessions/{id}/restore":    true,
	"GET /api/sessions/{id}/file-search": true,
	"GET /api/sessions/{id}/messages":    true,
	"GET /api/config-sources":            true, "POST /api/config-sources/preview": true,
	"PUT /api/config-sources/{backend_id}": true, "POST /api/config-sources/{backend_id}/refresh": true,
	"DELETE /api/config-sources/{backend_id}": true,
	"GET /api/sessions/{id}/terminal/ws":      true,
	"POST /mcp":                               true, "GET /mcp": true, "DELETE /mcp": true,
	"POST /mcp/sidecar": true, "GET /mcp/sidecar": true, "DELETE /mcp/sidecar": true,
	// Loopback catch-alls and the desktop bundle; the tailnet mux has its own.
	"GET /api/": true, "OPTIONS /": true, "GET /": true,
}

// Remote error codes (TS-13.R4–R8).
const (
	codeRemoteRouteNotAvailable = "remote_route_not_available"
	codeRemoteFieldNotAllowed   = "remote_field_not_allowed"
	codeRemoteUnpaired          = "remote_unpaired"
	codeRemoteDeviceMismatch    = "remote_device_mismatch"
	codeRemoteForbidden         = "remote_forbidden"
	codeRemoteBodyTooLarge      = "remote_body_too_large"
	codeRemoteFileNotTracked    = "remote_file_not_tracked"
)

// remoteDeviceCookie is the phone's credential cookie (TS-13.R7).
const remoteDeviceCookie = "__Host-remote_device"

const (
	remoteCookieMaxAge   = 400 * 24 * time.Hour
	remoteCookieReissue  = 24 * time.Hour
	remoteLastSeenPeriod = time.Minute
	remoteBodyLimit      = 1 << 20
)

func writeRemoteError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg, "details": map[string]any{}}})
}

type remoteCtxKey struct{}

// remoteRequest is what the tailnet chain attaches to a request context.
type remoteRequest struct {
	peer   remote.Peer
	device *state.RemoteDevice
}

// remoteFrom reports the tailnet identity of a request, or nil on loopback.
func remoteFrom(ctx context.Context) *remoteRequest {
	rr, _ := ctx.Value(remoteCtxKey{}).(*remoteRequest)
	return rr
}

// remoteDevices tracks each paired device's open requests so revoke and unpair
// can end them, plus the bounded per-device write throttles (TS-13.R7, R9).
type remoteDevices struct {
	mu       sync.Mutex
	open     map[string]map[*int]context.CancelFunc
	lastSeen map[string]time.Time
	issued   map[string]time.Time
}

func newRemoteDevices() *remoteDevices {
	return &remoteDevices{
		open:     map[string]map[*int]context.CancelFunc{},
		lastSeen: map[string]time.Time{},
		issued:   map[string]time.Time{},
	}
}

// admit registers a request while holding the same boundary used by end, then
// revalidates the credential. A revoke that deleted the row before admission is
// observed by valid; a revoke after admission finds and cancels the request.
func (d *remoteDevices) admit(ctx context.Context, id string, valid func() error) (context.Context, func(), error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := valid(); err != nil {
		return ctx, func() {}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	key := new(int)
	if d.open[id] == nil {
		d.open[id] = map[*int]context.CancelFunc{}
	}
	d.open[id][key] = cancel
	return ctx, func() {
		cancel()
		d.mu.Lock()
		delete(d.open[id], key)
		if len(d.open[id]) == 0 {
			delete(d.open, id)
		}
		d.mu.Unlock()
	}, nil
}

// end cancels every open request of a removed device and drops its throttles.
func (d *remoteDevices) end(id string) {
	d.mu.Lock()
	cancels := d.open[id]
	delete(d.open, id)
	delete(d.lastSeen, id)
	delete(d.issued, id)
	d.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// endAll cancels every open remote request (remote control turned off).
func (d *remoteDevices) endAll() {
	d.mu.Lock()
	ids := make([]string, 0, len(d.open))
	for id := range d.open {
		ids = append(ids, id)
	}
	d.mu.Unlock()
	for _, id := range ids {
		d.end(id)
	}
}

// due reports whether a throttled per-device action should run now.
func (d *remoteDevices) due(m map[string]time.Time, id string, now time.Time, period time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if last, ok := m[id]; ok && now.Sub(last) < period {
		return false
	}
	m[id] = now
	return true
}

func hashRemoteToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func setRemoteDeviceCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: remoteDeviceCookie, Value: token, Path: "/",
		MaxAge: int(remoteCookieMaxAge / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// remoteRoutes builds the tailnet listener's handler: guard → device
// authentication → allowlist → the loopback handlers (TS-13.R4). It never
// passes through localOnly or the loopback CORS middleware (TS-05.R23).
func (s *Server) remoteRoutes(domain string, whois func(context.Context, string) (remote.Peer, error)) http.Handler {
	authed := http.NewServeMux()
	for _, e := range s.routeTable() {
		fields, ok := remoteAllowed[e.pattern]
		if !ok {
			continue
		}
		var h http.Handler = e.handler
		if e.pattern == "POST /api/pipeline-runs" {
			h = s.remotePipelineRuntimeFilter(h)
		}
		if e.pattern == "GET /api/sessions/{id}/file" || e.pattern == "GET /api/sessions/{id}/image" {
			h = s.remoteConversationFileFilter(h)
		}
		if fields != nil {
			h = remoteFieldFilter(fields, h)
		}
		if e.pattern == "POST /api/sessions/{id}/identity" {
			h = remoteRequiredStringField("group", h)
		}
		if e.pattern == "POST /api/sessions/{id}/prompt" {
			h = s.remotePromptBodyFilter(h)
		}
		authed.Handle(e.pattern, remoteProviderErrorFilter(h))
	}
	// Tailnet-only phone routes (TS-03.R46).
	authed.HandleFunc("GET /api/remote/home", s.handleRemoteHome)
	authed.HandleFunc("GET /api/remote/runtime-options", s.handleRemoteRuntimeOptions)
	authed.HandleFunc("GET /api/remote/self", s.handleGetSelf)
	authed.HandleFunc("PUT /api/remote/self/push", s.handlePutSelfPush)
	authed.HandleFunc("DELETE /api/remote/self/push", s.handleDeleteSelfPush)
	authed.HandleFunc("PATCH /api/remote/self", s.handleRenameSelf)
	authed.HandleFunc("DELETE /api/remote/self", s.handleUnpairSelf)
	authed.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeRemoteError(w, http.StatusNotFound, codeRemoteRouteNotAvailable, "this action is only available on the "+hostNoun)
	})

	// Pairing is the only unauthenticated non-static surface (TS-13.R8).
	outer := http.NewServeMux()
	outer.HandleFunc("POST /api/remote/pair", s.handlePairClaim)
	outer.HandleFunc("GET /api/remote/pair/{pending_id}", s.handlePairWait)
	// Everything under /api/ needs a paired device. Other GETs are the phone
	// app itself, which an unpaired device may load to learn it must pair
	// (FS-20.R7); it carries no agent, task, project, or transcript data.
	bounded := remoteBodyFilter(authed)
	api := s.remoteAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The matched prompt route bounds its own body after the mux has
		// populated the conversation ID.
		if _, pattern := authed.Handler(r); pattern == "POST /api/sessions/{id}/prompt" {
			authed.ServeHTTP(w, r)
			return
		}
		bounded.ServeHTTP(w, r)
	}))
	static := s.phoneStaticHandler()
	outer.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/"):
			api.ServeHTTP(w, r)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			static.ServeHTTP(w, r)
		default:
			writeRemoteError(w, http.StatusNotFound, codeRemoteRouteNotAvailable, "this action is only available on the "+hostNoun)
		}
	})
	return s.remoteRequestLog(s.remoteGuard(domain, whois, outer))
}

// remoteRequestLog is requestLog with the pairing wait token redacted from the
// path (TS-13.R12).
func (s *Server) remoteRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/remote/pair/") {
			path = "/api/remote/pair/{pending_id}"
		}
		s.log.Info("remote request", "method", r.Method, "path", path, "status", rec.status,
			"dur_ms", time.Since(start).Milliseconds())
	})
}

// remoteGuard pins Host and Origin to the node's certificate domain and
// requires the peer to be a tailnet device (TS-13.R4).
func (s *Server) remoteGuard(domain string, whois func(context.Context, string) (remote.Peer, error), next http.Handler) http.Handler {
	origin := "https://" + domain
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, port, err := net.SplitHostPort(host); err == nil && port == "443" {
			host = h
		}
		if !strings.EqualFold(host, domain) {
			writeRemoteError(w, http.StatusForbidden, codeRemoteForbidden, "forbidden host")
			return
		}
		o := r.Header.Get("Origin")
		if (o != "" && o != origin) || (o == "" && r.Method != http.MethodGet && r.Method != http.MethodHead) {
			writeRemoteError(w, http.StatusForbidden, codeRemoteForbidden, "forbidden origin")
			return
		}
		peer, err := whois(r.Context(), r.RemoteAddr)
		if err != nil || peer.StableID == "" {
			writeRemoteError(w, http.StatusForbidden, codeRemoteForbidden, "unknown tailnet device")
			return
		}
		ctx := context.WithValue(r.Context(), remoteCtxKey{}, &remoteRequest{peer: peer})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// remoteAuth admits only a paired device whose credential is bound to the
// requesting tailnet node (TS-13.R7).
func (s *Server) remoteAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr := remoteFrom(r.Context())
		c, err := r.Cookie(remoteDeviceCookie)
		if err != nil || c.Value == "" {
			writeRemoteError(w, http.StatusUnauthorized, codeRemoteUnpaired, "pair this phone from Chuck on your "+hostNoun)
			return
		}
		device, err := s.stateStore.RemoteDeviceByTokenHash(hashRemoteToken(c.Value))
		if errors.Is(err, state.ErrNotFound) {
			writeRemoteError(w, http.StatusUnauthorized, codeRemoteUnpaired, "pair this phone from Chuck on your "+hostNoun)
			return
		}
		if err != nil {
			s.log.Error("remote: read device", "err", err)
			writeRemoteError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if device.NodeStableID != rr.peer.StableID {
			writeRemoteError(w, http.StatusUnauthorized, codeRemoteDeviceMismatch, "this pairing belongs to another device")
			return
		}
		rr.device = &device
		now := time.Now().UTC()
		if s.remoteDevices.due(s.remoteDevices.lastSeen, device.ID, now, remoteLastSeenPeriod) {
			if err := s.stateStore.TouchRemoteDevice(device.ID, now); err != nil && !errors.Is(err, state.ErrNotFound) {
				s.log.Warn("remote: touch device", "err", err)
			}
		}
		// Sliding credential: refresh the cookie's lifetime at most daily so an
		// active phone never reaches the browser's cap (TS-13.R7).
		if s.remoteDevices.due(s.remoteDevices.issued, device.ID, now, remoteCookieReissue) {
			setRemoteDeviceCookie(w, c.Value)
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.log.Info("remote: mutation", "device_id", device.ID, "method", r.Method, "path", r.URL.Path)
		}
		ctx, done, err := s.remoteDevices.admit(r.Context(), device.ID, func() error {
			current, err := s.stateStore.RemoteDeviceByTokenHash(hashRemoteToken(c.Value))
			if err != nil {
				return err
			}
			if current.ID != device.ID || current.NodeStableID != rr.peer.StableID {
				return state.ErrNotFound
			}
			return nil
		})
		if errors.Is(err, state.ErrNotFound) {
			writeRemoteError(w, http.StatusUnauthorized, codeRemoteUnpaired, "pair this phone from Chuck on your "+hostNoun)
			return
		}
		if err != nil {
			s.log.Error("remote: revalidate device", "err", err)
			writeRemoteError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		defer done()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// remoteBodyFilter buffers every authenticated tailnet mutation body up to
// remoteBodyLimit and refuses a larger one before any route filter or handler
// runs (TS-13.R5/R6, INV §16).
func remoteBodyFilter(next http.Handler) http.Handler {
	return remoteBodyFilterOnOverrun(next, nil)
}

func (s *Server) remotePromptBodyFilter(next http.Handler) http.Handler {
	bounded := remoteBodyFilterOnOverrun(next, func(w http.ResponseWriter, r *http.Request) bool {
		requestID := r.Header.Get(draftSendHeader)
		if requestID == "" {
			return false
		}
		return s.recordDraftRefusal(w, r.PathValue("id"), requestID, "message_too_large")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requestID := r.Header.Get(draftSendHeader); requestID != "" {
			if !validRequestID(requestID) {
				writeAPIError(w, apiError(runtime.CodeValidation, "invalid draft Send ID"))
				return
			}
			a, err := s.stateStore.ReadAgent(r.PathValue("id"))
			if errors.Is(err, state.ErrNotFound) {
				writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent"))
				return
			}
			if err != nil {
				writeAPIError(w, apiError(runtime.CodeInternal, "cannot read conversation"))
				return
			}
			if a.Interface != "chat" {
				writeAPIError(w, apiError(runtime.CodeConflict, "draft Send requires a chat agent"))
				return
			}
		}
		bounded.ServeHTTP(w, r)
	})
}

func remoteBodyFilterOnOverrun(next http.Handler, onOverrun func(http.ResponseWriter, *http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if isMultipartMessageRoute(r) {
			r.Body = http.MaxBytesReader(w, r.Body, attachmentRequestLimit)
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, remoteBodyLimit+1))
		if err != nil {
			writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "unreadable request body")
			return
		}
		if len(body) > remoteBodyLimit {
			if onOverrun != nil && onOverrun(w, r) {
				return
			}
			writeRemoteError(w, http.StatusRequestEntityTooLarge, codeRemoteBodyTooLarge, "request body too large")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

// remoteFieldFilter rejects a body carrying any field the phone's forms do not
// set, before any process work (TS-13.R6). remoteBodyFilter has bounded it.
func remoteFieldFilter(allowed []string, next http.Handler) http.Handler {
	ok := map[string]bool{}
	for _, f := range allowed {
		ok[f] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var fields map[string]json.RawMessage
		if err == nil {
			err = json.Unmarshal(body, &fields)
		}
		if err != nil {
			writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "invalid JSON body")
			return
		}
		for name := range fields {
			if !ok[name] {
				writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "field not allowed from a phone: "+name)
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

func remoteRequiredStringField(name string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var fields map[string]json.RawMessage
		var value string
		if err == nil {
			err = json.Unmarshal(body, &fields)
		}
		if err == nil {
			raw, ok := fields[name]
			if !ok || json.Unmarshal(raw, &value) != nil {
				writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "field required from a phone: "+name)
				return
			}
		}
		if err != nil {
			writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "invalid JSON body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

type remoteFileReadKey struct{}

type remoteFileRead struct {
	project      string
	resourcePath string
	parent       *os.File
	path         string
	display      string
	refusal      *runtime.APIError
}

// remoteConversationFileFilter admits project resource links by the agent's
// project and other links by their exact tracked spelling. A tracked path that
// the filesystem resolves into the shared-resource namespace — through a case
// alias or a symlinked ancestor — is held to the resource policy as well
// (TS-13.R22, TS-05.R30). The readers perform filesystem checks after this boundary.
func (s *Server) remoteConversationFileFilter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, path := r.PathValue("id"), r.URL.Query().Get("path")
		refuseResource := func() {
			s.log.Warn("remote resource read refused", "agent_id", id, "code", codeRemoteFileNotTracked)
			writeRemoteError(w, http.StatusNotFound, codeRemoteFileNotTracked, "that file is outside this project's shared folder")
		}
		serveResource := func(project, rel string) {
			read := remoteFileRead{project: project, resourcePath: rel}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteFileReadKey{}, read)))
		}
		parent := filepath.ToSlash(s.configStore.ProjectResourcesRoot()) + "/"
		if strings.HasPrefix(path, parent) || strings.HasPrefix(filepath.ToSlash(filepath.Clean(path)), parent) {
			agent, err := s.stateStore.ReadAgent(id)
			if err != nil && !errors.Is(err, state.ErrNotFound) {
				s.log.Error("remote: resource conversation", "err", err)
				writeRemoteError(w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
			root, rootErr := s.configStore.ProjectResourcesPath(agent.Project)
			rel, ownProject := strings.CutPrefix(path, filepath.ToSlash(root)+"/")
			if err != nil || rootErr != nil || !ownProject {
				refuseResource()
				return
			}
			serveResource(agent.Project, rel)
			return
		}
		tracked, err := s.stateStore.HasTrackedFile(r.Context(), id, path)
		if err != nil {
			s.log.Error("remote: tracked file", "err", err)
			writeRemoteError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		if !tracked {
			writeRemoteError(w, http.StatusNotFound, codeRemoteFileNotTracked, "that file is not tracked by this agent")
			return
		}
		agent, agentErr := s.stateStore.ReadAgent(id)
		snap, snapErr := s.stateStore.ReadSession(id)
		if agentErr != nil || snapErr != nil {
			// The tracked row exists, so the conversation should too; the handler
			// reports a missing row, and a storage fault must not admit the read.
			if (agentErr != nil && !errors.Is(agentErr, state.ErrNotFound)) || (snapErr != nil && !errors.Is(snapErr, state.ErrNotFound)) {
				s.log.Error("remote: tracked file conversation", "agent_err", agentErr, "session_err", snapErr)
				writeRemoteError(w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
		} else {
			resolved, display, ae := resolveFileReadPath(snap.Cwd, path)
			if ae != nil {
				read := remoteFileRead{refusal: ae}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteFileReadKey{}, read)))
				return
			}
			dir, projectDir, rel, inside, err := openTrackedFileParent(s.configStore.ProjectResourcesRoot(), resolved)
			if err != nil {
				read := remoteFileRead{refusal: fileOpenError(err)}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteFileReadKey{}, read)))
				return
			}
			defer dir.Close()
			if inside {
				own, ownErr := s.configStore.ProjectResourcesPath(agent.Project)
				var ownDir unix.Stat_t
				if ownErr != nil || rel == "" || unix.Lstat(own, &ownDir) != nil ||
					ownDir.Mode&unix.S_IFMT != unix.S_IFDIR || ownDir.Dev != projectDir.Dev || ownDir.Ino != projectDir.Ino {
					refuseResource()
					return
				}
				serveResource(agent.Project, rel)
				return
			}
			read := remoteFileRead{parent: dir, path: resolved, display: display}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteFileReadKey{}, read)))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteFileReadKey{}, remoteFileRead{})))
	})
}

// openTrackedFileParent resolves existing directory aliases, then walks the
// resolved components without following links. Namespace classification and
// the returned parent come from the same descriptor walk.
func openTrackedFileParent(resourcesRoot, path string) (parent *os.File, projectDir unix.Stat_t, rel string, inside bool, err error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, projectDir, "", false, err
	}
	var root unix.Stat_t
	rootErr := unix.Stat(resourcesRoot, &root)
	if rootErr != nil && !os.IsNotExist(rootErr) {
		return nil, projectDir, "", false, rootErr
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, projectDir, "", false, err
	}
	var parts []string
	if dir != "/" {
		parts = strings.Split(strings.TrimPrefix(dir, "/"), "/")
	}
	projectIndex := -1
	for i, part := range parts {
		fd, err = openatNoFollow(fd, []string{part}, true)
		if err != nil {
			return nil, projectDir, "", false, err
		}
		var info unix.Stat_t
		if err := unix.Fstat(fd, &info); err != nil {
			unix.Close(fd)
			return nil, projectDir, "", false, err
		}
		if i == projectIndex {
			projectDir = info
		}
		if !inside && rootErr == nil && info.Dev == root.Dev && info.Ino == root.Ino {
			inside = true
			if i+1 < len(parts) {
				projectIndex = i + 1
				rel = filepath.ToSlash(filepath.Join(filepath.Join(parts[i+2:]...), filepath.Base(path)))
			}
		}
	}
	return os.NewFile(uintptr(fd), dir), projectDir, rel, inside, nil
}

func remoteNoFollowFileRead(ctx context.Context) bool {
	_, noFollow := ctx.Value(remoteFileReadKey{}).(remoteFileRead)
	return noFollow
}

// remotePipelineRuntimeFilter keeps the desktop-owned runtime assignments at
// their empty/default phone representation (TS-13.R5/R6, FS-20.R15), then
// fills them with the Mac's defaults so the phone never needs the catalog.
// remoteBodyFilter has bounded the body.
func (s *Server) remotePipelineRuntimeFilter(next http.Handler) http.Handler {
	type assignment struct {
		Backend string `json:"backend"`
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Fast    bool   `json:"fast"`
	}
	empty := func(a assignment) bool {
		return a.Backend == "" && a.Model == "" && a.Effort == "" && !a.Fast
	}
	allowedAssignment := func(raw json.RawMessage) bool {
		if len(raw) == 0 || string(raw) == "null" {
			return true
		}
		fields := map[string]json.RawMessage{}
		if json.Unmarshal(raw, &fields) != nil {
			return false
		}
		for name := range fields {
			if name != "backend" && name != "model" && name != "effort" && name != "fast" {
				return false
			}
		}
		var value assignment
		return json.Unmarshal(raw, &value) == nil && empty(value)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var request struct {
			Orchestrator         json.RawMessage            `json:"orchestrator"`
			DedicatedAssignments map[string]json.RawMessage `json:"dedicated_assignments"`
			ThinkTankAssignments map[string]struct {
				Participants map[string]json.RawMessage `json:"participants"`
				Judge        json.RawMessage            `json:"judge"`
			} `json:"think_tank_assignments"`
		}
		if err == nil {
			err = json.Unmarshal(body, &request)
		}
		if err != nil {
			writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "invalid JSON body")
			return
		}
		if !allowedAssignment(request.Orchestrator) {
			writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "runtime assignment not allowed from a phone")
			return
		}
		raws := []json.RawMessage{}
		for _, raw := range request.DedicatedAssignments {
			raws = append(raws, raw)
		}
		for _, slots := range request.ThinkTankAssignments {
			raws = append(raws, slots.Judge)
			for _, raw := range slots.Participants {
				raws = append(raws, raw)
			}
		}
		for _, raw := range raws {
			if !allowedAssignment(raw) {
				writeRemoteError(w, http.StatusBadRequest, codeRemoteFieldNotAllowed, "runtime assignment not allowed from a phone")
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(s.withDefaultPipelineRuntimes(body)))
		next.ServeHTTP(w, r)
	})
}

// withDefaultPipelineRuntimes gives the standing owner and every dedicated
// coordinator the backend/model/effort a launch with nothing chosen would use
// (selectLaunchTarget, INV §2) — the same default the desktop start form
// preselects (FS-14.R80). An unknown template or unresolvable default leaves the
// body as sent, so the start handler reports its own diagnostic.
func (s *Server) withDefaultPipelineRuntimes(body []byte) []byte {
	fields := map[string]json.RawMessage{}
	var templateID string
	if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields["template_id"], &templateID) != nil {
		return body
	}
	record, err := s.pipelineTemplates.Read(templateID)
	if err != nil {
		return body
	}
	backends, err := s.readBackendsOrDefault()
	if err != nil {
		return body
	}
	target, effort, ae := resolveLaunchSpec(backends, "", "", "")
	if ae != nil {
		return body
	}
	assignment := pipeline.RuntimeAssignment{Backend: target.BackendID, Model: target.ModelID, Effort: effort}
	dedicated := map[string]pipeline.RuntimeAssignment{}
	rooms := map[string]pipeline.ThinkTankAssignment{}
	for _, stage := range record.Template.Stages {
		switch pipeline.StageCoordination(stage) {
		case pipeline.CoordinationDedicated:
			dedicated[stage.ID] = assignment
		case pipeline.CoordinationThinkTank:
			if stage.ThinkTank == nil {
				continue
			}
			slots := pipeline.ThinkTankAssignment{Participants: map[string]pipeline.RuntimeAssignment{}, Judge: assignment}
			for _, p := range stage.ThinkTank.Participants {
				slots.Participants[p.ID] = assignment
			}
			rooms[stage.ID] = slots
		}
	}
	fields["orchestrator"], _ = json.Marshal(assignment)
	fields["dedicated_assignments"], _ = json.Marshal(dedicated)
	if len(rooms) > 0 {
		fields["think_tank_assignments"], _ = json.Marshal(rooms)
	}
	filled, err := json.Marshal(fields)
	if err != nil {
		return body
	}
	return filled
}

// serveRemote serves a ready tailnet listener until its stop function runs,
// which ends every open phone request and connection (FS-20.R4).
func (s *Server) serveRemote(l remote.Listener) func() {
	baseCtx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           s.remoteRoutes(l.Domain, l.WhoIs),
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(l.Listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warn("remote: serve", "err", err)
		}
	}()
	return func() {
		cancel()
		s.remoteDevices.endAll()
		_ = srv.Close()
	}
}
