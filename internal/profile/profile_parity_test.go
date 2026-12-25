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
