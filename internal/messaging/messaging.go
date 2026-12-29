// Package messaging hosts Chuck's in-process, token-bound MCP tools for
// coordination, tasks, pipelines, and context links.
package messaging

import (
	"log/slog"
	"net/http"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/version"
)

// TokenHeader is the HTTP header carrying a per-agent session token on the
// streamable HTTP transport (techspec §3.6). The dashboard maps token→agent_id
// at registration so identity is bound to the session, never to a tool argument.
const TokenHeader = "X-Chuck-Token"

// Server is the dashboard's in-process MCP messaging server. It owns one
// mcp.Server shared by all agents and the token→agent_id session registry.
type Server struct {
	store *state.Store
	log   *slog.Logger

	onBudgetExceeded  func(agentID, turnID string, used int)
	onMessageInserted func(fromAgentID, toAgentID string, wake bool)
	onMessagesRead    func(agentID string)
	onMailRecord      func(agentID string, mail runtime.MailNotice)
	onTaskResult      func(taskID string)
	budgetProvider    func() int
	budgetByAgent     map[string]turnBudgetLimit
	tasks             TaskControl
	registerTaskWait  TaskWaitRegistration
	peers             PeerControl
	followUps         FollowUpControl
	thinkTankAccess   ThinkTankAccess
	addressable       func() ([]state.LiveAgent, error)
	projectAvailable  func(project string) (bool, error)
	pipelines         *pipeline.Manager
	context           *contextref.Service

	mcp     *mcp.Server
	handler http.Handler
	tools   []string

	mu          sync.RWMutex
	sessions    map[string]SessionIdentity     // session token -> server-derived identity
	mcpSessions map[string]map[string]struct{} // session token -> MCP transport session IDs
}

type turnBudgetLimit struct {
	turnID string
	limit  int
}

func (s *Server) SetBudgetProvider(fn func() int) {
	s.mu.Lock()
	s.budgetProvider = fn
	s.mu.Unlock()
}

func (s *Server) budgetLimit(agentID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := MessageBudgetPerTurn
	if s.budgetProvider != nil && s.budgetProvider() > 0 {
		limit = s.budgetProvider()
	}
	status, err := s.store.CurrentTurnBudget(agentID, limit)
	if err != nil {
		return limit
	}
	if frozen, ok := s.budgetByAgent[agentID]; ok && frozen.turnID == status.TurnID {
		return frozen.limit
	}
	s.budgetByAgent[agentID] = turnBudgetLimit{turnID: status.TurnID, limit: limit}
	return limit
}

func addTool[In, Out any](s *Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	s.tools = append(s.tools, tool.Name)
	mcp.AddTool(s.mcp, tool, handler)
}

// ToolNames returns the registered Chuck action names. Registration and
// permission identity composition share this exact source (INV §2).
func (s *Server) ToolNames() []string { return append([]string{}, s.tools...) }

type SessionIdentity struct {
	AgentID       string
	Generation    string
	StrictReports bool
}

// SetBudgetExceededSink wires the Phase 5 budget breach notification path.
func (s *Server) SetBudgetExceededSink(fn func(agentID, turnID string, used int)) {
	s.mu.Lock()
	s.onBudgetExceeded = fn
	s.mu.Unlock()
}

// SetMessageInsertedSink reports every successful send for live state refresh.
// Only waking sends need an event-driven activation check.
func (s *Server) SetMessageInsertedSink(fn func(fromAgentID, toAgentID string, wake bool)) {
	s.mu.Lock()
	s.onMessageInserted = fn
	s.mu.Unlock()
}

func (s *Server) messageInserted(fromAgentID, toAgentID string, wake bool) {
	s.mu.RLock()
	fn := s.onMessageInserted
	s.mu.RUnlock()
	if fn != nil {
		fn(fromAgentID, toAgentID, wake)
	}
}

