package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func exploreManifestDir(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestExploreValidationMirrorsUpstream(t *testing.T) {
	crate := exploreManifestDir(t, `{"unit":"src/counter.ts","language":"ts","classes":[{"name":"Counter"}]}`)
	if err := runExplore([]string{"--states", "0", crate}); err == nil || !strings.Contains(err.Error(), "`--states` must be at least 1") {
		t.Fatalf("states 0 error = %v", err)
	}
	if err := runExplore([]string{"--classes", "--class", "Nope", crate}); err == nil ||
		!strings.Contains(err.Error(), "`Nope` is not a class") || !strings.Contains(err.Error(), "Counter") {
		t.Fatalf("unknown class error = %v", err)
	}
	if err := runExplore([]string{"--classes", "--dot", filepath.Join(t.TempDir(), "missing", "states.dot"), crate}); err == nil ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing dot folder error = %v", err)
	}
	existing := filepath.Join(t.TempDir(), "states.dot")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runExplore([]string{"--classes", "--dot", existing, crate}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing dot error = %v", err)
	}
	if got, _ := os.ReadFile(existing); string(got) != "old" {
		t.Fatalf("explore replaced an existing DOT file: %q", got)
	}

	goCrate := exploreManifestDir(t, `{"unit":"lib.go","language":"go","classes":[{"name":"Box"}]}`)
	if err := runExplore([]string{"--classes", "--node-arg=--no-warnings", goCrate}); err == nil ||
		!strings.Contains(err.Error(), "--node-arg is for TS/JS crates") || !strings.Contains(err.Error(), "Go") {
		t.Fatalf("node flag on Go crate error = %v", err)
	}
	if err := runExplore([]string{"--classes", goCrate}); err == nil ||
		!strings.Contains(err.Error(), "state exploration runs for TS/JS and Python classes") ||
		!strings.Contains(err.Error(), "this unit is Go") {
		t.Fatalf("unsupported language error = %v", err)
	}

	empty := exploreManifestDir(t, `{"unit":"src/lib.ts","language":"ts","classes":[]}`)
	if err := runExplore([]string{"--classes", empty}); err == nil || !strings.Contains(err.Error(), "exports no class that crosses the bridge") {
		t.Fatalf("empty class list error = %v", err)
	}
}

func writeExploreCounterProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	source := `export class Counter {
  private value: number
  constructor(value: number) { this.value = value }
  inc(by: number): number { this.value += by; return this.value }
  get(): number { return this.value }
}
`
	if err := os.WriteFile(filepath.Join(root, "counter.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"root": root, "unit": "counter.ts", "language": "ts",
		"classes": []map[string]any{{
			"name": "Counter", "file": "counter.ts",
			"constructor": []map[string]any{{"name": "value", "type": "number"}},
			"methods": []map[string]any{
				{"name": "inc", "params": []map[string]any{{"name": "by", "type": "number"}}},
				{"name": "get", "params": []any{}},
			},
		}},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestExploreLiveClassCLI(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	crate := writeExploreCounterProject(t)
	root := filepath.Dir(crate)

	out, errOut := runWith(t, "explore", "--classes", "--states", "5", "--depth", "1", "--json", crate)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("explore stderr = %q", errOut)
	}
	var graphs []struct {
		Class   string `json:"class"`
		States  []any  `json:"states"`
		Deepest int    `json:"deepest"`
	}
	if err := json.Unmarshal([]byte(out), &graphs); err != nil {
		t.Fatalf("explore JSON = %q: %v", out, err)
	}
	if len(graphs) != 1 || graphs[0].Class != "Counter" || len(graphs[0].States) == 0 {
		t.Fatalf("live graphs = %+v", graphs)
	}

	dot := filepath.Join(root, "states.dot")
	out, errOut = runWith(t, "explore", "--classes", "--class", "Counter", "--states", "3", "--depth", "0", "--dot", dot, crate)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("explore DOT stderr = %q", errOut)
	}
	if !strings.Contains(out, "class Counter:") {
		t.Fatalf("explore text = %q", out)
	}
	dotBody, err := os.ReadFile(dot)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dotBody), `digraph states`) || !strings.Contains(string(dotBody), "Counter state") {
		t.Fatalf("live DOT = %s", dotBody)
	}
	if err := runExplore([]string{"--classes", "--dot", dot, crate}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second DOT write error = %v", err)
	}
}

func TestMCPExploreForwardsNodeFlags(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	crate := writeExploreCounterProject(t)
	commands := mcpCommands()
	_, err := commands["explore"](map[string]any{
		"crate": crate, "states": float64(1),
		"node_args": []any{"--golang-anything-not-a-node-flag"},
	})
	if err == nil || (!strings.Contains(err.Error(), "not-a-node-flag") && !strings.Contains(err.Error(), "bad option")) {
		t.Fatalf("MCP explore did not forward node_args: %v", err)
	}
}

func TestExploreUnknownClassListsManifestClasses(t *testing.T) {
	crate := exploreManifestDir(t, `{"unit":"src/lru.ts","language":"ts","classes":[{"name":"Lru"},{"name":"Blocked","blocker":"inherits"}]}`)
	err := runExplore([]string{"--classes", "--class", "Blocked", crate})
	if err == nil || !strings.Contains(err.Error(), "is not a class") || !strings.Contains(err.Error(), "Lru") {
		t.Fatalf("blocked class error = %v", err)
	}
	if strings.Contains(err.Error(), "Blocked, Lru") {
		t.Fatalf("blocked class was listed as explorable: %v", err)
	}
}
