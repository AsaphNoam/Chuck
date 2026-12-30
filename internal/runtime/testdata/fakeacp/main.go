// Command fakeacp is a deterministic stand-in for the real claude-agent-acp ACP
// adapter, used by ChatRuntime integration tests (techspec §10.2). It speaks
// JSON-RPC over NDJSON on stdin/stdout: it answers `initialize` and
// `session/new`, and on `session/prompt` it replays the scenario named by the
// FAKEACP_SCENARIO env var, emitting `session/update` notifications and then a
// prompt result.
//
// Permission scenarios send a `session/request_permission` request back to the
// client and block until the client replies (or cancels) — exactly the gating
// pause under test. The sentinel file (FAKEACP_SENTINEL) is created iff the tool
// is approved, giving tests a side effect that proves the tool "ran".
//
// It is intentionally standalone (no internal imports) so it builds and behaves
// like an external CLI.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var sessionID = firstEnvironment("FAKEACP_SESSION_ID", "fake-sess-1")

func firstEnvironment(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// task_flow's child, and its long-running command under codex-acp's wire id
// (`<thread>:<item>`, unique in the root session's task registry).
const (
	taskFlowChild    = "th_child_1"
	childRunningTask = taskFlowChild + ":tc_long"
)

// activeSession is the session later updates address: session/fork switches it
// to the forked id, as the real adapter's updates follow the new session.
var activeSession atomic.Value

// pendingFork is a session the pinned Claude adapter's fork created on disk
// but never registered (FAKEACP_FORK_UNREGISTERED): every session method on it
// fails `Session not found` until session/load opens it.
var pendingFork atomic.Value

func sessionNotFound(params json.RawMessage) bool {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &p)
	pending, _ := pendingFork.Load().(string)
	return pending != "" && p.SessionID == pending
}

func currentSession() string {
	if v, ok := activeSession.Load().(string); ok && v != "" {
		return v
	}
	return sessionID
}

// The pinned ACP session-request schemas declare a closed member set, and the
// adapters decode with a schema parser that strips every member outside it
// (TS-04.R47). A double that echoed the raw parameters back would let a test
// "prove" delivery of a field the real peer never sees — the oracle error BR-1
// was made of — so this one decodes the way the pinned peer does: keep the
// declared members, discard the rest. `_meta` is the protocol's own
// extensibility channel and passes through whole.
var (
	newSessionMembers  = []string{"cwd", "additionalDirectories", "mcpServers", "_meta"}
	loadSessionMembers = []string{"sessionId", "cwd", "additionalDirectories", "mcpServers", "_meta"}
	forkSessionMembers = []string{"sessionId", "cwd", "additionalDirectories", "mcpServers", "cursorId", "_meta"}
)

func decodeSessionRequest(raw json.RawMessage, members []string) []byte {
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sent); err != nil {
		return raw
	}
	kept := make(map[string]json.RawMessage, len(members))
	for _, member := range members {
		if value, ok := sent[member]; ok {
			kept[member] = value
		}
	}
	decoded, err := json.Marshal(kept)
	if err != nil {
		return raw
	}
	return decoded
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

var (
	out     = bufio.NewWriter(os.Stdout)
	writeMu sync.Mutex

	pendingMu sync.Mutex
	pending   = map[int64]chan rpcMessage{}
	reqSeq    atomic.Int64

	// cancelCh is the in-flight prompt's cancel signal. Like a real peer,
	// session/cancel ends only the current prompt; each session/prompt installs
	// a fresh one so an earlier cancel cannot end a later turn.
	cancelMu     sync.Mutex
	cancelCh     = make(chan struct{})
	cancelClosed bool

	// noticesOffered mirrors claude-agent-acp 0.85.1's clientSupportsNotices:
	// `clientCapabilities.session.notices` must be a non-null, non-array object.
	noticesOffered atomic.Bool

	steerOnce sync.Once
	steeredCh = make(chan struct{})
)

