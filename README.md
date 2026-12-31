<div align="center">

# golang-anything: convert code to Go

**Convert a codebase into Go on a plan, with every converted unit checked against the original.**

Your coding agent converts the code. golang-anything maps the work, records the original's behavior, scaffolds and connects the Go port,<br />
and proves the result matches case by case — not "it compiles". Free and open source, runs on your machine, no account.

<p align="center">
<a href="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml"><img src="https://github.com/XiaoBinGan/golang-anything/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
<a href="https://pkg.go.dev/github.com/XiaoBinGan/golang-anything"><img src="https://img.shields.io/badge/go-1.24%2B-00ADD8?style=flat-square&colorA=111111&colorB=b34a1a" alt="go version"></a>
<a href="https://github.com/XiaoBinGan/golang-anything/stargazers"><img src="https://img.shields.io/github/stars/XiaoBinGan/golang-anything?style=flat-square&colorA=111111&colorB=b34a1a&label=stars" alt="GitHub stars"></a>
<a href="docs/compare.md"><img src="https://img.shields.io/badge/compare-code%20conversion-111111?style=flat-square&colorA=111111&colorB=b34a1a" alt="comparison"></a>
<a href="#license"><img src="https://img.shields.io/badge/license-MIT-111111?style=flat-square&colorA=111111&colorB=b34a1a" alt="MIT license"></a>
</p>

<sub>**English** · [简体中文](docs/readme/README_zh.md) · [繁體中文](docs/readme/README_zh-TW.md) · [日本語](docs/readme/README_ja.md) · [한국어](docs/readme/README_ko.md) · [Deutsch](docs/readme/README_de.md) · [Español](docs/readme/README_es.md) · [Français](docs/readme/README_fr.md) · [Русский](docs/readme/README_ru.md) · [Português (Brasil)](docs/readme/README_pt-BR.md) · [Italiano](docs/readme/README_it.md) · [Türkçe](docs/readme/README_tr.md) · [Tiếng Việt](docs/readme/README_vi.md) · [ไทย](docs/readme/README_th.md) · [Bahasa Indonesia](docs/readme/README_id.md)</sub>

<a href="docs/install.md"><img alt="Get started" src="https://img.shields.io/badge/Get%20started-4493F8?style=for-the-badge" height="40"></a> <a href="docs/manual.md"><img alt="Manual" src="https://img.shields.io/badge/Manual-111111?style=for-the-badge" height="40"></a> <a href="https://github.com/XiaoBinGan/golang-anything/issues"><img alt="Issues" src="https://img.shields.io/badge/Issues-000000?style=for-the-badge&logo=github&logoColor=white" height="40"></a>

</div>

<img src="docs/assets/readme/hero.svg" alt="golang-anything: analyze, record and gate on the sample crate" width="1080" />

<p align="center"><sub>Three commands on the sample crate: a port is done when the original's answers are reproduced, not when it compiles.</sub></p>


## Why

**Converting code is cheap to start. Trusting the converted Go is the expensive part.** golang-anything turns a rewrite into a verifiable conversion pipeline: map the work, record the original's behavior, generate or complete the Go, and prove the result case by case.

- **Plan the migration** — `analyze` ranks units by readiness and risk, so you know what is portable before changing code.
- **Prove behavior** — `record`, held-out inputs and `gate` compare the Go port with the original; `check` replays through the real bridge and `shadow` runs both sides before rollout.
- **Ship without a big-bang rewrite** — one unit at a time, the original API stays stable, and `disable` rolls back byte for byte.
- **Keep control locally** — the analysis and recording run on your machine; no account, no telemetry, no code upload.

### Architecture at a glance

<p align="center"><img src="docs/assets/readme/pipeline.svg" alt="Conversion pipeline: analyze, record, convert, bridge, build, gate and rollout" width="1080" /></p>

<p align="center"><sub>One pipeline, inspectable artifacts: the plan, the recording, the Go port, the bridge and the gate result all stay in your repository.</sub></p>

<p align="center"><img src="docs/assets/readme/verification.svg" alt="Verification loop: original code and the Go port receive the same inputs and gate compares behavior" width="1080" /></p>

<p align="center"><sub>The verification loop: recorded and fresh held-out inputs are sent to both sides; a difference becomes a named failing case, not a vague claim.</sub></p>

<p align="center"><img src="docs/assets/readme/architecture.svg" alt="System architecture: coding agent, CLI, MCP server, engine modules and language runtimes" width="1080" /></p>

<p align="center"><sub>The engine is a set of small local tools sharing one contract: evidence from the original.</sub></p>


### Compared with rust-anything 6.3.0

Measured on the same 16-line TypeScript fixture, each tool using its own crate and recording format; lower is better:

| Command | golang-anything median | rust-anything median | Go / Rust |
| --- | ---: | ---: | ---: |
| `analyze` | 11.28 ms | 12.78 ms | 0.88 |
| `record` | 204.85 ms | 364.83 ms | 0.56 |
| `gate` | 358.64 ms | 1626.28 ms | 0.22 |
| `diff` | 38.95 ms | 297.53 ms | 0.13 |
| `bench` | 974.48 ms | 3162.04 ms | 0.31 |
| `fuzz` | 188.60 ms | 294.00 ms | 0.64 |

All six command medians are faster in golang-anything on this fixture; `analyze` is ahead at 0.88x (11.28 ms vs 12.78 ms). On this repository root, a separate alternating-pair run of the lean analyze binary measured 62.1 ms vs 1175.4 ms for rust-anything 6.3.0 (18.9x faster). The six-command table is the full cgo engine on one small fixture; the repository-root row is a different workload and binary, and host load was high for both. The full method, raw samples, RSS and boundaries are in the [comparison report](docs/compare.md).

