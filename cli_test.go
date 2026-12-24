package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/XiaoBinGan/golang-anything/internal/bench"
	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/fastbridge"
	"github.com/XiaoBinGan/golang-anything/internal/record"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
	"github.com/XiaoBinGan/golang-anything/internal/wasmbridge"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runWith calls the dispatch with the arguments given and answers what it printed, in order.
func runWith(t *testing.T, args ...string) (string, string) {
	t.Helper()
	oldArgs, oldOut, oldErr := os.Args, os.Stdout, os.Stderr
	defer func() { os.Args, os.Stdout, os.Stderr = oldArgs, oldOut, oldErr }()

	outR, outW, _ := os.Pipe()
	errR, errW, _ := os.Pipe()
	os.Stdout, os.Stderr = outW, errW
	os.Args = append([]string{"golang-anything"}, args...)

	done := make(chan [2]string, 1)
	go func() {
		out, _ := io.ReadAll(outR)
		errOut, _ := io.ReadAll(errR)
		done <- [2]string{string(out), string(errOut)}
	}()
	var panicValue any
	func() {
		defer func() {
			outW.Close()
			errW.Close()
			panicValue = recover() // a path that calls os.Exit would end the test; none of these do
		}()
		realMain()
	}()
	got := <-done
	// A recovered panic used to disappear. Tests that only look at stderr then passed on a command that
	// never ran, so the harness itself has to fail when the command unwinds instead of returning.
	if panicValue != nil {
		t.Fatalf("runWith(%q) panicked: %v\nstdout: %s\nstderr: %s", args, panicValue, got[0], got[1])
	}
	return got[0], got[1]
}

// A tool that cannot say what version it is makes every bug report a guess.
func TestVersionAnswersWithoutASubcommand(t *testing.T) {
	for _, arg := range []string{"--version", "version", "-version"} {
		out, _ := runWith(t, arg)
		if !strings.Contains(out, "golang-anything ") {
			t.Errorf("%s printed %q", arg, out)
		}
	}
}

// --help goes to stdout, the way a person and a script both expect.
func TestHelpGoesToStdout(t *testing.T) {
	out, errOut := runWith(t, "--help")
	if !strings.Contains(out, "golang-anything analyze") {
		t.Errorf("stdout: %q", out)
	}
	if strings.TrimSpace(errOut) != "" {
		t.Errorf("--help wrote to stderr: %q", errOut)
	}
}

// PHP cannot reopen a class, so `promote` writes a proxy class instead — and a language with neither route is
// refused. The refusal is a function of its own because `runWith` cannot see an os.Exit.
func TestPromoteRefusesALanguageWithNoShim(t *testing.T) {
	if err := promoteSupported("/tmp/timer.php", "timer.php"); err != nil {
		t.Errorf("promote refused PHP, which has a proxy route: %v", err)
	}
	if err := promoteSupported("/tmp/timer.rb", "timer.rb"); err != nil {
		t.Errorf("promote refused Ruby: %v", err)
	}
	if err := promoteSupported("/tmp/text.ts", "text.ts"); err == nil {
		t.Fatal("promote accepted a TypeScript unit")
	} else if !strings.Contains(err.Error(), "PHP, Java, Kotlin and C# get a generated proxy") {
		t.Errorf("the refusal does not say why: %v", err)
	}
}

// TestSizeTextKeepsTwoSignificantDigits covers the boundary that produced "0.0 MB" for a 52 KB addon: below a megabyte the unit has to change, or a small artefact reads
// like a missing one.
func TestSizeTextKeepsTwoSignificantDigits(t *testing.T) {
	cases := []struct {
		bytes int64
		want  string
	}{
		{0, "0 KB"},
		{4 * 1024, "4 KB"},
		{51 * 1024, "51 KB"},
		{1024*1024 - 1, "1024 KB"},
		{1024 * 1024, "1.0 MB"},
		{2*1024*1024 + 100*1024, "2.1 MB"},
	}
	for _, c := range cases {
		if got := sizeText(c.bytes); got != c.want {
			t.Errorf("sizeText(%d) = %q, want %q", c.bytes, got, c.want)
		}
	}
}

