package record

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func TestGoCapturePointsFindsBodiesAndRejectsUncapturableParameters(t *testing.T) {
	src := []byte("\ufeffpackage p\n\n" +
		"type Pairer interface{ M() }\n\n" +
		"func (Pairer) Method(a int) {}\n\n" +
		"func Pair(a, b int, s string) (x interface{ M() }, err error) { return }\n\n" +
		"func Blank(_ int) {}\n\n" +
		"func Many(xs ...int) {}\n\n" +
		"func Unnamed(int) {}\n\n" +
		"func Empty() {}\n\n" +
		"func Declared()\n")
	pkg, points, reasons, err := goCapturePoints(src)
	if err != nil {
		t.Fatal(err)
	}
	if pkg != "p" {
		t.Fatalf("package = %q, want p", pkg)
	}
	pair, ok := points["Pair"]
	if !ok {
		t.Fatalf("Pair was not captured; points=%v reasons=%v", points, reasons)
	}
	if pair.offset < 1 || src[pair.offset-1] != '{' {
		t.Fatalf("Pair offset %d is not just after an opening brace", pair.offset)
	}
	if want := []string{"a", "b", "s"}; !reflect.DeepEqual(pair.params, want) {
		t.Fatalf("Pair params = %v, want %v", pair.params, want)
	}
	for _, reason := range []struct {
		name string
		want string
	}{
		{"Blank", "has an unnamed parameter"},
		{"Many", "is variadic"},
		{"Unnamed", "has an unnamed parameter"},
		{"Declared", "has no body in Go"},
	} {
		if got := reasons[reason.name]; got != reason.want {
			t.Errorf("%s reason = %q, want %q", reason.name, got, reason.want)
		}
		if _, captured := points[reason.name]; captured {
			t.Errorf("%s should not have a capture point", reason.name)
		}
	}
	if _, captured := points["Method"]; captured {
		t.Fatal("a method must not be reported as a package-level capture point")
	}
	if _, captured := points["Empty"]; !captured {
		t.Fatal("Empty has no parameters and should be capturable")
	}

	instrumented := string(instrumentGoSource(src, points))
	for _, want := range []string{
		`func Pair(a, b int, s string) (x interface{ M() }, err error) { golangAnythingCaptureCall("Pair", &a, &b, &s); return }`,
		`func Empty() { golangAnythingCaptureCall("Empty");}`,
	} {
		if !strings.Contains(instrumented, want) {
			t.Errorf("instrumented source lacks %q:\n%s", want, instrumented)
		}
	}
	if strings.Contains(instrumented, `golangAnythingCaptureCall("Method"`) ||
		strings.Contains(instrumented, `golangAnythingCaptureCall("Blank"`) ||
		strings.Contains(instrumented, `golangAnythingCaptureCall("Many"`) {
		t.Fatalf("instrumented source contains a rejected declaration:\n%s", instrumented)
	}
}

func TestGoInputFloatReplaysCapturedNumberMarkers(t *testing.T) {
	for _, tc := range []struct {
		marker string
		check  func(float64) bool
	}{
		{"NaN", func(v float64) bool { return v != v }},
		{"Infinity", func(v float64) bool { return math.IsInf(v, 1) }},
		{"-Infinity", func(v float64) bool { return math.IsInf(v, -1) }},
		{"-0", func(v float64) bool { return v == 0 && math.Signbit(v) }},
	} {
		got, ok := goInputFloat(map[string]any{"$number": tc.marker})
		if !ok || !tc.check(got) {
			t.Errorf("goInputFloat(%q) = %v, %v", tc.marker, got, ok)
		}
	}
	if _, ok := goInputFloat(map[string]any{"$number": "not a number"}); ok {
		t.Fatal("an unknown $number marker was accepted")
	}
}