<details>
<summary>The same session as text (copyable, reproducible)</summary>

```text
$ golang-anything analyze testdata/sample
| `src/text.ts` | 25 | 4 | 0 | 86 | 70 |
Start here: src/text.ts

$ golang-anything record --unit src/text.ts testdata/sample/port-rs
Recorded 636 cases for 4 functions (13d623b7382de4d1) from src/text.ts; 1 throw paths need a failing case each.

$ golang-anything gate testdata/sample/port-rs
636/636 recorded cases match.
gate: every case matches, every export is in the port, and every function with a throw path has a failing case.
```

</details>

> `synth` writes a Go port where it can: it translates a pure function from the original's source (Rust and Python subsets) or emits a decision table over the recorded calls. Anything beyond that your coding agent writes. golang-anything records what the original does, replays every recorded case against the port, and only calls it done when every case matches. [Docs](docs/install.md)
>
> golang-anything is an independent Go conversion toolkit. The cross-project comparison lives on its own page: [Compare](docs/compare.md).

**Contents:** [What it does](#what-it-does) · [Why](#why) · [Install](#install) · [Try it](#try-it) · [Results](#results) · [How it works](#how-it-works) · [Languages](#languages) · [Built for Go conversion](#built-for-go-conversion) · [Commands](#commands) · [Security and privacy](#security-and-privacy) · [Questions](#questions) · [More](#more) · [License](#license) · [Community](#community)

## What it does

See a function in a library, a CLI or a service that you want in your own Go code? Point your coding agent at golang-anything:
it **records** what the original does, runs the port against the same inputs, and judges it by **the original's answers** —
listing every case that differs.

It wires together a few concrete things: `analyze` breaks a repository into portable units and ranks them; `record` stores
real behaviour in `cases.jsonl`; `gate` is the definition of done (every case matches, every export has at least one case,
every function with a throw path has a failing case); `enable` is what actually routes callers to Go, and `disable` rolls back byte for byte.
**Analysis runs on your machine**, and every conclusion carries its evidence and its limits.

It is **not** a whole-program translator: `synth` covers the pure functions it can translate or table from the calls, your agent writes the rest, and golang-anything proves it behaves the same — or says exactly what
is still unproven.

## Install

```sh
go install github.com/XiaoBinGan/golang-anything@latest
golang-anything setup      # writes the MCP config of the agents you have; codex prints TOML to paste
golang-anything doctor     # checks the runtimes the original needs, with the fix for each
```

Installing, the nine `doctor` checks, agent setup, removal and upgrade: [docs/install.md](docs/install.md).
The MCP server also exposes the whole-app and remaining workflow tools: `bridge`, `build`, `go`, `shadow`, `selftest`, `app_record`, `app_replay`, `app_front_door`, `app_wire`, `obligations_check`, `obligations_fallbacks`, `app_lift`, `app_drift` and `spec_check`.
**Every command, its arguments and the traps: [docs/manual.md](docs/manual.md).**

## Try it

Paste this into your coding agent, once:

```text
Install golang-anything with `go install github.com/XiaoBinGan/golang-anything@latest`, run `golang-anything setup`,
then `golang-anything analyze .`, pick one unit, `scaffold` → `record` → fill in port.go → `bridge` → `gate`,
and only `enable` once gate passes.
```

Or by hand:

```sh
golang-anything analyze testdata/sample                    # a ranked plan: units, exports, readiness, risks
golang-anything record  --unit src/text.ts testdata/sample/port-rs
golang-anything gate    testdata/sample/port-rs            # the definition of done
```

`go` runs the local setup loop: profile (unless `--unit` is given) → pick a unit → scaffold → record → synth → bridge → gate → build → check → report. `synth` writes only what it can translate or table from the recorded calls, so a generated port may still fail `gate` and need your agent; `go` stops at that failure.

## Results

Real code someone else wrote, through the whole chain (`record` → hand-written port → `gate`). Every row links to the run with dates, commands and the semantics that had to be matched: [docs/real-projects.md](docs/real-projects.md).

| Project | What was ported | Behaviour | Semantics the port had to match |
| --- | --- | --- | --- |
| [Pester](docs/real-projects.md) | PowerShell `Is-CollectionSubsequence` | 13/13 | `foreach ($x in "abc")` iterates **once**; `$true -eq "a b  c"` is true |
| [click](docs/real-projects.md) | `join_options` / `measure_table` | 28/28, 31/31 | two-character prefixes; a **zero-width** column still appears (`[['','']] → (0, 0)`) |
| [colorsys](docs/real-projects.md) | CPython `colorsys.py` — 6 colour conversions | 3,828/3,828 | Python `bool` is an `int`: `rgb_to_hsv(True,True,True)` answers `[0,0,true]`; float `%` keeps the divisor's sign |
| [commons-lang](docs/real-projects.md) | `CharUtils.isAsciiPrintable` / `BooleanUtils.negate` | 10/10, 6/6 | `Boolean` can be **null**: `negate(null)` is null |
| [commons-lang](docs/real-projects.md) | `CharUtils` — 8 character tests and `compare` | 2,554/2,554 | Java `char` is a 16-bit unsigned code unit: `compare` is `x - y` on those units, not on bytes |
| [Newtonsoft.Json](docs/real-projects.md) | `MathUtils.IntLength(ulong)` / `IntToHex` | 16/16, 17/17 | `(char)` is a **16-bit unsigned** cast: `-13 → '#'`, `1048576 → 'W'` |
| [Newtonsoft.Json](docs/real-projects.md) | `MathUtils` — `IntLength` / `IntToHex` / `ApproxEquals` | 3,683/3,683 | `(char)` is a **16-bit unsigned** cast of a wrapping int32: `IntToHex(-1) = '/'`; `ApproxEquals` is strict `-tol < d1-d2 < tol` |
| [rack](docs/real-projects.md) | `Rack::Utils.parse_query` / `escape_html` | 35/35, 30/30 | `split('=', 2)` yields **`nil`** for a single element; how `to_s` spells numbers |
| [shellwords](docs/real-projects.md) | Ruby 4.0's `shellwords.rb` — split / escape / join | 2,484/2,484 | a backslash before a newline stays (Ruby's `gsub` `.` does not match newline); `Array#to_s` is inspect, so `["a"]` prints with its quotes |
| [escape-string-regexp](docs/real-projects.md) | the default export | 10/10 | `-` must be written `\x2d`; the rest escape with a backslash |
| [vercel/ms](docs/real-projects.md) | `parse` / `parseStrict` / `format` / `ms` | 4,470/4,470 | JS number-to-string: `${0.1+0.2}` is `0.30000000000000004`, `1e6` is `1000000`; `Math.round(-2.5)` is `-2`; UTC-less regex over 100 UTF-16 units throws |
| [Fuse.js](docs/real-projects.md) | `typeGuards` — `isArray` / `baseToString` / `toString` / `isBlank` / … (10 exports) | 3,405/3,405 | `isObject(null)` is true (`typeof null === "object"`); `baseToString(-0)` is `"-0"`; `[null] + ""` is `""`; `isBlank` trims Unicode NBSP/BOM |
| [symfony/console](docs/real-projects.md) | `OutputFormatter::escapeTrailingBackslash` | 29/29 | trailing backslashes become **the same number of NUL bytes**: `"x\" → "x\0"` |
| [PEAR XML_Util](docs/real-projects.md) | `apiVersion` / `createComment` / `createCDataSection` / `createEndElement` / `splitQualifiedName` | 3,112/3,112 | PHP `sprintf("%s")` coercion: `null → ""`, `true → "1"`, arrays `"Array"`; `]]>` inside CDATA splits it into two sections |

