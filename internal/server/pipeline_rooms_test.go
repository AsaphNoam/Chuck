package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/rooms"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// FS-14.A48 / FS-21.A31 against a fake provider: a room-only pipeline launches
// fresh same-project participants, then a fresh judge after discussion; the
// judge reads the stage context first; its published synthesis is accepted
// once as the exact named output and completes the run. No standing owner is
// prompted.
func TestPipelineThinkTankStageEndToEnd(t *testing.T) {
	srv, promptLog, _, hold := thinkTankTestServer(t)
	project, err := srv.configStore.ReadProject("tmpproj")
	if err != nil {
		t.Fatal(err)
	}
	project.Cwd = newWorktreeTestRepo(t)
	if err := srv.configStore.WriteProject("tmpproj", project); err != nil {
		t.Fatal(err)
	}
	before := promptCount(t, promptLog)
	ctx := context.Background()
	detail, stage := startTestRoomPipeline(t, srv, &pipeline.WorkspaceSelection{Mode: "new_worktree", Branch: "queue-choice"})
	placed := func(agentID string) {
		t.Helper()
		ws, err := srv.stateStore.ReadPipelineWorkspace(detail.Workspace.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		assertPlacement(t, srv, agentID, ws.CheckoutPath, ws.WorkspaceID, "Queue choice")
	}
	room := stage.RoomID
	// FS-16.A32 — the stage task names Think Tank execution and its room, and
	// generic task controls cannot impersonate its authority.
	for _, path := range []string{"/cancel", "/retry", "/result", "/rearm"} {
		if rec := doJSON(t, srv.routes(), "POST", "/api/tasks/"+stage.TaskID+path, `{"outcome":"success","summary":"x","arms":[]}`); rec.Code != 409 {
			t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, srv.routes(), "DELETE", "/api/tasks/"+stage.TaskID, ``); rec.Code != 409 {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, srv.routes(), "POST", "/api/tasks", `{"project":"tmpproj","display_name":"x","instruction":"x","target_kind":"think_tank"}`); rec.Code == 201 {
		t.Fatalf("public think_tank task create accepted: %s", rec.Body.String())
	}
	if rec := doJSON(t, srv.routes(), "GET", "/api/tasks/"+stage.TaskID, ``); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"room_id":"`+room+`"`) {
		t.Fatalf("task detail = %d %s", rec.Code, rec.Body.String())
	}

	srv.progressThinkTanks(ctx)
	d := waitRoom(t, srv, room, func(d state.ThinkTankDetail) bool { return d.Room.Phase == state.ThinkTankPhaseDiscussion })
	for _, m := range d.Members {
		if m.Project != "tmpproj" {
			t.Fatalf("participant project = %q", m.Project)
		}
		if _, err := srv.stateStore.ReadRunning(m.AgentID); err != nil {
			t.Fatalf("fresh participant %s not launched: %v", m.AgentID, err)
		}
		placed(m.AgentID)
	}
	for range d.Members {
		srv.progressThinkTanks(ctx)
		cur := waitRoom(t, srv, room, func(d state.ThinkTankDetail) bool { return d.Active != nil })
		actAsAgent(t, srv, *cur.Active, state.ThinkTankReply, "view of "+cur.Active.AgentID)
		releaseTurn(t, hold, srv, room, cur.Room.Revision)
	}
	waitRoom(t, srv, room, func(d state.ThinkTankDetail) bool { return d.Room.JudgeStatus == state.ThinkTankJudgeReady })
	srv.progressThinkTanks(ctx)
	srv.progressThinkTanks(ctx)
	d = waitRoom(t, srv, room, func(d state.ThinkTankDetail) bool {
		return d.Active != nil && d.Active.Turn == state.ThinkTankTurnJudge
	})
	judge := *d.Active
	placed(judge.AgentID)
	page, err := srv.stateStore.ReadThinkTankPage(state.ThinkTankReadRequest{CallerAgentID: judge.AgentID})
	if err != nil || len(page.Items) == 0 || page.Items[0].Entry.Kind != state.ThinkTankEntryStageContext {
		t.Fatalf("judge first read = %+v err=%v", page.Items, err)
	}
	synthesis := "Use the durable queue; con still prefers polling."
	actAsAgent(t, srv, judge, state.ThinkTankReply, synthesis)
	releaseTurn(t, hold, srv, room, d.Room.Revision)

	// The accepted synthesis goes to one decision-only owner visit; the run
	// does not complete on the room alone (TS-09.R66).
	deadline := time.Now().Add(10 * time.Second)
	var decide state.PipelineStageTask
	for time.Now().Before(deadline) {
		if decide, err = srv.stateStore.LatestPipelineStageTask(detail.Run.RunID); err == nil && decide.DecisionSourceTaskID == stage.TaskID {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	run, _ := srv.stateStore.ReadPipelineRun(detail.Run.RunID)
	if decide.DecisionSourceTaskID != stage.TaskID || decide.RoomID != "" || run.State == "completed" {
		t.Fatalf("after synthesis: visit=%+v run=%+v", decide, run)
	}
	values, _ := srv.stateStore.ListPipelineValues(run.RunID)
	found := false
	for _, v := range values {
		found = found || (v.Name == "decision" && v.Value == synthesis)
	}
	if !found {
		t.Fatalf("values = %+v", values)
	}
	// Two participants and one judge; the owner's decision visit may already
	// have been admitted, but the room is never rerun.
	if got := promptCount(t, promptLog) - before; got < 3 || got > 4 {
		t.Fatalf("provider prompts = %d, want two participants, one judge and at most the owner", got)
	}
}

func startTestRoomPipeline(t *testing.T, srv *Server, workspace *pipeline.WorkspaceSelection) (pipeline.RunDetail, state.PipelineStageTask) {
	t.Helper()
	backends, err := srv.readBackendsOrDefault()
	if err != nil {
		t.Fatal(err)
	}
	target, effort, ae := resolveLaunchSpec(backends, "", "", "")
	if ae != nil {
		t.Fatal(ae)
	}
	slot := pipeline.RuntimeAssignment{Backend: target.BackendID, Model: target.ModelID, Effort: effort}
	template := pipeline.Template{
		Version: 2, Title: "Deliberate", OrchestratorRole: "impl", Inputs: []pipeline.ValueDecl{},
		Stages: []pipeline.Stage{{
			ID: "debate", Title: "Debate", Objective: "Pick a queue.", Coordination: pipeline.CoordinationThinkTank,
			ThinkTank: &pipeline.ThinkTankStage{JudgeRole: "impl", Participants: []pipeline.ThinkTankParticipant{
				{ID: "pro", Role: "impl", Limit: 1}, {ID: "con", Role: "impl", Limit: 1},
			}},
			Inputs: []pipeline.StageInput{}, Outputs: []pipeline.StageOutput{{Name: "decision", Value: "decision", Description: "Synthesis"}},
		}},
	}
	if record, err := srv.pipelineTemplates.Create("deliberate", template); err != nil || !record.Valid {
		t.Fatalf("create template = %+v err=%v", record, err)
	}
	detail, _, err := srv.pipelineMgr.Start(t.Context(), pipeline.StartRequest{
		RequestID: "room-e2e", TemplateID: "deliberate", DisplayName: "Queue choice", Project: "tmpproj", Goal: "Choose a queue",
		ThinkTankAssignments: map[string]pipeline.ThinkTankAssignment{"debate": {
			Participants: map[string]pipeline.RuntimeAssignment{"pro": slot, "con": slot}, Judge: slot,
		}},
		Workspace: workspace,
	})
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	stage, err := srv.stateStore.LatestPipelineStageTask(detail.Run.RunID)
	if err != nil || stage.RoomID == "" {
		t.Fatalf("stage = %+v err=%v", stage, err)
	}
	return detail, stage
}

// FS-21.R42 / TS-09.R54 — a successful reserved launch may cross the
// Stop fence. Reconcile must tear down that generation and retire its turn.
func TestPipelineStopRetiresLateJudgeLaunch(t *testing.T) {
	for _, closeDuringLaunch := range []bool{true, false} {
		name := "outcome before room close"
		if closeDuringLaunch {
			name = "room close before outcome"
		}
		t.Run(name, func(t *testing.T) {
			srv, _, promptLog := activationTestServer(t)
			ctx := t.Context()
			detail, stage := startTestRoomPipeline(t, srv, nil)
			runID, roomID := detail.Run.RunID, stage.RoomID
			ended, err := srv.stateStore.EndThinkTank(roomID)
			if err != nil {
				t.Fatal(err)
			}
			deps := srv.roomDependencies()
			launch := deps.Effects.LaunchReserved
			deps.Effects.LaunchReserved = func(ctx context.Context, id, settings string, placement rooms.Placement, generation string) (string, string) {
				if closeDuringLaunch {
					run, err := srv.pipelineMgr.Stop(ctx, runID, detail.Run.Revision)
					if err != nil || run.Run.State != "stopping" || run.Run.PendingAction != "cleanup_run" {
						t.Fatalf("cleanup settled before launch: %+v, %v", run.Run, err)
					}
				} else {
					fenceTestRoomRun(t, srv, runID)
				}
				name, refusal := launch(ctx, id, settings, placement, generation)
				if refusal != "" || srv.registry.Generation(id) != generation {
					t.Fatalf("judge did not launch under %q: %q", generation, refusal)
				}
				return name, refusal
			}
			owner := rooms.New(deps)
			if !owner.Progress(ctx, ended) {
				t.Fatal("judge launch outcome was not recorded")
			}
			launched, err := srv.stateStore.ReadThinkTank(roomID)
			if err != nil {
				t.Fatal(err)
			}
			if launched.Room.JudgeStatus != state.ThinkTankJudgeNone {
				t.Errorf("launch outcome exposed judge work behind the Stop fence: %q", launched.Room.JudgeStatus)
			}
			judge := launched.Members[len(launched.Members)-1]
			if !judge.StopTeardown || judge.LaunchGeneration == "" {
				t.Fatalf("late judge lost its teardown obligation: %+v", judge)
			}
			if err := srv.pipelineMgr.Reconcile(ctx, runID); err != nil {
				t.Fatal(err)
			}
			run, err := srv.stateStore.ReadPipelineRun(runID)
			if err != nil || run.State != "stopped" || run.PendingAction != "" {
				t.Fatalf("cleanup did not settle: %+v, %v", run, err)
			}
			srv.progressThinkTanks(ctx)
			assertClosedRoomJudge(t, srv, ended.Room, judge.AgentID, promptLog, false)
		})
	}
}

// TS-14.R20 — a sweep can hold a valid selection across the Stop fence.
// Exercise that snapshot before room closure and again after cleanup.
func TestPipelineStopFencesStaleJudgeResume(t *testing.T) {
	t.Run("fenced before resume", func(t *testing.T) {
		testPipelineStopFencesJudgeResume(t, false, false)
	})
	t.Run("fenced during resume", func(t *testing.T) {
		testPipelineStopFencesJudgeResume(t, true, false)
	})
	t.Run("private work reached the resumed judge", func(t *testing.T) {
		testPipelineStopFencesJudgeResume(t, true, true)
	})
}

func testPipelineStopFencesJudgeResume(t *testing.T, fenceAfterResume, private bool) {
	t.Helper()
	srv, _, promptLog := activationTestServer(t)
	if private {
		t.Setenv("FAKEACP_SCENARIO", "hold_turn")
		t.Setenv("FAKEACP_HOLD_FILE", filepath.Join(t.TempDir(), "hold"))
	}
	ctx := t.Context()
	detail, stage := startTestRoomPipeline(t, srv, nil)
	ended, err := srv.stateStore.EndThinkTank(stage.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	srv.rooms.ProgressRoom(ctx, stage.RoomID)
	selected, err := srv.stateStore.ReadThinkTank(stage.RoomID)
	if err != nil || selected.Room.JudgeStatus != state.ThinkTankJudgeStarting {
		t.Fatalf("judge launch did not leave a turn to dispatch: %q, %v", selected.Room.JudgeStatus, err)
	}
	id := selected.Room.JudgeAgentID
	stopForRoom(t, srv, id)
	deps := srv.roomDependencies()
	resumed := false
	resume := deps.Effects.Resume
	deps.Effects.Resume = func(ctx context.Context, id string, before, after func() error) *runtime.APIError {
		return resume(ctx, id, before, func() error {
			resumed = true
			if fenceAfterResume {
				if _, err := srv.stateStore.ReadRunning(id); err != nil {
					t.Fatalf("provider resume did not register the judge: %v", err)
				}
				if private {
					if _, err := srv.registry.SendPromptOrHold(ctx, id, "private follow-up"); err != nil {
						t.Fatal(err)
					}
					waitPrompts(t, promptLog, 1)
				}
				fenceTestRoomRun(t, srv, detail.Run.RunID)
			}
			return after()
		})
	}
	if !fenceAfterResume {
		fenceTestRoomRun(t, srv, detail.Run.RunID)
	}
	owner := rooms.New(deps)
	owner.Progress(ctx, selected)
	if resumed != fenceAfterResume {
		t.Errorf("provider resume reached activation callback = %v, want %v", resumed, fenceAfterResume)
	}
	if _, err := srv.stateStore.ReadRunning(id); !private && !errors.Is(err, state.ErrNotFound) {
		t.Errorf("stale selection resumed the judge before room close: %v", err)
	}
	if err := srv.pipelineMgr.Reconcile(ctx, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	srv.rooms.Progress(ctx, selected)
	srv.progressThinkTanks(ctx)
	assertClosedRoomJudge(t, srv, ended.Room, id, promptLog, private)
}

func fenceTestRoomRun(t *testing.T, srv *Server, runID string) {
	t.Helper()
	run, err := srv.stateStore.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	// Commit the same fence as Manager.Stop so the test controls when cleanup
	// first reaches the room.
	_, err = srv.stateStore.UpdatePipelineRunCAS(runID, run.Revision, state.PipelineRunUpdate{
		State: "stopping", PendingAction: "cleanup_run", CurrentStageID: run.CurrentStageID, MarkRoomTeardown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertClosedRoomJudge(t *testing.T, srv *Server, original state.ThinkTank, id, promptLog string, private bool) {
	t.Helper()
	room, err := srv.stateStore.ReadThinkTank(original.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	judge := room.Members[len(room.Members)-1]
	sameEndTime := room.Room.EndedAt != nil && original.EndedAt != nil && room.Room.EndedAt.Equal(*original.EndedAt)
	if judge.AgentID != id || judge.StopTeardown || room.Room.JudgeStatus != state.ThinkTankJudgeNone ||
		room.Room.EndReason != original.EndReason || !sameEndTime || len(room.Attempts) != 0 {
		t.Errorf("stopped room retained judge work or changed its End: room=%+v judge=%+v attempts=%v", room.Room, judge, room.Attempts)
	}
	_, err = srv.stateStore.ReadRunning(id)
	wantPrompts := 0
	if private {
		wantPrompts = 1
		if err != nil || !srv.registry.Owns(id) {
			t.Errorf("private judge turn lost its running agent: %v", err)
		}
	} else if !errors.Is(err, state.ErrNotFound) || srv.registry.Owns(id) {
		t.Errorf("judge still running after Stop and sweep: %v", err)
	}
	if got := promptCount(t, promptLog); got != wantPrompts {
		t.Errorf("provider received %d prompts, want %d", got, wantPrompts)
	}
}

// TS-09.R54 / FS-21.R42 — a completed setup runtime may take private work
// under its original generation. Replayed Stop closes the room without
// stopping that turn; only a launch claimed across Stop is torn down.
func TestPipelineStopRoomPreservesPrivateTurnOnSameGeneration(t *testing.T) {
	srv, _, ids, _ := thinkTankTestServer(t)
	agents := strings.Split(ids, ",")
	agent := agents[0]
	room := createTestRoom(t, srv, agents, 1)
	generation := srv.registry.Generation(agent)
	if _, err := srv.stateStore.DB().Exec(`UPDATE think_tanks SET pipeline_run_id = 'pr_stop' WHERE room_id = ?`, room); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE think_tank_members SET launch_generation = ? WHERE room_id = ? AND agent_id = ?`, generation, room, agent); err != nil {
		t.Fatal(err)
	}
	before, err := srv.stateStore.ReadThinkTank(room)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.StopRoom(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	after, err := srv.stateStore.ReadThinkTank(room)
	if err != nil || after.Room.Revision == before.Room.Revision {
		t.Fatalf("room did not close: %+v err=%v", after.Room, err)
	}
	if err := srv.StopRoom(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	replayed, _ := srv.stateStore.ReadThinkTank(room)
	if replayed.Room.Revision != after.Room.Revision {
		t.Fatalf("idempotent close changed room revision: %d -> %d", after.Room.Revision, replayed.Room.Revision)
	}
	if _, err := srv.stateStore.ReadRunning(agent); err != nil {
		t.Fatalf("ready participant runtime stopped: %v", err)
	}
	if _, err := srv.registry.SendPromptOrHold(context.Background(), agent, "private follow-up"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE think_tank_members SET stop_teardown = 1 WHERE room_id = ? AND agent_id = ?`, room, agent); err != nil {
		t.Fatal(err)
	}
	assertTeardown := func(want bool) {
		t.Helper()
		var marked bool
		err := srv.stateStore.DB().QueryRow(`SELECT stop_teardown FROM think_tank_members WHERE room_id = ? AND agent_id = ?`, room, agent).Scan(&marked)
		if err != nil || marked != want {
			t.Fatalf("teardown marker = %v, want %v, err=%v", marked, want, err)
		}
	}
	if !srv.claimLifecycle(agent) {
		t.Fatal("could not claim lifecycle for the blocked teardown")
	}
	stopErr := srv.StopRoom(context.Background(), room)
	srv.releaseLifecycle(agent)
	if stopErr == nil {
		t.Fatal("teardown reported success while the lifecycle was claimed")
	}
	assertTeardown(true)
	if err := srv.StopRoom(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	assertTeardown(false)
	if _, err := srv.stateStore.ReadRunning(agent); err != nil {
		t.Fatalf("private same-generation turn stopped: %v", err)
	}
}
