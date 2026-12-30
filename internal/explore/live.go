package explore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/nodeflags"
	"github.com/XiaoBinGan/golang-anything/internal/process"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// Manifest is the part of golang-anything.json that state exploration needs. Root is relative to
// the crate folder when it is not absolute, as in upstream's bridge manifest.
type Manifest struct {
	Root     string          `json:"root"`
	Unit     string          `json:"unit"`
	Language string          `json:"language"`
	Kind     string          `json:"kind"`
	Classes  []ManifestClass `json:"classes"`
}

// ManifestClass is one exported class and its constructor and method signatures.
type ManifestClass struct {
	Name        string          `json:"name"`
	File        string          `json:"file"`
	Blocker     string          `json:"blocker"`
	Constructor []ts.Param      `json:"constructor"`
	Methods     []ts.ExportedFn `json:"methods"`
}

// Inspect reads the crate manifest. A crate without a manifest has no manifest information; the
// recorded graph reader remains the fallback for those hand-written fixtures.
func Inspect(crateDir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("golang-anything.json: %w", err)
	}
	if m.Root != "" && !filepath.IsAbs(m.Root) {
		m.Root = filepath.Join(crateDir, m.Root)
	}
	return &m, nil
}

// IsNode reports whether the manifest language is TypeScript or JavaScript. An omitted language
// is upstream's default, TypeScript.
func (m *Manifest) IsNode() bool {
	switch strings.ToLower(strings.TrimSpace(m.Language)) {
	case "", "ts", "typescript", "js", "javascript":
		return true
	}
	return false
}

// IsPython reports whether the manifest language is Python.
func (m *Manifest) IsPython() bool {
	return strings.ToLower(strings.TrimSpace(m.Language)) == "python"
}

// SupportsExploration is upstream's explore::unsupported check.
func (m *Manifest) SupportsExploration() bool { return m.IsNode() || m.IsPython() }

// LanguageName is upstream's Lang::name spelling for the languages exploration refuses.
func (m *Manifest) LanguageName() string {
	switch strings.ToLower(strings.TrimSpace(m.Language)) {
	case "", "ts", "typescript", "js", "javascript":
		return "TypeScript/JavaScript"
	case "python":
		return "Python"
	case "c":
		return "C"
	case "go":
		return "Go"
	case "rust":
		return "Rust"
	case "ruby":
		return "Ruby"
	case "java":
		return "Java"
	case "kotlin":
		return "Kotlin"
	case "php":
		return "PHP"
	case "csharp", "c#":
		return "C#"
	case "powershell":
		return "PowerShell"
	case "swift":
		return "Swift"
	}
	return m.Language
}

// Unsupported returns the message upstream prints for a language without class state exploration.
func (m *Manifest) Unsupported() string {
	if m.SupportsExploration() {
		return ""
	}
	return fmt.Sprintf("state exploration runs for TS/JS and Python classes, and this unit is %s: its classes are recorded with random call sequences only", m.LanguageName())
}

// Explorable returns the classes that cross the bridge, in manifest order.
func (m *Manifest) Explorable() []ManifestClass {
	out := make([]ManifestClass, 0, len(m.Classes))
	for _, class := range m.Classes {
		if class.Blocker == "" {
			out = append(out, class)
		}
	}
	return out
}

// ClassNames returns the explorable class names joined for the unknown-class error.
func (m *Manifest) ClassNames() []string {
	classes := m.Explorable()
	out := make([]string, 0, len(classes))
	for _, class := range classes {
		out = append(out, class.Name)
	}
	return out
}

// CanRunLive reports whether the manifest points at a source file this process can load. Synthetic
// fixtures without a root keep using recorded graphs; a real crate with a root always runs live.
func (m *Manifest) CanRunLive() bool {
	return m.Root != "" && m.Unit != ""
}

// LiveOptions selects the upstream live class exploration. ResolveFrom, NodeArgs and Sandbox are
// the same Node-only options record uses.
type LiveOptions struct {
	CrateDir    string
	Class       string
	States      int
	Depth       int
	ResolveFrom string
	NodeArgs    []string
	Sandbox     bool
}

const (
	liveCtorCap   = 3
	liveCallCap   = 6
	liveMaxRuns   = 30_000
	liveBatchTime = 180 * time.Second
)

