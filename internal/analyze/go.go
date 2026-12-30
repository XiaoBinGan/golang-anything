package analyze

import (
	"bytes"
	"go/build"
	"io"
	"os"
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
	// Reading and build-constraint selection are per file and safe to fan out. Parsing needs the
	// whole package: a function may use a defined scalar type or bounded struct declared in a
	// sibling file, which only package-wide resolution can see. So this first pass only reads and
	// matches; the next groups by directory and parses each package together, still concurrently
	// across packages.
	type fileResult struct {
		rel     string
		src     []byte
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
	if workers > 0 {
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
					base := filepath.Base(full)
					// Read once: MatchFile used to open and read the header, then the parser read the whole
					// file again. Most files have neither a build constraint nor a GOOS/GOARCH filename
					// suffix, so MatchFile can only accept them and can be skipped. The answer for every
					// other file still comes from MatchFile, fed the bytes already in hand.
					src, readErr := os.ReadFile(full)
					matches, matchErr := matchGoFile(filepath.Dir(full), base, full, src, readErr)
					if matchErr == nil && !matches {
						continue
					}
					if readErr != nil {
						r.err = readErr
						continue
					}
					r.src, r.include = src, true
				}
			}()
		}
		for i := range files {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}
	// Results are consumed in sorted file order, keeping unit file order and the first read error
	// deterministic regardless of which worker finished first.
	type packageSource struct {
		id      string
		rels    []string
		sources []ts.GoSource
	}
	grouped := map[string]*packageSource{}
	var order []string
	for _, r := range results {
		if r.err != nil {
			return nil, r.err
		}
		if !r.include {
			continue
		}
		dir := path.Dir(r.rel)
		p := grouped[dir]
		if p == nil {
			p = &packageSource{id: dir}
			grouped[dir] = p
			order = append(order, dir)
		}
		p.rels = append(p.rels, r.rel)
		p.sources = append(p.sources, ts.GoSource{Path: filepath.Join(root, filepath.FromSlash(r.rel)), Src: r.src})
	}
	sort.Strings(order)
	type packageResult struct {
		id     string
		rels   []string
		parsed []*ts.File
	}
	parsed := make([]packageResult, len(order))
	workers = runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > 16 {
		workers = 16
	}
	if workers > len(order) {
		workers = len(order)
	}
	if workers > 0 {
		jobs := make(chan int)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for i := range jobs {
					p := grouped[order[i]]
					// ts.ParseGoPackage runs the in-process go/parser (it never touches the non-cgo
					// helper's shared pipe), so parsing separate packages concurrently is safe.
					parsed[i] = packageResult{id: p.id, rels: p.rels, parsed: ts.ParseGoPackage(p.sources)}
				}
			}()
		}
		for i := range order {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}

	groups := map[string]*group{}
	for _, p := range parsed {
		g := groups[p.id]
		if g == nil {
			g = &group{id: p.id}
			groups[p.id] = g
		}
		// Files are already in sorted relative order from the results loop.
		for i, parsedFile := range p.parsed {
			rel := p.rels[i]
			g.files = append(g.files, rel)
			g.loc += parsedFile.Loc
			if !parsedFile.ParseOK {
				g.parseErrors = true
			}
			g.exports = append(g.exports, exportsOf(rel, parsedFile)...)
		}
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

// matchGoFile applies go/build's file selection to bytes the caller has already read. A name with
// no GOOS/GOARCH suffix and a header with no build constraint is always selected, so the common case
// returns without opening the file a second time. Everything else goes through MatchFile with an
// OpenFile that serves the bytes in hand; the returned error is MatchFile's, for the caller to
// ignore exactly as before.
func matchGoFile(dir, base, full string, src []byte, readErr error) (bool, error) {
	name, _, _ := strings.Cut(base, ".")
	if readErr == nil && !strings.HasPrefix(base, ".") && !strings.Contains(name, "_") &&
		!bytes.Contains(src, []byte("//go:build")) && !bytes.Contains(src, []byte("// +build")) {
		return true, nil
	}
	ctxt := build.Default
	ctxt.OpenFile = func(path string) (io.ReadCloser, error) {
		if path == full {
			if readErr != nil {
				return nil, readErr
			}
			return io.NopCloser(bytes.NewReader(src)), nil
		}
		return os.Open(path)
	}
	return ctxt.MatchFile(dir, base)
}
