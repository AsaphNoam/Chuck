package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const inventoryModule = "github.com/AsaphNoam/Chuck/internal/"

type inventoryPackage struct {
	files   []*ast.File
	info    *types.Info
	fileSet *token.FileSet
}

// Use the compiler's export data for dependencies and type-check the
// production files selected by Go for these packages.
var loadInventoryPackages = sync.OnceValues(func() (map[string]inventoryPackage, error) {
	type listedPackage struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
	}
	cmd := exec.Command("go", "list", "-buildvcs=false", "-deps", "-export", "-json", ".", "../agentlife", "../pipeline", "../rooms", "../tasks", "../quota", "../followups", "../submission")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list production packages: %w\n%s", err, stderr.String())
	}
	listed := make(map[string]listedPackage)
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		listed[pkg.ImportPath] = pkg
	}
	fset := token.NewFileSet()
	config := types.Config{
		Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			if export := listed[path].Export; export != "" {
				return os.Open(export)
			}
			return nil, fmt.Errorf("missing export data for %s", path)
		}),
		Sizes: types.SizesFor("gc", runtime.GOARCH),
	}
	packages := make(map[string]inventoryPackage)
	for _, name := range []string{"server", "agentlife", "pipeline", "rooms", "tasks", "quota", "followups", "submission"} {
		path := inventoryModule + name
		pkg, ok := listed[path]
		if !ok || len(pkg.GoFiles) == 0 {
			return nil, fmt.Errorf("no production Go files listed for %s", path)
		}
		var files []*ast.File
		for _, name := range pkg.GoFiles {
			file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			files = append(files, file)
		}
		info := &types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Defs:       make(map[*ast.Ident]types.Object),
			Uses:       make(map[*ast.Ident]types.Object),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
		}
		if _, err := config.Check(path, fset, files, info); err != nil {
			return nil, fmt.Errorf("type-check %s: %w", path, err)
		}
		packages[name] = inventoryPackage{files: files, info: info, fileSet: fset}
	}
	return packages, nil
})

func inventoryPackages(t *testing.T) map[string]inventoryPackage {
	t.Helper()
	packages, err := loadInventoryPackages()
	if err != nil {
		t.Fatal(err)
	}
	return packages
}

func inventoryObject(obj types.Object) string {
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	if fn, ok := obj.(*types.Func); ok {
		if recv := fn.Signature().Recv(); recv != nil {
			return inventoryReceiver(recv.Type()) + "." + fn.Name()
		}
	}
	return strings.TrimPrefix(obj.Pkg().Path(), inventoryModule) + "." + obj.Name()
}

func inventoryReceiver(typ types.Type) string {
	typ = types.Unalias(typ)
	if pointer, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(pointer.Elem())
	}
	if named, ok := typ.(*types.Named); ok {
		return inventoryObject(named.Obj())
	}
	return types.TypeString(typ, func(pkg *types.Package) string { return pkg.Path() })
}

func inventorySelection(info *types.Info, expr *ast.SelectorExpr) string {
	if selection := info.Selections[expr]; selection != nil {
		if selection.Kind() == types.FieldVal {
			return inventoryReceiver(selection.Recv()) + "." + selection.Obj().Name()
		}
		return inventoryObject(selection.Obj())
	}
	return inventoryObject(info.Uses[expr.Sel])
}
