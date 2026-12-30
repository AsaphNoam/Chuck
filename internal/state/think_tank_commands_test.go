package state

import (
	"encoding/hex"
	"errors"
	"sync"
	"testing"
)

func TestThinkTankAgentMessageReplayThroughOpeningBoundary(t *testing.T) {
	st, _ := newTestStore(t)
	d := ttCreate(t, st, true, ttMember("a", 2), ttMember("b", 2))
	room := d.Room.RoomID
	a, _, receiptA := ttTurn(t, st, room)
	command := ThinkTankAgentCommand{RoomID: room, Actor: ThinkTankActor{Kind: ThinkTankActorAgent, ID: "outside", Name: "Original"},
		RequestID: "message", Operation: "message", Intent: []byte("Consider a cache")}
	type result struct {
		input ThinkTankInput
		err   error
	}
	var ready sync.WaitGroup
	begin := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		ready.Go(func() {
			<-begin
			input, _, err := st.CommitAgentThinkTankMessage(command, "Consider a cache", nil)
			results <- result{input, err}
		})
	}
	close(begin)
	ready.Wait()
	x, y := <-results, <-results
	if x.err != nil || y.err != nil || x.input.InputID == "" || x.input.InputID != y.input.InputID ||
		x.input.EntrySeq != 0 || y.input.EntrySeq != 0 {
		t.Fatalf("queued replays = %+v, %+v", x, y)
	}
	ttSubmit(t, st, a, receiptA, ThinkTankReply, "Opening A")
	b, _, receiptB := ttTurn(t, st, room)
	ttSubmit(t, st, b, receiptB, ThinkTankReply, "Opening B")
	command.Actor.Name = "Renamed"
	replay, _, err := st.CommitAgentThinkTankMessage(command, "Consider a cache", nil)
	if err != nil || replay.InputID != x.input.InputID || replay.EntrySeq != 3 || replay.Actor.Name != "Original" {
		t.Fatalf("published replay = %+v, %v", replay, err)
	}
	command.Intent = []byte("changed")
	if _, _, err := st.CommitAgentThinkTankMessage(command, "changed", nil); !errors.Is(err, ErrThinkTankConflict) {
		t.Fatalf("changed intent = %v", err)
	}
	entries, err := st.ListThinkTankEntries(room, 0, 10)
	if err != nil || len(entries) != 3 || entries[2].Actor == nil || entries[2].Actor.Name != "Original" {
		t.Fatalf("published entries = %+v, %v", entries, err)
	}
}

func TestThinkTankAnnotationTargetAdmission(t *testing.T) {
	for _, delivery := range []string{"room", "existing chat"} {
		for _, launchFirst := range []bool{false, true} {
			order := "delivery claims first"
			if launchFirst {
				order = "launch claims first"
			}
			t.Run(delivery+"/"+order, func(t *testing.T) {
				st, _ := newTestStore(t)
				room := ttCreate(t, st, false, ttMember("a", 2), ttMember("b", 2)).Room.RoomID
				var mail *Message
				if delivery == "existing chat" {
					if err := st.WriteAgent(Agent{AgentID: "recipient", Interface: "chat"}); err != nil {
						t.Fatal(err)
					}
					if err := st.WriteRunning(RunningEntry{AgentID: "recipient", Interface: "chat", StartedAt: timeNow()}); err != nil {
						t.Fatal(err)
					}
					mail = &Message{ToAgent: "recipient", FromAgent: "outside"}
				}
				command := ThinkTankAgentCommand{RoomID: room, Actor: ThinkTankActor{Kind: ThinkTankActorAgent, ID: "outside", Name: "Analyst"},
					RequestID: "note", Operation: "annotation", Intent: []byte("new chat")}
				direct := command
				direct.Intent = []byte(delivery)
				// Both calls completed preflight before either claimed a write.
				for _, c := range []ThinkTankAgentCommand{command, direct} {
					if _, _, _, err := st.InspectAgentThinkTankAnnotation(c, true); err != nil {
						t.Fatal(err)
					}
				}
				if launchFirst {
					launch, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "generation")
					if err != nil || !owned || launch.AgentID == "" {
						t.Fatalf("new recipient = %+v, %t, %v", launch, owned, err)
					}
					if _, _, err := st.CommitAgentThinkTankAnnotation(direct, "note", "{}", mail, false); !errors.Is(err, ErrThinkTankConflict) {
						t.Fatalf("changed direct target = %v", err)
					}
				} else {
					if input, _, err := st.CommitAgentThinkTankAnnotation(direct, "note", "{}", mail, false); err != nil || input.EntrySeq == 0 {
						t.Fatalf("direct delivery = %+v, %v", input, err)
					}
					if _, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "generation"); owned || !errors.Is(err, ErrThinkTankConflict) {
						t.Fatalf("changed launch target = %t, %v", owned, err)
					}
				}
				wantEntries, wantLaunches := 1, 0
				if launchFirst {
					wantEntries, wantLaunches = 0, 1
				}
				entries, err := st.ListThinkTankEntries(room, 0, 10)
				if err != nil || len(entries) != wantEntries {
					t.Fatalf("room entries = %+v, %v", entries, err)
				}
				d, err := st.ReadThinkTank(room)
				if err != nil || len(d.AnnotationLaunches) != wantLaunches {
					t.Fatalf("retained launch claims = %+v, %v", d.AnnotationLaunches, err)
				}
			})
		}
	}
}

