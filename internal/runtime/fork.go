package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AsaphNoam/Chuck/internal/attachment"
	"hash"
	"log/slog"
	"maps"
	"slices"
	"time"
)

// Native fork (FS-01.R36, TS-04.R65). Clone launches a fresh adapter process
// that forks the source's provider session through standard ACP session/fork;
// the provider conversation already holds the source context, so Codex gets no
// new instructions; Claude gets its resume layers as on load (TS-04.R101).
// Replayed history is dropped like session/load's: Chuck's own durable copy of
// the source transcript is the clone's record.

// EvForkBoundary marks where a clone's copied history ends and its own begins.
const EvForkBoundary = "fork_boundary"

// ForkBoundaryData links a clone back to its source.
type ForkBoundaryData struct {
	ForkedFromAgentID string `json:"forked_from_agent_id"`
	ForkedFromSeq     int64  `json:"forked_from_seq"`
}

// ErrForkUnavailable: the new peer did not advertise session fork, so no weaker
// clone path is attempted (FS-01.R36).
var ErrForkUnavailable = errors.New("runtime: this agent's runtime cannot fork its conversation")

const forkDeleteTimeout = 5 * time.Second

// sessionForkParams builds session/fork's params. Claude ACP 0.115.1 starts
// the fork's query inside session/fork, so it receives the same startup inputs
// as the replay load that follows; the adapter then reuses that query instead
// of starting a second one (TS-04.R101/R122). Copy-only peers ignore them.
func sessionForkParams(spec LaunchSpec, sourceSessionID string) map[string]any {
	mcp := make([]map[string]any, 0, len(spec.MCPServers))
	for _, m := range spec.MCPServers {
		mcp = append(mcp, mcpServerParam(m))
	}
	if spec.BackendType == "claude-acp" {
		return map[string]any{"sessionId": sourceSessionID, "cwd": spec.Cwd, "mcpServers": mcp, "_meta": claudeSessionMeta(spec, "")}
	}
	return map[string]any{
		"sessionId":             sourceSessionID,
		"cwd":                   spec.Cwd,
		"mcpServers":            mcp,
		"additionalDirectories": spec.StartAddDirs(),
	}
}

