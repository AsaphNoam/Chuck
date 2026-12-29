package server

import (
	"encoding/json"
	"errors"
	"sort"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) SendAgentThinkTankMessage(caller messaging.SessionIdentity, in messaging.ThinkTankMessage, claim func(func() error) error) (map[string]any, error) {
	actor, err := s.thinkTankAgentActor(caller)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(in.Mentions, func(i, j int) bool { return in.Mentions[i].Start < in.Mentions[j].Start })
	intent, _ := json.Marshal(in)
	command := state.ThinkTankAgentCommand{RoomID: in.RoomID, RequestID: in.RequestID, Actor: actor, Intent: intent, Operation: "message"}
	var input state.ThinkTankInput
	var detail state.ThinkTankDetail
	err = s.admitThinkTankWrite(caller, claim, func() error {
		var commitErr error
		input, detail, commitErr = s.stateStore.CommitAgentThinkTankMessage(command, in.Body, in.Mentions)
		return commitErr
	})
	if err != nil {
		return nil, err
	}
	s.publishThinkTankUpdate(detail)
	s.kickThinkTanks()
	return thinkTankInputResult(input, detail), nil
}

func thinkTankInputResult(input state.ThinkTankInput, detail state.ThinkTankDetail) map[string]any {
	status := "queued"
	if input.EntrySeq != 0 {
		status = "published"
	}
	return map[string]any{"room_id": detail.Room.RoomID, "input_id": input.InputID, "accepted": true,
		"current": map[string]any{"input_status": status, "published_seq": input.EntrySeq, "revision": detail.Room.Revision}}
}

func validateAgentThinkTankControl(in messaging.ThinkTankControl) error {
	if in.RoomID == "" || in.ExpectedRevision < 1 {
		return invalidThinkTank("room_id and expected_revision are required")
	}
	if in.Action != "retry" && (in.Target != "" || in.AttemptID != "" || in.Judge != nil) {
		return invalidThinkTank("target, attempt_id and judge are only available for retry")
	}
	if in.Action != "increase" && (in.AgentID != "" || in.ExpectedLimit != nil || in.Limit != nil) {
		return invalidThinkTank("agent_id, expected_limit and limit are only available for increase")
	}
	if in.Action != "delete" && in.ConfirmRoomID != "" {
		return invalidThinkTank("confirm_room_id is only available for delete")
	}
	switch in.Action {
	case "pause", "resume", "end", "delete":
		return nil
	case "increase":
		if in.AgentID == "" || in.ExpectedLimit == nil || in.Limit == nil {
			return invalidThinkTank("increase requires agent_id, expected_limit and limit")
		}
	case "retry":
		if in.Target != "setup" && in.Target != "turn" && in.Target != "judge" {
			return invalidThinkTank("retry target must be setup, turn or judge")
		}
		if (in.Target != "turn" && in.AttemptID != "") || (in.Target != "judge" && in.Judge != nil) {
			return invalidThinkTank("attempt_id requires turn retry and judge settings require judge retry")
		}
	default:
		return invalidThinkTank("action must be pause, resume, end, retry, increase or delete")
	}
	return nil
}

