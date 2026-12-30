# Parity ledger — upstream rust-anything v6.3.0 → golang-anything

This is the source/test ledger for the v6.3.0 parity pass. It maps upstream `src/**` and
`tests/**` to the Go tree, records what has been verified, and names what is still missing.
The command-level view stays in [`PARITY.md`](PARITY.md); the earlier acceptance notes stay in
[`PARITY-AUDIT.md`](PARITY-AUDIT.md).

Reference checkout: `/private/tmp/ra-upstream` (`Cargo.toml` version `6.3.0`, commit `eb1940f`).
Go base: `2ce2fe6`; this ledger records that sandbox/record-cwd pass and the closure series
through `6f71a9a`.

## Verification run

Environment:

```sh
export GOROOT=/opt/homebrew/Cellar/go/1.26.2/libexec
export PATH="$GOROOT/bin:$PATH:/opt/homebrew/bin"
export GOTOOLCHAIN=local
export CGO_ENABLED=1
```

| Command | Result |
| --- | --- |
| `go test ./...` | exit 0; every package with tests `ok` |
| `go test . ./internal/process ./internal/record ./internal/fuzz ./internal/mcp` | exit 0 for the sandbox, record-cwd, and option-forwarding tests |
| `gofmt -l` on the changed Go files | no output |

`CGO_ENABLED=1` is required for the tree-sitter-backed tests, as the Makefile's `test` target
sets; parser-dependent tests do not pass with the helper-only build (see `PARITY-AUDIT.md`).

## Closure pass (through `9e83e67`)

Commits in this series close or narrow the gaps below; every item names the tests that own the evidence.

