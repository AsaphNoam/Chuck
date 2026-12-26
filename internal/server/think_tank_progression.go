package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Bounded concurrent opening starts (TS-14.R23).
const (
	thinkTankOpeningStartsPerRoom = 32
	thinkTankOpeningStartsTotal   = 128
)

type roomTurnAdmission func(generation, turnID string) error

type roomProgression struct {
	store          *state.Store
	log            *slog.Logger
	launchReserved func(ctx context.Context, agentID, config string, placement roomPlacement, generation string) (name, launchErr string)
	publish        func(state.ThinkTankDetail)
	turns          *roomTurnService
	openingSlots   chan struct{}
	readProject    func(string) (config.Project, error)
	claimRunning   func(string) func()
	ownsRunning    func(string) bool
	wakeCandidate  func(string) (bool, *runtime.APIError)
	resume         func(ctx context.Context, agentID string, before, after func() error) *runtime.APIError
	stopResumeIdle func(context.Context, string) error
	activate       func(context.Context, string, roomTurnAdmission) (bool, error)
	cancelTurn     func(ctx context.Context, agentID, generation, turnID string) (bool, error)
	stopOwned      func(ctx context.Context, agentID, generation string) error
}

// progress requests another dispatch pass after recording a launch.
func (p roomProgression) progress(ctx context.Context, d state.ThinkTankDetail) bool {
	r := d.Room
	if r.Phase == state.ThinkTankPhaseSetup && r.Hold == "" && r.Control == state.ThinkTankRunning {
		return p.launchSetup(ctx, d)
	}
	if r.Phase == state.ThinkTankPhaseEnded && r.JudgeStatus == state.ThinkTankJudgeReady {
		return p.launchJudge(ctx, d)
	}
	p.progressTurns(ctx, d)
	return false
}

func (p roomProgression) progressTurns(ctx context.Context, d state.ThinkTankDetail) {
	if d.Room.Phase == state.ThinkTankPhaseOpenings {
		p.startThinkTankOpenings(ctx, d)
		return
	}
	next, ok := state.NextThinkTankOpportunity(d)
	if !ok {
		return
	}
	p.startThinkTankOpportunity(ctx, d, next)
}

// startThinkTankOpenings starts every eligible opening concurrently, bounded
// per room and process-wide, and waits only for the starts — not provider
// completion — so the room claim covers admission alone. A busy member stays
// unattempted without blocking its peers (FS-21.R48, TS-14.R23).
func (p roomProgression) startThinkTankOpenings(ctx context.Context, d state.ThinkTankDetail) {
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
		case p.openingSlots <- struct{}{}:
		case <-ctx.Done():
			<-room
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(next state.ThinkTankOpportunity) {
			defer wg.Done()
			defer func() { <-p.openingSlots; <-room }()
			p.startThinkTankOpportunity(ctx, d, next)
		}(next)
	}
	wg.Wait()
}

// startThinkTankOpportunity checks one opportunity's eligibility and starts it.
func (p roomProgression) startThinkTankOpportunity(ctx context.Context, d state.ThinkTankDetail, next state.ThinkTankOpportunity) {
	roomID := d.Room.RoomID
	if reason := p.thinkTankIneligible(next.AgentID); reason != "" {
		if next.Turn == state.ThinkTankTurnJudge {
			reason = "The judge cannot start: " + reason
		}
		p.holdThinkTankOpportunity(d, next, reason)
		return
	}
	// Assigned work holds the same speaker rather than racing or skipping it
	// (FS-21.R28, R34); private busy turns are refused by StartActivation.
	if admission, err := p.store.DecideTurnAdmission(state.TurnAdmissionRequest{
		AgentID: next.AgentID, Check: state.AdmitRoomAssignment,
	}); err == nil && !admission.Allowed {
		return
	}
	if p.startThinkTankTurn(ctx, d, next) {
		if fresh, err := p.store.ReadThinkTank(roomID); err == nil {
			p.publish(fresh)
		}
	}
}

func (p roomProgression) holdThinkTankOpportunity(d state.ThinkTankDetail, next state.ThinkTankOpportunity, reason string) {
	if held, err := p.store.HoldThinkTankOpportunity(d.Room.RoomID, d.Room.Revision, next, reason); err == nil {
		p.publish(held)
	}
}

