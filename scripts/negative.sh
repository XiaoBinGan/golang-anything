#!/usr/bin/env bash
# The checks can fail. Every script in this folder that reports a verdict is run once against a known
# break, and must come back non-zero; a check that cannot fail is decoration.
#
# This is slow and it breaks things on purpose, so it is not part of `make check`: it is the reason to
# believe `make check`.
#
# The numbers are historical, not sorted: a control keeps the number it got when it was added, and new ones are appended (8b–8g sit next to control 8
# because they extend it). Gaps — 16, 17, 18, 20, 28, 29 — are controls that were replaced or merged, and the documents reference numbers that exist
# (`对照 22`, `对照 30/31`), which is why nothing is renumbered.
# Its backups live in `$NEG`, a directory of its own per run under `$TMPDIR`; `KEEP=1 ./scripts/negative.sh` leaves it behind when a control fails and you want to see what it
# restored.
set -uo pipefail

# The toolchain this machine actually has: see scripts/env.sh.
. "$(dirname "$0")/env.sh"

# Every backup this suite makes lives in one directory that is unique per run. They used to be `${NEG}/negative-*`, which is a hazard in two ways: two runs at once (another
# session on the same tree) overwrite each other's backups, and a leftover from a crashed run "restores" a file that is no longer the one it copied.
NEG=$(mktemp -d "${TMPDIR:-/tmp}/negative.XXXXXX") || { echo "negative: cannot make a work directory" >&2; exit 2; }
trap '[ "${KEEP:-}" = "1" ] || rm -rf "$NEG"' EXIT

