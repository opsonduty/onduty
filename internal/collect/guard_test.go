package collect

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestReadOnlyGuard statically enforces the read-only principle:
//   - only runner.go in this package may import os/exec, and no other
//     package in the module may import os/exec at all;
//   - no non-test file in this package may call file-mutating or
//     process-signalling functions.
func TestReadOnlyGuard(t *testing.T) {
	forbiddenCalls := map[string]bool{
		"os.WriteFile": true, "os.Create": true, "os.Remove": true, "os.RemoveAll": true,
		"os.Rename": true, "os.Mkdir": true, "os.MkdirAll": true, "os.Chmod": true,
		"os.Chown": true, "os.Truncate": true, "os.Symlink": true, "os.Link": true,
		"os.StartProcess": true, "syscall.Kill": true, "syscall.Exec": true,
		"syscall.Unlink": true, "syscall.Reboot": true, "syscall.Mount": true,
	}
	moduleRoot := filepath.Join("..", "..")
	collectDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	err = filepath.Walk(moduleRoot, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() && (info.Name() == ".git" || info.Name() == "bench") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		dir, _ := filepath.Abs(filepath.Dir(p))
		inCollect := dir == collectDir
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "os/exec" && !(inCollect && filepath.Base(p) == "runner.go") {
				t.Errorf("%s imports os/exec: only internal/collect/runner.go may execute commands", p)
			}
		}
		if !inCollect {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && forbiddenCalls[id.Name+"."+sel.Sel.Name] {
				t.Errorf("%s: %s.%s is forbidden in read-only collectors", fset.Position(sel.Pos()), id.Name, sel.Sel.Name)
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" && sel.Sel.Name == "OpenFile" {
				// OpenFile is only allowed with O_RDONLY (files.go); flag any write flag nearby.
				src, _ := os.ReadFile(p)
				for _, flag := range []string{"O_WRONLY", "O_RDWR", "O_CREATE", "O_APPEND", "O_TRUNC"} {
					if strings.Contains(string(src), flag) {
						t.Errorf("%s uses os.OpenFile with %s", p, flag)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
