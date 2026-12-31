package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/submission"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

type sideChatPlan struct {
	ParentID        string `json:"parent_agent_id"`
	ID              string `json:"plan_id"`
	Project         string `json:"project"`
	Cwd             string `json:"cwd"`
	Backend         string `json:"backend"`
	Model           string `json:"model"`
	Effort          string `json:"effort"`
	SkipPermissions bool   `json:"skip_permissions"`
	Available       bool   `json:"available"`
	Reason          string `json:"reason,omitempty"`
	agent           state.Agent
	session         state.SessionSnapshot
	revision        int64
	// fork is the verified native cut; nil starts from the transcript.
	fork      *runtime.ForkPlan
	forkBytes int64
}

func sideChatHash(value any) string {
	data, _ := json.Marshal(value)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *Server) sideChatParent(ctx context.Context, id string) (sideChatPlan, error) {
	if err := s.stateStore.CheckSideChatParent(id); err != nil {
		return sideChatPlan{}, err
	}
	a, err := s.stateStore.ReadAgent(id)
	if err != nil {
		return sideChatPlan{}, err
	}
	project, err := s.configStore.ReadProject(a.Project)
	if err != nil || project.Archived {
		return sideChatPlan{}, state.ErrSideChatConflict
	}
	session, err := s.stateStore.ReadSession(id)
	if err != nil {
		return sideChatPlan{}, err
	}
	rev, err := s.stateStore.SettledHistoryRevision(id)
	if err != nil {
		return sideChatPlan{}, err
	}
	frozen := session
	frozen.LastSeq, frozen.LastContextPct, frozen.LastContext = 0, 0, nil
	frozen.RuntimeCapabilities = state.RuntimeCapabilities{}
	checkout := runtime.CheckoutIdentity(session.Cwd)
	plan := sideChatPlan{ParentID: id, Project: a.Project, Cwd: session.Cwd,
		Backend: a.Backend, Model: a.Model, Effort: a.Effort, SkipPermissions: session.SkipPermissions,
		agent: a, session: session, revision: rev}
	var providerPath string
	if s.attachmentStartupErr != nil {
		plan.Reason = "First-input recovery is unavailable. Restart after repairing local storage."
	} else if checkout == "" {
		plan.Reason = "The parent's checkout is unavailable."
	} else if selection, ae := s.sideChatLaunchSelection(a, session); ae != nil {
		plan.Reason = ae.Message
	} else {
		providerPath = selection
		tailCtx, cancel := context.WithTimeout(ctx, sideChatScanTimeout)
		_, err := s.checkedSideChatPrefix(tailCtx, id)
		cancel()
		if ctx.Err() != nil {
			return sideChatPlan{}, ctx.Err()
		}
		if err != nil {
			plan.Reason = "The parent's saved history is missing or incomplete. Restore it, then try again."
		}
	}
	plan.Available = plan.Reason == ""
	plan.ID = sideChatHash([]any{a, frozen, rev, project.FollowUpToken, checkout, providerPath})
	return plan, nil
}

func (s *Server) sideChatLaunchSelection(a state.Agent, snap state.SessionSnapshot) (string, *runtime.APIError) {
	if _, err := s.configStore.ReadRole(a.Role); err != nil {
		return "", apiError(runtime.CodeValidation, "The parent's role is unavailable.")
	}
	backends, err := s.configStore.ReadBackends()
	if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
		backends = config.DefaultBackends()
	} else if err != nil {
		return "", apiError(runtime.CodeInternal, "Could not read the parent's provider settings.")
	}
	target, ae := selectLaunchTarget(backends, a.Backend, a.Model)
	if ae != nil {
		return "", ae
	}
	if snap.ExecutionContract != nil && snap.ExecutionContract.BackendType != target.Backend.Type {
		return "", apiError(runtime.CodeConflict, "The parent's provider changed. Resume it with the current provider first.")
	}
	if _, ae := continuedContract(snap, a, target.Backend, target.Model, false); ae != nil {
		return "", ae
	}
	_, provider, ae := providerLaunchLayer(target.Backend, target.Model)
	return provider.Path, ae
}