GO=${GO:-./bin/golang-anything}
# Absolute: several controls cd into a temporary crate, and a relative path stops resolving there. A control
# that "passes" with exit 127 is a control that never ran.
case "$GO" in
  /*) ;;
  *) GO=$(cd "$(dirname "$GO")" && pwd)/$(basename "$GO") ;;
esac
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

failures=0
controls=0
# expect_ok is for a line that asserts a refusal: it passes when the check fires. Written this way because
# "the rule still refuses this" is itself a claim that can stop being true.
expect_ok() {
  local what="$1"
  local status="$2"
  if [ "$status" -eq 0 ]; then
    printf 'ok    %s\n' "$what"
  else
    printf 'FAIL  %s stopped holding\n' "$what"
    failures=$((failures + 1))
  fi
}

expect_fail() {
  local what="$1"
  local status="$2"
  controls=$((controls + 1))
  if [ "$status" -ne 0 ]; then
    printf 'ok    %s (exit %s)\n' "$what" "$status"
  else
    printf 'FAIL  %s exited 0 on a known break\n' "$what"
    failures=$((failures + 1))
  fi
}

# 1. matrix: a port that answers its input unchanged must not pass the table.
crate=testdata/realworld5/go-ports/jp-go
cp "$crate/port.go" ${NEG}/negative-port.go
python3 - "$crate/port.go" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1"), nil',
              '_ = strings.TrimSpace\n\treturn token, nil')
open(p, 'w').write(s)
PY
CRATES="$crate" ./scripts/matrix.sh >/dev/null 2>&1
expect_fail "matrix rejects a broken port" $?
cp ${NEG}/negative-port.go "$crate/port.go"

# 2. contract: a second copy of a shared implementation must be reported.
cp internal/shadow/shadow.go ${NEG}/negative-shadow.go
printf '\nfunc canonCopy(v any) any { return v }\n' >> internal/shadow/shadow.go
sed -i '' 's|%JSWIRE_CANON%|const canon = v => v|' internal/shadow/shadow.go
./scripts/contract.sh >/dev/null 2>&1
expect_fail "contract notices a copy of the wire" $?
cp ${NEG}/negative-shadow.go internal/shadow/shadow.go

# 3. evidence: a crate that no longer gates must fail a claim.
cp "$crate/cases.jsonl" ${NEG}/negative-cases.jsonl
printf '{"fn":"jsonPointerTokens","args":["/a/b"],"ok":["wrong"]}\n' >> "$crate/cases.jsonl"
./scripts/evidence.sh >/dev/null 2>&1
expect_fail "evidence notices a case that does not hold" $?
cp ${NEG}/negative-cases.jsonl "$crate/cases.jsonl"

# 4. the bridge's encode: a wrapper that drops -0 must fail check while gate rejects it as a stale
#    generated file (gate no longer trusts an edited index.cjs even though gate itself uses the driver).
crate=testdata/markers/go-ports/markers-go
cp "$crate/index.cjs" ${NEG}/negative-index.cjs
sed -i '' "s|if (Object.is(v, -0)) return { \$number: '-0' }||" "$crate/index.cjs"
"$GO" gate "$crate" >${NEG}/negative-index-gate.err 2>&1
expect_fail "gate rejects a modified index.cjs as a stale generated file" $?
grep -q 'stale generated file' ${NEG}/negative-index-gate.err ||
  { printf 'FAIL  gate did not name stale index.cjs: %s\n' "$(tail -1 ${NEG}/negative-index-gate.err)"; failures=$((failures + 1)); }
"$GO" check "$crate" >/dev/null 2>&1
expect_fail "check notices a bridge that drops -0" $?
cp ${NEG}/negative-index.cjs "$crate/index.cjs"

# 5. the driver's mark: answering 0 where the original answered -0 must fail gate.
cp "$crate/cmd/godriver/main.go" ${NEG}/negative-driver.go
sed -i '' 's|return map\[string\]any{"\$number": "-0"}|return 0.0|' "$crate/cmd/godriver/main.go"
"$GO" gate "$crate" >/dev/null 2>&1
expect_fail "gate notices a driver that loses the sign of zero" $?
cp ${NEG}/negative-driver.go "$crate/cmd/godriver/main.go"

# 6. the three bridges, each broken on its own: allbridges.mjs must notice every one of them. A bridge
#    nothing tests is a bridge that works until it does not.
crate=testdata/markers/go-ports/markers-go
"$GO" bridge "$crate" >/dev/null 2>&1
"$GO" wasm "$crate" >/dev/null 2>&1
"$GO" build "$crate" >/dev/null 2>&1
"$GO" build --fast "$crate" >/dev/null 2>&1

cp "$crate/index.wasm.mjs" ${NEG}/negative-wasm.mjs
sed -i '' "s|if (Object.is(v, -0)) return { \$number: '-0' }||" "$crate/index.wasm.mjs"
node scripts/allbridges.mjs "$crate" >/dev/null 2>&1
expect_fail "allbridges notices a wasm wrapper that drops -0" $?
cp ${NEG}/negative-wasm.mjs "$crate/index.wasm.mjs"

cp "$crate/cmd/portctl/main.go" ${NEG}/negative-portctl.go
sed -i '' 's|port.Answer(req.Name, req.Args)|port.Answer(req.Name, nil)|' "$crate/cmd/portctl/main.go"
"$GO" build "$crate" >/dev/null 2>&1
node scripts/allbridges.mjs "$crate" >/dev/null 2>&1
expect_fail "allbridges notices a pipe that answers without arguments" $?
cp ${NEG}/negative-portctl.go "$crate/cmd/portctl/main.go"
"$GO" build "$crate" >/dev/null 2>&1

cp "$crate/answer.go" ${NEG}/negative-answer.go
sed -i '' 's|return map\[string\]any{"\$number": "-0"}|return 0.0|' "$crate/answer.go"
"$GO" build --fast "$crate" >/dev/null 2>&1
node scripts/allbridges.mjs "$crate" >/dev/null 2>&1
expect_fail "allbridges notices an addon that loses the sign of zero" $?
cp ${NEG}/negative-answer.go "$crate/answer.go"
# The addon carries the compiled copy of answer.go: rebuilding is part of putting the crate back, and a
# control that forgets it reports its own leftover as a failure of the check.
"$GO" build --fast "$crate" >/dev/null 2>&1
node scripts/allbridges.mjs "$crate" >/dev/null 2>&1 || { printf 'FAIL  allbridges does not recover\n'; failures=$((failures + 1)); }

# 7. shadow: an answer that differs must be recorded and reported, and a port that stopped raising must
#    be recorded too. shadow is the only check that sees live values, so it is the only one that could
#    notice a break in what a caller passes in.
jp=testdata/realworld5/go-ports/jp-go
cp "$jp/port.go" ${NEG}/negative-jp.go
python3 - "$jp/port.go" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1"), nil',
              '_ = strings.TrimSpace\n\treturn token, nil')
open(p, 'w').write(s)
PY
"$GO" build --fast "$jp" >/dev/null 2>&1
"$GO" shadow "$jp" >/dev/null 2>&1
rm -f "$jp/shadow.jsonl"
node -e 'require(process.argv[1] + "/shadow.cjs").escapeJsonPointerToken("a/b")' "$(pwd)/$jp" >/dev/null 2>&1
"$GO" shadow-report "$jp" >/dev/null 2>&1
expect_fail "shadow-report reports an answer that differs" $?
cp ${NEG}/negative-jp.go "$jp/port.go"
"$GO" build --fast "$jp" >/dev/null 2>&1
rm -f "$jp/shadow.jsonl"

jadx=testdata/realworld4/go-ports/jadx-go
cp "$jadx/port.go" ${NEG}/negative-jadx.go
python3 - "$jadx/port.go" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace("""if signal, ok := args[0].(AbortSignal); ok && signal.Aborted {
		return nil, ErrJadxInterrupted
	}""", """if signal, ok := args[0].(AbortSignal); ok && signal.Aborted && false {
		return nil, ErrJadxInterrupted
	}""")
open(p, 'w').write(s)
PY
"$GO" build --fast "$jadx" >/dev/null 2>&1
"$GO" shadow "$jadx" >/dev/null 2>&1
rm -f "$jadx/shadow.jsonl"
node --experimental-transform-types --no-warnings=ExperimentalWarning -e '
const shr = require(process.argv[1] + "/shadow.cjs")
const stop = () => { const c = new AbortController(); c.abort(new Error("x")); return c.signal }
try { shr.throwIfJadxInterrupted(stop()) } catch {}
' "$(pwd)/$jadx" >/dev/null 2>&1
"$GO" shadow-report "$jadx" >/dev/null 2>&1
expect_fail "shadow-report reports a throw the port stopped making" $?
cp ${NEG}/negative-jadx.go "$jadx/port.go"
"$GO" build --fast "$jadx" >/dev/null 2>&1
rm -f "$jadx/shadow.jsonl"

# 8. the documents: a command that --help prints and README does not name must be reported. A doc is a
#    claim, and an out-of-date one is the cheapest lie a project can tell.
cp README.md ${NEG}/negative-readme.md
python3 - README.md <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('`shadow-report`', 'shadow-report')
open(p, 'w').write(s)
PY
./scripts/doccheck.sh >/dev/null 2>&1
expect_fail "doccheck notices a command missing from README" $?
cp ${NEG}/negative-readme.md README.md

# 8b. Rules 19 and 20 watch the tables against the code, and a control that only deletes a backtick does not prove them:
#     take the takeover mark off one language and expect doccheck to name that table. The Chinese table lives on the
#     Chinese page since the root README became English, so the control edits the file that holds it.
TABLE_PAGE=docs/readme/README_zh.md
cp "$TABLE_PAGE" ${NEG}/negative-readme-table.md
python3 - "$TABLE_PAGE" <<'PYT'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('| PowerShell | Tested | 有（重新定义同名函数） |', '| PowerShell | Tested | — |', 1)
open(p, 'w').write(s)
PYT
./scripts/doccheck.sh >${NEG}/negative-table.txt 2>&1
expect_fail "doccheck notices a takeover mark removed from README's table" $?
grep -q "marked as taking over" ${NEG}/negative-table.txt ||
  { printf 'FAIL  the refusal does not say what changed: %s\n' "$(grep -m1 FAIL ${NEG}/negative-table.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-readme-table.md "$TABLE_PAGE"

# 8c. Rule 18 exists because the same gofmt line lived in three places; the control puts a copy back and expects doccheck to name the file.
cp scripts/hooks/pre-push ${NEG}/negative-hook.sh
printf '\nfmt=$(gofmt -l .)\n' >> scripts/hooks/pre-push
./scripts/doccheck.sh >${NEG}/negative-gofmt.txt 2>&1
expect_fail "doccheck notices a second gofmt implementation" $?
grep -q "gofmt is also written in" ${NEG}/negative-gofmt.txt ||
  { printf 'FAIL  the refusal does not name the file: %s\n' "$(grep -m1 FAIL ${NEG}/negative-gofmt.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-hook.sh scripts/hooks/pre-push
chmod +x scripts/hooks/pre-push

# 8d. Rule 21 asks whether the 命令 section names every command in `--help`. The control renames one command inside that section only, which is what a
#     half-updated table looks like, and expects the refusal to name it.
cp README.md ${NEG}/negative-readme-cmds.md
STATS_KEEP=1 python3 - README.md <<'PYU'
import sys, re
p = sys.argv[1]
s = open(p).read()
# The section heading is `## Commands` in the English root README and `## 命令` in the Chinese page; the control
# follows whichever the file has, so the check still proves the table rule after the swap.
for head in ('## Commands', '## 命令'):
    if head in s:
        i = s.index(head)
        j = s.index('\n## ', i + 1)
        sec = re.sub(r'(?<![a-z-])analyze(?![a-z-])', 'plumb', s[i:j])
        s = s[:i] + sec + s[j:]
        break
else:
    raise SystemExit('no command section')
open(p, 'w').write(s)
PYU
./scripts/doccheck.sh >${NEG}/negative-cmdtable.txt 2>&1
expect_fail "doccheck notices a command renamed out of README's table" $?
grep -q "does not name: analyze" ${NEG}/negative-cmdtable.txt ||
  { printf 'FAIL  the refusal does not name analyze: %s\n' "$(grep -m1 FAIL ${NEG}/negative-cmdtable.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-readme-cmds.md README.md

# 8e. Rule 35 exists because a README can quietly stop being a product page: the 1543-line log left 343 lines on the
#     floor when it moved, and nothing noticed. The control renames one section heading and expects rule 35 to name it.
cp README.md ${NEG}/negative-readme-skeleton.md
python3 - README.md <<'PYV'
import sys
p = sys.argv[1]
s = open(p).read()
# The root README is English since the swap; the Chinese page keeps `## 结果`. Rename whichever heading the file has,
# and keep the expected message in step with it (rule 35 reports the Chinese name of the missing section).
for head, broken in (('## Results', '## Results（old）'), ('## 结果', '## 结果（原）')):
    if head in s:
        s = s.replace(head, broken, 1)
        break
open(p, 'w').write(s)
PYV
./scripts/doccheck.sh >${NEG}/negative-skeleton.txt 2>&1
expect_fail "doccheck notices README losing a section a reader arrives for" $?
grep -q "README is missing: 结果" ${NEG}/negative-skeleton.txt ||
  { printf 'FAIL  the refusal does not name 结果: %s\n' "$(grep -m1 FAIL ${NEG}/negative-skeleton.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-readme-skeleton.md README.md

# 8f. Rule 36 exists because the roadmap language list lives in three places (the map behind `analyze`, ROADMAP §6 and
#     the README's Planned rows) and wiring one means editing all three. The control deletes one entry from the map and
#     expects the refusal to name both halves of the disagreement.
cp internal/analyze/planned.go ${NEG}/negative-planned.go
python3 - internal/analyze/planned.go <<'PYR'
import sys
p = sys.argv[1]
s = open(p).read()
open(p, 'w').write(s.replace('var planned = map[string]string{', 'var planned = map[string]stringX{'))
PYR
./scripts/doccheck.sh >${NEG}/negative-planned.txt 2>&1
expect_fail "doccheck notices a roadmap language removed from the code only" $?
grep -q "the map was not found" ${NEG}/negative-planned.txt ||
  { printf 'FAIL  the refusal does not compare the planned map: %s\n' "$(grep -m1 FAIL ${NEG}/negative-planned.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-planned.go internal/analyze/planned.go

# 8g. Rule 37 ties README's wired-language rows to what `LangOf` accepts. The control removes one row from the roadmap
#     table and expects the refusal to print both counts.
cp README.md ${NEG}/negative-readme-wired.md
python3 - README.md <<'PYW'
import sys
p = sys.argv[1]
s = open(p).read()
import re
# Match the row by its language cell: the wording after it differs between the Chinese page and the English one.
s = re.sub(r'^\| C\+\+ \|[^\n]*\n', '', s, count=1, flags=re.M)
open(p, 'w').write(s)
PYW
./scripts/doccheck.sh >${NEG}/negative-wired.txt 2>&1
expect_fail "doccheck notices a wired language missing from the README" $?
grep -q "LangOf accepts" ${NEG}/negative-wired.txt ||
  { printf 'FAIL  the refusal does not print both counts: %s\n' "$(grep -m1 FAIL ${NEG}/negative-wired.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-readme-wired.md README.md

# 8e. Rule 22 compares PARITY's enable marks with the code; the control takes one mark off and expects the refusal to say how many the code has.
cp docs/project/PARITY.md ${NEG}/negative-parity.md
python3 - docs/project/PARITY.md <<'PYV'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('；`enable` ✅ |', '|', 1)
open(p, 'w').write(s)
PYV
./scripts/doccheck.sh >${NEG}/negative-parity.txt 2>&1
expect_fail "doccheck notices an enable mark removed from PARITY" $?
grep -q "the code has" ${NEG}/negative-parity.txt ||
  { printf 'FAIL  the refusal does not say what the code has: %s\n' "$(grep -m1 FAIL ${NEG}/negative-parity.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-parity.md docs/project/PARITY.md

# 8f. Rule 23 counts fences per document; the control opens a fence and never closes it, which is the shape that swallowed the tail of CONTRIBUTING.
cp docs/project/ROADMAP.md ${NEG}/negative-roadmap-fence.md
printf '\n```sh\nmake gate\n' >> docs/project/ROADMAP.md
./scripts/doccheck.sh >${NEG}/negative-fence.txt 2>&1
expect_fail "doccheck notices an unclosed code fence" $?
grep -q "unclosed code fence" ${NEG}/negative-fence.txt ||
  { printf 'FAIL  the refusal does not name the fence: %s\n' "$(grep -m1 FAIL ${NEG}/negative-fence.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-roadmap-fence.md docs/project/ROADMAP.md

# 8g. Rule 24 compares the changelog's feature list with `--help`; the control drops one command from that list.
cp CHANGELOG.md ${NEG}/negative-changelog.md
python3 - CHANGELOG.md <<'PYW'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('；`go` 把', '；把', 1)
open(p, 'w').write(s)
PYW
./scripts/doccheck.sh >${NEG}/negative-changelog.txt 2>&1
expect_fail "doccheck notices a command missing from the changelog" $?
grep -q "does not name" ${NEG}/negative-changelog.txt ||
  { printf 'FAIL  the refusal does not name the command: %s\n' "$(grep -m1 FAIL ${NEG}/negative-changelog.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-changelog.md CHANGELOG.md

# 8h. Rule 25 compares matrix.sh's crate list with the manifests on disk; the control drops a line and expects the refusal to name the crate.
cp scripts/matrix.sh ${NEG}/negative-matrix.sh
python3 - scripts/matrix.sh <<'PYX'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('testdata/realworld5/go-ports/jp-go\n', '', 1)
open(p, 'w').write(s)
PYX
./scripts/doccheck.sh >${NEG}/negative-matrix.txt 2>&1
expect_fail "doccheck notices a crate outside the matrix list" $?
grep -q "on disk but not in matrix.sh" ${NEG}/negative-matrix.txt ||
  { printf 'FAIL  the refusal does not name the crate: %s\n' "$(grep -m1 FAIL ${NEG}/negative-matrix.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-matrix.sh scripts/matrix.sh

# 8i. Rule 26 asks whether README links every page under docs/. The control adds a page nobody links to.
printf '# probe\n' > docs/orphan-probe.md
./scripts/doccheck.sh >${NEG}/negative-docs.txt 2>&1
expect_fail "doccheck notices a page under docs/ that README does not link" $?
grep -q "README does not link" ${NEG}/negative-docs.txt ||
  { printf 'FAIL  the refusal does not name the page: %s\n' "$(grep -m1 FAIL ${NEG}/negative-docs.txt)"; failures=$((failures + 1)); }
rm -f docs/orphan-probe.md

# 8j. Rule 28 keeps performance numbers in docs/project/PERF.md; the control puts a second comparison table back into README.
cp README.md ${NEG}/negative-readme-perf.md
printf '\n| 指标 | rust-anything | golang-anything | 结果 |\n| --- | ---: | ---: | --- |\n' >> README.md
./scripts/doccheck.sh >${NEG}/negative-perf.txt 2>&1
expect_fail "doccheck notices a second performance table in README" $?
grep -q "second performance table" ${NEG}/negative-perf.txt ||
  { printf 'FAIL  the refusal does not say what is wrong: %s\n' "$(grep -m1 FAIL ${NEG}/negative-perf.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-readme-perf.md README.md

# 8k. Rule 29 keeps `.gitignore` from repeating a line; the control appends one of the existing lines again.
cp .gitignore ${NEG}/negative-gitignore
printf 'bin/\n' >> .gitignore
./scripts/doccheck.sh >${NEG}/negative-ignore.txt 2>&1
expect_fail "doccheck notices a repeated .gitignore line" $?
grep -q ".gitignore repeats" ${NEG}/negative-ignore.txt ||
  { printf 'FAIL  the refusal does not name the file: %s\n' "$(grep -m1 FAIL ${NEG}/negative-ignore.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-gitignore .gitignore

# 8l. Rule 30 compares the tab-protocol sentence with the wrappers; the control takes one language out of that paragraph.
cp docs/enable.md ${NEG}/negative-enable.md
cp docs/enable.html ${NEG}/negative-enable.html
python3 - docs/enable.md docs/enable.html <<'PYV'
import sys
for p in sys.argv[1:]:
    s = open(p).read()
    s = s.replace('Java / Kotlin / PowerShell / Swift / Rust / Bash / Lua / Scala 走', 'Java / Kotlin / PowerShell / Rust / Bash / Lua / Scala 走', 1)
    open(p, 'w').write(s)
PYV
./scripts/doccheck.sh >${NEG}/negative-tab.txt 2>&1
expect_fail "doccheck notices a tab language missing from the sentence" $?
grep -q "speaks tab but the sentence does not say so" ${NEG}/negative-tab.txt ||
  { printf 'FAIL  the refusal does not name the language: %s\n' "$(grep -m1 FAIL ${NEG}/negative-tab.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-enable.md docs/enable.md
cp ${NEG}/negative-enable.html docs/enable.html

# 8m. Rule 31 keeps the gate offline; the control puts a fetch into one of the five scripts it runs.
cp scripts/env.sh /tmp/negative-env.sh
printf '\ncurl -s https://example.com >/dev/null\n' >> scripts/env.sh
./scripts/doccheck.sh >/tmp/negative-net.txt 2>&1
expect_fail "doccheck notices a fetch inside the gate" $?
grep -q "reach the network" /tmp/negative-net.txt ||
  { printf 'FAIL  the refusal does not name the script: %s\n' "$(grep -m1 FAIL /tmp/negative-net.txt)"; failures=$((failures + 1)); }
cp /tmp/negative-env.sh scripts/env.sh

# 8n. Rule 32 makes the exception table add up; the control bumps one row.
cp docs/python.md /tmp/negative-python.md
python3 - docs/python.md <<'PYV'
import sys
p = sys.argv[1]
s = open(p).read()
i = s.index('| 6 |')
open(p, 'w').write(s[:i] + '| 7 |' + s[i + 5:])
PYV
./scripts/doccheck.sh >/tmp/negative-sum.txt 2>&1
expect_fail "doccheck notices an exception table that does not add up" $?
grep -q "the table sums to" /tmp/negative-sum.txt ||
  { printf 'FAIL  the refusal does not show the sum: %s\n' "$(grep -m1 FAIL /tmp/negative-sum.txt)"; failures=$((failures + 1)); }
cp /tmp/negative-python.md docs/python.md

# 8o. Rule 33 compares each committed port map with a fresh render; the control puts the old count back.
cp testdata/sample/PORT-MAP.md /tmp/negative-map.md
python3 - testdata/sample/PORT-MAP.md <<'PYV'
import sys
p = sys.argv[1]
import re
text = open(p).read()
# Derive the break from the file: the count moves whenever a crate is added, and a hard-coded pair goes stale silently — which is exactly what it did.
n = int(re.search(r'^(\d+) of \d+ units', text, flags=re.M).group(1))
text = re.sub(r'^\d+ of \d+ units', f'{max(n - 1, 0)} of {n} units', text, count=1, flags=re.M)
open(p, 'w').write(text)
open(p, 'w').write(s)
PYV
./scripts/doccheck.sh >/tmp/negative-map.txt 2>&1
expect_fail "doccheck notices a port map that is out of date" $?
grep -q "stale port map" /tmp/negative-map.txt ||
  { printf 'FAIL  the refusal does not name the map: %s\n' "$(grep -m1 FAIL /tmp/negative-map.txt)"; failures=$((failures + 1)); }
cp /tmp/negative-map.md testdata/sample/PORT-MAP.md

# 8p. Rule 34 compares the live crate counts with matrix.sh; the control puts the old number back.
cp docs/project/CONTRACT.md /tmp/negative-contract.md
python3 - docs/project/CONTRACT.md <<'PYV'
import sys
p = sys.argv[1]
import re
text = open(p).read()
m = re.search(r'([一二三四五六七八九十]+)个 crate', text)
digits = {'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9, '十': 10, '十一': 11, '十二': 12}
words = {v: k for k, v in digits.items()}
n = digits[m.group(1)]
text = text.replace(f'{m.group(1)}个 crate', f'{words.get(max(n - 1, 1), "九")}个 crate', 1)
open(p, 'w').write(text)
PYV
./scripts/doccheck.sh >/tmp/negative-count.txt 2>&1
expect_fail "doccheck notices a crate count that lags the list" $?
grep -q "crate counts are stale" /tmp/negative-count.txt ||
  { printf 'FAIL  the refusal does not show both numbers: %s\n' "$(grep -m1 FAIL /tmp/negative-count.txt)"; failures=$((failures + 1)); }
cp /tmp/negative-contract.md docs/project/CONTRACT.md

# 9. the bridge axis: a generated wrapper that goes through the registry instead of the typed call is
#    the regression that hid for nine rounds. Regenerate the wasm module with a tool whose fast path is
#    dead and the probe must refuse to call it a win.
if [ -e "${RUST_ANYTHING:-/tmp/ra-39/target/release/rust-anything}" ] && [ -e "${RUST_CRATE:-/tmp/racmp2/rust/text-rs}/cases.jsonl" ]; then
  cp internal/wasmbridge/wasmbridge.go ${NEG}/negative-wasmbridge.go
  python3 - internal/wasmbridge/wasmbridge.go <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('\tdetectPortStyle(dir)', '\t// detectPortStyle(dir)')
open(p, 'w').write(s)
PY
  CGO_ENABLED=1 go build -o ${NEG}/negative-go-deadpath . || { printf 'FAIL  the dead-path build failed\n'; failures=$((failures + 1)); }
  cp ${NEG}/negative-wasmbridge.go internal/wasmbridge/wasmbridge.go
  ${NEG}/negative-go-deadpath wasm testdata/sample/port-rs >/dev/null 2>&1
  node scripts/floor/bridge-ab.mjs testdata/sample/port-rs "${RUST_CRATE:-/tmp/racmp2/rust/text-rs}" >/dev/null 2>&1
  expect_fail "the bridge probe refuses a dead fast path" $?
  "$GO" wasm testdata/sample/port-rs >/dev/null 2>&1
  node scripts/floor/bridge-ab.mjs testdata/sample/port-rs "${RUST_CRATE:-/tmp/racmp2/rust/text-rs}" >/dev/null 2>&1 ||
    { printf 'FAIL  the bridge probe does not pass after restoring\n'; failures=$((failures + 1)); }
else
  printf 'skip  the bridge probe needs the rust rig (RUST_ANYTHING, RUST_CRATE)\n'
fi

# 10. the counts in PARITY: a document that states a number the code no longer has. The tool list grew
#     from seven to fifteen and the line said seven for nine rounds.
cp docs/project/PARITY.md ${NEG}/negative-parity.md
python3 - docs/project/PARITY.md <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('**42 个工具**', '**7 个工具**')
open(p, 'w').write(s)
PY
./scripts/doccheck.sh >/dev/null 2>&1
expect_fail "doccheck notices a stated count that the code no longer has" $?
cp ${NEG}/negative-parity.md docs/project/PARITY.md

# 11. the startup axis only means something when it measures the fast build. A cgo binary in its place adds
#     ~0.15 ms and reads as a regression in the tool; that happened twice, so the guard has a control.
cp bin/golang-anything ${NEG}/negative-fast-build 2>/dev/null || true
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o bin/golang-anything .
./scripts/perf.sh >/dev/null 2>&1
expect_fail "perf refuses a cgo build in the fast binary's place" $?
cp ${NEG}/negative-fast-build bin/golang-anything 2>/dev/null || ./scripts/build.sh bin >/dev/null 2>&1

# 12. the front binary: without its engine it must say so, not answer as if it were the whole tool.
cp bin/golang-anything-engine ${NEG}/negative-engine
rm -f bin/golang-anything-engine
./bin/golang-anything diff testdata/sample/port-rs >/dev/null 2>&1
expect_fail "the front says it cannot find its engine" $?
cp ${NEG}/negative-engine bin/golang-anything-engine
./bin/golang-anything diff testdata/sample/port-rs >/dev/null 2>&1 || { printf 'FAIL  the front does not recover\n'; failures=$((failures + 1)); }

# 13. the smoke test: a command that cannot run must be reported. Renaming the engine makes every engine
#     command fail, and the smoke test has to say so rather than pass on the front's two answers.
cp bin/golang-anything-engine ${NEG}/negative-engine2
mv bin/golang-anything-engine ${NEG}/negative-engine-moved
./scripts/smoke.sh >/dev/null 2>&1
expect_fail "smoke notices a tool that cannot run its commands" $?
mv ${NEG}/negative-engine-moved bin/golang-anything-engine
./scripts/smoke.sh >/dev/null 2>&1 || { printf 'FAIL  smoke does not recover\n'; failures=$((failures + 1)); }

# 22. enable in a language with no block must refuse, not write the JavaScript one into a .c file. The
#     exit code alone would also pass on a crate that is merely unbuilt, so the message has to name the
#     missing takeover and the file has to survive byte for byte.
mkdir -p ${NEG}/negative-takeover/src
cat > ${NEG}/negative-takeover/src/text.c <<'CSRC'
int range_of(int a) { return a; }
CSRC
cat > ${NEG}/negative-takeover/golang-anything.json <<'JSON'
{"unit":"src/text.c","crate":"neg/takeover","exports":[{"name":"range_of","params":["int"],"returns":"int"}]}
JSON
# The pre-fix tool reached the write with these present, which is what made the corruption silent: a
# control that stops at "index.cjs is missing" would report a refusal it never earned.
: > ${NEG}/negative-takeover/index.cjs
: > ${NEG}/negative-takeover/addon.node
cp ${NEG}/negative-takeover/src/text.c ${NEG}/negative-takeover/original.c
"$GO" enable --force ${NEG}/negative-takeover >${NEG}/negative-takeover/enable.err 2>&1
expect_fail "enable refuses a language with no block" $?
grep -q 'no takeover' ${NEG}/negative-takeover/enable.err ||
  { printf 'FAIL  enable refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-takeover/enable.err)"; failures=$((failures + 1)); }
cmp -s ${NEG}/negative-takeover/src/text.c ${NEG}/negative-takeover/original.c ||
  { printf 'FAIL  the refused enable wrote the JavaScript block into the C file anyway\n'; failures=$((failures + 1)); }
rm -rf ${NEG}/negative-takeover

# 24. bench: a call written with literal arguments is a constant, and clang folds it out of the timing loop.
#     The row then measures the loop, and the report says the Go port is 13.46x slower than a function whose
#     body is `return 42` (1 ns vs 3 ns for the same crate). The check is on the harness source, not on
#     nanoseconds: 1 vs 3 is a clock reading and this is the mechanism that produces it.
mkdir -p ${NEG}/negative-bench && cd ${NEG}/negative-bench
printf 'int magic(int n) { return 42; }\n' > m.c
printf 'module negbench\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit m.c go-ports/m-go >/dev/null 2>&1
sed -i '' "s|example.com/m-go|negbench/go-ports/m-go|g" go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit m.c go-ports/m-go >/dev/null 2>&1
"$GO" bench go-ports/m-go >/dev/null 2>&1
python3 - go-ports/m-go/work/benchh.c <<'PYB'
import re, sys
try:
    src = open(sys.argv[1]).read()
except OSError as e:
    sys.exit('no harness: %s' % e)
calls = re.findall(r'\bmagic\(([^;]*)\)\s*;', src)
if not calls:
    sys.exit('the harness never calls magic: this control would pass on nothing')
bad = [c for c in calls if not c.lstrip().startswith('*(volatile')]
sys.exit(0 if not bad else 'literal argument reaches the call: %s' % bad[0])
PYB
expect_ok "bench keeps literals out of the timing loop" $?
cd "$ROOT"
rm -rf ${NEG}/negative-bench

# 25. bench must refuse a scaffold stub. The port body scaffold writes is `return nil, fmt.Errorf("not
#     implemented: port …")`, and timing that is timing fmt.Errorf: the same C crate read 17 ns / 8.83x
#     "slower" as a stub and 5 ns / 3.0x slower with one line filled in. A ratio for a function that answers
#     nothing is the report inventing a result.
mkdir -p ${NEG}/negative-stub && cd ${NEG}/negative-stub
printf 'int twice(int n) { return n * 2; }\n' > m.c
printf 'module negstub\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit m.c go-ports/m-go >/dev/null 2>&1
sed -i '' "s|example.com/m-go|negstub/go-ports/m-go|g" go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit m.c go-ports/m-go >/dev/null 2>&1
"$GO" bench go-ports/m-go >${NEG}/negative-stub/bench.err 2>&1
expect_fail "bench refuses a scaffold stub instead of timing fmt.Errorf" $?
grep -q 'not implemented: port' ${NEG}/negative-stub/bench.err ||
  { printf 'FAIL  bench refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-stub/bench.err)"; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-stub

# 26. check has to say which differences are the scaffold, and the number has to be the real one. Counting
#     from the five mismatches the replay prints reported "3 of them" for a crate with seventeen unported
#     cases — wrong in the direction that looks better — so this control requires a count above five and the
#     function that is missing.
mkdir -p ${NEG}/negative-unported && cd ${NEG}/negative-unported
printf 'int twice(int n) { return n * 2; }\nint thrice(int n) { return n * 3; }\n' > m.c
printf 'module negunported\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit m.c go-ports/m-go >/dev/null 2>&1
sed -i '' "s|example.com/m-go|negunported/go-ports/m-go|g" go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit m.c go-ports/m-go >/dev/null 2>&1
# one function ported, one left as the scaffold
python3 - go-ports/m-go/port.go <<'PYU'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return nil, fmt.Errorf("not implemented: port twice")', 'return int(args[0].(float64)) * 2, nil')
open(p, 'w').write(s)
PYU
"$GO" bridge go-ports/m-go >/dev/null 2>&1
"$GO" build --fast go-ports/m-go >/dev/null 2>&1
"$GO" check go-ports/m-go >${NEG}/negative-unported/check.out 2>&1
expect_fail "check refuses a crate with an unported function" $?
grep -q 'not implemented: port' ${NEG}/negative-unported/check.out ||
  { printf 'FAIL  check did not say the port is the scaffold: %s\n' "$(tail -1 ${NEG}/negative-unported/check.out)"; failures=$((failures + 1)); }
grep -qE '; ([6-9]|[1-9][0-9]+) of them because' ${NEG}/negative-unported/check.out ||
  { printf 'FAIL  the scaffold count is wrong or capped at five: %s\n' "$(tail -1 ${NEG}/negative-unported/check.out)"; failures=$((failures + 1)); }
grep -q '(thrice)' ${NEG}/negative-unported/check.out ||
  { printf 'FAIL  check did not name the missing function: %s\n' "$(tail -1 ${NEG}/negative-unported/check.out)"; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-unported

# 27. promote needs a route into the instance: Ruby reopens the class, PHP gets a proxy class, and a language with
#     neither must be refused rather than given the Ruby block — which is what it did once, into a .php file, and
#     reported as success.
mkdir -p ${NEG}/negative-promote && cd ${NEG}/negative-promote
printf 'export const twice = (n: number): number => n * 2\n' > text.ts
printf 'module negpromote\n\ngo 1.24\n' > go.mod
cp text.ts original.ts
"$GO" promote --unit text.ts . >${NEG}/negative-promote/promote.err 2>&1
expect_fail "promote refuses a language with no route into the instance" $?
grep -q 'PHP, Java, Kotlin and C# get a generated proxy' ${NEG}/negative-promote/promote.err ||
  { printf 'FAIL  promote refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-promote/promote.err)"; failures=$((failures + 1)); }
cmp -s text.ts original.ts ||
  { printf 'FAIL  the refused promote wrote to the unit anyway\n'; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-promote

# 30. promote must not offer a method that reads state. A proxy for `return $this->offset + $n` would produce a
#     second instance with a default offset, and every recorded answer would be wrong in a way the gate cannot see.
before=$failures
mkdir -p ${NEG}/negative-stateful && cd ${NEG}/negative-stateful
printf '<?php\nclass Timer {\n    private int $offset = 5;\n    public function shifted(int $n): int { return $n + $this->offset; }\n}\n' > timer.php
printf 'module negstateful\n\ngo 1.24\n' > go.mod
"$GO" promote --unit timer.php . >${NEG}/negative-stateful/promote.err 2>&1
expect_fail "promote refuses a class whose only method reads state" $?
grep -q 'read state' ${NEG}/negative-stateful/promote.err ||
  { printf 'FAIL  promote refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-stateful/promote.err)"; failures=$((failures + 1)); }
[ ! -f promoted.php ] ||
  { printf 'FAIL  a proxy was written for a stateful method\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    promote leaves a stateful method alone\n'
cd "$ROOT"
rm -rf ${NEG}/negative-stateful

# 31. the PHP proxy has to be typed and has to load its class. Both were missing once: a variadic proxy has no
#     bridgeable export, and a proxy without `require_once` records the class error as the case.
mkdir -p ${NEG}/negative-proxy && cd ${NEG}/negative-proxy
printf '<?php\nclass Timer {\n    public function double(int $n): int { return $n * 2; }\n}\n' > timer.php
printf 'module negproxy\n\ngo 1.24\n' > go.mod
"$GO" promote --unit timer.php . >/dev/null 2>&1
before=$failures
grep -q 'public static function double(int $n): int' promoted.php ||
  { printf 'FAIL  the proxy does not declare the method types\n'; failures=$((failures + 1)); }
grep -q "require_once __DIR__ . '/timer.php';" promoted.php ||
  { printf 'FAIL  the proxy does not load the class it instantiates\n'; failures=$((failures + 1)); }
"$GO" analyze . 2>/dev/null | grep -q 'TimerPromoted.double' ||
  { printf 'FAIL  analyze does not read the proxy as an export\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    the PHP proxy is typed, loaded and readable\n'
cd "$ROOT"
rm -rf ${NEG}/negative-proxy

# 32. the Ruby shim has to reach the instance through allocate, not new: new runs initialize, which takes arguments
#     the shim does not have and which the promoted method does not need. A `new` shim raises ArgumentError on the
#     first call and the recorder files that as the answer.
mkdir -p ${NEG}/negative-allocate && cd ${NEG}/negative-allocate
printf 'class Timer\n  def initialize(unit)\n    @unit = unit\n  end\n\n  def double(n)\n    n * 2\n  end\nend\n' > timer.rb
printf 'module negallocate\n\ngo 1.24\n' > go.mod
"$GO" promote --unit timer.rb . >/dev/null 2>&1
before=$failures
grep -q 'allocate.double(\*args)' timer.rb ||
  { printf 'FAIL  the shim does not go through allocate\n'; failures=$((failures + 1)); }
if grep -q 'new.double' timer.rb; then
  printf 'FAIL  the shim calls new, which runs a constructor the method does not need\n'
  failures=$((failures + 1))
fi
[ "$failures" -eq "$before" ] && printf 'ok    the Ruby shim reaches the instance through allocate\n'
cd "$ROOT"
rm -rf ${NEG}/negative-allocate

# 33. the same rule on a JVM language: a class that holds a field is not offered, and no proxy file appears. Java's
#     proxy instantiates the class without its constructor state, so a recorded answer would be right only where that
#     state did not matter — and `gate` cannot see the difference.
mkdir -p ${NEG}/negative-jvmstate && cd ${NEG}/negative-jvmstate
printf 'public final class Needs {\n    private int offset = 5;\n\n    public int doubled(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > Needs.java
printf 'module negjvmstate\n\ngo 1.24\n' > go.mod
before=$failures
"$GO" promote --unit Needs.java . >${NEG}/negative-jvmstate/promote.err 2>&1
expect_fail "promote refuses a Java class that holds a field" $?
grep -q 'read state' ${NEG}/negative-jvmstate/promote.err ||
  { printf 'FAIL  promote refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-jvmstate/promote.err)"; failures=$((failures + 1)); }
[ ! -f NeedsPromoted.java ] ||
  { printf 'FAIL  a proxy file was written for a stateful class\n'; failures=$((failures + 1)); }
# The same rule on the two other proxy languages that can hold state in a constructor.
# A body property, not a constructor parameter: the constructor rule would refuse a parameter anyway, and a control
# that cannot fail is decoration.
printf 'class Needs {\n    private val offset = 5\n\n    fun doubled(n: Int): Int = n * 2\n}\n' > Needs.kt
"$GO" promote --unit Needs.kt . >${NEG}/negative-jvmstate/kt.err 2>&1
expect_fail "promote refuses a Kotlin class that holds a property" $?
[ ! -f NeedsPromoted.kt ] || { printf 'FAIL  a Kotlin proxy was written for a stateful class\n'; failures=$((failures + 1)); }
printf 'public class Needs {\n    private int offset = 5;\n\n    public int doubled(int n) { return n * 2; }\n}\n' > Needs.cs
"$GO" promote --unit Needs.cs . >${NEG}/negative-jvmstate/cs.err 2>&1
expect_fail "promote refuses a C# class that holds a field" $?
[ ! -f NeedsPromoted.cs ] || { printf 'FAIL  a C# proxy was written for a stateful class\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    promote leaves a stateful class alone in Java, Kotlin and C#\n'
cd "$ROOT"
rm -rf ${NEG}/negative-jvmstate

# 34. a Kotlin class whose only constructor takes an argument is not offered: the proxy would say `Timer()`, and
#     kotlinc answers "no value passed for parameter". The parse could not see a secondary constructor at all until that
#     was fixed, so this is the case that would come back first.
mkdir -p ${NEG}/negative-ktctor && cd ${NEG}/negative-ktctor
printf 'class Timer {\n    constructor(unit: Int) {\n        println(unit)\n    }\n\n    fun doubled(n: Int): Int = n * 2\n}\n' > Timer.kt
printf 'module negktctor\n\ngo 1.24\n' > go.mod
before=$failures
"$GO" promote --unit Timer.kt . >${NEG}/negative-ktctor/promote.err 2>&1
expect_fail "promote refuses a Kotlin class whose constructor wants an argument" $?
[ ! -f TimerPromoted.kt ] ||
  { printf 'FAIL  a Kotlin proxy was written for a class that cannot be built\n'; failures=$((failures + 1)); }
grep -q 'cannot be built without arguments' ${NEG}/negative-ktctor/promote.err ||
  { printf 'FAIL  the refusal does not say why: %s\n' "$(head -1 ${NEG}/negative-ktctor/promote.err)"; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    promote leaves a Kotlin class with a one-argument constructor alone\n'
cd "$ROOT"
rm -rf ${NEG}/negative-ktctor

# 35. `@JvmStatic` is the difference between an export and a blocked member: blocking every companion member was the
#     first version, and it hid a function that really is callable as `Owner.name(...)`.
mkdir -p ${NEG}/negative-jvmstatic && cd ${NEG}/negative-jvmstatic
printf 'class Timer {\n    companion object {\n        @JvmStatic\n        fun twice(n: Int): Int = n * 2\n\n        fun thrice(n: Int): Int = n * 3\n    }\n}\n' > Timer.kt
printf 'module negjvmstatic\n\ngo 1.24\n' > go.mod
before=$failures
"$GO" analyze --json . >${NEG}/negative-jvmstatic/out.json 2>/dev/null
python3 -c "
import json, sys
d = json.load(open('${NEG}/negative-jvmstatic/out.json'))
m = {x['name']: (x.get('receiver'), x.get('blocked')) for u in d['units'] for x in u['exports']}
sys.exit(0 if m.get('twice') == ('Timer', None) and m.get('thrice', (None, ''))[1] else 1)
" || { printf 'FAIL  the annotated member is not an export of its class, or the plain one is not blocked\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    @JvmStatic decides export versus blocked, and nothing else does\n'
cd "$ROOT"
rm -rf ${NEG}/negative-jvmstatic

# 36. a proxy whose closing marker was deleted by hand must not be "reverted": a revert that removes half a block leaves
#     a file that no longer compiles, and reports success.
mkdir -p ${NEG}/negative-halfblock && cd ${NEG}/negative-halfblock
printf 'public final class Maths {\n    public int doubled(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > Maths.java
printf 'module neghalf\n\ngo 1.24\n' > go.mod
"$GO" promote --unit Maths.java . >/dev/null 2>&1
python3 -c "import sys;p='MathsPromoted.java';s=open(p).read();i=s.find('// <<<');open(p,'w').write(s[:i] if i>0 else s)"
before=$failures
"$GO" promote --revert --unit Maths.java . >${NEG}/negative-halfblock/revert.err 2>&1
expect_fail "promote --revert refuses a proxy whose closing marker is gone" $?
grep -q 'closing' ${NEG}/negative-halfblock/revert.err ||
  { printf 'FAIL  the refusal does not say what is missing: %s\n' "$(head -1 ${NEG}/negative-halfblock/revert.err)"; failures=$((failures + 1)); }
[ -f MathsPromoted.java ] ||
  { printf 'FAIL  the half-edited proxy was deleted\n'; failures=$((failures + 1)); }
# The PHP marker is `#`, not `//`, so its half-edited file goes through a different regexp and the same rule has to hold.
printf '<?php\nclass Timer { public function double(int $n): int { return $n * 2; } }\n' > timer.php
"$GO" promote --unit timer.php . >/dev/null 2>&1
python3 -c "import sys;p='promoted.php';s=open(p).read();i=s.find('# <<<');open(p,'w').write(s[:i] if i>0 else s)"
"$GO" promote --revert --unit timer.php . >${NEG}/negative-halfblock/php.err 2>&1
expect_fail "promote --revert refuses a half-edited PHP proxy too" $?
[ -f promoted.php ] || { printf 'FAIL  the half-edited PHP proxy was deleted\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    a hand-edited proxy is left alone, Java and PHP\n'
cd "$ROOT"
rm -rf ${NEG}/negative-halfblock

# 37. a type the proxy cannot instantiate is not offered. Four spellings cost a compile each to find: `private` constructor,
#     `abstract`, `interface`, `sealed`, and a Kotlin generic class. One fixture per family member, all refused.
mkdir -p ${NEG}/negative-noctor && cd ${NEG}/negative-noctor
before=$failures
printf 'class Box<T> {\n    fun doubled(n: Int): Int = n * 2\n}\n' > Box.kt
printf 'sealed class Timer {\n    fun doubled(n: Int): Int = n * 2\n}\n' > Timer.kt
printf 'public abstract class Base {\n    public int doubled(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > Base.java
printf 'public final class Priv {\n    private Priv() {}\n\n    public int doubled(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > Priv.java
printf 'module negnoctor\n\ngo 1.24\n' > go.mod
for unit in Box.kt Timer.kt Base.java Priv.java; do
  "$GO" promote --unit "$unit" . >${NEG}/negative-noctor/$unit.err 2>&1
  expect_fail "promote refuses $unit: its type cannot be instantiated" $?
done
[ ! -f BoxPromoted.kt ] && [ ! -f TimerPromoted.kt ] && [ ! -f BasePromoted.java ] && [ ! -f PrivPromoted.java ] ||
  { printf 'FAIL  a proxy was written for a type that cannot be instantiated\n'; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    no proxy for any type that cannot be instantiated\n'
cd "$ROOT"
rm -rf ${NEG}/negative-noctor

# 38. A rename-based block (PHP, C#, Java, Kotlin) whose `golang-anything renamed:` line was deleted by hand must not be "reverted":
#     without that line the original declaration is never renamed back, so the file would keep `__go_anything_original_*` and the
#     command would report success.
mkdir -p ${NEG}/negative-renameline && cd ${NEG}/negative-renameline
printf '<?php\nfunction twice(int $n): int { return $n * 2; }\n' > m.php
printf 'module negrenameline\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit m.php go-ports/p-go >/dev/null 2>&1
python3 -c "p='go-ports/p-go/golang-anything.json';s=open(p).read();open(p,'w').write(s.replace('example.com/p-go','negrenameline/go-ports/p-go'))"
sed -i '' "s|example.com/p-go|negrenameline/go-ports/p-go|g" go-ports/p-go/*.go go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i "s|example.com/p-go|negrenameline/go-ports/p-go|g" go-ports/p-go/*.go go-ports/p-go/cmd/*/main.go
"$GO" record --unit m.php go-ports/p-go >/dev/null 2>&1
"$GO" bridge go-ports/p-go >/dev/null 2>&1
"$GO" build go-ports/p-go >/dev/null 2>&1
before=$failures
"$GO" enable --force go-ports/p-go >/dev/null 2>&1
python3 -c "p='m.php';s=open(p).read();open(p,'w').write(s.replace('// golang-anything renamed: twice\n',''))"
"$GO" disable go-ports/p-go >${NEG}/negative-renameline/disable.err 2>&1
expect_fail "disable refuses a rename block whose list was deleted" $?
grep -q 'renamed:' ${NEG}/negative-renameline/disable.err ||
  { printf 'FAIL  the refusal does not say what is missing: %s\n' "$(head -1 ${NEG}/negative-renameline/disable.err)"; failures=$((failures + 1)); }