The same repositories' **portability** numbers (`analyze`, not port counts): commons-lang 1947/1947, Pester 616/616, date-fns 414/591, okio 2066/2155, Newtonsoft.Json 282/285, symfony/console 163/546, rack 65/77, flask 56/57. `lodash` is **0 units** — a UMD single file with no ESM exports.

Cross-language calls really work:

```
$ node -e 'const p=require("./testdata/sample/port-rs/index.cjs"); p.count("a b  c").then(console.log)'
3
$ python3 -c 'import sys; sys.path.insert(0,"testdata/sample/port-rs"); import port; print(port.count("a b  c"))'
3
```

## How it works

**Done is behaviour, not your tests.** `record` runs the original on generated and given inputs and saves what each call returns, throws and prints into `cases.jsonl`. `gate` wants four things; `check` is the other road: it replays the cases through the **real wrapper** (`index.cjs` or `portctl`) instead of `diff`'s stand-in.

**What it does not do:** `gate` does not run your tests and does not run gofmt/vet — that is this repository's own `make check`.

**One unit at a time.** `analyze` only reports; when `--unit` is omitted `go` profiles and picks a unit, then runs scaffold → record → synth → bridge → gate → build → check → report. The generated port is limited to what `synth` can prove; `go` stops if `gate` fails, so you still fix the port and only run `enable` after every case matches. `disable` rolls back byte for byte.

**Three bridges; the fast one has no cgo.** A long-lived stdio process (any runtime can spawn it, tens of microseconds per call), a `c-shared` in-process bridge (`fast`), and `wasm`. On the historical 4.0.0 baseline, four measured steps: JSON both ways 1.4–2.0 µs → separate arguments 0.73 µs → single-string entry 0.21–0.23 µs → **batched typed call 0.051 µs**. Also on that baseline, a single call was about 3x slower than napi (0.215 µs vs 0.073 µs, structural), and only the batched form got below it (0.051 vs 0.073). The 6.3.0 comparison has not been remeasured; measurements are in [PERF.md](docs/project/PERF.md).

**Whole apps today: CLI argv, captured HTTP, HTTP routes and shadow.** `app record` runs a CLI with argv/stdin/env and stores exit code, stdout and stderr; `--sandbox` applies the host sandbox to the original only; it does not record files written or HTTP responses. The other `app` subcommands are real backends, not aliases: `capture` is a loopback HTTP/1.x proxy that writes trace metadata and, with `--save-cases`, plaintext replay fixtures only for exchanges that pass the skip rules; `inspect` reads either CLI cases or a capture `trace.jsonl` (method/status/latency filters, optional payload); `shadow-replay` replays recorded dependency-call traces through `--build`; `client-check` runs the seven offline suites (`sse` `retry` `cancel` `schema` `credentials` `memory` `transport`) or `--local` transport checks; `shadow` runs a build and the original side by side on live HTTP and logs redacted mismatches (`--keep` saves replayable requests without credential headers). `app replay` now replays CLI cases, captured HTTP fixtures and library front-door units. The eleven `app` subcommands include `front-door`/`wire`/`lift`/`drift`, which delegate to the same implementations as the top-level `front-door`. That entry now has `new` (CLI, HTTP or library), `wire` (command, route or library unit), `build`/`replay` for library front doors, `lift`/`drift`, and `serve` (a loopback proxy with no wired units); unwired commands or routes still fall back to the original. It is not full upstream parity.

**The original keeps changing?** `fuzz` uses fresh seeds for what the recording missed; `refresh` regenerates the bindings and says whether the bytes changed; `map` lists every unit, its crate, its case count and its last diff.

## Languages

