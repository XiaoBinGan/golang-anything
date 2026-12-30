package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// runAppCaptured invokes runApp with stdout/stderr redirected, without going through main's
// os.Exit path, so non-zero results can be asserted as ordinary errors.
func runAppCaptured(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	runErr := runApp(args)
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errOut, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(out), string(errOut), runErr
}

func TestAppCaptureModeSplitAndFlagValidation(t *testing.T) {
	if err := runApp([]string{"capture"}); err == nil || !strings.Contains(err.Error(), "no --out") {
		t.Errorf("capture without --out = %v, want backend option error", err)
	}
	if err := runApp([]string{"capture", "--command", "echo"}); err == nil ||
		!strings.Contains(err.Error(), "legacy CLI record mode takes one repository root") {
		t.Errorf("capture --command without repo = %v, want explicit legacy mode error", err)
	}
	err := runApp([]string{"capture", "--upstream", "127.0.0.1:9", "--out", "capture-out", "--command", "echo", "repo"})
	if err == nil || !strings.Contains(err.Error(), "cannot be combined with legacy") {
		t.Errorf("capture mode mix = %v, want conflict error", err)
	}
	err = runApp([]string{"capture", "--out", "capture-out", "--listen", "not-a-port"})
	if err == nil || !strings.Contains(err.Error(), "app capture:") {
		t.Errorf("capture invalid listen = %v, want flag parse error", err)
	}
	err = runApp([]string{"capture", "--out", "capture-out", "--upstream", "127.0.0.1:9", "--save-cases", "true"})
	if err == nil || !strings.Contains(err.Error(), "app capture:") {
		t.Errorf("capture bool flag with separate value = %v, want positional/mode error", err)
	}
}

func TestAppCaptureHTTPBackendJSONAndProgress(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "capture-ok")
	}))
	defer upstream.Close()
	addr := strings.TrimPrefix(upstream.URL, "http://")
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()
	outDir := filepath.Join(t.TempDir(), "capture")

	stop := make(chan struct{})
	reqErr := make(chan error, 1)
	go func() { reqErr <- sendCaptureRequest(port, stop) }()
	out, errOut, runErr := runAppCaptured(t,
		"capture", "--upstream", addr, "--out", outDir,
		"--listen", strconv.Itoa(port), "--requests", "1", "--timeout", "5s", "--json")
	close(stop)
	gotReqErr := <-reqErr
	if runErr != nil {
		t.Fatalf("capture failed: %v stderr=%q", runErr, errOut)
	}
	if gotReqErr != nil {
		t.Fatalf("capture request failed: %v", gotReqErr)
	}
	var outcome app.CaptureOutcome
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("capture --json stdout = %q: %v", out, err)
	}
	if outcome.Requests != 1 || outcome.Responses != 1 || outcome.Trace == "" {
		t.Fatalf("unexpected capture outcome: %+v", outcome)
	}
	if !strings.Contains(errOut, "Capturing on http://") {
		t.Fatalf("capture listener stderr = %q", errOut)
	}
	if strings.Contains(errOut, "#1 GET") {
		t.Fatalf("--json should suppress per-exchange progress: %q", errOut)
	}
	if _, err := os.Stat(filepath.Join(outDir, "trace.jsonl")); err != nil {
		t.Fatalf("trace was not written: %v", err)
	}
}

