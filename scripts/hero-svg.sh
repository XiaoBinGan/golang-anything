#!/usr/bin/env bash
# A screenshot of a real session, drawn as SVG so it can be reviewed and regenerated.
#
# Why not a PNG: a screenshot of a terminal is a picture of one machine on one day, and nobody can check it. This
# script runs the three commands, pastes **their real output** into an SVG terminal card, and writes the file the
# README shows. Re-run it and the picture changes with the tool — `git diff` on an SVG is readable, on a PNG it is not.
#
#   ./scripts/hero-svg.sh                 # writes docs/assets/readme/hero.svg
#   OUT=/tmp/hero.svg ./scripts/hero-svg.sh
set -euo pipefail

# The toolchain this machine actually has: see scripts/env.sh.
. "$(dirname "$0")/env.sh"

GO=${GO:-./bin/golang-anything}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT=${OUT:-$ROOT/docs/assets/readme/hero.svg}
CRATE=testdata/sample/port-rs

cd "$ROOT"

# The transcript: command, then what it printed. `2>&1` on purpose — a real session shows stderr too.
transcript() {
  printf '$ golang-anything analyze testdata/sample\n'
  "$GO" analyze testdata/sample 2>&1 | sed -n '1,7p'
  printf '\n$ golang-anything record --unit src/text.ts %s\n' "$CRATE"
  "$GO" record --unit src/text.ts "$CRATE" 2>&1 | tail -1
  printf '\n$ golang-anything gate %s\n' "$CRATE"
  "$GO" gate "$CRATE" 2>&1 | tail -2
}

transcript >"$OUT.txt"
# Everything the terminal shows is escaped for XML; the card is monospaced, so no other formatting is needed.
python3 - "$OUT.txt" "$OUT" <<'PY'
import html, sys

text = open(sys.argv[1], encoding='utf-8').read().rstrip('\n')
lines = text.splitlines()

# One font-size everywhere; the card grows with the number of lines rather than wrapping, because a transcript that
# wraps is a transcript you cannot copy.
SIZE, LEAD, PAD, CHROME = 15, 22, 24, 46
width = max(760, int(max(len(l) for l in lines) * SIZE * 0.62) + PAD * 2)
height = CHROME + PAD + LEAD * len(lines) + PAD

rows = []
y = CHROME + PAD + SIZE
for line in lines:
    # Green is for the tool's own verdicts and counts, nothing else: a plan header is not a success.
    if line.startswith('$ '):
        cls = 'cmd'
    elif line.startswith(('gate:', 'Recorded')) or (line[:1].isdigit() and ' cases' in line):
        cls = 'ok'
    else:
        cls = 'dim'
    rows.append(f'<text class="{cls}" x="{PAD}" y="{y}">{html.escape(line)}</text>')
    y += LEAD

svg = f'''<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="0 0 {width} {height}" role="img" aria-label="golang-anything: analyze, record and gate on the sample crate">
  <style>
    .bg {{ fill: #0d1117; }}
    .bar {{ fill: #161b22; }}
    .frame {{ fill: none; stroke: #30363d; stroke-width: 1; }}
    .title {{ fill: #8b949e; font: 12px ui-monospace, SFMono-Regular, Menlo, monospace; }}
    text {{ font: {SIZE}px ui-monospace, SFMono-Regular, Menlo, monospace; }}
    .cmd {{ fill: #58a6ff; }}
    .ok {{ fill: #3fb950; }}
    .dim {{ fill: #c9d1d9; }}
  </style>
  <rect class="bg" width="{width}" height="{height}" rx="10"/>
  <rect class="bar" width="{width}" height="{CHROME}" rx="10"/>
  <rect class="bar" y="{CHROME - 10}" width="{width}" height="10"/>
  <circle cx="20" cy="{CHROME // 2}" r="6" fill="#ff5f57"/>
  <circle cx="40" cy="{CHROME // 2}" r="6" fill="#febc2e"/>
  <circle cx="60" cy="{CHROME // 2}" r="6" fill="#28c840"/>
  <text class="title" x="{width // 2}" y="{CHROME // 2 + 4}" text-anchor="middle">golang-anything — testdata/sample</text>
  <rect class="frame" x="0.5" y="0.5" width="{width - 1}" height="{height - 1}" rx="10"/>
  {chr(10) + '  '.join(rows)}
</svg>
'''
open(sys.argv[2], 'w', encoding='utf-8').write(svg)
print('wrote %s (%d lines, %dx%d)' % (sys.argv[2], len(lines), width, height))
PY
rm -f "$OUT.txt"
