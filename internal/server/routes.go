package server

import "net/http"

// routeEntry is one loopback route. raw routes skip the API middleware.
type routeEntry struct {
	pattern string
	handler http.Handler
	raw     bool
}

// routes builds the loopback Go 1.22 ServeMux from routeTable. Method+path
// patterns mean a non-GET request to a registered route yields 405
// automatically, and an unmatched /api/* path falls to the explicit 404-JSON
// catch-all.
//
// API handlers are wrapped with CORS + request-logging middleware. The static UI
// handler is mounted at "/" with SPA fallback.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	for _, e := range s.routeTable() {
		if e.raw {
			mux.Handle(e.pattern, e.handler)
		} else {
			mux.Handle(e.pattern, withMiddleware(s.log, e.handler))
		}
	}
	// The localOnly guard (security.go) wraps the WHOLE mux — including the
	// raw-mounted /mcp and terminal-WS routes — so Host-header (DNS rebinding)
	// and Origin (cross-site WS / simple-request CSRF) enforcement cannot be
	// bypassed by a route that skips the per-route API middleware.
	return localOnly(mux)
}

// routeTable is the loopback route inventory. The tailnet listener registers
// the subset its allowlist names, with the same handlers (TS-13.R4/R5, INV §2).
func (s *Server) routeTable() []routeEntry {
	var table []routeEntry
	api := func(pattern string, h http.HandlerFunc) {
		table = append(table, routeEntry{pattern: pattern, handler: h})
	}
	raw := func(pattern string, h http.Handler) {
		table = append(table, routeEntry{pattern: pattern, handler: h, raw: true})
	}

	api("GET /api/health", s.handleHealth)
	api("POST /api/diagnostics/browser", s.handleBrowserDiagnostic)
	api("GET /api/sessions", s.handleSessions)
	api("GET /api/roles", s.handleRoles)
	api("POST /api/roles", s.handlePostRole)
	api("PUT /api/roles/{role}", s.handlePutRole)
	api("DELETE /api/roles/{role}", s.handleDeleteRole)
	api("GET /api/projects", s.handleProjects)
	api("POST /api/projects", s.handlePostProject)
	api("PUT /api/projects/{project}", s.handlePutProject)
	api("DELETE /api/projects/{project}", s.handleDeleteProject)
	api("GET /api/backends", s.handleBackends)
	api("POST /api/backends", s.handleCreateBackend)
	api("PUT /api/backends", s.handlePutBackends)
	api("POST /api/backends/{id}/refresh-provider", s.handleRefreshProvider)
	api("GET /api/config", s.handleGetConfig)
	api("PUT /api/config", s.handlePutConfig)
	api("GET /api/remote", s.handleGetRemote)
	api("PUT /api/remote", s.handlePutRemote)
	api("POST /api/remote/pairings", s.handleCreatePairing)
	api("POST /api/remote/pairings/{id}/allow", s.handlePairDecision(true))
	api("POST /api/remote/pairings/{id}/decline", s.handlePairDecision(false))
	api("GET /api/remote/devices", s.handleListRemoteDevices)
	api("PATCH /api/remote/devices/{id}", s.handleRenameRemoteDevice)
	api("DELETE /api/remote/devices/{id}", s.handleRevokeRemoteDevice)
	api("GET /api/layout", s.handleLayout)
	api("PUT /api/layout", s.handlePutLayout)
	api("POST /api/directory-picker", s.handleDirectoryPicker)
	api("POST /api/hook", s.handleHook)
	api("GET /api/events", s.handleEvents)
	api("GET /api/archive", s.handleArchive)
	api("GET /api/archive/projects/{project}", s.handleArchiveProject)
	api("POST /api/projects/{project}/archive", s.handleArchiveProjectAction)
	api("POST /api/projects/{project}/restore", s.handleRestoreProjectAction)
	// Worktree projects (FS-19 / TS-12).
	api("POST /api/projects/{project}/worktree-fork", s.handleWorktreeFork)
	api("GET /api/projects/{project}/worktree", s.handleWorktreeStatus)
	// Project file browser (FS-11.R11–R16, TS-03.R93); desktop only.
	api("GET /api/projects/{project}/resource-files", s.handleProjectResourceFiles)
	api("GET /api/projects/{project}/resource-file", s.handleProjectResourceFile)
	api("POST /api/projects/{project}/resource-file/reveal-in-finder", s.handleProjectResourceReveal)

	// Native sequential pipeline templates and durable runs (FS-14 / TS-09).
	api("GET /api/pipelines", s.handlePipelineTemplates)
	api("GET /api/pipeline-proposals", s.handlePipelineProposals)
	api("POST /api/pipeline-proposals/{id}/decline", s.handleDeclinePipelineProposal)
	api("DELETE /api/pipeline-proposals/{id}", s.handleDeletePipelineProposal)
	api("POST /api/pipelines", s.handleCreatePipelineTemplate)
	api("POST /api/pipelines/validate", s.handleValidatePipelineTemplate)
	api("GET /api/pipelines/{id}", s.handlePipelineTemplate)
	api("PUT /api/pipelines/{id}", s.handleUpdatePipelineTemplate)
	api("DELETE /api/pipelines/{id}", s.handleDeletePipelineTemplate)
	api("GET /api/pipeline-runs", s.handlePipelineRuns)
	api("POST /api/pipeline-runs", s.handleStartPipelineRun)
	api("GET /api/pipeline-runs/{id}", s.handlePipelineRun)
	api("DELETE /api/pipeline-runs/{id}", s.handleDeletePipelineRun)
	api("POST /api/pipeline-runs/{id}/continue", s.handleContinuePipelineRun)
	api("POST /api/pipeline-runs/{id}/retry", s.handleRetryPipelineRun)
	api("POST /api/pipeline-runs/{id}/replace", s.handleReplacePipelineRun)
	api("POST /api/pipeline-runs/{id}/repair-cleanup", s.handleRepairPipelineCleanup)
	api("GET /api/pipeline-workspaces", s.handlePipelineWorkspaces)
	api("POST /api/pipeline-workspaces/preview", s.handlePreviewPipelineWorkspace)
	api("GET /api/pipeline-workspaces/{id}", s.handlePipelineWorkspace)
	api("POST /api/pipeline-workspaces/{id}/remove", s.handleRemovePipelineWorkspace)
	api("POST /api/pipeline-runs/{id}/stop", s.handleStopPipelineRun)

	// Durable dependent work: tasks, their arms, and project-scoped signals
	// (FS-16 / TS-10).
	api("GET /api/tasks", s.handleTasks)
	api("POST /api/tasks", s.handleCreateTask)
	api("GET /api/tasks/{id}", s.handleTaskDetail)
	api("DELETE /api/tasks/{id}", s.refusePipelineStageTask(s.handleDeleteTask))
	api("POST /api/tasks/{id}/cancel", s.refusePipelineStageTask(s.handleCancelTask))
	api("POST /api/tasks/{id}/result", s.refusePipelineStageTask(s.handleRecordTaskResult))
	api("POST /api/tasks/{id}/retry", s.refusePipelineStageTask(s.handleRetryTask))
	api("POST /api/tasks/{id}/rearm", s.refusePipelineStageTask(s.handleRearmTask))
	// Recurring starts that create ordinary tasks (FS-16.R53–R57, TS-10.R60).
	api("GET /api/schedules", s.handleSchedules)
	api("POST /api/schedules", s.handleCreateSchedule)
	api("GET /api/schedules/{id}", s.handleScheduleDetail)
	api("PUT /api/schedules/{id}", s.handleEditSchedule)
	api("DELETE /api/schedules/{id}", s.handleDeleteSchedule)
	api("POST /api/schedules/{id}/pause", s.handlePauseSchedule)
	api("POST /api/schedules/{id}/resume", s.handleResumeSchedule)
	// Think Tank rooms (FS-21, TS-14 §3). Local only; not in the phone allowlist.
	api("GET /api/think-tanks", s.handleThinkTanks)
	api("POST /api/think-tanks", s.handleCreateThinkTank)
	api("GET /api/think-tanks/{id}", s.handleThinkTankDetail)
	api("DELETE /api/think-tanks/{id}", s.handleDeleteThinkTank)
	api("GET /api/think-tanks/{id}/entries", s.handleThinkTankEntries)
	api("GET /api/think-tanks/{id}/activity", s.handleThinkTankActivity)
	api("GET /api/think-tanks/{id}/files", s.handleThinkTankFiles)
	api("GET /api/think-tanks/{id}/commands", s.handleThinkTankCommands)
	api("GET /api/think-tanks/{id}/sources/{source_id}/file", s.handleThinkTankSourceFile)
	api("PUT /api/think-tanks/{id}/sources/{source_id}/file", s.handleThinkTankSourceFile)
	api("POST /api/think-tanks/{id}/sources/{source_id}/file/open-browser", s.handleThinkTankSourceOpenBrowser)
	api("POST /api/think-tanks/{id}/messages", s.handleThinkTankMessage)
	api("POST /api/think-tanks/{id}/annotations", s.handleThinkTankAnnotation)
	api("POST /api/think-tanks/{id}/pause", s.handleThinkTankControl(s.stateStore.PauseThinkTank))
	api("POST /api/think-tanks/{id}/resume", s.handleThinkTankControl(s.stateStore.ResumeThinkTank))
	api("POST /api/think-tanks/{id}/end", s.handleThinkTankControl(s.stateStore.EndThinkTank))
	api("POST /api/think-tanks/{id}/retry", s.handleRetryThinkTank)
	api("POST /api/think-tanks/{id}/participants/{agent_id}/turn-limit", s.handleThinkTankTurnLimit)
	api("GET /api/think-tank-templates", s.handleThinkTankTemplates)
	api("POST /api/think-tank-templates", s.handleSaveThinkTankTemplate)
	api("GET /api/think-tank-templates/{id}", s.handleThinkTankTemplate)
	api("POST /api/signals", s.handleFireSignal)

	// Phase 1 session lifecycle (launch, control). The {id} routes
	// are more specific than the GET /api/ catch-all and win via mux precedence.
	// Follow-ups (TS-16.R4): desktop operator transport over the shared service.
	api("GET /api/follow-ups", s.handleListFollowUps)
	api("POST /api/follow-ups", s.handleCreateFollowUp)
	api("GET /api/follow-ups/collections", s.handleListFollowUpCollections)
	api("GET /api/follow-ups/revisits", s.handleListFollowUpRevisits)
	api("POST /api/follow-ups/revisits", s.handleRevisitFollowUps)
	api("DELETE /api/follow-ups/revisits/{request_id}", s.handleDiscardFollowUpRevisit)
	api("GET /api/follow-ups/{id}", s.handleGetFollowUp)
	api("GET /api/follow-ups/{id}/sources/{source}/match", s.handleMatchFollowUpSource)
	api("PATCH /api/follow-ups/{id}", s.handleUpdateFollowUp)
	api("POST /api/sessions", s.handleLaunch)
	api("GET /api/sessions/{id}", s.handleSessionDetail)
	api("GET /api/sessions/{id}/transcript", s.handleTranscript)
	api("GET /api/sessions/{id}/search-match", s.handleSearchMatch)
	api("POST /api/sessions/{id}/prompt", s.handlePrompt)
	api("GET /api/sessions/{id}/prompt", s.handleGetPrompt)
	api("DELETE /api/sessions/{id}/prompt", s.handleWithdrawPrompt)
	api("PATCH /api/sessions/{id}/prompt", s.handleEditQueued)
	api("POST /api/sessions/{id}/steer", s.handleSteer)
	api("POST /api/sessions/{id}/annotations", s.handleAnnotations)
	api("POST /api/sessions/{id}/annotations/validate", s.handleValidateAnnotations)
	api("POST /api/sessions/{id}/cancel", s.handleCancel)
	api("POST /api/sessions/{id}/stop", s.handleStop)
	api("POST /api/sessions/{id}/rename", s.handleRename)
	api("POST /api/sessions/{id}/opened", s.handleOpened)
	api("POST /api/sessions/{id}/identity", s.handleIdentity)
	api("POST /api/sessions/{id}/permission", s.handlePermission)
	api("POST /api/sessions/{id}/question", s.handleQuestion)
	api("GET /api/sessions/{id}/question", s.handleReadQuestion)
	api("POST /api/sessions/{id}/background-task-stop", s.handleBackgroundTaskStop)
	api("POST /api/sessions/{id}/clone", s.handleClone)
	api("GET /api/sessions/{id}/side-chats", s.handleSideChats)
	api("GET /api/sessions/{id}/side-chats/preflight", s.handleSideChatPreflight)
	api("POST /api/sessions/{id}/side-chats", s.handleSideChatCreate)
	api("GET /api/sessions/{id}/side-chats/commands/{command}", s.handleSideChatCommand)
	api("POST /api/sessions/{id}/side-chats/commands/{command}/dismiss", s.handleSideChatDismiss)
	api("GET /api/sessions/{id}/side-chat", s.handleSideChatLink)
	api("POST /api/sessions/{id}/side-chat/follow", s.handleSideChatFollow)
	api("POST /api/sessions/{id}/side-chat/accept-revision", s.handleSideChatAcceptRevision)
	api("POST /api/sessions/{id}/side-chat/status", s.handleSideChatStatus)
	api("POST /api/sessions/{id}/side-chat/cancel-status", s.handleCancelSideChatStatus)
	api("POST /api/sessions/{id}/side-chat/promote", s.handleSideChatPromote)
	// Last-message Edit (FS-01.R61, TS-03.R90): local operator only.
	api("POST /api/sessions/{id}/edit-last", s.handleEditLast)
	api("GET /api/sessions/{id}/edit-last/{request_id}", s.handleEditStatus)
	api("POST /api/sessions/{id}/edit-last/{request_id}/acknowledge", s.handleEditAcknowledge)
	api("POST /api/sessions/{id}/resume", s.handleResume)
	api("POST /api/sessions/{id}/archive", s.handleArchiveAgentAction)
	api("POST /api/sessions/{id}/restore", s.handleRestoreAgentAction)
	api("POST /api/sessions/{id}/switch-runtime", s.handleSwitchRuntime)
	api("POST /api/sessions/{id}/session-config", s.handleSessionConfig)
	api("GET /api/sessions/{id}/modes", s.handleSessionModes)
	api("POST /api/sessions/{id}/mode", s.handleSetSessionMode)
	api("GET /api/sessions/{id}/files", s.handleFiles)
	api("GET /api/sessions/{id}/commands", s.handleCommands)
	api("GET /api/sessions/{id}/file-search", s.handleFileSearch)
	api("GET /api/sessions/{id}/file", s.handleFileRead)
	api("PUT /api/sessions/{id}/file", s.handleFileRead)
	api("POST /api/sessions/{id}/file/open-browser", s.handleFileOpenBrowser)
	api("POST /api/sessions/{id}/file/reveal-in-finder", s.handleChatFileReveal)
	api("GET /api/sessions/{id}/attachments/{attachment_id}", s.handleAttachmentRead)
	api("GET /api/sessions/{id}/image", s.handleImageRead)
	api("GET /api/sessions/{id}/available-commands", s.handleAvailableCommands)
	api("GET /api/sessions/{id}/messages", s.handleMessages)
	api("GET /api/sessions/{id}/think-tank-results", s.handleThinkTankResults)

	// Phase 6 terminal runtime: capability probe (§8.5) and the PTY↔WebSocket
	// bridge (§3.4). The WS route is registered raw (no API middleware): the
	// coder/websocket handshake manages its own headers, and the CORS wrapper's
	// OPTIONS short-circuit / header rewriting would interfere with the upgrade.
	api("GET /api/capabilities", s.handleCapabilities)
	api("POST /api/projects/{project}/groups/stop", s.handleProjectGroupAction)
	api("POST /api/projects/{project}/groups/archive", s.handleProjectGroupAction)
	api("POST /api/projects/{project}/groups/rename", s.handleProjectGroupRename)
	api("PUT /api/projects/{project}/groups/order", s.handlePutProjectGroupOrder)

	// Phase 7 configuration federation (techspec §2.7): discovery/preview/bind/
	// refresh/detach over Claude/Codex native config. Method-specific patterns keep
	// POST .../preview distinct from PUT .../{backend_id} and POST .../{id}/refresh.
	api("GET /api/config-sources", s.handleGetConfigSources)
	api("POST /api/config-sources/preview", s.handlePreviewConfigSource)
	api("PUT /api/config-sources/{backend_id}", s.handleBindConfigSource)
	api("POST /api/config-sources/{backend_id}/refresh", s.handleRefreshConfigSource)
	api("DELETE /api/config-sources/{backend_id}", s.handleDeleteConfigSource)
	raw("GET /api/sessions/{id}/terminal/ws", http.HandlerFunc(s.handleTerminalWS))

	// Catch-all for any other /api/* path → 404 JSON (more specific GET routes
	// above win via the 1.22 mux precedence rules). Registered GET-only on
	// purpose: a non-GET request to a known route then matches no pattern's
	// method, so the mux returns 405 automatically instead of being swallowed
	// here as a 404. A GET to an unknown /api path still lands here as 404 JSON.
	api("GET /api/", s.handleAPINotFound)

	// CORS preflight: OPTIONS must be matched at the mux level, otherwise a
	// preflight to a GET-only /api route matches no pattern and the mux returns
	// 405 before the CORS middleware (which answers OPTIONS with 204) is reached.
	// The wrapped handler body never runs — cors() short-circuits OPTIONS. A
	// method-specific "OPTIONS /" does not conflict with "GET /..." patterns.
	api("OPTIONS /", func(http.ResponseWriter, *http.Request) {})

	for i := range table {
		if !table[i].raw {
			table[i].handler = s.wrapQuotaControl(table[i].pattern, table[i].handler)
		}
	}

	// In-process MCP messaging server (Phase 5, techspec §2.2 (A)): the go-sdk
	// streamable HTTP transport. Registered for the explicit methods the
	// transport uses (POST messages, GET SSE stream, DELETE session teardown) —
	// a method-agnostic "/mcp" would conflict with "OPTIONS /". Mounted raw (no
	// API middleware): the transport speaks its own protocol, not the JSON API.
	if s.messaging != nil {
		h := s.messaging.Handler()
		raw("POST /mcp", h)
		raw("GET /mcp", h)
		raw("DELETE /mcp", h)
	}
	// Sidecar retrieval (TS-15.R4): only a live attempt grant's token passes.
	if s.sidecarRetrieval != nil {
		raw("POST /mcp/sidecar", s.sidecarRetrieval)
		raw("GET /mcp/sidecar", s.sidecarRetrieval)
		raw("DELETE /mcp/sidecar", s.sidecarRetrieval)
	}

	// Everything else is the embedded UI with SPA fallback. Registered for GET
	// only — a method-agnostic "/" would match every request, including non-GET
	// requests to /api/* routes, and silently serve the SPA (200) instead of
	// letting the mux return 405 for a wrong method. (A GET-only "/" does not
	// conflict with "GET /api/"; a HEAD "/" would, per the mux precedence rules.)
	table = append(table, routeEntry{pattern: "GET /", handler: s.staticHandler()})
	return table
}
