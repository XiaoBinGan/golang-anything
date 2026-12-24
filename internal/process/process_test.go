package process

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess is the child program capture tests run. It is a no-op
// during an ordinary test pass; the PROCESS_CAPTURE_HELPER marker selects a
// mode when the test binary re-runs itself with -test.run=^TestHelperProcess$.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("PROCESS_CAPTURE_HELPER") != "1" {
		return
	}
	switch mode := os.Getenv("PROCESS_HELPER_MODE"); mode {
	case "echo":
		_, _ = io.WriteString(os.Stdout, "out:"+os.Getenv("PROCESS_HELPER_TEXT"))
		_, _ = io.WriteString(os.Stderr, "err:"+os.Getenv("PROCESS_HELPER_TEXT"))
	case "fail":
		_, _ = io.WriteString(os.Stdout, "partial")
		_, _ = io.WriteString(os.Stderr, "boom")
		os.Exit(3)
	case "quiet":
	case "stdin":
		raw, _ := io.ReadAll(os.Stdin)
		_, _ = io.WriteString(os.Stdout, "got:"+string(raw))
	case "binary":
		_, _ = os.Stdout.Write([]byte{0xff, 'a', 0xfe, 'b'})
		_, _ = os.Stderr.Write([]byte{0x80})
	case "flood":
		n, _ := strconv.Atoi(os.Getenv("PROCESS_HELPER_BYTES"))
		writePattern(os.Stdout, n)
		writePattern(os.Stderr, n/2)
	case "block":
		_, _ = io.WriteString(os.Stdout, "started")
		time.Sleep(10 * time.Minute)
	case "descendant":
		// The parent exits at once; its child inherits the output pipes and
		// holds their write ends open, which is the case capture's bounded
		// grace and process-group kill exist for.
		_, _ = io.WriteString(os.Stdout, "parent-done")
		child := exec.Command("sleep", "10")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			_, _ = io.WriteString(os.Stderr, err.Error())
			os.Exit(2)
		}
	case "watch-stuck":
		progress := os.Getenv("PROCESS_HELPER_PROGRESS")
		_ = os.WriteFile(progress, []byte("0\n"), 0o644)
		time.Sleep(10 * time.Minute)
	case "watch-reset":
		progress := os.Getenv("PROCESS_HELPER_PROGRESS")
		_ = os.WriteFile(progress, []byte("0\n"), 0o644)
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(progress, []byte("0\n1\n"), 0o644)
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(progress, []byte("0\n1\nend\n"), 0o644)
		_, _ = io.WriteString(os.Stdout, "watched-finished")
	case "cargo":
		_, _ = io.WriteString(os.Stderr, "error[E0382]: moved value\n")
		writePattern(os.Stderr, 2<<20)
	case "stdin-check":
		raw, _ := io.ReadAll(os.Stdin)
		if string(raw) != os.Getenv("PROCESS_HELPER_EXPECT") {
			os.Exit(7)
		}
	case "stdin-descendant":
		// The parent exits without reading stdin; its child inherits the read
		// end, so a writer of a large input is still blocked after the wait.
		child := exec.Command("sleep", "10")
		child.Stdin = os.Stdin
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			_, _ = io.WriteString(os.Stderr, err.Error())
			os.Exit(2)
		}
	default:
		_, _ = io.WriteString(os.Stderr, "unknown helper mode "+mode)
		os.Exit(2)
	}
	os.Exit(0)
}

func writePattern(w io.Writer, n int) {
	buf := make([]byte, 4096)
	for written := 0; written < n; {
		m := n - written
		if m > len(buf) {
			m = len(buf)
		}
		for i := 0; i < m; i++ {
			buf[i] = byte('a' + (written+i)%26)
		}
		if _, err := w.Write(buf[:m]); err != nil {
			os.Exit(2)
		}
		written += m
	}
}

func helperCommand(t *testing.T, mode string, extraEnv ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(),
		"PROCESS_CAPTURE_HELPER=1",
		"PROCESS_HELPER_MODE="+mode,
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	return cmd
}

func expectedTail(n, keep int) []byte {
	if keep > n {
		keep = n
	}
	if keep < 0 {
		keep = 0
	}
	out := make([]byte, keep)
	start := n - keep
	for i := range out {
		out[i] = byte('a' + (start+i)%26)
	}
	return out
}

