package shadow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func jsShadowCrate(t *testing.T) string {
	t.Helper()
	crate := t.TempDir()
	if err := os.MkdirAll(filepath.Join(crate, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "index.cjs"), []byte(`
module.exports = {
  callSync(fn, ...args) {
    if (fn === 'count') return 999
    return args[0]
  },
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "src", "text.ts"), []byte(`
export function count(text: string): number { return text.split(/\s+/).filter(Boolean).length }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestShadowMirrorEmbedsModeSampleUntilAndSideEffects(t *testing.T) {
	js := jsShadowCrate(t)
	path, err := Run(Options{
		CrateDir: js, Unit: "src/text.ts", Exports: []string{"count"},
		Sample: 0.5, Until: "2030-01-01", SideEffects: []string{"count"},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"const SAMPLE = 0.5", "const UNTIL = 1893542400", `const SIDE_EFFECTS = new Set(["count"])`,
		"GOLANG_ANYTHING_MODE", "mode === 'new'", "!compares(fn)", "port.callSync(fn, ...args)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("TS shadow is missing %q", want)
		}
	}

	py := pythonShadowCrate(t)
	path, err = Run(Options{
		CrateDir: py, Unit: "src/text.py", Exports: []string{"count", "twice"},
		Sample: 0.5, Until: "2030-01-01", SideEffects: []string{"twice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text = string(body)
	for _, want := range []string{
		"_SAMPLE = 0.5", "_UNTIL = 1893542400", `_SIDE_EFFECTS = frozenset(["twice"])`,
		"GOLANG_ANYTHING_MODE", "_SAMPLE >= 1 or random.random() < _SAMPLE", "if not _compares(name):",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Python shadow is missing %q", want)
		}
	}
}

func TestTSShadowModesAndMismatchLog(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	crate := jsShadowCrate(t)
	path, err := Run(Options{CrateDir: crate, Unit: "src/text.ts", Exports: []string{"count"}})
	if err != nil {
		t.Fatal(err)
	}
	script := `
const assert = require('node:assert')
const s = require(process.argv[1])
assert.strictEqual(s.count('a b c'), 3)
assert.deepStrictEqual(s.report(), { calls: 1, mismatches: 1, byFunction: { count: 1 } })
const lines = require('node:fs').readFileSync(process.argv[2], 'utf8').trim().split('\n')
assert.strictEqual(JSON.parse(lines[0]).fn, 'count')
assert.strictEqual(JSON.parse(lines[0]).got, 999)
`
	out, err := exec.Command(node, "-e", script, path, filepath.Join(crate, "shadow.jsonl")).CombinedOutput()
	if err != nil {
		t.Fatalf("node shadow modes: %v\n%s", err, out)
	}
	newScript := `
const assert = require('node:assert')
const s = require(process.argv[1])
assert.strictEqual(s.count('a b'), 999)
`
	command := exec.Command(node, "-e", newScript, path)
	command.Env = append(os.Environ(), "GOLANG_ANYTHING_MODE=new")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node shadow new mode: %v\n%s", err, out)
	}
}

func TestTSShadowOutElsewhereStillLoadsOriginalAndLogsInCrate(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	crate := jsShadowCrate(t)
	out := filepath.Join(t.TempDir(), "nested", "shadow.cjs")
	path, err := Run(Options{CrateDir: crate, Unit: "src/text.ts", Exports: []string{"count"}, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	if path != out {
		t.Fatalf("shadow path = %q, want %q", path, out)
	}
	script := `
const assert = require('node:assert')
const s = require(process.argv[1])
assert.strictEqual(s.count('a b'), 2)
assert.deepStrictEqual(s.report(), { calls: 1, mismatches: 1, byFunction: { count: 1 } })
`
	if out, err := exec.Command(node, "-e", script, path).CombinedOutput(); err != nil {
		t.Fatalf("out-of-crate TS shadow: %v\n%s", err, out)
	}
	if body, err := os.ReadFile(filepath.Join(crate, "shadow.jsonl")); err != nil || !strings.Contains(string(body), `"fn":"count"`) {
		t.Fatalf("shadow log did not land in the crate: %v\n%s", err, body)
	}
}
