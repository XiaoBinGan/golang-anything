package process

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// RunWholeOutput runs cmd like RunOutput and keeps stdout whole: the stream is
// retained up to most bytes (plus the four-byte probe that tells an exact fit
// from a truncation), and a command that printed more than most stdout bytes
// is an error instead of a silently shortened answer. stderr keeps the usual
// tail. It is upstream's process::whole_output.
func RunWholeOutput(cmd *exec.Cmd, most int, defaultTimeout time.Duration) (*Output, error) {
	if most < 0 {
		return nil, fmt.Errorf("process: whole-output cap %d must not be negative", most)
	}
	maxInt := int(^uint(0) >> 1)
	if most > maxInt-4 {
		return nil, fmt.Errorf("process: whole-output cap %d is too large", most)
	}
	out, err := captureMode(cmd, nil, false, most+4, Keep, false, defaultTimeout, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(out.Stdout) > most {
		return nil, fmt.Errorf("it printed more than %d MiB, so part of it would not be compared", most>>20)
	}
	return out, nil
}

// RunCargoBuildOutput runs a Cargo build with the shared BUILD limit (the
// timeout environment still overrides it) and captures stdout as a bounded
// tail while keeping Cargo stderr under upstream's CargoStderr retention: the
// last Keep bytes with room reserved for the first supported rustc diagnostic.
// It is upstream's process::cargo_build_output.
func RunCargoBuildOutput(cmd *exec.Cmd) (*Output, error) {
	return captureMode(cmd, nil, false, Keep, Keep, true, 0, nil, nil)
}

// ProgressEnd is the progress line a watched driver writes after its last
// case, so writing the summary is not timed as part of that last case.
const ProgressEnd = "end"

// Watched drivers finish quickly in the common case. Polling only every 20 ms
// added that delay to every diff, and gate runs the driver more than once.
// Poll tightly while the command is young, then back off so a long recording
// or a deliberately looping case does not pay for hundreds of reads a second.
const (
	watchFastPoll   = 2 * time.Millisecond
	watchSlowPoll   = 20 * time.Millisecond
	watchFastWindow = 100 * time.Millisecond
)

func nextWatchPoll(start time.Time, poll time.Duration) time.Duration {
	if poll < watchSlowPoll && time.Since(start) > watchFastWindow {
		return watchSlowPoll
	}
	return poll
}

// Watched is how a driver run under RunOutputWatched ended: either Done with
// the captured Output, or Stuck when the case whose index is StuckIndex was
// still running at the per-case limit and the driver was stopped.
type Watched struct {
	Done       *Output
	Stuck      bool
	StuckIndex int
}

// RunOutputWatched runs cmd like RunOutput with a watchdog on its progress.
// The driver appends the index of each case it starts to progressPath (one
// line each, ProgressEnd after the last), and a case still running after
// perCase stops the driver and returns Watched{Stuck: true}. Before the first
// case it gets perCase, and at least 30 seconds, to load. A non-nil input is
// written to stdin, which is closed otherwise. It is upstream's
// process::output_watched.
func RunOutputWatched(cmd *exec.Cmd, input []byte, progressPath string, perCase time.Duration) (Watched, error) {
	var zero Watched
	if cmd == nil {
		return zero, errors.New("process: nil command")
	}
	if cmd.Process != nil {
		return zero, errors.New("process: command already started")
	}
	if err := os.WriteFile(progressPath, nil, 0o644); err != nil {
		return zero, fmt.Errorf("process: preparing progress file: %w", err)
	}

	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		return zero, fmt.Errorf("process: creating stdout pipe: %w", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		return zero, fmt.Errorf("process: creating stderr pipe: %w", err)
	}
	feed := input != nil
	var stdinWrite, stdinRead *os.File
	if feed {
		stdinRead, stdinWrite, err = os.Pipe()
		if err != nil {
			_ = stdoutRead.Close()
			_ = stdoutWrite.Close()
			_ = stderrRead.Close()
			_ = stderrWrite.Close()
			return zero, fmt.Errorf("process: creating stdin pipe: %w", err)
		}
		cmd.Stdin = stdinRead
	} else {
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
		return zero, fmt.Errorf("process: starting `%s`: %w", shown(cmd), err)
	}
	_ = stdoutWrite.Close()
	_ = stderrWrite.Close()
	if stdinRead != nil {
		_ = stdinRead.Close()
	}
	if feed {
		go writeInput(stdinWrite, input)
	}

	outDrain := startDrain(stdoutRead, Keep, nil)
	errDrain := startDrain(stderrRead, Keep, nil)
	drains := []*Drain{outDrain, errDrain}
	pid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	overall := Limit(time.Duration(math.MaxInt64))
	start := time.Now()
	poll := watchFastPoll
	var waitErr error
	var currentLine string
	var currentSince time.Time
	hasCurrent := false
	for {
		select {
		case waitErr = <-waitCh:
			goto finished
		default:
		}
		now := time.Now()
		if overall > 0 && now.Sub(start) > overall {
			killProcessGroup(pid)
			<-waitCh
			stopDrains(drains)
			waitDrains(drains, settleWindow)
			return zero, fmt.Errorf(
				"%w: `%s` was still running after %ss and was stopped (set %s to allow longer)",
				ErrCommandTimeout, shown(cmd), SecondsText(overall), TimeoutEnv)
		}
		if line, ok := lastLine(progressPath); ok && (!hasCurrent || line != currentLine) {
			currentLine, currentSince, hasCurrent = line, now, true
		}
		if hasCurrent && currentLine != ProgressEnd && now.Sub(currentSince) > perCase {
			if index, ok := progressIndex(currentLine); ok {
				killProcessGroup(pid)
				<-waitCh
				stopDrains(drains)
				waitDrains(drains, settleWindow)
				return Watched{Stuck: true, StuckIndex: index}, nil
			}
		}
		if !hasCurrent {
			loading := perCase
			if loading < 30*time.Second {
				loading = 30 * time.Second
			}
			if now.Sub(start) > loading {
				killProcessGroup(pid)
				<-waitCh
				stopDrains(drains)
				waitDrains(drains, settleWindow)
				return zero, fmt.Errorf("`%s` started no case in %ss and was stopped", shown(cmd), SecondsText(loading))
			}
		}
		time.Sleep(poll)
		poll = nextWatchPoll(start, poll)
	}

finished:
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			killProcessGroup(pid)
			stopDrains(drains)
			waitDrains(drains, settleWindow)
			return zero, fmt.Errorf("process: waiting for `%s`: %w", shown(cmd), waitErr)
		}
	}
	deadline := time.Now().Add(captureExitGrace)
	for !drainsFinished(drains) && time.Now().Before(deadline) {
		time.Sleep(drainPoll)
	}
	if !drainsFinished(drains) {
		killProcessGroup(pid)
		waitDrains(drains, settleWindow)
	}
	return Watched{Done: &Output{
		Status: cmd.ProcessState,
		Stdout: outDrain.Take(),
		Stderr: errDrain.Take(),
	}}, nil
}