- **Record timeout retry and drops** (`ff30a77`, `a80314e`, `47bf18d`, `f931939`, `9e83e67`, `1efc40e`):
  `runRecordToStagedRetry` (`internal/record/run.go`) watches the per-case progress protocol, keeps
  complete lines before a stuck input, omits that input, and starts a fresh recorder that replays earlier
  cases. Wired for Go, JS/TS, Python, Ruby, PHP, PowerShell, JVM recorders (Java, Kotlin, C#), Rust
  (standalone and cargo), C, C++ and Swift. Timed-out indices are written to `work/timed-out.json` and
  accounted through `--allow-dropped N` plus recorded-from counts; without the allowance the previous
  recording stays. Tests: `internal/record/record_retry_test.go`, `record_retry_jvm_test.go`,
  `swift_retry_test.go`, `internal/record/write_test.go`, root `record_allow_dropped_cli_test.go`.
  **Residual:** Scala, Elixir, Bash and Lua still use the whole-run timeout only (`retryOutArg` is unset
  in those branches).
- **Sandbox breadth** (`ff2f1b0`, `6cf1c18`): `app record --sandbox` wraps CLI and HTTP originals
  (`internal/app/sandbox.go`); `explore --sandbox` applies to the live Node runner; `record` and `fuzz`
  `--sandbox` were already wired. Tests: `internal/app/sandbox_test.go`, `record_sandbox_cli_test.go`,
  `internal/explore/live_test.go` (`TestLiveSandboxRunsTheOriginal`).
- **Python manifest entry points** (`b9732f0`): `internal/obligations/python_manifest.go` reads setup.py
  `scripts`/`entry_points`, setup.cfg `[options]` scripts/entry_points, pyproject
  `[tool.setuptools] script-files` and `[project.entry-points.*]`, poetry/gui scripts and extensionless
  Python-shebang scripts; unsupported or out-of-repo targets become sites. Tests:
  `internal/obligations/python_manifest_test.go` (13 cases). The former gap row is closed.
- **Fallbacks door** (`385cb79`): `internal/frontdoor/fallbacks_door_test.go` generates the HTTP front
  door and checks that the journal is classified by the fallbacks report, bad destinations and an
  at-bound journal do not change answers, and an unread pipe does not block the door. The former partial
  row is closed.
- **Library front door** (`382cb35`): the library unit gate honors listed known failures and rejects a
  listed failure that now passes; `wire` refuses unsupported shadow languages with the upstream shape
  before writing; `lift` points at `wire` when no unit is wired; `drift` and `serve` refuse library front
  doors with the upstream pointers. Tests: `internal/frontdoor/library_final_gaps_test.go`,
  `library_lift_test.go`, `drift_test.go`, root `library_flow_cli_test.go`. This narrows `library.rs`;
  the row stays partial because the whole library front-door surface is not claimed complete.
- **Recording races** (`d6f2651`): whole-file publish for recordings and saved provenance, fingerprint
  captured before the original can edit itself, settings put-back on failure, lock waits for
  record/gate/fuzz, and interrupted fuzz recovery. Tests: `internal/record/write_test.go`,
  `recording_source_test.go`, `internal/recording/{save,settings}_test.go`,
  `internal/restore/restore_test.go`, `internal/fuzz/restore_test.go`, root
  `recording_recovery_cli_test.go`.
- **Gate held-out and JUnit** (`3b89aef`, `3044d8d`): held-out reports draw wall time and ill-typed
  left-outs, passes/failures/replay, preserves recording and scratch, and aggregates preflight failures;
  JUnit reports all applicable checks in the expected XML. Tests: `gate_heldout_test.go`,
  `internal/fuzz/heldout_test.go`, `gate_junit_test.go`, `internal/junit/junit_test.go`,
  `gate_outcome_cli_test.go`.
- **MCP schemas and forwarding** (`7098368`): upstream input schema properties are advertised and
  record/fuzz/explore options (including sandbox, node flags and resolve-from) are forwarded. Tests:
  `internal/mcp/upstream_gaps_test.go`, `mcp_commands_test.go`, `explore_live_cli_test.go`.
- **Android host test** (`2bc0505`): `internal/record/android_host_test.go` runs the Android recorder and
  Kotlin fixture end-to-end on a host JVM with fake adb/d8, checking the generated recorder, compiler
  arguments and accounting.
- **Profile parity** (`614514e`, `ece574b`): `--hotpath` replays or reads a report; general profile JSON
  fields, batch loop-parameter detection and advice ordering follow upstream; pprof import is covered.
  Tests: `internal/profile/{profile_parity,hotpath_parity,advice}_test.go`, root
  `profile_general_parity_cli_test.go`, `profile_hotpath*_cli_test.go`. The row stays partial for the
  wider profiler surface.
- **Explore live classes** (`6cf1c18`): live TS/JS class state exploration runs the original, honors
  `--states`, `--depth`, `--class`, `--dot`, `--resolve-from`, `--node-arg`, `--sandbox` and upstream
  validation. Tests: `internal/explore/live_test.go`, root `explore_live_cli_test.go`. **Residual:**
  Python has no live class-exploration runner here; non-TS/Python languages are refused and
  manifest-backed exploration falls back to recorded graphs.
- **Enable partial/force** (`4e4a606`): `--partial` selects matching exports, `--force` overrides the
  unverified-recording guard, and conflicts leave the source untouched. Tests: `enable_partial_test.go`,
  `internal/switched/select_test.go`.
- **Diff prebuild** (`3b47dcf`): rejects a port that exits before a fresh driver result (no stale
  answers), replays a private cases snapshot and rejects recording edits and self-approved known diffs,
  and reports missing recordings or build failures with upstream diagnostics. Tests:
  `diff_preflight_parity_test.go`, `internal/diff/prebuild_parity_test.go`.
- **Fuzz parity** (`e2d478e`): command-line generator splitting and shell-operator rejection,
  `--time`/`--cases` validation, journal replay and origin metadata, fresh/perturbed held-out cases and
  non-deterministic original handling. Tests: `fuzz_parity_cli_test.go`,
  `internal/fuzz/{fuzz,command,generator,journal,heldout}_test.go`.
- **PowerShell, Swift, Java parity** (`59b8b84`, `f931939`, `9e83e67`): PowerShell records `.psm1`,
  ordered dictionaries/PSCustomObjects, typed numbers and JSON objects, binds parameters by name, reports
  .NET exception types, enables/disables before `Export-ModuleMember` and refuses bridge batches; Swift
  blocks async/throwing exports, records unsigned inputs above i64 max and retries timeouts; Java handles
  package-declaration comments, nested classes and lone surrogates in replay, and interface/enum/nested
  exports. Tests: `internal/record/powershell_parity_test.go`, `swift_*_test.go`, `java_*_test.go`,
  `internal/ts/{powershell,swift,java_exports}_test.go`. **Swift residual:** trap cases are not recorded,
  arrays/optionals/JSON returns remain blocked, defaulted signatures are not enabled, and there is no
  Swift-to-Go bridge/shadow module.
- **Go package-wide types** (`4e26f55`): analyze/record/scaffold resolve defined scalars and bounded
  structs across package files; a sibling codec blocks a type for the package; cgo, internal packages,
  v2/gopkg.in modules and space-containing paths have tests. Tests:
  `internal/record/go_package_types_test.go`, `go_record_cgo_test.go`, `internal/analyze/go_test.go`,
  `internal/ts/go_package_test.go`, `internal/gotypes/structs_test.go`. **Residual:** Go remains P1
  analyze/record; full record → gate → check closure, takeover and upstream `go_shadow.rs` are not
  ported.
- **CLI flag text** (`14c09bb`): help lists the upstream flag spellings and `enable --only` is repeatable;
  this batch claims help/repeatability parity only, not the semantics of every flag. Tests:
  `cli_flags_parity_test.go`.
- **Performance startup/cache** (`b35898a`, `34f7893`, `480ad27`, `720c3aa`): lazy command/catalog tables
  and stdlib decoders cut engine startup; large-repo analyze avoids redundant work; record/bench reuse
  the cached node flag probe instead of running `node --help` each time; a repeatable analyze A/B
  regression harness exists (`benchmarks/analyze_ab.py`, tests in `benchmarks/tests/`). No new 6.3.0
  head-to-head number is asserted here; `benchmarks/baseline.md` remains the measured baseline from
  `2ce2fe6`.
- **CLI JSON output** (`d5c14f7`): `--version --json` uses the schema registry including
  analyze's schema; arity, unknown-flag, missing-folder and empty-input failures use the upstream
  `usage`/`not_found` envelopes, including wrapped `os.ErrNotExist`; compact error envelopes keep
  streams separate and broken pipes are reported. Tests: `json_output_parity_test.go`,
  `cli_parity_test.go`, `internal/state`, `internal/delivery`.
- **Packaging metadata** (`ea822e3`): library/CLI/service artifact metadata, explicit version and
  npm-name validation, shape-specific flags, output-folder and stamp ownership checks, dry-run file
  list matching the write set and JSON dry-run output. Tests: `internal/pkg/parity_test.go`,
  `package_cli_test.go`. The upstream napi tarball install/fallback, Python maturin and wasm package
  cases remain without Go counterparts, so `package.rs` stays partial.
- **App capture, freshness and recording edge cases** (`dadefb2`, `5499d2f`, `a4a08f6`): capture
  relays the raw response, keeps targets and ordered headers, applies skip rules and redacts
  volatile response headers; replay matches media types and `OPTIONS *`; fresh replay requires the
  snapshot and rerecord drops stale cases while keeping manual ones; publish failures preserve the
  previous recording; error-text formatting, duplicate JSON keys, duplicate inputs, secrets,
  refused/allowed timeout drops and JSON warnings are covered. Tests:
  `internal/app/{capture,parity_fresh,app_parity_gaps,http_replay}_test.go`,
  `app_fresh_cli_test.go`, `app_parity_cli_test.go`.
- **Effects** (`6f71a9a`): a second mail fails replay even when output matches, HTTPS requests are
  recorded as proxy CONNECT, an SMTP effect fails only the mailing request, failed database dumps
  fail record/replay, saved HTTP response rules replay after the fixture is deleted, shell words
  and repo scripts follow upstream parsing, and void exports with no observed effects are kept.
  Tests: `internal/app/effects_record_test.go`, `internal/effects/*_test.go`,
  `internal/ts/effects_test.go`. The upstream rows-written-differently, MIME-framing and
  shadow-mail-to-sink cases remain without direct tests, so `effects.rs` stays partial.
- **Modern recording metadata** (`611bed5`): `SaveCrateRecording` publishes the fingerprint, file
  digests, case count/hash and settings through `SaveRecordedFrom`; the commit adds no test file,
  so this is recorded as implementation wiring, not as a test-verified closure.

## Fixed and tested in the sandbox pass (base `2ce2fe6`)

**Process sandbox** (`internal/process/sandbox.go`, port of upstream `src/process.rs::Sandbox`):

- `Sandbox.Wrap` runs a command with no network and with its repository read-only: bubblewrap on
  Linux (`--ro-bind`, namespace isolation) and `sandbox-exec` on macOS (deny network and
  repository writes, then allow the scratch and work folders). Loopback stays open on macOS and
  is refused on Linux with upstream's explanation, since bubblewrap's `--unshare-net` has no
  shared localhost.
- `SandboxReady` wraps `true` before a recording starts, so an installed but unusable sandbox tool
  is reported early. CPU and memory limits read the Go and upstream environment names.
- The wrapper mutates the existing `exec.Cmd`, so `exec.CommandContext` cancellation and the
  caller's stdio are preserved.

**`record --sandbox` and `fuzz --sandbox`**:

- `record.Options.Sandbox` wraps every language's recorder process, not its compiler. The unit's
  repository is read-only; the recording work folder, scratch folder, and the caches/build
  folders the runtime needs to start its harness stay writable.
- All recorders now run in `work/scratch` when they do not already have a working directory, as
  upstream's `harness::scratch_cwd` does. A relative write in the original no longer lands in the
  folder the user invoked the command from. `record.Run` normalizes the crate to an absolute path
  first, so generated harness paths remain valid from the scratch folder.
- `fuzz.Options.Sandbox` applies the same boundary to every observation of the original. The port
  side is not sandboxed.
- CLI flags exist on `record` and `fuzz`; MCP `record` and `fuzz` forward their upstream `sandbox`
  property instead of accepting and ignoring it. `record --profile android --sandbox` is refused
  because the Android original runs on a device, not on the host.
- Tests: `internal/process/sandbox_test.go` proves a sandboxed Python call cannot reach a loopback
  listener or write its repository while it can write the work folder;
  `record_sandbox_cli_test.go` proves the same through `record` (with an unsandboxed positive
  control) and through `fuzz` (again with a positive control), and proves a recorder leaves the
  caller's working directory untouched. `internal/mcp/upstream_gaps_test.go` checks the MCP
  option forwarding.

## Earlier pass (kept for evidence)

**`obligations fallbacks` run/report parity** (`internal/obligations/fallbacks_run.go`, port of
upstream `src/obligations/standing/fallbacks/mod.rs` run/render/store/inputs):

- A journal that reached the front door's 1 MiB bound (`FallbackMaxFile`) now warns
  ("reached 1 MiB: later fallbacks were not written, so this is not all of them") and adds the
  synthetic `truncated` entry (`bytes` = journal length, `fnv` = its FNV-1a-64) so the unknown
  tail blocks until it is waived or the journal is made again. Before, a full journal read as
  complete.
- Non-UTF-8 journal bytes are refused as `<path>: not UTF-8 text`, as upstream's
  `String::from_utf8` does; before, they fell through to confusing per-line JSON faults.
- `--write` now takes the repository decision lock (`rust/.rust-anything/obligations.lock`) for
  the whole read-classify-store run, as upstream's `act::lock` guard does. Two concurrent
  writers no longer merge into a stored file the other has already read and lose one add.
  Read-only runs take no lock (negative control in the tests).
- The stored file is now computed and read back through its own strict reader before anything
  is written, as upstream's `compose` does. A composed file that would not read back fails with
  "would not be read back as written" and no file is written. The stored file is validated
  before the `--inputs` file is created, so a corrupt stored file leaves no inputs behind.
- `--inputs` now ports upstream's `check_new_target` / `create_new_file`: a missing folder and
  an existing file (including a symlink) are refused with upstream's wording, a half-written
  file is removed, and the JSON lines are emitted without HTML escaping, as `serde_json` does.
- `FallbackReport.Text` now follows upstream's renderer: the full outside heading, status and
  waived rendered on the entry line, "No inputs to write: no file was created.", the
  `rust-anything app record --inputs <path>` hint, "Stored N new entry/entries ... `app lift`
  stops on each", the `--write` hint when nothing is stored, and singular/plural nouns.

Tests added in `internal/obligations/fallbacks_run_test.go`. They build the same small
TypeScript CLI/server fixtures upstream's `tests/obligations_fallbacks.rs` uses (inlined, no
shared fixture files changed) and cover: sorting/counting each class; refused entries never
stored or blocking; `--write` merge/sort/dedupe and no rewrite when nothing is new; CLI and HTTP
`--inputs` lines with by-hand stdin/body notices; the 1 MiB reached-bound warning and truncated
entry; short-journal negative control; valid-UTF-8 negative control; every fault listed at once
with nothing written; unreadable journal files; wrong kind/library/no front door; stored link
outside the repository; write waiting on the decision lock while a read does not; corrupt stored
file leaving inputs unwritten; existing/missing inputs targets untouched; lossy entries never
recorded, only waived; report text rendering.