func main() {
	reqSeq.Store(1000)
	// FAKEACP_CWD_LOG appends the process working directory, one per start.
	if cwdLog := os.Getenv("FAKEACP_CWD_LOG"); cwdLog != "" {
		if wd, err := os.Getwd(); err == nil {
			if f, err := os.OpenFile(cwdLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.WriteString(wd + "\n")
				_ = f.Close()
			}
		}
	}
	// FAKEACP_TERM_LOG holds a Stop inside its grace window: SIGTERM is
	// recorded instead of obeyed, and stdin EOF does not exit, so only SIGKILL
	// ends the process.
	termLog := os.Getenv("FAKEACP_TERM_LOG")
	if termLog != "" {
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		go func() {
			<-term
			_ = os.WriteFile(termLog, []byte("term\n"), 0o600)
		}()
		defer func() { select {} }()
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 36*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		if id, resp, ok := stringIDResponse(line); ok {
			routeResponse(id, resp)
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		// A response to one of our (server→client) requests.
		if msg.ID != nil && msg.Method == "" {
			routeResponse(*msg.ID, msg)
			continue
		}
		handle(&msg)
	}
}

func promptCancel() chan struct{} {
	cancelMu.Lock()
	defer cancelMu.Unlock()
	return cancelCh
}

func handle(msg *rpcMessage) {
	if msg.ID == nil { // notification
		if msg.Method == "session/cancel" {
			if logPath := os.Getenv("FAKEACP_CANCEL_LOG"); logPath != "" {
				_ = os.WriteFile(logPath, msg.Params, 0o600)
			}
			cancelMu.Lock()
			if !cancelClosed {
				close(cancelCh)
				cancelClosed = true
			}
			cancelMu.Unlock()
		}
		return
	}
	if dir := os.Getenv("FAKEACP_AGY_HISTORY"); dir != "" {
		handleHistoryFixture(dir, msg)
		return
	}
	switch msg.Method {
	case "initialize":
		if stderr := os.Getenv("FAKEACP_INIT_STDERR"); stderr != "" {
			_, _ = os.Stderr.WriteString(stderr + "\n")
			os.Exit(7)
		}
		if os.Getenv("FAKEACP_INIT_HANG") != "" {
			time.Sleep(10 * time.Minute)
		}
		var initParams struct {
			ClientCapabilities struct {
				Session struct {
					Notices json.RawMessage `json:"notices"`
					Cursors json.RawMessage `json:"cursors"`
				} `json:"session"`
				Meta struct {
					JetBrains struct {
						Air struct {
							Capabilities []string `json:"capabilities"`
						} `json:"air"`
					} `json:"jetbrains"`
				} `json:"_meta"`
			} `json:"clientCapabilities"`
		}
		_ = json.Unmarshal(msg.Params, &initParams)
		// FAKEACP_CURSORS announces session cursors to a v1 client that
		// declared session.cursors; FAKEACP_REWIND adds the AIR rewind for a
		// client that declared sessionRewind (both pinned adapters' gating).
		cursorDecl := bytes.TrimSpace(initParams.ClientCapabilities.Session.Cursors)
		cursorsOffered.Store(os.Getenv("FAKEACP_CURSORS") != "" && len(cursorDecl) > 0 && cursorDecl[0] == '{')
		rewindOffered.Store(os.Getenv("FAKEACP_REWIND") != "" && slices.Contains(initParams.ClientCapabilities.Meta.JetBrains.Air.Capabilities, "sessionRewind"))
		notices := bytes.TrimSpace(initParams.ClientCapabilities.Session.Notices)
		noticesOffered.Store(len(notices) > 0 && notices[0] == '{' && os.Getenv("FAKEACP_NO_NOTICES") == "")
		ver := 1
		if v := os.Getenv("FAKEACP_PROTO_VERSION"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				ver = n
			}
		}
		res := map[string]any{"protocolVersion": ver, "agentCapabilities": map[string]any{}}
		if os.Getenv("FAKEACP_IMAGE_INPUT") != "" {
			res["agentCapabilities"].(map[string]any)["promptCapabilities"] = map[string]any{"image": true}
		}
		// Both current pinned adapters advertise the steering extension in the
		// initialize response's top-level `_meta`. Withholding it is the other
		// half of the contract under test: a client must then offer no Steer.
		if os.Getenv("FAKEACP_STEERING") != "" {
			res["_meta"] = map[string]any{"steering": map[string]any{"supported": true}}
		}
		if dump := os.Getenv("FAKEACP_INIT_DUMP"); dump != "" {
			_ = os.WriteFile(dump, msg.Params, 0o600)
		}
		// The reviewed codex-acp 2.1.1 advertisement (CodexAcpServer.initialize):
		// canonical session capabilities plus the AIR extension list.
		if os.Getenv("FAKEACP_CAPS") != "" {
			res["agentCapabilities"] = map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{
				"resume": map[string]any{}, "list": map[string]any{}, "close": map[string]any{}, "delete": map[string]any{},
				"fork": map[string]any{}, "additionalDirectories": map[string]any{}, "subagents": map[string]any{},
			}}
			caps := res["agentCapabilities"].(map[string]any)["sessionCapabilities"].(map[string]any)
			switch os.Getenv("FAKEACP_MALFORMED_DISPOSAL") {
			case "close":
				caps["close"] = nil
			case "delete":
				caps["delete"] = false
			}
			if os.Getenv("FAKEACP_IMAGE_INPUT") != "" {
				res["agentCapabilities"].(map[string]any)["promptCapabilities"] = map[string]any{"image": true}
			}
			// Merged beside any steering advertisement, as both adapters send them.
			meta, _ := res["_meta"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			air := []string{
				"sessionFailure", "diffPatch", "agentFileChangeReport", "nativeSubagentSessions", "asyncTasks", "recommendedValue", "rawInputRendering", "planContentDelta",
			}
			if rewindOffered.Load() {
				air = append(air, "sessionRewind")
			}
			meta["jetbrains"] = map[string]any{"air": map[string]any{"version": 1, "capabilities": air}}
			res["_meta"] = meta
		}
		// FAKEACP_INITIAL_OPTIONS advertises the session-options RFD the
		// refreshed adapters serve: `configOptions` on setup requests (TS-04.R121).
		if os.Getenv("FAKEACP_INITIAL_OPTIONS") != "" {
			caps := res["agentCapabilities"].(map[string]any)
			session, _ := caps["sessionCapabilities"].(map[string]any)
			if session == nil {
				session = map[string]any{}
				caps["sessionCapabilities"] = session
			}
			session["options"] = map[string]any{}
		}
		// FAKEACP_SYSTEM_PROMPT_CAP advertises Codex ACP 2.13.0's standard
		// text-append systemPrompt (TS-04.R121).
		if os.Getenv("FAKEACP_SYSTEM_PROMPT_CAP") != "" {
			caps := res["agentCapabilities"].(map[string]any)
			session, _ := caps["sessionCapabilities"].(map[string]any)
			if session == nil {
				session = map[string]any{}
				caps["sessionCapabilities"] = session
			}
			session["systemPrompt"] = map[string]any{}
		}
		// FAKEACP_AGENT_NAME/VERSION report an adapter identity, e.g. a
		// verified fork-point adapter (TS-04.R110).
		if name := os.Getenv("FAKEACP_AGENT_NAME"); name != "" {
			res["agentInfo"] = map[string]any{"name": name, "version": os.Getenv("FAKEACP_AGENT_VERSION")}
		}
		// FAKEACP_QUOTA advertises the packaged adapters' quota passthrough and
		// names the file whose bytes each `_chuck/quota/read` returns verbatim.
		if os.Getenv("FAKEACP_QUOTA") != "" {
			meta, _ := res["_meta"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			meta["chuck"] = map[string]any{"quotaRead": map[string]any{"version": 1}}
			res["_meta"] = meta
		}
		// FAKEACP_COMPLETE_TURN advertises the packaged adapters' private
		// complete-turn fork proof (TS-04.R113).
		if os.Getenv("FAKEACP_COMPLETE_TURN") != "" {
			meta, _ := res["_meta"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			chuck, _ := meta["chuck"].(map[string]any)
			if chuck == nil {
				chuck = map[string]any{}
			}
			chuck["completeTurnForkVersion"] = 1
			meta["chuck"] = chuck
			res["_meta"] = meta
		}
		// FAKEACP_EPHEMERAL_FORK advertises the packaged codex-acp ephemeral
		// fork (TS-15.R3).
		if os.Getenv("FAKEACP_EPHEMERAL_FORK") != "" {
			meta, _ := res["_meta"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			chuck, _ := meta["chuck"].(map[string]any)
			if chuck == nil {
				chuck = map[string]any{}
			}
			chuck["ephemeralForkVersion"] = 1
			meta["chuck"] = chuck
			res["_meta"] = meta
		}
		// FAKEACP_ANTIGRAVITY advertises the Antigravity 1.5.20 appended-prompt
		// capability inside agentCapabilities._meta.
		if os.Getenv("FAKEACP_ANTIGRAVITY") != "" {
			caps := res["agentCapabilities"].(map[string]any)
			caps["_meta"] = map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": true}}}
		}
		if os.Getenv("FAKEACP_AGY_CHAT") != "" {
			advertiseChatFixture(res)
		}
		if dump := os.Getenv("FAKEACP_ARGS_DUMP"); dump != "" {
			_ = os.WriteFile(dump, []byte(strings.Join(os.Args[1:], "\n")), 0o600)
		}
		respond(*msg.ID, res)
	case "_chuck/quota/read":
		// One line per read in FAKEACP_QUOTA_LOG; a missing or invalid result
		// file answers an RPC error; FAKEACP_QUOTA_HANG never answers.
		if logPath := os.Getenv("FAKEACP_QUOTA_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(append([]byte(nil), msg.Params...), '\n'))
				_ = f.Close()
			}
		}
		if os.Getenv("FAKEACP_QUOTA_HANG") != "" {
			return
		}
		raw, err := os.ReadFile(os.Getenv("FAKEACP_QUOTA"))
		var result json.RawMessage
		if err != nil || json.Unmarshal(raw, &result) != nil {
			respondErr(*msg.ID, -32603, "quota read failed")
			return
		}
		respond(*msg.ID, result)
	case "session/new":
		// If asked, record that session/new was invoked so a resume test can
		// prove a successful session/load did NOT fall back to a fresh session.
		if dump := os.Getenv("FAKEACP_NEW_DUMP"); dump != "" {
			_ = os.WriteFile(dump, decodeSessionRequest(msg.Params, newSessionMembers), 0o600)
		}
		// Quota-check isolation tests inspect the raw request and the process
		// CODEX_CONFIG overlay the check composed.
		if dump := os.Getenv("FAKEACP_NEW_RAW_DUMP"); dump != "" {
			_ = os.WriteFile(dump, msg.Params, 0o600)
			_ = os.WriteFile(dump+".codex_config", []byte(os.Getenv("CODEX_CONFIG")), 0o600)
		}
		if hold := os.Getenv("FAKEACP_NEW_HOLD_FILE"); hold != "" {
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(hold); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		// The real adapters publish an available_commands_update right after a
		// session is created. Emit it BEFORE the response so the runtime's ordered
		// read loop has stored the snapshot by the time session/new returns.
		if os.Getenv("FAKEACP_NEW_AUTH_REQUIRED") != "" {
			respondErr(*msg.ID, -32000, "Authentication required")
			return
		}
		// FAKEACP_NEW_REJECT_RESUME refuses only a session that resumes a saved
		// conversation, as a missing or unreadable origin would (TS-15.R2).
		if os.Getenv("FAKEACP_NEW_REJECT_RESUME") != "" && strings.Contains(string(msg.Params), `"resume"`) {
			respondErr(*msg.ID, -32603, "No conversation found with session ID")
			return
		}
		// FAKEACP_NEW_REJECT_DATA fails session/new with provider data, as the
		// Claude adapter's outdated-executable refusal does.
		if data := os.Getenv("FAKEACP_NEW_REJECT_DATA"); data != "" {
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32603, Message: rejectMessage(), Data: json.RawMessage(data)}})
			return
		}
		if os.Getenv("FAKEACP_NEW_DROP_REPLY") != "" {
			os.Exit(3)
		}
		emitAvailableCommands()
		initConfigOptions()
		loadAntigravityConfigFixture("new", msg.Params)
		applyInitialOptions(msg.Params)
		if os.Getenv("FAKEACP_LEGACY_MODES") != "" {
			rows := []map[string]any{}
			for _, id := range fakeModes() {
				rows = append(rows, map[string]any{"id": id, "name": id})
			}
			respond(*msg.ID, map[string]any{"sessionId": sessionID, "configOptions": fakeConfigOptions(), "modes": map[string]any{"currentModeId": fakeModes()[0], "availableModes": rows}})
			return
		}
		// Codex ACP reports the mode chosen by INITIAL_AGENT_MODE; the default is
		// its workspace-write "agent" mode. FAKEACP_IGNORE_INITIAL_MODE models
		// an adapter that ignores the requested mode.
		if mode := os.Getenv("INITIAL_AGENT_MODE"); mode != "" {
			if os.Getenv("FAKEACP_IGNORE_INITIAL_MODE") != "" {
				mode = "agent"
			}
			respond(*msg.ID, map[string]any{"sessionId": sessionID, "configOptions": fakeConfigOptions(),
				"modes": map[string]any{"currentModeId": mode, "availableModes": []map[string]any{{"id": "read-only", "name": "Read-only"}, {"id": "agent", "name": "Auto review"}}}})
			return
		}
		respond(*msg.ID, map[string]any{"sessionId": sessionID, "configOptions": fakeConfigOptions()})
		if pidFile := os.Getenv("FAKEACP_STALL_STDIN_AFTER_NEW"); pidFile != "" {
			// The client waits for session/new before sending this frame.
			// Capture only its prefix, leaving the rest of the pipe undrained.
			prefix := make([]byte, 64)
			if _, err := io.ReadFull(os.Stdin, prefix); err != nil {
				return
			}
			if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
				return
			}
			if err := os.WriteFile(pidFile+".prefix", prefix, 0o600); err != nil {
				return
			}
			// Keep stdout and stdin open while refusing to read another byte.
			// The backstop lets a pre-fix regression run terminate.
			time.Sleep(8 * time.Second)
		}
	case "session/set_mode":
		// Legacy ACP acknowledges with an empty result, optionally announcing
		// the effective mode first (including an unchanged mode).
		if reported := os.Getenv("FAKEACP_MODE_REPORTED"); reported != "" {
			emitUpdate(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": reported})
		}
		respond(*msg.ID, map[string]any{})
	case "session/load":
		// If asked, dump the raw load params so tests can assert that the
		// fresh MCP registration is carried on the load path (not just new).
		if dump := os.Getenv("FAKEACP_LOAD_DUMP"); dump != "" {
			_ = os.WriteFile(dump, decodeSessionRequest(msg.Params, loadSessionMembers), 0o600)
			_ = os.WriteFile(dump+".codex_config", []byte(os.Getenv("CODEX_CONFIG")), 0o600)
		}
		if hold := os.Getenv("FAKEACP_LOAD_HOLD_FILE"); hold != "" {
			waitForFixtureGate(hold, time.Now().Add(15*time.Second))
		}
		if os.Getenv("FAKEACP_LOAD_HANG") != "" {
			return
		}
		if os.Getenv("FAKEACP_LOAD_EXIT") != "" {
			os.Exit(0)
		}
		// FAKEACP_LOAD_REJECT_DATA fails session/load the way the Claude adapter
		// reports a provider error: a bare `Internal error` with provider data.
		// FAKEACP_REJECT_MESSAGE replaces that message, as an adapter that
		// appends provider detail would.
		if data := os.Getenv("FAKEACP_LOAD_REJECT_DATA"); data != "" {
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32603, Message: rejectMessage(), Data: json.RawMessage(data)}})
			return
		}
		initConfigOptions()
		loadAntigravityConfigFixture("load", msg.Params)
		// FAKEACP_LOAD_INITIAL_SKIP refuses these ids on session/load only, so a
		// fork's replay load can report values its fork response confirmed.
		applyInitialOptions(msg.Params, os.Getenv("FAKEACP_LOAD_INITIAL_SKIP"))
		emptyLoadReply := os.Getenv("FAKEACP_LOAD_EMPTY") != "" || os.Getenv("FAKEACP_AGY_CHAT") != ""
		if os.Getenv("FAKEACP_ANTIGRAVITY") != "" {
			var load struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &load)
			if !emptyLoadReply {
				load.SessionID = "fake-sess-loaded"
			}
			activeSession.Store(load.SessionID)
		}
		if sessionNotFound(msg.Params) {
			// Loading the unregistered fork registers it, without replaying
			// history the caller already copied.
			forked, _ := pendingFork.Load().(string)
			pendingFork.Store("")
			activeSession.Store(forked)
			respond(*msg.ID, map[string]any{"configOptions": fakeConfigOptions()})
			return
		}
		// A real adapter may restore native context by replaying the prior
		// conversation as session/update frames before it answers session/load.
		if forkCut.Load() > 0 {
			emitCutHistory()
		} else if turns, ok := storedTurns(); ok {
			turnCount.Store(turns)
			forkCut.Store(turns)
			emitCutHistory()
			forkCut.Store(0)
		} else {
			emitLoadHistory()
		}
		if emptyLoadReply {
			// ACP session/load keeps the requested sessionId authoritative; the
			// pinned codex-acp adapter therefore returns an empty result on success.
			respond(*msg.ID, map[string]any{"configOptions": fakeConfigOptions()})
			return
		}
		// Legacy fixture shape retained for existing parameter-path coverage.
		respond(*msg.ID, map[string]any{"sessionId": "fake-sess-loaded", "configOptions": fakeConfigOptions()})
	case "session/set_config_option":
		if sessionNotFound(msg.Params) {
			respondErr(*msg.ID, -32603, "Session not found")
			return
		}
		if logPath := os.Getenv("FAKEACP_CONFIG_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(bytes.ReplaceAll(msg.Params, []byte("\n"), []byte(" ")), '\n'))
				_ = f.Close()
			}
		}
		if dump := os.Getenv("FAKEACP_EFFORT_DUMP"); dump != "" {
			_ = os.WriteFile(dump, msg.Params, 0o600)
		}
		var setParams struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(msg.Params, &setParams)
		// FAKEACP_MODEL_REJECT_DATA reproduces how the pinned Claude adapter fails a
		// model its embedded executable refuses: a bare `Internal error` whose data
		// carries the provider's message.
		if data := os.Getenv("FAKEACP_MODEL_REJECT_DATA"); data != "" && setParams.ConfigID == "model" {
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32603, Message: rejectMessage(), Data: json.RawMessage(data)}})
			return
		}
		// FAKEACP_MODEL_HANG stays alive without ever answering the model call.
		if os.Getenv("FAKEACP_MODEL_HANG") != "" && setParams.ConfigID == "model" {
			return
		}
		// FAKEACP_CONFIG_REJECT_DATA refuses every non-model setting with
		// rejectMessage() and this provider data.
		if data := os.Getenv("FAKEACP_CONFIG_REJECT_DATA"); data != "" && setParams.ConfigID != "model" {
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32603, Message: rejectMessage(), Data: json.RawMessage(data)}})
			return
		}
		if os.Getenv("FAKEACP_EFFORT_FAIL") != "" {
			respondErr(*msg.ID, -32000, "effort rejected")
			return
		}
		// The pinned Claude adapter refuses an option the session does not offer
		// rather than ignoring it, so an unadvertised id is an error, not a no-op.
		configMu.Lock()
		_, advertised := configValues[setParams.ConfigID]
		configMu.Unlock()
		if !advertised {
			respondErr(*msg.ID, -32603, "Unknown config option: "+setParams.ConfigID)
			return
		}
		if setParams.ConfigID == "mode" {
			if !slices.Contains(fakeModes(), setParams.Value) {
				respondErr(*msg.ID, -32603, "Invalid value for config option mode: "+setParams.Value)
				return
			}
			if reported := os.Getenv("FAKEACP_MODE_REPORTED"); reported != "" {
				setParams.Value = reported
			}
			applyConfigOption(setParams.ConfigID, setParams.Value)
			// The pinned Claude adapter announces the new mode before it answers.
			emitUpdate(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": setParams.Value})
			respond(*msg.ID, map[string]any{"configOptions": fakeConfigOptions()})
			return
		}
		// FAKEACP_MODEL_EXIT loses the transport mid-setting; FAKEACP_MODEL_EMPTY_REPLY
		// applies the model but answers success without the rebuilt list.
		if os.Getenv("FAKEACP_MODEL_EXIT") != "" && setParams.ConfigID == "model" {
			os.Exit(3)
		}
		applyConfigOption(setParams.ConfigID, setParams.Value)
		if os.Getenv("FAKEACP_MODEL_EMPTY_REPLY") != "" && setParams.ConfigID == "model" {
			respond(*msg.ID, map[string]any{})
			return
		}
		if raw := os.Getenv("FAKEACP_MODEL_RAW_REPLY"); raw != "" && setParams.ConfigID == "model" {
			respond(*msg.ID, json.RawMessage(raw))
			return
		}
		// FAKEACP_CONFIG_CHUNK_FIRST streams turn output before the reply, as a
		// provider applying a setting mid-turn may; FAKEACP_CONFIG_NO_REPLY applies
		// the value and never answers (TS-03.R37).
		if os.Getenv("FAKEACP_CONFIG_CHUNK_FIRST") != "" && setParams.ConfigID != "model" {
			emitUpdate(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "mid-turn"}})
		}
		if os.Getenv("FAKEACP_CONFIG_NO_REPLY") != "" && setParams.ConfigID != "model" {
			return
		}
		if current := os.Getenv("FAKEACP_MODEL_MODE_BEFORE_REPLY"); current != "" && setParams.ConfigID == "model" {
			emitUpdate(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": current})
		}
		// SetSessionConfigOptionResponse requires the full rebuilt option list.
		respond(*msg.ID, map[string]any{"configOptions": fakeConfigOptions()})
		if os.Getenv("FAKEACP_MODEL_MODES_AFTER_REPLY") != "" && setParams.ConfigID == "model" {
			emitUpdate(map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{
				map[string]any{"id": "mode", "category": "mode", "currentValue": "review",
					"options": []map[string]string{{"value": "review"}, {"value": "plan"}}},
			}})
			emitUpdate(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "plan"})
		}
		if os.Getenv("FAKEACP_MODEL_MODE_WITHDRAWAL") != "" && setParams.ConfigID == "model" {
			emitUpdate(map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{
				map[string]any{"id": "model", "category": "model", "currentValue": setParams.Value},
			}})
		}
	case "session/fork":
		// codex-acp 1.12 forkSession: history replays as session/update frames
		// before the response, which carries the new session id (FS-01.A20).
		if dump := os.Getenv("FAKEACP_FORK_DUMP"); dump != "" {
			_ = os.WriteFile(dump, decodeSessionRequest(msg.Params, forkSessionMembers), 0o600)
		}
		if os.Getenv("FAKEACP_FORK_FAIL") != "" {
			respondErr(*msg.ID, -32603, "fork refused")
			return
		}
		// The pinned codex-acp passes the process CODEX_CONFIG overlay into
		// thread/fork config, so fork tests inspect what this child received.
		if dump := os.Getenv("FAKEACP_FORK_ENV_DUMP"); dump != "" {
			_ = os.WriteFile(dump, []byte(os.Getenv("CODEX_CONFIG")), 0o600)
		}
		if os.Getenv("FAKEACP_FORK_UNREGISTERED") != "" {
			// Pinned claude-agent-acp 0.85.1 unstable_forkSession: an SDK
			// persistence fork answering only {sessionId}, never added to the
			// adapter's live sessions and ignoring MCP/directories.
			pendingFork.Store("fake-fork-1")
			respond(*msg.ID, map[string]any{"sessionId": "fake-fork-1"})
			return
		}
		initConfigOptions()
		applyInitialOptions(msg.Params)
		// A fork point cuts the fork after the named message's turn; the
		// replay then shows the cut history (FAKEACP_FORK_META_DUMP records
		// the request's _meta, FAKEACP_FORK_WRONG_CUT replays one turn short).
		var forkReq struct {
			Meta     json.RawMessage `json:"_meta"`
			CursorID string          `json:"cursorId"`
		}
		_ = json.Unmarshal(msg.Params, &forkReq)
		if dump := os.Getenv("FAKEACP_FORK_META_DUMP"); dump != "" {
			_ = os.WriteFile(dump, forkReq.Meta, 0o600)
		}
		if dump := os.Getenv("FAKEACP_FORK_CURSOR_DUMP"); dump != "" {
			_ = os.WriteFile(dump, []byte(forkReq.CursorID), 0o600)
		}
		forkCut.Store(forkCutOf(forkReq.Meta))
		if forkReq.CursorID != "" {
			// A cursor fork holds every turn before the cursor's turn; a
			// cursor together with a fork point is invalid.
			k, ok := cursorTurn(forkReq.CursorID)
			if !ok || forkCut.Load() > 0 {
				respondErr(*msg.ID, -32602, "invalid cursor")
				return
			}
			forkCut.Store(k - 1)
		}
		if forkCut.Load() > 0 {
			emitCutHistory()
		} else {
			emitLoadHistory()
			emitChunk("replayed source history")
		}
		forked := "fake-fork-1"
		if os.Getenv("FAKEACP_FORK_EMPTY") != "" {
			forked = ""
		}
		activeSession.Store(forked)
		forkRes := map[string]any{"sessionId": forked, "configOptions": fakeConfigOptions()}
		// The complete-turn proof names the requested message (TS-04.R113);
		// FAKEACP_COMPLETE_TURN_WRONG attests a different one.
		if os.Getenv("FAKEACP_COMPLETE_TURN") != "" && forkCut.Load() > 0 {
			source := "msg-" + strconv.FormatInt(forkCut.Load(), 10)
			if os.Getenv("FAKEACP_COMPLETE_TURN_WRONG") != "" {
				source = "msg-0"
			}
			forkRes["_meta"] = map[string]any{"chuck": map[string]any{"completeTurn": map[string]any{"version": 1, "sourceMessageId": source, "complete": true}}}
		}
		// The ephemeral fork reports what Codex created; FAKEACP_EPHEMERAL_FORK_SAVED
		// models a thread Codex persisted anyway. Like session/new, a fork
		// starts in INITIAL_AGENT_MODE.
		if os.Getenv("FAKEACP_EPHEMERAL_FORK") != "" && bytes.Contains(forkReq.Meta, []byte(`"ephemeralFork":1`)) {
			forkRes["_meta"] = map[string]any{"chuck": map[string]any{"ephemeralFork": map[string]any{"version": 1, "ephemeral": os.Getenv("FAKEACP_EPHEMERAL_FORK_SAVED") == ""}}}
		}
		if mode := os.Getenv("INITIAL_AGENT_MODE"); mode != "" {
			forkRes["modes"] = map[string]any{"currentModeId": mode, "availableModes": []map[string]any{{"id": "read-only", "name": "Read-only"}, {"id": "agent", "name": "Auto review"}}}
		}
		respond(*msg.ID, forkRes)
	case "_session/rewind":
		var p struct {
			SessionID string `json:"sessionId"`
			CursorID  string `json:"cursorId"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		if logPath := os.Getenv("FAKEACP_REWIND_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(bytes.ReplaceAll(msg.Params, []byte("\n"), []byte(" ")), '\n'))
				_ = f.Close()
			}
		}
		if !rewindOffered.Load() {
			respondErr(*msg.ID, -32601, "method not found: "+msg.Method)
			return
		}
		k, ok := cursorTurn(p.CursorID)
		if !ok || k > turnCount.Load() || p.SessionID != currentSession() {
			respondErr(*msg.ID, -32602, "invalid cursor")
			return
		}
		apply := func() {
			turnCount.Store(k - 1)
			storeTurns(k - 1)
		}
		// FAKEACP_REWIND_OUTCOME: "" applies; refuse:<reason>, error:<code>,
		// exit-before and exit-after inject each answer the client classifies.
		switch outcome := os.Getenv("FAKEACP_REWIND_OUTCOME"); {
		case outcome == "":
			apply()
			respond(*msg.ID, map[string]any{"rewound": true})
		case strings.HasPrefix(outcome, "refuse:"):
			respond(*msg.ID, map[string]any{"rewound": false, "reason": strings.TrimPrefix(outcome, "refuse:")})
		case strings.HasPrefix(outcome, "error:"):
			code, _ := strconv.Atoi(strings.TrimPrefix(outcome, "error:"))
			respondErr(*msg.ID, code, "rewind failed")
		case outcome == "exit-before":
			os.Exit(1)
		case outcome == "exit-after":
			apply()
			os.Exit(1)
		case outcome == "hang":
			// Never answers: the client's Stop or timeout decides.
		case strings.HasPrefix(outcome, "delay:"):
			ms, _ := strconv.Atoi(strings.TrimPrefix(outcome, "delay:"))
			id := *msg.ID
			go func() {
				time.Sleep(time.Duration(ms) * time.Millisecond)
				apply()
				respond(id, map[string]any{"rewound": true})
			}()
		}
	case "session/delete":
		if logPath := os.Getenv("FAKEACP_DELETE_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, msg.Params, 0o600)
		}
		// FAKEACP_DELETE_HISTORY accumulates deletions across processes.
		if logPath := os.Getenv("FAKEACP_DELETE_HISTORY"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(bytes.ReplaceAll(msg.Params, []byte("\n"), []byte(" ")), '\n'))
				_ = f.Close()
			}
		}
		respond(*msg.ID, map[string]any{})
	case "session/close":
		if logPath := os.Getenv("FAKEACP_CLOSE_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, msg.Params, 0o600)
		}
		// FAKEACP_CLOSE_HOLD_FILE holds the answer until that file exists, so a
		// test can act while its client is still disposing the session.
		if hold := os.Getenv("FAKEACP_CLOSE_HOLD_FILE"); hold != "" {
			id := *msg.ID
			go func() {
				for {
					if _, err := os.Stat(hold); err == nil {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				respond(id, map[string]any{})
			}()
			break
		}
		respond(*msg.ID, map[string]any{})
	case "_session/async_task/stop":
		if logPath := os.Getenv("FAKEACP_STOP_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(msg.Params, '\n'))
				_ = f.Close()
			}
		}
		// Upstream finishes the task (publishing its terminal update under the
		// owning session) before answering {stopped:true}; unknown tasks and a
		// refused terminate answer {stopped:false}. Both pinned adapters keep one
		// task registry per root session, so a child session id is refused too
		// (TASK-STOP-1); a child's task is still reported under the child.
		var p struct {
			SessionID   string `json:"sessionId"`
			AsyncTaskID string `json:"asyncTaskId"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		owner, toolCallID := currentSession(), map[string]string{"task_1": "tc_bg", "task_2": "tc_bg2"}[p.AsyncTaskID]
		if p.AsyncTaskID == childRunningTask {
			owner, toolCallID = taskFlowChild, "tc_long"
		}
		behavior := os.Getenv("FAKEACP_TASK_STOP")
		if modeFile := os.Getenv("FAKEACP_TASK_STOP_MODE_FILE"); modeFile != "" {
			if data, err := os.ReadFile(modeFile); err == nil {
				behavior = strings.TrimSpace(string(data))
			}
		}
		if behavior == "unsupported" {
			respondErr(*msg.ID, -32601, "Method not found")
			return
		}
		if behavior == "unsupported-codex-cli" {
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{
				Code: -32601, Message: "private diagnostic",
				Data: json.RawMessage(`{"method":"_session/async_task/stop","chuckReason":"codex_cli_method_unsupported"}`),
			}})
			return
		}
		if behavior == "refuse" || toolCallID == "" || p.SessionID != currentSession() {
			respond(*msg.ID, map[string]any{"stopped": false})
			return
		}
		if gate := os.Getenv("FAKEACP_STOP_TERMINAL_GATE"); gate != "" {
			respond(*msg.ID, map[string]any{"stopped": true})
			go func() {
				for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
					if _, err := os.Stat(gate); err == nil {
						emitUpdateIn(owner, map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": p.AsyncTaskID, "state": "stopped", "toolCallId": toolCallID})
						return
					}
				}
			}()
			return
		}
		if behavior != "no-evidence" {
			emitUpdateIn(owner, map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": p.AsyncTaskID, "state": "stopped", "toolCallId": toolCallID})
		}
		respond(*msg.ID, map[string]any{"stopped": true})
	case "_session/steering":
		// The adapter owns the injected-vs-new-turn choice and reports it; the
		// scenario picks which one this run exercises. FAKEACP_STEER_LOG records
		// the params so a test can prove the steered text crossed the wire without
		// a second session/prompt.
		if logPath := os.Getenv("FAKEACP_STEER_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(bytes.ReplaceAll(msg.Params, []byte("\n"), []byte(" ")), '\n'))
				_ = f.Close()
			}
		}
		outcome := os.Getenv("FAKEACP_STEER_OUTCOME")
		if outcome == "" {
			outcome = "injected"
		}
		if outcome == "promptRequired" {
			var params struct {
				Meta struct {
					Steering struct {
						IdleBehavior string `json:"idleBehavior"`
					} `json:"steering"`
				} `json:"_meta"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			if params.Meta.Steering.IdleBehavior != "promptRequired" {
				respondErr(*msg.ID, -32602, "promptRequired was not requested")
				return
			}
			// Reproduce the idle race rather than merely returning a canned enum:
			// release the original prompt and wait until its response is on the wire
			// before reporting that this steer consumed nothing.
			if hold := os.Getenv("FAKEACP_HOLD_FILE"); hold != "" {
				_ = os.WriteFile(hold, []byte("go"), 0o600)
			}
			deadline := time.Now().Add(5 * time.Second)
			for _, gate := range []string{"FAKEACP_PROMPT_END_FILE", "FAKEACP_STEER_WAIT_FILE"} {
				if path := os.Getenv(gate); path != "" && !waitForFixtureGate(path, deadline) {
					respondErr(*msg.ID, -32603, "fixture timed out waiting for "+gate)
					return
				}
			}
		}
		if outcome == "reject" {
			respondErr(*msg.ID, -32602, "unsupported steering input")
			return
		}
		if outcome == "unsupported" {
			respondErr(*msg.ID, -32601, "method not found")
			return
		}
		steerOnce.Do(func() { close(steeredCh) })
		// Model consumption before acknowledgement, independently of the
		// promptRequired path which guarantees no consumption.
		if wait := os.Getenv("FAKEACP_STEER_ACK_FILE"); wait != "" {
			for {
				if _, err := os.Stat(wait); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		respond(*msg.ID, map[string]any{"outcome": outcome})
	case "session/prompt":
		id := *msg.ID
		if sessionNotFound(msg.Params) {
			respondErr(id, -32603, "Session not found")
			return
		}
		cancelMu.Lock()
		cancelCh, cancelClosed = make(chan struct{}), false
		cancelMu.Unlock()
		if dump := os.Getenv("FAKEACP_PROMPT_DUMP"); dump != "" {
			_ = os.WriteFile(dump, msg.Params, 0o600)
		}
		// FAKEACP_PROMPT_LOG appends one line per prompt so a test can count how
		// many provider turns actually crossed the wire, which FAKEACP_PROMPT_DUMP
		// cannot show because it overwrites.
		if logPath := os.Getenv("FAKEACP_PROMPT_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(bytes.ReplaceAll(msg.Params, []byte("\n"), []byte(" ")), '\n'))
				_ = f.Close()
			}
		}
		// Pinned codex-acp handles `/rename <name>` locally (thread/name/set) and
		// reports the explicit title as a session_info_update, with no model turn.
		var renameParams struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if json.Unmarshal(msg.Params, &renameParams) == nil && len(renameParams.Prompt) > 0 {
			lastPrompt.Store(renameParams.Prompt[0].Text)
		}
		if json.Unmarshal(msg.Params, &renameParams) == nil && len(renameParams.Prompt) == 1 && strings.HasPrefix(renameParams.Prompt[0].Text, "/rename ") {
			if os.Getenv("FAKEACP_RENAME_SILENT") == "" {
				emitUpdate(map[string]any{"sessionUpdate": "session_info_update", "title": strings.TrimPrefix(renameParams.Prompt[0].Text, "/rename ")})
			}
			respond(id, map[string]any{"stopReason": "end_turn"})
			return
		}
		// FAKEACP_PROMPT_REJECT_DATA fails the prompt the way the Claude adapter
		// reports a provider error: a bare `Internal error` with provider data,
		// or FAKEACP_PROMPT_REJECT_MESSAGE when the adapter appends its detail.
		// FAKEACP_PROMPT_REJECT_GATE limits the rejection to while that file exists.
		rejectGate := os.Getenv("FAKEACP_PROMPT_REJECT_GATE")
		_, gateErr := os.Stat(rejectGate)
		if data := os.Getenv("FAKEACP_PROMPT_REJECT_DATA"); data != "" && (rejectGate == "" || gateErr == nil) {
			message := "Internal error"
			if m := os.Getenv("FAKEACP_PROMPT_REJECT_MESSAGE"); m != "" {
				message = m
			}
			// FAKEACP_PROMPT_REJECT_AFTER_OUTPUT streams a reply chunk before the
			// error, as a provider that fails mid-turn does.
			if os.Getenv("FAKEACP_PROMPT_REJECT_AFTER_OUTPUT") != "" {
				emitChunk("working")
			}
			writeMessage(rpcMessage{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32603, Message: message, Data: json.RawMessage(data)}})
			return
		}
		// Run the scenario asynchronously so the read loop keeps handling the
		// client's permission reply / cancel while the scenario blocks.
		go func() {
			if path := os.Getenv("FAKEACP_UPDATE_OUTPUT_FILE"); path != "" {
				if raw, err := os.ReadFile(path); err == nil {
					var update map[string]any
					if json.Unmarshal(raw, &update) == nil {
						emitUpdate(update)
					}
				}
			}
			image := os.Getenv("FAKEACP_IMAGE_OUTPUT")
			if path := os.Getenv("FAKEACP_IMAGE_OUTPUT_FILE"); path != "" {
				if b, err := os.ReadFile(path); err == nil {
					image = string(b)
				}
			}
			if image != "" {
				var b map[string]any
				if json.Unmarshal([]byte(image), &b) == nil {
					emitUpdate(map[string]any{"sessionUpdate": "agent_message_chunk", "content": b})
				}
			}
			scenario := os.Getenv("FAKEACP_SCENARIO")
			// FAKEACP_FOLLOW_UP_REPLY answers a follow-up formulation prompt
			// (TS-16.R7) with that text, leaving every other turn to the scenario.
			if reply := os.Getenv("FAKEACP_FOLLOW_UP_REPLY"); reply != "" && bytes.Contains(msg.Params, []byte("formulating a follow-up")) {
				emitChunk(reply)
				scenario = "silent"
				if hold := os.Getenv("FAKEACP_FOLLOW_UP_HOLD"); hold != "" {
					for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
						if _, err := os.Stat(hold); err == nil {
							break
						}
					}
				}
			}
			stop := "end_turn"
			if dir := os.Getenv("FAKEACP_AGY_REPORT_DIR"); dir != "" && len(renameParams.Prompt) > 0 {
				stop = chatFixtureReport(dir, renameParams.Prompt[0].Text)
			} else if scenario != "silent" {
				stop = runScenario(scenario)
			}
			if len(renameParams.Prompt) > 0 && renameParams.Prompt[0].Text == "withdraw fixture controls" && os.Getenv("FAKEACP_AGY_CHAT") != "" {
				raw, _ := json.Marshal(map[string]any{"sessionId": currentSession()})
				writeMessage(rpcMessage{JSONRPC: "2.0", Method: "_chuck/chatCapabilities", Params: raw})
				emitUpdate(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}})
			}
			// Pinned Claude ACP forwards native rate_limit_info as a usage_update
			// `_claude/rateLimit` meta value (acp-agent.js:4919-4929).
			if raw := os.Getenv("FAKEACP_RATE_LIMIT"); raw != "" {
				var info map[string]any
				if json.Unmarshal([]byte(raw), &info) == nil {
					meta := map[string]any{"_claude/rateLimit": info}
					if model := os.Getenv("FAKEACP_RATE_MODEL"); model != "" {
						meta["_claude/model"] = model // attachUsageModel (acp-agent.js:2455-2465)
					}
					emitUpdate(map[string]any{"sessionUpdate": "usage_update", "used": 44000, "size": 200000, "_meta": meta})
				}
			}
			if failure := sessionFailureEnv("FAKEACP_FAILURE_UPDATE"); failure != nil {
				emitUpdate(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{
					"jetbrains": map[string]any{"air": map[string]any{"version": 1, "sessionFailure": failure}},
				}})
			}
			// codex-acp 1.12 publishes the requested file-change report as a
			// session_info_update before answering the prompt (TS-04.R66). A stale
			// report precedes it; its paths include out-of-scope entries.
			if os.Getenv("FAKEACP_FILE_REPORT") != "" {
				emitFileReports(msg.Params)
			}
			// Match the pinned Claude adapter: current context percentage comes
			// from a usage_update notification, while the prompt result carries
			// token accounting only.
			emitUpdate(map[string]any{"sessionUpdate": "usage_update", "used": 44000, "size": 200000})
			result := map[string]any{
				"stopReason": stop,
				"usage": map[string]any{
					"inputTokens": 42000, "outputTokens": 800,
					"cachedReadTokens": 1200, "cachedWriteTokens": 0, "totalTokens": 44000,
				},
			}
			failureBlock := os.Getenv("FAKEACP_FAILURE_RESULT_FIRST_BLOCK")
			if failure := sessionFailureEnv("FAKEACP_FAILURE_RESULT"); failure != nil &&
				(failureBlock == "" || len(renameParams.Prompt) > 0 && renameParams.Prompt[0].Text == failureBlock) {
				result["_meta"] = map[string]any{"jetbrains": map[string]any{"air": map[string]any{
					"version": 1, "sessionFailure": failure,
				}}}
			}
			respond(id, result)
			// FAKEACP_EXIT_AFTER_RESULT answers the prompt completely and then
			// exits, so the result and EOF reach the client back to back.
			if os.Getenv("FAKEACP_EXIT_AFTER_RESULT") != "" {
				os.Exit(0)
			}
			if ended := os.Getenv("FAKEACP_PROMPT_END_FILE"); ended != "" {
				if hold := os.Getenv("FAKEACP_HOLD_FILE"); hold != "" {
					_ = os.Remove(hold)
				}
				_ = os.WriteFile(ended, []byte("ended"), 0o600)
			}
		}()
	default:
		respondErr(*msg.ID, -32601, "method not found: "+msg.Method)
	}
}

func waitForFixtureGate(path string, deadline time.Time) bool {
	for {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

func sessionFailureEnv(name string) map[string]any {
	raw := os.Getenv(name)
	if raw == "" {
		return nil
	}
	var failure map[string]any
	if json.Unmarshal([]byte(raw), &failure) != nil || failure == nil {
		return nil
	}
	return failure
}

// Session configuration state. Both pinned adapters model configuration options
// as a select carrying a string currentValue, and both answer
// session/set_config_option with the REBUILT full option list rather than an
// acknowledgement — verified live against claude-agent-acp 0.59.0 and
// codex-acp 1.1.2, not read off their sources. The double reproduces that shape
// (and its failure modes) so a test cannot pass against a payload the real
// adapters never send (INV §17).
var (
	configMu     sync.Mutex
	configValues = map[string]string{}
	configOrder  []string
)

const (
	// Deliberately different from anything a test asks for, so a runtime that
	// skips a call or ignores the reported value cannot accidentally look correct.
	fakeDefaultModel  = "provider-default-model"
	fakeDefaultEffort = "default"
)

func initConfigOptions() {
	configMu.Lock()
	defer configMu.Unlock()
	configOrder = nil
	configValues = map[string]string{}
	add := func(id, value string) {
		if id == "" || id == os.Getenv("FAKEACP_MISSING_OPTION") {
			return
		}
		configOrder = append(configOrder, id)
		configValues[id] = value
	}
	add("model", fakeDefaultModel)
	add("effort", fakeDefaultEffort)
	add("reasoning_effort", fakeDefaultEffort)
	add(os.Getenv("FAKEACP_FAST_OPTION"), "off")
	if modes := fakeModes(); len(modes) > 0 && os.Getenv("FAKEACP_LEGACY_MODES") == "" {
		add("mode", modes[0])
	}
}

// applyInitialOptions applies a setup request's `configOptions` in order the
// way both refreshed adapters do: an unknown id, or one named in
// FAKEACP_INITIAL_SKIP (a refused value), is skipped and keeps its value. Each
// request's entries are appended as one line to FAKEACP_INITIAL_LOG.
func applyInitialOptions(params json.RawMessage, extraSkip ...string) {
	var req struct {
		ConfigOptions []struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(params, &req)
	if logPath := os.Getenv("FAKEACP_INITIAL_LOG"); logPath != "" {
		line, _ := json.Marshal(req.ConfigOptions)
		if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	skip := strings.Split(strings.Join(append([]string{os.Getenv("FAKEACP_INITIAL_SKIP")}, extraSkip...), ","), ",")
	configMu.Lock()
	defer configMu.Unlock()
	for _, e := range req.ConfigOptions {
		if _, ok := configValues[e.ConfigID]; ok && !slices.Contains(skip, e.ConfigID) {
			configValues[e.ConfigID] = e.Value
		}
	}
}

// fakeModes is FAKEACP_MODE_OPTIONS split on commas: the permission modes the
// pinned Claude adapter advertises as a "mode"-category select option.
func fakeModes() []string {
	if raw := os.Getenv("FAKEACP_MODE_OPTIONS"); raw != "" {
		return strings.Split(raw, ",")
	}
	return nil
}

// fakeConfigOptions renders the current option set in the pinned adapters' shape.
func fakeConfigOptions() []map[string]any {
	configMu.Lock()
	defer configMu.Unlock()
	out := make([]map[string]any, 0, len(configOrder))
	for _, id := range configOrder {
		rows := []map[string]any{{"value": configValues[id], "name": configValues[id]}}
		// FAKEACP_MODEL_ALIAS lists only `default` and that alias row, the way the
		// pinned Claude adapter lists `opus` rather than `claude-opus-5-5`.
		if alias := os.Getenv("FAKEACP_MODEL_ALIAS"); alias != "" && id == "model" {
			rows = []map[string]any{{"value": "default", "name": "Default"}, {"value": alias, "name": alias}}
		}
		option := map[string]any{
			"id": id, "name": id, "type": "select", "currentValue": configValues[id], "options": rows,
		}
		// FAKEACP_UNREPORTED_OPTION advertises the option without a currentValue,
		// as an adapter that reports no state back does.
		if id == os.Getenv("FAKEACP_UNREPORTED_OPTION") {
			delete(option, "currentValue")
		}
		if id == "mode" {
			rows = nil
			for _, mode := range fakeModes() {
				rows = append(rows, map[string]any{"value": mode, "name": "Mode " + mode, "description": "Fake " + mode})
			}
			option["options"], option["category"], option["name"] = rows, "mode", "Mode"
		}
		out = append(out, option)
	}
	return out
}

// applyConfigOption mutates the session the way the real adapters do.
func applyConfigOption(id, value string) {
	configMu.Lock()
	defer configMu.Unlock()
	if _, ok := configValues[id]; !ok {
		return
	}
	// FAKEACP_IGNORE_OPTION accepts the call and keeps the old value: the silent
	// ignore BR-1 shipped, where the RPC envelope says success and the provider
	// runs something else.
	if id == os.Getenv("FAKEACP_IGNORE_OPTION") {
		return
	}
	configValues[id] = value
	if id != "model" {
		return
	}
	// The pinned Claude adapter answers a full model id with the alias row that
	// resolves to it (verified live against claude-agent-acp 0.75.1).
	if alias := os.Getenv("FAKEACP_MODEL_ALIAS"); alias != "" {
		configValues[id] = alias
	}
	// Setting the model rebuilds what the session offers. The pinned Claude
	// adapter drops the effort and fast options outright for a model that has
	// neither, which is why the order in FS-09.R57 is load-bearing.
	for _, dropped := range strings.Split(os.Getenv("FAKEACP_MODEL_DROPS"), ",") {
		if dropped == "" {
			continue
		}
		delete(configValues, dropped)
		kept := configOrder[:0]
		for _, existing := range configOrder {
			if existing != dropped {
				kept = append(kept, existing)
			}
		}
		configOrder = kept
	}
}

// runScenario replays a named sequence and returns the prompt stopReason.
func runScenario(name string) string {
	switch name {
	case "numbered_turns":
		// Turn N streams "reply N" as one agent message with the standard ACP
		// messageId "msg-N", the identity fork points record (TS-04.R110).
		// FAKEACP_FIRST_TURN_NO_ID streams turn 1 without one.
		n := turnCount.Add(1)
		storeTurns(n)
		// Like both pinned adapters, a live v1 cursor names the position
		// before this turn; the first turn and a `/` message get none.
		if text, _ := lastPrompt.Load().(string); cursorsOffered.Load() && n >= 2 && !strings.HasPrefix(text, "/") {
			emitUpdate(cursorUpdate(n))
		}
		if hold := os.Getenv("FAKEACP_FOURTH_TURN_HOLD"); n == 4 && hold != "" {
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(hold); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		update := map[string]any{
			"sessionUpdate": "agent_message_chunk", "messageId": "msg-" + strconv.FormatInt(n, 10),
			"content": map[string]any{"type": "text", "text": numberedReply(n)},
		}
		if n == 1 && os.Getenv("FAKEACP_FIRST_TURN_NO_ID") != "" {
			delete(update, "messageId")
		}
		emitUpdate(update)
		return "end_turn"

	case "", "stream_text":
		for _, chunk := range []string{"Sure, ", "I'll ", "do that."} {
			emitChunk(chunk)
			time.Sleep(time.Millisecond)
		}
		return "end_turn"

	case "stress_stream":
		chunks := envInt("FAKEACP_STRESS_CHUNKS", 500, 1, 10000)
		chunkBytes := envInt("FAKEACP_STRESS_CHUNK_BYTES", 128, 1, 4096)
		delay := time.Duration(envInt("FAKEACP_STRESS_DELAY_MS", 2, 0, 1000)) * time.Millisecond
		chunk := strings.Repeat("x", chunkBytes)
		for i := 0; i < chunks; i++ {
			emitChunk(chunk)
			if delay > 0 {
				time.Sleep(delay)
			}
		}
		return "end_turn"

	case "diagram_stream":
		// A Mermaid fence delivered across deltas, so a reader can watch the block stay a code
		// block while the fence is open and become a diagram once it closes (FS-03.R37, J3).
		delay := time.Duration(envInt("FAKEACP_DIAGRAM_DELAY_MS", 400, 0, 5000)) * time.Millisecond
		for _, chunk := range []string{
			"Here is the flow:\n\n```mer",
			"maid\ngraph TD;\n",
			"  Deck-->Agent;\n",
			"  Agent-->Task;\n",
			"```\n",
		} {
			emitChunk(chunk)
			time.Sleep(delay)
		}
		return "end_turn"

	case "diagram_injection":
		// A diagram whose source carries a script element and an HTML label, so J3 can confirm
		// neither reaches the page (FS-03.R38).
		emitChunk("```mermaid\ngraph TD;\n  A[\"<script>window.__injected = true;</script>\"]-->B[\"<img src=x onerror='window.__injected = true'>\"];\n```\n")
		return "end_turn"

	case "thought_stream":
		// codex-acp 1.12 reasoning: text blocks under agent_thought_chunk, then an
		// answer, then a second reasoning span (FS-03.A39).
		thought := func(text string) {
			emitUpdate(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": text}})
		}
		thought("Consider ")
		thought("the plan.")
		emitUpdate(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": ""}})
		emitChunk("Answer.")
		thought("Second thought.")
		emitChunk("Done.")
		return "end_turn"

	case "subagent_flow":
		// codex-acp 1.12 native children (CodexSubagentEventRouter): the
		// announcement goes out under the immediate parent's session, the
		// child's ordinary updates and permission request under its own. The
		// child reuses the root's raw tool-call id to prove scoping (FS-03.A40).
		const child, grandchild = "th_child_1", "th_grand_1"
		emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_1", "title": "Root ls", "kind": "execute", "rawInput": map[string]any{"command": "ls"}})
		emitUpdate(map[string]any{"sessionUpdate": "subagent_spawned", "subagentSessionId": child, "name": "researcher", "task": "Find the bug", "capabilities": map[string]any{}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "child thinks"}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "child says"}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_1", "name": "exec_command", "title": "Child grep", "kind": "execute", "rawInput": map[string]any{"command": "grep x"}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tc_1", "status": "completed",
			"content": []any{map[string]any{"type": "diff", "path": "child.go", "oldText": "a", "newText": "b"}}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "subagent_spawned", "subagentSessionId": grandchild, "name": "helper", "capabilities": map[string]any{}})
		emitUpdateIn(grandchild, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "grandchild says"}})
		emitUpdateIn("th_never_announced", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "orphan"}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "subagent_state_update", "subagentSessionId": grandchild, "state": "cancelled"})
		if os.Getenv("FAKEACP_CHILD_PERMISSION") != "" {
			id := reqSeq.Add(1)
			ch := registerPending(id)
			sendRequest(id, "session/request_permission", map[string]any{
				"sessionId": child, "reason": "child command",
				"toolCall": map[string]any{"toolCallId": "tc_1", "title": "Child rm", "kind": "execute"},
				"options": []any{
					map[string]any{"optionId": "opt_allow", "name": "Allow", "kind": "allow_once"},
					map[string]any{"optionId": "opt_reject", "name": "Reject", "kind": "reject_once"},
				},
			})
			select {
			case <-ch:
			case <-promptCancel():
				return "cancelled"
			}
		}
		if os.Getenv("FAKEACP_CHILD_QUESTION") != "" {
			if stop := askQuestion(child, "tc_1"); stop != "end_turn" {
				return stop
			}
		}
		emitUpdate(map[string]any{"sessionUpdate": "subagent_state_update", "subagentSessionId": child, "state": "completed"})
		emitChunk("root done")
		return "end_turn"

	case "activity_showcase":
		// Real-browser fixture for the runtime-activity composition (TS-08.R59):
		// live reasoning, a nested child with a grandchild, and a root
		// background task left running so Stop can be exercised.
		// FAKEACP_SHOWCASE_PAUSE_MS widens the default 300ms gaps so a real
		// browser driver (ui/scripts/turns-journey.mjs) has a window to focus
		// and interact with live activity mid-turn; unset, behavior is unchanged.
		pauseMs := envInt("FAKEACP_SHOWCASE_PAUSE_MS", 300, 0, 10000)
		pause := func() { time.Sleep(time.Duration(pauseMs) * time.Millisecond) }
		for _, text := range []string{"Weighing whether to split the work… ", "a researcher can read the logs while I fix the parser."} {
			emitUpdate(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": text}})
			pause()
		}
		emitChunk("I'll delegate the log reading and start the dev server.\n")
		const child, grandchild = "th_showcase_child", "th_showcase_grand"
		emitUpdate(map[string]any{"sessionUpdate": "subagent_spawned", "subagentSessionId": child, "name": "researcher", "task": "Find where the parser drops the last line", "capabilities": map[string]any{}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Start with the tokenizer tests."}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_1", "name": "exec_command", "title": "rg lastLine", "kind": "execute", "rawInput": map[string]any{"command": "rg lastLine"}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tc_1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "parser.go:88"}}}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "subagent_spawned", "subagentSessionId": grandchild, "name": "checker", "capabilities": map[string]any{}})
		emitUpdateIn(grandchild, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Confirmed: the loop exits before flushing."}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "subagent_state_update", "subagentSessionId": grandchild, "state": "completed"})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "The parser returns before flushing its buffer at parser.go:88."}})
		emitUpdate(map[string]any{"sessionUpdate": "subagent_state_update", "subagentSessionId": child, "state": "completed"})
		pause()
		emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_bg", "name": "exec_command", "title": "npm run dev", "kind": "execute", "rawInput": map[string]any{"command": "npm run dev"}})
		emitUpdate(map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": "task_1", "name": "npm run dev", "taskType": "shell", "canStop": true, "toolCallId": "tc_bg"})
		emitChunk("The dev server keeps running in the background; the parser fix is next.")
		return "end_turn"

	case "steer_backgrounds_tool":
		// claude-agent-acp 0.85.1 with CLI 2.1.286: a steer moves the running
		// Bash call to the background instead of aborting it. The tool result
		// carries the AIR marker (tool-calls/background.js) and the task is
		// announced with the same toolCallId (async-tasks.js).
		backgrounded := map[string]any{"jetbrains": map[string]any{"air": map[string]any{"version": 1, "asyncTasks": map[string]any{"backgrounded": true}}}}
		started := func(id, command string) {
			emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "name": "Bash", "title": command, "kind": "execute", "status": "in_progress", "rawInput": map[string]any{"command": command}})
		}
		moved := func(id, task, command string) {
			emitUpdate(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "completed", "_meta": backgrounded,
				"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "Command running in background with ID: " + task}}}})
			emitUpdate(map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": task, "name": command, "taskType": "local_bash", "canStop": true, "toolCallId": id})
		}
		started("tc_bg", "npm run build")
		select {
		case <-steeredCh:
		case <-promptCancel():
			return "cancelled"
		case <-time.After(10 * time.Second):
			return "end_turn"
		}
		moved("tc_bg", "task_1", "npm run build")
		emitChunk("Noted; checking the other file while the build runs.")
		emitUpdate(map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": "task_1", "state": "completed", "toolCallId": "tc_bg"})
		started("tc_bg2", "npm run dev")
		moved("tc_bg2", "task_2", "npm run dev")
		return "end_turn"

	case "notice_flow":
		// claude-agent-acp 0.85.1 noticeUpdate / noticeOrTranscriptUpdate shapes
		// (session-notices.js): a notice when offered, bold-label text otherwise.
		emitChunk("Before.")
		emitNotice("info", "Context compacted", nil)
		desc := "Five-hour limit at 90%."
		emitNotice("warning", "Usage limit approaching", &desc)
		emitNotice("error", "Hook failed", nil)
		emitUpdate(map[string]any{"sessionUpdate": "notice", "severity": "info", "title": "  "})
		emitChunk("After.")
		return "end_turn"

	case "task_flow":
		// codex-acp 2.1 background terminals (CodexBackgroundTerminalTasks):
		// the tool call is marked backgrounded, then the task is announced under
		// its owning session. A child reuses the root's raw task id, and the
		// root announcement repeats as a replayed duplicate (FS-03.A41).
		// FAKEACP_CHILD_TASK=running leaves a child command running under a live
		// child, with codex-acp's root-unique wire id, for a targeted stop.
		const child = taskFlowChild
		emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_bg", "name": "exec_command", "title": "npm run dev", "kind": "execute", "rawInput": map[string]any{"command": "npm run dev"}})
		emitUpdate(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tc_bg", "_meta": map[string]any{"jetbrains": map[string]any{"air": map[string]any{"asyncTasks": map[string]any{"backgrounded": true}}}}})
		spawn := map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": "task_1", "name": "npm run dev", "taskType": "shell", "showInTranscript": false, "canStop": os.Getenv("FAKEACP_TASK_NON_STOPPABLE") == "", "toolCallId": "tc_bg"}
		emitUpdate(spawn)
		emitUpdate(spawn)
		emitUpdate(map[string]any{"sessionUpdate": "subagent_spawned", "subagentSessionId": child, "name": "researcher", "capabilities": map[string]any{}})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": "task_1", "name": "go test", "taskType": "shell", "canStop": true, "toolCallId": "tc_c"})
		emitUpdateIn(child, map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": "task_1", "state": "completed", "toolCallId": "tc_c"})
		if os.Getenv("FAKEACP_CHILD_TASK") == "running" {
			emitUpdateIn(child, map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": childRunningTask, "name": "npm run watch", "taskType": "shell", "canStop": true, "toolCallId": "tc_long"})
			return "end_turn"
		}
		emitUpdate(map[string]any{"sessionUpdate": "subagent_state_update", "subagentSessionId": child, "state": "completed"})
		return "end_turn"

	case "tool_flow":
		emitUpdate(map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": "tc_1",
			"title": "Edit main.go", "kind": "edit", "status": "in_progress",
			"rawInput": map[string]any{"path": "main.go"},
		})
		emitUpdate(map[string]any{
			"sessionUpdate": "tool_call_update", "toolCallId": "tc_1", "status": "completed",
			"content": []any{map[string]any{"type": "diff", "path": "main.go", "oldText": "a", "newText": "b"}},
		})
		return "end_turn"

	case "big_frame":
		big := strings.Repeat("x", 100*1024)
		emitUpdate(map[string]any{
			"sessionUpdate": "tool_call_update", "toolCallId": "tc_big", "status": "completed",
			"content": []any{map[string]any{"type": "text", "text": big}},
		})
		return "end_turn"

	case "malformed_then_valid":
		writeRaw("{ this is not valid json }")
		emitChunk("recovered")
		return "end_turn"

	case "context_mid_turn":
		// Emit usage_update mid-turn, then a marker chunk, then block on the
		// hold file before ending the turn — simulating a long-running turn
		// so a test can assert the dashboard status already reflects the
		// fresh context_pct while the turn is still open (TS-04.R25).
		emitUpdate(map[string]any{"sessionUpdate": "usage_update", "used": 150000, "size": 200000})
		emitChunk("usage applied")
		if hold := os.Getenv("FAKEACP_HOLD_FILE"); hold != "" {
			for {
				if _, err := os.Stat(hold); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		return "end_turn"

	case "hold_turn":
		// A turn that stays open until the test releases it and that honors
		// session/cancel — the two ways a turn ends while a follow-up is held
		// (FS-03.R49). Once the hold file exists every later turn runs straight
		// through, which is what lets the released message run as the next turn.
		// FAKEACP_HOLD_SILENT holds without output: a prompt the provider never answered.
		if os.Getenv("FAKEACP_HOLD_SILENT") == "" {
			emitChunk("working")
		}
		hold := os.Getenv("FAKEACP_HOLD_FILE")
		for {
			if hold != "" {
				if _, err := os.Stat(hold); err == nil {
					return "end_turn"
				}
			}
			// FAKEACP_HOLD_IGNORE_CANCEL keeps running after session/cancel and
			// still answers end_turn: the late-completion race (FS-03.R9).
			cancelled := promptCancel()
			if os.Getenv("FAKEACP_HOLD_IGNORE_CANCEL") != "" {
				cancelled = nil
			}
			select {
			case <-cancelled:
				return "cancelled"
			case <-time.After(5 * time.Millisecond):
			}
		}

	case "permission", "permission_approve", "permission_deny", "permission_timeout":
		return permissionScenario()

	case "retrieval":
		// A sidecar retrieval call: the tool call announces itself, asks
		// permission, and on approval completes and answers (TS-15.R4).
		// FAKEACP_TOOL_CALL, a JSON object, replaces the announced call's
		// identity fields with an adapter's authentic wire shape.
		title := os.Getenv("FAKEACP_PERMISSION_TITLE")
		emitChunk("Let me search. ")
		call := map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc_p", "title": title, "kind": "other", "status": "pending"}
		if raw := os.Getenv("FAKEACP_TOOL_CALL"); raw != "" {
			_ = json.Unmarshal([]byte(raw), &call)
		}
		emitUpdate(call)
		if outcome := permissionScenario(); outcome != "end_turn" || !sentinelWritten() {
			return outcome
		}
		emitUpdate(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tc_p", "status": "completed"})
		emitChunk("answered from retrieval")
		return "end_turn"

	case "question":
		return askQuestion(currentSession(), "")

	case "async_question":
		if lastPrompt.Load() == "ask while working" {
			askQuestion(currentSession(), "")
			if os.Getenv("FAKEACP_SECOND_QUESTION") != "" {
				askQuestion(currentSession(), "")
			}
		}
		return runScenario("hold_turn")

	case "model_fallback":
		// The pinned Claude adapter's accepted refusal fallback: the SDK has
		// already switched, and the adapter reports the full option list with
		// the new model as config_option_update mid-turn (FS-03.R124).
		fallback := os.Getenv("FAKEACP_FALLBACK_MODEL")
		if fallback == "" {
			fallback = "fallback-model"
		}
		applyConfigOption("model", fallback)
		emitUpdate(map[string]any{"sessionUpdate": "config_option_update", "configOptions": fakeConfigOptions()})
		emitChunk("retried on the fallback model")
		return "end_turn"

	case "crash_midturn":
		if os.Getenv("FAKEACP_AGY_DIAGNOSTICS") != "" {
			emitAntigravityDiagnosticsFixture()
		}
		emitChunk("about to crash")
		_ = out.Flush()
		os.Exit(1)
		return "" // unreachable

	case "ignore_cancel":
		// Never end the turn and never react to session/cancel — the runtime must
		// escalate to SIGINT (techspec §8.4). Blocks until the process is signalled.
		emitChunk("working…")
		_ = out.Flush()
		select {}

	default:
		emitChunk("unknown scenario: " + name)
		return "end_turn"
	}
}

func envInt(key string, fallback, min, max int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		return fallback
	}
	return value
}

// permissionScenario requests permission for a tool and blocks until the client
// decides or cancels. On approval it creates the sentinel file.
func permissionScenario() string {
	id := reqSeq.Add(1)
	ch := registerPending(id)
	title := os.Getenv("FAKEACP_PERMISSION_TITLE")
	if title == "" {
		title = "Run ls"
	}
	options := []any{
		map[string]any{"optionId": "opt_allow", "name": "Allow", "kind": "allow_once"},
		map[string]any{"optionId": "opt_reject", "name": "Reject", "kind": "reject_once"},
	}
	if os.Getenv("FAKEACP_PERMISSION_ALLOW_ALWAYS_ONLY") == "1" {
		options = []any{
			map[string]any{"optionId": "opt_allow", "name": "Always", "kind": "allow_always"},
			map[string]any{"optionId": "opt_reject", "name": "Reject", "kind": "reject_once"},
		}
	}
	if os.Getenv("FAKEACP_PERMISSION_REJECT_ONLY") == "1" {
		options = []any{map[string]any{"optionId": "opt_reject", "name": "Reject", "kind": "reject_once"}}
	}
	toolCall := map[string]any{
		"toolCallId": "tc_p", "title": title, "kind": "execute",
		"rawInput": map[string]any{"command": "ls"},
	}
	// FAKEACP_PERMISSION_TOOL_CALL, a JSON object, replaces the request's
	// toolCall with an adapter's authentic wire shape.
	if raw := os.Getenv("FAKEACP_PERMISSION_TOOL_CALL"); raw != "" {
		toolCall = map[string]any{}
		_ = json.Unmarshal([]byte(raw), &toolCall)
	}
	sendRequest(id, "session/request_permission", map[string]any{
		"sessionId": currentSession(),
		"reason":    "run a shell command",
		"toolCall":  toolCall,
		"options":   options,
	})

	select {
	case resp := <-ch:
		switch outcome, optID := parseOutcome(resp.Result); outcome {
		case "selected":
			if optID == "opt_allow" {
				writeSentinel()
			}
			return "end_turn"
		default: // "cancelled"
			return "cancelled"
		}
	case <-promptCancel():
		return "cancelled"
	}
}

// defaultQuestion is a required single-choice form, as the pinned adapters
// send for a structured question.
const defaultQuestion = `{"mode":"form","message":"Pick one","requestedSchema":{"type":"object",
"properties":{"choice":{"type":"string","title":"Choice","oneOf":[{"const":"a","title":"A"},{"const":"b","title":"B"}]}},"required":["choice"]}}`

// askQuestion sends an elicitation/create (FAKEACP_QUESTION, else
// defaultQuestion) under session and appends each reply as one JSON line to
// FAKEACP_QUESTION_LOG. FAKEACP_QUESTION_WITHDRAW sends $/cancel_request after
// that delay; FAKEACP_QUESTION_ABANDON ends the turn without awaiting it.
func askQuestion(session, toolCallID string) string {
	id := reqSeq.Add(1)
	ch := registerPending(id)
	raw := os.Getenv("FAKEACP_QUESTION")
	if raw == "" {
		raw = defaultQuestion
	}
	// Raw values keep the schema's property order, as a real adapter sends it.
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal([]byte(raw), &fields)
	params := map[string]any{}
	for k, v := range fields {
		params[k] = v
	}
	if _, ok := params["sessionId"]; !ok {
		params["sessionId"] = session
	}
	if toolCallID != "" {
		params["toolCallId"] = toolCallID
	}
	sendRequest(id, "elicitation/create", params)
	logReply := func(resp rpcMessage) {
		path := os.Getenv("FAKEACP_QUESTION_LOG")
		if path == "" {
			return
		}
		line, _ := json.Marshal(map[string]any{"result": resp.Result, "error": resp.Error})
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	if os.Getenv("FAKEACP_QUESTION_ABANDON") != "" {
		go func() { logReply(<-ch) }()
		emitChunk("moved on")
		return "end_turn"
	}
	if d, err := time.ParseDuration(os.Getenv("FAKEACP_QUESTION_WITHDRAW")); err == nil {
		time.Sleep(d)
		cancel, _ := json.Marshal(map[string]any{"requestId": id})
		writeMessage(rpcMessage{JSONRPC: "2.0", Method: "$/cancel_request", Params: cancel})
	}
	select {
	case resp := <-ch:
		logReply(resp)
		return "end_turn"
	case <-promptCancel():
		go func() { logReply(<-ch) }()
		return "cancelled"
	}
}

func parseOutcome(result json.RawMessage) (string, string) {
	var r struct {
		Outcome struct {
			Outcome  string `json:"outcome"`
			OptionID string `json:"optionId"`
		} `json:"outcome"`
	}
	_ = json.Unmarshal(result, &r)
	return r.Outcome.Outcome, r.Outcome.OptionID
}

// sentinelWritten reports whether an approved tool wrote FAKEACP_SENTINEL.
func sentinelWritten() bool {
	_, err := os.Stat(os.Getenv("FAKEACP_SENTINEL"))
	return os.Getenv("FAKEACP_SENTINEL") != "" && err == nil
}

func writeSentinel() {
	if path := os.Getenv("FAKEACP_SENTINEL"); path != "" {
		_ = os.WriteFile(path, []byte("ran"), 0o644)
	}
}

// --- request/response plumbing ---

func registerPending(id int64) chan rpcMessage {
	ch := make(chan rpcMessage, 1)
	pendingMu.Lock()
	pending[id] = ch
	pendingMu.Unlock()
	return ch
}

func routeResponse(id int64, msg rpcMessage) {
	pendingMu.Lock()
	ch, ok := pending[id]
	if ok {
		delete(pending, id)
	}
	pendingMu.Unlock()
	if ok {
		ch <- msg
	}
}

func sendRequest(id int64, method string, params map[string]any) {
	raw, _ := json.Marshal(params)
	// FAKEACP_STRING_IDS sends request ids as strings, as the Antigravity
	// 1.5.20 front process does under --process-per-session.
	if os.Getenv("FAKEACP_STRING_IDS") != "" {
		frame, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": stringIDPrefix + strconv.FormatInt(id, 10), "method": method, "params": json.RawMessage(raw)})
		writeRaw(string(frame))
		return
	}
	writeMessage(rpcMessage{JSONRPC: "2.0", ID: &id, Method: method, Params: raw})
}

const stringIDPrefix = "jetski-acp-front:"

// stringIDResponse decodes a client reply to a string-id request.
func stringIDResponse(line []byte) (int64, rpcMessage, bool) {
	var frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
	}
	var id string
	if json.Unmarshal(line, &frame) != nil || frame.Method != "" || json.Unmarshal(frame.ID, &id) != nil {
		return 0, rpcMessage{}, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, stringIDPrefix), 10, 64)
	if err != nil {
		return 0, rpcMessage{}, false
	}
	return n, rpcMessage{JSONRPC: "2.0", ID: &n, Result: frame.Result}, true
}

// emitAvailableCommands publishes the FAKEACP_COMMANDS array (raw ACP command
// items) as an available_commands_update, or nothing when the env var is unset.
func emitAvailableCommands() {
	raw := os.Getenv("FAKEACP_COMMANDS")
	if raw == "" {
		return
	}
	var cmds []any
	if err := json.Unmarshal([]byte(raw), &cmds); err != nil {
		return
	}
	emitUpdate(map[string]any{
		"sessionUpdate":     "available_commands_update",
		"availableCommands": cmds,
	})
}

// emitLoadHistory replays FAKEACP_LOAD_HISTORY prior turns as session/update
// frames during session/load, the way an adapter restores provider-native
// context. Each turn carries an assistant chunk and a completed tool call, so a
// test can prove several event kinds are gated, not just assistant text.
func emitLoadHistory() {
	turns, err := strconv.Atoi(os.Getenv("FAKEACP_LOAD_HISTORY"))
	if err != nil || turns <= 0 {
		return
	}
	for i := 1; i <= turns; i++ {
		id := "history-tool-" + strconv.Itoa(i)
		emitChunk("replayed answer " + strconv.Itoa(i))
		emitUpdate(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    id,
			"title":         "Read",
			"rawInput":      map[string]any{"file_path": "/tmp/history.txt"},
			"status":        "in_progress",
		})
		emitUpdate(map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    id,
			"status":        "completed",
			"content":       []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "old file body"}}},
		})
	}
}

