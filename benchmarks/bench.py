#!/usr/bin/env python3
"""Reproducible wall-time and peak-RSS comparison of two CLIs on one TypeScript fixture.

The timed commands are analyze, record, gate, diff, bench and fuzz. Each tool runs its own
crate and its own recording, both produced from the same `benchmarks/fixtures/ts-calc` source.
Wall time is measured around a direct subprocess with time.perf_counter_ns(). Peak RSS comes
from separate /usr/bin/time probes, so the timing wrapper is never part of a wall sample.

Only the Python standard library is used. Exit status is checked for every invocation; any
non-zero exit or timeout aborts the run instead of timing a failure.
"""
from __future__ import annotations

import argparse
import collections
import datetime as _dt
import hashlib
import json
import os
import platform
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BENCH_DIR = ROOT / "benchmarks"
FIXTURES = BENCH_DIR / "fixtures"
ANALYZE_ROOT = FIXTURES / "ts-calc"
GO_ROOT = FIXTURES / "go"
GO_CRATE_REL = Path("port-rs")
RUST_ROOT = FIXTURES / "rust"
RUST_CRATE_REL = Path("calc-rs")
GO_CRATE = GO_ROOT / GO_CRATE_REL
RUST_CRATE = RUST_ROOT / RUST_CRATE_REL
INPUTS_REL = Path("inputs.jsonl")
COMMANDS = ("analyze", "record", "gate", "diff", "bench", "fuzz")
RUST_RECORD_COUNT = 42
FUZZ_COUNT = 64
FUZZ_SEED = 1

# Files and folders made by earlier record/gate/build runs. A record copy starts without them.
COPY_IGNORE = shutil.ignore_patterns(
    ".rust-anything", ".golang-anything", "work", "target", "node_modules",
    "*.node", "__pycache__", "cases.jsonl", "*.wasm",
)


class BenchError(RuntimeError):
    """A benchmark precondition or measured invocation failed."""


def parse_peak_rss(stderr: str, platform_name: str | None = None) -> int:
    """Return peak RSS in bytes from GNU time -v or BSD/macOS time -l output."""
    name = sys.platform if platform_name is None else platform_name
    if name == "darwin":
        for line in reversed(stderr.splitlines()):
            fields = line.strip().split()
            if line.strip().endswith("maximum resident set size") and fields:
                try:
                    return int(fields[0])
                except ValueError:
                    continue
    else:
        for line in reversed(stderr.splitlines()):
            if "Maximum resident set size" in line and ":" in line:
                try:
                    return int(line.rsplit(":", 1)[1].strip()) * 1024
                except ValueError:
                    continue
    raise BenchError("no peak-RSS line found in /usr/bin/time output")


def summarize(samples: list[float]) -> dict:
    """Descriptive statistics; no significance claim is attached to them."""
    if not samples:
        return {"n": 0}
    values = [float(v) for v in samples]
    return {
        "n": len(values),
        "median": statistics.median(values),
        "min": min(values),
        "max": max(values),
        "mean": statistics.fmean(values),
        "stdev": statistics.stdev(values) if len(values) > 1 else 0.0,
    }


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def case_counts(path: Path) -> dict:
    counts: collections.Counter[str] = collections.Counter()
    with path.open(encoding="utf-8") as f:
        for line in f:
            if line.strip():
                counts[json.loads(line)["fn"]] += 1
    return {"total": sum(counts.values()), "by_function": dict(sorted(counts.items()))}


def command_text(argv: list[str], env: dict | None = None) -> str:
    try:
        r = subprocess.run(argv, capture_output=True, text=True, timeout=60, env=env)
    except (OSError, subprocess.TimeoutExpired) as exc:
        return f"unavailable ({exc})"
    text = (r.stdout or r.stderr).strip()
    return text or f"exit {r.returncode}"


def _bin(path: Path) -> str:
    return str(path)


