package configsource

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
)

type heldAntigravityResolve struct {
	*AntigravityResolver
	mu      sync.Mutex
	hold    bool
	entered chan struct{}
	resume  chan struct{}
	fail    error
}

func TestAntigravityFrozenStartKeepsProjectRefreshAndWatches(t *testing.T) {
	t.Setenv("CHUCK_HOME", t.TempDir())
	store, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	resolver, binding, home := agyTree(t, func(context.Context, string) string { return "trusted-fixture" })
	old := filepath.Join(home, "old-workspace")
	binding.Revision = "bound"
	binding.Approved = resolver.roots
	if err := store.WriteConfigSources(config.ConfigSources{Version: 1, Sources: map[string]Binding{"agy": binding}}); err != nil {
		t.Fatal(err)
	}
	agyWrite(t, filepath.Join(old, ".agents", "hooks.json"), "{}")
	current := config.Project{Cwd: resolver.home + "/other-workspace", FollowUpToken: "existing-project"}
	agyWrite(t, filepath.Join(current.Cwd, ".agents", "settings.json"), "{}")
	saved := config.Project{Cwd: old, FollowUpToken: current.FollowUpToken}
	if err := store.WriteProject("p", saved); err != nil {
		t.Fatal(err)
	}
	var events []Update
	m := NewManager(store, map[string]Resolver{ProviderAntigravity: resolver}, func(update Update) { events = append(events, update) })
	key := genKey{backendID: "agy", projectID: "p"}
	ctx := context.Background()
	if _, _, _, err := m.ResolveFresh(ctx, "agy", "p", saved); err != nil {
		t.Fatal(err)
	}
	if !m.gens[key].watchSet[old] {
		t.Fatal("fixture never installed prior workspace watch")
	}
	if err := m.CommitProjectScope("p", func() error { return store.WriteProject("p", current) }); err != nil {
		t.Fatal(err)
	}
	if m.gens[key] != nil || len(events) != 2 || !events[1].Stale || events[1].ProjectID != "p" {
		t.Fatalf("project scope change failed to retire and publish the old view: %+v", events)
	}
	if _, _, _, err := m.ResolveFresh(ctx, "agy", "p", current); err != nil {
		t.Fatal(err)
	}
	eventsBefore := len(events)
	_, frozenReport, _, err := m.ResolveAntigravityStart(ctx, "agy", "p", saved, binding.Revision)
	gen := m.gens[key]
	if err != nil || len(frozenReport.FilesRead) == 0 || gen == nil || !gen.watchSet[current.Cwd] || gen.watchSet[old] || len(events) != eventsBefore {
		t.Fatalf("frozen operation changed the current report owner: %v, events %+v", err, events)
	}
}

func (h *heldAntigravityResolve) Resolve(ctx context.Context, b Binding, p config.Project) (Effective, Report, error) {
	h.mu.Lock()
	hold := h.hold
	h.hold = false
	h.mu.Unlock()
	if hold {
		eff, report, err := h.AntigravityResolver.Resolve(ctx, b, p)
		close(h.entered)
		<-h.resume
		if h.fail != nil {
			return Effective{}, Report{}, h.fail
		}
		return eff, report, err
	}
	return h.AntigravityResolver.Resolve(ctx, b, p)
}

