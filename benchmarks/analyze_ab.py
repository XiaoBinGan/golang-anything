#!/usr/bin/env python3
"""Paired A/B regression check for `analyze` on the fixture and the repository root.

Each side runs `analyze --json <root>` in alternating order so a load spike is shared by both
binaries. The report carries every sample, median/min, load averages, the git SHA and the
SHA-256 of both binaries. A regression is reported only when the candidate is slower on
enough interleaved pairs for an exact one-sided sign test and clears configurable relative
and absolute margins. Environment noise therefore produces "pass", not a failed build.

Exit status: 0 for pass (including "insufficient pairs"), 1 for a clear regression, 2 for a
harness or command error. Only the Python standard library is used.
"""
from __future__ import annotations

import argparse
import datetime as _dt
import hashlib
import json
import math
import os
import platform
import statistics
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BENCH_DIR = ROOT / "benchmarks"
FIXTURE_ROOT = BENCH_DIR / "fixtures" / "ts-calc"
WORKLOAD_ROOTS = {"fixture": FIXTURE_ROOT, "repo": ROOT}
SCHEMA = "golang-anything/analyze-ab@1"

DEFAULT_WARMUPS = 2
DEFAULT_PAIRS = 9
DEFAULT_MIN_PAIRS = 7
DEFAULT_REGRESSION_PCT = 20.0
DEFAULT_MIN_REGRESSION_MS = 1.0
DEFAULT_ALPHA = 0.05
DEFAULT_TIMEOUT = 120.0


class HarnessError(RuntimeError):
    """A binary could not be measured or a workload could not be validated."""


def loadavg() -> list[float] | None:
    try:
        return list(os.getloadavg())
    except (AttributeError, OSError):
        return None


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def git_state(root: Path = ROOT) -> dict:
    """Best-effort provenance; a source tarball without .git is still measurable."""
    def run(*args: str) -> subprocess.CompletedProcess[str] | None:
        try:
            return subprocess.run(
                ["git", *args], cwd=root, capture_output=True, text=True, timeout=15
            )
        except (OSError, subprocess.TimeoutExpired):
            return None

    head = run("rev-parse", "HEAD")
    status = run("status", "--porcelain", "--untracked-files=no")
    return {
        "sha": head.stdout.strip() if head and head.returncode == 0 else "unknown",
        "dirty": bool(status.stdout.strip()) if status and status.returncode == 0 else None,
    }


def binary_info(path: str | Path) -> dict:
    resolved = Path(path).expanduser().resolve()
    if not resolved.is_file() or not os.access(resolved, os.X_OK):
        raise HarnessError(f"not an executable file: {resolved}")
    return {
        "path": str(resolved),
        "size_bytes": resolved.stat().st_size,
        "sha256": sha256_file(resolved),
    }


def host_info() -> dict:
    return {
        "platform": platform.platform(),
        "machine": platform.machine(),
        "cpu_count": os.cpu_count(),
        "python": platform.python_version(),
    }


def summarize_samples(samples: list[float]) -> dict:
    """Median/min plus the spread, with the same keys as the larger benchmark report."""
    if not samples:
        return {"n": 0}
    values = [float(value) for value in samples]
    return {
        "n": len(values),
        "median_ms": statistics.median(values),
        "min_ms": min(values),
        "max_ms": max(values),
        "mean_ms": statistics.fmean(values),
        "stdev_ms": statistics.stdev(values) if len(values) > 1 else 0.0,
    }


def sign_test_p_value(paired_deltas: list[float]) -> float:
    """One-sided exact sign test for candidate - baseline > 0.

    Zero differences are ties and are left out, as in the usual sign test. The p-value is
    P(X >= wins) for X ~ Binomial(n, 0.5), so a clear regression has a small value.
    """
    diffs = [float(value) for value in paired_deltas if value != 0]
    n = len(diffs)
    if n == 0:
        return 1.0
    wins = sum(1 for value in diffs if value > 0)
    if wins == 0:
        return 1.0
    tail = sum(math.comb(n, k) for k in range(wins, n + 1))
    return tail / (1 << n)


