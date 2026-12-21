package state

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func openChatQueueStore(t *testing.T) (*Store, string) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a := Agent{AgentID: "a_queue1", Name: "Queue", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat"}
	if err := s.WriteAgent(a); err != nil {
		t.Fatal(err)
	}
	return s, a.AgentID
}

func enqueueText(t *testing.T, s *Store, agentID, requestID, text string) AttachmentReceipt {
	t.Helper()
	if err := s.CreateAttachmentReceipt(AttachmentReceipt{AgentID: agentID, RequestID: requestID, PayloadHash: "h-" + requestID,
		MessageJSON: fmt.Sprintf(`{"text":%q}`, text), OriginalJSON: fmt.Sprintf(`{"action":"prompt","text":%q}`, text), Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.QueueChatInput(agentID, requestID, ChatEnqueue{Generation: "g1", AfterSeq: 7})
	if err != nil {
		t.Fatalf("enqueue %s: %v", requestID, err)
	}
	return r
}

func TestChatQueueCapacityOrderAndClaim(t *testing.T) {
	s, id := openChatQueueStore(t)
	held := map[string]string{}
	for i := 1; i <= ChatQueueCapacity; i++ {
		r := enqueueText(t, s, id, fmt.Sprintf("r%d", i), fmt.Sprintf("m%d", i))
		if r.Delivery != "held" || r.QueueEntryID == "" || r.Revision != 1 || r.QueueOrder != int64(i) {
			t.Fatalf("entry %d: %+v", i, r)
		}
		held[r.RequestID] = r.QueueEntryID
	}
	if err := s.CreateAttachmentReceipt(AttachmentReceipt{AgentID: id, RequestID: "r6", PayloadHash: "h", MessageJSON: `{}`, Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueChatInput(id, "r6", ChatEnqueue{Generation: "g1"}); !errors.Is(err, ErrChatQueueFull) {
		t.Fatalf("sixth send: %v", err)
	}
	if r, _ := s.AttachmentReceipt(id, "r6"); r.Delivery != "prepared" || r.QueueEntryID != "" {
		t.Fatalf("refused sixth changed: %+v", r)
	}
	if err := s.RemoveAttachmentReceipt(id, "r6"); err != nil {
		t.Fatal(err)
	}
	// A claim from another generation never takes this generation's head.
	if _, _, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g2", TurnID: "t1"}); !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("foreign generation claim: %v", err)
	}
	head, ok, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: "t1"})
	if err != nil || !ok || head.RequestID != "r1" || head.Delivery != "claimed" || !head.IndexPending {
		t.Fatalf("claim: %+v %v %v", head, ok, err)
	}
	// The claimed head is the current turn: one slot is free again.
	enqueueText(t, s, id, "r6", "m6")
	queue, err := s.ChatQueue(id)
	if err != nil || len(queue) != 6 || queue[0].RequestID != "r1" || queue[0].Delivery != "claimed" || queue[5].RequestID != "r6" {
		t.Fatalf("queue %+v %v", queue, err)
	}
	// Late callbacks settle only the exact claim.
	if ok, _ := s.MarkChatInputWriting(id, "r1", "t0"); ok {
		t.Fatal("stale claim advanced to writing")
	}
	if ok, err := s.MarkChatInputWriting(id, "r1", "t1"); err != nil || !ok {
		t.Fatalf("writing: %v %v", ok, err)
	}
	if ok, _ := s.ReleaseChatInputUnsent(id, "r1", "t1"); ok {
		t.Fatal("writing receipt released as unsent")
	}
	if ok, err := s.SettleChatInputWritten(id, "r1", "t1", "submitted"); err != nil || !ok {
		t.Fatalf("settle: %v %v", ok, err)
	}
	// Stale head addressing is refused; the exact head is claimed.
	if _, _, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: "t2", HeldID: held["r3"], Revision: 1}); !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("non-head claim: %v", err)
	}
	if head, _, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: "t2", HeldID: held["r2"], Revision: 1}); err != nil || head.RequestID != "r2" {
		t.Fatalf("exact head claim: %+v %v", head, err)
	}
	if ok, err := s.ReleaseChatInputUnsent(id, "r2", "t2"); err != nil || !ok {
		t.Fatalf("unsent: %v %v", ok, err)
	}
	r2, _ := s.AttachmentReceipt(id, "r2")
	if r2.Delivery != "released" || r2.ReleaseReason != "unsent" || !r2.IndexPending {
		t.Fatalf("unsent receipt %+v", r2)
	}
	released, err := s.ReleaseChatQueue(id, "g1")
	if err != nil || len(released) != 4 {
		t.Fatalf("teardown released %v %v", released, err)
	}
	if status, _ := s.AttachmentRecoveryStatus(id, "r4"); status != "offered" {
		t.Fatalf("released entry status %q", status)
	}
}

