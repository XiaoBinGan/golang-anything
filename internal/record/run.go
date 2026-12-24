package record

import (
	"io"
	"os"
	"os/exec"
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