**All seventeen languages on this tool's roadmap are wired in parse**: sixteen have end-to-end record; Go is analyze-only on the roadmap and now has P1 record/scaffold groundwork (no closed gate/check CLI loop or takeover); Scala has record, fuzz, bench, profile and takeover; Elixir has record, fuzz, bench, profile and takeover; C, C++ and Go have no takeover. The first table is the roadmap; the second is the fourteen that can already **take over** callers — `enable` edits the original, and every row of that table is checked against the code.

| Language | Status | Checked on |
| --- | --- | --- |
| TypeScript / JavaScript | **Verified** | `vercel/ms` (`parse` / `parseStrict` / `format` / `ms`): `gate` 4,470/4,470, `check` 8,820/8,820 calls through `portctl`; Fuse.js `typeGuards` (10 exports): `gate` 3,405/3,405, `check` 6,788/6,788, `bench` 3.14x; the real repository `port-rs`, `gate` 317/317; `enable`/`disable` byte-identical |
| Python | **Verified** | CPython's `colorsys.py` (6 functions): `gate` 3,828/3,828, `check` 6,288/6,288 through `portctl`, `bench` 3.81x; this repository's fixture: `record` 19 cases; 7 when enabled, 6 when disabled |
| Ruby | **Verified** | Ruby 4.0's `shellwords.rb` (3 functions): `gate` 2,484/2,484, `check` 4,719/4,719 through `portctl`, `bench` 15.72x; this repository's fixture: `promote` reopens the class |
| PHP | **Verified** | PEAR `XML_Util` (5 static methods): `gate` 3,112/3,112, `check` 6,224/6,224 calls through `portctl`, `bench` 4.12x; PEAR `Validate` (`validGroupName` / `validState` / `getValidStates` / `validVersion`): `gate` 2,361/2,361, `check` 4,722/4,722 calls through `portctl`, `bench` 4.93x, `report` 4.85x, `fuzz` 120/120, coverage 4/590; this repository's fixture: the proxy passes `php -l`; `enable` byte-identical |
| Java | **Verified** | `apache/commons-lang` `CharUtils` (8 static methods): `gate` 2,554/2,554, `check` 5,108/5,108 calls through `portctl`, `bench` 4.14x; this repository's fixture: the proxy passes `javac`; answers 7 when enabled; `apache/commons-lang` `ClassPathUtils` (`packageToPath` / `pathToPackage`, four `Class<?>` overloads Blocked): `gate` 2,482/2,482, `check` 4,964/4,964 calls through `portctl`, `bench` 1.11x, `report` 1.14x, `fuzz` 60/60, coverage 2/201 |
| Kotlin | **Verified** | `arrow-kt/arrow` `arrow-core` `kotlin/arrow/core/string.kt` (`String.escaped()`): `gate` 2,391/2,391, `check` 4,782/4,782 calls through `portctl`, `bench` 1.58x slower (Kotlin original vs generic Go port), `report` 0.64x, `fuzz` 30/30, coverage 3/5 (60.0%); `glureau/klevenshtein` `CharSequence.levenshtein` (2nd Kotlin real unit): `gate` 2,421/2,421, `check` 4,698/4,698 calls through `portctl`, `bench` 1.42x slower, `report` 0.68x, `fuzz` 30/30, coverage 66.7% (16/24), matching the original's off-by-one loop and UTF-16 indexing; `doyaaaaaken/levenshtein-distance-sample` `checkDistance` (3rd Kotlin real unit): `gate` 2,421/2,421, `check` 4,842/4,842 calls through `portctl`, `bench` 2.80x slower, `report` 0.34x, `fuzz` 30/30, coverage 53.1% (17/32), UTF-16 code-unit DP; this repository's fixture: `object`/companion/`@JvmStatic` included |
| C# | **Verified** | Newtonsoft.Json `MathUtils` (`IntLength` / `IntToHex` / `ApproxEquals`): `gate` 3,683/3,683, `check` 7,366/7,366 calls through `portctl`, `report` 1.13x; Google.Protobuf `CodedOutputStream.ComputeSize` (19 scalar methods): `gate` 2,682/2,682, `check` 5,364/5,364 calls through `portctl`, `bench` 3.27x, `report` 2.93x with bridge, coverage 47/260; `WireFormat.GetTagFieldNumber(uint)` (`GetTagWireType` enum return / `MakeTag` enum param Blocked): `gate` 2,316/2,316, `check` 4,632/4,632 calls through `portctl`, `bench` 30.90x, `report` 2.75x, `fuzz` 30/30, coverage 1/76; this repository's fixture: the proxy passes `dotnet build`; answers 7 when enabled |
| PowerShell | Tested | this repository's fixture; `Get-Twice 3` answers 7 when enabled; `profile` traces function entry timestamps with `Set-PSBreakpoint -Command` |
| C | **Verified** | zlib's `adler32.c` (`adler32_combine` / `adler32_combine64`): `gate` 2,754/2,754, `check` 5,508/5,508 calls through `portctl`, `bench` 9.94x slower (clang inline vs Go generic port), coverage 3.2% (28/879); zlib's `crc32.c` (`crc32_combine_gen64` / `crc32_combine_gen` / `crc32_combine_op` / `crc32_combine64` / `crc32_combine`; 3 exports Blocked): `gate` 3,615/3,615, `check` 7,230/7,230 calls through `portctl`, `bench` 9.94x slower, `report` 0.11x, `fuzz` 150/150, coverage 1.7% (46/2720); `HKU-BAL/Clair3` `src/levenshtein.c` (`levenshtein(const char*, const char*)`; `levenshtein_n` with caller lengths excluded via `--only` because it can read past buffers): `gate` 2,421/2,421, `check` 4,842/4,842 calls through `portctl`, `bench` 25.92x slower, `report` 0.04x, coverage 76.3% (45/59), `fuzz` 30/30; this repository's fixture: the sweep runs it every round; `profile` can sample a native `-g` executable via macOS `sample` |
| C++ | **Verified** | `fmtlib/fmt` `test/static-export-test/library.cc` (`foo()`, zero arguments, returns `"foo bar 4242"` via `fmt::format(FMT_COMPILE(...))`): `gate` 1/1, `check` 2/2 calls through `portctl`, `bench` 5.95x faster, `report` 4.00x, coverage 3/4 (75.0%), `fuzz` 30/30; `brookhong/kv` `levenshtein.cpp` (`levenshtein(const char*, const char*)`, byte-wise Levenshtein with adjacent transposition cost): `gate` 2,421/2,421, `check` 4,842/4,842 calls through `portctl`, `bench` 14.31x slower, `report` 0.09x, coverage 50.0% (29/58), `fuzz` 30/30; `f3d-app/f3d` `library/src/levenshtein.cxx` (`f3d::detail::levenshtein(const std::string_view&, const std::string_view&)`, namespaced): `gate` 2,421/2,421, `check` 4,842/4,842, `bench` 10.03x slower, `report` 0.10x, coverage 56.9% (37/65), `fuzz` 30/30. C++ record now finds `include/`/`private/`/`inc/` header dirs, defines `FMT_HEADER_ONLY` for fmt, preloads standard headers before the unit (macro `min` no longer breaks libc++), extracts functions inside C++ namespaces with qualified names and maps `std::string_view` to String; bench sanitizes qualified export names to its Go identifiers, casts `std::string` results via `.size()`; fuzz builds C++ with `-std=c++17` and a `std::string` `emit_str` overload. this repository's fixture; the sweep runs it every round; `profile` can sample a native `-g` C++ executable via macOS `sample` (symbol fallback to unit) |
| Rust | **Verified** | `rapidfuzz/strsim-rs` (`jaro`, `jaro_winkler`, `levenshtein`, `normalized_levenshtein`, `osa_distance`, `damerau_levenshtein`, `normalized_damerau_levenshtein`, `sorensen_dice`): `gate` 2,784/2,784, `check` 5,568/5,568 calls through `portctl`, `bench` 320.85x faster, `report` 274.29x, coverage 27.7% (323/1166), `fuzz` 240/240; generic functions and `hamming` (enum answer) stay Blocked. `Noskcaj19/rust-levenshtein` (`distance(&str,&str)`): `gate` 2,360/2,360, `check` 4,708/4,708 calls through `portctl`, `bench` 391.75x faster, `report` 334.83x, coverage 23.0% (17/74), `fuzz` 30/30; the original indexes chars with byte lengths and panics on multibyte input, the port reproduces that error, and Rust bench now catch_unwinds panicking generated calls. `sophistic/fast-levenshtein` (`levenshtein(&str,&str)`): `gate` 2,360/2,360, `check` 4,720/4,720 calls through `portctl`, `bench` 126.47x faster, `report` 124.09x, coverage 16.3% (79/486), `fuzz` 30/30. This repository's fixture: `record` compiles a generated harness with `rustc`/cargo, and `gate` compares the answers. Scalar parameters and `bool`/number/`String`/`char`/`&[u8]`/`Vec<u8>` parameters with `bool`/number/`String`/`Option`/`Result`/`Vec` answers record; a `&self` method, a struct answer or a parameter without a literal is **Blocked with a reason** (`rustBlockUnsupported`). A unit that names other crates records when it sits in a real cargo crate (cargo harness); a standalone file that cannot compile stays an error, not Blocked — a 405k-line workspace produced 424 plannable units. Top-level functions with Display parameters take over over an inline tab-protocol module; `&self`, struct answers and literal-less parameters stay Blocked; `profile` can sample a native `-g` Rust binary via macOS `sample` |
| Swift | **Verified** | `atacan/swift-string-similarity` (`Sources/StringSimilarity/StringSimilarity.swift`; `--only` 6 functions: `levenshteinDistance`, `levenshteinSimilarity`, `damerauLevenshteinDistance`, `damerauLevenshteinSimilarity`, `tokenSimilarity`, `tokenSortSimilarity`): `gate` 3,030/3,030, `check` 6,060/6,060 calls through `portctl`, `bench` 1.44x faster, `report` 1.43x, coverage 26.3% (84/320), `fuzz` 180/180; optional returns / enum parameters stay Blocked, jaro and mostFreqK families excluded by `--only` (the original traps on length-1 ranges and negative prefix k). `arraypress/swift-text-diff` `TextDiff/Core/JaroWinkler.swift` (2nd Swift real unit: `JaroWinkler.jaro` / `similarity`): `gate` 2,542/2,542, `check` 5,084/5,084 calls through `portctl`, `bench` 2.82x faster, `report` 2.88x, coverage 28.6% (6/21), `fuzz` 60/60; `TextDiff/Core/Levenshtein.swift` (3rd Swift real unit: `Levenshtein.distance` / `similarity`): `gate` 2,542/2,542, `check` 5,084/5,084 calls through `portctl`, `bench` 1.13x faster, `report` 1.24x, coverage 27.3% (6/22), `fuzz` 60/60; record/bench/fuzz now collect the same SwiftPM module's other sources under `Sources/<Target>`. record compiles a generated `main.swift` with the external labels; `enable` wraps top-level functions and static/class funcs of one type over `Port.swift` + `portctl` |
| Lua | Tested | top-level `function` / `local function` extraction; this repository's fixture: `record` 68 cases for 2 functions with `luajit` (locals loaded by an appended return), `fuzz` uses the generated `LuaAnswersSource` runner, `bench` times recorded calls with `LuaBenchSource`, record collects Lua line coverage via a debug hook, `profile` uses Lua debug call/return hooks, and `enable` redefines functions over `port.lua` + `portctl` |
| Scala | Tested | `object` methods and Scala 3 top-level `def`s; generated Scala recorder records module/top-level functions via scala-cli; `fuzz` uses ScalaAnswersSource, `bench` uses ScalaBenchSource, `profile` uses JFR, `record` collects line coverage with an ASM agent; `enable` renames `def` and wraps `GoPort` (`Port.scala` + `portctl`) |
| Bash | Tested | top-level `name() {}` / `function name {}` extraction; positional `$1..$9` infer `argN` parameters; this repository's fixture: `record` 19 cases for `twice` via generated Bash harness, `fuzz` uses `BashAnswersSource`, `bench` uses `BashBenchSource`, record collects line coverage through Bash xtrace/BASH_XTRACEFD, `profile` parses a timestamped xtrace, and `enable` redefines functions over `port.sh` + `portctl` |
| Elixir | Tested | `defmodule` public `def` functions; generated Elixir recorder records module functions; `fuzz` uses ElixirAnswersSource, `bench` uses ElixirBenchSource, `profile` uses Erlang eprof, `record` collects `:cover` line coverage; `enable` uses `defoverridable` + `GoPort` (`port.exs` + `portctl`) |
| Go | analyze only | package-level exported free functions with scalar parameters/results and optional trailing error. P1 record/scaffold groundwork exists: a package-level Go recorder (scalar calls, trailing error, `--inputs`/`--only`, multi-file fingerprints) and native typed scaffold stubs; the gate/check CLI loop and takeover are not wired |