// `--unit src/lib.ts --only f crate` has a flag after a non-flag token, but that token is --unit's value, not a
// path: the order note must not fire on it (it did, on a failed record with two value flags).
func TestMisplacedFlagSkipsAFlagsValue(t *testing.T) {
	if bad := misplacedFlag([]string{"--unit", "src/lib.ts", "--only", "f", "crate"}); bad != "" {
		t.Errorf("misplacedFlag reported %q for flags in valid order", bad)
	}
	if bad := misplacedFlag([]string{"crate", "--only", "f"}); bad != "--only" {
		t.Errorf("misplacedFlag = %q, want --only", bad)
	}
	if bad := misplacedFlag([]string{"--tolerance", "1e-9", "crate", "--json"}); bad != "--json" {
		t.Errorf("misplacedFlag = %q, want --json", bad)
	}
}

func TestCheckNamesTheMissingBridgeStep(t *testing.T) {
	dir := t.TempDir()
	err := runCheck([]string{dir})
	if err == nil {
		t.Fatal("runCheck succeeded without index.cjs")
	}
	if !strings.Contains(err.Error(), "golang-anything bridge") || !strings.Contains(err.Error(), "index.cjs") {
		t.Fatalf("error does not name the missing bridge step: %v", err)
	}
}

func TestBuildNamesTheMissingBridgeStep(t *testing.T) {
	dir := t.TempDir()
	err := runBuild([]string{dir})
	if err == nil {
		t.Fatal("runBuild succeeded without cmd/portctl")
	}
	if !strings.Contains(err.Error(), "golang-anything bridge") || !strings.Contains(err.Error(), "cmd/portctl") {
		t.Fatalf("error does not name the missing bridge step: %v", err)
	}
}

func TestLoadKnownDiffsRejectsUnknownFieldsAndMissingArgs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "known-diffs.json")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`[{"fn":"f","args":[],"why":"ok","argz":[1]}]`)
	if _, err := loadKnownDiffs(dir); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("unknown field err = %v, want unknown field", err)
	}
	write(`[{"fn":"f","why":"ok"}]`)
	if _, err := loadKnownDiffs(dir); err == nil || !strings.Contains(err.Error(), "missing args") {
		t.Errorf("missing args err = %v, want missing args", err)
	}
	write(`[{"fn":"","args":[],"why":"ok"}]`)
	if _, err := loadKnownDiffs(dir); err == nil || !strings.Contains(err.Error(), "no fn") {
		t.Errorf("empty fn err = %v, want no fn", err)
	}
	write(`[{"fn":"f","args":[],"why":"ok"}]`)
	if got, err := loadKnownDiffs(dir); err != nil || len(got) != 1 {
		t.Errorf("valid known-diff = %v, err = %v", got, err)
	}
}

func TestCheckCoverageFreshRejectsChangedUnit(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "go-ports", "u")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "src", "u.ts")
	if err := os.WriteFile(unit, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"unit":"src/u.ts"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("one"))
	cov := fmt.Sprintf(`{"covered":1,"total":1,"measured":true,"sha256":"%x"}`, sum)
	if err := os.WriteFile(filepath.Join(crate, "coverage.json"), []byte(cov), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCoverageFresh(crate); err != nil {
		t.Errorf("fresh coverage rejected: %v", err)
	}
	if err := os.WriteFile(unit, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCoverageFresh(crate); err == nil || !strings.Contains(err.Error(), "stale coverage") {
		t.Errorf("changed unit err = %v, want stale coverage", err)
	}
	if err := os.Remove(unit); err != nil {
		t.Fatal(err)
	}
	if err := checkCoverageFresh(crate); err == nil || !strings.Contains(err.Error(), "stale coverage") {
		t.Errorf("missing unit err = %v, want stale coverage", err)
	}
}

func TestLoadKnownDiffsRejectsDuplicateJSONKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "known-diffs.json")
	body := `[{"fn":"twice","args":[7],"args":[8],"why":"ok"}]`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKnownDiffs(dir); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Errorf("duplicate key err = %v, want duplicate key", err)
	}
}

