# CLI performance baseline: golang-anything vs rust-anything 6.3.0

This directory holds a reproducible wall-time and peak-RSS comparison of the two CLIs on six
commands: `analyze`, `record`, `gate`, `diff`, `bench` and `fuzz`. It measures the command as a
user invokes it; it is not a benchmark of the generated ports' per-call speed. The measured
baseline is in [baseline.md](baseline.md), with raw samples, binary digests and environment details
in [baseline.json](baseline.json).

## Tools and build provenance

- **golang-anything** was built from base commit `2ce2fe6` with:

  ```sh
  export GOROOT=/opt/homebrew/Cellar/go/1.26.2/libexec
  export PATH="$GOROOT/bin:$PATH:/opt/homebrew/bin:/Users/supre/.cargo/bin"
  export GOTOOLCHAIN=local
  go build -o .work/go-bin/golang-anything .
  ```

- **rust-anything 6.3.0** is upstream commit
  `eb1940ff64a678511e25e2cc1d4f883b210fcd73` (`version = "6.3.0"` in `Cargo.toml`). In this
  environment `/tmp/ra-v6.3.0`'s worktree was missing required files (`src/lib.rs`,
  `src/bench_compare.rs`, `src/explain.rs`, `src/gate_junit.rs`, others), while its git pack still
  contained the complete v6.3.0 tree. The full tree was extracted from that pack into
  `.work/ra-upstream` and built unmodified:

  ```sh
  export PATH="$PATH:/Users/supre/.cargo/bin"
  export CARGO_HOME="$PWD/.work/cargo-home"       # isolated cache
  export CARGO_TARGET_DIR="$PWD/.work/ra-target" # isolated target directory
  export CARGO_NET_OFFLINE=true
  cargo build --release --locked --offline --manifest-path .work/ra-upstream/Cargo.toml
  ```

  The source was not edited. On another machine, fetch the same upstream commit and use the same
  `cargo build --release --locked` flags with a cache containing the locked dependencies.
  `.work/` is not committed.

The final report uses `bin/golang-anything-cgo` from `./scripts/build.sh bin`: that is the full
cgo engine, the same build a `go install` of the tool with cgo enabled produces. The
`bin/golang-anything` launcher is a tiny no-cgo dispatcher whose only job is sub-millisecond
`--help`/`--version`; `analyze` is routed to the lean `bin/golang-anything-analyze` build (same
parser and report, only the analyze command linked), while `map` and `profile` still use the cgo
engine. Measuring the engine directly keeps the six-command table focused on the tool, not on the
launcher split. In a separate alternating-pair run on the small fixture, the lean analyze build
measured a 7.39 ms median against 8.46 ms for the full cgo engine (13 pairs, host load about 14).
The user-facing `golang-anything analyze` adds the launcher's exec on top, so the six-command
table keeps the full engine's conservative number.

The report records the size and SHA-256 of both binaries, both tool versions, toolchain versions,
Node version, host, CPU count and load average. A binary rebuilt from different source or with
different features is a different baseline.

## Fixtures

See [fixtures/README.md](fixtures/README.md). The same 16-line (14 non-blank) TypeScript module and nine explicit
inputs are used. Each tool has its own committed crate and recording: the Go crate has 184 cases
and the Rust crate 181 cases. Build the Rust fixture before benchmarking; the Go gate builds its
drivers as needed:

```sh
rust-anything build benchmarks/fixtures/rust/calc-rs
```

The harness does not build ports. It runs a clean preflight of every selected command first and
aborts on a non-zero exit, so missing build artifacts cannot turn into timing noise. The fixture's
normal gate state (progress, test baseline, build cache) is established by its gate preflight and
is shared across timed `gate`/`diff`/`bench`/`fuzz` runs. `record` is different: every invocation
gets a fresh copy of that tool's fixture root with `cases.jsonl` removed, and the copy is made
before the timer starts.

## Commands compared

| command | golang-anything | rust-anything |
| --- | --- | --- |
| analyze | `analyze --json benchmarks/fixtures/ts-calc` | `analyze --json benchmarks/fixtures/ts-calc` |
| record | `record --unit src/calc.ts --inputs <copy>/inputs.jsonl <copy>/go/port-rs` | `record --count 42 --inputs <copy>/inputs.jsonl <copy>/rust/calc-rs` |
| gate | `gate benchmarks/fixtures/go/port-rs` | `gate benchmarks/fixtures/rust/calc-rs` |
| diff | `diff benchmarks/fixtures/go/port-rs` | `diff benchmarks/fixtures/rust/calc-rs` |
| bench | `bench benchmarks/fixtures/go/port-rs` | `bench benchmarks/fixtures/rust/calc-rs` |
| fuzz | `fuzz --count 64 --seed 1 benchmarks/fixtures/go/port-rs` | `fuzz --cases 64 --seed 1 benchmarks/fixtures/rust/calc-rs` |

The Go and Rust `bench` commands use their own defaults. Analyze runs on the pristine `ts-calc`
root for both tools rather than on a crate directory.