// TS-07.R23: both success and failure are effects of a specific refresh
// owner. Source mutation can complete even while the old worker is held.
func TestAntigravityRefreshEffectsFollowOwner(t *testing.T) {
	for _, operation := range []string{"unlink", "rebind", "newer refresh", "watch refresh", "failed write"} {
		for _, late := range []string{"success", "failure"} {
			t.Run(operation+"/"+late, func(t *testing.T) {
				t.Setenv("CHUCK_HOME", t.TempDir())
				store, err := config.New()
				if err != nil {
					t.Fatal(err)
				}
				resolver, binding, _ := agyTree(t, nil)
				binding.Approval, binding.Revision = "approval-1", "revision-1"
				binding.Approved = resolver.roots
				document := config.ConfigSources{Version: 1, Sources: map[string]Binding{"agy": binding}}
				if err := store.WriteConfigSources(document); err != nil {
					t.Fatal(err)
				}
				held := &heldAntigravityResolve{
					AntigravityResolver: resolver, entered: make(chan struct{}), resume: make(chan struct{}),
				}
				if late == "failure" {
					held.fail = ErrInvalidSource
				}
				var events []Update
				manager := NewManager(store, map[string]Resolver{ProviderAntigravity: held}, func(update Update) { events = append(events, update) })
				manager.HydrateBindings(context.Background(), nil)
				held.hold = true
				done := make(chan error, 1)
				go func() {
					if operation == "watch refresh" {
						manager.Sweep(context.Background())
						done <- ErrSourceChanged
					} else {
						_, _, _, err := manager.ResolveFresh(context.Background(), "agy", "", config.Project{})
						done <- err
					}
				}()
				select {
				case <-held.entered:
				case <-time.After(4 * time.Second):
					t.Fatal("refresh did not enter fixture")
				}
				switch operation {
				case "unlink", "watch refresh":
					delete(document.Sources, "agy")
					err = manager.CommitAntigravity([]string{"agy"}, false, func() error { return store.WriteConfigSources(document) })
				case "rebind":
					binding.Approval, binding.Revision = "approval-2", "revision-2"
					document.Sources["agy"] = binding
					err = manager.CommitAntigravity([]string{"agy"}, true, func() error { return store.WriteConfigSources(document) })
					manager.ResolveAntigravityRevision(context.Background(), "agy", binding.Revision)
				case "newer refresh":
					_, _, _, err = manager.ResolveFresh(context.Background(), "agy", "", config.Project{})
				case "failed write":
					err = manager.CommitAntigravity([]string{"agy"}, false, func() error { return errors.New("fixture write failure") })
					if err == nil {
						t.Fatal("failed write reported success")
					}
					err = nil
				}
				if err != nil {
					t.Fatal(err)
				}
				health, _, id, _ := manager.Status("agy", "")
				count := len(events)
				close(held.resume)
				got := <-done
				if operation == "failed write" {
					if !errors.Is(got, held.fail) {
						t.Fatalf("failed manifest write invalidated refresh: %v", got)
					}
					return
				}
				after, _, afterID, _ := manager.Status("agy", "")
				if !errors.Is(got, ErrSourceChanged) || health != after || afterID != id || len(events) != count {
					t.Fatalf("retired job published: %v %s/%d -> %s/%d, %v", got, health, id, after, afterID, events)
				}
			})
		}
	}
}

func TestAntigravityFirstFailureHydratesStaleThenRepairs(t *testing.T) {
	t.Setenv("CHUCK_HOME", t.TempDir())
	store, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	resolver, binding, _ := agyTree(t, nil)
	binding.Approval, binding.Revision = "approval-1", "revision-1"
	binding.Approved = resolver.roots
	document := config.ConfigSources{Version: 1, Sources: map[string]Binding{"agy": binding}}
	if err := store.WriteConfigSources(document); err != nil {
		t.Fatal(err)
	}
	path := binding.Root + "/settings.json"
	agyWrite(t, path, "malformed")
	manager := NewManager(store, map[string]Resolver{ProviderAntigravity: resolver}, nil)
	manager.HydrateBindings(context.Background(), nil)
	if eff, _, health, stale, ok := manager.Cached("agy", ""); !ok || !stale || health != HealthSourceInvalid || eff.Antigravity != nil {
		t.Fatalf("first failure has no stale owner: %+v %s/%t/%t", eff, health, stale, ok)
	}
	agyWrite(t, path, `{}`)
	manager.Sweep(context.Background())
	if eff, _, health, stale, ok := manager.Cached("agy", ""); !ok || stale || health != HealthOK || eff.Antigravity == nil {
		t.Fatalf("owner did not repair after sweep: %+v %s/%t/%t", eff, health, stale, ok)
	}
}

func TestAntigravityConsentExpiryAndWrongTarget(t *testing.T) {
	t.Setenv("CHUCK_HOME", t.TempDir())
	store, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	resolver, binding, _ := agyTree(t, nil)
	manager := NewManager(store, map[string]Resolver{ProviderAntigravity: resolver}, nil)
	now := time.Unix(12345, 0)
	manager.now = func() time.Time { return now }
	_, report, err := manager.InspectAntigravity(context.Background(), binding, config.Project{})
	if err != nil {
		t.Fatal(err)
	}
	target := AntigravityTarget{BackendID: "agy", Incarnation: "item-1"}
	token, expires, err := manager.IssueAntigravityConsent(target, binding, "", report)
	if err != nil {
		t.Fatal(err)
	}
	wrong := AntigravityTarget{BackendID: "agy", Incarnation: "item-2"}
	if _, err := manager.RecheckAntigravityConsent(context.Background(), wrong, token); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("replacement accepted preview: %v", err)
	}
	if _, err := manager.RecheckAntigravityConsent(context.Background(), target, token); err != nil {
		t.Fatalf("wrong target spent consent: %v", err)
	}
	now = expires
	if _, err := manager.RecheckAntigravityConsent(context.Background(), target, token); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("expired consent accepted: %v", err)
	}
}