func TestCheckCasesFreshRejectsChangedCases(t *testing.T) {
	dir := t.TempDir()
	casesPath := filepath.Join(dir, "cases.jsonl")
	body := "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n"
	if err := os.WriteFile(casesPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := record.FingerprintOf(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"unit":"u.ts","sha256":"x","throws":0,"cases_sha256":"%s"}`, sha)
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCasesFresh(dir); err != nil {
		t.Errorf("fresh cases rejected: %v", err)
	}
	if err := os.WriteFile(casesPath, []byte(body+"{\"fn\":\"twice\",\"args\":[3],\"ok\":6}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCasesFresh(dir); err == nil || !strings.Contains(err.Error(), "stale cases") {
		t.Errorf("changed cases err = %v, want stale cases", err)
	}
}

func TestCheckRecordingFreshRejectsChangedUnit(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "go-ports", "u")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "src", "u.ts")
	if err := os.WriteFile(unit, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	fp, err := record.FingerprintOf(unit)
	if err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"unit":"src/u.ts","sha256":"%s","throws":0}`, fp)
	if err := os.WriteFile(filepath.Join(crate, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordingFresh(crate); err != nil {
		t.Errorf("fresh recording rejected: %v", err)
	}
	if err := os.WriteFile(unit, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordingFresh(crate); err == nil || !strings.Contains(err.Error(), "stale recording") {
		t.Errorf("changed unit err = %v, want stale recording", err)
	}
}

func TestCheckManifestFreshRejectsChangedManifest(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"unit":"u.ts","sha256":"x","throws":0,"manifest_sha256":"%s"}`, sha)
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err != nil {
		t.Errorf("fresh manifest rejected: %v", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"exports":[]} `), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "stale manifest") {
		t.Errorf("changed manifest err = %v, want stale manifest", err)
	}
}

