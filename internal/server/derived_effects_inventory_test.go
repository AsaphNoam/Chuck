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
	checkApplicationImports(t, "../pipeline", "../agentlife", "../rooms", "../tasks", "../quota", "../followups", "../submission")
	funcs := compositionFuncFacts(t)
	for _, tc := range []struct {
		effect, loop, pass, reads string
		// cursor is the field the pass advances for every visited row; empty
		// when each visited row instead changes or gets a later due time.
		cursor string
	}{
		{"park the dependents of a parked task", "server.Server.runTaskDispatcher", "tasks.taskProgression.ReconcileParkedTaskSources", "state.Store.ParkedTaskSourcesAfter", "parkedTaskAfter"},
		{"rediscover rooms with pending work", "server.Server.startThinkTanks", "rooms.Owner.Dispatch", "state.Store.ListActiveThinkTankRooms", ""},
		{"release an annotation recipient after a refused release", "server.Server.startThinkTanks", "server.Server.retryAnnotationReleases", "state.Store.ReleaseThinkTankAnnotationLaunch", ""},
		{"interrupt a task after a refused exit write", "tasks.Owner.RetryStarts", "tasks.Owner.retryTaskExits", "tasks.Owner.settleTaskExit", ""},
		{"retry retained room failures", "rooms.Owner.Dispatch", "rooms.roomTurnService.RetryFailures", "rooms.roomTurnService.failThinkTankAttempt", ""},
		{"project a room phase onto its run", "server.Server.startThinkTanks", "server.Server.syncPipelineRoomPhases", "pipeline.Manager.SyncRoomPhase", "roomPhaseAfter"},
		{"accept a published synthesis after a missed kick", "server.Server.startThinkTanks", "pipeline.Manager.AcceptRoomOutputs", "state.Store.PendingThinkTankStageOutputs", ""},
		{"release a runtime after a reported or yielded turn", "server.Server.runTaskDispatcher", "tasks.taskCleanup.ReconcileDueTaskCleanup", "state.Store.DueTaskCleanup", "dueAfter"},
		{"visit due quota intents on the task tick", "server.Server.runTaskDispatcher", "quota.Owner.Dispatch", "", ""},
		{"advance the quota admission cursor", "quota.Owner.Dispatch", "quota.quotaDueDispatch.dispatchDueQuota", "state.Store.DueQuotaIntentsAfter", "quotaDueAfter"},
		{"repair quota continuation receipts on the task tick", "server.Server.runTaskDispatcher", "quota.Owner.Repair", "", ""},
		{"repair quota continuation receipts", "quota.Owner.Repair", "quota.quotaContinuationSettlement.repair", "state.Store.PendingQuotaNotices", "repairAfter"},
		{"fence interrupted formulations before worker admission", "server.Server.startFollowUpWorker", "followups.Generation.RecoverInterrupted", "state.Store.InterruptFollowUpGenerations", ""},
		{"visit ready tasks on the task tick", "server.Server.runTaskDispatcher", "server.Server.dispatchReadyTasks", "", ""},
		{"start a ready task", "server.Server.dispatchReadyTasks", "tasks.taskAdmission.DispatchReady", "state.Store.ReadyTasksAfter", "after"},
		{"visit pending formulations on the follow-up tick", "server.Server.startFollowUpWorker", "server.Server.dispatchFollowUpGenerations", "", ""},
		{"formulate a pending follow-up", "server.Server.dispatchFollowUpGenerations", "followups.Generation.Dispatch", "state.Store.PendingFollowUpGenerations", "pendingAfter"},
		{"make an abandoned formulation retryable", "followups.Generation.Dispatch", "followups.Generation.retryAbandoned", "followups.Generation.abandon", ""},
		{"start exact-session cleanup on the quota tick", "quota.Owner.Dispatch", "quota.quotaCheckSettlement.startCleanup", "", ""},
		{"visit exact-session cleanup references", "quota.quotaCheckSettlement.startCleanup", "quota.quotaCheckSettlement.cleanup", "state.Store.PendingQuotaCheckCleanupsAfter", "cleanupCursor"},
		{"settle a refused unstarted quota claim", "quota.Owner.Dispatch", "quota.quotaDueDispatch.retryUnstarted", "quota.quotaDueDispatch.resettleUnstarted", ""},
		{"retry interrupted and refused task starts", "server.Server.recoverStartingTasks", "tasks.Owner.RetryStarts", "", ""},
		{"settle a refused live task start", "tasks.Owner.RetryStarts", "tasks.taskProgression.retryTaskStarts", "tasks.taskProgression.retryTaskStart", ""},
		{"recover a missed stage stall", "server.Server.runTaskDispatcher", "server.Server.recoverMissedStageStalls", "", "pipelineRecoveryAfter"},
	} {
		t.Run(tc.effect, func(t *testing.T) {
			loop, pass := funcs[tc.loop], funcs[tc.pass]
			if loop == nil || pass == nil {
				t.Fatalf("loop %s or pass %s not found", tc.loop, tc.pass)
			}
			if !loop.calls[tc.pass] {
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
	funcs := compositionFuncFacts(t)
	for _, tc := range []struct {
		function string
		order    []string
	}{
		{"server.New", []string{"rooms.New", "server.Server.newQuotaOwner", "tasks.New", "messaging.Server.SetTaskWaitRegistration", "server.Server.recoverAttachmentStorage", "runtime.Registry.SetTaskTurnPreparer", "runtime.Registry.SetHistoryPublisher", "runtime.Registry.SetEventSink", "quota.Owner.ConfirmProgress", "runtime.Registry.SetExitHook"}},
		{"quota.quotaTurnSettlement.settleOutcome", []string{"quota.quotaContinuationSettlement.confirmSuccess", "state.Store.ResolveQuota", "state.Store.HoldQuota", "state.Store.HoldQuotaManualTurn"}},
		{"quota.quotaTurnSettlement.observeInterruption", []string{"quota.quotaTurnSettlement.lockPolicy", "state.Store.ObserveOwnedQuota", "quota.quotaTurnSettlement.retireCapture", "state.Store.ReadThinkTank", "quota.quotaTurnSettlement.publishRoom"}},
		{"quota.quotaContinuationSettlement.repair", []string{"quota.quotaContinuationSettlement.retryRefusedStarts", "state.Store.PendingQuotaNotices"}},
		{"quota.Owner.Recover", []string{"quota.quotaContinuationSettlement.recoverQuotaAtStartup"}},
		{"quota.quotaContinuationSettlement.recoverQuotaAtStartup", []string{"state.Store.RecoverQuotaClaims", "quota.quotaContinuationSettlement.repair"}},
		{"server.Server.recoverAndPublish", []string{
			"agentlife.Owner.RecoverIncompleteLaunches", "server.Server.recoverEdits", "server.Server.startReconciliationSweep",
			"quota.Owner.Recover", "state.Store.RecoverMailActivations",
			"server.workspaceOperations.reconcileRemovingWorkspaces", "tasks.Owner.RecoverTasks", "server.Server.recoverThinkTanks", "pipeline.Manager.Startup", "server.Server.OnReady",
		}},
		{"agentlife.Owner.RecoverIncompleteLaunches", []string{"agentlife.Owner.RecoverTerminalStarts", "agentlife.Owner.recoverTerminalSwitches"}},
		{"server.Server.recoverThinkTanks", []string{"state.Store.RecoverThinkTanks", "state.Store.ListActivePipelineRuns", "pipeline.Manager.SyncRoomPhase"}},
		{"server.Server.runTaskDispatcher", []string{
			"quota.Owner.Repair", "quota.Owner.Dispatch", "tasks.taskCleanup.ReconcileDueTaskCleanup",
			"pipeline.Manager.ReconcilePending", "server.Server.recoverMissedStageStalls", "tasks.taskProgression.ReconcileTaskWaits",
			"tasks.taskProgression.ReconcileParkedTaskSources", "server.Server.resolveDueTimeArms", "server.Server.processDueSchedules",
			"server.Server.recoverStartingTasks", "server.Server.continueQueuedInput", "server.Server.dispatchReadyTasks",
		}},
		// Both the initial fence and its retry must precede new claims.
		{"server.Server.startFollowUpWorker", []string{
			"followups.Generation.RecoverInterrupted", "followups.Generation.RecoverInterrupted", "server.Server.dispatchFollowUpGenerations",
		}},
		{"followups.Generation.AdmitSidecar", []string{"followups.Generation.admitSidecar"}},
		{"followups.Generation.admitSidecar", []string{"state.Store.ReadFollowUp"}},
		{"followups.Worker.Run", []string{"followups.Formulation.Publish", "followups.Formulation.Publish"}},
		{"followups.Revisit.Execute", []string{"state.Store.FollowUpRevisit", "followups.Revisit.AcceptRevisit", "followups.Revisit.run"}},
		// Check replay and receipt ownership before each runtime admission.
		{"submission.Send.Submit", []string{
			"state.Store.ChatMessageReceipt", "state.Store.ClaimAttachmentRecovery", "state.Store.ChatMessageReceipt",
			"submission.Send.AdmitConversation", "state.Store.CreateAttachmentReceipt",
			"submission.Send.SendMessage", "submission.Send.Wake", "submission.Send.SendMessage",
		}},
		{"submission.Promotion.Submit", []string{
			"submission.Promotion.HeldMessage", "state.Store.AttachmentReceipt", "submission.Promotion.SteerMessage", "submission.SteerReceipts.finish",
		}},
		{"submission.TypedSteer.Submit", []string{
			"submission.TypedSteer.prepare", "submission.TypedSteer.SteerMessage", "submission.SteerReceipts.finish",
		}},
		{"submission.SendNow.Submit", []string{
			"submission.SendNow.replayReceipt", "state.Store.CheckSendNowID", "submission.SendNow.AdmitHead",
			"submission.SendNow.replayReceipt", "state.Store.CheckSendNowID", "submission.SendNow.PublishRecoveryChanged",
		}},
		{"tasks.Owner.WaitForTasks", []string{"state.Store.WaitForTasks"}},
		{"tasks.Owner.RetryStarts", []string{"tasks.taskStartRecovery.retry", "tasks.taskProgression.retryTaskStarts", "tasks.Owner.retryTaskExits"}},
		{"tasks.Owner.CancelTask", []string{"tasks.Owner.LockStart", "state.Store.CancelTask", "tasks.taskCleanup.Finish", "tasks.taskProgression.EvaluateTaskResult", "tasks.Effects.Publish", "tasks.Owner.Reread"}},
		{"tasks.Owner.RecoverTasks", []string{"state.Store.DiscardDependencyActivations", "tasks.taskCleanup.ReconcileDueTaskCleanup", "state.Store.TasksInStates", "tasks.taskStartRecovery.RecoverStart", "state.Store.TasksInStates", "tasks.taskProgression.ReconcileTaskWaits"}},
		{"server.Server.startThinkTanks", []string{"server.Server.retryAnnotationReleases", "rooms.Owner.Dispatch", "server.Server.syncPipelineRoomPhases", "pipeline.Manager.AcceptRoomOutputs"}},
		{"rooms.Owner.Dispatch", []string{"rooms.roomTurnService.RetryFailures", "state.Store.ListActiveThinkTankRooms", "rooms.Owner.requestVisits", "rooms.Owner.claimThinkTankRoom", "rooms.Owner.claimThinkTankRoom", "rooms.Owner.visitThinkTankRoom"}},
		{"rooms.Owner.visitThinkTankRoom", []string{"rooms.Owner.releaseThinkTankRoom", "rooms.Owner.ProgressRoom"}},
		{"server.Server.interruptThinkTankOnExit", []string{"rooms.roomTurnService.OnExit", "server.Server.kickThinkTanks"}},
		{"rooms.roomTurnService.BeginTurn", []string{"state.Store.BeginThinkTankAttempt", "rooms.roomTurnService.beginThinkTankCapture"}},
		{"server.Server.finishThinkTankTurn", []string{"rooms.roomTurnService.Settle", "server.Server.publishThinkTankUpdate", "pipeline.Manager.AcceptRoomOutput"}},
		{"rooms.roomProgression.StopPipelineRoom", []string{"state.Store.ClosePipelineThinkTank", "rooms.Effects.CancelTurn", "rooms.Effects.StopOwned", "state.Store.ClearThinkTankStopTeardown"}},
		{"server.Server.shutdownAgents", []string{"server.Server.quiesceLifecycle", "runtime.Registry.Shutdown", "agentlife.Owner.CloseAgentRegistrations"}},
		{"server.Server.handleAgentExit", []string{
			"agentlife.Owner.RetireExitedRegistration", "tasks.Owner.InterruptTaskOnExit", "server.Server.interruptThinkTankOnExit", "server.Server.clearPermissionTools", "pipeline.Manager.ClearPermissionAttention",
		}},
	} {
		t.Run(tc.function, func(t *testing.T) {
			facts := funcs[tc.function]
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

// Keep checking imports in all production files, including files selected
// only by another platform or build tag.
func checkApplicationImports(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				importPath, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				serverImport := inventoryModule + "server"
				if importPath == serverImport || strings.HasPrefix(importPath, serverImport+"/") {
					t.Errorf("%s: application code imports %s (TS-01.R75)", path, importPath)
				}
			}
		}
	}
}

func compositionFuncFacts(t *testing.T) map[string]*funcFacts {
	t.Helper()
	out := map[string]*funcFacts{}
	for _, pkg := range inventoryPackages(t) {
		for _, file := range pkg.files {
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
						switch fun := ast.Unparen(n.Fun).(type) {
						case *ast.SelectorExpr:
							called = inventorySelection(pkg.info, fun)
						case *ast.Ident:
							called = inventoryObject(pkg.info.Uses[fun])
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
				out[inventoryObject(pkg.info.Defs[fn.Name])] = facts
			}
		}
	}
	return out
}
