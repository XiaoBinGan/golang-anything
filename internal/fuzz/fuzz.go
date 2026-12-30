// Package fuzz looks for the difference the recording missed.
//
// `record` proves what it generated and what a person supplied; `fuzz` throws fresh inputs at both
// sides from a new seed each run. A seed that found something is printed, so the finding is repeatable:
// `--seed 12345` regenerates exactly the same calls.
package fuzz

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/nodeflags"
	"github.com/XiaoBinGan/golang-anything/internal/pin"
	"github.com/XiaoBinGan/golang-anything/internal/pool"
	"github.com/XiaoBinGan/golang-anything/internal/process"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// Options is one fuzz run.
type Options struct {
	CrateDir string
	Count    int
	// CountSet distinguishes an explicit --cases 0 from the library default: zero generated
	// cases is then a valid request, not the old "fill in 50" fallback.
	CountSet bool
	Seed     int64
	// TimeBudget keeps starting rounds with the next seed until this much time has passed.
	// Zero (or negative) runs exactly one round. A round that starts before the budget expires
	// is always finished, so a tight budget still runs one complete round.
	TimeBudget time.Duration
	Keep       bool
	// KeepAll appends every fresh comparable case, not only mismatches (--keep=all).
	KeepAll       bool
	ResolveFrom   string
	NodeArgs      []string
	Sandbox       bool
	ExploreStates int
	ExploreDepth  int
	Tolerance     float64
	Shown         int
	// Generator is an external command whose JSONL stdout supplies the calls (`{"fn":...,"args":[...]}`).
	// It runs with GOLANG_ANYTHING_SEED/GOLANG_ANYTHING_CASES (and the upstream RUST_ANYTHING_
	// names) set to this run's seed and per-export count, so it can replay a run exactly.
	Generator []string
	// GeneratorCommand is the command line the user typed. Generator already holds its split
	// words; this keeps the original spelling (quotes included) for messages and replay hints.
	GeneratorCommand string
	// Journal replays the calls a shadow module journaled instead of generating inputs. Each call
	// runs twice through the original and is compared only when both answers agree. It cannot be
	// combined with Generator, Seed or TimeBudget.
	Journal string
	// Calls replaces the built-in generator with an already prepared held-out draw. Gate uses it
	// to combine fresh and perturbed calls in one pass. It cannot be combined with Journal,
	// Generator or TimeBudget.
	Calls []cases.Case
	// CaseKinds names each prepared call ("fresh", "explored" or "perturbed"), keyed by
	// diff.CallKey. Run fills HeldOut with per-kind totals and failures for gate.
	CaseKinds map[string]string
	// AcceptKnown holds call identities that known-diffs.json accepts. A mismatch whose call is
	// in this set counts as matched and accepted instead of failing the held-out check.
	AcceptKnown map[string]bool
}

// Result is what a run found.
type Result struct {
	Seed     int64           `json:"seed"`
	Rounds   int             `json:"rounds"`
	Calls    int             `json:"calls"`
	Matched  int             `json:"matched"`
	Mismatch []diff.Mismatch `json:"mismatches"`
	Kept     int             `json:"kept"`
	// Cases, Passed and Failed are the upstream JSON spellings of the same accounting: Cases
	// excludes calls the original skipped, and Failed is Cases-Passed. Calls and Matched stay for
	// the Go callers that already read them.
	Cases     int    `json:"cases"`
	Passed    int    `json:"passed"`
	Failed    int    `json:"failed"`
	Recording string `json:"recording,omitempty"`
	// Skipped counts the calls the original declined (too large, or out of time). A run that skipped
	// half of its calls is not a clean run, and the summary says so.
	Skipped int `json:"skipped,omitempty"`
	// Nondeterministic counts calls the original did not answer the same way in two observations:
	// they were not compared and cannot be kept.
	Nondeterministic int `json:"nondeterministic,omitempty"`
	// Dropped counts calls the original did not record in the first observation, so there was no
	// answer to observe a second time or compare.
	Dropped int `json:"dropped,omitempty"`
	// Journal is present only for a journal replay: what the file held, by what became of each call.
	Journal   *JournalCounts `json:"journal,omitempty"`
	Untouched []string       `json:"untouched"`
	// HeldOut is the per-kind accounting gate needs for a prepared held-out draw. It is not
	// part of fuzz's JSON contract.
	HeldOut *HeldOutRunCounts `json:"-"`
	// UsedKnown lists the known-diffs identities that explained a held-out mismatch. Gate keeps
	// those entries from being reported as stale.
	UsedKnown []string `json:"-"`
}

// HeldOutRunCounts separates the three held-out classes and counts which ones differed. Only
// inputs that received comparable answers are counted; skipped calls had no answer to compare.
type HeldOutRunCounts struct {
	Fresh           int
	FreshFailed     int
	Explored        int
	ExploredFailed  int
	Perturbed       int
	PerturbedFailed int
	Accepted        int
}

// Total is the number of comparable held-out inputs.
func (h *HeldOutRunCounts) Total() int {
	if h == nil {
		return 0
	}
	return h.Fresh + h.Explored + h.Perturbed
}

// Failed is the number of held-out inputs whose answers differed.
func (h *HeldOutRunCounts) Failed() int {
	if h == nil {
		return 0
	}
	return h.FreshFailed + h.ExploredFailed + h.PerturbedFailed
}

// addTotal records one comparable input in its class. A prepared draw always carries a kind;
// an unclassified call is the built-in fresh generator's default.
func (h *HeldOutRunCounts) addTotal(kind string) {
	switch kind {
	case HeldOutExplored:
		h.Explored++
	case HeldOutPerturbed:
		h.Perturbed++
	default:
		h.Fresh++
	}
}

// addFailure records a differing input in the same class its total was counted under.
func (h *HeldOutRunCounts) addFailure(kind string) {
	switch kind {
	case HeldOutExplored:
		h.ExploredFailed++
	case HeldOutPerturbed:
		h.PerturbedFailed++
	default:
		h.FreshFailed++
	}
}

// originalScript answers a list of calls on the original: the same wire markers the recorder uses.
const originalScript = `import { pathToFileURL } from 'node:url'
import { readFile, writeFile } from 'node:fs/promises'

const [unitPath, callsPath, outPath] = process.argv.slice(2)
const mod = await import(pathToFileURL(unitPath).href)
const calls = (await readFile(callsPath, 'utf8')).split('\n').filter(Boolean).map(JSON.parse)

const decode = v => {
  if (v === undefined) return { $undefined: true }
  if (typeof v === 'number' && Number.isNaN(v)) return { $number: 'NaN' }
  if (typeof v === 'number' && !Number.isFinite(v)) return { $number: v > 0 ? 'Infinity' : '-Infinity' }
  if (Object.is(v, -0)) return { $number: '-0' }
  if (typeof v === 'bigint') return { $bigint: v.toString() }
  if (typeof v === 'string' && !v.isWellFormed()) return { $utf16: [...Array(v.length)].map((_, i) => v.charCodeAt(i)) }
  if (Array.isArray(v)) return v.map(decode)
  if (v && typeof v === 'object') {
    const out = {}
    for (const k of Object.keys(v)) out[k] = decode(v[k])
    return out
  }
  return v
}

// MAX_BYTES and the deadline exist because an original can be asked for something enormous: repeat('abc',
// 1e9) took node to four gigabytes and the process died with a scavenge failure instead of an answer.
// A call that big is skipped for both sides, which keeps the comparison honest: neither is asked.
const MAX_BYTES = 64 * 1024
const started = performance.now()
const BUDGET_MS = Number(process.env.GOLANG_ANYTHING_FUZZ_BUDGET_MS || 120000)
const answers = []
for (const [index, c] of calls.entries()) {
  pinCase(index)
  if (performance.now() - started > BUDGET_MS) {
    answers.push({ fn: c.fn, args: c.args, skip: 'the workload ran out of time' })
    continue
  }
  try {
    const value = decode(mod[c.fn](...(c.args ?? [])))
    const size = JSON.stringify(value)?.length ?? 0
    if (size > MAX_BYTES) {
      answers.push({ fn: c.fn, args: c.args, skip: 'the answer is ' + size + ' bytes' })
      continue
    }
    answers.push({ fn: c.fn, args: c.args, ok: value })
  } catch (e) {
    const type = e && e.constructor ? e.constructor.name : 'Error'
    answers.push({ fn: c.fn, args: c.args, error: type + ': ' + String(e.message ?? e) })
  }
}
await writeFile(outPath, answers.map(a => JSON.stringify(a)).join('\n') + '\n')
`

