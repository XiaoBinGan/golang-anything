// Package diff compares the original's recorded answers with the port's.
//
// Numbers compare with a tolerance, object key order does not matter, and a missing function is a
// mismatch rather than a skip: a half-ported unit must not read as done.
package diff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/mismatch"
	"github.com/XiaoBinGan/golang-anything/internal/pin"
	"github.com/XiaoBinGan/golang-anything/internal/process"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	tolpkg "github.com/XiaoBinGan/golang-anything/internal/tolerance"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
	"github.com/XiaoBinGan/golang-anything/internal/wire"
)

// Options is one diff run.
type Options struct {
	CrateDir  string
	Tolerance float64
	Shown     int
	// Messages compares full error messages instead of only the error class.
	Messages bool
	// IgnoreKnown lists every mismatch even when known-failures.txt lists it.
	IgnoreKnown bool
	// Functions limits comparison to these function/class names (diff --fn).
	Functions []string
	// KnownDiffs snapshots known-diffs.jsonl before the port runs. Nil asks for the file to
	// be read when comparing; a non-nil slice (even empty) is the reviewed permission frozen
	// before replay, so a port cannot write its own approval while it runs.
	KnownDiffs []map[string]any
}

// Mismatch is one case whose two answers differ, with the first difference found.
type Mismatch struct {
	Fn       string `json:"fn"`
	Args     []any  `json:"args"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
	Why      string `json:"why"`
}

// Outcome is what `diff` prints.
type Outcome struct {
	Cases     int        `json:"cases"`
	Matched   int        `json:"matched"`
	Missing   []string   `json:"missing"`
	Mismatch  []Mismatch `json:"mismatches"`
	Truncated bool       `json:"truncated"`
	// ErrorCases counts, per function, the recorded cases that raised: an error path with none of
	// these is a path nobody proved.
	ErrorCases map[string]int `json:"error_cases,omitempty"`
	// Cases counts, per function, the recorded cases: an export with none of these is a port nothing
	// ever asked a question about.
	PerFn map[string]int `json:"cases_by_fn,omitempty"`
	// MatchedByFn counts, per function, the recorded cases the port answered like the original.
	// Report uses it to leave a failing function's timing out of the verdict instead of
	// publishing the cost of a panic or a missing port as if it were the work.
	MatchedByFn map[string]int `json:"matched_by_fn,omitempty"`
	// KnownFailing counts failures listed in known-failures.txt.
	KnownFailing int `json:"known_failing,omitempty"`
	// Fixed lists listed failures that now pass or are absent; gate still rejects them.
	Fixed []knownfailures.Fixed `json:"fixed_known_failures,omitempty"`
	// Accepted counts cases a known-diffs.jsonl entry accepts as intentional and counts in
	// Matched, so an outcome can say how many matches were accepted rather than exact.
	Accepted int `json:"accepted,omitempty"`
	// StaleKnown lists known-diffs.jsonl entries no mismatch matched any more. A stale entry is
	// an exception that no longer applies, not a pass.
	StaleKnown []map[string]any `json:"stale_known,omitempty"`
	// Groups summarizes the distinct remaining differences, most cases first. Report lists the
	// first five. It is built from every mismatch, before the display list is truncated.
	Groups []Group `json:"groups,omitempty"`
}

// Passed is the sentence `gate` and a person both want.
func (o Outcome) Passed() bool {
	return len(o.Missing) == 0 && len(o.Fixed) == 0 && o.Matched+o.KnownFailing == o.Cases && o.Cases > 0
}

// Run builds nothing: it runs the generated driver over the recorded cases and compares.
func Run(opts Options) (Outcome, error) {
	recorded, err := cases.Read(filepath.Join(opts.CrateDir, "cases.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return Outcome{}, fmt.Errorf("no cases.jsonl in %s (run `golang-anything record` first)", opts.CrateDir)
		}
		return Outcome{}, fmt.Errorf("no cases to compare: %w", err)
	}
	if len(opts.Functions) > 0 {
		want := map[string]bool{}
		for _, fn := range opts.Functions {
			want[strings.TrimSpace(fn)] = true
		}
		selected := recorded[:0]
		for _, c := range recorded {
			if want[c.Fn] {
				selected = append(selected, c)
			}
		}
		recorded = selected
	}
	if len(recorded) == 0 {
		if len(opts.Functions) > 0 {
			return Outcome{}, fmt.Errorf("no recorded cases of %s to compare; record some with `golang-anything record`", strings.Join(opts.Functions, ", "))
		}
		return Outcome{}, fmt.Errorf("no recorded cases to compare; run `golang-anything record` first")
	}
	// The reviewed permission is part of what this run checks, like the recording itself:
	// freeze it before the port can run and write its own approval.
	if opts.KnownDiffs == nil {
		opts.KnownDiffs, err = recording.KnownDiffs(opts.CrateDir)
		if err != nil {
			return Outcome{}, err
		}
	}
	answers, err := runDriver(opts.CrateDir)
	if err != nil {
		return Outcome{}, err
	}
	return CompareOutcome(opts.CrateDir, recorded, answers, opts)
}

// CompareOutcome compares the recorded cases with answers produced by any driver:
// the host driver, an Android JVM driver over adb, or another bounded transport.
// opts.CrateDir supplies known-failures.txt, so every transport keeps the same
// matching, error-path, missing-port and known-difference rules.
func CompareOutcome(crateDir string, recorded, answers []cases.Case, opts Options) (Outcome, error) {
	opts.CrateDir = crateDir
	tolerance := opts.Tolerance
	if tolerance <= 0 {
		tolerance = 1e-9
	}
	shown := opts.Shown
	if shown <= 0 {
		shown = 20
	}
	// Join the two sides by the call itself, not by position: a driver that skips a line (or a
	// cases file a person edited) must not shift every comparison after it.
	byCall := map[string]cases.Case{}
	for _, a := range answers {
		byCall[callKey(a.Fn, a.Args, a.Kwargs)] = a
	}
	out := Outcome{
		Cases:       len(recorded),
		ErrorCases:  map[string]int{},
		PerFn:       map[string]int{},
		MatchedByFn: map[string]int{},
	}
	knownEntries, err := knownfailures.Read(opts.CrateDir)
	if err != nil {
		return Outcome{}, fmt.Errorf("known-failures.txt: %w", err)
	}
	if opts.IgnoreKnown {
		knownEntries = nil
	}
	var rawMismatches []map[string]any
	var allMismatches []Mismatch
	knownIndex := map[string]int{}
	for i, e := range knownEntries {
		knownIndex[e.Name+" "+e.Case] = i
	}
	usedKnown := make([]bool, len(knownEntries))
	for _, want := range recorded {
		if Raised(want) {
			out.ErrorCases[want.Fn]++
		}
		out.PerFn[want.Fn]++
	}
	missing := map[string]bool{}
	for _, want := range recorded {
		got, ok := byCall[callKey(want.Fn, want.Args, want.Kwargs)]
		if !ok {
			got = cases.Case{Fn: want.Fn, Err: "the driver did not answer this case"}
		}
		if strings.HasPrefix(got.Err, "not ported: ") || strings.Contains(got.Err, "not implemented: port ") {
			missing[want.Fn] = true
		}
		if why := sameWith(want, got, tolerance, opts.Messages); why == "" {
			out.Matched++
			out.MatchedByFn[want.Fn]++
			continue
		} else if idx, ok := knownIndex[want.Fn+" "+mismatch.Hash(want.Args)]; ok {
			out.KnownFailing++
			usedKnown[idx] = true
		} else {
			index := len(allMismatches)
			m := Mismatch{
				Fn:       want.Fn,
				Args:     want.Args,
				Expected: show(want),
				Got:      show(got),
				Why:      why,
			}
			allMismatches = append(allMismatches, m)
			rawMismatches = append(rawMismatches, map[string]any{
				"fn":       want.Fn,
				"args":     want.RawArgs(),
				"expected": want.RawResult(),
				"actual":   got.RawResult(),
				"_index":   index,
			})
		}
	}
	keys := make([]string, 0, len(missing))
	for fn := range missing {
		keys = append(keys, fn)
	}
	sort.Strings(keys)
	out.Missing = keys
	// Known differences apply to every mismatch, before the display list is cut to `shown`:
	// accepting a call the terminal never printed must still work, and it must count as a pass.
	// A missing export is not a reviewed result and cannot be accepted.
	entries := opts.KnownDiffs
	if entries == nil {
		entries, err = recording.KnownDiffs(opts.CrateDir)
		if err != nil {
			return Outcome{}, err
		}
	}
	if len(entries) > 0 {
		applied := recording.ApplyKnown(recording.DiffOutcome{
			Total:      out.Cases,
			Passed:     out.Matched,
			Failed:     len(rawMismatches),
			Missing:    out.Missing,
			Mismatches: rawMismatches,
		}, entries)
		out.Matched = applied.Passed
		out.Accepted = applied.Accepted
		out.StaleKnown = applied.StaleKnown
		remaining := make([]Mismatch, 0, len(applied.Mismatches))
		for _, raw := range applied.Mismatches {
			index, ok := raw["_index"].(int)
			if !ok || index < 0 || index >= len(allMismatches) {
				return Outcome{}, fmt.Errorf("known-diffs.jsonl: internal mismatch index is missing")
			}
			remaining = append(remaining, allMismatches[index])
		}
		allMismatches = remaining
	}
	groups := newGroupBuilder()
	for _, m := range allMismatches {
		groups.add(m)
	}
	for i, m := range allMismatches {
		if i >= shown {
			out.Truncated = true
			break
		}
		out.Mismatch = append(out.Mismatch, m)
	}
	out.Groups = groups.finish()
	for i, e := range knownEntries {
		if !usedKnown[i] {
			out.Fixed = append(out.Fixed, knownfailures.Fixed{Line: e.Line, Entry: e.Written})
		}
	}
	return out, nil
}

// Raised reports whether a recorded case's answer is a failure: an error or a panic. Upstream's
// error_paths::recorded_errors counts both keys, so a recorded panic proves its error path was
// reached just as a recorded error does.
func Raised(c cases.Case) bool { return c.Err != "" || c.Panic != "" }

// CallKey identifies one call: the function and its arguments, as JSON.
//
// Exported because fuzz had its own copy and the copy drifted: the zero-argument fix landed in one and
// not in the other, and the two then disagreed about whether a driver had answered.
func CallKey(fn string, args []any, kwargs ...map[string]any) string {
	return callKey(fn, args, kwargs...)
}

// callKey identifies one call: the function, its positional arguments, and its keyword arguments
// when it has any. Keyword-only parameters can share positional arguments and still be different
// calls (Python's pick(flag, *, a, b) is one), so omitting kwargs merged them.
func callKey(fn string, args []any, kwargs ...map[string]any) string {
	// A call with no arguments arrives two ways: `"args":[]` from the recorder and no `args` at all from
	// a driver that omits the empty field. Marshalling nil and []any{} gives "null" and "[]", so a
	// function with no parameters never joined its own answer — and this fixture was the first crate to
	// have one.
	base := fn + "|[]"
	if len(args) > 0 {
		b, err := json.Marshal(args)
		if err != nil {
			return fn
		}
		base = fn + "|" + string(b)
	}
	if len(kwargs) > 0 && len(kwargs[0]) > 0 {
		b, err := json.Marshal(kwargs[0])
		if err == nil {
			return base + "|" + string(b)
		}
	}
	return base
}

// RunDriver answers a cases file with the port's driver, for the commands that generate their own calls.
func RunDriver(crateDir string) ([]cases.Case, error) { return runDriver(crateDir) }

// Compare is Same, exported for the commands that compare outside a full diff (fuzz, shadow replay).
func Compare(want, got cases.Case, tolerance float64) string {
	return same(want, got, tolerance)
}

// runDriver executes the generated Go driver in the crate folder.
func runDriver(crateDir string) ([]cases.Case, error) {
	return runDriverMode(crateDir, false)
}

// runDriverMode is runDriver with an optional sealed, reusable build for callers that run the same
// generated driver repeatedly, such as fuzz. Without it the command is always `go run` from source.
func runDriverMode(crateDir string, cached bool) ([]cases.Case, error) {
	out := filepath.Join(crateDir, "work", "answers.jsonl")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return nil, err
	}
	// The driver runs with the crate as its working directory, so both paths must be absolute.
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, err
	}
	// No port.go means there is nothing to compare. Running the last driver binary would answer for code
	// that is no longer in the crate, and a person would read that as a result.
	if _, err := os.Stat(filepath.Join(abs, "port.go")); err != nil {
		return nil, fmt.Errorf("%s has no port.go: the crate has nothing to compare", crateDir)
	}
	if _, err := os.Stat(filepath.Join(abs, "answer.go")); err != nil {
		// scaffold writes cmd/godriver, but answer.go (port.DecodeArgs, port.Undefined, mark) is bridge's
		// output. Without it the build failed with "undefined: port.Undefined", which reads like a bug
		// in the generated driver rather than a missing step.
		return nil, fmt.Errorf("%s has no answer.go yet: run `golang-anything bridge %s` once (it writes the driver's helpers)", crateDir, crateDir)
	}
	// The driver reads a private copy of the recording checked here, not the live file: a port
	// can edit cases.jsonl while it runs, and the answers must be compared against the bytes
	// this run verified, not whatever is on disk when the driver gets to it.
	casesPath := filepath.Join(abs, "cases.jsonl")
	snapshot, err := os.ReadFile(casesPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no cases.jsonl in %s (run `golang-anything record` first)", crateDir)
		}
		return nil, fmt.Errorf("reading %s: %w", casesPath, err)
	}
	replayDir, err := os.MkdirTemp(filepath.Join(abs, "work"), "replay-input-")
	if err != nil {
		return nil, fmt.Errorf("preparing the replay input: %w", err)
	}
	defer os.RemoveAll(replayDir)
	input := filepath.Join(replayDir, "cases.jsonl")
	if err := os.WriteFile(input, snapshot, 0o600); err != nil {
		return nil, fmt.Errorf("preparing the replay input: %w", err)
	}
	// A verdict from an earlier run must not stand in for this one when the port ends the
	// process before the driver writes its own result.
	out = filepath.Join(abs, "work", "answers.jsonl")
	if err := os.Remove(out); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("clearing the previous driver result: %w", err)
	}
	// Build the driver only when the content-addressed cache has no executable for the current
	// sources. Gate and fuzz call this several times in one run, and `go run` paid the Go command's
	// startup/compile path on every call. A changed source changes the key, so a prebuilt binary
	// with a familiar filename can never answer for a different port.
	cmd, err := driverExecutionCommand(abs)
	if err != nil {
		return nil, err
	}
	cmd.Args = append(cmd.Args, input, out)
	cmd.Dir = abs
	if p, err := pin.Load(abs); err != nil {
		return nil, err
	} else if p != nil {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = pin.ApplyEnviron(env, p)
	}
	// The watchdog reads the index the generated driver writes as it starts each case. A port
	// that loops on one input is stopped there instead of holding the whole run open; the error
	// names the call, and the partial answers are never compared.
	progress := filepath.Join(abs, "work", "diff-progress")
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(env,
		process.ProgressEnv+"="+progress,
		process.UpstreamProgressEnv+"="+progress,
	)
	perCase := process.CaseTimeout(10 * time.Second)
	watched, err := process.RunOutputWatched(cmd, nil, progress, perCase)
	if err != nil {
		return nil, err
	}
	if watched.Stuck {
		return nil, stuckDriverError(abs, watched.StuckIndex, perCase)
	}
	if watched.Done == nil {
		return nil, fmt.Errorf("the port's driver stopped without an exit status")
	}
	if !watched.Done.Success() {
		exitErr := &exec.ExitError{ProcessState: watched.Done.Status}
		tail := strings.TrimSpace(string(watched.Done.Stderr))
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		if tail != "" {
			return nil, fmt.Errorf("the port's driver failed: %w%s\n%s", exitErr, goHint(exitErr), tail)
		}
		return nil, fmt.Errorf("the port's driver failed: %w%s", exitErr, goHint(exitErr))
	}
	// The driver may edit its input; the bytes checked for the verdict must be the ones written
	// here. The live recording must also be unchanged after the run, or this verdict describes
	// a different recording than the one the crate now holds.
	kept, err := os.ReadFile(input)
	if err != nil || !bytes.Equal(kept, snapshot) {
		return nil, fmt.Errorf("private replay input changed while diff was running; rerun `golang-anything diff %s`", crateDir)
	}
	live, err := os.ReadFile(casesPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s after diff: %w", casesPath, err)
	}
	if !bytes.Equal(live, snapshot) {
		return nil, fmt.Errorf("cases.jsonl changed while diff was running; rerun `golang-anything diff %s`", crateDir)
	}
	answers, err := cases.Read(out)
	if err != nil {
		return nil, fmt.Errorf("the port's driver wrote no result this run, so nothing was compared. The port probably ended the process (exit, abort) before the driver finished; run `golang-anything diff %s` again after fixing it: %w", crateDir, err)
	}
	if len(answers) == 0 && countRecordedCases(snapshot) > 0 {
		return nil, fmt.Errorf("the port's driver wrote no result this run, so nothing was compared. The port probably ended the process (exit, abort) before the driver finished; run `golang-anything diff %s` again after fixing it", crateDir)
	}
	return answers, nil
}

// countRecordedCases counts the non-blank lines in a recording snapshot without parsing it.
func countRecordedCases(raw []byte) int {
	n := 0
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			n++
		}
	}
	return n
}

// stuckDriverError names the case a per-case timeout stopped, so a person knows which input
// loops without rerunning the whole recording.
func stuckDriverError(crateDir string, index int, timeout time.Duration) error {
	recorded, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		recorded = nil
	}
	name, shown := "?", ""
	if index >= 0 && index < len(recorded) {
		c := recorded[index]
		name = c.Fn
		shown = fmt.Sprintf("%s(%s)", c.Fn, argsText(c.Args))
		if raw := c.RawLine(); len(raw) > 0 {
			shown = string(raw)
		}
		shown = clip(shown, 400)
	}
	message := fmt.Sprintf(
		"case %d of %d (`%s`) was still running after %ss and diff was stopped: the port loops on it, or is far slower on it than the original",
		index+1, len(recorded), name, process.SecondsText(timeout),
	)
	if shown != "" {
		message += ". The case:\n" + shown
	}
	return fmt.Errorf("%s. Set %s or %s (seconds) to allow longer.",
		message, process.CaseTimeoutEnv, process.UpstreamCaseTimeoutEnv)
}

func argsText(args []any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		return "..."
	}
	if len(raw) < 2 {
		return ""
	}
	return string(raw[1 : len(raw)-1])
}

// same returns "" when the two answers agree, or the first difference it finds.
func same(want, got cases.Case, tolerance float64) string {
	return sameWith(want, got, tolerance, false)
}

func sameWith(want, got cases.Case, tolerance float64, messages bool) string {
	switch {
	case want.Err != "" && got.Err != "":
		if messages {
			if want.Err == got.Err {
				return ""
			}
			return "error message"
		}
		if errorKind(want.Err) == errorKind(got.Err) {
			return ""
		}
		return "error type"
	case want.Err != "" && got.Panic != "":
		// A Go panic where the original raised: the bridge reports it, and the kind must match.
		if errorKind(want.Err) == trimPanic(got.Panic) {
			return ""
		}
		return "error type (from a panic)"
	case want.Err != "" || got.Err != "" || got.Panic != "":
		return "one side failed and the other did not"
	}
	return compare("", wire.Decode(want.Ok), wire.Decode(got.Ok), tolerance)
}

func errorKind(msg string) string {
	if i := strings.Index(msg, ":"); i > 0 {
		return strings.TrimSpace(msg[:i])
	}
	return strings.TrimSpace(msg)
}

func trimPanic(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.Index(text, ":"); i > 0 {
		return strings.TrimSpace(text[:i])
	}
	return text
}

// compare walks both values; `path` names where the difference is.
func compare(path string, want, got any, tolerance float64) string {
	at := func() string {
		if path == "" {
			return "the answer"
		}
		return path
	}
	switch w := want.(type) {
	case nil:
		if got != nil {
			return at() + " is null on one side"
		}
		return ""
	case bool:
		g, ok := got.(bool)
		if !ok || g != w {
			return at() + " is a boolean on one side"
		}
		return ""
	case float64:
		g, ok := asFloat(got)
		if !ok {
			return at() + " is a number on one side"
		}
		// -0 and 0 are the same number in arithmetic and different values in JavaScript, which is why the
		// wire carries a marker for one of them: comparing them as equal let a port that lost the sign pass
		// every case, and only the canonical form in check could tell.
		if w == 0 && g == 0 && math.Signbit(w) != math.Signbit(g) {
			return at() + " differs in sign of zero"
		}
		if w == g || (math.IsNaN(w) && math.IsNaN(g)) {
			return ""
		}
		if tolpkg.Near(w, g, tolerance) {
			return ""
		}
		return at() + " differs"
	case string:
		switch g := got.(type) {
		case string:
			if g != w {
				return at() + " differs as text"
			}
			return ""
		case wire.UTF16:
			// The other side had to spell the same text as code units: compare them.
			if string(utf16.Decode(g)) != w {
				return at() + " differs as text"
			}
			return ""
		}
		return at() + " is text on one side"
	case wire.UTF16:
		switch g := got.(type) {
		case wire.UTF16:
			if len(g) != len(w) {
				return fmt.Sprintf("%s has %d code units on one side, %d on the other", at(), len(w), len(g))
			}
			for i := range w {
				if g[i] != w[i] {
					return at() + " differs at a code unit"
				}
			}
			return ""
		case string:
			if string(utf16.Decode(w)) != g {
				return at() + " differs as text"
			}
			return ""
		}
		return at() + " is UTF-16 units on one side"
	case []any:
		g, ok := got.([]any)
		if !ok {
			return at() + " is an array on one side"
		}
		if len(g) != len(w) {
			return fmt.Sprintf("%s has %d elements on one side, %d on the other", at(), len(w), len(g))
		}
		for i := range w {
			if why := compare(fmt.Sprintf("%s[%d]", path, i), w[i], g[i], tolerance); why != "" {
				return why
			}
		}
		return ""
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return at() + " is an object on one side"
		}
		// Key order is not part of the answer; the sets must match.
		for k := range w {
			if _, ok := g[k]; !ok {
				return fmt.Sprintf("%s has no key %q", at(), k)
			}
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				return fmt.Sprintf("%s has an extra key %q", at(), k)
			}
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if why := compare(path+"."+k, w[k], g[k], tolerance); why != "" {
				return why
			}
		}
		return ""
	}
	return at() + " differs"
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// show renders one answer as the message a person reads.
func show(c cases.Case) string {
	switch {
	case c.Err != "":
		return clip("error "+c.Err, shownBytes)
	case c.Panic != "":
		return clip("panic "+c.Panic, shownBytes)
	}
	b, err := json.Marshal(c.Ok)
	if err != nil {
		return clip(fmt.Sprint(c.Ok), shownBytes)
	}
	return clip(string(b), shownBytes)
}

// shownBytes is how much of a value a mismatch prints. A recorded case can hold a 100,000-character
// string, and printing it in full turned one mismatch into 150 KB of terminal.
const shownBytes = 160

// clip shortens a value and says how much was left out, so the shape stays readable.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + fmt.Sprintf(" … (%d bytes more)", len(s)-limit)
}

// Markdown is the table `diff` prints under its summary.
func (o Outcome) Markdown() string {
	var b strings.Builder
	for _, m := range o.Mismatch {
		args, _ := json.Marshal(m.Args)
		// The arguments are clipped the same way the answers are: one 100,000-character string in a
		// recorded case otherwise prints a screenful per mismatch.
		fmt.Fprintf(&b, "- `%s(%s)`: expected %s, got %s (%s)\n",
			m.Fn, clip(string(args[1:len(args)-1]), shownBytes), m.Expected, m.Got, m.Why)
	}
	if o.Truncated {
		b.WriteString("- … more mismatches, not shown\n")
	}
	if len(o.Missing) > 0 {
		fmt.Fprintf(&b, "- kept in the original: %s\n", strings.Join(o.Missing, ", "))
	}
	return b.String()
}

// goHint adds the fix for the one toolchain problem this repository's own machine had: a GOROOT from
// one Go installation with a binary from another.
func goHint(err error) string {
	out, _ := exec.Command(toolchain.Go(), "env", "GOROOT").Output()
	root := strings.TrimSpace(string(out))
	if root == "" {
		return ""
	}
	if _, statErr := os.Stat(filepath.Join(root, "pkg", "tool")); statErr != nil {
		return " (go env GOROOT is " + root + ", which has no tool chain: install Go and set GOROOT to the " +
			"installation the `go` binary came from, e.g. export GOROOT=$(brew --prefix go)/libexec)"
	}
	return ""
}
