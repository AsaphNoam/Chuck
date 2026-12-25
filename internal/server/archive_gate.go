package server

import (
	"context"
	"errors"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// projectArchiveGate reports whether the named project blocks a lifecycle action.
// It returns CodeProjectArchived (using the supplied message) when the project is
// archived, and CodeInternal when its definition is unreadable for any reason
// other than absence — corrupt or I/O/permission failures fail closed because the
// archived state is unknown and the file may itself record archived: true. A
// missing definition (ErrNotFound) passes, matching catalog omission
// (FS-05.R34, TS-03.R20).
func (s *Server) projectArchiveGate(projectID, archivedMsg string) *runtime.APIError {
	project, err := s.configStore.ReadProject(projectID)
	switch {
	case err == nil:
		if project.Archived {
			return apiError(runtime.CodeProjectArchived, archivedMsg)
		}
		return nil
	case errors.Is(err, config.ErrNotFound):
		return nil
	default:
		return apiError(runtime.CodeInternal, err.Error())
	}
}

// archiveGate holds the counted starts and reservations for archive transitions.
// Start leases span runtime registration. Archive operations reserve first and
// wait with the mutex released.
type archiveGate struct {
	mu                 sync.Mutex
	projectArchiving   map[string]bool
	projectStartLeases map[string]int
	agentArchiving     map[string]bool
	agentStartLeases   map[string]int
	projectTransitions map[string]int
	changed            chan struct{}
}

func newArchiveGate() archiveGate {
	return archiveGate{
		projectArchiving:   map[string]bool{},
		projectStartLeases: map[string]int{},
		agentArchiving:     map[string]bool{},
		agentStartLeases:   map[string]int{},
		projectTransitions: map[string]int{},
		changed:            make(chan struct{}),
	}
}

// acquireProjectStart is the shared launch boundary. It deliberately spans the
// final registry registration so a project archive cannot stop a snapshot of
// agents and then race a new process into the durable archive commit.
func (g *archiveGate) acquireProjectStart(project string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return apiError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	g.projectStartLeases[project]++
	return nil
}

// acquireAgentStart joins a process-start path to both project and agent
// transition gates. Resume and switch use it so an individual archive claim
// cannot commit beside a newly registered runtime.
func (g *archiveGate) acquireAgentStart(project, agent string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return apiError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	if g.agentArchiving[agent] {
		return apiError(runtime.CodeAgentArchiving, "agent archival is in progress")
	}
	g.projectStartLeases[project]++
	g.agentStartLeases[agent]++
	return nil
}

func (g *archiveGate) releaseProjectStart(project string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectStartLeases[project] <= 1 {
		delete(g.projectStartLeases, project)
	} else {
		g.projectStartLeases[project]--
	}
	g.signalChangedLocked()
}

func (g *archiveGate) releaseAgentStart(project, agent string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectStartLeases[project] <= 1 {
		delete(g.projectStartLeases, project)
	} else {
		g.projectStartLeases[project]--
	}
	if g.agentStartLeases[agent] <= 1 {
		delete(g.agentStartLeases, agent)
	} else {
		g.agentStartLeases[agent]--
	}
	g.signalChangedLocked()
}

// beginProjectArchive reserves its exclusive claim before waiting for older
// starts or agent transitions. Reserving first prevents later starts from
// leapfrogging an archive request.
func (g *archiveGate) beginProjectArchive(ctx context.Context, project string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return apiError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	g.projectArchiving[project] = true
	if !g.waitForArchiveDrainLocked(ctx, func() bool {
		return g.projectStartLeases[project] != 0 || g.projectTransitions[project] != 0
	}) {
		g.endProjectArchiveLocked(project)
		return apiError(runtime.CodeConflict, "project archival was cancelled")
	}
	return nil
}

// beginAgentArchive blocks Resume/Switch for one agent and participates in the
// project archive wait, so Restore cannot clear a flag after a project archive
// has taken its snapshot.
func (g *archiveGate) beginAgentArchive(ctx context.Context, project, agent string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return apiError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	if g.agentArchiving[agent] {
		return apiError(runtime.CodeAgentArchiving, "agent archival is in progress")
	}
	g.agentArchiving[agent] = true
	g.projectTransitions[project]++
	if !g.waitForArchiveDrainLocked(ctx, func() bool {
		return g.agentStartLeases[agent] != 0
	}) {
		g.endAgentArchiveLocked(project, agent)
		return apiError(runtime.CodeConflict, "agent archival was cancelled")
	}
	return nil
}

// waitForArchiveDrainLocked returns with the gate held. A wakeup can race
// cancellation, so admission depends on the final context check under the lock.
func (g *archiveGate) waitForArchiveDrainLocked(ctx context.Context, busy func() bool) bool {
	for ctx.Err() == nil && busy() {
		changed := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		g.mu.Lock()
	}
	return ctx.Err() == nil
}

func (g *archiveGate) endProjectArchive(project string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.endProjectArchiveLocked(project)
}

func (g *archiveGate) endProjectArchiveLocked(project string) {
	delete(g.projectArchiving, project)
	g.signalChangedLocked()
}

func (g *archiveGate) endAgentArchive(project, agent string) {
	g.mu.Lock()
	g.endAgentArchiveLocked(project, agent)
	g.mu.Unlock()
}

func (g *archiveGate) endAgentArchiveLocked(project, agent string) {
	delete(g.agentArchiving, agent)
	if g.projectTransitions[project] <= 1 {
		delete(g.projectTransitions, project)
	} else {
		g.projectTransitions[project]--
	}
	g.signalChangedLocked()
}

func (g *archiveGate) signalChangedLocked() {
	close(g.changed)
	g.changed = make(chan struct{})
}