## Python environment effects batch (base `2ce2fe6`)

This batch ports the two Python environment-effect modules that the bounded surface reader had
left as generic sites:

- `src/obligations/python/libs.rs` → `internal/obligations/python_libs.go`. Importing an
  environment helper (`dotenv`, `envparse`, `dynaconf`, `environ`) or a framework without a route
  detector is no longer reported by itself; a used reference is reported once per package, at the
  first use. `decouple.config` and the typed `environs.Env()` readers enumerate literal variable
  names, keep their `default ...` detail, compose literal `with env.prefixed(...)` prefixes, and
  leave computed names/prefixes unresolved. `decouple.Csv`/`Choices`/`undefined` and the environs
  error classes do not become false positives.
- `src/obligations/python/expand.rs` → `internal/obligations/python_expand.go`. Literal shell
  commands (`os.system`, `os.popen`, `subprocess(..., shell=True)`, `sh -c`,
  `create_subprocess_shell/exec`, loop subprocess shells) enumerate the variables they expand;
  computed commands, computed `shell=` and non-literal/whole-environment `env=` become sites.
  The standard-library readers (`getpass`, `tempfile`, `webbrowser`, `shutil`, `locale`,
  `gettext`, `time`, `os.get_exec_path`) and `expandvars`/`expanduser` are enumerated only when
  their replacing argument is absent or `None`; literal paths and explicit overrides are negative
  controls. Shell tokenization excludes positional/special parameters, single-quoted text,
  escapes, variables assigned by the command, and expands nested `${A:-$B}` defaults.