func emitNotice(severity, title string, description *string) {
	if !noticesOffered.Load() {
		text := "**" + title + "**"
		if description != nil {
			text += ": " + *description
		}
		emitChunk(text)
		return
	}
	update := map[string]any{"sessionUpdate": "notice", "severity": severity, "title": title}
	if description != nil {
		update["description"] = *description
	} else {
		update["description"] = nil
	}
	emitUpdate(update)
}

func emitChunk(text string) {
	emitUpdate(map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"content":       map[string]any{"type": "text", "text": text},
	})
}

func emitUpdate(update map[string]any) {
	emitUpdateIn(currentSession(), update)
}

func emitUpdateIn(session string, update map[string]any) {
	raw, _ := json.Marshal(map[string]any{"sessionId": session, "update": update})
	writeMessage(rpcMessage{JSONRPC: "2.0", Method: "session/update", Params: raw})
}

func respond(id int64, result any) {
	raw, _ := json.Marshal(result)
	writeMessage(rpcMessage{JSONRPC: "2.0", ID: &id, Result: raw})
}

func respondErr(id int64, code int, message string) {
	writeMessage(rpcMessage{JSONRPC: "2.0", ID: &id, Error: &rpcError{Code: code, Message: message}})
}

func writeMessage(msg rpcMessage) {
	b, _ := json.Marshal(msg)
	writeRaw(string(b))
}