// LiveGraphs explores exported classes by running the original with generated constructor and
// method calls, breadth first. A state is identified by its fields and the outcome of the call
// that reached it; transitions come from one more call on each reachable state. This is a
// deliberately smaller port of upstream's explore::explore (no separation-based identification
// plan and no draft recording), but the execution and limits are real rather than replayed.
func LiveGraphs(opts LiveOptions) ([]Graph, error) {
	m, err := Inspect(opts.CrateDir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("explore: no golang-anything.json in %s", opts.CrateDir)
	}
	if m.Unsupported() != "" {
		return nil, fmt.Errorf("%s", m.Unsupported())
	}
	if !m.CanRunLive() {
		return nil, fmt.Errorf("explore: %s has no root and unit to run", opts.CrateDir)
	}
	classes := m.Explorable()
	if len(classes) == 0 {
		return nil, fmt.Errorf("%s exports no class that crosses the bridge: state exploration calls the methods of the unit's classes", m.Unit)
	}
	if opts.Class != "" {
		found := false
		for _, class := range classes {
			if class.Name == opts.Class {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("`%s` is not a class of %s (its classes: %s)", opts.Class, m.Unit, strings.Join(m.ClassNames(), ", "))
		}
	}
	if opts.States < 1 {
		return nil, fmt.Errorf("`--states` must be at least 1")
	}
	if opts.Depth < 0 {
		return nil, fmt.Errorf("`--depth` must not be negative")
	}
	if opts.ResolveFrom != "" {
		abs, err := filepath.Abs(opts.ResolveFrom)
		if err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("resolving %s: %w", opts.ResolveFrom, err)
		}
		opts.ResolveFrom = real
	}
	if opts.Sandbox {
		if _, err := process.SandboxReady(); err != nil {
			return nil, err
		}
	}
	given, _ := cases.ReadRecorded(opts.CrateDir)

	graphs := make([]Graph, 0, len(classes))
	for _, class := range classes {
		if opts.Class != "" && class.Name != opts.Class {
			continue
		}
		file := class.File
		if file == "" {
			file = m.Unit
		}
		module := filepath.Join(m.Root, file)
		if _, err := os.Stat(module); err != nil {
			return nil, fmt.Errorf("the unit is not where the plan says: %w", err)
		}
		domain := liveDomain(class, given)
		graph, err := liveExplore(class, module, domain, opts)
		if err != nil {
			return nil, fmt.Errorf("exploring the states of %s: %w", class.Name, err)
		}
		graphs = append(graphs, graph)
	}
	return graphs, nil
}

type liveStateDomain struct {
	ctors [][]any
	calls []Call
}

func liveDomain(class ManifestClass, given []cases.Recorded) liveStateDomain {
	var givenCtors [][]any
	givenCalls := map[string][][]any{}
	for _, row := range given {
		if name, _ := row["class"].(string); name != class.Name {
			continue
		}
		if ctor, ok := row["ctor"].([]any); ok && len(givenCtors) < 8 {
			givenCtors = appendUniqueArgs(givenCtors, ctor)
		}
		calls, _ := row["calls"].([]any)
		for _, rawCall := range calls {
			call, _ := rawCall.(map[string]any)
			method, _ := call["method"].(string)
			args, _ := call["args"].([]any)
			if method == "" || len(givenCalls[method]) >= 8 {
				continue
			}
			givenCalls[method] = appendUniqueArgs(givenCalls[method], args)
		}
	}
	domain := liveStateDomain{
		ctors: mergeArgs(givenCtors, tuples(class.Constructor, liveCtorCap), liveCtorCap),
	}
	for _, method := range class.Methods {
		lists := mergeArgs(givenCalls[method.Name], tuples(method.Params, liveCallCap), liveCallCap)
		for _, args := range lists {
			domain.calls = append(domain.calls, Call{Method: method.Name, Args: args})
		}
	}
	return domain
}

func appendUniqueArgs(list [][]any, args []any) [][]any {
	key := canonical(args)
	for _, known := range list {
		if canonical(known) == key {
			return list
		}
	}
	return append(list, append([]any(nil), args...))
}

