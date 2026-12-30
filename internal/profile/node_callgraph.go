package profile

import (
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/walk"
)

// nodeSpawns are the node:child_process functions that block until the child exits. async
// spawn()/fork() only start a child and are not waits this profile can attribute.
func isNodeSpawn(name string) bool {
	switch name {
	case "execSync", "execFileSync", "spawnSync":
		return true
	}
	return false
}

// nodeCPUNode is the part of a V8 .cpuprofile node the call graph needs. The older cpuProfile
// type stays free of children and timestamps so existing package callers keep their shape.
type nodeCPUNode struct {
	ID        int              `json:"id"`
	CallFrame nodeCPUCallFrame `json:"callFrame"`
	HitCount  int              `json:"hitCount"`
	Children  []int            `json:"children"`
}

// nodeCPUCallFrame is V8's callFrame, also used to adapt the older cpuProfile type.
type nodeCPUCallFrame struct {
	FunctionName string `json:"functionName"`
	URL          string `json:"url"`
	LineNumber   int    `json:"lineNumber"`
	ColumnNumber int    `json:"columnNumber"`
}

// nodeCPUProfile is the full V8 profile: samples, node children and the microsecond clock.
type nodeCPUProfile struct {
	Nodes     []nodeCPUNode `json:"nodes"`
	Samples   []int         `json:"samples"`
	StartTime float64       `json:"startTime"`
	EndTime   float64       `json:"endTime"`
}

// nodeFrameKey identifies a repository frame after source-map placement. The line is part of
// the identity, matching V8's callFrame, so overloads with the same name stay separate.
type nodeFrameKey struct {
	file     string
	function string
	line     int
}

type nodeFrame struct {
	key      *nodeFrameKey
	selfMS   float64
	children []int
	spawn    bool
	callback bool // an unnamed frame: it stays on the stack but is not chosen as a caller
}

type nodeAcc struct {
	selfMS  float64
	totalMS float64
	spawnMS float64 // waits started directly under this function (or an unnamed callback it owns)
	waitsMS float64 // waits anywhere under this function, including its callees
	count   int     // samples whose leaf is this function
	callers map[nodeFrameKey]float64
}

type activeNode struct {
	key      nodeFrameKey
	callback bool
}

// summariseMappedDetail turns a V8 .cpuprofile into self and inclusive time, sampled caller
// edges, and synchronous child-process waits. V8 does not report call counts, so Calls stays 0.
// The last return value is the whole run's wait share (including waits with no user caller).
func summariseMappedDetail(prof nodeCPUProfile, repo string) ([]Hot, int, []ScriptMap, float64) {
	hot, total, maps, childPct, _ := summariseMappedDetails(prof, repo)
	return hot, total, maps, childPct
}

