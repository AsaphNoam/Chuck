package agentlife

import (
	"context"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"sync"
)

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

// AcquireProjectStart is the shared launch boundary. It deliberately spans the
// final registry registration so a project archive cannot stop a snapshot of
// agents and then race a new process into the durable archive commit.
func (g *archiveGate) AcquireProjectStart(project string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return runtime.NewAPIError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	g.projectStartLeases[project]++
	return nil
}

// AcquireAgentStart joins a process-start path to both project and agent
// transition gates. Resume and switch use it so an individual archive claim
// cannot commit beside a newly registered runtime.
func (g *archiveGate) AcquireAgentStart(project, agent string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return runtime.NewAPIError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	if g.agentArchiving[agent] {
		return runtime.NewAPIError(runtime.CodeAgentArchiving, "agent archival is in progress")
	}
	g.projectStartLeases[project]++
	g.agentStartLeases[agent]++
	return nil
}

func (g *archiveGate) ReleaseProjectStart(project string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectStartLeases[project] <= 1 {
		delete(g.projectStartLeases, project)
	} else {
		g.projectStartLeases[project]--
	}
	g.signalChangedLocked()
}

func (g *archiveGate) ReleaseAgentStart(project, agent string) {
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

// BeginProjectArchive reserves its exclusive claim before waiting for older
// starts or agent transitions. Reserving first prevents later starts from
// leapfrogging an archive request.
func (g *archiveGate) BeginProjectArchive(ctx context.Context, project string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return runtime.NewAPIError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	g.projectArchiving[project] = true
	if !g.waitForArchiveDrainLocked(ctx, func() bool {
		return g.projectStartLeases[project] != 0 || g.projectTransitions[project] != 0
	}) {
		g.endProjectArchiveLocked(project)
		return runtime.NewAPIError(runtime.CodeConflict, "project archival was cancelled")
	}
	return nil
}

// BeginAgentArchive blocks Resume/Switch for one agent and participates in the
// project archive wait, so Restore cannot clear a flag after a project archive
// has taken its snapshot.
func (g *archiveGate) BeginAgentArchive(ctx context.Context, project, agent string) *runtime.APIError {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.projectArchiving[project] {
		return runtime.NewAPIError(runtime.CodeProjectArchiving, "project archival is in progress")
	}
	if g.agentArchiving[agent] {
		return runtime.NewAPIError(runtime.CodeAgentArchiving, "agent archival is in progress")
	}
	g.agentArchiving[agent] = true
	g.projectTransitions[project]++
	if !g.waitForArchiveDrainLocked(ctx, func() bool {
		return g.agentStartLeases[agent] != 0
	}) {
		g.endAgentArchiveLocked(project, agent)
		return runtime.NewAPIError(runtime.CodeConflict, "agent archival was cancelled")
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

func (g *archiveGate) EndProjectArchive(project string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.endProjectArchiveLocked(project)
}

func (g *archiveGate) endProjectArchiveLocked(project string) {
	delete(g.projectArchiving, project)
	g.signalChangedLocked()
}

func (g *archiveGate) EndAgentArchive(project, agent string) {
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
