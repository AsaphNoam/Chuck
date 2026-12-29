package server

import (
	"go/ast"
	"strings"
	"testing"
)

// Starting, ending or registering an execution outside the lifecycle owner is
// how origins drifted apart before (TS-01.R48, R56). A new launch or wake path
// calls the owner's claimed operations. Registry.Shutdown stays with Server.
func TestExecutionControlHasOneOwner(t *testing.T) {
	controls := map[string]bool{
		"runtime.Registry.Launch": true, "runtime.Registry.Resume": true, "runtime.Registry.Stop": true, "runtime.Registry.StopGuardedIdle": true,
		"runtime/terminal.Runtime.Stop": true, "runtime.StopRecordedProcess": true,
	}
	owned := map[string]bool{}
	packages := inventoryPackages(t)
	for _, name := range []string{"server", "agentlife", "rooms", "tasks", "quota", "followups", "submission"} {
		pkg := packages[name]
		for _, file := range pkg.files {
			for _, decl := range file.Decls {
				label := name
				if fn, ok := decl.(*ast.FuncDecl); ok {
					label = inventoryObject(pkg.info.Defs[fn.Name])
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					control := inventorySelection(pkg.info, sel)
					switch {
					case !controls[control]:
					case strings.HasPrefix(label, "agentlife.Owner."):
						owned[control] = true
					default:
						t.Errorf("%s uses %s outside agentlife.Owner", label, control)
					}
					return true
				})
			}
		}
	}
	for control := range controls {
		if !owned[control] {
			t.Errorf("agentLifecycle no longer uses %s; update this inventory", control)
		}
	}
}
