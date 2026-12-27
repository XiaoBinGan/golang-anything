#!/usr/bin/env python3
"""Alternate two golang-anything binaries on the same fuzz fixture and report wall time.

The before/after binaries share one crate and one cache state, and their order alternates
from run to run. This isolates the optimisation from Rust-tool and load-order differences in
the head-to-head harness. Only the Python standard library is used.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import platform
import statistics
import subprocess
import sys
import time
from pathlib import Path


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def summarize(values: list[float]) -> dict:
    return {
        "n": len(values),
        "median": statistics.median(values),
        "min": min(values),
        "max": max(values),
        "mean": statistics.fmean(values),
        "stdev": statistics.stdev(values) if len(values) > 1 else 0.0,
    }


def run(argv: list[str], crate: Path, capture: bool) -> tuple[float, str]:
    started = time.perf_counter_ns()
    proc = subprocess.run(
        argv,
        cwd=Path(__file__).resolve().parent.parent,
        stdout=subprocess.PIPE if capture else subprocess.DEVNULL,
        stderr=subprocess.PIPE if capture else subprocess.DEVNULL,
        text=capture,
        timeout=600,
    )
    wall = (time.perf_counter_ns() - started) / 1e6
    if proc.returncode != 0:
        detail = ((proc.stdout or "") + (proc.stderr or ""))[-2000:]
        raise SystemExit(f"command failed ({proc.returncode}): {' '.join(argv)}\n{detail}")
    tail = ""
    if capture:
        tail = (proc.stdout or proc.stderr or "").strip().splitlines()[-1] if (proc.stdout or proc.stderr or "").strip() else ""
    return wall, tail


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--after", required=True, type=Path)
    parser.add_argument("--crate", required=True, type=Path)
    parser.add_argument("--count", type=int, default=64)
    parser.add_argument("--seed", type=int, default=1)
    parser.add_argument("--warmups", type=int, default=3)
    parser.add_argument("--repeats", type=int, default=21)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()

    crate = args.crate.resolve()
    sides = {"before": args.before.resolve(), "after": args.after.resolve()}
    for side, binary in sides.items():
        if not binary.is_file():
            raise SystemExit(f"{side} binary does not exist: {binary}")

    command = ["fuzz", "--count", str(args.count), "--seed", str(args.seed), str(crate)]
    preflight = {}
    for side, binary in sides.items():
        _, tail = run([str(binary), *command], crate, capture=True)
        preflight[side] = tail

    for i in range(args.warmups):
        order = ("before", "after") if i % 2 == 0 else ("after", "before")
        for side in order:
            run([str(sides[side]), *command], crate, capture=False)

    samples: dict[str, list[float]] = {"before": [], "after": []}
    load_start = list(os.getloadavg()) if hasattr(os, "getloadavg") else None
    for i in range(args.repeats):
        order = ("before", "after") if i % 2 == 0 else ("after", "before")
        for side in order:
            wall, _ = run([str(sides[side]), *command], crate, capture=False)
            samples[side].append(wall)
    load_end = list(os.getloadavg()) if hasattr(os, "getloadavg") else None

    before = summarize(samples["before"])
    after = summarize(samples["after"])
    report = {
        "schema": "golang-anything/fuzz-ab@1",
        "measured_at_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "host": {
            "platform": platform.platform(),
            "cpu_count": os.cpu_count(),
            "load_at_start": load_start,
            "load_at_end": load_end,
        },
        "crate": str(crate),
        "command": command,
        "warmups": args.warmups,
        "repeats": args.repeats,
        "binaries": {
            side: {"path": str(binary), "size_bytes": binary.stat().st_size, "sha256": sha256(binary)}
            for side, binary in sides.items()
        },
        "preflight": preflight,
        "samples_ms": samples,
        "summary_ms": {"before": before, "after": after},
        "after_over_before_median": after["median"] / before["median"],
        "median_reduction_percent": (1 - after["median"] / before["median"]) * 100,
    }
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(report["summary_ms"], indent=2))
    print(f"median ratio after/before = {report['after_over_before_median']:.3f}")


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
