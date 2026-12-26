package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R77/R79, TS-14.R14: the quota commit owns capture retirement.
func TestQuotaRoomInterruptionReleasesExactCapture(t *testing.T) {
	for _, mode := range []string{"commit", "write failure", "detail read failure"} {
		t.Run(mode, func(t *testing.T) {
			s, h := roomRESTServer(t)
			var room thinkTankDetailWire
			if err := json.Unmarshal(doJSON(t, h, http.MethodPost, "/api/think-tanks", roomBody("a_one", "a_two")).Body.Bytes(), &room); err != nil {
				t.Fatal(err)
			}
			a := beginCapturedTurn(t, s, room.RoomID, "a_one", "quota-source", t.TempDir())
			s.roomTurns.captureThinkTankEvent(runtime.Observation{Event: roomEvent(t, a.AgentID, a.Generation, a.TurnID, 1,
				runtime.EvToolCall, runtime.ToolCallData{ToolCallID: "read", Name: "read_think_tank"}), Outcome: runtime.CommitCommitted})
			before := s.roomTurns.captures[a.AgentID]
			if !before.internal["read"] {
				t.Fatal("fixture did not retain the private call ID")
			}
			exec := func(query string) {
				t.Helper()
				if _, err := s.stateStore.DB().Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "write failure" {
				exec(`CREATE TRIGGER deny_quota_attempt BEFORE UPDATE ON think_tank_attempts
					WHEN NEW.state = 'failed' BEGIN SELECT RAISE(ABORT, 'quota write denied'); END`)
			}
			if mode == "detail read failure" {
				if _, err := s.stateStore.EndThinkTank(room.RoomID); err != nil {
					t.Fatal(err)
				}
				// End cancels the quota after the transaction's last detail
				// read. Make just the post-commit refresh unreadable.
				exec(`CREATE TRIGGER corrupt_detail_after_end AFTER UPDATE ON quota_intents
					WHEN NEW.state = 'cancelled' BEGIN
					UPDATE think_tanks SET rotation = 'unreadable' WHERE room_id = json_extract(NEW.owner_json, '$.room_id');
					END`)
			}
			evidence := &runtime.QuotaEvidence{FailureID: "quota-fixture", Revision: 1}
			settle := func() error { return s.quotaTurns.settleTurn(a.AgentID, a.Generation, a.TurnID, evidence, false) }
			if err := settle(); (err != nil) != (mode != "commit") {
				t.Fatalf("settle quota in %s: %v", mode, err)
			}
			var attemptState string
			if err := s.stateStore.DB().QueryRow(`SELECT state FROM think_tank_attempts WHERE attempt_id = ?`, a.AttemptID).Scan(&attemptState); err != nil {
				t.Fatal(err)
			}
			if mode == "write failure" {
				if attemptState != state.ThinkTankAttemptRunning || s.roomTurns.captures[a.AgentID] != before {
					t.Fatal("failed write retired the running attempt or its capture")
				}
				exec(`DROP TRIGGER deny_quota_attempt`)
				if err := settle(); err != nil {
					t.Fatal(err)
				}
			} else if attemptState != state.ThinkTankAttemptFailed {
				t.Fatalf("quota interruption did not commit: attempt is %s", attemptState)
			}
			if s.roomTurns.captures[a.AgentID] != nil {
				t.Error("committed quota interruption retained capture")
			}
			if mode != "commit" {
				return
			}
			if _, err := s.stateStore.ResumeThinkTank(room.RoomID); err != nil {
				t.Fatal(err)
			}
			b := beginCapturedTurn(t, s, room.RoomID, a.AgentID, "new-turn", t.TempDir())
			replacement := s.roomTurns.captures[b.AgentID]
			if err := settle(); err != nil {
				t.Fatal(err)
			}
			if s.roomTurns.captures[b.AgentID] != replacement {
				t.Fatal("duplicate quota settlement removed the newer same-generation capture")
			}
		})
	}
}

// A room quota turn retains the room receipt protocol; task continuation
// preparation must neither replace its prompt nor require a task assignment.
func TestQuotaRoomContinuationKeepsRoomContract(t *testing.T) {
	s, ts, prompts := activationTestServer(t)
	a := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	b := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	room := createTestRoom(t, s, []string{a, b}, 2)
	d, err := s.stateStore.ReadThinkTank(room)
	if err != nil {
		t.Fatal(err)
	}
	next, ok := state.NextThinkTankOpportunity(d)
	if !ok {
		t.Fatal("no room opportunity")
	}
	id, gen := next.AgentID, s.registry.Generation(next.AgentID)
	if _, err := s.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
		AgentID: id, Turn: next.Turn, Generation: gen, TurnID: "quota-source"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reset, due := now.Add(-2*time.Minute), now.Add(-time.Minute)
	proof := fixtureAntigravitySelection(state.AntigravityQuotaKnownReset)
	s.antigravityQuotaSelection = func(agentID, generation, route string) state.AntigravityQuotaSelection {
		if agentID == id && generation == gen && route == state.AntigravityQuotaKnownReset {
			return proof
		}
		return ""
	}
	q, err := s.stateStore.ObserveOwnedQuota(state.QuotaObservation{AgentID: id, EpisodeID: "room-continuation",
		SourceGeneration: gen, ExecutingTurn: "quota-source", ObservedAt: now.Add(-3 * time.Minute),
		ResetAt: &reset, DueAt: &due, State: state.QuotaScheduled, AntigravitySelection: proof})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.EndConversationTurn(id, state.TurnEnd{Generation: gen, TurnID: "quota-source", Outcome: "quota_blocked"}); err != nil {
		t.Fatal(err)
	}
	s.startQuotaContinuation(context.Background(), q)
	waitPrompts(t, prompts, 1)
	raw, err := os.ReadFile(prompts)
	if err != nil {
		t.Fatal(err)
	}
	text := firstPromptText(t, raw)
	if !strings.HasPrefix(text, "Continue your quota-interrupted Think Tank opportunity.") || !strings.Contains(text, "read_receipt") || strings.Contains(text, "Chuck assignment context:") {
		t.Fatalf("room quota continuation lost its room contract: %q", text)
	}
}
