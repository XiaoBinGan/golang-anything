package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// copyDiffTimeoutCrate puts the sample crate in a fresh module and optionally makes count loop
// forever on "a". It shares the layout the gate review tests use.
func copyDiffTimeoutCrate(t *testing.T, looping bool) string {
	t.Helper()
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	if err := os.MkdirAll(filepath.Dir(crate), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "testdata", "sample", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join("testdata", "sample", "port-rs")
	if err := filepath.WalkDir(src, func(path string, info os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(crate, rel)
		if info.IsDir() {
			if info.Name() == ".golang-anything" || info.Name() == "work" {
				return filepath.SkipDir
			}
			return os.MkdirAll(dst, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o644)
	}); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join("testdata", "sample", "src", "text.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "testdata", "sample", "src", "text.ts"), unit, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if looping {
		path := filepath.Join(crate, "port.go")
		port, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		changed := strings.Replace(string(port), "func count(text string) (float64, error) {\n",
			"func count(text string) (float64, error) {\n\tif text == \"a\" {\n\t\tfor {\n\t\t}\n\t}\n", 1)
		if changed == string(port) {
			t.Fatal("sample count function changed; update the diff timeout fixture")
		}
		if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return crate
}

func TestDiffStopsALoopingCaseAndNamesIt(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
	crate := copyDiffTimeoutCrate(t, true)
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	err := runDiff([]string{crate}, false)
	if err == nil {
		t.Fatal("diff did not stop the looping port")
	}
	for _, want := range []string{"case 2 of", "`count`", "was still running after 0.3s", "diff was stopped", "GOLANG_ANYTHING_CASE_TIMEOUT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("timeout error does not contain %q: %v", want, err)
		}
	}
}

func TestDiffPerCaseTimeoutDoesNotStopAFastPort(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
	crate := copyDiffTimeoutCrate(t, false)
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	if err := runDiff([]string{crate}, false); err != nil {
		t.Fatalf("fast cases hit the per-case watchdog: %v", err)
	}
}

// Gate reads the reviewed known-diffs.jsonl entries too: one accepted call passes, and an entry
// that no longer explains a mismatch is stale rather than silently ignored.
func TestGateAppliesAndRejectsStaleKnownDiffsJSONL(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
	prepare := func(t *testing.T, actual string) string {
		t.Helper()
		crate := copyDiffTimeoutCrate(t, false)
		path := filepath.Join(crate, "port.go")
		port, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		changed := strings.Replace(string(port), "func count(text string) (float64, error) {\n",
			"func count(text string) (float64, error) {\n\tif text == \"a\" {\n\t\treturn 7, nil\n\t}\n", 1)
		if changed == string(port) {
			t.Fatal("sample count function changed; update the gate known-diff fixture")
		}
		if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		known := `{"fn":"count","args":["a"],"actual":` + actual + `,"reason":"reviewed"}` + "\n"
		if err := os.WriteFile(filepath.Join(crate, "known-diffs.jsonl"), []byte(known), 0o644); err != nil {
			t.Fatal(err)
		}
		return crate
	}

	t.Run("accepted", func(t *testing.T) {
		crate := prepare(t, `{"ok":7}`)
		if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err == nil || !strings.Contains(err.Error(), "added to known-diffs") {
			t.Fatalf("an unreviewed known difference should fail until the owner names it: %v", err)
		}
		if err := runDiff([]string{"--held-out-cases", "0", "--accept-known-diffs", "1", crate}, true); err != nil {
			t.Fatalf("gate rejected a reviewed known difference: %v", err)
		}
		if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err != nil {
			t.Fatalf("the reviewed known difference should pass on the saved baseline: %v", err)
		}
	})
	t.Run("stale", func(t *testing.T) {
		crate := prepare(t, `{"ok":8}`)
		err := runDiff([]string{"--held-out-cases", "0", crate}, true)
		if err == nil || !strings.Contains(err.Error(), "stale known-diff") || !strings.Contains(err.Error(), "count") {
			t.Fatalf("gate did not report the stale known-diffs.jsonl entry: %v", err)
		}
	})
}
