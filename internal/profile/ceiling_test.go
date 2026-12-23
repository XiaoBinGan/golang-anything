package profile

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func floatPointer(value float64) *float64 { return &value }

func writeFile(dir, name, content string) error {
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func TestProfileCeilingFollowsAmdahlAndIgnoresChildWaits(t *testing.T) {
	tests := []struct {
		name     string
		totalPct float64
		childPct *float64
		want     *float64
	}{
		{name: "44 percent", totalPct: 44, want: floatPointer(1.79)},
		{name: "all time waits on a child", totalPct: 50, childPct: floatPointer(100), want: nil},
		{name: "half time waits on a child", totalPct: 50, childPct: floatPointer(50), want: floatPointer(1.33)},
		{name: "no inclusive time", totalPct: 0, want: nil},
		{name: "negative share", totalPct: -1, want: nil},
		{name: "not a number", totalPct: math.NaN(), want: nil},
		{name: "positive infinity", totalPct: math.Inf(1), want: nil},
		{name: "whole run", totalPct: 100, want: floatPointer(100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := profileCeiling(tt.totalPct, tt.childPct)
			if (got == nil) != (tt.want == nil) {
				t.Fatalf("profileCeiling(%v, %v) = %v, want %v", tt.totalPct, tt.childPct, got, tt.want)
			}
			if got != nil && *got != *tt.want {
				t.Fatalf("profileCeiling(%v, %v) = %v, want %v", tt.totalPct, tt.childPct, *got, *tt.want)
			}
		})
	}
}

func TestAnnotateUnitsAddsCeilingOnlyWhenInclusiveShareIsMeasurable(t *testing.T) {
	repo := t.TempDir()
	if err := writeFile(repo, "calc.go", "package demo\n\nfunc Add(a, b int) int { return a + b }\n"); err != nil {
		t.Fatal(err)
	}
	plan, err := analyze.Run(repo)
	if err != nil || len(plan.Units) == 0 {
		t.Fatalf("analyze fixture: plan=%+v err=%v", plan, err)
	}
	unit := plan.Units[0]
	rep := Report{Hot: []Hot{
		{Function: "Add", File: unit.ID, Line: 3, TotalPct: 44, Share: 30},
		{Function: "unmeasured", File: unit.ID, Line: 3, Share: 10},
	}}
	annotateUnits(repo, &rep, 0)
	if len(rep.Hot) != 2 {
		t.Fatalf("rows = %+v", rep.Hot)
	}
	if rep.Hot[0].Ceiling == nil || *rep.Hot[0].Ceiling != 1.79 {
		t.Fatalf("measured ceiling = %v, want 1.79", rep.Hot[0].Ceiling)
	}
	if rep.Hot[1].Ceiling != nil {
		t.Fatalf("row without inclusive share gained a ceiling: %v", *rep.Hot[1].Ceiling)
	}
}

func TestReportMarkdownListsCeilingsAdditively(t *testing.T) {
	rep := Report{
		Command: []string{"node", "bench.mjs"},
		Hot: []Hot{
			{Function: "hot", File: "lib.js", Line: 1, Share: 44, TotalPct: 44, Ceiling: floatPointer(1.79)},
			{Function: "whole", File: "lib.js", Line: 2, Share: 100, TotalPct: 100, Ceiling: floatPointer(100)},
			{Function: "no ceiling", File: "lib.js", Line: 3, Share: 5},
		},
	}
	md := rep.Markdown()
	for _, want := range []string{
		"Ceiling: `hot` 1.79x, `whole` 100x+",
		"(Amdahl's law, child-process waits excluded). A port lands below it, never above.",
		"| Function | Where | Share | Unit | Port? |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown is missing %q:\n%s", want, md)
		}
	}
	if !strings.Contains(rep.Markdown(), "no ceiling") {
		t.Errorf("the table row disappeared:\n%s", md)
	}
}