func writeRaw(s string) {
	writeMu.Lock()
	defer writeMu.Unlock()
	_, _ = out.WriteString(s)
	_ = out.WriteByte('\n')
	_ = out.Flush()
}

func emitFileReports(promptParams json.RawMessage) {
	var p struct {
		Meta struct {
			JetBrains struct {
				Air struct {
					Request struct {
						RequestID string `json:"requestId"`
					} `json:"agentFileChangeReportRequest"`
				} `json:"air"`
			} `json:"jetbrains"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(promptParams, &p)
	report := func(requestID string, paths []string) {
		emitUpdate(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"jetbrains": map[string]any{"air": map[string]any{
			"version": 1,
			"agentFileChangeReport": map[string]any{
				"version": 1, "requestId": requestID, "status": "reported", "paths": paths,
				"declaredComplete": false, "truncated": false,
				"uncertainty": "Codex turn diffs may omit same-content renames and changes made outside apply_patch.",
			},
		}}}})
	}
	report("fcr-stale", []string{"stale.go"})
	if id := p.Meta.JetBrains.Air.Request.RequestID; id != "" {
		report(id, []string{"main.go", "/etc/passwd", "../outside.go", "main.go"})
		report(id, []string{"duplicate.go"})
	}
}

// turnCount numbers numbered_turns prompts; forkCut is the turn a fork point
// cut this process's forked session at (0: none).
var turnCount, forkCut atomic.Int64

// forkCutOf reads `_meta.jetbrains.air.fork.messageId` "msg-K" as K.
func forkCutOf(meta json.RawMessage) int64 {
	var m struct {
		JetBrains struct {
			Air struct {
				Fork struct {
					Version   int    `json:"version"`
					MessageID string `json:"messageId"`
				} `json:"fork"`
			} `json:"air"`
		} `json:"jetbrains"`
	}
	if json.Unmarshal(meta, &m) != nil || m.JetBrains.Air.Fork.Version != 1 {
		return 0
	}
	k, err := strconv.ParseInt(strings.TrimPrefix(m.JetBrains.Air.Fork.MessageID, "msg-"), 10, 64)
	if err != nil {
		return 0
	}
	return k
}

// emitCutHistory replays numbered turns 1..cut as person and agent messages.
// cursorsOffered and rewindOffered record the client's session.cursors and
// sessionRewind declarations (FAKEACP_CURSORS / FAKEACP_REWIND); lastPrompt
// is the latest prompt's first text block.
var (
	cursorsOffered, rewindOffered atomic.Bool
	lastPrompt                    atomic.Value
)

// cursorUpdate is the cursor before numbered turn n, `before:turn-n`.
func cursorUpdate(n int64) map[string]any {
	caps := map[string]any{"fork": map[string]any{}}
	if rewindOffered.Load() {
		caps["rewind"] = map[string]any{}
	}
	return map[string]any{"sessionUpdate": "cursor_update", "cursorId": "before:turn-" + strconv.FormatInt(n, 10), "capabilities": caps}
}

// numberedReply is numbered turn n's reply text, "reply n";
// FAKEACP_SAME_REPLY gives every turn the same reply.
func numberedReply(n int64) string {
	if os.Getenv("FAKEACP_SAME_REPLY") != "" {
		return "same reply"
	}
	return "reply " + strconv.FormatInt(n, 10)
}

// cursorTurn reads `before:turn-K` as K; the first turn has no cursor.
func cursorTurn(id string) (int64, bool) {
	k, err := strconv.ParseInt(strings.TrimPrefix(id, "before:turn-"), 10, 64)
	return k, err == nil && strings.HasPrefix(id, "before:turn-") && k >= 2
}

// FAKEACP_STATE_FILE persists the numbered conversation's turn count across
// adapter restarts, as a provider's stored history does.
func storeTurns(n int64) {
	if path := os.Getenv("FAKEACP_STATE_FILE"); path != "" {
		_ = os.WriteFile(path, []byte(strconv.FormatInt(n, 10)), 0o600)
	}
}

func storedTurns() (int64, bool) {
	path := os.Getenv("FAKEACP_STATE_FILE")
	if path == "" {
		return 0, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	return n, err == nil && n > 0
}

func emitCutHistory() {
	cut := forkCut.Load()
	if os.Getenv("FAKEACP_FORK_WRONG_CUT") != "" {
		cut--
	}
	for i := int64(1); i <= cut; i++ {
		n := strconv.FormatInt(i, 10)
		emitUpdate(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "prompt " + n}})
		// FAKEACP_REPLAY_NO_CURSORS replays history without its cursors.
		if cursorsOffered.Load() && i >= 2 && os.Getenv("FAKEACP_REPLAY_NO_CURSORS") == "" {
			if i == 3 && os.Getenv("FAKEACP_REPLAY_CURSOR_OVERFLOW") != "" {
				for extra := int64(1_000_000); extra < 1_004_095; extra++ {
					emitUpdate(cursorUpdate(extra))
				}
			}
			emitUpdate(cursorUpdate(i))
		}
		emitUpdate(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "msg-" + n,
			"content": map[string]any{"type": "text", "text": numberedReply(i)}})
	}
}

// rejectMessage is the RPC error message for the FAKEACP_*_REJECT_DATA knobs.
func rejectMessage() string {
	if m := os.Getenv("FAKEACP_REJECT_MESSAGE"); m != "" {
		return m
	}
	return "Internal error"
}
