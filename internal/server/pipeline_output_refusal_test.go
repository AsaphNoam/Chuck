package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R76 / TS-09.R53. The live room loop must accept an already published
// synthesis even when another room's judge cannot finish starting. Seed the
// synthesis directly so the per-judge post-commit callback cannot accept it.
func TestRoomLoopAcceptsOutputWhileJudgeLaunchIsBlocked(t *testing.T) {
	srv, _ := wakeTestServer(t)
	gate := gateAdapter(t, srv)
	blocked, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "blocked-judge", Goal: "Choose", OriginProject: "tmpproj",
		JudgeConfig: `{"role":"impl","project":"tmpproj","interface":"chat"}`,
		Members: []state.ThinkTankMember{
			{AgentID: "a_pro", AgentName: "Pro", Project: "tmpproj", Cap: 1},
			{AgentID: "a_con", AgentName: "Con", Project: "tmpproj", Cap: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.EndThinkTank(blocked.Room.RoomID); err != nil {
		t.Fatal(err)
	}
	const runID = "pr_synthesis"
	const taskID = "tk_" + runID
	const synthesis = "Choose the first option."

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		waitFor(t, func() bool { return !srv.rooms.DispatchInFlight() })
	})
	srv.startThinkTanks(ctx)
	srv.kickThinkTanks()
	waitFor(t, func() bool {
		raw, _ := os.ReadFile(gate.started)
		return len(strings.TrimSpace(string(raw))) != 0
	})
	seedPendingRoomSynthesis(t, srv, runID, "running", "", "", synthesis)
	srv.kickThinkTanks()
	task := waitTaskState(t, srv, taskID, state.TaskFinished)
	if task.Outcome != state.OutcomeSuccess {
		t.Fatalf("accepted task outcome = %q", task.Outcome)
	}
	outputs, err := srv.stateStore.ReadTaskResultOutputs(taskID)
	if err != nil || len(outputs) != 1 || outputs["decision"] != synthesis {
		t.Fatalf("accepted outputs = %v, err = %v", outputs, err)
	}
	stages, err := srv.stateStore.ListPipelineStageTasks(runID)
	if err != nil || len(stages) == 0 || stages[0].TaskID != taskID ||
		stages[0].SourceEntrySeq != 1 || stages[0].AcceptanceAttempts != 1 {
		t.Fatalf("accepted stage source = %+v, err = %v", stages, err)
	}
	detail, err := srv.stateStore.ReadThinkTank(blocked.Room.RoomID)
	if err != nil || detail.Room.JudgeStatus != state.ThinkTankJudgeLaunching {
		t.Fatalf("blocked judge at acceptance = %q, err = %v", detail.Room.JudgeStatus, err)
	}
}