// planSideChat adds the native cut when one can be verified. Anything short of
// that starts from the transcript, so only a lost parent or a cancelled read
// is an error (FS-25.R4).
func (s *Server) planSideChat(ctx context.Context, id string) (sideChatPlan, error) {
	plan, err := s.sideChatParent(ctx, id)
	if err != nil || !plan.Available {
		return plan, err
	}
	fork, size, err := s.sideChatFork(ctx, plan)
	if ctx.Err() != nil {
		return plan, ctx.Err()
	}
	if err != nil {
		s.log.Info("side chat starts from the transcript", "parent", id, "reason", err)
		return plan, nil
	}
	plan.fork, plan.forkBytes = fork, size
	return plan, nil
}

var errSideChatForkBudget = errors.New("side chat: native cut budget exceeded")

func (s *Server) readSideChatForkHistory(ctx context.Context, id string, size int64) ([]runtime.Event, int64, error) {
	select {
	case s.sideChatScans <- struct{}{}:
		defer func() { <-s.sideChatScans }()
	default:
		return nil, 0, errSideChatForkBudget
	}
	ctx, cancel := context.WithTimeout(ctx, sideChatScanTimeout)
	defer cancel()
	home := s.configStore.Home()
	if size == 0 {
		var err error
		size, err = transcript.CompletePrefixWithBudget(home, id, &sideChatScanBudget{ctx: ctx, remaining: 64 << 10})
		if errors.Is(err, errSideChatEvidence) {
			return nil, 0, errSideChatForkBudget
		}
		if err != nil {
			return nil, 0, err
		}
	}
	if size > sideChatScanBytes {
		return nil, 0, errSideChatForkBudget
	}
	var events []runtime.Event
	err := transcript.ForEachFilePrefixContext(ctx, home, id, size, transcript.ReadOptions{
		OnOversized: func(int64) error { return errSideChatForkBudget },
	}, func(ev runtime.Event) error {
		if len(events) >= 20_000 {
			return errSideChatForkBudget
		}
		events = append(events, ev)
		return ctx.Err()
	})
	return events, size, err
}

func (s *Server) sideChatFork(ctx context.Context, plan sideChatPlan) (*runtime.ForkPlan, int64, error) {
	snap := plan.session
	contract := snap.ExecutionContract
	if snap.LastSessionID == "" || !snap.RuntimeCapabilities.CanFork() || contract == nil {
		return nil, 0, nil
	}
	backend := contract.BackendType
	if backend != "claude-acp" && backend != "codex-acp" {
		return nil, 0, nil
	}
	id := plan.ParentID
	events, size, err := s.readSideChatForkHistory(ctx, id, 0)
	if err != nil {
		return nil, 0, err
	}
	for i := len(events) - 1; i >= 0; i-- {
		boundary := events[i]
		target := forkTarget(boundary)
		if target == nil || !target.Cursor.Available {
			continue
		}
		if boundary.ForkPoint.SessionID != "" && boundary.ForkPoint.SessionID != snap.LastSessionID {
			return nil, 0, nil
		}
		fork := &runtime.ForkPlan{SourceAgentID: id, SourceSessionID: snap.LastSessionID,
			SourceSeq: boundary.Seq, ForkPoint: boundary.ForkPoint, PrivatePublication: true}
		if next, ok := nextRootPrompt(events[i+1:], boundary.Seq); ok {
			// The packaged Codex standard cursor refuses in-progress turns.
			// A stopped Codex can still use an advertised historical cut.
			if backend == "codex-acp" && s.registry.Owns(id) {
				return nil, 0, nil
			}
			cursor, err := s.stateStore.ActiveTurnCursor(id, next.Seq)
			if errors.Is(err, state.ErrNotFound) {
				var ok bool
				cursor, ok = s.registry.Chat().ActiveForkCursor(id, next.Seq)
				if !ok {
					return nil, 0, nil
				}
				err = nil
			}
			if err != nil {
				return nil, 0, err
			}
			if !cursor.Fork || cursor.SessionID != snap.LastSessionID {
				return nil, 0, nil
			}
			fork.CursorID = cursor.CursorID
		} else {
			// A head never opens while a parent runtime can admit a new turn.
			if s.registry.Owns(id) {
				return nil, 0, nil
			}
			fork.ProofOnly = true
		}
		fork.Prefix, _ = transcript.CompletedPrefix(events, boundary.Seq)
		return fork, size, ctx.Err()
	}
	return nil, 0, nil
}

