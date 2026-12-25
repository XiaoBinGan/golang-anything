package explore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// This file adds the recorded half of class state exploration. It summarizes the constructor
// and call sequences present in cases.jsonl. It does not run the original again: a transition is
// evidence of a recorded scenario, not proof that every other call sequence reaches the same
// state. The live exploration bounds (states, depth, runs) remain the recorder's job.

// Call is a class method call in a Graph's shared call domain.
type Call struct {
	Method string `json:"method"`
	Args   []any  `json:"args"`
}

// GraphState is one constructor + observed call-prefix history.
type GraphState struct {
	ID       int   `json:"id"`
	Ctor     int   `json:"ctor"`
	Path     []int `json:"path"`
	Fields   any   `json:"fields,omitempty"`
	Outcomes []any `json:"outcomes,omitempty"`
	Failed   any   `json:"failed,omitempty"`
	Count    int   `json:"count"`
}

// Transition is one recorded method edge. To is the state reached by that call.
type Transition struct {
	From int `json:"from"`
	Call int `json:"call"`
	To   int `json:"to"`
}

// Graph is the recorded state machine of one class.
type Graph struct {
	Class             string       `json:"class"`
	Ctors             [][]any      `json:"ctors"`
	Calls             []Call       `json:"calls"`
	States            []GraphState `json:"states"`
	Transitions       []Transition `json:"transitions"`
	Deepest           int          `json:"deepest"`
	Scenarios         int          `json:"scenarios"`
	UnrecognizedCalls int          `json:"unrecognized_calls,omitempty"`
}

// Step is one method call in a shortest sequence.
type Step struct {
	Method string `json:"method"`
	Args   []any  `json:"args"`
}

// Sequence is the shortest recorded call sequence reaching a state.
type Sequence struct {
	State int    `json:"state"`
	Ctor  int    `json:"ctor"`
	Calls []int  `json:"calls"`
	Steps []Step `json:"steps"`
}