def prepare(side: str, command: str, bins: dict[str, Path], temp_parent: Path) -> tuple[list[str], Path]:
    """Build argv/cwd. `record` works in a fresh copy with its old cases removed."""
    if side not in ("go", "rust"):
        raise ValueError(side)
    if command not in COMMANDS:
        raise ValueError(command)
    tool = bins[side]
    crate = GO_CRATE if side == "go" else RUST_CRATE

    if command == "record":
        source_root = GO_ROOT if side == "go" else RUST_ROOT
        crate_rel = GO_CRATE_REL if side == "go" else RUST_CRATE_REL
        copy_root = temp_parent / side
        shutil.copytree(source_root, copy_root, ignore=COPY_IGNORE)
        copied_crate = copy_root / crate_rel
        inputs = copy_root / INPUTS_REL
        if side == "go":
            argv = [_bin(tool), "record", "--unit", "src/calc.ts", "--inputs",
                    str(inputs), str(copied_crate)]
        else:
            argv = [_bin(tool), "record", "--count", str(RUST_RECORD_COUNT), "--inputs",
                    str(inputs), str(copied_crate)]
        return argv, ROOT

    if command == "analyze":
        return [_bin(tool), "analyze", "--json", str(ANALYZE_ROOT)], ROOT
    if command in ("gate", "diff", "bench"):
        return [_bin(tool), command, str(crate)], ROOT
    if command == "fuzz":
        if side == "go":
            return [_bin(tool), "fuzz", "--count", str(FUZZ_COUNT), "--seed",
                    str(FUZZ_SEED), str(crate)], ROOT
        return [_bin(tool), "fuzz", "--cases", str(FUZZ_COUNT), "--seed",
                str(FUZZ_SEED), str(crate)], ROOT
    raise AssertionError(command)


def _run_in_copy(side: str, command: str, bins: dict[str, Path], env: dict,
                 timeout: float, rss_probe: bool = False, capture: bool = False):
    """Run one invocation, returning wall ms (direct) or RSS bytes (time wrapper)."""
    with tempfile.TemporaryDirectory(prefix=f"ga-bench-{side}-{command}-") as td:
        temp_parent = Path(td)
        argv, cwd = prepare(side, command, bins, temp_parent)
        if rss_probe:
            flag = "-l" if sys.platform == "darwin" else "-v"
            argv = ["/usr/bin/time", flag, *argv]
        started = time.perf_counter_ns()
        try:
            proc = subprocess.run(
                argv, cwd=cwd, env=env, timeout=timeout,
                stdout=subprocess.PIPE if capture else subprocess.DEVNULL,
                stderr=subprocess.PIPE if (capture or rss_probe) else subprocess.DEVNULL,
                text=capture or rss_probe, errors="replace",
            )
        except subprocess.TimeoutExpired as exc:
            raise BenchError(f"timeout after {timeout}s: {side} {command}") from exc
        wall_ms = (time.perf_counter_ns() - started) / 1e6
        if proc.returncode != 0:
            detail = ""
            if capture:
                detail = "\n" + ((proc.stdout or "") + (proc.stderr or ""))[-1500:]
            if rss_probe and proc.stderr:
                detail += "\n" + proc.stderr[-1500:]
            raise BenchError(
                f"{side} {command} exited {proc.returncode}: {' '.join(map(str, argv))}{detail}"
            )
        result: dict = {"wall_ms": wall_ms}
        if rss_probe:
            result["rss_bytes"] = parse_peak_rss(proc.stderr)
        if capture:
            result["output_tail"] = (proc.stdout or proc.stderr or "").strip().splitlines()[-4:]
            if command == "record":
                copied_crate = temp_parent / side / (GO_CRATE_REL if side == "go" else RUST_CRATE_REL)
                result["cases"] = case_counts(copied_crate / "cases.jsonl")
        return result


def timed_invocation(side: str, command: str, bins: dict[str, Path], env: dict, timeout: float) -> float:
    return _run_in_copy(side, command, bins, env, timeout)["wall_ms"]


def rss_invocation(side: str, command: str, bins: dict[str, Path], env: dict, timeout: float) -> int:
    return _run_in_copy(side, command, bins, env, timeout, rss_probe=True)["rss_bytes"]


def preflight(side: str, command: str, bins: dict[str, Path], env: dict, timeout: float) -> dict:
    result = _run_in_copy(side, command, bins, env, timeout, capture=True)
    return {
        "exit": 0,
        "wall_ms": result["wall_ms"],
        "output_tail": result.get("output_tail", []),
        "cases": result.get("cases"),
    }


def host_info() -> dict:
    info = {
        "platform": platform.platform(),
        "system": platform.system(),
        "release": platform.release(),
        "machine": platform.machine(),
        "processor": platform.processor(),
        "cpu_count": os.cpu_count(),
        "uname": command_text(["uname", "-a"]),
        "loadavg": list(os.getloadavg()) if hasattr(os, "getloadavg") else None,
    }
    for key, argv in (
        ("cpu_brand", ["sysctl", "-n", "machdep.cpu.brand_string"]),
        ("memory_bytes", ["sysctl", "-n", "hw.memsize"]),
    ):
        value = command_text(argv)
        info[key] = value if not value.startswith("unavailable") else None
    return info


