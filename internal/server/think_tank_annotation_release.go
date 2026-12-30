package server

import (
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// annotationReleaseBatch bounds one retry pass.
const annotationReleaseBatch = 16

// annotationReleases holds launch claims whose worker is gone but whose
// release did not commit. The stored claim still says active, which bars
// delivery and room deletion, and only startup would otherwise clear it.
// A recipient keeps its generation across delivery retries, so the lock covers
// claim and release alike: a new claim cancels an owed release before the
// release could end it (TS-14.R39, INV §18/§23).
type annotationReleases struct {
	mu   sync.Mutex
	owed map[string]annotationRelease // by reserved recipient ID
}

type annotationRelease struct {
	command    state.ThinkTankAgentCommand
	generation string
}

func (r *annotationReleases) owe(command state.ThinkTankAgentCommand, launch state.ThinkTankAnnotationLaunch) {
	if r.owed == nil {
		r.owed = make(map[string]annotationRelease)
	}
	r.owed[launch.AgentID] = annotationRelease{command: command, generation: launch.Generation}
}

// current corrects a stored claim that outlived its worker: it still says
// active, but nothing is in progress.
func (r *annotationReleases) current(launch state.ThinkTankAnnotationLaunch) state.ThinkTankAnnotationLaunch {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, owed := r.owed[launch.AgentID]; !owed || !launch.Active {
		return launch
	}
	launch.Active = false
	if launch.State == "confirmed" {
		launch.State = "delivery_pending"
	} else {
		launch.State = "uncertain"
	}
	return launch
}

func (s *Server) claimAnnotationLaunch(command state.ThinkTankAgentCommand, generation string) (state.ThinkTankAnnotationLaunch, bool, error) {
	r := &s.annotationReleases
	r.mu.Lock()
	defer r.mu.Unlock()
	launch, owned, err := s.stateStore.ClaimThinkTankAnnotationLaunch(command, generation)
	switch {
	case !owned:
	case err != nil:
		// The commit may have landed without its reply. Nobody will work on
		// this claim, and releasing one that never landed changes nothing.
		r.owe(command, launch)
	default:
		delete(r.owed, launch.AgentID)
	}
	return launch, owned, err
}

func (s *Server) releaseAnnotationLaunch(command state.ThinkTankAgentCommand, launch state.ThinkTankAnnotationLaunch) {
	r := &s.annotationReleases
	r.mu.Lock()
	err := s.stateStore.ReleaseThinkTankAnnotationLaunch(command, launch.Generation)
	if err != nil {
		r.owe(command, launch)
	}
	r.mu.Unlock()
	if err != nil {
		s.log.Warn("release Think Tank annotation recipient; will retry", "room", command.RoomID, "target", launch.AgentID, "err", err)
	}
	s.publishThinkTankAnnotationClaim(command.RoomID)
}

// retryAnnotationReleases settles owed releases. It never launches or delivers:
// the caller's exact retry does that once the claim is free. Map order varies
// between passes, so a lasting refusal cannot starve the others.
func (s *Server) retryAnnotationReleases() {
	r := &s.annotationReleases
	var released []string
	r.mu.Lock()
	visited := 0
	for agentID, release := range r.owed {
		if visited == annotationReleaseBatch {
			break
		}
		visited++
		if err := s.stateStore.ReleaseThinkTankAnnotationLaunch(release.command, release.generation); err != nil {
			s.log.Debug("retry Think Tank annotation release", "room", release.command.RoomID, "target", agentID, "err", err)
			continue
		}
		delete(r.owed, agentID)
		released = append(released, release.command.RoomID)
	}
	r.mu.Unlock()
	for _, roomID := range released {
		s.publishThinkTankAnnotationClaim(roomID)
	}
}
