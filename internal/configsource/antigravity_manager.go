package configsource

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
)

type AntigravityTarget struct {
	BackendID   string
	Incarnation string
	Revision    string
}

type antigravityToken struct {
	AntigravityTarget
	binding   Binding
	projectID string
	digest    string
	expires   time.Time
}

type antigravityAttempt struct {
	revision string
	project  config.Project
	cancel   context.CancelFunc
}

// AntigravityDisplay reads one immutable generation and its health together.
// A backend-global view is the fallback until a particular project has resolved.
func (m *Manager) AntigravityDisplay(backendID, projectID, revision string) (Effective, Report, string, bool, int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gen := m.gens[genKey{backendID: backendID, projectID: projectID}]
	if gen != nil && projectID != "" {
		project, err := m.store.ReadProject(projectID)
		if err != nil || !SameAntigravityProjectScope(project, gen.project) {
			gen = nil
		}
	}
	if gen == nil && projectID != "" {
		gen = m.gens[genKey{backendID: backendID}]
	}
	if gen == nil || gen.binding.Revision != revision {
		return Effective{}, Report{}, HealthStale, true, 0
	}
	return gen.effective, gen.report, gen.health, gen.stale, gen.id
}

func SameAntigravityProjectScope(a, b config.Project) bool {
	return a.Archived == b.Archived && a.Cwd == b.Cwd &&
		a.FollowUpToken == b.FollowUpToken && slices.Equal(a.AddDirs, b.AddDirs)
}

// CommitProjectScope orders project writes with reports and watch publication.
func (m *Manager) CommitProjectScope(projectID string, write func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := write(); err != nil {
		return err
	}
	for key, attempt := range m.antigravityReads {
		if key.projectID == projectID {
			attempt.cancel()
			delete(m.antigravityReads, key)
		}
	}
	for key, gen := range m.gens {
		if key.projectID != projectID || gen.binding.Provider != ProviderAntigravity {
			continue
		}
		delete(m.gens, key)
		m.nextID++
		m.publish(Update{BackendID: key.backendID, ProjectID: projectID, Generation: m.nextID, Health: HealthStale, Stale: true, Changed: []string{"setup"}})
	}
	m.watchMu.Lock()
	for key, timer := range m.debounces {
		if key.projectID == projectID && m.gens[key] == nil {
			timer.Stop()
			delete(m.debounces, key)
		}
	}
	m.reconcileWatchesLocked()
	m.watchMu.Unlock()
	return nil
}

func (m *Manager) InspectAntigravity(ctx context.Context, b Binding, project config.Project) (Effective, Report, error) {
	resolver, err := m.resolverFor(ProviderAntigravity)
	if err != nil {
		return Effective{}, Report{}, err
	}
	return resolver.Resolve(ctx, b, project)
}

// IssueAntigravityConsent runs under the caller's catalog claim, after it has
// rechecked both the saved target and current project selection.
func (m *Manager) IssueAntigravityConsent(target AntigravityTarget, binding Binding, projectID string, report Report) (string, time.Time, error) {
	token, expires := rand.Text(), m.now().Add(previewTokenTTL)
	binding.Approved = slices.Clone(report.ApprovedRoots)
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, prior := range m.antigravityTokens {
		if !m.now().Before(prior.expires) {
			delete(m.antigravityTokens, key)
		}
	}
	if len(m.antigravityTokens) >= antigravityEntryLimit {
		return "", time.Time{}, invalidAntigravity("too many pending previews; retry after a preview expires")
	}
	_, digest, _ := report.AntigravitySetup()
	m.antigravityTokens[token] = antigravityToken{target, binding, projectID, digest, expires}
	return token, expires, nil
}

// RecheckAntigravityConsent does not spend a token. The catalog claim held by
// the caller serializes this check and the durable write against other edits.
func (m *Manager) RecheckAntigravityConsent(ctx context.Context, target AntigravityTarget, token string) (Binding, error) {
	m.mu.RLock()
	preview, ok := m.antigravityTokens[token]
	m.mu.RUnlock()
	if !ok || preview.AntigravityTarget != target || !m.now().Before(preview.expires) {
		return Binding{}, fmt.Errorf("%w: the preview no longer applies; preview again", ErrApprovalRequired)
	}
	var project config.Project
	if preview.projectID != "" {
		var err error
		project, err = m.store.ReadProject(preview.projectID)
		if err != nil || project.Archived {
			m.DiscardAntigravityConsent(token)
			return Binding{}, ErrSourceChanged
		}
	}
	_, report, err := m.InspectAntigravity(ctx, preview.binding, project)
	if err != nil {
		return Binding{}, err
	}
	if preview.projectID != "" {
		current, err := m.store.ReadProject(preview.projectID)
		if err != nil || current.Archived || current.Cwd != project.Cwd ||
			current.FollowUpToken != project.FollowUpToken || !slices.Equal(current.AddDirs, project.AddDirs) {
			m.DiscardAntigravityConsent(token)
			return Binding{}, ErrSourceChanged
		}
	}
	_, digest, _ := report.AntigravitySetup()
	if digest == "" || digest != preview.digest {
		m.DiscardAntigravityConsent(token)
		return Binding{}, ErrSourceChanged
	}
	if !m.now().Before(preview.expires) {
		return Binding{}, fmt.Errorf("%w: preview expired; preview again", ErrApprovalRequired)
	}
	return preview.binding, ctx.Err()
}