// originalJSScript installs the pinned clock and PRNG before importing the JS/TS unit.
func originalJSScript() string { return pin.InjectJS(originalScript) }

// originalPythonScript installs the pinned clock and PRNG before importing the Python unit.
func originalPythonScript() string { return pin.InjectPython(pythonOriginal) }

// originalHarness is the original-side runner for one round. The command factory builds a fresh
// process for every observation: the same inputs are answered twice, and an answer the original
// does not reproduce is neither compared with the port nor kept in the recording.
type originalHarness struct {
	command func() *exec.Cmd
	// writesFile is true for harnesses that write the JSONL to their output-path argument instead of
	// printing it on stdout.
	writesFile bool
	env        []string
	// sandbox, when set, runs the original with no network and a read-only repository.
	sandbox *process.Sandbox
}

// answer runs the harness once and returns the JSONL it wrote or printed. A file-writing harness
// runs against a fresh output path every time, so a stale answer from the first run cannot be
// mistaken for the second run's answer.
func (h originalHarness) answer(outPath string, pinned *pin.Pin) ([]byte, error) {
	cmd := h.command()
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	if len(h.env) > 0 {
		env = append(append([]string{}, env...), h.env...)
	}
	if pinned != nil {
		env = pin.ApplyEnviron(env, pinned)
	}
	cmd.Env = env
	if h.sandbox != nil {
		if err := h.sandbox.Wrap(cmd, true); err != nil {
			return nil, fmt.Errorf("answering on the original: %w", err)
		}
	}
	cmd.Stderr = os.Stderr
	var stdout bytes.Buffer
	if h.writesFile {
		if err := os.Remove(outPath); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	} else {
		cmd.Stdout = &stdout
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("answering on the original: %w", err)
	}
	if h.writesFile {
		return os.ReadFile(outPath)
	}
	return stdout.Bytes(), nil
}

// queuedAnswers groups observations by call identity while preserving their order. A repeated
// call needs a repeated observation on each side; one answer cannot stand in for several calls.
func queuedAnswers(observations []cases.Case) map[string][]cases.Case {
	out := make(map[string][]cases.Case, len(observations))
	for _, c := range observations {
		key := diff.CallKey(c.Fn, c.Args, c.Kwargs)
		out[key] = append(out[key], c)
	}
	return out
}

// sameObservation reports whether two observations of the original agree under the same rules
// fuzz compares a port with the original: error classes and numeric tolerance, but the exact
// skip decision. Two observations that differ only where Compare would not are still stable.
func sameObservation(a, b cases.Case, tolerance float64) bool {
	if a.Skip != b.Skip {
		return false
	}
	if a.Skip != "" {
		return true
	}
	return diff.Compare(a, b, tolerance) == ""
}

// stableAnswers keeps only calls answered the same way in both original observations. A call the
// first observation did not record is dropped; a call the second observation lost or answered
// differently is nondeterministic. Both are left out of the comparison and can never be kept.
func stableAnswers(calls, first, second []cases.Case, tolerance float64) (want []cases.Case, nondeterministic, dropped int) {
	firstByCall := queuedAnswers(first)
	secondByCall := queuedAnswers(second)
	want = make([]cases.Case, 0, len(calls))
	for _, call := range calls {
		key := diff.CallKey(call.Fn, call.Args, call.Kwargs)
		one := firstByCall[key]
		if len(one) == 0 {
			dropped++
			continue
		}
		firstByCall[key] = one[1:]
		two := secondByCall[key]
		if len(two) == 0 {
			nondeterministic++
			continue
		}
		secondByCall[key] = two[1:]
		if !sameObservation(one[0], two[0], tolerance) {
			nondeterministic++
			continue
		}
		want = append(want, one[0])
	}
	return want, nondeterministic, dropped
}

// rustExport is the slice of a manifest export the Rust runner needs.
type rustExport struct {
	Params   []string `json:"params"`
	Returns  string   `json:"returns"`
	Receiver string   `json:"receiver"`
}

// roundOptions is the per-round half of a run: the public options plus the call identities
// already seen and the round's 1-based number.
type roundOptions struct {
	Options
	seen map[string]bool
	// Round is this round's 1-based number, written into kept cases as their source.
	Round int
}

// Run generates calls, answers them on both sides, and compares. With TimeBudget it starts
// another round from the next seed until the budget has passed or a round has nothing fresh.
func Run(opts Options) (Result, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	// A round overwrites cases.jsonl and work/answers.jsonl before putting them
	// back. Hold the crate's recording lock for the whole run so two fuzz runs
	// or a recording command cannot see those temporary files, and recover an
	// interrupted round before reading the recording.
	unlock, err := harness.LockRecording(dir)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	return runHoldingLock(opts, dir)
}

// RunHoldingLock is Run for a caller that already holds the crate's recording
// lock, such as gate across all its checks. It recovers an interrupted round
// before reading the recording and leaves the caller's lock alone.
func RunHoldingLock(opts Options) (Result, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	return runHoldingLock(opts, dir)
}

