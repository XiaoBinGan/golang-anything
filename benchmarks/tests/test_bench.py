import importlib.util
import tempfile
import unittest
from pathlib import Path

BENCH = Path(__file__).resolve().parents[1] / "bench.py"
spec = importlib.util.spec_from_file_location("ga_bench", BENCH)
bench = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bench)


class StatsTests(unittest.TestCase):
    def test_summarize_uses_median_and_spread(self):
        s = bench.summarize([10.0, 12.0, 14.0])
        self.assertEqual(s["n"], 3)
        self.assertEqual(s["median"], 12.0)
        self.assertEqual(s["min"], 10.0)
        self.assertEqual(s["max"], 14.0)

    def test_empty_summary(self):
        self.assertEqual(bench.summarize([]), {"n": 0})

    def test_parse_macos_rss_bytes(self):
        text = "        0.02 real\n   123456789  maximum resident set size\n"
        self.assertEqual(bench.parse_peak_rss(text, "darwin"), 123456789)

    def test_parse_linux_rss_kbytes(self):
        text = "\tMaximum resident set size (kbytes): 4096\n"
        self.assertEqual(bench.parse_peak_rss(text, "linux"), 4096 * 1024)

    def test_parse_rss_missing_line_fails(self):
        with self.assertRaises(bench.BenchError):
            bench.parse_peak_rss("no stats here", "darwin")


class CommandShapeTests(unittest.TestCase):
    def test_record_uses_fresh_copy(self):
        with tempfile.TemporaryDirectory() as td:
            argv, _ = bench.prepare(
                "go", "record", {"go": Path("/bin/echo"), "rust": Path("/bin/echo")}, Path(td)
            )
            # The copied root is created before the command runs; the old cases file is not copied.
            crate = Path(td) / "go" / "port-rs"
            self.assertTrue((crate / "port.go").is_file())
            self.assertFalse((crate / "cases.jsonl").exists())
            self.assertIn("--inputs", argv)
            self.assertEqual(argv[0], "/bin/echo")

    def test_rust_record_count_and_fuzz_flags(self):
        with tempfile.TemporaryDirectory() as td:
            bins = {"go": Path("/bin/echo"), "rust": Path("/bin/echo")}
            record, _ = bench.prepare("rust", "record", bins, Path(td) / "rec")
            self.assertIn("--count", record)
            self.assertEqual(record[record.index("--count") + 1], str(bench.RUST_RECORD_COUNT))
            fuzz, _ = bench.prepare("rust", "fuzz", bins, Path(td) / "fuzz")
            self.assertIn("--cases", fuzz)
            go_fuzz, _ = bench.prepare("go", "fuzz", bins, Path(td) / "gfuzz")
            self.assertIn("--count", go_fuzz)

    def test_analyze_is_the_same_root_for_both(self):
        with tempfile.TemporaryDirectory() as td:
            bins = {"go": Path("/bin/echo"), "rust": Path("/bin/echo")}
            a, _ = bench.prepare("go", "analyze", bins, Path(td))
            b, _ = bench.prepare("rust", "analyze", bins, Path(td))
            self.assertEqual(a[-1], b[-1])
            self.assertEqual(a[-1], str(bench.ANALYZE_ROOT))


if __name__ == "__main__":
    unittest.main()
