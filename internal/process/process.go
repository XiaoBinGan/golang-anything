// Package process runs outside programs under a time limit and captures the
// last MiB of each output stream without letting an unlimited writer exhaust
// memory.
//
// It ports the core of upstream's src/process.rs and src/process/drain_io.rs:
// bounded tail retention (Keep), the shutdown-aware stream Drain, and the
// piped stdout/stderr capture with a time limit and a cleanup for descendants
// that keep the pipes open after the command exits. Sandboxing, progress
// watching and process tracking are outside this core; see the gaps noted in
// the port report.
package process

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Output is one captured command run. Status is the process state left by
// exec.Cmd.Wait; Stdout and Stderr each hold at most their retention cap
// (the last bytes of the stream). It is upstream's process::Output.
type Output struct {
	Status *os.ProcessState
	Stdout []byte
	Stderr []byte
}

// Success reports whether the command exited with status 0.
func (o *Output) Success() bool {
	return o != nil && o.Status != nil && o.Status.Success()
}

// StdoutText returns stdout as text, replacing invalid UTF-8 with the
// Unicode replacement character. It is upstream's Output::stdout_text.
func (o *Output) StdoutText() string {
	if o == nil {
		return ""
	}
	return strings.ToValidUTF8(string(o.Stdout), "\uFFFD")
}

// StderrText returns stderr as text, replacing invalid UTF-8 with the
// Unicode replacement character. It is upstream's Output::stderr_text.
func (o *Output) StderrText() string {
	if o == nil {
		return ""
	}
	return strings.ToValidUTF8(string(o.Stderr), "\uFFFD")
}

// ErrCommandTimeout reports a command that was still running at its time limit
// and was stopped together with its process group. Errors returned for a
// timeout wrap it, so callers can test for it with errors.Is.
var ErrCommandTimeout = errors.New("process: command timed out")

const (
	// captureExitGrace is how long capture waits for the drains to reach EOF
	// after the command exits before it kills leftover descendants holding
	// the pipes. Upstream uses 500ms for the same grace.
	captureExitGrace = 500 * time.Millisecond
	// settleWindow bounds how long capture waits for drains to notice a
	// killed writer. Upstream's settle waits 200ms.
	settleWindow = 200 * time.Millisecond
	// drainPoll is the pause between checks that a drain finished, as in
	// upstream's 5ms grace loop.
	drainPoll = 5 * time.Millisecond
)

// RunOutput runs cmd with stdin closed and piped stdout and stderr, and
// captures the last Keep bytes of each stream. stdout and stderr are always
// separate; a non-zero exit is reported in Output.Status, not as an error.
// The time limit is Limit(defaultTimeout); a limit at or below zero means no
// limit. On timeout the whole process group is killed and the returned error
// wraps ErrCommandTimeout. It is upstream's process::output.
func RunOutput(cmd *exec.Cmd, defaultTimeout time.Duration) (*Output, error) {
	return capture(cmd, nil, false, Keep, defaultTimeout)
}

// RunOutputWithInput is RunOutput with input on the command's stdin, which is
// closed when the input has been written. An empty input still gets a pipe and
// an immediate EOF, as upstream's output_with_input does. It is upstream's
// process::output_with_input.
func RunOutputWithInput(cmd *exec.Cmd, input []byte, defaultTimeout time.Duration) (*Output, error) {
	return capture(cmd, input, true, Keep, defaultTimeout)
}

// RunOutputWithCap is RunOutput with an explicit per-stream retention cap.
// Zero keeps nothing; a negative cap is an error.
func RunOutputWithCap(cmd *exec.Cmd, keep int, defaultTimeout time.Duration) (*Output, error) {
	if keep < 0 {
		return nil, fmt.Errorf("process: capture cap %d must not be negative", keep)
	}
	return capture(cmd, nil, false, keep, defaultTimeout)
}

