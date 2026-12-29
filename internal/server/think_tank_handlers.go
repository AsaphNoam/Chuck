package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// /api/think-tanks (TS-14 §3). Local only: none of these routes enters the
// phone allowlist (TS-14.R11).

const (
	thinkTankRequestLimit = 256 << 10
	thinkTankListLimit    = 200
	thinkTankEntryPage    = 500
)

type thinkTankParticipantRequest struct {
	// AgentID names an existing chat agent; New launches a new normal agent
	// with the ordinary New Agent settings. Exactly one is set.
	AgentID  string         `json:"agent_id,omitempty"`
	New      *launchRequest `json:"new,omitempty"`
	Limit    int            `json:"limit"`
	MayLeave *bool          `json:"may_leave,omitempty"`
	// Instructions reach only this participant on its room turns (FS-21.R63).
	Instructions string                   `json:"instructions,omitempty"`
	BriefSource  *state.ThinkTankBriefRef `json:"brief_source,omitempty"`
}

type thinkTankCreateRequest struct {
	CommandID         string                        `json:"command_id"`
	Title             string                        `json:"title,omitempty"`
	Goal              string                        `json:"goal"`
	OriginProject     string                        `json:"origin_project"`
	Openings          bool                          `json:"openings"`
	Judge             *launchRequest                `json:"judge,omitempty"`
	JudgeInstructions string                        `json:"judge_instructions,omitempty"`
	JudgeBriefSource  *state.ThinkTankBriefRef      `json:"judge_brief_source,omitempty"`
	Participants      []thinkTankParticipantRequest `json:"participants"`
	// Files declares the multipart file parts that follow the `room` part, in
	// order (TS-14.R29).
	Files []thinkTankFilePart `json:"files,omitempty"`
}

type thinkTankFilePart struct {
	Part string `json:"part"`
	Name string `json:"name"`
}

// decodeThinkTankCreate reads either a JSON body or a multipart body whose
// first part `room` is that JSON, then streams declared goal files into the
// room-owned attachment key with the ordinary chat limits (FS-21.R54). The
// returned descriptors are owned by the caller's rollback until committed.
func (s *Server) decodeThinkTankCreate(w http.ResponseWriter, r *http.Request, req *thinkTankCreateRequest) ([]attachment.Descriptor, *runtime.APIError) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "multipart/form-data" {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, thinkTankRequestLimit)).Decode(req); err != nil {
			return nil, apiError(runtime.CodeValidation, "invalid JSON body")
		}
		if len(req.Files) > 0 {
			return nil, apiError(runtime.CodeValidation, "files require multipart data")
		}
		return nil, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, attachmentRequestLimit)
	store := attachment.New(s.configStore.Home())
	var created []attachment.Descriptor
	fail := func(err error) ([]attachment.Descriptor, *runtime.APIError) {
		s.removeThinkTankFiles(req.CommandID, created)
		return nil, attachmentAdmissionError(err)
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return fail(errors.New("invalid multipart body"))
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "room" || part.FileName() != "" {
		return fail(errors.New("first part must be room metadata"))
	}
	if err := json.NewDecoder(io.LimitReader(part, thinkTankRequestLimit)).Decode(req); err != nil {
		return fail(errors.New("invalid room metadata"))
	}
	if len(req.Files) == 0 || len(req.Files) > attachment.MaxFiles {
		return fail(attachment.ErrTooManyFiles)
	}
	if !validRequestID(req.CommandID) {
		return fail(errors.New("invalid command id"))
	}
	key := state.ThinkTankAttachmentKey(req.CommandID)
	seen := map[string]bool{}
	var total int64
	for _, decl := range req.Files {
		if !validRequestID(decl.Part) || decl.Part == "room" || seen[decl.Part] {
			return fail(errors.New("duplicate or invalid file part"))
		}
		seen[decl.Part] = true
		if part, err = mr.NextPart(); err != nil || part.FormName() != decl.Part {
			return fail(errors.New("missing or out-of-order file part"))
		}
		d, err := store.Put(key, decl.Name, io.LimitReader(part, attachment.MaxTotalBytes-total+1))
		if err != nil {
			return fail(err)
		}
		created = append(created, d)
		if total += d.Size; total > attachment.MaxTotalBytes {
			return fail(attachment.ErrTotalTooLarge)
		}
	}
	if _, err = mr.NextPart(); err != io.EOF {
		return fail(errors.New("undeclared or incomplete file part"))
	}
	return created, nil
}

