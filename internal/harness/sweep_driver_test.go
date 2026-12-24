package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func batchSweepRunFixture(t *testing.T, batchResult string) (string, SweepManifest) {
	t.Helper()
	root := t.TempDir()
	sourceDir := filepath.Join(root, "src")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "helper.mjs"),
		[]byte("export const factor = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "scale.mjs"),
		[]byte("import { factor } from './helper'\nexport function scale(value) { return value * factor }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "crate with space")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	index := fmt.Sprintf(`module.exports = {
  ScaleBatch: class {
    constructor(items) {
      if (!Array.isArray(items)) throw new TypeError('items must be an array')
      this.items = items.slice()
    }
    run() { return this.items.map(value => %s) }
  },
}
`, batchResult)
	if err := os.WriteFile(filepath.Join(crate, "index.cjs"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := "{\"fn\":\"scale\",\"args\":[1],\"ok\":2}\n" +
		"{\"fn\":\"scale\",\"args\":[2],\"ok\":4}\n" +
		"{\"fn\":\"scale\",\"args\":[3],\"ok\":6}\n" +
		"{\"fn\":\"scale\",\"args\":[4],\"ok\":8}\n" +
		"{\"fn\":\"scale\",\"args\":[5],\"ok\":10}\n"
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), []byte(cases), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := SweepManifest{
		Kind:     SweepKindNAPI,
		Language: SweepLanguageTS,
		Exports:  []SweepExport{{Name: "scale", File: "src/scale.mjs"}},
		root:     root,
	}
	return crate, manifest
}

func TestBatchSweepRunTimingsUsesTheOriginalAndBatchExports(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not available")
	}
	crate, manifest := batchSweepRunFixture(t, "value * 2")
	work := filepath.Join(crate, ".golang-anything")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	// An earlier driver may have died before writing. Its report must not be
	// returned as this run's timings.
	stale := filepath.Join(work, "batch-sweep.json")
	if err := os.WriteFile(stale, []byte(`{"cases":99,"trials":5,"rows":[{"size":99}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	host := NewGoSweepHost(SweepHostOptions{})
	config := SweepDriverConfig{
		Name: "scale", Item: 0, Class: "ScaleBatch", Arity: 1, Sizes: []int{3, 2},
	}
	out, err := host.RunTimings(BenchOptions{CrateDir: crate, MinMS: 1}, manifest, config)
	if err != nil {
		t.Fatalf("RunTimings: %v", err)
	}
	var timings Timings
	if err := json.Unmarshal(out, &timings); err != nil {
		t.Fatalf("timings JSON: %v\n%s", err, out)
	}
	if timings.Cases != 5 || timings.Trials != 5 || len(timings.Rows) != 2 {
		t.Fatalf("timings = %#v, want five cases, five trials and two sizes", timings)
	}
	if timings.Rows[0].Size != 2 || timings.Rows[0].Tail != 1 ||
		timings.Rows[1].Size != 3 || timings.Rows[1].Tail != 2 {
		t.Fatalf("rows = %#v, want ascending sizes 2 and 3 in case order", timings.Rows)
	}
	for _, row := range timings.Rows {
		if len(row.Samples) != 5 || row.OriginalNS <= 0 || row.BatchNS <= 0 || row.Speedup <= 0 {
			t.Fatalf("row = %#v, want five positive paired samples", row)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale batch-sweep.json survived the run: %v", err)
	}
	left, err := filepath.Glob(filepath.Join(work, "batch-sweep-*-*-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("this run's result was not removed: %v", left)
	}
}

func TestBatchSweepRunTimingsRejectsWrongBatchResults(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not available")
	}
	crate, manifest := batchSweepRunFixture(t, "value * 3")
	host := NewGoSweepHost(SweepHostOptions{})
	config := SweepDriverConfig{
		Name: "scale", Item: 0, Class: "ScaleBatch", Arity: 1, Sizes: []int{2},
	}
	_, err := host.RunTimings(BenchOptions{CrateDir: crate, MinMS: 1}, manifest, config)
	if err == nil || !strings.Contains(err.Error(), "batch size 2 mismatch") {
		t.Fatalf("wrong batch result error = %v", err)
	}
}

func TestFreshResultRemovesOnlyStaleReportsOfItsStem(t *testing.T) {
	crate := t.TempDir()
	work := filepath.Join(crate, workDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, age int) string {
		t.Helper()
		path := filepath.Join(work, name)
		if err := os.WriteFile(path, []byte("report"), 0o644); err != nil {
			t.Fatal(err)
		}
		if age != 0 {
			at := time.Now().Add(-time.Duration(age) * time.Minute)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	own := write("diff.json", 0)
	staleOld := write("diff-old.json", 11)
	freshOld := write("diff-recent.json", 5)
	other := write("bench-old.json", 11)
	out, err := FreshResult(crate, "diff")
	if err != nil {
		t.Fatalf("FreshResult: %v", err)
	}
	if filepath.Dir(out) != work || !strings.HasPrefix(filepath.Base(out), "diff-") || !strings.HasSuffix(out, ".json") {
		t.Fatalf("FreshResult = %q, want a unique diff JSON path under %s", out, work)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("FreshResult returned an existing path: %v", err)
	}
	for _, removed := range []string{own, staleOld} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("%s survived FreshResult: %v", removed, err)
		}
	}
	for _, kept := range []string{freshOld, other} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s was removed: %v", kept, err)
		}
	}
	second, err := FreshResult(crate, "diff")
	if err != nil {
		t.Fatalf("second FreshResult: %v", err)
	}
	if second == out {
		t.Fatalf("two FreshResult calls returned the same path %q", out)
	}
}