**Verified** = run end to end on real code someone else wrote; **Tested** = covered by this repository's tests and the language sweep (`scripts/bench-all-languages.sh` plus the node and Rust benches in smoke); **analyze only** = the grammar and export extraction are wired and `analyze` reads it; Go additionally has P1 record/scaffold work, but gate/CLI closure and takeover are not wired. **Planned** = the grammar ships in `smacker/go-tree-sitter`, and export extraction, a recorder and takeover are not written yet — nothing un-wired goes into the table below. [docs/enable.md](docs/enable.md) explains each language's block and its limits; [docs/python.md](docs/python.md) explains why half a dynamic port is “reproduce the original's error”.

## Built for Go conversion

Go has its own build, bridge and verification model. Six capabilities are built around that target:

| What we added | Why it is needed | Evidence |
| --- | --- | --- |
| **Three bridges**: stdio / `c-shared` / wasm | Go has no napi-rs-style addon boundary, so the bridge itself is a first-class part of the design | `bridge` writes the long-lived process, `fast` builds only the in-process bridge, `wasm` a third artifact |
| **Batched typed call at 0.051 µs** | a single call pays cgo and string-copy cost; batching removes that per-call overhead | four measured steps on the 4.0.0 baseline: 1.4–2.0 → 0.73 → 0.21–0.23 → **0.051**; batch 0.051 vs napi 0.073; 6.3.0 not remeasured ([PERF.md](docs/project/PERF.md)) |
| **`jswire` keeps what JSON cannot carry** | `-0`, UTF-16 surrogate pairs and `undefined` become `0`, mojibake and `null` in JSON | the wire format carries `{"$number":"-0"}`, `{"$utf16":[…]}`, `{"$undefined":true}` |
| **`promote`: a state-free instance method can be ported** | library methods are often instance methods; a bridge moves functions | Ruby reopens the class; PHP/Java/Kotlin/C# generate a proxy that passes its compiler; `--revert` is byte-identical |
| **`check`: replay through the real wrapper** | `diff` uses a stand-in; a stand-in matching does not mean the real call chain does | a scaffolded port reports `want <nil>, got not implemented` per case; only a wrapper that exits without speaking degrades to “still the scaffold” |
| **`shadow` / `shadow-report`: run both sides before you switch** | `enable` is the risky last metre; run both sides before switching | both sides run, the **original's** answer is returned, differences are recorded and summarised per function |

