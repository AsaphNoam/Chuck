package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// The Think Tank engine progresses rooms over the ordinary lifecycle and
// runtime services (TS-14.R1–R3). Rooms are durable in state; this loop only
// selects each room's one admissible opportunity and starts it as a guarded
// think_tank activation. Each room progresses on its own bounded goroutine, so
// a slow launch or resume in one room does not delay another (INV §16), and a
// per-room claim keeps a room from racing itself to admit two turns; the
// state's revision check and one-running index are the authority either way.

const (
	thinkTankSweepInterval = 5 * time.Second
	thinkTankProgressBatch = 4
	// Bounded concurrent opening starts (TS-14.R23).
	thinkTankOpeningStartsPerRoom = 32
	thinkTankOpeningStartsTotal   = 128
)

func (s *Server) kickThinkTanks() {
	select {
	case s.thinkTankKick <- struct{}{}:
	default:
	}
}

// recoverThinkTanks fences attempts uncertain across a restart and holds
// unfinished rooms before the loop starts, so nothing is replayed (R14).
func (s *Server) recoverThinkTanks(ctx context.Context) error {
	if err := s.stateStore.RecoverThinkTanks(); err != nil {
		return err
	}
	if s.pipelineMgr != nil {
		runs, err := s.stateStore.ListActivePipelineRuns()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := s.pipelineMgr.SyncRoomPhase(ctx, run.RunID); err != nil {
				s.log.Warn("sync recovered pipeline room", "run", run.RunID, "err", err)
			}
		}
	}
	return nil
}

func (s *Server) startThinkTanks(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(thinkTankSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.thinkTankKick:
			}
			s.dispatchThinkTanks(ctx)
			if s.pipelineMgr != nil {
				s.syncPipelineRoomPhases(ctx)
				s.pipelineMgr.AcceptRoomOutputs(ctx)
			}
		}
	}()
}

func (s *Server) syncPipelineRoomPhases(ctx context.Context) {
	const batch = 64
	ids, err := s.stateStore.PipelineRoomRunsAfter(s.roomPhaseAfter, batch)
	if err != nil {
		s.log.Warn("list pipeline room phases", "err", err)
		return
	}
	for _, id := range ids {
		s.roomPhaseAfter = id
		if err := s.pipelineMgr.SyncRoomPhase(ctx, id); err != nil {
			s.log.Warn("sync pipeline room phase", "run", id, "err", err)
		}
	}
	if len(ids) < batch {
		s.roomPhaseAfter = ""
	}
}

// progressThinkTanks runs one dispatch pass and waits for it.
func (s *Server) progressThinkTanks(ctx context.Context) {
	s.dispatchThinkTanks(ctx).Wait()
}

// dispatchThinkTanks starts progression for each active room not already in
// flight, at most thinkTankProgressBatch at once. A room skipped because it
// is in flight or no slot is free is retried when a slot is released.
func (s *Server) dispatchThinkTanks(ctx context.Context) *sync.WaitGroup {
	var wg sync.WaitGroup
	s.retryThinkTankFailures()
	ids, err := s.stateStore.ListActiveThinkTankRooms()
	if err != nil {
		s.log.Debug("list think tanks", "err", err)
		return &wg
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if !s.claimThinkTankRoom(id) {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			defer s.releaseThinkTankRoom(id)
			s.progressThinkTank(ctx, id)
		}(id)
	}
	return &wg
}

func (s *Server) claimThinkTankRoom(roomID string) bool {
	s.thinkTankRoomMu.Lock()
	defer s.thinkTankRoomMu.Unlock()
	if _, busy := s.thinkTankRooms[roomID]; busy {
		s.thinkTankMissed = true
		return false
	}
	select {
	case s.thinkTankSlots <- struct{}{}:
	default:
		s.thinkTankMissed = true
		return false
	}
	s.thinkTankRooms[roomID] = struct{}{}
	return true
}

func (s *Server) releaseThinkTankRoom(roomID string) {
	s.thinkTankRoomMu.Lock()
	delete(s.thinkTankRooms, roomID)
	<-s.thinkTankSlots
	missed := s.thinkTankMissed
	s.thinkTankMissed = false
	s.thinkTankRoomMu.Unlock()
	if missed {
		s.kickThinkTanks()
	}
}