func sendCaptureRequest(port int, stop <-chan struct{}) error {
	deadline := time.Now().Add(3 * time.Second)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		conn, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: capture.test\r\nConnection: close\r\n\r\n"); err != nil {
				return err
			}
			_, err = io.ReadAll(conn)
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("capture listener did not start: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAppCaptureNonJSONOutputAndSkippedExit(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Password", "secret")
		_, _ = io.WriteString(w, "capture-ok")
	}))
	defer upstream.Close()
	addr := strings.TrimPrefix(upstream.URL, "http://")
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()
	outDir := filepath.Join(t.TempDir(), "capture")

	stop := make(chan struct{})
	reqErr := make(chan error, 1)
	go func() { reqErr <- sendCaptureRequest(port, stop) }()
	out, errOut, runErr := runAppCaptured(t,
		"capture", "--upstream", addr, "--out", outDir,
		"--listen", strconv.Itoa(port), "--requests", "1", "--timeout", "5s", "--save-cases")
	close(stop)
	gotReqErr := <-reqErr
	if !errors.Is(runErr, errIncompleteCapture) {
		t.Fatalf("capture error = %v, want errIncompleteCapture", runErr)
	}
	if gotReqErr != nil {
		t.Fatalf("capture request failed: %v", gotReqErr)
	}
	if !strings.Contains(out, "#1 GET 200 (") || !strings.Contains(out, ", sensitive)\n") {
		t.Fatalf("capture progress stdout = %q", out)
	}
	if !strings.Contains(out, "1/1 responses, 0 saved, 1 skipped, 0 upstream errors\n") {
		t.Fatalf("capture summary stdout = %q", out)
	}
	if !strings.Contains(errOut, "Capturing on http://") || !strings.Contains(errOut, "Saving plaintext cases.") {
		t.Fatalf("capture stderr = %q", errOut)
	}
}

func TestAppCaptureLegacyRecordCompatibility(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix true binary")
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("true binary not found: %v", err)
	}
	repo := t.TempDir()
	out, errOut, runErr := runAppCaptured(t,
		"capture", repo, "--command", trueBin, "--runs", "1", "--timeout", "5s", "--json")
	if runErr != nil {
		t.Fatalf("legacy capture failed: %v stderr=%q", runErr, errOut)
	}
	var outcome app.Outcome
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("legacy capture --json stdout = %q: %v", out, err)
	}
	if outcome.Cases == 0 || outcome.Dir == "" {
		t.Fatalf("unexpected legacy record outcome: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(repo, app.Dir, "cases.json")); err != nil {
		t.Fatalf("legacy record did not write cases.json: %v", err)
	}
}

