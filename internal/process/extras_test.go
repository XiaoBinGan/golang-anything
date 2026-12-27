package process

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDrainTailTrimsToAWholeCharacter(t *testing.T) {
	d := StartDrain(strings.NewReader("ééé"), 5)
	if got := string(d.Finish()); got != "éé" {
		t.Fatalf("tail = %q, want two whole characters", got)
	}
	// The ASCII control: the cap is still measured in bytes when no character
	// boundary is crossed.
	d = StartDrain(strings.NewReader("abcdefg"), 5)
	if got := string(d.Finish()); got != "cdefg" {
		t.Fatalf("ASCII tail = %q, want cdefg", got)
	}
}

func TestLastLineReadsCompleteLinesOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "progress")
	tests := []struct {
		body string
		want string
		ok   bool
	}{
		{"0\n", "0", true},
		{"0\n1", "0", true},
		{"a\nb\n", "b", true},
		{"\n", "", false},
		{"3", "", false},
		{strings.Repeat("0\n", 500) + "42\n", "42", true},
	}
	for _, tt := range tests {
		if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, ok := lastLine(path)
		if got != tt.want || ok != tt.ok {
			t.Fatalf("lastLine(%q) = (%q, %v), want (%q, %v)", tt.body, got, ok, tt.want, tt.ok)
		}
	}
	if _, ok := lastLine(filepath.Join(dir, "missing")); ok {
		t.Fatal("a missing progress file reported a line")
	}
}

func TestRunWholeOutputKeepsExactOutputAndRejectsOversized(t *testing.T) {
	clearTimeoutEnv(t)
	const most = 1 << 20
	out, err := RunWholeOutput(helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(most)), most, 30*time.Second)
	if err != nil {
		t.Fatalf("RunWholeOutput at the limit: %v", err)
	}
	if len(out.Stdout) != most {
		t.Fatalf("stdout length = %d, want %d", len(out.Stdout), most)
	}
	if !out.Success() {
		t.Fatalf("status = %v, want success", out.Status)
	}
	_, err = RunWholeOutput(helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(most+1)), most, 30*time.Second)
	want := "it printed more than 1 MiB, so part of it would not be compared"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("RunWholeOutput over the limit = %v, want it to contain %q", err, want)
	}
	if _, err := RunWholeOutput(helperCommand(t, "quiet"), -1, time.Second); err == nil {
		t.Fatal("a negative whole-output cap was accepted")
	}
}

