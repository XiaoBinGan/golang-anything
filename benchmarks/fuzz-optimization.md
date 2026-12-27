# Fuzz wall-time optimization: Go driver cache, node flag cache, watchdog poll

The committed baseline in [baseline.md](baseline.md) measured the Go `fuzz` command at a 438.95 ms
median against Rust at 410.50 ms (Go/Rust 1.07), the only measured command where Go was slower.
This note records the profile, the safe changes, and before/after measurements on the same host and
fixture. Raw measurements are in [fuzz-ab.json](fuzz-ab.json),
[fuzz-before-official.json](fuzz-before-official.json), and
[fuzz-after-official.json](fuzz-after-official.json).

## Profile

A temporary, non-committed timing hook around `runRound` on the Go benchmark fixture
(`fuzz --count 64 --seed 1 benchmarks/fixtures/go/port-rs`) showed the warm path before the change:

| phase | before (warm, ms) | after (warm, ms) |
| --- | ---: | ---: |
| generate + write calls | ~0.4 | ~0.4 |
| runner setup before the first Node run | ~25 | ~1.2 |
| original observation 1 (Node) | ~53–57 | ~54–58 |
| original observation 2 (Node) | ~52–57 | ~52–58 |
| `RunDriver` (compile/cache lookup + port driver) | ~33 | ~13–14 |
| total `runRound` | ~165–169 | ~122–142 |

The two Node observations are required for determinism and were left alone. The costs were:

- `go run ./cmd/godriver` paid the Go tool front end on every comparison instead of running an
  already-built driver.
- `nodeflags.Args()` ran `node --help` once per CLI invocation to choose the TypeScript flag.
- `RunOutputWatched` polled the progress file with a fixed 20 ms sleep, so a driver that finished
  in a few milliseconds still waited out a poll.

## Changes

1. **Content-verified generated-driver cache** (`internal/diff/driver_cache.go`). The driver build
   key hashes the crate's Go/C build sources, module files, toolchain identity and relevant build
   environment, excluding `work/`, recording files and generated artifacts. A cache hit requires
   both the current key and a matching SHA-256 of the cached binary. A source change, missing
   manifest, replaced binary or stale legacy `work/godriver` causes a rebuild into the cache; the
   legacy binary is never executed on trust. `go run` is replaced by the cached executable.
2. **Validated Node TypeScript-flag cache** (`internal/nodeflags`). `fuzz` calls
   `ArgsCached(work)`, which remembers the result of `node --help` in `work/nodeflags.json`. The
   entry includes the node path, size and modification time and is re-probed when any of them
   changes or the cache is malformed. A missing/unwritable cache falls back to the live probe.
3. **Adaptive watchdog polling** (`internal/process/extras.go`). Progress polling starts at 1 ms
   and backs off to 20 ms instead of always sleeping 20 ms. Case timeouts and stuck detection keep
   their existing semantics.

Tests cover cache key invalidation, cache checksum validation, rebuild after source change,
non-execution of a legacy prebuilt driver, and node flag re-probe on binary change. The full Go
suite and `gofmt` checks pass.

## Measurements

Host: `macOS-27.2.1-arm64-arm-64bit-Mach-O`, 12 logical CPUs, Node v22.22.3, Go 1.26.2,
rust-anything 6.3.0. Go binaries were built with the pinned `GOROOT`/`GOTOOLCHAIN=local`; the Rust
binary is the unmodified benchmark baseline binary (SHA-256
`27cf34d5703c60af70601023af6f17230a7a7344e0469b7a1bc5cfd929036e0c`).

### Controlled before/after (same Go fixture, alternating order)

`benchmarks/fuzz-ab.py` ran the base-commit Go binary (SHA-256
`56b48c71716b87e2bef95e05d42d10a099473927ebe0fa4c1ae60d30d132df6b`) and the optimized Go binary
(SHA-256 `7be01ef3912cd3c81463fcd44786826c77a4cb7b035c00e5f9571301b9d7707e`) alternately on the
identical command, with 3 warmups and 31 measured runs each (raw samples in `fuzz-ab.json`):

| binary | median (ms) | min (ms) | max (ms) | mean (ms) | stdev (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| before (base `2ce2fe6`) | 199.26 | 187.96 | 293.38 | 217.50 | 31.72 |
| after | 139.87 | 131.38 | 194.65 | 156.61 | 25.37 |

After/before median ratio: **0.702**, a **29.81%** median reduction. Both binaries passed preflight
with the same `192/192 fresh calls match (seed 1).` output.

### Official head-to-head harness, fuzz only

`python3 benchmarks/bench.py --commands fuzz --warmups 3 --repeats 21 --rss-runs 3`:

| run | Go median (ms) | Go min–max | Rust median (ms) | Rust min–max | Go/Rust |
| --- | ---: | ---: | ---: | ---: | ---: |
| base Go vs Rust | 236.64 | 189.89–298.13 | 248.59 | 231.75–287.76 | 0.95 |
| optimized Go vs Rust | 186.10 | 132.98–471.16 | 295.39 | 230.70–902.60 | 0.63 |

RSS medians (MiB): base Go 79.05 / Rust 81.05; optimized Go 79.08 / Rust 81.22. Rust wall time was
noisy on this host, so the alternating before/after table above is the controlled evidence for the
Go improvement; the head-to-head run shows optimized Go at or below Rust's warm fuzz time here.
Both preflight outputs remained `192/192 fresh calls match (seed 1).` for Go and
`137/137 fresh cases match (1 round).` for Rust.

## Gaps and caveats

- The original baseline (Go 438.95 ms vs Rust 410.50 ms, ratio 1.07) was measured on a different
  host/load moment. This measurement is on the current host with its own baseline re-measured.
- Go and Rust generate different numbers of fresh calls (192 vs 137); the comparison is of CLI
  commands on their own fixtures, not of identical internal work.
- The A/B run measures Go before vs Go after on one fixture and is descriptive; it includes no
  statistical significance claim.
- Preflight and warmups populate the driver cache and node flag cache, matching the benchmark's
  existing warm-cache treatment. A cold first run pays one driver build and one `node --help`;
  later runs reuse the verified caches.
- Cache files live under the crate's generated `work/` directory. Removing `work/` simply causes
  the next run to rebuild them; it never makes a stale binary runnable.
