package record

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// runRecordCommand runs one recorder, compiler or probe command with bounded
// stdout/stderr tails while forwarding the streams to stdout/stderr. The
// caller's context (when the command has one) and the command timeout variable
// still bound the run; process group cleanup keeps descendants from holding the
// capture pipes open.
func runRecordCommand(cmd *exec.Cmd, stdout, stderr io.Writer, limit time.Duration) (*process.Output, error) {
	out, err := process.RunOutputTo(cmd, stdout, stderr, limit)
	if err != nil {
		return nil, err
	}
	if !out.Success() {
		return out, &exec.ExitError{ProcessState: out.Status}
	}
	return out, nil
}

// runRecordToStaged runs a recorder whose stdout is the cases file and writes
// that stream directly to staged. Only the bounded tail stays in memory. A
// failed or timed-out run removes the partial staged file so a reader cannot
// mistake it for a finished recording.
func runRecordToStaged(cmd *exec.Cmd, staged string, limit time.Duration) error {
	file, err := os.OpenFile(staged, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, runErr := runRecordCommand(cmd, file, os.Stderr, limit)
	closeErr := file.Close()
	if runErr != nil {
		_ = os.Remove(staged)
		return runErr
	}
	if closeErr != nil {
		_ = os.Remove(staged)
		return closeErr
	}
	return nil
}

// runRecordToStagedWatched is runRecordToStaged with a per-case watchdog. The Go recorder appends
// the index and name of each call it starts to progress; a call still running at the limit stops
// the recorder and names itself, instead of the whole script clock ending every later case too.
// The partial staged recording is removed on failure as in the unwatched path.
func runRecordToStagedWatched(cmd *exec.Cmd, staged, progress string, perCase time.Duration) error {
	watched, err := process.RunFileWatched(cmd, staged, progress, perCase)
	if err != nil {
		_ = os.Remove(staged)
		return err
	}
	if watched.Stuck {
		_ = os.Remove(staged)
		name := ""
		if raw, readErr := os.ReadFile(progress); readErr == nil {
			lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
			if len(lines) > 0 {
				fields := strings.Fields(lines[len(lines)-1])
				if len(fields) > 1 {
					name = fields[1]
				}
			}
		}
		what := fmt.Sprintf("case %d", watched.StuckIndex+1)
		if name != "" {
			what += " (`" + name + "`)"
		}
		return fmt.Errorf(
			"%s was still running after %ss and record was stopped: one generated Go case runs too long, so add real inputs with --inputs instead. Set %s or %s (seconds) to allow longer",
			what, process.SecondsText(perCase), process.CaseTimeoutEnv, process.UpstreamCaseTimeoutEnv,
		)
	}
	if watched.Done == nil {
		_ = os.Remove(staged)
		return fmt.Errorf("the Go recorder stopped without an exit status")
	}
	if !watched.Done.Success() {
		_ = os.Remove(staged)
		tail := strings.TrimSpace(string(watched.Done.Stderr))
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		if tail != "" {
			return fmt.Errorf("the Go recorder failed: %s\n%s", watched.Done.Status, tail)
		}
		return fmt.Errorf("the Go recorder failed: %s", watched.Done.Status)
	}
	return nil
}
