package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// thinkTankWireVersion versions every Think Tank REST/SSE shape (TS-14.R16).
const thinkTankWireVersion = 1

// thinkTankUpdate is the versioned think_tank_update summary, emitted after a
// durable commit. It is a notification, not history: a client that sees a
// revision gap refetches the room (TS-14.R16).
type thinkTankUpdate struct {
	Version      int     `json:"version"`
	RoomID       string  `json:"room_id"`
	Revision     int64   `json:"revision"`
	Phase        string  `json:"phase,omitempty"`
	Control      string  `json:"control,omitempty"`
	Hold         string  `json:"hold,omitempty"`
	EndReason    string  `json:"end_reason,omitempty"`
	JudgeStatus  string  `json:"judge_status,omitempty"`
	CurrentActor *string `json:"current_actor,omitempty"`
	Deleted      bool    `json:"deleted,omitempty"`
}

func thinkTankUpdateFor(d state.ThinkTankDetail) thinkTankUpdate {
	u := thinkTankUpdate{
		Version: thinkTankWireVersion, RoomID: d.Room.RoomID, Revision: d.Room.Revision,
		Phase: d.Room.Phase, Control: d.Room.Control, Hold: d.Room.Hold, EndReason: d.Room.EndReason,
		JudgeStatus: d.Room.JudgeStatus,
	}
	// A sole running attempt names its actor; several concurrent openings
	// clear any earlier singular actor explicitly (TS-14.R27).
	switch len(d.Running) {
	case 0:
	case 1:
		actor := d.Running[0].AgentID
		u.CurrentActor = &actor
	default:
		none := ""
		u.CurrentActor = &none
	}
	return u
}

// thinkTankLiveActivityLimit bounds one think_tank_activity SSE payload; a
// larger record is announced and refetched over REST (TS-14.R16, INV §16).
const thinkTankLiveActivityLimit = 256 << 10

type thinkTankActivityWire struct {
	Version   int             `json:"version"`
	RoomID    string          `json:"room_id"`
	Seq       int64           `json:"seq"`
	AttemptID string          `json:"attempt_id"`
	AgentID   string          `json:"agent_id"`
	AgentName string          `json:"agent_name"`
	Project   string          `json:"project"`
	SourceSeq int64           `json:"source_seq"`
	Truncated bool            `json:"truncated,omitempty"`
	Published bool            `json:"published,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
	CreatedAt string          `json:"created_at"`
}

func thinkTankActivityFor(a state.ThinkTankActivity) thinkTankActivityWire {
	return thinkTankActivityWire{Version: thinkTankWireVersion, RoomID: a.RoomID, Seq: a.Seq, AttemptID: a.AttemptID,
		AgentID: a.AgentID, AgentName: a.AgentName, Project: a.Project, SourceSeq: a.SourceSeq,
		Truncated: a.Truncated, Published: a.Published, Event: json.RawMessage(a.Payload), CreatedAt: a.CreatedAt.Format("2006-01-02T15:04:05Z07:00")}
}

// thinkTankActivityLive omits an oversized event body; the client refetches
// that record over REST.
func thinkTankActivityLive(a state.ThinkTankActivity) thinkTankActivityWire {
	w := thinkTankActivityFor(a)
	if len(a.Payload) > thinkTankLiveActivityLimit {
		w.Event = nil
	}
	return w
}

func (s *Server) publishThinkTankUpdate(d state.ThinkTankDetail) {
	s.eventBus.Publish("think_tank_update", nil, thinkTankUpdateFor(d))
	// A pipeline room's phase projects onto its run: hold/failure pauses it,
	// recovery resumes it, and a settled stop or published synthesis re-drives
	// the run's reconciliation (TS-09.R53–R55).
	if runID := d.Room.PipelineRunID; runID != "" && s.pipelineMgr != nil {
		if task, err := s.stateStore.ReadTask(d.Room.PipelineTaskID); err == nil {
			s.publishTaskUpdate(task)
		}
		go func() {
			ctx := context.Background()
			if err := s.pipelineMgr.SyncRoomPhase(ctx, runID); err != nil {
				s.log.Debug("sync pipeline room phase", "run", runID, "err", err)
			}
			if err := s.pipelineMgr.Reconcile(ctx, runID); err != nil {
				s.log.Debug("reconcile pipeline room run", "run", runID, "err", err)
			}
		}()
	}
}

type thinkTankSummaryWire struct {
	Version       int                  `json:"version"`
	RoomID        string               `json:"room_id"`
	Actor         state.ThinkTankActor `json:"actor"`
	Title         string               `json:"title"`
	Goal          string               `json:"goal"`
	OriginProject string               `json:"origin_project"`
	// Pipeline names a pipeline-owned room's run and stage (FS-21.R41).
	Pipeline     *thinkTankPipelineWire `json:"pipeline,omitempty"`
	Phase        string                 `json:"phase"`
	Control      string                 `json:"control"`
	Hold         string                 `json:"hold,omitempty"`
	EndReason    string                 `json:"end_reason,omitempty"`
	EndActor     *state.ThinkTankActor  `json:"end_actor,omitempty"`
	JudgeStatus  string                 `json:"judge_status,omitempty"`
	Participants []string               `json:"participants"`
	Revision     int64                  `json:"revision"`
	CreatedAt    time.Time              `json:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at"`
	EndedAt      *time.Time             `json:"ended_at,omitempty"`
	// ActiveAgentID names the agent taking the room's running turn, so that
	// agent's own conversation can identify the room turn (FS-03.R69).
	// It names a sole running attempt only; concurrent openings leave it empty
	// and list every running attempt in ActiveAttempts (TS-14.R27).
	ActiveAgentID  string                 `json:"active_agent_id,omitempty"`
	ActiveAttempts []thinkTankAttemptWire `json:"active_attempts"`
	// Roster, TotalRemaining and Judge let a room card show every member's
	// allowance and the judge without a per-card detail fetch (TS-14.R27).
	Roster         []thinkTankRosterWire `json:"roster"`
	TotalRemaining int                   `json:"total_remaining"`
	JudgeEnabled   bool                  `json:"judge_enabled"`
	JudgeName      string                `json:"judge_name,omitempty"`
}