## Measurement methodology

1. Run every command once per tool in preflight, requiring exit 0 and capturing the last output
   lines as correctness evidence.
2. For each command, run the requested number of warmups for both tools (default 2), then the
   requested wall-time repeats (default 7) and separate peak-RSS probes (default 3).
3. Wall time is `time.perf_counter_ns()` around a direct subprocess with stdout and stderr sent to
   `/dev/null`. The order of the two tools alternates each run.
4. Peak RSS comes from a separate `/usr/bin/time -l` probe on macOS or `/usr/bin/time -v` on Linux
   (bytes or KiB parsed, then converted to MiB). The wrapper is not in any wall-time sample. It is
   the peak reported for that tool process/invocation, not a sum of concurrent subprocesses.
5. A non-zero exit, missing output or timeout aborts the whole run. Raw samples are retained in
   JSON; the report shows median and min–max. The Go/Rust wall ratio is descriptive; no significance
   test is implied.

Limitations and exact gaps are repeated in every generated report: each tool runs its own crate,
bridge, recording and gate checks; case totals and per-function distributions differ (184 vs 181);
recorders use different default generators; gate held-out checks use different defaults and seeds;
fuzz generates different numbers of fresh calls; and one small pure-function fixture on one host
does not represent large repositories, language breadth, port quality or bridge call latency.

## Reproduce the baseline

```sh
export GOROOT=/opt/homebrew/Cellar/go/1.26.2/libexec
export PATH="$GOROOT/bin:$PATH:/opt/homebrew/bin:/Users/supre/.cargo/bin"
export GOTOOLCHAIN=local
export CARGO_HOME="$PWD/.work/cargo-home"
export CARGO_TARGET_DIR="$PWD/.work/ra-fixture-target"
export CARGO_NET_OFFLINE=true

python3 benchmarks/bench.py \
  --go "$PWD/.work/go-bin/golang-anything" \
  --rust "$PWD/.work/ra-target/release/rust-anything" \
  --warmups 2 --repeats 7 --rss-runs 3 \
  --out benchmarks/baseline.json --report benchmarks/baseline.md
```

Use `--commands diff,fuzz` for a subset, or smaller `--warmups/--repeats/--rss-runs` for a smoke
run. A quick smoke run is not the committed baseline. Re-running overwrites the selected JSON and
Markdown; keep a distinct `--label` and file names for a new comparison. Do not edit measured
numbers by hand.

## Analyze A/B regression check

`benchmarks/analyze_ab.py` is the repeatable regression gate for `analyze`; it does not
replace the six-command table. It runs two executable images on two workloads,
`benchmarks/fixtures/ts-calc` and the repository root, with `analyze --json <root>`.
Baseline/candidate order alternates on every pair, so a load spike hits both sides. The JSON
report contains every wall sample (ms), median/min/max/mean/stdev, load average before and
after each workload, the current git SHA and dirty flag, and the path, size and SHA-256 of
each measured binary. It also records whether the two binaries produced the same analyze
JSON; that is reported, not used as a timing gate.

Keep the known-good binary from an earlier build outside `bin/` or with a distinct name,
then compare the current lean analyze build directly:

```sh
./scripts/build.sh bin
python3 benchmarks/analyze_ab.py \
  --baseline /tmp/golang-anything-analyze-before \
  --candidate bin/golang-anything-analyze \
  --pairs 9 --warmups 2 \
  --out /tmp/analyze-ab.json
```

The same run through Make, with the report path and extra flags in `ANALYZE_ARGS`:

```sh
make perf-analyze \
  ANALYZE_BASELINE=/tmp/golang-anything-analyze-before \
  ANALYZE_CANDIDATE=bin/golang-anything-analyze \
  ANALYZE_ARGS="--pairs 9 --out /tmp/analyze-ab.json"
```

`perf-analyze` is opt-in and is not a prerequisite of `make gate`: it needs a known-good
binary from before the change, and its conservative statistics are meant to avoid failing on
a busy machine.

A quick smoke/dry run can compare the same binary against itself on the small fixture; it
checks the harness and reports zero-delta noise without producing a result file:

```sh
python3 benchmarks/analyze_ab.py \
  --baseline bin/golang-anything-analyze \
  --candidate bin/golang-anything-analyze \
  --workloads fixture --pairs 3 --warmups 1 --min-pairs 3
```

### Which binary to measure

`./scripts/build.sh bin` produces four different images, and they are not interchangeable:

- `bin/golang-anything-analyze`: the cgo analyze-only build (`./cmd/analyze`). It links the
  same parser and report but not the other command packages. Measure this directly for
  analyze performance regressions.
- `bin/golang-anything-engine`: the full no-cgo engine. It is the normal engine behind the
  front binary but pays initialization for every command package.
- `bin/golang-anything-cgo`: the full cgo engine (`__parse`, `map`, `profile`, and the parser
  helper for the no-cgo build). It is not the lean analyze image.