// ARCH-POST028-18, FS-14.R86/A52 — the run detail projection, not attention
// prose, carries the synthesis refusal reason and numeric limit. The real
// acceptance refusal, a legacy paused row whose attention text predates the
// structured reason, and a different refusal each project through HTTP.
func TestRunDetailProjectsStructuredRoomOutputRefusal(t *testing.T) {
	type refusal struct {
		Code   string `json:"code"`
		Output string `json:"output"`
		Limit  int    `json:"limit"`
	}
	read := func(t *testing.T, srv *Server, runID string) (string, string, *refusal) {
		t.Helper()
		rec := doGET(t, srv.routes(), "/api/pipeline-runs/"+runID)
		if rec.Code != http.StatusOK {
			t.Fatalf("run detail = %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Run struct {
				PendingAction   string `json:"pending_action"`
				AttentionReason string `json:"attention_reason"`
			} `json:"run"`
			StageTasks []struct {
				OutputRefusal *refusal `json:"output_refusal"`
			} `json:"stage_tasks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.StageTasks) != 1 {
			t.Fatalf("decode = %v (%s)", err, rec.Body.String())
		}
		return body.Run.PendingAction, body.Run.AttentionReason, body.StageTasks[0].OutputRefusal
	}

	t.Run("real oversized refusal", func(t *testing.T) {
		srv := testServer(t, true)
		seedPendingRoomSynthesis(t, srv, "pr_oversized", "running", "", "", strings.Repeat("x", state.MaxStageValueRunes+1))
		if _, _, got := read(t, srv, "pr_oversized"); got != nil {
			t.Fatalf("refusal before acceptance was attempted = %+v", got)
		}
		if err := srv.pipelineMgr.AcceptRoomOutput(context.Background(), "pr_oversized"); err != nil {
			t.Fatal(err)
		}
		pending, _, got := read(t, srv, "pr_oversized")
		if pending != "accept_room_output" || got == nil || *got != (refusal{Code: state.ThinkTankOutputRefusalTooLarge, Output: "decision", Limit: state.MaxStageValueRunes}) {
			t.Fatalf("pending=%q refusal=%+v", pending, got)
		}
	})
	t.Run("legacy paused row", func(t *testing.T) {
		srv := testServer(t, true)
		// Older prose with no numeric limit cannot drive the projection.
		seedPendingRoomSynthesis(t, srv, "pr_legacy", "paused", "accept_room_output", "output acceptance failed", strings.Repeat("y", state.MaxStageValueRunes+5))
		if _, _, got := read(t, srv, "pr_legacy"); got == nil || got.Code != state.ThinkTankOutputRefusalTooLarge || got.Limit != state.MaxStageValueRunes {
			t.Fatalf("legacy refusal = %+v", got)
		}
	})
	t.Run("different refusal", func(t *testing.T) {
		srv := testServer(t, true)
		seedPendingRoomSynthesis(t, srv, "pr_empty", "running", "", "", "   ")
		if err := srv.pipelineMgr.AcceptRoomOutput(context.Background(), "pr_empty"); err != nil {
			t.Fatal(err)
		}
		pending, attention, got := read(t, srv, "pr_empty")
		if pending != "accept_room_output" || !strings.Contains(attention, "empty") || got == nil || got.Code != state.ThinkTankOutputRefusalEmpty || got.Limit != 0 {
			t.Fatalf("pending=%q attention=%q refusal=%+v", pending, attention, got)
		}
	})
}

func seedPendingRoomSynthesis(t *testing.T, srv *Server, runID, runState, pending, attention, synthesis string) {
	t.Helper()
	t.Helper()
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	snapshot, err := json.Marshal(pipeline.Template{Version: 2, Title: "Room", OrchestratorRole: "implementer", Stages: []pipeline.Stage{
		{ID: "debate", Title: "Debate", Objective: "Choose", Coordination: pipeline.CoordinationThinkTank,
			ThinkTank: &pipeline.ThinkTankStage{JudgeRole: "reviewer", Participants: []pipeline.ThinkTankParticipant{{ID: "pro", Role: "implementer", Limit: 1}}},
			Inputs:    []pipeline.StageInput{}, Outputs: []pipeline.StageOutput{{Name: "decision", Value: "decision", Description: "Judge synthesis"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	taskID, roomID := "tk_"+runID, "room_"+runID
	if _, _, err := srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{Run: state.PipelineRunRecord{
		RunID: runID, TemplateID: "room", TemplateSnapshot: snapshot, DisplayName: "Room", Project: "my-app", Goal: "goal",
		Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`), State: runState, PendingAction: pending, AttentionReason: attention,
		Revision: 1, CurrentStageID: "debate", CreatedAt: now, UpdatedAt: now,
	}, RequestID: runID, RequestHash: runID}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, created_at, updated_at) VALUES (?, 'my-app', 'Debate', 'room', 'launch', 'ready', 'pipeline', ?, ?)`, []any{taskID, stamp, stamp}},
		{`INSERT INTO think_tanks(room_id, command_id, goal, origin_project, openings, phase, control, judge_status, created_at, updated_at, pipeline_run_id, pipeline_stage_id, pipeline_task_id) VALUES (?, ?, 'goal', 'my-app', 0, 'ended', 'running', 'completed', ?, ?, ?, 'debate', ?)`, []any{roomID, roomID, stamp, stamp, runID, taskID}},
		{`INSERT INTO pipeline_stage_tasks(run_id, stage_index, attempt_number, stage_id, task_id, state, created_at, visit_sequence, execution_kind, room_id, output_values_json) VALUES (?, 0, 1, 'debate', ?, 'open', ?, 1, 'think_tank', ?, '{"decision":"decision"}')`, []any{runID, taskID, stamp, roomID}},
		{`INSERT INTO think_tank_entries(room_id, seq, kind, agent_id, body, created_at) VALUES (?, 1, 'synthesis', 'a_judge', ?, ?)`, []any{roomID, synthesis, stamp}},
		{`UPDATE pipeline_runs SET current_task_id = ? WHERE run_id = ?`, []any{taskID, runID}},
	} {
		if _, err := srv.stateStore.DB().Exec(stmt.sql, stmt.args...); err != nil {
			t.Fatalf("%s: %v", stmt.sql, err)
		}
	}
}
