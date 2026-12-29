package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Follow-ups (FS-23, TS-16): one scoped service behind HTTP, the operator CLI
// and agent tools. Management never wakes an agent, writes a chat event or
// injects prompt context (TS-16.R4/R7).

const (
	followUpMaxSources     = 20
	followUpWorkerInterval = 2 * time.Second
)

var (
	errFollowUpProjectGone = errors.New("follow-ups: the project definition was removed")
	errFollowUpAmbiguous   = errors.New("follow-ups: this agent's project history is ambiguous")
	errFollowUpForbidden   = errors.New("follow-ups: not in the caller's project")
)

type followUpCaller = followups.Caller

// followUpRuntime holds the follow-up operations owned by this server.
type followUpRuntime struct {
	generation *followups.Generation
	cleanupMu  sync.Mutex
	// cleanupCursor is where the next disposal sweep resumes; cleanupMu
	// guards it.
	cleanupCursor state.SidecarCleanupKey
	revisit       *followups.Revisit
}

func (s *Server) followUps() *followUpRuntime {
	s.followUpOnce.Do(func() {
		s.followUpRT = &followUpRuntime{
			generation: followups.NewGeneration(s.stateStore, s.log),
			revisit: followups.NewRevisit(s.stateStore, followups.RevisitEffects{
				ReadItem: func(id string) (state.FollowUp, state.FollowUpCollection, error) {
					return s.followUpItem(followUpCaller{}, id)
				},
				AgentCollection: s.followUpCollectionForAgent, ActiveCollection: s.activeFollowUpCollection,
				CanWake: func(id string) bool {
					_, ok, ae := s.wakeCandidate(id)
					return ae == nil && ok
				},
				Launch: s.launchRevisitAgent, DeliverPrompt: s.deliverRevisitPrompt,
				CommitMail: s.commitRevisitMail, NotifyMail: s.notifyRevisitMail,
			}),
		}
	})
	return s.followUpRT
}

func newFollowUpToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "fut_" + hex.EncodeToString(b[:]), nil
}

// activeFollowUpCollection returns the collection of the active project
// definition, minting its incarnation token under configMu on first use
// (TS-16.R1). A removed definition has no active collection.
func (s *Server) activeFollowUpCollection(project string) (state.FollowUpCollection, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	proj, err := s.configStore.ReadProject(project)
	if errors.Is(err, config.ErrNotFound) {
		return state.FollowUpCollection{}, errFollowUpProjectGone
	}
	if err != nil {
		return state.FollowUpCollection{}, err
	}
	if proj.FollowUpToken == "" {
		token, err := newFollowUpToken()
		if err != nil {
			return state.FollowUpCollection{}, err
		}
		proj.FollowUpToken = token
		if err := s.commitAntigravityProjectScope(project, func() error { return s.configStore.WriteProject(project, proj) }); err != nil {
			return state.FollowUpCollection{}, err
		}
	}
	return s.stateStore.EnsureFollowUpCollection(project, proj.FollowUpToken, proj.Title)
}

// bindFollowUpOriginAtLaunch records a new agent's project incarnation when
// it is created, so membership never depends on when its first follow-up
// request arrives (TS-16.R1, SIDECAR-DESIGN-3). Without a project definition
// there is nothing to join; a failure leaves the conservative lazy rule.
func (s *Server) bindFollowUpOriginAtLaunch(agent state.Agent) {
	if agent.Project == "" {
		return
	}
	active, err := s.activeFollowUpCollection(agent.Project)
	if errors.Is(err, errFollowUpProjectGone) {
		return
	}
	if err == nil {
		_, err = s.stateStore.BindFollowUpOrigin(agent.AgentID, active.CollectionID)
	}
	if err != nil {
		s.log.Warn("follow-ups: record new agent's project incarnation", "agent", agent.AgentID, "err", err)
	}
}

