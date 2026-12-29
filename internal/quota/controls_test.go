package quota

import (
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestQuotaManualCaptureRejectsNewMemberAndReleasesClaims(t *testing.T) {
	var owner Owner
	calls := 0
	capture := func() ([]state.QuotaControlSnapshot, error) {
		calls++
		first := state.QuotaControlSnapshot{AgentID: "original"}
		if calls == 1 {
			return []state.QuotaControlSnapshot{first}, nil
		}
		return []state.QuotaControlSnapshot{first, {AgentID: "new-member"}}, nil
	}
	snapshots, release, ae := owner.BeginManualControl("task", "owner", capture)
	if ae == nil || ae.Code != runtime.CodeConflict || snapshots != nil || release != nil {
		t.Fatal("a newly captured member entered an action without a reservation")
	}
	_, release, ae = owner.BeginManualControl("task", "owner", capture)
	if ae != nil {
		t.Fatalf("the refused action retained its reservations: %v", ae)
	}
	defer release()
	if releaseAgent, ok := owner.ClaimAgentActions([]string{"new-member"}); ok {
		releaseAgent()
		t.Fatal("the successful owner capture did not reserve the new member")
	}
}