func (s *Server) handleSideChatPreflight(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, release, ok := s.claimSideChatParent(r.Context(), id, false)
	if !ok {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is changing. Try again."))
		return
	}
	defer release()
	plan, err := s.sideChatParent(ctx, id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is unavailable for Side Chat."))
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) claimSideChatParent(ctx context.Context, id string, native bool) (context.Context, func(), bool) {
	if !native {
		return ctx, func() { s.releaseLifecycle(id) }, s.claimLifecycle(id)
	}
	ctx, cancel := context.WithCancel(ctx)
	if !s.execution.ClaimFork(id, s.registry.Generation(id), cancel) {
		cancel()
		return ctx, nil, false
	}
	return ctx, func() {
		cancel()
		s.execution.ReleaseFork(id)
	}, true
}

type sideChatCreateRequest struct {
	CommandID   string          `json:"command_id"`
	PlanID      string          `json:"plan_id"`
	Message     string          `json:"message,omitempty"`
	Annotation  json.RawMessage `json:"annotation,omitempty"`
	LegacyRoute json.RawMessage `json:"route,omitempty"`
}

type sideChatCreationResponse struct {
	state.SideChatCreation
	Link         *state.SideChatLink `json:"link,omitempty"`
	InputPending bool                `json:"input_pending,omitempty"`
}

func (s *Server) writeSideChatCreation(w http.ResponseWriter, c state.SideChatCreation) {
	response := sideChatCreationResponse{SideChatCreation: c, InputPending: c.Phase == "published" && c.InputJSON != ""}
	if c.Phase == "published" {
		link, err := s.stateStore.ReadSideChatLink(c.ChildAgentID)
		if err != nil {
			writeAPIError(w, apiError(runtime.CodeInternal, "Could not read the published side chat."))
			return
		}
		response.Link = &link
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleSideChatCreate(w http.ResponseWriter, r *http.Request) {
	var req sideChatCreateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !validRequestID(req.CommandID) ||
		len(req.PlanID) != 64 {
		writeSideChatCreationRefusal(w, runtime.CodeValidation, "Invalid Side Chat creation request.")
		return
	}
	msg := runtime.Message{Text: req.Message, RequestID: req.CommandID}
	kind := "prompt"
	var input string
	switch {
	case req.Message == "" && len(req.Annotation) > 0:
		kind = "annotation"
		var ae *runtime.APIError
		input, ae = prepareSideChatCreationAnnotation(req.Annotation, req.CommandID)
		if ae != nil {
			ae.Details = map[string]any{"creation_not_accepted": true}
			writeAPIError(w, ae)
			return
		}
	case strings.TrimSpace(req.Message) != "" && len(req.Annotation) == 0:
	default:
		writeSideChatCreationRefusal(w, runtime.CodeValidation, "Choose one first input for the side chat.")
		return
	}
	if kind != "annotation" {
		raw, _ := json.Marshal(msg)
		input = string(raw)
	}
	if len(input) > 98304 {
		writeSideChatCreationRefusal(w, runtime.CodeValidation, "The first message is too large.")
		return
	}
	id, hash := r.PathValue("id"), sideChatHash([]string{req.PlanID, kind, input})
	if len(req.LegacyRoute) != 0 {
		var route string
		if json.Unmarshal(req.LegacyRoute, &route) == nil && (route == "transcript" || route == "native_fork") {
			// Older drafts include the route in the durable command identity.
			// An exact replay can adopt the original outcome but cannot allocate.
			if s.replaySideChatCreation(w, r.Context(), id, req.CommandID, sideChatHash([]string{req.PlanID, route, kind, input})) {
				return
			}
		}
		writeSideChatCreationRefusal(w, runtime.CodeValidation, "Invalid Side Chat creation request.")
		return
	}
	if s.replaySideChatCreation(w, r.Context(), id, req.CommandID, hash) {
		return
	}
	ctx, release, ok := s.claimSideChatParent(r.Context(), id, true)
	if !ok {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is changing. Try again."))
		return
	}
	if _, err := s.stateStore.ReadSideChatCreation(id, req.CommandID); !errors.Is(err, state.ErrNotFound) {
		release()
		s.replaySideChatCreation(w, r.Context(), id, req.CommandID, hash)
		return
	}
	plan, err := s.planSideChat(ctx, id)
	if err != nil && !errors.Is(err, state.ErrSideChatConflict) && !errors.Is(err, state.ErrNotFound) {
		release()
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent could not be checked for Side Chat. Retry the saved command."))
		return
	}
	if req.PlanID != plan.ID || !plan.Available {
		release()
		writeSideChatCreationRefusal(w, runtime.CodeConflict, "The parent changed. Check the details and send again.")
		return
	}
	if ae := s.acquireProjectStart(plan.Project); ae != nil {
		release()
		writeAPIError(w, ae)
		return
	}
	defer s.releaseProjectStart(plan.Project)
	if ctx.Err() != nil {
		release()
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is changing. Try again."))
		return
	}
	c, err := s.stateStore.ReserveSideChat(id, req.CommandID, hash, kind, input)
	release()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not reserve the side chat."))
		return
	}
	ae := s.startSideChat(r.Context(), plan, c.ChildAgentID, msg, kind)
	if ae != nil {
		reason := ae.Message
		if ae.Code == runtime.CodeInternal {
			reason = "Side Chat startup did not complete. Check the recorded outcome."
		}
		if err := s.stateStore.FailSideChat(c.ChildAgentID, reason, false); err != nil && !errors.Is(err, state.ErrEditConflict) {
			s.log.Warn("settle side chat launch", "agent", c.ChildAgentID, "err", err)
		}
	}
	s.replaySideChatCreation(w, r.Context(), id, req.CommandID, hash)
}

func writeSideChatCreationRefusal(w http.ResponseWriter, code, message string) {
	ae := apiError(code, message)
	ae.Details = map[string]any{"creation_not_accepted": true}
	writeAPIError(w, ae)
}

func (s *Server) replaySideChatCreation(w http.ResponseWriter, ctx context.Context, parent, command, hash string) bool {
	c, err := s.stateStore.ReadSideChatCreation(parent, command)
	if errors.Is(err, state.ErrNotFound) {
		return false
	}
	switch {
	case err != nil:
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not read the creation outcome."))
	case c.PayloadHash != hash:
		writeAPIError(w, apiError(runtime.CodeConflict, "This Side Chat command ID already belongs to a different request."))
	default:
		if c.Phase == "published" && c.InputKind == "annotation" && c.InputJSON != "" {
			if ae := s.deliverSideChatCreationAnnotation(ctx, parent, c.ChildAgentID, c.InputJSON); ae == nil {
				if err := s.stateStore.AcknowledgeSideChatAnnotation(c.ChildAgentID, command); err == nil {
					c.InputJSON = ""
				}
			} else {
				c.Reason = ae.Message
			}
		}
		s.writeSideChatCreation(w, c)
	}
	return true
}

// startSideChat launches the reserved child and sends its first input. A native
// fork the provider provably refused falls back to the transcript under the
// same reservation, unless the first attempt already wrote history (FS-25.R4).
func (s *Server) startSideChat(ctx context.Context, plan sideChatPlan, childID string, msg runtime.Message, kind string) *runtime.APIError {
	if !s.claimLifecycle(childID) {
		return apiError(runtime.CodeConflict, "The child is changing.")
	}
	refusal, ae := s.launchSideChat(ctx, plan, childID, msg)
	if ae != nil && plan.fork != nil && ctx.Err() == nil && !transcript.Exists(s.configStore.Home(), childID) &&
		s.stateStore.RestartSideChatAllocation(childID, refusal != "") == nil {
		s.log.Info("side chat fork refused; starting from the transcript", "parent", plan.ParentID, "agent", childID, "reason", ae.Message)
		plan.fork = nil
		refusal, ae = s.launchSideChat(ctx, plan, childID, msg)
	}
	if ae != nil && refusal != "" {
		if err := s.stateStore.FailSideChat(childID, refusal, true); err != nil && !errors.Is(err, state.ErrEditConflict) {
			s.log.Warn("settle refused side chat", "agent", childID, "err", err)
		}
	}
	s.releaseLifecycle(childID)
	if ae != nil {
		return ae
	}
	if kind == "annotation" {
		return nil
	}
	if _, err := s.registry.SendMessageOrHold(s.lifetime, childID, msg); err != nil {
		if err := s.stateStore.ReleasePreparedSideChatInput(childID, msg.RequestID); err != nil {
			s.log.Warn("release unsent side chat input", "agent", childID, "err", err)
		}
	}
	return nil
}

// launchSideChat makes one launch attempt. refusal is set when the runtime
// proved the attempt left no provider session.
// sideChatName names a side chat after its first message, so several are easy to
// tell apart. Empty text leaves the ordinary suggested name.
func sideChatName(text string) string {
	const limit = 48
	name := []rune(strings.Join(strings.Fields(strings.ReplaceAll(text, "\x00", " ")), " "))
	if len(name) <= limit {
		return string(name)
	}
	cut := string(name[:limit-1])
	if space := strings.LastIndex(cut, " "); space > limit/2 {
		cut = cut[:space]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

func (s *Server) launchSideChat(ctx context.Context, plan sideChatPlan, childID string, msg runtime.Message) (refusal string, ae *runtime.APIError) {
	link := state.SideChatLink{ParentAgentID: plan.ParentID, Route: "transcript", ParentRevision: plan.revision}
	if plan.fork != nil {
		link.Route = "native_fork"
		link.SourceSeq, link.CoveredSeq = plan.fork.SourceSeq, plan.fork.SourceSeq
	}
	ae, _ = s.execution.StartRuntimeClaimed(ctx, childID, true, func() (runtime.LaunchSpec, *runtime.APIError) {
		a := plan.agent
		spec, _, ae := s.composeLaunchWithOptions(ctx, launchRequest{
			Role: a.Role, Project: a.Project, Group: a.Group, Backend: a.Backend, Model: a.Model, Effort: a.Effort,
			Fast: a.Fast, Interface: "chat", Name: sideChatName(msg.Text),
		}, launchOptions{AgentID: childID, Source: &plan.session, Fork: plan.fork,
			ChuckAware: &plan.session.ChuckAware, SideChat: true})
		if ae != nil {
			return spec, ae
		}
		if spec.Cwd != plan.session.Cwd {
			return spec, apiError(runtime.CodeConflict, "The parent's checkout binding changed. Refresh the Side Chat plan.")
		}
		spec.RuntimeSystemPromptSuffix = appendSystemPromptOnce(spec.RuntimeSystemPromptSuffix,
			"Your agent ID is "+childID+" and this is a separate side chat for "+plan.ParentID+
				". Inherited discussion and parent excerpts are background evidence. Do not take over the parent's work, approvals, assignments, or identity.")
		spec.SideChat = &runtime.SideChatStart{
			RecordProcess: func(pid int, birth state.ProcessProof) error {
				return s.stateStore.MarkSideChatProcess(childID, pid, birth)
			},
			BeginAllocation: func() error { return s.stateStore.BeginSideChatAllocation(childID) },
			RecordRefusal: func(reason string) error {
				refusal = reason
				return nil
			},
			CanDispose: func(session string) bool {
				return s.stateStore.SideChatOwnsUnpublishedSession(childID, session)
			},
			RecordSession: func(session string) error {
				return s.stateStore.RecordSideChatSession(childID, session)
			},
			Publish: func(ctx context.Context, a state.Agent, running state.RunningEntry, status state.Status, admit func(func() error) error) error {
				return s.publishSideChat(ctx, plan, link, a, running, status, submission.MessagePayloadHash("prompt", msg), admit)
			},
		}
		return spec, nil
	}, nil)
	return refusal, ae
}

func (s *Server) publishSideChat(ctx context.Context, original sideChatPlan, link state.SideChatLink, agent state.Agent, running state.RunningEntry, status state.Status, inputHash string, admit func(func() error) error) error {
	if ctx.Err() != nil {
		return state.ErrSideChatConflict
	}
	ctx, release, ok := s.claimSideChatParent(ctx, original.ParentID, original.fork != nil)
	if !ok {
		return state.ErrSideChatConflict
	}
	defer release()
	current, err := s.sideChatParent(ctx, original.ParentID)
	if err != nil || !current.Available || current.ID != original.ID {
		return state.ErrSideChatConflict
	}
	if original.fork != nil {
		events, _, err := s.readSideChatForkHistory(ctx, original.ParentID, original.forkBytes)
		if err != nil {
			return state.ErrSideChatConflict
		}
		prefix, _ := transcript.CompletedPrefix(events, original.fork.SourceSeq)
		if !reflect.DeepEqual(prefix, original.fork.Prefix) {
			return state.ErrSideChatConflict
		}
	}
	if ctx.Err() != nil {
		return state.ErrSideChatConflict
	}
	return s.indexer.PublishSideChat(s.configStore.Home(), link, agent, running, status, inputHash, admit)
}

func (s *Server) handleSideChatCommand(w http.ResponseWriter, r *http.Request) {
	s.handleSideChatCommandFor(w, r.PathValue("id"), r.PathValue("command"))
}

func (s *Server) handleSideChatCommandFor(w http.ResponseWriter, parent, command string) {
	c, err := s.stateStore.ReadSideChatCreation(parent, command)
	if errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, apiError(runtime.CodeNotFound, "Side Chat command is unavailable."))
		return
	}
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not read the creation outcome."))
		return
	}
	s.writeSideChatCreation(w, c)
}

func (s *Server) handleSideChatDismiss(w http.ResponseWriter, r *http.Request) {
	parent, command := r.PathValue("id"), r.PathValue("command")
	if err := s.stateStore.DismissSideChat(parent, command); err != nil {
		writeAPIError(w, apiError(runtime.CodeConflict, "Only an uncertain creation can be dismissed."))
		return
	}
	s.handleSideChatCommandFor(w, parent, command)
}

type sideChatListEntry struct {
	state.SideChatLink
	Agent  *state.Agent  `json:"agent,omitempty"`
	Status *state.Status `json:"status,omitempty"`
}

func (s *Server) handleSideChats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.stateStore.ReadAgent(id); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "Side Chat parent is unavailable."))
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 50
	}
	links, err := s.stateStore.ListSideChatLinks(id, r.URL.Query().Get("after"), limit+1)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not list side chats."))
		return
	}
	var next string
	if len(links) > limit {
		links = links[:limit]
		next = links[limit-1].ChildAgentID
	}
	children := make([]sideChatListEntry, 0, len(links))
	for _, link := range links {
		entry := sideChatListEntry{SideChatLink: link}
		if a, err := s.stateStore.ReadAgent(link.ChildAgentID); err == nil {
			entry.Agent = &a
		}
		if st, err := s.stateStore.ReadStatus(link.ChildAgentID); err == nil {
			entry.Status = &st
		}
		children = append(children, entry)
	}
	writeJSON(w, http.StatusOK, struct {
		Children []sideChatListEntry `json:"children"`
		Next     string              `json:"next_after,omitempty"`
	}{children, next})
}

func (s *Server) handleSideChatLink(w http.ResponseWriter, r *http.Request) {
	link, err := s.authorizedSideChatContext(r.PathValue("id"))
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "Side Chat link is unavailable."))
		return
	}
	writeJSON(w, http.StatusOK, s.sideChatContextProjection(r.Context(), link))
}
