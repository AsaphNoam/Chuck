package server

import "github.com/AsaphNoam/Chuck/internal/state"

func (s *Server) quotaBlocksAgent(agentID string) (bool, error) {
	decision, err := s.stateStore.DecideTurnAdmission(state.TurnAdmissionRequest{AgentID: agentID, Check: state.AdmitWithQuotaGate})
	return err == nil && !decision.Allowed, err
}
