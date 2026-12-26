package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Starting, ending or registering an execution outside the lifecycle owner is
// how origins drifted apart before (TS-01.R48, R56). A new launch or wake path
// calls the owner's claimed operations. Registry.Shutdown stays with Server.
func TestExecutionControlHasOneOwner(t *testing.T) {
	controls := map[string]bool{
		"registry.Launch": true, "registry.Resume": true, "registry.Stop": true, "registry.StopGuardedIdle": true,
		"terminal.Stop": true, "runtime.StopRecordedProcess": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	owned := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			owner := false
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil {
				if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
					id, ok := star.X.(*ast.Ident)
					owner = ok && id.Name == "agentLifecycle"
				}
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				var receiver string
				switch x := sel.X.(type) {
				case *ast.SelectorExpr:
					receiver = x.Sel.Name
				case *ast.Ident:
					receiver = x.Name
				}
				control := receiver + "." + sel.Sel.Name
				switch {
				case !controls[control]:
				case owner:
					owned[control] = true
				default:
					t.Errorf("%s uses %s outside agentLifecycle", path, control)
				}
				return true
			})
		}
	}
	for control := range controls {
		if !owned[control] {
			t.Errorf("agentLifecycle no longer uses %s; update this inventory", control)
		}
	}
	lifecycle := reflect.TypeFor[agentLifecycle]()
	for i := range lifecycle.NumField() {
		if field := lifecycle.Field(i); field.Type == reflect.TypeFor[*Server]() {
			t.Errorf("agentLifecycle.%s gives the owner all of Server", field.Name)
		}
	}
}
