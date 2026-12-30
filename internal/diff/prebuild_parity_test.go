package diff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// parityDriver answers every recorded case with `"ok":2` where the recording says `"ok":1` and
// calls port.OnReplay first, so a port can exercise what happens when it edits the run's files.
const parityDriver = `package main

import (
	"os"
	"strings"

	port "example.com/parity"
)

func main() {
	recorded, err := os.ReadFile(os.Args[1])
	if err != nil {
		os.Exit(1)
	}
	port.OnReplay()
	out, err := os.Create(os.Args[2])
	if err != nil {
		os.Exit(1)
	}
	for _, line := range strings.Split(string(recorded), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out.WriteString(strings.Replace(line, "\"ok\":1", "\"ok\":2", 1) + "\n")
	}
	out.Close()
}
`

const parityCase = `{"fn":"count","args":["x"],"ok":1}` + "\n"

// parityCrate writes the smallest crate the driver cache can build: a Go module, the port, the
// generated driver's helper verb named answer.go, and the cases the driver answers.
func parityCrate(t *testing.T, port string) string {
	t.Helper()
	if _, err := exec.LookPath(toolchain.Go()); err != nil {
		t.Skip("go toolchain is not installed")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":               "module example.com/parity\n\ngo 1.24\n",
		"port.go":              port,
		"answer.go":            "package parity\n",
		"cmd/godriver/main.go": parityDriver,
		"cases.jsonl":          parityCase,
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A port package's init runs before the generated driver can create its answer file. The previous
// run's green answers.jsonl must not be read back as this run's verdict.
func TestPortExitingBeforeTheDriverWritesDoesNotReuseThePreviousVerdict(t *testing.T) {
	dir := parityCrate(t, `package parity

import "os"

func OnReplay() {}

func init() { os.Exit(0) }
`)
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	green := `{"fn":"count","args":["x"],"ok":1}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "work", "answers.jsonl"), []byte(green), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(Options{CrateDir: dir})
	if err == nil {
		t.Fatal("a port that exited with status 0 was given the previous green verdict")
	}
	if !strings.Contains(err.Error(), "wrote no result this run") {
		t.Fatalf("error = %v, want the no-result diagnostic", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "work", "answers.jsonl")); !os.IsNotExist(statErr) {
		t.Fatalf("the previous answers.jsonl was left in place: %v", statErr)
	}
}

// A permission written by the port during replay is not permission for its own mismatch: the
// known-diffs snapshot is taken before the port runs.
func TestPermissionWrittenByThePortCannotApproveItsOwnResult(t *testing.T) {
	dir := parityCrate(t, `package parity

import "os"

func OnReplay() {
	_ = os.WriteFile("known-diffs.jsonl", []byte("{\"fn\":\"count\",\"args\":[\"x\"],\"actual\":{\"ok\":2},\"reason\":\"edited during replay\"}\n"), 0o644)
}
`)
	out, err := Run(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "known-diffs.jsonl")); statErr != nil {
		t.Fatalf("the port did not write known-diffs.jsonl: %v", statErr)
	}
	if out.Accepted != 0 || out.Matched != 0 || len(out.Mismatch) != 1 {
		t.Fatalf("the port approved its own mismatch: %+v", out)
	}
	if out.Passed() {
		t.Fatal("a mismatch approved while replay ran was reported as passing")
	}
}

// The driver must read the bytes checked before replay, not the live recording a port can edit.
func TestReplayUsesTheCheckedRecordingWhenThePortEditsAndRestoresIt(t *testing.T) {
	dir := parityCrate(t, `package parity

import (
	"os"
	"strings"
)

func OnReplay() {
	raw, err := os.ReadFile("cases.jsonl")
	if err != nil {
		return
	}
	changed := strings.Replace(string(raw), "\"ok\":1", "\"ok\":2", 1)
	_ = os.WriteFile("cases.jsonl", []byte(changed), 0o644)
	_ = os.WriteFile("cases.jsonl", raw, 0o644)
}
`)
	out, err := Run(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if out.Matched != 0 || len(out.Mismatch) != 1 || out.Mismatch[0].Expected != "1" {
		t.Fatalf("verdict was compared against the live edit: %+v", out)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "cases.jsonl")); err != nil || string(got) != parityCase {
		t.Fatalf("the port's restored recording = %q, %v", got, err)
	}
}

// A recording replaced while diff is running is not the recording the verdict describes. The
// replacement here has the same length as the original, so only its bytes tell.
func TestRecordingChangedWhileDiffRunsIsRejected(t *testing.T) {
	dir := parityCrate(t, `package parity

import (
	"os"
	"strings"
)

func OnReplay() {
	raw, err := os.ReadFile("cases.jsonl")
	if err != nil {
		return
	}
	_ = os.WriteFile("cases.jsonl", []byte(strings.Replace(string(raw), "\"ok\":1", "\"ok\":2", 1)), 0o644)
}
`)
	_, err := Run(Options{CrateDir: dir})
	if err == nil {
		t.Fatal("the changed recording was accepted")
	}
	if !strings.Contains(err.Error(), "cases.jsonl changed while diff was running") {
		t.Fatalf("error = %v", err)
	}
	got, readErr := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	if readErr != nil || !strings.Contains(string(got), `"ok":2`) {
		t.Fatalf("cases.jsonl = %q, %v", got, readErr)
	}
}

// A crate without a recording names the missing step before trying to build or run anything.
func TestRunWithoutCasesSaysRecordFirst(t *testing.T) {
	dir := t.TempDir()
	_, err := Run(Options{CrateDir: dir})
	if err == nil {
		t.Fatal("diff with no cases ran")
	}
	if !strings.Contains(err.Error(), "run `golang-anything record` first") || !strings.Contains(err.Error(), "cases.jsonl") {
		t.Fatalf("error = %v", err)
	}
}

// A build that fails is reported with the compiler's output and leaves no executable behind for
// that source state; fixing the port builds and answers from the new code.
func TestFailedDriverBuildIsReportedAndNotCached(t *testing.T) {
	if _, err := exec.LookPath(toolchain.Go()); err != nil {
		t.Skip("go toolchain is not installed")
	}
	dir := writeCachedDriverCacheFixture(t, "one")
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n\nfunc Answer() string { return !!! }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cachedDriverCommand(dir); err == nil {
		t.Fatal("a port with a syntax error built")
	} else if !strings.Contains(err.Error(), "the port's driver failed") || !strings.Contains(err.Error(), "port.go") {
		t.Fatalf("build error = %v, want the compiler output naming port.go", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "work", "cache"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "godriver-") {
			t.Fatalf("a failed build left a cached driver: %s", entry.Name())
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n\nfunc Answer() string { return \"two\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := answerFromCache(t, dir); got != "two" {
		t.Fatalf("after fixing the port the cached driver answered %q", got)
	}
}
