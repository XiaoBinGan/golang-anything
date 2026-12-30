// Package record runs the original on generated inputs and stores what it answered.
//
// Two things it learned the hard way: cases must be generated from the declared types (a number fed to
// a string parameter is noise the port then has to reproduce), and the original's own tests are the
// best evidence of what it is really called with — so `--inputs` replays real calls and
// `--test-coverage` runs the suite to say which exports no test ever touches.
package record

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/pin"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/nodeflags"
	"github.com/XiaoBinGan/golang-anything/internal/pool"
	"github.com/XiaoBinGan/golang-anything/internal/process"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// driver is the JS the tool writes into the work folder and runs with node.
const driver = `import { pathToFileURL } from 'node:url'
import { readFile } from 'node:fs/promises'
import { appendFileSync, closeSync, openSync, readFileSync, writeFileSync, writeSync } from 'node:fs'

const [unitPath, outPath, planPath, extraPath, only] = process.argv.slice(2)
const mod = await import(pathToFileURL(unitPath).href)
const plan = JSON.parse(await readFile(planPath, 'utf8'))

// One table per declared type. A port only has to reproduce calls the original accepts, so the
// generator never crosses a type: that was the prototype's first mistake.
const table = {
  string: %STRING_TABLE%,
  // Byte buffers: what a parser is handed. Small, and the last one is longer than any offset below so
  // an index into it is in range for at least one case.
  bytes: [
    [], [0], [127], [128, 1], [255, 255, 255, 127], [0x80, 0x80, 0x80, 0x80, 0x08],
    [1, 2, 3, 4, 5, 6, 7, 8], [0xff, 0x00, 0xff, 0x00],
  ],
  // AbortSignal: an argument a real function cannot be exercised without. The aborted one carries a
  // reason, because that is what the throw is built from.
  signal: (() => {
    const idle = new AbortController().signal
    const stopped = new AbortController()
    stopped.abort(new Error('interrupted by the caller'))
    return [idle, stopped.signal]
  })(),
  // Magnitudes stay small on purpose: a times argument of 1e9 makes the original allocate a
  // gigabyte and the recording never returns. Big values are what --inputs is for.
  number: [0, 1, 2, -1, 7, 1.5, -0.5, 1e6, -1e6, 0.1 + 0.2, 3.14159, 1 / 3, -0],
  // The unsigned kinds C# declares. Without an entry they fell back to any, and every case arrived as
  // 0 or 1 once the literal was coerced: IntLength(ulong) recorded nineteen cases that were two shapes.
  uint: [0, 1, 9, 10, 99, 100, 1000, 12345, 4294967295, 1e9, 1e10],
  int: [0, 1, -1, 2, 7, -13, 100, 12345, -2147483648, 2147483647],
  long: [0, 1, -1, 2, 7, -13, 100, 12345, -9223372036854775808, 9223372036854775807],
  boolean: [true, false],
  'string[]': [[], ['a'], ['a', 'b'], ['héllo', '😀😀'], ['$x', 'y']],
  'number[]': [[], [1], [1, 2, -1], [0.1, 0.2], [1e21]],
  object: [{}, { a: 1 }, { a: 'x', b: [1, 2] }, { ' ': 0 }],
  any: [0, 'a b  c', null, true],
}

// decode marks what JSON cannot carry, so both sides compare values rather than spellings.
const decode = v => {
  if (v === undefined) return { $undefined: true }
  if (typeof v === 'number' && Number.isNaN(v)) return { $number: 'NaN' }
  if (typeof v === 'number' && !Number.isFinite(v)) return { $number: v > 0 ? 'Infinity' : '-Infinity' }
  if (Object.is(v, -0)) return { $number: '-0' }
  if (typeof v === 'bigint') return { $bigint: v.toString() }
  if (v instanceof Date) return { $date: v.toISOString() }
  // Platform objects a caller passes in: the wire carries what the port needs to answer, not the object.
  if (typeof AbortSignal !== 'undefined' && v instanceof AbortSignal) {
    return { $abortSignal: { aborted: v.aborted, reason: v.aborted ? decode(v.reason) : null } }
  }
  if (typeof v === 'string' && !v.isWellFormed()) return { $utf16: [...Array(v.length)].map((_, i) => v.charCodeAt(i)) }
  if (Array.isArray(v)) return v.map(decode)
  if (v && typeof v === 'object') {
    const out = {}
    for (const k of Object.keys(v)) out[k] = decode(v[k])
    return out
  }
  return v
}

// write holds the cases recorded by this attempt; seen also holds replayed
// cases so a supplied call that repeats an earlier one stays deduplicated.
const write = []
const seen = new Map()
// A call that takes longer than this is a sign the case is pathological, not that the code is slow:
// stop generating for that function and say so, instead of hanging the recording.
const BUDGET_MS = 250
const slow = new Set()
const callCount = new Map()
const big = new Map()
// A case has to be small enough to commit and to read in a diff. An answer past this is the
// generator's fault, not the code's: record it as skipped and stop asking that function.
const MAX_BYTES = 64 * 1024
// How many values of each position take part in the cross product. Six keeps a two-argument function at
// 36 combinations instead of the whole tables against each other.
const PAIRWISE_HEAD = 6
// How many oversized answers a function may produce before its remaining cases are dropped.
const MAX_OVERSIZED = 3
const push = (c, record) => {
  const key = c.fn + '|' + JSON.stringify(c.args)
  if (seen.has(key)) {
    const prior = seen.get(key)
    // A test call can repeat a value the generator already recorded. Attach its source to that
    // case instead of writing a second, identical case or losing where the call came from.
    if (c.from && !prior.from) {
      prior.from = c.from
      if (record && write.includes(prior)) {
        writeFileSync(outPath, write.map(x => JSON.stringify(x)).join('\n') + '\n')
      }
    }
    return
  }
  seen.set(key, c)
  if (!record) return
  write.push(c)
  appendFileSync(outPath, JSON.stringify(c) + '\n')
}
// canCarry decides whether an answer can cross the wire at all: primitives, arrays of them, dates,
// typed arrays, and objects whose prototype is Object. A class instance carries its behaviour in its
// prototype and JSON keeps only the fields, so recording one produced "{}" cases no port could match.
const canCarry = v => {
  if (v === null || typeof v !== 'object') return true
  if (typeof v === 'function') return false
  if (Array.isArray(v)) return v.every(canCarry)
  if (v instanceof Date || v instanceof Map || v instanceof Set) return true
  if (ArrayBuffer.isView(v)) return true
  const proto = Object.getPrototypeOf(v)
  if (proto !== Object.prototype && proto !== null) return false
  return Object.values(v).every(canCarry)
}

const withFrom = (item, from) => from && typeof from === 'object' ? { ...item, from } : item
// Calls are collected first and run after the resume flags are read, so an omitted
// input can be skipped entirely and early inputs replayed without being recorded.
const queue = []
const queued = new Map()
const call = (fn, args, from = null) => {
  // The paired walk and the cross product deliberately overlap. A repeated
  // input is already in the queue (or recorded), not a separate lost input;
  // keep one position so drop accounting measures only real losses. A source
  // supplied with a repeat still lands on the call that will be recorded.
  const key = fn + '|' + JSON.stringify(args)
  if (queued.has(key)) {
    const prior = queued.get(key)
    if (from && !prior[2]) prior[2] = from
    return
  }
  const item = [fn, args, from]
  queued.set(key, item)
  queue.push(item)
}
const execute = (caseIndex, fn, args, from, record) => {
  pinCase(caseIndex)
  if (slow.has(fn)) return
  const target = resolve(plan[fn]?.path ?? fn)
  const started = performance.now()
  try {
    const raw = target(...args)
    if (!canCarry(raw)) {
      slow.add(fn)
      process.stderr.write('golang-anything: ' + fn + ' answers a ' + (raw.constructor?.name ?? 'class instance') +
        ', which JSON cannot carry: no case proves it, so it is left unproven\n')
      return
    }
    const ok = decode(raw)
    const size = JSON.stringify(ok)?.length ?? 0
    if (size > MAX_BYTES) {
      // One giant answer must not end the recording: the argument table has a 1,000,000 in it, and
      // giving up on the first oversized case left a whole unit with no cases at all.
      big.set(fn, (big.get(fn) ?? 0) + 1)
      if (big.get(fn) >= MAX_OVERSIZED) slow.add(fn)
      process.stderr.write('golang-anything: ' + fn + ' answers ' + size + ' bytes for ' +
        JSON.stringify(decode(args)) + '; that case is skipped\n')
      return
    }
    push(withFrom({ fn, args: decode(args), ok }, from), record)
  } catch (e) {
    const type = e && e.constructor ? e.constructor.name : 'Error'
    push(withFrom({ fn, args: decode(args), error: type + ': ' + String(e.message ?? e) }, from), record)
  }
  // The first calls of a function pay for the module: node's loader, a lazily built table, a JIT that has not
  // run yet. Judging them against the budget marked the function slow on a busy machine and cut the paired walk
  // — CI lost three of the string values that way, on a commit that changed only documentation.
  callCount.set(fn, (callCount.get(fn) || 0) + 1)
  if (callCount.get(fn) > 3 && performance.now() - started > BUDGET_MS) {
    slow.add(fn)
    process.stderr.write('golang-anything: ' + fn + ' took ' + (performance.now() - started) + 'ms on ' +
      JSON.stringify(args) + '; no more cases for it\n')
  }
}

// cost orders a table from the values that make the smallest answer to the ones that make the largest.
const cost = v => (typeof v === 'string' ? v.length : typeof v === 'number' ? Math.abs(v) : (JSON.stringify(v) ?? '').length)

// Generated cases. The full cross product of every table against every other is what this used to do,
// and for two string parameters that is 4,000 calls per function — most of them noise a port does not
// learn from. Two runs replace it:
//
//  1. a paired walk: every value at every position, stepping the tables together (max(table) calls);
//  2. a bounded cross product over the first PAIRWISE_HEAD values of each position, for the cases where
//     two arguments interact.
// resolve follows a dotted path through the module: KunaRunSlots.forHost is a static method.
const resolve = path => {
  const found = path.split('.').reduce((value, key) => (value == null ? undefined : value[key]), mod)
  // An export default function is reachable as mod.default: the declaration name is not a property of the
  // module, so every case was skipped with "is not a function in the original". Found on a real npm package.
  if (found === undefined && mod && typeof mod.default === 'function' && mod.default.name === path) {
    return mod.default
  }
  return found
}

for (const [fn, entry] of Object.entries(plan)) {
  const types = entry.types ?? entry
  if (typeof resolve(entry.path ?? fn) !== 'function') {
    process.stderr.write('golang-anything: ' + (entry.path ?? fn) + ' is not a function in the original; ' +
      'it is skipped, so no case proves it\n')
    continue
  }
  if (only && !only.split(',').includes(fn)) continue
  // Cheap values first: a table that starts with 1,000,000 fills the answer limit before the small
  // ones are recorded, and a function whose three big cases are skipped ends up with no cases at all.
  const values = types.map(t => (table[t] ?? table.any).slice().sort((a, b) => cost(a) - cost(b)))
  const longest = Math.max(...values.map(v => v.length), 0)
  // Offset each position by a different stride so a paired walk is not twenty copies of one diagonal.
  for (let i = 0; i < longest; i++) {
    call(fn, values.map((v, j) => v[(i + j * 7) % v.length]))
  }
  const head = values.map(v => v.slice(0, PAIRWISE_HEAD))
  const walk = (args, i) => {
    if (i === head.length) return call(fn, args)
    for (const v of head[i]) walk([...args, v], i + 1)
  }
  walk([], 0)
}

// Calls a person supplied: the original's own tests, a bug report, a production sample.
let extra = []
try {
  extra = (await readFile(extraPath, 'utf8')).split('\n').filter(Boolean).map(l => JSON.parse(l))
} catch {}
for (const c of extra) {
  if (typeof resolve(plan[c.fn]?.path ?? c.fn) !== 'function') continue
  if (only && !only.split(',').includes(c.fn)) continue
  call(c.fn, c.args ?? [], c.from)
}

// record writes resume flags between attempts: cases before from are replayed
// without being recorded, and omit names inputs left out after a timeout.
const flagsPath = process.env.GOLANG_ANYTHING_RECORD_FLAGS || ''
let flags = { from: 0, omit: [] }
if (flagsPath) {
  try { flags = JSON.parse(readFileSync(flagsPath, 'utf8')) } catch {}
}
const from = Number(flags.from || 0)
const omitted = new Set((flags.omit || []).map(Number))
const progressPath = process.env.GOLANG_ANYTHING_PROGRESS || process.env.RUST_ANYTHING_PROGRESS || ''
writeFileSync(outPath, '')
const progressFd = progressPath ? openSync(progressPath, 'a') : null
for (let index = 0; index < queue.length; index++) {
  if (omitted.has(index)) continue
  if (progressFd !== null) writeSync(progressFd, index + '\n')
  const [fn, args, origin] = queue[index]
  execute(index, fn, args, origin, index >= from)
}
if (progressFd !== null) {
  writeSync(progressFd, 'end\n')
  closeSync(progressFd)
}
`