def decide_regression(
    baseline_summary: dict,
    candidate_summary: dict,
    paired_deltas: list[float],
    *,
    regression_pct: float = DEFAULT_REGRESSION_PCT,
    min_regression_ms: float = DEFAULT_MIN_REGRESSION_MS,
    alpha: float = DEFAULT_ALPHA,
    min_pairs: int = DEFAULT_MIN_PAIRS,
) -> dict:
    """Return a conservative verdict for one workload.

    A candidate regresses only if all three hold:
      * there are at least `min_pairs` pairs and at least `min_pairs` non-tied pairs;
      * the median delta clears both the relative and absolute margins; and
      * the one-sided sign test on the paired deltas has p <= alpha.
    """
    base = float(baseline_summary.get("median_ms", 0.0))
    cand = float(candidate_summary.get("median_ms", 0.0))
    delta = cand - base
    if base > 0:
        ratio = cand / base
        delta_pct = (ratio - 1.0) * 100.0
    elif cand == 0:
        ratio = 1.0
        delta_pct = 0.0
    else:
        ratio = None
        delta_pct = None

    nonzero = [float(value) for value in paired_deltas if value != 0]
    slower = sum(1 for value in nonzero if value > 0)
    p_value = sign_test_p_value(paired_deltas)
    enough_pairs = len(paired_deltas) >= min_pairs and len(nonzero) >= min_pairs
    relative_margin = delta_pct is not None and delta_pct >= regression_pct
    absolute_margin = delta >= min_regression_ms
    significant = p_value <= alpha
    regressed = enough_pairs and relative_margin and absolute_margin and significant

    reasons: list[str] = []
    if not enough_pairs:
        reasons.append(
            f"{len(paired_deltas)} pairs ({len(nonzero)} non-tied); need at least {min_pairs}"
        )
    if not absolute_margin:
        reasons.append(
            f"median delta {delta:+.3f} ms is below the {min_regression_ms:.3f} ms floor"
        )
    if not relative_margin:
        shown = "n/a" if delta_pct is None else f"{delta_pct:+.1f}%"
        reasons.append(f"median delta {shown} is below the {regression_pct:.1f}% margin")
    if not significant:
        reasons.append(f"sign test p={p_value:.4g} is above alpha={alpha:.3g}")
    if regressed:
        reasons = [
            f"median delta {delta:+.3f} ms ({delta_pct:+.1f}%) clears "
            f"{min_regression_ms:.3f} ms and {regression_pct:.1f}%",
            f"{slower}/{len(nonzero)} pairs are slower; sign test p={p_value:.4g} <= {alpha:.3g}",
        ]

    if regressed:
        verdict = "regression"
    elif not enough_pairs:
        verdict = "insufficient"
    else:
        verdict = "pass"
    return {
        "verdict": verdict,
        "regressed": regressed,
        "median_delta_ms": delta,
        "median_ratio": ratio,
        "median_delta_pct": delta_pct,
        "pairs": len(paired_deltas),
        "nonzero_pairs": len(nonzero),
        "slower_pairs": slower,
        "sign_test_p": p_value,
        "thresholds": {
            "regression_pct": regression_pct,
            "min_regression_ms": min_regression_ms,
            "alpha": alpha,
            "min_pairs": min_pairs,
        },
        "reasons": reasons,
    }


