package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/AsaphNoam/Chuck/internal/rooms"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const thinkTankSweepInterval = 5 * time.Second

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
			s.retryAnnotationReleases()
			s.rooms.Dispatch(ctx)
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
	s.retryAnnotationReleases()
	s.rooms.Dispatch(ctx)()
}

// activateThinkTankTurn supplies the concrete execution identity from within
// the turn reservation. The caller holds the agent's lifecycle claim.
func (s *Server) activateThinkTankTurn(ctx context.Context, agentID string, begin rooms.TurnAdmission) (bool, error) {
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
	if s.rooms.OnExit(agentID, generation, cause, ending) {
		s.kickThinkTanks()
	}
}

// launchReservedThinkTankAgent launches a reserved room identity into its
// placement. An identity that already exists is never relaunched or regrouped
// (FS-21.R51, TS-14.R22).
func (s *Server) launchReservedThinkTankAgent(ctx context.Context, agentID, config string, placement rooms.Placement, generation string) (string, string) {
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

// finishThinkTankTurn settles synchronously before the runtime can release a
// successor. Any turn end can also free a waiting speaker.
func (s *Server) finishThinkTankTurn(ev runtime.Event) {
	defer s.kickThinkTanks()
	finish, ok := s.rooms.Settle(ev)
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

func (s *Server) roomDependencies() rooms.Dependencies {
	return rooms.Dependencies{
		Store:     s.stateStore,
		Log:       s.log,
		ToolNames: s.messaging.ToolNames(),
		PublishActivity: func(activity state.ThinkTankActivity) {
			s.eventBus.Publish("think_tank_activity", nil, thinkTankActivityLive(activity))
		},
		Kick: s.kickThinkTanks,
		Effects: rooms.Effects{
			PublishUpdate:  s.publishThinkTankUpdate,
			LaunchReserved: s.launchReservedThinkTankAgent,
			JudgeIdentity: func(settings string) (name, project string, err error) {
				var req launchRequest
				err = json.Unmarshal([]byte(settings), &req)
				return req.Name, req.Project, err
			},
			MintGeneration: mintHookToken,
			ReadProject:    s.configStore.ReadProject,
			ClaimRunning:   s.claimRunningThinkTankTurn,
			OwnsRunning:    s.registry.Owns,
			WakeCandidate: func(agentID string) (bool, *runtime.APIError) {
				_, ok, ae := s.wakeCandidate(agentID)
				return ok, ae
			},
			Resume: func(ctx context.Context, agentID string, before, after func() error) *runtime.APIError {
				return s.resumeSessionWithHooks(ctx, agentID, resumeOverride{}, before, after)
			},
			StopResumeIdle: s.execution.StopIdleClaimed,
			Activate:       s.activateThinkTankTurn,
			CancelTurn:     s.registry.CancelGuarded,
			StopOwned:      s.stopRoomOwnedGeneration,
		},
	}
}
