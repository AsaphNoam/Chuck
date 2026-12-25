package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestDerivedEffectsAndBoundedPasses enumerates each control effect that follows
// a commit with the periodic pass that recomputes it from durable rows, and each
// bounded pass with its progress rule (TS-01.R49). A post-commit call may wake
// a pass but carries no meaning of its own, so removing a pass from its loop, or
// a cursor from its pass, is the regression this guards.
func TestDerivedEffectsAndBoundedPasses(t *testing.T) {
	funcs := serverFuncFacts(t)
	for _, tc := range []struct {
		effect, loop, pass, reads string
		// cursor is the field the pass advances for every visited row; empty
		// when each visited row instead changes or gets a later due time.
		cursor string
	}{
		{"park the dependents of a parked task", "runTaskDispatcher", "reconcileParkedTaskSources", "ParkedTaskSourcesAfter", "parkedTaskAfter"},
		{"project a room phase onto its run", "startThinkTanks", "syncPipelineRoomPhases", "SyncRoomPhase", "roomPhaseAfter"},
		{"release a runtime after a reported or yielded turn", "runTaskDispatcher", "reconcileTaskCleanup", "DueTaskCleanup", ""},
		{"continue a due quota intent", "runTaskDispatcher", "dispatchQuotaContinuations", "DueQuotaIntentsAfter", "quotaDueAfter"},
		{"start a ready task", "runTaskDispatcher", "dispatchReadyTasks", "", "taskSweepAfter"},
		{"recover a missed stage stall", "runTaskDispatcher", "recoverMissedStageStalls", "", "pipelineRecoveryAfter"},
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
	funcs := serverFuncFacts(t)
	for _, tc := range []struct {
		function string
		order    []string
	}{
		{"New", []string{"recoverAttachmentStorage", "SetHistoryPublisher", "SetEventSink", "SetExitHook"}},
		{"recoverAndPublish", []string{
			"recoverIncompleteLaunches", "recoverEdits", "startReconciliationSweep",
			"RecoverQuotaClaims", "repairQuotaNotices", "RecoverMailActivations",
			"reconcileRemovingWorkspaces", "recoverTasks", "recoverThinkTanks", "Startup", "OnReady",
		}},
		{"recoverThinkTanks", []string{"RecoverThinkTanks", "ListActivePipelineRuns", "SyncRoomPhase"}},
		{"runTaskDispatcher", []string{
			"repairQuotaNotices", "dispatchQuotaContinuations", "reconcileTaskCleanup",
			"ReconcilePending", "recoverMissedStageStalls", "reconcileTaskWaits",
			"reconcileParkedTaskSources", "resolveDueTimeArms", "processDueSchedules",
			"recoverStartingTasks", "continueQueuedInput", "dispatchReadyTasks",
		}},
		{"startThinkTanks", []string{"dispatchThinkTanks", "syncPipelineRoomPhases", "AcceptRoomOutputs"}},
		{"handleAgentExit", []string{
			"interruptTaskOnExit", "interruptThinkTankOnExit", "clearPermissionTools", "ClearPermissionAttention",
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

func serverFuncFacts(t *testing.T) map[string]*funcFacts {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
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
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || (fn.Recv == nil && fn.Name.Name != "New") {
				continue
			}
			facts := &funcFacts{calls: map[string]bool{}, assigns: map[string]bool{}}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
						facts.calls[sel.Sel.Name] = true
						facts.callOrder = append(facts.callOrder, sel.Sel.Name)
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
			out[fn.Name.Name] = facts
		}
	}
	return out
}
