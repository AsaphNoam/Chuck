package rooms

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-14.R6/R10. The room-turn service can seal a staged contribution using
// SQLite and observed execution facts alone. A missing canonical source
// fences the contribution even when its event type would normally be filtered.
func TestRoomTurnServiceSettlesOnlyCommittedSource(t *testing.T) {
	for _, tc := range []struct {
		name        string
		source      runtime.CommitOutcome
		wantState   string
		wantEntries int
	}{
		{"committed", runtime.CommitCommitted, state.ThinkTankAttemptFinalized, 1},
		{"uncommitted", runtime.CommitUncertain, state.ThinkTankAttemptFailed, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			turns := newRoomTurnService(store, slog.New(slog.DiscardHandler), nil,
				func(state.ThinkTankActivity) { t.Error("private prose was published") },
				func(state.ThinkTankDetail) { t.Error("settlement installed an unexpected recovery hold") })
			room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
				CommandID: "room-turn-service", Goal: "Choose", OriginProject: "alpha",
				Members: []state.ThinkTankMember{
					{AgentID: "a_one", AgentName: "One", Project: "alpha", Cap: 2},
					{AgentID: "a_two", AgentName: "Two", Project: "alpha", Cap: 2},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			attempt, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{
				RoomID: room.Room.RoomID, Revision: room.Room.Revision, AgentID: "a_one",
				Turn: state.ThinkTankTurnDiscussion, Generation: "g1", TurnID: "t1",
			})
			if err != nil {
				t.Fatal(err)
			}
			turns.beginThinkTankCapture("a_one", attempt, "One", "alpha")
			const contribution = "Use a durable queue."
			if _, err := store.StageThinkTankTurn("a_one", attempt.Token, state.ThinkTankReply,
				contribution, "ttr_"+strings.TrimPrefix(attempt.AttemptID, "tta_")+"_0"); err != nil {
				t.Fatal(err)
			}
			source := roomEvent(t, "a_one", "g1", "t1", 1, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "private draft"})
			turns.CaptureEvent(runtime.Observation{Event: source, Outcome: tc.source})
			end := roomEvent(t, "a_one", "g1", "t1", 2, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"})
			finish, ok := turns.Settle(end)
			if !ok || finish.Attempt.AttemptID != attempt.AttemptID || finish.Attempt.State != tc.wantState {
				t.Fatalf("settlement = %+v, committed = %v", finish.Attempt, ok)
			}
			entries, err := store.ListThinkTankEntries(room.Room.RoomID, 0, 10)
			if err != nil || len(entries) != tc.wantEntries || (len(entries) == 1 && entries[0].Body != contribution) {
				t.Fatalf("retained entries = %+v, err = %v", entries, err)
			}
		})
	}
}

func roomEvent(t *testing.T, agentID, generation, turnID string, seq int64, typ string, data any) runtime.Event {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return runtime.Event{AgentID: agentID, Generation: generation, TurnID: turnID, Seq: seq, Type: typ, Data: raw, Ts: "2026-10-06T09:00:00Z"}
}

func TestCaptureBoundsToolCorrelation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fill     int
		overflow string
	}{
		{"ID bytes", 1, strings.Repeat("x", 4097)},
		{"ID count", 256, "one-too-many"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := thinkTankCapture{internal: make(map[string]bool)}
			for i := 0; i < tc.fill; i++ {
				id := fmt.Sprintf("%04d", i) + strings.Repeat("x", 4092)
				if !capture.rememberChuckTool(id) {
					t.Fatalf("refused bounded ID %d", i)
				}
			}
			if len(capture.internal) != tc.fill {
				t.Fatalf("retained %d IDs, want %d", len(capture.internal), tc.fill)
			}
			if capture.rememberChuckTool(tc.overflow) || capture.internal != nil {
				t.Fatal("overflow did not retire the correlation map")
			}
		})
	}
}