// removeThinkTankFiles rolls back blobs a create request stored but no room owns.
func (s *Server) removeThinkTankFiles(commandID string, files []attachment.Descriptor) {
	store := attachment.New(s.configStore.Home())
	for _, d := range files {
		if err := store.Remove(state.ThinkTankAttachmentKey(commandID), d.ID); err != nil {
			s.log.Warn("think tank: remove unowned attachment", "command", commandID, "err", err)
		}
	}
}

func decodeThinkTankBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, thinkTankRequestLimit)).Decode(v); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return false
	}
	return true
}

func (s *Server) writeThinkTankError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, state.ErrNotFound):
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such think tank"))
	case errors.Is(err, state.ErrThinkTankInvalid):
		writeAPIError(w, apiError(runtime.CodeValidation, strings.TrimPrefix(err.Error(), state.ErrThinkTankInvalid.Error()+": ")))
	case errors.Is(err, state.ErrThinkTankConflict):
		writeAPIError(w, apiError(runtime.CodeConflict, strings.TrimPrefix(err.Error(), state.ErrThinkTankConflict.Error()+": ")))
	default:
		s.log.Warn("think tank request failed", "err", err)
		writeAPIError(w, apiError(runtime.CodeInternal, "the think tank could not be updated"))
	}
}

// requireLiveProject refuses a missing or archived project (FS-21.R22, R36).
func (s *Server) requireLiveProject(project, what string) *runtime.APIError {
	p, err := s.configStore.ReadProject(project)
	if err != nil {
		return apiError(runtime.CodeValidation, what+" project does not exist")
	}
	if p.Archived {
		return apiError(runtime.CodeProjectArchived, what+" project is archived")
	}
	return nil
}

func (s *Server) thinkTankLaunchConfig(req *launchRequest, what string) (string, *runtime.APIError) {
	if req.Project == "" {
		return "", apiError(runtime.CodeValidation, what+" needs a project")
	}
	if ae := s.requireLiveProject(req.Project, what+"'s"); ae != nil {
		return "", ae
	}
	req.Interface = "chat"
	raw, err := json.Marshal(req)
	if err != nil {
		return "", apiError(runtime.CodeInternal, err.Error())
	}
	return string(raw), nil
}

// handleCreateThinkTank validates setup and persists intent with reserved
// identities before any launch effect; the engine launches new participants
// (FS-21.R34, TS-14.R2).
func (s *Server) handleCreateThinkTank(w http.ResponseWriter, r *http.Request) {
	var req thinkTankCreateRequest
	files, ae := s.decodeThinkTankCreate(w, r, &req)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	committed := false
	defer func() {
		if !committed {
			s.removeThinkTankFiles(req.CommandID, files)
		}
	}()
	create, ae := s.resolveThinkTankCreate(req, state.HumanThinkTankActor(), files)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	d, committed, err := s.stateStore.CommitThinkTankCreate(create)
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	// A new room owns this request's blobs. An exact replay returns the
	// original room and its first copies, so these stay with the rollback.
	if committed {
		s.retainThinkTankFiles(d.Room)
		s.publishThinkTankUpdate(d)
		s.kickThinkTanks()
	}
	writeJSON(w, http.StatusCreated, s.thinkTankDetailWire(d))
}

func (s *Server) retainThinkTankFiles(room state.ThinkTank) {
	if len(room.Attachments) == 0 {
		return
	}
	ids := make([]string, len(room.Attachments))
	for i, f := range room.Attachments {
		ids[i] = f.ID
	}
	if err := attachment.New(s.configStore.Home()).Retain(state.ThinkTankAttachmentKey(room.CommandID), ids); err != nil {
		s.log.Warn("think tank: retain attachments", "room", room.RoomID, "err", err)
	}
}