def binary_info(path: Path, version: str) -> dict:
    return {
        "path": str(path),
        "size_bytes": path.stat().st_size,
        "sha256": sha256_file(path),
        "version": version,
    }


def fixture_info() -> dict:
    def counts(root: Path, crate_rel: Path) -> dict:
        return case_counts(root / crate_rel / "cases.jsonl")

    return {
        "analyze_root": str(ANALYZE_ROOT.relative_to(ROOT)),
        "source": "src/calc.ts",
        "source_sha256": sha256_file(ANALYZE_ROOT / "src/calc.ts"),
        "inputs_sha256": sha256_file(ANALYZE_ROOT / INPUTS_REL),
        "go": {
            "root": str(GO_ROOT.relative_to(ROOT)),
            "crate": str(GO_CRATE.relative_to(ROOT)),
            "cases": counts(GO_ROOT, GO_CRATE_REL),
            "cases_sha256": sha256_file(GO_CRATE / "cases.jsonl"),
        },
        "rust": {
            "root": str(RUST_ROOT.relative_to(ROOT)),
            "crate": str(RUST_CRATE.relative_to(ROOT)),
            "cases": counts(RUST_ROOT, RUST_CRATE_REL),
            "cases_sha256": sha256_file(RUST_CRATE / "cases.jsonl"),
            "record_count": RUST_RECORD_COUNT,
        },
        "fuzz": {"count": FUZZ_COUNT, "seed": FUZZ_SEED},
    }


