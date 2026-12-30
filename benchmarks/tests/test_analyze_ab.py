import contextlib
import importlib.util
import io
import json
import os
import tempfile
import unittest
from pathlib import Path

HARNESS = Path(__file__).resolve().parents[1] / "analyze_ab.py"
spec = importlib.util.spec_from_file_location("ga_analyze_ab", HARNESS)
analyze_ab = importlib.util.module_from_spec(spec)
spec.loader.exec_module(analyze_ab)

FAKE = """#!/usr/bin/env python3
import json
import sys
import time

if sys.argv[1:] [:2] != ["analyze", "--json"]:
    raise SystemExit("unexpected argv: %r" % (sys.argv[1:],))
time.sleep({sleep_seconds})
print(json.dumps({{"ok": True}}))
"""


def fake_binary(directory: Path, name: str, sleep_seconds: float) -> Path:
    path = directory / name
    path.write_text(FAKE.format(sleep_seconds=sleep_seconds), encoding="utf-8")
    path.chmod(0o755)
    return path


def run_cli(baseline: Path, candidate: Path, out: Path, *extra: str) -> tuple[int, dict]:
    stdout = io.StringIO()
    argv = [
        "--baseline", str(baseline),
        "--candidate", str(candidate),
        "--workloads", "fixture",
        "--warmups", "0",
        "--pairs", "9",
        "--out", str(out),
        *extra,
    ]
    with contextlib.redirect_stdout(stdout):
        code = analyze_ab.main(argv)
    return code, json.loads(out.read_text(encoding="utf-8"))


class AnalyzeABTests(unittest.TestCase):
    def test_fake_commands_report_regression_and_parsed_metrics(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            baseline = fake_binary(root, "baseline", 0.0)
            candidate = fake_binary(root, "candidate", 0.045)
            code, report = run_cli(baseline, candidate, root / "report.json")

        self.assertEqual(code, 1)
        self.assertTrue(report["decision"]["regressed"])
        self.assertEqual(report["decision"]["status"], "regression")
        workload = report["workloads"]["fixture"]
        self.assertEqual(workload["baseline"]["n"], 9)
        self.assertEqual(workload["candidate"]["n"], 9)
        self.assertGreater(workload["candidate"]["median_ms"], workload["baseline"]["median_ms"])
        self.assertGreater(workload["candidate"]["min_ms"], 0.0)
        self.assertEqual(len(workload["candidate"]["samples_ms"]), 9)
        self.assertTrue(workload["decision"]["regressed"])
        self.assertLess(workload["decision"]["sign_test_p"], 0.05)
        self.assertIsNotNone(workload["loadavg_before"])
        self.assertIsNotNone(workload["loadavg_after"])
        self.assertTrue(workload["output_equal"])
        self.assertIn("git", report)
        self.assertTrue(report["git"]["sha"])
        self.assertEqual(len(report["binaries"]["baseline"]["sha256"]), 64)
        self.assertEqual(len(report["binaries"]["candidate"]["sha256"]), 64)
        self.assertFalse(report["binaries"]["same_binary"])

    def test_fake_commands_do_not_fail_when_candidate_is_faster(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            baseline = fake_binary(root, "baseline", 0.045)
            candidate = fake_binary(root, "candidate", 0.0)
            code, report = run_cli(baseline, candidate, root / "report.json")

        self.assertEqual(code, 0)
        self.assertFalse(report["decision"]["regressed"])
        self.assertEqual(report["decision"]["status"], "pass")
        self.assertEqual(report["workloads"]["fixture"]["decision"]["verdict"], "pass")

    def test_bad_analyze_json_is_a_harness_error(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            binary = root / "bad"
            binary.write_text(
                "#!/usr/bin/env python3\nprint('not json')\n", encoding="utf-8"
            )
            binary.chmod(0o755)
            with self.assertRaises(analyze_ab.HarnessError):
                analyze_ab.run_analyze(binary, analyze_ab.FIXTURE_ROOT, 5.0)

    def test_summarize_samples_reports_median_and_min(self):
        summary = analyze_ab.summarize_samples([9.0, 5.0, 7.0, 11.0])
        self.assertEqual(summary["n"], 4)
        self.assertEqual(summary["median_ms"], 8.0)
        self.assertEqual(summary["min_ms"], 5.0)
        self.assertEqual(summary["max_ms"], 11.0)

    def test_relative_margin_prevents_a_noisy_regression(self):
        baseline = analyze_ab.summarize_samples([10.0] * 7)
        candidate = analyze_ab.summarize_samples([11.0] * 7)
        decision = analyze_ab.decide_regression(
            baseline, candidate, [1.0] * 7, regression_pct=20.0, min_regression_ms=1.0
        )
        self.assertFalse(decision["regressed"])
        self.assertEqual(decision["verdict"], "pass")
        self.assertTrue(any("20.0%" in reason for reason in decision["reasons"]))

    def test_too_few_pairs_are_insufficient_not_a_failure(self):
        baseline = analyze_ab.summarize_samples([10.0] * 3)
        candidate = analyze_ab.summarize_samples([40.0] * 3)
        decision = analyze_ab.decide_regression(
            baseline, candidate, [30.0] * 3, min_pairs=7
        )
        self.assertFalse(decision["regressed"])
        self.assertEqual(decision["verdict"], "insufficient")


if __name__ == "__main__":
    unittest.main()
