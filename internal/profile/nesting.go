package profile

import (
	"fmt"
	"sort"
	"strings"
)

// Nesting says whether a tracing profile's call graph is complete enough to claim which hot
// functions called another hot function. A sampled stack or a tracer that misses threads, forks,
// stack switches, or profiler changes can only say "unknown", with the reason recorded.
type Nesting struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

const (
	nestingComplete = "complete"
	nestingUnknown  = "unknown"
)

// Above is a hot caller that contains another hot function in the traced run.
type Above struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

// Caller is one direct caller of a hot function and the time it spent underneath that function.
type Caller struct {
	Function string  `json:"function"`
	File     string  `json:"file"`
	Line     int     `json:"line"`
	TotalMS  float64 `json:"total_ms,omitempty"`
	Calls    int64   `json:"calls,omitempty"`
}

// pyGraph is cProfile's complete call graph: every code object the run entered and every recorded
// caller-to-callee edge with its call count.
type pyGraph struct {
	Nodes    []pyGraphNode `json:"nodes"`
	Edges    [][]int64     `json:"edges"`
	Greenlet bool          `json:"greenlet"`
}

type pyGraphNode struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function"`
	Calls    int64  `json:"calls"`
}

func unknownNesting(reason string) Nesting {
	return Nesting{Status: nestingUnknown, Reason: reason}
}

// gap explains why this graph cannot prove nesting. A complete Python call trace has exactly one
// entry call (the run's top-level frame), apart from the profiler's own final disable call.
func (g *pyGraph) gap() string {
	if g == nil {
		return "the call graph could not be read"
	}
	builtIn := func(part string) bool {
		for _, n := range g.Nodes {
			if n.File == "~" && strings.Contains(n.Function, part) {
				return true
			}
		}
		return false
	}
	called := make([]int64, len(g.Nodes))
	for _, edge := range g.Edges {
		if len(edge) != 3 {
			return "the call graph could not be read"
		}
		caller, callee, calls := edge[0], edge[1], edge[2]
		if caller < 0 || callee < 0 || caller >= int64(len(g.Nodes)) || callee >= int64(len(g.Nodes)) || calls < 0 {
			return "the call graph could not be read"
		}
		called[callee] += calls
	}
	if builtIn("_thread.start_") {
		return "the run started threads, and their calls lose their callers"
	}
	if builtIn("posix.fork") {
		return "the run forked, and the child can save over the profile"
	}
	if g.Greenlet {
		return "the run loaded greenlet, which switches stacks"
	}
	for _, part := range []string{"sys.setprofile", "sys.monitoring", "'enable' of '_lsprof"} {
		if builtIn(part) {
			return "the run changed the profiler while it was measured"
		}
	}
	var starts int64
	for i, n := range g.Nodes {
		ownStop := n.File == "~" && strings.Contains(n.Function, "'disable' of '_lsprof")
		if ownStop && called[i] > 0 {
			return "the run changed the profiler while it was measured"
		}
		if n.Calls < called[i] {
			return "the call counts do not add up"
		}
		missing := n.Calls - called[i]
		if ownStop && missing <= 1 {
			continue
		}
		starts += missing
	}
	if starts != 1 {
		return fmt.Sprintf("%d calls have no recorded caller, where only the start of the run should", starts)
	}
	return ""
}

// applyNesting attaches hot ancestors to each hot function when the call graph proves the relation.
// On any gap it returns an unknown status and leaves the report's hot rows untouched.
func applyNesting(repo string, hot []Hot, graph *pyGraph) Nesting {
	if reason := graph.gap(); reason != "" {
		return unknownNesting(reason)
	}
	type key struct {
		file     string
		function string
		line     int
	}
	keys := make([]*key, len(graph.Nodes))
	files := map[string]string{}
	for i, n := range graph.Nodes {
		file, ok := files[n.File]
		if !ok {
			file = profileFile(repo, n.File)
			files[n.File] = file
		}
		if file == "<outside>" {
			continue
		}
		keys[i] = &key{file: file, function: n.Function, line: n.Line}
	}
	callers := make([][]int, len(graph.Nodes))
	for _, edge := range graph.Edges {
		callers[edge[1]] = append(callers[edge[1]], int(edge[0]))
	}
	hotKeys := map[key]bool{}
	for _, h := range hot {
		hotKeys[key{file: h.File, function: h.Function, line: h.Line}] = true
	}
	allAbove := make([][]Above, len(hot))
	for index, h := range hot {
		own := key{file: h.File, function: h.Function, line: h.Line}
		starts := make([]int, 0, 1)
		for i, k := range keys {
			if k != nil && *k == own {
				starts = append(starts, i)
			}
		}
		if len(starts) == 0 {
			return unknownNesting(fmt.Sprintf("`%s` is missing from the call graph", h.Function))
		}
		seen := map[int]bool{}
		todo := append([]int(nil), starts...)
		for _, i := range starts {
			seen[i] = true
		}
		for len(todo) > 0 {
			i := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for _, caller := range callers[i] {
				if !seen[caller] {
					seen[caller] = true
					todo = append(todo, caller)
				}
			}
		}
		var above []Above
		dedup := map[Above]bool{}
		for i := range seen {
			k := keys[i]
			if k == nil || *k == own || !hotKeys[*k] {
				continue
			}
			a := Above{Function: k.function, File: k.file, Line: k.line}
			if !dedup[a] {
				dedup[a] = true
				above = append(above, a)
			}
		}
		sort.Slice(above, func(i, j int) bool {
			if above[i].Function != above[j].Function {
				return above[i].Function < above[j].Function
			}
			if above[i].File != above[j].File {
				return above[i].File < above[j].File
			}
			return above[i].Line < above[j].Line
		})
		allAbove[index] = above
	}
	for i := range hot {
		hot[i].Above = allAbove[i]
	}
	return Nesting{Status: nestingComplete}
}