// Options is one recording run.
type Options struct {
	CrateDir string
	Unit     analyze.Unit
	Only     []string
	// Inputs is a JSONL file of `{"fn": name, "args": [...]}` calls to replay as they are.
	Inputs string
	// TestCommand runs the original's own suite to learn which exports it never touches.
	TestCommand []string
	// Timeout bounds the whole run; a pathological case must not hang it.
	Timeout time.Duration
	// PinClock writes pinned.json and passes the pinned clock/PRNG environment to the recorder.
	PinClock bool
	// Count limits generated cases per function. Zero keeps every generated case (library
	// callers); the CLI passes upstream's default 200. Cases from inputs, tests, fuzz or shadow
	// carry a source and are never dropped by this limit.
	Count int
	// Module imports the original from this JS module instead of its TS source.
	Module string
	// ResolveFrom is the folder whose node_modules resolves the original's imports.
	ResolveFrom string
	// NodeArgs are extra arguments passed to node.
	NodeArgs []string
	// Sandbox asks for the recorder to run the original without network or repository writes.
	Sandbox bool
	// AllowDropped is how many generated inputs the recording may leave out. Zero
	// keeps upstream's strict default; RUST_ANYTHING_ALLOW_DROPPED can raise it.
	AllowDropped int

	// The source fingerprint as it was when the drivers started. summarise saves
	// this snapshot, not the files after the drivers ran: an original that edits
	// itself while recording must leave a recording verify calls stale.
	sourceFiles       []SourceFingerprint
	unitFingerprint   string
	sourceSnapshotted bool
}

// Summary is what `record` prints.
type Summary struct {
	Cases        int                   `json:"cases"`
	Functions    int                   `json:"functions"`
	Fingerprint  string                `json:"fingerprint"`
	Throws       int                   `json:"throw_paths"`
	TimedOut     int                   `json:"timed_out,omitempty"`
	Generated    int                   `json:"generated,omitempty"`
	Dropped      int                   `json:"dropped,omitempty"`
	DroppedCases []harness.DroppedCase `json:"dropped_cases,omitempty"`
	Inapplicable int                   `json:"inapplicable,omitempty"`
	Untested     []string              `json:"untested,omitempty"`
}