// SetAddressableAgents supplies the one addressable set list_agents projects and
// send_message resolves against (techspec §3.3): running agents plus stopped chat
// agents a message may wake. The dashboard owns it because the wake gates include
// the project-archive state, which lives in configuration rather than state.db.
// Without it this server addresses running agents only.
func (s *Server) SetAddressableAgents(fn func() ([]state.LiveAgent, error)) {
	s.mu.Lock()
	s.addressable = fn
	s.mu.Unlock()
}

// SetProjectAvailable supplies the configuration-owned project archive gate
// used when explaining why a stopped pipeline agent is not addressable.
func (s *Server) SetProjectAvailable(fn func(project string) (bool, error)) {
	s.mu.Lock()
	s.projectAvailable = fn
	s.mu.Unlock()
}

// addressableAgents answers from the dashboard-supplied directory, falling back
// to the running registry when no dashboard wired one.
func (s *Server) addressableAgents() ([]state.LiveAgent, error) {
	s.mu.RLock()
	fn := s.addressable
	s.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return s.store.LiveAgents()
}

// SetMessagesReadSink wires check_messages read/delete to a recipient state
// refresh so the unread_messages badge clears the moment mail is read. Without
// it the send path bumps the badge but nothing ever recomputes it back down.
func (s *Server) SetMessagesReadSink(fn func(agentID string)) {
	s.mu.Lock()
	s.onMessagesRead = fn
	s.mu.Unlock()
}

// SetTaskResultSink wires an accepted task result back to the control plane that
// evaluates the arms waiting on it. It is a notification, never the authority:
// the registration is already committed when it fires (TS-10.R2).
func (s *Server) SetTaskResultSink(fn func(taskID string)) {
	s.mu.Lock()
	s.onTaskResult = fn
	s.mu.Unlock()
}

func (s *Server) taskResultRecorded(taskID string) {
	s.mu.RLock()
	fn := s.onTaskResult
	s.mu.RUnlock()
	if fn != nil {
		fn(taskID)
	}
}

// SetMailRecordSink wires the display-only record of each send_message or
// check_messages the caller made (TS-04.R108). It runs after the mail store
// commits and before the tool result returns; it never changes that result.
func (s *Server) SetMailRecordSink(fn func(agentID string, mail runtime.MailNotice)) {
	s.mu.Lock()
	s.onMailRecord = fn
	s.mu.Unlock()
}

func (s *Server) recordMail(agentID string, mail runtime.MailNotice) {
	s.mu.RLock()
	fn := s.onMailRecord
	s.mu.RUnlock()
	if fn != nil {
		fn(agentID, mail)
	}
}

func (s *Server) messagesRead(agentID string) {
	s.mu.RLock()
	fn := s.onMessagesRead
	s.mu.RUnlock()
	if fn != nil {
		fn(agentID)
	}
}

func (s *Server) budgetExceeded(agentID, turnID string, used int) {
	s.log.Warn("budget exceeded", "agent", agentID, "turn", turnID, "used", used)
	s.mu.RLock()
	fn := s.onBudgetExceeded
	s.mu.RUnlock()
	if fn != nil {
		fn(agentID, turnID, used)
	}
}

