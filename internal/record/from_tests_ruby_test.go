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

func requireRuby(t *testing.T) string {
	t.Helper()
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Skip("ruby is not installed")
	}
	return ruby
}

func writeRubyCaptureFixture(t *testing.T, files map[string]string) (root, crate string) {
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

func TestPrepareRubyCaptureMapsReceiversAndSkipsBlocked(t *testing.T) {
	root, _ := writeRubyCaptureFixture(t, map[string]string{
		"calc.rb": "module Util\n  def self.add(a, b); a + b; end\nend\ndef top(a); a * 2; end\n",
	})
	unit := analyze.Unit{
		ID: "calc.rb", Files: []string{"calc.rb"},
		Exports: []analyze.Export{
			{Name: "add", Receiver: "Util"},
			{Name: "top"},
			{Name: "blocked", Blocked: "takes a block"},
		},
	}
	hookDir := filepath.Join(t.TempDir(), "hook")
	plan, err := prepareRubyCapture(unit, root, hookDir)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.names["add"] || !plan.names["top"] || plan.names["blocked"] {
		t.Fatalf("capture names = %v, want add and top only", plan.names)
	}
	if len(plan.skipped) != 1 || !strings.Contains(plan.skipped[0], "blocked: takes a block") {
		t.Fatalf("skipped = %v", plan.skipped)
	}
	var want struct {
		Targets map[string]map[string]string `json:"targets"`
		Files   []string                     `json:"files"`
	}
	if err := json.Unmarshal([]byte(plan.want), &want); err != nil {
		t.Fatal(err)
	}
	if want.Targets["Util"]["add"] != "add" || want.Targets["Object"]["top"] != "top" {
		t.Fatalf("targets = %v, want Util.add and Object.top", want.Targets)
	}
	if len(want.Files) != 1 || want.Files[0] != canonicalCapturePath(filepath.Join(root, "calc.rb")) {
		t.Fatalf("files = %v", want.Files)
	}
	if _, err := os.Stat(filepath.Join(hookDir, rubyCaptureHook+".rb")); err != nil {
		t.Errorf("hook file: %v", err)
	}
}

func TestCaptureFromTestsRubySuiteCapturesCallsAndReplaysKeywords(t *testing.T) {
	ruby := requireRuby(t)
	const calc = `module Util
  def self.add(a, b)
    a + b
  end

  def self.kw(a, b: 0)
    a + b
  end

  def self.only_hash(value)
    value
  end
end

def top(a)
  a * 2
end
`
	const testSource = `require_relative "calc"

def test_add
  raise "bad sum" unless Util.add(2, 3) == 5
  Util.add(2, 3)
  raise "bad keyword sum" unless Util.kw(4, b: 5) == 9
  raise "bad top" unless top(7) == 14
  Util.only_hash({1 => 2})
end

test_add
`
	root, crate := writeRubyCaptureFixture(t, map[string]string{
		"calc.rb":      calc,
		"test_calc.rb": testSource,
	})
	unit := captureUnitForFile(t, root, "calc.rb")
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{ruby, "test_calc.rb"}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	defer os.Remove(cap.Inputs)
	if !cap.TestsPassed {
		t.Fatalf("tests failed:\n%s", output.String())
	}
	if cap.PerFunction["add"] != 1 || cap.PerFunction["kw"] != 1 || cap.PerFunction["top"] != 1 {
		t.Fatalf("per-function counts = %v, want add, kw and top once each; output:\n%s", cap.PerFunction, output.String())
	}
	if _, captured := cap.PerFunction["only_hash"]; captured {
		t.Fatalf("only_hash captured a hash with non-string keys: %v", cap.PerFunction)
	}
	calls := readPythonCaptureLines(t, cap.Inputs)
	byFn := map[string]map[string]any{}
	for _, call := range calls {
		fn, _ := call["fn"].(string)
		byFn[fn] = call
		from, _ := call["from"].(map[string]any)
		testName, _ := from["test"].(string)
		if from["source"] != "tests" || from["file"] != "test_calc.rb" || !strings.HasSuffix(testName, "test_add") {
			t.Errorf("%s provenance = %v, want tests/test_calc.rb and a test_add frame", fn, from)
		}
		if line, ok := from["line"].(float64); !ok || line <= 0 {
			t.Errorf("%s provenance line = %v, want a positive line", fn, from["line"])
		}
	}
	kw := byFn["kw"]
	if kw == nil {
		t.Fatalf("keyword call was not captured: %v", calls)
	}
	args, _ := json.Marshal(kw["args"])
	kwargs, _ := json.Marshal(kw["kwargs"])
	if string(args) != "[4]" || string(kwargs) != `{"b":5}` {
		t.Fatalf("kw call args=%s kwargs=%s, want [4] and {\"b\":5}", args, kwargs)
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.rb")); err != nil || string(got) != calc {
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
	raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"fn":"kw"`) || !strings.Contains(string(raw), `"ok":9`) {
		t.Fatalf("cases.jsonl lacks the replayed keyword call and its answer:\n%s", raw)
	}
	recorded := readCaptureLines(t, filepath.Join(crate, "cases.jsonl"))
	foundKeyword := false
	for _, one := range recorded {
		if one.Fn == "kw" && one.From["source"] == "tests" && one.From["file"] == "test_calc.rb" {
			foundKeyword = true
		}
	}
	if !foundKeyword {
		t.Fatalf("cases.jsonl lost the keyword call's test source:\n%s", raw)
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