// RunOutputTo runs cmd like RunOutput and forwards every byte of stdout and
// stderr to the corresponding writer. Both streams are still retained only as
// bounded tails in Output. A nil writer discards that stream; when the same
// writer is given for both streams, this function serializes the writes.
//
// Forwarding applies backpressure: a slow writer can hold the command until
// the time limit, at which point the process group is stopped. A writer that
// fails stops receiving output while the stream continues to be drained for
// the bounded tail.
func RunOutputTo(cmd *exec.Cmd, stdout, stderr io.Writer, defaultTimeout time.Duration) (*Output, error) {
	return captureTo(cmd, nil, false, Keep, defaultTimeout, stdout, stderr)
}

// RunOutputWithCapTo is RunOutputTo with an explicit per-stream retention cap.
// Zero keeps nothing; a negative cap is an error.
func RunOutputWithCapTo(cmd *exec.Cmd, keep int, stdout, stderr io.Writer, defaultTimeout time.Duration) (*Output, error) {
	if keep < 0 {
		return nil, fmt.Errorf("process: capture cap %d must not be negative", keep)
	}
	return captureTo(cmd, nil, false, keep, defaultTimeout, stdout, stderr)
}

func capture(cmd *exec.Cmd, input []byte, feed bool, keep int, defaultTimeout time.Duration) (*Output, error) {
	return captureTo(cmd, input, feed, keep, defaultTimeout, nil, nil)
}

func captureTo(cmd *exec.Cmd, input []byte, feed bool, keep int, defaultTimeout time.Duration, stdoutSink, stderrSink io.Writer) (*Output, error) {
	return captureMode(cmd, input, feed, keep, keep, false, defaultTimeout, stdoutSink, stderrSink)
}

// captureMode is the shared capture implementation. stdoutKeep caps stdout's
// retained tail; stderrKeep caps stderr's unless cargoStderr selects upstream's
// CargoStderr retention. Both sinks receive every chunk.
func captureMode(cmd *exec.Cmd, input []byte, feed bool, stdoutKeep, stderrKeep int, cargoStderr bool, defaultTimeout time.Duration, stdoutSink, stderrSink io.Writer) (*Output, error) {
	if cmd == nil {
		return nil, errors.New("process: nil command")
	}
	stdoutSink, stderrSink = synchronizedSinks(stdoutSink, stderrSink)
	if cmd.Process != nil {
		return nil, errors.New("process: command already started")
	}

	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("process: creating stdout pipe: %w", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		return nil, fmt.Errorf("process: creating stderr pipe: %w", err)
	}

	var stdinWrite *os.File
	var stdinRead *os.File
	if feed {
		stdinRead, stdinWrite, err = os.Pipe()
		if err != nil {
			_ = stdoutRead.Close()
			_ = stdoutWrite.Close()
			_ = stderrRead.Close()
			_ = stderrWrite.Close()
			return nil, fmt.Errorf("process: creating stdin pipe: %w", err)
		}
		cmd.Stdin = stdinRead
	} else {
		// Nil stdin is the null device for os/exec, which is what upstream
		// gives the command when there is no input.
		cmd.Stdin = nil
	}
	cmd.Stdout = stdoutWrite
	cmd.Stderr = stderrWrite
	configureProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		_ = stderrRead.Close()
		_ = stderrWrite.Close()
		if stdinRead != nil {
			_ = stdinRead.Close()
			_ = stdinWrite.Close()
		}
		return nil, fmt.Errorf("process: starting `%s`: %w", shown(cmd), err)
	}
	// The parent's copies of the write ends must go, or the drains never see
	// EOF when the child and its descendants close theirs.
	_ = stdoutWrite.Close()
	_ = stderrWrite.Close()
	if stdinRead != nil {
		_ = stdinRead.Close()
	}
	if feed {
		go writeInput(stdinWrite, input)
	}

	outDrain := startDrain(stdoutRead, stdoutKeep, stdoutSink)
	var errDrain *Drain
	if cargoStderr {
		errDrain = startCargoStderrDrain(stderrRead, stderrSink)
	} else {
		errDrain = startDrain(stderrRead, stderrKeep, stderrSink)
	}
	drains := []*Drain{outDrain, errDrain}
	pid := cmd.Process.Pid
	untrack := trackProcessGroup(pid)
	defer untrack()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	limit := Limit(defaultTimeout)
	var waitErr error
	if limit > 0 {
		timer := time.NewTimer(limit)
		select {
		case waitErr = <-waitCh:
			timer.Stop()
		case <-timer.C:
			killProcessGroup(pid)
			waitErr = <-waitCh
			stopDrains(drains)
			waitDrains(drains, settleWindow)
			return nil, fmt.Errorf(
				"%w: `%s` was still running after %ss and was stopped (set %s to allow longer)",
				ErrCommandTimeout, shown(cmd), SecondsText(limit), TimeoutEnv)
		}
	} else {
		waitErr = <-waitCh
	}

	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			// Wait failed for a reason other than a recorded exit status
			// (a cancelled command context, for example). The group may
			// still have descendants holding the pipes; clean it up before
			// letting the drains go.
			killProcessGroup(pid)
			stopDrains(drains)
			waitDrains(drains, settleWindow)
			return nil, fmt.Errorf("process: waiting for `%s`: %w", shown(cmd), waitErr)
		}
		// A non-zero exit is an outcome, not a failure to run the command.
		// The exit status is in cmd.ProcessState, as upstream's Output holds
		// its ExitStatus.
	}

	// A descendant may still hold the pipes open after the command exits.
	// Give the drains a bounded grace to reach EOF on their own, then kill
	// the process group so they cannot stay blocked forever.
	deadline := time.Now().Add(captureExitGrace)
	for !drainsFinished(drains) && time.Now().Before(deadline) {
		time.Sleep(drainPoll)
	}
	if !drainsFinished(drains) {
		killProcessGroup(pid)
		waitDrains(drains, settleWindow)
	}

	return &Output{
		Status: cmd.ProcessState,
		Stdout: outDrain.Take(),
		Stderr: errDrain.Take(),
	}, nil
}