func (s *Server) ControlAgentThinkTank(caller messaging.SessionIdentity, in messaging.ThinkTankControl, claim func(func() error) error) (map[string]any, error) {
	actor, err := s.thinkTankAgentActor(caller)
	if err != nil {
		return nil, err
	}
	intent, _ := json.Marshal(in)
	command := state.ThinkTankAgentCommand{RoomID: in.RoomID, RequestID: in.RequestID, Actor: actor, Intent: intent, Operation: "control:" + in.Action}
	if in.Target != "" {
		command.Operation += " " + in.Target
	}
	var d state.ThinkTankDetail
	var acceptedRevision int64
	replay := false
	err = s.admitThinkTankWrite(caller, claim, func() error {
		var readErr error
		d, acceptedRevision, replay, readErr = s.stateStore.ReplayAgentThinkTankControl(command)
		return readErr
	})
	if err != nil {
		return nil, err
	}
	if replay {
		return thinkTankControlResult(d, in.Action, acceptedRevision), nil
	}
	if err := validateAgentThinkTankControl(in); err != nil {
		return nil, err
	}
	action := state.ThinkTankControl{Action: in.Action, Revision: in.ExpectedRevision, AgentID: in.AgentID,
		Target: in.Target, AttemptID: in.AttemptID, Confirm: in.ConfirmRoomID}
	if in.Action == "delete" {
		return s.deleteAgentThinkTank(caller, claim, command, action)
	}
	if in.Action == "increase" {
		action.Expected, action.Limit = *in.ExpectedLimit, *in.Limit
	}
	if in.Judge != nil {
		action.Judge, err = s.agentThinkTankJudgeRepair(in.RoomID, in.Judge)
		if err != nil {
			return nil, err
		}
	}
	err = s.admitThinkTankWrite(caller, claim, func() error {
		var commitErr error
		d, acceptedRevision, commitErr = s.stateStore.CommitAgentThinkTankControl(command, action)
		return commitErr
	})
	if err != nil {
		return nil, err
	}
	s.publishThinkTankUpdate(d)
	s.kickThinkTanks()
	return thinkTankControlResult(d, in.Action, acceptedRevision), nil
}

func (s *Server) agentThinkTankJudgeRepair(roomID string, judge *messaging.ThinkTankLaunch) (string, error) {
	room, err := s.stateStore.ReadThinkTankRecord(roomID)
	if err != nil {
		return "", err
	}
	launch, err := s.resolveAgentThinkTankLaunch(room.OriginProject, "judge", judge)
	if err != nil {
		return "", err
	}
	settings, apiErr := s.thinkTankLaunchConfig(launch, "the judge")
	if apiErr != nil {
		return "", apiErr
	}
	return settings, nil
}

func (s *Server) resolveAgentThinkTankLaunch(project, label string, settings *messaging.ThinkTankLaunch) (*launchRequest, error) {
	launch := agentThinkTankLaunch(settings, project)
	catalog, err := s.readBackendsOrDefault()
	if err != nil {
		return nil, err
	}
	roles, err := s.configStore.ListRoles()
	if err != nil {
		return nil, err
	}
	if err := checkAgentThinkTankLaunch(catalog, roles, launch, label); err != nil {
		return nil, err
	}
	if ae := s.requireLiveProject(launch.Project, label+"'s"); ae != nil {
		return nil, ae
	}
	return launch, nil
}

func thinkTankControlResult(d state.ThinkTankDetail, action string, revision int64) map[string]any {
	return map[string]any{"room_id": d.Room.RoomID, "action": action, "accepted": true, "applied_revision": revision,
		"current": map[string]any{"phase": d.Room.Phase, "control": d.Room.Control, "hold": d.Room.Hold,
			"revision": d.Room.Revision, "judge_status": d.Room.JudgeStatus}}
}

func (s *Server) deleteAgentThinkTank(caller messaging.SessionIdentity, claim func(func() error) error, command state.ThinkTankAgentCommand, action state.ThinkTankControl) (map[string]any, error) {
	var cleanup string
	if err := s.admitThinkTankWrite(caller, claim, func() error {
		var err error
		cleanup, err = s.stateStore.CommitAgentThinkTankDeletion(command, action)
		return err
	}); err != nil {
		return nil, err
	}
	s.eventBus.Publish("think_tank_update", nil, thinkTankUpdate{Version: thinkTankWireVersion, RoomID: command.RoomID, Deleted: true})
	err := s.stateStore.FinishThinkTankDeletion(cleanup)
	if err != nil {
		s.log.Warn("Think Tank deleted with attachment cleanup pending", "room", command.RoomID, "err", err)
	}
	return map[string]any{"room_id": command.RoomID, "deleted": true, "cleanup_pending": errors.Is(err, state.ErrThinkTankBlobCleanup)}, nil
}
