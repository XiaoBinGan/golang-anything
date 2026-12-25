package profile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestMostlyWaitsChildSummaryAndWaitNotes(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		hot  Hot
		want bool
	}{
		{"unknown", Hot{}, false},
		{"below half", Hot{ChildPct: pct(49.9)}, false},
		{"at half", Hot{ChildPct: pct(50)}, true},
		{"above half", Hot{ChildPct: pct(100)}, true},
	}
	for _, tc := range cases {
		if got := tc.hot.MostlyWaits(); got != tc.want {
			t.Errorf("%s: MostlyWaits() = %v, want %v", tc.name, got, tc.want)
		}
	}

	summaries := []struct {
		childPct float64
		want     string
	}{
		{0, ""},
		{0.9, ""},
		{1, "1% of the run waits on child processes."},
		{39.9, "40% of the run waits on child processes."},
		{100, "100% of the run waits on child processes."},
	}
	for _, tc := range summaries {
		got := (Report{ChildPct: tc.childPct}).ChildSummary()
		if got != tc.want {
			t.Errorf("ChildSummary(%v) = %q, want %q", tc.childPct, got, tc.want)
		}
	}

	if notes := childWaitNotes([]Hot{{Function: "crunch", ChildPct: pct(49)}}); len(notes) != 0 {
		t.Fatalf("a function below half produced wait notes: %v", notes)
	}
	notes := childWaitNotes([]Hot{
		{Function: "one", ChildPct: pct(50)},
		{Function: "two", ChildPct: pct(75)},
		{Function: "three", ChildPct: pct(100)},
		{Function: "four", ChildPct: pct(60)},
	})
	if !reflect.DeepEqual(notes, []string{
		"Most of the time of `one`, `two`, `three` goes to waiting (child processes, sleeps, blocked reads, locks, queues): porting does not shorten a wait.",
	}) {
		t.Fatalf("wait notes = %#v", notes)
	}
}

func TestProfileAdviceDefersFunctionsMostlyWaitingOnChildProcesses(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	unit := analyze.Unit{
		ID: "io.py", Files: []string{"io.py"}, Status: "ready", Bridgeable: 2,
		Exports: []analyze.Export{{Name: "run", Line: 2}, {Name: "crunch", Line: 6}},
	}
	byFile := map[string]analyze.Unit{"io.py": unit}
	h := &Hot{
		Function: "run", File: "io.py", Line: 2, TotalMS: 100, TotalPct: 60, ChildPct: pct(60),
		Callers: []Caller{{Function: "crunch", File: "io.py", Line: 6, TotalMS: 90}},
	}
	got := profileAdvice(byFile, unit, h, false)
	if !strings.HasPrefix(got, "Hot, but 60% of its time waits on child processes. ") {
		t.Fatalf("waiting advice = %q", got)
	}
	if !strings.Contains(got, ChildAdvice) || strings.Contains(got, "Hot and exported") {
		t.Fatalf("waiting advice did not defer the port: %q", got)
	}
	// The child-wait decision comes before top-level and unit text, as upstream's report does.
	h.Function, h.Line, h.ChildPct = "<module>", 1, pct(80)
	if got := profileAdvice(byFile, unit, h, false); !strings.HasPrefix(got, "Hot, but 80% of its time waits on child processes. ") {
		t.Fatalf("top-level waiting advice = %q", got)
	}

	// Below half, the existing caller/export advice remains unchanged.
	h.Function, h.Line, h.ChildPct, h.Callers = "run", 2, pct(49.9), nil
	if got := profileAdvice(byFile, unit, h, false); !strings.HasPrefix(got, "Hot and exported by `io.py`") {
		t.Fatalf("below-half advice = %q", got)
	}
}

func TestAnnotateUnitsUsesChildWaitAdvice(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"io.py": "def run(x):\n    return x\n",
	})
	childPct := 75.0
	rep := Report{Hot: []Hot{{
		Function: "run", File: "io.py", Line: 1, TotalMS: 100, TotalPct: 100, ChildPct: &childPct,
	}}}
	annotateUnits(root, &rep, 0)
	if len(rep.Hot) != 1 {
		t.Fatalf("hot rows = %+v", rep.Hot)
	}
	if got := rep.Hot[0].Advice; !strings.HasPrefix(got, "Hot, but 75% of its time waits on child processes. ") {
		t.Fatalf("annotated advice = %q", got)
	}
}

func TestReportMarkdownShowsChildProcessSummaryOnlyWhenMeasured(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	rep := Report{
		Command: []string{"node", "bench.mjs"}, Seconds: 1, Samples: 10, ChildPct: 40,
		Hot: []Hot{{
			Function: "runAll", File: "lib.js", Line: 6, Share: 40, TotalPct: 40, ChildPct: pct(100),
			Unit: "lib.js", Advice: "Hot, but 100% of its time waits on child processes. " + ChildAdvice,
		}},
		Notes:   childWaitNotes([]Hot{{Function: "runAll", ChildPct: pct(100)}}),
		Written: "/tmp/cpuprofile",
	}
	md := rep.Markdown()
	for _, want := range []string{
		"## Child processes",
		"40% of the run waits on child processes. " + ChildAdvice,
		"Most of the time of `runAll` goes to waiting (child processes, sleeps, blocked reads, locks, queues): porting does not shorten a wait.",
		"## What to port",
		"100% of its time waits on child processes.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}

	quiet := Report{
		Command: []string{"node", "bench.mjs"}, ChildPct: 0.9,
		Hot: []Hot{{Function: "crunch", File: "lib.js", Line: 1, ChildPct: pct(49)}},
	}
	if md := quiet.Markdown(); strings.Contains(md, "## Child processes") {
		t.Fatalf("below-one-percent run printed a child section:\n%s", md)
	}

	// Even when no function in the repository was hot, a run that mostly waits on an unowned
	// child process still reports that wait.
	empty := Report{Command: []string{"node", "bench.mjs"}, ChildPct: 80}
	if md := empty.Markdown(); !strings.Contains(md, "## Child processes") ||
		!strings.Contains(md, "80% of the run waits on child processes. "+ChildAdvice) {
		t.Fatalf("empty report dropped child wait summary:\n%s", md)
	}
}
