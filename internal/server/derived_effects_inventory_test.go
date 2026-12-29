package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestDerivedEffectsAndBoundedPasses enumerates each control effect that follows
// a commit with the periodic pass that recomputes it from durable rows, and each
// bounded pass with its progress rule (TS-01.R49). A post-commit call may wake
// a pass but carries no meaning of its own, so removing a pass from its loop, or
// a cursor from its pass, is the regression this guards.
func TestDerivedEffectsAndBoundedPasses(t *testing.T) {
	funcs := compositionFuncFacts(t, ".", "../pipeline", "../agentlife")
	for _, tc := range []struct {
		effect, loop, pass, reads string
		// cursor is the field the pass advances for every visited row; empty
		// when each visited row instead changes or gets a later due time.
		cursor string
	}{
		{"park the dependents of a parked task", "server.runTaskDispatcher", "server.reconcileParkedTaskSources", "ParkedTaskSourcesAfter", "parkedTaskAfter"},
		{"rediscover rooms with pending work", "server.startThinkTanks", "server.dispatchThinkTanks", "ListActiveThinkTankRooms", ""},
		{"retry retained room failures", "server.dispatchThinkTanks", "server.retryThinkTankFailures", "failThinkTankAttempt", ""},
		{"project a room phase onto its run", "server.startThinkTanks", "server.syncPipelineRoomPhases", "SyncRoomPhase", "roomPhaseAfter"},
		{"accept a published synthesis after a missed kick", "server.startThinkTanks", "pipeline.AcceptRoomOutputs", "PendingThinkTankStageOutputs", ""},
		{"release a runtime after a reported or yielded turn", "server.runTaskDispatcher", "server.reconcileDueTaskCleanup", "DueTaskCleanup", "dueAfter"},
		{"visit due quota intents on the task tick", "server.runTaskDispatcher", "server.dispatchQuotaContinuations", "", ""},
		{"advance the quota admission cursor", "server.dispatchQuotaContinuations", "server.dispatchDueQuota", "DueQuotaIntentsAfter", "quotaDueAfter"},
		{"repair quota continuation receipts", "server.runTaskDispatcher", "server.repair", "PendingQuotaNotices", "repairAfter"},
		{"visit ready tasks on the task tick", "server.runTaskDispatcher", "server.dispatchReadyTasks", "", ""},
		{"start a ready task", "server.dispatchReadyTasks", "server.dispatchReady", "ReadyTasksAfter", "after"},
		{"visit pending formulations on the follow-up tick", "server.startFollowUpWorker", "server.dispatchFollowUpGenerations", "", ""},
		{"formulate a pending follow-up", "server.dispatchFollowUpGenerations", "server.dispatch", "PendingFollowUpGenerations", "pendingAfter"},
		{"make an abandoned formulation retryable", "server.dispatch", "server.retryAbandoned", "abandon", ""},
		{"settle a refused unstarted quota claim", "server.dispatchQuotaContinuations", "server.retryUnstarted", "resettleUnstarted", ""},
		{"settle a refused live task start", "server.recoverStartingTasks", "server.retryTaskStarts", "retryTaskStart", ""},
		{"recover a missed stage stall", "server.runTaskDispatcher", "server.recoverMissedStageStalls", "", "pipelineRecoveryAfter"},
	} {
		t.Run(tc.effect, func(t *testing.T) {
			loop, pass := funcs[tc.loop], funcs[tc.pass]
			if loop == nil || pass == nil {
				t.Fatalf("loop %s or pass %s not found", tc.loop, tc.pass)
			}
			_, passName, _ := strings.Cut(tc.pass, ".")
			if !loop.calls[passName] {
				t.Errorf("%s does not run %s", tc.loop, tc.pass)
			}
			if tc.reads != "" && !pass.calls[tc.reads] {
				t.Errorf("%s does not recompute from %s", tc.pass, tc.reads)
			}
			if tc.cursor != "" && !pass.assigns[tc.cursor] {
				t.Errorf("%s does not advance its cursor %s", tc.pass, tc.cursor)
			}
		})
	}
}

