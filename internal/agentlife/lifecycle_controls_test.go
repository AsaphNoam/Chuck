package agentlife

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

func TestPeerStopInheritsEditClaimAndCheckout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := New(Dependencies{})
		id := "agent"
		checkout := t.TempDir()
		if !owner.ClaimLifecycle(id) {
			t.Fatal("could not claim Edit")
		}
		if ae := owner.HoldStartCheckout(id, checkout); ae != nil {
			t.Fatal(ae)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		approved := PeerExecution{Generation: "source", Revision: 7}
		edit := &EditControl{source: approved, sourceKnown: true, cancel: cancel, done: make(chan struct{})}
		owner.editControls[id] = edit

		transferred := make(chan bool, 1)
		go func() {
			ok, _ := owner.ClaimPeerStop(id, "approved-stop", approved)
			transferred <- ok
		}()
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("peer Stop did not interrupt the preparing Edit")
		}
		select {
		case <-transferred:
			t.Fatal("peer Stop returned before Edit finished")
		default:
		}
		owner.FinishEdit(id, edit)
		if !<-transferred {
			t.Fatal("peer Stop failed to inherit the claim")
		}
		if owner.ClaimLifecycle(id) {
			t.Fatal("a third transition acquired the claim during handoff")
		}
		if _, ae := owner.BeginCheckoutRemoval(checkout); ae == nil || ae.Code != runtime.CodeConflict {
			t.Fatalf("checkout removal during handoff = %v, want conflict", ae)
		}
		owner.ReleaseLifecycle(id)
		release, ae := owner.BeginCheckoutRemoval(checkout)
		if ae != nil {
			t.Fatalf("checkout remained held after Stop: %v", ae)
		}
		release()
	})
}

func TestCheckoutRemovalExcludesStartThroughAlias(t *testing.T) {
	owner := New(Dependencies{})
	checkout := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Fatal(err)
	}
	release, ae := owner.BeginCheckoutRemoval(alias)
	if ae != nil {
		t.Fatal(ae)
	}
	if !owner.ClaimLifecycle("agent") {
		t.Fatal("could not claim start")
	}
	defer owner.ReleaseLifecycle("agent")
	if ae := owner.HoldStartCheckout("agent", checkout); ae == nil || ae.Code != runtime.CodeConflict {
		t.Fatalf("start under aliased removal = %v, want conflict", ae)
	}
	release()
	if ae := owner.HoldStartCheckout("agent", checkout); ae != nil {
		t.Fatalf("start after removal release = %v", ae)
	}
	if _, ae := owner.BeginCheckoutRemoval(alias); ae == nil || ae.Code != runtime.CodeConflict {
		t.Fatalf("alias removal under start = %v, want conflict", ae)
	}
}

func TestFollowUpEffectsHoldLifecycleExclusion(t *testing.T) {
	owner := New(Dependencies{})
	id := "agent"
	check := func(busy bool) {
		t.Helper()
		if busy {
			t.Fatal("unclaimed origin was reported busy")
		}
		if owner.lifecycleMu.TryLock() {
			owner.lifecycleMu.Unlock()
			t.Fatal("Follow-up effect ran outside lifecycle exclusion")
		}
	}
	if err := owner.AdmitFollowUpSidecar(id, func(busy bool) error {
		check(busy)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !owner.PublishFollowUpResult(id, func(busy bool) bool {
		check(busy)
		return true
	}) {
		t.Fatal("publication outcome was not returned")
	}
}

func TestQuiesceClosesAdmissionBeforeDraining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := New(Dependencies{})
		if !owner.ClaimLifecycle("occupied") {
			t.Fatal("initial claim refused")
		}
		drained := make(chan bool, 1)
		go func() { drained <- owner.Quiesce(t.Context()) }()
		synctest.Wait()
		select {
		case <-drained:
			t.Fatal("shutdown drained while a claim was held")
		default:
		}
		if owner.ClaimLifecycle("new") || owner.waitLifecycle("new") {
			t.Fatal("shutdown admitted a new lifecycle claim")
		}
		owner.ReleaseLifecycle("occupied")
		if !<-drained {
			t.Fatal("shutdown did not drain after release")
		}
	})
}
