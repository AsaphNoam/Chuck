package state

import "testing"

// A real list read must return the exact evidence used by cards and Revisit,
// including retained origins and pages beyond the first window.
func TestFollowUpListRetainsEvidenceAcrossPages(t *testing.T) {
	st, _, collection := followUpFixture(t)
	first := capture(t, st, collection, "first-page", false)
	second := capture(t, st, collection, "second-page", false)
	page, err := st.ListFollowUps(FollowUpFilter{CollectionID: collection.CollectionID, Limit: 1})
	if err != nil || len(page) != 1 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	if len(page[0].Sources) != 1 || page[0].Sources[0].Excerpt != "retry policy" || page[0].Sources[0].SeqFrom != 4 {
		t.Fatalf("lost saved evidence: %+v", page[0].Sources)
	}
	next, err := st.ListFollowUps(FollowUpFilter{CollectionID: collection.CollectionID, Limit: 1, AfterItemID: page[0].ItemID})
	if err != nil || len(next) != 1 || next[0].ItemID == page[0].ItemID || len(next[0].Sources) != 1 {
		t.Fatalf("next page: %+v %v (created %s, %s)", next, err, first.ItemID, second.ItemID)
	}
}
