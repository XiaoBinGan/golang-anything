package profile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestProfileBatchParamFindsLoopArgument(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, root+"/src/caller.js", `function run(items) {
  let total = 0
  for (const item of items) {
    total += score(item)
  }
  return total
}
`)
	h := &Hot{
		Function: "score", File: "src/score.js", Line: 1, TotalMS: 100, Calls: 100000,
		Exported: true, Params: []string{"text", "weight"},
		Callers: []Caller{{Function: "run", File: "src/caller.js", Line: 1, TotalMS: 80}},
	}
	if got := profileBatchParam(root, h); got != "score:text" {
		t.Fatalf("batch param = %q, want score:text", got)
	}
	h.Callers[0].TotalMS = 20
	if got := profileBatchParam(root, h); got != "" {
		t.Fatalf("minor caller produced a batch suggestion: %q", got)
	}
}

func TestAnnotateUnitsPopulatesExportedParamsBatchAndCompiled(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"steps.py": `@numba.njit
def compiled(x):
    return x + 1

def wrapper(x):
    return compiled(x)

def caller(items):
    total = 0
    for item in items:
        total += wrapper(item)
    return total
`,
	})
	rep := Report{Hot: []Hot{
		{Function: "compiled", File: "steps.py", Line: 2, TotalMS: 100, TotalPct: 60, Share: 60, Calls: 10},
		{Function: "wrapper", File: "steps.py", Line: 5, TotalMS: 100, TotalPct: 60, Share: 30, Calls: 100000,
			Callers: []Caller{{Function: "caller", File: "steps.py", Line: 8, TotalMS: 80}}},
	}}
	annotateUnits(root, &rep, 10)
	if rep.Schema != ProfileSchema || rep.Language != "python" {
		t.Fatalf("schema/language = %q/%q", rep.Schema, rep.Language)
	}
	if len(rep.Compiled) != 1 || rep.Compiled[0] != (Compiled{Name: "compiled", File: "steps.py", Line: 2, By: "numba"}) {
		t.Fatalf("compiled = %+v", rep.Compiled)
	}
	byName := map[string]Hot{}
	for _, h := range rep.Hot {
		byName[h.Function] = h
	}
	compiled := byName["compiled"]
	// analyze does not offer a decorator-compiled function to the bridge; the profile still
	// reports its call cost and replaces the generic advice with the compiled-code explanation.
	if compiled.Exported || compiled.NsPerCall == nil || *compiled.NsPerCall != 10e6 {
		t.Fatalf("compiled row = %+v", compiled)
	}
	if !strings.Contains(compiled.Advice, "Already compiled by numba") {
		t.Fatalf("compiled advice = %q", compiled.Advice)
	}
	wrapper := byName["wrapper"]
	if !wrapper.Exported || wrapper.Batch != "wrapper:x" || wrapper.NsPerCall == nil || *wrapper.NsPerCall != 1000 {
		t.Fatalf("wrapper row = %+v", wrapper)
	}
	if !strings.Contains(wrapper.Advice, "It calls `compiled` compiled by numba") {
		t.Fatalf("caller-of-compiled advice = %q", wrapper.Advice)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"schema":"rust-anything/profile@1"`, `"language":"python"`, `"compiled":[{`,
		`"exported":true`, `"params":["x"]`, `"batch":"wrapper:x"`, `"ns_per_call":1000`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("report JSON missing %s:\n%s", want, raw)
		}
	}
}

func TestProfileAdviceBlockedWaitComesBeforeChildWait(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	unit := unitForAdviceTest()
	h := &Hot{
		Function: "run", File: "io.py", Line: 2, TotalMS: 100, TotalPct: 60,
		BlockedPct: pct(60), ChildPct: pct(80),
	}
	got := profileAdvice(byFileForAdviceTest(unit), unit, h, false)
	if !strings.HasPrefix(got, "Hot, but 60% of its time is spent waiting") ||
		!strings.Contains(got, "porting will not shorten a wait") || strings.Contains(got, ChildAdvice) {
		t.Fatalf("blocked advice = %q", got)
	}
	h.BlockedPct = pct(49.9)
	if got := profileAdvice(byFileForAdviceTest(unit), unit, h, false); !strings.Contains(got, "waits on child processes") {
		t.Fatalf("child advice after sub-half blocked = %q", got)
	}
}

func TestChildSummaryNamesTheBusiestWaitSite(t *testing.T) {
	rep := Report{
		ChildPct: 40,
		ChildProcesses: []ChildProcess{
			{Command: "sleep", File: "lib.js", Line: 6, Function: "runAll", MS: 6, Share: 40},
			{Function: "other", File: "lib.js", Line: 9, MS: 2, Share: 10},
		},
	}
	if got, want := rep.ChildSummary(), "40% of the run waits on child processes (mostly `sleep` from `lib.js:6`)."; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
	rep.ChildProcesses = rep.ChildProcesses[:1]
	if got, want := rep.ChildSummary(), "40% of the run waits on child processes (`sleep` from `lib.js:6`)."; got != want {
		t.Fatalf("single summary = %q, want %q", got, want)
	}
	rep.ChildProcesses[0].Command = ""
	rep.ChildProcesses[0].Function = "runAll"
	if got, want := rep.ChildSummary(), "40% of the run waits on child processes (from `runAll` at `lib.js:6`)."; got != want {
		t.Fatalf("function summary = %q, want %q", got, want)
	}
}

func unitForAdviceTest() analyze.Unit {
	return analyze.Unit{
		ID: "io.py", Files: []string{"io.py"}, Status: "ready", Bridgeable: 2,
		Exports: []analyze.Export{{Name: "run", Line: 2}, {Name: "crunch", Line: 6}},
	}
}

func byFileForAdviceTest(unit analyze.Unit) map[string]analyze.Unit {
	return map[string]analyze.Unit{"io.py": unit}
}

// TestHotJSONMatchesUpstreamShape pins the two fields upstream tests read directly: the
// function name is `name` and `portable` is a bool. Go's explanation is an additive field.
func TestHotJSONMatchesUpstreamShape(t *testing.T) {
	h := Hot{Function: "lev", File: "lib.py", Line: 2, Unit: "lib.py", Exported: true, Portable: true}
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["name"] != "lev" {
		t.Errorf("name = %v, want lev; JSON: %s", fields["name"], raw)
	}
	if _, found := fields["function"]; found {
		t.Errorf("old `function` field survived: %s", raw)
	}
	if portable, ok := fields["portable"].(bool); !ok || !portable {
		t.Errorf("portable = %#v, want true; JSON: %s", fields["portable"], raw)
	}
	if _, found := fields["portable_reason"]; found {
		t.Errorf("empty portable_reason should be omitted: %s", raw)
	}

	h.Portable, h.PortableReason = false, "stays in the original"
	raw, err = json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if portable, ok := fields["portable"].(bool); !ok || portable {
		t.Errorf("portable = %#v, want false; JSON: %s", fields["portable"], raw)
	}
	if fields["portable_reason"] != "stays in the original" {
		t.Errorf("portable_reason = %v; JSON: %s", fields["portable_reason"], raw)
	}

	// Upstream JSON without Go's extension unmarshals back into the same row.
	var decoded Hot
	if err := json.Unmarshal([]byte(`{"name":"run","file":"calc.py","line":1,"unit":"calc.py","portable":true}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Function != "run" || !decoded.Portable {
		t.Errorf("decoded = %+v", decoded)
	}
}

// TestPortabilityIsUpstreamStatusNotExportCount: upstream marks a unit portable when it is
// neither keep nor blocked, even when no export can cross a bridge yet.
func TestPortabilityIsUpstreamStatusNotExportCount(t *testing.T) {
	ready := analyze.Unit{ID: "app.py", Files: []string{"app.py"}, Status: "ready"}
	if portable, reason := profilePortability(ready); !portable || reason != "no export a bridge can carry" {
		t.Errorf("prepared unit = (%v, %q), want (true, no export a bridge can carry)", portable, reason)
	}
	keep := analyze.Unit{ID: "kept.py", Status: "keep", Notes: []string{"uses native state"}}
	if portable, reason := profilePortability(keep); portable || !strings.Contains(reason, "stays in the original") {
		t.Errorf("keep unit = (%v, %q), want (false, stays in the original)", portable, reason)
	}
	blocked := analyze.Unit{ID: "blocked.py", Status: "blocked"}
	if portable, _ := profilePortability(blocked); portable {
		t.Error("blocked unit reported portable")
	}
}

// TestRunFallsBackToRepositoryLanguageForTheWorkloadHint mirrors upstream's Python and Go
// repos given a command that names no profiler (a shell script is a profiled workload in Go, so
// `make` stands in): the error names the subcommand, the repository as given, and the suggestion.
func TestRunFallsBackToRepositoryLanguageForTheWorkloadHint(t *testing.T) {
	py := t.TempDir()
	writeProfileFixture(t, py+"/app.py", "def work():\n    return 1\n")
	if _, err := Run(Options{Repo: py, Command: []string{"make", "bench"}}); err == nil ||
		!strings.Contains(err.Error(), "for Python, give the interpreter and script: `golang-anything profile "+py+" -- python3 bench.py`") {
		t.Errorf("python fallback error = %v", err)
	}
	goRepo := t.TempDir()
	writeProfileFixture(t, goRepo+"/go.mod", "module demo\n\ngo 1.22\n")
	writeProfileFixture(t, goRepo+"/main.go", "package main\n\nfunc main() {}\n")
	if _, err := Run(Options{Repo: goRepo, Command: []string{"make", "bench"}}); err == nil ||
		!strings.Contains(err.Error(), "for Go, profile a benchmark or test: `golang-anything profile "+goRepo+" -- go test -run XXX -bench . ./pkg`") {
		t.Errorf("go fallback error = %v", err)
	}
}