// Graphs reads the manifest's classes and the class scenarios in cases.jsonl. max caps the number
// of states kept per class; zero means all recorded states. An explicit class with no scenario
// still produces an empty graph, so a missing recording is visible rather than omitted.
func Graphs(crateDir string, max int) ([]Graph, error) {
	if max < 0 {
		return nil, fmt.Errorf("explore: states must not be negative, got %d", max)
	}
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, err
	}
	var m struct {
		Classes []struct {
			Name string `json:"name"`
		} `json:"classes"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("golang-anything.json: %w", err)
	}
	list, err := cases.ReadRecorded(crateDir)
	if err != nil {
		return nil, err
	}
	order := make([]string, 0, len(m.Classes))
	known := map[string]bool{}
	for _, c := range m.Classes {
		if c.Name != "" && !known[c.Name] {
			known[c.Name] = true
			order = append(order, c.Name)
		}
	}
	var inferred []string
	for _, raw := range list {
		row := map[string]any(raw)
		if name, ok := row["class"].(string); ok && name != "" && !known[name] {
			known[name] = true
			inferred = append(inferred, name)
		}
	}
	sort.Strings(inferred)
	order = append(order, inferred...)
	graphs := make([]Graph, 0, len(order))
	for _, class := range order {
		graphs = append(graphs, recordedGraph(class, list, max))
	}
	return graphs, nil
}

type graphBuilder struct {
	graph   Graph
	ctorAt  map[string]int
	callAt  map[string]int
	stateAt map[string]int
}

func recordedGraph(class string, list []cases.Recorded, max int) Graph {
	b := &graphBuilder{
		graph:   Graph{Class: class},
		ctorAt:  map[string]int{},
		callAt:  map[string]int{},
		stateAt: map[string]int{},
	}
	for _, raw := range list {
		row := map[string]any(raw)
		if name, _ := row["class"].(string); name != class {
			continue
		}
		b.graph.Scenarios++
		ctor, _ := row["ctor"].([]any)
		ctorID := b.internCtor(ctor)
		results, _ := row["results"].([]any)
		var ctorOutcome any
		if len(results) > 0 {
			ctorOutcome = results[0]
		}
		failed := outcomeFailed(ctorOutcome)
		var failedOutcome any
		if failed {
			failedOutcome = ctorOutcome
		}
		calls, _ := row["calls"].([]any)
		var initialFields any
		if len(calls) == 0 && !failed {
			initialFields = row["state"]
		}
		initial := b.state(ctorID, nil, []any{ctorOutcome}, failedOutcome, initialFields)
		if initial < 0 {
			continue
		}
		b.graph.States[initial].Count++
		current := initial
		if failed {
			continue
		}
		for i, rawCall := range calls {
			call, _ := rawCall.(map[string]any)
			method, _ := call["method"].(string)
			args, _ := call["args"].([]any)
			callID := b.internCall(Call{Method: method, Args: args})
			var outcome any
			if i+1 < len(results) {
				outcome = results[i+1]
			}
			path := append(append([]int(nil), b.graph.States[current].Path...), callID)
			outcomes := append(append([]any(nil), b.graph.States[current].Outcomes...), outcome)
			nextFailed := outcomeFailed(outcome)
			var failedOutcome any
			if nextFailed {
				failedOutcome = outcome
			}
			var fields any
			if i == len(calls)-1 && !nextFailed {
				fields = row["state"]
			}
			next := b.state(ctorID, path, outcomes, failedOutcome, fields)
			if next < 0 {
				break
			}
			b.graph.States[next].Count++
			if !b.hasTransition(current, callID, next) {
				b.graph.Transitions = append(b.graph.Transitions, Transition{From: current, Call: callID, To: next})
			}
			current = next
			if nextFailed {
				break
			}
		}
	}
	if max > 0 && len(b.graph.States) > max {
		b.graph.States = b.graph.States[:max]
		filtered := b.graph.Transitions[:0]
		for _, t := range b.graph.Transitions {
			if t.From < max && t.To < max {
				filtered = append(filtered, t)
			}
		}
		b.graph.Transitions = filtered
	}
	for i := range b.graph.States {
		if len(b.graph.States[i].Path) > b.graph.Deepest {
			b.graph.Deepest = len(b.graph.States[i].Path)
		}
	}
	sort.Slice(b.graph.States, func(i, j int) bool { return b.graph.States[i].ID < b.graph.States[j].ID })
	sort.Slice(b.graph.Transitions, func(i, j int) bool {
		if b.graph.Transitions[i].From != b.graph.Transitions[j].From {
			return b.graph.Transitions[i].From < b.graph.Transitions[j].From
		}
		if b.graph.Transitions[i].Call != b.graph.Transitions[j].Call {
			return b.graph.Transitions[i].Call < b.graph.Transitions[j].Call
		}
		return b.graph.Transitions[i].To < b.graph.Transitions[j].To
	})
	// Keep the public graph independent of the builder maps.
	b.graph.States = append([]GraphState(nil), b.graph.States...)
	b.graph.Transitions = append([]Transition(nil), b.graph.Transitions...)
	return b.graph
}

func outcomeFailed(outcome any) bool {
	obj, ok := outcome.(map[string]any)
	if !ok {
		return false
	}
	if err, present := obj["error"]; present && err != nil {
		return true
	}
	_, panicPresent := obj["panic"]
	return panicPresent
}

func (b *graphBuilder) internCtor(ctor []any) int {
	key := canonical(ctor)
	if id, ok := b.ctorAt[key]; ok {
		return id
	}
	id := len(b.graph.Ctors)
	b.ctorAt[key] = id
	b.graph.Ctors = append(b.graph.Ctors, cloneAny(ctor))
	return id
}

func (b *graphBuilder) internCall(call Call) int {
	key := canonical(call)
	if id, ok := b.callAt[key]; ok {
		return id
	}
	id := len(b.graph.Calls)
	b.callAt[key] = id
	b.graph.Calls = append(b.graph.Calls, Call{Method: call.Method, Args: cloneAny(call.Args)})
	return id
}

func (b *graphBuilder) state(ctor int, path []int, outcomes []any, failed any, fields any) int {
	key := canonical([]any{ctor, path, outcomes})
	// A failed constructor and a successful constructor with the same arguments are distinct
	// states even though both have an empty path.
	if id, ok := b.stateAt[key]; ok {
		if failed != nil {
			b.graph.States[id].Failed = failed
		}
		if fields != nil && b.graph.States[id].Fields == nil {
			b.graph.States[id].Fields = fields
		}
		return id
	}
	id := len(b.graph.States)
	b.stateAt[key] = id
	state := GraphState{ID: id, Ctor: ctor, Path: cloneInts(path), Outcomes: append([]any(nil), outcomes...), Failed: failed, Fields: fields}
	b.graph.States = append(b.graph.States, state)
	return id
}

func (b *graphBuilder) hasTransition(from, call, to int) bool {
	for _, t := range b.graph.Transitions {
		if t.From == from && t.Call == call && t.To == to {
			return true
		}
	}
	return false
}

func cloneAny(items []any) []any {
	if items == nil {
		return nil
	}
	return append([]any{}, items...)
}

func cloneInts(items []int) []int {
	if items == nil {
		return []int{}
	}
	return append([]int{}, items...)
}

func canonical(v any) string {
	raw, err := replayjson.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Shortest returns the shortest recorded call sequence that reaches every state, starting from
// a constructor state. Equal-length alternatives keep the lower call index first, then the
// lower state id, so repeated runs are stable.
func Shortest(g Graph) []Sequence {
	sort.Slice(g.Transitions, func(i, j int) bool {
		if g.Transitions[i].From != g.Transitions[j].From {
			return g.Transitions[i].From < g.Transitions[j].From
		}
		if g.Transitions[i].Call != g.Transitions[j].Call {
			return g.Transitions[i].Call < g.Transitions[j].Call
		}
		return g.Transitions[i].To < g.Transitions[j].To
	})
	outgoing := make([][]Transition, len(g.States))
	for _, t := range g.Transitions {
		if t.From >= 0 && t.From < len(g.States) && t.To >= 0 && t.To < len(g.States) {
			outgoing[t.From] = append(outgoing[t.From], t)
		}
	}
	dist := make([]int, len(g.States))
	for i := range dist {
		dist[i] = -1
	}
	seq := make([][]int, len(g.States))
	queue := make([]int, 0, len(g.States))
	var starts []int
	for i, s := range g.States {
		if len(s.Path) == 0 {
			starts = append(starts, i)
		}
	}
	sort.Ints(starts)
	for _, s := range starts {
		dist[s] = 0
		queue = append(queue, s)
	}
	for len(queue) > 0 {
		from := queue[0]
		queue = queue[1:]
		for _, t := range outgoing[from] {
			candidate := append(append([]int(nil), seq[from]...), t.Call)
			better := dist[t.To] < 0 || len(candidate) < dist[t.To] ||
				(len(candidate) == dist[t.To] && intsLess(candidate, seq[t.To]))
			if !better {
				// An equal-length path with the same call indices is already represented; the
				// state's history, not the route, identifies it.
				continue
			}
			dist[t.To] = len(candidate)
			seq[t.To] = candidate
			queue = append(queue, t.To)
		}
	}
	out := make([]Sequence, 0, len(g.States))
	for id, s := range g.States {
		calls := append([]int(nil), seq[id]...)
		if dist[id] < 0 {
			calls = append([]int(nil), s.Path...)
		}
		steps := make([]Step, 0, len(calls))
		for _, callID := range calls {
			if callID >= 0 && callID < len(g.Calls) {
				steps = append(steps, Step{Method: g.Calls[callID].Method, Args: cloneAny(g.Calls[callID].Args)})
			}
		}
		out = append(out, Sequence{State: id, Ctor: s.Ctor, Calls: calls, Steps: steps})
	}
	return out
}

func intsLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// GraphsJSON renders class graphs.
func GraphsJSON(graphs []Graph) ([]byte, error) { return json.MarshalIndent(graphs, "", "  ") }

// GraphDOT renders one recorded class state machine. Short edges carry the method name and
// arguments, and state labels include the constructor and call path.
func GraphDOT(g Graph) string {
	var b strings.Builder
	b.WriteString("digraph states {\n")
	for _, s := range g.States {
		label := fmt.Sprintf("%s state %d", g.Class, s.ID)
		if s.Ctor >= 0 && s.Ctor < len(g.Ctors) {
			raw, _ := json.Marshal(g.Ctors[s.Ctor])
			label += " ctor=" + string(raw)
		}
		var path []string
		for _, call := range s.Path {
			if call >= 0 && call < len(g.Calls) {
				raw, _ := json.Marshal(g.Calls[call].Args)
				path = append(path, g.Calls[call].Method+string(raw))
			}
		}
		if len(path) > 0 {
			label += " path=" + strings.Join(path, " -> ")
		}
		if _, failed := s.Failed.(map[string]any); failed {
			label += " FAILED"
		}
		fmt.Fprintf(&b, "  s%d [label=%q];\n", s.ID, label)
	}
	for _, t := range g.Transitions {
		label := ""
		if t.Call >= 0 && t.Call < len(g.Calls) {
			raw, _ := json.Marshal(g.Calls[t.Call].Args)
			label = g.Calls[t.Call].Method + string(raw)
		}
		fmt.Fprintf(&b, "  s%d -> s%d [label=%q];\n", t.From, t.To, label)
	}
	b.WriteString("}\n")
	return b.String()
}

// GraphsDOT renders all class graphs as a DOT graph with one subgraph per class.
func GraphsDOT(graphs []Graph) string {
	if len(graphs) == 1 {
		return GraphDOT(graphs[0])
	}
	var b strings.Builder
	b.WriteString("digraph states {\n")
	b.WriteString("  compound=true;\n")
	for gi, g := range graphs {
		fmt.Fprintf(&b, "  subgraph cluster_%d {\n    label=%q;\n", gi, g.Class)
		for _, s := range g.States {
			fmt.Fprintf(&b, "    c%d_s%d [label=%q];\n", gi, s.ID, fmt.Sprintf("%s state %d", g.Class, s.ID))
		}
		for _, t := range g.Transitions {
			label := ""
			if t.Call >= 0 && t.Call < len(g.Calls) {
				raw, _ := json.Marshal(g.Calls[t.Call].Args)
				label = g.Calls[t.Call].Method + string(raw)
			}
			fmt.Fprintf(&b, "    c%d_s%d -> c%d_s%d [label=%q];\n", gi, t.From, gi, t.To, label)
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// WriteGraphDOT writes the class state graph to path.
func WriteGraphDOT(path string, graphs []Graph) error {
	return os.WriteFile(path, []byte(GraphsDOT(graphs)), 0o644)
}

// SummaryLine is one stable human line per class graph.
func SummaryLine(g Graph) string {
	return "class " + g.Class + ": " + strconv.Itoa(len(g.States)) + " states, " +
		strconv.Itoa(len(g.Transitions)) + " transitions, deepest " + strconv.Itoa(g.Deepest) +
		", " + strconv.Itoa(g.Scenarios) + " recorded scenarios"
}
