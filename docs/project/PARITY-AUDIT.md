# Parity acceptance audit — upstream rust-anything v6.3.0

This ledger records the acceptance check of the Go port at base `e55877d` against the upstream
`v6.3.0` tag (reference checkout: `rust-anything` at commit `eb1940f`). It is deliberately narrower
than [`PARITY.md`](PARITY.md): only observations that were run or read in this checkout are listed.

## Verification run

Environment:

```sh
export GOROOT=/opt/homebrew/Cellar/go/1.26.2/libexec
export PATH="$GOROOT/bin:$PATH:/opt/homebrew/bin"
export GOTOOLCHAIN=local
```

| Command | Result |
| --- | --- |
| `CGO_ENABLED=1 go test ./...` | exit 0; 79 packages `ok` (plus 4 packages without test files) |
| `go vet ./...` | exit 0 |
| `go build ./...` | exit 0 |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` | exit 0 (cross-compile only) |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...` | exit 0 (cross-compile only) |
| `CGO_ENABLED=0 go test ./...` | exit 1; parser-dependent tests fail |

The `CGO_ENABLED=0` test failures are not compile failures: the non-cgo build replaces the
tree-sitter parser with the helper process, and tests in the root package, `internal/analyze`,
`internal/frontdoor`, `internal/mapdoc`, `internal/obligations` and `internal/profile` deliberately
exercise the in-process parser. The Makefile `test` target sets `CGO_ENABLED=1`; the release build
uses `CGO_ENABLED=0` and finds the helper or a cgo binary at runtime.

## Fixed by this audit

**`gate` stdlib-copy findings no longer treat names in text as calls** (upstream v6.3.0 item:
"`gate` no longer reports a hand-written copy of a standard-library routine when the original only
names that routine inside a string or a comment").

- Added `internal/langblank`, a port of `src/lang/effects.rs::blank`: comments and string contents
  are blanked with byte offsets and line breaks preserved, including Python triple strings and
  f-strings, Go raw strings, C# verbatim/formatted strings, Swift raw strings/interpolation,
  PowerShell here-strings, Ruby percent literals, and JS/TS regular expressions and template
  interpolation.
- `gate_stdlib_copies.go` now searches the blanked original, slices the reported call from the raw
  line (so a literal argument stays in the message), reads the manifest's language or infers it
  from the unit extension, extracts only script blocks (and Astro frontmatter) for component files,
  and follows imported aliases such as `import { extname as ext } from "path"` and
  `from os.path import splitext as sx`.
- Tests: `internal/langblank/langblank_test.go`, `gate_stdlib_copies_blank_test.go`; existing
  `gate_stdlib_copies_test.go` still passes.

## Remaining verified gaps

Not a complete inventory of the upstream surface; these are concrete differences confirmed in this
checkout and are candidates for the next parity pass.

| Area | Gap | Evidence |
| --- | --- | --- |
| `bench --batch-sweep` | The timing driver and batch code generation are not ported; the operation returns an explanation instead of timing. | `internal/harness/sweep_host.go` (`batch sweep needs a timing driver`) |
| Full Go-language loop | Go is analyze-only for the full `record → gate → check` closure and takeover; P1 record/scaffold exists. | `PARITY.md` language section; `internal/analyze` Go support |
| Per-case timeout | Diff runs the Go driver over all cases in one process; upstream stops a looping port per case after `RUST_ANYTHING_CASE_TIMEOUT` (10 s default) and names the case. No such variable or per-case watchdog exists here. | `internal/diff/diff.go::runDriver`; upstream `harness.rs::RUST_ANYTHING_CASE_TIMEOUT` |
| `coverage` input audit | Go reads `coverage.json` and audits input intervals/interior values; upstream also audits input shapes, numeric ranges, pairs and classes from the recorded calls. | `internal/coverage` vs upstream `src/coverage.rs` |
| `confidence` / `next` | Replay, held-out and mutation evidence chains from upstream are not carried into the summaries or next-step advice. | `internal/confidence`, `internal/next`; `PARITY.md` rows 39, 38 |
| `explore` | Only distinct states, `--dot` and `--json` summaries exist; class state machines and shortest-call sequences are not ported. | `internal/explore`; upstream `src/explore.rs` |
| `shadow` | Only TypeScript/JavaScript drivers exist. | `PARITY.md` language table; `internal/shadow` |
| `doctor` | Nine checks are wired; upstream's larger agent/MCP/runtime diagnostics are not. | `PARITY.md` row 22; `doctor` output |

## Notes

- `PARITY.md` rows 18 and 30 still describe `app front-door`, `app wire`, `app lift` and `app drift`
  as missing; `main.go` dispatches all four to the top-level front-door implementation. The row
  text is stale relative to this checkout.
- The vendored parser and fixtures were not changed by this audit. No `CHANGELOG.md` or `RECORD.md`
  edits were made.
