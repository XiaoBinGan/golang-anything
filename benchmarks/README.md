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
launcher split. The lean analyze build starts about 1.5–2 ms faster than the full engine; for the
user-facing `golang-anything analyze` the launcher's extra exec costs more than that, so the full
engine remains the conservative number reported here.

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

The same two binaries were also timed on this repository root (`analyze --json .`, without the
small-fixture crate copies): golang-anything's lean `bin/golang-anything-analyze` median 60.9 ms
(56.8–76.8 ms, 13 alternating runs) versus rust-anything 6.3.0 median 1145.2 ms (1023.8–1145.2 ms).
That run was on 2026-12-30 at host load roughly 8. With GOGC forced to the default 100, the same
lean binary measured 88.8 ms, so the analyze command's GOGC=400 tuning accounts for about a 31%
wall-time reduction on this workload. This is a second workload, not part of the six-command
table; it shows where the Go analyzer's language breadth and parallel parse pay off.

The lean analyze build also starts faster than the full engine on the small fixture: in a paired
run it measured 7.32 ms versus 8.53 ms for the full engine and 8.59 ms for rust-anything. The
`golang-anything` dispatcher adds one exec to reach it (`9.16 ms` in that run), so the published
six-command table keeps the full engine's conservative number.
