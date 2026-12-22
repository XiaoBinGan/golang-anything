package profile

import (
	"reflect"
	"strings"
	"testing"
)

func testGraph(nodes []pyGraphNode, edges [][]int64) *pyGraph {
	return &pyGraph{Nodes: nodes, Edges: edges}
}

func completeNestingGraph() *pyGraph {
	return testGraph([]pyGraphNode{
		{File: "~", Function: "<module>", Calls: 1},
		{File: "lib.py", Line: 1, Function: "main", Calls: 1},
		{File: "lib.py", Line: 3, Function: "v", Calls: 1},
		{File: "lib.py", Line: 5, Function: "w", Calls: 1},
		{File: "~", Function: "<method 'disable' of '_lsprof.Profiler' objects>", Calls: 1},
	}, [][]int64{{0, 1, 1}, {1, 2, 1}, {2, 3, 1}})
}

func TestApplyNestingFindsOnlyHotAncestorsInACompleteGraph(t *testing.T) {
	graph := completeNestingGraph()
	if reason := graph.gap(); reason != "" {
		t.Fatalf("complete graph has a gap: %s", reason)
	}
	hot := []Hot{
		{Function: "main", File: "lib.py", Line: 1},
		{Function: "v", File: "lib.py", Line: 3},
		{Function: "w", File: "lib.py", Line: 5},
	}
	nesting := applyNesting(t.TempDir(), hot, graph)
	if nesting.Status != nestingComplete || nesting.Reason != "" {
		t.Fatalf("nesting = %+v, want complete", nesting)
	}
	want := [][]Above{
		nil,
		{{Function: "main", File: "lib.py", Line: 1}},
		{{Function: "main", File: "lib.py", Line: 1}, {Function: "v", File: "lib.py", Line: 3}},
	}
	for i := range hot {
		if !reflect.DeepEqual(hot[i].Above, want[i]) {
			t.Errorf("%s above = %+v, want %+v", hot[i].Function, hot[i].Above, want[i])
		}
	}
}

func TestNestingGapRequiresOneStartAndConsistentCallerCounts(t *testing.T) {
	cases := []struct {
		name   string
		graph  *pyGraph
		reason string
	}{
		{
			name: "missing caller",
			graph: testGraph([]pyGraphNode{
				{File: "~", Function: "<module>", Calls: 1},
				{File: "lib.py", Function: "v", Calls: 2},
			}, [][]int64{{0, 1, 1}}),
			reason: "2 calls have no recorded caller",
		},
		{
			name: "extra caller",
			graph: testGraph([]pyGraphNode{
				{File: "~", Function: "<module>", Calls: 1},
				{File: "lib.py", Function: "v", Calls: 1},
			}, [][]int64{{0, 1, 2}}),
			reason: "do not add up",
		},
		{
			name: "out of range",
			graph: testGraph([]pyGraphNode{
				{File: "~", Function: "<module>", Calls: 1},
			}, [][]int64{{0, 7, 1}}),
			reason: "could not be read",
		},
		{
			name:   "no run entry",
			graph:  testGraph(nil, nil),
			reason: "0 calls have no recorded caller",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reason := c.graph.gap()
			if !strings.Contains(reason, c.reason) {
				t.Errorf("gap = %q, want it to contain %q", reason, c.reason)
			}
		})
	}
}

func TestNestingGapNoticesThreadsForksGreenletsAndProfilerChanges(t *testing.T) {
	for _, c := range []struct {
		name   string
		reason string
	}{
		{"<built-in method _thread.start_new_thread>", "threads"},
		{"<built-in method _thread.start_joinable_thread>", "threads"},
		{"<built-in method posix.fork>", "forked"},
		{"<built-in method sys.setprofile>", "profiler"},
		{"<built-in method sys.monitoring.set_events>", "profiler"},
		{"<method 'enable' of '_lsprof.Profiler' objects>", "profiler"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := testGraph([]pyGraphNode{
				{File: "~", Function: "<module>", Calls: 1},
				{File: "~", Function: c.name, Calls: 1},
			}, [][]int64{{0, 1, 1}})
			if reason := g.gap(); !strings.Contains(reason, c.reason) {
				t.Errorf("gap = %q, want it to mention %q", reason, c.reason)
			}
		})
	}
	g := completeNestingGraph()
	g.Greenlet = true
	if reason := g.gap(); !strings.Contains(reason, "greenlet") {
		t.Errorf("gap = %q, want greenlet", reason)
	}
	g = testGraph([]pyGraphNode{
		{File: "~", Function: "<module>", Calls: 1},
		{File: "~", Function: "<method 'disable' of '_lsprof.Profiler' objects>", Calls: 1},
	}, [][]int64{{0, 1, 1}})
	if reason := g.gap(); !strings.Contains(reason, "changed the profiler") {
		t.Errorf("gap = %q, want a profiler change", reason)
	}
}

func TestMarkdownSurfacesProvenAndUnprovenNesting(t *testing.T) {
	rep := Report{
		Samples: 1,
		Hot: []Hot{{
			Function: "helper",
			File:     "lib.py",
			Line:     3,
			Above:    []Above{{Function: "main", File: "lib.py", Line: 1}},
		}},
		Nesting: &Nesting{Status: nestingComplete},
	}
	md := rep.Markdown()
	if !strings.Contains(md, "Hot path: `helper` is under `main` (lib.py:1).") {
		t.Errorf("complete nesting is missing from markdown:\n%s", md)
	}
	rep.Nesting = &Nesting{Status: nestingUnknown, Reason: "the run started threads"}
	md = rep.Markdown()
	if !strings.Contains(md, "Hot-path nesting is unproven: the run started threads") {
		t.Errorf("unknown nesting reason is missing from markdown:\n%s", md)
	}
}

func TestApplyNestingLeavesRowsUntouchedWhenTheGraphCannotProveIt(t *testing.T) {
	g := testGraph([]pyGraphNode{
		{File: "~", Function: "<module>", Calls: 1},
		{File: "lib.py", Function: "v", Calls: 2},
	}, [][]int64{{0, 1, 1}})
	hot := []Hot{{Function: "v", File: "lib.py", Line: 3, Above: []Above{{Function: "kept"}}}}
	nesting := applyNesting(t.TempDir(), hot, g)
	if nesting.Status != nestingUnknown || !strings.Contains(nesting.Reason, "no recorded caller") {
		t.Fatalf("nesting = %+v, want unknown with the gap reason", nesting)
	}
	if len(hot[0].Above) != 1 || hot[0].Above[0].Function != "kept" {
		t.Errorf("unknown nesting must not write partial ancestors: %+v", hot[0].Above)
	}

	hot = []Hot{{Function: "absent", File: "lib.py", Line: 9}}
	nesting = applyNesting(t.TempDir(), hot, completeNestingGraph())
	if nesting.Status != nestingUnknown || !strings.Contains(nesting.Reason, "missing from the call graph") {
		t.Errorf("missing hot function should make nesting unknown: %+v", nesting)
	}
	if len(hot[0].Above) != 0 {
		t.Errorf("missing hot function gained ancestors: %+v", hot[0].Above)
	}
}