// This inventory pins invocation order, including the room loop's independent
// output pass and the exit hook's task-before-room order (TS-01.R76–R77).
// Runtime completion and shutdown races are covered through the live paths.
func TestCompositionInvocationOrder(t *testing.T) {
	funcs := compositionFuncFacts(t, ".", "../agentlife")
	for _, tc := range []struct {
		pkg, function string
		order         []string
	}{
		{"server", "New", []string{"newRoomTurnService", "recoverAttachmentStorage", "SetHistoryPublisher", "SetEventSink", "quotaContinuation.confirmProgress", "SetExitHook"}},
		{"server", "settleOutcome", []string{"continuation.confirmSuccess", "ResolveQuota", "HoldQuota", "HoldQuotaManualTurn"}},
		{"server", "observeInterruption", []string{"lockPolicy", "ObserveOwnedQuota", "retireCapture", "ReadThinkTank", "publishRoom"}},
		{"server", "repair", []string{"retryRefusedStarts", "PendingQuotaNotices"}},
		{"server", "recoverQuotaAtStartup", []string{"RecoverQuotaClaims", "repair"}},
		{"server", "recoverAndPublish", []string{
			"execution.RecoverIncompleteLaunches", "recoverEdits", "startReconciliationSweep",
			"quotaContinuation.recoverQuotaAtStartup", "RecoverMailActivations",
			"reconcileRemovingWorkspaces", "recoverTasks", "recoverThinkTanks", "Startup", "OnReady",
		}},
		{"agentlife", "RecoverIncompleteLaunches", []string{"RecoverTerminalStarts", "recoverTerminalSwitches"}},
		{"server", "recoverThinkTanks", []string{"RecoverThinkTanks", "ListActivePipelineRuns", "SyncRoomPhase"}},
		{"server", "runTaskDispatcher", []string{
			"quotaContinuation.repair", "dispatchQuotaContinuations", "taskCleanup.reconcileDueTaskCleanup",
			"ReconcilePending", "recoverMissedStageStalls", "reconcileTaskWaits",
			"reconcileParkedTaskSources", "resolveDueTimeArms", "processDueSchedules",
			"recoverStartingTasks", "continueQueuedInput", "dispatchReadyTasks",
		}},
		{"server", "recoverTasks", []string{"DiscardDependencyActivations", "taskCleanup.reconcileDueTaskCleanup", "TasksInStates", "taskStartRecovery.recover", "TasksInStates", "taskProgress.reconcileTaskWaits"}},
		{"server", "startThinkTanks", []string{"dispatchThinkTanks", "syncPipelineRoomPhases", "AcceptRoomOutputs"}},
		{"server", "shutdownAgents", []string{"quiesceLifecycle", "registry.Shutdown", "execution.CloseAgentRegistrations"}},
		{"server", "handleAgentExit", []string{
			"execution.RetireExitedRegistration", "interruptTaskOnExit", "interruptThinkTankOnExit", "clearPermissionTools", "ClearPermissionAttention",
		}},
	} {
		t.Run(tc.function, func(t *testing.T) {
			facts := funcs[tc.pkg+"."+tc.function]
			if facts == nil {
				t.Fatalf("composition boundary %s not found", tc.function)
			}
			var got []string
			for _, call := range facts.callOrder {
				if slices.Contains(tc.order, call) {
					got = append(got, call)
				}
			}
			if !slices.Equal(got, tc.order) {
				t.Errorf("invocations = %v, want %v", got, tc.order)
			}
		})
	}
}

type funcFacts struct {
	calls, assigns map[string]bool
	callOrder      []string
}

func compositionFuncFacts(t *testing.T, dirs ...string) map[string]*funcFacts {
	t.Helper()
	var paths []string
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, files...)
	}
	out := map[string]*funcFacts{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(path) != "." {
			const serverImport = "github.com/AsaphNoam/Chuck/internal/server"
			for _, imp := range file.Imports {
				importPath, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				if importPath == serverImport || strings.HasPrefix(importPath, serverImport+"/") {
					t.Errorf("%s: application code imports %s (TS-01.R75)", path, importPath)
				}
			}
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			facts := &funcFacts{calls: map[string]bool{}, assigns: map[string]bool{}}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					var called string
					switch fun := n.Fun.(type) {
					case *ast.SelectorExpr:
						called = fun.Sel.Name
						if receiver, ok := fun.X.(*ast.SelectorExpr); ok {
							facts.callOrder = append(facts.callOrder, receiver.Sel.Name+"."+called)
						}
					case *ast.Ident:
						called = fun.Name
					}
					if called != "" {
						facts.calls[called] = true
						facts.callOrder = append(facts.callOrder, called)
					}
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok {
							facts.assigns[sel.Sel.Name] = true
						}
					}
				}
				return true
			})
			out[file.Name.Name+"."+fn.Name.Name] = facts
		}
	}
	return out
}
