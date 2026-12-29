package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// adapterGate holds every adapter process at startup until it is opened, so a
// test can act while a launch is in flight.
type adapterGate struct{ started, open string }

func gateAdapter(t *testing.T, srv *Server) adapterGate {
	t.Helper()
	dir := t.TempDir()
	gate := adapterGate{started: filepath.Join(dir, "started"), open: filepath.Join(dir, "open")}
	wrapper := filepath.Join(dir, "adapter")
	script := fmt.Sprintf("#!/bin/sh\necho $$ >> '%s'\nwhile [ ! -e '%s' ]; do sleep 0.02; done\nexec '%s' \"$@\"\n",
		gate.started, gate.open, buildFakeACP(t))
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	srv.registry.Chat().SetCommand(wrapper)
	return gate
}

func (g adapterGate) release(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(g.open, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g adapterGate) hold(t *testing.T) {
	t.Helper()
	for _, path := range []string{g.open, g.started} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func createStandingTemplate(t *testing.T, srv *Server) {
	t.Helper()
	record, err := srv.pipelineTemplates.Create("standing", pipeline.Template{
		Version: 2, Title: "Standing", OrchestratorRole: "impl", Inputs: []pipeline.ValueDecl{},
		Stages: []pipeline.Stage{{ID: "work", Title: "Work", Objective: "Do the work",
			Coordination: pipeline.CoordinationStanding, Inputs: []pipeline.StageInput{}, Outputs: []pipeline.StageOutput{}}},
	})
	if err != nil || !record.Valid {
		t.Fatalf("create template = %+v err=%v", record, err)
	}
}

func startStandingRun(t *testing.T, base string, orchestrator pipeline.RuntimeAssignment) string {
	t.Helper()
	resp, body := post(t, base+"/api/pipeline-runs", startPipelineRequest{StartRequest: pipeline.StartRequest{
		RequestID: "dispatch-lifetime", TemplateID: "standing", Project: "tmpproj", Goal: "Ship it",
		Inputs: map[string]string{}, Orchestrator: orchestrator,
	}})
	var started struct {
		Run pipeline.RunDetail `json:"run"`
	}
	if err := json.Unmarshal(body, &started); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("start run = %d %s err=%v", resp.StatusCode, body, err)
	}
	return started.Run.Run.RunID
}

func currentStageTaskRow(t *testing.T, srv *Server, runID string) state.Task {
	t.Helper()
	stages, err := srv.stateStore.ListPipelineStageTasks(runID)
	if err != nil || len(stages) == 0 {
		t.Fatalf("stage tasks = %+v err=%v", stages, err)
	}
	task, err := srv.stateStore.ReadTask(stages[len(stages)-1].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// waitStage polls the run's current stage task, failing as soon as a start
// attempt is spent. This server has no ticker, so nothing else can retry it.
func waitStage(t *testing.T, srv *Server, runID, what string, done func(state.Task) bool) state.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		task := currentStageTaskRow(t, srv, runID)
		if task.StartAttemptCount != 0 {
			t.Fatalf("waiting for %s: spent %d start attempts, state %s, reason %q", what, task.StartAttemptCount, task.State, task.AttentionReason)
		}
		if done(task) {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %+v", what, task)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// WSL-CLI-1, FS-16.R25, TS-10.R17: each run control returns while the start it
// committed is still launching. The end of that request must not cancel the
// launch or spend one of its attempts.
func TestPipelineControlLaunchOutlivesItsRequest(t *testing.T) {
	for _, action := range []string{"start", "continue", "retry", "replace"} {
		t.Run(action, func(t *testing.T) {
			srv, ts := wakeTestServer(t)
			srv.ownerStallNudgeOff = true // the fake owner never reports
			gate := gateAdapter(t, srv)
			createStandingTemplate(t, srv)
			running := func(task state.Task) bool { return task.State == state.TaskRunning }

			var runID string
			if action == "start" {
				runID = startStandingRun(t, ts.URL, pipeline.RuntimeAssignment{Backend: "claude", Model: "sonnet"})
			} else {
				gate.release(t)
				runID = startStandingRun(t, ts.URL, pipeline.RuntimeAssignment{Backend: "claude", Model: "sonnet"})
				owner := waitStage(t, srv, runID, "the first owner", func(task state.Task) bool {
					return running(task) && !srv.lifecycleInFlight(task.AssignedAgentID)
				}).AssignedAgentID
				waitTurnReleased(t, srv, owner)
				if resp, body := post(t, ts.URL+"/api/sessions/"+owner+"/stop", nil); resp.StatusCode != http.StatusOK {
					t.Fatalf("stop owner = %d %s", resp.StatusCode, body)
				}
				run, err := srv.stateStore.ReadPipelineRun(runID)
				for deadline := time.Now().Add(5 * time.Second); err == nil && run.State != "paused" && time.Now().Before(deadline); {
					time.Sleep(5 * time.Millisecond)
					run, err = srv.stateStore.ReadPipelineRun(runID)
				}
				if err != nil || run.State != "paused" {
					t.Fatalf("stopped owner left run %+v err=%v", run, err)
				}
				gate.hold(t)
				request := map[string]any{"revision": run.Revision}
				if action == "replace" {
					request["orchestrator"] = pipeline.RuntimeAssignment{Backend: "claude", Model: "sonnet"}
				}
				if resp, body := post(t, ts.URL+"/api/pipeline-runs/"+runID+"/"+action, request); resp.StatusCode != http.StatusOK {
					t.Fatalf("%s = %d %s", action, resp.StatusCode, body)
				}
			}

			waitStage(t, srv, runID, "the adapter to start", func(state.Task) bool {
				_, err := os.Stat(gate.started)
				return err == nil
			})
			// The response is already read. Give its cancelled context time to
			// reach a launch that wrongly depends on it.
			time.Sleep(100 * time.Millisecond)
			gate.release(t)
			waitStage(t, srv, runID, "the owner to run", running)
		})
	}
}

// WSL-CLI-1, TS-10.R17: a launch that outlives its request still belongs to the
// server. Shutdown cancels it instead of waiting out the adapter, and leaves
// neither a process nor a claimed runtime.
func TestShutdownCancelsLaunchCommittedByAFinishedRequest(t *testing.T) {
	srv, _ := wakeTestServer(t)
	gate := gateAdapter(t, srv)
	createStandingTemplate(t, srv)
	srv.cfg.Port = freePort(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.cfg.Port)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Start(ctx) }()
	waitFor := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitFor("the server", func() bool {
		resp, err := http.Get(base + "/api/health")
		if err == nil {
			resp.Body.Close()
		}
		return err == nil
	})
	runID := startStandingRun(t, base, pipeline.RuntimeAssignment{Backend: "claude", Model: "sonnet"})
	var pid int
	waitFor("the adapter to start", func() bool {
		raw, _ := os.ReadFile(gate.started)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		return pid > 0
	})

	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(shutdownTimeout - time.Second):
		t.Fatal("shutdown waited for the launch instead of cancelling it")
	}
	waitFor("the adapter to exit", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
	if rows, err := srv.stateStore.ListRunning(); err != nil || len(rows) != 0 {
		t.Fatalf("running agents after shutdown = %+v err=%v", rows, err)
	}
	if task := currentStageTaskRow(t, srv, runID); task.State != state.TaskReady || task.AssignedAgentID != "" {
		t.Fatalf("stage task after shutdown = %+v, want an unclaimed ready task", task)
	}
	// Nothing may be admitted once the server's lifetime has ended.
	srv.dispatchCommittedTasks()
	if task := currentStageTaskRow(t, srv, runID); task.State != state.TaskReady {
		t.Fatalf("dispatch after shutdown admitted the task: %s", task.State)
	}
}

// CANCEL-CHECK-CLI-1, TS-10.R17: shutdown must settle a Codex stage whose
// profile refresh is blocked by another child start in the same process.
func TestShutdownCancelsStageWaitingForCodexProfile(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	srv, _ := wakeTestServer(t)
	gate := gateAdapter(t, srv)
	createStandingTemplate(t, srv)
	srv.cfg.Port = freePort(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.cfg.Port)

	holding := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan error, 1)
	otherProfile := config.CodexProfileDir(t.TempDir())
	go func() {
		holderDone <- config.WithRefreshedCodexProfile(t.Context(), otherProfile, func() error {
			close(holding)
			<-release
			return nil
		})
	}()
	defer func() {
		close(release)
		if err := <-holderDone; err != nil {
			t.Errorf("profile holder: %v", err)
		}
	}()
	select {
	case <-holding:
	case <-time.After(5 * time.Second):
		t.Fatal("profile holder did not reach its child-start callback")
	}

	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	var shutdownErr error
	go func() {
		shutdownErr = srv.Start(ctx)
		close(stopped)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		resp, err := http.Get(base + "/api/health")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server startup: %v", err)
		}
	}
	runID := startStandingRun(t, base, pipeline.RuntimeAssignment{Backend: "codex", Model: "gpt-5.6-sol"})
	admitted := waitStage(t, srv, runID, "the reserved stage to persist its launch identity", func(task state.Task) bool {
		if task.State != state.TaskStarting || task.StartAttemptID == "" {
			return false
		}
		_, err := srv.stateStore.ReadAgent(task.AssignedAgentID)
		return err == nil
	})

	cancel()
	select {
	case <-stopped:
		if shutdownErr != nil {
			t.Fatalf("shutdown: %v", shutdownErr)
		}
	case <-time.After(shutdownTimeout - time.Second):
		t.Fatal("shutdown waited on the held Codex profile")
	}
	if task := currentStageTaskRow(t, srv, runID); task.State != state.TaskReady ||
		task.StartAttemptID != "" || task.StartAttemptCount != 0 || task.RuntimeClaim != "" {
		t.Fatalf("stage after shutdown = %+v, want ready with no reservation or spent attempt", task)
	}
	if _, err := srv.stateStore.ReadAgent(admitted.AssignedAgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("provisional agent survived shutdown: %v", err)
	}
	for _, artifact := range []string{config.CodexProfileDir(srv.configStore.Home()), gate.started} {
		if _, err := os.Stat(artifact); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("launch created %s while profile refresh was blocked: %v", artifact, err)
		}
	}
}