func TestCaptureReservoirSamplesTheWholeRunDeterministically(t *testing.T) {
	a := newCaptureReservoir("add")
	b := newCaptureReservoir("add")
	other := newCaptureReservoir("subtract")
	first := make([]string, 0, capturePerFunction)
	for i := 0; i < capturePerFunction*5; i++ {
		line := fmt.Sprintf("line-%05d", i)
		if i < capturePerFunction {
			first = append(first, line)
		}
		a.offer(line)
		b.offer(line)
		other.offer("subtract-" + line)
	}
	if !reflect.DeepEqual(a.slots, b.slots) {
		t.Fatal("two reservoirs for the same function and calls disagree")
	}
	if len(a.slots) != capturePerFunction {
		t.Fatalf("reservoir has %d slots, want %d", len(a.slots), capturePerFunction)
	}
	if reflect.DeepEqual(a.slots, first) {
		t.Fatal("reservoir kept only the first calls instead of sampling the run")
	}
	if reflect.DeepEqual(a.slots, other.slots) {
		t.Fatal("different function names produced the same sample")
	}
}

func TestWithOwnInputsAndPublishTestInputs(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "mine.jsonl")
	if err := os.WriteFile(own, []byte("\ufeff{\"fn\":\"f\",\"args\":[1]}\n\n{\"fn\":\"g\",\"args\":[]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	captured := filepath.Join(dir, "captured.jsonl")
	capturedLine := "{\"fn\":\"h\",\"args\":[2],\"from\":{\"source\":\"tests\",\"test\":\"TestH\",\"file\":\"calc_test.go\",\"line\":4}}\n"
	if err := os.WriteFile(captured, []byte(capturedLine), 0o644); err != nil {
		t.Fatal(err)
	}
	combined, err := WithOwnInputs(dir, own, captured)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(combined)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("combined input has %d lines, want 4: %q", len(lines), raw)
	}
	if lines[1] != "" {
		t.Fatalf("the blank line moved: %q", lines[1])
	}
	for i, wantLine := range []struct {
		line int
		fn   string
		args string
	}{{1, "f", "1"}, {3, "g", "empty"}} {
		var obj struct {
			Fn   string         `json:"fn"`
			Args []any          `json:"args"`
			From map[string]any `json:"from"`
		}
		if err := json.Unmarshal([]byte(lines[i*2]), &obj); err != nil {
			t.Fatalf("own line %d: %v: %s", i+1, err, lines[i*2])
		}
		if obj.Fn != wantLine.fn || obj.From["source"] != "inputs" || obj.From["file"] != own || obj.From["line"] != float64(wantLine.line) {
			t.Fatalf("own line %d = %+v", i+1, obj)
		}
		if wantLine.args == "1" && (len(obj.Args) != 1 || obj.Args[0] != float64(1)) {
			t.Fatalf("own line 1 args = %v, want [1]", obj.Args)
		}
		if wantLine.args == "empty" && len(obj.Args) != 0 {
			t.Fatalf("own line 3 args = %v, want []", obj.Args)
		}
	}
	if lines[3] != strings.TrimSpace(capturedLine) {
		t.Fatalf("captured line changed: %q", lines[3])
	}
	if err := PublishTestInputs(dir, captured); err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(filepath.Join(dir, TestInputsFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(published) != capturedLine {
		t.Fatalf("published test inputs = %q, want %q", published, capturedLine)
	}
}

func writeCaptureModule(t *testing.T, files map[string]string) (root, crate string) {
	t.Helper()
	root = t.TempDir()
	base := map[string]string{
		"go.mod": "module example.com/capfix\n\ngo 1.21\n",
	}
	for name, body := range files {
		base[name] = body
	}
	for name, body := range base {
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

func captureUnit(t *testing.T, root string) analyze.Unit {
	t.Helper()
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range report.Units {
		if unit.ID == "." {
			return unit
		}
	}
	t.Fatalf("root Go package not found; units: %+v", report.Units)
	return analyze.Unit{}
}

type captureLine struct {
	Fn   string         `json:"fn"`
	Args []any          `json:"args"`
	From map[string]any `json:"from"`
}

func readCaptureLines(t *testing.T, path string) []captureLine {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []captureLine
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var call captureLine
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("%s: %v: %s", path, err, line)
		}
		out = append(out, call)
	}
	return out
}

func TestCaptureFromTestsGoSuiteDeduplicatesAndFeedsRecording(t *testing.T) {
	requireGo(t)
	const calc = `package calc

func Add(a, b int) int { return a + b }

func Greet(name string) string { return "hi " + name }

func helperAdd(a, b int) int { return Add(a, b) }
`
	const testSource = `package calc

import "testing"

func TestAddCalls(t *testing.T) {
	if Add(1, 2) != 3 {
		t.Fatal("bad sum")
	}
	_ = Add(1, 2)
	if helperAdd(3, 4) != 7 {
		t.Fatal("bad helper sum")
	}
}

func TestGreet(t *testing.T) {
	Greet("Ada")
	Greet("Ada")
}
`
	root, crate := writeCaptureModule(t, map[string]string{"calc.go": calc, "calc_test.go": testSource})
	unit := captureUnit(t, root)
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{"go", "test", "./..."}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	if !cap.TestsPassed {
		t.Fatalf("tests did not pass:\n%s", output.String())
	}
	if cap.PerFunction["Add"] != 2 || cap.PerFunction["Greet"] != 1 {
		t.Fatalf("per-function counts = %v, want Add 2 and Greet 1; output:\n%s", cap.PerFunction, output.String())
	}
	calls := readCaptureLines(t, cap.Inputs)
	if len(calls) != 3 {
		t.Fatalf("captured %d calls, want 3: %+v", len(calls), calls)
	}
	for _, call := range calls {
		if call.From["source"] != "tests" || call.From["file"] != "calc_test.go" {
			t.Errorf("%s source = %v, want tests from calc_test.go", call.Fn, call.From)
		}
		switch call.Fn {
		case "Add":
			if call.From["test"] != "TestAddCalls" {
				t.Errorf("Add test source = %v, want TestAddCalls", call.From)
			}
			if len(call.Args) == 2 && call.Args[0] == float64(3) && call.From["line"] != float64(10) {
				t.Errorf("helper Add line = %v, want the test's line 8", call.From["line"])
			}
		case "Greet":
			if call.From["test"] != "TestGreet" {
				t.Errorf("Greet test source = %v, want TestGreet", call.From)
			}
		}
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.go")); err != nil || string(got) != calc {
		t.Fatalf("source changed during capture: err=%v\n%s", err, got)
	}
	if _, err := os.Stat(filepath.Join(root, goCaptureHookFile)); !os.IsNotExist(err) {
		t.Fatalf("capture left an instrumented source file behind: %v", err)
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
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: combined})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Cases == 0 {
		t.Fatal("record produced no cases")
	}
	recorded, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(recorded)), "\n") {
		var one captureLine
		if err := json.Unmarshal([]byte(line), &one); err != nil {
			t.Fatalf("cases.jsonl: %v: %s", err, line)
		}
		if _, marked := one.From["source"]; marked {
			if one.From["source"] != "tests" || one.From["file"] != "calc_test.go" {
				t.Fatalf("an input lost its test source: %v", one.From)
			}
		}
		if one.Fn == "Add" && len(one.Args) == 2 && one.Args[0] == float64(1) && one.Args[1] == float64(2) &&
			one.From["source"] == "tests" && one.From["test"] == "TestAddCalls" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cases.jsonl lacks the captured Add(1, 2) with its test source:\n%s", recorded)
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

func TestCaptureFromTestsKeepsCallsBeforeTestFailure(t *testing.T) {
	requireGo(t)
	root, crate := writeCaptureModule(t, map[string]string{
		"calc.go": `package calc
func Add(a, b int) int { return a + b }
`,
		"calc_test.go": `package calc
import "testing"
func TestStops(t *testing.T) {
	_ = Add(7, 8)
	t.Fatal("stop after the call")
}
`,
	})
	unit := captureUnit(t, root)
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{"go", "test", "./..."}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	if cap.TestsPassed {
		t.Fatalf("a failing test suite was reported as passed:\n%s", output.String())
	}
	if cap.PerFunction["Add"] != 1 {
		t.Fatalf("calls before failure = %v, want Add 1; output:\n%s", cap.PerFunction, output.String())
	}
	calls := readCaptureLines(t, cap.Inputs)
	if len(calls) != 1 || calls[0].Fn != "Add" || calls[0].From["test"] != "TestStops" {
		t.Fatalf("captured calls = %+v", calls)
	}
}

func TestCaptureFromTestsReportsUnsupportedDeclarations(t *testing.T) {
	requireGo(t)
	root, crate := writeCaptureModule(t, map[string]string{
		"calc.go": `package calc
func Blank(_ int) int { return 0 }
func Many(xs ...int) int { return len(xs) }
func Unnamed(int) int { return 0 }
func Good(n int) int { return n }
`,
		"calc_test.go": `package calc
import "testing"
func TestGood(t *testing.T) { _ = Good(2) }
`,
	})
	unit := captureUnit(t, root)
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{"go", "test", "./..."}, Output: &output,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	if !cap.TestsPassed {
		t.Fatalf("tests failed:\n%s", output.String())
	}
	if cap.PerFunction["Good"] != 1 || len(cap.PerFunction) != 1 {
		t.Fatalf("per-function counts = %v, want only Good 1", cap.PerFunction)
	}
	joined := strings.Join(cap.Skipped, "\n")
	for _, want := range []string{
		"Blank (calc.go): has an unnamed parameter",
		"Many (calc.go): is variadic",
		"Unnamed (calc.go): has an unnamed parameter",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("skipped list lacks %q:\n%s", want, joined)
		}
	}
}

