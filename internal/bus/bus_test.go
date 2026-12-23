package bus

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestPublishDeliversInOrderToSubscribers(t *testing.T) {
	b := New()
	b.now = func() time.Time { return time.UnixMilli(1000).UTC() }
	ch1, unsub1 := b.Subscribe()
	defer unsub1()
	ch2, unsub2 := b.Subscribe()
	defer unsub2()

	id := "a_8f3c12"
	b.Publish("state_update", &id, map[string]string{"state": "idle"})
	b.Publish("state_update", &id, map[string]string{"state": "busy"})

	for i, ch := range []<-chan Event{ch1, ch2} {
		first := <-ch
		second := <-ch
		if first.Seq != 1 || second.Seq != 2 {
			t.Fatalf("subscriber %d seqs = %d,%d want 1,2", i, first.Seq, second.Seq)
		}
		if first.TS != 1000 || second.TS != 1000 {
			t.Fatalf("subscriber %d timestamps = %d,%d want 1000", i, first.TS, second.TS)
		}
	}
}

// Regression (review fix): SubscribeWithSnapshot returns the current snapshot AND
// a live subscription in one lock, so no state_update is dropped in the gap a
// separate Snapshot()+Subscribe() left open.
func TestSubscribeWithSnapshotReturnsSnapshotAndLiveChannel(t *testing.T) {
	b := New()
	b.SetSnapshot(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: "a1", State: "idle"}})

	snap, ch, _, unsub := b.SubscribeWithSnapshot()
	defer unsub()
	if len(snap) != 1 || snap[0].AgentID != "a1" {
		t.Fatalf("snapshot = %+v, want one entry for a1", snap)
	}

	id := "a1"
	b.Publish("state_update", &id, map[string]string{"state": "busy"})
	select {
	case ev := <-ch:
		if ev.Type != "state_update" {
			t.Fatalf("event type = %q, want state_update", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("no event delivered to the SubscribeWithSnapshot channel")
	}
}

func TestStateUpdateEmitsNotificationOnTransition(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	update := state.AgentStateUpdate{AgentState: state.AgentState{
		AgentID: "a_1", Name: "Atlas", Role: "implementer", Project: "my-app", State: "idle", Running: true,
	}}
	b.PublishStateUpdate(update)
	<-ch

	update.State = "done"
	update.Detail = "complete"
	b.PublishStateUpdate(update)
	<-ch // state_update
	ev := <-ch
	if ev.Type != "notification" {
		t.Fatalf("event type = %q, want notification", ev.Type)
	}
	payload := ev.Data.(map[string]any)
	if payload["notification_type"] != "done" || payload["title"] != "Atlas finished" {
		t.Fatalf("notification payload = %+v", payload)
	}

	update.State = "busy"
	b.PublishStateUpdate(update)
	<-ch
	update.State = "done"
	update.Running = false
	b.PublishStateUpdate(update)
	<-ch
	select {
	case got := <-ch:
		t.Fatalf("stop published an extra event: %+v", got)
	default:
	}
}

// ARCH-POST027-2 (FS-03.R128, TS-03.R97): a waiting_input caused by a held
// permission or question raises only its gate notification, so the permission
// mute covers it; a genuine reply wait still raises waiting_input.
func TestGateWaitRaisesOnlyItsOwnNotification(t *testing.T) {
	for _, tc := range []struct {
		name, trace, want string
	}{
		{"question", "QuestionRequest", ""},
		{"permission", "PermissionRequest: Bash", ""},
		{"reply wait", "Stop", "waiting_input"},
		{"no trace", "", "waiting_input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New()
			ch, unsub := b.Subscribe()
			defer unsub()
			update := state.AgentStateUpdate{AgentState: state.AgentState{AgentID: "a_1", Name: "Atlas", State: "busy"}}
			b.PublishStateUpdate(update)
			<-ch
			update.State = "waiting_input"
			update.LastTrace = tc.trace
			b.PublishStateUpdate(update)
			<-ch // state_update
			got := ""
			select {
			case ev := <-ch:
				got, _ = ev.Data.(map[string]any)["notification_type"].(string)
			default:
			}
			if got != tc.want {
				t.Fatalf("notification = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPermissionRuntimeEventEmitsNotification(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	data, _ := json.Marshal(runtime.PermissionRequestData{Reason: "edit file"})
	b.PublishRuntimeEvent(runtime.Event{AgentID: "a_1", Type: runtime.EvPermissionRequest, Data: data})
	<-ch // new_message
	ev := <-ch
	if ev.Type != "notification" {
		t.Fatalf("event type = %q, want notification", ev.Type)
	}
	payload := ev.Data.(map[string]any)
	if payload["notification_type"] != "permission_required" {
		t.Fatalf("notification payload = %+v", payload)
	}
}

func TestAutoApprovedPermissionRaisesNoNotification(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	data, _ := json.Marshal(runtime.PermissionRequestData{Name: "Bash", AutoApproved: true})
	b.PublishRuntimeEvent(runtime.Event{AgentID: "a_1", Type: runtime.EvPermissionRequest, Data: data})
	<-ch // new_message
	select {
	case ev := <-ch:
		t.Fatalf("auto-approved request published %q", ev.Type)
	default:
	}
}

func TestPublishBudgetExceededNamesAgent(t *testing.T) {
	b := New()
	// Seed the snapshot so the notification can name the agent + address.
	b.SetSnapshot(state.AgentStateUpdate{AgentState: state.AgentState{
		AgentID: "a_1", Name: "Atlas", Role: "implementer", Project: "my-app", State: "busy",
	}})
	ch, unsub := b.Subscribe()
	defer unsub()
	b.PublishBudgetExceeded("a_1", "t_000000000003", 15)
	ev := <-ch
	if ev.Type != "notification" {
		t.Fatalf("event type = %q, want notification", ev.Type)
	}
	payload := ev.Data.(map[string]any)
	if payload["notification_type"] != "budget_exceeded" {
		t.Fatalf("notification_type = %v, want budget_exceeded", payload["notification_type"])
	}
	if payload["agent_name"] != "Atlas" || payload["address"] != "implementer@my-app" {
		t.Fatalf("payload missing agent name/address: %+v", payload)
	}
	if payload["title"] != "Atlas hit its message budget" {
		t.Fatalf("title = %v, want named title", payload["title"])
	}
}

func TestPublishBudgetExceededFallsBackToAgentID(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	b.PublishBudgetExceeded("a_unknown", "t_000000000001", 15)
	ev := <-ch
	payload := ev.Data.(map[string]any)
	if payload["agent_name"] != "a_unknown" {
		t.Fatalf("agent_name = %v, want fallback to agent_id", payload["agent_name"])
	}
}

func TestPipelineNotificationsUseDisplayNameAndFinalOutcome(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	b.PublishPipelineNotification("pr_opaque", "Release verification", "", "completed", "", "failure")
	ev := <-ch
	payload := ev.Data.(map[string]any)
	if payload["title"] != "Release verification completed" || payload["body"] != "failure" {
		t.Fatalf("pipeline completion payload = %+v", payload)
	}
	detail := payload["detail"].(map[string]any)
	if detail["run_id"] != "pr_opaque" || detail["outcome"] != "failure" {
		t.Fatalf("pipeline completion detail = %+v", detail)
	}
}

func TestPublishDropsOldestForSlowSubscriber(t *testing.T) {
	b := New()
	ch, unsub := b.Subscribe()
	defer unsub()
	id := "a_8f3c12"

	for i := 0; i < BufferSize+5; i++ {
		b.Publish("new_message", &id, i)
	}

	got := []uint64{}
	for i := 0; i < BufferSize; i++ {
		got = append(got, (<-ch).Seq)
	}
	if got[0] != 6 {
		t.Fatalf("first retained seq = %d, want 6 after dropping oldest 5", got[0])
	}
	if got[len(got)-1] != BufferSize+5 {
		t.Fatalf("last retained seq = %d, want %d", got[len(got)-1], BufferSize+5)
	}
}

func TestStateUpdateMaintainsSnapshot(t *testing.T) {
	b := New()
	b.PublishStateUpdate(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: "a_1", State: "idle"}})
	b.PublishStateUpdate(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: "a_2", State: "busy"}})
	if got := len(b.Snapshot()); got != 2 {
		t.Fatalf("snapshot len = %d, want 2", got)
	}
	b.PublishStateUpdate(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: "a_1"}, Removed: true})
	snap := b.Snapshot()
	if len(snap) != 1 || snap[0].AgentID != "a_2" {
		t.Fatalf("snapshot after removal = %+v, want only a_2", snap)
	}
}