// openFork forks the plan's source session and returns the new provider
// session id and its response. Only a non-empty returned id is trusted. A plan
// with a fork point sends it only to a verified adapter, or forks at the next
// turn's standard cursor, then requires the fork's own replay to end at that
// turn's message (TS-04.R110/R128).
func (c *ChatRuntime) openFork(ctx context.Context, as *agentState, spec LaunchSpec) (string, json.RawMessage, error) {
	if spec.BackendType == antigravityBackendType {
		return c.openAntigravityFork(ctx, as, spec)
	}
	if !as.capabilities().CanFork() {
		return "", nil, ErrForkUnavailable
	}
	point := spec.Fork.ForkPoint
	params := withInitialConfig(sessionForkParams(spec, spec.Fork.SourceSessionID), initialConfigEntries(as, spec))
	switch {
	case spec.Fork.CursorID != "":
		// A standard cursor fork needs no adapter identity (TS-04.R128).
		if point == nil || point.Fingerprint == "" {
			return "", nil, &ForkRefusal{Reason: ForkReasonNoReplyIdentity}
		}
		params["cursorId"] = spec.Fork.CursorID
	case point != nil:
		if !ForkPointAdapterVerified(as.adapterInfo.Name, as.adapterInfo.Version) {
			return "", nil, &ForkRefusal{Reason: ForkReasonUnverifiedAdapter}
		}
		meta, _ := params["_meta"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		maps.Copy(meta, forkMeta(point))
		params["_meta"] = meta
	}
	as.mu.Lock()
	as.loadReplay = true
	as.replayMsg.reset()
	as.mu.Unlock()
	res, err := c.startupCall(ctx, as.transport, "session/fork", params)
	as.mu.Lock()
	as.loadReplay = false
	as.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	var body struct {
		SessionID string `json:"sessionId"`
		Meta      struct {
			Chuck struct {
				CompleteTurn *completeTurnProof `json:"completeTurn"`
			} `json:"chuck"`
		} `json:"_meta"`
	}
	if json.Unmarshal(res, &body) != nil || body.SessionID == "" {
		return "", nil, fmt.Errorf("runtime: session/fork returned no sessionId")
	}
	// Edit keeps an earlier turn only when the adapter proves it forked that
	// whole native turn, including trailing tool results (TS-04.R113).
	if spec.Fork.InPlace && point != nil && !body.Meta.Chuck.CompleteTurn.matches(point.MessageID) {
		c.deleteForkedSession(as, body.SessionID)
		return "", nil, &ForkRefusal{Reason: ForkReasonIncompleteTurn}
	}
	// Claude ACP's fork is reopened through the supported load path with this
	// generation's MCP/directory registrations before any
	// configuration or prompt (TS-04.R101). A fork point also needs the fork's
	// own replay, which Codex's fork does not send, so it loads too.
	if forkOpensByLoad(spec.BackendType) || point != nil {
		as.mu.Lock()
		as.loadReplay = true
		as.replayMsg.reset()
		as.mu.Unlock()
		loaded, err := c.startupCall(ctx, as.transport, "session/load", withInitialConfig(sessionLoadParams(spec, body.SessionID), initialConfigEntries(as, spec)))
		as.mu.Lock()
		as.loadReplay = false
		as.mu.Unlock()
		if err != nil {
			c.deleteForkedSession(as, body.SessionID)
			return "", nil, fmt.Errorf("runtime: open forked session: %w", err)
		}
		// Settings follow the final setup response: the load's effective
		// model, effort and Fast supersede the fork's (TS-04.R121). Identity
		// and the complete-turn proof stay the fork's.
		res = loaded
	}
	if point != nil {
		as.mu.Lock()
		replayed := as.replayMsg.fingerprint()
		as.replayMsg.reset()
		as.mu.Unlock()
		if replayed != point.Fingerprint {
			c.deleteForkedSession(as, body.SessionID)
			return "", nil, &ForkRefusal{Reason: ForkReasonProofFailed}
		}
	}
	return body.SessionID, res, nil
}

// completeTurnVersion is the private complete-turn proof version Chuck reads
// from the packaged adapters (TS-04.R113).
const completeTurnVersion = 1

// completeTurnProof is the packaged adapter's fork-response attestation that
// the fork retained the entire native turn ending at sourceMessageId.
type completeTurnProof struct {
	Version         int    `json:"version"`
	SourceMessageID string `json:"sourceMessageId"`
	Complete        bool   `json:"complete"`
}

func (p *completeTurnProof) matches(messageID string) bool {
	return p != nil && p.Version == completeTurnVersion && p.Complete && messageID != "" && p.SourceMessageID == messageID
}

// ForkRefusal is a fork Chuck declined or could not prove; the clone route
// reports its reason and leaves no partial state (TS-03.R86).
type ForkRefusal struct{ Reason string }

func (e *ForkRefusal) Error() string { return "runtime: " + e.Reason }

// forkOpensByLoad reports adapters whose fork returns an unregistered id.
func forkOpensByLoad(backendType string) bool { return backendType == "claude-acp" }

// deleteForkedSession removes a forked provider session whose local commit
// failed, best-effort, before the process is torn down (TS-01.R35, INV §15).
func (c *ChatRuntime) deleteForkedSession(as *agentState, sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), forkDeleteTimeout)
	defer cancel()
	if _, err := as.transport.Call(ctx, "session/delete", map[string]any{"sessionId": sessionID}); err != nil {
		slog.Warn("runtime: delete forked session after failed clone", "agent", as.agentID, "err", err)
	}
}