func TestCaptureFromTestsStopsAtByteCap(t *testing.T) {
	requireGo(t)
	root, crate := writeCaptureModule(t, map[string]string{
		"calc.go": `package calc
func Add(a, b int) int { return a + b }
`,
		"calc_test.go": `package calc
import "testing"
func TestManyCalls(t *testing.T) {
	for i := 0; i < 400; i++ {
		_ = Add(i, i*2)
	}
}
`,
	})
	unit := captureUnit(t, root)
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate, Unit: unit, Command: []string{"go", "test", "./..."}, Output: &output, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatalf("capture: %v\n%s", err, output.String())
	}
	if !cap.TestsPassed {
		t.Fatalf("tests failed:\n%s", output.String())
	}
	if cap.StoppedAtBytes != 1024 {
		t.Fatalf("StoppedAtBytes = %d, want 1024; counts=%v", cap.StoppedAtBytes, cap.PerFunction)
	}
	if cap.PerFunction["Add"] <= 0 || cap.PerFunction["Add"] >= 400 {
		t.Fatalf("capture did not stop partway through the calls: %v", cap.PerFunction)
	}
	if got := cap.CappedNotice(); !strings.Contains(got, "capture stopped at 1 KiB") {
		t.Fatalf("CappedNotice = %q", got)
	}
}

