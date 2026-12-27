package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRepositoryGoFilesAreGofmtClean is the gofmt gate: generated code and hand-written code both
// stay gofmt-clean. Fixtures under testdata are intentionally not formatted and are skipped.
func TestRepositoryGoFilesAreGofmtClean(t *testing.T) {
	gofmt := filepath.Join(runtime.GOROOT(), "bin", "gofmt")
	if _, err := os.Stat(gofmt); err != nil {
		found, lookErr := exec.LookPath("gofmt")
		if lookErr != nil {
			t.Skip("gofmt is not available in GOROOT or on PATH")
		}
		gofmt = found
	}
	var files []string
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path == "benchmarks/fixtures" {
				return filepath.SkipDir
			}
			if path != "." && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "testdata" || entry.Name() == "vendor" || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("gofmt found no Go files")
	}
	out, err := exec.Command(gofmt, append([]string{"-l"}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("gofmt -l: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("these Go files need gofmt:\n%s", out)
	}
}