func TestCheckDriverFreshRejectsChangedDriver(t *testing.T) {
	dir := t.TempDir()
	driverDir := filepath.Join(dir, "cmd", "godriver")
	if err := os.MkdirAll(driverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(driverDir, "main.go")
	if err := os.WriteFile(driver, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := record.FingerprintOf(driver)
	if err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"unit":"u.ts","sha256":"x","throws":0,"driver_sha256":"%s"}`, sha)
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkDriverFresh(dir); err != nil {
		t.Errorf("fresh driver rejected: %v", err)
	}
	if err := os.WriteFile(driver, []byte("package main\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkDriverFresh(dir); err == nil || !strings.Contains(err.Error(), "stale driver") {
		t.Errorf("changed driver err = %v, want stale driver", err)
	}
}

func TestCheckDriverFreshRejectsDriverEditedBeforeManifestCheck(t *testing.T) {
	dir := t.TempDir()
	driverDir := filepath.Join(dir, "cmd", "godriver")
	if err := os.MkdirAll(driverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(driverDir, "main.go")
	src := scaffold.DriverSource("example.com/mod/go-ports/u")
	if err := os.WriteFile(driver, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/mod/go-ports/u"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkDriverFresh(dir); err != nil {
		t.Errorf("generated driver rejected: %v", err)
	}
	if err := os.WriteFile(driver, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkDriverFresh(dir); err == nil || !strings.Contains(err.Error(), "stale driver") {
		t.Errorf("edited driver err = %v, want stale driver", err)
	}
}

func TestCheckAnswerFreshRejectsChangedAnswer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "answer.go")
	if err := os.WriteFile(path, []byte(bridge.AnswerSource()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkAnswerFresh(dir); err != nil {
		t.Errorf("generated answer rejected: %v", err)
	}
	if err := os.WriteFile(path, []byte(bridge.AnswerSource()+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkAnswerFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed answer err = %v, want stale generated file", err)
	}
}

func TestCheckWireFreshRejectsChangedWire(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wire.go")
	if err := os.WriteFile(path, []byte(scaffold.WireSource()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWireFresh(dir); err != nil {
		t.Errorf("generated wire rejected: %v", err)
	}
	if err := os.WriteFile(path, []byte(scaffold.WireSource()+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWireFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed wire err = %v, want stale generated file", err)
	}
}

func TestCheckControlFreshRejectsChangedPortctl(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cmd", "portctl")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/mod/go-ports/u"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, "main.go")
	src := bridge.ControlSource("example.com/mod/go-ports/u")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkControlFresh(dir); err != nil {
		t.Errorf("generated portctl rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkControlFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed portctl err = %v, want stale generated file", err)
	}
}

func TestGateRejectsEmptyManifestCrate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "godriver"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "godriver", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkDriverFresh(dir); err == nil || !strings.Contains(err.Error(), "has no crate") {
		t.Errorf("empty crate err = %v, want has no crate", err)
	}
}

func TestCheckWasmSupportFreshRejectsChangedSupport(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"crate":"example.com/x/go-ports/u","exports":[{"name":"twice","params":["number"],"returns":"number","blocked":""}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	src := wasmbridge.SupportSource(dir, []wasmbridge.Export{{Name: "twice", Params: []string{"number"}, Returns: "number"}})
	file := filepath.Join(dir, "wasm_support.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmSupportFresh(dir); err != nil {
		t.Errorf("generated wasm support rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmSupportFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed wasm support err = %v, want stale generated file", err)
	}
}

func TestCheckWasmMainFreshRejectsChangedModule(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"crate":"example.com/x/go-ports/u","exports":[{"name":"twice","params":["number"],"returns":"number","blocked":""}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "portwasm"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := wasmbridge.ModuleSource(dir, "example.com/x/go-ports/u", []wasmbridge.Export{{Name: "twice", Params: []string{"number"}, Returns: "number"}})
	file := filepath.Join(dir, "cmd", "portwasm", "main.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmMainFresh(dir); err != nil {
		t.Errorf("generated wasm module rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmMainFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed wasm module err = %v, want stale generated file", err)
	}
}

func TestCheckWasmWrapperFreshRejectsChangedWrapper(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"crate":"example.com/x/go-ports/u","exports":[{"name":"twice","params":["number"],"returns":"number","blocked":""}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	exports := []wasmbridge.Export{{Name: "twice", Params: []string{"number"}, Returns: "number"}}
	file := filepath.Join(dir, "index.wasm.mjs")
	src := wasmbridge.WrapperSource(dir, []string{"twice"}, exports)
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmWrapperFresh(dir); err != nil {
		t.Errorf("generated wasm wrapper rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkWasmWrapperFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed wasm wrapper err = %v, want stale generated file", err)
	}
}

func TestCheckIndexFreshRejectsChangedIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.IndexSource([]string{"twice"})
	file := filepath.Join(dir, "index.cjs")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkIndexFresh(dir); err != nil {
		t.Errorf("generated index.cjs rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkIndexFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed index.cjs err = %v, want stale generated file", err)
	}
}

func TestCheckPythonFreshRejectsChangedPython(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.PythonSource([]string{"twice"})
	file := filepath.Join(dir, "port.py")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPythonFresh(dir); err != nil {
		t.Errorf("generated port.py rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPythonFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.py err = %v, want stale generated file", err)
	}
}

func TestCheckRubyFreshRejectsChangedRuby(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.RubySource([]string{"twice"})
	file := filepath.Join(dir, "port.rb")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRubyFresh(dir); err != nil {
		t.Errorf("generated port.rb rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRubyFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.rb err = %v, want stale generated file", err)
	}
}

func TestCheckBashFreshRejectsChangedShellWrapper(t *testing.T) {
	dir := t.TempDir()
	src := bridge.BashSource()
	file := filepath.Join(dir, "port.sh")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkBashFresh(dir); err != nil {
		t.Errorf("generated port.sh rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkBashFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.sh err = %v, want stale generated file", err)
	}
}

func TestCheckLuaFreshRejectsChangedLuaWrapper(t *testing.T) {
	dir := t.TempDir()
	src := bridge.LuaSource()
	file := filepath.Join(dir, "port.lua")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkLuaFresh(dir); err != nil {
		t.Errorf("generated port.lua rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n-- changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkLuaFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.lua err = %v, want stale generated file", err)
	}
}

func TestCheckPHPFreshRejectsChangedPHP(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.PHPSource([]string{"twice"})
	file := filepath.Join(dir, "port.php")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPHPFresh(dir); err != nil {
		t.Errorf("generated port.php rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPHPFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.php err = %v, want stale generated file", err)
	}
}

func TestCheckCSharpFreshRejectsChangedCSharp(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.CSharpSource([]string{"twice"})
	file := filepath.Join(dir, "Port.cs")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCSharpFresh(dir); err != nil {
		t.Errorf("generated Port.cs rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkCSharpFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed Port.cs err = %v, want stale generated file", err)
	}
}

func TestCheckJavaFreshRejectsChangedJava(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.JavaSource([]string{"twice"})
	file := filepath.Join(dir, "Port.java")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkJavaFresh(dir); err != nil {
		t.Errorf("generated Port.java rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkJavaFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed Port.java err = %v, want stale generated file", err)
	}
}

func TestCheckKotlinFreshRejectsChangedKotlin(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.KotlinSource([]string{"twice"})
	file := filepath.Join(dir, "Port.kt")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkKotlinFresh(dir); err != nil {
		t.Errorf("generated Port.kt rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkKotlinFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed Port.kt err = %v, want stale generated file", err)
	}
}

func TestCheckPowerShellFreshRejectsChangedPowerShell(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.PowerShellSource([]string{"twice"})
	file := filepath.Join(dir, "port.ps1")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPowerShellFresh(dir); err != nil {
		t.Errorf("generated port.ps1 rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPowerShellFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed port.ps1 err = %v, want stale generated file", err)
	}
}

func TestCheckSwiftFreshRejectsChangedSwift(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := bridge.SwiftSource([]string{"twice"})
	file := filepath.Join(dir, "Port.swift")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkSwiftFresh(dir); err != nil {
		t.Errorf("generated Port.swift rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkSwiftFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed Port.swift err = %v, want stale generated file", err)
	}
}

func TestCheckManifestFreshRejectsUnitMismatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"src/other.ts","crate":"example.com/u","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"src/unit.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "does not match recorded-from unit") {
		t.Errorf("unit mismatch err = %v, want recorded-from unit mismatch", err)
	}
}

func TestCheckGobenchFreshRejectsChangedGobench(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"crate":"example.com/x/go-ports/u","unit":"u.ts","exports":[{"name":"twice","params":["number"],"returns":"number","blocked":""}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "gobench"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := bench.GobenchSource("example.com/x/go-ports/u", "u.ts", []bench.Export{{Name: "twice", Params: []string{"number"}, Returns: "number"}})
	file := filepath.Join(dir, "cmd", "gobench", "main.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkGobenchFresh(dir); err != nil {
		t.Errorf("generated gobench rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkGobenchFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed gobench err = %v, want stale generated file", err)
	}
}

func TestCheckPortlibFreshRejectsChangedPortlib(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/x/go-ports/u"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "portlib"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := fastbridge.LibSource("example.com/x/go-ports/u")
	file := filepath.Join(dir, "cmd", "portlib", "main.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPortlibFresh(dir); err != nil {
		t.Errorf("generated portlib rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPortlibFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed portlib err = %v, want stale generated file", err)
	}
}

func TestCheckAddonFreshRejectsChangedAddon(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := fastbridge.AddonSource()
	file := filepath.Join(dir, "work", "addon.c")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkAddonFresh(dir); err != nil {
		t.Errorf("generated addon.c rejected: %v", err)
	}
	if err := os.WriteFile(file, []byte(src+"\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkAddonFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file") {
		t.Errorf("changed addon.c err = %v, want stale generated file", err)
	}
}

func TestCheckManifestFreshRejectsCrateModuleMismatch(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "go-ports", "u")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/other/u","files":["u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "does not match module path") {
		t.Errorf("crate/module mismatch err = %v, want module path mismatch", err)
	}
}

func TestScaffoldDefaultsCrateToModulePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "lib.ts"), []byte("export function twice(n: number) { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "go-ports", "u")
	if err := runScaffold([]string{"--unit", "src/lib.ts", crate}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Crate string `json:"crate"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Crate != "example.com/m/go-ports/u" {
		t.Fatalf("scaffold crate = %q, want module path example.com/m/go-ports/u", m.Crate)
	}
}

func TestCheckManifestFreshRejectsUnitMissingFromFiles(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["other.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "files do not include its unit") {
		t.Errorf("unit-not-in-files err = %v, want files do not include its unit", err)
	}
}

func TestCheckManifestFreshRejectsUnsafeFile(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["../u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "unsafe file path") {
		t.Errorf("unsafe file err = %v, want unsafe file path", err)
	}
}

func TestCheckManifestFreshRejectsUnsafeUnit(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"../u.ts","crate":"example.com/u","files":["u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"../u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "unsafe unit path") {
		t.Errorf("unsafe unit err = %v, want unsafe unit path", err)
	}
}

func TestCheckRecordingFreshRejectsUnsafeUnit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(`{"sha256":"abc","unit":"../u.ts"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordingFresh(dir); err == nil || !strings.Contains(err.Error(), "unit path") || !strings.Contains(err.Error(), "not relative") {
		t.Errorf("unsafe recorded unit err = %v, want unit path not relative", err)
	}
}

func TestScaffoldExplicitCrateBeatsModulePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "lib.ts"), []byte("export function twice(n: number) { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "go-ports", "u")
	if err := runScaffold([]string{"--unit", "src/lib.ts", "--crate", "example.com/custom", crate}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Crate string `json:"crate"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Crate != "example.com/custom" {
		t.Fatalf("explicit crate = %q, want example.com/custom", m.Crate)
	}
}

func TestCheckManifestFreshRejectsDuplicateFile(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts","u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "repeats file") {
		t.Errorf("duplicate file err = %v, want repeats file", err)
	}
}

