package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestAntigravityQuotaProjectionSharedByAPIAndSSE(t *testing.T) {
	s := testServer(t, false)
	const id = "agy-fixture"
	var projected atomic.Pointer[state.SubscriptionQuota]
	s.stateMgr.SetSubscriptionQuotaProvider(func(agentID, _ string) *state.SubscriptionQuota {
		if agentID == id {
			return projected.Load()
		}
		return nil
	})
	if err := s.stateStore.WriteAgent(state.Agent{AgentID: id, Name: "Fixture", Interface: "chat",
		Backend: "antigravity", Model: "flash", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	initial := &state.SubscriptionQuota{Provider: "antigravity", Availability: "partial",
		ScopeID: "fixture-scope", ModelGroup: &state.SubscriptionQuotaModelGroup{ID: "flash", Label: "Flash"},
		Windows: state.SubscriptionQuotaWindows{FiveHour: state.SubscriptionQuotaWindow{RemainingCount: new(int64(0))}},
	}
	projected.Store(initial)
	if _, err := s.stateMgr.Touch(id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	assertProjection := func(want *state.SubscriptionQuota) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.routes().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/sessions/"+id, nil))
		var detail sessionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK ||
			!reflect.DeepEqual(detail.SubscriptionQuota, want) {
			t.Fatalf("session read = %d %s (%v)", rec.Code, rec.Body, err)
		}
		for frame := range frames {
			if frame.event != "state_update" {
				continue
			}
			var event struct {
				AgentID string           `json:"agent_id"`
				Data    state.AgentState `json:"data"`
			}
			if err := json.Unmarshal(frame.data, &event); err != nil {
				t.Fatal(err)
			}
			if event.AgentID == id {
				if !reflect.DeepEqual(event.Data.SubscriptionQuota, want) {
					t.Fatalf("SSE quota differs from HTTP: %s", frame.data)
				}
				return
			}
		}
		t.Fatal("agent projection absent from SSE")
	}
	assertProjection(initial)
	unavailable := &state.SubscriptionQuota{Provider: "antigravity", Availability: "unavailable", ReasonCode: state.QuotaReasonUnqualified}
	projected.Store(unavailable)
	if _, err := s.stateMgr.Touch(id); err != nil {
		t.Fatal(err)
	}
	assertProjection(unavailable)
}
