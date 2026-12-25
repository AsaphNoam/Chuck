package state

import (
	"errors"
	"testing"
)

func TestQuestionReceiptsKeepRecoveryAndNativeReuseSeparate(t *testing.T) {
	s, _ := newTestStore(t)
	const agent = "a_question"
	if err := s.WriteAgent(Agent{AgentID: agent, Name: "Questions", Project: "p", Role: "r", Backend: "codex", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	claim := func(request string, want bool) {
		t.Helper()
		receipt := AttachmentReceipt{AgentID: agent, RequestID: request, PayloadHash: request, MessageJSON: "{}", Action: "steer"}
		if got, err := s.ClaimQuestionInput(t.Context(), receipt, "q_one", "t_one"); err != nil || got != want {
			t.Fatalf("claim %s = %v, %v, want %v", request, got, err, want)
		}
	}
	assertUnrecoverable := func(request string) {
		t.Helper()
		if status, err := s.AttachmentRecoveryStatus(agent, request); err != nil || status != "unavailable" {
			t.Fatalf("exact recovery status = %q, %v", status, err)
		}
		if claimed, err := s.ClaimAttachmentRecovery(agent, request, "resend", "h"); err != nil || claimed {
			t.Fatalf("exact recovery claim = %v, %v", claimed, err)
		}
		if page, _, err := s.AttachmentRecoveries(agent, 0, 20); err != nil || len(page) != 0 {
			t.Fatalf("recovery page = %v, %v", page, err)
		}
		if _, err := s.AttachmentRecovery(agent); !errors.Is(err, ErrNotFound) {
			t.Fatalf("legacy recovery read: %v", err)
		}
	}

	claim("attempt-1", true)
	claim("race", false)
	if ok, err := s.SettleQuestionInput(agent, "attempt-1", "failed", true); err != nil || !ok {
		t.Fatalf("proven refusal = %v, %v", ok, err)
	}
	assertUnrecoverable("attempt-1")
	claim("attempt-2", true)
	owner := QuestionDispatchOwner{Generation: "g_one", ProviderScope: "codex/profile", PID: 123, Birth: ProcessProof{UnixUS: 456}}
	if ok, err := s.MarkQuestionDispatch(t.Context(), agent, "attempt-2", "native-one", owner); err != nil || !ok {
		t.Fatalf("write commit = %v, %v", ok, err)
	}
	assertUnrecoverable("attempt-2")
	if err := s.ReleaseRestartedAttachments(); err != nil {
		t.Fatal(err)
	}
	r, err := s.AttachmentReceipt(agent, "attempt-2")
	if err != nil || r.Delivery != "unknown" {
		t.Fatalf("restarted receipt = %s, %v", r.Delivery, err)
	}
	assertUnrecoverable("attempt-2")
	claim("replay", false)
	fences, err := s.QuestionReuseFences("native-one")
	if err != nil || len(fences) != 1 || fences[0].Owner != owner || fences[0].RequestID != "attempt-2" {
		t.Fatalf("restarted fence = %v, %v", fences, err)
	}
	if err := s.RemoveAttachmentReceipt(agent, "attempt-2"); err == nil {
		t.Fatal("receipt removal discarded the reuse fence")
	}
	if err := s.DeleteAgent(agent); !errors.Is(err, ErrQuestionCleanupPending) {
		t.Fatalf("agent deletion did not keep the fenced receipt: %v", err)
	}
	if err := s.ClearQuestionReuseFence(fences[0]); err != nil {
		t.Fatal(err)
	}
	if fences, err := s.QuestionReuseFences("native-one"); err != nil || len(fences) != 0 {
		t.Fatalf("retired fence = %v, %v", fences, err)
	}
	claim("replay-after-retirement", false)
}

func TestQuestionFollowUpCannotPassQueuedInput(t *testing.T) {
	s, _ := newTestStore(t)
	const agent = "a_follow_up"
	if err := s.WriteAgent(testAgent(agent, timeNow())); err != nil {
		t.Fatal(err)
	}
	input := AttachmentReceipt{AgentID: agent, RequestID: "queued", PayloadHash: "queued", MessageJSON: "{}", Action: "prompt"}
	if err := s.CreateAttachmentReceipt(input); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueChatInput(agent, input.RequestID, ChatEnqueue{Generation: "g_live"}); err != nil {
		t.Fatal(err)
	}
	answer := AttachmentReceipt{AgentID: agent, RequestID: "answer", MessageJSON: "{}", Action: "prompt"}
	if claimed, err := s.ClaimQuestionInput(t.Context(), answer, "q_live", "t_new"); claimed || !errors.Is(err, ErrQuestionQueuePending) {
		t.Fatalf("follow-up overtook the queue: %v, %v", claimed, err)
	}
	if _, err := s.AttachmentReceipt(agent, answer.RequestID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("refused follow-up left a receipt: %v", err)
	}
	if head, err := s.ChatQueueHead(agent); err != nil || head.RequestID != input.RequestID {
		t.Fatalf("queue owner changed: %+v, %v", head, err)
	}
}