// Run writes the driver, runs it, and stores cases.jsonl plus the source fingerprint.
func Run(opts Options) (Summary, error) {
	crateDir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Summary{}, err
	}
	opts.CrateDir = crateDir
	work := filepath.Join(opts.CrateDir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return Summary{}, err
	}
	if opts.Sandbox {
		if _, err := process.SandboxReady(); err != nil {
			return Summary{}, err
		}
	}
	if err := harness.ClearTimedOut(work); err != nil {
		return Summary{}, err
	}
	if err := harness.ClearDropped(work); err != nil {
		return Summary{}, err
	}
	script := filepath.Join(work, "record.mjs")
	text := strings.Replace(driver, "%STRING_TABLE%", pool.JSValues(), 1)
	if err := os.WriteFile(script, []byte(pin.InjectJS(text)), 0o644); err != nil {
		return Summary{}, err
	}
	hooksPath, err := WriteResolver(work)
	if err != nil {
		return Summary{}, err
	}
	// The unit's path is relative to the plan root, not to the process: find it the same way.
	root := planRoot(opts.CrateDir, opts.Unit.Files[0])
	unitPath, err := filepath.Abs(filepath.Join(root, opts.Unit.Files[0]))
	if err != nil {
		return Summary{}, err
	}
	if opts.Module != "" {
		unitPath, err = filepath.Abs(opts.Module)
		if err != nil {
			return Summary{}, err
		}
	}
	if _, err := os.Stat(unitPath); err != nil {
		return Summary{}, fmt.Errorf("the unit is not where the plan says: %w", err)
	}

	// Python units are recorded by python3, JavaScript and TypeScript ones by node. Everything after the
	// recording — the driver, the bridge, gate, diff, check — is the same for both, because it reads
	// cases.jsonl and the Go port and knows nothing about where the answers came from.
	runtime, err := runtimeFor(opts.Unit.Files[0])
	if err != nil {
		return Summary{}, err
	}
	if runtime == "powershell" {
		// An enabled unit's wrapper would answer every call with the port. Record the original
		// definitions: stage the file without the marked block, next to the unit so $PSScriptRoot
		// and imports from sibling files still resolve.
		original, cleanup, err := stagePowerShellOriginal(unitPath, work)
		if err != nil {
			return Summary{}, err
		}
		defer cleanup()
		unitPath = original
	}
	sourceFiles, unitFingerprint, err := fingerprintSource(opts, unitPath)
	if err != nil {
		return Summary{}, err
	}
	opts.sourceFiles = sourceFiles
	opts.unitFingerprint = unitFingerprint
	opts.sourceSnapshotted = true

	if err := manifestMatchesUnit(opts.CrateDir, opts.Unit); err != nil {
		return Summary{}, err
	}
	plan, throws := typePlan(opts.Unit)
	if len(opts.Only) > 0 {
		// `--only clamp` against a unit whose export is named `tpClamp` recorded **0 cases and said nothing**.
		// A name that matches nothing is a typo, not an empty recording.
		missing := make([]string, 0, len(opts.Only))
		for _, name := range opts.Only {
			if _, ok := plan[name]; !ok {
				missing = append(missing, name)
			}
		}
		if len(missing) == len(opts.Only) {
			have := make([]string, 0, len(plan))
			for name := range plan {
				have = append(have, name)
			}
			sort.Strings(have)
			return Summary{}, fmt.Errorf("--only names none of this unit's exports (%s); it has %s",
				strings.Join(missing, ", "), strings.Join(have, ", "))
		}
	}
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return Summary{}, err
	}
	planPath := filepath.Join(work, "params.json")
	if err := os.WriteFile(planPath, planJSON, 0o644); err != nil {
		return Summary{}, err
	}
	extraPath := filepath.Join(work, "inputs.jsonl")
	extra := ""
	if opts.Inputs != "" {
		raw, err := os.ReadFile(opts.Inputs)
		if err != nil {
			return Summary{}, fmt.Errorf("reading %s: %w", opts.Inputs, err)
		}
		if err := os.WriteFile(extraPath, raw, 0o644); err != nil {
			return Summary{}, err
		}
		extra = extraPath
	}

	out := filepath.Join(opts.CrateDir, "cases.jsonl")
	// Keep the recording that was here before this run. If the new one holds an
	// environment secret, the harness puts a clean previous copy back rather
	// than publishing the leak or losing the last good recording.
	previous, _ := os.ReadFile(out)
	limit := opts.Timeout
	if limit <= 0 {
		limit = 120 * time.Second
		if runtime == "rust" {
			// A crate's dependency graph is minutes to build, not seconds: the first cargo run of a real
			// project would have been killed by the script-sized clock.
			limit = 20 * time.Minute
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	// The recorder writes a temporary file and the finished recording is renamed into place: a reader
	// (a `diff` or a `gate` running at the same time) sees the old recording or the new one, never half
	// of one.
	// Keep the unfinished recording inside work so a sandboxed original can
	// write it without making the crate folder writable.
	staged := filepath.Join(work, "cases.jsonl.staged")
	var cmd *exec.Cmd
	// retryOutArg is the argument each runtime's driver takes its output path
	// in. A runtime that reports per-case progress and resumes from the flags
	// file sets it; the others keep the whole-run clock.
	retryOutArg := -1
	// retryStdoutCases is for a generated recorder that prints its cases to stdout rather than
	// writing the path argument. It still speaks the per-case progress/resume protocol.
	retryStdoutCases := false
	var nodeCovDir string
	var pyCovPath string
	var rbCovPath string
	var phpCovPath string
	var psCovPath string
	var luaCovPath string
	var elixirCovPath string
	var scalaCovPath string
	var bashCovPath string
	var javaCovPath string
	var kotlinCovPath string
	var csOutDir string
	switch runtime {
	case "python":
		pyScript := filepath.Join(work, "record.py")
		if err := os.WriteFile(pyScript, []byte(pin.InjectPython(pythonDriver)), 0o644); err != nil {
			return Summary{}, err
		}
		// Run the recorder under a line tracer so the recording also says which lines of the unit ran.
		wrapper := filepath.Join(work, "trace_record.py")
		if err := os.WriteFile(wrapper, []byte(pythonTracer), 0o644); err != nil {
			return Summary{}, err
		}
		pyCovPath = filepath.Join(work, "python-lines.json")
		cmd = exec.CommandContext(ctx, "python3", wrapper, pyCovPath, unitPath, pyScript,
			unitPath, staged, planPath, extra, strings.Join(opts.Only, ","))
		retryOutArg = 6
		// A Python module in a package is imported by name, so its relative imports resolve; that needs the
		// root the package sits under, which is the plan root this tool already knows.
		if root := planRoot(opts.CrateDir, opts.Unit.Files[0]); root != "" {
			cmd.Env = append(os.Environ(),
				"GOLANG_ANYTHING_PY_ROOT="+root,
				"GOLANG_ANYTHING_PY_MODULE="+pythonModuleName(opts.Unit.Files[0]))
		}
	case "go":
		if err := goToolchainAvailable(); err != nil {
			return Summary{}, err
		}
		var goExtras []inputCall
		if extra != "" {
			goExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		// A Go unit is one package directory, possibly several files. The driver calls the exported free
		// functions directly through a module that requires and replaces the package's own module.
		sourceRoot := planRoot(opts.CrateDir, opts.Unit.Files[0])
		sigs, err := goSignatures(sourceRoot, opts.Unit.Files)
		if err != nil {
			return Summary{}, err
		}
		driverDir, err := prepareGoRecorder(work, opts, filepath.Dir(unitPath), sourceRoot, plan, sigs, goExtras)
		if err != nil {
			return Summary{}, err
		}
		// Reuse the recorder compiled for this exact generated module, unit package, module files
		// and build environment. `go run` paid the Go command's startup/compile path for every
		// recording; a changed input changes the key and rebuilds, while the cached file is always
		// one this tool built from the checked sources.
		perCase := process.CaseTimeout(10 * time.Second)
		newCmd := func(part string) (*exec.Cmd, error) {
			c, err := goRecorderCommand(ctx, driverDir, work, filepath.Dir(unitPath))
			if err != nil {
				return nil, err
			}
			// A go.work above the package would otherwise replace the original module with a workspace copy,
			// hiding the exact source files the fingerprint was taken from.
			c.Env = append(c.Env, "GOWORK=off")
			if err := prepareRecordCommand(c, opts, work); err != nil {
				return nil, err
			}
			return c, nil
		}
		// The Go driver writes JSONL to stdout. The retry runner streams each attempt into a part and
		// keeps the complete lines, stops one looping input at the per-case limit, then replays the
		// earlier calls in a fresh driver and records the remaining inputs.
		omitted, runErr := runRecordToStagedRetry(ctx, staged, work, perCase, true, newCmd)
		if runErr != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated Go case runs too long, "+
					"so add real inputs with --inputs instead", limit)
			}
			return Summary{}, fmt.Errorf("recording the Go package failed: %w", runErr)
		}
		// The timeout list is part of the drop accounting: harness.Drops reads it to stop the
		// timed-out inputs being counted a second time as missing lines, so it has to exist first.
		if err := writeTimedOut(work, omitted); err != nil {
			return Summary{}, err
		}
		accounted, err := accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
		if err != nil {
			return Summary{}, err
		}
		if err := os.Rename(staged, out); err != nil {
			return Summary{}, err
		}
		if err := refuseRecordedSecrets(out, previous); err != nil {
			return Summary{}, err
		}
		list, err := cases.Read(out)
		if err != nil {
			return Summary{}, err
		}
		sum, err := summarise(list, unitPath, opts, work, throws)
		if err != nil {
			return Summary{}, err
		}
		if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
			return Summary{}, err
		}
		sum.TimedOut = len(omitted)
		return sum, nil
	case "rust":
		// A Rust unit that sits in a crate is recorded through cargo, so `use serde_json::Value` and
		// `use crate::Engine` resolve the way they do in the project; a standalone file still goes through
		// plain `rustc`, which is faster and needs no network.
		var inputCalls []inputCall
		if extra != "" {
			inputCalls, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		if root := rustCrateRoot(unitPath); root != "" {
			return recordRustCargo(ctx, opts, unitPath, root, plan, throws, staged, out, previous, inputCalls)
		}
		harness := filepath.Join(work, "record.rs")
		body, err := rustRecorder(plan, onlySet(opts.Only), inputCalls)
		if err != nil {
			return Summary{}, err
		}
		src := fmt.Sprintf("#[path = %q]\nmod unit;\n\n%s", strings.ReplaceAll(unitPath, `\`, "/"), body)
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Summary{}, err
		}
		binary := filepath.Join(work, "recorder")
		build := exec.CommandContext(ctx, "rustc", "--edition", "2021", "-O", "-A", "warnings",
			"-C", "instrument-coverage", "-o", binary, harness)
		if _, err := runRecordCommand(build, nil, os.Stderr, 0); err != nil {
			return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
		}
		rustProfPath := filepath.Join(work, "rust.profraw")
		run := exec.CommandContext(ctx, binary)
		run.Env = append(os.Environ(), "LLVM_PROFILE_FILE="+rustProfPath)
		perCase := process.CaseTimeout(10 * time.Second)
		newCmd := func(part string) (*exec.Cmd, error) {
			c := cloneRecordCommand(ctx, run, part, -1)
			if err := prepareRecordCommand(c, opts, work); err != nil {
				return nil, err
			}
			return c, nil
		}
		omitted, runErr := runRecordToStagedRetry(ctx, staged, work, perCase, true, newCmd)
		if runErr != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated Rust case runs too long, "+
					"so add real inputs with --inputs instead", limit)
			}
			return Summary{}, fmt.Errorf("recording failed: %w", runErr)
		}
		writeRustCoverage(binary, rustProfPath, unitPath, opts.CrateDir)
		if err := writeTimedOut(work, omitted); err != nil {
			return Summary{}, err
		}
		accounted, err := accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
		if err != nil {
			return Summary{}, err
		}
		if err := os.Rename(staged, out); err != nil {
			return Summary{}, err
		}
		if err := refuseRecordedSecrets(out, previous); err != nil {
			return Summary{}, err
		}
		list, err := cases.Read(out)
		if err != nil {
			return Summary{}, err
		}
		sum, err := summarise(list, unitPath, opts, work, throws)
		if err != nil {
			return Summary{}, err
		}
		if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
			return Summary{}, err
		}
		sum.TimedOut = len(omitted)
		return sum, nil
	case "scala":
		var scalaExtras []inputCall
		if extra != "" {
			scalaExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		recorder := filepath.Join(work, "Recorder.scala")
		if err := os.WriteFile(recorder, []byte(scalaRecorder(plan, onlySet(opts.Only), scalaExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		args := []string{"run", "--server=false"}
		if jar := scalaCoverageAgentJar(work); jar != "" {
			scalaCovPath = filepath.Join(work, "java-lines.txt")
			args = append(args, "--java-opt=-javaagent:"+jar+"="+scalaCovPath)
		}
		args = append(args, recorder, unitPath, "--", staged)
		cmd = exec.CommandContext(ctx, "scala-cli", args...)
		cmd.Env = append(os.Environ(), ScalaEnv()...)
		retryOutArg = len(cmd.Args) - 1
	case "bash":
		var bashExtras []inputCall
		if extra != "" {
			bashExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		recorder := filepath.Join(work, "recorder.sh")
		if err := os.WriteFile(recorder, []byte(bashRecorder(plan, unitPath, onlySet(opts.Only), bashExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		bashCovPath = filepath.Join(work, "bash-trace.log")
		cmd = exec.CommandContext(ctx, "bash", recorder, staged, bashCovPath)
		retryOutArg = 2
	case "elixir":
		var elixirExtras []inputCall
		if extra != "" {
			elixirExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		ebin := filepath.Join(work, "elixir-ebin")
		if err := os.MkdirAll(ebin, 0o755); err != nil {
			return Summary{}, err
		}
		compile := exec.CommandContext(ctx, "elixirc", "-o", ebin, unitPath)
		if _, err := runRecordCommand(compile, nil, os.Stderr, 0); err != nil {
			return Summary{}, fmt.Errorf("compiling the Elixir unit for coverage: %w", err)
		}
		elixirCovPath = filepath.Join(work, "elixir-lines.txt")
		recorder := filepath.Join(work, "recorder.exs")
		if err := os.WriteFile(recorder, []byte(elixirCoverageRecorder(plan, unitPath, onlySet(opts.Only), ebin, elixirCovPath, elixirExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		cmd = exec.CommandContext(ctx, "elixir", recorder, staged, elixirCovPath)
		retryOutArg = 2
	case "lua":
		var luaExtras []inputCall
		if extra != "" {
			luaExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		recorder := filepath.Join(work, "recorder.lua")
		if err := os.WriteFile(recorder, []byte(luaRecorder(plan, unitPath, onlySet(opts.Only), luaExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		interp := "luajit"
		if _, lookErr := exec.LookPath(interp); lookErr != nil {
			interp = "lua"
		}
		luaCovPath = filepath.Join(work, "lua-lines.json")
		cmd = exec.CommandContext(ctx, interp, recorder, staged, luaCovPath)
		retryOutArg = 2
	case "c", "cpp":
		// A C or C++ unit cannot be handed JSON either: the program that calls it is generated and compiled
		// together with it, so the compiler checks every literal.
		ext, compiler := ".c", "clang"
		if runtime == "cpp" {
			ext, compiler = ".cpp", "clang++"
		}
		harness := filepath.Join(work, "recorder"+ext)
		// The unit is included, not linked: its functions are definitions in a file, and a unity build is the
		// only way to call them without inventing a header. The include path reaches back to the source.
		include := CXXPrelude(runtime == "cpp") + fmt.Sprintf("#include \"%s\"\n", strings.ReplaceAll(unitPath, `\`, `/`))
		var cExtras []inputCall
		if extra != "" {
			cExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		if err := os.WriteFile(harness, []byte(include+cRecorder(plan, runtime == "cpp", onlySet(opts.Only), cExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		binary := filepath.Join(work, "recorder")
		args := []string{"-O1", "-fprofile-instr-generate", "-fcoverage-mapping", "-o", binary, harness}
		if runtime == "c" {
			// The unit is included, not linked: a C unit's functions are not in a library yet.
			args = append(args, "-lm")
		} else {
			args = append(args, "-std=c++17", "-lm")
			args = append(args, CXXProjectFlags(unitPath)...)
		}
		build := exec.CommandContext(ctx, compiler, args...)
		if _, err := runRecordCommand(build, nil, os.Stderr, 0); err != nil {
			return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
		}
		profPath := filepath.Join(work, "c.profraw")
		run := exec.CommandContext(ctx, binary)
		run.Env = append(os.Environ(), "LLVM_PROFILE_FILE="+profPath)
		perCase := process.CaseTimeout(10 * time.Second)
		newCmd := func(part string) (*exec.Cmd, error) {
			c := cloneRecordCommand(ctx, run, part, -1)
			if err := prepareRecordCommand(c, opts, work); err != nil {
				return nil, err
			}
			return c, nil
		}
		omitted, runErr := runRecordToStagedRetry(ctx, staged, work, perCase, true, newCmd)
		if runErr != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated %s case runs too long, "+
					"so add real inputs with --inputs instead", limit, runtime)
			}
			return Summary{}, fmt.Errorf("recording failed: %w", runErr)
		}
		writeCXXCoverage(binary, profPath, unitPath, opts.CrateDir)
		if err := writeTimedOut(work, omitted); err != nil {
			return Summary{}, err
		}
		accounted, err := accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
		if err != nil {
			return Summary{}, err
		}
		if err := os.Rename(staged, out); err != nil {
			return Summary{}, err
		}
		if err := refuseRecordedSecrets(out, previous); err != nil {
			return Summary{}, err
		}
		list, err := cases.Read(out)
		if err != nil {
			return Summary{}, err
		}
		sum, err := summarise(list, unitPath, opts, work, throws)
		if err != nil {
			return Summary{}, err
		}
		if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
			return Summary{}, err
		}
		sum.TimedOut = len(omitted)
		return sum, nil
	case "java":
		// A JVM has no JSON in its standard library, so the calls are written out as source and compiled
		// with the unit. javac is asked to put the classes in work/, and java runs the harness from there.
		// `--inputs` calls are written into the same source: the harness cannot read a file at run time.
		var javaExtras []inputCall
		if extra != "" {
			javaExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		recorder := filepath.Join(work, "Recorder.java")
		if err := os.WriteFile(recorder, []byte(javaRecorder(plan, javaClassName(opts.Unit.Files[0]), javaPackage(unitPath), onlySet(opts.Only), javaExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		classes := filepath.Join(work, "classes")
		if err := os.MkdirAll(classes, 0o755); err != nil {
			return Summary{}, err
		}
		// A unit copied out of a real project imports its siblings, and javac only ever saw the one file: `commons-lang` answered "找不到符号 ArrayUtils" on the first real unit tried. The source
		// root is the unit's directory with its own package segments removed, so javac compiles what the file refers to, the way the project builds itself.
		args := []string{"-d", classes}
		if root := javaSourceRoot(unitPath); root != "" {
			args = append(args, "-sourcepath", root)
		}
		args = append(args, unitPath, recorder)
		build := exec.CommandContext(ctx, "javac", args...)
		if _, err := runRecordCommand(build, nil, os.Stderr, 0); err != nil {
			return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
		}
		javaArgs := []string{}
		if jar := javaCoverageAgentJar(work); jar != "" {
			javaCovPath = filepath.Join(work, "java-lines.txt")
			javaArgs = append(javaArgs, "--add-exports", "java.base/jdk.internal.org.objectweb.asm=ALL-UNNAMED",
				"-javaagent:"+jar+"="+javaCovPath)
		}
		javaArgs = append(javaArgs, "-cp", classes, "Recorder")
		cmd = exec.CommandContext(ctx, "java", javaArgs...)
		// The harness prints to stdout and speaks the per-case progress/resume
		// protocol, so the retry runner streams each attempt's stdout into its part.
		retryStdoutCases = true
	case "powershell":
		script := filepath.Join(work, "record.ps1")
		if abs, err := filepath.Abs(unitPath); err == nil {
			unitPath = abs
		}
		if abs, err := filepath.Abs(script); err == nil {
			script = abs
		}
		if err := os.WriteFile(script, []byte(powershellDriver), 0o644); err != nil {
			return Summary{}, err
		}
		psCovPath = filepath.Join(work, "powershell-lines.txt")
		cmd = exec.CommandContext(ctx, "pwsh", "-NoLogo", "-NoProfile", "-File", script,
			unitPath, staged, planPath, extra, strings.Join(opts.Only, ","), psCovPath)
		retryOutArg = 6
	case "csharp":
		// The C# recorder is generated source, not a driver that reads a file at run time: --inputs calls are
		// written into Recorder.cs at generation time.
		var csExtras []inputCall
		if extra != "" {
			csExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		// C# needs a project file as well as the sources: dotnet will not compile a bare .cs pair.
		dir := filepath.Join(work, "csproj")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Summary{}, err
		}
		src, err := os.ReadFile(unitPath)
		if err != nil {
			return Summary{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, "Unit.cs"), src, 0o644); err != nil {
			return Summary{}, err
		}
		// A promoted unit is a proxy in its own file and the class it instantiates is a sibling, and real
		// projects split a namespace across subfolders. Copy the C# sources recursively under Sib/.
		if err := CopyCSharpSiblings(unitPath, dir); err != nil {
			return Summary{}, err
		}
		// A partial class can live in a file whose name is not the class: CodedOutputStream.ComputeSize.cs
		// declares partial class CodedOutputStream. The manifest carries that receiver; fall back to the
		// file base only for units the extractor could not attach to a class.
		csClass := csharpClassForUnit(opts.Unit.Files, opts.Unit.Exports)
		if err := os.WriteFile(filepath.Join(dir, "Recorder.cs"), []byte(csharpRecorder(plan, csClass, csNamespace(unitPath), onlySet(opts.Only), csExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		proj := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net11.0</TargetFramework>
    <Nullable>disable</Nullable>
    <AssemblyName>recorder</AssemblyName>
    <RootNamespace>recorder</RootNamespace>
    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>
  </PropertyGroup>
</Project>
`
		if err := os.WriteFile(filepath.Join(dir, "recorder.csproj"), []byte(proj), 0o644); err != nil {
			return Summary{}, err
		}
		// -o must be absolute: dotnet resolves it against its own working directory, which is the project
		// folder, so a relative output path landed inside csproj/ and the run found nothing to execute.
		outDir, absErr := filepath.Abs(filepath.Join(work, "csbin"))
		if absErr != nil {
			return Summary{}, absErr
		}
		build := func() error {
			cmd := exec.CommandContext(ctx, "dotnet", "build", "--nologo", "-c", "Release", "-o", outDir)
			cmd.Dir = dir
			_, err := runRecordCommand(cmd, nil, os.Stderr, 0)
			return err
		}
		if err := build(); err != nil {
			// Siblings are there for a promoted unit that instantiates one, but a real project's folder holds
			// files that only compile inside their own project — `Newtonsoft.Json` answers CS0104 (its own
			// Func<> shim against System.Func<>) and CS0246 for types defined two folders away. Retry with the
			// unit alone: `MathUtils.IntLength` needs nothing else, and the first error is what gets reported
			// if the retry fails too.
			_ = os.RemoveAll(filepath.Join(dir, "Sib"))
			fmt.Fprintf(os.Stderr, "golang-anything: the unit's siblings do not compile together; retrying with the unit alone\n")
			if err2 := build(); err2 != nil {
				return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
			}
		}
		// The binary has to be named by an absolute path: work/ is relative to where the tool was started,
		// and exec resolves against the process's own directory.
		binary, absErr := filepath.Abs(filepath.Join(work, "csbin", "recorder"))
		if absErr != nil {
			return Summary{}, absErr
		}
		cmd = exec.CommandContext(ctx, binary)
		// The app host looks for a shared runtime and finds none: the SDK installed by brew keeps it under
		// its own root, and DOTNET_ROOT is how the host is told. Without it the run dies with 131 and a
		// sentence about installing .NET on a machine that has it.
		if root := dotnetRoot(); root != "" {
			cmd.Env = append(os.Environ(), "DOTNET_ROOT="+root)
		}
		// The recorder prints to stdout and speaks the per-case progress/resume
		// protocol, so the retry runner streams each attempt's stdout into its part.
		retryStdoutCases = true
		csOutDir = outDir
	case "swift":
		harness := filepath.Join(work, "main.swift")
		var swiftExtras []inputCall
		if extra != "" {
			swiftExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		src := swiftRecorder(plan, onlySet(opts.Only), swiftExtras)
		if err := os.WriteFile(harness, []byte(src), 0o644); err != nil {
			return Summary{}, err
		}
		binary := filepath.Join(work, "recorder-bin")
		// Swift's -profile-generate + -profile-coverage-mapping produce an LLVM profraw and mapping that
		// xcrun's llvm-profdata/llvm-cov export carries line counts for the unit, the same shape C/C++ use.
		sources := append([]string{unitPath}, SwiftModuleSources(unitPath)...)
		sources = append(sources, harness)
		buildSwift := func(srcs []string) error {
			args := append([]string{"-O", "-profile-generate", "-profile-coverage-mapping"}, srcs...)
			args = append(args, "-o", binary)
			build := exec.CommandContext(ctx, "swiftc", args...)
			_, err := runRecordCommand(build, nil, os.Stderr, 0)
			return err
		}
		if err := buildSwift(sources); err != nil {
			// A module's other source files can carry dependencies that need another module's sources
			// (SwiftTextDiff Core/Support); retry with the unit + recorder alone, as Kotlin does.
			if len(sources) > 2 && buildSwift([]string{unitPath, harness}) != nil {
				return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
			} else if len(sources) <= 2 {
				return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
			}
		}
		profPath := filepath.Join(work, "swift.profraw")
		run := exec.CommandContext(ctx, binary)
		run.Env = append(os.Environ(), "LLVM_PROFILE_FILE="+profPath)
		// A Swift call that loops is stopped at the per-case limit; the generated main.swift reports
		// progress and resumes from the next case, the way the other compiled recorders do.
		perCase := process.CaseTimeout(10 * time.Second)
		newCmd := func(part string) (*exec.Cmd, error) {
			c := cloneRecordCommand(ctx, run, part, -1)
			if err := prepareRecordCommand(c, opts, work); err != nil {
				return nil, err
			}
			return c, nil
		}
		omitted, runErr := runRecordToStagedRetry(ctx, staged, work, perCase, true, newCmd)
		if runErr != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated Swift case runs too long, "+
					"so add real inputs with --inputs instead", limit)
			}
			return Summary{}, fmt.Errorf("recording failed: %w", runErr)
		}
		writeSwiftCoverage(binary, profPath, unitPath, opts.CrateDir)
		if err := writeTimedOut(work, omitted); err != nil {
			return Summary{}, err
		}
		accounted, err := accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
		if err != nil {
			return Summary{}, err
		}
		if err := os.Rename(staged, out); err != nil {
			return Summary{}, err
		}
		if err := refuseRecordedSecrets(out, previous); err != nil {
			return Summary{}, err
		}
		list, err := cases.Read(out)
		if err != nil {
			return Summary{}, err
		}
		sum, err := summarise(list, unitPath, opts, work, throws)
		if err != nil {
			return Summary{}, err
		}
		if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
			return Summary{}, err
		}
		sum.TimedOut = len(omitted)
		return sum, nil
	case "kotlin":
		// Kotlin is compiled: the recorder is a source file beside the unit, and kotlinc builds both.
		recorder := filepath.Join(work, "Recorder.kt")
		var ktExtras []inputCall
		if extra != "" {
			ktExtras, err = readInputCalls(extra)
			if err != nil {
				return Summary{}, err
			}
		}
		if err := os.WriteFile(recorder, []byte(kotlinRecorder(plan, "", kotlinPackage(unitPath), onlySet(opts.Only), ktExtras)), 0o644); err != nil {
			return Summary{}, err
		}
		classes := filepath.Join(work, "kclasses")
		if err := os.MkdirAll(classes, 0o755); err != nil {
			return Summary{}, err
		}
		// A promoted unit is a proxy in its own file, and the class it instantiates is a sibling: PHP's shim does the
		// same with `require_once`. Compiling the unit alone answers `unresolved reference: Timer`.
		sources := []string{unitPath, recorder}
		if siblings, err := filepath.Glob(filepath.Join(filepath.Dir(unitPath), "*.kt")); err == nil {
			for _, f := range siblings {
				if f != unitPath {
					sources = append(sources, f)
				}
			}
		}
		buildKt := func(srcs []string) error {
			_ = os.Remove(filepath.Join(work, "recorder.jar"))
			build := exec.CommandContext(ctx, "kotlinc",
				append(srcs, "-include-runtime", "-d", filepath.Join(work, "recorder.jar"))...)
			_, err := runRecordCommand(build, nil, os.Stderr, 0)
			return err
		}
		if err := buildKt(sources); err != nil {
			// Real repositories put dependent sources in other directories (Arrow's commonMain/ has
			// 24 sibling files that need sources outside this folder). Retry with the unit alone, as the
			// C# branch does; report the first error if that also fails.
			if len(sources) > 2 && buildKt([]string{unitPath, recorder}) != nil {
				return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
			} else if len(sources) <= 2 {
				return Summary{}, fmt.Errorf("compiling the unit and the recorder: %w", err)
			}
		}
		javaArgs := []string{}
		if jar := javaCoverageAgentJar(work); jar != "" {
			kotlinCovPath = filepath.Join(work, "kotlin-lines.txt")
			javaArgs = append(javaArgs, "--add-exports", "java.base/jdk.internal.org.objectweb.asm=ALL-UNNAMED",
				"-javaagent:"+jar+"="+kotlinCovPath)
		}
		javaArgs = append(javaArgs, "-jar", filepath.Join(work, "recorder.jar"))
		cmd = exec.CommandContext(ctx, "java", javaArgs...)
		// The harness prints to stdout and speaks the per-case progress/resume
		// protocol, so the retry runner streams each attempt's stdout into its part.
		retryStdoutCases = true
	case "php":
		script := filepath.Join(work, "record.php")
		if err := os.WriteFile(script, []byte(phpDriver), 0o644); err != nil {
			return Summary{}, err
		}
		if phpdbg, lookErr := exec.LookPath("phpdbg"); lookErr == nil {
			// The phpdbg SAPI exposes the opcode log, which gives line coverage. Plain php has no such API.
			phpCovPath = filepath.Join(work, "php-lines.json")
			cmd = exec.CommandContext(ctx, phpdbg, "-qrr", script, unitPath, staged, planPath, extra,
				strings.Join(opts.Only, ","), phpCovPath)
		} else {
			cmd = exec.CommandContext(ctx, "php", script, unitPath, staged, planPath, extra,
				strings.Join(opts.Only, ","))
		}
		retryOutArg = 3
		if phpCovPath != "" {
			retryOutArg = 4
		}
	case "ruby":
		rb := filepath.Join(work, "record.rb")
		if err := os.WriteFile(rb, []byte(rubyDriver), 0o644); err != nil {
			return Summary{}, err
		}
		// TracePoint records the unit's executed lines while the recorder runs.
		rbWrapper := filepath.Join(work, "trace_record.rb")
		if err := os.WriteFile(rbWrapper, []byte(rubyTracer), 0o644); err != nil {
			return Summary{}, err
		}
		rbCovPath = filepath.Join(work, "ruby-lines.json")
		cmd = exec.CommandContext(ctx, "ruby", rbWrapper, rbCovPath, unitPath, rb, unitPath, staged, planPath, extra,
			strings.Join(opts.Only, ","))
		retryOutArg = 6
	default:
		// The flag probe runs node --help before the recorder. fuzz already remembers it under
		// work/; record and bench paid the probe on every invocation instead. The cache names
		// the node executable it probed (path, size, mtime) and is re-probed when that changes.
		args := append(nodeflags.ArgsCached(work), opts.NodeArgs...)
		args = append(args, "--import", hooksPath, script, unitPath, staged, planPath, extra,
			strings.Join(opts.Only, ","))
		nodeCovDir = filepath.Join(work, "v8cov")
		_ = os.RemoveAll(nodeCovDir)
		_ = os.MkdirAll(nodeCovDir, 0o755)
		cmd = exec.CommandContext(ctx, "node", args...)
		retryOutArg = len(cmd.Args) - 4
		// V8 writes one coverage file per process; reading it after the run says how much of the unit the
		// recorded cases actually reached.
		cmd.Env = append(os.Environ(), "NODE_V8_COVERAGE="+nodeCovDir)
		if opts.ResolveFrom != "" {
			resolved, err := filepath.Abs(opts.ResolveFrom)
			if err != nil {
				return Summary{}, err
			}
			cmd.Env = append(cmd.Env, "NODE_PATH="+resolved)
		}
	}
	var pinCfg *pin.Pin
	if opts.PinClock {
		ext := strings.ToLower(filepath.Ext(opts.Unit.Files[0]))
		if ext != ".py" && ext != ".ts" && ext != ".js" {
			return Summary{}, fmt.Errorf("record --pin-clock covers Python and JS/TS units only, not %s", ext)
		}
		pinCfg, err = pin.Load(opts.CrateDir)
		if err != nil {
			return Summary{}, err
		}
		if pinCfg == nil {
			p := pin.Default()
			if err := pin.Save(opts.CrateDir, p); err != nil {
				return Summary{}, err
			}
			pinCfg = &p
		}
	}
	if pinCfg != nil {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = pin.ApplyEnviron(env, pinCfg)
	}
	var omitted []int
	var accounted *dropAccounting
	useRetry := retryOutArg >= 0 || retryStdoutCases
	if useRetry {
		perCase := process.CaseTimeout(10 * time.Second)
		newCmd := func(part string) (*exec.Cmd, error) {
			c := cloneRecordCommand(ctx, cmd, part, retryOutArg)
			if err := prepareRecordCommand(c, opts, work); err != nil {
				return nil, err
			}
			return c, nil
		}
		omitted, err = runRecordToStagedRetry(ctx, staged, work, perCase, retryStdoutCases, newCmd)
		if err != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated case runs too long, "+
					"so add real inputs with --inputs instead", limit)
			}
			return Summary{}, fmt.Errorf("recording failed: %w", err)
		}
		// Write the timeout list before accounting: harness.Drops reads it to tell a timed-out
		// input from a line the driver never wrote, and adding len(omitted) again would count
		// every timeout twice.
		if err := writeTimedOut(work, omitted); err != nil {
			return Summary{}, err
		}
		accounted, err = accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
		if err != nil {
			return Summary{}, err
		}
	} else {
		if err := prepareRecordCommand(cmd, opts, work); err != nil {
			return Summary{}, err
		}
		if _, err := runRecordCommand(cmd, nil, os.Stderr, 0); err != nil {
			if ctx.Err() != nil {
				return Summary{}, fmt.Errorf("recording did not finish in %s: one generated case runs too long, "+
					"so add real inputs with --inputs instead", limit)
			}
			return Summary{}, fmt.Errorf("recording failed: %w", err)
		}
		accounted, err = accountStaged(opts.CrateDir, staged, work, 0, false, opts.AllowDropped, 0)
		if err != nil {
			return Summary{}, err
		}
	}
	if err := os.Rename(staged, out); err != nil {
		return Summary{}, fmt.Errorf("moving the finished recording into place: %w", err)
	}
	if err := refuseRecordedSecrets(out, previous); err != nil {
		return Summary{}, err
	}
	if nodeCovDir != "" {
		writeNodeCoverage(nodeCovDir, unitPath, opts.CrateDir)
	}
	if pyCovPath != "" {
		writePythonCoverage(pyCovPath, unitPath, opts.CrateDir)
	}
	if rbCovPath != "" {
		writeRubyCoverage(rbCovPath, unitPath, opts.CrateDir)
	}
	if phpCovPath != "" {
		writePHPCoverage(phpCovPath, unitPath, opts.CrateDir)
	}
	if psCovPath != "" {
		writePowerShellCoverage(psCovPath, unitPath, opts.CrateDir)
	}
	if luaCovPath != "" {
		writeTracerCoverage(luaCovPath, unitPath, opts.CrateDir)
	}
	if elixirCovPath != "" {
		writeElixirCoverage(elixirCovPath, unitPath, opts.CrateDir)
	}
	if javaCovPath != "" {
		writeJavaCoverage(javaCovPath, unitPath, opts.CrateDir)
	}
	if kotlinCovPath != "" {
		writeKotlinCoverage(kotlinCovPath, unitPath, opts.CrateDir)
	}
	if csOutDir != "" {
		writeCSharpCoverage(csOutDir, filepath.Join(csOutDir, "recorder.dll"), work, unitPath, opts.CrateDir)
	}
	if scalaCovPath != "" {
		writeJavaCoverage(scalaCovPath, unitPath, opts.CrateDir)
	}
	if bashCovPath != "" {
		writeBashCoverage(bashCovPath, unitPath, opts.CrateDir)
	}
	list, err := cases.Read(out)
	if err != nil {
		return Summary{}, err
	}

	sum, err := summarise(list, unitPath, opts, work, throws)
	if err != nil {
		return Summary{}, err
	}
	if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
		return Summary{}, err
	}
	sum.TimedOut = len(omitted)
	return sum, nil
}