def run_analyze(binary: Path, root: Path, timeout: float, env: dict | None = None) -> dict:
    """Run one invocation and return its wall time and validated JSON-output hash."""
    argv = [str(binary), "analyze", "--json", str(root)]
    started = time.perf_counter_ns()
    try:
        proc = subprocess.run(
            argv,
            cwd=ROOT,
            env=env,
            timeout=timeout,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
    except subprocess.TimeoutExpired as exc:
        raise HarnessError(f"timeout after {timeout}s: {' '.join(argv)}") from exc
    except OSError as exc:
        raise HarnessError(f"could not run {' '.join(argv)}: {exc}") from exc
    wall_ms = (time.perf_counter_ns() - started) / 1e6
    if proc.returncode != 0:
        detail = proc.stderr.decode("utf-8", errors="replace").strip()
        if detail:
            detail = f"\n{detail[-1500:]}"
        raise HarnessError(f"exit {proc.returncode}: {' '.join(argv)}{detail}")
    output = proc.stdout or b""
    try:
        json.loads(output)
    except (json.JSONDecodeError, UnicodeDecodeError) as exc:
        raise HarnessError(f"analyze did not print valid JSON: {' '.join(argv)}: {exc}") from exc
    return {
        "wall_ms": wall_ms,
        "output_sha256": hashlib.sha256(output).hexdigest(),
        "output_bytes": len(output),
    }


def _order(pair_index: int) -> tuple[str, str]:
    return ("baseline", "candidate") if pair_index % 2 == 0 else ("candidate", "baseline")


def measure_workload(
    name: str,
    root: Path,
    baseline: Path,
    candidate: Path,
    *,
    warmups: int,
    pairs: int,
    timeout: float,
    thresholds: dict,
    env: dict | None = None,
) -> dict:
    if not root.is_dir():
        raise HarnessError(f"workload root is not a directory: {root}")

    load_before = loadavg()
    for i in range(warmups):
        for side in _order(i):
            binary = baseline if side == "baseline" else candidate
            run_analyze(binary, root, timeout, env)

    samples = {"baseline": [], "candidate": []}
    results: dict[str, list[dict]] = {"baseline": [], "candidate": []}
    paired_deltas: list[float] = []
    for i in range(pairs):
        round_result: dict[str, dict] = {}
        for side in _order(i):
            binary = baseline if side == "baseline" else candidate
            round_result[side] = run_analyze(binary, root, timeout, env)
            results[side].append(round_result[side])
            samples[side].append(round_result[side]["wall_ms"])
        paired_deltas.append(
            round_result["candidate"]["wall_ms"] - round_result["baseline"]["wall_ms"]
        )

    load_after = loadavg()
    baseline_summary = summarize_samples(samples["baseline"])
    candidate_summary = summarize_samples(samples["candidate"])
    decision = decide_regression(
        baseline_summary,
        candidate_summary,
        paired_deltas,
        regression_pct=thresholds["regression_pct"],
        min_regression_ms=thresholds["min_regression_ms"],
        alpha=thresholds["alpha"],
        min_pairs=thresholds["min_pairs"],
    )
    output_equal = (
        bool(results["baseline"])
        and len(results["baseline"]) == len(results["candidate"])
        and all(
            baseline_run["output_sha256"] == candidate_run["output_sha256"]
            for baseline_run, candidate_run in zip(results["baseline"], results["candidate"])
        )
    )
    return {
        "root": str(root),
        "loadavg_before": load_before,
        "loadavg_after": load_after,
        "baseline": {
            **baseline_summary,
            "samples_ms": samples["baseline"],
            "output_sha256": results["baseline"][-1]["output_sha256"] if results["baseline"] else None,
            "output_bytes": results["baseline"][-1]["output_bytes"] if results["baseline"] else None,
        },
        "candidate": {
            **candidate_summary,
            "samples_ms": samples["candidate"],
            "output_sha256": results["candidate"][-1]["output_sha256"] if results["candidate"] else None,
            "output_bytes": results["candidate"][-1]["output_bytes"] if results["candidate"] else None,
        },
        "paired_deltas_ms": paired_deltas,
        "output_equal": output_equal,
        "decision": decision,
    }


def run_ab(
    *,
    baseline: str | Path,
    candidate: str | Path,
    workloads: list[str] | tuple[str, ...] = ("fixture", "repo"),
    warmups: int = DEFAULT_WARMUPS,
    pairs: int = DEFAULT_PAIRS,
    timeout: float = DEFAULT_TIMEOUT,
    regression_pct: float = DEFAULT_REGRESSION_PCT,
    min_regression_ms: float = DEFAULT_MIN_REGRESSION_MS,
    alpha: float = DEFAULT_ALPHA,
    min_pairs: int = DEFAULT_MIN_PAIRS,
    label: str = "",
    env: dict | None = None,
) -> dict:
    unknown = [name for name in workloads if name not in WORKLOAD_ROOTS]
    if unknown:
        raise HarnessError(f"unknown workload(s): {', '.join(unknown)}")
    if not workloads:
        raise HarnessError("at least one workload is required")
    if warmups < 0 or pairs < 1:
        raise HarnessError("warmups must be >= 0 and pairs must be >= 1")
    if timeout <= 0:
        raise HarnessError("timeout must be > 0")
    if min_pairs < 1:
        raise HarnessError("min-pairs must be >= 1")
    if regression_pct < 0 or min_regression_ms < 0:
        raise HarnessError("regression margins must be >= 0")
    if not 0 < alpha < 1:
        raise HarnessError("alpha must be between 0 and 1")

    baseline_path = Path(baseline).expanduser().resolve()
    candidate_path = Path(candidate).expanduser().resolve()
    baseline_info = binary_info(baseline_path)
    candidate_info = binary_info(candidate_path)
    env = os.environ.copy() if env is None else env
    started = _dt.datetime.now(_dt.timezone.utc)
    load_start = loadavg()
    thresholds = {
        "regression_pct": float(regression_pct),
        "min_regression_ms": float(min_regression_ms),
        "alpha": float(alpha),
        "min_pairs": int(min_pairs),
    }

    report: dict = {
        "schema": SCHEMA,
        "label": label,
        "started_at": started.isoformat(timespec="seconds"),
        "finished_at": None,
        "git": git_state(),
        "environment": {
            "host": host_info(),
            "loadavg_start": load_start,
            "loadavg_end": None,
        },
        "binaries": {
            "baseline": baseline_info,
            "candidate": candidate_info,
            "same_binary": baseline_info["sha256"] == candidate_info["sha256"],
        },
        "config": {
            "workloads": list(workloads),
            "warmups": warmups,
            "pairs": pairs,
            "timeout_seconds": timeout,
            **thresholds,
        },
        "workloads": {},
    }

    for name in workloads:
        print(f"measuring analyze workload {name}", file=sys.stderr, flush=True)
        report["workloads"][name] = measure_workload(
            name,
            WORKLOAD_ROOTS[name],
            baseline_path,
            candidate_path,
            warmups=warmups,
            pairs=pairs,
            timeout=timeout,
            thresholds=thresholds,
            env=env,
        )

    decisions = [item["decision"] for item in report["workloads"].values()]
    if any(item["regressed"] for item in decisions):
        status = "regression"
    elif all(item["verdict"] == "insufficient" for item in decisions):
        status = "insufficient"
    else:
        status = "pass"
    report["decision"] = {
        "status": status,
        "regressed": status == "regression",
        "thresholds": thresholds,
    }
    report["environment"]["loadavg_end"] = loadavg()
    report["finished_at"] = _dt.datetime.now(_dt.timezone.utc).isoformat(timespec="seconds")
    return report


def text_report(report: dict) -> str:
    decision = report["decision"]
    git = report["git"]
    lines = [
        f"analyze A/B regression check: {decision['status'].upper()}",
        f"git: {git['sha']}" + (" (dirty)" if git.get("dirty") else ""),
        f"baseline: {report['binaries']['baseline']['path']} "
        f"sha256={report['binaries']['baseline']['sha256']}",
        f"candidate: {report['binaries']['candidate']['path']} "
        f"sha256={report['binaries']['candidate']['sha256']}",
    ]
    if report["binaries"]["same_binary"]:
        lines.append("note: baseline and candidate have the same binary hash")
    for name, workload in report["workloads"].items():
        b = workload["baseline"]
        c = workload["candidate"]
        d = workload["decision"]
        before = workload["loadavg_before"]
        after = workload["loadavg_after"]
        load_text = (
            f"{before[0]:.2f} -> {after[0]:.2f}"
            if before and after
            else "n/a"
        )
        lines += [
            "",
            f"{name} ({workload['root']}): {d['verdict'].upper()}",
            f"  baseline  median {b['median_ms']:.3f} ms  min {b['min_ms']:.3f} ms  "
            f"n={b['n']}",
            f"  candidate median {c['median_ms']:.3f} ms  min {c['min_ms']:.3f} ms  "
            f"n={c['n']}",
            f"  delta {d['median_delta_ms']:+.3f} ms ({d['median_delta_pct']:+.1f}%)  "
            f"paired slower {d['slower_pairs']}/{d['nonzero_pairs']}  "
            f"sign p={d['sign_test_p']:.4g}  load1 {load_text}",
        ]
        for reason in d["reasons"]:
            lines.append(f"  reason: {reason}")
        if not workload["output_equal"]:
            lines.append("  note: the two binaries produced different analyze JSON output")
    return "\n".join(lines)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument(
        "--baseline",
        default=os.environ.get("ANALYZE_BASELINE"),
        help="the known-good analyze binary (or $ANALYZE_BASELINE)",
    )
    parser.add_argument(
        "--candidate",
        default=os.environ.get("ANALYZE_CANDIDATE", str(ROOT / "bin/golang-anything-analyze")),
        help="the analyze binary under test (default: bin/golang-anything-analyze)",
    )
    parser.add_argument(
        "--workloads",
        default="fixture,repo",
        help="comma-separated subset: fixture (benchmarks/fixtures/ts-calc), repo (this root)",
    )
    parser.add_argument("--warmups", type=int, default=DEFAULT_WARMUPS,
                        help="untimed warmup rounds per binary and workload")
    parser.add_argument("--pairs", type=int, default=DEFAULT_PAIRS,
                        help="interleaved A/B pairs per workload")
    parser.add_argument("--timeout", type=float, default=DEFAULT_TIMEOUT,
                        help="seconds per invocation")
    parser.add_argument("--regression-pct", type=float, default=DEFAULT_REGRESSION_PCT,
                        help="relative median-delta margin that must also be cleared")
    parser.add_argument("--min-regression-ms", type=float, default=DEFAULT_MIN_REGRESSION_MS,
                        help="absolute median-delta floor in milliseconds")
    parser.add_argument("--alpha", type=float, default=DEFAULT_ALPHA,
                        help="one-sided sign-test significance level")
    parser.add_argument("--min-pairs", type=int, default=DEFAULT_MIN_PAIRS,
                        help="minimum pairs/non-tied pairs before a regression can fail")
    parser.add_argument("--label", default="", help="free-form label stored in the report")
    parser.add_argument("--out", default="", help="write the JSON report to this path")
    parser.add_argument("--json", action="store_true", help="print JSON instead of the text summary")
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if not args.baseline:
        parser.error("--baseline is required (or set ANALYZE_BASELINE)")
    workloads = [name.strip() for name in args.workloads.split(",") if name.strip()]
    try:
        report = run_ab(
            baseline=args.baseline,
            candidate=args.candidate,
            workloads=workloads,
            warmups=args.warmups,
            pairs=args.pairs,
            timeout=args.timeout,
            regression_pct=args.regression_pct,
            min_regression_ms=args.min_regression_ms,
            alpha=args.alpha,
            min_pairs=args.min_pairs,
            label=args.label,
        )
    except HarnessError as exc:
        print(f"analyze-ab: {exc}", file=sys.stderr)
        return 2

    if args.out:
        out = Path(args.out).expanduser()
        out.parent.mkdir(parents=True, exist_ok=True)
        out.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print(text_report(report))
    return 1 if report["decision"]["regressed"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