// New constructs the messaging server, registers its tools, and builds the
// streamable HTTP handler. store is the shared state.db handle the real tool
// handlers (5.2) operate on; the spike's ping tool does not touch it.
func New(store *state.Store, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		store:         store,
		log:           log,
		sessions:      map[string]SessionIdentity{},
		mcpSessions:   map[string]map[string]struct{}{},
		budgetByAgent: map[string]turnBudgetLimit{},
	}

	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "chuck-messaging",
		Version: version.String(),
	}, nil)
	addTool(s, &mcp.Tool{
		Name:        "list_agents",
		Description: "List other agents you can message (by address role@project, name, or agent_id). Includes both running agents and stopped agents a message wakes; each entry's `availability` is \"running\" or \"stopped_wakeable\". With scope \"history\", instead pages every durable agent (running, stopped, archived) across projects, newest first, with its exact agent_id for read_agent_transcript; being listed there does not make an agent messageable.",
	}, s.handleListAgents)
	addTool(s, &mcp.Tool{
		Name:        "list_follow_ups",
		Description: "List your project's follow-ups (parked questions, concerns and ideas) with open counts by originating chat. Optional status filter and paging.",
	}, s.handleListFollowUps)
	addTool(s, &mcp.Tool{
		Name:        "read_follow_up",
		Description: "Read one follow-up in your project: title, description, revision, status, original capture and labeled sources.",
	}, s.handleReadFollowUp)
	addTool(s, &mcp.Tool{
		Name:        "create_follow_up",
		Description: "Record a finished follow-up in your project with your own title and description (no generation). Reuse request_id to retry safely.",
	}, s.handleCreateFollowUp)
	addTool(s, &mcp.Tool{
		Name:        "update_follow_up",
		Description: "Edit a follow-up's title or description, append sources, or resolve/reopen it. Pass the expected_revision you read; a newer revision returns a conflict with the current item. Never wakes or messages anyone.",
	}, s.handleUpdateFollowUp)
	addTool(s, &mcp.Tool{
		Name:        "send_message",
		Description: "Send durable mail to another chat agent. `wake` defaults true and requests a recipient turn; set it false for a deferred FYI delivered with the recipient's next independently authorized turn. `to` is role@project, agent name, or agent_id.",
	}, s.handleSendMessage)
	addTool(s, &mcp.Tool{
		Name:        "check_messages",
		Description: "Deliberately retrieve pending or historical mail, including overflow not supplied inline; flags returned messages read (or deletes) as requested.",
	}, s.handleCheckMessages)
	addTool(s, &mcp.Tool{
		Name:        "propose_pipeline_template",
		Description: "Validate and propose a model-neutral pipeline template for exact human approval; this never saves it.",
	}, s.handleProposePipelineTemplate)
	addTool(s, &mcp.Tool{
		Name:        "propose_pipeline_run",
		Description: "Validate and propose an exact saved-template run configuration for human approval; this never starts it.",
	}, s.handleProposePipelineRun)
	addTool(s, &mcp.Tool{
		Name:        "get_assigned_task",
		Description: "Refresh the task you are currently assigned; a task turn already supplies it inline. Returns its instruction, current execution_handle, the context references attached to it, and observed_changes for the tasks your last wait_for_tasks watched. Returns assigned=false when you have none.",
	}, s.handleGetAssignedTask)
	addTool(s, &mcp.Tool{
		Name:        "create_task",
		Description: "Create durable work that Chuck starts when its prerequisites are satisfied. Assign it to an existing agent by role@project, name, or agent_id, or omit the target to have a new agent launched. A new agent receives the instruction verbatim, so a leading /name is its provider's native command; invoke a Codex skill as $name (for example $review), because native /review cannot call Chuck tools or report.",
	}, s.handleCreateTask)
	addTool(s, &mcp.Tool{
		Name:        "create_schedule",
		Description: "Create a recurring start: at each occurrence of a simple rule (daily, weekdays, weekly on chosen days, or every N days or weeks, at local times of day, ending never, after N occurrences, or after a date) Chuck creates one ordinary task from this template. Targets and launch inputs work as in create_task. Overlapping occurrences still run.",
	}, s.handleCreateSchedule)
	addTool(s, &mcp.Tool{
		Name:        "pause_schedule",
		Description: "Pause a schedule you created. Occurrences while paused are skipped, never replayed.",
	}, s.handlePauseSchedule)
	addTool(s, &mcp.Tool{
		Name:        "resume_schedule",
		Description: "Resume a schedule you created from its next occurrence after now.",
	}, s.handleResumeSchedule)
	addTool(s, &mcp.Tool{
		Name:        "delete_schedule",
		Description: "Delete a schedule you created. Tasks it already created are kept.",
	}, s.handleDeleteSchedule)
	addTool(s, &mcp.Tool{
		Name:        "cancel_task",
		Description: "Cancel a task you created. Its outcome becomes cancelled and anything waiting on it is resolved.",
	}, s.handleCancelTask)
	addTool(s, &mcp.Tool{
		Name:        "list_tasks",
		Description: "List up to 100 durable tasks you created, newest first. Defaults to 25.",
	}, s.handleListTasks)
	addTool(s, &mcp.Tool{
		Name:        "get_task",
		Description: "Read one durable task you created, including its state, result, prerequisites, and repair eligibility.",
	}, s.handleGetTask)
	addTool(s, &mcp.Tool{
		Name:        "retry_task",
		Description: "Retry one eligible task you created without changing its prerequisites.",
	}, s.handleRetryTask)
	addTool(s, &mcp.Tool{
		Name:        "rearm_task",
		Description: "Replace the prerequisites of one rearmable task you created.",
	}, s.handleRearmTask)
	addTool(s, &mcp.Tool{
		Name:        "wait_for_tasks",
		Description: "Observe changes to tasks you created or durably yield this assignment until one changes. Requires the current execution handle from your assignment.",
	}, s.handleWaitForTasks)
	addTool(s, &mcp.Tool{
		Name:        "report_task_result",
		Description: "Record the authoritative success, failure, or blocked result for the task you are assigned. Your runtime is released after this turn ends, so you still receive this response.",
	}, s.handleReportTaskResult)
	addTool(s, &mcp.Tool{
		Name:        "share_context",
		Description: "Give another chat agent access to context you own — your current turn so far, your latest completed turn, or your accepted pipeline report — without copying it. Returns a reusable context_ref_id; the recipient reads it explicitly and is not woken.",
	}, s.handleShareContext)
	addTool(s, &mcp.Tool{
		Name:        "list_context_links",
		Description: "List context other agents shared directly with you, newest first. Returns labels and source metadata only, never the content.",
	}, s.handleListContextLinks)
	addTool(s, &mcp.Tool{
		Name:        "read_context_link",
		Description: "Read one bounded page of a context reference you are authorized for; pass the returned cursor to continue.",
	}, s.handleReadContextLink)
	addTool(s, &mcp.Tool{
		Name:        "set_context_link_visibility",
		Description: "Hide or unhide one of your shared-context entries. This is your own list state; it revokes nothing.",
	}, s.handleSetContextLinkVisibility)
	addTool(s, &mcp.Tool{
		Name:        "revoke_context_grant",
		Description: "Withdraw a context share you granted. The reference and any other grant are unaffected.",
	}, s.handleRevokeContextGrant)
	addTool(s, &mcp.Tool{
		Name:        "read_agent_transcript",
		Description: "Read one bounded page of another Chuck agent's recorded conversation by exact agent_id, across projects and including stopped or archived agents (find ids with list_agents scope \"history\"). The first page fixes the read at the current end of that history; follow next_cursor until complete, and read newer activity later with since_seq set to snapshot_last_seq. Reading never wakes or messages the agent.",
	}, s.handleReadAgentTranscript)
	addTool(s, &mcp.Tool{
		Name:        "stop_agent",
		Description: "Ask the user to stop another Chuck agent by exact agent_id, with your reason. Nothing happens until the user approves this specific request in Chuck; this call waits for that decision. Stop ends the agent's process but keeps its history, and it can be woken later; it is not Cancel. A denied, cancelled or stale request is final: do not retry it automatically.",
	}, s.handleStopAgent)
	addTool(s, &mcp.Tool{
		Name:        "read_think_tank",
		Description: "Read a Think Tank room you belong to: its goal, your role and any remaining turn ceiling, and the attributed discussion in bounded pages. During your turn the default view is what is new for you; follow next_cursor until complete to get your turn_token and read_receipt.",
	}, s.handleReadThinkTank)
	addTool(s, &mcp.Tool{
		Name:        "submit_think_tank_turn",
		Description: "Submit your current Think Tank turn once: reply with a message, pass a discussion turn when you have nothing useful to add, leave (only when permitted, optionally with a final message), or decline_closing on a closing turn. It is published when your turn completes.",
	}, s.handleSubmitThinkTankTurn)

	s.registerThinkTankAccess()

	// getServer resolves the per-request server. Reading the token header here
	// proves the per-agent session binding arrives over the transport (§3.1);
	// 5.2 uses it to scope tool identity. One shared server for now.
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if tok := r.Header.Get(TokenHeader); tok != "" {
			if agentID, ok := s.Lookup(tok); ok {
				s.log.Debug("mcp session resolved", "agent", agentID)
			}
		}
		return s.mcp
	}, nil)
	s.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Bounds the JSON transport before tool decoding. A full Think Tank
		// goal-file upload uses at most 25 MiB plus base64 and setup framing.
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 36<<20)
		}
		token := r.Header.Get(TokenHeader)
		opened, _ := s.LookupSession(token)
		transport.ServeHTTP(w, r)
		s.trackMCPSession(token, opened, w.Header().Get(mcpSessionHeader))
	})

	return s
}

