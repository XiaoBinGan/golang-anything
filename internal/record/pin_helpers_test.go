package record

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/pin"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func writePinnedRecordCrate(t *testing.T, name, source string, exports []analyze.Export) (string, analyze.Unit) {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	crate := filepath.Join(repo, "rust", "unit-go")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", name), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/" + name, Files: []string{"src/" + name}, Exports: exports}
	return crate, unit
}

func pinnedNumbers() []analyze.Export {
	return []analyze.Export{
		{Name: "clock", Params: []ts.Param{{Name: "n", Type: "number"}}, Returns: "number", Line: 2},
		{Name: "draw", Params: []ts.Param{{Name: "n", Type: "number"}}, Returns: "number", Line: 3},
	}
}

func pinnedCaseValues(t *testing.T, crate string) (map[string][]float64, error) {
	t.Helper()
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		return nil, err
	}
	out := map[string][]float64{}
	for _, c := range list {
		if c.Err != "" {
			t.Errorf("%s failed: %s", c.Fn, c.Err)
			continue
		}
		v, ok := c.Ok.(float64)
		if !ok {
			t.Errorf("%s answered %#v, want a number", c.Fn, c.Ok)
			continue
		}
		out[c.Fn] = append(out[c.Fn], v)
	}
	return out, nil
}

// record.Run must install the JS helper before importing the unit and call pinCase before every
// generated call: every clock read sees now_ms, and every draw starts over from the seed.
func TestPinnedRecordJsInjectsHelperAndRestartsPerCase(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	crate, unit := writePinnedRecordCrate(t, "unit.ts",
		"export const clock = (n: number): number => Date.now()\n"+
			"export const draw = (n: number): number => Math.random()\n",
		pinnedNumbers())
	cfg := pin.Pin{NowMS: 1_700_000_000_000, Seed: 7}
	if err := pin.Save(crate, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: unit, PinClock: true, Timeout: 30_000_000_000}); err != nil {
		t.Fatal(err)
	}
	got, err := pinnedCaseValues(t, crate)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["clock"]) == 0 || len(got["clock"]) != len(got["draw"]) {
		t.Fatalf("clock cases=%d draw cases=%d", len(got["clock"]), len(got["draw"]))
	}
	wantDraw := (&pin.Generator{Seed: cfg.Seed}).Random()
	for i, v := range got["clock"] {
		if v != float64(cfg.NowMS) {
			t.Errorf("clock case %d = %v, want %d", i, v, cfg.NowMS)
		}
	}
	for i, v := range got["draw"] {
		if math.Abs(v-wantDraw) > 1e-12 {
			t.Errorf("draw case %d = %v, want %v: the stream did not restart", i, v, wantDraw)
		}
	}
}

// The Python recorder uses the same pinned clock and per-case stream, installed before the module is
// imported so reads at import time are covered too.
func TestPinnedRecordPythonInjectsHelperAndRestartsPerCase(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	crate, unit := writePinnedRecordCrate(t, "unit.py",
		"import random, time\n\n"+
			"def clock(n):\n    return time.time()\n\n"+
			"def draw(n):\n    return random.random()\n",
		pinnedNumbers())
	cfg := pin.Pin{NowMS: 1_700_000_000_000, Seed: 7}
	if err := pin.Save(crate, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: unit, PinClock: true, Timeout: 30_000_000_000}); err != nil {
		t.Fatal(err)
	}
	got, err := pinnedCaseValues(t, crate)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["clock"]) == 0 || len(got["clock"]) != len(got["draw"]) {
		t.Fatalf("clock cases=%d draw cases=%d", len(got["clock"]), len(got["draw"]))
	}
	wantDraw := (&pin.Generator{Seed: cfg.Seed}).Random()
	for i, v := range got["clock"] {
		if math.Abs(v-float64(cfg.NowMS)/1000) > 1e-9 {
			t.Errorf("clock case %d = %v, want %d seconds", i, v, cfg.NowMS/1000)
		}
	}
	for i, v := range got["draw"] {
		if math.Abs(v-wantDraw) > 1e-12 {
			t.Errorf("draw case %d = %v, want %v: the stream did not restart", i, v, wantDraw)
		}
	}
}