func runHoldingLock(opts Options, dir string) (Result, error) {
	if msg, err := putBackLocked(dir); err != nil {
		return Result{}, err
	} else if msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
	if opts.Sandbox {
		if _, err := process.SandboxReady(); err != nil {
			return Result{}, err
		}
	}
	if opts.Journal != "" && (len(opts.Generator) > 0 || opts.Seed != 0 || opts.TimeBudget > 0) {
		return Result{}, fmt.Errorf("`--journal` replays the calls a shadow journaled: it takes no `--generator`, `--seed` or `--time`")
	}
	if len(opts.Calls) > 0 && (opts.Journal != "" || len(opts.Generator) > 0 || opts.TimeBudget > 0) {
		return Result{}, fmt.Errorf("prepared held-out calls take no `--journal`, `--generator` or `--time`")
	}
	if opts.Count < 0 {
		return Result{}, fmt.Errorf("fuzz: --cases must be 0 or more")
	}
	if opts.CountSet && opts.Count == 0 {
		return Result{}, fmt.Errorf("fuzz: `--cases` must be at least 1")
	}
	if !opts.CountSet && opts.Count <= 0 {
		opts.Count = 50
	}
	seen := map[string]bool{}
	recorded, err := cases.Read(filepath.Join(dir, "cases.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	for _, c := range recorded {
		seen[diff.CallKey(c.Fn, c.Args, c.Kwargs)] = true
	}
	if opts.Journal != "" {
		// A journal is its own fixed input list: no seed, time budget or extra round.
		res, err := runRound(roundOptions{Options: opts, seen: seen})
		if err != nil {
			return Result{}, err
		}
		res.settle(dir)
		return res, nil
	}
	if opts.Seed == 0 {
		opts.Seed = rand.Int63()
		if opts.Seed == 0 {
			opts.Seed = 1 // keep zero meaning "random" at the public boundary only
		}
	}
	shown := opts.Shown
	if shown <= 0 {
		shown = 10
	}
	out := Result{Seed: opts.Seed}
	rounds, err := runRounds(opts.TimeBudget, time.Now, func(round int) (bool, error) {
		roundOpts := roundOptions{
			Options: opts,
			seen:    seen,
			Round:   round + 1,
		}
		roundOpts.Seed = opts.Seed + int64(round) // later rounds count up from the first seed
		res, err := runRound(roundOpts)
		if err != nil {
			return false, err
		}
		if res.Calls == 0 && res.Journal == nil && res.Nondeterministic == 0 && res.Dropped == 0 {
			// Nothing fresh this round ends the run; with a time budget the next seed has no more
			// inputs to add once the generator is exhausted. Gate's prepared calls are never empty.
			out.Untouched = append(out.Untouched, res.Untouched...)
			return true, nil
		}
		out.Calls += res.Calls
		out.Matched += res.Matched
		out.Skipped += res.Skipped
		out.Nondeterministic += res.Nondeterministic
		out.Dropped += res.Dropped
		out.Kept += res.Kept
		if res.HeldOut != nil {
			if out.HeldOut == nil {
				out.HeldOut = &HeldOutRunCounts{}
			}
			out.HeldOut.Fresh += res.HeldOut.Fresh
			out.HeldOut.FreshFailed += res.HeldOut.FreshFailed
			out.HeldOut.Explored += res.HeldOut.Explored
			out.HeldOut.ExploredFailed += res.HeldOut.ExploredFailed
			out.HeldOut.Perturbed += res.HeldOut.Perturbed
			out.HeldOut.PerturbedFailed += res.HeldOut.PerturbedFailed
			out.HeldOut.Accepted += res.HeldOut.Accepted
		}
		out.UsedKnown = append(out.UsedKnown, res.UsedKnown...)
		if room := shown - len(out.Mismatch); room > 0 {
			if len(res.Mismatch) > room {
				res.Mismatch = res.Mismatch[:room]
			}
			out.Mismatch = append(out.Mismatch, res.Mismatch...)
		}
		for _, name := range res.Untouched {
			if !contains(out.Untouched, name) {
				out.Untouched = append(out.Untouched, name)
			}
		}
		return false, nil
	})
	if err != nil {
		if rounds > 1 {
			return Result{}, fmt.Errorf("round %d failed: %w", rounds, err)
		}
		return Result{}, err
	}
	out.Rounds = rounds
	out.settle(dir)
	return out, nil
}

// settle fills the upstream-readable result totals and the recording path. Cases excludes calls
// the original declined, exactly as Failed = Cases-Passed.
func (res *Result) settle(dir string) {
	res.Cases = res.Calls - res.Skipped
	if res.Cases < 0 {
		res.Cases = 0
	}
	res.Passed = res.Matched
	if res.Passed > res.Cases {
		res.Passed = res.Cases
	}
	res.Failed = res.Cases - res.Passed
	res.Recording = filepath.Join(dir, "cases.jsonl")
}

// runRounds runs round 0, then, with a time budget, round 1 and upward until the budget has
// elapsed or a round reports that it had nothing fresh. The round that crosses the budget is
// never cut short. With no budget the loop runs exactly one round.
func runRounds(budget time.Duration, now func() time.Time, round func(int) (bool, error)) (int, error) {
	started := now()
	for n := 0; ; n++ {
		empty, err := round(n)
		if err != nil {
			return n + 1, err
		}
		if budget <= 0 {
			return n + 1, nil
		}
		if empty || !now().Before(started.Add(budget)) {
			return n + 1, nil
		}
	}
}

// runRound generates one round of calls, answers them on both sides, and compares.
func runRound(opts roundOptions) (result Result, err error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	m, err := readManifest(dir)
	if err != nil {
		return Result{}, err
	}
	if len(m.Exports) == 0 {
		return Result{}, fmt.Errorf("nothing to fuzz: the crate carries no export")
	}
	count := opts.Count
	if count <= 0 {
		count = 50
	}
	seed := opts.Seed
	if seed == 0 && opts.Journal == "" {
		seed = rand.Int63()
	}
	calls := make([]cases.Case, 0, count*len(m.Exports))
	var journal *JournalCounts
	if len(opts.Calls) > 0 {
		calls = append(calls, opts.Calls...)
	} else if opts.Journal != "" {
		exports := make(map[string]bool, len(m.Exports))
		for _, e := range m.Exports {
			exports[e.Name] = true
		}
		if opts.seen == nil {
			opts.seen = map[string]bool{}
		}
		var counts JournalCounts
		calls, counts, err = journalCalls(opts.Journal, exports, opts.seen)
		if err != nil {
			return Result{}, err
		}
		journal = &counts
	} else if len(opts.Generator) > 0 {
		exports := make(map[string]bool, len(m.Exports))
		for _, e := range m.Exports {
			exports[e.Name] = true
		}
		calls, err = runGeneratorFor(opts.Generator, opts.GeneratorCommand, seed, count, exports)
		if err != nil {
			return Result{}, err
		}
	} else {
		calls = generateBuiltInCalls(m, count, seed)
	}
	// Inputs the recording already holds are not fresh: neither generator nor the built-in one
	// asks either side about them again, and earlier rounds share the same seen set.
	rawCalls := len(calls)
	if journal == nil && opts.seen != nil && len(opts.Calls) == 0 {
		calls = freshCalls(calls, opts.seen)
	}
	if len(calls) == 0 {
		if journal != nil {
			out := Result{Seed: seed, Journal: journal}
			for _, e := range m.Exports {
				if e.Blocked != "" {
					out.Untouched = append(out.Untouched, e.Name)
				}
			}
			return out, nil
		}
		if rawCalls == 0 && len(opts.Generator) == 0 {
			return Result{}, fmt.Errorf("every export is blocked: there is nothing to fuzz")
		}
		// Every generated call was already in the recording. This is an exhausted run, not a
		// pass and not an error: the caller reports that there was nothing fresh to try.
		return Result{Seed: seed}, nil
	}
	root, err := planRoot(dir, m.Unit)
	if err != nil {
		return Result{}, err
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return Result{}, err
	}
	var sandbox *process.Sandbox
	if opts.Sandbox {
		scratch := filepath.Join(work, "fuzz-sandbox")
		if err := os.MkdirAll(scratch, 0o755); err != nil {
			return Result{}, err
		}
		writable := []string{work}
		for _, extra := range []string{filepath.Join(root, "target")} {
			if info, err := os.Stat(extra); err == nil && info.IsDir() {
				writable = append(writable, extra)
			}
		}
		sandbox = &process.Sandbox{ReadOnly: root, Scratch: scratch, Writable: writable}
	}

	callsPath := filepath.Join(work, "fuzz-calls.jsonl")
	if err := cases.Write(callsPath, calls); err != nil {
		return Result{}, err
	}
	hooksPath, err := record.WriteResolver(work)
	if err != nil {
		return Result{}, err
	}
	// The runner is per language, because the original has to be run by its own runtime: node for
	// TypeScript and JavaScript, ruby for Ruby. Python still has none, and says so rather than failing with
	// node's error.
	origOut := filepath.Join(work, "fuzz-original.jsonl")
	var runner *originalHarness
	switch {
	case strings.HasSuffix(m.Unit, ".rb"), strings.HasSuffix(m.Unit, ".rake"):
		script := filepath.Join(work, "fuzz-original.rb")
		if err := os.WriteFile(script, []byte(rubyOriginal), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command: func() *exec.Cmd {
				return exec.Command("ruby", script, filepath.Join(root, m.Unit), callsPath, origOut)
			},
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".rs"):
		// The Rust runner is generated source: a free function's calls are compiled in, since Rust has no
		// JSON in its stdlib. Types come from the manifest's raw Rust spellings (&str, bool, i64 ...).
		unitPath := filepath.Join(root, m.Unit)
		crateRoot := record.RustCrateRoot(unitPath)
		exports := map[string]struct {
			params   []string
			returns  string
			receiver string
		}{}
		for _, e := range m.Exports {
			exports[e.Name] = struct {
				params   []string
				returns  string
				receiver string
			}{e.Params, e.Returns, e.Receiver}
		}
		var rcalls []record.RustCall
		for _, c := range calls {
			e, ok := exports[c.Fn]
			if !ok || e.receiver != "" {
				continue // a method needs an instance the literal harness cannot build
			}
			rcalls = append(rcalls, record.RustCall{Fn: c.Fn, Path: c.Fn, Types: e.params, Returns: e.returns, Args: c.Args})
		}
		src, err := record.RustAnswersSource(unitPath, rcalls)
		if err != nil {
			return Result{}, err
		}
		if crateRoot != "" {
			// A unit inside a cargo crate needs the crate's dependencies: same cargo package the recorder
			// builds, different main.rs (the answers harness).
			dir := filepath.Join(crateRoot, ".golang-anything", "fuzz")
			if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
				return Result{}, err
			}
			manifest, err := record.RustHarnessManifest(crateRoot, unitPath, "ga-fuzz")
			if err != nil {
				return Result{}, err
			}
			if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte(manifest), 0o644); err != nil {
				return Result{}, err
			}
			if err := os.WriteFile(filepath.Join(dir, "src", "main.rs"), []byte(src), 0o644); err != nil {
				return Result{}, err
			}
			manifestPath := filepath.Join(dir, "Cargo.toml")
			runner = &originalHarness{command: func() *exec.Cmd {
				return exec.Command("cargo", "run", "--quiet", "--manifest-path", manifestPath)
			}}
		} else {
			harness := filepath.Join(work, "fuzz-original.rs")
			if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
				return Result{}, err
			}
			binary := filepath.Join(work, "fuzz-original-bin")
			build := exec.Command("rustc", "--edition", "2021", "-O", "-A", "warnings", "-o", binary, harness)
			build.Stderr = os.Stderr
			if err := build.Run(); err != nil {
				return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
			}
			runner = &originalHarness{command: func() *exec.Cmd { return exec.Command(binary) }}
		}
	case strings.HasSuffix(m.Unit, ".swift"):
		byFn := map[string][]string{}
		paths := map[string]string{}
		rets := map[string]string{}
		for _, e := range m.Exports {
			byFn[e.Name] = e.Params
			rets[e.Name] = e.Returns
			path := e.Name
			if e.Receiver != "" {
				path = e.Receiver + "." + e.Name
			}
			paths[e.Name] = path
		}
		// Swift's call-site labels live in the parsed parameters, not the manifest: re-read the unit.
		labels := map[string][]string{}
		if rep, err := analyze.Run(root); err == nil {
			for _, u := range rep.Units {
				if u.ID != m.Unit {
					continue
				}
				for _, e := range u.Exports {
					ls := make([]string, len(e.Params))
					for i, p := range e.Params {
						ls[i] = p.Label
					}
					labels[e.Name] = ls
				}
			}
		}
		src := swiftFuzzSource(calls, paths, byFn, labels, rets)
		dir := filepath.Join(work, "swiftfuzz")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Result{}, err
		}
		harness := filepath.Join(dir, "main.swift")
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Result{}, err
		}
		binary := filepath.Join(dir, "fuzz-bin")
		unitSwift := filepath.Join(root, m.Unit)
		sources := append([]string{"-O", unitSwift}, record.SwiftModuleSources(unitSwift)...)
		sources = append(sources, harness, "-o", binary)
		build := exec.Command("swiftc", sources...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
		}
		runner = &originalHarness{command: func() *exec.Cmd { return exec.Command(binary) }}
	case strings.HasSuffix(m.Unit, ".kt"), strings.HasSuffix(m.Unit, ".kts"):
		byFn := map[string][]string{}
		paths := map[string]string{}
		extensions := map[string]bool{}
		for _, e := range m.Exports {
			byFn[e.Name] = e.Params
			path := e.Name
			if e.Receiver != "" {
				path = e.Receiver + "." + e.Name
			}
			paths[e.Name] = path
			if e.Extension {
				extensions[e.Name] = true
			}
		}
		unitKt := filepath.Join(root, m.Unit)
		src := kotlinFuzzSource(calls, paths, byFn, extensions, record.KotlinPackage(unitKt))
		harness := filepath.Join(work, "FuzzRunner.kt")
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Result{}, err
		}
		sources := []string{filepath.Join(root, m.Unit), harness}
		if siblings, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Join(root, m.Unit)), "*.kt")); err == nil {
			for _, f := range siblings {
				if f != filepath.Join(root, m.Unit) {
					sources = append(sources, f)
				}
			}
		}
		jar := filepath.Join(work, "fuzzkotlin.jar")
		buildKt := func(srcs []string) error {
			_ = os.Remove(jar)
			build := exec.Command("kotlinc", append(srcs, "-include-runtime", "-d", jar)...)
			build.Stderr = os.Stderr
			return build.Run()
		}
		if err := buildKt(sources); err != nil {
			// Real package folders can depend on sources outside this directory; retry with the unit alone.
			if err2 := buildKt([]string{unitKt, harness}); err2 != nil {
				return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
			}
		}
		runner = &originalHarness{command: func() *exec.Cmd { return exec.Command("java", "-jar", jar) }}
	case strings.HasSuffix(m.Unit, ".ps1"), strings.HasSuffix(m.Unit, ".psm1"):
		script := filepath.Join(work, "fuzz-original.ps1")
		if err := os.WriteFile(script, []byte(powershellOriginal), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command: func() *exec.Cmd {
				return exec.Command("pwsh", "-NoLogo", "-NoProfile", "-File", script,
					filepath.Join(root, m.Unit), callsPath, origOut)
			},
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".java"):
		byFn := map[string][]string{}
		for _, e := range m.Exports {
			byFn[e.Name] = e.Params
		}
		className := filepath.Base(m.Unit)
		className = strings.TrimSuffix(className, filepath.Ext(className))
		src := javaFuzzSource(className, record.JavaPackage(filepath.Join(root, m.Unit)), calls, byFn)
		harness := filepath.Join(work, "FuzzRunner.java")
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Result{}, err
		}
		classes := filepath.Join(work, "fuzzclasses")
		if err := os.MkdirAll(classes, 0o755); err != nil {
			return Result{}, err
		}
		javacArgs := []string{"-d", classes}
		if sr := record.JavaSourceRoot(filepath.Join(root, m.Unit)); sr != "" {
			javacArgs = append(javacArgs, "-sourcepath", sr)
		}
		javacArgs = append(javacArgs, filepath.Join(root, m.Unit), harness)
		build := exec.Command("javac", javacArgs...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
		}
		runner = &originalHarness{command: func() *exec.Cmd { return exec.Command("java", "-cp", classes, "FuzzRunner") }}
	case strings.HasSuffix(m.Unit, ".c"), strings.HasSuffix(m.Unit, ".cc"), strings.HasSuffix(m.Unit, ".cpp"),
		strings.HasSuffix(m.Unit, ".cxx"), strings.HasSuffix(m.Unit, ".hpp"), strings.HasSuffix(m.Unit, ".hh"):
		byFn := map[string][]string{}
		rets := map[string]string{}
		for _, e := range m.Exports {
			byFn[e.Name] = e.Params
			rets[e.Name] = e.Returns
		}
		cpp := !strings.HasSuffix(m.Unit, ".c")
		src := cFuzzSource(filepath.Join(root, m.Unit), cpp, calls, byFn, rets)
		harness := filepath.Join(work, "fuzz.c")
		compiler := "clang"
		if cpp {
			harness = filepath.Join(work, "fuzz.cpp")
			compiler = "clang++"
		}
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Result{}, err
		}
		binary := filepath.Join(work, "fuzz-original-bin")
		buildArgs := []string{"-O1", "-o", binary, harness}
		if cpp {
			buildArgs = append(buildArgs, "-std=c++17")
			buildArgs = append(buildArgs, record.CXXProjectFlags(filepath.Join(root, m.Unit))...)
		}
		build := exec.Command(compiler, buildArgs...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
		}
		runner = &originalHarness{command: func() *exec.Cmd { return exec.Command(binary) }}
	case strings.HasSuffix(m.Unit, ".cs"):
		byFn := map[string][]string{}
		for _, e := range m.Exports {
			byFn[e.Name] = e.Params
		}
		unitPath := filepath.Join(root, m.Unit)
		className := filepath.Base(unitPath)
		className = strings.TrimSuffix(className, filepath.Ext(className))
		// Partial classes may live in a differently named file; the export receiver is the real class.
		for _, e := range m.Exports {
			if e.Receiver != "" {
				className = e.Receiver
				break
			}
		}
		dir := filepath.Join(work, "fuzzcs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Result{}, err
		}
		src, err := os.ReadFile(unitPath)
		if err != nil {
			return Result{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, "Unit.cs"), src, 0o644); err != nil {
			return Result{}, err
		}
		// A promoted unit's proxy instantiates the class in its sibling file, and real projects split a
		// namespace across subfolders: copy the C# sources recursively under Sib/.
		if err := record.CopyCSharpSiblings(unitPath, dir); err != nil {
			return Result{}, err
		}
		prog := csharpFuzzSource(className, record.CsNamespace(unitPath), calls, byFn)
		if err := os.WriteFile(filepath.Join(dir, "Program.cs"), []byte(prog), 0o644); err != nil {
			return Result{}, err
		}
		proj := "<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <OutputType>Exe</OutputType>\n    <TargetFramework>net11.0</TargetFramework>\n    <Nullable>disable</Nullable>\n    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>\n    <AssemblyName>fuzzrun</AssemblyName>\n  </PropertyGroup>\n</Project>\n"
		if err := os.WriteFile(filepath.Join(dir, "fuzzrun.csproj"), []byte(proj), 0o644); err != nil {
			return Result{}, err
		}
		outDir, absErr := filepath.Abs(filepath.Join(work, "fuzzcsbin"))
		if absErr != nil {
			return Result{}, absErr
		}
		build := exec.Command("dotnet", "build", "--nologo", "-c", "Release", "-o", outDir)
		build.Dir = dir
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the fuzz harness: %w", err)
		}
		runner = &originalHarness{command: func() *exec.Cmd {
			return exec.Command("dotnet", filepath.Join(outDir, "fuzzrun.dll"))
		}}
	case strings.HasSuffix(m.Unit, ".php"):
		script := filepath.Join(work, "fuzz-original.php")
		if err := os.WriteFile(script, []byte(phpOriginal), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command: func() *exec.Cmd {
				return exec.Command("php", script, filepath.Join(root, m.Unit), callsPath, origOut)
			},
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".py"), strings.HasSuffix(m.Unit, ".pyi"):
		script := filepath.Join(work, "fuzz-original.py")
		if err := os.WriteFile(script, []byte(originalPythonScript()), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command: func() *exec.Cmd {
				return exec.Command("python3", script, filepath.Join(root, m.Unit), callsPath, origOut)
			},
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".sh"), strings.HasSuffix(m.Unit, ".bash"):
		types := map[string][]string{}
		for _, e := range m.Exports {
			types[e.Name] = e.Params
		}
		var bcalls []record.BashCall
		for _, c := range calls {
			p, ok := types[c.Fn]
			if !ok {
				continue
			}
			bcalls = append(bcalls, record.BashCall{Fn: c.Fn, Args: c.Args, Types: p})
		}
		script := filepath.Join(work, "fuzz-original.sh")
		if err := os.WriteFile(script, []byte(record.BashAnswersSource(filepath.Join(root, m.Unit), bcalls)), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command:    func() *exec.Cmd { return exec.Command("bash", script, origOut) },
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".ex"), strings.HasSuffix(m.Unit, ".exs"):
		types := map[string][]string{}
		paths := map[string]string{}
		for _, e := range m.Exports {
			types[e.Name] = e.Params
			paths[e.Name] = e.Name
			if e.Receiver != "" {
				paths[e.Name] = e.Receiver + "." + e.Name
			}
		}
		var ecalls []record.ElixirCall
		for _, c := range calls {
			p, ok := types[c.Fn]
			if !ok {
				continue
			}
			ecalls = append(ecalls, record.ElixirCall{Fn: c.Fn, Path: paths[c.Fn], Args: c.Args, Types: p})
		}
		script := filepath.Join(work, "fuzz-original.exs")
		if err := os.WriteFile(script, []byte(record.ElixirAnswersSource(filepath.Join(root, m.Unit), ecalls)), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command:    func() *exec.Cmd { return exec.Command("elixir", script, origOut) },
			writesFile: true,
		}
	case strings.HasSuffix(m.Unit, ".scala"), strings.HasSuffix(m.Unit, ".sc"):
		types := map[string][]string{}
		paths := map[string]string{}
		for _, e := range m.Exports {
			types[e.Name] = e.Params
			paths[e.Name] = e.Name
			if e.Receiver != "" {
				paths[e.Name] = e.Receiver + "." + e.Name
			}
		}
		var scalls []record.ScalaCall
		for _, c := range calls {
			p, ok := types[c.Fn]
			if !ok {
				continue
			}
			scalls = append(scalls, record.ScalaCall{Fn: c.Fn, Path: paths[c.Fn], Args: c.Args, Types: p})
		}
		script := filepath.Join(work, "fuzz-original.scala")
		if err := os.WriteFile(script, []byte(record.ScalaAnswersSource(scalls)), 0o644); err != nil {
			return Result{}, err
		}
		runner = &originalHarness{
			command: func() *exec.Cmd {
				return exec.Command("scala-cli", "run", "--server=false", script, filepath.Join(root, m.Unit), "--", origOut)
			},
			writesFile: true,
			env:        record.ScalaEnv(),
		}
	case strings.HasSuffix(m.Unit, ".lua"):
		types := map[string][]string{}
		for _, e := range m.Exports {
			types[e.Name] = e.Params
		}
		var lcalls []record.LuaCall
		for _, c := range calls {
			p, ok := types[c.Fn]
			if !ok {
				continue
			}
			lcalls = append(lcalls, record.LuaCall{Fn: c.Fn, Args: c.Args, Types: p})
		}
		script := filepath.Join(work, "fuzz-original.lua")
		if err := os.WriteFile(script, []byte(record.LuaAnswersSource(filepath.Join(root, m.Unit), lcalls)), 0o644); err != nil {
			return Result{}, err
		}
		interp := "luajit"
		if _, lookErr := exec.LookPath(interp); lookErr != nil {
			interp = "lua"
		}
		runner = &originalHarness{
			command:    func() *exec.Cmd { return exec.Command(interp, script, origOut) },
			writesFile: true,
		}
	default:
		if !isJavaScriptUnit(m.Unit) {
			return Result{}, fmt.Errorf("fuzz has no runner for %s: supported units are TypeScript/JavaScript, Python, Ruby, Java, C, C++, C#, PHP, PowerShell, Swift, Kotlin, Rust, Bash, Elixir, Scala and Lua", filepath.Ext(m.Unit))
		}
		script := filepath.Join(work, "fuzz-original.mjs")
		if err := os.WriteFile(script, []byte(originalJSScript()), 0o644); err != nil {
			return Result{}, err
		}
		args := append(nodeflags.ArgsCached(work), opts.NodeArgs...)
		args = append(args, "--import", hooksPath, script, filepath.Join(root, m.Unit), callsPath, origOut)
		runner = &originalHarness{
			command:    func() *exec.Cmd { return exec.Command("node", args...) },
			writesFile: true,
		}
		if opts.ResolveFrom != "" {
			resolved, err := filepath.Abs(opts.ResolveFrom)
			if err != nil {
				return Result{}, err
			}
			runner.env = append(runner.env, "NODE_PATH="+resolved)
		}
	}
	if runner == nil {
		return Result{}, fmt.Errorf("no fuzz runner was built for %s", m.Unit)
	}
	if sandbox != nil {
		runner.sandbox = sandbox
	}
	pinned, err := pin.Load(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	// A cold Go driver build is the largest fixed cost in a fuzz round. It does not depend on the
	// fresh cases or on the original's answers, so build the sealed cache while Node observes the
	// original twice. The later cached run re-checks the seal; a build failure falls back to `go run`.
	driverPrepared := make(chan struct{})
	go func() {
		_ = diff.PrepareDriverCached(dir)
		close(driverPrepared)
	}()
	defer func() { <-driverPrepared }()
	observe := func() ([]cases.Case, error) {
		raw, err := runner.answer(origOut, pinned)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(origOut, raw, 0o644); err != nil {
			return nil, err
		}
		return readObservedCases(origOut)
	}
	first, err := observe()
	if err != nil {
		return Result{}, err
	}
	second, err := observe()
	if err != nil {
		return Result{}, err
	}
	tol := opts.Tolerance
	if tol <= 0 {
		tol = 1e-9
	}
	want, nondeterministic, dropped := stableAnswers(calls, first, second, tol)
	if journal != nil {
		journal.Nondeterministic += nondeterministic
		journal.NotRecorded += dropped
	}
	if err := cases.Write(origOut, want); err != nil {
		return Result{}, err
	}

	// The port answers through the driver it already has: a fuzz case is a case.
	// Snapshot the recording and the driver's answers first: an early return or
	// an interrupted process must not leave fuzz calls in cases.jsonl.
	casesPath := filepath.Join(dir, "cases.jsonl")
	point, err := saveRestorePoint(dir)
	if err != nil {
		return Result{}, err
	}
	defer func() {
		// On an error path the snapshot stays on disk, unmarked, for
		// RecoverInterrupted; report a restore failure when the round itself
		// otherwise succeeded.
		if restoreErr := point.restore(); restoreErr != nil && err == nil {
			result, err = Result{}, restoreErr
		}
	}()
	if err := cases.Write(casesPath, calls); err != nil {
		return Result{}, err
	}
	<-driverPrepared
	portAnswers, runErr := diff.RunDriverCached(dir)
	// Put the recording back before anything else can see a fuzz file in its place.
	if restoreErr := point.restore(); restoreErr != nil {
		if runErr != nil {
			return Result{}, fmt.Errorf("%w (and restoring the recording: %v)", runErr, restoreErr)
		}
		return Result{}, restoreErr
	}
	if runErr != nil {
		return Result{}, runErr
	}
	byCall := map[string]cases.Case{}
	for _, a := range portAnswers {
		byCall[diff.CallKey(a.Fn, a.Args, a.Kwargs)] = a
	}

	shown := opts.Shown
	if shown <= 0 {
		shown = 10
	}
	out := Result{Seed: seed, Calls: len(want), Nondeterministic: nondeterministic, Dropped: dropped, Journal: journal}
	if opts.CaseKinds != nil {
		out.HeldOut = &HeldOutRunCounts{}
		for _, w := range want {
			if w.Skip != "" {
				continue
			}
			out.HeldOut.addTotal(opts.CaseKinds[diff.CallKey(w.Fn, w.Args, w.Kwargs)])
		}
	}
	var keepList []cases.Case
	for _, w := range want {
		key := diff.CallKey(w.Fn, w.Args, w.Kwargs)
		if w.Skip != "" {
			// The original declined this call, so neither side is asked: comparing an answer against a
			// skip reported a mismatch for every enormous input.
			out.Skipped++
			continue
		}
		if opts.KeepAll {
			keepList = append(keepList, w)
		}
		got, ok := byCall[key]
		if !ok {
			got = cases.Case{Fn: w.Fn, Args: w.Args, Err: "the port did not answer"}
		}
		if why := diff.Compare(w, got, tol); why == "" {
			out.Matched++
			continue
		} else if opts.AcceptKnown[key] {
			// The owner already reviewed this exact call in known-diffs.json. A held-out draw
			// rediscovers the same difference; it is accepted evidence, not a new failure.
			out.Matched++
			out.UsedKnown = append(out.UsedKnown, key)
			if out.HeldOut != nil {
				out.HeldOut.Accepted++
			}
			continue
		} else {
			if out.HeldOut != nil {
				out.HeldOut.addFailure(opts.CaseKinds[key])
			}
			if len(out.Mismatch) < shown {
				out.Mismatch = append(out.Mismatch, diff.Mismatch{
					Fn: w.Fn, Args: w.Args, Expected: show(w), Got: show(got), Why: why,
				})
			}
		}
		if !opts.KeepAll {
			keepList = append(keepList, w)
		}
	}

	if opts.Keep && len(keepList) > 0 {
		// Appending what failed turns a fuzz finding into a case the port has to answer from then on.
		list, err := cases.Read(casesPath)
		if err != nil {
			return Result{}, err
		}
		seen := map[string]bool{}
		for _, c := range list {
			seen[diff.CallKey(c.Fn, c.Args, c.Kwargs)] = true
		}
		for _, c := range keepList {
			if seen[diff.CallKey(c.Fn, c.Args, c.Kwargs)] {
				continue
			}
			if len(c.From) == 0 {
				round := opts.Round
				if round == 0 {
					round = 1
				}
				from, err := json.Marshal(map[string]any{"source": "fuzz", "seed": seed, "round": round})
				if err != nil {
					return Result{}, err
				}
				c.From = from
			}
			list = append(list, c)
			out.Kept++
		}
		if err := cases.Write(casesPath, list); err != nil {
			return Result{}, err
		}
		if err := record.UpdateCasesHash(dir); err != nil {
			return Result{}, err
		}
	}
	for _, e := range m.Exports {
		if e.Blocked != "" {
			out.Untouched = append(out.Untouched, e.Name)
		}
	}
	return out, nil
}

