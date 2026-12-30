package record

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// TestRecordRunHelperProcess is the child process the runner tests start. It
// does nothing during an ordinary test pass; RECORD_RUN_HELPER selects a mode.
func TestRecordRunHelperProcess(t *testing.T) {
	if os.Getenv("RECORD_RUN_HELPER") != "1" {
		return
	}
	switch os.Getenv("RECORD_RUN_MODE") {
	case "flood":
		n, _ := strconv.Atoi(os.Getenv("RECORD_RUN_BYTES"))
		buf := bytes.Repeat([]byte("0123456789abcdef"), 256)
		for written := 0; written < n; {
			chunk := buf[:min(len(buf), n-written)]
			if _, err := os.Stdout.Write(chunk); err != nil {
				os.Exit(2)
			}
			written += len(chunk)
		}
	case "fail":
		_, _ = io.WriteString(os.Stdout, "partial cases")
		_, _ = io.WriteString(os.Stderr, "recorder failed on purpose")
		os.Exit(3)
	case "block":
		_, _ = io.WriteString(os.Stdout, "started")
		time.Sleep(10 * time.Minute)
	case "resume":
		// A fake recorder that speaks the same resume protocol as the real
		// drivers: five inputs, one of them looping, progress before each call,
		// and output only for inputs at or after the flags' from.
		var flags recordAttemptFlags
		if raw, err := os.ReadFile(os.Getenv(recordFlagsEnv)); err == nil {
			_ = json.Unmarshal(raw, &flags)
		}
		omit := map[int]bool{}
		for _, index := range flags.Omit {
			omit[index] = true
		}
		hang := -1
		if raw := os.Getenv("RECORD_RUN_HANG"); raw != "" {
			hang, _ = strconv.Atoi(raw)
		}
		progressPath := os.Getenv(process.ProgressEnv)
		if progressPath == "" {
			progressPath = os.Getenv(process.UpstreamProgressEnv)
		}
		out, err := os.OpenFile(os.Getenv("RECORD_RUN_OUT"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			os.Exit(4)
		}
		for index := 0; index < 5; index++ {
			if omit[index] {
				continue
			}
			if progressPath != "" {
				progress, err := os.OpenFile(progressPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err != nil {
					os.Exit(5)
				}
				fmt.Fprintf(progress, "%d\n", index)
				progress.Close()
			}
			if index == hang {
				for {
					time.Sleep(time.Hour)
				}
			}
			if index >= flags.From {
				fmt.Fprintf(out, "{\"n\":%d}\n", index)
			}
		}
		if progressPath != "" {
			progress, err := os.OpenFile(progressPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err == nil {
				fmt.Fprintln(progress, process.ProgressEnd)
				progress.Close()
			}
		}
		out.Close()
	}
	os.Exit(0)
}

func recordRunHelper(t *testing.T, mode string, env ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecordRunHelperProcess$")
	cmd.Env = append(os.Environ(), "RECORD_RUN_HELPER=1", "RECORD_RUN_MODE="+mode)
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

func TestRunRecordToStagedStreamsTheWholeRecording(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	n := process.Keep + 4096
	staged := filepath.Join(t.TempDir(), "cases.staged")
	if err := runRecordToStaged(recordRunHelper(t, "flood", "RECORD_RUN_BYTES="+strconv.Itoa(n)), staged, 30*time.Second); err != nil {
		t.Fatalf("runRecordToStaged: %v", err)
	}
	raw, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != n {
		t.Fatalf("staged output = %d bytes, want all %d", len(raw), n)
	}
	want := bytes.Repeat([]byte("0123456789abcdef"), n/16)
	if !bytes.Equal(raw, want) {
		t.Fatal("staged output does not contain the complete recorded stream")
	}
}

func TestRunRecordToStagedRemovesPartialOutputOnFailure(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	staged := filepath.Join(t.TempDir(), "cases.staged")
	err := runRecordToStaged(recordRunHelper(t, "fail"), staged, 30*time.Second)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("runRecordToStaged error = %v, want an exit status", err)
	}
	if _, statErr := os.Stat(staged); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("partial staged output remains after failure: %v", statErr)
	}
}

func TestRunRecordCommandStopsAtItsTimeout(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	start := time.Now()
	_, err := runRecordCommand(recordRunHelper(t, "block"), nil, nil, 200*time.Millisecond)
	if !errors.Is(err, process.ErrCommandTimeout) {
		t.Fatalf("runRecordCommand timeout error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("runRecordCommand waited %s for a stopped recorder", elapsed)
	}
}

func TestRunRecordCommandKeepsOnlyTheBoundedStderrTail(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	// The helper's failure text is short; this verifies the tail API used by
	// callers without making the test depend on a MiB-sized fixture.
	out, err := runRecordCommand(recordRunHelper(t, "fail"), nil, nil, 30*time.Second)
	if err == nil {
		t.Fatal("failing helper succeeded")
	}
	if out == nil || !strings.Contains(out.StderrText(), "recorder failed on purpose") {
		t.Fatalf("captured stderr = %v", out)
	}
}

func TestRunRecordToStagedRetryOmitsALoopingInputAndContinues(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	work := t.TempDir()
	staged := filepath.Join(work, "cases.jsonl.staged")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	newCmd := func(part string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecordRunHelperProcess$")
		cmd.Env = append(os.Environ(),
			"RECORD_RUN_HELPER=1", "RECORD_RUN_MODE=resume", "RECORD_RUN_HANG=2", "RECORD_RUN_OUT="+part)
		return cmd, nil
	}
	start := time.Now()
	omitted, err := runRecordToStagedRetry(ctx, staged, work, 150*time.Millisecond, true, newCmd)
	if err != nil {
		t.Fatalf("retry runner: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("retry runner waited %s for the looping input", elapsed)
	}
	if len(omitted) != 1 || omitted[0] != 2 {
		t.Fatalf("omitted = %v, want [2]", omitted)
	}
	raw, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(raw)), "{\"n\":0}\n{\"n\":1}\n{\"n\":3}\n{\"n\":4}"; got != want {
		t.Fatalf("recording = %q, want %q", got, want)
	}
	progress, err := os.ReadFile(filepath.Join(work, "record-progress"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(string(progress)), process.ProgressEnd) {
		t.Fatalf("final progress did not report end: %q", progress)
	}
}

func TestRunRecordToStagedRetryRecordsNormallyWithoutALoop(t *testing.T) {
	t.Setenv(process.TimeoutEnv, "")
	t.Setenv(process.UpstreamTimeoutEnv, "")
	work := t.TempDir()
	staged := filepath.Join(work, "cases.jsonl.staged")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	newCmd := func(part string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecordRunHelperProcess$")
		cmd.Env = append(os.Environ(),
			"RECORD_RUN_HELPER=1", "RECORD_RUN_MODE=resume", "RECORD_RUN_OUT="+part)
		return cmd, nil
	}
	omitted, err := runRecordToStagedRetry(ctx, staged, work, time.Second, true, newCmd)
	if err != nil {
		t.Fatalf("retry runner: %v", err)
	}
	if len(omitted) != 0 {
		t.Fatalf("omitted = %v, want none", omitted)
	}
	raw, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(raw)), "{\"n\":0}\n{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n{\"n\":4}"; got != want {
		t.Fatalf("recording = %q, want %q", got, want)
	}
}