Three more are gate-shape differences: `scaffold` writes Go stubs **with a typed entry point** (`args []any` → `func(string) int`), `--test-coverage` runs the original's own tests to find exports nobody touches, and `analyze` **refuses** closures/Promises/Map/Set/iterators with a reason. Ten top-level entries are Go-specific: `check` `fast` `promote` `scaffold` `shadow-report` `synth` `wasm` `front-door` `projects` `equiv`. The dedicated [comparison report](docs/compare.md) lists the surface alongside the measured CLI performance.

## Commands

| Command | What it does |
| --- | --- |
| `golang-anything analyze <repo>` | Ranked migration plan: units, exports, readiness, risks |
| `golang-anything profile <repo> -- <workload>` | What is hot under a real workload, and what to port first |
| `golang-anything scaffold --unit U <crate>` | Writes the crate skeleton and `port.go` stubs, with a typed entry point |
| `golang-anything synth <crate>` | Writes `port.go`: **from the original's source** where a pure function can be translated (Rust and Python subsets), and a **decision table over the recorded calls** for the rest |
| `golang-anything record --unit U <crate>` | Records what each call returns, throws and prints (`--inputs`, `--only`, `--sandbox`); a per-case timeout omits that input and continues, and lost inputs are counted and refused unless `--allow-dropped N` covers them |
| `golang-anything bridge` / `build` / `fast <crate>` | Writes `answer.go` / builds the stdio and in-process bridges / only the in-process one |
| `golang-anything diff` / `bench` / `fuzz <crate>` | Compare case by case / time both sides / fresh seeds |
| `golang-anything gate <crate>` | The definition of done; `--held-out-cases N` (default 50, 0 turns it off), `--accept-dropped N`, `--junit-out FILE`, and `--junit-from FILE` to convert a saved gate/diff JSON without rerunning |
| `golang-anything enable` / `disable <crate>` | Switch callers to Go, or roll back byte for byte; `--only` is repeatable or comma-separated, `--partial` switches only exports whose cases match, `--force` overrides the diff gate and records that fact (`--partial` conflicts with `--only` and `--force`) |
| `golang-anything shadow` / `shadow-report <crate>` | Run both sides before switching, return the original's answers, record differences |
| `golang-anything promote --unit U [--revert] <repo>` | An entry point for a state-free instance method (Ruby/PHP/Java/Kotlin/C#) |
| `golang-anything report` / `map` / `refresh` / `package <crate>` | `REPORT.md` + card / `PORT-MAP.md` / regenerate bindings / lay out a package |
| `golang-anything cases <crate>` | Per-function case/error summary (`--stats`, `--minimize`, `--json`) |
| `golang-anything projects <folder>...` | Discover project roots and summarize their analyze unit counts (`--depth`, `--json`); empty or missing folders are errors |
| `golang-anything coverage <crate>` | Show recorded line coverage and per-function case counts (`--json`); `coverage.json` self-consistency is validated |
| `golang-anything log <repo>` | Show audit entries written by enable/disable/gate (`--json`) |
| `golang-anything rules <root>` | List or append port rules in `RULES.md` (`--add`, `--json`); reading does not create the file and an empty rule is rejected |
| `golang-anything contract [crate]` | Verify recording integrity and print its digest (`--check`, `--json`) |
| `golang-anything docs brief <crate>` / `docs explain [topic]` | One-screen crate brief or a docs topic |
| `golang-anything next [crate]` | Suggest the next record/gate step (`--json`) |
| `golang-anything confidence [crate]` | Summarize recorded evidence coverage (`--json`); `coverage.json` self-consistency is validated |
| `golang-anything new <dir>` | Create a Go app skeleton with `spec/`; invalid names are rejected and generated files have a fixed order |
| `golang-anything worth-it <repo> -- <workload>` | Profile and recommend a portable hot unit (`--target`, `--json`) |
| `golang-anything obligations [repo]` | List source exports as obligations (`--json`, `--write`); for Python it also reads command entry points declared in `setup.py`, `setup.cfg` and `pyproject.toml`, plus shebang scripts and `.pyw` files |
| `golang-anything spec approve/check [dir]` | Approve or check `spec/cases/*.json` (`--case`, `--json`); `check --json` emits one structured document (approval result plus optional run), and a failed approval check does not execute cases |
| `golang-anything selftest` | Run built-in evidence self-checks (`--json`); temporary-directory errors are returned instead of leaking files into the working directory |
| `golang-anything result <id>` | Read a saved JSON result with pointer/slice (`--pointer`, `--offset`, `--limit`, `--dir`); rejects path traversal, trailing JSON and negative slices, and resolves the RFC 6901 empty key |
| `golang-anything explore [crate]` | Explore class states by running TS/JS originals when the manifest has `root` and `unit` (`--states`, `--depth`, `--class`, `--dot`, `--json`, `--resolve-from`, `--node-arg`, `--sandbox`); Python, TS/JS without `root`/`unit` and manifest-less crates use recorded class graphs; argument pools and state/depth/run budgets are bounded; zero/negative state limits are rejected |
| `golang-anything equiv <crate> --reference FILE` | Compare current and reference ports on recorded cases |
| `golang-anything mutate <crate>` | Mutate `port.go` integer literals and check cases kill it (`--limit`, `--variant`, `--json`) |
| `golang-anything app record` / `replay` / `capture` / `inspect` / `shadow-replay` / `client-check` / `shadow` / `front-door` / `wire` / `lift` / `drift` | CLI cases from argv/stdin/env to exit/stdout/stderr (no file recording) and replay of CLI, captured HTTP or library cases / loopback HTTP capture proxy and trace/fixture inspect / dependency-trace shadow replay / 7-suite or local client checks / live HTTP shadow with redacted mismatches / the last four delegate to the top-level `front-door` |
| `golang-anything front-door new` / `wire` / `build` / `replay` / `lift` / `drift` / `serve` | Top-level Go substitute for upstream `app front-door`/`wire`/`lift`/`drift`: CLI, HTTP and library front doors; unwired traffic falls back to the original; `serve` only proxies a loopback original; partial compared with upstream |
| `golang-anything go <repo> -- <workload>` | Profile (or use `--unit`), scaffold, record, synth, bridge, gate, build, check, report; stops if gate fails |
| `golang-anything check` / `wasm` / `clean <crate>` | Self-check through the real wrapper / a wasm artifact / remove build output |
| `golang-anything setup` / `doctor` / `mcp` | Register with agents / check runtimes / MCP server |

Commands at a glance: `analyze` `cases` `projects` `coverage` `log` `rules` `contract` `docs` `next` `confidence` `new` `worth-it` `obligations` `spec` `selftest` `result` `explore` `equiv` `mutate` `synth` `record` `scaffold` `diff` `gate` `build` `fast` `bridge` `bench` `map` `clean` `doctor` `wasm` `check`
`enable` `disable` `promote` `shadow` `shadow-report` `fuzz` `refresh` `report` `package` `app` `front-door` `profile` `go` `mcp` `setup`.

`profile` and `go` accept the workload either as `--command CMD` or after `-- <workload>`; both forms are implemented.

**Recording safeguards.** A per-case timeout (10 s by default, `GOLANG_ANYTHING_CASE_TIMEOUT`) stops only the stuck input; the recorder keeps earlier cases, starts a fresh process, replays earlier calls without emitting them to restore state, and continues. This retry path covers Python, Go, JS/TS, Ruby, PHP, PowerShell, Java, Kotlin, C#, Swift, Rust and C/C++; Scala, Bash, Elixir and Lua still stop on the whole-run clock. Omitted and otherwise dropped inputs are counted by function and input digest, recorded in `recorded-from.json`, refused unless `--allow-dropped N` covers them, and gate requires `--accept-dropped N` for an accepted loss. `--sandbox` runs the original with a read-only repository and no network where the host sandbox is available (bubblewrap on Linux, `sandbox-exec` on macOS).

Known flags may appear before or after positional arguments in top-level commands and `app` subcommands; unknown flags and arguments after `--` keep their original order. Every command's `--help` page lists its wired flags, including `build --profile/--abi/--api/--ndk/--jni-libs/--fast`, `profile --json/--lang/--hotpath/--pprof/--strip-prefix`, `app replay --build/--command/--timeout/--port/--case/--redact/--json`, `enable --only/--partial/--force/--async/--json` and `disable --json`.

`map`'s `Last diff` and `Built` columns read what **this machine** left behind, so re-running `map` after `diff`/`build` makes those two committed files dirty; a clean clone reads `not run` and `no`.

Full arguments: `golang-anything --help`. The dedicated [comparison report](docs/compare.md) covers command surface and measured CLI performance without mixing that comparison into the rest of the documentation.

## Security and privacy

`record` runs the original's real code. Work on a copy and point services at a test database. `record` writes under its crate directory; `app record` writes under `<repo>/golang-anything-cases/` (not the crate) and `clean` does not remove that directory. `app capture` keeps only fixed metadata categories in `trace.jsonl`; `--save-cases` writes plaintext replay fixtures only for exchanges that pass the skip rules. `app shadow` logs redacted mismatches, and `--keep` stores replayable requests without credential headers.

golang-anything runs on your machine: the CLI and the MCP server send no code, recordings or results anywhere, collect no telemetry and need no account. What reaches the network is what you or your agent run — `go install`, and the package managers your original needs.

## Questions

**Can it convert my code to Go automatically?** It provides the conversion pipeline: `analyze` maps units, `record` captures original behavior, `scaffold`/`synth` create Go stubs and pure-function translations, your coding agent completes the remaining Go, and `bridge`/`check`/`gate` verify the result. It also reports blocked units and unproven behavior explicitly.

**What does "done" mean for a port?** Four things at once: every case matches, every export has at least one case, every
function with a throw path has a failing case, every export left in the original carries a reason. `gate` prints exactly those four.

**Does my code get uploaded?** No. The CLI and the MCP server send nothing anywhere, collect no telemetry and need no
account; the only things that reach the network are the `go install` you run and the package managers your original needs.

**Which languages?** All seventeen wired in parse (TypeScript/JavaScript, Python, Ruby, PHP, Java, Kotlin, C#, PowerShell, C, C++, Swift, Rust, Lua, Bash, Scala, Elixir, Go; Go is analyze-only with P1 record/scaffold groundwork, no closed gate/check loop or takeover; Scala and Elixir have record, fuzz, bench, profile and takeover) — see [Languages](#languages).

**Is this tied to another project?** No. golang-anything is an independent Go conversion toolkit; the [comparison report](docs/compare.md) is the dedicated place for the cross-project comparison.

**Does recording run my code?** Yes — `record` really executes the original. Work on a copy and point services at a test
database.

## More

Project records live under `docs/project/`: [CONTRACT.md](docs/project/CONTRACT.md), [PARITY.md](docs/project/PARITY.md), [PARITY-LEDGER.md](docs/project/PARITY-LEDGER.md), [PARITY-AUDIT.md](docs/project/PARITY-AUDIT.md), [PERF.md](docs/project/PERF.md), [RECORD.md](docs/project/RECORD.md), [ROADMAP.md](docs/project/ROADMAP.md), [EVAL.md](docs/project/EVAL.md), [FINAL.md](docs/project/FINAL.md) and [RELEASE.md](docs/project/RELEASE.md).

- **The site**: [xiaobingan.github.io/golang-anything](https://xiaobingan.github.io/golang-anything/) — the same product page, as a page.

- [docs/craft-anything.md](docs/craft-anything.md): a 405,000-line Rust project, what the tool could read of it, and the `fullmatch` trap `gate` caught.
- [docs/manual.md](docs/manual.md): the manual — a unit's whole lifecycle, taking over callers, whole apps, performance, delivery, agents, and the traps.
- [docs/rounds.md](docs/rounds.md): the development log, oldest first — what each round changed and the command that checked it.
- [RECORD.md](docs/project/RECORD.md): what was fixed and how it was found, every entry seen to fail first.
- [docs/compare.md](docs/compare.md) / [中文对比](docs/compare-zh.md): the dedicated comparison report; [PERF.md](docs/project/PERF.md) for performance numbers.
- [docs/real-projects.md](docs/real-projects.md) for real repositories; [docs/enable.md](docs/enable.md) for takeover; [docs/install.md](docs/install.md); [docs/python.md](docs/python.md).
- [ROADMAP.md](docs/project/ROADMAP.md) (what is not done and why), [CONTRACT.md](docs/project/CONTRACT.md), [CHANGELOG.md](CHANGELOG.md), [CONTRIBUTING.md](CONTRIBUTING.md), [RELEASE.md](docs/project/RELEASE.md).

## License

MIT, see [LICENSE](LICENSE). The ports and generated code in your repository are yours.

## Community

Questions and ideas in [issues](https://github.com/XiaoBinGan/golang-anything/issues). Starting out? Read one round of [docs/rounds.md](docs/rounds.md) that matches what you are doing.
