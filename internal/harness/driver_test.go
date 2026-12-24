package harness

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestResultKeyIsFreshLowercaseHex(t *testing.T) {
	first := ResultKey()
	second := ResultKey()
	for _, key := range []string{first, second} {
		if len(key) != 32 {
			t.Fatalf("ResultKey length = %d (%q), want 32", len(key), key)
		}
		for _, r := range key {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				t.Fatalf("ResultKey = %q, want lowercase hex", key)
			}
		}
	}
	if first == second {
		t.Fatalf("two ResultKey calls returned the same key %q", first)
	}
}

func sealForTest(key, report string) string {
	digest := sha256.Sum256([]byte(key + report + key))
	return hex.EncodeToString(digest[:]) + "\n" + report
}

func TestSealedReportAcceptsOnlyItsKey(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef"
	report := `{"functions":{"f":{"ns":1.5}}}`
	text := sealForTest(key, report)
	got, ok := SealedReport(text, key)
	if !ok || got != report {
		t.Fatalf("SealedReport = %q, %v, want the report", got, ok)
	}
	if _, ok := SealedReport(text, "another-key"); ok {
		t.Fatal("report sealed under one key was accepted under another")
	}
	if _, ok := SealedReport(strings.Replace(text, "1.5", "1.6", 1), key); ok {
		t.Fatal("altered report was accepted")
	}
	if _, ok := SealedReport(report, key); ok {
		t.Fatal("unsealed report was accepted")
	}
	if _, ok := SealedReport("", key); ok {
		t.Fatal("empty text was accepted")
	}
	// The report may itself contain newlines; only the first one separates it.
	multi := `{"a":1}` + "\n" + `{"b":2}`
	if got, ok := SealedReport(sealForTest(key, multi), key); !ok || got != multi {
		t.Fatalf("multi-line report = %q, %v", got, ok)
	}
}

func TestDriverInputSetsByteSizeAndKeepsText(t *testing.T) {
	text := "{\"fn\":\"f\",\"args\":[\"<é>\"]}\n"
	settings := map[string]any{"result_key": "k", "note": "<é>", "config": map[string]any{"min_ms": 5}}
	input, err := DriverInput(settings, text)
	if err != nil {
		t.Fatal(err)
	}
	if settings["size"] != len(text) {
		t.Fatalf("settings size = %v, want %d", settings["size"], len(text))
	}
	head, tail, ok := strings.Cut(string(input), "\n")
	if !ok || tail != text {
		t.Fatalf("driver input tail = %q, want the cases text", tail)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(head), &decoded); err != nil {
		t.Fatalf("settings are not JSON: %v (%q)", err, head)
	}
	if decoded["size"] != float64(len(text)) || decoded["result_key"] != "k" {
		t.Fatalf("decoded settings = %v", decoded)
	}
	if strings.Contains(head, `\u003c`) || !strings.Contains(head, "<é>") {
		t.Fatalf("settings JSON = %q, want serde-style unescaped UTF-8 and <", head)
	}
	if _, err := DriverInput(nil, text); err == nil {
		t.Fatal("DriverInput accepted nil settings")
	}
}

func TestClearBenchTimingsRemovesOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "bench.json")
	if err := os.WriteFile(out, []byte("old timings"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ClearBenchTimings(out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("timings still present: %v", err)
	}
	if err := ClearBenchTimings(out); err != nil {
		t.Fatalf("missing timing file: %v", err)
	}
	blocked := filepath.Join(dir, "not-a-file")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "child"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := ClearBenchTimings(blocked)
	if err == nil || !strings.Contains(err.Error(), "cannot remove the timings of an earlier run") {
		t.Fatalf("ClearBenchTimings on a full folder = %v", err)
	}
}

// TestDriverHelperProcess is the child process RunBenchDriver tests start. It
// behaves according to GO_DRIVER_HELPER and never asserts.
func TestDriverHelperProcess(t *testing.T) {
	mode := os.Getenv("GO_DRIVER_HELPER")
	if mode == "" {
		return
	}
	out := os.Getenv("GO_DRIVER_OUT")
	key := os.Getenv("GO_DRIVER_KEY")
	input, err := os.ReadFile("/dev/stdin")
	if err != nil {
		// Windows and sandboxes without /dev/stdin still have os.Stdin.
		var buf bytes.Buffer
		if _, copyErr := buf.ReadFrom(os.Stdin); copyErr != nil {
			os.Exit(10)
		}
		input = buf.Bytes()
	}
	switch mode {
	case "ok":
		wd, _ := os.Getwd()
		reportBytes, _ := json.Marshal(map[string]any{"input": string(input), "cwd": wd})
		report := string(reportBytes)
		if err := os.WriteFile(out, []byte(sealForTest(key, report)), 0o644); err != nil {
			os.Exit(11)
		}
		os.Exit(0)
	case "badseal":
		_ = os.WriteFile(out, []byte("deadbeef\n{\"stale\":true}"), 0o644)
		os.Exit(0)
	case "nowrite":
		os.Exit(0)
	case "fail":
		for i := 1; i <= 30; i++ {
			os.Stderr.WriteString("stderr line " + strconv.Itoa(i) + "\n")
		}
		os.Exit(3)
	case "floodfail":
		// More stderr than the capture retains: the failure message must keep
		// the last MiB, and in particular the final lines, not everything.
		_, _ = os.Stderr.WriteString("first line\n")
		line := strings.Repeat("x", 1024) + "\n"
		for i := 0; i < 1500; i++ {
			if _, err := os.Stderr.WriteString(line); err != nil {
				os.Exit(13)
			}
		}
		_, _ = os.Stderr.WriteString("last line\n")
		os.Exit(3)
	}
	os.Exit(12)
}

func helperCmd(t *testing.T, mode, key, out string, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDriverHelperProcess$")
	cmd.Env = append(os.Environ(),
		"GO_DRIVER_HELPER="+mode,
		"GO_DRIVER_KEY="+key,
		"GO_DRIVER_OUT="+out,
	)
	cmd.Dir = dir
	return cmd
}

func TestRunBenchDriverReturnsSealedReportAndUsesScratchCwd(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "bench.json")
	key := ResultKey()
	input := []byte("{\"result_key\":\"k\"}\ncases")
	report, err := RunBenchDriver(helperCmd(t, "ok", key, out, ""), "bench", input, key, out)
	if err != nil {
		t.Fatalf("RunBenchDriver: %v", err)
	}
	var decoded struct {
		Input string `json:"input"`
		Cwd   string `json:"cwd"`
	}
	if err := json.Unmarshal([]byte(report), &decoded); err != nil {
		t.Fatalf("report is not JSON: %v (%q)", err, report)
	}
	if decoded.Input != string(input) {
		t.Fatalf("driver read input %q, want %q", decoded.Input, input)
	}
	if decoded.Cwd == "" || decoded.Cwd == dir {
		t.Fatalf("driver cwd = %q, want a temporary directory", decoded.Cwd)
	}
	if _, err := os.Stat(decoded.Cwd); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch directory was not removed: %v", err)
	}
}

