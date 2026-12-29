package agentlife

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

// Owner owns the claimed operations on an agent's execution and the
// registration bound to it (TS-01.R56). It has no path back to Server: callers
// keep their eligibility, authorization, quota and receipt decisions, hold the
// claim across them, and pass in anything the operation needs from outside.
type Owner struct {
	lifecycleGate
	archiveGate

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

	launchStartError   func(error) *runtime.APIError
	resumeStartError   func(error) *runtime.APIError
	traceSourceRefusal func(operation, backendID, agentID, generation string, refusal *runtime.APIError)

	hookMu             sync.Mutex
	hookTokens         map[string]string // agent_id -> per-launch hook token
	registrations      map[string]*agentRegistration
	registrationClosed bool
}

type Dependencies struct {
	Home               string
	Lifetime           context.Context
	Store              *state.Store
	Registry           *runtime.Registry
	Terminal           *terminal.Runtime
	Indexer            *persistindex.Indexer
	Messaging          *messaging.Server
	Log                *slog.Logger
	Port               func() int
	AdmitTerminal      func(*runtime.LaunchSpec, bool) *runtime.APIError
	Touch              func(string)
	LaunchStartError   func(error) *runtime.APIError
	ResumeStartError   func(error) *runtime.APIError
	TraceSourceRefusal func(operation, backendID, agentID, generation string, refusal *runtime.APIError)
}

func New(d Dependencies) *Owner {
	return &Owner{
		lifecycleGate:      newLifecycleGate(),
		archiveGate:        newArchiveGate(),
		home:               d.Home,
		lifetime:           d.Lifetime,
		store:              d.Store,
		registry:           d.Registry,
		terminal:           d.Terminal,
		indexer:            d.Indexer,
		messaging:          d.Messaging,
		log:                d.Log,
		port:               d.Port,
		admitTerminal:      d.AdmitTerminal,
		touch:              d.Touch,
		launchStartError:   d.LaunchStartError,
		resumeStartError:   d.ResumeStartError,
		traceSourceRefusal: d.TraceSourceRefusal,
		hookTokens:         map[string]string{},
		registrations:      map[string]*agentRegistration{},
	}
}
