package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestAntigravityQuotaProjectionRequiresCurrentExactBinding(t *testing.T) {
	c := NewChatRuntime(nil)
	const agentID = "agy-fixture"
	as := &agentState{agentID: agentID, backendID: "agy", generation: "g1"}
	c.agents[agentID] = as
	c.bindQuotaScope(agentID, "agy", antigravityBackendType, quotaRoutingUnsupported)
	const scope = "private-account-and-route"
	binding := antigravityQuotaBinding{Generation: "g1", Revision: 1, Scope: scope, Model: "flash-native", Group: "flash"}
	observation := antigravityQuotaObservation{Binding: binding, At: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		Groups: []antigravityQuotaGroup{
			{ID: "flash", Label: "Gemini Flash", Models: []string{"flash-native", "flash-sibling"},
				FiveHour: antigravityQuotaWindow{Remaining: new(int64(0))},
				Weekly:   antigravityQuotaWindow{Remaining: new(int64(6)), Limit: new(int64(10))}},
			{ID: "pro", Label: "Gemini Pro", Models: []string{"pro-native"}},
		}}
	assertUnavailable := func(t *testing.T) {
		t.Helper()
		got := c.SubscriptionQuota(agentID)
		if got.Provider != "antigravity" || got.Availability != "unavailable" || got.ScopeID != "" || got.ModelGroup != nil {
			t.Fatalf("unproven selection projected: %+v", got)
		}
	}
	assertUnavailable(t)
	c.antigravityQuota = func(*agentState) (antigravityQuotaBinding, antigravityQuotaObservation) {
		return binding, observation
	}
	got := c.SubscriptionQuota(agentID)
	if got.Availability != "complete" || got.ScopeID == "" || got.ModelGroup.ID != "flash" ||
		got.Windows.FiveHour.UsedPercent != nil || *got.Windows.FiveHour.RemainingCount != 0 ||
		*got.Windows.Weekly.UsedPercent != 40 {
		t.Fatalf("bad normalization: %+v", got)
	}
	wire, err := json.Marshal(got)
	if err != nil || strings.Contains(string(wire), scope) || strings.Contains(string(wire), "flash-native") {
		t.Fatalf("unsafe API projection: %s (%v)", wire, err)
	}
	initial := binding
	observation.Failure = state.QuotaReasonReadTimeout
	if stale := c.SubscriptionQuota(agentID); stale.ReasonCode != state.QuotaReasonReadTimeout || stale.ScopeID != got.ScopeID || stale.CheckedAt != got.CheckedAt {
		t.Fatalf("same binding lost its stale observation: %+v", stale)
	}
	for name, replacement := range map[string]antigravityQuotaBinding{
		"rebind":        {Generation: "g1", Revision: 1, Scope: "new-route", Model: "flash-native", Group: "flash"},
		"model":         {Generation: "g1", Revision: 1, Scope: scope, Model: "pro-native", Group: "pro"},
		"reselected":    {Generation: "g1", Revision: 2, Scope: scope, Model: "flash-native", Group: "flash"},
		"new process":   {Generation: "g2", Revision: 1, Scope: scope, Model: "flash-native", Group: "flash"},
		"unknown route": {Generation: "g1", Revision: 1, Model: "flash-native", Group: "flash"},
	} {
		t.Run(name, func(t *testing.T) {
			binding = replacement
			assertUnavailable(t)
		})
	}
	binding = initial
	binding.Model = "flash-sibling"
	observation.Binding = binding
	if sibling := c.SubscriptionQuota(agentID); sibling.ScopeID != got.ScopeID || sibling.ModelGroup.ID != got.ModelGroup.ID {
		t.Fatalf("same group did not share a scope: %+v", sibling)
	}
	binding.Scope = "another-account"
	observation.Binding = binding
	if other := c.SubscriptionQuota(agentID); other.ScopeID == "" || other.ScopeID == got.ScopeID {
		t.Fatalf("distinct route merged: %+v", other)
	}
	binding.Model = "Flash-sibling"
	observation.Binding = binding
	assertUnavailable(t)
	binding.Model = "flash-sibling"
	observation.Binding = binding
	observation.Groups[1].Models = append(observation.Groups[1].Models, binding.Model)
	assertUnavailable(t)
	observation.Groups[1].Models = []string{"pro-native"}
	observation.Groups[1].ID = "flash"
	assertUnavailable(t)
	c.antigravityQuota = func(*agentState) (antigravityQuotaBinding, antigravityQuotaObservation) {
		t.Fatal("stopped projection called live source")
		return antigravityQuotaBinding{}, antigravityQuotaObservation{}
	}
	delete(c.agents, agentID)
	assertUnavailable(t)
}

func TestAntigravityQuotaAdvertisementDoesNotQualifyReadOrRecovery(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "quota.log")
	c, spec, _ := newAntigravityTest(t, "HOME="+dir, "FAKEACP_CAPS=1",
		"FAKEACP_QUOTA="+filepath.Join(dir, "usage.json"), "FAKEACP_QUOTA_LOG="+log,
		`FAKEACP_FAILURE_RESULT={"id":"fixture-limit","revision":1,"category":"limit","severity":"error","title":"Quota exhausted","actions":[]}`)
	var settledQuota *QuotaEvidence
	c.SetQuotaSettlement(func(_, _, _ string, quota *QuotaEvidence, _ bool) error {
		settledQuota = quota
		return nil
	})
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
	ch, unsubscribe, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if err := c.SendPrompt(ctx, h.AgentID, "fixture only"); err != nil {
		t.Fatal(err)
	}
	end := waitForEvent(t, ch, EvTurnEnd)
	if settledQuota != nil || strings.Contains(string(end.Data), `"quota"`) {
		t.Fatalf("unqualified AIR failure armed recovery: %s, %+v", end.Data, settledQuota)
	}
	if got := c.SubscriptionQuota(h.AgentID); got == nil || got.ReasonCode != state.QuotaReasonUnqualified {
		t.Fatalf("advertisement qualified the live display: %+v", got)
	}
	if err := c.Stop(ctx, h.AgentID); err != nil {
		t.Fatal(err)
	}
	if got := c.SubscriptionQuota(h.AgentID); got == nil || got.Availability != "unavailable" {
		t.Fatalf("stopped display: %+v", got)
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the unqualified adapter was asked for quota: %v", err)
	}
}