func mergeArgs(first, generated [][]any, cap int) [][]any {
	room := cap
	if len(first) > room {
		room = len(first)
	}
	out := append([][]any(nil), first...)
	for _, args := range generated {
		if len(out) >= room {
			break
		}
		duplicate := false
		for _, known := range out {
			if canonical(known) == canonical(args) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, args)
		}
	}
	return out
}

// tuples mirrors upstream's small argument domain: one value per declared parameter, optional
// trailing parameters left off, capped before the cross product grows.
func tuples(params []ts.Param, cap int) [][]any {
	if len(params) == 0 {
		return [][]any{{}}
	}
	if cap <= 0 {
		return nil
	}
	pools := make([][]any, len(params))
	for i, param := range params {
		pools[i] = valuePool(param)
	}
	out := make([][]any, 0, cap)
	var walk func(index int, args []any)
	walk = func(index int, args []any) {
		if len(out) >= cap {
			return
		}
		if index == len(pools) {
			trimmed := args
			for len(trimmed) > 0 {
				if marker, ok := trimmed[len(trimmed)-1].(map[string]any); ok && marker["$undefined"] == true {
					trimmed = trimmed[:len(trimmed)-1]
					continue
				}
				break
			}
			out = append(out, append([]any(nil), trimmed...))
			return
		}
		for _, value := range pools[index] {
			walk(index+1, append(args, value))
			if len(out) >= cap {
				return
			}
		}
	}
	walk(0, nil)
	return out
}

func valuePool(param ts.Param) []any {
	values := valuesForType(param.Type)
	if param.Optional || param.Rest {
		values = append(values, map[string]any{"$undefined": true})
	}
	if len(values) == 0 {
		values = []any{map[string]any{"$undefined": true}}
	}
	return values
}

func valuesForType(typ string) []any {
	t := strings.ToLower(strings.TrimSpace(typ))
	if t == "" || t == "any" || t == "unknown" || t == "object" {
		return []any{"a", "b", float64(0)}
	}
	if strings.Contains(t, "|") {
		var out []any
		for _, part := range strings.Split(t, "|") {
			for _, value := range valuesForType(part) {
				duplicate := false
				for _, known := range out {
					if canonical(known) == canonical(value) {
						duplicate = true
						break
					}
				}
				if !duplicate {
					out = append(out, value)
				}
				if len(out) >= 4 {
					return out
				}
			}
		}
		if len(out) == 0 {
			return []any{"a"}
		}
		return out
	}
	if strings.Contains(t, "[]") || strings.HasPrefix(t, "array") {
		element := "any"
		if i := strings.Index(t, "[]"); i >= 0 {
			element = t[:i]
		} else if j := strings.Index(t, "<"); j >= 0 {
			element = strings.TrimSuffix(t[j+1:], ">")
		}
		first := valuesForType(element)
		out := []any{[]any{}}
		if len(first) > 0 {
			out = append(out, []any{first[0]})
		}
		return out
	}
	switch {
	case strings.Contains(t, "boolean") || t == "bool":
		return []any{false, true}
	case strings.Contains(t, "number") || strings.Contains(t, "bigint") || strings.HasPrefix(t, "int") || strings.HasPrefix(t, "float"):
		return []any{float64(0), float64(1), float64(2)}
	case strings.Contains(t, "string"):
		return []any{"a", "b", "c"}
	case t == "null":
		return []any{nil}
	case t == "undefined" || t == "void":
		return []any{map[string]any{"$undefined": true}}
	}
	return []any{"a"}
}

type livePending struct {
	ctor int
	path []int
	via  *liveVia
}

type liveVia struct {
	from int
	call int
}