func TestCheckManifestFreshRejectsDuplicateExport(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":"twice"},{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "repeats export") {
		t.Errorf("duplicate export err = %v, want repeats export", err)
	}
}

func TestCheckManifestFreshRejectsEmptyExportName(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "empty export name") {
		t.Errorf("empty export err = %v, want empty export name", err)
	}
}

func TestCheckManifestFreshRejectsWhitespaceExportName(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":" twice "}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := record.FingerprintOf(manifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := `{"manifest_sha256":"` + sum + `","unit":"u.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkManifestFresh(dir); err == nil || !strings.Contains(err.Error(), "surrounding whitespace") {
		t.Errorf("whitespace export err = %v, want surrounding whitespace", err)
	}
}

func TestCheckElixirBridgeFreshRejectsStale(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.exs"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkElixirBridgeFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file: port.exs") {
		t.Errorf("elixir bridge err = %v", err)
	}
}

func TestCheckScalaBridgeFreshRejectsStale(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Port.scala"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkScalaBridgeFresh(dir); err == nil || !strings.Contains(err.Error(), "stale generated file: Port.scala") {
		t.Errorf("scala bridge err = %v", err)
	}
}

func TestCheckElixirBridgeFreshAcceptsTemplate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.exs"), []byte(bridge.ElixirSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkElixirBridgeFresh(dir); err != nil {
		t.Errorf("fresh elixir bridge rejected: %v", err)
	}
}

func TestCheckScalaBridgeFreshAcceptsTemplate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"twice","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Port.scala"), []byte(bridge.ScalaSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkScalaBridgeFresh(dir); err != nil {
		t.Errorf("fresh scala bridge rejected: %v", err)
	}
}