const mcpSessionHeader = "Mcp-Session-Id"

// Handler returns the streamable HTTP handler to mount at /mcp.
func (s *Server) Handler() http.Handler { return s.handler }

// trackMCPSession binds a transport session to the launch token that opened
// it, so Revoke can release it when a client exits without MCP DELETE (INV §4).
// Unregistered tokens stay connected so their tool calls receive the
// session_unknown result contract. opened is the registration seen when the
// request arrived: if Revoke (or re-registration) replaced it while the SDK
// was serving, the session belongs to a torn-down launch and is closed here.
func (s *Server) trackMCPSession(token string, opened SessionIdentity, sessionID string) {
	if sessionID == "" {
		return
	}
	s.mu.Lock()
	current, registered := s.sessions[token]
	if !registered || (opened != (SessionIdentity{}) && current != opened) {
		s.mu.Unlock()
		if opened != (SessionIdentity{}) {
			s.closeMCPSessions(map[string]struct{}{sessionID: {}})
		}
		return
	}
	defer s.mu.Unlock()
	ids := s.mcpSessions[token]
	if ids == nil {
		ids = map[string]struct{}{}
		s.mcpSessions[token] = ids
	}
	ids[sessionID] = struct{}{}
}

func (s *Server) closeMCPSessions(ids map[string]struct{}) {
	if len(ids) == 0 {
		return
	}
	for session := range s.mcp.Sessions() {
		if _, ok := ids[session.ID()]; ok {
			_ = session.Close()
		}
	}
}

