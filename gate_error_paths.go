package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/errorpaths"
)

// staticPanicCheck ports the "panics" half of upstream error_paths::checks: where the original
// returns an error, the port returns an error too. A panic in a port function that a failing
// export reaches directly or through calls fails the gate unless the state is marked
// `// INFALLIBLE: <why>`. The runtime "panics" check only sees recorded calls; this one reads the
// port's source, so an error path no recording reached cannot hide a panic.
func staticPanicCheck(crateDir string, throws map[string]int, out diff.Outcome) audit.GateCheck {
	failing := map[string]bool{}
	for name, lines := range throws {
		if lines > 0 {
			failing[name] = true
		}
	}
	for name, cases := range out.ErrorCases {
		if cases > 0 {
			failing[name] = true
		}
	}
	check := audit.GateCheck{Name: "static panics", Passed: true}
	if len(failing) == 0 {
		check.Detail = "no original error path reaches a panic"
		return check
	}
	var files []errorpaths.SourceFile
	_ = filepath.WalkDir(crateDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != crateDir {
				name := d.Name()
				if name == "work" || name == "cmd" || strings.HasPrefix(name, ".") || name == "node_modules" {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(crateDir, path)
		if relErr != nil {
			rel = path
		}
		files = append(files, errorpaths.SourceFile{Name: filepath.ToSlash(rel), Src: src})
		return nil
	})
	bad := errorpaths.PortPanics(files, failing)
	if len(bad) == 0 {
		check.Detail = "no panic in a port function the original answers with an error"
		return check
	}
	check.Passed = false
	var b strings.Builder
	b.WriteString("the original returns an error here, so the port must too (return an error), or mark a state the original also treats as impossible with `// " + errorpaths.Infallible + " <why>`")
	for _, p := range bad {
		b.WriteString("\n" + fmt.Sprintf("%s:%d `%s` in %s", p.File, p.Line, p.What, p.Function))
		if p.From != "" && p.From != p.Function {
			b.WriteString(" (called from " + p.From + ")")
		}
	}
	check.Detail = b.String()
	check.Fix = "return an error where the original does, or put `// INFALLIBLE: <why>` on the panic line or the comment above it"
	return check
}