func TestCaptureFromTestsRequiresCommandAndGoUnit(t *testing.T) {
	if _, err := CaptureFromTests(CaptureOptions{}); err == nil || !strings.Contains(err.Error(), "test command after `--`") {
		t.Fatalf("empty command error = %v", err)
	}
	if _, err := CaptureFromTests(CaptureOptions{Command: []string{"go", "test"}, Unit: analyze.Unit{ID: "unit", Files: []string{"unit.php"}}}); err == nil || !strings.Contains(err.Error(), "not one of those") {
		t.Fatalf("unsupported-language unit error = %v", err)
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
}

func TestCaptureFromTestsTimeoutStopsTheProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the timeout helper uses a POSIX shell")
	}
	root, crate := writeCaptureModule(t, map[string]string{
		"calc.go": `package calc
func Add(a, b int) int { return a + b }
`,
	})
	unit := captureUnit(t, root)
	t.Setenv("GOLANG_ANYTHING_COMMAND_TIMEOUT", "")
	t.Setenv("RUST_ANYTHING_COMMAND_TIMEOUT", "")
	var output bytes.Buffer
	start := time.Now()
	_, err := CaptureFromTests(CaptureOptions{
		CrateDir: crate,
		Unit:     unit,
		Command:  []string{"sh", "-c", "sleep 10 & wait"},
		Output:   &output,
		Timeout:  200 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "did not finish in 200ms") {
		t.Fatalf("CaptureFromTests timeout error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("CaptureFromTests waited %s for a stopped test group", elapsed)
	}
}