// Register records a token→agent_id mapping (called by RegisterMessagingMCP at
// launch, 5.3). Revoke removes it on Stop.
func (s *Server) Register(token, agentID string) {
	s.RegisterSession(token, agentID, "")
}

func (s *Server) RegisterSession(token, agentID, generation string) {
	s.RegisterIdentity(token, SessionIdentity{AgentID: agentID, Generation: generation})
}

func (s *Server) RegisterIdentity(token string, identity SessionIdentity) {
	s.mu.Lock()
	s.sessions[token] = identity
	s.mu.Unlock()
}

// Revoke removes a token→agent_id mapping on agent teardown and closes the
// MCP transport sessions that launch opened.
func (s *Server) Revoke(token string) {
	s.mu.Lock()
	delete(s.sessions, token)
	ids := s.mcpSessions[token]
	delete(s.mcpSessions, token)
	s.mu.Unlock()
	s.closeMCPSessions(ids)
}

// Lookup resolves the agent_id bound to a session token.
func (s *Server) Lookup(token string) (string, bool) {
	identity, ok := s.LookupSession(token)
	return identity.AgentID, ok
}

func (s *Server) LookupSession(token string) (SessionIdentity, bool) {
	s.mu.RLock()
	identity, ok := s.sessions[token]
	s.mu.RUnlock()
	return identity, ok
}

func (s *Server) SetPipelineManager(manager *pipeline.Manager) {
	s.mu.Lock()
	s.pipelines = manager
	s.mu.Unlock()
}