- `noteUnsupportedImport` now reports only the import-only parser sites, matching upstream
  `OTHER_PARSERS`. Environment helpers and other servers move to the usage-time path above;
  the former import-only assertions in `TestUnsupportedImportsAreUnresolvedSites` were updated to
  used references while keeping negative assertions for imports alone.

Tests: `internal/obligations/python_libs_test.go` and `python_expand_test.go` mirror the upstream
unit/integration cases (`environment_libraries_count_when_used`,
`decouple_and_environs_name_their_variables`, the shell/expandvars integration, and all shell
scanner unit cases) and add negative controls for import-only use, shadowed imports, plain list
commands, explicit `shell=False`, literal path/override forms, literal `env=` replacement, and a
`Build` end-to-end environment-obligation check. Changed files pass `gofmt`; the full suite was
run with `CGO_ENABLED=1 go test ./...`.

Residual gaps in this focus area:

- `src/obligations/python/manifest.rs` has no Go counterpart. `setup.py` `scripts`/`entry_points`,
  `setup.cfg` `[options] scripts` and `[options.entry_points]`, `pyproject.toml`
  `[tool.setuptools] script-files`/`[project.entry-points.*]`, and extensionless Python-shebang
  scripts are not read by `Build`; `tests/obligations_python_entries.rs` remains uncovered.
- The broader gap rows below still stand where they are outside this batch (full language scanner,
  non-TS/Python obligations, and the already-listed out-of-area items).

## Upstream `src/**` → Go map (priority areas)