// writeInput feeds the command's stdin and closes it, reporting nothing: as in
// upstream's spawn_fed, a command that never reads its input cannot hold up
// the capture, and a killed command makes the write fail on its own.
func writeInput(w *os.File, input []byte) {
	defer w.Close()
	if len(input) == 0 {
		return
	}
	_, _ = w.Write(input)
}

func drainsFinished(drains []*Drain) bool {
	for _, d := range drains {
		if !d.IsFinished() {
			return false
		}
	}
	return true
}

// waitDrains waits at most budget for every drain goroutine to end. It never
// waits unbounded because a non-pollable custom reader is not wakeable.
func waitDrains(drains []*Drain, budget time.Duration) {
	deadline := time.Now().Add(budget)
	for !drainsFinished(drains) && time.Now().Before(deadline) {
		time.Sleep(drainPoll)
	}
}

// stopDrains wakes both readers and discards what they hold. It does not wait:
// upstream's Drop wakes the thread without joining it either.
func stopDrains(drains []*Drain) {
	for _, d := range drains {
		d.Stop()
	}
}

type lockedSink struct {
	mu *sync.Mutex
	w  io.Writer
}

func (s *lockedSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// synchronizedSinks serializes writes when a caller forwards both streams to
// the same writer. os/exec makes the same guarantee for cmd.Stdout and
// cmd.Stderr; the drains here are two goroutines and need the lock explicitly.
func synchronizedSinks(stdout, stderr io.Writer) (io.Writer, io.Writer) {
	if stdout == nil || stderr == nil {
		return stdout, stderr
	}
	a, b := reflect.ValueOf(stdout), reflect.ValueOf(stderr)
	if a.Type() != b.Type() || !a.Type().Comparable() {
		return stdout, stderr
	}
	if a.Interface() != b.Interface() {
		return stdout, stderr
	}
	shared := &lockedSink{mu: &sync.Mutex{}, w: stdout}
	return shared, shared
}

// shown names a command as upstream's shown() does: the program and arguments
// joined by single spaces, unquoted.
func shown(cmd *exec.Cmd) string {
	if len(cmd.Args) == 0 {
		return cmd.Path
	}
	return strings.Join(cmd.Args, " ")
}