// generateBuiltInCalls is the seeded generator shared by `fuzz` and gate's held-out draw.
func generateBuiltInCalls(m manifest, count int, seed int64) []cases.Case {
	gen := newSource(seed)
	// Typed sources carry their own spellings (&str, bool, i64, char, int ...): the recorder's
	// dialect mapping is the one that knows them. For the dynamic languages dialectType is
	// that same mapping.
	typeOf := dialectType
	typed := false
	for _, ext := range []string{".rs", ".java", ".cs", ".kt", ".kts", ".c", ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".ps1", ".psm1", ".swift"} {
		if strings.HasSuffix(m.Unit, ext) {
			typed = true
			break
		}
	}
	unitLower := strings.ToLower(m.Unit)
	python := strings.HasSuffix(unitLower, ".py") || strings.HasSuffix(unitLower, ".pyi")
	if typed {
		typeOf = record.DialectType
	}
	calls := make([]cases.Case, 0, count*len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		types := make([]string, len(e.Params))
		for i, t := range e.Params {
			types[i] = typeOf(t)
		}
		for i := 0; i < count; i++ {
			args := make([]any, len(types))
			for j, t := range types {
				args[j] = valueOf(gen, t)
				if typed {
					args[j] = rustFuzzArg(args[j], t)
				}
			}
			if python {
				pythonNumberArgs(types, args, i)
			}
			// The path is how the runner reaches the function; it is the export name for a free
			// function and Owner.name for a module or class method.
			path := e.Name
			if e.Receiver != "" {
				path = e.Receiver + "." + e.Name
			}
			c := cases.Case{Fn: e.Name, Args: args}
			c.Path = path
			calls = append(calls, c)
		}
	}
	return calls
}

