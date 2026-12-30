package profile

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestImportedGoPprofAttributesPackageFilesAndAdvises(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"go.mod":   "module example.com/app\n\ngo 1.22\n",
		"pkg/a.go": "package pkg\n\nfunc Entry(x int) int { return Step(x) }\n",
		"pkg/b.go": "package pkg\n\nfunc Step(x int) int { return x + 1 }\n",
	})
	p := pprofProfile{
		types: []pprofValueType{{kind: 1, unit: 2}, {kind: 3, unit: 4}},
		strings: []string{
			"", "samples", "count", "cpu", "nanoseconds",
			"example.com/app/pkg.Step", "/app/pkg/b.go",
		},
		functions:     []pprofFunction{{id: 1, name: 5, filename: 6, start: 3}},
		locations:     []pprofLocation{{id: 1, lines: []pprofLine{{function: 1, line: 3}}}},
		samples:       []pprofSample{{locations: []uint64{1}, values: []int64{1, 1_000_000_000}}},
		durationNanos: 1_000_000_000,
	}
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"go"}), true, "/app")
	if err != nil {
		t.Fatal(err)
	}
	annotateUnits(root, &rep, 0)
	if len(rep.Hot) != 1 {
		t.Fatalf("hot rows = %+v", rep.Hot)
	}
	h := rep.Hot[0]
	// A Go unit is package pkg, while the frame is in pkg/b.go. The file index must attribute it.
	if h.Unit != "pkg" {
		t.Fatalf("unit = %q, want pkg; row = %+v", h.Unit, h)
	}
	if !h.Portable || h.PortableReason != "" {
		t.Fatalf("portable = %v, reason = %q; want a portable row with no reason", h.Portable, h.PortableReason)
	}
	if !strings.Contains(h.Advice, "accounts for 100% of sampled CPU time") ||
		!strings.Contains(h.Advice, "`golang-anything bridge pkg`") {
		t.Fatalf("advice = %q", h.Advice)
	}
	md := rep.Markdown()
	if !strings.Contains(md, "## What to port") || !strings.Contains(md, "**`Step`** (`pkg/b.go:3`) (100%):") {
		t.Fatalf("markdown missing attributed advice:\n%s", md)
	}
}

func TestImportedPprofAdviceUsesMajorityCallerBeforeSampledExport(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"calc.py": "def run(x):\n    return step(x)\n\ndef step(x):\n    return x + 1\n",
	})
	rep, err := importedPprof(root, pprofFixture(), pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	annotateUnits(root, &rep, 0)
	byName := map[string]Hot{}
	for _, h := range rep.Hot {
		byName[h.Function] = h
	}
	step := byName["step"]
	if step.Unit != "calc.py" || !step.Portable || step.PortableReason != "" || step.SelfMS != 3 || step.TotalMS != 4 {
		t.Fatalf("step attribution = %+v", step)
	}
	if !strings.Contains(step.Advice, "Mostly called by `run` (`calc.py:1`)") ||
		!strings.Contains(step.Advice, "port `run` together with `step`") {
		t.Fatalf("step advice = %q", step.Advice)
	}
	run := byName["run"]
	// run's inclusive CPU is 4 ms while its exclusive (self) CPU is zero; advice must stay on
	// the measured inclusive share and not turn the caller into self time.
	if run.SelfMS != 0 || run.TotalMS != 4 || !strings.Contains(run.Advice, "`run` accounts for 80% of sampled CPU time") {
		t.Fatalf("run advice = %q", run.Advice)
	}
	md := rep.Markdown()
	if !strings.Contains(md, "## What to port") || !strings.Contains(md, "Mostly called by `run`") {
		t.Fatalf("markdown missing advice:\n%s", md)
	}
}

