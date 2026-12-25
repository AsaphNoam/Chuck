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
	s.roomTurns.retryThinkTankFailures()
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
		if s.roomProgression.launchSetup(ctx, d) {
			s.kickThinkTanks()
		}
		return
	}
	if r.Phase == state.ThinkTankPhaseEnded && r.JudgeStatus == state.ThinkTankJudgeReady {
		s.launchThinkTankJudge(ctx, d)
		return
	}
	s.roomProgression.progressTurns(ctx, d)
}

// activateThinkTankTurn supplies the concrete execution identity from within
// the turn reservation. The caller holds the agent's lifecycle claim.
func (s *Server) activateThinkTankTurn(ctx context.Context, agentID string, begin roomTurnAdmission) (bool, error) {
	return s.registry.StartActivation(ctx, agentID, state.ActivationKindThinkTank, func(turnID string) error {
		return begin(s.registry.Generation(agentID), turnID)
	})
}

func (s *Server) claimRunningThinkTankTurn(agentID string) (release func()) {
	if !s.claimLifecycle(agentID) {
		return nil
	}
	agent, err := s.stateStore.ReadAgent(agentID)
	if err != nil {
		s.releaseLifecycle(agentID)
		return nil
	}
	if ae := s.acquireAgentStart(agent.Project, agentID); ae != nil {
		s.releaseLifecycle(agentID)
		return nil
	}
	return func() {
		s.releaseAgentStart(agent.Project, agentID)
		s.releaseLifecycle(agentID)
	}
}

func (s *Server) interruptThinkTankOnExit(agentID, generation, cause string, ending runtime.TurnOutcome) {
	if s.roomTurns.interruptThinkTankOnExit(agentID, generation, cause, ending) {
		s.kickThinkTanks()
	}
}

// launchReservedThinkTankAgent launches a reserved room identity into its
// placement. An identity that already exists is never relaunched or regrouped
// (FS-21.R51, TS-14.R22).
func (s *Server) launchReservedThinkTankAgent(ctx context.Context, agentID, config string, placement roomPlacement, generation string) (string, string) {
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
	if placement, err := s.roomProgression.placement(d.Room); err != nil {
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

// finishThinkTankTurn settles synchronously before the runtime can release a
// successor. Any turn end can also free a waiting speaker.
func (s *Server) finishThinkTankTurn(ev runtime.Event) {
	defer s.kickThinkTanks()
	finish, ok := s.roomTurns.settle(ev)
	if !ok {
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