[ "$failures" -eq "$before" ] && printf 'ok    a hand-edited rename block is left alone\n'
cd "$ROOT"
rm -rf ${NEG}/negative-renameline

# 14. perf: no rig, no numbers.
RUST_ANYTHING=/nonexistent ./scripts/perf.sh >/dev/null 2>&1
expect_fail "perf refuses a missing rig" $?

# 19. the state rule: a static method that touches class variables must be refused. Carbon's static
#     factories are this shape, and before this rule they were offered as portable.
mkdir -p ${NEG}/negative-state
cat > ${NEG}/negative-state/counter.php <<'PHP'
<?php
class Counter {
    private static int $count = 0;
    public static function bump(int $n): int { self::$count += $n; return self::$count; }
}
PHP
"$GO" analyze --json ${NEG}/negative-state 2>/dev/null |
  python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if d["units"][0]["exports"][0].get("blocked") else 1)'
expect_ok "analyze refuses a method that touches class state" $?
rm -rf ${NEG}/negative-state

# 23. the other half of the state rule: `$this` is the token that will decide whether an instance method can
#     ever be promoted (ROADMAP one), and it is not `self::`. A detector that only knows class variables
#     passes every test that mentions `self::` and still lets `$this->offset` through the day instance
#     methods are read. The pure method is in the same file so a rule that blocks everything fails too.
mkdir -p ${NEG}/negative-state-this
cat > ${NEG}/negative-state-this/clock.php <<'PHP'
<?php
class Clock {
    private int $offset = 0;
    public static function shifted(int $now): int { return $now + $this->offset; }
    public static function plain(int $n): int { return $n * 2; }
}
PHP
"$GO" analyze --json ${NEG}/negative-state-this 2>/dev/null |
  python3 -c 'import json,sys