func TestChatQueueReviseInPlace(t *testing.T) {
	s, id := openChatQueueStore(t)
	enqueueText(t, s, id, "r1", "one")
	mid := enqueueText(t, s, id, "r2", "two")
	enqueueText(t, s, id, "r3", "three")
	rev, replay, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 1, "e1", "eh1", `{"text":"two, revised"}`)
	if err != nil || replay || rev.Revision != 2 || rev.QueueOrder != mid.QueueOrder || rev.MessageJSON != `{"text":"two, revised"}` || rev.OriginalJSON != mid.OriginalJSON {
		t.Fatalf("revise %+v %v %v", rev, replay, err)
	}
	if _, replay, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 1, "e1", "eh1", `{"text":"two, revised"}`); err != nil || !replay {
		t.Fatalf("exact edit retry: %v %v", replay, err)
	}
	if _, _, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 1, "e1", "other", `{"text":"x"}`); !errors.Is(err, ErrChatQueueRequestConflict) {
		t.Fatalf("edit id reuse: %v", err)
	}
	if _, _, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 1, "e2", "eh2", `{"text":"stale"}`); !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("stale revision: %v", err)
	}
	// A withdrawn entry refuses a new edit but still replays its latest one.
	if _, _, _, err := s.WithdrawChatQueueEntry(id, ChatWithdrawal{HeldID: mid.QueueEntryID, Revision: 1}, true); !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("stale withdraw: %v", err)
	}
	if _, _, _, err := s.WithdrawChatQueueEntry(id, ChatWithdrawal{HeldID: mid.QueueEntryID, Revision: 2}, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 2, "e3", "eh3", `{"text":"late"}`); !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("edit after withdraw: %v", err)
	}
	if _, replay, err := s.ReviseChatQueueEntry(id, mid.QueueEntryID, 1, "e1", "eh1", `{"text":"two, revised"}`); err != nil || !replay {
		t.Fatalf("replay after withdraw: %v %v", replay, err)
	}
	queue, _ := s.ChatQueue(id)
	if len(queue) != 2 || queue[0].RequestID != "r1" || queue[1].RequestID != "r3" {
		t.Fatalf("queue after middle withdrawal %+v", queue)
	}
}