| Upstream | Go | Status |
| --- | --- | --- |
| `src/recording.rs` | `internal/recording/{recording,verify,verifyrecording,verifyhelpers,files,snapshot,go_snapshot,import_closure,invocation,known,loosening,local_time,minimized,ran,rehash,runtimeinfo,save,settings,source,stamp,timezone,track}.go` | Mostly ported: fingerprint/staleness, file change lists, imported closure, Go package closure, from-tests provenance, `recorded-from`, cases hash/rehash, settings, runtime/locale/time-zone notes, minimization receipt, known-diff application, loosening, tracking, invocation save/replay, verification and case-field validation. Tests in `internal/recording/*_test.go`, root `recording_recovery_cli_test.go`, `record_settings_cli_test.go`. |
| `src/cases.rs` | `internal/cases/{cases,upstream,report}.go` | Ported: summaries, top errors, throw warnings, stats, shapes, minimize (dedupe/write/lock), known-failure retention, unknown-field rejection, sources, class scenarios. Tests: `internal/cases/parity_test.go`, `cases_test.go`, `report_test.go`, root `cases_cli_test.go`, `cases_minimize_cli_test.go`. |
| `src/obligations/**` (`mod`, `source`, `facts`, `closure`, `gaps`, `surface`, `ts*`, `python*`, `py_file`, `evidence/**`, `standing/**`, `fallbacks/**`) | `internal/obligations/*.go` | TS and Python surfaces/evidence, Python library helpers and shell/stdlib environment expansion, source declaration, facts shapes, standing, decisions/ADR/waiver, fallbacks (entry, classify, run/report now), CLI `obligations` / `--check` / `fallbacks`. Tests in `internal/obligations/*_test.go` (200+ tests), root `obligations_cli_v2_test.go`. Language-neutral `FileFacts` readers are not a separate port: TS/Python read their trees directly, and languages other than TS/Python report gaps through the same completeness rules (see upstream `obligations/mod.rs` language gating). |
| `src/harness.rs`, `src/harness/{sweep.rs,sweep_driver.mjs}` | `internal/harness/*.go`, `internal/process/*.go`, `internal/scaffold/driver_source.go`, per-language recorders in `internal/record/*` | Partial. Ported: sealed driver reports and result keys, driver input, fresh result paths, scratch cwd, bench timing driver, drop accounting, options/preflight, failure progress, batch sweep (host/driver/codec/run), start/duration numbers, secrets refusal, sandbox wrapping for host record/fuzz (this pass). Tests in `internal/harness/*_test.go`, `internal/process/*_test.go`, and root `record_sandbox_cli_test.go`. |
| `src/process.rs` | `internal/process/*.go` | Ported: bounded output, drain, timeouts, watched per-case runs, process groups, limits, and `Sandbox` (this pass: Linux bubblewrap and macOS sandbox-exec, tool readiness, loopback policy). Tests in `internal/process/*_test.go`, including `sandbox_test.go`. |
| `src/lang/**` (`mod`, `syntax`, `effects`, per-language scanners) | no standalone package | Partial by consumer. `internal/langblank` ports `lang/effects.rs::blank` (comments/strings/offsets; used by gate stdlib-copy checks). Per-language call/effect/surface work lives in `internal/ts`, `internal/obligations/{ts*,python*}`, `internal/profile/*`, `internal/record/*`, `internal/analyze/*`. A full port of the 70k-line `src/lang/**` scanner layer does not exist. |

## Remaining verified gaps