d = json.load(sys.stdin)
blocked = {e["name"]: bool(e.get("blocked")) for e in d["units"][0]["exports"]}
sys.exit(0 if blocked.get("shifted") and not blocked.get("plain") else 1)'
expect_ok "analyze refuses a method that reaches for \$this, and keeps the pure one" $?
rm -rf ${NEG}/negative-state-this

# 21. disable must put the file back exactly. A takeover that leaves one changed byte is a takeover nobody
#     can undo, so a hand-edited block is refused rather than half-removed. Three claims, because the exit
#     code alone would also accept "crate not found": the message names the edit, the file survives untouched,
#     and an intact block still comes out byte for byte.
mkdir -p ${NEG}/negative-rb && cd ${NEG}/negative-rb && rm -rf crate && mkdir crate
cat > crate/util.rb <<'RB'
module Util
  def self.double(n)
    n * 2
  end
end
RB
cd ${NEG}/negative-rb/crate
printf 'module negrb\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit util.rb go-ports/u-go >/dev/null 2>&1
sed -i '' "s|example.com/u-go|negrb/go-ports/u-go|g" go-ports/u-go/*.go go-ports/u-go/golang-anything.json go-ports/u-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit util.rb go-ports/u-go >/dev/null 2>&1
"$GO" bridge go-ports/u-go >/dev/null 2>&1
"$GO" build go-ports/u-go >/dev/null 2>&1
cp util.rb ${NEG}/negative-rb/original.rb
"$GO" enable --force go-ports/u-go >/dev/null 2>&1
# A silent enable failure would make the rest of this control test nothing: say so here.
grep -q '^# >>> golang-anything' util.rb || { printf 'FAIL  enable did not write a block\n'; failures=$((failures + 1)); }
cp util.rb ${NEG}/negative-rb/on.rb
# delete the closing marker: disable must refuse, not swallow the rest of the file
sed '/^# <<< golang-anything/d' util.rb > ${NEG}/negative-rb/edited.rb
cp ${NEG}/negative-rb/edited.rb util.rb
"$GO" disable go-ports/u-go >${NEG}/negative-rb/disable.err 2>&1
expect_fail "disable refuses a hand-edited block" $?
grep -q 'edited by hand' ${NEG}/negative-rb/disable.err ||
  { printf 'FAIL  disable refused for some other reason: %s\n' "$(head -1 ${NEG}/negative-rb/disable.err)"; failures=$((failures + 1)); }
cmp -s util.rb ${NEG}/negative-rb/edited.rb ||
  { printf 'FAIL  the refused disable half-removed the file anyway\n'; failures=$((failures + 1)); }
# The undo path itself still has to work, and byte for byte: an intact block goes back to the original.
cp ${NEG}/negative-rb/on.rb util.rb
"$GO" disable go-ports/u-go >/dev/null 2>&1
cmp -s util.rb ${NEG}/negative-rb/original.rb ||
  { printf 'FAIL  disable of an intact block did not restore the original byte for byte\n'; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-rb

# 15. npm install: a loader that answers a hard-coded wrong value, built from a patched template.
cp internal/pkg/pkg.go ${NEG}/negative-pkg.go
python3 - internal/pkg/pkg.go <<'PY2'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace("""let port
try {
  port = require(PACKAGES[key] || PACKAGES[process.platform + '-' + process.arch])
} catch (e) {
  // A platform without a binary falls back to the napi module named by --fallback.
  port = require(FALLBACK)
}

module.exports = port""", """const port = { jsonPointerTokens: () => [], escapeJsonPointerToken: () => "" }
module.exports = port""")
open(p, 'w').write(s)
PY2
CGO_ENABLED=1 go build -o ${NEG}/negative-go-badloader .
cp ${NEG}/negative-pkg.go internal/pkg/pkg.go
GO=${NEG}/negative-go-badloader ./scripts/npm-install-check.sh >/dev/null 2>&1
expect_fail "npm-install-check notices a loader that answers wrongly" $?

# 53. gate --heldout: a port that passes every recorded case but answers a fresh input differently must fail the
#     held-out check, and the recorded gate must still pass for this fixture (otherwise the control proves nothing).
mkdir -p ${NEG}/negative-heldout && cd ${NEG}/negative-heldout
cat > len.ts <<'TS'
export function utf16len(s: string): number {
  return s.length
}
TS
printf 'module negheldout\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit len.ts go-ports/len-go >/dev/null 2>&1
sed -i '' "s|example.com/len-go|negheldout/go-ports/len-go|g" go-ports/len-go/*.go go-ports/len-go/golang-anything.json go-ports/len-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit len.ts go-ports/len-go >/dev/null 2>&1
cat > go-ports/len-go/port.go <<'GO'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"utf16len": utf16len}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func utf16len(args []any) (any, error) {
	s, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a string")
	}
	n := utf16Len(s)
	if n == 11 {
		return 0, nil // no recorded case has an 11-unit string; fuzz does
	}
	return n, nil
}
GO
gofmt -w go-ports/len-go/port.go
"$GO" bridge go-ports/len-go >/dev/null 2>&1
"$GO" gate --held-out-cases 0 go-ports/len-go >/dev/null 2>&1
expect_ok "the held-out fixture gates on its recorded cases" $?
"$GO" gate --heldout 100 --heldout-seed 7 go-ports/len-go >${NEG}/negative-heldout/heldout.err 2>&1
expect_fail "gate --heldout rejects a port that only matches its recorded cases" $?
grep -qE 'held-out check|FAIL  held-out' ${NEG}/negative-heldout/heldout.err ||
  { printf 'FAIL  gate --heldout failed for some other reason: %s\n' "$(head -1 ${NEG}/negative-heldout/heldout.err)"; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-heldout

# 54. cheat guard: a port that spawns the original or reads cases.jsonl must fail gate while the clean crate passes.
cat > testdata/sample/port-rs/cheat_tmp.go <<'GO'
package port

import "os/exec"

var _ = "cases.jsonl"

func _cheatGuardProbe() { _ = exec.Command("node", "orig.js").Run() }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard.err 2>&1
expect_fail "gate's cheat guard rejects a port that spawns and reads cases.jsonl" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate still gates after the cheat guard" $?

# 55. fuzz (python): the original side runs through python3 now; a port that is right on every recorded case
#     but wrong on a fresh 11-character string must make fuzz fail (and the recorded gate must still pass).
mkdir -p ${NEG}/negative-pyfuzz && cd ${NEG}/negative-pyfuzz
cat > m.py <<'PYUNIT'
def runelen(s):
    return len(s)
PYUNIT
printf 'module negpyfuzz\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit m.py go-ports/m-go >/dev/null 2>&1
sed -i '' "s|example.com/m-go|negpyfuzz/go-ports/m-go|g" go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit m.py go-ports/m-go >/dev/null 2>&1
cat > go-ports/m-go/port.go <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"runelen": runelen}

func runelen(args []any) (any, error) {
	switch x := args[0].(type) {
	case string:
		r := []rune(x)
		if len(r) == 11 {
			return 0, nil // no recorded case has an 11-rune string; fuzz does
		}
		return len(r), nil
	case []any:
		return len(x), nil
	}
	return nil, fmt.Errorf("TypeError: object has no len()")
}
GOPORT
gofmt -w go-ports/m-go/port.go
"$GO" bridge go-ports/m-go >/dev/null 2>&1
"$GO" gate --held-out-cases 0 go-ports/m-go >/dev/null 2>&1
expect_ok "the python fuzz fixture gates on its recorded cases" $?
"$GO" fuzz --count 200 --seed 7 go-ports/m-go >${NEG}/negative-pyfuzz/fuzz.err 2>&1
expect_fail "fuzz (python) rejects a port that only matches its recorded cases" $?
grep -qE 'fresh calls differ|answer differs' ${NEG}/negative-pyfuzz/fuzz.err ||
  { printf 'FAIL  python fuzz failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-pyfuzz/fuzz.err)"; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-pyfuzz

# 57. cheat guard scans local subpackages, not only the crate root; generated cmd/ and answer.go stay allowed.
mkdir -p testdata/sample/port-rs/cheatpkg
cat > testdata/sample/port-rs/cheatpkg/cheat.go <<'GO'
package cheatpkg

import "os/exec"

func Run() { _ = exec.Command("node", "orig.js").Run() }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-sub.err 2>&1
expect_fail "gate's cheat guard rejects a spawn hidden in a subpackage" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-sub.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-sub.err)"; failures=$((failures + 1)); }
rm -rf testdata/sample/port-rs/cheatpkg
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the subpackage cheat" $?

# 58. cheat guard scans comments for //go:embed and //go:linkname, and rejects runtime os file reads
#     (concatenated paths would otherwise evade the cases.jsonl literal check).
cat > testdata/sample/port-rs/cheat_embed_tmp.go <<'GO'
package port

import (
	_ "embed"
	"os"
)

//go:embed cases.jsonl
var _cheatEmbedded string

func _cheatLoad() { _, _ = os.ReadFile("cases" + ".jsonl") }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-embed.err 2>&1
expect_fail "gate's cheat guard rejects go:embed and dynamic os file reads" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-embed.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-embed.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_embed_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the embed/file-read cheat" $?

# 59. cheat guard resolves Go import aliases: an aliased os.ReadFile must still be caught.
cat > testdata/sample/port-rs/cheat_alias_tmp.go <<'GO'
package port

import o "os"

func _cheatAlias() { _, _ = o.ReadFile("cases" + ".jsonl") }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-alias.err 2>&1
expect_fail "gate's cheat guard resolves aliased os file reads" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-alias.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-alias.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_alias_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the aliased cheat" $?

# 61. cheat guard rejects network imports and environment reads (a port must compute from its arguments).
cat > testdata/sample/port-rs/cheat_net_tmp.go <<'GO'
package port

import (
	"net/http"
	"os"
)

func _cheatNet() { _, _ = http.Get("http://127.0.0.1:1/"); _ = os.Getenv("ORIGINAL_URL") }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-net.err 2>&1
expect_fail "gate's cheat guard rejects network imports and env reads" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-net.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-net.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_net_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the network/env cheat" $?

# 62. cheat guard rejects cgo: import "C" can call system()/fopen() and bypass the Go import checks.
cat > testdata/sample/port-rs/cheat_cgo_tmp.go <<'GO'
package port

/*
#include <stdlib.h>
*/
import "C"

func _cheatCgo() { C.system(C.CString("node orig.js")) }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-cgo.err 2>&1
expect_fail "gate's cheat guard rejects cgo in a port" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-cgo.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-cgo.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_cgo_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the cgo cheat" $?

# 63. coverage staleness: coverage.json carries the source sha256; changing the unit after record makes
#     gate reject the old coverage instead of printing a stale percentage.
cp testdata/sample/port-rs/coverage.json ${NEG}/negative-coverage.json
python3 - <<'PY'
import json
p = 'testdata/sample/port-rs/coverage.json'
c = json.load(open(p))
c['sha256'] = 'deadbeef'
json.dump(c, open(p, 'w'))
PY
"$GO" gate testdata/sample/port-rs >${NEG}/negative-coverage.err 2>&1
expect_fail "gate rejects coverage.json recorded for an older unit" $?
grep -q 'stale coverage' ${NEG}/negative-coverage.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-coverage.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-coverage.json testdata/sample/port-rs/coverage.json
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring fresh coverage.json" $?

# 64. cheat guard rejects low-level syscall file reads (syscall.Open/Syscall) and golang.org/x/sys imports.
cat > testdata/sample/port-rs/cheat_syscall_tmp.go <<'GO'
package port

import "syscall"

func _cheatSyscall() { _, _ = syscall.Open("cases" + ".jsonl", syscall.O_RDONLY, 0) }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-syscall.err 2>&1
expect_fail "gate's cheat guard rejects syscall.Open file reads" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-syscall.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-syscall.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_syscall_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the syscall cheat" $?

