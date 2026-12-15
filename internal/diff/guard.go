package diff

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CheatGuard scans the hand-written Go source of a port for ways of answering from the recording or the
// original instead of computing the answer: spawning the original (os/exec, os.StartProcess, syscall.Exec)
// or reading cases.jsonl at run time. The generated files (answer.go, wire.go, cmd/, work/) and tests are
// skipped: the driver is allowed to read the cases, the port is not.
//
// It returns one sentence per finding, sorted; an empty slice means clean.
func CheatGuard(crateDir string) []string {
	entries, err := os.ReadDir(crateDir)
	if err != nil {
		return nil
	}
	var problems []string
	seen := map[string]bool{}
	add := func(msg string) {
		if !seen[msg] {
			seen[msg] = true
			problems = append(problems, msg)
		}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		name := e.Name()
		if name == "answer.go" || name == "wire.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(crateDir, name)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			continue // the build will say why; the guard is not a compiler
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch p {
			case "os/exec":
				add(fmt.Sprintf("%s imports os/exec (a port must not run the original)", name))
			case "plugin":
				add(fmt.Sprintf("%s imports plugin (a port must not load the original)", name))
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && strings.Contains(s, "cases.jsonl") {
						add(fmt.Sprintf("%s reads the recording (%s)", name, strconv.Quote(s)))
					}
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					switch {
					case id.Name == "os" && x.Sel.Name == "StartProcess":
						add(fmt.Sprintf("%s calls os.StartProcess (a port must not run the original)", name))
					case id.Name == "syscall" && (x.Sel.Name == "Exec" || x.Sel.Name == "ForkExec" || x.Sel.Name == "StartProcess"):
						add(fmt.Sprintf("%s calls syscall.%s (a port must not run the original)", name, x.Sel.Name))
					}
				}
			}
			return true
		})
	}
	sort.Strings(problems)
	return problems
}