// manifest is the part of golang-anything.json fuzz needs: where the unit is and what each export takes.
type manifest struct {
	Unit    string `json:"unit"`
	Exports []struct {
		Name    string   `json:"name"`
		Params  []string `json:"params"`
		Blocked string   `json:"blocked"`
		// Receiver is the module or class a method belongs to: a Ruby module function is reached through
		// it, and a fresh call has to say so or the runner looks for a method on Object.
		Receiver string `json:"receiver,omitempty"`
		// Returns is needed by the Rust runner, whose harness must print the answer with the printer of the
		// export's own type.
		Returns   string `json:"returns,omitempty"`
		Extension bool   `json:"extension,omitempty"`
	} `json:"exports"`
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// newSource is the seeded generator, named so a test can replay a run exactly.
func newSource(seed int64) *rand.Rand { return rand.New(rand.NewSource(seed)) }

// isJavaScriptUnit reports the extensions the node runner can execute. A unit with some other
// extension used to fall into the same branch and fail later inside node with a module error.
func isJavaScriptUnit(unit string) bool {
	switch strings.ToLower(filepath.Ext(unit)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
		return true
	}
	return false
}

// dialectType narrows a declared type to one of the generator's families.
func dialectType(t string) string {
	switch t {
	case "string", "number", "boolean", "string[]", "number[]":
		return t
	case "Uint8Array", "Buffer", "Readonly<Uint8Array>":
		// A byte container is its own family here too: drawing a string for it makes the original throw
		// on a value no caller would pass, and the report is about the generator, not the port.
		return "bytes"
	}
	if strings.HasPrefix(t, "{") || strings.HasSuffix(t, "}") {
		return "object"
	}
	return "any"
}

// rustFuzzArg turns a generated number into the value the Rust literal will spell: an int/long becomes an
// integer (the literal truncates), so the port is asked the call the original actually got. Without it the
// harness called twice(3) while the port's case still carried 3.47 and the pair never matched.
func rustFuzzArg(v any, dialect string) any {
	switch dialect {
	case "int", "long":
		if f, ok := v.(float64); ok {
			return int64(f)
		}
	case "uint", "ulong":
		if f, ok := v.(float64); ok {
			n := int64(f)
			if n < 0 {
				n = -n
			}
			return n
		}
	case "char":
		// A Java/C# char is one UTF-16 code unit: an emoji drawn from the alphabet cannot be a char literal.
		if s, ok := v.(string); ok {
			if rs := []rune(s); len(rs) > 0 && rs[0] > 0xFFFF {
				return string(rune(0xFFFD))
			}
			return s
		}
	}
	return v
}

// valueOf draws one value of a family from the seeded generator.
func valueOf(gen *rand.Rand, kind string) any {
	switch kind {
	// The dialect names differ by family: the dynamic languages speak `string`/`number`, and the statically
	// typed ones carry `String`/`int`/`long`/`float`/`char` because the recorder writes literals from them.
	// Only the lowercase spellings were handled, so every typed language was fuzzed with a mix of strings,
	// numbers and booleans — the Rust original coerced them and the Go port, correctly, refused.
	case "string", "String":
		return randomString(gen)
	case "number", "int", "long", "float", "float32", "double", "decimal":
		return randomNumber(gen)
	case "uint", "ulong", "size_t":
		// Unsigned C/C#/Java kinds: an int64 (non-negative), so the literal's cast and the case's JSON agree.
		n := int64(randomNumber(gen))
		if n < 0 {
			n = -n
		}
		return n
	case "ushort":
		// Narrow widths must draw values the literal can hold: `(byte)999999` is CS0031 in C# and
		// `1000000` passed to a Swift Int8 is "integer literal overflows when stored into Int8".
		return randomIntBetween(gen, 0, 65535)
	case "byte":
		return randomIntBetween(gen, 0, 255)
	case "short":
		return randomIntBetween(gen, -32768, 32767)
	case "sbyte":
		return randomIntBetween(gen, -128, 127)
	case "ssize_t":
		return int64(randomNumber(gen))
	case "char":
		s := randomString(gen)
		if s == "" {
			return "a"
		}
		return string([]rune(s)[0])
	case "boolean":
		return gen.Intn(2) == 0
	case "boolean?":
		if gen.Intn(4) == 0 {
			return nil
		}
		return gen.Intn(2) == 0
	case "string[]":
		n := gen.Intn(4)
		out := make([]any, n)
		for i := range out {
			out[i] = randomString(gen)
		}
		return out
	case "number[]":
		n := gen.Intn(4)
		out := make([]any, n)
		for i := range out {
			out[i] = randomNumber(gen)
		}
		return out
	case "bytes":
		n := gen.Intn(9)
		out := make([]any, n)
		for i := range out {
			out[i] = float64(gen.Intn(256))
		}
		return out
	case "object":
		return map[string]any{"a": randomNumber(gen), "b": randomString(gen)}
	}
	// `any`: a different family each time, so an untyped parameter still gets breadth.
	switch gen.Intn(4) {
	case 0:
		return randomString(gen)
	case 1:
		return randomNumber(gen)
	case 2:
		return gen.Intn(2) == 0
	}
	return nil
}

// randomString leans on what breaks string code: non-ASCII, emoji and lone-carrier cases.
func randomString(gen *rand.Rand) string {
	// The alphabet carries the punctuation that changes what a function does, not only letters: the
	// recorder's table learned this in round 21 and this generator had drifted from it, so 200 fresh
	// draws could not find a shellQuote that had dropped its quote escaping.
	// The same pool the recorder draws from: one list, so the two generators cannot drift apart again.
	alphabet := pool.Alphabet()
	n := gen.Intn(12)
	out := make([]rune, n)
	for i := range out {
		out[i] = alphabet[gen.Intn(len(alphabet))]
	}
	return string(out)
}

// randomNumber spans the places numbers stop being the same number.
func randomNumber(gen *rand.Rand) float64 {
	switch gen.Intn(6) {
	case 0:
		return float64(gen.Intn(2000) - 1000)
	case 1:
		return gen.Float64()*2 - 1
	case 2:
		// Large but allocatable: a times argument of 1e15 asks the original for a string it cannot
		// build, and node dies of a scavenge failure before any answer is compared. The recorder's table
		// stops at a million for the same reason.
		return float64(gen.Intn(1000)) * 1000
	case 3:
		return 0
	case 4:
		return float64(gen.Intn(10)) / 3
	}
	return -float64(gen.Intn(1000)) / 7
}

// show is the same clipping diff uses: a fuzz mismatch printed a 590 KB array of code units once, and
// the point of the report is to be read.
const shownBytes = 160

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

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + fmt.Sprintf(" … (%d bytes more)", len(s)-limit)
}