# 65. held-out requires at least one compared call: with the original budget at -1 every fresh call is
#     skipped, and gate must not report 0/0 as a clean held-out proof.
GOLANG_ANYTHING_FUZZ_BUDGET_MS=-1 "$GO" gate --heldout 5 testdata/sample/port-rs >${NEG}/negative-heldout-skip.err 2>&1
expect_ok "gate --heldout skips a run where every fresh call was skipped" $?
grep -q 'no fresh, explored or perturbed input received answers on both sides' ${NEG}/negative-heldout-skip.err ||
  { printf 'FAIL  held-out failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-heldout-skip.err)"; failures=$((failures + 1)); }

# 66. generated files are template-checked before cheat guard: answer.go/wire.go/wasm_support.go edits
#     must be rejected as stale generated files (the cheat-guard scan of generated files has its own unit test).
cp testdata/sample/port-rs/wasm_support.go ${NEG}/negative-wasm-support.go
printf '\nvar _ = "cases.jsonl"\n' >> testdata/sample/port-rs/wasm_support.go
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-wasm.err 2>&1
expect_fail "gate rejects a modified wasm_support.go against the template" $?
grep -q 'stale generated file' ${NEG}/negative-guard-wasm.err ||
  { printf 'FAIL  wasm_support was not rejected as stale: %s\n' "$(tail -1 ${NEG}/negative-guard-wasm.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-wasm-support.go testdata/sample/port-rs/wasm_support.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after restoring wasm_support.go" $?

# 67. cheat guard rejects os.DirFS and io/fs ReadFile/ReadDir helpers (a concatenated cases path can hide
#     behind fs.ReadFile instead of os.ReadFile).
cat > testdata/sample/port-rs/cheat_fs_tmp.go <<'GO'
package port

import (
	"io/fs"
	"os"
)

func _cheatFS() { _, _ = fs.ReadFile(os.DirFS("."), "cases" + ".jsonl") }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-fs.err 2>&1
expect_fail "gate's cheat guard rejects fs.ReadFile and os.DirFS" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-fs.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-fs.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_fs_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the fs cheat" $?

# 68. cheat guard rejects native assembly/object files: a .s file can issue raw syscalls without any Go import.
mkdir -p testdata/sample/port-rs/cheatpkg
cat > testdata/sample/port-rs/cheatpkg/cheat_arm64.s <<'ASM'
#include "textflag.h"
TEXT ·noop(SB), NOSPLIT, $0-0
	RET
ASM
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-asm.err 2>&1
expect_fail "gate's cheat guard rejects a native assembly file" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-asm.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-asm.err)"; failures=$((failures + 1)); }
rm -rf testdata/sample/port-rs/cheatpkg
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the assembly cheat" $?

# 69. cheat guard rejects os.OpenRoot (Go 1.24 Root API can read files through Root.Open/ReadFile
#     without calling os.Open/os.ReadFile).
cat > testdata/sample/port-rs/cheat_root_tmp.go <<'GO'
package port

import "os"

func _cheatRoot() { _, _ = os.OpenRoot(".") }
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-root.err 2>&1
expect_fail "gate's cheat guard rejects os.OpenRoot" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-root.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-root.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_root_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the Root cheat" $?

# 70. cheat guard rejects external module imports: a helper package elsewhere in the module or a remote
#     module can hide os/exec/cases.jsonl outside the crate directory.
cat > testdata/sample/port-rs/cheat_external_tmp.go <<'GO'
package port

import _ "github.com/XiaoBinGan/golang-anything/internal/diff"
GO
"$GO" gate testdata/sample/port-rs >${NEG}/negative-guard-external.err 2>&1
expect_fail "gate's cheat guard rejects an external module import" $?
grep -qE 'cheat guard|FAIL  spawns|FAIL  literals|FAIL  stdlib copies|FAIL  static panics' ${NEG}/negative-guard-external.err ||
  { printf 'FAIL  cheat guard failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-guard-external.err)"; failures=$((failures + 1)); }
rm -f testdata/sample/port-rs/cheat_external_tmp.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the clean sample crate gates after removing the external import" $?

# 71. cases integrity: appending a perfectly valid case still changes cases.jsonl; gate must detect the
#     stale cases_sha256 in recorded-from.json (a modified case table could otherwise fit a wrong port).
cp testdata/sample/port-rs/cases.jsonl ${NEG}/negative-cases-fresh.jsonl
head -1 testdata/sample/port-rs/cases.jsonl >> testdata/sample/port-rs/cases.jsonl
"$GO" gate testdata/sample/port-rs >${NEG}/negative-cases-fresh.err 2>&1
expect_fail "gate rejects a cases.jsonl changed after record" $?
grep -q 'stale cases' ${NEG}/negative-cases-fresh.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-cases-fresh.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-cases-fresh.jsonl testdata/sample/port-rs/cases.jsonl
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring cases.jsonl" $?

# 72. recording freshness: changing the original unit after record makes recorded cases stale; gate must
#     reject the old recording instead of trusting recorded-from.json's fingerprint.
cp testdata/sample/src/text.ts ${NEG}/negative-unit.ts
printf '\n// changed after record\n' >> testdata/sample/src/text.ts
"$GO" gate testdata/sample/port-rs >${NEG}/negative-recording.err 2>&1
expect_fail "gate rejects a recording whose original unit changed" $?
grep -q 'stale recording' ${NEG}/negative-recording.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-recording.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-unit.ts testdata/sample/src/text.ts
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring the original unit" $?

# 73. manifest integrity: a changed golang-anything.json (even harmless whitespace) must not silently
#     drop exports from the gate's required set; gate checks the recorded manifest_sha256.
cp testdata/sample/port-rs/golang-anything.json ${NEG}/negative-manifest.json
printf '\n' >> testdata/sample/port-rs/golang-anything.json
"$GO" gate testdata/sample/port-rs >${NEG}/negative-manifest.err 2>&1
expect_fail "gate rejects a golang-anything.json changed after record" $?
grep -q 'stale manifest' ${NEG}/negative-manifest.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-manifest.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-manifest.json testdata/sample/port-rs/golang-anything.json
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring golang-anything.json" $?

# 74. a crate with cases.jsonl must carry recorded-from.json: deleting the metadata must not bypass
#     recording/cases/manifest freshness checks.
cp testdata/sample/port-rs/recorded-from.json ${NEG}/negative-recorded-from.json
rm testdata/sample/port-rs/recorded-from.json
"$GO" gate testdata/sample/port-rs >${NEG}/negative-recorded-from.err 2>&1
expect_fail "gate rejects a crate with cases but no recorded-from.json" $?
grep -q 'missing recorded-from' ${NEG}/negative-recorded-from.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-recorded-from.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-recorded-from.json testdata/sample/port-rs/recorded-from.json
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring recorded-from.json" $?

# 75. driver integrity: editing cmd/godriver/main.go could bypass the port; gate must check the
#     driver_sha256 written by record.
cp testdata/sample/port-rs/cmd/godriver/main.go ${NEG}/negative-godriver.go
printf '\n// changed after record\n' >> testdata/sample/port-rs/cmd/godriver/main.go
"$GO" gate testdata/sample/port-rs >${NEG}/negative-driver.err 2>&1
expect_fail "gate rejects a changed cmd/godriver/main.go" $?
grep -q 'stale driver' ${NEG}/negative-driver.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-driver.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-godriver.go testdata/sample/port-rs/cmd/godriver/main.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring cmd/godriver/main.go" $?

# 76. portctl integrity: check's wrapper talks to cmd/portctl/main.go; a modified copy could lie for
#     the port, so gate verifies it against the bridge template.
cp testdata/sample/port-rs/cmd/portctl/main.go ${NEG}/negative-portctl.go
printf '\n// changed after record\n' >> testdata/sample/port-rs/cmd/portctl/main.go
"$GO" gate testdata/sample/port-rs >${NEG}/negative-portctl.err 2>&1
expect_fail "gate rejects a changed cmd/portctl/main.go" $?
grep -q 'stale generated file' ${NEG}/negative-portctl.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-portctl.err)"; failures=$((failures + 1)); }
cp ${NEG}/negative-portctl.go testdata/sample/port-rs/cmd/portctl/main.go
"$GO" gate testdata/sample/port-rs >/dev/null 2>&1
expect_ok "the sample crate gates after restoring cmd/portctl/main.go" $?

# 56. known-diffs: a wrong port fails gate; listing its mismatch in known-diffs.json (with a why) lets the gate
#     pass and prints how many were accepted; fixing the port makes that entry stale and gate must fail again.
mkdir -p ${NEG}/negative-knowndiff && cd ${NEG}/negative-knowndiff
cat > u.ts <<'TSUNIT'
export function twice(n: number): number {
  return n * 2
}
TSUNIT
printf 'module negknowndiff\n\ngo 1.24\n' > go.mod
"$GO" scaffold --unit u.ts go-ports/u-go >/dev/null 2>&1
sed -i '' "s|example.com/u-go|negknowndiff/go-ports/u-go|g" go-ports/u-go/*.go go-ports/u-go/golang-anything.json go-ports/u-go/cmd/*/main.go 2>/dev/null
"$GO" record --unit u.ts go-ports/u-go >/dev/null 2>&1
cat > go-ports/u-go/port.go <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice}

func twice(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	if n == 7 {
		return 0, nil
	}
	return n * 2, nil
}
GOPORT
gofmt -w go-ports/u-go/port.go
"$GO" bridge go-ports/u-go >/dev/null 2>&1
"$GO" gate go-ports/u-go >/dev/null 2>&1
expect_fail "gate rejects a wrong port before any known-diff" $?
cat > go-ports/u-go/known-diffs.json <<'JSONKNOWN'
[{"fn":"twice","args":[7],"why":"the recorded call is accepted for this control"}]
JSONKNOWN
"$GO" gate --accept-known-diffs 1 go-ports/u-go >${NEG}/negative-knowndiff/accept.err 2>&1
expect_ok "gate passes with the accepted known-diff" $?
grep -q 'known differences accepted:' ${NEG}/negative-knowndiff/accept.err ||
  { printf 'FAIL  gate did not report the accepted known-diff: %s\n' "$(head -1 ${NEG}/negative-knowndiff/accept.err)"; failures=$((failures + 1)); }
cat > go-ports/u-go/port.go <<'GOPORT2'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice}

func twice(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	return n * 2, nil
}
GOPORT2
gofmt -w go-ports/u-go/port.go
"$GO" gate go-ports/u-go >${NEG}/negative-knowndiff/stale.err 2>&1
expect_fail "gate rejects a stale known-diff after the port is fixed" $?
grep -qE 'stale known-diff|known diffs' ${NEG}/negative-knowndiff/stale.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-knowndiff/stale.err)"; failures=$((failures + 1)); }
# 60. known-diffs schema: unknown fields and missing args are rejected before matching, so a typo cannot
#     silently accept a zero-argument call.
cat > go-ports/u-go/known-diffs.json <<'JSONKNOWN'
[{"fn":"twice","args":[7],"why":"ok","argz":[1]}]
JSONKNOWN
"$GO" gate go-ports/u-go >${NEG}/negative-knowndiff/unknown.err 2>&1
expect_fail "gate rejects an unknown field in known-diffs.json" $?
grep -q 'known-diffs.json' ${NEG}/negative-knowndiff/unknown.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-knowndiff/unknown.err)"; failures=$((failures + 1)); }
cat > go-ports/u-go/known-diffs.json <<'JSONKNOWN'
[{"fn":"twice","why":"ok"}]
JSONKNOWN
"$GO" gate go-ports/u-go >${NEG}/negative-knowndiff/noargs.err 2>&1
expect_fail "gate rejects a known-diff with missing args" $?
grep -q 'known-diffs.json' ${NEG}/negative-knowndiff/noargs.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-knowndiff/noargs.err)"; failures=$((failures + 1)); }
cat > go-ports/u-go/known-diffs.json <<'JSONKNOWN'
[{"fn":"twice","args":[7],"args":[8],"why":"ok"}]
JSONKNOWN
"$GO" gate go-ports/u-go >${NEG}/negative-knowndiff/dupkey.err 2>&1
expect_fail "gate rejects a known-diff with duplicate JSON keys" $?
grep -q 'known-diffs.json' ${NEG}/negative-knowndiff/dupkey.err ||
  { printf 'FAIL  gate failed for some other reason: %s\n' "$(tail -1 ${NEG}/negative-knowndiff/dupkey.err)"; failures=$((failures + 1)); }
cd "$ROOT"
rm -rf ${NEG}/negative-knowndiff

# 81/82. Elixir/Scala bridge wrappers are template-checked by gate; a changed port.exs/Port.scala must fail.
tmp=$(mktemp -d)
cp -R "$ROOT/testdata/sample" "$tmp/sample"
crate="$tmp/sample/port-rs"
"$GO" bridge "$crate" >/dev/null 2>&1
cp "$crate/port.exs" "$tmp/port.exs.orig"
printf '\n// changed after bridge\n' >> "$crate/port.exs"
"$GO" gate "$crate" >"$tmp/elixir.err" 2>&1
expect_fail "gate rejects a modified port.exs against the bridge template" $?
grep -q 'stale generated file: port.exs' "$tmp/elixir.err" ||
  { printf 'FAIL  port.exs was not rejected as stale: %s\n' "$(tail -1 "$tmp/elixir.err")"; failures=$((failures + 1)); }
cp "$tmp/port.exs.orig" "$crate/port.exs"
cp "$crate/Port.scala" "$tmp/Port.scala.orig"
printf '\n// changed after bridge\n' >> "$crate/Port.scala"
"$GO" gate "$crate" >"$tmp/scala.err" 2>&1
expect_fail "gate rejects a modified Port.scala against the bridge template" $?
grep -q 'stale generated file: Port.scala' "$tmp/scala.err" ||
  { printf 'FAIL  Port.scala was not rejected as stale: %s\n' "$(tail -1 "$tmp/scala.err")"; failures=$((failures + 1)); }
rm -rf "$tmp"

# ---------------------------------------------------------------------------
# F2-QA: negative controls for the commands added after the original table.
#
# The F1 audit found these commands had no control that could go red. Each
# block below starts from a passing invocation (the guard) before asserting the
# refusal or failure. Flags stay before paths. Where a command still reports a
# problem with exit 0 (the audit's BLIND / exit-code findings), the control is
# a content assertion and says so; the `N controls` count below stays the count
# of checks that require a non-zero exit, matching docs/project/CONTRACT.md section 5.
# ---------------------------------------------------------------------------

# expect_text is the content-only assertion used where the command's exit code is not a
# contract yet. It does not increment the control count.
expect_text() {
  local what="$1"
  local file="$2"
  local text="$3"
  if grep -qF -- "$text" "$file"; then
    printf 'ok    %s\n' "$what"
  else
    printf 'FAIL  %s did not print the expected content\n' "$what"
    failures=$((failures + 1))
  fi
}

sample="$ROOT/testdata/sample/port-rs"

