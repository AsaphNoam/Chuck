package agentlife

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

func TestCancelledAgentArchiveReleasesProjectTransition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newArchiveGate()
		const project, agent = "project", "a_resume"
		if ae := g.AcquireAgentStart(project, agent); ae != nil {
			t.Fatal(ae)
		}
		if ae := g.AcquireProjectStart("other"); ae != nil {
			t.Fatal(ae)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		finished := make(chan *runtime.APIError, 1)
		go func() { finished <- g.BeginAgentArchive(ctx, project, agent) }()
		synctest.Wait()

		g.ReleaseProjectStart("other")
		cancel()
		g.ReleaseAgentStart(project, agent)
		if ae := <-finished; ae == nil || ae.Code != runtime.CodeConflict {
			t.Fatalf("cancelled agent archive = %v, want conflict", ae)
		}
		if ae := g.AcquireAgentStart(project, agent); ae != nil {
			t.Fatalf("start after archive cancellation: %v", ae)
		}
		g.ReleaseAgentStart(project, agent)

		projectCtx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if ae := g.BeginProjectArchive(projectCtx, project); ae != nil {
			t.Fatalf("agent cancellation left a transition blocking project archive: %v", ae)
		}
		g.EndProjectArchive(project)
	})
}