// writeTimedOut records the inputs left out after running past the per-case
// limit. Drivers report only the input index, so each entry names that index;
// the count is what the drop accounting reads.
func writeTimedOut(work string, indices []int) error {
	entries := make([]map[string]any, 0, len(indices))
	for _, index := range indices {
		entries = append(entries, map[string]any{"index": index})
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return writeWholeFile(filepath.Join(work, harness.TimedOutFile), raw)
}

// allInputsHaveSource reports whether every non-blank input line carries a source. It lets a gate
// tell a generated case (no from) apart from a call whose source metadata was lost.
func allInputsHaveSource(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	seen := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		seen = true
		var input map[string]any
		if json.Unmarshal([]byte(line), &input) != nil {
			return false
		}
		if _, ok := input[recording.CaseSourceField]; !ok {
			return false
		}
	}
	return seen
}

// inputSourcesKept reports the recorders that carry an input line's `from` onto the case it
// produces. Those are the languages `record --from-tests` knows, plus Go: a node, Python or Ruby
// recorder that dropped the source would make a gate read the call as generated.
func inputSourcesKept(unit analyze.Unit) bool {
	if isGoUnit(unit) {
		return true
	}
	if len(unit.Files) == 0 {
		return false
	}
	first := unit.Files[0]
	switch strings.ToLower(filepath.Ext(first)) {
	case ".py", ".pyi", ".rb", ".rake":
		return true
	}
	return isJSFile(first)
}

