package explore

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

const liveLruSource = `export class Lru {
  private items: Map<string, number>
  private capacity: number
  constructor(capacity: number) {
    if (capacity < 0) throw new RangeError('capacity')
    this.capacity = capacity
    this.items = new Map()
  }
  get(key: string): number | undefined {
    const value = this.items.get(key)
    if (value === undefined) return undefined
    this.items.delete(key)
    this.items.set(key, value)
    return value
  }
  set(key: string, value: number): void {
    this.items.delete(key)
    this.items.set(key, value)
    if (this.items.size > this.capacity) {
      const oldest = this.items.keys().next().value as string
      this.items.delete(oldest)
    }
  }
  size(): number { return this.items.size }
}
`

type liveFixture struct {
	root  string
	crate string
}

func writeLiveFixture(t *testing.T, source string, classes any) liveFixture {
	t.Helper()
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "lru.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"root":     root,
		"unit":     "lru.ts",
		"language": "ts",
		"classes":  classes,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return liveFixture{root: root, crate: crate}
}

func lruClasses() []map[string]any {
	return []map[string]any{{
		"name": "Lru",
		"file": "lru.ts",
		"constructor": []map[string]any{
			{"name": "capacity", "type": "number"},
		},
		"methods": []map[string]any{
			{"name": "get", "params": []map[string]any{{"name": "key", "type": "string"}}},
			{"name": "set", "params": []map[string]any{
				{"name": "key", "type": "string"},
				{"name": "value", "type": "number"},
			}},
			{"name": "size", "params": []any{}},
		},
	}}
}

func requireNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
}

func TestLiveGraphsExploreTSClass(t *testing.T) {
	requireNode(t)
	f := writeLiveFixture(t, liveLruSource, lruClasses())
	before := []byte(`{"fn":"kept","args":[1],"ok":2}` + "\n")
	if err := os.WriteFile(filepath.Join(f.crate, "cases.jsonl"), before, 0o644); err != nil {
		t.Fatal(err)
	}
	graphs, err := LiveGraphs(LiveOptions{CrateDir: f.crate, States: 20, Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs) != 1 {
		t.Fatalf("graphs = %+v", graphs)
	}
	g := graphs[0]
	if g.Class != "Lru" || len(g.Ctors) != 3 || len(g.Calls) != 10 {
		t.Fatalf("graph domain = %+v", g)
	}
	if len(g.States) == 0 || len(g.Transitions) == 0 {
		t.Fatalf("no state machine: %+v", g)
	}
	if g.States[0].ID != 0 || len(g.States[0].Path) != 0 {
		t.Fatalf("root state = %+v", g.States[0])
	}
	fields, _ := g.States[0].Fields.(map[string]any)
	if fields == nil || fields["capacity"] != float64(0) {
		t.Fatalf("root fields = %#v", g.States[0].Fields)
	}
	if g.Deepest < 1 || g.Deepest > 2 {
		t.Fatalf("deepest = %d, want 1..2", g.Deepest)
	}
	if !strings.Contains(GraphDOT(g), "digraph states") || !strings.Contains(GraphDOT(g), "Lru state 0") {
		t.Fatalf("bad DOT: %s", GraphDOT(g))
	}
	after, err := os.ReadFile(filepath.Join(f.crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("explore changed cases.jsonl: %s", after)
	}
}

func TestLiveRespectsDepthAndStateLimits(t *testing.T) {
	requireNode(t)
	f := writeLiveFixture(t, liveLruSource, lruClasses())

	graphs, err := LiveGraphs(LiveOptions{CrateDir: f.crate, States: 10, Depth: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs[0].States) != 3 || graphs[0].Deepest != 0 || len(graphs[0].Transitions) != 0 {
		t.Fatalf("depth 0 graph = %+v", graphs[0])
	}
	graphs, err = LiveGraphs(LiveOptions{CrateDir: f.crate, States: 1, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs[0].States) != 1 || len(graphs[0].Transitions) != 0 {
		t.Fatalf("states 1 graph = %+v", graphs[0])
	}
}

func TestLiveNodeArgsAreForwarded(t *testing.T) {
	requireNode(t)
	f := writeLiveFixture(t, liveLruSource, lruClasses())
	_, err := LiveGraphs(LiveOptions{
		CrateDir: f.crate, States: 1, Depth: 0,
		NodeArgs: []string{"--golang-anything-not-a-node-flag"},
	})
	if err == nil {
		t.Fatal("LiveGraphs accepted an invalid --node-arg")
	}
	if !strings.Contains(err.Error(), "not-a-node-flag") && !strings.Contains(err.Error(), "bad option") {
		t.Fatalf("error did not come from node: %v", err)
	}
}

func TestLiveResolveFromFindsNodeModules(t *testing.T) {
	requireNode(t)
	source := `import { SHIFT } from 'explore-dep'
export class Box {
  private value: number
  constructor(value: number) { this.value = value + SHIFT }
  valueOf(): number { return this.value }
}
`
	f := writeLiveFixture(t, source, []map[string]any{{
		"name": "Box", "file": "lru.ts",
		"constructor": []map[string]any{{"name": "value", "type": "number"}},
		"methods":     []map[string]any{{"name": "valueOf", "params": []any{}}},
	}})
	resolveFrom := t.TempDir()
	dep := filepath.Join(resolveFrom, "node_modules", "explore-dep")
	if err := os.MkdirAll(dep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dep, "package.json"), []byte(`{"name":"explore-dep","type":"module","exports":"./index.js"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dep, "index.js"), []byte("export const SHIFT = 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LiveGraphs(LiveOptions{CrateDir: f.crate, States: 2, Depth: 0}); err == nil {
		t.Fatal("LiveGraphs resolved explore-dep without --resolve-from")
	}
	graphs, err := LiveGraphs(LiveOptions{CrateDir: f.crate, States: 2, Depth: 0, ResolveFrom: resolveFrom})
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := graphs[0].States[0].Fields.(map[string]any)
	if fields == nil || fields["value"] != float64(7) {
		t.Fatalf("resolve-from fields = %#v", graphs[0].States[0].Fields)
	}
}

func TestLiveSandboxRunsTheOriginal(t *testing.T) {
	requireNode(t)
	if _, err := process.SandboxReady(); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	f := writeLiveFixture(t, liveLruSource, lruClasses())
	graphs, err := LiveGraphs(LiveOptions{CrateDir: f.crate, States: 3, Depth: 0, Sandbox: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs[0].States) != 3 {
		t.Fatalf("sandbox states = %+v", graphs[0].States)
	}
}

func TestManifestValidationMessages(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"unit":"lib.rs","language":"rust","classes":[{"name":"A"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Inspect(crate)
	if err != nil {
		t.Fatal(err)
	}
	if m.IsNode() || m.IsPython() || !strings.Contains(m.Unsupported(), "state exploration runs for TS/JS and Python classes") ||
		!strings.Contains(m.Unsupported(), "this unit is Rust") {
		t.Fatalf("unsupported = %q", m.Unsupported())
	}
	if _, err := LiveGraphs(LiveOptions{CrateDir: crate, States: 1, Depth: 0}); err == nil ||
		!strings.Contains(err.Error(), "state exploration runs for TS/JS and Python classes") {
		t.Fatalf("LiveGraphs unsupported error = %v", err)
	}
}
