package diff

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMatchedByFnCountsOnlyMatchingCases keeps report's verdict honest: a function with one
// mismatching case cannot have its timing published as if the port answered every call.
func TestMatchedByFnCountsOnlyMatchingCases(t *testing.T) {
	src := filepath.Join("..", "..", "testdata", "sample", "port-rs")
	dst := filepath.Join(t.TempDir(), "port-rs")
	if err := os.MkdirAll(filepath.Join(dst, "cmd", "godriver"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"golang-anything.json", "cases.jsonl", "answer.go", "port.go", "wire.go",
		filepath.Join("cmd", "godriver", "main.go"),
	} {
		raw, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dst, "go.mod"),
		[]byte("module github.com/XiaoBinGan/golang-anything/testdata/sample/port-rs\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := Run(Options{CrateDir: dst})
	if err != nil {
		t.Fatal(err)
	}
	if out.Cases == 0 || out.Matched == 0 {
		t.Fatalf("outcome = %+v, want recorded cases to compare", out)
	}
	total := 0
	for name, n := range out.MatchedByFn {
		if n > out.PerFn[name] {
			t.Errorf("%s: matched %d of %d", name, n, out.PerFn[name])
		}
		total += n
	}
	if total != out.Matched {
		t.Errorf("sum of MatchedByFn = %d, want Matched %d", total, out.Matched)
	}
	if out.MatchedByFn["count"] == 0 {
		t.Errorf("MatchedByFn does not name the functions with matching cases: %+v", out.MatchedByFn)
	}
}
