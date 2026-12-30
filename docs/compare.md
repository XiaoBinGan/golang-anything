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
| `analyze` | 21.48 ms | 21.62 ms | 0.99 |
| `record` | 176.92 ms | 289.62 ms | 0.61 |
| `gate` | 284.66 ms | 1302.84 ms | 0.22 |
| `diff` | 19.45 ms | 234.13 ms | 0.08 |
| `bench` | 933.01 ms | 2981.24 ms | 0.31 |
| `fuzz` | 131.43 ms | 234.70 ms | 0.56 |

Lower is better. All six command medians are faster in golang-anything on this fixture; `analyze` leads at 0.99x. On this repository itself, the lean `analyze --json .` build measured 60.9 ms for golang-anything vs 1145.2 ms for rust-anything 6.3.0 (18.8x faster). The six-command table is one small fixture; the repository-root row is a separate workload, not a per-call bridge benchmark. The full raw samples, RSS measurements, method and caveats are in the [benchmark report](https://github.com/XiaoBinGan/golang-anything/blob/main/benchmarks/final.md).

## Validation

- `make check`: 240 passed, 0 failed
- `scripts/negative.sh`: 136 controls
- Clean-clone `make gate`: passed
- CI: main success

## Boundaries

This comparison does not claim strict 100% behavioral parity between the two products. The detailed inventory is kept outside the product narrative in the [parity ledger](https://github.com/XiaoBinGan/golang-anything/blob/main/PARITY-LEDGER.md). The benchmark numbers describe one fixture and are not a claim about every language, repository or bridge call.