| Area | Gap | Evidence |
| --- | --- | --- |
| Record timeout retry | Per-case retry now covers Go, JS/TS, Python, Ruby, PHP, PowerShell, JVM (Java, Kotlin, C#), Rust, C, C++ and Swift; Scala, Elixir, Bash and Lua still rely on the whole-run timeout, and upstream's node class-case timeout scenario is not separately asserted in Go tests. | `internal/record/record.go` (retry flags unset in the Scala/Elixir/Bash/Lua branches); `internal/record/run.go`; `record_retry_test.go`, `record_retry_jvm_test.go`, `swift_retry_test.go`. Upstream `src/harness.rs::record_cases`, `tests/record_timeout.rs`. |
| Sandbox test parity | Host `record`/`fuzz`, `app record` (CLI and HTTP paths) and live `explore` accept `--sandbox`; the Android device profile is refused for host sandboxing. Direct Go tests for upstream's Linux memory-limit case and the loopback-server sandbox case are still absent. | `internal/process/sandbox.go` (`sandboxMemoryMB`, `ulimit -d`); `internal/process/sandbox_test.go`, `internal/app/sandbox_test.go`, `record_sandbox_cli_test.go`, `internal/explore/live_test.go`. Upstream `tests/sandbox.rs`. |
| `src/lang/**` | The full language scanner/effect layer is not ported; only the consumers listed above. | `src/lang/*.rs` has no Go package counterpart. |
| Obligations non-TS/Python | Only TS and Python have full surface readers; other languages are gated by completeness/gap reasons, as upstream's own gating does for commands/flags/routes/env. | `src/obligations/mod.rs` language match vs `internal/obligations/language.go`. |
| Explore live classes | Live class exploration is wired for TS/JS only. Python has no live runner here, manifest-backed exploration falls back to recorded graphs, and other languages are refused. | `internal/explore/live.go` (`IsNode`, `CanRunLive`); `main.go` `runExplore`; `internal/explore/live_test.go`. Upstream `src/explore.rs` supports TS/JS and Python. |
| Go language loop | Go is P1 analyze/record/scaffold: package-wide types, cgo and module paths are covered, but the full `record → gate → check` closure, takeover and upstream `go_shadow.rs` are not ported. | `internal/record/go_package_types_test.go`, `internal/record/go_record_cgo_test.go`; `internal/shadow/shadow_test.go::TestRunRefusesAGoUnitAndNamesTheRecordedCasePath`; commit `4e26f55`. |

The earlier gaps for per-case diff timeouts, known-diff application, coverage input audits,
confidence/next evidence, explore class graphs and doctor checks are closed by `3ac8f00`,
`7014bc7`, `4f20755` and `567db3e`; they are no longer listed as open.

## Upstream tests map

Legend: `✔` packages/tests exist and passed in this run; `partial` behavior exists with a named
gap; `—` no direct Go counterpart found by this audit. This is a file-level map:
`internal/**` test suites named in the map are the suites that own the behavior, not a 1:1 test
count.

| Upstream test file | Go tests/packages | Status |
| --- | --- | --- |
| `analyze.rs` | `internal/analyze/*_test.go`, root `a2_*` tests | ✔ |
| `android_device.rs` | `internal/androiddevice/*_test.go`, `internal/record/android_host_test.go` | ✔ (host-JVM end-to-end recorder and Kotlin fixture tests added) |
| `app.rs`, `app_capture.rs`, `app_error_text.rs`, `app_fresh.rs`, `app_stale.rs` | `internal/app/*_test.go` (`capture_test.go`, `parity_fresh_test.go`, `app_parity_gaps_test.go`, `sandbox_test.go`), `internal/frontdoor/*_test.go`, `app_*_cli_test.go` | ✔/partial (capture relay/skip rules, fresh-snapshot replay, error text, publish rollback, duplicate inputs, timeout drops and app-record sandbox covered; full app.rs cross-language/front-door surface not claimed) |
| `audit.rs`, `audit2_effects.rs`, `audit2_go_c.rs`, `audit2_python.rs` | `internal/audit/*_test.go`, `audit_cli_test.go`; effect audit narrower | partial |
| `c_pointers.rs`, `c_structs.rs` | `internal/record/*c*_test.go`, `internal/record/c_recorder*` | partial |
| `card.rs` | `internal/report/*_test.go` | ✔ |
| `cli_help.rs` | `cli_test.go`, `scripts/doccheck.sh`, `cli_flags_parity_test.go` | ✔ (help spellings and repeatable `enable --only`; not every flag's semantics) |
| `confidence.rs` | `internal/confidence/*_test.go` | ✔ |
| `delivery.rs` | `internal/delivery/*_test.go`, `delivery_cli_test.go` | ✔ |
| `diff_before_build.rs`, `diff_missing_folder.rs` | `internal/diff/*_test.go`, `diff_preflight_parity_test.go`, `internal/diff/prebuild_parity_test.go` | ✔ (fresh-result requirement, private recording snapshot, frozen known diffs) |
| `doctor.rs` | `doctor_node_test.go`, `doctor_checks_test.go` | ✔ |
| `effects.rs`, `unobserved_effects.rs` | `internal/effects/*_test.go`, `internal/app/effects_record_test.go`, `internal/ts/effects_test.go` | partial (second mail, HTTPS CONNECT, failed DB dump, SMTP request isolation, saved HTTP rules, shell scripts and void exports covered; rows-written/MIME-framing/shadow-mail scenarios and the wider lang effect surface remain) |
| `end_state.rs` | `main.go` (`--end-state` manifest write), `internal/report/*_test.go` (reads it) | partial (implemented; no direct Go test of the bridge write/omit found) |
| `post_call_state.rs` | no direct counterpart found | — |
| `state_through_calls.rs` | `internal/ts/statecalls.go`, `internal/ts/statecalls*_test.go` | partial (direct JVM clock/locale/singleton call blocking covered; transitive chain blockers are not) |
| `error_classes_jvm_php_ruby_cs.rs`, `error_messages.rs`, `error_resolution.rs` | `internal/translate/*_test.go`, `internal/errorpaths`, `internal/mismatch` | partial |
| `explore.rs` | `internal/explore/*_test.go`, root `explore_live_cli_test.go` | partial (live TS/JS classes wired; Python live runner missing, other languages refused, recorded-graph fallback) |
| `float_files.rs` | `internal/app/app.go`, `internal/app/config.go`, `internal/app/config_test.go` | partial (flag/config accepted; the float-file comparison itself is not ported or tested) |
| `fuzz.rs` | `internal/fuzz/*_test.go` | ✔ |
| `gate_junit.rs` | `gate_junit_test.go`, `internal/junit/*_test.go`, `gate_outcome_cli_test.go` | ✔ (all applicable checks and upstream XML covered) |
| `go_contract.rs`, `go_internal_packages.rs`, `go_mod_directives.rs`, `go_module_paths.rs`, `go_unsigned.rs` | `internal/analyze/go*_test.go`, `internal/record/go*_test.go`, `internal/ts/go_package_test.go`, `internal/gotypes/structs_test.go` | ✔/partial (package-wide types, cgo, internal and versioned-module paths covered; Go P1 loop residual above) |
| `go_record_cgo.rs` | `internal/record/go_record_cgo_test.go`, `go_package_types_test.go` | ✔ |
| `go_structs.rs` | `internal/ts/go_struct_test.go`, `internal/ts/go_package_test.go`, `internal/record/go_package_types_test.go`, `internal/record/go_recorder_test.go`, `internal/gotypes/structs_test.go`, `internal/analyze/go_test.go` | ✔/partial (sibling structs/defined types, sibling codec blocking, bounded fields and JSON tags, build-tag discovery covered; not every header-constraint edge case is separately asserted) |
| `go_shadow.rs` | no Go shadow driver; `internal/shadow/shadow_test.go` proves the refusal | — (Go shadow remains unimplemented) |
| `held_out.rs` | `gate_heldout_test.go`, `internal/fuzz/heldout_test.go` | ✔ (timing, ill-typed left-outs, replay and scratch preservation covered) |
| `http.rs` | `internal/app/*http*_test.go`, `internal/frontdoor/*_test.go` | ✔ |
| `java_exports.rs`, `java_lone_surrogate.rs`, `java_package_declaration.rs`, `java_replay.rs` | `internal/ts/java_exports_test.go`, `internal/record/java_replay_test.go`, `java_literal_test.go`, `java_inputs_test.go`, `internal/androiddevice` | ✔/partial (package-declaration comments, nested/interface/enum exports and lone-surrogate replay covered; partial stays for the wider replay surface) |
| `js_compat.rs`, `js_error_classes.rs` | `internal/ts/*_test.go`, `internal/jsnumber`, `internal/jssort` | ✔/partial |
| `json_output.rs` | `json_output_parity_test.go`, root CLI tests | ✔ (schema registry, usage/not_found envelopes, compact/pretty streams, broken pipe) |
| `known_failures.rs` | `internal/knownfailures/*_test.go` | ✔ |
| `library.rs` | `internal/app/*library*_test.go`, `internal/frontdoor/library_*_test.go`, `internal/frontdoor/drift_test.go`, root `library_flow_cli_test.go` | ✔/partial (known-failure gate, wire refusal, lift hint, drift/serve refusal covered; wider library front-door surface not claimed) |
| `loop.rs` | bridge/refresh behavior only partially mirrored (`internal/bridge/*_test.go`); diff per-case watchdog in `diff_timeout_test.go`; record retry now in `record_retry_test.go` | partial (upstream bridge → record → diff → shadow loop scenarios are not one-for-one) |
| `mime.rs` | `internal/emailfmt/mime_test.go` | ✔ |
| `missing_crate.rs` | root CLI tests | ✔ |
| `native.rs` | `internal/fastbridge` (no test files), `internal/wire` | partial |
| `obligations.rs`, `obligations_blocking.rs`, `obligations_core_closure.rs`, `obligations_core_packages.rs`, `obligations_core_stack.rs`, `obligations_evidence.rs`, `obligations_fail_closed.rs`, `obligations_fallbacks.rs`, `obligations_fallbacks_door.rs`, `obligations_python.rs`, `obligations_python_entries.rs`, `obligations_python_leaks.rs`, `obligations_reach.rs`, `obligations_source.rs`, `obligations_surface.rs`, `obligations_ts.rs`, `obligations_ts_leaks.rs`, `obligations_undocumented.rs` | `internal/obligations/*_test.go` (200+ tests); `obligations_cli_v2_test.go`; `python_manifest_test.go`; `internal/frontdoor/fallbacks_door_test.go` | ✔ (Python manifest entry points and the fallbacks door now have direct Go tests) |
| `overloads.rs`, `switch.rs` | `internal/ts/*_test.go`, `internal/record/java_literal_test.go`, `internal/translate` | partial |
| `package.rs` | `internal/pkg/*_test.go`, `internal/pkg/parity_test.go`, `package_cli_test.go` | ✔/partial (library/cli/service metadata, dry-run/JSON, stamps, reruns and shape flags covered; upstream napi tarball install/fallback, Python maturin and wasm package cases lack Go counterparts) |
| `php_record_autoload.rs` | `internal/record/php*_test.go` | ✔/partial |
| `plugin.rs` | `internal/mcp/skill_catalog_test.go` (embedded skill catalog only) | — (no plugin/directory distribution copies, version or install-doc parity tests) |
| `port_map.rs` | `internal/mapdoc/*_test.go` | ✔ |
| `powershell.rs` | `internal/record/powershell_parity_test.go`, `internal/ts/powershell_test.go`, `powershell_bridge_cli_test.go` | ✔/partial (`.psm1`, ordered objects, typed/JSON inputs, named binding, exception type and enable ordering covered) |
| `printers_doc.rs`, `risks_doc.rs`, `types_doc.rs`, `rust_guide.rs` | `internal/explain`, `internal/analyze/risks*`, `internal/rustguide` | partial/✔ |
| `profile.rs`, `profile_hotpath.rs` | `internal/profile/*_test.go`, root `profile_hotpath*_test.go`, `profile_general_parity_cli_test.go` | ✔/partial (hotpath replay/report, general fields and advice ordering covered; wider profiler surface not claimed) |
| `pyo3_name.rs` | `internal/bridge/*_test.go` | partial (Go bridge is not PyO3 codegen) |
| `record_cwd.rs` | root `record_sandbox_cli_test.go::TestRecordLeavesTheCallersWorkingDirectoryUntouched` | ✔ |
| `record_timeout.rs` | `internal/record/record_retry_test.go`, `record_retry_jvm_test.go`, `swift_retry_test.go`, `record_allow_dropped_cli_test.go` | ✔/partial (plain Python/node plus Go/C/C++/JVM/Swift coverage; node class-case scenario not separately asserted; Scala/Elixir/Bash/Lua still whole-run) |
| `recording.rs` | `internal/recording/*_test.go`, `internal/record/from_tests*_test.go`, root `record_*_cli_test.go`, `record_allow_dropped_cli_test.go` | ✔/partial (retry residual above) |
| `recording_races.rs` | `internal/record/{write,recording_source}_test.go`, `internal/recording/{save,settings}_test.go`, `internal/restore/restore_test.go`, `internal/fuzz/restore_test.go`, root `recording_recovery_cli_test.go` | ✔/partial (whole-file publish, fingerprint-before-edit, settings put-back and lock waits covered; diff-wait case not separately identified) |
| `report.rs` | `internal/report/*_test.go` | ✔ |
| `ruby_recording.rs`, `ruby_unsigned.rs` | `internal/record/from_tests_ruby_test.go`, `internal/record/ruby*_test.go`, `record_retry_test.go` | ✔/partial |
| `rules.rs` | `internal/rules/*_test.go` | ✔ |
| `sandbox.rs`, `security_regressions.rs` | `internal/process/sandbox_test.go`, `internal/app/sandbox_test.go`, `record_sandbox_cli_test.go`, `internal/explore/live_test.go`; security tests in `internal/bridge/bridge_test.go`, `internal/ts/{rust,swift,kotlin_extension,tsconfig_edge}_test.go`, `internal/analyze/wholeapp_manifests_test.go`, `internal/obligations/closure_test.go`, `internal/wire/codegen_test.go` | partial (record/fuzz/app-record/explore sandbox covered; upstream Linux memory-limit and loopback-server cases not directly ported. Security regressions improved but not every upstream test has a direct Go counterpart, e.g. the C# project XML allowlist and Python bridge template constants) |
| `selftest.rs` | `internal/selftest/*_test.go` | ✔ |
| `shadow_replay.rs` | `internal/app/*shadow*_test.go` | ✔/partial |
| `silent_skips.rs` | quiet-skip behavior in `internal/record`/`internal/switched` tests | partial |
| `skill.rs` | `internal/mcp/skill_catalog_test.go` | ✔ |
| `spec.rs` | `internal/spec/*_test.go` | ✔ |
| `swift.rs` | `internal/record/swift_*_test.go`, `internal/analyze/swift_test.go`, `internal/ts/swift_test.go` | ✔/partial (async/throwing blocking, UInt64 inputs and timeout retry covered; trap recording, arrays/optionals, JSON returns, defaults and Swift-to-Go bridge/shadow remain) |
| `tools.rs` | `internal/mcp/*_test.go`, `mcp_commands_test.go` | ✔ (upstream input schema properties and option forwarding covered) |
| `untyped_js_types.rs` | `internal/ts`, `internal/fuzz` tests | partial |
| `fixtures/`, `common` | inlined per-test fixtures; no shared fixture tree | n/a |

## QA audit

Audited 2026-12-31 against `/private/tmp/ra-upstream/tests` (`rust-anything` 6.3.0, commit `eb1940f`):
105 `.rs` test files plus the `common/` and `fixtures/` directories = 107 entries. All 105 `.rs`
files now have a map row (`go_structs.rs` was the only unmapped one); the map is file-level and
does not claim one Go test per upstream test.

Verified closures through `6f71a9a`: `d5c14f7` (JSON output), `ea822e3` (packaging metadata),
`dadefb2`/`5499d2f`/`a4a08f6` (app capture, freshness and recording edge cases), `6f71a9a`
(effects); earlier rows in the closure pass cover held-out/JUnit, diff prebuild, fuzz, PowerShell,
Swift, Java, library, MCP, Go package types, retry, recording races and explore. `611bed5` adds
recording metadata wiring but no test file, so it is not counted as a test-verified closure.

Checks run in this audit:

| Command | Result |
| --- | --- |
| targeted `go test` (`internal/pkg`, `internal/app`, `internal/recording`, `internal/effects`, `internal/state`, `internal/ts`, root JSON/app/package tests) | exit 0 |
| `python3 scripts/build-site.py --check` | exit 0, fifteen pages up to date |
| `./scripts/doccheck.sh` | exit 1, only: commits with no RECORD entry for `fix: align effects parity` and `fix: close app parity gaps` (parent RECORD work; `RECORD.md` left untouched) |

Residual highest-priority untested upstream areas:

1. `post_call_state.rs` — `args_after`/`post` and recorded stdout are not captured or compared.
2. `package.rs` — napi tarball install/fallback, Python maturin and wasm packaging are untested.
3. `effects.rs` — rows-written-differently, same-mail-different-MIME and shadow-mail-to-sink.
4. `float_files.rs` — `--float-file` is stored in config; raw float-file comparison is absent.
5. `state_through_calls.rs` — transitive JVM app-state chains are not followed.
6. `record_timeout.rs` — node class-case timeout and Scala/Elixir/Bash/Lua per-case retry.
7. `go_shadow.rs` / Go full loop — Go shadow driver and full record → gate → check remain P1;
   live `explore` is still TS/JS-only, and Swift traps/arrays/optionals/JSON returns are blocked.

## Notes

- No upstream code or fixture files were modified; fixture repositories are built inside the
  tests' temporary directories.
- `CHANGELOG.md` and `RECORD.md` were not edited in this pass.