func clearTimeoutEnv(t *testing.T) {
	t.Helper()
	t.Setenv(TimeoutEnv, "")
	t.Setenv(UpstreamTimeoutEnv, "")
}

func TestRunOutputCapturesStreamsTogether(t *testing.T) {
	clearTimeoutEnv(t)
	cmd := helperCommand(t, "echo", "PROCESS_HELPER_TEXT=hello world")
	out, err := RunOutput(cmd, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if !out.Success() {
		t.Fatalf("Success = false, status = %v", out.Status)
	}
	if got := string(out.Stdout); got != "out:hello world" {
		t.Fatalf("stdout = %q", got)
	}
	if got := string(out.Stderr); got != "err:hello world" {
		t.Fatalf("stderr = %q", got)
	}
	if out.StdoutText() != "out:hello world" || out.StderrText() != "err:hello world" {
		t.Fatal("text accessors disagree with the captured bytes")
	}
}

func TestRunOutputKeepsNonZeroExitAsOutcome(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutput(helperCommand(t, "fail"), 30*time.Second)
	if err != nil {
		t.Fatalf("non-zero exit returned an error: %v", err)
	}
	if out.Success() {
		t.Fatal("Success = true for exit status 3")
	}
	if out.Status == nil || out.Status.ExitCode() != 3 {
		t.Fatalf("status = %v, want exit code 3", out.Status)
	}
	if string(out.Stdout) != "partial" || string(out.Stderr) != "boom" {
		t.Fatalf("stdout=%q stderr=%q", out.Stdout, out.Stderr)
	}
}

func TestRunOutputQuietCommandHasEmptyStreams(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutput(helperCommand(t, "quiet"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if !out.Success() {
		t.Fatal("quiet helper failed")
	}
	if len(out.Stdout) != 0 || len(out.Stderr) != 0 {
		t.Fatalf("stdout=%q stderr=%q, want both empty", out.Stdout, out.Stderr)
	}
}

func TestRunOutputFeedsInputAndClosesStdin(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutputWithInput(helperCommand(t, "stdin"), []byte("payload"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputWithInput: %v", err)
	}
	if got := string(out.Stdout); got != "got:payload" {
		t.Fatalf("stdout = %q, want %q", got, "got:payload")
	}

	// More input than a pipe holds proves the writer runs concurrently with
	// the reader instead of filling the pipe and deadlocking.
	big := bytes.Repeat([]byte("0123456789abcdef"), 16*1024) // 256 KiB
	out, err = RunOutputWithInput(helperCommand(t, "stdin"), big, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputWithInput (large): %v", err)
	}
	if got := string(out.Stdout); got != "got:"+string(big) {
		t.Fatalf("large stdin echo has %d bytes, want %d", len(got), len("got:")+len(big))
	}

	// Without input the command still sees a closed stdin and reads EOF.
	out, err = RunOutput(helperCommand(t, "stdin"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput (closed stdin): %v", err)
	}
	if got := string(out.Stdout); got != "got:" {
		t.Fatalf("stdout with closed stdin = %q, want %q", got, "got:")
	}
}

func TestRunOutputEmptyInputGetsPipe(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutputWithInput(helperCommand(t, "stdin"), []byte{}, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputWithInput: %v", err)
	}
	if got := string(out.Stdout); got != "got:" {
		t.Fatalf("stdout = %q, want %q", got, "got:")
	}
}

func TestOutputTextReplacesInvalidUTF8(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutput(helperCommand(t, "binary"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if got, want := out.StdoutText(), "\uFFFDa\uFFFDb"; got != want {
		t.Fatalf("StdoutText = %q, want %q", got, want)
	}
	if got, want := out.StderrText(), "\uFFFD"; got != want {
		t.Fatalf("StderrText = %q, want %q", got, want)
	}
	var none *Output
	if none.Success() || none.StdoutText() != "" || none.StderrText() != "" {
		t.Fatal("nil Output accessors misbehaved")
	}
}

func TestRunOutputRetainsBoundedTail(t *testing.T) {
	clearTimeoutEnv(t)
	const n = 200000
	out, err := RunOutputWithCap(helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(n)), 128, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputWithCap: %v", err)
	}
	if want := expectedTail(n, 128); !bytes.Equal(out.Stdout, want) {
		t.Fatalf("stdout kept %d bytes, want the last 128-byte tail", len(out.Stdout))
	}
	if want := expectedTail(n/2, 128); !bytes.Equal(out.Stderr, want) {
		t.Fatalf("stderr kept %d bytes, want the last 128-byte tail", len(out.Stderr))
	}
	if !out.Success() {
		t.Fatal("flood helper failed")
	}
}

func TestRunOutputDefaultKeepsLastMiB(t *testing.T) {
	clearTimeoutEnv(t)
	n := Keep + 4321
	out, err := RunOutput(helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(n)), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if len(out.Stdout) != Keep {
		t.Fatalf("stdout retained %d bytes, want %d", len(out.Stdout), Keep)
	}
	if want := expectedTail(n, Keep); !bytes.Equal(out.Stdout, want) {
		t.Fatal("stdout is not the last MiB of the stream")
	}
	// stderr is n/2 bytes, below the cap, so nothing of it is dropped.
	if len(out.Stderr) != n/2 {
		t.Fatalf("stderr retained %d bytes, want %d", len(out.Stderr), n/2)
	}
	if want := expectedTail(n/2, n/2); !bytes.Equal(out.Stderr, want) {
		t.Fatal("stderr below the cap was altered")
	}
}

func TestRunOutputTimeoutStopsCommand(t *testing.T) {
	clearTimeoutEnv(t)
	start := time.Now()
	out, err := RunOutput(helperCommand(t, "block"), 200*time.Millisecond)
	if out != nil {
		t.Fatalf("timeout returned output %+v", out)
	}
	if !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("error = %v, want ErrCommandTimeout", err)
	}
	if !strings.Contains(err.Error(), "was still running after 0.2s") {
		t.Fatalf("error does not name the limit: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestRunOutputTimeoutVariableOverridesDefault(t *testing.T) {
	clearTimeoutEnv(t)
	t.Setenv(TimeoutEnv, "0.15")
	start := time.Now()
	_, err := RunOutput(helperCommand(t, "block"), time.Hour)
	if !errors.Is(err, ErrCommandTimeout) {
		t.Fatalf("error = %v, want ErrCommandTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout variable was not used; took %s", elapsed)
	}
}

func TestRunOutputRejectsBadArguments(t *testing.T) {
	clearTimeoutEnv(t)
	if out, err := RunOutput(nil, time.Second); err == nil || out != nil {
		t.Fatalf("nil command: out=%v err=%v", out, err)
	}
	if out, err := RunOutputWithCap(helperCommand(t, "quiet"), -1, time.Second); err == nil || out != nil {
		t.Fatalf("negative cap: out=%v err=%v", out, err)
	}
	cmd := helperCommand(t, "quiet")
	cmd.Process = &os.Process{Pid: 12345}
	if out, err := RunOutput(cmd, time.Second); err == nil || out != nil {
		t.Fatalf("started command: out=%v err=%v", out, err)
	}
}

func TestLimit(t *testing.T) {
	const def = 7 * time.Second
	for _, tc := range []struct {
		name      string
		goValue   string
		rustValue string
		want      time.Duration
	}{
		{"unset uses default", "", "", def},
		{"fractional seconds", "1.5", "", 1500 * time.Millisecond},
		{"sub-second", "0.3", "", 300 * time.Millisecond},
		{"port variable wins", "2", "3", 2 * time.Second},
		{"upstream variable accepted", "", "3", 3 * time.Second},
		{"zero ignored", "0", "", def},
		{"negative ignored", "-1", "", def},
		{"not a number ignored", "abc", "", def},
		{"NaN ignored", "NaN", "", def},
		{"infinity ignored", "inf", "", def},
		{"overflow ignored", "1e20", "", def},
		{"below nanosecond ignored", "1e-20", "", def},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(TimeoutEnv, tc.goValue)
			t.Setenv(UpstreamTimeoutEnv, tc.rustValue)
			if got := Limit(def); got != tc.want {
				t.Fatalf("Limit = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestSeconds(t *testing.T) {
	for _, tc := range []struct {
		v    float64
		want time.Duration
		ok   bool
	}{
		{0.3, 300 * time.Millisecond, true},
		{1.5, 1500 * time.Millisecond, true},
		{30, 30 * time.Second, true},
		{0, 0, false},
		{-1, 0, false},
		{math.NaN(), 0, false},
		{math.Inf(1), 0, false},
		{math.Inf(-1), 0, false},
		{1e20, 0, false},
		{1e-40, 0, false},
	} {
		got, ok := Seconds(tc.v)
		if ok != tc.ok || got != tc.want {
			t.Errorf("Seconds(%v) = (%s, %v), want (%s, %v)", tc.v, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSecondsText(t *testing.T) {
	for _, tc := range []struct {
		limit time.Duration
		want  string
	}{
		{30 * time.Minute, "1800"},
		{1500 * time.Millisecond, "1.5"},
		{300 * time.Millisecond, "0.3"},
		{time.Second, "1"},
		{100 * time.Millisecond, "0.1"},
		{time.Nanosecond, "0.000000001"},
		{1234567890 * time.Nanosecond, "1.23456789"},
		{0, "0"},
		{-time.Second, "0"},
	} {
		if got := SecondsText(tc.limit); got != tc.want {
			t.Errorf("SecondsText(%s) = %q, want %q", tc.limit, got, tc.want)
		}
	}
}

func TestRunOutputStartFailureNamesCommand(t *testing.T) {
	clearTimeoutEnv(t)
	cmd := exec.Command("/nonexistent/definitely-not-a-program")
	out, err := RunOutput(cmd, time.Second)
	if err == nil || out != nil {
		t.Fatalf("missing program: out=%v err=%v", out, err)
	}
	if !strings.Contains(err.Error(), "starting") || !strings.Contains(err.Error(), "/nonexistent/definitely-not-a-program") {
		t.Fatalf("error does not name the command: %v", err)
	}
}

func TestHelperProcessUnknownModeFails(t *testing.T) {
	clearTimeoutEnv(t)
	out, err := RunOutput(helperCommand(t, "no-such-mode"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if out.Success() {
		t.Fatal("unknown helper mode succeeded")
	}
	if !strings.Contains(fmt.Sprint(out.StderrText()), "unknown helper mode") {
		t.Fatalf("stderr = %q", out.StderrText())
	}
}

func TestRunOutputToForwardsEveryByteAndKeepsBoundedTail(t *testing.T) {
	clearTimeoutEnv(t)
	const n = Keep + 4096
	cmd := helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(n))
	var stdout, stderr bytes.Buffer
	out, err := RunOutputTo(cmd, &stdout, &stderr, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputTo: %v", err)
	}
	if !out.Success() {
		t.Fatalf("status = %v", out.Status)
	}
	if stdout.Len() != n {
		t.Fatalf("forwarded stdout = %d bytes, want %d", stdout.Len(), n)
	}
	if stderr.Len() != n/2 {
		t.Fatalf("forwarded stderr = %d bytes, want %d", stderr.Len(), n/2)
	}
	if got, want := stdout.Bytes(), expectedStream(n); !bytes.Equal(got, want) {
		t.Fatalf("forwarded stdout does not contain the complete pattern (%d bytes)", len(got))
	}
	if got, want := stdout.Bytes()[stdout.Len()-len(out.Stdout):], out.Stdout; !bytes.Equal(got, want) {
		t.Fatal("retained stdout is not the tail of the forwarded stream")
	}
	if got, want := stderr.Bytes(), expectedStream(n/2); !bytes.Equal(got, want) {
		t.Fatal("forwarded stderr does not contain the complete pattern")
	}
}

func expectedStream(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte('a' + i%26)
	}
	return out
}

func TestRunOutputToSerializesASharedWriter(t *testing.T) {
	clearTimeoutEnv(t)
	const n = 8192
	var together bytes.Buffer
	cmd := helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(n))
	out, err := RunOutputTo(cmd, &together, &together, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputTo: %v", err)
	}
	if !out.Success() {
		t.Fatalf("status = %v", out.Status)
	}
	if got, want := together.Len(), n+n/2; got != want {
		t.Fatalf("shared writer received %d bytes, want %d", got, want)
	}
}

func TestRunOutputToKeepsTailWhenSinkFails(t *testing.T) {
	clearTimeoutEnv(t)
	cmd := helperCommand(t, "flood", "PROCESS_HELPER_BYTES=131072")
	out, err := RunOutputTo(cmd, failingWriter{}, failingWriter{}, 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutputTo: %v", err)
	}
	if !out.Success() {
		t.Fatalf("status = %v", out.Status)
	}
	if !bytes.Equal(out.Stdout, expectedTail(131072, Keep)) {
		t.Fatal("stdout tail was not retained after the sink failed")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("sink is gone")
}