func TestChatQueueHandoffLease(t *testing.T) {
	s, id := openChatQueueStore(t)
	a := enqueueText(t, s, id, "r1", "first")
	b := enqueueText(t, s, id, "r2", "second")
	ra, token, expires, err := s.WithdrawChatQueueEntry(id, ChatWithdrawal{HeldID: a.QueueEntryID, Handoff: true}, true)
	if err != nil || ra.Delivery != "withdrawing" || token == "" || time.Until(expires) <= time.Minute {
		t.Fatalf("handoff withdraw %+v %q %v %v", ra, token, expires, err)
	}
	if status, _ := s.AttachmentRecoveryStatus(id, "r1"); status != "pending" {
		t.Fatalf("withdrawing status %q", status)
	}
	if ok, _ := s.ClaimAttachmentRecovery(id, "r1", "x1", "hx"); ok {
		t.Fatal("another device claimed a withdrawing receipt")
	}
	if ok, _ := s.DismissAttachmentRecovery(id, "r1"); ok {
		t.Fatal("another device dismissed a withdrawing receipt")
	}
	if settled, err := s.AcknowledgeChatHandoff(id, "r1", "wrong", time.Now()); settled || !errors.Is(err, ErrChatHandoffExpired) {
		t.Fatalf("wrong token: %v", err)
	}
	if settled, err := s.AcknowledgeChatHandoff(id, "r1", token, time.Now()); !settled || err != nil {
		t.Fatal(err)
	}
	if settled, err := s.AcknowledgeChatHandoff(id, "r1", token, time.Now().Add(time.Hour)); settled || err != nil {
		t.Fatalf("lost acknowledgement retry: %v", err)
	}
	if status, _ := s.AttachmentRecoveryStatus(id, "r1"); status != "settled" {
		t.Fatalf("acknowledged status %q", status)
	}
	// An expired lease returns the text to recovery; a late browser is refused.
	_, token2, _, err := s.WithdrawChatQueueEntry(id, ChatWithdrawal{HeldID: b.QueueEntryID, Handoff: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	if settled, err := s.AcknowledgeChatHandoff(id, "r2", token2, time.Now().Add(3*time.Minute)); settled || !errors.Is(err, ErrChatHandoffExpired) {
		t.Fatalf("late acknowledgement: %v", err)
	}
	expired, err := s.ExpireChatHandoffs(time.Now().Add(3*time.Minute), 10)
	if err != nil || len(expired) != 1 || expired[0].RequestID != "r2" {
		t.Fatalf("expire %+v %v", expired, err)
	}
	if status, _ := s.AttachmentRecoveryStatus(id, "r2"); status != "offered" {
		t.Fatalf("expired status %q", status)
	}
	// Attachment-bearing or non-handoff withdrawals release directly.
	c := enqueueText(t, s, id, "r3", "third")
	rc, token3, _, err := s.WithdrawChatQueueEntry(id, ChatWithdrawal{HeldID: c.QueueEntryID, Handoff: true}, false)
	if err != nil || rc.Delivery != "released" || token3 != "" {
		t.Fatalf("attachment withdraw %+v %q %v", rc, token3, err)
	}
}

func TestChatQueueStartupRepairAndManualAdmission(t *testing.T) {
	s, id := openChatQueueStore(t)
	for i := 1; i <= 4; i++ {
		enqueueText(t, s, id, fmt.Sprintf("r%d", i), "m")
	}
	if _, _, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: "t1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: "t2"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.MarkChatInputWriting(id, "r2", "t2"); !ok {
		t.Fatal("writing")
	}
	head, err := s.RequestChatManualAdmission(id, ChatManualAdmission{RequestID: "now1", HeldID: "wrong", Revision: 1, SendNow: true})
	if !errors.Is(err, ErrChatQueueChanged) {
		t.Fatalf("stale send now: %+v %v", head, err)
	}
	h3, _ := s.ChatQueueHead(id)
	head, err = s.RequestChatManualAdmission(id, ChatManualAdmission{RequestID: "now1", HeldID: h3.QueueEntryID, Revision: 1, SendNow: true})
	if err != nil || head.RequestID != "r3" || head.ManualAdmissionRequestID != "now1" {
		t.Fatalf("send now %+v %v", head, err)
	}
	// A later Send coalesces onto the first request.
	if head, err = s.RequestChatManualAdmission(id, ChatManualAdmission{RequestID: "send2"}); err != nil || head.ManualAdmissionRequestID != "now1" {
		t.Fatalf("coalesce %+v %v", head, err)
	}
	if r, heldID, _, err := s.ChatQueueAdmission(id, "now1"); err != nil || r.RequestID != "r3" || heldID != h3.QueueEntryID {
		t.Fatalf("admission row %+v %v", r, err)
	}
	if err := s.ReleaseRestartedAttachments(); err != nil {
		t.Fatal(err)
	}
	for req, want := range map[string]string{"r1": "released", "r2": "unknown", "r3": "released", "r4": "released"} {
		r, _ := s.AttachmentReceipt(id, req)
		if r.Delivery != want || r.ManualAdmissionRequestID != "" {
			t.Fatalf("%s after restart: %+v", req, r)
		}
	}
	r1, _ := s.AttachmentReceipt(id, "r1")
	if r1.ReleaseReason != "unsent" || !r1.IndexPending {
		t.Fatalf("claimed repair %+v", r1)
	}
	pending, _, err := s.IndexPendingChatInputs(0, 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("index pending %+v %v", pending, err)
	}
	// The admission row still replays to its head after the field cleared.
	if r, _, _, err := s.ChatQueueAdmission(id, "now1"); err != nil || r.Delivery != "released" {
		t.Fatalf("admission replay %+v %v", r, err)
	}
}

func TestDraftSendDecisionsAreExclusive(t *testing.T) {
	s, id := openChatQueueStore(t)
	if d, _ := s.DraftSendDecision(id, "d1"); d != "unresolved" {
		t.Fatalf("missing decision %q", d)
	}
	if d, err := s.RecordDraftSendRefusal(id, "d1", "oversize"); err != nil || d != "refused" {
		t.Fatalf("refusal %q %v", d, err)
	}
	err := s.CreateAttachmentReceipt(AttachmentReceipt{AgentID: id, RequestID: "d1", PayloadHash: "h", MessageJSON: `{}`, Action: "prompt", DraftTracked: true})
	if !errors.Is(err, ErrDraftSendRefused) {
		t.Fatalf("admission after refusal: %v", err)
	}
	if _, err := s.AttachmentReceipt(id, "d1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("refused request left a receipt")
	}
	if err := s.CreateAttachmentReceipt(AttachmentReceipt{AgentID: id, RequestID: "d2", PayloadHash: "h", MessageJSON: `{}`, Action: "prompt", DraftTracked: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueChatInput(id, "d2", ChatEnqueue{Generation: "g1"}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.RecordDraftSendRefusal(id, "d2", "oversize"); err != nil || d != "accepted" {
		t.Fatalf("refusal after admission %q %v", d, err)
	}
	if d, _ := s.DraftSendDecision(id, "d2"); d != "accepted" {
		t.Fatalf("decision %q", d)
	}
	// Admission evidence survives delivery settlement.
	if _, err := s.ReleaseChatQueue(id, ""); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.DraftSendDecision(id, "d2"); d != "accepted" {
		t.Fatalf("decision after release %q", d)
	}
}

// TS-01.R54: a pending-write prompt is visible only once its receipt reached
// writing, submitted or unknown; index_pending lists settled prompts until
// their index publication or repair clears it.
func TestChatPromptVisibilityAndIndexPending(t *testing.T) {
	s, id := openChatQueueStore(t)
	if _, known, err := s.ChatPromptVisible(id, "missing"); known || err != nil {
		t.Fatalf("missing receipt known=%v err=%v", known, err)
	}
	enqueueText(t, s, id, "r1", "m1")
	enqueueText(t, s, id, "r2", "m2")
	visible := func(requestID string) bool {
		t.Helper()
		v, known, err := s.ChatPromptVisible(id, requestID)
		if !known || err != nil {
			t.Fatalf("%s known=%v err=%v", requestID, known, err)
		}
		return v
	}
	claim := func(requestID, turn string) {
		t.Helper()
		if _, ok, err := s.ClaimChatQueueHead(id, ChatQueueClaim{Generation: "g1", TurnID: turn}); !ok || err != nil {
			t.Fatalf("claim %s: %v %v", requestID, ok, err)
		}
	}
	claim("r1", "t1")
	if visible("r1") {
		t.Fatal("claimed prompt visible")
	}
	if ok, err := s.MarkChatInputWriting(id, "r1", "t1"); !ok || err != nil {
		t.Fatalf("writing: %v %v", ok, err)
	}
	if !visible("r1") {
		t.Fatal("writing prompt hidden")
	}
	if ok, err := s.SettleChatInputWritten(id, "r1", "t1", "submitted"); !ok || err != nil {
		t.Fatalf("settle: %v %v", ok, err)
	}
	claim("r2", "t2")
	if ok, err := s.ReleaseChatInputUnsent(id, "r2", "t2"); !ok || err != nil {
		t.Fatalf("release: %v %v", ok, err)
	}
	if visible("r2") {
		t.Fatal("unsent prompt visible")
	}
	pending, _, err := s.IndexPendingChatInputs(0, 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("index pending = %+v, %v", pending, err)
	}
	for _, r := range pending {
		if err := s.ClearChatIndexPending(id, r.RequestID); err != nil {
			t.Fatal(err)
		}
	}
	if pending, _, err = s.IndexPendingChatInputs(0, 10); err != nil || len(pending) != 0 {
		t.Fatalf("after repair = %+v, %v", pending, err)
	}
}