// refuseRecordedSecrets keeps environment secrets out of the committable recording.
// A leak restores a clean previous recording or removes/empties the new one.
func refuseRecordedSecrets(casesPath string, previous []byte) error {
	return harness.RefuseRecordedSecrets(casesPath, previous, harness.UnicodeEnv())
}

// limitGeneratedCases keeps the first count generated cases per function. A case with a `from`
// source came from inputs, tests, fuzz or shadow and is kept regardless, as upstream's --count
// only bounds generated calls. The raw lines are preserved so number spelling and member order
// survive the rewrite; the caller recomputes the recording hashes afterwards.
func limitGeneratedCases(path string, count int) ([]cases.Case, error) {
	list, err := cases.Read(path)
	if err != nil {
		return nil, err
	}
	perFn := map[string]int{}
	kept := make([]cases.Case, 0, len(list))
	var lines []string
	for _, c := range list {
		raw := c.RawLine()
		sourced := false
		if len(raw) > 0 {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil {
				_, sourced = fields["from"]
			}
		}
		if !sourced {
			if perFn[c.Fn] >= count {
				continue
			}
			perFn[c.Fn]++
		}
		kept = append(kept, c)
		if len(raw) > 0 {
			lines = append(lines, string(raw))
		} else if encoded, err := json.Marshal(c); err == nil {
			lines = append(lines, string(encoded))
		}
	}
	body := ""
	if len(lines) > 0 {
		body = strings.Join(lines, "\n") + "\n"
	}
	if err := writeWholeFile(path, []byte(body)); err != nil {
		return nil, err
	}
	return kept, nil
}

// fingerprintSource reads the original's fingerprint. Run calls it before a driver starts so the
// recording proves the source it was recorded from; summarise only falls back to it for callers
// that did not take that snapshot (Android recording goes through its own entry point).
func fingerprintSource(opts Options, unitPath string) ([]SourceFingerprint, string, error) {
	if isGoUnit(opts.Unit) {
		// One Go Unit is a package directory. Its recording is fresh only while every file in the
		// package is unchanged, so the combined hash covers the sorted paths and bytes.
		root := planRoot(opts.CrateDir, opts.Unit.Files[0])
		return FingerprintSources(root, opts.Unit.Files)
	}
	// The recording is of the original source. Fingerprinting the enabled file made every
	// `enable` invalidate the recording it had just been checked against.
	raw, err := recording.OriginalBytes(unitPath)
	if err != nil {
		return nil, "", err
	}
	return nil, fingerprint.Of(raw), nil
}

// stagePowerShellOriginal returns unitPath when it carries no enable block. Otherwise it writes the
// original bytes beside the unit (with a work-dir fallback for a read-only source tree) and returns
// the staging path with a cleanup that removes it.
func stagePowerShellOriginal(unitPath, work string) (string, func(), error) {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return "", nil, err
	}
	original, err := recording.OriginalBytes(unitPath)
	if err != nil {
		return "", nil, err
	}
	if string(original) == string(raw) {
		return unitPath, func() {}, nil
	}
	dir := filepath.Dir(unitPath)
	// Keep .psm1 so the driver imports a module rather than dot-sourcing a script: Export-ModuleMember
	// is only legal inside a module.
	suffix := filepath.Ext(unitPath)
	f, err := os.CreateTemp(dir, ".golang-anything-record-*"+suffix)
	if err != nil {
		f, err = os.CreateTemp(work, "original-*"+suffix)
		if err != nil {
			return "", nil, fmt.Errorf("staging the original PowerShell unit: %w", err)
		}
	}
	name := f.Name()
	if _, err := f.Write(original); err != nil {
		f.Close()
		os.Remove(name)
		return "", nil, fmt.Errorf("staging the original PowerShell unit: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", nil, fmt.Errorf("staging the original PowerShell unit: %w", err)
	}
	return name, func() { os.Remove(name) }, nil
}