// summariseMappedDetails is summariseMappedDetail plus the wait sites, longest first. The older
// four-value shape stays for callers that only need the run-level wait share.
func summariseMappedDetails(prof nodeCPUProfile, repo string) ([]Hot, int, []ScriptMap, float64, []ChildProcess) {
	total := len(prof.Samples)
	if total == 0 {
		// V8 profiles from some producers omit samples but keep hitCount. Upstream counts such a
		// profile as one sampling unit so hitCount still becomes time instead of an empty report.
		total = 1
	}
	durationMS := 0.0
	if prof.EndTime > prof.StartTime {
		durationMS = (prof.EndTime - prof.StartTime) / 1000
	}
	perSample := 0.0
	if durationMS > 0 {
		perSample = durationMS / float64(total)
	}
	countByID := map[int]int{}
	for _, id := range prof.Samples {
		countByID[id]++
	}
	maps := newMappedScripts(repo)
	frames := map[int]*nodeFrame{}
	isChild := map[int]bool{}
	for _, n := range prof.Nodes {
		name := n.CallFrame.FunctionName
		url := n.CallFrame.URL
		frame := &nodeFrame{
			selfMS:   float64(n.HitCount) * perSample,
			children: n.Children,
			spawn:    url == "node:child_process" && isNodeSpawn(name),
			callback: name == "",
		}
		for _, child := range n.Children {
			isChild[child] = true
		}
		// The frame is kept even without a key so its children still sit under the nearest
		// repository caller: library, runtime and ignored source-map frames are transparent.
		frames[n.ID] = frame
		if walk.IsFileURL(url) {
			// V8 reports file URLs, not filesystem paths, and percent-encodes spaces, # and %.
			// Without decoding, a perfectly local source frame looks like <outside> and its time
			// disappears from the report. Remote file URLs are installed code, not this repo.
			if !walk.IsLocalFileURL(url) {
				continue
			}
			decoded, ok := walk.FileURLPath(url, repo)
			if !ok {
				continue
			}
			url = decoded
		}
		if url == "" || strings.HasPrefix(url, "node:") || strings.HasPrefix(name, "wasm-function") ||
			strings.Contains(url, "/node_modules/") {
			continue
		}
		file := relTo(repo, url)
		if file == "<outside>" {
			continue
		}
		lineNumber, columnNumber := n.CallFrame.LineNumber, n.CallFrame.ColumnNumber
		if lineNumber < 0 {
			lineNumber = 0
		}
		if columnNumber < 0 {
			columnNumber = 0
		}
		line := lineNumber + 1
		// Read the map for every repository frame, not only leaves or sampled frames: a script
		// can appear only as a caller and still needs to be reported in the source-map summary.
		if abs, err := filepath.Abs(url); err == nil {
			mappedFile, mappedLine, mapped, library := maps.place(abs, file, lineNumber, columnNumber)
			if library {
				continue
			}
			if mapped {
				file, line = mappedFile, mappedLine
			}
		}
		shown := name
		if shown == "" {
			shown = "(top level)"
		}
		frame.key = &nodeFrameKey{file: file, function: shown, line: line}
	}
	// Inclusive time per node, depth first. A malformed cycle is cut by returning 0 for the
	// back edge instead of recursing forever.
	memo := map[int]float64{}
	visiting := map[int]bool{}
	var totalAt func(int) float64
	totalAt = func(id int) float64 {
		if value, ok := memo[id]; ok {
			return value
		}
		frame, ok := frames[id]
		if !ok {
			return 0
		}
		if visiting[id] {
			return 0
		}
		visiting[id] = true
		value := frame.selfMS
		for _, child := range frame.children {
			value += totalAt(child)
		}
		delete(visiting, id)
		memo[id] = value
		return value
	}
	accs := map[nodeFrameKey]*nodeAcc{}
	acc := func(key nodeFrameKey) *nodeAcc {
		a := accs[key]
		if a == nil {
			a = &nodeAcc{callers: map[nodeFrameKey]float64{}}
			accs[key] = a
		}
		return a
	}
	nearestNamed := func(active []activeNode) (nodeFrameKey, bool) {
		for i := len(active) - 1; i >= 0; i-- {
			if !active[i].callback {
				return active[i].key, true
			}
		}
		return nodeFrameKey{}, false
	}
	onStack := func(active []activeNode, key nodeFrameKey) bool {
		for i := len(active) - 1; i >= 0; i-- {
			if active[i].key == key {
				return true
			}
		}
		return false
	}
	type item struct {
		id     int
		active []activeNode
	}
	roots := make([]int, 0)
	seenRoot := map[int]bool{}
	for _, n := range prof.Nodes {
		if !isChild[n.ID] && !seenRoot[n.ID] {
			seenRoot[n.ID] = true
			roots = append(roots, n.ID)
		}
	}
	unowned := 0.0
	stack := make([]item, 0, len(roots))
	for _, id := range roots {
		stack = append(stack, item{id: id})
	}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		frame, ok := frames[top.id]
		if !ok {
			continue
		}
		if frame.spawn {
			// The outermost blocking call owns its whole subtree: execSync calls spawnSync, and
			// the inner one must not be counted again. Attribute it to the nearest named user
			// frame; every user frame on the stack waits underneath it.
			waited := totalAt(top.id)
			if caller, ok := nearestNamed(top.active); ok {
				acc(caller).spawnMS += waited
				seen := map[nodeFrameKey]bool{}
				for _, active := range top.active {
					if !seen[active.key] {
						seen[active.key] = true
						acc(active.key).waitsMS += waited
					}
				}
			} else {
				unowned += waited
			}
			continue
		}
		next := top.active
		if frame.key != nil {
			key := *frame.key
			a := acc(key)
			a.selfMS += frame.selfMS
			a.count += countByID[top.id]
			if !onStack(top.active, key) {
				inclusive := totalAt(top.id)
				a.totalMS += inclusive
				if caller, ok := nearestNamed(top.active); ok && caller != key {
					acc(key).callers[caller] += inclusive
				}
			}
			// Anonymous callbacks stay on the stack too; the caller lookup above skips them.
			next = make([]activeNode, len(top.active)+1)
			copy(next, top.active)
			next[len(top.active)] = activeNode{key: key, callback: frame.callback}
		}
		for _, child := range frame.children {
			stack = append(stack, item{id: child, active: next})
		}
	}
	waitStarted := unowned
	for _, a := range accs {
		waitStarted += a.spawnMS
	}
	reportChildPct := 0.0
	if durationMS > 0 {
		if pct := 100 * waitStarted / durationMS; pct >= 1 {
			reportChildPct = math.Min(pct, 100)
		}
	}
	childProcesses := make([]ChildProcess, 0)
	for key, a := range accs {
		if durationMS <= 0 || a.spawnMS/durationMS*100 < 1 {
			continue
		}
		childProcesses = append(childProcesses, ChildProcess{
			File:     key.file,
			Line:     key.line,
			Function: key.function,
			MS:       a.spawnMS,
			Share:    math.Min(100, 100*a.spawnMS/durationMS),
		})
	}
	// A child-process wait belongs to the call site, not always to the function's first line.
	// Read each file only when one of its functions actually waits, and fall back to the
	// function's line when the source names several different programs.
	callsByFile := map[string][]nodeSpawnCall{}
	for i := range childProcesses {
		cp := &childProcesses[i]
		calls, ok := callsByFile[cp.File]
		if !ok {
			calls = nodeSpawnCallsIn(repo, cp.File)
			callsByFile[cp.File] = calls
		}
		if line, command, ok := nodeSpawnCallSite(calls, cp.Function, cp.Line); ok {
			cp.Line = line
			cp.Command = command
		}
	}
	sort.Slice(childProcesses, func(i, j int) bool {
		if childProcesses[i].MS != childProcesses[j].MS {
			return childProcesses[i].MS > childProcesses[j].MS
		}
		if childProcesses[i].File != childProcesses[j].File {
			return childProcesses[i].File < childProcesses[j].File
		}
		if childProcesses[i].Line != childProcesses[j].Line {
			return childProcesses[i].Line < childProcesses[j].Line
		}
		return childProcesses[i].Function < childProcesses[j].Function
	})
	hot := make([]Hot, 0, len(accs))
	for key, a := range accs {
		if a.count == 0 && a.totalMS == 0 {
			continue
		}
		h := Hot{
			Function: key.function,
			File:     key.file,
			Line:     key.line,
			SelfMS:   a.selfMS,
			TotalMS:  a.totalMS,
			Share:    float64(a.count) / float64(total) * 100,
		}
		if durationMS > 0 {
			h.TotalPct = 100 * a.totalMS / durationMS
		}
		if a.totalMS > 0 {
			if pct := 100 * a.waitsMS / a.totalMS; pct >= 1 {
				pct = math.Min(pct, 100)
				h.ChildPct = &pct
			}
		}
		for caller, ms := range a.callers {
			h.Callers = append(h.Callers, Caller{
				Function: caller.function,
				File:     caller.file,
				Line:     caller.line,
				TotalMS:  ms,
			})
		}
		sort.Slice(h.Callers, func(i, j int) bool {
			if h.Callers[i].TotalMS != h.Callers[j].TotalMS {
				return h.Callers[i].TotalMS > h.Callers[j].TotalMS
			}
			if h.Callers[i].Function != h.Callers[j].Function {
				return h.Callers[i].Function < h.Callers[j].Function
			}
			if h.Callers[i].File != h.Callers[j].File {
				return h.Callers[i].File < h.Callers[j].File
			}
			return h.Callers[i].Line < h.Callers[j].Line
		})
		hot = append(hot, h)
	}
	sortHot(hot)
	return hot, total, maps.summary(), reportChildPct, childProcesses
}