// writeForkPrefix commits the durable copy of the source's visible transcript
// under the clone's identity and sequence, then marks the boundary. The copy
// is persisted and indexed but not published: it is history, not live work.
// A failed append stops the copy so the launch can roll the clone back.
func (c *ChatRuntime) writeForkPrefix(as *agentState, plan *ForkPlan) error {
	c.mu.Lock()
	home := c.transcriptHome
	c.mu.Unlock()
	ids := map[string]bool{}
	var collect func(any)
	collect = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if id, ok := v["id"].(string); ok {
				if _, descriptor := v["sha256"]; descriptor {
					ids[id] = true
				}
			}
			for _, x := range v {
				collect(x)
			}
		case []any:
			for _, x := range v {
				collect(x)
			}
		}
	}
	for _, ev := range plan.Prefix {
		var v any
		if err := json.Unmarshal(ev.Data, &v); err != nil {
			return err
		}
		collect(v)
	}
	selected := make([]string, 0, len(ids))
	for id := range ids {
		selected = append(selected, id)
	}
	if len(selected) > 0 {
		if err := attachment.New(home).Clone(plan.SourceAgentID, as.agentID, selected); err != nil {
			return err
		}
	}
	for _, ev := range plan.Prefix {
		ev.Generation = as.generation
		// A copied turn end belongs to the source's native session (TS-02.R65);
		// it keeps only a marker so Edit/Fork from here can say why.
		orig := ev.ForkPoint
		ev.ForkPoint, ev.Fork, ev.TurnStartSeq, ev.Point, ev.Target = nil, nil, 0, nil, nil
		if ev.Type == EvTurnEnd && ev.ActivityID == "" {
			// The reply fingerprint is content proof, not identity: a cursor
			// fork ending at the copied turn still proves its replay (TS-04.R128).
			copied := &ForkPoint{Copied: true}
			if orig != nil {
				copied.Fingerprint = orig.Fingerprint
			}
			ev.ForkPoint = copied
		}
		// Clone history is persisted, not replayed as live activity.
		obs := as.journal.Commit(CommitRequest{Event: ev, Committed: as.recordCommitted, Unpublished: true, IndexedByCaller: plan.Antigravity != nil})
		if !obs.Committed() || !obs.IndexOK {
			return fmt.Errorf("runtime: write clone history at seq %d", obs.Event.Seq)
		}
	}
	lineage := ForkBoundaryData{ForkedFromAgentID: plan.SourceAgentID, ForkedFromSeq: plan.SourceSeq}
	if plan.Antigravity == nil {
		c.emit(as, EvForkBoundary, lineage)
	} else {
		data, _ := json.Marshal(lineage)
		obs := as.journal.Commit(CommitRequest{Event: Event{Generation: as.generation, Type: EvForkBoundary, Data: data},
			Committed: as.recordCommitted, Unpublished: true, IndexedByCaller: true, requireSync: true})
		if !obs.Committed() {
			return errors.New("runtime: could not persist the Antigravity fork boundary")
		}
	}
	if len(selected) > 0 {
		if err := attachment.New(home).Retain(as.agentID, selected); err != nil {
			return err
		}
	}
	return nil
}

// discardForkPersistence removes the clone's partial transcript and index rows
// after a failed launch, so no half-copied clone history survives (INV §15).
func (c *ChatRuntime) discardForkPersistence(as *agentState) {
	c.mu.Lock()
	ix := c.indexer
	c.mu.Unlock()
	defer as.releaseJournal()
	as.closeJournal(true)
	if ix != nil {
		if err := ix.RemoveAgent(as.agentID); err != nil {
			slog.Warn("runtime: remove clone index rows", "agent", as.agentID, "err", err)
		}
	}
}

// ForkPoint is the provider identity of one completed root turn's last agent
// message (TS-04.R110). It is persisted only inside the transcript record of
// that turn_end (TS-02.R65) and never serialized to clients: Event carries it
// as a json:"-" field that only the transcript writer and reader encode.
type ForkPoint struct {
	SessionID      string                   `json:"session_id"`
	MessageID      string                   `json:"message_id"`
	Fingerprint    string                   `json:"fingerprint"` // "sha256:<hex>" of the message text
	AdapterName    string                   `json:"adapter_name,omitempty"`
	AdapterVersion string                   `json:"adapter_version,omitempty"`
	History        *CompleteHistoryBoundary `json:"complete_history,omitempty"`
	HistoryBinding string                   `json:"history_binding,omitempty"`
	// Copied marks a turn end copied into a clone; it carries no identity.
	Copied bool `json:"copied,omitempty"`
}

