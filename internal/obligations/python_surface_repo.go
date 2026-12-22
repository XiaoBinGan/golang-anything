package obligations

import (
	"os"
	"path/filepath"
	"strings"
)

// scannedPython is one file's bounded surface, with the repository-relative slash path used in
// obligation ids.
type scannedPython struct {
	path string
	scan pythonScan
}

// scanPythonRepository walks a Python project and returns the combined surface per file. It is
// shared by cgo and no-cgo builds; scanPythonSurface's bool is false when no parser is available,
// so a no-cgo build leaves all four families unknown instead of reporting an empty surface.
func scanPythonRepository(root string) ([]scannedPython, bool) {
	var files []string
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
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, false
	}
	var out []scannedPython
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
			out = append(out, scannedPython{path: rel, scan: scan})
			continue
		}
		scan, ok := scanPythonSurface(rel, string(raw))
		if !ok {
			return nil, false
		}
		out = append(out, scannedPython{path: rel, scan: scan})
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
