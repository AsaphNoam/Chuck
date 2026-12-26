package server

import (
	"context"
	"log/slog"
	"sync"

	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// agentLifecycle owns the claimed operations on an agent's execution and the
// registration bound to it (TS-01.R56). It has no path back to Server: callers
// keep their eligibility, authorization, quota and receipt decisions, hold the
// claim across them, and pass in anything the operation needs from outside.
//
// It stays in this package because Edit, Fork, peer Stop and follow-up
// publication make their decisions under lifecycleMu together with the claim.
type agentLifecycle struct {
	lifecycleGate

	home string
	// lifetime ends when shutdown begins; it bounds starts that outlive a request.
	lifetime  context.Context
	store     *state.Store
	registry  *runtime.Registry
	terminal  *terminal.Runtime
	indexer   *persistindex.Indexer
	messaging *messaging.Server
	log       *slog.Logger
	// port is read at registration: the listener's port can be set after New.
	port func() int
	// admitTerminal gives and stamps the verdict on an Antigravity terminal start.
	admitTerminal func(spec *runtime.LaunchSpec, fresh bool) *runtime.APIError
	// touch republishes the agent's state snapshot.
	touch func(agentID string)

	hookMu             sync.Mutex
	hookTokens         map[string]string // agent_id -> per-launch hook token
	registrations      map[string]*agentRegistration
	registrationClosed bool
}
