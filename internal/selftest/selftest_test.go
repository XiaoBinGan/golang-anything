package selftest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunAllTrue(t *testing.T) {
	results := Run()
	// An empty run reports "all true" without checking anything; the other half of this test deliberately
	// breaks TMPDIR and requires a failure, so zero results would make the passing case meaningless.
	if len(results) == 0 {
		t.Fatal("selftest returned no results")
	}
	for _, r := range results {
		if !r.OK {
			t.Fatalf("selftest failed: %+v", r)
		}
	}
}

func TestRunFailsWithoutWritingCwdWhenTempDirIsUnusable(t *testing.T) {
	cwd := t.TempDir()
	parent := t.TempDir()
	notADir := filepath.Join(parent, "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	t.Setenv("TMPDIR", notADir)

	results := Run()
	if len(results) == 0 {
		t.Fatal("selftest returned no results")
	}
	anyBad := false
	for _, r := range results {
		if !r.OK {
			anyBad = true
		}
	}
	if !anyBad {
		t.Fatal("selftest reported all checks passed with an unusable TMPDIR")
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("selftest wrote into the current directory when TMPDIR failed: %v", names)
	}
}