// thinkTankRosterWire is one member's card-level identity and allowance.
// Remaining derives from ceiling, completed turns and departure; a running
// attempt is not yet a completed contribution.
type thinkTankRosterWire struct {
	AgentID   string `json:"agent_id"`
	Name      string `json:"name"`
	Project   string `json:"project"`
	Role      string `json:"role"`
	State     string `json:"state"`
	Limit     int    `json:"limit"`
	Completed int    `json:"completed"`
	Remaining int    `json:"remaining"`
	Exists    bool   `json:"exists"`
}

func thinkTankSummaryFor(d state.ThinkTankDetail) thinkTankSummaryWire {
	r := d.Room
	names := []string{}
	for _, m := range d.Members {
		if m.Role == state.ThinkTankRoleParticipant {
			names = append(names, m.AgentName)
		}
	}
	out := thinkTankSummaryWire{
		Version: thinkTankWireVersion, RoomID: r.RoomID, Actor: r.Actor, Title: r.Title, Goal: r.Goal, OriginProject: r.OriginProject,
		Phase: r.Phase, Control: r.Control, Hold: r.Hold, EndReason: r.EndReason, EndActor: r.EndActor, JudgeStatus: r.JudgeStatus,
		Participants: names, Revision: r.Revision, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, EndedAt: r.EndedAt,
	}
	out.Roster, out.JudgeEnabled = []thinkTankRosterWire{}, r.JudgeConfig != ""
	if r.PipelineRunID != "" {
		out.Pipeline = &thinkTankPipelineWire{RunID: r.PipelineRunID, StageID: r.PipelineStageID, TaskID: r.PipelineTaskID}
	}
	for _, m := range d.Members {
		w := thinkTankRosterWire{AgentID: m.AgentID, Name: m.AgentName, Project: m.Project, Role: m.Role,
			State: m.State, Limit: m.Cap, Completed: m.Completed, Exists: true}
		if m.Role == state.ThinkTankRoleJudge {
			out.JudgeName = m.AgentName
		} else if m.State != state.ThinkTankMemberDeparted {
			w.Remaining = max(m.Cap-m.Completed, 0)
			out.TotalRemaining += w.Remaining
		}
		out.Roster = append(out.Roster, w)
	}
	out.ActiveAttempts = []thinkTankAttemptWire{}
	for _, a := range d.Running {
		out.ActiveAttempts = append(out.ActiveAttempts, thinkTankAttemptFor(a))
	}
	if len(d.Running) == 1 {
		out.ActiveAgentID = d.Running[0].AgentID
	}
	return out
}

