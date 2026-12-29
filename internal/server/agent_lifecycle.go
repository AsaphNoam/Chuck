package server

import (
	"context"
	"github.com/AsaphNoam/Chuck/internal/agentlife"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

type checkoutLocation = agentlife.CheckoutLocation

const messagingMCPName = agentlife.MessagingMCPName

// These adapters are shared with room admission and dispatch.
func (s *Server) claimLifecycle(id string) bool    { return s.execution.ClaimLifecycle(id) }
func (s *Server) releaseLifecycle(id string)       { s.execution.ReleaseLifecycle(id) }
func (s *Server) lifecycleInFlight(id string) bool { return s.execution.LifecycleInFlight(id) }
func (s *Server) acquireAgentStart(project, id string) *runtime.APIError {
	return s.execution.AcquireAgentStart(project, id)
}
func (s *Server) releaseAgentStart(project, id string) { s.execution.ReleaseAgentStart(project, id) }

func (s *Server) quiesceLifecycle(ctx context.Context) {
	if !s.execution.Quiesce(ctx) {
		s.log.Warn("shutdown timed out waiting for lifecycle transitions")
	}
}

func (s *Server) acquireProjectStart(project string) *runtime.APIError {
	return s.execution.AcquireProjectStart(project)
}
func (s *Server) releaseProjectStart(project string) { s.execution.ReleaseProjectStart(project) }
func (s *Server) stopExecutionClaimed(ctx context.Context, id, generation string, idleOnly bool, endingTurn string) (bool, error) {
	return s.execution.StopExecutionClaimed(ctx, id, generation, idleOnly, endingTurn)
}
func (s *Server) stopRuntimeClaimed(ctx context.Context, id string) error {
	return s.execution.StopRuntimeClaimed(ctx, id)
}