func TestShutdownRetainsStoreUntilAdmittedStartSettles(t *testing.T) {
	srv, _ := wakeTestServer(t)
	srv.cfg.Port = freePort(t)
	task := newLaunchTask(t, srv, "blocked shutdown start")
	release := sync.OnceFunc(srv.tasks.LockStart(task.TaskID))
	closing := make(chan struct{})
	srv.OnClosing = func() error { close(closing); return nil }
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	var shutdownErr error
	go func() {
		shutdownErr = srv.Start(ctx)
		close(stopped)
	}()
	defer func() {
		release()
		cancel()
		<-stopped
	}()

	waitTaskState(t, srv, task.TaskID, state.TaskStarting)
	cancel()
	select {
	case <-closing:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not begin listener shutdown")
	}
	select {
	case <-stopped:
		t.Fatal("server returned before the admitted worker could settle")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case <-stopped:
		if shutdownErr != nil {
			t.Fatalf("shutdown: %v", shutdownErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not return after the admitted worker settled")
	}
	row, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil || row.State != state.TaskReady || row.StartAttemptID != "" || row.StartAttemptCount != 0 {
		t.Fatalf("task after shutdown = %+v, err=%v, want ready without a reservation or spent attempt", row, err)
	}
}

// WSL-CLI-1, TS-10.R17, INV §5: a pass that was already waiting for the sweep
// when shutdown began reserves nothing. Its reservation would outlive the
// process and cost an attempt at the next startup without any launch.
func TestQueuedDispatchPassAdmitsNothingAfterShutdownBegins(t *testing.T) {
	srv, _ := wakeTestServer(t)
	// Give the real admission pass a held reservation boundary. A task
	// created afterward belongs only to the pass queued behind it.
	newLaunchTask(t, srv, "holding admission")
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	srv.beforeTaskAdmission = sync.OnceFunc(func() {
		close(entered)
		<-release
	})
	first := make(chan struct{})
	go func() {
		defer close(first)
		srv.dispatchCommittedTasks()
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first pass never reached admission")
	}
	task := newLaunchTask(t, srv, "queued behind shutdown")
	if task.State != state.TaskReady {
		t.Fatalf("new task = %s, want ready", task.State)
	}
	passed := make(chan struct{})
	go func() {
		defer close(passed)
		srv.dispatchCommittedTasks()
	}()
	srv.cancelLifetime()
	unblock()
	<-first
	<-passed
	srv.tasks.WaitForStarts()
	got, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil || got.State != state.TaskReady || got.Revision != task.Revision {
		t.Fatalf("task after shutdown = %s/%d err=%v, want it untouched at ready/%d", got.State, got.Revision, err, task.Revision)
	}
}

// TS-10.R17: the other half of that exclusion. Shutdown of a real server does
// not begin in the middle of a pass that is still admitting work.
func TestShutdownWaitsForTheDispatchPassInProgress(t *testing.T) {
	srv, _ := wakeTestServer(t)
	srv.cfg.Port = freePort(t)
	newLaunchTask(t, srv, "admitted before shutdown")
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	srv.beforeTaskAdmission = sync.OnceFunc(func() {
		close(entered)
		<-release
	})
	published := make(chan struct{})
	srv.OnReady = func() error { close(published); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Start(ctx) }()
	<-published
	go srv.dispatchCommittedTasks()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("dispatcher never reached admission")
	}
	cancel()
	select {
	case <-srv.lifetime.Done():
		t.Fatal("shutdown began while a pass was admitting")
	case <-time.After(200 * time.Millisecond):
	}
	unblock()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(shutdownTimeout):
		t.Fatal("shutdown did not finish after the pass")
	}
	if srv.lifetime.Err() == nil {
		t.Fatal("shutdown left the server lifetime open")
	}
}