// followUpCollectionForAgent resolves the collection an agent belongs to.
// Agents are bound at launch; an unbound one predates that binding and joins
// the active collection only when its slug never had another collection, so
// slug equality alone confers nothing on a legacy origin (TS-16.R1).
func (s *Server) followUpCollectionForAgent(agentID string) (state.FollowUpCollection, error) {
	if id, err := s.stateStore.FollowUpOrigin(agentID); err == nil {
		return s.stateStore.FollowUpCollection(id)
	} else if !errors.Is(err, state.ErrNotFound) {
		return state.FollowUpCollection{}, err
	}
	agent, err := s.stateStore.ReadAgent(agentID)
	if err != nil {
		return state.FollowUpCollection{}, err
	}
	active, err := s.activeFollowUpCollection(agent.Project)
	if err != nil {
		return state.FollowUpCollection{}, err
	}
	if agent.CreatedAt.Before(active.CreatedAt) {
		all, err := s.stateStore.FollowUpCollectionsForSlug(agent.Project)
		if err != nil {
			return state.FollowUpCollection{}, err
		}
		if len(all) != 1 {
			return state.FollowUpCollection{}, errFollowUpAmbiguous
		}
	}
	bound, err := s.stateStore.BindFollowUpOrigin(agentID, active.CollectionID)
	if err != nil {
		return state.FollowUpCollection{}, err
	}
	return s.stateStore.FollowUpCollection(bound)
}

// followUpScope resolves the collection a caller may use. The operator names
// an active project or a retained collection; an agent is confined to its own.
func (s *Server) followUpScope(caller followUpCaller, project, collectionID string) (state.FollowUpCollection, error) {
	if caller.AgentID != "" {
		c, err := s.followUpCollectionForAgent(caller.AgentID)
		if err != nil {
			return c, err
		}
		if collectionID != "" && collectionID != c.CollectionID || project != "" && project != c.ProjectSlug {
			return state.FollowUpCollection{}, errFollowUpForbidden
		}
		return c, nil
	}
	if collectionID != "" {
		return s.stateStore.FollowUpCollection(collectionID)
	}
	if project == "" {
		return state.FollowUpCollection{}, fmt.Errorf("%w: name a project or collection", state.ErrFollowUpInvalid)
	}
	return s.activeFollowUpCollection(project)
}

// followUpItem reads an item the caller may see; another collection's item
// is reported as not found, never as forbidden (TS-16.R4).
func (s *Server) followUpItem(caller followUpCaller, itemID string) (state.FollowUp, state.FollowUpCollection, error) {
	f, err := s.stateStore.ReadFollowUp(itemID)
	if err != nil {
		return f, state.FollowUpCollection{}, err
	}
	if caller.AgentID != "" {
		c, err := s.followUpCollectionForAgent(caller.AgentID)
		if err != nil {
			return state.FollowUp{}, c, err
		}
		if c.CollectionID != f.CollectionID {
			return state.FollowUp{}, c, state.ErrNotFound
		}
		return f, c, nil
	}
	c, err := s.stateStore.FollowUpCollection(f.CollectionID)
	return f, c, err
}

type followUpSourceInput = followups.SourceInput
type followUpCreateInput = followups.CreateInput
type followUpUpdateInput = followups.UpdateInput

func (s *Server) followUpSources(c state.FollowUpCollection, in []followUpSourceInput) ([]state.FollowUpSource, error) {
	if len(in) > followUpMaxSources {
		return nil, followups.Invalid("A follow-up can carry at most %d sources.", followUpMaxSources)
	}
	out := make([]state.FollowUpSource, 0, len(in))
	for _, src := range in {
		switch src.Kind {
		case "passage", "file", "annotation", "conversation":
		default:
			return nil, followups.Invalid("Unknown source kind %q.", src.Kind)
		}
		if len(src.Excerpt) > followups.MaxSelection || len(src.Label) > 500 || !utf8.ValidString(src.Excerpt) {
			return nil, followups.Invalid("A source excerpt or label is too large; nothing was saved.")
		}
		if src.AgentID != "" {
			// Same-project membership is checked before anything commits (R3).
			sc, err := s.followUpCollectionForAgent(src.AgentID)
			if err != nil || sc.CollectionID != c.CollectionID {
				return nil, followups.Invalid("Source agent %s is not in this project.", src.AgentID)
			}
		}
		saved := state.FollowUpSource{Label: strings.TrimSpace(src.Label), Kind: src.Kind, Excerpt: src.Excerpt,
			AgentID: src.AgentID, SeqFrom: src.SeqFrom, SeqTo: src.SeqTo, Path: src.Path, LineFrom: src.LineFrom, LineTo: src.LineTo}
		if err := s.qualifyFollowUpSource(&saved); err != nil {
			return nil, err
		}
		out = append(out, saved)
	}
	return out, nil
}

