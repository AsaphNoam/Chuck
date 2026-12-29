package server

import (
	"context"
	"log/slog"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/quota"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) newQuotaOwner(log *slog.Logger) *quota.Owner {
	effects := quota.Effects{
		LockConfig: func() func() {
			s.configMu.Lock()
			return s.configMu.Unlock
		},
		ReadPolicy: func() (quota.Policy, error) {
			cfg, err := s.configStore.ReadConfig()
			normalizeTaskConcurrency(&cfg)
			return quota.Policy{Enabled: cfg.AutoContinue, TaskBudget: cfg.TaskConcurrency}, err
		},
		ProjectArchiveGate: s.projectArchiveGate,
		ClaimLifecycle:     s.claimLifecycle,
		ReleaseLifecycle:   s.releaseLifecycle,
		AcquireAgentStart:  s.acquireAgentStart,
		ReleaseAgentStart:  s.releaseAgentStart,
		Resume: func(ctx context.Context, id string, before func(string) error, after func(string) error) *runtime.APIError {
			return s.resumeSessionWithSelection(ctx, id, resumeOverride{}, func(backend config.Backend) error {
				return before(backend.Type)
			}, after, nil)
		},
		StopFailedResume: s.execution.StopFailedStartGeneration,
		ResumeBackendType: func(id string) (string, error) {
			backends, err := s.resumeBackends()
			return backends.Backends[id].Type, err
		},
		CurrentSelection: func(agent, generation, route string) state.AntigravityQuotaSelection {
			if s.antigravityQuotaSelection == nil {
				return ""
			}
			return s.antigravityQuotaSelection(agent, generation, route)
		},
		CheckSpec:        s.quotaCheckSpec,
		BeginRoomTurn:    s.rooms.BeginTurn,
		AbandonRoomStart: s.rooms.AbandonStart,
		RetireCapture: func(agent, generation, turn string) {
			s.rooms.EndCapture(agent, generation, turn)
		},
		Touch: func(id string) error {
			_, err := s.stateMgr.Touch(id)
			return err
		},
		PublishRoom:         s.publishThinkTankUpdate,
		KickRooms:           s.kickThinkTanks,
		PublishTaskCapacity: func() { s.eventBus.Publish("task_capacity_update", nil, nil) },
		PublishRecovery:     s.publishInputRecoveryChanged,
		AfterAdmission: func(id string) {
			if s.afterQuotaAdmission != nil {
				s.afterQuotaAdmission(id)
			}
		},
	}
	if registry := s.registry; registry != nil {
		effects.Generation = registry.Generation
		effects.Owns = registry.Owns
		effects.StartActivation = registry.StartActivation
		effects.ReconsiderChatQueue = registry.ReconsiderQuotaChatQueue
		effects.LiveCheckSelection = registry.QuotaCheckSelection
		effects.SnapshotReset = registry.QuotaSnapshotReset
		effects.RunCheck = registry.RunQuotaCheck
		effects.DisposeCheck = registry.CleanupQuotaCheckSession
		effects.ClearBlock = registry.ClearQuotaBlock
		effects.AppendNotice = registry.AppendQuotaNoticeAndSync
		effects.CommitInactive = func(id string, req runtime.CommitRequest) (runtime.Observation, error) {
			if s.beforeInactiveQuotaNotice != nil {
				if err := s.beforeInactiveQuotaNotice(id); err != nil {
					return runtime.Observation{}, err
				}
			}
			return registry.CommitInactive(id, req)
		}
	}
	if s.indexer != nil {
		effects.IndexNotice = s.indexer.OnQuotaNotice
		effects.ReconcileNotice = s.indexer.ReconcileQuotaNotice
	}
	return quota.New(s.stateStore, s.configStore.Home(), log, taskDispatchInterval, effects)
}

func (s *Server) quotaBlocksAgent(agentID string) (bool, error) {
	return s.quota.BlocksAgent(agentID)
}
