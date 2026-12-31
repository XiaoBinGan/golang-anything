# Porting craft-anything: what this tool can read today, and what it cannot

[craft-anything](https://github.com/storytold/craft-anything) is a good target to test the tool against: a real project,
someone else's code, and — as it happens — a wall worth writing down. This page says exactly where the wall is, with the
commands and the numbers that show it.

## The repository, measured

```
$ git clone --depth 1 https://github.com/storytold/craft-anything
$ cd craft-anything
$ git ls-files '*.rs' | wc -l          # 993
$ git ls-files '*.rs' | xargs wc -l    # 405270 lines in total
$ ls crates                            # 13 crates, plus 3 apps and xtask
```

Rust 1.97 / edition 2024 workspace. The engine is pure Rust with 320 tools; the packaging scripts around it are Python
and PowerShell.

## `analyze` says what it cannot do, in the first three lines

```
$ golang-anything analyze /tmp/craft-anything
# Port plan: craft-anything (c+java+powershell+python)

939 source file(s) in languages this tool does not read: .rs ×916, .sh ×21, .swift ×2
  it reads .ts .tsx .jsx .js .mjs .cjs .mts .cts .py .pyi .rb .rake .php .java .kt .kts .cs .ps1 .psm1 .c .cc .cpp .cxx .hpp .hh.
  on the roadmap, grammar already in the parser: Bash, Swift — see ROADMAP 第六节.

11 units with something a bridge can carry.
```

**916 `.rs` files are not read.** Rust is not one of the ten wired languages, so the answer to "port craft-anything to
Go with golang-anything" is: not the engine, not today. The plan that comes back is the **packaging scripts** —
`packaging/nightly-archive.py`, `packaging/windows/sign.ps1`, `assets/app-icon/trace.py`, and eight more.

That is the honest shape of the answer, and it is the tool working as designed: it reads ten languages, it says which
files it skipped, and it does not pretend a 405,000-line Rust workspace is a port plan.

## What was actually ported, end to end

One function, because that is the unit this tool works in: `notice()` from `packaging/nightly-archive.py` — the rule that
decides whether a file name in a nightly stage counts as a notice.

```sh
# the unit, alone in a sandbox so the plan is one line long
$ mkdir -p /tmp/craft-notice/src
$ sed -n '/^APP_DOCS/,/^def notice/p' packaging/nightly-archive.py > /tmp/craft-notice/src/notice.py

$ golang-anything analyze /tmp/craft-notice
| `src/notice.py` | 8 | 1 | 0 | 100 | 51 |

$ golang-anything scaffold --unit src/notice.py /tmp/craft-notice/go-ports/notice
$ golang-anything record   --unit src/notice.py /tmp/craft-notice/go-ports/notice
Recorded 28 cases for 1 functions (d0dd2e4c0940f007) from src/notice.py; 0 throw paths need a failing case each.
```

Python's original is two lines:

```python
def notice(name):
    return name in APP_DOCS or re.fullmatch(r"OFL-[A-Za-z0-9_.-]+\.txt", name) is not None
```

### The first Go port passed the gate, and was wrong

```go
var ofl = regexp.MustCompile(`OFL-[A-Za-z0-9_.-]+\.txt`)   // no anchors
func Notice(name string) bool { return appDocs[name] || ofl.MatchString(name) }
```

```
$ golang-anything gate /tmp/craft-notice/go-ports/notice
28/28 recorded cases match.
gate: every case matches, every export is in the port, and every throw path has a failing case.
```

28/28 green, and wrong: `re.fullmatch` anchors both ends, Go's `MatchString` scans. The recorder's generated strings
never took the shape `OFL-…txt`, so no recorded case could tell the two apart — **a green gate is only as strong as the
cases behind it**, which is why the next step is the one that matters.

### Three hand-written cases turn it red

`record --inputs` replays calls you supply, and the calls you supply come from knowing the domain:

```sh
$ printf '%s\n' '{"fn":"notice","args":["OFL-A.txt.bak"]}' '{"fn":"notice","args":["x OFL-A.txt"]}' > /tmp/notice-inputs.jsonl
$ golang-anything record --unit src/notice.py --inputs /tmp/notice-inputs.jsonl /tmp/craft-notice/go-ports/notice
34 cases from /tmp/craft-notice/src/notice.py

$ golang-anything gate /tmp/craft-notice/go-ports/notice
- `notice("OFL-A.txt.bak")`: expected false, got true (the answer is a boolean on one side)
- `notice("x OFL-A.txt")`: expected false, got true (the answer is a boolean on one side)
golang-anything: gate: 2 of 34 cases do not match
```

### Anchored, it goes green — through the real wrapper

```go
var ofl = regexp.MustCompile(`\AOFL-[A-Za-z0-9_.-]+\.txt\z`)

$ golang-anything gate /tmp/craft-notice/go-ports/notice
34/34 recorded cases match.

$ golang-anything build /tmp/craft-notice/go-ports/notice
$ golang-anything check /tmp/craft-notice/go-ports/notice
54/54 calls through the stdio process.

$ golang-anything report /tmp/craft-notice/go-ports/notice
| Recorded cases matched | 34 / 34 (100.0%) |
| Speedup, call included | 7.87x (geometric mean) |
```

`check` is the second opinion: it replays through the built `portctl` binary rather than through `diff`'s in-process
stand-in, so "34/34" is not a statement about the harness alone.

## What the attempt showed about the tool

- **The gate needed cases the generator cannot invent.** `fullmatch` vs `MatchString` is invisible to random strings and
  obvious to anyone who knows the domain. `--inputs` exists for that, and the failure message named the two inputs.
- **`fuzz` has no Python runner yet.** It says so rather than pretending:
  `fuzz does not have a Python runner yet: Python units record and diff, but fresh inputs need a python3 runner. Use record with --inputs to add cases by hand meanwhile`.
- **A crate outside a Go module needs a `go.mod`.** Inside this repository the root module covers `testdata/…`; a crate
  in `/tmp` needs `printf 'module example.com/notice\n\ngo 1.24\n' > go.mod` before `gate` can build the driver. Worth
  a line in [manual.md](manual.md) — it cost one failed run here.

## What wiring Rust would take

The grammar is already in the parser dependency (`smacker/go-tree-sitter/rust`), so this is the same four steps
[ROADMAP](project/ROADMAP.md) 第六节 lists for Swift, plus one that is Rust-specific:

| Step | What it means for Rust |
| --- | --- |
| 1. `internal/ts/types.go` | `LangOf` accepts `.rs`; the parsed tree shape (items, `impl` blocks, `pub fn`) decides what an export is |
| 2. extractor | exports with types, `Result` in the signature, `pub` visibility, `impl` blocks as receivers — Rust's method story is closer to Java's than to TypeScript's |
| 3. `record` driver | a `cargo` harness crate that links the unit and speaks the same line protocol the Python and Node drivers speak |
| 4. `enable` | Rust has no equivalent of re-binding a module attribute; the honest answer is probably "no takeover", with `promote`-style wrappers as the substitute |
| 5. real project | a unit from craft-anything or another real crate at `gate` green, like the eleven in [real-projects.md](real-projects.md) |

Until step 3 exists, `analyze` on a Rust repository keeps answering the way it did above: it names the files it cannot
read, and plans the Python and PowerShell around them. That is the same answer it gives for any language it does not
know, and it is why the roadmap is a list of languages rather than a promise of all of them.