type thinkTankMemberWire struct {
	AgentID    string `json:"agent_id"`
	Name       string `json:"name"`
	Project    string `json:"project"`
	Role       string `json:"role"`
	Order      int    `json:"order"`
	Limit      int    `json:"limit"`
	Completed  int    `json:"completed"`
	MayLeave   bool   `json:"may_leave"`
	State      string `json:"state"`
	SetupState string `json:"setup_state"`
	SetupError string `json:"setup_error,omitempty"`
	// Instructions are the operator's own room-specific direction, shown in
	// local participant details (FS-21.R63).
	Instructions string                `json:"instructions,omitempty"`
	BriefActor   *state.ThinkTankActor `json:"brief_actor,omitempty"`
	// Live reports the normal agent behind this retained identity; a deleted
	// agent keeps its attribution without an active-chat link (FS-21.R25).
	Exists      bool   `json:"exists"`
	Archived    bool   `json:"archived,omitempty"`
	Running     bool   `json:"running"`
	AgentStatus string `json:"agent_status,omitempty"`
}

type thinkTankAttemptWire struct {
	AttemptID string    `json:"attempt_id"`
	AgentID   string    `json:"agent_id"`
	Turn      string    `json:"turn"`
	State     string    `json:"state"`
	Failure   string    `json:"failure,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type thinkTankNextWire struct {
	AgentID string `json:"agent_id"`
	Turn    string `json:"turn"`
	// Waiting names why the selected speaker has not started yet.
	Waiting string `json:"waiting,omitempty"`
}

type thinkTankInputWire struct {
	Actor     *state.ThinkTankActor `json:"actor,omitempty"`
	InputID   string                `json:"input_id"`
	Kind      string                `json:"kind"`
	Body      string                `json:"body"`
	Context   json.RawMessage       `json:"context,omitempty"`
	CreatedAt time.Time             `json:"created_at"`
}

type thinkTankJudgeWire struct {
	Enabled bool            `json:"enabled"`
	Status  string          `json:"status,omitempty"`
	AgentID string          `json:"agent_id,omitempty"`
	Error   string          `json:"error,omitempty"`
	Config  json.RawMessage `json:"config,omitempty"`
	// Instructions are the operator's synthesis direction (FS-21.R55).
	Instructions string                `json:"instructions,omitempty"`
	BriefActor   *state.ThinkTankActor `json:"brief_actor,omitempty"`
}

type thinkTankAttachmentWire struct {
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

type thinkTankDetailWire struct {
	thinkTankSummaryWire
	Openings bool `json:"openings"`
	// Attachments name the room's goal files (FS-21.R54).
	Attachments       []thinkTankAttachmentWire         `json:"attachments"`
	Members           []thinkTankMemberWire             `json:"members"`
	Active            *thinkTankAttemptWire             `json:"active,omitempty"`
	Next              *thinkTankNextWire                `json:"next,omitempty"`
	Pending           []thinkTankInputWire              `json:"pending"`
	Failed            []thinkTankAttemptWire            `json:"failed"`
	Judge             thinkTankJudgeWire                `json:"judge"`
	Deletable         bool                              `json:"deletable"`
	RecentControls    []state.ThinkTankControlRecord    `json:"recent_controls,omitempty"`
	AnnotationTargets []state.ThinkTankAnnotationLaunch `json:"annotation_targets,omitempty"`
}

type thinkTankEntryWire struct {
	Actor       *state.ThinkTankActor `json:"actor,omitempty"`
	Seq         int64                 `json:"seq"`
	Kind        string                `json:"kind"`
	AgentID     string                `json:"agent_id,omitempty"`
	AgentName   string                `json:"agent_name,omitempty"`
	Project     string                `json:"project,omitempty"`
	Body        string                `json:"body"`
	AttemptID   string                `json:"attempt_id,omitempty"`
	InputID     string                `json:"input_id,omitempty"`
	Context     json.RawMessage       `json:"context,omitempty"`
	Undiscussed bool                  `json:"undiscussed,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
}

