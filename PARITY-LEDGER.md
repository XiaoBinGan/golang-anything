# Parity ledger — upstream rust-anything v6.3.0 → golang-anything

This is the final source/test ledger for the v6.3.0 parity pass. It maps upstream `src/**` and
`tests/**` to the Go tree, records what this pass verified, and names what is still missing.
The command-level view stays in [`PARITY.md`](PARITY.md); the earlier acceptance notes stay in
[`PARITY-AUDIT.md`](PARITY-AUDIT.md).

Reference checkout: `/private/tmp/ra-upstream` (`Cargo.toml` version `6.3.0`, commit `eb1940f`).
Go base: `cd4e3c6`; this pass adds the fallbacks run/report work described below.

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
| `go test ./internal/obligations` | exit 0, including the new fallbacks run/report tests |
| `gofmt -l <changed .go files>` | no output |

`CGO_ENABLED=1` is required for the tree-sitter-backed tests, as the Makefile's `test` target
sets; parser-dependent tests do not pass with the helper-only build (see `PARITY-AUDIT.md`).

## Fixed and tested in this pass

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

## Upstream `src/**` → Go map (priority areas)

| Upstream | Go | Status |
| --- | --- | --- |
| `src/recording.rs` | `internal/recording/{recording,verify,verifyrecording,verifyhelpers,files,snapshot,go_snapshot,import_closure,invocation,known,loosening,local_time,minimized,ran,rehash,runtimeinfo,save,settings,source,stamp,timezone,track}.go` | Mostly ported: fingerprint/staleness, file change lists, imported closure, Go package closure, from-tests provenance, `recorded-from`, cases hash/rehash, settings, runtime/locale/time-zone notes, minimization receipt, known-diff application, loosening, tracking, invocation save/replay, verification and case-field validation. Tests in `internal/recording/*_test.go`, root `recording_recovery_cli_test.go`, `record_settings_cli_test.go`. |
| `src/cases.rs` | `internal/cases/{cases,upstream,report}.go` | Ported: summaries, top errors, throw warnings, stats, shapes, minimize (dedupe/write/lock), known-failure retention, unknown-field rejection, sources, class scenarios. Tests: `internal/cases/parity_test.go`, `cases_test.go`, `report_test.go`, root `cases_cli_test.go`, `cases_minimize_cli_test.go`. |
| `src/obligations/**` (`mod`, `source`, `facts`, `closure`, `gaps`, `surface`, `ts*`, `python*`, `py_file`, `evidence/**`, `standing/**`, `fallbacks/**`) | `internal/obligations/*.go` | TS and Python surfaces/evidence, source declaration, facts shapes, standing, decisions/ADR/waiver, fallbacks (entry, classify, run/report now), CLI `obligations` / `--check` / `fallbacks`. Tests in `internal/obligations/*_test.go` (200+ tests), root `obligations_cli_v2_test.go`. Language-neutral `FileFacts` readers are not a separate port: TS/Python read their trees directly, and languages other than TS/Python report gaps through the same completeness rules (see upstream `obligations/mod.rs` language gating). |
| `src/harness.rs`, `src/harness/{sweep.rs,sweep_driver.mjs}` | `internal/harness/*.go`, `internal/process/*.go`, `internal/scaffold/driver_source.go`, per-language recorders in `internal/record/*` | Partial. Ported: sealed driver reports and result keys, driver input, fresh result paths, scratch cwd, bench timing driver, drop accounting, options/preflight, failure progress, batch sweep (host/driver/codec/run), start/duration numbers, secrets refusal. Tests in `internal/harness/*_test.go` and `internal/process/*_test.go`. |
| `src/lang/**` (`mod`, `syntax`, `effects`, per-language scanners) | no standalone package | Partial by consumer. `internal/langblank` ports `lang/effects.rs::blank` (comments/strings/offsets; used by gate stdlib-copy checks). Per-language call/effect/surface work lives in `internal/ts`, `internal/obligations/{ts*,python*}`, `internal/profile/*`, `internal/record/*`, `internal/analyze/*`. A full port of the 70k-line `src/lang/**` scanner layer does not exist. |

## Remaining verified gaps (my areas)