func (s *Server) resolveThinkTankCreate(req thinkTankCreateRequest, actor state.ThinkTankActor, files []attachment.Descriptor) (state.ThinkTankCreate, *runtime.APIError) {
	choiceError := func(label string, ae *runtime.APIError) *runtime.APIError {
		if actor.Kind == state.ThinkTankActorAgent {
			return apiError(runtime.CodeInvalidField, label+": "+ae.Message)
		}
		return ae
	}
	if ae := s.requireLiveProject(req.OriginProject, "origin"); ae != nil {
		return state.ThinkTankCreate{}, choiceError("origin_project", ae)
	}
	create := state.ThinkTankCreate{CommandID: req.CommandID, Actor: actor, Title: req.Title, Goal: req.Goal, OriginProject: req.OriginProject,
		Openings: req.Openings, JudgeInstructions: strings.TrimSpace(req.JudgeInstructions), JudgeBriefSource: req.JudgeBriefSource, Attachments: files}
	if req.Judge != nil {
		config, ae := s.thinkTankLaunchConfig(req.Judge, "the judge")
		if ae != nil {
			return state.ThinkTankCreate{}, choiceError("judge", ae)
		}
		create.JudgeConfig = config
	}
	for i, p := range req.Participants {
		label := fmt.Sprintf("participant %d", i+1)
		m := state.ThinkTankMember{Cap: p.Limit, MayLeave: p.MayLeave == nil || *p.MayLeave,
			Instructions: strings.TrimSpace(p.Instructions), BriefSource: p.BriefSource}
		switch {
		case p.AgentID != "" && p.New == nil:
			agent, err := s.stateStore.ReadAgent(p.AgentID)
			if err != nil {
				if actor.Kind == state.ThinkTankActorAgent && !errors.Is(err, state.ErrNotFound) {
					s.log.Warn("read Think Tank participant", "err", err)
					return state.ThinkTankCreate{}, apiError(runtime.CodeInternal, "Could not read the selected participant.")
				}
				return state.ThinkTankCreate{}, choiceError(label, apiError(runtime.CodeValidation, "participant "+p.AgentID+" does not exist"))
			}
			if agent.Archived || agent.Interface != "chat" {
				return state.ThinkTankCreate{}, choiceError(label, apiError(runtime.CodeValidation, agent.Name+" must be a non-archived chat agent"))
			}
			if ae := s.requireLiveProject(agent.Project, agent.Name+"'s"); ae != nil {
				return state.ThinkTankCreate{}, choiceError(label, ae)
			}
			m.AgentID, m.AgentName, m.Project = agent.AgentID, agent.Name, agent.Project
		case p.AgentID == "" && p.New != nil:
			config, ae := s.thinkTankLaunchConfig(p.New, "a new participant")
			if ae != nil {
				return state.ThinkTankCreate{}, choiceError(label, ae)
			}
			name := strings.TrimSpace(p.New.Name)
			if name == "" {
				name = "New agent"
			}
			m.AgentName, m.Project, m.SetupConfig = name, p.New.Project, config
		default:
			return state.ThinkTankCreate{}, apiError(runtime.CodeValidation, "each participant names an existing agent or new agent settings")
		}
		create.Members = append(create.Members, m)
	}
	return create, nil
}

func (s *Server) handleThinkTanks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rooms, err := s.stateStore.ListThinkTanks(q.Get("project"), q.Get("agent_id"), thinkTankListLimit+1)
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	clipped := len(rooms) > thinkTankListLimit
	if clipped {
		rooms = rooms[:thinkTankListLimit]
	}
	out := make([]thinkTankSummaryWire, 0, len(rooms))
	exists := map[string]bool{}
	for _, room := range rooms {
		d, err := s.stateStore.ReadThinkTank(room.RoomID)
		if err != nil {
			continue
		}
		summary := thinkTankSummaryFor(d)
		s.markRosterExists(summary.Roster, exists)
		out = append(out, summary)
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": thinkTankWireVersion, "rooms": out, "clipped": clipped})
}

// markRosterExists records which members still have an agent, so cards
// offer chat links only to surviving identities (FS-21.R44).
func (s *Server) markRosterExists(roster []thinkTankRosterWire, cache map[string]bool) {
	for i := range roster {
		id := roster[i].AgentID
		found, ok := cache[id]
		if !ok {
			_, err := s.stateStore.ReadAgent(id)
			found = err == nil
			cache[id] = found
		}
		roster[i].Exists = found
	}
}

