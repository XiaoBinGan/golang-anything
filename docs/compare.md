# golang-anything vs rust-anything 6.3.0

This is the dedicated comparison page. golang-anything is an independent Go conversion toolkit; the rest of the product documentation focuses on its own workflow and target.

## Scope

| | golang-anything | rust-anything 6.3.0 |
| --- | --- | --- |
| Target language | **Go** | **Rust** |
| Top-level command surface | **48** entries: 37 shared names, one `docs` entry merging `brief`/`explain`, and 10 Go-specific entries | **40** entries, including generated `help` |
| Go-specific entries | `check`, `fast`, `promote`, `scaffold`, `shadow-report`, `synth`, `wasm`, `front-door`, `projects`, `equiv` | — |
| Language parsing | 17 languages wired in parse; end-to-end depth depends on the language and is listed in the README | See rust-anything's own documentation |
| Go bridge shapes | stdio, `c-shared`, and wasm | See rust-anything's own documentation |
| Verification loop | `record`, `check`, `gate`, held-out inputs, `shadow` / `shadow-report`, `enable` / `disable` | See rust-anything's own documentation |

The table below is the measured CLI comparison from the repository's reproducible benchmark. It uses one shared 16-line TypeScript source file; each tool runs in its own crate and recording format.

## Measured CLI performance

| Command | golang-anything median | rust-anything 6.3.0 median | Go / Rust |
| --- | ---: | ---: | ---: |
| `analyze` | 11.28 ms | 12.78 ms | 0.88 |
| `record` | 204.85 ms | 364.83 ms | 0.56 |
| `gate` | 358.64 ms | 1626.28 ms | 0.22 |
| `diff` | 38.95 ms | 297.53 ms | 0.13 |
| `bench` | 974.48 ms | 3162.04 ms | 0.31 |
| `fuzz` | 188.60 ms | 294.00 ms | 0.64 |

Lower is better. All six command medians are faster in golang-anything on this fixture; `analyze` leads at 0.88x (11.28 ms vs 12.78 ms). On this repository itself, a separate alternating-pair run of the lean `analyze --json .` build measured 62.1 ms for golang-anything vs 1175.4 ms for rust-anything 6.3.0 (18.9x faster; 13 pairs per side). The six-command table is the full cgo engine on one small fixture; the repository-root row is a separate workload and binary, not a per-call bridge benchmark, and host load was high for both. The full raw samples, RSS measurements, method and caveats are in the [benchmark report](https://github.com/XiaoBinGan/golang-anything/blob/main/benchmarks/final.md).

## Validation

- `make check`: 240 passed, 0 failed
- `scripts/negative.sh`: 136 controls
- Clean-clone `make gate`: passed
- CI: main success

## Boundaries

This comparison does not claim strict 100% behavioral parity between the two products. The detailed inventory is kept outside the product narrative in the [parity ledger](https://github.com/XiaoBinGan/golang-anything/blob/main/PARITY-LEDGER.md). The benchmark numbers describe one fixture and are not a claim about every language, repository or bridge call.