// AntigravityConsentProject identifies the lifecycle lease needed for Connect.
// The consent itself is checked again under the catalog and project claims.
func (m *Manager) AntigravityConsentProject(token string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.antigravityTokens[token].projectID
}

func (m *Manager) DiscardAntigravityConsent(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.antigravityTokens, token)
}

// CommitAntigravity serializes the manifest write and retirement with refresh
// publication. Failed writes leave the prior owner and consent intact.
func (m *Manager) CommitAntigravity(backendIDs []string, bind bool, write func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := write(); err != nil {
		return err
	}
	health := "unbound"
	if bind {
		health = HealthStale
	}
	for _, backendID := range backendIDs {
		m.forgetBackendLocked(backendID)
		m.nextID++
		if bind {
			if b, err := m.binding(backendID); err == nil {
				m.gens[genKey{backendID: backendID}] = &generation{
					id: m.nextID, backendID: backendID, binding: b, health: health, stale: true,
				}
			}
		}
		m.publish(Update{BackendID: backendID, Generation: m.nextID, Health: health, Stale: bind, Changed: []string{"setup"}})
	}
	return nil
}

func (m *Manager) resolveOwnedAntigravity(ctx context.Context, key genKey, project config.Project, binding Binding, attempt *antigravityAttempt) (Effective, Report, Binding, error) {
	eff, rep, err := m.InspectAntigravity(ctx, binding, project)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.antigravityReads[key] != attempt {
		return Effective{}, Report{}, binding, ErrSourceChanged
	}
	delete(m.antigravityReads, key)
	if ctx.Err() != nil {
		return Effective{}, Report{}, binding, ctx.Err()
	}
	current, currentErr := m.binding(key.backendID)
	if currentErr != nil || current.Revision != attempt.revision {
		return Effective{}, Report{}, binding, ErrSourceChanged
	}
	if key.projectID != "" {
		projectNow, err := m.store.ReadProject(key.projectID)
		if err != nil || !SameAntigravityProjectScope(projectNow, attempt.project) {
			return Effective{}, Report{}, binding, ErrSourceChanged
		}
	}
	if key.operation {
		return eff, rep, binding, err
	}
	project = attempt.project
	prev := m.gens[key]
	m.nextID++
	gen := &generation{
		id: m.nextID, backendID: key.backendID, projectID: key.projectID,
		project: project, binding: binding, health: HealthOK, resolvedAt: m.now(),
		effective: eff, report: rep, watchSet: map[string]bool{},
	}
	for _, root := range binding.Approved {
		gen.watchSet[filepath.Dir(root)] = true
		gen.watchSet[root] = true
	}
	if err != nil {
		gen.health = HealthSourceInvalid
		if errors.Is(err, ErrApprovalRequired) {
			gen.health = HealthApprovalRequired
		}
		gen.stale = true
		if prev != nil && prev.binding.Revision == binding.Revision &&
			SameAntigravityProjectScope(prev.project, project) {
			gen.effective, gen.report, gen.watchSet = prev.effective, prev.report, prev.watchSet
		}
	}
	if gen.report.antigravity != nil && !gen.stale {
		for _, dir := range gen.report.antigravity.watches {
			gen.watchSet[dir] = true
		}
	}
	for dir := range gen.watchSet {
		gen.watchDirs = append(gen.watchDirs, dir)
	}
	m.gens[key] = gen
	m.watchMu.Lock()
	m.reconcileWatchesLocked()
	m.watchMu.Unlock()
	changed := changedFields(prev, gen)
	if prev == nil || prev.health != gen.health || len(changed) != 0 || !sameAntigravityProjection(prev, gen) {
		if len(changed) == 0 {
			changed = []string{"setup"}
		}
		m.publish(Update{BackendID: key.backendID, ProjectID: key.projectID, Generation: gen.id, Health: gen.health, Stale: gen.stale, Changed: changed})
	}
	return eff, rep, binding, err
}

func sameAntigravityProjection(prev, gen *generation) bool {
	a, b := prev.effective.Antigravity, gen.effective.Antigravity
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b && slices.Equal(prev.effective.Assets, gen.effective.Assets) &&
		slices.Equal(prev.report.FilesRead, gen.report.FilesRead) && slices.Equal(prev.report.Skipped, gen.report.Skipped)
}