// planRoot walks up from the crate until the unit's file is under a parent.
func planRoot(crateDir, rel string) (string, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, rel)
		}
		dir = parent
	}
}

// randomIntBetween draws an int64 in [lo, hi].
func randomIntBetween(gen *rand.Rand, lo, hi int64) int64 {
	if hi <= lo {
		return lo
	}
	return lo + gen.Int63n(hi-lo+1)
}

// The generator contract, matching upstream fuzz: the command receives the run's seed and
// the number of cases each export would have been asked for. Both the Go-tool names and the
// upstream names are set so a generator written for either runner can replay a seed exactly.
const (
	generatorSeedEnv  = "GOLANG_ANYTHING_SEED"
	generatorCasesEnv = "GOLANG_ANYTHING_CASES"
	upstreamSeedEnv   = "RUST_ANYTHING_SEED"
	upstreamCasesEnv  = "RUST_ANYTHING_CASES"
)

// runGenerator runs one external generator and parses its JSONL. stdout is captured whole
// (the same lossless read as writing to a file); stderr is kept for the error, which otherwise
// leaves only an exit status and hides why the command refused the seed.
func runGenerator(argv []string, seed int64, count int) ([]cases.Case, error) {
	return runGeneratorFor(argv, "", seed, count, nil)
}

