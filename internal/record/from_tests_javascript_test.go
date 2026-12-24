package record

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	return node
}

func requireNodeModuleRegister(t *testing.T) string {
	t.Helper()
	node := requireNode(t)
	cmd := exec.Command(node, "-e", "process.exit(typeof require('node:module').register === 'function' ? 0 : 1)")
	if err := cmd.Run(); err != nil {
		t.Skip("node:module register is not available")
	}
	return node
}

func requireNodeTypes(t *testing.T, node string) {
	t.Helper()
	cmd := exec.Command(node, "--experimental-strip-types", "-e", "")
	if err := cmd.Run(); err != nil {
		t.Skip("node cannot strip TypeScript types")
	}
}

func writeJSCaptureFixture(t *testing.T, files map[string]string) (root, crate string) {
	t.Helper()
	root = t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	crate = filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, crate
}

func captureUnitForFile(t *testing.T, root, file string) analyze.Unit {
	t.Helper()
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range report.Units {
		for _, name := range unit.Files {
			if filepath.ToSlash(name) == file {
				return unit
			}
		}
	}
	t.Fatalf("unit for %s not found; units: %+v", file, report.Units)
	return analyze.Unit{}
}

func TestJSTopLevelFunctionDeclarations(t *testing.T) {
	src := []byte(`
export function add(a, b) { return a + b }
export async function later() {}
export default function named() {}
function* gen() {}
const arrow = (x) => x
export const expr = function hidden() {}
const s = "function fake() {}"
const r = /function alsoFake\(\)\s*\{/
// function commented() {}
{
  function nested() {}
}
`)
	got := jsTopLevelFunctionDeclarations(src)
	for _, name := range []string{"add", "later", "named", "gen"} {
		if !got[name] {
			t.Errorf("top-level function %s was not recognised: %v", name, got)
		}
	}
	for _, name := range []string{"arrow", "expr", "hidden", "fake", "alsoFake", "commented", "nested"} {
		if got[name] {
			t.Errorf("%s is not a top-level function declaration: %v", name, got)
		}
	}
}

func TestPrepareJSCaptureMapsExportsToLocalsAndSkipsConst(t *testing.T) {
	root, _ := writeJSCaptureFixture(t, map[string]string{
		"calc.js": `export function add(a, b) { return a + b }
function helper(n) { return n * 2 }
export { helper as plus }
export const times = (a, b) => a * b
`,
	})
	unit := analyze.Unit{
		ID: "calc.js", Files: []string{"calc.js"},
		Exports: []analyze.Export{{Name: "add"}, {Name: "plus"}, {Name: "times"}},
	}
	hookDir := filepath.Join(t.TempDir(), "hook")
	plan, err := prepareJSCapture(unit, root, hookDir)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.names["add"] || !plan.names["plus"] || plan.names["times"] {
		t.Fatalf("capture names = %v, want add and plus only", plan.names)
	}
	if len(plan.skipped) != 1 || !strings.Contains(plan.skipped[0], "times (calc.js): not a function declaration") {
		t.Fatalf("skipped = %v", plan.skipped)
	}
	var want struct {
		Files map[string][][2]string `json:"files"`
	}
	if err := json.Unmarshal([]byte(plan.want), &want); err != nil {
		t.Fatal(err)
	}
	path := canonicalCapturePath(filepath.Join(root, "calc.js"))
	wraps := want.Files[path]
	if len(wraps) != 2 {
		t.Fatalf("wraps for %s = %v, want add and plus", path, wraps)
	}
	got := map[string]string{}
	for _, pair := range wraps {
		got[pair[0]] = pair[1]
	}
	if got["add"] != "add" || got["plus"] != "helper" {
		t.Fatalf("export local map = %v, want add->add plus->helper", got)
	}
	for _, name := range []string{jsCaptureHookFile, jsCaptureLoaderFile} {
		if _, err := os.Stat(filepath.Join(hookDir, name)); err != nil {
			t.Errorf("hook file %s: %v", name, err)
		}
	}
}