def markdown_report(data: dict) -> str:
    env = data["environment"]
    toolchains = env["toolchains"]
    results = data["results"]
    go_cases = data["fixtures"]["go"]["cases"]
    rust_cases = data["fixtures"]["rust"]["cases"]
    lines = [
        "# golang-anything vs rust-anything 6.3.0 — CLI baseline",
        "",
        f"Measured: {data['started_at']} → {data['finished_at']} UTC.",
        f"Host: {env['host']['platform']}; {env['host']['cpu_count']} logical CPUs; "
        f"load at start {fmt_list(env['host']['loadavg'])}.",
        f"Toolchains: {toolchains.get('go', 'n/a')}; {toolchains.get('rust_anything', 'n/a')}; "
        f"{toolchains.get('rustc', 'n/a')}; Node {toolchains.get('node', 'n/a')}.",
        "",
        "## Method",
        "",
        "Both commands run on this host against one shared TypeScript fixture copied into each "
        "tool's own crate and recording format. Every timed invocation must exit 0.",
        "",
        f"- Wall time: direct subprocess, `time.perf_counter_ns()`, stdout/stderr discarded; "
        f"{data['config']['warmups']} warmups then {data['config']['repeats']} measured runs per tool and command.",
        f"- Peak RSS: separate `/usr/bin/time {'-l' if sys.platform == 'darwin' else '-v'}` probes, "
        f"{data['config']['rss_runs']} per tool and command; bytes converted to MiB.",
        "- Order alternates between tools from run to run. `record` runs in a fresh copy with "
        "`cases.jsonl` deleted; no build or fixture copy is inside its timer.",
        "- `analyze` runs on the same pristine source root for both tools with `--json`.",
        f"- All {2 * len(data['config']['commands'])} preflight invocations exited 0 before timing. "
        "See the JSON for validation tails.",
        "",
        "## Results",
        "",
        "| command | Go wall median (ms) | Go wall min–max | Rust wall median (ms) | Rust wall min–max | Go/Rust wall | Go peak RSS (MiB) | Rust peak RSS (MiB) |",
        "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ]
    for command in data["config"]["commands"]:
        row = results[command]
        gw, rw = row["go"]["wall_ms"], row["rust"]["wall_ms"]
        gr, rr = row["go"]["rss_mib"], row["rust"]["rss_mib"]
        ratio = row["wall_ratio_go_over_rust"]
        lines.append(
            f"| {command} | {gw['median']:.2f} | {gw['min']:.2f}–{gw['max']:.2f} | "
            f"{rw['median']:.2f} | {rw['min']:.2f}–{rw['max']:.2f} | {ratio:.2f} | "
            f"{gr['median']:.1f} | {rr['median']:.1f} |"
        )
    lines += [
        "",
        "Go/Rust wall ratio is `median(golang-anything) / median(rust-anything)`. A value above 1 "
        "means golang-anything took longer on this run; no significance test is implied.",
        "",
        "## Workloads and correctness",
        "",
        f"Source: `{data['fixtures']['source']}`, SHA-256 `{data['fixtures']['source_sha256']}`; "
        f"explicit inputs SHA-256 `{data['fixtures']['inputs_sha256']}`.",
        "",
        f"- Go recording: {go_cases['total']} cases "
        f"`{go_cases['by_function']}` (default generated cases plus inputs).",
        f"- Rust recording: {rust_cases['total']} cases "
        f"`{rust_cases['by_function']}` (`record --count {RUST_RECORD_COUNT}` plus inputs).",
        f"- Fuzz: count {FUZZ_COUNT}, seed {FUZZ_SEED} for both tools (Go `--count`, Rust `--cases`).",
        f"- All {len(data['config']['commands'])} commands for both tools passed preflight with exit 0. Gate evidence is "
        "generated independently by each tool with its own default held-out checks.",
        "",
        "Preflight evidence (last line printed by each tool):",
        "",
        "| command | golang-anything | rust-anything |",
        "| --- | --- | --- |",
    ]
    for command in ("diff", "gate", "fuzz"):
        if command not in data["config"]["commands"]:
            continue
        g = data["preflight"]["go"][command]["output_tail"]
        r = data["preflight"]["rust"][command]["output_tail"]
        lines.append(
            f"| {command} | {escape_cell(g[-1] if g else '')} | {escape_cell(r[-1] if r else '')} |"
        )
    lines += [
        "",
        "## Exact gaps in this comparison",
        "",
        f"- Each tool uses its own crate, bridge and recording format. The Go recording has {go_cases['total']} cases and "
        f"the Rust recording {rust_cases['total']}, with different per-function distributions; `diff`, `gate` and `bench` "
        "therefore process slightly different case sets.",
        "- `record` uses the same source and explicit inputs, but Go's default generator has no count flag "
        f"and Rust uses `--count {RUST_RECORD_COUNT}`, chosen to bring the total close to Go's. It measured each tool's "
        "recorder plus the original Node runtime, not a matched number of internal operations.",
        "- Gate's default held-out generation, seeds, build caches and check implementations differ. "
        "Both gates are valid for their own toolchain, but a gate row is not a comparison of identical work.",
        "- Fuzz generated a different number of fresh calls per tool (shown in the preflight table above).",
        "- RSS is the peak reported for each tool invocation; it is not a sum over concurrent subprocesses. "
        "Wall time includes process startup, Node and any toolchain subprocesses, but not the harness's file copy.",
        "- One small pure-function fixture on one host. These numbers do not estimate large-repository "
        "scanning, language breadth, port quality or per-call bridge speed.",
        "",
    ]
    return "\n".join(lines)


def escape_cell(text: str) -> str:
    return text.replace("|", "\\|").replace("\n", " ")


def fmt_list(values) -> str:
    if not values:
        return "n/a"
    return ", ".join(f"{v:.2f}" for v in values)


def benchmark(args: argparse.Namespace) -> dict:
    bins = {"go": Path(args.go).expanduser().resolve(), "rust": Path(args.rust).expanduser().resolve()}
    for side, path in bins.items():
        if not path.is_file() or not os.access(path, os.X_OK):
            raise BenchError(f"--{side} is not an executable file: {path}")
    commands = tuple(c.strip() for c in args.commands.split(",") if c.strip())
    unknown = [c for c in commands if c not in COMMANDS]
    if unknown:
        raise BenchError(f"unknown command(s): {', '.join(unknown)}")
    if args.repeats < 1 or args.warmups < 0 or args.rss_runs < 0:
        raise BenchError("repeats must be >= 1; warmups and rss-runs must be >= 0")

    env = os.environ.copy()
    started = _dt.datetime.now(_dt.timezone.utc)
    load_start = list(os.getloadavg()) if hasattr(os, "getloadavg") else None
    go_version = command_text([_bin(bins["go"]), "--version"], env)
    rust_version = command_text([_bin(bins["rust"]), "--version"], env)

    data: dict = {
        "schema": "golang-anything/bench@1",
        "started_at": started.isoformat(timespec="seconds"),
        "finished_at": None,
        "label": args.label,
        "config": {
            "commands": list(commands), "warmups": args.warmups, "repeats": args.repeats,
            "rss_runs": args.rss_runs, "timeout_seconds": args.timeout,
        },
        "environment": {
            "host": host_info(),
            "toolchains": {
                "go": go_version,
                "rust_anything": rust_version,
                "rustc": command_text(["rustc", "--version"], env),
                "cargo": command_text(["cargo", "--version"], env),
                "node": command_text(["node", "--version"], env),
                "python": platform.python_version(),
            },
            "env": {k: env[k] for k in (
                "GOROOT", "GOTOOLCHAIN", "CARGO_HOME", "CARGO_TARGET_DIR",
                "CARGO_NET_OFFLINE", "PATH",
            ) if k in env},
        },
        "binaries": {
            "go": binary_info(bins["go"], go_version),
            "rust": binary_info(bins["rust"], rust_version),
        },
        "fixtures": fixture_info(),
        "preflight": {"go": {}, "rust": {}},
        "results": {},
    }

    # A clean preflight rejects a broken/missing port before spending any timed runs.
    for command in commands:
        for side in ("go", "rust"):
            data["preflight"][side][command] = preflight(side, command, bins, env, args.timeout)

    for command in commands:
        print(f"benchmarking {command}", file=sys.stderr, flush=True)
        wall = {"go": [], "rust": []}
        rss = {"go": [], "rust": []}
        for i in range(args.warmups):
            for side in (("go", "rust") if i % 2 == 0 else ("rust", "go")):
                timed_invocation(side, command, bins, env, args.timeout)
        for i in range(args.repeats):
            for side in (("go", "rust") if i % 2 == 0 else ("rust", "go")):
                wall[side].append(timed_invocation(side, command, bins, env, args.timeout))
        for i in range(args.rss_runs):
            for side in (("go", "rust") if i % 2 == 0 else ("rust", "go")):
                rss[side].append(rss_invocation(side, command, bins, env, args.timeout))
        result = {}
        for side in ("go", "rust"):
            result[side] = {
                "wall_ms": summarize(wall[side]),
                "wall_samples_ms": wall[side],
                "rss_mib": summarize([bytes_ / (1024 * 1024) for bytes_ in rss[side]]),
                "rss_samples_bytes": rss[side],
            }
        result["wall_ratio_go_over_rust"] = (
            result["go"]["wall_ms"]["median"] / result["rust"]["wall_ms"]["median"]
        )
        result["loadavg_before"] = list(os.getloadavg()) if hasattr(os, "getloadavg") else None
        result["loadavg_after"] = list(os.getloadavg()) if hasattr(os, "getloadavg") else None
        data["results"][command] = result

    data["environment"]["loadavg_start"] = load_start
    data["environment"]["loadavg_end"] = list(os.getloadavg()) if hasattr(os, "getloadavg") else None
    data["finished_at"] = _dt.datetime.now(_dt.timezone.utc).isoformat(timespec="seconds")
    return data


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default=os.environ.get("GO", str(ROOT / "bin/golang-anything")),
                        help="golang-anything binary")
    parser.add_argument("--rust", dest="rust",
                        default=os.environ.get("RUST_ANYTHING",
                                               str(ROOT / ".work/ra-target/release/rust-anything")),
                        help="rust-anything 6.3.0 binary")
    parser.add_argument("--commands", default=",".join(COMMANDS), help="comma-separated subset")
    parser.add_argument("--warmups", type=int, default=2)
    parser.add_argument("--repeats", type=int, default=7)
    parser.add_argument("--rss-runs", type=int, default=3)
    parser.add_argument("--timeout", type=float, default=600.0, help="seconds per invocation")
    parser.add_argument("--label", default="")
    parser.add_argument("--out", default=str(BENCH_DIR / "results/latest.json"))
    parser.add_argument("--report", default=None, help="Markdown path; defaults beside --out")
    args = parser.parse_args(argv)

    try:
        data = benchmark(args)
    except BenchError as exc:
        print(f"bench: {exc}", file=sys.stderr)
        return 2

    out = Path(args.out)
    report = Path(args.report) if args.report else out.with_suffix(".md")
    out.parent.mkdir(parents=True, exist_ok=True)
    report.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    report.write_text(markdown_report(data), encoding="utf-8")
    print(f"wrote {out} and {report}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
