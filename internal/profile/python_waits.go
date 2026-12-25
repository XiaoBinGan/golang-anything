package profile

import "strings"

// Python's cProfile counts wall time. A sleep, a lock, a queue get, a socket read or a thread
// join is therefore charged to its caller as if it were work. These helpers name those calls and
// fold their measured time into the caller's wait total so porting advice and Amdahl ceilings do
// not treat an unavoidable wait as movable work.

func pythonBaseName(file string) string {
	if i := strings.LastIndexAny(file, `/\`); i >= 0 {
		return file[i+1:]
	}
	return file
}

// pythonBlocking reports a call in Python's runtime that blocks the calling thread.
func pythonBlocking(file, name string, stdlib bool) bool {
	if file == "~" {
		return strings.Contains(name, "time.sleep") ||
			strings.Contains(name, "select.select") ||
			strings.Contains(name, "select.poll") ||
			strings.Contains(name, "posix.waitpid") ||
			(strings.Contains(name, "_thread.lock' objects") &&
				(strings.Contains(name, "'acquire'") || strings.Contains(name, "'__enter__'"))) ||
			(strings.Contains(name, "_socket.socket' objects") &&
				(pythonContainsAny(name, "'recv", "'accept'", "'connect'", "'sendall'", "'send'")))
	}
	if !stdlib {
		return false
	}
	switch pythonBaseName(file) {
	case "threading.py":
		switch name {
		case "wait", "join", "_wait_for_tstate_lock", "acquire":
			return true
		}
	case "queue.py":
		switch name {
		case "get", "put", "join":
			return true
		}
	case "_base.py":
		switch name {
		case "result", "exception", "wait", "as_completed":
			return true
		}
	case "selectors.py":
		return name == "select"
	case "socket.py":
		switch name {
		case "accept", "readinto", "recv_into":
			return true
		}
	case "ssl.py":
		switch name {
		case "read", "recv", "do_handshake":
			return true
		}
	case "pool.py":
		switch name {
		case "get", "wait", "map", "join":
			return true
		}
	}
	return false
}

func pythonContainsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

// pythonHandsOff reports a call that starts threads or hands work to a pool. What it runs is not
// in this profile, so the caller's own time does not describe the work.
func pythonHandsOff(file, name string, stdlib bool) bool {
	if !stdlib {
		return false
	}
	switch pythonBaseName(file) {
	case "threading.py":
		return name == "start"
	case "thread.py", "process.py":
		return name == "submit" || name == "map"
	case "pool.py":
		switch name {
		case "apply_async", "map_async", "starmap", "imap":
			return true
		}
	}
	return false
}

// pythonSpawn reports a call that waits for a child process: subprocess.run and its kin, a
// Popen's communicate/wait/__exit__ (with Popen), and os.system.
func pythonSpawn(file, name string) bool {
	base := pythonBaseName(file)
	if base == "subprocess.py" {
		switch name {
		case "run", "call", "check_call", "check_output", "getoutput", "getstatusoutput", "communicate", "wait", "__exit__":
			return true
		}
	}
	if base == "os.py" && name == "system" {
		return true
	}
	return file == "~" && (name == "<built-in method posix.system>" || name == "<built-in method nt.system>")
}

// pythonBlockedWaits charges each user function the blocking time of calls it makes itself and
// notes functions that hand work to threads. Pool.map is special: it materializes a lazy iterable
// synchronously before waiting in ApplyResult.get. Only the get edge confirms a wait; the rest
// could be input preparation, so it is kept as an uncertain upper bound.
func pythonBlockedWaits(rows []pyRow, repo string, functions map[pyUserKey]*pyAcc) {
	stdlib := map[string]bool{}
	for _, r := range rows {
		if r.Stdlib {
			stdlib[r.File] = true
		}
	}
	for _, e := range rows {
		isStd := stdlib[e.File]
		blocking := pythonBlocking(e.File, e.Function, isStd)
		handsOff := pythonHandsOff(e.File, e.Function, isStd)
		if !blocking && !handsOff {
			continue
		}
		// A pool map's wait is only the time its callers spent in ApplyResult.get. cProfile
		// aggregates callers, so deduct the preparation time from every edge for a conservative
		// lower bound rather than attributing another caller's wait to this one.
		hasPoolTimes := false
		waited, preparation := 0.0, 0.0
		if blocking && e.Function == "map" {
			hasPoolTimes = true
			for _, get := range rows {
				if get.File != e.File || get.Function != "get" {
					continue
				}
				for _, c := range get.Callers {
					if c.File == e.File && c.Line == e.Line && c.Function == e.Function {
						waited += c.TotalS * 1000
					}
				}
			}
			preparation = e.TotalS*1000 - waited
			if preparation < 0 {
				preparation = 0
			}
		}
		for _, c := range e.Callers {
			cfile := profileFile(repo, c.File)
			if cfile == "<outside>" {
				continue
			}
			acc := functions[pyUserKey{file: cfile, name: c.Function, line: c.Line}]
			if acc == nil {
				continue
			}
			if blocking {
				edge := c.TotalS * 1000
				if hasPoolTimes {
					confirmed := edge - preparation
					if confirmed < 0 {
						confirmed = 0
					}
					acc.blockedMS += confirmed
					uncertain := minFloat(edge, waited) - confirmed
					if uncertain < 0 {
						uncertain = 0
					}
					acc.uncertainPoolMS += uncertain
				} else {
					acc.blockedMS += edge
				}
			}
			acc.handsOff = acc.handsOff || handsOff
		}
	}
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// pyFrameKey is a raw cProfile frame (including runtime frames) used while following waits.
type pyFrameKey struct {
	file string
	name string
	line int
}

type pyWaitEdge struct {
	node  int
	share float64
}

// pyWaitGraph is a call graph over tracing-profile frames. spawn is the wait started directly by
// a frame; total is its inclusive time.
type pyWaitGraph struct {
	total   []float64
	spawn   []float64
	callees [][]pyWaitEdge
	callers [][]int
}

// waits returns the wait under each frame, counting only frames accepted by only: its own, plus
// each accepted callee's wait in the share of the callee's time spent under it, never more than
// its total. Recursion shares one total per strongly connected component, so no wait travels a
// cycle twice.
func (g *pyWaitGraph) waits(only func(int) bool) []float64 {
	n := len(g.total)
	relevant := make([]bool, n)
	var todo []int
	for i := 0; i < n; i++ {
		if g.spawn[i] > 0 && only(i) {
			todo = append(todo, i)
		}
	}
	for len(todo) > 0 {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if relevant[i] {
			continue
		}
		relevant[i] = true
		for _, caller := range g.callers[i] {
			if !relevant[caller] {
				todo = append(todo, caller)
			}
		}
	}
	wait := make([]float64, n)
	component := make([]int, n)
	for i := range component {
		component[i] = -1
	}
	for id, scc := range pySCCs(g.callees, relevant) {
		for _, m := range scc {
			component[m] = id
		}
		own := 0.0
		for _, m := range scc {
			if only(m) {
				own += g.spawn[m]
			}
		}
		under := 0.0
		for _, m := range scc {
			for _, edge := range g.callees[m] {
				if relevant[edge.node] && component[edge.node] != id && only(edge.node) {
					under += edge.share * wait[edge.node]
				}
			}
		}
		for _, m := range scc {
			wait[m] = minFloat(own+under, maxFloat(g.total[m], g.spawn[m]))
		}
	}
	return wait
}

// confirmed returns the waits known to occur under each frame: its own, plus from each callee the
// part the callee's other callers cannot account for (its waits less the time it spent under
// them). A per-caller share would charge a shared helper's wait to callers that only ran its CPU
// work. Calls inside a recursive component confirm nothing for its other members.
func (g *pyWaitGraph) confirmed() []float64 {
	n := len(g.total)
	relevant := make([]bool, n)
	var todo []int
	for i := 0; i < n; i++ {
		if g.spawn[i] > 0 {
			todo = append(todo, i)
		}
	}
	for len(todo) > 0 {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if relevant[i] {
			continue
		}
		relevant[i] = true
		for _, caller := range g.callers[i] {
			if !relevant[caller] {
				todo = append(todo, caller)
			}
		}
	}
	wait := make([]float64, n)
	component := make([]int, n)
	for i := range component {
		component[i] = -1
	}
	for id, scc := range pySCCs(g.callees, relevant) {
		for _, m := range scc {
			component[m] = id
		}
		for _, m := range scc {
			under := 0.0
			for _, edge := range g.callees[m] {
				if relevant[edge.node] && component[edge.node] != id {
					part := wait[edge.node] - (1-edge.share)*g.total[edge.node]
					if part > 0 {
						under += part
					}
				}
			}
			wait[m] = minFloat(g.spawn[m]+under, maxFloat(g.total[m], g.spawn[m]))
		}
	}
	return wait
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// pySCCs returns strongly connected components with callees before their callers: Tarjan's
// algorithm without recursion, restricted to relevant frames.
func pySCCs(edges [][]pyWaitEdge, relevant []bool) [][]int {
	n := len(edges)
	index := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	var out [][]int
	next := 0
	for start := 0; start < n; start++ {
		if !relevant[start] || index[start] != -1 {
			continue
		}
		index[start], low[start] = next, next
		next++
		stack = append(stack, start)
		onStack[start] = true
		type frame struct {
			v, edge int
		}
		work := []frame{{start, 0}}
		for len(work) > 0 {
			top := &work[len(work)-1]
			v := top.v
			if top.edge < len(edges[v]) {
				w := edges[v][top.edge].node
				top.edge++
				if !relevant[w] {
					continue
				}
				if index[w] == -1 {
					index[w], low[w] = next, next
					next++
					stack = append(stack, w)
					onStack[w] = true
					work = append(work, frame{w, 0})
				} else if onStack[w] && index[w] < low[v] {
					low[v] = index[w]
				}
				continue
			}
			work = work[:len(work)-1]
			if len(work) > 0 {
				parent := work[len(work)-1].v
				if low[v] < low[parent] {
					low[parent] = low[v]
				}
			}
			if low[v] == index[v] {
				var scc []int
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				out = append(out, scc)
			}
		}
	}
	return out
}

// pythonChildWaits follows waits on child processes through library frames. Each user function
// gets the waits under it (waitsMS) and the ones it starts itself (spawnMS). Returns waits under
// library frames that have no user caller.
func pythonChildWaits(rows []pyRow, repo string, functions map[pyUserKey]*pyAcc) float64 {
	stdlib := map[string]bool{}
	for _, r := range rows {
		if r.Stdlib {
			stdlib[r.File] = true
		}
	}
	isSpawn := func(k pyFrameKey) bool {
		return pythonSpawn(k.file, k.name) && (k.file == "~" || stdlib[k.file])
	}
	anySpawn := false
	for _, r := range rows {
		if isSpawn(pyFrameKey{r.File, r.Function, r.Line}) {
			anySpawn = true
			break
		}
	}
	if !anySpawn {
		return 0
	}
	ids := map[pyFrameKey]int{}
	var keys []pyFrameKey
	id := func(k pyFrameKey) int {
		if i, ok := ids[k]; ok {
			return i
		}
		i := len(keys)
		ids[k] = i
		keys = append(keys, k)
		return i
	}
	type rawEdge struct {
		caller, callee int
		ms             float64
	}
	type spawnEdge struct {
		caller int
		ms     float64
	}
	var edges []rawEdge
	var spawnEdges []spawnEdge
	totals := map[int]float64{}
	for _, r := range rows {
		me := pyFrameKey{r.File, r.Function, r.Line}
		spawner := isSpawn(me)
		i := id(me)
		totals[i] += r.TotalS * 1000
		for _, c := range r.Callers {
			ck := pyFrameKey{c.File, c.Function, c.Line}
			ms := c.TotalS * 1000
			if spawner {
				if !isSpawn(ck) {
					spawnEdges = append(spawnEdges, spawnEdge{caller: id(ck), ms: ms})
				}
			} else if !isSpawn(ck) {
				edges = append(edges, rawEdge{caller: id(ck), callee: i, ms: ms})
			}
		}
	}
	n := len(keys)
	g := &pyWaitGraph{
		total:   make([]float64, n),
		spawn:   make([]float64, n),
		callees: make([][]pyWaitEdge, n),
		callers: make([][]int, n),
	}
	for i, t := range totals {
		g.total[i] += t
	}
	for _, e := range spawnEdges {
		g.spawn[e.caller] += e.ms
	}
	for _, e := range edges {
		if e.caller != e.callee && g.total[e.callee] > 0 {
			share := e.ms / g.total[e.callee]
			if share > 1 {
				share = 1
			}
			g.callees[e.caller] = append(g.callees[e.caller], pyWaitEdge{e.callee, share})
			g.callers[e.callee] = append(g.callers[e.callee], e.caller)
		}
	}
	// A user frame is one the report can name. Spawn frames stay library frames even when a
	// repository file defines a function with the same name.
	user := make([]*pyUserKey, n)
	for i, k := range keys {
		if isSpawn(k) {
			continue
		}
		rel := profileFile(repo, k.file)
		if rel == "<outside>" {
			continue
		}
		u := pyUserKey{file: rel, name: k.name, line: k.line}
		user[i] = &u
	}
	waits := g.confirmed()
	foreign := g.waits(func(c int) bool { return user[c] == nil })
	owned := 0.0
	for i, u := range user {
		if u == nil {
			continue
		}
		acc := functions[*u]
		if acc == nil {
			continue
		}
		acc.waitsMS += waits[i]
		started := g.spawn[i]
		for _, edge := range g.callees[i] {
			if user[edge.node] == nil {
				started += edge.share * foreign[edge.node]
			}
		}
		acc.spawnMS += started
		owned += started
	}
	totalSpawn := 0.0
	for _, s := range g.spawn {
		totalSpawn += s
	}
	unowned := totalSpawn - owned
	if unowned < 0 {
		unowned = 0
	}
	return unowned
}