// runGeneratorFor is runGenerator with the original command line (for messages) and the export
// names this unit accepts. A generated call of an unknown function or without an args array is
// an input error before either side is asked, exactly as upstream's input parser treats it.
func runGeneratorFor(argv []string, command string, seed int64, count int, exports map[string]bool) ([]cases.Case, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, fmt.Errorf("fuzz --generator is empty: give the command that prints the inputs")
	}
	label := command
	if strings.TrimSpace(label) == "" {
		label = strings.Join(argv, " ")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = generatorEnv(os.Environ(), seed, count)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		said := ""
		if text := strings.TrimSpace(stderr.String()); text != "" {
			said = ": " + text
		}
		return nil, fmt.Errorf("the generator `%s` failed with seed %d: %w%s", label, seed, err, said)
	}
	entries, err := parseGeneratorEntries(out)
	if err != nil {
		return nil, fmt.Errorf("%w (seed %d)", err, seed)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("the generator `%s` printed no inputs with seed %d", label, seed)
	}
	calls := make([]cases.Case, 0, len(entries))
	for _, entry := range entries {
		if exports != nil && !exports[entry.caseValue.Fn] {
			return nil, fmt.Errorf("fuzz --generator line %d: %q is not an export of this unit (seed %d)", entry.line, entry.caseValue.Fn, seed)
		}
		calls = append(calls, entry.caseValue)
	}
	return calls, nil
}

