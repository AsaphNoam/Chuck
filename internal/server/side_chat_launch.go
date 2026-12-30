package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/submission"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

type sideChatRoute struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type sideChatPlan struct {
	ParentID        string        `json:"parent_agent_id"`
	ID              string        `json:"plan_id"`
	Project         string        `json:"project"`
	Group           string        `json:"group"`
	Cwd             string        `json:"cwd"`
	Backend         string        `json:"backend"`
	Model           string        `json:"model"`
	Effort          string        `json:"effort"`
	SkipPermissions bool          `json:"skip_permissions"`
	Native          sideChatRoute `json:"native"`
	Transcript      sideChatRoute `json:"transcript"`
	agent           state.Agent
	session         state.SessionSnapshot
	revision        int64
	frozen          string
	fork            *runtime.ForkPlan
}

func sideChatHash(value any) string {
	data, _ := json.Marshal(value)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *Server) sideChatParent(id string) (sideChatPlan, error) {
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
	plan := sideChatPlan{ParentID: id, Project: a.Project, Group: a.Group, Cwd: session.Cwd,
		Backend: a.Backend, Model: a.Model, Effort: a.Effort, SkipPermissions: session.SkipPermissions,
		agent: a, session: session, revision: rev,
		Transcript: sideChatRoute{Available: true}}
	var providerPath string
	if s.attachmentStartupErr != nil {
		plan.Transcript = sideChatRoute{Reason: "First-input recovery is unavailable. Restart after repairing local storage."}
	} else if checkout == "" {
		plan.Transcript = sideChatRoute{Reason: "The parent's checkout is unavailable."}
	} else if selection, ae := s.sideChatLaunchSelection(a, session); ae != nil {
		plan.Transcript = sideChatRoute{Reason: ae.Message}
	} else {
		providerPath = selection
	}
	plan.frozen = sideChatHash([]any{a, frozen, rev, project.FollowUpToken, checkout, providerPath})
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

func (s *Server) planSideChat(id string) (sideChatPlan, error) {
	plan, err := s.sideChatParent(id)
	if err != nil {
		return plan, err
	}
	plan.Native.Reason = "A verified native cut is unavailable. You can start from transcript."
	if !plan.Transcript.Available {
		plan.Native.Reason = plan.Transcript.Reason
		plan.ID = sideChatHash(plan.frozen)
		return plan, nil
	}
	plan.fork, err = s.sideChatFork(plan)
	if err != nil {
		return plan, err
	}
	if plan.fork != nil {
		plan.Native = sideChatRoute{Available: true}
	}
	plan.ID = sideChatHash([]any{plan.frozen, plan.fork})
	return plan, nil
}

func (s *Server) sideChatFork(plan sideChatPlan) (*runtime.ForkPlan, error) {
	snap := plan.session
	contract := snap.ExecutionContract
	if snap.LastSessionID == "" || !snap.RuntimeCapabilities.CanFork() || contract == nil {
		return nil, nil
	}
	backend := contract.BackendType
	if backend != "claude-acp" && backend != "codex-acp" {
		return nil, nil
	}
	home, id := s.configStore.Home(), plan.ParentID
	events, err := transcript.ReadFile(home, id, transcript.ReadOptions{})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for i := len(events) - 1; i >= 0; i-- {
		boundary := events[i]
		target := forkTarget(boundary)
		if target == nil || !target.Cursor.Available {
			continue
		}
		if boundary.ForkPoint.SessionID != "" && boundary.ForkPoint.SessionID != snap.LastSessionID {
			return nil, nil
		}
		fork := &runtime.ForkPlan{SourceAgentID: id, SourceSessionID: snap.LastSessionID,
			SourceSeq: boundary.Seq, ForkPoint: boundary.ForkPoint, PrivatePublication: true}
		if next, ok := nextRootPrompt(events[i+1:], boundary.Seq); ok {
			// The packaged Codex standard cursor refuses in-progress turns.
			// A stopped Codex can still use an advertised historical cut.
			if backend == "codex-acp" && s.registry.Owns(id) {
				return nil, nil
			}
			cursor, err := s.stateStore.ActiveTurnCursor(id, next.Seq)
			if errors.Is(err, state.ErrNotFound) {
				var ok bool
				cursor, ok = s.registry.Chat().ActiveForkCursor(id, next.Seq)
				if !ok {
					return nil, nil
				}
				err = nil
			}
			if err != nil {
				return nil, err
			}
			if !cursor.Fork || cursor.SessionID != snap.LastSessionID {
				return nil, nil
			}
			fork.CursorID = cursor.CursorID
		} else {
			// A head never opens while a parent runtime can admit a new turn.
			if s.registry.Owns(id) {
				return nil, nil
			}
			fork.ProofOnly = true
		}
		fork.Prefix, _, err = transcript.CloneCompletedPrefix(home, id, boundary.Seq)
		return fork, err
	}
	return nil, nil
}

func (s *Server) handleSideChatPreflight(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.claimLifecycle(id) {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is changing. Try again."))
		return
	}
	defer s.releaseLifecycle(id)
	plan, err := s.planSideChat(id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is unavailable for Side Chat."))
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

type sideChatCreateRequest struct {
	CommandID       string          `json:"command_id"`
	PlanID          string          `json:"plan_id"`
	Route           string          `json:"route"`
	Message         string          `json:"message,omitempty"`
	StartWithStatus bool            `json:"start_with_status,omitempty"`
	Annotation      json.RawMessage `json:"annotation,omitempty"`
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
		len(req.PlanID) != 64 || (req.Route != "transcript" && req.Route != "native_fork") {
		writeAPIError(w, apiError(runtime.CodeValidation, "Invalid Side Chat creation request."))
		return
	}
	msg := runtime.Message{Text: req.Message, RequestID: req.CommandID}
	kind := "prompt"
	var input string
	switch {
	case req.StartWithStatus && req.Message == "" && len(req.Annotation) == 0:
		kind = state.SideChatStatusKind
		msg.Text, msg.StatusCheck = sideChatStatusPrompt, true
	case !req.StartWithStatus && req.Message == "" && len(req.Annotation) > 0:
		kind = "annotation"
		var ae *runtime.APIError
		input, ae = prepareSideChatCreationAnnotation(req.Annotation, req.CommandID)
		if ae != nil {
			writeAPIError(w, ae)
			return
		}
	case !req.StartWithStatus && strings.TrimSpace(req.Message) != "" && len(req.Annotation) == 0:
	default:
		writeAPIError(w, apiError(runtime.CodeValidation, "Choose one first input for the side chat."))
		return
	}
	if kind != "annotation" {
		raw, _ := json.Marshal(msg)
		input = string(raw)
	}
	if len(input) > 98304 {
		writeAPIError(w, apiError(runtime.CodeValidation, "The first message is too large."))
		return
	}
	id, hash := r.PathValue("id"), sideChatHash([]string{req.PlanID, req.Route, kind, input})
	if s.replaySideChatCreation(w, r.Context(), id, req.CommandID, hash) {
		return
	}
	if !s.claimLifecycle(id) {
		writeAPIError(w, apiError(runtime.CodeConflict, "The parent is changing. Try again."))
		return
	}
	if _, err := s.stateStore.ReadSideChatCreation(id, req.CommandID); !errors.Is(err, state.ErrNotFound) {
		s.releaseLifecycle(id)
		s.replaySideChatCreation(w, r.Context(), id, req.CommandID, hash)
		return
	}
	plan, err := s.planSideChat(id)
	if err != nil || req.PlanID != plan.ID || !plan.Transcript.Available || (req.Route == "native_fork" && !plan.Native.Available) {
		s.releaseLifecycle(id)
		writeAPIError(w, apiError(runtime.CodeConflict, "The Side Chat plan changed. Refresh and choose a start route."))
		return
	}
	if ae := s.acquireProjectStart(plan.Project); ae != nil {
		s.releaseLifecycle(id)
		writeAPIError(w, ae)
		return
	}
	defer s.releaseProjectStart(plan.Project)
	c, err := s.stateStore.ReserveSideChat(id, req.CommandID, hash, kind, input)
	s.releaseLifecycle(id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "Could not reserve the side chat."))
		return
	}
	if req.Route == "transcript" {
		plan.fork = nil
	}
	ae := s.startSideChat(r.Context(), plan, req.Route, c.ChildAgentID, msg, kind)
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

func (s *Server) startSideChat(ctx context.Context, plan sideChatPlan, route, childID string, msg runtime.Message, kind string) *runtime.APIError {
	if !s.claimLifecycle(childID) {
		return apiError(runtime.CodeConflict, "The child is changing.")
	}
	link := state.SideChatLink{ParentAgentID: plan.ParentID, Route: route, ParentRevision: plan.revision}
	if plan.fork != nil {
		link.SourceSeq, link.CoveredSeq = plan.fork.SourceSeq, plan.fork.SourceSeq
	}
	ae, _ := s.execution.StartRuntimeClaimed(ctx, childID, true, func() (runtime.LaunchSpec, *runtime.APIError) {
		a := plan.agent
		spec, _, ae := s.composeLaunchWithOptions(ctx, launchRequest{
			Role: a.Role, Project: a.Project, Group: a.Group, Backend: a.Backend, Model: a.Model, Effort: a.Effort,
			Fast: a.Fast, Interface: "chat",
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
				return s.stateStore.FailSideChat(childID, reason, true)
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

func (s *Server) publishSideChat(ctx context.Context, original sideChatPlan, link state.SideChatLink, agent state.Agent, running state.RunningEntry, status state.Status, inputHash string, admit func(func() error) error) error {
	if ctx.Err() != nil || !s.claimLifecycle(original.ParentID) {
		return state.ErrSideChatConflict
	}
	defer s.releaseLifecycle(original.ParentID)
	current, err := s.sideChatParent(original.ParentID)
	if err != nil || !current.Transcript.Available || current.frozen != original.frozen {
		return state.ErrSideChatConflict
	}
	if original.fork != nil {
		prefix, _, err := transcript.CloneCompletedPrefix(s.configStore.Home(), original.ParentID, original.fork.SourceSeq)
		if err != nil || !reflect.DeepEqual(prefix, original.fork.Prefix) {
			return state.ErrSideChatConflict
		}
	}
	return s.indexer.PublishSideChat(s.configStore.Home(), link, agent, running, status, inputHash, admit)
}

func (s *Server) handleSideChatCommand(w http.ResponseWriter, r *http.Request) {
	s.handleSideChatCommandFor(w, r.PathValue("id"), r.PathValue("command"))
}

func (s *Server) handleSideChatCommandFor(w http.ResponseWriter, parent, command string) {
	c, err := s.stateStore.ReadSideChatCreation(parent, command)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "Side Chat command is unavailable."))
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
	writeJSON(w, http.StatusOK, s.sideChatContextProjection(link))
}
