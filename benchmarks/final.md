# golang-anything vs rust-anything 6.3.0 — CLI baseline

Measured: 2026-12-27T11:38:30+00:00 → 2026-12-27T11:40:03+00:00 UTC.
Host: macOS-27.2.1-arm64-arm-64bit-Mach-O; 12 logical CPUs; load at start 2.31, 2.73, 2.88.
Toolchains: golang-anything v0.1.1-0.20261227113008-c98413876aa7+dirty (go1.26.2); rust-anything 6.3.0; rustc 1.100.0 (0ef1bc386 2026-11-09); Node v22.22.3.

## Method

Both commands run on this host against one shared TypeScript fixture copied into each tool's own crate and recording format. Every timed invocation must exit 0.

- Wall time: direct subprocess, `time.perf_counter_ns()`, stdout/stderr discarded; 2 warmups then 7 measured runs per tool and command.
- Peak RSS: separate `/usr/bin/time -l` probes, 3 per tool and command; bytes converted to MiB.
- Order alternates between tools from run to run. `record` runs in a fresh copy with `cases.jsonl` deleted; no build or fixture copy is inside its timer.
- `analyze` runs on the same pristine source root for both tools with `--json`.
- All 12 preflight invocations exited 0 before timing. See the JSON for validation tails.

## Results

| command | Go wall median (ms) | Go wall min–max | Rust wall median (ms) | Rust wall min–max | Go/Rust wall | Go peak RSS (MiB) | Rust peak RSS (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| analyze | 19.31 | 18.26–19.99 | 9.90 | 9.62–10.62 | 1.95 | 15.9 | 12.9 |
| record | 127.52 | 123.15–131.38 | 233.31 | 226.35–238.01 | 0.55 | 81.5 | 81.2 |
| gate | 233.18 | 223.61–284.92 | 1243.63 | 1088.64–1282.25 | 0.19 | 79.4 | 81.4 |
| diff | 19.38 | 17.80–20.09 | 180.32 | 173.86–186.04 | 0.11 | 19.4 | 53.8 |
| bench | 925.76 | 922.30–940.72 | 2958.71 | 2912.55–2970.39 | 0.31 | 85.9 | 92.0 |
| fuzz | 176.15 | 126.84–183.67 | 235.16 | 230.94–237.81 | 0.75 | 79.0 | 81.1 |

Go/Rust wall ratio is `median(golang-anything) / median(rust-anything)`. A value above 1 means golang-anything took longer on this run; no significance test is implied.

## Workloads and correctness

Source: `src/calc.ts`, SHA-256 `b53a560f5ea4e40477e68be9dca8e87722bdf3cce1c662189e236b0ff8c5e62c`; explicit inputs SHA-256 `dd0eb5d1ee40d15689b0382ccde299a785eb1580f86f5fccf12b01f9b0b7133f`.

- Go recording: 184 cases `{'add': 52, 'ratio': 51, 'spaces': 81}` (default generated cases plus inputs).
- Rust recording: 181 cases `{'add': 63, 'ratio': 62, 'spaces': 56}` (`record --count 42` plus inputs).
- Fuzz: count 64, seed 1 for both tools (Go `--count`, Rust `--cases`).
- All 6 commands for both tools passed preflight with exit 0. Gate evidence is generated independently by each tool with its own default held-out checks.

Preflight evidence (last line printed by each tool):

| command | golang-anything | rust-anything |
| --- | --- | --- |
| diff | 184/184 recorded cases match. | 181/181 cases match |
| gate | Gate passed. | Gate passed. |
| fuzz | 192/192 fresh calls match (seed 1). | 137/137 fresh cases match (1 round) |

## Exact gaps in this comparison

- Each tool uses its own crate, bridge and recording format. The Go recording has 184 cases and the Rust recording 181, with different per-function distributions; `diff`, `gate` and `bench` therefore process slightly different case sets.
- `record` uses the same source and explicit inputs, but Go's default generator has no count flag and Rust uses `--count 42`, chosen to bring the total close to Go's. It measured each tool's recorder plus the original Node runtime, not a matched number of internal operations.
- Gate's default held-out generation, seeds, build caches and check implementations differ. Both gates are valid for their own toolchain, but a gate row is not a comparison of identical work.
- Fuzz generated a different number of fresh calls per tool (shown in the preflight table above).
- RSS is the peak reported for each tool invocation; it is not a sum over concurrent subprocesses. Wall time includes process startup, Node and any toolchain subprocesses, but not the harness's file copy.
- One small pure-function fixture on one host. These numbers do not estimate large-repository scanning, language breadth, port quality or per-call bridge speed.