// liveExplore walks one class breadth first. Each node scenario is the constructor plus a call
// path; Node runs all scenarios of a level in one process.
func liveExplore(class ManifestClass, module string, domain liveStateDomain, opts LiveOptions) (Graph, error) {
	graph := Graph{Class: class.Name, Ctors: domain.ctors, Calls: domain.calls}
	if opts.States < 1 || len(domain.ctors) == 0 {
		return graph, nil
	}
	work, err := os.MkdirTemp("", "golang-anything-explore-")
	if err != nil {
		return Graph{}, err
	}
	defer os.RemoveAll(work)
	driverPath, err := writeLiveDriver(work)
	if err != nil {
		return Graph{}, err
	}
	resolverPath, err := writeLiveResolver(work)
	if err != nil {
		return Graph{}, err
	}
	stateAt := map[string]int{}
	frontier := make([]livePending, 0, len(domain.ctors))
	for ctor := range domain.ctors {
		frontier = append(frontier, livePending{ctor: ctor})
	}
	width := len(domain.calls)
	if width == 0 {
		width = 1
	}
	for len(frontier) > 0 {
		if graph.Scenarios+len(frontier) > liveMaxRuns {
			break
		}
		tasks := make([]liveTask, 0, len(frontier))
		for _, p := range frontier {
			calls := make([]Call, 0, len(p.path))
			for _, callID := range p.path {
				calls = append(calls, domain.calls[callID])
			}
			tasks = append(tasks, liveTask{Ctor: domain.ctors[p.ctor], Calls: calls})
		}
		results, err := runLiveScenarios(work, driverPath, resolverPath, module, class.Name, tasks, opts)
		if err != nil {
			return Graph{}, err
		}
		graph.Scenarios += len(results)
		var next []livePending
		for i, p := range frontier {
			got := results[i]
			failed := ctorFailure(got.Results)
			var failedOutcome any
			if failed != nil {
				failedOutcome = failed
			}
			last := any(nil)
			if failed != nil {
				last = failed
			} else if len(got.Results) > 0 {
				last = got.Results[len(got.Results)-1]
			}
			key := canonical([]any{got.State, last, failed != nil})
			id, known := stateAt[key]
			if !known {
				if len(graph.States) >= opts.States {
					continue
				}
				id = len(graph.States)
				stateAt[key] = id
				state := GraphState{
					ID:       id,
					Ctor:     p.ctor,
					Path:     cloneInts(p.path),
					Fields:   got.State,
					Outcomes: cloneAny(got.Results),
					Failed:   failedOutcome,
					Count:    1,
				}
				graph.States = append(graph.States, state)
				if len(p.path) > graph.Deepest {
					graph.Deepest = len(p.path)
				}
				if failed == nil && width > 0 && len(p.path) < opts.Depth {
					for callID := range domain.calls {
						next = append(next, livePending{
							ctor: p.ctor,
							path: append(append([]int(nil), p.path...), callID),
							via:  &liveVia{from: id, call: callID},
						})
					}
				}
			} else {
				graph.States[id].Count++
				if graph.States[id].Fields == nil && got.State != nil {
					graph.States[id].Fields = got.State
				}
			}
			if p.via != nil && !hasLiveTransition(graph.Transitions, p.via.from, p.via.call, id) {
				graph.Transitions = append(graph.Transitions, Transition{From: p.via.from, Call: p.via.call, To: id})
			}
		}
		frontier = next
	}
	sort.Slice(graph.Transitions, func(i, j int) bool {
		a, b := graph.Transitions[i], graph.Transitions[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.Call != b.Call {
			return a.Call < b.Call
		}
		return a.To < b.To
	})
	return graph, nil
}

func hasLiveTransition(transitions []Transition, from, call, to int) bool {
	for _, t := range transitions {
		if t.From == from && t.Call == call && t.To == to {
			return true
		}
	}
	return false
}

func ctorFailure(results []any) any {
	if len(results) == 0 {
		return nil
	}
	first, _ := results[0].(map[string]any)
	if first == nil {
		return nil
	}
	if _, failed := first["error"]; failed {
		return first
	}
	return nil
}

type liveTask struct {
	Ctor  []any  `json:"ctor"`
	Calls []Call `json:"calls"`
}

type liveResult struct {
	Results []any `json:"results"`
	State   any   `json:"state"`
}

func runLiveScenarios(work, driverPath, resolverPath, module, class string, tasks []liveTask, opts LiveOptions) ([]liveResult, error) {
	inputPath := filepath.Join(work, "tasks.json")
	outputPath := filepath.Join(work, "results.json")
	payload, err := json.Marshal(map[string]any{"class": class, "module": module, "tasks": tasks})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(inputPath, payload, 0o644); err != nil {
		return nil, err
	}
	_ = os.Remove(outputPath)
	args := append(nodeflags.Args(), opts.NodeArgs...)
	args = append(args, "--import", resolverPath, driverPath, module, inputPath, outputPath)
	ctx, cancel := context.WithTimeout(context.Background(), liveBatchTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", args...)
	cmd.Dir = work
	env := append([]string(nil), os.Environ()...)
	if opts.ResolveFrom != "" {
		env = append(env, "RUST_ANYTHING_RESOLVE_FROM="+opts.ResolveFrom, "NODE_PATH="+opts.ResolveFrom)
	}
	cmd.Env = env
	if opts.Sandbox {
		sandbox := process.Sandbox{ReadOnly: moduleRoot(module), Scratch: work, Writable: []string{work}}
		if err := sandbox.Wrap(cmd, true); err != nil {
			return nil, err
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("state exploration of %s timed out", class)
		}
		if message == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s", err, message)
	}
	raw, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("state exploration of %s wrote no results: %w", class, err)
	}
	var results []liveResult
	if err := json.Unmarshal(raw, &results); err != nil {
		return nil, fmt.Errorf("state exploration of %s: %w", class, err)
	}
	if len(results) != len(tasks) {
		return nil, fmt.Errorf("state exploration of %s: %d scenarios run, %d results read back", class, len(tasks), len(results))
	}
	return results, nil
}

func moduleRoot(module string) string {
	dir := filepath.Dir(module)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

func writeLiveDriver(work string) (string, error) {
	path := filepath.Join(work, "explore-driver.mjs")
	if err := os.WriteFile(path, []byte(liveDriver), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func writeLiveResolver(work string) (string, error) {
	entry := filepath.Join(work, "resolve.mjs")
	hook := filepath.Join(work, "resolve-hook.mjs")
	if err := os.WriteFile(entry, []byte(liveResolverEntry), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(hook, []byte(liveResolverHook), 0o644); err != nil {
		return "", err
	}
	return filepath.Abs(entry)
}

const liveResolverEntry = `import { register } from 'node:module'
import { pathToFileURL } from 'node:url'
register(pathToFileURL(new URL('./resolve-hook.mjs', import.meta.url).pathname))
`

// liveResolverHook is the loader hook record and fuzz use, plus upstream's --resolve-from rule:
// a package that Node cannot find from the unit falls back to the resolve folder's node_modules.
const liveResolverHook = `import { existsSync, statSync } from 'node:fs'
import { fileURLToPath, pathToFileURL } from 'node:url'

const extra = process.env.RUST_ANYTHING_RESOLVE_FROM
const suffixes = ['.ts', '.tsx', '.mts', '.js', '.mjs', '/index.ts', '/index.mts', '/index.js']
const sourceCandidates = path => {
  const exact = path.match(/\.(mjs|cjs|jsx)$/)
  if (exact) {
    const replacement = { mjs: 'mts', cjs: 'cts', jsx: 'tsx' }[exact[1]]
    return [path, path.slice(0, -exact[1].length) + replacement]
  }
  const stem = path.replace(/\.js$/, '')
  return [stem, ...suffixes.map(suffix => stem + suffix)]
}
const isFile = p => existsSync(p) && statSync(p).isFile()

export async function resolve(specifier, context, next) {
  try {
    return await next(specifier, context)
  } catch (error) {
    const missing = error?.code === 'ERR_MODULE_NOT_FOUND' || error?.code === 'ERR_UNSUPPORTED_DIR_IMPORT'
    if (!missing || !context.parentURL) throw error
    if (specifier.startsWith('.') || specifier.startsWith('/')) {
      const path = fileURLToPath(new URL(specifier, context.parentURL))
      for (const candidate of sourceCandidates(path)) {
        if (isFile(candidate)) return next(pathToFileURL(candidate).href, context)
      }
    } else if (extra) {
      return next(specifier, { ...context, parentURL: pathToFileURL(extra + '/').href })
    }
    throw error
  }
}
`

const liveDriver = `import { readFileSync, writeFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const [modulePath, inputPath, outputPath] = process.argv.slice(2)
const input = JSON.parse(readFileSync(inputPath, 'utf8'))
const mod = await import(pathToFileURL(modulePath).href)
const Class = mod[input.class] ?? mod.default?.[input.class]
if (typeof Class !== 'function') {
  console.error(input.class + ' is not a class exported by ' + modulePath)
  process.exit(2)
}

const looksLikeMarker = v => {
  const keys = Object.keys(v)
  return keys.length === 1 && ['$undefined', '$num', '$bigint', '$utf16', '$date', '$object'].includes(keys[0])
}
const dec = v => {
  if (Array.isArray(v)) return v.map(dec)
  if (v === null || typeof v !== 'object') return v
  if (!looksLikeMarker(v)) return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, dec(x)]))
  if ('$object' in v) return Object.fromEntries(Object.entries(v.$object).map(([k, x]) => [k, dec(x)]))
  if ('$undefined' in v) return undefined
  if ('$num' in v) return Number(v.$num)
  if ('$bigint' in v) return BigInt(v.$bigint)
  if ('$date' in v) return new Date(v.$date)
  if ('$utf16' in v) return String.fromCharCode(...v.$utf16)
  return v
}
const enc = (v, stack = []) => {
  if (v === undefined) return { $undefined: true }
  if (typeof v === 'number') {
    if (Number.isNaN(v)) return { $num: 'NaN' }
    if (!Number.isFinite(v)) return { $num: v > 0 ? 'Infinity' : '-Infinity' }
    if (Object.is(v, -0)) return { $num: '-0' }
    return v
  }
  if (typeof v === 'bigint') return { $bigint: String(v) }
  if (typeof v === 'function') return { $function: v.name }
  if (typeof v === 'symbol') return { $symbol: String(v.description) }
  if (v === null || typeof v !== 'object') return v
  if (stack.includes(v)) return { $cycle: true }
  const next = [...stack, v]
  if (Array.isArray(v)) return v.map(x => enc(x, next))
  if (v instanceof Map) return { $map: [...v].map(([k, x]) => [enc(k, next), enc(x, next)]) }
  if (v instanceof Set) return { $set: [...v].map(x => enc(x, next)) }
  if (v instanceof Date) return { $date: Number.isNaN(v.getTime()) ? 'Invalid' : v.toISOString() }
  if (v instanceof Error) return { $error: v.message }
  const plain = Object.fromEntries(Object.keys(v).map(k => [k, enc(v[k], next)]))
  return looksLikeMarker(plain) ? { $object: plain } : plain
}
const withoutAccessors = (v, stack = []) => {
  if (v === null || typeof v !== 'object') return v
  if (stack.includes(v)) return { $cycle: true }
  const next = [...stack, v]
  if (Array.isArray(v)) return v.map(x => withoutAccessors(x, next))
  if (v instanceof Map) return new Map([...v].map(([k, x]) => [withoutAccessors(k, next), withoutAccessors(x, next)]))
  if (v instanceof Set) return new Set([...v].map(x => withoutAccessors(x, next)))
  if (ArrayBuffer.isView(v) || v instanceof Date || v instanceof RegExp || v instanceof Error) return v
  return Object.fromEntries(Object.keys(v).map(k => {
    const d = Object.getOwnPropertyDescriptor(v, k)
    return [k, d && 'value' in d ? withoutAccessors(d.value, next) : { $accessor: true }]
  }))
}
const thrown = e => ({
  error: String(e?.message ?? e),
  error_type: e instanceof Error ? (e.constructor?.name || e.name || 'Error') : 'Error',
})
const fieldsOf = instance => {
  try {
    return enc(withoutAccessors(instance))
  } catch {
    return null
  }
}

const out = []
for (const task of input.tasks) {
  const results = []
  let state
  let instance
  try {
    instance = new Class(...(task.ctor ?? []).map(dec))
    results.push({ ok: true })
  } catch (e) {
    results.push(thrown(e))
    out.push({ results, state: null })
    continue
  }
  for (const call of task.calls ?? []) {
    try {
      const value = await instance[call.method](...(call.args ?? []).map(dec))
      results.push({ ok: enc(value) })
    } catch (e) {
      results.push(thrown(e))
    }
  }
  state = fieldsOf(instance)
  out.push({ results, state })
}
writeFileSync(outputPath, JSON.stringify(out))
`
