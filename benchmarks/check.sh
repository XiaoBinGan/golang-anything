#!/usr/bin/env bash
# Fast hygiene checks for the benchmark harness and its fixtures.
set -euo pipefail
cd "$(dirname "$0")/.."

# Bash syntax for every benchmark shell script.
while IFS= read -r -d '' file; do
  bash -n "$file"
done < <(find benchmarks -type f -name '*.sh' -print0)

# Python byte-compile and unit tests (standard library only).
python3 -m py_compile benchmarks/bench.py benchmarks/analyze_ab.py \
  benchmarks/tests/test_bench.py benchmarks/tests/test_analyze_ab.py
python3 -m unittest discover -s benchmarks/tests -p 'test_*.py'

# Human-maintained Go fixtures must be gofmt-clean. The two generated drivers below are
# byte-compared against the bridge/bench templates by `gate`; gofmt would make them stale.
unformatted="$(find benchmarks -type f -name '*.go' \
  ! -path '*/cmd/gobench/*' ! -path '*/cmd/portctl/*' -print0 | xargs -0 gofmt -l)"
if [ -n "$unformatted" ]; then
  echo "gofmt wants to change:" >&2
  echo "$unformatted" >&2
  exit 1
fi

echo "benchmark checks passed"