func TestRunBenchDriverKeepsCallerDirectory(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "bench.json")
	key := ResultKey()
	work := t.TempDir()
	cmd := helperCmd(t, "ok", key, out, work)
	report, err := RunBenchDriver(cmd, "bench", []byte("input"), key, out)
	if err != nil {
		t.Fatalf("RunBenchDriver: %v", err)
	}
	var decoded struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal([]byte(report), &decoded); err != nil {
		t.Fatal(err)
	}
	wantCwd, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	gotCwd, err := filepath.EvalSymlinks(decoded.Cwd)
	if err != nil {
		t.Fatalf("driver cwd %q: %v", decoded.Cwd, err)
	}
	if gotCwd != wantCwd {
		t.Fatalf("driver cwd = %q, want the caller's %q", gotCwd, wantCwd)
	}
	if _, err := os.Stat(work); err != nil {
		t.Fatalf("caller directory was removed: %v", err)
	}
}

func TestRunBenchDriverRefusesUnsealedOrMissingReport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "bench.json")
	if err := os.WriteFile(out, []byte(sealForTest("old-key", `{"stale":true}`)), 0o644); err != nil {
		t.Fatal(err)
	}
	key := ResultKey()
	_, err := RunBenchDriver(helperCmd(t, "badseal", key, out, ""), "bench", nil, key, out)
	if err == nil || !strings.Contains(err.Error(), "are not the ones its driver wrote") || !strings.Contains(err.Error(), workDir) {
		t.Fatalf("unsealed report error = %v", err)
	}

	missing := filepath.Join(dir, "missing.json")
	_, err = RunBenchDriver(helperCmd(t, "nowrite", key, missing, ""), "bench", nil, key, missing)
	if err == nil || !strings.Contains(err.Error(), "wrote no timings to") {
		t.Fatalf("missing report error = %v", err)
	}
}

func TestRunBenchDriverKeepsLastTwentyFiveStderrLines(t *testing.T) {
	out := filepath.Join(t.TempDir(), "bench.json")
	key := ResultKey()
	_, err := RunBenchDriver(helperCmd(t, "fail", key, out, ""), "bench", nil, key, out)
	if err == nil {
		t.Fatal("failing driver succeeded")
	}
	text := err.Error()
	if !strings.Contains(text, "bench failed (exit status 3):") {
		t.Fatalf("error = %q", text)
	}
	if strings.Contains(text, "stderr line 5\n") || !strings.Contains(text, "stderr line 6\n") || !strings.Contains(text, "stderr line 30") {
		t.Fatalf("error does not keep exactly the last 25 lines:\n%s", text)
	}
	if strings.Count(text, "stderr line ") != 25 {
		t.Fatalf("error kept %d stderr lines, want 25:\n%s", strings.Count(text, "stderr line "), text)
	}
}

func TestRunBenchDriverBoundsFloodedStderr(t *testing.T) {
	out := filepath.Join(t.TempDir(), "bench.json")
	key := ResultKey()
	_, err := RunBenchDriver(helperCmd(t, "floodfail", key, out, ""), "bench", nil, key, out)
	if err == nil {
		t.Fatal("failing driver succeeded")
	}
	text := err.Error()
	if !strings.Contains(text, "bench failed (exit status 3):") {
		t.Fatalf("error does not name the exit status: %.200q", text)
	}
	last := lastStderrLines(text[len("bench failed (exit status 3):\n"):], 25)
	if len(last) != 25 || last[len(last)-1] != "last line" {
		t.Fatalf("error does not end with the driver's last lines: %q", last)
	}
	if strings.Contains(text, "first line") {
		t.Fatal("error kept the beginning of a stream larger than the retention cap")
	}
	// Last MiB of stderr plus the short failure prefix, not the 1.5 MiB printed.
	if len(text) > (1<<20)+(1<<10) {
		t.Fatalf("failure message is %d bytes, want about one MiB", len(text))
	}
}