// thinkTankIneligible names why a participant cannot take a room turn now,
// or "" when it can. Deleted identities are never substituted (FS-21.R37).
func (p roomProgression) thinkTankIneligible(agentID string) string {
	agent, err := p.store.ReadAgent(agentID)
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
	project, err := p.readProject(agent.Project)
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
func (p roomProgression) startThinkTankTurn(ctx context.Context, d state.ThinkTankDetail, next state.ThinkTankOpportunity) bool {
	agentID := next.AgentID
	var member state.ThinkTankMember
	for _, m := range d.Members {
		if m.AgentID == agentID {
			member = m
		}
	}
	var begun *state.ThinkTankAttempt
	begin := func(generation, turnID string) error {
		if reason := p.thinkTankIneligible(agentID); reason != "" {
			p.holdThinkTankOpportunity(d, next, reason)
			return errors.New(reason)
		}
		a, err := p.store.BeginThinkTankAttempt(state.ThinkTankBegin{
			RoomID: d.Room.RoomID, Revision: d.Room.Revision, AgentID: agentID, Turn: next.Turn,
			Generation: generation, TurnID: turnID,
		})
		if err == nil {
			begun = &a
			p.turns.beginThinkTankCapture(agentID, a, member.AgentName, member.Project)
		}
		return err
	}
	// An attempt committed in before() whose provider frame then never went
	// out has no turn end to settle it; fail it now so the room shows the
	// intervention instead of a turn that never finishes (TS-14.R6).
	abandon := func(cause error) {
		p.turns.abandonThinkTankStart(agentID, begun, cause)
	}
	if _, err := p.store.ReadRunning(agentID); err == nil {
		release := p.claimRunning(agentID)
		if release == nil {
			return false
		}
		defer release()
		started, err := p.activate(ctx, agentID, begin)
		if err != nil {
			p.log.Debug("start think tank turn", "room", d.Room.RoomID, "agent", agentID, "err", err)
			if begun == nil && !p.ownsRunning(agentID) {
				p.holdThinkTankOpportunity(d, next, "The agent's running session is unavailable. Stop it and resume the room.")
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
		p.holdThinkTankOpportunity(d, next, reason)
	}
	if ok, ae := p.wakeCandidate(agentID); ae != nil {
		hold(who + " could not start: " + ae.Message + ". Resume it manually, or end the discussion.")
		return false
	} else if !ok {
		if _, err := p.store.ReadRunning(agentID); errors.Is(err, state.ErrNotFound) {
			hold(who + " has no saved session to resume. Resume it manually, or end the discussion.")
		}
		return false
	}
	var beforeResume func() error
	pipelineJudge := next.Turn == state.ThinkTankTurnJudge && d.Room.PipelineRunID != ""
	if pipelineJudge {
		beforeResume = func() error {
			err := p.store.CheckThinkTankPipelineOpen(d.Room.RoomID)
			if errors.Is(err, state.ErrThinkTankConflict) {
				return apiError(runtime.CodeConflict, err.Error())
			}
			return err
		}
	}
	started := false
	ae := p.resume(ctx, agentID, beforeResume, func() error {
		var err error
		started, err = p.activate(ctx, agentID, begin)
		if !started {
			abandon(err)
		}
		if begun == nil {
			// Stop may have fenced the stage while the provider was resuming.
			// Retire the idle generation under the resume claim, preserving
			// private work that already reached this runtime.
			if pipelineJudge && p.store.CheckThinkTankPipelineOpen(d.Room.RoomID) != nil {
				if stopErr := p.stopResumeIdle(ctx, agentID); stopErr != nil {
					p.log.Warn("stop invalidated judge resume", "room", d.Room.RoomID, "agent", agentID, "err", stopErr)
				}
				return nil
			}
			// A busy gate or ordinary room change can leave the speaker
			// running idle for the next sweep.
			if errors.Is(err, state.ErrThinkTankConflict) {
				return nil
			}
		}
		return err
	})
	if ae != nil {
		p.log.Debug("resume for think tank turn", "room", d.Room.RoomID, "agent", agentID, "err", ae.Message)
		switch {
		case started || begun != nil:
		case ae.Code != runtime.CodeConflict && ae.Code != runtime.CodeAgentArchiving && ae.Code != runtime.CodeProjectArchiving:
			if p.thinkTankIneligible(agentID) == "" {
				hold(who + " could not start: " + ae.Message + ". Resume it manually, or end the discussion.")
			}
		}
	}
	return started
}

// launchSetup claims each reserved participant before calling ordinary launch.
// It requests another dispatch pass after a nonempty, successful setup batch.
func (p roomProgression) launchSetup(ctx context.Context, d state.ThinkTankDetail) bool {
	placement, placementErr := p.placement(d.Room)
	roomID := d.Room.RoomID
	launched := false
	for _, member := range d.Members {
		if member.Role != state.ThinkTankRoleParticipant || member.SetupState != state.ThinkTankSetupPending {
			continue
		}
		generation := mintHookToken()
		if _, err := p.store.ClaimThinkTankMemberSetup(roomID, member.AgentID, generation); err != nil {
			return false
		}
		name, launchErr := "", ""
		if placementErr != nil {
			launchErr = "the pipeline run workspace could not be read: " + placementErr.Error()
		} else {
			name, launchErr = p.launchReserved(ctx, member.AgentID, member.SetupConfig, placement, generation)
		}
		updated, err := p.store.MarkThinkTankMemberSetup(roomID, member.AgentID, name, launchErr, generation)
		if err != nil {
			p.log.Warn("mark think tank setup", "room", roomID, "agent", member.AgentID, "err", err)
			return false
		}
		p.publish(updated)
		if launchErr != "" {
			return false
		}
		launched = true
	}
	return launched
}

// launchJudge commits the fresh judge's reservation before ordinary launch.
func (p roomProgression) launchJudge(ctx context.Context, d state.ThinkTankDetail) bool {
	room := d.Room
	var req launchRequest
	if err := json.Unmarshal([]byte(room.JudgeConfig), &req); err != nil {
		p.log.Debug("think tank judge config", "room", room.RoomID, "err", err)
		return false
	}
	agentID, err := p.store.NewAgentID()
	if err != nil {
		p.log.Debug("reserve think tank judge id", "err", err)
		return false
	}
	generation := mintHookToken()
	reserved, err := p.store.ReserveThinkTankJudge(room.RoomID, agentID, req.Name, req.Project, generation)
	if err != nil {
		p.log.Debug("reserve think tank judge", "room", room.RoomID, "err", err)
		return false
	}
	p.publish(reserved)
	name, launchErr := "", ""
	if placement, err := p.placement(room); err != nil {
		launchErr = "the pipeline run workspace could not be read: " + err.Error()
	} else {
		name, launchErr = p.launchReserved(ctx, agentID, room.JudgeConfig, placement, generation)
	}
	updated, err := p.store.MarkThinkTankJudgeLaunched(room.RoomID, name, launchErr, generation)
	if err != nil {
		p.log.Debug("mark think tank judge", "room", room.RoomID, "err", err)
		return false
	}
	p.publish(updated)
	return true
}

// stopPipelineRoom closes the room before canceling its captured turns and
// settling marked launches through generation-scoped teardown.
func (p roomProgression) stopPipelineRoom(ctx context.Context, roomID string) error {
	prior, err := p.store.ReadThinkTank(roomID)
	if err != nil {
		return err
	}
	d, err := p.store.ClosePipelineThinkTank(roomID)
	if err != nil {
		return err
	}
	if d.Room.Revision != prior.Room.Revision {
		p.publish(d)
	}
	for _, a := range d.Running {
		if a.TurnID == "" {
			continue
		}
		if _, err := p.cancelTurn(ctx, a.AgentID, a.Generation, a.TurnID); err != nil && !errors.Is(err, runtime.ErrNoHandle) {
			return fmt.Errorf("cancel pipeline room turn: %w", err)
		}
	}
	for _, member := range d.Members {
		if !member.StopTeardown || member.LaunchGeneration == "" {
			continue
		}
		if member.SetupState == state.ThinkTankSetupLaunching ||
			(member.Role == state.ThinkTankRoleJudge && d.Room.JudgeStatus == state.ThinkTankJudgeLaunching) {
			continue
		}
		if err := p.stopOwned(ctx, member.AgentID, member.LaunchGeneration); err != nil {
			return fmt.Errorf("stop pipeline room agent %s: %w", member.AgentID, err)
		}
		if err := p.store.ClearThinkTankStopTeardown(roomID, member.AgentID, member.LaunchGeneration); err != nil {
			return err
		}
	}
	return nil
}

// roomPlacement identifies the group and optional checkout for a fresh room
// agent (TS-09.R62/R64).
type roomPlacement struct {
	Group       string
	WorkspaceID string
}

// placement resolves the room title or the committed pipeline workspace.
func (p roomProgression) placement(room state.ThinkTank) (roomPlacement, error) {
	placement := roomPlacement{Group: room.Title}
	if room.PipelineRunID == "" {
		return placement, nil
	}
	w, err := p.store.ReadPipelineWorkspaceForRun(room.PipelineRunID)
	if errors.Is(err, state.ErrNotFound) {
		return placement, nil
	}
	if err != nil {
		return placement, err
	}
	return roomPlacement{Group: w.RunName, WorkspaceID: w.WorkspaceID}, nil
}