| Area | Gap | Evidence |
| --- | --- | --- |
| Per-case timeout | The watchdog exists (`internal/process/extras.go::RunOutputWatched`, tested) and upstream's `harness::watched`/`record_cases` use it, but the Go diff driver (`internal/diff/diff.go::runDriver`) and record drivers never emit progress or call it. A looping Go port still runs until the command timeout, and `RUST_ANYTHING_CASE_TIMEOUT`/`GOLANG_ANYTHING_CASE_TIMEOUT` is not read. No case is named. | no `CASE_TIMEOUT` or `RunOutputWatched` call outside `internal/process`; `cmd/godriver` template has no progress emission; upstream `tests/loop.rs`, `tests/record_timeout.rs` |
| Record timeout/retry | Upstream `harness::record_cases` stops a looping original per case, keeps recorded lines so far, drops the input, and re-runs prior cases in a fresh driver. No Go counterpart. | upstream `src/harness.rs::record_cases`; no equivalent in `internal/record` |
| `src/lang/**` | The full language scanner/effect layer is not ported; only the consumers listed above. | `src/lang/*.rs` has no Go package counterpart |
| Obligations non-TS/Python | Only TS and Python have full surface readers; other languages are gated by completeness/gap reasons, as upstream's own gating does for commands/flags/routes/env. | `src/obligations/mod.rs` language match vs `internal/obligations/language.go` |
| Fallbacks door | Tests for the front-door journal producers on the Go side live with `internal/frontdoor` (`http_journal_test.go`, `http_scaffold_test.go`, etc.) and were not merged into a single door-level fallbacks test as upstream's `tests/obligations_fallbacks_door.rs`. | `internal/frontdoor/*journal*_test.go` |

## Upstream tests map

Legend: `✔` packages/tests exist and passed in this run; `partial` behavior exists with a named
gap; `—` no direct Go counterpart found by this audit (gap candidate). This is a file-level map:
`internal/**` test suites named in the map are the suites that own the behavior, not a 1:1 test
count.