- `bin/golang-anything`: the no-cgo front. It answers `--help`/`--version` itself and
  `exec`s a sibling for real commands; `analyze` prefers `golang-anything-analyze`. Measuring
  it includes that extra exec, and hashing it alone does not identify its sibling binaries.
  For a user-visible front-door check, treat the sibling bundle as the candidate under test.

`analyze_ab.py` hashes the exact executable paths passed to it. Do not compare a lean build
against a full engine and read the difference as a regression; that measures the binary
layout. Do not rebuild only one side between A and B.

### Regression decision

A workload fails only when all of these hold:

- at least `--min-pairs` pairs (default 7) and at least that many non-tied pairs exist;
- the candidate's median delta is at least both `--regression-pct` (default 20%) and
  `--min-regression-ms` (default 1.0 ms); and
- the one-sided exact sign test on the paired deltas has `p <= --alpha` (default 0.05).

The defaults are deliberately conservative: a small, noisy or under-sampled difference
reports `pass` or `insufficient` and exits 0. A clear regression exits 1; command failures,
timeouts, missing binaries and non-JSON analyze output are harness errors and exit 2. Load
is reported for diagnosis but is not a fixed pass/fail threshold. Use `--json` for the whole
report on stdout and `--out FILE` to retain it. `--label` is stored for provenance.

## Cold and warm `nodeflags` cache

`record` and `bench` call `nodeflags.ArgsCached(<crate>/work)`. On a **cold** cache (no
`work/nodeflags.json`, a malformed file, or a node executable whose path, size or mtime
changed) the tool runs `node --help` to choose between `--experimental-transform-types` and
`--experimental-strip-types`, then writes `work/nodeflags.json`. On a **warm** cache it reads
that entry and skips the extra node process. The cache is keyed to the node executable, not
the crate or the tool build.

This affects the two harnesses differently:

- `benchmarks/bench.py` gives every timed `record` invocation a fresh fixture copy with
  `work/` and `cases.jsonl` excluded. Every measured `record` run is therefore cold and
  includes one `node --help`. Its `bench` and `fuzz` runs use the persistent fixture crate;
  their preflight invocation establishes `work/nodeflags.json`, so the timed invocations are
  warm. Do not compare the `record` row with the `bench` row as if both had the same cache
  state.
- `scripts/perf.sh` runs `record` repeatedly on the existing crate, keeping its `work/`
  directory. The first repeat after a node change can pay the cold probe; later repeats are
  warm, so a three-run median normally reflects the warm path. A fresh crate or deleting
  `<crate>/work/nodeflags.json` forces the cold path again.

For a controlled comparison, keep the cache state identical on both sides: either retain
`work/` after a warmup, or remove `work/nodeflags.json` before each measured invocation.
`analyze` never uses this cache, so the analyze A/B check above is unaffected.

## Checks

```sh
bash benchmarks/check.sh
```

Runs `bash -n` over the benchmark shell scripts, Python byte-compilation and the standard-library
unit tests for the harness helpers, and `gofmt -l` over the human-maintained Go fixture sources.
The two generated Go driver files in `cmd/` are excluded from `gofmt` because `gate` byte-compares
them with their templates; formatting them makes the fixture stale.

## Final optimized comparison

The post-optimization Go/Rust run is in [final.md](final.md) and [final.json](final.json). It uses the same harness and fixture contract as the baseline and includes the measured caveats; the baseline above remains as the initial reference point.

## Large-repository analyze

A separate alternating-pair run on this repository root (`analyze --json .`, not the small-fixture
crate copies) on 2026-12-30 (UTC), at host load 10.0–14.1, measured:

- golang-anything lean `bin/golang-anything-analyze`: median 62.1 ms (min 49.0 ms, 13 runs);
- rust-anything 6.3.0: median 1175.4 ms (min 1032.0 ms, 13 runs).

That is 18.9x faster on this workload. The two binaries produced different analyze JSON (different
report formats), so that output comparison is not a correctness check.

In another 13-pair run on the same host (load about 14), the full cgo engine and the lean analyze
build measured 8.46 ms vs 7.39 ms on the small fixture and 57.10 ms vs 55.70 ms on this repository
root. These are separate runs from the table and the lean-vs-Rust run above; their medians move with
load and must not be subtracted across runs.

The analyze CLI sets GOGC to 200 when the caller leaves `GOGC` unset, and respects an explicit
setting (the previous 400 value was replaced after the overlap/read-once work increased peak live
data). A fresh alternating check on this repository with the lean binary, 13 runs per setting,
measured GOGC=100 at 51.2 ms, unset (the new default 200) at 48.9 ms, explicit GOGC=200 at 47.7 ms
and GOGC=400 at 47.2 ms. The 200-vs-400 difference is within run-to-run noise here; do not read the
GOGC change as a separately proven 31% gain.

This is a second workload, not part of the six-command table; it shows where the Go analyzer's
language breadth and parallel parse pay off. As with the fixture table, compare analyze binaries
like-for-like: the lean image, full engine and dispatcher are different measurement targets.