func rawJSONOrNil(s string) json.RawMessage {
	if s == "" || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

func thinkTankEntryFor(e state.ThinkTankEntry) thinkTankEntryWire {
	return thinkTankEntryWire{
		Seq: e.Seq, Kind: e.Kind, AgentID: e.AgentID, AgentName: e.AgentName, Project: e.Project,
		Body: e.Body, AttemptID: e.AttemptID, InputID: e.InputID, Context: rawJSONOrNil(e.Context),
		Undiscussed: e.Undiscussed, CreatedAt: e.CreatedAt, Actor: e.Actor,
	}
}

func thinkTankAttemptFor(a state.ThinkTankAttempt) thinkTankAttemptWire {
	return thinkTankAttemptWire{AttemptID: a.AttemptID, AgentID: a.AgentID, Turn: a.Turn, State: a.State,
		Failure: a.Failure, StartedAt: a.CreatedAt}
}

// thinkTankDetailWire joins durable room state with each member's live agent
// state, so the room can show the current speaker or the reason it waits.
func (s *Server) thinkTankDetailWire(d state.ThinkTankDetail) thinkTankDetailWire {
	r := d.Room
	out := thinkTankDetailWire{
		thinkTankSummaryWire: thinkTankSummaryFor(d), Openings: r.Openings,
		Members: []thinkTankMemberWire{}, Pending: []thinkTankInputWire{}, Failed: []thinkTankAttemptWire{}, RecentControls: d.Controls,
		Judge: thinkTankJudgeWire{Enabled: r.JudgeConfig != "", Status: r.JudgeStatus, AgentID: r.JudgeAgentID,
			Error: r.JudgeError, Config: rawJSONOrNil(r.JudgeConfig), Instructions: r.JudgeInstructions, BriefActor: r.JudgeBriefActor},
		Attachments: []thinkTankAttachmentWire{},
	}
	for _, launch := range d.AnnotationLaunches {
		out.AnnotationTargets = append(out.AnnotationTargets, s.annotationReleases.current(launch))
	}
	for _, f := range r.Attachments {
		out.Attachments = append(out.Attachments, thinkTankAttachmentWire{Name: f.Name, MIMEType: f.MIMEType, Size: f.Size})
	}
	s.markRosterExists(out.Roster, map[string]bool{})
	statuses := map[string]string{}
	for _, m := range d.Members {
		w := thinkTankMemberWire{AgentID: m.AgentID, Name: m.AgentName, Project: m.Project, Role: m.Role,
			Order: m.Order, Limit: m.Cap, Completed: m.Completed, MayLeave: m.MayLeave, State: m.State,
			SetupState: m.SetupState, SetupError: m.SetupError, Instructions: m.Instructions, BriefActor: m.BriefActor}
		if agent, err := s.stateStore.ReadAgent(m.AgentID); err == nil {
			w.Exists, w.Archived, w.Name = true, agent.Archived, agent.Name
			if _, err := s.stateStore.ReadRunning(m.AgentID); err == nil {
				w.Running = true
				if st, err := s.stateStore.ReadStatus(m.AgentID); err == nil {
					w.AgentStatus = st.State
					statuses[m.AgentID] = st.State
				}
			}
		}
		out.Members = append(out.Members, w)
	}
	if len(d.Running) == 1 {
		a := thinkTankAttemptFor(d.Running[0])
		out.Active = &a
	}
	for _, a := range d.Attempts {
		if a.State == state.ThinkTankAttemptFailed {
			out.Failed = append(out.Failed, thinkTankAttemptFor(a))
		}
	}
	for _, in := range d.Pending {
		out.Pending = append(out.Pending, thinkTankInputWire{InputID: in.InputID, Kind: in.Kind, Body: in.Body,
			Context: rawJSONOrNil(in.Context), CreatedAt: in.CreatedAt, Actor: in.Actor})
	}
	if next, ok := state.NextThinkTankOpportunity(d); ok {
		n := &thinkTankNextWire{AgentID: next.AgentID, Turn: next.Turn}
		name := next.AgentID
		for _, m := range out.Members {
			if m.AgentID == next.AgentID {
				name = m.Name
			}
		}
		if _, err := s.stateStore.AssignedTask(next.AgentID); err == nil {
			n.Waiting = "Waiting for " + name + " to finish assigned work"
		} else if st := statuses[next.AgentID]; st != "" && st != "idle" {
			n.Waiting = "Waiting for " + name + " to finish private work"
		}
		out.Next = n
	}
	out.Deletable = d.Active == nil && !d.AnnotationActive && r.JudgeStatus != state.ThinkTankJudgeLaunching &&
		(r.Phase == state.ThinkTankPhaseEnded || r.Control == state.ThinkTankPaused)
	if r.PipelineRunID != "" {
		// A retained run pins its room (TS-09.R54).
		if _, err := s.stateStore.ReadPipelineRun(r.PipelineRunID); err == nil {
			out.Deletable = false
			out.Pipeline.Pinned = true
		}
	}
	return out
}

type thinkTankPipelineWire struct {
	RunID   string `json:"run_id"`
	StageID string `json:"stage_id"`
	TaskID  string `json:"task_id"`
	Pinned  bool   `json:"pinned"`
}
