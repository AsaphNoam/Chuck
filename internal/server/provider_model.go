package server

import (
	"errors"
	"sort"
	"time"

	"github.com/AsaphNoam/Chuck/internal/agentlife"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// providerModelClaimWait bounds how long a provider model report waits for
// another lifecycle transition before it is dropped with a diagnostic.
const providerModelClaimWait = 10 * time.Second

// queueProviderModel keeps only an agent's latest report and starts its
// worker when none is running, so reports apply in order and a later one
// supersedes an earlier one still waiting for the lifecycle claim.
func (s *Server) queueProviderModel(obs runtime.ModelObservation) {
	s.providerModelMu.Lock()
	if s.providerModels == nil {
		s.providerModels = map[string]runtime.ModelObservation{}
	}
	_, running := s.providerModels[obs.AgentID]
	s.providerModels[obs.AgentID] = obs
	s.providerModelMu.Unlock()
	if !running {
		go s.drainProviderModels(obs.AgentID)
	}
}

func (s *Server) drainProviderModels(agentID string) {
	for {
		s.providerModelMu.Lock()
		obs := s.providerModels[agentID]
		s.providerModelMu.Unlock()
		s.recordProviderModel(obs)
		s.providerModelMu.Lock()
		if s.providerModels[agentID] == obs {
			delete(s.providerModels, agentID)
			s.providerModelMu.Unlock()
			return
		}
		s.providerModelMu.Unlock()
	}
}

// recordProviderModel owns a model the provider moved a live session to, such
// as Claude's accepted refusal fallback (FS-03.R124, TS-04.R118). The chat
// header, quota selection and saved resume all read the agent identity and
// its frozen contract, so recording both under the lifecycle claim moves all
// three together. A value outside the backend's catalogue cannot be named or
// resumed and is left unrecorded with a diagnostic.
func (s *Server) recordProviderModel(obs runtime.ModelObservation) {
	deadline := time.Now().Add(providerModelClaimWait)
	for !s.claimLifecycle(obs.AgentID) {
		if time.Now().After(deadline) {
			s.log.Warn("provider model change not recorded: lifecycle busy", "agent", obs.AgentID, "generation", obs.Generation)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer s.releaseLifecycle(obs.AgentID)

	agent, err := s.stateStore.ReadAgent(obs.AgentID)
	if err != nil {
		s.log.Warn("provider model change not recorded: read agent", "agent", obs.AgentID, "err", err)
		return
	}
	backends, err := s.readBackendsOrDefault()
	if err != nil {
		s.log.Warn("provider model change not recorded: read backends", "agent", obs.AgentID, "err", err)
		return
	}
	be, ok := backends.Backends[agent.Backend]
	if !ok {
		return
	}
	key, model, ok := catalogModelFor(be, obs.Value)
	if !ok {
		s.log.Warn("provider model change not recorded: model not in catalogue", "agent", obs.AgentID, "backend", agent.Backend, "value", agentlife.ClipDetail(obs.Value))
		return
	}
	snap, err := s.stateStore.ReadSession(obs.AgentID)
	if err != nil {
		s.log.Warn("provider model change not recorded: read session", "agent", obs.AgentID, "err", err)
		return
	}
	if key == agent.Model && snap.ExecutionContract != nil && snap.ExecutionContract.ProviderModelID() == model.Model {
		return // already the recorded selection
	}
	next := agent
	next.Model = key
	if config.ValidateModelEffort(be, model, next.Effort) != nil {
		next.Effort = model.DefaultEffort
	}
	if config.ValidateModelFast(be, model, next.Fast) != nil {
		next.Fast = false
	}
	contract, ae := continuedContract(snap, next, be, model, true)
	if ae != nil {
		s.log.Warn("provider model change not recorded: contract", "agent", obs.AgentID, "reason", ae.Message)
		return
	}
	err = s.stateStore.RecordProviderModel(obs.AgentID, obs.Generation, next.Model, next.Effort, next.Fast, *contract)
	if errors.Is(err, state.ErrGenerationReplaced) {
		return // a later generation owns the agent and its own selection
	}
	if err != nil {
		s.log.Error("provider model change not recorded", "agent", obs.AgentID, "err", err)
		return
	}
	s.log.Info("provider model change recorded", "agent", obs.AgentID, "generation", obs.Generation, "from", agent.Model, "to", key)
	_, _ = s.stateMgr.Touch(obs.AgentID)
}

// catalogModelFor names the catalogue entry whose provider model, or failing
// that whose key, is the reported value. Keys are visited in order so a
// duplicated provider value resolves the same way every time.
func catalogModelFor(be config.Backend, value string) (string, config.Model, bool) {
	keys := make([]string, 0, len(be.Models))
	for key := range be.Models {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if be.Models[key].Model == value {
			return key, be.Models[key], true
		}
	}
	if model, ok := be.Models[value]; ok {
		return value, model, true
	}
	return "", config.Model{}, false
}
