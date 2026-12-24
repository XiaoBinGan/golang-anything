package effects

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Bounds shared with upstream's database effects. A reset and a dump each get the quick command
// limit; a dump whose stdout does not fit is reported as a failed dump instead of being compared.
const (
	MaxDump     = 64 << 20
	outputTail  = 1 << 20
	quick       = 60 * time.Second
	readGrace   = 500 * time.Millisecond
	timeoutNote = " (set RUST_ANYTHING_COMMAND_TIMEOUT to allow longer; a test runner in watch mode never ends, so run it once, e.g. `vitest run`)"
)

// DumpText converts a dump command's stdout into effects text. Line endings are normalized so a
// recording made on Windows compares with one made on Unix; a lone carriage return is data.
func DumpText(stdout []byte) string {
	return strings.ReplaceAll(strings.ToValidUTF8(string(stdout), "\uFFFD"), "\r\n", "\n")
}

func effectsLines(effects []byte) []string {
	text := strings.ToValidUTF8(string(effects), "\uFFFD")
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// HasDump reports whether the effects text holds a database dump marker.
func HasDump(effects []byte) bool {
	for _, line := range effectsLines(effects) {
		if line == "db" {
			return true
		}
	}
	return false
}

// DumpFailure returns the failure line recorded in effects text, when the dump did not run and
// the text holds no database state to compare.
func DumpFailure(effects []byte) (string, bool) {
	for _, line := range effectsLines(effects) {
		if strings.HasPrefix(line, "(db dump failed") {
			return line, true
		}
	}
	return "", false
}

type commandOutput struct {
	stdout []byte
	stderr []byte
	ok     bool
	status string
}

// Reset runs --db-reset in cwd, the folder the case or server runs in. Relative script names are
// resolved against repo just as the original does; other relative paths belong to the case folder.
func (s *Sinks) Reset(cwd, repo string) error {
	if s == nil || s.config.DBReset == nil {
		return nil
	}
	command := *s.config.DBReset
	out, err := s.runShell(command, cwd, repo, outputTail, false)
	if err != nil {
		return err
	}
	if !out.ok {
		return fmt.Errorf("--db-reset `%s` failed (%s): %s", command, out.status,
			strings.TrimSpace(strings.ToValidUTF8(string(out.stderr), "\uFFFD")))
	}
	return nil
}

// Dump runs --db-dump in cwd and returns its text, or nil when no dump command is configured.
// A failed or oversized dump is represented in the text rather than as an error, because that is
// what the recorded effects must retain. The method does not drain recorded server events, so a
// --dumped probe can call it before and after restoring the case's database files.
func (s *Sinks) Dump(cwd, repo string) *string {
	if s == nil || s.config.DBDump == nil {
		return nil
	}
	command := *s.config.DBDump
	out, err := s.runShell(command, cwd, repo, MaxDump, true)
	var text string
	if err != nil {
		text = fmt.Sprintf("(db dump failed: %v)\n", err)
	} else {
		text = DumpText(out.stdout)
		if !out.ok {
			text += fmt.Sprintf("(db dump failed: %s)\n", out.status)
		}
	}
	return &text
}

// TakeParts drains the recorded events and runs --db-dump. The dump pointer is nil when no dump
// command is configured; an empty dump command's empty output is still present.
func (s *Sinks) TakeParts(cwd, repo string) (string, *string) {
	text := s.Drain()
	return text, s.Dump(cwd, repo)
}

// Take collects the effects in the recorded format: drained sink events followed by the `db`
// marker and dump text when --db-dump is configured. It does not drain when only --db-reset is
// configured, so no empty database section is recorded.
func (s *Sinks) Take(cwd, repo string) []byte {
	text, dump := s.TakeParts(cwd, repo)
	if dump != nil {
		text += "db\n" + *dump
	}
	return []byte(text)
}

// runShell runs a database command with stdin closed. When whole is true, stdout is retained in
// full up to maxStdout and exceeding it is an error; otherwise stdout keeps its tail.
func (s *Sinks) runShell(command, cwd, repo string, maxStdout int, whole bool) (commandOutput, error) {
	cmd := s.shellCommand(command, cwd, repo)
	limit := commandLimit(quick)

	outRead, outWrite, err := os.Pipe()
	if err != nil {
		return commandOutput{}, fmt.Errorf("creating the output pipe: %w", err)
	}
	errRead, errWrite, err := os.Pipe()
	if err != nil {
		outRead.Close()
		outWrite.Close()
		return commandOutput{}, fmt.Errorf("creating the error pipe: %w", err)
	}
	cmd.Stdout = outWrite
	cmd.Stderr = errWrite
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		outRead.Close()
		outWrite.Close()
		errRead.Close()
		errWrite.Close()
		return commandOutput{}, fmt.Errorf("running `%s`: %w", shownCommand(cmd), err)
	}
	// The child owns the write ends now. Keeping ours open would stop EOF after it exits.
	_ = outWrite.Close()
	_ = errWrite.Close()
	defer outRead.Close()
	defer errRead.Close()

	stdoutCap := outputTail
	if whole {
		stdoutCap = maxStdout
	}
	stdout := &tailWriter{limit: stdoutCap}
	stderr := &tailWriter{limit: outputTail}
	outDone := make(chan struct{})
	errDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(stdout, outRead)
		close(outDone)
	}()
	go func() {
		_, _ = io.Copy(stderr, errRead)
		close(errDone)
	}()

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waited:
	case <-timer.C:
		timedOut = true
		killProcessGroup(cmd)
		waitErr = <-waited
	}
	finishReaders(outDone, errDone, outRead, errRead, cmd.Process.Pid)

	if timedOut {
		return commandOutput{}, fmt.Errorf("`%s` was still running after %ss and was stopped%s",
			shownCommand(cmd), secondsText(limit), timeoutNote)
	}

	result := commandOutput{stdout: stdout.bytes(), stderr: stderr.bytes()}
	if waitErr == nil {
		result.ok = true
	} else {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			result.status = exitStatusText(exitErr)
		} else {
			result.status = waitErr.Error()
		}
	}
	if whole && stdout.overflow {
		return commandOutput{}, fmt.Errorf("it printed more than %d MiB, so part of it would not be compared",
			maxStdout>>20)
	}
	return result, nil
}