// TS-01.R76 and TS-10.R2: a ready row committed without its immediate kick
// still starts through the real periodic dispatcher after publication.
func TestPublishedDispatcherFindsReadyTaskWithoutKick(t *testing.T) {
	srv, _, promptLog := activationTestServer(t)
	task := newLaunchTask(t, srv, "ready without a kick")
	srv.cfg.Port = freePort(t)
	published := make(chan struct{})
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	srv.OnReady = func() error {
		close(published)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}
	stopped := make(chan struct{})
	var startErr error
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
			if startErr != nil {
				t.Errorf("server: %v", startErr)
			}
		case <-time.After(shutdownTimeout + time.Second):
			t.Error("server did not stop")
		}
	})
	go func() {
		defer close(stopped)
		startErr = srv.Start(ctx)
	}()
	select {
	case <-published:
	case <-stopped:
		t.Fatal("server stopped before readiness")
	case <-time.After(5 * time.Second):
		t.Fatal("server did not reach readiness")
	}
	before, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil || before.State != state.TaskReady || before.Revision != task.Revision {
		t.Fatalf("task before publication = %s/%d, err = %v", before.State, before.Revision, err)
	}
	close(release)
	after := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	if after.AssignedAgentID == "" || after.StartAttemptCount != 0 {
		t.Fatalf("periodic dispatch assignment = %q, failed attempts = %d", after.AssignedAgentID, after.StartAttemptCount)
	}
	waitPrompts(t, promptLog, 1)
}
