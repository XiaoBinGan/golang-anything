package record

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// recordFlagsEnv names the file a recorder reads to resume a recording after a
// per-case timeout. The file is JSON: {"from": N, "omit": [indices...]}. Cases
// before from are replayed to restore the original's state without recording;
// omitted inputs are not run again, and the first new line is for index from.
const recordFlagsEnv = "GOLANG_ANYTHING_RECORD_FLAGS"

type recordAttemptFlags struct {
	From int   `json:"from"`
	Omit []int `json:"omit"`
}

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

// runRecordToStagedRetry runs a recorder with the per-case watchdog and, when
// one input runs past the limit, keeps the lines written before it, leaves
// that input out and starts a fresh recorder for the remaining inputs. The
// fresh recorder replays the earlier inputs (without recording them) so its
// state is what one uninterrupted process would have had. It returns the
// input indices left out. newCmd must build a fresh, already prepared command
// for the output part path each time.
func runRecordToStagedRetry(ctx context.Context, staged, work string, perCase time.Duration, stdoutIsCases bool, newCmd func(part string) (*exec.Cmd, error)) ([]int, error) {
	flagsPath := filepath.Join(work, "record-flags.json")
	progressPath := filepath.Join(work, "record-progress")
	part := filepath.Join(work, "record-part.jsonl")
	out, err := os.OpenFile(staged, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		_ = out.Close()
		if !committed {
			_ = os.Remove(staged)
		}
	}()
	var omitted []int
	omitSet := map[int]bool{}
	from := 0
	for {
		if err := ctx.Err(); err != nil {
			return omitted, err
		}
		flags, err := json.Marshal(recordAttemptFlags{From: from, Omit: omitted})
		if err != nil {
			return omitted, err
		}
		if err := os.WriteFile(flagsPath, flags, 0o644); err != nil {
			return omitted, err
		}
		_ = os.Remove(part)
		cmd, err := newCmd(part)
		if err != nil {
			return omitted, err
		}
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = append(env,
			process.ProgressEnv+"="+progressPath,
			process.UpstreamProgressEnv+"="+progressPath,
			recordFlagsEnv+"="+flagsPath,
		)
		var watched process.Watched
		if stdoutIsCases {
			watched, err = process.RunFileWatched(cmd, part, progressPath, perCase)
		} else {
			// Script recorders write cases to the path argument. Their stdout is diagnostics,
			// which the old unwatched runner left on this process's stdout; sending it to the
			// part file would corrupt the recording.
			watched, err = process.RunOutputWatched(cmd, nil, progressPath, perCase)
		}
		if err != nil {
			return omitted, err
		}
		if watched.Stuck {
			if err := appendCompleteLines(out, part); err != nil {
				return omitted, err
			}
			index := watched.StuckIndex
			if index < from || omitSet[index] {
				return omitted, fmt.Errorf("recorder stopped on input %d after the recording had already moved past it", index)
			}
			omitSet[index] = true
			omitted = append(omitted, index)
			from = index + 1
			continue
		}
		if watched.Done == nil {
			return omitted, fmt.Errorf("recorder stopped without an exit status")
		}
		if len(watched.Done.Stdout) > 0 {
			_, _ = os.Stdout.Write(watched.Done.Stdout)
		}
		if len(watched.Done.Stderr) > 0 {
			_, _ = os.Stderr.Write(watched.Done.Stderr)
		}
		if err := appendCompleteLines(out, part); err != nil {
			return omitted, err
		}
		if !watched.Done.Success() {
			return omitted, &exec.ExitError{ProcessState: watched.Done.Status}
		}
		if err := out.Close(); err != nil {
			return omitted, err
		}
		committed = true
		return omitted, nil
	}
}

// appendCompleteLines appends the lines in part that reached a newline. A
// recorder killed during a write may have left a partial final line, which
// must not become part of the recording.
func appendCompleteLines(out io.Writer, part string) error {
	raw, err := os.ReadFile(part)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if end := bytes.LastIndexByte(raw, '\n'); end >= 0 {
		if _, err := out.Write(raw[:end+1]); err != nil {
			return err
		}
	}
	return nil
}

// cloneRecordCommand copies a prepared-argument command with a fresh output
// path and context. The returned command has no process attached yet.
func cloneRecordCommand(ctx context.Context, base *exec.Cmd, out string, outArg int) *exec.Cmd {
	args := append([]string(nil), base.Args...)
	if outArg >= 0 && outArg < len(args) {
		args[outArg] = out
	}
	cmd := exec.CommandContext(ctx, base.Path, args[1:]...)
	cmd.Args = args
	cmd.Env = append([]string(nil), base.Env...)
	if base.Env == nil {
		cmd.Env = nil
	}
	cmd.Dir = base.Dir
	return cmd
}