// qualifyFollowUpSource completes a source's locator before it commits: a
// transcript range names the source chat's conversation revision, and a file
// names its path resolved against that chat's workspace (TS-16.R3).
func (s *Server) qualifyFollowUpSource(src *state.FollowUpSource) error {
	// Ranges are not refused here: this runs before replay lookup, so a stricter
	// rule would turn an earlier committed request's retry into a refusal. A
	// malformed range simply never matches at navigation.
	if src.SeqFrom > 0 {
		if src.AgentID != "" {
			rev, err := s.stateStore.HistoryRevision(src.AgentID)
			if err != nil {
				return err
			}
			src.HistoryRevision = rev
		}
	}
	if src.Path != "" && src.AgentID != "" {
		src.FileIdentity = s.followUpFileIdentity(src.AgentID, src.Path)
	}
	return nil
}

// followUpFileIdentity resolves path as the source chat's reader would, or
// returns "" when the chat's workspace cannot qualify it.
func (s *Server) followUpFileIdentity(agentID, path string) string {
	snap, err := s.stateStore.ReadSession(agentID)
	if err != nil {
		return ""
	}
	resolved, _, apiErr := resolveFileReadPath(snap.Cwd, path)
	if apiErr != nil {
		return ""
	}
	return resolved
}

// followUpSourceMatch is the retained source navigation check (FS-23.R4,
// TS-16.R3): readers reveal a saved location only on an exact match and
// otherwise show the saved evidence.
type followUpSourceMatch struct {
	SourceID string `json:"source_id"`
	State    string `json:"state"` // exact | superseded | missing | moved | unverified
}

// MatchFollowUpSource checks one retained source against current history or
// the file it names. Reading it never launches or resumes an agent.
func (s *Server) MatchFollowUpSource(ctx context.Context, caller followUpCaller, itemID, sourceID string) (followUpSourceMatch, error) {
	f, _, err := s.followUpItem(caller, itemID)
	if err != nil {
		return followUpSourceMatch{}, err
	}
	for _, src := range f.Sources {
		if src.SourceID != sourceID {
			continue
		}
		out := followUpSourceMatch{SourceID: sourceID}
		agentID := src.AgentID
		if agentID == "" {
			agentID = f.OriginAgentID
		}
		switch {
		case src.Path != "":
			// A file's lines are matched by excerpt in its reader; this check
			// only refuses a path that now names a different file.
			out.State = contextref.SourceMissing
			if now := s.followUpFileIdentity(agentID, src.Path); now != "" {
				out.State = "unverified"
				if src.FileIdentity != "" && now != src.FileIdentity {
					out.State = "moved"
				}
			}
		case src.SeqFrom > 0:
			src.AgentID = agentID
			rev, err := s.stateStore.HistoryRevision(agentID)
			if err != nil {
				return out, err
			}
			if out.State, err = s.sidecarRetrieval.refs.MatchTranscriptSource(ctx, src, rev); err != nil {
				return out, err
			}
		default:
			out.State = contextref.SourceMissing
		}
		return out, nil
	}
	return followUpSourceMatch{}, state.ErrNotFound
}

func (s *Server) followUpCommands() followups.Commands {
	return followups.Commands{
		Generation: s.followUps().generation, Store: s.stateStore,
		ActiveCollection: s.activeFollowUpCollection,
		AgentCollection:  s.followUpCollectionForAgent,
		Scope:            s.followUpScope, ReadItem: s.followUpItem, QualifySources: s.followUpSources,
	}
}

func (s *Server) CreateFollowUp(caller followUpCaller, in followUpCreateInput) (state.FollowUp, bool, error) {
	return s.followUpCommands().CreateFollowUp(caller, in)
}

// projectFollowUpOrigins lists the unarchived chats of an active project's
// current collection. The view intersects them with live running state, so a
// same-slug chat from a replaced definition is never offered. It is read-only:
// an unbound legacy chat is judged by followUpCollectionForAgent's rule
// without being bound, and admission binds it if it is chosen.
func (s *Server) projectFollowUpOrigins(c state.FollowUpCollection) ([]string, error) {
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		return nil, err
	}
	all, err := s.stateStore.FollowUpCollectionsForSlug(c.ProjectSlug)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, agent := range agents {
		if agent.Project != c.ProjectSlug || agent.Interface != "chat" || agent.Archived {
			continue
		}
		bound, err := s.stateStore.FollowUpOrigin(agent.AgentID)
		switch {
		case err == nil && bound == c.CollectionID:
		case errors.Is(err, state.ErrNotFound) && (!agent.CreatedAt.Before(c.CreatedAt) || len(all) == 1):
		case err != nil && !errors.Is(err, state.ErrNotFound):
			return nil, err
		default:
			continue
		}
		ids = append(ids, agent.AgentID)
	}
	return ids, nil
}

