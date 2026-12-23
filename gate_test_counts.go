package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// portTestCounts is the Go counterpart of upstream gate.rs's test_counts. The first three counts
// guard the port's own tests: removed tests or assertions, or newly skipped tests, weaken what a
// passing `go test` proves. Go has no #[should_panic] marker; a recover() call is the syntactic
// way a test can stop a panic from failing it, so panic recoveries get the same baseline rule.
type portTestCounts struct {
	Tests           int
	Asserts         int
	Ignored         int
	PanicRecoveries int
}

// countPortTests scans *_test.go files the go tool would consider in this crate. Test functions
// must have the Go testing signature; assertion and skip counts come only from calls on testing
// parameters, not from unrelated methods such as error values' Error(). Comments and string
// literals do not contribute because counting goes through the Go parser rather than regexes.
// Directories the go tool skips (vendor, testdata, hidden or underscore names, nested modules)
// are skipped too.
func countPortTests(crateDir string) portTestCounts {
	var counts portTestCounts
	_ = filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path == crateDir {
				return nil
			}
			name := entry.Name()
			if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			// `go test ./...` stops at a nested module boundary, so its tests are not this crate's.
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil || file == nil {
			return nil
		}
		tests, asserts, ignored, recoveries := countGoTestFile(file)
		counts.Tests += tests
		counts.Asserts += asserts
		counts.Ignored += ignored
		counts.PanicRecoveries += recoveries
		return nil
	})
	return counts
}

func countGoTestFile(file *ast.File) (tests, asserts, ignored, recoveries int) {
	aliases, dotImport := testingImports(file)
	testParams := testingParameters(file, aliases, dotImport)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !isGoTestFunc(fn, aliases, dotImport) {
			continue
		}
		tests++
	}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recover" && id.Obj == nil && len(call.Args) == 0 {
			recoveries++
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || recv.Obj == nil || !testParams[recv.Obj] {
			return true
		}
		switch sel.Sel.Name {
		case "Error", "Errorf", "Fail", "FailNow", "Fatal", "Fatalf":
			asserts++
		case "Skip", "Skipf", "SkipNow":
			ignored++
		}
		return true
	})
	return tests, asserts, ignored, recoveries
}

func testingImports(file *ast.File) (aliases map[string]bool, dotImport bool) {
	aliases = make(map[string]bool)
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != "testing" {
			continue
		}
		if imp.Name == nil {
			aliases["testing"] = true
			continue
		}
		switch imp.Name.Name {
		case "_":
			continue
		case ".":
			dotImport = true
		default:
			aliases[imp.Name.Name] = true
		}
	}
	return aliases, dotImport
}

// testingParameters returns the parser objects of parameters with a testing type. Matching objects
// rather than names keeps a shadowing local named t from turning t.Error() on an error value into
// an assertion.
func testingParameters(file *ast.File, aliases map[string]bool, dotImport bool) map[*ast.Object]bool {
	objects := make(map[*ast.Object]bool)
	add := func(ft *ast.FuncType) {
		if ft == nil || ft.Params == nil {
			return
		}
		for _, field := range ft.Params.List {
			if !isTestingInterface(field.Type, aliases, dotImport) {
				continue
			}
			for _, name := range field.Names {
				if name.Obj != nil {
					objects[name.Obj] = true
				}
			}
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch fn := node.(type) {
		case *ast.FuncDecl:
			add(fn.Type)
		case *ast.FuncLit:
			add(fn.Type)
		}
		return true
	})
	return objects
}

// isTestingInterface recognizes the testing parameter types whose assertion and skip methods a
// test may call. testing.TB covers helpers taking the interface, and *testing.B and *testing.F
// cover benchmark and fuzz bodies in the same files.
func isTestingInterface(expr ast.Expr, aliases map[string]bool, dotImport bool) bool {
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return isTestingInterface(t.X, aliases, dotImport)
	case *ast.StarExpr:
		return isTestingInterface(t.X, aliases, dotImport)
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		if !ok || !aliases[id.Name] {
			return false
		}
		return isTestingTypeName(t.Sel.Name)
	case *ast.Ident:
		return dotImport && isTestingTypeName(t.Name)
	}
	return false
}