// generatorEnv replaces any inherited seed/cases values with this run's, so the generator sees
// exactly one value per name even when the caller's environment carried an older one.
func generatorEnv(base []string, seed int64, count int) []string {
	names := map[string]bool{
		generatorSeedEnv: true, generatorCasesEnv: true,
		upstreamSeedEnv: true, upstreamCasesEnv: true,
	}
	env := make([]string, 0, len(base)+4)
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if names[name] {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		fmt.Sprintf("%s=%d", generatorSeedEnv, seed),
		fmt.Sprintf("%s=%d", generatorCasesEnv, count),
		fmt.Sprintf("%s=%d", upstreamSeedEnv, seed),
		fmt.Sprintf("%s=%d", upstreamCasesEnv, count),
	)
}

// dropRecorded removes calls the recording already answers, and repeats within the generated
// list, using the same call identity the rest of a fuzz run compares answers with.
func dropRecorded(calls, recorded []cases.Case) []cases.Case {
	seen := make(map[string]bool, len(recorded)+len(calls))
	for _, c := range recorded {
		seen[diff.CallKey(c.Fn, c.Args, c.Kwargs)] = true
	}
	return freshCalls(calls, seen)
}

// freshCalls keeps calls whose identity is not already in seen and adds every kept identity,
// so the same map carries the recording and all earlier rounds through a multi-round run.
func freshCalls(calls []cases.Case, seen map[string]bool) []cases.Case {
	out := make([]cases.Case, 0, len(calls))
	for _, c := range calls {
		key := diff.CallKey(c.Fn, c.Args, c.Kwargs)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

// contains reports whether a short string list already holds name.
func contains(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

type generatorEntry struct {
	line      int
	caseValue cases.Case
}

// parseGeneratorEntries reads JSONL calls from an external generator's stdout and keeps each
// one's source line. args is required and must be an array: a call without it used to reach the
// runners with nil arguments and be reported as a mismatch instead of a bad generator line.
func parseGeneratorEntries(raw []byte) ([]generatorEntry, error) {
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	var out []generatorEntry
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			return nil, fmt.Errorf("fuzz --generator line %d: not a JSON object: %w", i+1, err)
		}
		fnRaw, ok := fields["fn"]
		if !ok || string(bytes.TrimSpace(fnRaw)) == "null" {
			return nil, fmt.Errorf("fuzz --generator line %d: missing fn", i+1)
		}
		var fn string
		if err := json.Unmarshal(fnRaw, &fn); err != nil || fn == "" {
			return nil, fmt.Errorf("fuzz --generator line %d: missing fn", i+1)
		}
		argsRaw, ok := fields["args"]
		if !ok {
			return nil, fmt.Errorf("fuzz --generator line %d: missing \"args\"", i+1)
		}
		trimmed := bytes.TrimSpace(argsRaw)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			return nil, fmt.Errorf("fuzz --generator line %d: \"args\" must be an array of arguments", i+1)
		}
		var c cases.Case
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("fuzz --generator line %d: %w", i+1, err)
		}
		out = append(out, generatorEntry{line: i + 1, caseValue: c})
	}
	return out, nil
}

// parseGenerator reads JSONL calls from an external generator's stdout.
func parseGenerator(raw []byte) ([]cases.Case, error) {
	entries, err := parseGeneratorEntries(raw)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("fuzz --generator produced no calls")
	}
	out := make([]cases.Case, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.caseValue)
	}
	return out, nil
}

// readObservedCases reads an original runner's JSONL output. Unlike recorded cases,
// an observed line may carry skip when the original ran out of time; skip is not a
// field in the strict recording allow-list.
func readObservedCases(path string) ([]cases.Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	var out []cases.Case
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var c cases.Case
		if err := json.Unmarshal(line, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, c)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}