func (s *Server) UpdateFollowUp(caller followUpCaller, itemID string, in followUpUpdateInput) (state.FollowUp, bool, error) {
	return s.followUpCommands().UpdateFollowUp(caller, itemID, in)
}

// ListFollowUps returns one bounded list page plus the open counts the views
// share (TS-16.R4). itemIDs selects at most state.FollowUpListItemIDs exact
// items, so a client following formulation progress reads only the items it
// shows rather than every loaded page (ARCH-POST028-17).
func (s *Server) ListFollowUps(caller followUpCaller, project, collectionID, status, origin, after string, limit int, itemIDs []string) (map[string]any, error) {
	c, err := s.followUpScope(caller, project, collectionID)
	if err != nil {
		return nil, err
	}
	if status != "" && status != "open" && status != "resolved" {
		return nil, followups.Invalid("status must be open or resolved.")
	}
	if len(itemIDs) > state.FollowUpListItemIDs {
		return nil, followups.Invalid("Select at most %d follow-ups at once.", state.FollowUpListItemIDs)
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	items, err := s.stateStore.ListFollowUps(state.FollowUpFilter{CollectionID: c.CollectionID, Status: status, OriginAgentID: origin, Limit: limit, AfterItemID: after, ItemIDs: itemIDs})
	if err != nil {
		return nil, err
	}
	counts, err := s.stateStore.FollowUpOpenCounts(c.CollectionID)
	if err != nil {
		return nil, err
	}
	owed, err := s.stateStore.FollowUpCleanupsOwed(c.CollectionID)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	next := ""
	if limit > 0 && len(items) == limit {
		next = items[len(items)-1].ItemID
	}
	resp := map[string]any{"collection": c, "items": items, "open_counts": counts, "open_total": total}
	if owed > 0 {
		// Temporary provider sessions not yet shown disposed (TS-15.R8).
		resp["cleanup_owed"] = owed
	}
	if next != "" {
		resp["next_after"] = next
	}
	if caller.AgentID == "" && collectionID == "" && after == "" && len(itemIDs) == 0 {
		origins, err := s.projectFollowUpOrigins(c)
		if err != nil {
			return nil, err
		}
		resp["origin_agents"] = origins
	}
	return resp, nil
}

// ---- formulation worker (TS-16.R7, TS-15) ----

// startFollowUpWorker fences attempts a previous server left running, then
// dispatches pending formulations under host and per-origin bounds.
func (s *Server) startFollowUpWorker(ctx context.Context) {
	generation := s.followUps().generation
	recovered := generation.RecoverInterrupted()
	// No sidecar of this home runs yet, so every directory carrying its scratch
	// tag was left by a crash, whether or not a session was ever recorded.
	if n, err := runtime.RemoveSidecarScratch(s.sidecarScratchOwner()); err != nil {
		s.log.Warn("sidecar: remove interrupted temporary directories", "removed", n, "err", err)
	} else if n > 0 {
		s.log.Info("sidecar: removed interrupted temporary directories", "removed", n)
	}
	if owed, err := s.stateStore.PendingSidecarCleanups(); err != nil {
		s.log.Warn("sidecar: cannot identify owed Antigravity scratch", "err", err)
	} else if _, err := runtime.RemoveAntigravitySidecarScratch(s.sidecarScratchOwner(), owed); err != nil {
		s.log.Warn("sidecar: remove abandoned Antigravity scratch", "err", err)
	}
	go func() {
		// The recovery write targets every running row. Keep admission closed
		// until it commits, and let capture wakes wait for the normal loop.
		for !recovered {
			select {
			case <-ctx.Done():
				return
			case <-time.After(followUpWorkerInterval):
				if ctx.Err() != nil {
					return
				}
				recovered = generation.RecoverInterrupted()
			}
		}
		ticker := time.NewTicker(followUpWorkerInterval)
		defer ticker.Stop()
		for {
			s.startSidecarCleanupSweep(ctx)
			s.dispatchFollowUpGenerations(ctx)
			select {
			case <-ctx.Done():
				generation.CancelRunning()
				return
			case <-ticker.C:
			case <-generation.Wake():
			}
		}
	}()
}

// sidecarScratchOwner tags this home's sidecar working directories.
func (s *Server) sidecarScratchOwner() string {
	return runtime.SidecarScratchOwner(s.configStore.Home())
}

// sidecarCleanupRetry spaces repeated disposal attempts for one session.
const sidecarCleanupRetry = 5 * time.Minute

// sidecarCleanupBatch bounds the disposal attempts one sweep makes and
// sidecarCleanupDiscovery the owed rows it reads. A cursor carries the next
// sweep past them, wrapping at the end, so rows cooling down or behind a full
// batch never make a sweep read the whole backlog.
const (
	sidecarCleanupBatch     = 4
	sidecarCleanupDiscovery = 64
)

// startSidecarCleanupSweep runs one disposal sweep off the formulation loop,
// so historical cleanups that time out never hold pending generation while
// slots are free (ARCH-POST028-13, TS-15.R8, TS-16.R7). A sweep still running
// skips this tick.
func (s *Server) startSidecarCleanupSweep(ctx context.Context) {
	rt := s.followUps()
	if !rt.cleanupMu.TryLock() {
		return
	}
	go func() {
		defer rt.cleanupMu.Unlock()
		s.sweepSidecarCleanups(ctx)
	}()
}

// reconcileSidecarCleanups disposes owed temporary sessions with the backend
// configuration that created them, never the origin's current selection. A
// failure stays owed and visible; a row whose attempt is still running is left
// to that attempt (TS-15.R8, SIDECAR-DESIGN-2).
func (s *Server) reconcileSidecarCleanups(ctx context.Context) {
	rt := s.followUps()
	if !rt.cleanupMu.TryLock() {
		return
	}
	defer rt.cleanupMu.Unlock()
	s.sweepSidecarCleanups(ctx)
}

// sweepSidecarCleanups reads at most sidecarCleanupDiscovery owed rows after
// the cursor and makes at most sidecarCleanupBatch due disposal attempts. The
// caller holds cleanupMu.
func (s *Server) sweepSidecarCleanups(ctx context.Context) {
	rt := s.followUps()
	owed, err := s.stateStore.SidecarCleanupsAfter(rt.cleanupCursor, sidecarCleanupDiscovery)
	if err != nil {
		s.log.Error("sidecar: list owed cleanups", "err", err)
		return
	}
	// A short page reached the end: the next sweep starts over.
	rt.cleanupCursor = state.SidecarCleanupKey{}
	if len(owed) == sidecarCleanupDiscovery {
		last := owed[len(owed)-1]
		rt.cleanupCursor = state.SidecarCleanupKey{Attempt: last.Attempt, Session: last.Session}
	}
	attempts := 0
	for i, c := range owed {
		if ctx.Err() != nil {
			return
		}
		if rt.generation.IsRunning(c.Attempt) || !c.LastTriedAt.IsZero() && time.Since(c.LastTriedAt) < sidecarCleanupRetry {
			continue
		}
		if attempts == sidecarCleanupBatch {
			// Resume at this due row next sweep.
			prev := owed[i-1]
			rt.cleanupCursor = state.SidecarCleanupKey{Attempt: prev.Attempt, Session: prev.Session}
			return
		}
		attempts++
		var err error
		if c.Allocation != nil {
			err = s.registry.Chat().CleanupAntigravitySidecar(ctx, s.sidecarScratchOwner(), c,
				func() (runtime.QuotaCheckSpec, error) { return s.sidecarCleanupSpec(c) },
				s.stateStore.UpdateSidecarAllocation, s.stateStore.RecordSidecarAllocationChild)
		} else {
			var spec runtime.QuotaCheckSpec
			spec, err = s.sidecarCleanupSpec(c)
			if err == nil {
				err = s.registry.CleanupSidecarSession(ctx, spec, c.Session)
			}
		}
		if err != nil {
			s.log.Warn("sidecar: temporary session cleanup failed; it stays owed", "attempt", c.Attempt, "backend", c.BackendType, "err", err)
			_ = s.stateStore.FailSidecarCleanup(c.Attempt, c.Session, err.Error())
			continue
		}
		if err := s.stateStore.ResolveSidecarCleanup(c.Attempt, c.Session); err != nil {
			s.log.Error("sidecar: settle cleanup", "attempt", c.Attempt, "err", err)
		}
	}
}

// sidecarCleanupSpec rebuilds the creating backend's environment from config.
// A backend that was removed or changed provider type cannot dispose the
// session; the disposal stays owed rather than succeeding on another provider.
func (s *Server) sidecarCleanupSpec(c state.SidecarCleanup) (runtime.QuotaCheckSpec, error) {
	if c.BackendType == "claude-acp" {
		// Claude sidecar sessions are never persisted; nothing needs config.
		return runtime.QuotaCheckSpec{BackendType: c.BackendType}, nil
	}
	backends, err := s.readBackendsOrDefault()
	if err != nil {
		return runtime.QuotaCheckSpec{}, err
	}
	be, ok := backends.Backends[c.BackendID]
	if !ok || be.Type != c.BackendType {
		return runtime.QuotaCheckSpec{}, fmt.Errorf("backend %q no longer provides %s", c.BackendID, c.BackendType)
	}
	// Deleting a session runs no model; a removed model key falls back to
	// the backend's default for its provider environment.
	model, ok := be.Models[c.ModelKey]
	if !ok && c.Allocation == nil {
		model, ok = be.Models[be.DefaultModel]
	}
	if !ok {
		return runtime.QuotaCheckSpec{}, fmt.Errorf("backend %q has no model to rebuild its environment", c.BackendID)
	}
	providerEnv, provider, ae := providerLaunchLayer(be, model)
	if ae != nil {
		return runtime.QuotaCheckSpec{}, ae
	}
	env := s.quotaCheckEnv(be, model, providerEnv)
	sel := runtime.QuotaCheckSpec{BackendType: be.Type, Env: env, SourceCwd: c.SourceCwd,
		Routing: runtime.QuotaCheckRouting(be.Type, env, c.SourceCwd), ProviderExecutable: provider.Path, ProviderSource: provider.Source,
	}
	if c.Allocation != nil {
		sel.ModelID, sel.Effort, sel.Fast = c.Allocation.ModelID, c.Allocation.Effort, c.Allocation.Fast
	}
	return sel, nil
}

func (s *Server) dispatchFollowUpGenerations(ctx context.Context) {
	s.followUps().generation.Dispatch(ctx, s.runFollowUpGeneration)
}

// readFollowUpOrigin reads the identity needed to detect replacement during
// admission. An unfinished Edit can already have changed native history.
func (s *Server) readFollowUpOrigin(agentID string) (followups.Origin, error) {
	if s.lifecycleInFlight(agentID) {
		return followups.Origin{}, errors.New("origin lifecycle transition in progress")
	}
	return s.readFollowUpOriginIdentity(agentID)
}

func (s *Server) readFollowUpOriginIdentity(agentID string) (followups.Origin, error) {
	var origin followups.Origin
	var err error
	if origin.Revision, err = s.stateStore.SettledHistoryRevision(agentID); err != nil {
		return origin, err
	}
	agent, err := s.stateStore.ReadAgent(agentID)
	if err != nil {
		return origin, err
	}
	snap, err := s.stateStore.ReadSession(agentID)
	if err != nil {
		return origin, err
	}
	origin.Backend, origin.Model = agent.Backend, agent.Model
	origin.Session = snap.LastSessionID
	if running, err := s.stateStore.ReadRunning(agentID); err == nil {
		origin.Session, origin.Generation = running.SessionID, running.Generation
	} else if !errors.Is(err, state.ErrNotFound) {
		return origin, err
	}
	origin.Cwd, err = config.ExpandTilde(snap.Cwd)
	return origin, err
}

func (s *Server) runFollowUpGeneration(ctx context.Context, item state.FollowUp) {
	worker := followups.Worker{
		Store: s.stateStore, Log: s.log, References: s.sidecarRetrieval.refs,
		GuardPublication: s.execution.PublishFollowUpResult,
		LifecycleBusy:    s.lifecycleInFlight, ReadOrigin: s.readFollowUpOrigin,
		ReadOriginIdentity: s.readFollowUpOriginIdentity, Selection: s.quotaCheckSpec,
		BackendMatches: func(id, backendType string) bool {
			backends, err := s.readBackendsOrDefault()
			return err == nil && backends.Backends[id].Type == backendType
		},
		ScratchOwner: s.sidecarScratchOwner, Port: s.cfg.Port,
		OwnsWork:        s.registry.Chat().OwnsWork,
		AntigravityPlan: s.antigravityFollowUpPlan, GrantRetrieval: s.sidecarRetrieval.grant,
		RunSidecar: s.registry.RunSidecar, BeforePublication: s.beforeFollowUpPublication,
		WithIdleOrigin: s.registry.Chat().WithIdleAntigravitySidecarOrigin,
		ContinueFresh:  s.registry.Chat().ContinueAntigravitySidecarFresh,
	}
	worker.Run(ctx, item)
}

// ---- agent tool adapter (messaging.FollowUpControl) ----

func agentFollowUpError(err error, current *state.FollowUp) error {
	var v followups.Validation
	switch {
	case errors.As(err, &v):
		return &messaging.FollowUpError{Code: "validation", Message: v.Message}
	case errors.Is(err, state.ErrNotFound), errors.Is(err, errFollowUpForbidden), errors.Is(err, errFollowUpProjectGone):
		return &messaging.FollowUpError{Code: "not_found", Message: "No such follow-up or chat in your project."}
	case errors.Is(err, state.ErrFollowUpConflict):
		fe := &messaging.FollowUpError{Code: "follow_up_conflict", Message: "The follow-up changed since you read it; review current and retry with its revision."}
		if current != nil {
			fe.Current = *current
		}
		return fe
	case errors.Is(err, state.ErrFollowUpRequestConflict):
		return &messaging.FollowUpError{Code: "request_conflict", Message: "This request_id was already used for different content."}
	case errors.Is(err, state.ErrFollowUpInvalid):
		return &messaging.FollowUpError{Code: "invalid_state", Message: "The follow-up cannot make that change from its current state."}
	case errors.Is(err, errFollowUpAmbiguous):
		return &messaging.FollowUpError{Code: "ambiguous_origin", Message: "Your chat predates this project's follow-ups and its project history is ambiguous."}
	}
	return err
}

func agentSources(in []messaging.FollowUpSourceArg) []followUpSourceInput {
	out := make([]followUpSourceInput, 0, len(in))
	for _, s := range in {
		out = append(out, followUpSourceInput(s))
	}
	return out
}

func (s *Server) AgentListFollowUps(agentID, status, after string, limit int) (any, error) {
	page, err := s.ListFollowUps(followUpCaller{AgentID: agentID}, "", "", status, "", after, limit, nil)
	if err != nil {
		return nil, agentFollowUpError(err, nil)
	}
	return page, nil
}

func (s *Server) AgentReadFollowUp(agentID, itemID string) (any, error) {
	f, _, err := s.followUpItem(followUpCaller{AgentID: agentID}, itemID)
	if err != nil {
		return nil, agentFollowUpError(err, nil)
	}
	return f, nil
}

func (s *Server) AgentCreateFollowUp(agentID string, in messaging.AgentFollowUpCreate) (any, bool, error) {
	f, replay, err := s.CreateFollowUp(followUpCaller{AgentID: agentID}, followUpCreateInput{RequestID: in.RequestID,
		OriginAgentID: in.OriginAgentID, Title: in.Title, Description: in.Description, Sources: agentSources(in.Sources)})
	if err != nil {
		return nil, false, agentFollowUpError(err, nil)
	}
	return f, replay, nil
}

func (s *Server) AgentUpdateFollowUp(agentID, itemID string, in messaging.AgentFollowUpUpdate) (any, bool, error) {
	f, replay, err := s.UpdateFollowUp(followUpCaller{AgentID: agentID}, itemID, followUpUpdateInput{RequestID: in.RequestID,
		ExpectedRevision: in.ExpectedRevision, Title: in.Title, Description: in.Description, Status: in.Status, AddSources: agentSources(in.AddSources)})
	if err != nil {
		var cur *state.FollowUp
		if errors.Is(err, state.ErrFollowUpConflict) {
			cur = &f
		}
		return nil, false, agentFollowUpError(err, cur)
	}
	return f, replay, nil
}