func TestProfileAdviceKeepsPortabilityAndBlockedExportReasons(t *testing.T) {
	keep := analyze.Unit{
		ID: "kept.py", Files: []string{"kept.py"}, Status: "keep", Bridgeable: 1,
		Notes: []string{"uses native state"},
	}
	if got := profilePortableReason(keep); got != "stays in the original: uses native state" {
		t.Errorf("keep reason = %q", got)
	}
	if got := profilePortableReason(analyze.Unit{Status: "blocked", Notes: []string{"every export is blocked"}}); got !=
		"stays in the original: every export is blocked" {
		t.Errorf("blocked reason = %q", got)
	}
	ready := analyze.Unit{
		ID: "app.py", Files: []string{"app.py"}, Status: "ready", Bridgeable: 1,
		Exports: []analyze.Export{
			{Name: "apply", Line: 2, Blocked: "takes a function: a callback cannot cross the bridge"},
			{Name: "plain", Line: 6},
		},
	}
	if got := profilePortableReason(ready); got != "" {
		t.Errorf("ready reason = %q", got)
	}
	byFile := map[string]analyze.Unit{"app.py": ready}
	h := &Hot{Function: "apply", File: "app.py", Line: 2, SelfMS: 10, TotalMS: 10, TotalPct: 50}
	if got := profileAdvice(byFile, ready, h, true); !strings.Contains(got, "`bridge` keeps `apply` in the source language") {
		t.Errorf("blocked export advice = %q", got)
	}
	h.Function, h.Line = "plain", 6
	if got := profileAdvice(byFile, ready, h, false); !strings.Contains(got, "Hot and exported by `app.py`") {
		t.Errorf("export advice = %q", got)
	}
	none := analyze.Unit{ID: "none.py", Files: []string{"none.py"}, Status: "ready"}
	if got := profileAdvice(byFile, none, h, true); !strings.Contains(got, "must stay in the source language") {
		t.Errorf("no export advice = %q", got)
	}
}

func TestProfileCallerAdviceNeedsMajorityAndPortableCaller(t *testing.T) {
	byFile := map[string]analyze.Unit{
		"caller.py": {
			ID: "caller.py", Files: []string{"caller.py"}, Status: "ready", Bridgeable: 1,
			Exports: []analyze.Export{{Name: "run", Line: 1}},
		},
	}
	h := &Hot{
		Function: "step", File: "callee.py", Line: 2, TotalMS: 100,
		Callers: []Caller{
			{Function: "run", File: "caller.py", Line: 1, TotalMS: 40},
			{Function: "other", File: "caller.py", Line: 5, TotalMS: 35},
		},
	}
	if got := profileCallerAdvice(byFile, h); got != "" {
		t.Fatalf("a caller below half was treated as dominant: %q", got)
	}
	h.Callers[0].TotalMS = 50
	if got := profileCallerAdvice(byFile, h); !strings.Contains(got, "Mostly called by `run`") {
		t.Fatalf("dominant caller advice = %q", got)
	}
	u := byFile["caller.py"]
	u.Status = "blocked"
	byFile["caller.py"] = u
	if got := profileCallerAdvice(byFile, h); got != "" {
		t.Fatalf("a caller from a non-portable unit was suggested: %q", got)
	}
}

func TestProfileAdviceWithRunRejectsShortRunsAndTinyExports(t *testing.T) {
	unit := analyze.Unit{
		ID: "app.py", Files: []string{"app.py"}, Status: "ready", Bridgeable: 1,
		Exports: []analyze.Export{{Name: "work", Line: 3}},
	}
	byFile := map[string]analyze.Unit{"app.py": unit}
	hot := &Hot{Function: "work", File: "app.py", Line: 3, TotalPct: 10, Share: 10}
	for _, tc := range []struct {
		name       string
		runMS      float64
		totalPct   float64
		hasCommand bool
		sampled    bool
		want       string
	}{
		{"short run", 50, 10, true, false, "Too little to call hot: 10% of a 50 ms run"},
		{"tiny share", 500, 2, true, false, "Too little to call hot: 2% of a 500 ms run"},
		{"long enough", 500, 10, true, false, "Hot and exported by `app.py`"},
		{"sampled import", 50, 10, true, true, "accounts for 10% of sampled CPU time"},
		{"unknown duration", 0, 10, true, false, "Hot and exported by `app.py`"},
		{"no command", 50, 10, false, false, "Hot and exported by `app.py`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hot.TotalPct, hot.Share = tc.totalPct, tc.totalPct
			got := profileAdviceWithRun(byFile, unit, hot, tc.sampled, tc.runMS, tc.hasCommand)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("advice = %q, want containing %q", got, tc.want)
			}
		})
	}
}
