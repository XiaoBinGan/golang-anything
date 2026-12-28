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
| `analyze` | 9.75 ms | 10.15 ms | 0.96 |
| `record` | 127.87 ms | 236.97 ms | 0.54 |
| `gate` | 231.56 ms | 1150.25 ms | 0.20 |
| `diff` | 20.06 ms | 181.38 ms | 0.11 |
| `bench` | 932.91 ms | 2965.83 ms | 0.31 |
| `fuzz` | 178.79 ms | 236.14 ms | 0.76 |

Lower is better. On this run all six command medians are faster in golang-anything; `analyze` is now close (0.96) and remains under optimization. This is one small fixture, not a large-repository or per-call bridge benchmark. The full raw samples, RSS measurements, method and caveats are in the [benchmark report](https://github.com/XiaoBinGan/golang-anything/blob/main/benchmarks/final.md).

## Validation

- `make check`: 240 passed, 0 failed
- `scripts/negative.sh`: 136 controls
- Clean-clone `make gate`: passed
- CI: main success

## Boundaries

This comparison does not claim strict 100% behavioral parity between the two products. The detailed inventory is kept outside the product narrative in the [parity ledger](https://github.com/XiaoBinGan/golang-anything/blob/main/PARITY-LEDGER.md). The benchmark numbers describe one fixture and are not a claim about every language, repository or bridge call.
