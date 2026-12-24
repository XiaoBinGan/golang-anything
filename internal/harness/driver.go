package harness

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// This file ports the driver-side half of upstream src/harness.rs that the
// Node bench driver uses: the sealed input and output, the random result key
// that binds them, the scratch working directory, and clearing stale timings.
// The drivers themselves and the JSON they produce remain outside this
// package; these helpers run one driver and accept its report only when it is
// sealed with the key this invocation generated.

// workDir is the crate-local folder the drivers must not write into. The port
// spells the tool's name with the port's name, as the rest of the Go crate
// layout does.
const workDir = ".golang-anything"

var resultKeyFallback uint64

// freshResultRun distinguishes result paths made in the same process. It is
// not a security token; the path only keeps one run from reading another's
// report.
var freshResultRun atomic.Uint64

// ResultKey returns a fresh key for one driver invocation. The driver receives
// it in its input and seals its report with it, so a file left by an earlier
// run or written by a port outside the driver is refused. It is upstream's
// result_key: 128 bits of randomness rendered as 32 lowercase hex digits.
func ResultKey() string {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		// The key needs to be unpredictable to the port under test, not to
		// guard a secret. Keep two runs from sharing a key even where the
		// system random source is unavailable.
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d-%d-%d", time.Now().UnixNano(), os.Getpid(), atomic.AddUint64(&resultKeyFallback, 1))))
		copy(key[:], sum[:16])
	}
	return hex.EncodeToString(key[:])
}

// SealedReport returns the report from text when its first line is the SHA-256
// of key + report + key, in lowercase hex. An unsealed or altered report is
// refused. It is upstream's sealed_report.
func SealedReport(text, key string) (string, bool) {
	seal, report, ok := strings.Cut(text, "\n")
	if !ok {
		return "", false
	}
	digest := sha256.Sum256([]byte(key + report + key))
	if seal != hex.EncodeToString(digest[:]) {
		return "", false
	}
	return report, true
}

// DriverInput builds one driver's standard input: the JSON settings object
// with size set to len(text), a newline, then the cases text unchanged. The
// size is in bytes, as upstream's Value::String length is. settings is updated
// in place, as upstream's `mut settings` is. It is upstream's driver_input.
func DriverInput(settings map[string]any, text string) ([]byte, error) {
	if settings == nil {
		return nil, errors.New("driver input settings must be a JSON object")
	}
	settings["size"] = len(text)
	var head bytes.Buffer
	enc := json.NewEncoder(&head)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(settings); err != nil {
		return nil, fmt.Errorf("encoding driver input settings: %w", err)
	}
	// Encode appends the newline that separates the settings from the cases.
	input := head.Bytes()
	return append(input, text...), nil
}

// ClearBenchTimings removes the timings a previous run left at out, so a run
// that ends before writing its own cannot be read as having written them. A
// missing file is no error; another failure keeps upstream's explanation.
// It is upstream's clear_bench_timings.
func ClearBenchTimings(out string) error {
	switch err := os.Remove(out); {
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("cannot remove the timings of an earlier run at %s: %w", out, err)
	}
}

// FreshResult returns a path no earlier run used for this result stem. It also
// removes the plain stem.json and stale stem-*.json files, so a driver that
// ends the process before writing its verdict leaves no earlier report for
// this run to accept. Results touched in the last ten minutes are kept: another
// operation on the same crate may be writing them now.
//
// A missing work folder is created, and an unreadable one does not prevent a
// fresh path from being returned. It is the Go form of upstream's fresh_result.
func FreshResult(crateDir, stem string) (string, error) {
	work := filepath.Join(crateDir, workDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return "", err
	}
	own := stem + ".json"
	prefix := stem + "-"
	if entries, err := os.ReadDir(work); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			old := false
			if info, err := entry.Info(); err == nil {
				old = time.Since(info.ModTime()) > 10*time.Minute
			}
			if name == own || old && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json") {
				_ = os.Remove(filepath.Join(work, name))
			}
		}
	}
	nanos := uint64(time.Now().UnixNano())
	count := freshResultRun.Add(1)
	return filepath.Join(work, fmt.Sprintf("%s-%x-%x-%d.json", stem, os.Getpid(), nanos, count)), nil
}

// ScratchCwd gives cmd an empty working directory when it has none and returns
// the function that removes it. A command that already names a directory keeps
// it, and its cleanup does nothing. It is upstream's scratch_cwd and Scratch.
func ScratchCwd(cmd *exec.Cmd) (func(), error) {
	if cmd.Dir != "" {
		return func() {}, nil
	}
	dir, err := os.MkdirTemp("", "golang-anything-unit-")
	if err != nil {
		return nil, err
	}
	cmd.Dir = dir
	var once sync.Once
	return func() { once.Do(func() { _ = os.RemoveAll(dir) }) }, nil
}

// RunBenchDriver runs one bench driver command with input on its standard
// input, then returns the report it sealed in out under key. A command that
// fails reports the last 25 lines of its standard error. A missing or
// unsealed report is refused with upstream's explanation that the port must
// not write in the work folder. It is upstream's run_bench_driver.
func RunBenchDriver(cmd *exec.Cmd, what string, input []byte, key, out string) (string, error) {
	cleanup, err := ScratchCwd(cmd)
	if err != nil {
		return "", err
	}
	defer cleanup()

	// Upstream runs the driver through process::output_with_input: input on a
	// pipe, the last MiB of each stream retained, and no time limit unless
	// the command-timeout variable sets one. A driver that prints more than
	// the buffer holds must not be able to make the failure message unbounded.
	captured, err := process.RunOutputWithInput(cmd, input, 0)
	if err != nil {
		return "", err
	}
	if !captured.Success() {
		status := "exit status unknown"
		if captured.Status != nil {
			status = captured.Status.String()
		}
		return "", fmt.Errorf("%s failed (%s):\n%s", what, status, strings.Join(lastStderrLines(captured.StderrText(), 25), "\n"))
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		return "", fmt.Errorf("the bench driver wrote no timings to %s: %w", out, err)
	}
	report, ok := SealedReport(string(raw), key)
	if !ok {
		return "", fmt.Errorf(
			"the timings of %s are not the ones its driver wrote, so nothing was timed. The port must not write in %s",
			what, workDir)
	}
	return report, nil
}

// lastStderrLines returns the final n lines of s, using the same line breaking
// as Rust's str::lines: a final terminator does not start an empty line, and
// each CRLF's carriage return belongs to the line ending. It is the slice of
// lines upstream keeps from a failed driver's standard error.
func lastStderrLines(s string, n int) []string {
	if s == "" || n <= 0 {
		return nil
	}
	terminated := strings.HasSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	if terminated {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		if terminated || i < len(lines)-1 {
			lines[i] = strings.TrimSuffix(lines[i], "\r")
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