// summarise is what happens after any recorder has written cases.jsonl: the source fingerprint, the count
// and the optional coverage run. Every language shares it, so a new recorder only has to produce the file.
func summarise(list []cases.Case, unitPath string, opts Options, work string, throws int) (Summary, error) {
	var err error
	if opts.Count > 0 {
		list, err = limitGeneratedCases(filepath.Join(opts.CrateDir, "cases.jsonl"), opts.Count)
		if err != nil {
			return Summary{}, err
		}
	}
	unitFingerprint := opts.unitFingerprint
	sourceFiles := opts.sourceFiles
	if !opts.sourceSnapshotted {
		sourceFiles, unitFingerprint, err = fingerprintSource(opts, unitPath)
		if err != nil {
			return Summary{}, err
		}
	}
	casesSHA := ""
	if casesRaw, err := os.ReadFile(filepath.Join(opts.CrateDir, "cases.jsonl")); err == nil {
		casesSHA = fingerprint.Of(casesRaw)
	}
	manifestSHA := ""
	if manifestRaw, err := os.ReadFile(filepath.Join(opts.CrateDir, "golang-anything.json")); err == nil {
		manifestSHA = fingerprint.Of(manifestRaw)
	}
	driverSHA := ""
	if driverRaw, err := os.ReadFile(filepath.Join(opts.CrateDir, "cmd", "godriver", "main.go")); err == nil {
		driverSHA = fingerprint.Of(driverRaw)
	}
	meta := map[string]any{"unit": opts.Unit.ID, "sha256": unitFingerprint, "throws": throws,
		"cases_sha256": casesSHA, "manifest_sha256": manifestSHA, "driver_sha256": driverSHA}
	if inputSourcesKept(opts.Unit) && opts.Inputs != "" && allInputsHaveSource(opts.Inputs) {
		meta[recording.SourcesKeptField] = true
	}
	if isGoUnit(opts.Unit) {
		meta["source_files"] = sourceFiles
	}
	recordedFrom := filepath.Join(opts.CrateDir, "recorded-from.json")
	modernErr := recording.SaveCrateRecording(opts.CrateDir, meta)
	if modernErr != nil {
		if err := writeWholeFile(recordedFrom, mustJSON(meta)); err != nil {
			return Summary{}, err
		}
	} else if _, statErr := os.Stat(recordedFrom); os.IsNotExist(statErr) {
		// A direct caller can record without a crate manifest; keep the older metadata shape
		// rather than leaving the recording without recorded-from.json.
		if err := writeWholeFile(recordedFrom, mustJSON(meta)); err != nil {
			return Summary{}, err
		}
	}
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.Fn] = true
	}
	s := Summary{Cases: len(list), Functions: len(seen), Fingerprint: unitFingerprint, Throws: throws}
	if len(opts.TestCommand) > 0 {
		s.Untested, err = coverage(work, opts.Unit, opts.TestCommand)
		if err != nil {
			fmt.Fprintf(os.Stderr, "golang-anything: test coverage: %v\n", err)
		}
	}
	return s, nil
}

// pythonModuleName turns a unit's path into the name Python would import it by: src/click/formatting.py is
// click.formatting, and the import root is the folder above the topmost package.
func pythonModuleName(rel string) string {
	name := strings.TrimSuffix(strings.TrimSuffix(rel, ".py"), "/__init__")
	return strings.ReplaceAll(name, "/", ".")
}

// dotnetRoot finds the SDK the app host needs, from the dotnet on PATH.
// DotnetRoot is dotnetRoot for other packages (profile needs DOTNET_ROOT for dotnet-trace).
func DotnetRoot() string { return dotnetRoot() }

func dotnetRoot() string {
	out, err := process.RunOutput(exec.Command("dotnet", "--info"), process.Quick)
	if err == nil && out.Success() {
		for _, line := range strings.Split(out.StdoutText(), "\n") {
			if i := strings.Index(line, "Base Path:"); i >= 0 {
				base := strings.TrimSpace(line[i+len("Base Path:"):])
				// <root>/sdk/<version> — the root is two levels up (the shared host lives in <root>/host).
				root := filepath.Dir(filepath.Dir(base))
				if root != "" {
					return root
				}
			}
		}
	}
	if path, err := exec.LookPath("dotnet"); err == nil {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Dir(filepath.Dir(resolved))
		}
	}
	return ""
}

// csClassName is the class a C# unit declares: the file's own name by convention, and the last one named in
// the file when it differs.
func csClassName(file string) string {
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// javaClassName is the public class in a .java file, which is the file's own name by convention.
func javaClassName(file string) string {
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// planRoot walks up from the crate until the unit's file is under a parent.
func planRoot(crateDir, rel string) string {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return crateDir
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Dir(crateDir)
		}
		dir = parent
	}
}

// typePlan maps each export to its parameter types in the dialect the driver knows, and counts the
// throw paths that a recorded failing case has to cover.
// planEntry is one export in the recorder's plan: where to find it, and what to call it with.
type planEntry struct {
	Path  string   `json:"path"`
	Types []string `json:"types"`
	// Returns is the dialect of the answer, for the recorders that print it from source: Java, C and C++
	// have to know which printer to call, where the dynamic languages just look at the value.
	Returns string `json:"returns,omitempty"`
	// Raw and RawReturns are the source's own spelling of each parameter and of the answer. Rust needs
	// them because `&str` and `String` are the same dialect and different literals, and because a
	// `Result<T, E>` decides whether the recorder prints an answer or an error.
	Raw        []string `json:"raw,omitempty"`
	RawReturns string   `json:"raw_returns,omitempty"`
	// Labels are Swift external labels, one per parameter; "_" means the argument is unlabelled.
	Labels []string `json:"labels,omitempty"`
	// Names are the declared parameter names. PowerShell splats by name so an undefined input can
	// keep its default instead of shifting the arguments after it.
	Names     []string `json:"names,omitempty"`
	Extension bool     `json:"extension,omitempty"`
}

func typePlan(u analyze.Unit) (map[string]planEntry, int) {
	// The plan answers, for each export, where the function lives and what to feed it. A static method
	// of an exported class lives at `Class.name`, not at `name`, and the recorder used to skip those
	// silently: 44 exports in the real repository recorded zero cases and said nothing.
	plan := map[string]planEntry{}
	throws := 0
	for _, e := range u.Exports {
		if e.Blocked != "" {
			continue
		}
		types := make([]string, len(e.Params))
		for i, p := range e.Params {
			types[i] = dialectType(p.Type)
		}
		path := e.Name
		if e.Method && e.Receiver != "" {
			path = e.Receiver + "." + e.Name
		}
		raw := make([]string, len(e.Params))
		for i, p := range e.Params {
			raw[i] = p.Type
		}
		labels := make([]string, len(e.Params))
		names := make([]string, len(e.Params))
		for i, p := range e.Params {
			labels[i] = p.Label
			names[i] = p.Name
		}
		plan[e.Name] = planEntry{Path: path, Types: types, Returns: dialectType(e.Returns),
			Raw: raw, RawReturns: e.Returns, Labels: labels, Names: names, Extension: e.Extension}
		throws += len(e.ThrowLines)
	}
	return plan, throws
}

// DialectType is the recorder's type-to-table mapping, exported so fuzz draws the values the recorder would
// accept (Rust's &str, bool, i64 ... were all "any" in fuzz before this existed).
func DialectType(t string) string { return dialectType(t) }

// dialectType narrows a TypeScript annotation to one of the generator's tables.
func dialectType(t string) string {
	t = strings.TrimSpace(t)
	// A statically typed language has already decided the value's kind: Java's int/float/boolean/String/char
	// and C's numeric kinds pass through, because the recorder writes literals the compiler will check.
	switch t {
	// `uint` and friends are C#'s unsigned kinds: without them here the type fell through to "any", the
	// literal lost its cast, and dotnet answered CS1503 for `IntLength(ulong)` on every case.
	case "int", "float", "boolean", "boolean?", "String", "char", "long", "short", "double", "float32", "decimal", "size_t", "ssize_t",
		"uint", "ulong", "ushort", "byte", "sbyte":
		return t
	// Rust's numeric and reference spellings: `&str` and `String` are one dialect with two literals,
	// which is why planEntry also keeps the raw type.
	case "&str", "&String":
		return "String"
	case "&[u8]", "Vec<u8>", "&Vec<u8>":
		return "bytes"
	case "bool":
		return "boolean"
	case "Int":
		return "int"
	case "Long":
		return "long"
	case "Boolean":
		return "boolean"
	case "Double":
		return "float"
	case "i8", "i16", "i32", "u8", "u16", "u32", "isize", "usize":
		return "int"
	case "i64", "u64", "i128", "u128":
		return "long"
	case "f32", "f64":
		return "float"
	}
	switch {
	case t == "string":
		return "string"
	case t == "number":
		return "number"
	case t == "boolean":
		return "boolean"
	case t == "string[]" || t == "Array<string>" || t == "ReadonlyArray<string>":
		return "string[]"
	case t == "number[]" || t == "Array<number>":
		return "number[]"
	case t == "AbortSignal":
		// A signal is a platform object: a number or a string makes the original read `.aborted` off
		// undefined and answer like an idle signal, which proves nothing about the throwing path.
		return "signal"
	case t == "Uint8Array" || t == "Buffer" || t == "Readonly<Uint8Array>":
		// A byte container is its own dialect: generating a number, a null or a string for it makes the
		// original read properties off a value no caller would pass, and the recording proves nothing.
		return "bytes"
	case strings.HasPrefix(t, "{") || strings.HasSuffix(t, "}"):
		return "object"
	}
	return "any"
}