// tailWriter keeps at most limit bytes from the end of a stream, while always accepting all input
// so a verbose child cannot block on a full pipe.
type tailWriter struct {
	limit    int
	data     []byte
	overflow bool
}

func (w *tailWriter) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	if len(w.data)+n > w.limit {
		w.overflow = true
		if n >= w.limit {
			w.data = append(w.data[:0], p[n-w.limit:]...)
		} else {
			keep := w.limit - n
			copy(w.data, w.data[len(w.data)-keep:])
			w.data = append(w.data[:keep], p...)
		}
		return n, nil
	}
	w.data = append(w.data, p...)
	return n, nil
}

func (w *tailWriter) bytes() []byte {
	return append([]byte(nil), w.data...)
}

// finishReaders lets the output readers finish after the process exits. A descendant that kept a
// pipe open is stopped with the process group after the same grace the original allows, and the
// read ends are closed as a last resort so no reader goroutine is left behind.
func finishReaders(outDone, errDone <-chan struct{}, outRead, errRead *os.File, pid int) {
	outOpen, errOpen := true, true
	grace := time.NewTimer(readGrace)
	defer grace.Stop()
	attempts := 0
	for outOpen || errOpen {
		var outWait, errWait <-chan struct{}
		if outOpen {
			outWait = outDone
		}
		if errOpen {
			errWait = errDone
		}
		select {
		case <-outWait:
			outOpen = false
		case <-errWait:
			errOpen = false
		case <-grace.C:
			attempts++
			if attempts == 1 {
				killProcessGroupID(pid)
				_ = outRead.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				_ = errRead.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			} else {
				_ = outRead.Close()
				_ = errRead.Close()
			}
			grace.Reset(200 * time.Millisecond)
		}
	}
}

func exitStatusText(err *exec.ExitError) string {
	if code := err.ProcessState.ExitCode(); code >= 0 {
		return fmt.Sprintf("exit status: %d", code)
	}
	return err.ProcessState.String()
}

// secondsText formats a limit the way the timeout message names it, without a trailing zero for
// whole seconds.
func secondsText(limit time.Duration) string {
	return strconv.FormatFloat(limit.Seconds(), 'f', -1, 64)
}

// commandLimit honors RUST_ANYTHING_COMMAND_TIMEOUT seconds when it names a positive finite
// duration, otherwise using def. Invalid and overflowing values are ignored like upstream.
func commandLimit(def time.Duration) time.Duration {
	raw, ok := os.LookupEnv("RUST_ANYTHING_COMMAND_TIMEOUT")
	if !ok {
		return def
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return def
	}
	if value > float64(math.MaxInt64)/float64(time.Second) {
		return def
	}
	return time.Duration(value * float64(time.Second))
}

func (s *Sinks) shellCommand(command, cwd, repo string) *exec.Cmd {
	resolved := withRepoScripts(command, repo)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/S", "/C", resolved)
	} else {
		cmd = exec.Command("sh", "-c", resolved)
	}
	cmd.Dir = cwd
	cmd.Stdin = nil
	cmd.Env = os.Environ()
	for _, pair := range s.Env() {
		cmd.Env = append(cmd.Env, pair.Name+"="+pair.Value)
	}
	configureProcessGroup(cmd)
	return cmd
}

func shownCommand(cmd *exec.Cmd) string {
	return strings.Join(cmd.Args, " ")
}
