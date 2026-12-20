package analyze

import (
	"go/build"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// goPathSkipped keeps Go support away from the files a Go plan must not read: tests are filtered by
// the shared walk, vendor and testdata are not repository source, and a generated crate (a folder
// holding golang-anything.json) is this tool's output rather than a person's code.
func goPathSkipped(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		switch part {
		case "vendor", "testdata":
			return true
		}
	}
	return false
}

// goUnitsByPackage aggregates the Go files the walk found by package directory. Unlike every other
// language here, one Unit is one package, not one file: files in the same directory share package
// state and are ported together, so splitting them would offer a plan that cannot compile.
//
// The file selection follows Go's own rules through build.Context.MatchFile: `//go:build` and the
// legacy `// +build` lines, plus GOOS/GOARCH filename suffixes, decide which files belong to the
// package on this host. A malformed constraint is not allowed to drop a real source file, so it is
// included and the Go parser reports the syntax problem.
func goUnitsByPackage(root string, files []string) ([]Unit, error) {
	files = append([]string(nil), files...)
	sort.Strings(files)
	type group struct {
		id          string
		files       []string
		loc         int
		exports     []Export
		parseErrors bool
	}
	groups := map[string]*group{}
	for _, rel := range files {
		if strings.HasSuffix(rel, "_test.go") || goPathSkipped(rel) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		matches, err := build.Default.MatchFile(filepath.Dir(full), filepath.Base(full))
		if err == nil && !matches {
			continue
		}
		parsed, err := ts.Parse(full)
		if err != nil {
			return nil, err
		}
		dir := path.Dir(rel)
		g := groups[dir]
		if g == nil {
			g = &group{id: dir}
			groups[dir] = g
		}
		g.files = append(g.files, rel)
		g.loc += parsed.Loc
		if !parsed.ParseOK {
			g.parseErrors = true
		}
		g.exports = append(g.exports, exportsOf(rel, parsed)...)
	}
	units := make([]Unit, 0, len(groups))
	for _, g := range groups {
		// A package with no exported free function has nothing a bridge can call; the shared walk
		// has always skipped files with no exports, and package aggregation keeps that rule.
		if len(g.exports) == 0 {
			continue
		}
		bridgeable := 0
		for _, e := range g.exports {
			if e.Blocked == "" {
				bridgeable++
			}
		}
		units = append(units, Unit{
			ID:           g.id,
			Files:        g.files,
			Loc:          g.loc,
			Exports:      g.exports,
			Bridgeable:   bridgeable,
			ParseErrors:  g.parseErrors,
			InternalDeps: []string{},
		})
	}
	sort.Slice(units, func(i, j int) bool { return units[i].ID < units[j].ID })
	return units, nil
}
