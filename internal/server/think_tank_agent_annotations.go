package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) AnnotateAgentThinkTank(ctx context.Context, caller messaging.SessionIdentity, in messaging.ThinkTankAnnotation, claim func(func() error) error) (map[string]any, error) {
	actor, err := s.thinkTankAgentActor(caller)
	if err != nil {
		return nil, err
	}
	intent, _ := json.Marshal(in)
	command := state.ThinkTankAgentCommand{RoomID: in.RoomID, RequestID: in.RequestID, Actor: actor, Intent: intent, Operation: "annotation"}
	private := in.Target.Kind == "agent" || in.Target.Kind == "new"
	var launch state.ThinkTankAnnotationLaunch
	var detail state.ThinkTankDetail
	var input state.ThinkTankInput
	inspect := func() error {
		detail, input, launch, err = s.stateStore.InspectAgentThinkTankAnnotation(command, private)
		return err
	}
	if err := s.admitThinkTankWrite(caller, claim, inspect); err != nil {
		return nil, err
	}
	if input.InputID != "" {
		return thinkTankAnnotationResult(input, detail, launch), nil
	}
	if launch.Active || (launch.AgentID != "" && launch.State != "confirmed") {
		return thinkTankAnnotationResult(input, detail, launch), nil
	}
	switch in.Target.Kind {
	case "room":
		if in.Target.New != nil || in.Target.AgentID != "" {
			return nil, invalidThinkTank("a room target takes no agent settings")
		}
	case "agent":
		if in.Target.New != nil || in.Target.AgentID == "" {
			return nil, invalidThinkTank("an agent target requires agent_id")
		}
	case "new":
		if in.Target.New == nil || in.Target.AgentID != "" {
			return nil, invalidThinkTank("a new target requires new launch settings")
		}
	default:
		return nil, invalidThinkTank("target kind must be room, agent or new")
	}
	if utf8.RuneCountInString(in.OverallInstruction) > maxAnnotationChars {
		return nil, invalidThinkTank(fmt.Sprintf("overall instruction must be at most %d characters", maxAnnotationChars))
	}
	anchors, ae := s.resolveThinkTankAnchors(in.RoomID, in.Annotations)
	if ae != nil {
		return nil, ae
	}
	body, ae := formatThinkTankAnnotations(detail.Room.Goal, anchors, in.Annotations, in.OverallInstruction)
	if ae != nil {
		return nil, ae
	}
	// Reserve room history space before any fresh-agent effects. Retained
	// context carries resolved anchors and an ID, never raw launch settings.
	record := map[string]any{"anchors": anchors, "target": map[string]string{"kind": in.Target.Kind, "agent_id": in.Target.AgentID}}
	raw, _ := json.Marshal(record)
	if len(body)+len(raw)+512 > state.ThinkTankMaxTextBytes {
		return nil, invalidThinkTank("the annotation body and anchors exceed the room input limit")
	}
	targetID := in.Target.AgentID
	if in.Target.Kind == "new" {
		var owned bool
		launch, owned, err = s.claimAgentThinkTankAnnotationLaunch(ctx, caller, claim, command, detail.Room, in.Target.New, launch)
		if err != nil {
			return nil, err
		}
		if owned {
			defer func() {
				if err := s.stateStore.ReleaseThinkTankAnnotationLaunch(command, launch.Generation); err != nil {
					s.log.Warn("release Think Tank annotation recipient", "room", command.RoomID, "err", err)
				}
				s.publishThinkTankAnnotationClaim(command.RoomID)
			}()
		}
		if !owned {
			if err := s.admitThinkTankWrite(caller, claim, inspect); err != nil {
				return nil, err
			}
			return thinkTankAnnotationResult(input, detail, launch), nil
		}
		if launch.State != "confirmed" {
			launch.Active = false
			return thinkTankAnnotationResult(input, detail, launch), nil
		}
		targetID = launch.AgentID
	}
	var mail *state.Message
	if private {
		target, err := s.stateStore.ReadAgent(targetID)
		if err != nil {
			if launch.AgentID != "" {
				launch.Active, launch.State = false, "target_unavailable"
				return thinkTankAnnotationResult(input, detail, launch), nil
			}
			return nil, err
		}
		sender, err := s.stateStore.ReadAgent(caller.AgentID)
		if err != nil {
			return nil, err
		}
		record["target"] = map[string]string{"kind": in.Target.Kind, "agent_id": targetID}
		record["recipient"] = target.Name
		raw, _ = json.Marshal(record)
		mail = &state.Message{FromAgent: actor.ID, FromAddress: sender.Role + "@" + sender.Project, FromName: actor.Name,
			ToAgent: targetID, Subject: "Think Tank annotations"}
	}
	err = s.admitThinkTankWrite(caller, claim, func() error {
		savedInput, updated, commitErr := s.stateStore.CommitAgentThinkTankAnnotation(command, body, string(raw), mail, in.Target.Kind == "new")
		if commitErr == nil {
			input, detail = savedInput, updated
		}
		return commitErr
	})
	if err != nil {
		if launch.AgentID != "" {
			launch.Active, launch.State = false, "delivery_pending"
			if !errors.Is(err, messaging.ErrThinkTankSession) {
				s.log.Debug("Think Tank annotation delivery pending", "room", command.RoomID, "target", launch.AgentID, "err", err)
				return thinkTankAnnotationResult(input, detail, launch), nil
			}
		}
		return nil, err
	}
	s.publishThinkTankUpdate(detail)
	if private {
		s.wakeThinkTankAnnotationRecipient(targetID)
	} else {
		s.kickThinkTanks()
	}
	if launch.AgentID != "" {
		launch.Active, launch.State = false, "delivered"
	}
	return thinkTankAnnotationResult(input, detail, launch), nil
}