// progressIndex reads the case index a driver wrote. The rest of the line may
// name the case or why it has no recorded answer; the watchdog only needs its
// position, as upstream's process::output_watched does.
func progressIndex(line string) (int, bool) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return 0, false
	}
	index, err := strconv.Atoi(fields[0])
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

// RunFileWatched is RunOutputWatched with the driver's stdout written straight
// to stdoutPath instead of being retained in memory. It is for record drivers,
// whose stdout is the case file and can be much larger than the capture cap.
// Stderr keeps the usual bounded tail, and a zero-length Write is never made.
// The file is created or truncated before the driver starts.
func RunFileWatched(cmd *exec.Cmd, stdoutPath, progressPath string, perCase time.Duration) (Watched, error) {
	var zero Watched
	if cmd == nil {
		return zero, errors.New("process: nil command")
	}
	if cmd.Process != nil {
		return zero, errors.New("process: command already started")
	}
	if err := os.WriteFile(progressPath, nil, 0o644); err != nil {
		return zero, fmt.Errorf("process: preparing progress file: %w", err)
	}
	stdoutFile, err := os.OpenFile(stdoutPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return zero, fmt.Errorf("process: preparing stdout file: %w", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		_ = stdoutFile.Close()
		return zero, fmt.Errorf("process: creating stderr pipe: %w", err)
	}
	cmd.Stdin = nil
	cmd.Stdout = stdoutFile
	cmd.Stderr = stderrWrite
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdoutFile.Close()
		_ = stderrRead.Close()
		_ = stderrWrite.Close()
		return zero, fmt.Errorf("process: starting `%s`: %w", shown(cmd), err)
	}
	_ = stdoutFile.Close()
	_ = stderrWrite.Close()
	errDrain := startDrain(stderrRead, Keep, nil)
	drains := []*Drain{errDrain}
	pid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	start := time.Now()
	poll := watchFastPoll
	var waitErr error
	var currentLine string
	var currentSince time.Time
	hasCurrent := false
	for {
		select {
		case waitErr = <-waitCh:
			goto finished
		default:
		}
		now := time.Now()
		if line, ok := lastLine(progressPath); ok && (!hasCurrent || line != currentLine) {
			currentLine, currentSince, hasCurrent = line, now, true
		}
		if hasCurrent && currentLine != ProgressEnd && now.Sub(currentSince) > perCase {
			if index, ok := progressIndex(currentLine); ok {
				killProcessGroup(pid)
				<-waitCh
				stopDrains(drains)
				waitDrains(drains, settleWindow)
				return Watched{Stuck: true, StuckIndex: index}, nil
			}
		}
		if !hasCurrent {
			loading := perCase
			if loading < 30*time.Second {
				loading = 30 * time.Second
			}
			if now.Sub(start) > loading {
				killProcessGroup(pid)
				<-waitCh
				stopDrains(drains)
				waitDrains(drains, settleWindow)
				return zero, fmt.Errorf("`%s` started no case in %ss and was stopped", shown(cmd), SecondsText(loading))
			}
		}
		time.Sleep(poll)
		poll = nextWatchPoll(start, poll)
	}

finished:
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			killProcessGroup(pid)
			stopDrains(drains)
			waitDrains(drains, settleWindow)
			return zero, fmt.Errorf("process: waiting for `%s`: %w", shown(cmd), waitErr)
		}
	}
	deadline := time.Now().Add(captureExitGrace)
	for !drainsFinished(drains) && time.Now().Before(deadline) {
		time.Sleep(drainPoll)
	}
	if !drainsFinished(drains) {
		killProcessGroup(pid)
		waitDrains(drains, settleWindow)
	}
	return Watched{Done: &Output{
		Status: cmd.ProcessState,
		Stderr: errDrain.Take(),
	}}, nil
}

