package obligations

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// scannedPython is one file's bounded surface, with the repository-relative slash path used in
// obligation ids.
type scannedPython struct {
	path string
	scan pythonScan
}

// pythonRepositoryScan is the bounded surface of a Python repository, plus the sites of manifest
// declarations that could not be read and whether a manifest or shebang declares a command.
type pythonRepositoryScan struct {
	files    []scannedPython
	gaps     []Site
	cli      bool
	declared bool
}

// scanPythonRepository walks a Python project and returns the combined surface per file. It is
// shared by cgo and no-cgo builds; the bool is false when no parser is available, so a no-cgo
// build leaves all four families unknown instead of reporting an empty surface. The manifest and
// shebang entry points of upstream manifest.rs add files to read and sites for what cannot be
// read.
func scanPythonRepository(root string) (pythonRepositoryScan, bool) {
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", "build", "out", "coverage",
				"__pycache__", ".venv", "venv", ".tox", ".mypy_cache", ".pytest_cache":
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".py") || strings.HasSuffix(name, "_test.py") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		seen[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		return pythonRepositoryScan{}, false
	}
	entries := pythonManifestEntries(root)
	for _, file := range entries.files {
		seen[file] = true
	}
	files := make([]string, 0, len(seen))
	for rel := range seen {
		files = append(files, rel)
	}
	sort.Strings(files)
	var out pythonRepositoryScan
	out.gaps = entries.gaps
	out.cli = entries.cli
	out.declared = entries.declared
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			var scan pythonScan
			for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
				scan.Unresolved = append(scan.Unresolved, pythonUnresolved{
					Family: family,
					Line:   1,
					Reason: "the file could not be read; its surface is not enumerated",
				})
			}
			out.files = append(out.files, scannedPython{path: rel, scan: scan})
			continue
		}
		scan, ok := scanPythonSurface(rel, string(raw))
		if !ok {
			return pythonRepositoryScan{}, false
		}
		out.files = append(out.files, scannedPython{path: rel, scan: scan})
	}
	return out, true
}

func scanHasCLI(scan []scannedPython) bool {
	for _, s := range scan {
		if s.scan.HasCLI {
			return true
		}
	}
	return false
}

func scanHasServer(scan []scannedPython) bool {
	for _, s := range scan {
		if s.scan.HasServer {
			return true
		}
	}
	return false
}