func (s *Server) claimAgentThinkTankAnnotationLaunch(ctx context.Context, caller messaging.SessionIdentity, claim func(func() error) error,
	command state.ThinkTankAgentCommand, room state.ThinkTank, settings *messaging.ThinkTankLaunch,
	existing state.ThinkTankAnnotationLaunch) (state.ThinkTankAnnotationLaunch, bool, error) {
	var request *launchRequest
	id, generation := "", ""
	if existing.AgentID == "" {
		var err error
		request, err = s.resolveAgentThinkTankLaunch(room.OriginProject, "annotation recipient", settings)
		if err != nil {
			return existing, false, err
		}
		id, err = s.stateStore.NewAgentID()
		if err != nil {
			return existing, false, err
		}
		generation = mintHookToken()
	}
	var launch state.ThinkTankAnnotationLaunch
	var owned bool
	err := s.admitThinkTankWrite(caller, claim, func() error {
		var commitErr error
		launch, owned, commitErr = s.stateStore.ClaimThinkTankAnnotationLaunch(command, id, generation)
		return commitErr
	})
	if err != nil || !owned || launch.State != "launching" {
		return launch, owned, err
	}
	s.publishThinkTankAnnotationClaim(command.RoomID)
	_, ae := s.launchClaimed(ctx, *request, launchOptions{AgentID: launch.AgentID, Generation: launch.Generation})
	resolved, err := s.stateStore.ResolveThinkTankAnnotationLaunch(command, launch.Generation, ae != nil && ctx.Err() == nil)
	if err != nil {
		if releaseErr := s.stateStore.ReleaseThinkTankAnnotationLaunch(command, launch.Generation); releaseErr != nil {
			s.log.Warn("release Think Tank annotation launch", "room", command.RoomID, "err", releaseErr)
		}
		return launch, false, err
	}
	return resolved, true, nil
}

func (s *Server) publishThinkTankAnnotationClaim(roomID string) {
	if d, err := s.stateStore.ReadThinkTank(roomID); err == nil {
		s.publishThinkTankUpdate(d)
	}
}

func thinkTankAnnotationResult(input state.ThinkTankInput, detail state.ThinkTankDetail, launch state.ThinkTankAnnotationLaunch) map[string]any {
	if input.InputID == "" {
		return map[string]any{"room_id": detail.Room.RoomID, "target": launch, "accepted": true}
	}
	out := thinkTankInputResult(input, detail)
	if launch.AgentID != "" {
		out["target"] = launch
	}
	return out
}

func (s *Server) wakeThinkTankAnnotationRecipient(targetID string) {
	select {
	case s.activationCh <- targetID:
	default:
	}
	if _, err := s.stateMgr.Touch(targetID); err != nil {
		s.log.Debug("touch annotation recipient failed", "agent", targetID, "err", err)
	}
}