| Upstream test file | Go tests/packages | Status |
| --- | --- | --- |
| `analyze.rs` | `internal/analyze/*_test.go`, root `a2_*` tests | ✔ |
| `android_device.rs` | `internal/androiddevice/*_test.go` | ✔ |
| `app.rs`, `app_capture.rs`, `app_error_text.rs`, `app_fresh.rs`, `app_stale.rs` | `internal/app/*_test.go`, `internal/frontdoor/*_test.go`, `app_*_cli_test.go` | ✔/partial (front-door semantics partial) |
| `audit.rs`, `audit2_effects.rs`, `audit2_go_c.rs`, `audit2_python.rs` | `internal/audit/*_test.go`, `audit_cli_test.go`; effect audit narrower | partial |
| `c_pointers.rs`, `c_structs.rs` | `internal/record/*c*_test.go`, `internal/record/c_recorder*` | partial |
| `card.rs` | `internal/report/*_test.go` | ✔ |
| `cli_help.rs` | `cli_test.go`, `scripts/doccheck.sh` | ✔ |
| `confidence.rs` | `internal/confidence/*_test.go` | partial (replay/held-out/mutation evidence not carried) |
| `delivery.rs` | `internal/delivery/*_test.go`, `delivery_cli_test.go` | ✔ |
| `diff_before_build.rs`, `diff_missing_folder.rs` | `internal/diff/*_test.go` | ✔ |
| `doctor.rs` | `doctor_node_test.go` | partial (9 checks vs upstream's wider set) |
| `effects.rs`, `unobserved_effects.rs` | `internal/effects/*_test.go` | partial (effects sink/config/db/http/smtp/shell scripts; not the whole lang effect surface) |
| `end_state.rs`, `post_call_state.rs`, `state_through_calls.rs` | no direct counterpart found | — |
| `error_classes_jvm_php_ruby_cs.rs`, `error_messages.rs`, `error_resolution.rs` | `internal/translate/*_test.go`, `internal/errorpaths`, `internal/mismatch` | partial |
| `explore.rs` | `internal/explore/*_test.go` | partial (no class state machine/shortest calls) |
| `float_files.rs` | no direct counterpart found | — |
| `fuzz.rs` | `internal/fuzz/*_test.go` | ✔ |
| `gate_junit.rs` | `internal/junit/*_test.go`; gate integration narrower | partial |
| `go_contract.rs`, `go_internal_packages.rs`, `go_mod_directives.rs`, `go_module_paths.rs`, `go_unsigned.rs` | `internal/analyze/go*_test.go`, `internal/record/go*_test.go` | ✔/partial |
| `go_record_cgo.rs`, `go_shadow.rs` | `internal/record/go_recorder*`, `go_shadow` tests | ✔ |
| `held_out.rs` | `internal/gate_heldout_test.go` | ✔ |
| `http.rs` | `internal/app/*http*_test.go`, `internal/frontdoor/*_test.go` | ✔ |
| `java_exports.rs`, `java_lone_surrogate.rs`, `java_package_declaration.rs`, `java_replay.rs` | `internal/record/java*_test.go`, `internal/androiddevice` | ✔/partial |
| `js_compat.rs`, `js_error_classes.rs` | `internal/ts/*_test.go`, `internal/jsnumber`, `internal/jssort` | ✔/partial |
| `json_output.rs` | root CLI tests | ✔ |
| `known_failures.rs` | `internal/knownfailures/*_test.go` | ✔ |
| `library.rs` | `internal/app/*library*_test.go`, `internal/frontdoor/library_*` | ✔/partial |
| `loop.rs` | none for the watchdog; `internal/process/extras_test.go` tests only the helper | partial |
| `mime.rs` | `internal/emailfmt/mime_test.go` | ✔ |
| `missing_crate.rs` | root CLI tests | ✔ |
| `native.rs` | `internal/fastbridge` (no test files), `internal/wire` | partial |
| `obligations.rs`, `obligations_blocking.rs`, `obligations_core_closure.rs`, `obligations_core_packages.rs`, `obligations_core_stack.rs`, `obligations_evidence.rs`, `obligations_fail_closed.rs`, `obligations_fallbacks.rs`, `obligations_fallbacks_door.rs`, `obligations_python.rs`, `obligations_python_entries.rs`, `obligations_python_leaks.rs`, `obligations_reach.rs`, `obligations_source.rs`, `obligations_surface.rs`, `obligations_ts.rs`, `obligations_ts_leaks.rs`, `obligations_undocumented.rs` | `internal/obligations/*_test.go` (200+ tests); `obligations_cli_v2_test.go` | ✔; `obligations_fallbacks.rs` run/report now ported in `fallbacks_run_test.go`; door-level test lives in `internal/frontdoor` (partial) |
| `overloads.rs`, `switch.rs` | `internal/ts/*_test.go`, `internal/record/java_literal_test.go`, `internal/translate` | partial |
| `package.rs` | `internal/pkg/*_test.go` | ✔ |
| `php_record_autoload.rs` | `internal/record/php*_test.go` | ✔/partial |
| `plugin.rs` | no plugin-manager tests found | — |
| `port_map.rs` | `internal/mapdoc/*_test.go` | ✔ |
| `powershell.rs` | `internal/record/powershell*_test.go` | ✔/partial |
| `printers_doc.rs`, `risks_doc.rs`, `types_doc.rs`, `rust_guide.rs` | `internal/explain`, `internal/analyze/risks*`, `internal/rustguide` | partial/✔ |
| `profile.rs`, `profile_hotpath.rs` | `internal/profile/*_test.go`, root `profile_hotpath*_test.go` | ✔/partial |
| `pyo3_name.rs` | `internal/bridge/*_test.go` | partial (Go bridge is not PyO3 codegen) |
| `record_cwd.rs`, `record_timeout.rs` | no direct counterpart found | — |
| `recording.rs` | `internal/recording/*_test.go`, `internal/record/from_tests*_test.go`, root `record_*_cli_test.go` | ✔/partial (per-case timeout absent) |
| `recording_races.rs` | `internal/recording/recovery_test.go`, root `recording_recovery_cli_test.go` | partially verified |
| `report.rs` | `internal/report/*_test.go` | ✔ |
| `ruby_recording.rs`, `ruby_unsigned.rs` | `internal/record/from_tests_ruby_test.go`, `internal/record/ruby*_test.go` | ✔/partial |
| `rules.rs` | `internal/rules/*_test.go` | ✔ |
| `sandbox.rs`, `security_regressions.rs` | `internal/harness/driver_test.go` sandbox tests; no security-regressions suite found | partial/— |
| `selftest.rs` | `internal/selftest/*_test.go` | ✔ |
| `shadow_replay.rs` | `internal/app/*shadow*_test.go` | ✔/partial |
| `silent_skips.rs` | quiet-skip behavior in `internal/record`/`internal/switched` tests | partial |
| `skill.rs` | `internal/mcp/skill_catalog_test.go` | ✔ |
| `spec.rs` | `internal/spec/*_test.go` | ✔ |
| `swift.rs` | `internal/record/swift*_test.go` | ✔/partial |
| `tools.rs` | `internal/mcp/*_test.go` | ✔ |
| `untyped_js_types.rs` | `internal/ts`, `internal/fuzz` tests | partial |
| `fixtures/`, `common` | inlined per-test fixtures; no shared fixture tree | n/a |

## Remaining verified gaps outside my areas

Taken from the earlier audit and re-checked against this checkout where noted:

- per-case timeout (above) and record timeout/retry (above);
- `coverage` audits intervals but not the full input-shape/range/pairs/classes evidence;
- `confidence` and `next` do not carry replay/held-out/mutation evidence chains;
- `explore` lacks class state machines and shortest-call sequences;
- `shadow` drivers remain TS/JS only;
- `doctor` has nine checks, fewer than upstream's agent/MCP/runtime diagnostics;
- `diff` does not yet apply `known-diffs` entries (`Outcome.Accepted` exists but stays zero);
- `bench --batch-sweep` is now implemented (`internal/harness/sweep*.go`), so the earlier audit
  row for it is stale.

## Notes

- No upstream code or fixture files were modified; fixture repositories are built inside the
  tests' temporary directories.
- `CHANGELOG.md` and `RECORD.md` were not edited in this pass.
