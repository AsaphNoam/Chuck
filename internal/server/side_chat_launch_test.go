package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func TestSideChatTranscriptPublicationAndReplay(t *testing.T) {
	srv, ts, parent := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	base := ts.URL + "/api/sessions/" + parent + "/side-chats"
	before := readSideChatTestPlan(t, base)
	writer, err := transcript.Open(srv.configStore.Home(), parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(strings.Repeat("x", 1<<20))
	for range 17 {
		if err := writer.Append(runtime.Event{AgentID: parent, Seq: writer.NextSeq(), Type: "fixture_padding", Data: payload}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	plan := readSideChatTestPlan(t, base)
	if plan.Native.Available || !strings.Contains(plan.Native.Reason, "budget") || plan.ID != before.ID {
		t.Fatalf("long history should only affect the native route: %+v", plan)
	}
	t.Setenv("FAKEACP_SESSION_ID", "fixture-side-child")
	fence := filepath.Join(t.TempDir(), "release")
	t.Setenv("FAKEACP_NEW_HOLD_FILE", fence)
	type result struct {
		status int
		out    sideChatCreationResponse
	}
	req := sideChatCreateRequest{CommandID: "side-chat-first", PlanID: plan.ID, Route: "transcript", Message: "what changed?"}
	finished := make(chan result, 1)
	go func() {
		res, raw := post(t, base, req)
		var out sideChatCreationResponse
		_ = json.Unmarshal(raw, &out)
		finished <- result{res.StatusCode, out}
	}()
	deadline := time.Now().Add(8 * time.Second)
	var pending state.SideChatCreation
	for time.Now().Before(deadline) {
		pending, err = srv.stateStore.ReadSideChatCreation(parent, req.CommandID)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || pending.Phase != "allocating" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if _, err := srv.stateStore.ReadAgent(pending.ChildAgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("provisional identity visible: %v", err)
	}
	replayed, replayRaw := post(t, base, req)
	if replayed.StatusCode != http.StatusOK {
		t.Fatalf("pending replay = %d %s", replayed.StatusCode, replayRaw)
	}
	var same sideChatCreationResponse
	if err := json.Unmarshal(replayRaw, &same); err != nil || same.ChildAgentID != pending.ChildAgentID || same.Phase != "allocating" {
		t.Fatalf("pending replay = %s (%v)", replayRaw, err)
	}
	stop, raw := post(t, ts.URL+"/api/sessions/"+parent+"/stop", map[string]string{})
	if stop.StatusCode != http.StatusOK {
		t.Fatalf("parent Stop during child allocation = %d %s", stop.StatusCode, raw)
	}
	if err := os.WriteFile(fence, nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-finished:
		if result.status != http.StatusOK || result.out.Phase != "published" || result.out.ChildAgentID != pending.ChildAgentID {
			t.Fatalf("publication = %+v", result)
		}
		if result.out.Link == nil || result.out.Link.ParentAgentID != parent || result.out.Link.CoveredSeq != 0 {
			t.Fatalf("link = %+v", result.out.Link)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("creation did not settle")
	}
	child := pending.ChildAgentID
	waitTurnReleased(t, srv, child)
	replay, raw := post(t, base, req)
	if replay.StatusCode != http.StatusOK {
		t.Fatalf("published replay = %d %s", replay.StatusCode, raw)
	}
	conflict := req
	conflict.Message = "different input"
	replay, raw = post(t, base, conflict)
	if replay.StatusCode != http.StatusConflict {
		t.Fatalf("changed replay = %d %s", replay.StatusCode, raw)
	}
	var inputCount int
	for _, ev := range readEvents(t, srv, child) {
		if ev.Type == runtime.EvUserPrompt {
			var data runtime.UserPromptData
			if json.Unmarshal(ev.Data, &data) != nil || data.Text != req.Message || data.RequestID != req.CommandID {
				t.Fatalf("unexpected child prompt %s", ev.Data)
			}
			inputCount++
		}
	}
	if inputCount != 1 {
		t.Fatalf("child got %d prompts, want one", inputCount)
	}
}

func readSideChatTestPlan(t *testing.T, base string) sideChatPlan {
	t.Helper()
	response, err := http.Get(base + "/preflight")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var plan sideChatPlan
	if err := json.NewDecoder(response.Body).Decode(&plan); err != nil || response.StatusCode != http.StatusOK || !plan.Transcript.Available {
		t.Fatalf("preflight = %d %+v %v", response.StatusCode, plan, err)
	}
	return plan
}

func TestSideChatStopInterruptsNativePreflightFold(t *testing.T) {
	srv, ts, parent := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	entered := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	transcript.SetPromptVisibility(func(ctx context.Context, agent, request string) (bool, bool) {
		if agent == parent && ctx.Done() != nil {
			entered <- struct{}{}
			<-ctx.Done()
			if errors.Is(ctx.Err(), context.Canceled) {
				cancelled <- struct{}{}
			}
		}
		return srv.stateStore.ChatPromptVisibility(ctx, agent, request)
	})
	t.Cleanup(func() { transcript.SetPromptVisibility(nil) })
	preflight := make(chan int, 1)
	go func() {
		response, err := http.Get(ts.URL + "/api/sessions/" + parent + "/side-chats/preflight")
		if err != nil {
			preflight <- 0
			return
		}
		_ = response.Body.Close()
		preflight <- response.StatusCode
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("native planning did not reach receipt resolution")
	}
	stop, raw := post(t, ts.URL+"/api/sessions/"+parent+"/stop", map[string]string{})
	if stop.StatusCode != http.StatusOK {
		t.Fatalf("concurrent parent Stop = %d %s", stop.StatusCode, raw)
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("Stop did not cancel the native fold")
	}
	if status := <-preflight; status != http.StatusConflict {
		t.Fatalf("interrupted native preflight = %d", status)
	}
}

func TestSideChatLostNewReplyKeepsOneUncertainCommand(t *testing.T) {
	srv, ts, parent := cloneServer(t, nil)
	base := ts.URL + "/api/sessions/" + parent + "/side-chats"
	plan := readSideChatTestPlan(t, base)
	dump := filepath.Join(t.TempDir(), "allocation")
	t.Setenv("FAKEACP_NEW_DUMP", dump)
	t.Setenv("FAKEACP_NEW_DROP_REPLY", "1")
	req := sideChatCreateRequest{CommandID: "lost-reply", PlanID: plan.ID, Route: "transcript", Message: "my question"}
	res, raw := post(t, base, req)
	var first sideChatCreationResponse
	if err := json.Unmarshal(raw, &first); err != nil || res.StatusCode != http.StatusOK || first.Phase != "uncertain" {
		t.Fatalf("lost launch = %d %s (%v)", res.StatusCode, raw, err)
	}
	if _, err := os.Stat(dump); err != nil {
		t.Fatalf("fixture never received the allocation call: %v", err)
	}
	if err := os.Remove(dump); err != nil {
		t.Fatal(err)
	}
	res, raw = post(t, base, req)
	var replay sideChatCreationResponse
	if err := json.Unmarshal(raw, &replay); err != nil || res.StatusCode != http.StatusOK ||
		replay.Phase != "uncertain" || replay.ChildAgentID != first.ChildAgentID {
		t.Fatalf("replay = %d %s (%v)", res.StatusCode, raw, err)
	}
	if _, err := os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replay contacted provider again: %v", err)
	}
	res, raw = post(t, base+"/commands/lost-reply/dismiss", nil)
	if err := json.Unmarshal(raw, &replay); err != nil || res.StatusCode != http.StatusOK ||
		replay.Phase != "dismissed" || replay.ChildAgentID != first.ChildAgentID {
		t.Fatalf("dismiss = %d %s (%v)", res.StatusCode, raw, err)
	}
	if _, err := srv.stateStore.ReadAgent(first.ChildAgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("uncertain child appeared in discovery: %v", err)
	}
}

func TestSideChatStartWithStatusOwnsTypedFirstReceipt(t *testing.T) {
	srv, ts, parent := cloneServer(t, nil)
	base := ts.URL + "/api/sessions/" + parent + "/side-chats"
	plan := readSideChatTestPlan(t, base)
	t.Setenv("FAKEACP_SESSION_ID", "fixture-side-status")
	req := sideChatCreateRequest{CommandID: "first-status", PlanID: plan.ID, Route: "transcript", StartWithStatus: true}
	res, raw := post(t, base, req)
	var out sideChatCreationResponse
	if err := json.Unmarshal(raw, &out); err != nil || res.StatusCode != http.StatusOK || out.Phase != "published" {
		t.Fatalf("status creation = %d %s (%v)", res.StatusCode, raw, err)
	}
	rc, err := srv.stateStore.AttachmentReceipt(out.ChildAgentID, req.CommandID)
	if err != nil || rc.InputKind != state.SideChatStatusKind {
		t.Fatalf("missing typed first receipt: %+v %v", rc, err)
	}
	check, found, err := srv.stateStore.ReadSideChatStatusCommand(out.ChildAgentID, req.CommandID, "1")
	if err != nil || !found || check.RequestID != req.CommandID {
		t.Fatalf("missing exact first Status command: %+v %v", check, err)
	}
}

func TestSideChatForkUsesBusyParentsCompletedCursor(t *testing.T) {
	testBusySideChatCut(t, false)
}

func TestSideChatForkRefusesWrongNativeReplay(t *testing.T) {
	testBusySideChatCut(t, true)
}

func testBusySideChatCut(t *testing.T, wrongReplay bool) {
	t.Helper()
	hold := filepath.Join(t.TempDir(), "release-fourth")
	cursorDump := filepath.Join(t.TempDir(), "cursor")
	srv, base, parent, _ := rewindServer(t, map[string]string{
		"FAKEACP_FOURTH_TURN_HOLD": hold, "FAKEACP_FORK_CURSOR_DUMP": cursorDump,
	})
	t.Cleanup(func() { _ = os.WriteFile(hold, nil, 0600) })
	ends := rootTurnEnds(readEvents(t, srv, parent))
	if len(ends) != 3 {
		t.Fatalf("want three completed turns before the busy turn, got %d", len(ends))
	}
	if res, raw := post(t, base+"/api/sessions/"+parent+"/prompt", map[string]string{"text": "fourth, still running"}); res.StatusCode != http.StatusAccepted {
		t.Fatalf("start fourth turn = %d %s", res.StatusCode, raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	var plan sideChatPlan
	for time.Now().Before(deadline) {
		var err error
		plan, err = srv.planSideChat(context.Background(), parent, true)
		if err == nil && plan.Native.Available {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !plan.Native.Available {
		t.Fatal("busy parent's completed turn did not get a verified cut plan")
	}
	if wrongReplay {
		t.Setenv("FAKEACP_FORK_WRONG_CUT", "1")
	}
	res, raw := post(t, base+"/api/sessions/"+parent+"/side-chats", sideChatCreateRequest{
		CommandID: "busy-cut", PlanID: plan.NativeID, Route: "native_fork", Message: "my separate question",
	})
	var out sideChatCreationResponse
	if err := json.Unmarshal(raw, &out); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("native creation = %d %s (%v)", res.StatusCode, raw, err)
	}
	if wrongReplay {
		if out.Phase != "refused" || out.Link != nil {
			t.Fatalf("wrong native replay published or silently retried: %s", raw)
		}
		if _, err := srv.stateStore.ReadAgent(out.ChildAgentID); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("wrong replay exposed a child: %v", err)
		}
	} else if out.Phase != "published" || out.Link == nil || out.Link.CoveredSeq != ends[2].Seq {
		t.Fatalf("native child lost its verified cut: %s", raw)
	}
	cut, err := os.ReadFile(cursorDump)
	if err != nil || string(cut) != "before:turn-4" {
		t.Fatalf("fork requested %q, %v", cut, err)
	}
	if got := rootTurnEnds(readEvents(t, srv, parent)); len(got) != 3 {
		t.Fatalf("parent no longer held in turn four, got %d completed turns", len(got))
	}
	if !wrongReplay {
		for _, prompt := range promptTexts(readEvents(t, srv, out.ChildAgentID)) {
			if prompt == "fourth, still running" {
				t.Fatal("uncompleted parent turn leaked into the copied prefix")
			}
		}
	}
	if err := os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
}