func TestAppInspectSelectsCaptureOrCLIRecording(t *testing.T) {
	traceRoot := t.TempDir()
	trace := `{"index":1,"method":"GET","status":200,"request_bytes":0,"response_bytes":10,"elapsed_ms":5,"result":"metadata"}` + "\n"
	if err := os.WriteFile(filepath.Join(traceRoot, "trace.jsonl"), []byte(trace), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runAppCaptured(t, "inspect", traceRoot, "--json", "--method", "GET", "--status", "200")
	if err != nil {
		t.Fatalf("capture inspect failed: %v", err)
	}
	var report app.CaptureReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("capture inspect JSON = %q: %v", out, err)
	}
	if report.Total != 1 || report.Selected != 1 || len(report.Rows) != 1 {
		t.Fatalf("unexpected capture report: %+v", report)
	}
	if err := runApp([]string{"inspect", "--name", "x", traceRoot}); err == nil ||
		!strings.Contains(err.Error(), "cannot be used with a capture trace.jsonl root") {
		t.Errorf("capture inspect accepted --name: %v", err)
	}

	cliRoot := t.TempDir()
	dir := filepath.Join(cliRoot, app.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.json"),
		[]byte(`[{"name":"help","argv":["--help"],"exit":0},{"name":"bad","argv":["x"],"exit":2}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err = runAppCaptured(t, "inspect", "--json", cliRoot, "--name", "help")
	if err != nil {
		t.Fatalf("CLI inspect failed: %v", err)
	}
	var cases []app.Case
	if err := json.Unmarshal([]byte(out), &cases); err != nil {
		t.Fatalf("CLI inspect JSON = %q: %v", out, err)
	}
	if len(cases) != 1 || cases[0].Name != "help" {
		t.Fatalf("unexpected CLI inspect cases: %+v", cases)
	}
	if err := runApp([]string{"inspect", "--method", "GET", cliRoot}); err == nil ||
		!strings.Contains(err.Error(), "applies only to a capture root") {
		t.Errorf("CLI inspect accepted capture flag: %v", err)
	}
}

func TestAppInspectHumanOutputAndShowCaseContracts(t *testing.T) {
	traceRoot := t.TempDir()
	trace := `{"index":1,"method":"GET","status":200,"request_bytes":2,"response_bytes":3,"elapsed_ms":5,"result":"metadata"}` + "\n" +
		`{"index":2,"method":"POST","status":500,"request_bytes":4,"response_bytes":6,"elapsed_ms":10,"result":"metadata"}` + "\n"
	if err := os.WriteFile(filepath.Join(traceRoot, "trace.jsonl"), []byte(trace), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runAppCaptured(t, "inspect", traceRoot, "--method", "GET")
	if err != nil {
		t.Fatalf("human inspect failed: %v", err)
	}
	want := "1/2 exchanges selected, 1 shown\n" +
		"HTTP 200  1\n" +
		"metadata  1\n" +
		"Slowest  5 ms\n" +
		"#1 GET 200   5 ms   2 / 3 bytes   metadata\n"
	if out != want {
		t.Fatalf("human inspect output =\n%q\nwant\n%q", out, want)
	}

	for _, flag := range []string{"--method=GET", "--status=200", "--min-ms=0", "--limit=5"} {
		err := runApp([]string{"inspect", traceRoot, "--show-case", "1", flag})
		if err == nil || !strings.Contains(err.Error(), "--show-case cannot be combined with") {
			t.Errorf("inspect with --show-case and %s = %v, want conflict", flag, err)
		}
	}
	if err := runApp([]string{"inspect", traceRoot, "--show-case", "0"}); err == nil ||
		!strings.Contains(err.Error(), "no matching saved exchange") {
		t.Errorf("inspect --show-case 0 = %v, want no matching saved exchange", err)
	}
	if err := runApp([]string{"inspect", traceRoot, "--method", ""}); err == nil ||
		!strings.Contains(err.Error(), "unknown method category") {
		t.Errorf("inspect --method empty = %v, want unknown method category", err)
	}
}

func TestAppShadowReplayBackendJSONAndExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell adapter")
	}
	dir := t.TempDir()
	writeAdapter := func(name, output string) string {
		path := filepath.Join(dir, name)
		script := "#!/bin/sh\nIFS= read -r input\n" +
			"printf '%s\\n' '{\"check\":\"normalize\",\"value\":\"x\"}'\n" +
			"printf '%s\\n' '{\"call\":\"model\",\"request\":\"x\"}'\n" +
			"IFS= read -r reply\n" +
			"printf '%s\\n' '{\"output\":\"" + output + "\"}'\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	trace := `{"input":"x","events":[{"check":"normalize","value":"x"},{"call":"model","request":"x","reply":"y"}],"output":"y"}` + "\n"
	tracePath := filepath.Join(dir, "trace.jsonl")
	if err := os.WriteFile(tracePath, []byte(trace), 0o600); err != nil {
		t.Fatal(err)
	}

	okBuild := writeAdapter("ok.sh", "y")
	out, _, err := runAppCaptured(t, "shadow-replay", "--build", okBuild, "--inputs", tracePath, "--expected", "1", "--timeout", "5")
	if err != nil {
		t.Fatalf("shadow-replay ok failed: %v", err)
	}
	var report app.ReplayReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("shadow-replay JSON = %q: %v", out, err)
	}
	if report.Cases != 1 || report.Matched != 1 || report.RepliesSent != 1 || len(report.Failures) != 0 {
		t.Fatalf("unexpected shadow-replay report: %+v", report)
	}

	badBuild := writeAdapter("bad.sh", "z")
	out, _, err = runAppCaptured(t, "shadow-replay", "--build", badBuild, "--inputs", tracePath, "--timeout", "5")
	if err == nil || !strings.Contains(err.Error(), "case(s) differ") {
		t.Fatalf("shadow-replay mismatch error = %v, want non-zero status", err)
	}
	report = app.ReplayReport{}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("shadow-replay failure JSON = %q: %v", out, err)
	}
	if report.Cases != 1 || report.Matched != 0 || len(report.Failures) != 1 {
		t.Fatalf("unexpected shadow-replay failure report: %+v", report)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"shadow-replay"}, "missing --build command"},
		{[]string{"shadow-replay", "--build", okBuild, "--json"}, "invalid shadow-replay flags"},
		{[]string{"shadow-replay", "--build", okBuild, "extra"}, "unexpected positional arguments"},
	} {
		if err := runApp(tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("shadow-replay %v error = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func writeRetryEvidence(t *testing.T, path string, tamper bool) {
	t.Helper()
	cases, err := app.ClientCaseList(app.ClientSuiteRetry)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]any, len(cases))
	for i, c := range cases {
		expect, ok := c.Expect.(map[string]any)
		if !ok {
			t.Fatalf("case %d expect is %T, want object", i+1, c.Expect)
		}
		observed := make(map[string]any, len(expect))
		for k, v := range expect {
			observed[k] = v
		}
		if tamper && i == 0 {
			observed = nil
		}
		rows[i] = map[string]any{"case": i + 1, "input": c.Input, "observed": observed}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAppClientCheckWiringAndExitStatus(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original.json")
	candidate := filepath.Join(dir, "candidate.json")
	badCandidate := filepath.Join(dir, "candidate-bad.json")
	writeRetryEvidence(t, original, false)
	writeRetryEvidence(t, candidate, false)
	writeRetryEvidence(t, badCandidate, true)

	out, _, err := runAppCaptured(t, "client-check", "retry")
	if err != nil {
		t.Fatalf("client-check plan failed: %v", err)
	}
	var plan []map[string]any
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan) != 4 {
		t.Fatalf("client-check plan = %q err=%v, want 4 rows", out, err)
	}

	out, _, err = runAppCaptured(t, "client-check", "retry", "--original", original, "--candidate", candidate)
	if err != nil {
		t.Fatalf("client-check matching evidence failed: %v", err)
	}
	var result app.ClientCheckResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Passed || result.Cases != 4 {
		t.Fatalf("client-check result = %q err=%v, want passed report", out, err)
	}

	out, _, err = runAppCaptured(t, "client-check", "--original", original, "--candidate", badCandidate, "--suite", "retry")
	if err == nil || !strings.Contains(err.Error(), "evidence differs") {
		t.Fatalf("client-check bad candidate error = %v, want non-zero status", err)
	}
	result = app.ClientCheckResult{}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("client-check failed stdout = %q: %v", out, err)
	}
	if result.Passed || len(result.CandidateFailed) != 1 || result.CandidateFailed[0] != 1 {
		t.Fatalf("unexpected client-check failure report: %+v", result)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"client-check", "retry", "--local"}, "takes no suite argument"},
		{[]string{"client-check", "--local", "--original", original}, "cannot be used with --local"},
		{[]string{"client-check", "--bogus", "retry"}, "app client-check:"},
		{[]string{"client-check", "unknown-suite"}, "unknown client-check suite"},
	} {
		if err := runApp(tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("client-check %v error = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestAppClientCheckLocalTransport(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		t.Skipf("unsupported client transport host %s", runtime.GOOS)
	}
	out, _, err := runAppCaptured(t, "client-check", "--local")
	if err != nil {
		t.Fatalf("client-check --local failed: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 3 {
		t.Fatalf("client-check --local = %q err=%v, want 3 rows", out, err)
	}
}

func TestAppReplaySelectsACaseByName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix true binary")
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("true binary not found: %v", err)
	}
	repo := t.TempDir()
	if _, err := app.Record(app.Options{Repo: repo, Command: trueBin}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runAppCaptured(t, "replay", "--command", trueBin, "--case=no arguments", "--json", repo)
	if err != nil {
		t.Fatalf("app replay --case: %v", err)
	}
	var outcome app.Outcome
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("replay --json output %q: %v", out, err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(repo, app.Dir, app.ReportFile)); err != nil {
		t.Fatalf("replay report was not written: %v", err)
	}
	if _, _, err := runAppCaptured(t, "replay", "--command", trueBin, "--case", "missing", repo); err == nil ||
		!strings.Contains(err.Error(), "no case named missing") {
		t.Fatalf("unknown CLI case = %v", err)
	}
}