// coverage runs the original's test suite under V8 coverage and reports the exports no test reached.
//
// This is evidence, not recording: it says which functions the tests actually call, so a plan can
// refuse to call a port tested when the original's own suite never touches it.
func coverage(work string, u analyze.Unit, command []string) ([]string, error) {
	dir := filepath.Join(work, "cov")
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = append(os.Environ(), "NODE_V8_COVERAGE="+dir)
	if _, err := runRecordCommand(cmd, os.Stderr, os.Stderr, process.Tests); err != nil {
		return nil, fmt.Errorf("%v: %w", command, err)
	}
	// The ranges a covered run reports for this unit tell us which lines ran.
	covered := map[int]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	target := filepath.Base(u.Files[0])
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var dump struct {
			Result []struct {
				URL       string `json:"url"`
				Functions []struct {
					Ranges []struct {
						StartOffset int `json:"startOffset"`
						EndOffset   int `json:"endOffset"`
						Count       int `json:"count"`
					} `json:"ranges"`
				} `json:"functions"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &dump) != nil {
			continue
		}
		for _, script := range dump.Result {
			if !strings.HasSuffix(script.URL, "/"+target) {
				continue
			}
			for _, fn := range script.Functions {
				for _, r := range fn.Ranges {
					if r.Count > 0 {
						covered[r.StartOffset] = true
					}
				}
			}
		}
	}
	if len(covered) == 0 {
		return nil, fmt.Errorf("no coverage for %s in %s", target, dir)
	}
	src, err := os.ReadFile(u.Files[0])
	if err != nil {
		return nil, err
	}
	var untested []string
	for _, e := range u.Exports {
		if e.Blocked != "" || !lineCovered(src, e, covered) {
			untested = append(untested, e.Name)
		}
	}
	sort.Strings(untested)
	return untested, nil
}

// lineCovered reports whether any offset on the export's first line ran.
func lineCovered(src []byte, e analyze.Export, covered map[int]bool) bool {
	start := 0
	for line := 1; line < e.Line; line++ {
		i := strings.IndexByte(string(src[start:]), '\n')
		if i < 0 {
			return false
		}
		start += i + 1
	}
	end := len(src)
	if i := strings.IndexByte(string(src[start:]), '\n'); i >= 0 {
		end = start + i
	}
	for off := start; off < end; off++ {
		if covered[off] {
			return true
		}
	}
	return false
}

// Count summarizes an existing recording.
func Count(crateDir string) (Summary, error) {
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return Summary{}, err
	}
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.Fn] = true
	}
	out := Summary{Cases: len(list), Functions: len(seen)}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json")); err == nil {
		var v struct {
			Fingerprint string `json:"sha256"`
			Throws      int    `json:"throws"`
		}
		if json.Unmarshal(raw, &v) == nil {
			out.Fingerprint = v.Fingerprint
			out.Throws = v.Throws
		}
	}
	return out, nil
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return []byte("{}")
	}
	return append(b, '\n')
}

// UpdateCasesHash refreshes the cases_sha256 field in recorded-from.json after a command legitimately
// appends to cases.jsonl (fuzz --keep). It is a no-op when the crate has no recorded-from.json.
func UpdateCasesHash(crateDir string) error {
	metaPath := filepath.Join(crateDir, "recorded-from.json")
	raw, err := os.ReadFile(metaPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	casesRaw, err := os.ReadFile(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return err
	}
	meta["cases_sha256"] = fingerprint.Of(casesRaw)
	return os.WriteFile(metaPath, mustJSON(meta), 0o644)
}

// FingerprintOf is the fingerprint `record` writes, for tests and for `diff`.
func FingerprintOf(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fingerprint.Of(raw), nil
}

var _ = ts.Param{} // the type table above is what makes a Param useful; keep the import honest

// runtimeFor names the interpreter that can run an original, or says there is none yet. The recording is
// the only part of this tool that is per-language: everything after it reads cases.jsonl.
// recordRustCargo builds a small cargo package beside the unit's crate, with the crate's dependency table, and runs
// the generated harness through it. `cargo run` puts its own progress on stderr, so stdout stays the case file.
func recordRustCargo(ctx context.Context, opts Options, unitPath, crateRoot string, plan map[string]planEntry,
	throws int, staged, out string, previous []byte, extras []inputCall) (Summary, error) {
	body, err := rustRecorder(plan, onlySet(opts.Only), extras)
	if err != nil {
		return Summary{}, err
	}
	dir := filepath.Join(crateRoot, harnessDir)
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		return Summary{}, err
	}
	binary := "ga-record"
	manifest, err := rustHarnessManifest(crateRoot, unitPath, binary)
	if err != nil {
		return Summary{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte(manifest), 0o644); err != nil {
		return Summary{}, err
	}
	unitLiteral := strings.ReplaceAll(unitPath, `\`, "/")
	main := fmt.Sprintf("#[path = %q]\nmod unit;\n\n%s", unitLiteral, body)
	if err := os.WriteFile(filepath.Join(dir, "src", "main.rs"), []byte(main), 0o644); err != nil {
		return Summary{}, err
	}
	// The first build of a crate's dependency graph is minutes, not seconds: the timeout that fits a script does
	// not fit a compile.
	rustProfPath := filepath.Join(dir, "rust.profraw")
	run := exec.CommandContext(ctx, "cargo", "run", "--quiet", "--manifest-path", filepath.Join(dir, "Cargo.toml"))
	run.Env = append(os.Environ(), "RUSTFLAGS=-C instrument-coverage", "LLVM_PROFILE_FILE="+rustProfPath)
	work := filepath.Join(opts.CrateDir, "work")
	perCase := process.CaseTimeout(10 * time.Second)
	newCmd := func(part string) (*exec.Cmd, error) {
		c := cloneRecordCommand(ctx, run, part, -1)
		if err := prepareRecordCommand(c, opts, work); err != nil {
			return nil, err
		}
		return c, nil
	}
	omitted, runErr := runRecordToStagedRetry(ctx, staged, work, perCase, true, newCmd)
	if runErr != nil {
		if ctx.Err() != nil {
			return Summary{}, fmt.Errorf("recording the Rust crate did not finish: one generated case runs too long, " +
				"so add real inputs with --inputs instead")
		}
		return Summary{}, fmt.Errorf("compiling and running the harness with cargo: %w", runErr)
	}
	writeRustCoverage(filepath.Join(dir, "target", "debug", binary), rustProfPath, unitPath, opts.CrateDir)
	if err := writeTimedOut(work, omitted); err != nil {
		return Summary{}, err
	}
	accounted, err := accountStaged(opts.CrateDir, staged, work, generatedInputs(work, omitted), true, opts.AllowDropped, len(omitted))
	if err != nil {
		return Summary{}, err
	}
	if err := os.Rename(staged, out); err != nil {
		return Summary{}, err
	}
	if err := refuseRecordedSecrets(out, previous); err != nil {
		return Summary{}, err
	}
	list, err := cases.Read(out)
	if err != nil {
		return Summary{}, err
	}
	sum, err := summarise(list, unitPath, opts, dir, throws)
	if err != nil {
		return Summary{}, err
	}
	if err := applyDropAccounting(opts.CrateDir, &sum, accounted); err != nil {
		return Summary{}, err
	}
	sum.TimedOut = len(omitted)
	return sum, nil
}

func runtimeFor(file string) (string, error) {
	switch {
	case strings.HasSuffix(file, ".py"), strings.HasSuffix(file, ".pyi"):
		return "python", nil
	case strings.HasSuffix(file, ".rb"), strings.HasSuffix(file, ".rake"):
		return "ruby", nil
	case strings.HasSuffix(file, ".java"):
		return "java", nil
	case strings.HasSuffix(file, ".php"):
		return "php", nil
	case strings.HasSuffix(file, ".kt"), strings.HasSuffix(file, ".kts"):
		return "kotlin", nil
	case strings.HasSuffix(file, ".swift"):
		return "swift", nil
	case strings.HasSuffix(file, ".cs"):
		return "csharp", nil
	case strings.HasSuffix(file, ".ps1"), strings.HasSuffix(file, ".psm1"):
		return "powershell", nil
	case strings.HasSuffix(file, ".go"):
		return "go", nil
	case strings.HasSuffix(file, ".rs"):
		return "rust", nil
	case strings.HasSuffix(file, ".lua"):
		return "lua", nil
	case strings.HasSuffix(file, ".sh"), strings.HasSuffix(file, ".bash"):
		return "bash", nil
	case strings.HasSuffix(file, ".scala"), strings.HasSuffix(file, ".sc"):
		return "scala", nil
	case strings.HasSuffix(file, ".ex"), strings.HasSuffix(file, ".exs"):
		return "elixir", nil
	case strings.HasSuffix(file, ".c"):
		return "c", nil
	case strings.HasSuffix(file, ".cc"), strings.HasSuffix(file, ".cpp"), strings.HasSuffix(file, ".cxx"),
		strings.HasSuffix(file, ".hpp"), strings.HasSuffix(file, ".hh"):
		return "cpp", nil
	case strings.HasSuffix(file, ".ts"), strings.HasSuffix(file, ".tsx"),
		strings.HasSuffix(file, ".mts"), strings.HasSuffix(file, ".cts"), strings.HasSuffix(file, ".jsx"),
		strings.HasSuffix(file, ".js"), strings.HasSuffix(file, ".mjs"), strings.HasSuffix(file, ".cjs"):
		return "node", nil
	}
	return "", fmt.Errorf("%s: no recorder for this language yet. The ones that have one: TypeScript/JavaScript "+
		"(.ts .tsx .mts .cts .js .jsx .mjs .cjs), Go (.go), Python (.py .pyi), Ruby (.rb .rake), PHP (.php), Java (.java), "+
		"Kotlin (.kt .kts), C# (.cs), PowerShell (.ps1 .psm1), C/C++ (.c .cc .cpp .cxx .hpp .hh), Rust (.rs) and "+
		"Swift (.swift), Lua (.lua), Bash (.sh .bash) and Elixir (.ex .exs), Scala (.scala .sc). analyze reads more than it can record, which is why the plan says which languages it found", file)
}

// javaSourceRoot answers the directory javac should look in for the unit's own package, or "" when the
// file declares no package (the default package, where the unit's directory is already the root).
func javaSourceRoot(unitPath string) string {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	declared := javaPackageFromSource(raw)
	if declared == "" {
		return ""
	}
	dir := filepath.Dir(unitPath)
	for range strings.Split(declared, ".") {
		if dir == "" || dir == "/" || dir == "." {
			return ""
		}
		dir = filepath.Dir(dir)
	}
	if dir == "" || dir == "." {
		return ""
	}
	return dir
}

// JavaSourceRoot is the source root of a Java unit, for bench to pass -sourcepath to javac the way the
// recorder does. A real project's unit imports its siblings, and javac only ever sees the one file.
func JavaSourceRoot(unitPath string) string { return javaSourceRoot(unitPath) }

// JavaPackage is the unit's package declaration, for a harness that has to import the class.
// kotlinPackage reads the package declaration from a .kt unit so the generated Recorder can import its
// top-level/extension functions.
// CXXProjectFlags finds the nearest `include` directory above a C++ source and adds it to the compiler
// command. Real projects keep headers under include/ (fmt: include/fmt/base.h) while the unit lives in
// src/ or test/. fmt is also header-only when FMT_HEADER_ONLY is defined, so the presence of its base
// header adds that define; otherwise linking the unit alone fails with undefined fmt symbols.
// CXXPrelude includes the standard headers the C++ recorder itself uses before the unit is included.
// A real unit may `#define min(x,y)` (kv's levenshtein.cpp) and including the unit first made that macro
// rewrite libc++'s own <string>/<char_traits> declarations; standard include guards make the later
// recorder-side includes harmless.
func CXXPrelude(cpp bool) string {
	if !cpp {
		return ""
	}
	return "#include <cstdio>\n#include <cstdlib>\n#include <cmath>\n#include <cstring>\n#include <string>\n#include <stdexcept>\n"
}

func CXXProjectFlags(unitPath string) []string {
	dir := filepath.Dir(unitPath)
	for i := 0; i < 6; i++ {
		for _, name := range []string{"include", "private", "inc"} {
			inc := filepath.Join(dir, name)
			st, err := os.Stat(inc)
			if err != nil || !st.IsDir() {
				continue
			}
			// `include/` may hold only subdirectories (fmt/include/fmt/*.h), so accept it as soon as
			// it exists; private/ and inc/ need a visible header to avoid pointing at random folders.
			if name != "include" {
				entries, _ := os.ReadDir(inc)
				hasHeader := false
				for _, e := range entries {
					if !e.IsDir() && strings.HasSuffix(e.Name(), ".h") {
						hasHeader = true
						break
					}
				}
				if !hasHeader {
					continue
				}
			}
			if abs, err := filepath.Abs(inc); err == nil {
				inc = abs
			}
			flags := []string{"-I" + inc}
			if _, err := os.Stat(filepath.Join(inc, "fmt", "base.h")); err == nil {
				flags = append(flags, "-DFMT_HEADER_ONLY")
			}
			return flags
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil
}

// SwiftModuleSources collects the other .swift files in the same SwiftPM module: a unit under
// Sources/<Target>/Core can call a helper under Sources/<Target>/Support (TextDiff's JaroWinkler calls
// JaroWinklerScoring). Swift compiles one module from all its files; without these, swiftc reports
// "cannot find X in scope" even though the package builds. A unit outside Sources/ has no module siblings.
func SwiftModuleSources(unitPath string) []string {
	unitDir := filepath.Dir(unitPath)
	dir := unitDir
	var sourcesDir string
	for i := 0; i < 8; i++ {
		if filepath.Base(dir) == "Sources" {
			sourcesDir = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if sourcesDir == "" {
		return nil
	}
	rel, err := filepath.Rel(sourcesDir, unitDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	moduleRoot := sourcesDir
	if len(parts) > 0 && parts[0] != "." && parts[0] != "" {
		moduleRoot = filepath.Join(sourcesDir, parts[0])
	}
	var out []string
	_ = filepath.WalkDir(moduleRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".build" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".swift") && path != unitPath {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func KotlinPackage(unitPath string) string { return kotlinPackage(unitPath) }

func kotlinPackage(unitPath string) string {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "package "), ";"))
		}
	}
	return ""
}

func JavaPackage(unitPath string) string { return javaPackage(unitPath) }

// javaPackage answers the file's `package` declaration, or "" for the default package.
func javaPackage(unitPath string) string {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	return javaPackageFromSource(raw)
}

// javaPackageFromSource reads the package declaration as Java trivia allows it: comments and
// whitespace may sit before it, inside the dotted name, and before the semicolon. The old
// line regexp accepted only `package a.b;`, so `package com. /* comment */ measured;` looked
// like the default package and the generated recorder could not import the unit.
func javaPackageFromSource(source []byte) string {
	text := string(source)
	at := skipJavaTrivia(text, 0)
	const keyword = "package"
	if !strings.HasPrefix(text[at:], keyword) {
		return ""
	}
	at += len(keyword)
	if at < len(text) {
		r, _ := utf8.DecodeRuneInString(text[at:])
		if javaIdentifierRune(r) {
			return ""
		}
	}
	var name strings.Builder
	for {
		at = skipJavaTrivia(text, at)
		start := at
		r, size := utf8.DecodeRuneInString(text[at:])
		if at >= len(text) || !javaIdentifierStart(r) {
			return ""
		}
		at += size
		for at < len(text) {
			r, size = utf8.DecodeRuneInString(text[at:])
			if !javaIdentifierRune(r) {
				break
			}
			at += size
		}
		if name.Len() > 0 {
			name.WriteByte('.')
		}
		name.WriteString(text[start:at])
		at = skipJavaTrivia(text, at)
		if at >= len(text) {
			return ""
		}
		switch text[at] {
		case '.':
			at++
		case ';':
			return name.String()
		default:
			return ""
		}
	}
}

// skipJavaTrivia skips whitespace, line comments and block comments without mistaking text inside
// either comment form for source.
func skipJavaTrivia(text string, at int) int {
	for at < len(text) {
		r, size := utf8.DecodeRuneInString(text[at:])
		if unicode.IsSpace(r) {
			at += size
			continue
		}
		if strings.HasPrefix(text[at:], "//") {
			if end := strings.IndexByte(text[at:], '\n'); end >= 0 {
				at += end + 1
			} else {
				return len(text)
			}
			continue
		}
		if strings.HasPrefix(text[at:], "/*") {
			if end := strings.Index(text[at+2:], "*/"); end >= 0 {
				at += end + 4
				continue
			}
			return len(text)
		}
		break
	}
	return at
}

func javaIdentifierStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func javaIdentifierRune(r rune) bool {
	return javaIdentifierStart(r) || unicode.IsDigit(r)
}

// onlySet turns the flag's list into the lookup the generated recorders need.
func onlySet(only []string) map[string]bool {
	if len(only) == 0 {
		return nil
	}
	out := make(map[string]bool, len(only))
	for _, name := range only {
		out[name] = true
	}
	return out
}

// csNamespace answers the file's namespace declaration (the block form real libraries use), or "".
// CsNamespace is the unit's namespace declaration, for a harness that has to import the class.
func CsNamespace(unitPath string) string { return csNamespace(unitPath) }

func csNamespace(unitPath string) string {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	decl := regexp.MustCompile(`(?m)^\s*namespace\s+([\w.]+)\s*$`).FindSubmatch(raw)
	if decl == nil {
		decl = regexp.MustCompile(`(?m)^\s*namespace\s+([\w.]+)\s*\{`).FindSubmatch(raw)
	}
	if decl == nil {
		return ""
	}
	return string(decl[1])
}

// csharpClassForUnit picks the class a C# unit's exports are called through: the first export with a
// receiver wins, otherwise the file's base name. A partial class can live in a differently named file
// (CodedOutputStream.ComputeSize.cs -> CodedOutputStream); using the file base made Recorder.cs call
// CodedOutputStream.ComputeSize.ComputeDoubleSize, which javac/dotnet reject as a missing type.
func csharpClassForUnit(files []string, exports []analyze.Export) string {
	name := ""
	if len(files) > 0 {
		name = csClassName(files[0])
	}
	for _, e := range exports {
		if e.Receiver != "" {
			return e.Receiver
		}
	}
	return name
}

// manifestMatchesUnit checks that golang-anything.json lists exactly the exports of the analyzed unit.
// A manifest edited before record could otherwise drop an export from gate's required set, and the
// manifest_sha256 written by summarise would then bless the edited file.
func manifestMatchesUnit(crateDir string, unit analyze.Unit) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var m struct {
		Unit    string   `json:"unit"`
		Crate   string   `json:"crate"`
		Files   []string `json:"files"`
		Exports []struct {
			Name         string   `json:"name"`
			Params       []string `json:"params"`
			Returns      string   `json:"returns"`
			Line         int      `json:"line"`
			Blocked      string   `json:"blocked"`
			Receiver     string   `json:"receiver"`
			Extension    bool     `json:"extension"`
			ThrowLines   []int    `json:"throw_lines"`
			ParamNames   []string `json:"param_names"`
			ReturnsError *bool    `json:"returns_error"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("golang-anything.json: %w", err)
	}
	if m.Unit == "" {
		return fmt.Errorf("golang-anything.json has no unit — re-scaffold")
	}
	if clean := filepath.ToSlash(filepath.Clean(m.Unit)); filepath.IsAbs(m.Unit) || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("golang-anything.json unit path %q is not relative — re-scaffold", m.Unit)
	}
	if m.Unit != unit.ID {
		return fmt.Errorf("golang-anything.json unit %q does not match the analyzed unit %q — re-scaffold", m.Unit, unit.ID)
	}
	if m.Crate == "" {
		return fmt.Errorf("golang-anything.json has no crate — re-scaffold")
	}
	if want, ok := CratePathFromModule(crateDir); ok && m.Crate != want {
		return fmt.Errorf("golang-anything.json crate %q does not match module path %q — re-scaffold", m.Crate, want)
	}
	haveFiles := map[string]bool{}
	for _, f := range unit.Files {
		haveFiles[f] = true
	}
	wantFiles := map[string]bool{}
	for _, f := range m.Files {
		wantFiles[f] = true
	}
	var fileExtra, fileMissing []string
	for f := range wantFiles {
		if !haveFiles[f] {
			fileExtra = append(fileExtra, f)
		}
	}
	for f := range haveFiles {
		if !wantFiles[f] {
			fileMissing = append(fileMissing, f)
		}
	}
	seenFiles := map[string]bool{}
	for f := range wantFiles {
		clean := filepath.ToSlash(filepath.Clean(f))
		if f == "" || filepath.IsAbs(f) || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("golang-anything.json files contain unsafe path %q — re-scaffold", f)
		}
		if seenFiles[f] {
			continue
		}
		seenFiles[f] = true
	}
	if len(m.Files) != len(wantFiles) {
		return fmt.Errorf("golang-anything.json files contain duplicates — re-scaffold")
	}
	if len(fileExtra) > 0 || len(fileMissing) > 0 {
		sort.Strings(fileExtra)
		sort.Strings(fileMissing)
		return fmt.Errorf("golang-anything.json files do not match the analyzed unit (manifest-only: %s; unit-only: %s) — re-scaffold",
			strings.Join(fileExtra, ", "), strings.Join(fileMissing, ", "))
	}
	if m.Unit != "" && !wantFiles[m.Unit] && !isGoUnit(unit) {
		return fmt.Errorf("golang-anything.json files do not include its unit %q — re-scaffold", m.Unit)
	}
	have := map[string]analyze.Export{}
	for _, e := range unit.Exports {
		have[e.Name] = e
	}
	want := map[string]bool{}
	for _, e := range m.Exports {
		if e.Name == "" {
			return fmt.Errorf("golang-anything.json exports contain an empty name — re-scaffold")
		}
		if e.Name != strings.TrimSpace(e.Name) {
			return fmt.Errorf("golang-anything.json export name %q has surrounding whitespace — re-scaffold", e.Name)
		}
		if want[e.Name] {
			return fmt.Errorf("golang-anything.json exports contain duplicate %q — re-scaffold", e.Name)
		}
		want[e.Name] = true
	}
	var extra, missing []string
	for n := range want {
		if _, ok := have[n]; !ok {
			extra = append(extra, n)
		}
	}
	for n := range have {
		if !want[n] {
			missing = append(missing, n)
		}
	}
	if len(extra) > 0 || len(missing) > 0 {
		sort.Strings(extra)
		sort.Strings(missing)
		return fmt.Errorf("golang-anything.json does not match the analyzed unit exports (manifest-only: %s; unit-only: %s) — re-scaffold",
			strings.Join(extra, ", "), strings.Join(missing, ", "))
	}
	for _, me := range m.Exports {
		ue := have[me.Name]
		wantTypes := make([]string, len(ue.Params))
		for i, p := range ue.Params {
			wantTypes[i] = p.Type
		}
		if strings.Join(me.Params, "\x00") != strings.Join(wantTypes, "\x00") ||
			me.Returns != ue.Returns || me.Line != ue.Line || me.Blocked != ue.Blocked || me.Receiver != ue.Receiver ||
			me.Extension != ue.Extension || fmt.Sprint(me.ThrowLines) != fmt.Sprint(ue.ThrowLines) {
			return fmt.Errorf("golang-anything.json export %q does not match the analyzed unit — re-scaffold", me.Name)
		}
		if isGoUnit(unit) {
			if me.ParamNames != nil {
				names := make([]string, len(ue.Params))
				for i, p := range ue.Params {
					names[i] = p.Name
				}
				if strings.Join(me.ParamNames, "\x00") != strings.Join(names, "\x00") {
					return fmt.Errorf("golang-anything.json export %q param_names do not match the Go source — re-scaffold", me.Name)
				}
			}
			if me.ReturnsError != nil {
				sigs, err := goSignatureForUnit(crateDir, unit)
				if err != nil {
					return fmt.Errorf("reading Go signatures for manifest check: %w", err)
				}
				sig, ok := sigs[ue.Name]
				if !ok || sig.ReturnsError != *me.ReturnsError {
					return fmt.Errorf("golang-anything.json export %q returns_error does not match the Go source — re-scaffold", me.Name)
				}
			}
		}
	}
	return nil
}

// CratePathFromModule computes the import path of crateDir from the nearest go.mod module line.
func CratePathFromModule(crateDir string) (string, bool) {
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return "", false
	}
	dir := abs
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil {
			module := ""
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "module ") {
					module = strings.TrimSpace(strings.TrimPrefix(line, "module "))
					break
				}
			}
			if module == "" {
				return "", false
			}
			rel, err := filepath.Rel(dir, abs)
			if err != nil || strings.HasPrefix(rel, "..") {
				return "", false
			}
			if rel == "." {
				return module, true
			}
			return module + "/" + filepath.ToSlash(rel), true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
