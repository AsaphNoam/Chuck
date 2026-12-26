package state

import (
	"sync"
	"testing"
)

func TestRevisitReservesDistinctNewAgentIDs(t *testing.T) {
	store, _ := newTestStore(t)
	c, err := store.EnsureFollowUpCollection("alpha", "alpha-token", "Alpha")
	if err != nil {
		t.Fatal(err)
	}
	inputs := make([]FollowUpRevisit, 2)
	revisions := make([]map[string]int64, len(inputs))
	for i, id := range []string{"first", "second"} {
		f, _, err := store.CreateFollowUp(FollowUpRequest{
			CollectionID: c.CollectionID, Caller: "operator", Op: "create", RequestID: id,
		}, FollowUp{Title: id}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		inputs[i] = FollowUpRevisit{CollectionID: c.CollectionID, RequestID: id, TargetKind: "new", ItemIDs: []string{f.ItemID}}
		revisions[i] = map[string]int64{f.ItemID: f.Revision}
	}
	oldRandRead := randRead
	defer func() { randRead = oldRandRead }()
	var mu sync.Mutex
	draws := [][]byte{{1, 2, 3}, {1, 2, 3}, {4, 5, 6}, {1, 2, 3}, {4, 5, 6}, {7, 8, 9}}
	calls := 0
	randRead = func(b []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if calls >= len(draws) {
			return oldRandRead(b)
		}
		n := copy(b, draws[calls])
		calls++
		return n, nil
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	saved := make([]FollowUpRevisit, len(inputs))
	for i := range inputs {
		wg.Go(func() {
			<-start
			var err error
			saved[i], err = store.AdmitFollowUpRevisit(inputs[i], revisions[i])
			if err != nil {
				t.Errorf("admit %s: %v", inputs[i].RequestID, err)
			}
		})
	}
	close(start)
	wg.Wait()
	targets := map[string]bool{}
	for i, input := range inputs {
		replay, err := store.AdmitFollowUpRevisit(input, revisions[i])
		if err != nil || replay.State != RevisitPrepared || replay.TargetAgentID != saved[i].TargetAgentID {
			t.Fatalf("replay %s = %+v (%v), admitted %+v", input.RequestID, replay, err, saved[i])
		}
		targets[replay.TargetAgentID] = true
	}
	if !targets["a_010203"] || !targets["a_040506"] || calls != 3 {
		t.Fatalf("reserved targets = %v after %d draws, expected two distinct reservations and no replay draw", targets, calls)
	}
	if id, err := store.NewAgentID(); err != nil || id != "a_070809" {
		t.Fatalf("shared allocator = %q (%v), want third identity", id, err)
	}
}