# 83. cases: --write is only meaningful with --minimize, and a malformed JSONL line is an error,
#     not a silently smaller case set.
"$GO" cases --stats "$sample" >/dev/null 2>&1
expect_ok "guard: cases summarizes the sample crate" $?
cp -R "$sample" "$NEG/qa-cases"
"$GO" cases --write "$NEG/qa-cases" >"$NEG/qa-cases-write.err" 2>&1
expect_fail "cases rejects --write without --minimize" $?
grep -q 'write requires --minimize' "$NEG/qa-cases-write.err" ||
  { printf 'FAIL  cases failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cases-write.err")"; failures=$((failures + 1)); }
cp -R "$sample" "$NEG/qa-cases-bad"
printf '{not json\n' > "$NEG/qa-cases-bad/cases.jsonl"
"$GO" cases "$NEG/qa-cases-bad" >"$NEG/qa-cases-bad.err" 2>&1
expect_fail "cases rejects a malformed cases.jsonl line" $?

# 84. projects: an existing folder with no projects, a missing folder, a file passed as a folder,
#     and a negative depth are all failures (F1-FIX).
"$GO" projects --json "$ROOT/testdata/sample" >/dev/null 2>&1
expect_ok "guard: projects lists a folder with a project" $?
mkdir -p "$NEG/qa-projects-empty"
"$GO" projects "$NEG/qa-projects-empty" >"$NEG/qa-projects-empty.err" 2>&1
expect_fail "projects rejects an existing folder with no projects" $?
grep -q 'no projects found under' "$NEG/qa-projects-empty.err" ||
  { printf 'FAIL  projects failed for some other reason: %s\n' "$(head -1 "$NEG/qa-projects-empty.err")"; failures=$((failures + 1)); }
"$GO" projects "$NEG/qa-projects-missing" >"$NEG/qa-projects-missing.err" 2>&1
expect_fail "projects rejects a missing folder" $?
touch "$NEG/qa-projects-file"
"$GO" projects "$NEG/qa-projects-file" >"$NEG/qa-projects-file.err" 2>&1
expect_fail "projects rejects a file passed as a folder" $?
grep -q 'is not a folder' "$NEG/qa-projects-file.err" ||
  { printf 'FAIL  projects failed for some other reason: %s\n' "$(head -1 "$NEG/qa-projects-file.err")"; failures=$((failures + 1)); }
"$GO" projects --depth -1 "$ROOT/testdata/sample" >"$NEG/qa-projects-depth.err" 2>&1
expect_fail "projects rejects a negative depth" $?
grep -q 'depth must not be negative' "$NEG/qa-projects-depth.err" ||
  { printf 'FAIL  projects failed for some other reason: %s\n' "$(head -1 "$NEG/qa-projects-depth.err")"; failures=$((failures + 1)); }

# 85. coverage: coverage.json must agree with itself, malformed JSON is not an empty report, and an
#     interval index that is not an integer is refused (F1-FIX for the first two).
"$GO" coverage "$sample" >/dev/null 2>&1
expect_ok "guard: coverage reads the sample report" $?
cp -R "$sample" "$NEG/qa-cov-bad"
sed -i '' 's/"percent": 100/"percent": 99.9/' "$NEG/qa-cov-bad/coverage.json"
"$GO" coverage "$NEG/qa-cov-bad" >"$NEG/qa-cov-bad.err" 2>&1
expect_fail "coverage rejects a percent that disagrees with covered/total" $?
grep -q 'coverage.json:' "$NEG/qa-cov-bad.err" ||
  { printf 'FAIL  coverage failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cov-bad.err")"; failures=$((failures + 1)); }
cp -R "$sample" "$NEG/qa-cov-trunc"
printf '{"covered":2\n' > "$NEG/qa-cov-trunc/coverage.json"
"$GO" coverage "$NEG/qa-cov-trunc" >"$NEG/qa-cov-trunc.err" 2>&1
expect_fail "coverage rejects malformed coverage.json" $?
"$GO" coverage --interval 'count:x:0:1' "$sample" >"$NEG/qa-cov-interval.err" 2>&1
expect_fail "coverage rejects an interval with a non-numeric index" $?
grep -q 'bad index' "$NEG/qa-cov-interval.err" ||
  { printf 'FAIL  coverage failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cov-interval.err")"; failures=$((failures + 1)); }

# 86. log: a missing repository is an error; a malformed audit line is currently ignored (BLIND:
#     the command still exits 0), so the content assertion records what it does with that line.
mkdir -p "$NEG/qa-log/work"
printf '%s\n' '{"at":"2024-01-01T00:00:00Z","command":"enable","crate":"c","result":"ok"}' > "$NEG/qa-log/work/audit.jsonl"
"$GO" log "$NEG/qa-log" >"$NEG/qa-log.out" 2>&1
expect_ok "guard: log prints a valid audit entry" $?
"$GO" log "$NEG/qa-log-missing" >"$NEG/qa-log-missing.err" 2>&1
expect_fail "log rejects a missing repository root" $?
printf '%s\n' '{not json' >> "$NEG/qa-log/work/audit.jsonl"
"$GO" log --json "$NEG/qa-log" >"$NEG/qa-log-json.out" 2>"$NEG/qa-log-json.err"
if python3 - "$NEG/qa-log-json.out" <<'PY'
import json
import sys
rows = json.load(open(sys.argv[1]))
if len(rows) == 1 and rows[0].get("command") == "enable":
    sys.exit(0)
sys.exit(1)
PY
then
  printf 'ok    content: log ignores a malformed audit line (BLIND: still exits 0)\n'
else
  printf 'FAIL  log accepted the malformed audit line into its JSON output\n'
  failures=$((failures + 1))
fi

# 87. rules: an all-whitespace --add is refused and leaves the file alone; reading an empty repo
#     must not create RULES.md (F1-FIX).
mkdir -p "$NEG/qa-rules"
"$GO" rules --add 'keep zero' "$NEG/qa-rules" >/dev/null 2>&1
expect_ok "guard: rules appends a rule" $?
"$GO" rules --add '   ' "$NEG/qa-rules" >"$NEG/qa-rules-empty.err" 2>&1
expect_fail "rules rejects an empty --add value" $?
grep -q 'needs a non-empty rule' "$NEG/qa-rules-empty.err" ||
  { printf 'FAIL  rules failed for some other reason: %s\n' "$(head -1 "$NEG/qa-rules-empty.err")"; failures=$((failures + 1)); }
if [ "$(grep -c '^- ' "$NEG/qa-rules/RULES.md")" -eq 1 ]; then
  printf 'ok    content: a rejected rules --add did not rewrite RULES.md\n'
else
  printf 'FAIL  a rejected rules --add changed RULES.md\n'
  failures=$((failures + 1))
fi
mkdir -p "$NEG/qa-rules-empty"
"$GO" rules "$NEG/qa-rules-empty" >/dev/null 2>&1
rules_rc=$?
if [ "$rules_rc" -eq 0 ] && [ ! -e "$NEG/qa-rules-empty/RULES.md" ]; then
  printf 'ok    content: reading rules does not create RULES.md\n'
else
  printf 'FAIL  reading rules created RULES.md\n'
  failures=$((failures + 1))
fi

# 88. contract: a mismatched --check digest and a manifest edited after recording are errors.
"$GO" contract "$sample" >/dev/null 2>&1
expect_ok "guard: contract verifies the sample crate" $?
"$GO" contract --check deadbeef "$sample" >"$NEG/qa-contract-check.err" 2>&1
expect_fail "contract rejects a mismatched --check digest" $?
grep -q 'digest mismatch' "$NEG/qa-contract-check.err" ||
  { printf 'FAIL  contract failed for some other reason: %s\n' "$(head -1 "$NEG/qa-contract-check.err")"; failures=$((failures + 1)); }
cp -R "$sample" "$NEG/qa-contract"
printf ' ' >> "$NEG/qa-contract/golang-anything.json"
"$GO" contract "$NEG/qa-contract" >"$NEG/qa-contract-manifest.err" 2>&1
expect_fail "contract rejects a manifest changed after record" $?
grep -q 'manifest changed since record' "$NEG/qa-contract-manifest.err" ||
  { printf 'FAIL  contract failed for some other reason: %s\n' "$(head -1 "$NEG/qa-contract-manifest.err")"; failures=$((failures + 1)); }

# 89. docs: an unknown explain topic and a brief of a folder without a manifest are errors.
"$GO" docs explain inputs >/dev/null 2>&1
expect_ok "guard: docs explains a known topic" $?
"$GO" docs explain no-such-topic >"$NEG/qa-docs-topic.err" 2>&1
expect_fail "docs rejects an unknown explain topic" $?
grep -q 'unknown docs topic' "$NEG/qa-docs-topic.err" ||
  { printf 'FAIL  docs failed for some other reason: %s\n' "$(head -1 "$NEG/qa-docs-topic.err")"; failures=$((failures + 1)); }
"$GO" docs brief "$NEG/qa-docs-missing" >"$NEG/qa-docs-brief.err" 2>&1
expect_fail "docs brief rejects a folder without a manifest" $?
cp -R "$sample" "$NEG/qa-docs-badcases"
printf '{not json\n' > "$NEG/qa-docs-badcases/cases.jsonl"
"$GO" docs brief "$NEG/qa-docs-badcases" >"$NEG/qa-docs-badcases.out" 2>&1
docs_rc=$?
if [ "$docs_rc" -eq 0 ]; then
  expect_text "content: docs brief reports malformed cases" "$NEG/qa-docs-badcases.out" "recording: cases.jsonl could not be read:"
else
  printf 'FAIL  docs brief failed on malformed cases (the BLIND control expected the current exit-0 behavior): %s\n' "$(head -1 "$NEG/qa-docs-badcases.out")"
  failures=$((failures + 1))
fi

# 90. next: a folder without a manifest is an error; malformed cases currently mean "no cases"
#     and exit 0 (BLIND), recorded as a content assertion.
"$GO" next --json "$sample" >/dev/null 2>&1
expect_ok "guard: next suggests a step for the sample crate" $?
"$GO" next "$NEG/qa-next-missing" >"$NEG/qa-next-missing.err" 2>&1
expect_fail "next rejects a folder without a manifest" $?
cp -R "$sample" "$NEG/qa-next-badcases"
printf '{not json\n' > "$NEG/qa-next-badcases/cases.jsonl"
"$GO" next "$NEG/qa-next-badcases" >"$NEG/qa-next-badcases.out" 2>&1
next_rc=$?
if [ "$next_rc" -eq 0 ]; then
  expect_text "content: next treats malformed cases as no cases (BLIND: exits 0)" "$NEG/qa-next-badcases.out" "no cases.jsonl yet"
else
  printf 'FAIL  next failed on malformed cases (the BLIND control expected the current exit-0 behavior): %s\n' "$(head -1 "$NEG/qa-next-badcases.out")"
  failures=$((failures + 1))
fi

# 91. confidence: an inconsistent or malformed coverage.json is an error, not a note (F1-FIX).
"$GO" confidence "$sample" >/dev/null 2>&1
expect_ok "guard: confidence summarizes the sample crate" $?
cp -R "$sample" "$NEG/qa-confidence-bad"
sed -i '' 's/"percent": 100/"percent": 99.9/' "$NEG/qa-confidence-bad/coverage.json"
"$GO" confidence "$NEG/qa-confidence-bad" >"$NEG/qa-confidence-bad.err" 2>&1
expect_fail "confidence rejects inconsistent coverage" $?
grep -q 'coverage.json:' "$NEG/qa-confidence-bad.err" ||
  { printf 'FAIL  confidence failed for some other reason: %s\n' "$(head -1 "$NEG/qa-confidence-bad.err")"; failures=$((failures + 1)); }
cp -R "$sample" "$NEG/qa-confidence-trunc"
printf '{"covered":2\n' > "$NEG/qa-confidence-trunc/coverage.json"
"$GO" confidence "$NEG/qa-confidence-trunc" >"$NEG/qa-confidence-trunc.err" 2>&1
expect_fail "confidence rejects malformed coverage.json" $?

# 92. new: a name with a path separator is refused before anything is created, and a non-empty
#     target is refused (E2-SPEC).
"$GO" new --name demo "$NEG/qa-new" >/dev/null 2>&1
expect_ok "guard: new creates a named app" $?
"$GO" new --name '../escape' "$NEG/qa-escape" >"$NEG/qa-new-name.err" 2>&1
expect_fail "new rejects a name with a path separator" $?
grep -q 'invalid name' "$NEG/qa-new-name.err" ||
  { printf 'FAIL  new failed for some other reason: %s\n' "$(head -1 "$NEG/qa-new-name.err")"; failures=$((failures + 1)); }
if [ ! -e "$NEG/qa-escape" ]; then
  printf 'ok    content: a rejected new name created nothing\n'
else
  printf 'FAIL  a rejected new name created %s\n' "$NEG/qa-escape"
  failures=$((failures + 1))
fi
"$GO" new --name demo "$NEG/qa-new" >"$NEG/qa-new-nonempty.err" 2>&1
expect_fail "new rejects a non-empty folder" $?
grep -q 'is not empty' "$NEG/qa-new-nonempty.err" ||
  { printf 'FAIL  new failed for some other reason: %s\n' "$(head -1 "$NEG/qa-new-nonempty.err")"; failures=$((failures + 1)); }

# 93. worth-it: profiling succeeds on a small local node workload, a missing workload is a usage
#     error, and a workload that exits non-zero is reported as a failure.
mkdir -p "$NEG/qa-worth/repo"
cat > "$NEG/qa-worth/repo/workload.mjs" <<'JSWORK'
function hot(n) { let s = 0; for (let i = 0; i < n; i++) s += i % 7; return s }
let total = 0
for (let i = 0; i < 5; i++) total += hot(200000)
console.log(total)
JSWORK
printf 'process.exit(3)\n' > "$NEG/qa-worth/repo/fail.mjs"
"$GO" worth-it "$NEG/qa-worth/repo" -- workload.mjs >"$NEG/qa-worth/ok.out" 2>"$NEG/qa-worth/ok.err"
expect_ok "guard: worth-it profiles a local node workload" $?
"$GO" worth-it "$NEG/qa-worth/repo" >"$NEG/qa-worth-missing.err" 2>&1
expect_fail "worth-it rejects a missing workload" $?
grep -q 'worth-it takes one repo' "$NEG/qa-worth-missing.err" ||
  { printf 'FAIL  worth-it failed for some other reason: %s\n' "$(head -1 "$NEG/qa-worth-missing.err")"; failures=$((failures + 1)); }
"$GO" worth-it "$NEG/qa-worth/repo" -- fail.mjs >"$NEG/qa-worth-fail.err" 2>&1
expect_fail "worth-it reports a failing workload" $?
grep -q 'the workload failed' "$NEG/qa-worth-fail.err" ||
  { printf 'FAIL  worth-it failed for some other reason: %s\n' "$(tail -1 "$NEG/qa-worth-fail.err")"; failures=$((failures + 1)); }

# 94. obligations: a missing repository and a --write target that is a directory are errors.
"$GO" obligations --json "$ROOT/testdata/sample" >/dev/null 2>&1
expect_ok "guard: obligations lists a repository's exports" $?
"$GO" obligations "$NEG/qa-obligations-missing" >"$NEG/qa-obligations-missing.err" 2>&1
expect_fail "obligations rejects a missing repository" $?
"$GO" obligations --write "$NEG" "$ROOT/testdata/sample" >"$NEG/qa-obligations-write.err" 2>&1
expect_fail "obligations rejects a --write target that is a directory" $?

# 95. spec: approval and check are wired, and unknown cases, changed cases, unapproved cases and a
#     failing --run are all non-zero (E2-SPEC).
"$GO" new --name specdemo "$NEG/qa-spec" >/dev/null 2>&1
"$GO" spec approve "$NEG/qa-spec" >/dev/null 2>&1
"$GO" spec check --run "$NEG/qa-spec" >/dev/null 2>&1
expect_ok "guard: spec approve/check --run passes for the new app" $?
"$GO" spec approve --case missing "$NEG/qa-spec" >"$NEG/qa-spec-case.err" 2>&1
expect_fail "spec approve rejects an unknown --case" $?
grep -q 'named cases not found' "$NEG/qa-spec-case.err" ||
  { printf 'FAIL  spec approve failed for some other reason: %s\n' "$(head -1 "$NEG/qa-spec-case.err")"; failures=$((failures + 1)); }
cp "$NEG/qa-spec/spec/cases/hello.json" "$NEG/qa-spec-hello.json"
printf '{"name":"hello","args":[],"stdout":"goodbye\\n"}\n' > "$NEG/qa-spec/spec/cases/hello.json"
"$GO" spec check "$NEG/qa-spec" >"$NEG/qa-spec-changed.err" 2>&1
expect_fail "spec check rejects a case changed after approval" $?
grep -q 'cases are not approved or have changed' "$NEG/qa-spec-changed.err" ||
  { printf 'FAIL  spec check failed for some other reason: %s\n' "$(head -1 "$NEG/qa-spec-changed.err")"; failures=$((failures + 1)); }
cp "$NEG/qa-spec-hello.json" "$NEG/qa-spec/spec/cases/hello.json"
printf 'package main\n\nimport "fmt"\n\nfunc main() { fmt.Println("goodbye") }\n' > "$NEG/qa-spec/main.go"
"$GO" spec check --run "$NEG/qa-spec" >"$NEG/qa-spec-run.err" 2>&1
expect_fail "spec check --run rejects a failing app case" $?
grep -q 'failing cases' "$NEG/qa-spec-run.err" ||
  { printf 'FAIL  spec check --run failed for some other reason: %s\n' "$(head -1 "$NEG/qa-spec-run.err")"; failures=$((failures + 1)); }
"$GO" new --name unapproved "$NEG/qa-spec-fresh" >/dev/null 2>&1
"$GO" spec check "$NEG/qa-spec-fresh" >"$NEG/qa-spec-unapproved.err" 2>&1
expect_fail "spec check rejects an unapproved case" $?
grep -q 'cases are not approved or have changed' "$NEG/qa-spec-unapproved.err" ||
  { printf 'FAIL  spec check failed for some other reason: %s\n' "$(head -1 "$NEG/qa-spec-unapproved.err")"; failures=$((failures + 1)); }

# 96. selftest: an unusable TMPDIR must be reported as a failure and must not write into the
#     current directory (F1-FIX).
"$GO" selftest >/dev/null 2>&1
expect_ok "guard: selftest passes on a usable TMPDIR" $?
mkdir -p "$NEG/qa-selftest-cwd"
touch "$NEG/qa-selftest-notadir"
(cd "$NEG/qa-selftest-cwd" && TMPDIR="$NEG/qa-selftest-notadir" "$GO" selftest) >"$NEG/qa-selftest.out" 2>&1
expect_fail "selftest fails when TMPDIR is unusable" $?
grep -q 'selftest failed' "$NEG/qa-selftest.out" ||
  { printf 'FAIL  selftest failed for some other reason: %s\n' "$(head -1 "$NEG/qa-selftest.out")"; failures=$((failures + 1)); }
if [ -z "$(ls -A "$NEG/qa-selftest-cwd")" ]; then
  printf 'ok    content: selftest failed without writing into the current directory\n'
else
  printf 'FAIL  selftest wrote into the current directory when TMPDIR failed\n'
  failures=$((failures + 1))
fi

# 97. result: ids are plain names, a second JSON value is not silently ignored, negative slices are
#     errors, and array pointers use canonical indices (F1-FIX).
mkdir -p "$NEG/qa-results" "$NEG/qa-result-parent"
printf '{"inside":true}\n' > "$NEG/qa-results/ok.json"
printf '{"outside":true}\n' > "$NEG/qa-result-parent/secret.json"
printf '{"a":1} trailing\n' > "$NEG/qa-results/bad.json"
printf '["zero","one"]\n' > "$NEG/qa-results/arr.json"
"$GO" result --dir="$NEG/qa-results" ok >/dev/null 2>&1
expect_ok "guard: result reads a saved JSON value" $?
"$GO" result --dir="$NEG/qa-results" ../secret >"$NEG/qa-result-id.err" 2>&1
expect_fail "result rejects a path-traversal id" $?
grep -q 'must be a plain file name' "$NEG/qa-result-id.err" ||
  { printf 'FAIL  result failed for some other reason: %s\n' "$(head -1 "$NEG/qa-result-id.err")"; failures=$((failures + 1)); }
"$GO" result --dir="$NEG/qa-results" bad >"$NEG/qa-result-trailing.err" 2>&1
expect_fail "result rejects trailing data after the JSON value" $?
grep -q 'trailing data after the JSON value' "$NEG/qa-result-trailing.err" ||
  { printf 'FAIL  result failed for some other reason: %s\n' "$(head -1 "$NEG/qa-result-trailing.err")"; failures=$((failures + 1)); }
"$GO" result --dir="$NEG/qa-results" --offset=-1 ok >"$NEG/qa-result-offset.err" 2>&1
expect_fail "result rejects a negative offset" $?
grep -q 'offset must not be negative' "$NEG/qa-result-offset.err" ||
  { printf 'FAIL  result failed for some other reason: %s\n' "$(head -1 "$NEG/qa-result-offset.err")"; failures=$((failures + 1)); }
"$GO" result --dir="$NEG/qa-results" --pointer=/01 arr >"$NEG/qa-result-pointer.err" 2>&1
expect_fail "result rejects a non-canonical array index" $?
grep -q 'bad index' "$NEG/qa-result-pointer.err" ||
  { printf 'FAIL  result failed for some other reason: %s\n' "$(head -1 "$NEG/qa-result-pointer.err")"; failures=$((failures + 1)); }

# 98. explore: state exploration needs a class, and a negative --states limit is an error (F1-FIX).
"$GO" explore "$sample" >"$NEG/qa-explore-classless.err" 2>&1
expect_fail "explore refuses a unit with no explorable class" $?
grep -q 'exports no class that crosses the bridge' "$NEG/qa-explore-classless.err" ||
  { printf 'FAIL  explore refused for some other reason: %s\n' "$(head -1 "$NEG/qa-explore-classless.err")"; failures=$((failures + 1)); }
"$GO" explore --states -1 "$sample" >"$NEG/qa-explore.err" 2>&1
expect_fail "explore rejects a negative state limit" $?
grep -q 'states must not be negative' "$NEG/qa-explore.err" ||
  { printf 'FAIL  explore failed for some other reason: %s\n' "$(head -1 "$NEG/qa-explore.err")"; failures=$((failures + 1)); }

# 99. equiv: a matching reference passes, a missing --reference and a reference that differs are
#     errors. The throwaway copy carries a go.mod so the Go driver can build outside this repo.
crate="$NEG/qa-crate"
cp -R "$sample" "$crate"
printf 'module github.com/XiaoBinGan/golang-anything/testdata/sample/port-rs\n\ngo 1.24\n' > "$crate/go.mod"
cp "$crate/port.go" "$NEG/qa-ref-same.go"
"$GO" equiv --reference "$NEG/qa-ref-same.go" "$crate" >/dev/null 2>&1
expect_ok "guard: equiv accepts a matching reference port" $?
"$GO" equiv "$crate" >"$NEG/qa-equiv-noref.err" 2>&1
expect_fail "equiv rejects a missing --reference" $?
grep -q 'reference is required' "$NEG/qa-equiv-noref.err" ||
  { printf 'FAIL  equiv failed for some other reason: %s\n' "$(head -1 "$NEG/qa-equiv-noref.err")"; failures=$((failures + 1)); }
cp "$crate/port.go" "$NEG/qa-ref-diff.go"
sed -i '' 's/return float64(n), nil/return float64(n + 1), nil/' "$NEG/qa-ref-diff.go"
"$GO" equiv --reference "$NEG/qa-ref-diff.go" "$crate" >"$NEG/qa-equiv-diff.err" 2>&1
expect_fail "equiv rejects a reference that differs on cases" $?
grep -q 'reference port differs' "$NEG/qa-equiv-diff.err" ||
  { printf 'FAIL  equiv failed for some other reason: %s\n' "$(head -1 "$NEG/qa-equiv-diff.err")"; failures=$((failures + 1)); }

# 100. mutate: a missing --variant file and a folder without port.go are errors.
"$GO" mutate --limit 1 "$crate" >/dev/null 2>&1
expect_fail "guard: mutate reports a surviving variant" $?
"$GO" mutate --variant "$NEG/qa-missing-variant.go" "$crate" >"$NEG/qa-mutate-variant.err" 2>&1
expect_fail "mutate rejects a missing --variant file" $?
"$GO" mutate "$NEG/qa-no-crate" >"$NEG/qa-mutate-crate.err" 2>&1
expect_fail "mutate rejects a folder without port.go" $?

# 101. app inspect: recorded CLI cases and capture traces are separate roots; each rejects the other's
#      mode flags (A2-WIRE).
mkdir -p "$NEG/qa-cli-inspect/golang-anything-cases"
printf '[{"name":"help","argv":["--help"],"exit":0}]\n' > "$NEG/qa-cli-inspect/golang-anything-cases/cases.json"
"$GO" app inspect --json "$NEG/qa-cli-inspect" >/dev/null 2>&1
expect_ok "guard: app inspect reads recorded CLI cases" $?
"$GO" app inspect --method GET "$NEG/qa-cli-inspect" >"$NEG/qa-inspect-cli.err" 2>&1
expect_fail "app inspect rejects capture-only flags on a CLI recording" $?
grep -q 'applies only to a capture root' "$NEG/qa-inspect-cli.err" ||
  { printf 'FAIL  app inspect failed for some other reason: %s\n' "$(head -1 "$NEG/qa-inspect-cli.err")"; failures=$((failures + 1)); }
mkdir -p "$NEG/qa-trace-inspect"
printf '%s\n' '{"index":1,"method":"GET","status":200,"request_bytes":0,"response_bytes":10,"elapsed_ms":5,"result":"metadata"}' > "$NEG/qa-trace-inspect/trace.jsonl"
"$GO" app inspect --json "$NEG/qa-trace-inspect" >/dev/null 2>&1
expect_ok "guard: app inspect reads capture trace rows" $?
"$GO" app inspect --name x "$NEG/qa-trace-inspect" >"$NEG/qa-inspect-trace.err" 2>&1
expect_fail "app inspect rejects CLI-only --name on a capture trace" $?
grep -q 'cannot be used with a capture trace.jsonl root' "$NEG/qa-inspect-trace.err" ||
  { printf 'FAIL  app inspect failed for some other reason: %s\n' "$(head -1 "$NEG/qa-inspect-trace.err")"; failures=$((failures + 1)); }

# 102. front-door drift: the usage error is counted; a stale report still exits 0, which is the F1
#      audit's exit-code finding, so staleness is a content assertion (BLIND for the exit code).
mkdir -p "$NEG/qa-drift"
printf 'package main\n' > "$NEG/qa-drift/main.go"
printf 'x\n' > "$NEG/qa-drift/go-app"
touch -t 202001010000 "$NEG/qa-drift/go-app"
touch -t 201901010000 "$NEG/qa-drift/main.go"
"$GO" front-door drift "$NEG/qa-drift" >"$NEG/qa-drift-current.out" 2>&1
expect_ok "guard: front-door drift reports a current binary" $?
touch -t 203101010000 "$NEG/qa-drift/main.go"
"$GO" front-door drift "$NEG/qa-drift" >"$NEG/qa-drift-stale.out" 2>&1
expect_text "content: front-door drift reports a stale source (exit code not asserted: stays 0)" "$NEG/qa-drift-stale.out" "front door is stale: main.go is newer than the binary"
"$GO" front-door drift >"$NEG/qa-drift-usage.err" 2>&1
expect_fail "front-door drift rejects a missing folder argument" $?
grep -q 'takes one front door folder' "$NEG/qa-drift-usage.err" ||
  { printf 'FAIL  front-door drift failed for some other reason: %s\n' "$(head -1 "$NEG/qa-drift-usage.err")"; failures=$((failures + 1)); }

# 103. app capture: one real loopback capture is the guard, then the option and mode-mix refusals
#      fixed by A2-WIRE.
cat > "$NEG/qa_capture_probe.py" <<'PY'
import http.server, socketserver, threading, subprocess, sys, os, http.client

class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def do_GET(self):
        body = b"hello"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *a):
        pass

class S(socketserver.ThreadingTCPServer):
    allow_reuse_address = True

go, out = sys.argv[1], sys.argv[2]
if os.path.exists(out):
    print("probe out already exists: %s" % out, file=sys.stderr)
    sys.exit(1)
srv = S(("127.0.0.1", 0), H)
port = srv.server_address[1]
threading.Thread(target=srv.serve_forever, daemon=True).start()
p = subprocess.Popen([go, "app", "capture", "--upstream", "127.0.0.1:%d" % port, "--out", out,
                      "--listen", "0", "--requests", "1", "--timeout", "5s", "--save-cases"],
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
addr = None
for line in p.stderr:
    if "Capturing on" in line or "capture listening on" in line:
        addr = line.strip().split()[-1].removeprefix("http://")
        break
if not addr:
    o, e = p.communicate(timeout=10)
    print("capture did not report listener: rc=%s out=%r err=%r" % (p.returncode, o, e), file=sys.stderr)
    sys.exit(1)
try:
    c = http.client.HTTPConnection(addr, timeout=5)
    c.request("GET", "/ok?visible=yes")
    r = c.getresponse()
    body = r.read()
    if r.status != 200 or body != b"hello":
        print("bad upstream answer: %s %r" % (r.status, body), file=sys.stderr)
        sys.exit(1)
except Exception as e:
    print("request failed: %r" % (e,), file=sys.stderr)
    sys.exit(1)
o, e = p.communicate(timeout=10)
srv.shutdown()
if p.returncode != 0 or not os.path.exists(os.path.join(out, "trace.jsonl")):
    print("capture failed: rc=%s out=%r err=%r" % (p.returncode, o, e), file=sys.stderr)
    sys.exit(1)
PY
python3 "$NEG/qa_capture_probe.py" "$GO" "$NEG/qa-cap-guard"
expect_ok "guard: app capture proxies one request and writes a trace" $?
"$GO" app capture >"$NEG/qa-cap-noout.err" 2>&1
expect_fail "app capture rejects a missing --out" $?
grep -q 'no --out' "$NEG/qa-cap-noout.err" ||
  { printf 'FAIL  app capture failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cap-noout.err")"; failures=$((failures + 1)); }
"$GO" app capture --upstream 127.0.0.1:0 --out "$NEG/qa-cap-bad-upstream" --listen 0 --requests 1 >"$NEG/qa-cap-upstream.err" 2>&1
expect_fail "app capture rejects upstream port zero" $?
grep -q 'nonzero port' "$NEG/qa-cap-upstream.err" ||
  { printf 'FAIL  app capture failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cap-upstream.err")"; failures=$((failures + 1)); }
mkdir -p "$NEG/qa-cap-existing"
"$GO" app capture --upstream 127.0.0.1:9 --out "$NEG/qa-cap-existing" --listen 0 --requests 1 >"$NEG/qa-cap-existing.err" 2>&1
expect_fail "app capture refuses to reuse an existing --out directory" $?
grep -q 'create a new capture directory' "$NEG/qa-cap-existing.err" ||
  { printf 'FAIL  app capture failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cap-existing.err")"; failures=$((failures + 1)); }
"$GO" app capture --upstream 127.0.0.1:9 --out "$NEG/qa-cap-mixed" --listen 0 --requests 1 --command /usr/bin/true "$NEG" >"$NEG/qa-cap-mixed.err" 2>&1
expect_fail "app capture rejects mixing HTTP flags with legacy recording" $?
grep -q 'belongs to HTTP capture mode' "$NEG/qa-cap-mixed.err" ||
  { printf 'FAIL  app capture failed for some other reason: %s\n' "$(head -1 "$NEG/qa-cap-mixed.err")"; failures=$((failures + 1)); }

# 104. app shadow-replay: a matching adapter passes, while a missing --build, a differing output and
#      an unmet --expected count are errors.
cat > "$NEG/qa-shadow-ok.sh" <<'SHADOWOK'
#!/bin/sh
IFS= read -r input
printf '%s\n' '{"check":"normalize","value":"x"}'
printf '%s\n' '{"call":"model","request":"x"}'
IFS= read -r reply
printf '%s\n' '{"output":"y"}'
SHADOWOK
cat > "$NEG/qa-shadow-bad.sh" <<'SHADOWBAD'
#!/bin/sh
IFS= read -r input
printf '%s\n' '{"check":"normalize","value":"x"}'
printf '%s\n' '{"call":"model","request":"x"}'
IFS= read -r reply
printf '%s\n' '{"output":"z"}'
SHADOWBAD
chmod +x "$NEG/qa-shadow-ok.sh" "$NEG/qa-shadow-bad.sh"
printf '%s\n' '{"input":"x","events":[{"check":"normalize","value":"x"},{"call":"model","request":"x","reply":"y"}],"output":"y"}' > "$NEG/qa-shadow-trace.jsonl"
"$GO" app shadow-replay --build "$NEG/qa-shadow-ok.sh" --inputs "$NEG/qa-shadow-trace.jsonl" --expected 1 --timeout 5 >/dev/null 2>&1
expect_ok "guard: app shadow-replay matches one trace" $?
"$GO" app shadow-replay --inputs "$NEG/qa-shadow-trace.jsonl" >"$NEG/qa-shadow-nobuild.err" 2>&1
expect_fail "app shadow-replay rejects a missing --build" $?
grep -q 'missing --build command' "$NEG/qa-shadow-nobuild.err" ||
  { printf 'FAIL  app shadow-replay failed for some other reason: %s\n' "$(head -1 "$NEG/qa-shadow-nobuild.err")"; failures=$((failures + 1)); }
"$GO" app shadow-replay --build "$NEG/qa-shadow-bad.sh" --inputs "$NEG/qa-shadow-trace.jsonl" --expected 1 --timeout 5 >"$NEG/qa-shadow-diff.out" 2>"$NEG/qa-shadow-diff.err"
expect_fail "app shadow-replay fails on differing output" $?
grep -q 'case(s) differ' "$NEG/qa-shadow-diff.err" ||
  { printf 'FAIL  app shadow-replay failed for some other reason: %s\n' "$(head -1 "$NEG/qa-shadow-diff.err")"; failures=$((failures + 1)); }
"$GO" app shadow-replay --build "$NEG/qa-shadow-ok.sh" --inputs "$NEG/qa-shadow-trace.jsonl" --expected 2 --timeout 5 >"$NEG/qa-shadow-more.out" 2>"$NEG/qa-shadow-more.err"
expect_fail "app shadow-replay rejects an expected count the trace does not meet" $?
grep -q 'empty or incomplete trace set' "$NEG/qa-shadow-more.err" ||
  { printf 'FAIL  app shadow-replay failed for some other reason: %s\n' "$(head -1 "$NEG/qa-shadow-more.err")"; failures=$((failures + 1)); }

# 105. app client-check: a suite plan passes, an unknown suite and one-sided evidence are refused,
#      and --local rejects evidence flags (A2-WIRE).
"$GO" app client-check sse >/dev/null 2>&1
expect_ok "guard: app client-check prints the sse plan" $?
"$GO" app client-check nope >"$NEG/qa-client-suite.err" 2>&1
expect_fail "app client-check rejects an unknown suite" $?
grep -q 'unknown client-check suite' "$NEG/qa-client-suite.err" ||
  { printf 'FAIL  app client-check failed for some other reason: %s\n' "$(head -1 "$NEG/qa-client-suite.err")"; failures=$((failures + 1)); }
printf '{}\n' > "$NEG/qa-client-evidence.json"
"$GO" app client-check --suite retry --original "$NEG/qa-client-evidence.json" >"$NEG/qa-client-one.err" 2>&1
expect_fail "app client-check rejects evidence with only one side" $?
grep -q 'supply both' "$NEG/qa-client-one.err" ||
  { printf 'FAIL  app client-check failed for some other reason: %s\n' "$(head -1 "$NEG/qa-client-one.err")"; failures=$((failures + 1)); }
"$GO" app client-check --local --original "$NEG/qa-client-evidence.json" >"$NEG/qa-client-local.err" 2>&1
expect_fail "app client-check rejects --original with --local" $?
grep -q 'cannot be used with --local' "$NEG/qa-client-local.err" ||
  { printf 'FAIL  app client-check failed for some other reason: %s\n' "$(head -1 "$NEG/qa-client-local.err")"; failures=$((failures + 1)); }

# 106. Rule 17's numeral reader used to stop at 十二: with fourteen languages in the docs, doccheck crashed with
#      KeyError and the rule never compared the claim. This control mutates a live 十四 claim to 十三 and requires
#      the check to name the disagreeing file, not to traceback.
cp docs/project/ROADMAP.md ${NEG}/negative-roadmap-lang.md
python3 - docs/project/ROADMAP.md <<'PYLANG'
import sys
p = sys.argv[1]
s = open(p).read()
old = '十四种语言都有块'
assert old in s
open(p, 'w').write(s.replace(old, '十三种语言都有块', 1))
PYLANG
./scripts/doccheck.sh >${NEG}/negative-lang.txt 2>&1
expect_fail "doccheck notices a fourteen-language claim changed to thirteen" $?
grep -q 'docs/project/ROADMAP.md: 十三种 language(s) with a block, the code has 14' ${NEG}/negative-lang.txt ||
  { printf 'FAIL  doccheck did not report the changed takeover count: %s\n' "$(grep -m1 FAIL ${NEG}/negative-lang.txt)"; failures=$((failures + 1)); }
cp ${NEG}/negative-roadmap-lang.md docs/project/ROADMAP.md
# 107. the Go unit tests are checks too: breaking sizeText must make its named test fail. Without this,
#      `go test ./...` could stop running an assertion (or a test could stop asserting) and every gate here
#      would stay green. One fast test is the canary for the target; the guard proves it passes when whole.
cp app/main.go "$NEG/negative-main.go"
python3 - app/main.go <<'PYGOFMT'
import sys
p = sys.argv[1]
s = open(p).read()
old = 'return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))'
new = 'return "0 KB"'
if old not in s:
    sys.exit("sizeText body changed; update negative control 106")
open(p, "w").write(s.replace(old, new, 1))
PYGOFMT
[ $? -eq 0 ] || { printf 'FAIL  negative control 106 did not apply its break to sizeText\n'; failures=$((failures + 1)); }
CGO_ENABLED=1 go test -run '^TestSizeTextKeepsTwoSignificantDigits$' ./app >"$NEG/negative-gotest.out" 2>&1
expect_fail "go test notices a broken sizeText" $?
grep -q 'TestSizeTextKeepsTwoSignificantDigits' "$NEG/negative-gotest.out" ||
  { printf 'FAIL  go test failed without naming its test: %s\n' "$(tail -1 "$NEG/negative-gotest.out")"; failures=$((failures + 1)); }
cp "$NEG/negative-main.go" app/main.go
CGO_ENABLED=1 go test -run '^TestSizeTextKeepsTwoSignificantDigits$' ./app >/dev/null 2>&1 ||
  { printf 'FAIL  go test does not pass again after restoring sizeText\n'; failures=$((failures + 1)); }

# 108. the formatting gate in `make vet` is a check with no other control: an unformatted Go file must be
#      named and must make the target exit non-zero. `make vet` is the one home of the gofmt rule, so this
#      breaks the file and lets the real target report it, then puts the file back and proves recovery.
cp internal/version/version.go "$NEG/negative-version.go"
printf '\nfunc gofmtProbe( ){ }\n' >> internal/version/version.go
make vet >"$NEG/negative-gofmt.out" 2>&1
expect_fail "make vet rejects an unformatted Go file" $?
grep -qE 'gofmt wants to change' "$NEG/negative-gofmt.out" && grep -qE 'internal/version/version.go' "$NEG/negative-gofmt.out" ||
  { printf 'FAIL  make vet did not name the unformatted file: %s\n' "$(tail -1 "$NEG/negative-gofmt.out")"; failures=$((failures + 1)); }
cp "$NEG/negative-version.go" internal/version/version.go
make vet >/dev/null 2>&1 ||
  { printf 'FAIL  make vet does not pass again after restoring version.go\n'; failures=$((failures + 1)); }


# 109. record --allow-dropped: a negative allowance is a usage error, and an allowance smaller
#      than the inputs the original lost is still a refusal. The refusal must name the real
#      number, and a failed record must leave the previous cases.jsonl byte-for-byte alone.
mkdir -p "$NEG/qa-allow/port"
cat > "$NEG/qa-allow/spin.py" <<'PYSPIN'
def spin(n: int) -> int:
    if n == 1000000:
        while True:
            pass
    return n + 1
PYSPIN
cat > "$NEG/qa-allow/port/golang-anything.json" <<'JSONALLOW'
{"schema":"golang-anything/port@1","unit":"spin.py","crate":"example.com/allow","files":["spin.py"],"exports":[{"name":"spin","params":["int"],"returns":"int","line":1,"throw_lines":[],"blocked":"","receiver":""}],"wire":"json"}
JSONALLOW
printf '{"fn":"spin","args":[1000000]}\n' > "$NEG/qa-allow/inputs.jsonl"
printf '{"fn":"spin","args":[1],"ok":2}\n' > "$NEG/qa-allow/port/cases.jsonl"
cp "$NEG/qa-allow/port/cases.jsonl" "$NEG/qa-allow/old-cases.jsonl"
"$GO" record --allow-dropped -1 "$NEG/qa-allow/port" >"$NEG/qa-allow-negative.err" 2>&1
expect_fail "record rejects a negative --allow-dropped allowance" $?
grep -q -- '--allow-dropped must be 0 or more' "$NEG/qa-allow-negative.err" ||
  { printf 'FAIL  record did not name the invalid allowance: %s\n' "$(head -1 "$NEG/qa-allow-negative.err")"; failures=$((failures + 1)); }
GOLANG_ANYTHING_CASE_TIMEOUT=0.2 "$GO" record --unit spin.py --inputs "$NEG/qa-allow/inputs.jsonl" \
  --allow-dropped 1 "$NEG/qa-allow/port" >"$NEG/qa-allow-refusal.err" 2>&1
expect_fail "record refuses a loss above --allow-dropped" $?
grep -q 'not in the recording' "$NEG/qa-allow-refusal.err" &&
  grep -q -- '--allow-dropped 2' "$NEG/qa-allow-refusal.err" ||
  { printf 'FAIL  the drop refusal did not name the lost inputs and allowance: %s\n' "$(head -2 "$NEG/qa-allow-refusal.err" | tail -1)"; failures=$((failures + 1)); }
cmp -s "$NEG/qa-allow/old-cases.jsonl" "$NEG/qa-allow/port/cases.jsonl" ||
  { printf 'FAIL  a refused --allow-dropped recording changed the old cases.jsonl\n'; failures=$((failures + 1)); }

# 110. app record --sandbox: the same probe writes its repository without the flag and is refused
#      with it. The unsandboxed run is the guard; the sandboxed case is the control.
mkdir -p "$NEG/qa-appsandbox"
cat > "$NEG/qa-appsandbox/probe.sh" <<'SHAPPSANDBOX'
#!/bin/sh
if [ "$1" = "--help" ]; then echo help; exit 0; fi
if [ "$1" = "--version" ]; then echo v1; exit 0; fi
echo x > "$(dirname "$0")/marker.txt"
echo ran
SHAPPSANDBOX
chmod +x "$NEG/qa-appsandbox/probe.sh"
"$GO" app record "$NEG/qa-appsandbox" -- "$NEG/qa-appsandbox/probe.sh" >"$NEG/qa-appsandbox/plain.out" 2>"$NEG/qa-appsandbox/plain.err"
if [ $? -eq 0 ] && [ -f "$NEG/qa-appsandbox/marker.txt" ]; then
  printf 'ok    guard: app record runs the repository-writing probe unsandboxed\n'
else
  printf 'FAIL  app record could not run the unsandboxed probe: %s\n' "$(tail -1 "$NEG/qa-appsandbox/plain.err")"
  failures=$((failures + 1))
fi
rm -f "$NEG/qa-appsandbox/marker.txt"
"$GO" app record --sandbox "$NEG/qa-appsandbox" -- "$NEG/qa-appsandbox/probe.sh" >"$NEG/qa-appsandbox/sandbox.out" 2>"$NEG/qa-appsandbox/sandbox.err"
app_sandbox_status=$?
if [ "$app_sandbox_status" -ne 0 ]; then
  if grep -qE 'sandbox-exec.*missing|bubblewrap|--sandbox runs on' "$NEG/qa-appsandbox/sandbox.err"; then
    printf 'skip  app record --sandbox is unavailable on this host: %s\n' "$(head -1 "$NEG/qa-appsandbox/sandbox.err")"
  else
    printf 'FAIL  app record --sandbox failed before the probe could be judged: %s\n' "$(tail -3 "$NEG/qa-appsandbox/sandbox.err" | head -1)"
    failures=$((failures + 1))
  fi
elif [ -e "$NEG/qa-appsandbox/marker.txt" ]; then
  printf 'FAIL  app record --sandbox let the probe write its repository\n'
  failures=$((failures + 1))
elif ! grep -qE 'Operation not permitted|Read-only file system|Permission denied' "$NEG/qa-appsandbox/golang-anything-cases/cases.json"; then
  printf 'FAIL  app record --sandbox recorded no repository-write refusal for the probe\n'
  failures=$((failures + 1))
else
  printf 'ok    app record --sandbox blocks the probe writing its repository\n'
fi

# 111. enable --partial: --only conflicts before any crate is read, and a crate whose recordings
#      all differ makes --partial refuse without editing the original.
mkdir -p "$NEG/qa-enable-conflict"
"$GO" enable --partial --only f "$NEG/qa-enable-conflict" >"$NEG/qa-enable-conflict.err" 2>&1
expect_fail "enable rejects --partial combined with --only" $?
grep -q 'cannot be combined with --only' "$NEG/qa-enable-conflict.err" ||
  { printf 'FAIL  enable did not name the --partial/--only conflict: %s\n' "$(head -1 "$NEG/qa-enable-conflict.err")"; failures=$((failures + 1)); }
cp -R testdata/sample "$NEG/qa-enable-none"
printf 'module github.com/XiaoBinGan/golang-anything/testdata/sample/port-rs\n\ngo 1.24\n' > "$NEG/qa-enable-none/port-rs/go.mod"
grep '"fn":"count"' "$NEG/qa-enable-none/port-rs/cases.jsonl" > "$NEG/qa-enable-none/count-cases.tmp"
mv "$NEG/qa-enable-none/count-cases.tmp" "$NEG/qa-enable-none/port-rs/cases.jsonl"
python3 - "$NEG/qa-enable-none/port-rs/port.go" <<'PYENABLE'
import sys
p = sys.argv[1]
s = open(p).read()
old = 'return float64(n), nil'
if old not in s:
    sys.exit('count body changed; update negative control 111')
open(p, 'w').write(s.replace(old, 'return float64(n+1), nil', 1))
PYENABLE
[ $? -eq 0 ] || { printf 'FAIL  negative control 111 did not apply its break to count\n'; failures=$((failures + 1)); }
cp "$NEG/qa-enable-none/src/text.ts" "$NEG/qa-enable-none/before-text.ts"
"$GO" enable --partial "$NEG/qa-enable-none/port-rs" >"$NEG/qa-enable-none.err" 2>&1
expect_fail "enable --partial refuses when no recorded case matches" $?
grep -q 'no functions in' "$NEG/qa-enable-none.err" &&
  grep -q 'have all recorded cases matching' "$NEG/qa-enable-none.err" ||
  { printf 'FAIL  enable --partial did not name the functions without a match: %s\n' "$(tail -1 "$NEG/qa-enable-none.err")"; failures=$((failures + 1)); }
cmp -s "$NEG/qa-enable-none/before-text.ts" "$NEG/qa-enable-none/src/text.ts" ||
  { printf 'FAIL  a refused enable --partial modified the original source\n'; failures=$((failures + 1)); }

# 112. explore validation: not even a live-capable crate accepts zero states, an unknown class is
#      named against the manifest's explorable classes, and a Go class is refused before running.
mkdir -p "$NEG/qa-explore-ts" "$NEG/qa-explore-go"
printf '{"unit":"src/counter.ts","language":"ts","classes":[{"name":"Counter"}]}\n' > "$NEG/qa-explore-ts/golang-anything.json"
printf '{"unit":"lib.go","language":"go","classes":[{"name":"Box"}]}\n' > "$NEG/qa-explore-go/golang-anything.json"
"$GO" explore --states 0 "$NEG/qa-explore-ts" >"$NEG/qa-explore-zero.err" 2>&1
expect_fail "explore rejects --states 0" $?
grep -q '`--states` must be at least 1' "$NEG/qa-explore-zero.err" ||
  { printf 'FAIL  explore did not name the zero-state limit: %s\n' "$(head -1 "$NEG/qa-explore-zero.err")"; failures=$((failures + 1)); }
"$GO" explore --classes --class Nope "$NEG/qa-explore-ts" >"$NEG/qa-explore-class.err" 2>&1
expect_fail "explore rejects an unknown class" $?
grep -q 'is not a class' "$NEG/qa-explore-class.err" && grep -q 'Counter' "$NEG/qa-explore-class.err" ||
  { printf 'FAIL  explore did not name the unknown class and the known classes: %s\n' "$(head -1 "$NEG/qa-explore-class.err")"; failures=$((failures + 1)); }
"$GO" explore --classes "$NEG/qa-explore-go" >"$NEG/qa-explore-live.err" 2>&1
expect_fail "explore refuses live state exploration for a Go class" $?
grep -q 'state exploration runs for TS/JS and Python classes' "$NEG/qa-explore-live.err" &&
  grep -q 'this unit is Go' "$NEG/qa-explore-live.err" ||
  { printf 'FAIL  explore did not name the unsupported language: %s\n' "$(head -1 "$NEG/qa-explore-live.err")"; failures=$((failures + 1)); }

# 113. --version --json: the schema bundle has exactly name, version and schemas; every schema is
#      the command's own @1 name. The plain --version line stays a one-line text version.
"$GO" --version --json >"$NEG/qa-version.json" 2>"$NEG/qa-version.err"
expect_ok "guard: --version --json prints a schema bundle" $?
if python3 - "$NEG/qa-version.json" <<'PYVERSION'
import json, sys
raw = open(sys.argv[1]).read()
d = json.loads(raw)
assert set(d) == {"name", "version", "schemas"}, sorted(d)
assert d["name"] == "golang-anything"
assert isinstance(d["version"], str) and d["version"]
s = d["schemas"]
assert isinstance(s, dict) and len(s) == 25, len(s)
for k, v in s.items():
    assert v == "golang-anything/%s@1" % k, (k, v)
for k in ("analyze", "explore", "gate", "enable", "error"):
    assert k in s, k
assert raw.count("\n") == 1, raw.count("\n")
PYVERSION
then
  printf 'ok    --version --json carries the schema shape\n'
else
  printf 'FAIL  --version --json is not the expected schema bundle\n'
  failures=$((failures + 1))
fi

# 114. gate --junit-from: invalid input is non-zero with no partial XML, and a complete but failed
#      saved diff still maps to exit 0 with a JUnit failure. The converter reports the verdict; the
#      Command's exit only says whether it could convert the input.
printf '{}\n' > "$NEG/qa-junit-bad.json"
"$GO" gate --junit-from "$NEG/qa-junit-bad.json" >"$NEG/qa-junit-bad.out" 2>"$NEG/qa-junit-bad.err"
expect_fail "gate --junit-from rejects a JSON object that is not a report" $?
grep -q 'is not diff/gate JSON' "$NEG/qa-junit-bad.err" || { printf 'FAIL  gate --junit-from did not name the invalid input: %s\n' "$(head -1 "$NEG/qa-junit-bad.err")"; failures=$((failures + 1)); }
[ ! -s "$NEG/qa-junit-bad.out" ] || { printf 'FAIL  gate --junit-from wrote XML for an invalid input\n'; failures=$((failures + 1)); }
printf '{"schema":"golang-anything/gate@1"}\n' > "$NEG/qa-junit-incomplete.json"
"$GO" gate --junit-from "$NEG/qa-junit-incomplete.json" >"$NEG/qa-junit-incomplete.out" 2>"$NEG/qa-junit-incomplete.err"
expect_fail "gate --junit-from rejects an incomplete gate verdict" $?
grep -q 'invalid or incomplete gate JSON' "$NEG/qa-junit-incomplete.err" || { printf 'FAIL  gate --junit-from did not name the incomplete verdict: %s\n' "$(head -1 "$NEG/qa-junit-incomplete.err")"; failures=$((failures + 1)); }
[ ! -s "$NEG/qa-junit-incomplete.out" ] || { printf 'FAIL  gate --junit-from wrote XML for an incomplete verdict\n'; failures=$((failures + 1)); }
printf '{"cases":1,"matched":0,"missing":[],"mismatches":[{"fn":"f","args":[1],"expected":"2","got":"3","why":"x"}]}\n' > "$NEG/qa-junit-diff.json"
"$GO" gate --junit-from "$NEG/qa-junit-diff.json" >"$NEG/qa-junit-diff.xml" 2>"$NEG/qa-junit-diff.err"
expect_ok "guard: gate --junit-from maps a failed diff to JUnit" $?
grep -q 'failures="1"' "$NEG/qa-junit-diff.xml" && grep -q '<failure' "$NEG/qa-junit-diff.xml" ||
  { printf 'FAIL  gate --junit-from did not map the failed diff to failure XML\n'; failures=$((failures + 1)); }

# 115. analyze keeps its exit and both output shapes. The plan and JSON are read from the untouched
#      sample tree, not from any crate a previous control worked in.
"$GO" analyze "$ROOT/testdata/sample" >"$NEG/qa-analyze.txt" 2>"$NEG/qa-analyze.err"
expect_ok "guard: analyze exits 0 on the sample tree" $?
grep -q '^# Port plan: sample ' "$NEG/qa-analyze.txt" &&
  grep -q '| `src/text.ts` | 25 | 4 |' "$NEG/qa-analyze.txt" ||
  { printf 'FAIL  analyze changed its human-readable plan\n'; failures=$((failures + 1)); }
"$GO" analyze --json "$ROOT/testdata/sample" >"$NEG/qa-analyze.json" 2>"$NEG/qa-analyze-json.err"
if python3 - "$NEG/qa-analyze.json" <<'PYANALYZE'
import json, sys
d = json.load(open(sys.argv[1]))
assert d.get("schema") == "golang-anything/analyze@1", d.get("schema")
assert set(d) >= {"schema", "root", "units"}, sorted(d)
assert len(d["units"]) == 3, len(d["units"])
ids = {u["id"] for u in d["units"]}
assert ids == {"src/text.ts", "src/strings.py", "src/strings.rb"}, sorted(ids)
PYANALYZE
then
  printf 'ok    analyze --json keeps its schema and units\n'
else
  printf 'FAIL  analyze --json changed its schema or units\n'
  failures=$((failures + 1))
fi

echo
# docs/project/CONTRACT.md said this suite prints its own counts, and it did not: the document claimed "当前 33 条" while the suite
# had 50 controls. The control count is printed here because this file is what knows it; the ok-line count is what
# the output shows (every line that starts with ok), so it is read from the output rather than guessed at.
printf '%d controls\n' "$controls"
if [ "$failures" -eq 0 ]; then
  echo "every check in this folder fails when it should"
else
  echo "$failures check(s) cannot fail"
fi
exit $((failures > 0))