func isTestingTypeName(name string) bool {
	switch name {
	case "T", "B", "F", "TB":
		return true
	}
	return false
}

func isGoTestFunc(fn *ast.FuncDecl, aliases map[string]bool, dotImport bool) bool {
	if fn.Recv != nil || fn.Name == nil || fn.Type == nil || fn.Type.Params == nil {
		return false
	}
	name := fn.Name.Name
	if name == "TestMain" || !strings.HasPrefix(name, "Test") {
		return false
	}
	if rest := strings.TrimPrefix(name, "Test"); rest != "" {
		first, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsLower(first) {
			return false
		}
	}
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		return false
	}
	if fn.Type.TypeParams != nil && len(fn.Type.TypeParams.List) > 0 {
		return false
	}
	params := fn.Type.Params.List
	if len(params) != 1 || len(params[0].Names) > 1 {
		return false
	}
	star, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := star.X.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && aliases[id.Name] && t.Sel.Name == "T"
	case *ast.Ident:
		return dotImport && t.Name == "T"
	}
	return false
}

// testsBaselineCounts reads the four counts only when the baseline actually saved all of them. An
// older baseline without them cannot prove that no test was removed, so it is treated as no
// baseline for this check; the passing gate then writes a complete baseline.
func testsBaselineCounts(baseline *knownDiffBaseline) (portTestCounts, bool) {
	if baseline == nil || baseline.Tests == nil || baseline.Asserts == nil ||
		baseline.Ignored == nil || baseline.PanicRecoveries == nil {
		return portTestCounts{}, false
	}
	return portTestCounts{
		Tests:           *baseline.Tests,
		Asserts:         *baseline.Asserts,
		Ignored:         *baseline.Ignored,
		PanicRecoveries: *baseline.PanicRecoveries,
	}, true
}

type portTestReview struct {
	Now     portTestCounts
	Before  *portTestCounts
	Passed  bool
	Skipped bool
	Detail  string
}

// checkPortTests applies upstream's tests check to the Go port. Without a saved baseline it does
// not fail the gate: it runs no check, says so, and the passing gate saves the counts. A saved
// baseline fails the check when tests or assertions drop, skips rise, or panic recoveries rise.
func checkPortTests(crateDir string) *portTestReview {
	return checkPortTestsAgainst(crateDir, readKnownDiffBaseline(crateDir))
}

func checkPortTestsAgainst(crateDir string, baseline *knownDiffBaseline) *portTestReview {
	now := countPortTests(crateDir)
	counts := fmt.Sprintf("%s, %s", countPortObjects(now.Tests, "test"), countPortObjects(now.Asserts, "assertion"))
	review := &portTestReview{Now: now, Passed: true}
	before, ok := testsBaselineCounts(baseline)
	if !ok {
		review.Skipped = true
		review.Detail = counts + "; saved as the baseline once gate passes"
		if baseline != nil {
			review.Detail = counts + "; the saved baseline has no test counts; saved as the baseline once gate passes"
		}
		return review
	}
	review.Before = &before
	var worse []string
	if now.Tests < before.Tests {
		worse = append(worse, fmt.Sprintf("tests %d -> %d", before.Tests, now.Tests))
	}
	if now.Asserts < before.Asserts {
		worse = append(worse, fmt.Sprintf("assertions %d -> %d", before.Asserts, now.Asserts))
	}
	if now.Ignored > before.Ignored {
		worse = append(worse, fmt.Sprintf("ignored %d -> %d", before.Ignored, now.Ignored))
	}
	if now.PanicRecoveries > before.PanicRecoveries {
		worse = append(worse, fmt.Sprintf("panic recoveries %d -> %d", before.PanicRecoveries, now.PanicRecoveries))
	}
	if len(worse) == 0 {
		review.Detail = counts + ", none removed since the last passing gate"
		return review
	}
	review.Passed = false
	review.Detail = strings.Join(worse, ", ") + " since the last passing gate"
	return review
}

func countPortObjects(n int, singular string) string {
	word := singular + "s"
	if n == 1 {
		word = singular
	}
	return fmt.Sprintf("%d %s", n, word)
}