func TestCaptureFromTestsJavaScriptModuleFeedsRecording(t *testing.T) {
	node := requireNodeModuleRegister(t)
	const calc = `export function add(a, b) { return a + b }
export const times = (a, b) => a * b
`
	const testSource = `import { add, times } from './calc.js'
globalThis.expect = { getState: () => ({ currentTestName: 'adds two' }) }
if (add(2, 3) !== 5) throw new Error('bad sum')
add(2, 3)
if (add(1.5, 2.0) !== 3.5) throw new Error('bad float sum')
if (times(2, 4) !== 8) throw new Error('bad product')
`
	root, crate := writeJSCaptureFixture(t, map[string]string{
		"package.json":  `{"type":"module"}`,
		"calc.js":       calc,
		"test_calc.js":  testSource,
		"unrelated.txt": "fixture",
	})
	unit := captureUnitForFile(t, root, "calc.js")
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{node, "test_calc.js"}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	defer os.Remove(cap.Inputs)
	if !cap.TestsPassed {
		t.Fatalf("tests failed:\n%s", output.String())
	}
	if cap.PerFunction["add"] != 2 || cap.PerFunction["times"] != 0 {
		t.Fatalf("per-function counts = %v, want add 2 and times absent; output:\n%s", cap.PerFunction, output.String())
	}
	if len(cap.Skipped) != 1 || !strings.Contains(cap.Skipped[0], "times (calc.js): not a function declaration") {
		t.Fatalf("skipped = %v", cap.Skipped)
	}
	calls := readCaptureLines(t, cap.Inputs)
	if len(calls) != 2 {
		t.Fatalf("captured calls = %+v, want two add calls", calls)
	}
	for _, call := range calls {
		if call.Fn != "add" {
			t.Fatalf("captured %s, want add", call.Fn)
		}
		if call.From["source"] != "tests" || call.From["file"] != "test_calc.js" || call.From["test"] != "adds two" {
			t.Errorf("provenance = %v, want tests/test_calc.js/adds two", call.From)
		}
		if line, ok := call.From["line"].(float64); !ok || line <= 0 {
			t.Errorf("provenance line = %v, want a positive test line", call.From["line"])
		}
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.js")); err != nil || string(got) != calc {
		t.Fatalf("source changed during capture: err=%v\n%s", err, got)
	}
	hooks, _ := filepath.Glob(filepath.Join(crate, "work", "from-tests", "_hook-*"))
	if len(hooks) != 0 {
		t.Fatalf("capture left hook directories behind: %v", hooks)
	}

	if err := PublishTestInputs(crate, cap.Inputs); err != nil {
		t.Fatal(err)
	}
	combined, err := WithOwnInputs(crate, "", cap.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: combined}); err != nil {
		t.Fatalf("record: %v", err)
	}
	cases := readCaptureLines(t, filepath.Join(crate, "cases.jsonl"))
	found := false
	for _, one := range cases {
		if one.Fn == "add" && len(one.Args) == 2 && one.Args[0] == float64(2) && one.Args[1] == float64(3) &&
			one.From["source"] == "tests" && one.From["test"] == "adds two" && one.From["file"] == "test_calc.js" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cases.jsonl lacks the captured add(2, 3) with its test source:\n%+v", cases)
	}
	metaRaw, err := os.ReadFile(filepath.Join(crate, recording.RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta[recording.SourcesKeptField] != true {
		t.Fatalf("recorded-from.json did not mark kept sources: %s", metaRaw)
	}
}

func TestCaptureFromTestsCommonJSModule(t *testing.T) {
	node := requireNodeModuleRegister(t)
	const calc = `function add(a, b) { return a + b }
module.exports = { add }
`
	const testSource = `const { add } = require('./calc.cjs')
if (add(5, 6) !== 11) throw new Error('bad sum')
`
	root, crate := writeJSCaptureFixture(t, map[string]string{
		"calc.cjs":      calc,
		"test_calc.cjs": testSource,
	})
	// The analyzer's JS extractor reports ESM exports; CommonJS still has a capture hook for
	// manifests and units produced elsewhere, so this exercises the loader without depending on
	// that extractor's scope.
	unit := analyze.Unit{ID: "calc.cjs", Files: []string{"calc.cjs"}, Exports: []analyze.Export{{Name: "add"}}}
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{node, "test_calc.cjs"}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	defer os.Remove(cap.Inputs)
	if !cap.TestsPassed || cap.PerFunction["add"] != 1 {
		t.Fatalf("tests passed=%v counts=%v\n%s", cap.TestsPassed, cap.PerFunction, output.String())
	}
	calls := readCaptureLines(t, cap.Inputs)
	if len(calls) != 1 || calls[0].Fn != "add" || calls[0].From["file"] != "test_calc.cjs" {
		t.Fatalf("captured calls = %+v", calls)
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.cjs")); err != nil || string(got) != calc {
		t.Fatalf("source changed during capture: err=%v\n%s", err, got)
	}
}

func TestCaptureFromTestsTypeScriptModule(t *testing.T) {
	node := requireNodeModuleRegister(t)
	requireNodeTypes(t, node)
	const calc = `export function add(a: number, b: number): number { return a + b }
`
	const testSource = `import { add } from './calc.ts'
globalThis.expect = { getState: () => ({ currentTestName: 'typed add' }) }
if (add(4, 5) !== 9) throw new Error('bad sum')
`
	root, crate := writeJSCaptureFixture(t, map[string]string{
		"package.json": `{"type":"module"}`,
		"calc.ts":      calc,
		"test_calc.ts": testSource,
	})
	unit := captureUnitForFile(t, root, "calc.ts")
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit,
		Command: []string{node, "--experimental-strip-types", "test_calc.ts"}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	defer os.Remove(cap.Inputs)
	if !cap.TestsPassed || cap.PerFunction["add"] != 1 {
		t.Fatalf("tests passed=%v counts=%v\n%s", cap.TestsPassed, cap.PerFunction, output.String())
	}
	calls := readCaptureLines(t, cap.Inputs)
	if len(calls) != 1 || calls[0].Fn != "add" || calls[0].From["file"] != "test_calc.ts" || calls[0].From["test"] != "typed add" {
		t.Fatalf("captured calls = %+v", calls)
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.ts")); err != nil || string(got) != calc {
		t.Fatalf("source changed during capture: err=%v\n%s", err, got)
	}
}