func TestThinkTankAnnotationClaimRecoveryAndDeletion(t *testing.T) {
	st, _ := newTestStore(t)
	d := ttCreate(t, st, false, ttMember("a", 2), ttMember("b", 2))
	room := d.Room.RoomID
	if _, err := st.EndThinkTank(room); err != nil {
		t.Fatal(err)
	}
	command := ThinkTankAgentCommand{RoomID: room, Actor: ThinkTankActor{Kind: ThinkTankActorAgent, ID: "a", Name: "Participant"},
		RequestID: "notes", Operation: "annotation", Intent: []byte("annotate")}
	first, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "g1")
	if err != nil || !owned || first.State != "launching" {
		t.Fatalf("first claim = %+v, %t, %v", first, owned, err)
	}
	reserved, err := hex.DecodeString(first.AgentID[2:])
	if err != nil {
		t.Fatal(err)
	}
	originalRandRead := randRead
	randRead = func(buf []byte) (int, error) {
		randRead = originalRandRead
		return copy(buf, reserved), nil
	}
	otherID, err := st.NewAgentID()
	if err != nil || otherID == first.AgentID {
		t.Fatalf("ordinary launch reused reserved annotation identity: %q, %v", otherID, err)
	}
	second, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "g2")
	if err != nil || owned || second.AgentID != first.AgentID {
		t.Fatalf("duplicate claim = %+v, %t, %v", second, owned, err)
	}
	if err := st.DeleteThinkTank(room); !errors.Is(err, ErrThinkTankConflict) {
		t.Fatalf("delete during launch = %v", err)
	}
	if err := st.WriteAgent(Agent{AgentID: first.AgentID, Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteRunning(RunningEntry{AgentID: first.AgentID, Generation: "g1", Interface: "chat", StartedAt: timeNow()}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRunning(first.AgentID); err != nil {
		t.Fatal(err)
	}
	if err := st.RecoverThinkTanks(); err != nil {
		t.Fatal(err)
	}
	retry, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "g2")
	if err != nil || !owned || retry.State != "confirmed" || retry.AgentID != first.AgentID || retry.Generation != "g1" {
		t.Fatalf("recovered exact delivery target = %+v, %t, %v", retry, owned, err)
	}
	mail := Message{ToAgent: first.AgentID, FromAgent: "a"}
	if _, _, err := st.CommitAgentThinkTankAnnotation(command, "notes", "{}", &mail, true); !errors.Is(err, ErrThinkTankConflict) {
		t.Fatalf("missing original target delivery = %v", err)
	}
	entries, err := st.ListThinkTankEntries(room, 0, 10)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed delivery leaked history: %+v, %v", entries, err)
	}
	if err := st.ReleaseThinkTankAnnotationLaunch(command, "g1"); err != nil {
		t.Fatal(err)
	}
	command.RequestID = "uncertain"
	next, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "g3")
	if err != nil || !owned {
		t.Fatalf("uncertain claim = %t, %v", owned, err)
	}
	if err := st.RecoverThinkTanks(); err != nil {
		t.Fatal(err)
	}
	uncertain, owned, err := st.ClaimThinkTankAnnotationLaunch(command, "g4")
	if err != nil || owned || uncertain.Active || uncertain.State != "uncertain" || uncertain.AgentID != next.AgentID {
		t.Fatalf("uncertain retry = %+v, %t, %v", uncertain, owned, err)
	}
	if err := st.DeleteThinkTank(room); err != nil {
		t.Fatalf("delete after recovery = %v", err)
	}
}

// TS-14.R36/R39: concurrent rooms race for one caller key across the receipt
// and launch-claim tables. One effect commits, and deleting its room frees it.
func TestThinkTankCommandKeyBelongsToOneRoom(t *testing.T) {
	for _, kind := range []string{"message", "launch", "launch and delivery"} {
		t.Run(kind, func(t *testing.T) {
			st, _ := newTestStore(t)
			commit := func(c ThinkTankAgentCommand, launch bool) error {
				if launch {
					_, _, err := st.ClaimThinkTankAnnotationLaunch(c, "generation")
					return err
				}
				_, _, err := st.CommitAgentThinkTankMessage(c, "note", nil)
				return err
			}
			var commands []ThinkTankAgentCommand
			for i := range 2 {
				d, _, err := st.CommitThinkTankCreate(ThinkTankCreate{CommandID: string(rune('x' + i)), Goal: "Choose", OriginProject: "p",
					Members: []ThinkTankMember{ttMember("a", 2), ttMember("b", 2)}})
				if err != nil {
					t.Fatal(err)
				}
				commands = append(commands, ThinkTankAgentCommand{RoomID: d.Room.RoomID, RequestID: "note", Operation: "annotation", Intent: []byte("note"),
					Actor: ThinkTankActor{Kind: ThinkTankActorAgent, ID: "outside", Name: "Analyst"}})
			}
			launches := []bool{kind != "message", kind == "launch"}
			errs := make([]error, 2)
			var ready sync.WaitGroup
			for i, c := range commands {
				ready.Go(func() { errs[i] = commit(c, launches[i]) })
			}
			ready.Wait()
			won := 0
			if errs[0] != nil {
				won = 1
			}
			if errs[won] != nil || !errors.Is(errs[1-won], ErrThinkTankConflict) {
				t.Fatalf("concurrent claims = %v", errs)
			}
			if err := commit(commands[won], launches[won]); err != nil {
				t.Fatalf("exact replay = %v", err)
			}
			if err := st.RecoverThinkTanks(); err != nil {
				t.Fatal(err)
			}
			if err := st.DeleteThinkTank(commands[won].RoomID); err != nil {
				t.Fatal(err)
			}
			if err := commit(commands[1-won], launches[1-won]); err != nil {
				t.Fatalf("key of a deleted room = %v", err)
			}
		})
	}
}
