package analyze

import (
	"go/build"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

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
	// Go files are independent until their package is assembled. build.Context.MatchFile only
	// reads its receiver and the named file, and ts.Parse's Go path is the in-process go/parser
	// (it never touches the non-cgo helper's shared pipe), so both are safe to fan out. Results
	// are consumed in sorted file order afterwards, keeping unit order and the first parse error
	// deterministic.
	type fileResult struct {
		rel     string
		parsed  *ts.File
		err     error
		include bool
	}
	results := make([]fileResult, len(files))
	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > 16 {
		workers = 16
	}
	if workers > len(files) {
		workers = len(files)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				rel := files[i]
				r := &results[i]
				r.rel = rel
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
					r.err = err
					continue
				}
				r.parsed, r.include = parsed, true
			}
		}()
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	groups := map[string]*group{}
	for _, r := range results {
		if r.err != nil {
			return nil, r.err
		}
		if !r.include {
			continue
		}
		rel, parsed := r.rel, r.parsed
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