func TestRunCargoBuildOutputKeepsTheFirstDiagnosticAheadOfTheTail(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunCargoBuildOutput(helperCommand(t, "cargo"))
	if err != nil {
		t.Fatalf("RunCargoBuildOutput: %v", err)
	}
	header := []byte("error[E0382]: moved value\n")
	if !bytes.HasPrefix(out.Stderr, header) {
		t.Fatalf("Cargo stderr does not begin with the diagnostic header: %q", out.Stderr[:min(len(out.Stderr), 80)])
	}
	if len(out.Stderr) > Keep {
		t.Fatalf("Cargo stderr length = %d, want <= %d", len(out.Stderr), Keep)
	}
	// Negative control: the ordinary tail retention drops that same header.
	tail, err := RunOutput(helperCommand(t, "cargo"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if bytes.Contains(tail.Stderr, header) {
		t.Fatal("the ordinary tail unexpectedly kept the early Cargo header")
	}
}

func TestRunOutputWatchedReturnsStuckIndexAndStopsDriver(t *testing.T) {
	clearTimeoutEnv(t)
	progress := filepath.Join(t.TempDir(), "progress")
	started := time.Now()
	got, err := RunOutputWatched(helperCommand(t, "watch-stuck", "PROCESS_HELPER_PROGRESS="+progress), nil, progress, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("RunOutputWatched: %v", err)
	}
	if !got.Stuck || got.StuckIndex != 0 || got.Done != nil {
		t.Fatalf("watched result = %+v, want stuck on case 0", got)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the stuck driver took %s to stop", elapsed)
	}
}

func TestRunOutputWatchedResetsTheCaseClockOnProgress(t *testing.T) {
	clearTimeoutEnv(t)
	progress := filepath.Join(t.TempDir(), "progress")
	got, err := RunOutputWatched(helperCommand(t, "watch-reset", "PROCESS_HELPER_PROGRESS="+progress), nil, progress, 450*time.Millisecond)
	if err != nil {
		t.Fatalf("RunOutputWatched: %v", err)
	}
	if got.Stuck || got.Done == nil {
		t.Fatalf("watched result = %+v, want a completed run", got)
	}
	if string(got.Done.Stdout) != "watched-finished" || !got.Done.Success() {
		t.Fatalf("completed output = %q status=%v", got.Done.Stdout, got.Done.Status)
	}
}

func TestRunStatusReturnsNonzeroAsAnOutcome(t *testing.T) {
	clearTimeoutEnv(t)
	state, err := RunStatus(helperCommand(t, "fail"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunStatus on a non-zero exit: %v", err)
	}
	if state == nil || state.ExitCode() != 3 {
		t.Fatalf("state = %v, want exit code 3", state)
	}
}

func TestRunStatusTimeoutStopsTheCommand(t *testing.T) {
	clearTimeoutEnv(t)
	cmd := helperCommand(t, "block")
	_, err := RunStatus(cmd, 100*time.Millisecond)
	if !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("RunStatus timeout = %v, want ErrCommandTimeout", err)
	}
}

func TestRunStatusWithInputFeedsTheCommand(t *testing.T) {
	clearTimeoutEnv(t)
	state, err := RunStatusWithInput(helperCommand(t, "stdin-check", "PROCESS_HELPER_EXPECT=hello"), []byte("hello"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunStatusWithInput: %v", err)
	}
	if state == nil || !state.Success() {
		t.Fatalf("state = %v, want exit 0", state)
	}
	// Negative control: the helper exits 7 unless it received exactly the input.
	state, err = RunStatusWithInput(helperCommand(t, "stdin-check", "PROCESS_HELPER_EXPECT=hello"), []byte("other"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunStatusWithInput mismatch: %v", err)
	}
	if state == nil || state.ExitCode() != 7 {
		t.Fatalf("state = %v, want exit 7", state)
	}
}

func TestRunStatusWithInputDoesNotWaitForADescendantHoldingStdin(t *testing.T) {
	clearTimeoutEnv(t)
	started := time.Now()
	state, err := RunStatusWithInput(helperCommand(t, "stdin-descendant"), bytes.Repeat([]byte("x"), 1<<20), 5*time.Second)
	if err != nil {
		t.Fatalf("RunStatusWithInput: %v", err)
	}
	if state == nil || !state.Success() {
		t.Fatalf("state = %v, want exit 0", state)
	}
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("RunStatusWithInput waited %s on a descendant holding stdin", elapsed)
	}
}

func TestRunStatusRejectsBadArguments(t *testing.T) {
	if _, err := RunStatus(nil, time.Second); err == nil {
		t.Fatal("RunStatus(nil) succeeded")
	}
	if _, err := RunStatusWithInput(nil, nil, time.Second); err == nil {
		t.Fatal("RunStatusWithInput(nil) succeeded")
	}
	started := helperCommand(t, "quiet")
	if err := started.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = started.Process.Kill()
		_, _ = started.Process.Wait()
	}()
	if _, err := RunStatus(started, time.Second); err == nil {
		t.Fatal("RunStatus accepted an already started command")
	}
}

func TestProgressIndexReadsTheFirstToken(t *testing.T) {
	for _, tc := range []struct {
		line  string
		index int
		ok    bool
	}{
		{"0", 0, true},
		{"7 fnName", 7, true},
		{"12 invalid", 12, true},
		{"", 0, false},
		{"end", 0, false},
		{"-1", 0, false},
	} {
		got, ok := progressIndex(tc.line)
		if got != tc.index || ok != tc.ok {
			t.Errorf("progressIndex(%q) = (%d, %v), want (%d, %v)", tc.line, got, ok, tc.index, tc.ok)
		}
	}
}

func TestRunFileWatchedWritesStdoutToTheFile(t *testing.T) {
	clearTimeoutEnv(t)
	dir := t.TempDir()
	progress := filepath.Join(dir, "progress")
	stdout := filepath.Join(dir, "cases.jsonl")
	got, err := RunFileWatched(helperCommand(t, "watch-stuck", "PROCESS_HELPER_PROGRESS="+progress), stdout, progress, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("RunFileWatched: %v", err)
	}
	if !got.Stuck || got.StuckIndex != 0 {
		t.Fatalf("watched result = %+v, want stuck on case 0", got)
	}
	got, err = RunFileWatched(helperCommand(t, "watch-reset", "PROCESS_HELPER_PROGRESS="+progress), stdout, progress, 450*time.Millisecond)
	if err != nil {
		t.Fatalf("RunFileWatched: %v", err)
	}
	if got.Stuck || got.Done == nil || !got.Done.Success() {
		t.Fatalf("watched result = %+v, want a completed run", got)
	}
	raw, err := os.ReadFile(stdout)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "watched-finished" {
		t.Fatalf("stdout file = %q, want watched-finished", raw)
	}
	if got.Done.Stdout != nil {
		t.Fatalf("file-backed run retained stdout in memory: %q", got.Done.Stdout)
	}
}

func TestCaseTimeoutEnvironmentAndDefault(t *testing.T) {
	t.Setenv(CaseTimeoutEnv, "")
	t.Setenv(UpstreamCaseTimeoutEnv, "")
	if got := CaseTimeout(10 * time.Second); got != 10*time.Second {
		t.Fatalf("default case timeout = %v", got)
	}
	t.Setenv(CaseTimeoutEnv, "0.25")
	if got := CaseTimeout(10 * time.Second); got != 250*time.Millisecond {
		t.Fatalf("port case timeout = %v", got)
	}
	t.Setenv(CaseTimeoutEnv, "")
	t.Setenv(UpstreamCaseTimeoutEnv, "1.5")
	if got := CaseTimeout(10 * time.Second); got != 1500*time.Millisecond {
		t.Fatalf("upstream case timeout = %v", got)
	}
	for _, invalid := range []string{"0", "-1", "NaN", "Infinity", "nope"} {
		t.Setenv(UpstreamCaseTimeoutEnv, invalid)
		if got := CaseTimeout(10 * time.Second); got != 10*time.Second {
			t.Errorf("invalid timeout %q gave %v, want the default", invalid, got)
		}
	}
}

func TestNextWatchPollStartsFastAndBacksOff(t *testing.T) {
	now := time.Now()
	if got := nextWatchPoll(now, watchFastPoll); got != watchFastPoll {
		t.Fatalf("young command poll = %s, want %s", got, watchFastPoll)
	}
	old := now.Add(-watchFastWindow - time.Millisecond)
	if got := nextWatchPoll(old, watchFastPoll); got != watchSlowPoll {
		t.Fatalf("old command poll = %s, want %s", got, watchSlowPoll)
	}
	if got := nextWatchPoll(old, watchSlowPoll); got != watchSlowPoll {
		t.Fatalf("poll grew past backoff cap: %s", got)
	}
}
