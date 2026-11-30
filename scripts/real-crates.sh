#!/usr/bin/env bash
# Which of the committed crates come from a real repository, and from which unit. Derived from each crate's manifest, because a list written by hand is
# what said "TypeScript/Java/JavaScript" when all five units were `.ts`.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
printf '%-24s %-10s %s\n' crate language unit
for m in "$ROOT"/testdata/realworld*/go-ports/*/golang-anything.json; do
    [ -f "$m" ] || continue
    python3 - "$m" <<'PY'
import json, os, sys
m = json.load(open(sys.argv[1]))
unit = m.get('unit', '')
crate = os.path.basename(os.path.dirname(sys.argv[1]))
ext = os.path.splitext(unit)[1].lstrip('.') or '?'
lang = {'ts': 'typescript', 'js': 'javascript',
        'py': 'python', 'rb': 'ruby', 'php': 'php', 'java': 'java', 'kt': 'kotlin', 'cs': 'csharp', 'ps1': 'powershell',
        'c': 'c', 'cc': 'c++', 'cpp': 'c++'}.get(ext, ext)
print('%-24s %-10s %s' % (crate, lang, unit))
PY
done | sort