// lastLine returns the last complete line of a progress file, read from its
// end: a driver that has started thousands of cases has a long file. A
// partial final line is ignored, and an empty line is no progress. It is
// upstream's process::last_line.
func lastLine(path string) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false
	}
	size := info.Size()
	start := size - 64
	if start < 0 {
		start = 0
	}
	buf := make([]byte, size-start)
	if _, err := file.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	if !utf8.Valid(buf) {
		return "", false
	}
	tail := string(buf)
	end := strings.LastIndexByte(tail, '\n')
	if end < 0 {
		return "", false
	}
	complete := tail[:end]
	if prev := strings.LastIndexByte(complete, '\n'); prev >= 0 {
		complete = complete[prev+1:]
	}
	line := strings.TrimSpace(complete)
	if line == "" {
		return "", false
	}
	return line, true
}

// RunStatus runs cmd with the output streams the caller gave it (nil is the
// null device), without capturing them, under a time limit. A non-zero exit is
// returned as its ProcessState with a nil error; a timeout wraps
// ErrCommandTimeout. It is upstream's process::status.
func RunStatus(cmd *exec.Cmd, defaultTimeout time.Duration) (*os.ProcessState, error) {
	if cmd == nil {
		return nil, errors.New("process: nil command")
	}
	if cmd.Process != nil {
		return nil, errors.New("process: command already started")
	}
	cmd.Stdin = nil
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("process: starting `%s`: %w", shown(cmd), err)
	}
	return waitCommand(cmd, Limit(defaultTimeout))
}

// RunStatusWithInput is RunStatus with input on the command's stdin, which is
// closed after the input has been written (an agent reading its prompt). After
// the command exits, a writer still blocked on a descendant that holds stdin
// gets the same bounded grace as pipe capture, then the process group is
// stopped; the status already observed is returned. It is upstream's
// process::status_with_input.
func RunStatusWithInput(cmd *exec.Cmd, input []byte, defaultTimeout time.Duration) (*os.ProcessState, error) {
	if cmd == nil {
		return nil, errors.New("process: nil command")
	}
	if cmd.Process != nil {
		return nil, errors.New("process: command already started")
	}
	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("process: creating stdin pipe: %w", err)
	}
	cmd.Stdin = stdinRead
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdinRead.Close()
		_ = stdinWrite.Close()
		return nil, fmt.Errorf("process: starting `%s`: %w", shown(cmd), err)
	}
	_ = stdinRead.Close()
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writeInput(stdinWrite, input)
	}()
	state, waitErr := waitCommand(cmd, Limit(defaultTimeout))
	deadline := time.Now().Add(captureExitGrace)
	select {
	case <-writerDone:
	case <-time.After(time.Until(deadline)):
		killProcessGroup(cmd.Process.Pid)
	}
	return state, waitErr
}

// waitCommand waits for a started command under limit and reaps it. Non-zero
// exits are outcomes (the ProcessState records them); timeout, wait failure
// and timeout cleanup are errors.
func waitCommand(cmd *exec.Cmd, limit time.Duration) (*os.ProcessState, error) {
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	var waitErr error
	if limit > 0 {
		timer := time.NewTimer(limit)
		select {
		case waitErr = <-waitCh:
			timer.Stop()
		case <-timer.C:
			killProcessGroup(cmd.Process.Pid)
			<-waitCh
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
			killProcessGroup(cmd.Process.Pid)
			return nil, fmt.Errorf("process: waiting for `%s`: %w", shown(cmd), waitErr)
		}
	}
	return cmd.ProcessState, nil
}