func (s *Server) handleThinkTankDetail(w http.ResponseWriter, r *http.Request) {
	d, err := s.stateStore.ReadThinkTank(r.PathValue("id"))
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.thinkTankDetailWire(d))
}

// handleThinkTankEntries pages published entries after a room sequence.
func (s *Server) handleThinkTankEntries(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("id")
	if _, err := s.stateStore.ReadThinkTank(roomID); err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	entries, err := s.stateStore.ListThinkTankEntries(roomID, max(after, 0), thinkTankEntryPage+1)
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	complete := len(entries) <= thinkTankEntryPage
	if !complete {
		entries = entries[:thinkTankEntryPage]
	}
	out := make([]thinkTankEntryWire, 0, len(entries))
	for _, e := range entries {
		out = append(out, thinkTankEntryFor(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": thinkTankWireVersion, "entries": out, "complete": complete})
}

type thinkTankMessageRequest struct {
	CommandID string                   `json:"command_id"`
	Body      string                   `json:"body"`
	Mentions  []state.ThinkTankMention `json:"mentions,omitempty"`
}

// handleThinkTankMessage adds durable shared user input: published between
// turns, or held for the active turn's boundary (FS-21.R15, R35). Selected
// mentions address live participants on their next room turn (FS-21.R46).
func (s *Server) handleThinkTankMessage(w http.ResponseWriter, r *http.Request) {
	var req thinkTankMessageRequest
	if !decodeThinkTankBody(w, r, &req) {
		return
	}
	for _, m := range req.Mentions {
		if _, err := s.stateStore.ReadAgent(m.AgentID); err != nil {
			writeAPIError(w, apiError(runtime.CodeConflict, "an addressed participant's agent was deleted"))
			return
		}
	}
	input, d, err := s.stateStore.AddThinkTankMessage(r.PathValue("id"), req.CommandID, req.Body, req.Mentions)
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	s.publishThinkTankUpdate(d)
	s.kickThinkTanks()
	writeJSON(w, http.StatusOK, map[string]any{
		"version": thinkTankWireVersion, "input_id": input.InputID, "published_seq": input.EntrySeq,
	})
}

func (s *Server) handleThinkTankControl(action func(string) (state.ThinkTankDetail, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, err := action(r.PathValue("id"))
		if err != nil {
			s.writeThinkTankError(w, err)
			return
		}
		s.publishThinkTankUpdate(d)
		s.kickThinkTanks()
		writeJSON(w, http.StatusOK, s.thinkTankDetailWire(d))
	}
}

type thinkTankTurnLimitRequest struct {
	CommandID     string `json:"command_id"`
	ExpectedLimit int    `json:"expected_limit"`
	Limit         int    `json:"limit"`
}

// handleThinkTankTurnLimit raises one participant's ceiling. The saved change
// is acknowledged before dispatch and never sends or steers (FS-21.R49).
func (s *Server) handleThinkTankTurnLimit(w http.ResponseWriter, r *http.Request) {
	var req thinkTankTurnLimitRequest
	if !decodeThinkTankBody(w, r, &req) {
		return
	}
	d, err := s.stateStore.IncreaseThinkTankTurnLimit(state.ThinkTankLimitChange{
		RoomID: r.PathValue("id"), AgentID: r.PathValue("agent_id"), CommandID: req.CommandID,
		Expected: req.ExpectedLimit, Limit: req.Limit,
	})
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	s.publishThinkTankUpdate(d)
	s.kickThinkTanks()
	writeJSON(w, http.StatusOK, s.thinkTankDetailWire(d))
}

type thinkTankRetryRequest struct {
	// Target is setup (failed new-participant slots), turn (a failed or
	// held participant turn) or judge (the failed final step).
	Target string         `json:"target"`
	Judge  *launchRequest `json:"judge,omitempty"`
	// AttemptID names the failed opening a turn retry authorizes; replay of
	// an already retried attempt is idempotent. CommandID binds to the
	// attempt it retried; reuse for another attempt refuses (TS-14.R23).
	AttemptID string `json:"attempt_id,omitempty"`
	CommandID string `json:"command_id,omitempty"`
}

// handleRetryThinkTank retries an identified failure. Only the judge's
// launch settings may be repaired; no retry edits goal or membership or
// replays a completed effect (TS-14 §3).
func (s *Server) handleRetryThinkTank(w http.ResponseWriter, r *http.Request) {
	var req thinkTankRetryRequest
	if !decodeThinkTankBody(w, r, &req) {
		return
	}
	roomID := r.PathValue("id")
	var d state.ThinkTankDetail
	var err error
	switch req.Target {
	case "setup":
		d, err = s.stateStore.RetryThinkTankSetup(roomID)
	case "turn":
		d, err = s.stateStore.RetryThinkTankOpening(roomID, req.AttemptID, req.CommandID)
	case "judge":
		config := ""
		if req.Judge != nil {
			var ae *runtime.APIError
			if config, ae = s.thinkTankLaunchConfig(req.Judge, "the judge"); ae != nil {
				writeAPIError(w, ae)
				return
			}
		}
		d, err = s.stateStore.RetryThinkTankJudge(roomID, config)
	default:
		writeAPIError(w, apiError(runtime.CodeValidation, "target must be setup, turn or judge"))
		return
	}
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	s.publishThinkTankUpdate(d)
	s.kickThinkTanks()
	writeJSON(w, http.StatusOK, s.thinkTankDetailWire(d))
}

// handleDeleteThinkTank removes room-owned data only; participant agents and
// their histories are untouched (FS-21.R40).
func (s *Server) handleDeleteThinkTank(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("id")
	err := s.stateStore.DeleteThinkTank(roomID)
	if err != nil && !errors.Is(err, state.ErrThinkTankBlobCleanup) {
		s.writeThinkTankError(w, err)
		return
	}
	s.eventBus.Publish("think_tank_update", nil, thinkTankUpdate{Version: thinkTankWireVersion, RoomID: roomID, Deleted: true})
	if err != nil {
		s.log.Warn("Think Tank deleted with attachment cleanup pending", "room", roomID, "err", err)
		w.Header().Set("X-Chuck-Cleanup-Pending", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

const (
	thinkTankResultPage  = 500
	thinkTankResultBytes = 1 << 20
)

type thinkTankResultWire struct {
	ResultID      int64  `json:"result_id"`
	RoomID        string `json:"room_id"`
	RoomTitle     string `json:"room_title"`
	RoomAvailable bool   `json:"room_available"`
	EntrySeq      int64  `json:"entry_seq"`
	AttemptID     string `json:"attempt_id"`
	Body          string `json:"body"`
	Generation    string `json:"generation"`
	TurnID        string `json:"turn_id"`
	EventSeq      int64  `json:"event_seq"`
	CompletedAt   string `json:"completed_at"`
}

// handleThinkTankResults pages a judge's retained synthesis results for its
// ordinary chat and archive, bounded by count and encoded size. A deleted
// room is marked unavailable; the result stays (FS-21.R50, TS-14.R26).
func (s *Server) handleThinkTankResults(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	rows, err := s.stateStore.ListThinkTankResults(r.PathValue("id"), after, thinkTankResultPage+1)
	if err != nil {
		s.writeThinkTankError(w, err)
		return
	}
	out := []thinkTankResultWire{}
	rooms := map[string]bool{}
	size, complete := 0, true
	for i, res := range rows {
		if i == thinkTankResultPage || (len(out) > 0 && size+len(res.Body)+512 > thinkTankResultBytes) {
			complete = false
			break
		}
		available, seen := rooms[res.RoomID]
		if !seen {
			_, err := s.stateStore.ReadThinkTank(res.RoomID)
			available = err == nil
			rooms[res.RoomID] = available
		}
		size += len(res.Body) + 512
		out = append(out, thinkTankResultWire{ResultID: res.ResultID, RoomID: res.RoomID, RoomTitle: res.RoomTitle,
			RoomAvailable: available, EntrySeq: res.EntrySeq, AttemptID: res.AttemptID, Body: res.Body,
			Generation: res.Generation, TurnID: res.TurnID, EventSeq: res.EventSeq, CompletedAt: res.CompletedAt})
	}
	resp := map[string]any{"version": thinkTankWireVersion, "results": out, "complete": complete}
	if !complete && len(out) > 0 {
		resp["next_after"] = out[len(out)-1].ResultID
	}
	writeJSON(w, http.StatusOK, resp)
}