// forkPointAdapters is Chuck's verified fork-point list: adapter identities
// shown to honour `_meta.jetbrains.air.fork` (TS-04.R110). Extend only with a
// recorded receipt. Earlier verified versions stay listed so points recorded
// before a managed refresh keep their source identity; the current peer must
// itself be listed and the fork's replay still proves the turn (TS-04.R122).
var forkPointAdapters = map[string][]string{
	"@agentclientprotocol/claude-agent-acp": {"0.85.1", "0.115.1"},
	"@agentclientprotocol/codex-acp":        {"2.1.1", "2.13.0"},
}

// ForkPointAdapterVerified reports whether an initialize identity may receive
// a fork point, or a recorded point's identity may be offered for forking.
func ForkPointAdapterVerified(name, version string) bool {
	return slices.Contains(forkPointAdapters[name], version)
}

// Fork refusal reasons (TS-03.R86), shown as the action's description.
const (
	ForkReasonNoForkPoint       = "Chuck has no fork point for this turn; it was recorded before forking at a turn was available."
	ForkReasonCopiedTurn        = "This turn was copied from the agent this one was cloned from; fork there, or from a turn after the copy."
	ForkReasonInjectedMessage   = "This message was sent while the agent was working; edit the message that began that turn."
	ForkReasonOtherSession      = "This turn belongs to an earlier provider session that a runtime switch replaced."
	ForkReasonUnverifiedAdapter = "This agent's adapter version is not verified to fork at a chosen turn."
	ForkReasonNotTurnBoundary   = "Forking needs a completed turn."
	ForkReasonProofFailed       = "The provider's fork did not end at the chosen turn, so no agent was created."
	ForkReasonIncompleteTurn    = "This agent's adapter could not prove it kept the complete earlier turn; update to the supported package to edit later messages."
	// ForkReasonNoCursor: no conversation point follows this turn (TS-04.R128).
	ForkReasonNoCursor = "The provider did not record a conversation point after this turn, for example because it was sent before Chuck recorded them. Fork from the latest turn instead."
	// ForkReasonNoReplyIdentity: the turn's final reply has no provider
	// message identity, so the fork's end cannot be proved.
	ForkReasonNoReplyIdentity = "This turn's final reply has no provider message identity, so Chuck cannot prove where a fork would end. Fork from the latest turn instead."
)

// messageTracker fingerprints the latest agent message by its standard ACP
// messageId. A chunk without an id invalidates the message: a turn whose last
// message has no id records no fork point.
type messageTracker struct {
	id   string
	hash hash.Hash
}

func (t *messageTracker) reset() { t.id, t.hash = "", nil }

// observe folds one agent_message_chunk's text into the tracker.
func (t *messageTracker) observe(params json.RawMessage) {
	var su struct {
		Update struct {
			MessageID *string `json:"messageId"`
			Content   struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &su) != nil {
		return
	}
	if su.Update.MessageID == nil || *su.Update.MessageID == "" {
		t.reset()
		return
	}
	if *su.Update.MessageID != t.id || t.hash == nil {
		t.id, t.hash = *su.Update.MessageID, sha256.New()
	}
	if su.Update.Content.Type == "text" {
		t.hash.Write([]byte(su.Update.Content.Text))
	}
}

// fingerprint is the adapters' own message fingerprint form, "" when unknown.
func (t *messageTracker) fingerprint() string {
	if t.id == "" || t.hash == nil {
		return ""
	}
	return "sha256:" + hex.EncodeToString(t.hash.Sum(nil))
}

// forkMeta is the only fork-point form both pinned adapters read.
func forkMeta(p *ForkPoint) map[string]any {
	return map[string]any{"jetbrains": map[string]any{"air": map[string]any{"fork": map[string]any{
		"version": 1, "messageId": p.MessageID, "messageFingerprint": p.Fingerprint,
	}}}}
}
