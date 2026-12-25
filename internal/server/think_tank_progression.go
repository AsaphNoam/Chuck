package server

import (
	"context"
	"errors"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/state"
)

type roomProgression struct {
	store          *state.Store
	log            *slog.Logger
	launchReserved func(ctx context.Context, agentID, config string, placement roomPlacement, generation string) (name, launchErr string)
	publish        func(state.ThinkTankDetail)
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
