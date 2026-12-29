package quota

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R80 and TS-10.R39: terminal settlement holds the policy through the
// owner commit and room update, without a Server. A failed policy read releases
// the lock and leaves the running attempt alone.
func TestQuotaTurnSettlementHoldsPolicyThroughRoomCommit(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.WriteAgent(state.Agent{AgentID: "a_one", Name: "One", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "quota-turn", Goal: "Choose", OriginProject: "alpha",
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
	attemptState := func() string {
		t.Helper()
		var got string
		if err := store.DB().QueryRow(`SELECT state FROM think_tank_attempts WHERE attempt_id=?`, attempt.AttemptID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	locked := false
	policyErr := errors.New("policy unavailable")
	var steps []string
	step := func(name, wantAttempt string) {
		t.Helper()
		if !locked {
			t.Errorf("%s ran outside the policy lock", name)
		}
		if got := attemptState(); got != wantAttempt {
			t.Errorf("%s saw attempt %s, want %s", name, got, wantAttempt)
		}
		steps = append(steps, name)
	}
	known := state.AntigravityQuotaSelection(state.AntigravityQuotaKnownReset + ":" + strings.Repeat("a", 64))
	turns := quotaTurnSettlement{
		store: store,
		lockPolicy: func() (bool, error, func()) {
			locked = true
			return true, policyErr, func() { locked = false }
		},
		currentSelection: func(string, string, string) state.AntigravityQuotaSelection {
			step("selection", state.ThinkTankAttemptRunning)
			return known
		},
		retireCapture: func(agentID, generation, turnID string) {
			if agentID != "a_one" || generation != "g1" || turnID != "t1" {
				t.Errorf("retired capture %s/%s/%s", agentID, generation, turnID)
			}
			step("retire", state.ThinkTankAttemptFailed)
		},
		publishRoom: func(d state.ThinkTankDetail) {
			if d.Room.RoomID != room.Room.RoomID {
				t.Errorf("published room %s", d.Room.RoomID)
			}
			step("publish", state.ThinkTankAttemptFailed)
		},
	}
	reset := time.Now().UTC().Add(time.Hour)
	settle := func() error {
		return turns.settleTurn("a_one", "g1", "t1", &runtime.QuotaEvidence{
			FailureID: "failure", ResetAt: &reset, ResetSource: "structured", AntigravitySelection: known,
		}, false)
	}
	if err := settle(); !errors.Is(err, policyErr) || locked || len(steps) != 0 || attemptState() != state.ThinkTankAttemptRunning {
		t.Fatalf("failed policy read: err=%v locked=%t steps=%v", err, locked, steps)
	}
	policyErr = nil
	if err := settle(); err != nil || locked || !reflect.DeepEqual(steps, []string{"selection", "retire", "publish"}) {
		t.Fatalf("settle room quota: err=%v locked=%t steps=%v", err, locked, steps)
	}
	q, err := store.GetQuota("a_one")
	if err != nil || q.State != state.QuotaScheduled || q.Owner.AttemptID != attempt.AttemptID || q.AntigravitySelection != known {
		t.Fatalf("room quota = %+v, err=%v", q, err)
	}
}
