package shadow

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pythonShadowCrate(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	crate := filepath.Join(root, "port-py")
	if err := os.MkdirAll(filepath.Join(crate, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "port.py"), []byte(`
import os

def call(name, *args):
    if name == "count":
        return len(args[0].split()) + (1 if os.environ.get("PORT_WRONG") else 0)
    if name == "twice":
        return 999 if os.environ.get("PORT_NEW") else args[0] * 2
    if name == "fail":
        if args[0] == "bad":
            raise RuntimeError("ValueError: port says bad")
        return args[0]
    if name == "err":
        raise RuntimeError("TypeError: wrong kind")
    raise RuntimeError("TypeError: no such export")
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "src", "text.py"), []byte(`
def count(text):
    return len(text.split())

def twice(x):
    return x * 2

def fail(x):
    if x == "bad":
        raise ValueError("original bad")
    return x

def err(x):
    raise ValueError("original value")
`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"crate":"port-py-rs","unit":"src/text.py","exports":[` +
		`{"name":"count","params":["text"]},{"name":"twice","params":["x"]},` +
		`{"name":"fail","params":["x"]},{"name":"err","params":["x"]}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestRunPythonWritesItsOwnDriver(t *testing.T) {
	crate := pythonShadowCrate(t)
	path, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count", "twice", "fail", "err"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(crate, "shadow", "port_py_shadow.py"); path != want {
		t.Fatalf("Python shadow path = %q, want %q", path, want)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{"import importlib.util", "port.py", "def count(*args, **kwargs):", "_invoke(name, args, kwargs)", `GOLANG_ANYTHING_MODE`, `shadow.jsonl`, `"$number"`} {
		if !strings.Contains(text, want) {
			t.Errorf("Python shadow is missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(crate, "shadow.cjs")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a Python crate must not get a shadow.cjs: %v", err)
	}
}

func TestRunPythonNeedsTheBridgeAndKeepsExistingOnRunNew(t *testing.T) {
	crate := t.TempDir()
	if err := os.MkdirAll(filepath.Join(crate, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "src", "text.py"), []byte("def count(x): return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}})
	if err == nil || !strings.Contains(err.Error(), "golang-anything bridge") {
		t.Fatalf("missing port.py error = %v, want bridge instruction", err)
	}
	if err := os.WriteFile(filepath.Join(crate, "port.py"), []byte("def call(name, *args):\n    return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := RunNew(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}})
	if err != nil {
		t.Fatal(err)
	}
	const kept = "# older generated Python shadow\n"
	if err := os.WriteFile(path, []byte(kept), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunNew(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second RunNew error = %v, want fs.ErrExist", err)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != kept {
		t.Fatalf("RunNew replaced an existing shadow: %q, %v", body, err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}}); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) == kept {
		t.Fatalf("Run did not rewrite the shadow: %v", err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"not-an-identifier"}}); err == nil {
		t.Error("a non-identifier Python export was accepted")
	}
}

func TestRunRefusesLanguagesWithoutAShadowDriver(t *testing.T) {
	for _, unit := range []string{"src/text.rb", "src/text.go", "src/Text.java", "src/text.c"} {
		_, err := Run(Options{CrateDir: t.TempDir(), Unit: unit, Exports: []string{"count"}})
		if err == nil || !strings.Contains(err.Error(), "has no") || !strings.Contains(err.Error(), "bridge wrapper") {
			t.Errorf("Run(%s) error = %v, want an actionable no-driver message", unit, err)
		}
	}
}

func TestPythonShadowComparesErrorsKeywordsModesAndJournal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	crate := pythonShadowCrate(t)
	path, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count", "twice", "fail", "err"}})
	if err != nil {
		t.Fatal(err)
	}
	script := `
import importlib.util, json, os, sys
spec = importlib.util.spec_from_file_location("under_shadow", sys.argv[1])
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

assert m.count("a b") == 2
assert m.stats == {"calls": 1, "mismatches": 0}, m.stats
assert m.twice(x=4) == 8, "keyword call must reach the port positionally"
assert m.stats["mismatches"] == 0, m.stats
try:
    m.fail("bad")
except ValueError as e:
    assert str(e) == "original bad", str(e)
else:
    raise AssertionError("original error did not propagate")
assert m.stats["mismatches"] == 0, "same error kind with another message must agree"
try:
    m.err(1)
except ValueError:
    pass
else:
    raise AssertionError("original error did not propagate")
assert m.stats["mismatches"] == 1, m.stats
seen = []
m.on_mismatch(seen.append)
os.environ["PORT_WRONG"] = "1"
assert m.count("a b c") == 3
assert len(seen) == 1 and seen[0]["fn"] == "count"
assert seen[0]["expected"] == {"ok": 3} and seen[0]["got"] == {"ok": 4}, seen[0]
lines = [json.loads(line) for line in open(os.path.join(os.path.dirname(os.path.dirname(sys.argv[1])), "shadow.jsonl"))]
assert {line["fn"] for line in lines} == {"err", "count"}, lines
assert all("want" in line and "got" in line and line["why"] for line in lines), lines
print(json.dumps(m.stats))
`
	command := exec.Command(python, "-c", script, path)
	command.Env = append(os.Environ(), "PORT_WRONG=")
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("Python shadow behaviour: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `"mismatches": 2`) {
		t.Errorf("stats = %s, want two mismatches", out)
	}

	oldScript := `import importlib.util, sys
spec = importlib.util.spec_from_file_location("under_shadow", sys.argv[1])
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
assert m.count("a b") == 2
assert m.stats == {"calls": 0, "mismatches": 0}, m.stats
`
	old := exec.Command(python, "-c", oldScript, path)
	old.Env = append(os.Environ(), "GOLANG_ANYTHING_MODE=old", "PORT_WRONG=1")
	if out, err := old.CombinedOutput(); err != nil {
		t.Fatalf("old mode: %v\n%s", err, out)
	}

	newScript := `import importlib.util, sys
spec = importlib.util.spec_from_file_location("under_shadow", sys.argv[1])
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
assert m.twice(4) == 999
`
	newMode := exec.Command(python, "-c", newScript, path)
	newMode.Env = append(os.Environ(), "GOLANG_ANYTHING_MODE=new", "PORT_NEW=1")
	if out, err := newMode.CombinedOutput(); err != nil {
		t.Fatalf("new mode: %v\n%s", err, out)
	}
}

func TestShadowMirrorRejectsBadWindowAndUnknownSideEffect(t *testing.T) {
	crate := pythonShadowCrate(t)
	for _, opts := range []Options{
		{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}, Sample: -0.5},
		{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}, Sample: 1.1},
		{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}, Until: "2026-02-30"},
		{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count"}, SideEffects: []string{"missing"}},
	} {
		if _, err := Run(opts); err == nil {
			t.Errorf("Run(%+v) accepted an invalid mirror", opts)
		}
	}
	path, err := Run(Options{CrateDir: crate, Unit: "src/text.py", Exports: []string{"count", "twice"}, SideEffects: []string{"twice"}, Until: "2030-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `frozenset(["twice"])`) {
		t.Error("the Python shadow did not embed the side-effect export")
	}
}