func (s *Server) progressThinkTank(ctx context.Context, roomID string) {
	d, err := s.stateStore.ReadThinkTank(roomID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			s.log.Debug("read think tank", "room", roomID, "err", err)
		}
		return
	}
	r := d.Room
	if r.Phase == state.ThinkTankPhaseSetup && r.Hold == "" && r.Control == state.ThinkTankRunning {
		s.launchThinkTankSetup(ctx, d)
		return
	}
	if r.Phase == state.ThinkTankPhaseEnded && r.JudgeStatus == state.ThinkTankJudgeReady {
		s.launchThinkTankJudge(ctx, d)
		return
	}
	if r.Phase == state.ThinkTankPhaseOpenings {
		s.startThinkTankOpenings(ctx, d)
		return
	}
	next, ok := state.NextThinkTankOpportunity(d)
	if !ok {
		return
	}
	s.startThinkTankOpportunity(ctx, d, next)
}

// startThinkTankOpenings starts every eligible opening concurrently, bounded
// per room and process-wide, and waits only for the starts — not provider
// completion — so the room claim covers admission alone. A busy member stays
// unattempted without blocking its peers (FS-21.R48, TS-14.R23).
func (s *Server) startThinkTankOpenings(ctx context.Context, d state.ThinkTankDetail) {
	var wg sync.WaitGroup
	room := make(chan struct{}, thinkTankOpeningStartsPerRoom)
	for _, next := range state.ThinkTankOpeningOpportunities(d) {
		select {
		case room <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		select {
		case s.thinkTankOpeningSlots <- struct{}{}:
		case <-ctx.Done():
			<-room
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(next state.ThinkTankOpportunity) {
			defer wg.Done()
			defer func() { <-s.thinkTankOpeningSlots; <-room }()
			s.startThinkTankOpportunity(ctx, d, next)
		}(next)
	}
	wg.Wait()
}

// startThinkTankOpportunity checks one opportunity's eligibility and starts it.
func (s *Server) startThinkTankOpportunity(ctx context.Context, d state.ThinkTankDetail, next state.ThinkTankOpportunity) {
	roomID := d.Room.RoomID
	if reason := s.thinkTankIneligible(next.AgentID); reason != "" {
		if next.Turn == state.ThinkTankTurnJudge {
			reason = "The judge cannot start: " + reason
		}
		if held, err := s.stateStore.SetThinkTankHold(roomID, reason); err == nil {
			s.publishThinkTankUpdate(held)
		}
		return
	}
	// Assigned work holds the same speaker rather than racing or skipping it
	// (FS-21.R28, R34); private busy turns are refused by StartActivation.
	if admission, err := s.stateStore.DecideTurnAdmission(state.TurnAdmissionRequest{
		AgentID: next.AgentID, Check: state.AdmitRoomAssignment,
	}); err == nil && !admission.Allowed {
		return
	}
	if s.startThinkTankTurn(ctx, d, next) {
		if fresh, err := s.stateStore.ReadThinkTank(roomID); err == nil {
			s.publishThinkTankUpdate(fresh)
		}
	}
}

// thinkTankIneligible names why a participant cannot take a room turn now,
// or "" when it can. Deleted identities are never substituted (FS-21.R37).
func (s *Server) thinkTankIneligible(agentID string) string {
	agent, err := s.stateStore.ReadAgent(agentID)
	if errors.Is(err, state.ErrNotFound) {
		return "a participant was deleted. End the discussion to keep its history."
	}
	if err != nil {
		return "A participant's identity cannot be read. Retry after restoring it, or end the discussion."
	}
	switch {
	case agent.Archived:
		return agent.Name + " is archived. Restore it and resume, or end the discussion."
	case agent.Interface != "chat":
		return agent.Name + " is no longer a chat agent. Switch it back and resume, or end the discussion."
	}
	project, err := s.configStore.ReadProject(agent.Project)
	if err != nil {
		return agent.Name + "'s project is missing or unreadable. Restore it and resume, or end the discussion."
	}
	if project.Archived {
		return agent.Name + "'s project is archived. Unarchive it and resume, or end the discussion."
	}
	return ""
}

// startThinkTankTurn starts the selected opportunity as one guarded
// activation. The room attempt commits inside the runtime's before callback
// with the actual generation and executing turn id, before the provider frame
// (TS-14.R3). A busy agent reports not-started and keeps the speaker.
func (s *Server) startThinkTankTurn(ctx context.Context, d state.ThinkTankDetail, next state.ThinkTankOpportunity) bool {
	agentID := next.AgentID
	var member state.ThinkTankMember
	for _, m := range d.Members {
		if m.AgentID == agentID {
			member = m
		}
	}
	var begun *state.ThinkTankAttempt
	begin := func(turnID string) error {
		if reason := s.thinkTankIneligible(agentID); reason != "" {
			if held, err := s.stateStore.SetThinkTankHold(d.Room.RoomID, reason); err == nil {
				s.publishThinkTankUpdate(held)
			}
			return errors.New(reason)
		}
		a, err := s.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{
			RoomID: d.Room.RoomID, Revision: d.Room.Revision, AgentID: agentID, Turn: next.Turn,
			Generation: s.registry.Generation(agentID), TurnID: turnID,
		})
		if err == nil {
			begun = &a
			s.beginThinkTankCapture(agentID, a, member.AgentName, member.Project)
		}
		return err
	}
	// An attempt committed in before() whose provider frame then never went
	// out has no turn end to settle it; fail it now so the room shows the
	// intervention instead of a turn that never finishes (TS-14.R6).
	abandon := func(cause error) {
		s.abandonThinkTankStart(agentID, begun, cause)
	}
	if _, err := s.stateStore.ReadRunning(agentID); err == nil {
		if !s.claimLifecycle(agentID) {
			return false
		}
		defer s.releaseLifecycle(agentID)
		agent, err := s.stateStore.ReadAgent(agentID)
		if err != nil {
			return false
		}
		if ae := s.acquireAgentStart(agent.Project, agentID); ae != nil {
			return false
		}
		defer s.releaseAgentStart(agent.Project, agentID)
		started, err := s.registry.StartActivation(ctx, agentID, state.ActivationKindThinkTank, begin)
		if err != nil {
			s.log.Debug("start think tank turn", "room", d.Room.RoomID, "agent", agentID, "err", err)
			if !s.registry.Owns(agentID) {
				if held, holdErr := s.stateStore.SetThinkTankHold(d.Room.RoomID, "The agent's running session is unavailable. Stop it and resume the room."); holdErr == nil {
					s.publishThinkTankUpdate(held)
				}
			}
		}
		if !started {
			abandon(err)
		}
		return started
	} else if !errors.Is(err, state.ErrNotFound) {
		return false
	}
	// A stopped speaker that cannot be resumed holds the room with a reason
	// instead of being retried by every sweep (FS-21.R37, TS-14.R6). A lost
	// resume race or an archival in progress is transient and left to the next
	// sweep, where eligibility names the lasting reason.
	who := member.AgentName
	if next.Turn == state.ThinkTankTurnJudge {
		who = "The judge"
	} else if who == "" {
		who = "A participant"
	}
	hold := func(reason string) {
		if held, err := s.stateStore.SetThinkTankHold(d.Room.RoomID, reason); err == nil {
			s.publishThinkTankUpdate(held)
		}
	}
	if _, ok, ae := s.wakeCandidate(agentID); ae != nil {
		hold(who + " could not start: " + ae.Message + ". Resume it manually, or end the discussion.")
		return false
	} else if !ok {
		if _, err := s.stateStore.ReadRunning(agentID); errors.Is(err, state.ErrNotFound) {
			hold(who + " has no saved session to resume. Resume it manually, or end the discussion.")
		}
		return false
	}
	started := false
	ae := s.resumeSessionWithHooks(ctx, agentID, resumeOverride{}, nil, func() error {
		var err error
		started, err = s.registry.StartActivation(ctx, agentID, state.ActivationKindThinkTank, begin)
		// Not admitted — the gate was busy or the room moved during the
		// resume — leaves the resumed agent running idle; the next sweep takes
		// the running branch instead of stopping it.
		if !started && begun == nil && (err == nil || errors.Is(err, state.ErrThinkTankConflict)) {
			return nil
		}
		return err
	})
	if ae != nil {
		s.log.Debug("resume for think tank turn", "room", d.Room.RoomID, "agent", agentID, "err", ae.Message)
		switch {
		case started:
		case begun != nil:
			abandon(errors.New(ae.Message))
		case ae.Code != runtime.CodeConflict && ae.Code != runtime.CodeAgentArchiving && ae.Code != runtime.CodeProjectArchiving:
			if s.thinkTankIneligible(agentID) == "" {
				hold(who + " could not start: " + ae.Message + ". Resume it manually, or end the discussion.")
			}
		}
	}
	return started
}

// launchThinkTankSetup launches reserved new participants one slot at a
// time. A slot whose agent already exists finished launching before an
// interruption and is marked ready rather than duplicated (TS-14.R2).
func (s *Server) launchThinkTankSetup(ctx context.Context, d state.ThinkTankDetail) {
	placement, placementErr := s.thinkTankPlacement(d.Room)
	launched := false
	for _, m := range d.Members {
		if m.Role != state.ThinkTankRoleParticipant || m.SetupState != state.ThinkTankSetupPending {
			continue
		}
		generation := mintHookToken()
		launched = true
		if _, err := s.stateStore.ClaimThinkTankMemberSetup(d.Room.RoomID, m.AgentID, generation); err != nil {
			return
		}
		name, launchErr := "", ""
		if placementErr != nil {
			launchErr = "the pipeline run workspace could not be read: " + placementErr.Error()
		} else {
			name, launchErr = s.launchReservedThinkTankAgent(ctx, m.AgentID, m.SetupConfig, placement, generation)
		}
		updated, err := s.stateStore.MarkThinkTankMemberSetup(d.Room.RoomID, m.AgentID, name, launchErr, generation)
		if err != nil {
			s.log.Warn("mark think tank setup", "room", d.Room.RoomID, "agent", m.AgentID, "err", err)
			return
		}
		s.publishThinkTankUpdate(updated)
		if launchErr != "" {
			return
		}
	}
	if launched {
		s.kickThinkTanks()
	}
}

// Requested Stop suppresses turn_end. Settle only attempts owned by the exiting
// generation, releasing capture and allowance-free intervention on every exit.
func (s *Server) interruptThinkTankOnExit(agentID, generation, cause string, ending runtime.TurnOutcome) {
	attempts, err := s.stateStore.RunningThinkTankAttempts(agentID, generation)
	if err != nil {
		s.log.Warn("read exiting think tank attempts", "agent", agentID, "err", err)
		return
	}
	// This runs before the interrupted turn's turn_end reaches the room, so it
	// names the ending that event will carry (TS-01.R42): an accepted Cancel
	// that ended the process is a cancelled turn, not an unrelated exit.
	reason := "The agent stopped (" + cause + "). Retry explicitly, or end the discussion."
	if ending == runtime.TurnCancelled {
		reason = thinkTankStopText(ending) + " The agent stopped. Retry explicitly, or end the discussion."
	}
	for _, a := range attempts {
		s.endThinkTankCapture(agentID, generation, a.TurnID)
		f, err := s.failThinkTankAttempt(agentID, generation, a.TurnID, reason)
		if err == nil {
			s.publishThinkTankUpdate(f.Detail)
		} else if !errors.Is(err, state.ErrNotFound) {
			s.log.Warn("settle exiting think tank attempt", "agent", agentID, "err", err)
		}
	}
	s.kickThinkTanks()
}

// roomPlacement is where a room's fresh agents start: the room-title group, or
// for a pipeline room with a run workspace, the run's checkout and frozen run
// group (TS-09.R62/R64).
type roomPlacement struct {
	Group       string
	WorkspaceID string
}

// thinkTankPlacement resolves a room's placement from its committed pipeline
// origin. A read failure fails closed rather than starting in the project.
func (s *Server) thinkTankPlacement(room state.ThinkTank) (roomPlacement, error) {
	placement := roomPlacement{Group: room.Title}
	if room.PipelineRunID == "" {
		return placement, nil
	}
	w, err := s.stateStore.ReadPipelineWorkspaceForRun(room.PipelineRunID)
	if errors.Is(err, state.ErrNotFound) {
		return placement, nil
	}
	if err != nil {
		return placement, err
	}
	return roomPlacement{Group: w.RunName, WorkspaceID: w.WorkspaceID}, nil
}

// launchReservedThinkTankAgent launches a reserved room identity into its
// placement. An identity that already exists is never relaunched or regrouped
// (FS-21.R51, TS-14.R22).
func (s *Server) launchReservedThinkTankAgent(ctx context.Context, agentID, config string, placement roomPlacement, launchGeneration ...string) (string, string) {
	if agent, err := s.stateStore.ReadAgent(agentID); err == nil {
		if _, err := s.stateStore.ReadRunning(agentID); err == nil {
			return agent.Name, ""
		}
		if session, err := s.stateStore.ReadSession(agentID); err == nil && session.LastSessionID != "" {
			return agent.Name, ""
		}
	}
	var req launchRequest
	if err := json.Unmarshal([]byte(config), &req); err != nil {
		return "", "the saved launch settings are unreadable"
	}
	req.Group = placement.Group
	generation := ""
	if len(launchGeneration) > 0 {
		generation = launchGeneration[0]
	}
	resp, ae := s.launchClaimed(ctx, req, launchOptions{AgentID: agentID, Generation: generation, WorkspaceID: placement.WorkspaceID})
	if ae != nil {
		return "", ae.Message
	}
	return resp.Agent.Name, ""
}

// launchThinkTankJudge launches the configured fresh judge after discussion
// ends. Its identity is reserved durably before the launch effect (R13).
func (s *Server) launchThinkTankJudge(ctx context.Context, d state.ThinkTankDetail) {
	var req launchRequest
	if err := json.Unmarshal([]byte(d.Room.JudgeConfig), &req); err != nil {
		s.log.Debug("think tank judge config", "room", d.Room.RoomID, "err", err)
		return
	}
	agentID, err := s.stateStore.NewAgentID()
	if err != nil {
		s.log.Debug("reserve think tank judge id", "err", err)
		return
	}
	generation := mintHookToken()
	reserved, err := s.stateStore.ReserveThinkTankJudge(d.Room.RoomID, agentID, req.Name, req.Project, generation)
	if err != nil {
		s.log.Debug("reserve think tank judge", "room", d.Room.RoomID, "err", err)
		return
	}
	s.publishThinkTankUpdate(reserved)
	name, launchErr := "", ""
	if placement, err := s.thinkTankPlacement(d.Room); err != nil {
		launchErr = "the pipeline run workspace could not be read: " + err.Error()
	} else {
		name, launchErr = s.launchReservedThinkTankAgent(ctx, agentID, d.Room.JudgeConfig, placement, generation)
	}
	updated, err := s.stateStore.MarkThinkTankJudgeLaunched(d.Room.RoomID, name, launchErr, generation)
	if err != nil {
		s.log.Debug("mark think tank judge", "room", d.Room.RoomID, "err", err)
		return
	}
	s.publishThinkTankUpdate(updated)
	s.kickThinkTanks()
}

// finishThinkTankTurn settles the room attempt owned by exactly this event's
// generation and executing turn id (TS-14.R6). Any other turn end may free a
// waiting speaker, so it only nudges the loop.
func (s *Server) finishThinkTankTurn(ev runtime.Event) {
	defer s.kickThinkTanks()
	if ev.TurnID == "" {
		return
	}
	outcome, _, _ := runtime.DecodeTurnEnd(ev)
	var finish state.ThinkTankFinish
	var err error
	captureFailed := s.endThinkTankCapture(ev.AgentID, ev.Generation, ev.TurnID)
	if retained, ok := s.retainedThinkTankFailure(ev.AgentID, ev.Generation, ev.TurnID); ok {
		// An uncommitted failure fences finalization until it commits.
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID, retained)
	} else if captureFailed {
		// Storage failure prevents final publication (TS-14.R10).
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID,
			"Room activity for this turn could not be saved.")
	} else if outcome == runtime.TurnCompleted {
		finish, err = s.stateStore.FinalizeThinkTankAttemptAt(ev.AgentID, ev.Generation, ev.TurnID, ev.Seq)
	} else {
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID, thinkTankStopText(outcome))
	}
	if errors.Is(err, state.ErrNotFound) {
		return
	}
	if err != nil {
		// A store failure leaves the attempt running, which holds the room; it
		// is never published from assistant output instead (R6, R10). Say so in
		// the room: stopping the speaker fences the attempt.
		s.log.Warn("finish think tank turn", "agent", ev.AgentID, "err", err)
		attempts, _ := s.stateStore.RunningThinkTankAttempts(ev.AgentID, ev.Generation)
		for _, a := range attempts {
			if a.TurnID == ev.TurnID {
				if held, err := s.stateStore.SetThinkTankHold(a.RoomID, "The turn's result could not be saved. Stop the speaker to recover, then resume or end the discussion."); err == nil {
					s.publishThinkTankUpdate(held)
				}
			}
		}
		return
	}
	s.publishThinkTankUpdate(finish.Detail)
	// A pipeline room's committed synthesis is accepted as its stage output
	// after this commit; the sweep recovers a missed kick (TS-09.R53).
	if room := finish.Detail.Room; room.PipelineRunID != "" && room.JudgeStatus == state.ThinkTankJudgeCompleted && s.pipelineMgr != nil {
		go func() {
			if err := s.pipelineMgr.AcceptRoomOutput(context.Background(), room.PipelineRunID); err != nil {
				s.log.Warn("accept pipeline room output", "run", room.PipelineRunID, "err", err)
			}
		}()
	}
}

func thinkTankStopText(outcome runtime.TurnOutcome) string {
	switch outcome {
	case runtime.TurnCancelled:
		return "The turn was cancelled."
	case runtime.TurnProviderTruncated:
		return "The turn was cut off at the provider's output limit."
	case runtime.TurnRequestLimit:
		return "The turn stopped at the provider's request limit."
	case runtime.TurnRefused:
		return "The provider refused the request."
	case runtime.TurnProcessEnded:
		return "The agent process exited."
	default:
		return "The provider reported an error."
	}
}
