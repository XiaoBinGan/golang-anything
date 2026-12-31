#!/usr/bin/env bash
# The documents are claims too. Every command the tool prints in --help has to be in docs/project/PARITY.md and in
# README.md, and the invented-command list has to be the difference between the two tools rather than
# something someone remembered to update.
set -uo pipefail

# The toolchain this machine actually has: see scripts/env.sh.
. "$(dirname "$0")/env.sh"

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1
GO=${GO:-./bin/golang-anything}
failures=0

fail() { printf 'FAIL  %s\n' "$1"; failures=$((failures + 1)); }
pass() { printf 'ok    %s\n' "$1"; }

help_text=$("$GO" --help 2>&1)

# 1. every command in --help is documented
undocumented=""
while read -r cmd; do
  [ -z "$cmd" ] && continue
  # A subcommand is documented as part of a compound name (`app record`), so the bare name is not enough.
  grep -q "\`$cmd\`\|\`$cmd [a-z-]*\`" docs/project/PARITY.md || undocumented="$undocumented $cmd"
  grep -q "\`$cmd\`" README.md || undocumented="$undocumented $cmd(readme)"
done < <(printf '%s\n' "$help_text" | sed -n 's/^  golang-anything \([a-z][a-z-]*\).*/\1/p' | sort -u)
if [ -z "$undocumented" ]; then
  pass "every command in --help is in docs/project/PARITY.md and README.md"
else
  fail "undocumented commands:$undocumented"
fi

# 2. the invented commands are the set difference, computed rather than remembered
invented=$(python3 - "$GO" <<'PY'
import re, subprocess, sys
help_text = subprocess.run([sys.argv[1], '--help'], capture_output=True, text=True).stdout
mine = sorted({m.group(1) for line in help_text.splitlines()
               if (m := re.match(r'\s+golang-anything ([a-z][a-z-]*)', line))})
theirs = set()
for row in open('docs/project/PARITY.md'):
    if not row.startswith('|'):
        continue
    cells = [c.strip() for c in row.split('|')]
    if len(cells) < 3:
        continue
    for name in re.findall(r'`([a-z][a-z-]*)', cells[2]):
        theirs.add(name)
print(' '.join(c for c in mine if c not in theirs))
PY
)
echo "      invented (not in rust-anything): $invented"
for cmd in $invented; do
  grep -qi "自创\|invented\|not in rust-anything" docs/project/PARITY.md || true
done

# 3. the table is the claim: every command in --help has a row, and the row count matches what the header says.
#    "26/26" was echoed for rounds and compared with nothing; three commands were documented inside other rows
#    (`scaffold` in bridge's, `shadow-report` in shadow's, `wasm` in neither), so no count could have been right.
rows=$(grep -c '^| [0-9]' docs/project/PARITY.md)
missing_row=""
for cmd in $(printf '%s\n' "$help_text" | sed -n 's/^  golang-anything \([a-z][a-z-]*\).*/\1/p' | sort -u); do
  # the third cell is our command name; the second is the upstream one, and every invented row has `—` there,
  # so matching the second cell made the check pass for all six of them.
  # the third cell starts with the command's own name: `app record` covers `app`, `setup` + `mcp` covers both.
  grep -qE "^\| [0-9]+ \| [^|]*\| [^|]*\`$cmd" docs/project/PARITY.md || missing_row="$missing_row $cmd"
done
stated_rows=$(grep -o '当前：[0-9]* 行' docs/project/PARITY.md | head -1 | grep -o '[0-9]*')
echo "      commands: --help says $(printf '%s\n' "$help_text" | sed -n 's/^  golang-anything \([a-z][a-z-]*\).*/\1/p' | sort -u | wc -l | tr -d ' '), PARITY rows: $rows, header says $stated_rows"
if [ -n "$missing_row" ]; then
  fail "commands with no row of their own:$missing_row"
elif [ "$rows" != "$stated_rows" ]; then
  fail "PARITY has $rows rows; its header says $stated_rows"
else
  pass "docs/project/PARITY.md has $rows rows and every command has one"
fi

# 4. every MCP tool is named in README.md
missing_tool=""
for tool in $(sed -n 's/.*Name: *"\([a-z_-]*\)".*/\1/p' internal/mcp/mcp.go | sort -u); do
  grep -q "\`$tool\`" README.md || missing_tool="$missing_tool $tool"
done
if [ -z "$missing_tool" ]; then
  pass "every MCP tool is named in README.md"
else
  fail "MCP tools not in README.md:$missing_tool"
fi

# 5. the counts PARITY states have to be the counts the code has: the tool list grew from seven to
#    fifteen in round 48 and the document said seven for nine rounds.
tools=$(sed -n 's/.*Name: *"\([a-z_-]*\)".*/\1/p' internal/mcp/mcp.go | sort -u | wc -l | tr -d ' ')
stated_tools=$(grep -o '\*\*[0-9]* 个工具\*\*' docs/project/PARITY.md | grep -o '[0-9]*' | head -1)
if [ -z "$stated_tools" ]; then
  fail "docs/project/PARITY.md does not state how many MCP tools there are"
elif [ "$stated_tools" != "$tools" ]; then
  fail "docs/project/PARITY.md says $stated_tools MCP tools, the code has $tools"
else
  pass "docs/project/PARITY.md states the $tools MCP tools the code has"
fi

# 6. the doctor checks it lists have to be the checks doctor runs
doctor_checks=$(GOLANG_ANYTHING_PARSE=$PWD/bin/golang-anything-cgo "$GO" doctor 2>&1 | grep -cE '^(ok|MISS)')
stated_doctor=$(grep -o '24 项' docs/project/PARITY.md | head -1)
if [ "$doctor_checks" -ne 24 ]; then
  fail "doctor runs $doctor_checks checks; docs/project/PARITY.md and this script both say 24"
elif [ -z "$stated_doctor" ]; then
  fail "docs/project/PARITY.md does not say how many checks doctor runs"
else
  pass "doctor runs the 24 checks docs/project/PARITY.md lists"
fi

# 7. docs/project/RECORD.md states how many items each section holds, and the number has to be the number of items. 一
#    (32) and 三 (29) agree; 二 said 19 and held 11, and nothing could have noticed — a document that counts
#    itself is the one place where the count is checkable without trusting the writer.
record_bad=$(python3 - <<'PYD'
import re
text = open('docs/project/RECORD.md', encoding='utf-8').read()
bad = []
for m in re.finditer(r'^## (.+?)（(\d+) 条）\n(.*?)(?=^## |\Z)', text, flags=re.M | re.S):
    head, stated, body = m.group(1), int(m.group(2)), m.group(3)
    held = len(re.findall(r'^- \*\*', body, flags=re.M))
    if held != stated:
        bad.append('%s states %d, holds %d' % (head, stated, held))
print('; '.join(bad))
PYD
)
if [ -z "$record_bad" ]; then
  pass "docs/project/RECORD.md states the number of entries each section holds"
else
  fail "docs/project/RECORD.md counts:$record_bad"
fi

# 8. every entry in docs/project/RECORD.md names a commit that exists. The entries are subjects without their
#    `type:` prefix, so the rule is a suffix match. A record that can invent a commit reads exactly like
#    one that cannot, and this is the only part of the history a reader is asked to trust without reading
#    git log themselves.
record_ghosts=$(python3 - <<'PYD'
import re, subprocess
text = open('docs/project/RECORD.md', encoding='utf-8').read()
subjects = [s for s in subprocess.run(['git', 'log', '--format=%s'], capture_output=True, text=True).stdout.splitlines() if s]
ghosts = [b for b in re.findall(r'^- \*\*(.+?)\*\*$', text, flags=re.M) if not any(s.endswith(b) for s in subjects)]
print('; '.join(ghosts))
PYD
)
if [ -z "$record_ghosts" ]; then
  pass "every docs/project/RECORD.md entry names a commit that exists"
elif [ "$(git rev-parse --is-shallow-repository 2>/dev/null)" = "true" ]; then
  # A shallow clone has one commit, so every entry looks like a ghost. Saying that is the difference between "your history is
  # truncated" and a wall of 200 names.
  fail "docs/project/RECORD.md cannot be checked in a shallow clone: run: git fetch --unshallow"
else
  fail "docs/project/RECORD.md names commits git log does not have:$record_ghosts"
fi

# A control that greps a sentence the tool no longer says is a control that cannot fail — and that is exactly what
# happened when a refusal message was reworded: `make negative` went red a round later, on a green tree. Every plain
# `grep -q '<text>'` in negative.sh is checked against the source here, so rewording a message without its control is a
# red document instead of a surprise.
missing_literals=""
# Messages assembled from parts in Go (`… cannot " + "be built …`) never appear contiguously in the source, so a
# source search cannot see them. Listed here, one line each, with the reason.
assembled_messages="cannot be built without arguments"
while IFS= read -r literal; do
  [ -z "$literal" ] && continue
  case "$literal" in
    *'$'*|*'\\'*|*'['*|*']'*|*'*'*|*'('*|*')'*|*'|'*|*'^'*|*'?'*) continue ;;
  esac
  # -e so a literal that starts with a dash is still a pattern, and the includes before it so they stay options.
  case "$assembled_messages" in
    *"$literal"*) continue ;;
  esac
  # Go sources only: a document that quotes an old message would otherwise make a stale control look alive.
  if ! grep -rqF --include='*.go' -e "$literal" .; then
    missing_literals="$missing_literals\n  $literal"
  fi
# `if grep -q …` is an assertion that something is absent: those literals are meant to be missing from the source.
done < <(grep -v "^ *if grep" scripts/negative.sh | grep -o "grep -q '[^']*'" | sed "s/^grep -q '//; s/'$//")
if [ -z "$missing_literals" ]; then
  pass "every sentence a control greps still exists in the source"
else
  fail "a control greps something the source does not say:$(printf "$missing_literals")"
fi

# 9. `make check` is the gate the merge rule names, so the steps it runs have to include the formatting one: dropping
#    `vet` from that line would leave CONTRIBUTING promising a check nothing performs.
check_line=$(grep -E '^check:' Makefile | head -1)
if [ -z "$check_line" ]; then
  fail "Makefile has no check target"
elif ! grep -q '^vet:' Makefile; then
  fail "Makefile has no vet target, and check claims to run it"
elif ! printf '%s' "$check_line" | grep -qE '(^| )vet( |$)'; then
  fail "make check does not run vet: $check_line"
else
  pass "make check runs vet, and vet exists"
fi

# 10. a committed PORT-MAP.md states case counts, and they have to be the counts in the crate it describes. The sample map
#     said 609 for months while cases.jsonl held 328 — nothing checked it, and a regenerated artifact is only useful if it
#     is right.
map_bad=$(python3 - <<'PYM'
import glob, os, re
bad = []
# Every committed PORT-MAP.md, not just the sample: five are tracked and the rule only looked at one of them.
for path in sorted(glob.glob('testdata/**/PORT-MAP.md', recursive=True)):
    root = os.path.dirname(path)
    for line in open(path, encoding='utf-8'):
        m = re.match(r'^\| `([^`]+)` \|[^|]*\|[^|]*\|[^|]*\| `([^`]+)` \| (\d+) \|', line)
        if not m:
            continue
        crate, stated = m.group(2), int(m.group(3))
        cases = os.path.join(root, crate, 'cases.jsonl')
        if not os.path.exists(cases):
            continue
        held = sum(1 for l in open(cases, encoding='utf-8') if l.strip())
        if held != stated:
            bad.append('%s says %d cases, %s holds %d' % (path, stated, crate, held))
print('\n'.join(bad))
PYM
)
if [ -z "$map_bad" ]; then
  pass "the sample PORT-MAP states the case counts its crates hold"
else
  fail "PORT-MAP disagrees with cases.jsonl:$map_bad"
fi

#     There is no rule 11: it was removed when the two directions of the command check were merged into rule 12, and the numbers after it were not
#     re-flowed. Renumbering would break every "rule N" reference in RECORD; this note is cheaper than a wrong index.
# 12. every command main.go dispatches is named in --help. Rule 1 goes the other way (each --help command is documented), which
#     is how `fast` stayed invisible for months: the help did not mention it, so there was nothing to check.
dispatch_bad=$(python3 - <<'PYD'
import re
src = open('app/main.go', encoding='utf-8').read().splitlines()
starts = [i for i, l in enumerate(src) if l.strip() == 'switch os.Args[1] {']
if len(starts) < 2:
    print('app/main.go has no command dispatch switch')
    raise SystemExit
start = starts[1]
end = start + 1
while end < len(src) and src[end].strip() != '}':
    end += 1
names = []
for group in re.findall(r'case ((?:"[^"]+"(?:\s*,\s*)?)+):', '\n'.join(src[start:end + 1])):
    names += re.findall(r'"([^"]+)"', group)
usage = open('internal/usage/usage.go', encoding='utf-8').read()
missing = [c for c in sorted(set(names)) if not c.startswith('-') and c not in {'help', 'version'}
           and 'golang-anything ' + c not in usage]
print(', '.join(missing))
PYD
)
if [ -z "$dispatch_bad" ]; then
  pass "every command main.go dispatches is named in --help"
else
  fail "dispatched but not in --help: $dispatch_bad"
fi

# 13. The sweep's band lives twice — as thresholds in the script and as numbers in docs/project/PERF.md — and the two drifted once already
#     (the script was widened to 1.58 while the document still said 1.61). Every threshold the script carries has to appear in
#     the document.
band_bad=$(python3 - <<'PYB'
import re
script = open('scripts/bench-all-languages.sh', encoding='utf-8').read()
perf = open('docs/project/PERF.md', encoding='utf-8').read()
nums = re.findall(r'BENCH_RERUN_(?:ABOVE|BELOW):-([0-9.]+)', script)
missing = [n for n in sorted(set(nums)) if n != '0' and n not in perf]
print(', '.join(missing))
PYB
)
if [ -z "$band_bad" ]; then
  pass "every sweep threshold appears in docs/project/PERF.md"
else
  fail "docs/project/PERF.md does not mention the sweep threshold(s): $band_bad"
fi

# 14. A link to a local file that does not exist is the same class of claim as a number nobody can reproduce. Fenced code is
#     skipped: a README example may legitimately contain `](...)`.
dead_links=$(python3 - <<'PYL'
import glob, os, re
bad = []
for path in sorted(set(glob.glob('*.md') + glob.glob('docs/*.md') + glob.glob('docs/project/*.md'))):
    text = open(path, encoding='utf-8').read()
    text = re.sub(r'```.*?```', '', text, flags=re.S)
    text = re.sub(r'`[^`\n]*`', '', text)
    base = os.path.dirname(path)
    for m in re.finditer(r'\]\(([^)\s]+)\)', text):
        target = m.group(1).split('#')[0].strip()
        if not target or target.startswith(('http://', 'https://', 'mailto:', '#')):
            continue
        if not os.path.exists(os.path.normpath(os.path.join(base, target))):
            bad.append('%s -> %s' % (path, target))
print('; '.join(bad))
PYL
)
if [ -z "$dead_links" ]; then
  pass "every local link in the documents points at a file that exists"
else
  fail "dead local links: $dead_links"
fi

# 15. The other direction of the RECORD rule: every fix, feat and test commit has an entry. Entries used to be written from memory at
#     the end of a round, and two were missed. Ghosts were already caught; silence was not.
unrecorded=$(python3 - <<'PYU'
import re, subprocess
subjects = [s for s in subprocess.run(['git', 'log', '--format=%s'], capture_output=True, text=True).stdout.splitlines()
            if s.startswith(('fix:', 'feat:', 'test:'))]
titles = re.findall(r'^- \*\*(.+?)\*\*$', open('docs/project/RECORD.md', encoding='utf-8').read(), flags=re.M)
print('; '.join(s for s in subjects if not any(s.endswith(t) for t in titles)))
PYU
)
if [ -z "$unrecorded" ]; then
  pass "every fix, feat and test commit has a RECORD entry"
else
  fail "commits with no RECORD entry:$unrecorded"
fi

# 16. docs/project/RECORD.md counts itself in every section header, and those numbers were incremented by hand for a hundred rounds.
count_bad=$(python3 - <<'PYC'
import re
out = []
text = open('docs/project/RECORD.md', encoding='utf-8').read()
for part in re.split(r'^## ', text, flags=re.M)[1:]:
    head = part.splitlines()[0]
    m = re.match(r'^(\S+?)（(\d+) 条）$', head)
    if not m:
        continue
    entries = len(re.findall(r'^- \*\*.+?\*\*$', '\n'.join(part.splitlines()[1:]), flags=re.M))
    if entries != int(m.group(2)):
        out.append('%s says %s, holds %d' % (m.group(1), m.group(2), entries))
print('; '.join(out))
PYC
)
if [ -z "$count_bad" ]; then
  pass "every RECORD section counts its own entries correctly"
else
  fail "RECORD counts disagree: $count_bad"
fi

# 17. "N 种语言有块" has to be the number of kinds `takeover` accepts. Three documents said six while the switch had seven, and the only reason
#     it was noticed is that README's table listed seven rows next to the prose.
lang_bad=$(python3 - <<'PYL'
import glob, re
src = open('internal/switched/switched.go', encoding='utf-8').read()
body = src[src.index('func takeover('):]
body = body[:body.index('\n}')]
kinds = len(re.findall(r'return "([a-z]+)", true', body))
digits = {'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
def zh_number(s):
    # 十四, 二十, 二十三 … The switch grew past twelve, and a dict that stopped there crashed
    # the rule instead of reporting the claim it exists to check.
    if s == '十':
        return 10
    if '十' in s:
        left, _, right = s.partition('十')
        if (left and left not in digits) or (right and right not in digits):
            return None
        return (digits[left] if left else 1) * 10 + (digits[right] if right else 0)
    return digits.get(s)
bad = []
for path in sorted(set(['README.md', 'docs/project/ROADMAP.md', 'CHANGELOG.md'] + glob.glob('docs/*.md') + glob.glob('docs/project/*.md'))):
    text = open(path, encoding='utf-8').read()
    # Only "N 种语言都有块" / "N 种语言有块" — a wider window matched "九种语言的端到端支持 … 其中七种有块" and a historical table row.
    for m in re.finditer(r'(?<![每某这那下])([一二三四五六七八九十]+)种语言(都)?有(块|\\s*`enable`\\s*块)', text):
        stated = zh_number(m.group(1))
        if stated is None:
            bad.append('%s: cannot read the numeral in %s种语言有块' % (path, m.group(1)))
        elif stated != kinds:
            bad.append('%s: %s种 language(s) with a block, the code has %d' % (path, m.group(1), kinds))
    for m in re.finditer(r'(\d+) language(s)? (have|has) a (takeover|block)', text):
        if int(m.group(1)) != kinds:
            bad.append('%s: %s languages, the code has %d' % (path, m.group(1), kinds))
print('; '.join(bad))
PYL
)
if [ -z "$lang_bad" ]; then
  pass "every 'N languages with a block' is the number takeover accepts"
else
  fail "the takeover count disagrees: $lang_bad"
fi

# 18. Nobody else may carry their own `gofmt` line: `make vet` is the one place the formatting rule lives, and the pre-push hook used to have a
#     copy. A second copy drifts silently — the hook's version would have kept passing after the target changed.
#     This file is excluded: it names the pattern it forbids, which is not an implementation of it.
#     No `--include='*.sh'`: the copy this rule exists for lives in `scripts/hooks/pre-push`, which has no extension.
#     Two files may name the pattern: this one states the rule, and negative.sh is the control that puts a copy back on purpose.
fmt_copies=$(grep -rln "gofmt -l" scripts .github 2>/dev/null | grep -vE '^scripts/(doccheck|negative)\.sh$' || true)
if [ -z "$fmt_copies" ]; then
  pass "the formatting rule lives in the Makefile only"
else
  fail "gofmt is also written in: $fmt_copies (call make vet)"
fi

# 19. The two tables of takeover mechanisms (docs/enable.md and docs/project/ROADMAP.md) have a row per language, and the row count has to be the number of kinds
#     `takeover` accepts. Rule 17 watches the prose; a table can lag behind without any sentence saying a number.
table_bad=$(python3 - <<'PYT'
import re
src = open('internal/switched/switched.go', encoding='utf-8').read()
body = src[src.index('func takeover('):]
kinds = len(re.findall(r'return "([a-z]+)", true', body[:body.index('\n}')]))
def rows(path, header):
    lines = open(path, encoding='utf-8').read().splitlines()
    if header not in lines:
        return None
    i = lines.index(header)
    out = []
    for line in lines[i + 2:]:
        if not line.startswith('|'):
            break
        out.append(line)
    return out
bad = []
for path, header in (('docs/enable.md', '| 语言 | 动作 | 谁在帮忙 |'), ('docs/project/ROADMAP.md', '| 语言 | 机制 | 谁来帮忙 |')):
    r = rows(path, header)
    if r is None:
        bad.append('%s: the table was not found' % path)
    elif len(r) != kinds:
        bad.append('%s: %d row(s), the code has %d' % (path, len(r), kinds))
print('; '.join(bad))
PYT
)
if [ -z "$table_bad" ]; then
  pass "both takeover tables have one row per language the code accepts"
else
  fail "a takeover table disagrees with the code: $table_bad"
fi

# 20. README's language table says which languages can take over ("有" vs "—"), and that column is the same fact as the switch in `takeover`. Rule 19
#     checked the two mechanism tables; this one checks the table a reader sees first.
readme_bad=$(python3 - <<'PYR'
import re
src = open('internal/switched/switched.go', encoding='utf-8').read()
body = src[src.index('func takeover('):]
kinds = len(re.findall(r'return "([a-z]+)", true', body[:body.index('\n}')]))
# The takeover table is Chinese; since the root README became English it lives on the Chinese page. The rule is about
# the table a reader sees, not the file name, so it looks in both and uses the one that has it.
HEADER = '| 语言 | 状态 | 接管（`enable`） | 核对方式 |'
page = None
for candidate in ('README.md', 'docs/readme/README_zh.md'):
    lines = open(candidate, encoding='utf-8').read().splitlines()
    if HEADER in lines:
        page = candidate
        break
if page is None:
    print('no page carries the takeover table')
    raise SystemExit(0)
lines = open(page, encoding='utf-8').read().splitlines()
i = lines.index(HEADER)
yes = 0
rows = 0
for line in lines[i + 2:]:
    if not line.startswith('|'):
        break
    rows += 1
    cell = line.strip('|').split('|')[2].strip()
    if cell not in ('—', '-', ''):
        yes += 1
bad = []
if rows == 0:
    bad.append('README: the language table was not found')
elif yes != kinds:
    bad.append('README: %d language(s) marked as taking over, the code has %d' % (yes, kinds))
print('; '.join(bad))
PYR
)
if [ -z "$readme_bad" ]; then
  pass "README's takeover column matches the code"
else
  fail "$readme_bad"
fi

# 21. Every command in `--help` has to be named in README's 命令 section. Rule 1 checks that the documents mention the command set somewhere, which a
#     passing sentence can satisfy; this one asks whether the table a reader uses to choose a command actually lists it.
#     The help text travels in an environment variable: a heredoc owns stdin, so piping into `python3 - <<EOF` gives the script no input at all — the
#     first version of this rule was vacuously green for that reason.
readme_missing=$(HELP_TEXT="$help_text" python3 - <<'PYC'
import os, re
text = open('README.md', encoding='utf-8').read()
cmds = sorted(set(re.findall(r'^  golang-anything ([a-z][a-z-]*)', os.environ.get('HELP_TEXT', ''), flags=re.M)))
# The heading is 命令 in Chinese and Commands in English; the rule is about the table, not the language.
sec = ''
for head in ('## 命令', '## Commands'):
    if head in text:
        sec = text.split(head)[1].split('\n## ')[0]
        break
# The section writes commands inside rows like "`golang-anything diff <crate>` / `bench <crate>` / `fuzz <crate>`", so a command is present when it
# appears as a word, not only as "golang-anything cmd" or "`cmd`".
missing = [c for c in cmds if not re.search(r'(?<![a-z-])' + re.escape(c) + r'(?![a-z-])', sec)]
print(' '.join(missing))
PYC
)
if [ -z "$readme_missing" ]; then
  pass "every command in --help is named in the README table"
else
  fail "README's 命令 section does not name: $readme_missing"
fi

# 22. PARITY's language table marks the languages with a block ("`enable` ✅"), which is the same fact as rules 19 and 20 in the other direction: three
#     tables, one switch.
parity_bad=$(python3 - <<'PYP'
import os, re
src = open('internal/switched/switched.go', encoding='utf-8').read()
body = src[src.index('func takeover('):]
kinds = len(re.findall(r'return "([a-z]+)", true', body[:body.index('\n}')]))
lines = open('docs/project/PARITY.md', encoding='utf-8').read().splitlines()
try:
    i = lines.index('| 语言 | rust-anything | golang-anything |')
except ValueError:
    print('PARITY: the language table was not found')
    raise SystemExit(0)
n = rows = 0
for line in lines[i + 2:]:
    if not line.startswith('|'):
        break
    rows += 1
    if 'enable' in line:
        n += 1
bad = []
if rows == 0:
    bad.append('PARITY: the table has no rows')
elif n != kinds:
    bad.append('PARITY: %d language(s) marked with enable, the code has %d' % (n, kinds))
print('; '.join(bad))
PYP
)
if [ -z "$parity_bad" ]; then
  pass "PARITY's enable marks match the code"
else
  fail "$parity_bad"
fi

# 23. Every document has an even number of ``` fences. An unclosed fence swallows the rest of the file: adding a line to a shell block once took the closing
#     fence with it, and every section after it rendered as code.
fence_bad=$(python3 - <<'PYF'
import glob
bad = []
for path in ['README.md', 'CONTRIBUTING.md', 'docs/project/ROADMAP.md', 'docs/project/RECORD.md', 'docs/project/PARITY.md', 'docs/project/PERF.md', 'docs/project/RELEASE.md',
             'CHANGELOG.md', 'docs/project/CONTRACT.md', 'docs/project/FINAL.md', 'docs/project/EVAL.md'] + sorted(glob.glob('docs/*.md') + glob.glob('docs/project/*.md')):
    try:
        n = open(path, encoding='utf-8').read().count('```')
    except FileNotFoundError:
        continue
    if n % 2:
        bad.append('%s (%d)' % (path, n))
print('; '.join(bad))
PYF
)
if [ -z "$fence_bad" ]; then
  pass "every document has balanced code fences"
else
  fail "an unclosed code fence: $fence_bad"
fi

# 24. The changelog's 新增 list names every command. It was one short (`go`), which is exactly the kind of omission a release reader notices last and trusts
#     least.
cl_missing=$(HELP_TEXT="$help_text" python3 - <<'PYX'
import os, re
cmds = sorted(set(re.findall(r'^  golang-anything ([a-z][a-z-]*)', os.environ.get('HELP_TEXT', ''), flags=re.M)))
text = open('CHANGELOG.md', encoding='utf-8').read()
sec = text.split('### 新增')[1].split('###')[0] if '### 新增' in text else ''
# A whole command, not a prefix: after the `synth` entry was added, "`golang-anything synth <crate>`" made the plain
# substring check find "`go" and the rule went green with `go` deleted from the list it exists to guard.
missing = [c for c in cmds if not re.search(r'`' + re.escape(c) + r'(?=[`\s（(、/，,。])', sec)]
print(' '.join(missing))
PYX
)
if [ -z "$cl_missing" ]; then
  pass "the changelog's feature list names every command"
else
  fail "CHANGELOG's 新增 does not name: $cl_missing"
fi

# 25. `scripts/matrix.sh` names the crates the gate walks, by hand. A crate on disk that is not in that list is silently outside every gate — the one
#     failure mode a hand-written list invites.
matrix_bad=$(python3 - <<'PYN'
import glob, os
crates = sorted({os.path.dirname(p) for p in glob.glob('testdata/**/golang-anything.json', recursive=True)})
src = open('scripts/matrix.sh', encoding='utf-8').read()
block = src.split('CRATES=${CRATES:-"')[1].split('"}')[0]
listed = sorted(l.strip() for l in block.splitlines() if l.strip())
bad = []
for c in crates:
    if c not in listed:
        bad.append('%s is on disk but not in matrix.sh' % c)
for l in listed:
    if l not in crates:
        bad.append('%s is in matrix.sh but has no manifest' % l)
print('; '.join(bad))
PYN
)
if [ -z "$matrix_bad" ]; then
  pass "matrix.sh walks every crate that has a manifest"
else
  fail "the crate list disagrees with the tree: $matrix_bad"
fi

# 26. Every page under `docs/` is linked from README. A page nobody links to is a page nobody reads, and the table of contents is the only way a reader
#     finds these.
docs_orphan=$(python3 - <<'PYO'
import glob, os
readme = open('README.md', encoding='utf-8').read()
orphans = [p for p in sorted(glob.glob('docs/*.md')) if os.path.basename(p) not in readme]
print(' '.join(orphans))
PYO
)
if [ -z "$docs_orphan" ]; then
  pass "every page under docs/ is linked from README"
else
  fail "README does not link: $docs_orphan"
fi

# 27. A workflow that runs `doccheck` must build the binary first: doccheck reads `bin/golang-anything`, and a missing binary fails the job on a repository that
#     is fine. That is exactly how the CI job broke.
ci_bad=$(python3 - <<'PYQ'
import glob
bad = []
for path in sorted(glob.glob('.github/workflows/*.yml')):
    text = open(path, encoding='utf-8').read()
    if 'doccheck.sh' not in text:
        continue
    if 'build.sh bin' not in text:
        bad.append(path + ' (no build.sh bin)')
    # The RECORD↔commits rule needs history; `actions/checkout` defaults to a shallow clone, which the rule refuses by design.
    if 'fetch-depth: 0' not in text and 'fetch-depth: 0' not in text.replace(' ', ''):
        bad.append(path + ' (shallow checkout)')
print(' '.join(bad))
PYQ
)
if [ -z "$ci_bad" ]; then
  pass "every workflow that runs doccheck builds the binary and fetches history"
else
  fail "a workflow runs doccheck without what it needs: $ci_bad"
fi

# 28. Numbers about performance live in docs/project/PERF.md only. README used to keep a copy of the same table and the two drifted apart — one said "record 快 65%", the other "每例慢 3
#    倍" — so a second comparison table in README is now a failure.
perf_dup=$(python3 - <<'PYU'
text = open('README.md', encoding='utf-8').read()
needle = '| 指标 | rust-anything | golang-anything |'
print('README has a second performance table' if needle in text else '')
PYU
)
if [ -z "$perf_dup" ]; then
  pass "performance numbers live in docs/project/PERF.md only"
else
  fail "$perf_dup — link to docs/project/PERF.md instead of copying it"
fi

# 29. No line of `.gitignore` appears twice. Six rounds of chasing a dirty tree added patterns one crisis at a time; four exact duplicates survived (the root binary twice,
# `work/` twice, a `port.wasm` twice), and a duplicate is invisible until somebody reads the whole file.
ignore_dups=$(python3 - <<'PYJ'
lines = [l.rstrip() for l in open('.gitignore', encoding='utf-8') if l.strip() and not l.startswith('#')]
seen, dups = set(), []
for l in lines:
    if l in seen and l not in dups:
        dups.append(l)
    seen.add(l)
print('; '.join(dups))
PYJ
)
if [ -z "$ignore_dups" ]; then
  pass "no rule in .gitignore appears twice"
else
  fail ".gitignore repeats: $ignore_dups"
fi

# 30. `docs/enable.md` names the languages that speak the tab protocol, and the wrappers in `internal/bridge` decide that: a wrapper is on the tab wire exactly when its
# template carries `--tab`. The sentence was wrong twice — it named two of three, then said "其余四种" when five languages read JSON.
tab_bad=$(python3 - <<'PYW'
import re
src = open('internal/bridge/bridge.go', encoding='utf-8').read()
files = {'javaWrapper': 'Java', 'ktWrapper': 'Kotlin', 'ps1Wrapper': 'PowerShell', 'swiftWrapper': 'Swift', 'bashWrapper': 'Bash', 'luaWrapper': 'Lua'}
on_tab = {lang for name, lang in files.items()
          if 'const %s = ' % name in src and '--tab' in src.split('const %s = ' % name, 1)[1][:4000]}
scala_src = open('internal/bridge/scala.go', encoding='utf-8').read()
if 'const scalaPort = ' in scala_src and '--tab' in scala_src.split('const scalaPort = ', 1)[1][:4000]:
    on_tab.add('Scala')
doc = open('docs/enable.md', encoding='utf-8').read()
# The sentence wraps over two lines in the markdown source, so the whole paragraph is what has to be read — searching the first matching line made the rule pass while the
# language it was looking for sat on the next one.
paras = [p for p in doc.split('\n\n') if '走 **tab 协议**' in p]
line = paras[0] if paras else ''
bad = []
for lang in sorted(on_tab):
    if lang not in line:
        bad.append('%s speaks tab but the sentence does not say so' % lang)
for lang in sorted(set(files.values()) - on_tab):
    if lang in line:
        bad.append('%s is named for tab but its wrapper reads JSON' % lang)
print('; '.join(bad))
PYW
)
if [ -z "$tab_bad" ]; then
  pass "the tab-protocol sentence names the languages whose wrappers ask for --tab"
else
  fail "docs/enable.md and the wrappers disagree: $tab_bad"
fi

# 31. The gate does not touch the network, and CONTRIBUTING says so: the five scripts `make check` runs must not fetch anything. A `curl` slipped into one of them would make a red
# gate look like a network problem, which is exactly the wrong lesson to hand somebody at 3am.
net_bad=""
for f in build.sh contract.sh evidence.sh smoke.sh env.sh; do
  if grep -qE '\b(curl|wget)\b|git clone' "scripts/$f"; then
    net_bad="$net_bad $f"
  fi
done
if [ -z "$net_bad" ]; then
  pass "no script in the gate fetches anything"
else
  fail "these gate scripts reach the network:$net_bad"
fi

# 32. `docs/python.md` states how many of its recorded cases are exceptions and then lists them by family: the rows have to add up to the stated number. They did not once — the last
# row lumped four different messages into one "5" and the column summed to 1367 against a stated 1368.
sum_bad=$(python3 - <<'PYW'
import re
text = open('docs/python.md', encoding='utf-8').read()
stated = re.search(r'\*\*(\d+) / (\d+) 是异常\*\*', text)
if not stated:
    print('the page no longer states how many cases are exceptions')
else:
    rows = [int(m) for m in re.findall(r'^\| (\d+) \|', text, flags=re.M)]
    total = sum(rows)
    if total != int(stated.group(1)):
        print('the table sums to %d, the page claims %s' % (total, stated.group(1)))
PYW
)
if [ -z "$sum_bad" ]; then
  pass "the exception table adds up to the number it states"
else
  fail "docs/python.md: $sum_bad"
fi

# 33. Every committed `testdata/**/PORT-MAP.md` agrees with what `map --dry-run` renders now, in the columns that do not depend on this machine. `Last diff` and `Built` come from files a
# local `diff`/`build` leaves behind, so on a clean clone they read "not run"/"no" — those two are left out of the comparison. The rest caught `testdata/sample/PORT-MAP.md` still saying
# "1 of 1 units" a round after the Python crate landed.
map_bad=""
for map_file in $(git ls-files 'testdata/**/PORT-MAP.md'); do
  root=$(dirname "$map_file")
  # `--dry-run` writes its notice on stderr, so what arrives here is the document itself.
  fresh=$("$GO" map --dry-run "$root" 2>/dev/null)
  pick() {
    printf '%s\n' "$1" | awk '
      /^[0-9]+ of [0-9]+ units/ { print "count:" $0 }
      /^\| `/ { n = split($0, c, "|"); print "row:" c[2] c[5] c[6] }'
  }
  if [ "$(pick "$fresh")" != "$(pick "$(cat "$map_file")")" ]; then
    map_bad="$map_bad $map_file"
  fi
done
if [ -z "$map_bad" ]; then
  pass "every committed port map lists the units the repository has"
else
  fail "stale port map(s):$map_bad — run golang-anything map on each"
fi

# 34. Where the documents say how many crates there are, the number is the one in `scripts/matrix.sh`. It has been re-counted by hand four times this project — "九个 crate", "十个 crate" — and each
# time one of the three sentences lagged a round behind the list.
count_bad=$(python3 - <<'PYW'
import re
matrix = open('scripts/matrix.sh', encoding='utf-8').read()
crates = [l for l in matrix.splitlines() if l.startswith('testdata/')]
want = len(crates)
bad = []
# ROADMAP is a log: it says "九个 crate" about rounds that really had nine, and that stays true. Only the two live claims are compared.
for name in ('docs/project/CONTRACT.md', 'docs/python.md'):
    text = open(name, encoding='utf-8').read()
    for m in re.finditer(r'([一二三四五六七八九十]+)个 crate|([0-9]+) 个 crate', text):
        word = m.group(1) or m.group(2)
        digits = {'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8,
                  '九': 9, '十': 10, '十一': 11, '十二': 12}.get(word)
        if digits is None:
            continue
        if digits != want:
            bad.append('%s says %s crates, matrix.sh lists %d' % (name, word, want))
print('; '.join(bad))
PYW
)
if [ -z "$count_bad" ]; then
  pass "the crate counts in the documents match matrix.sh"
else
  fail "crate counts are stale: $count_bad"
fi

# 35. README is a product page: the sections a reader arrives for, and a length that stays a page. It was 1543 lines of
#     round-by-round log, and the split that moved the log to docs/rounds.md left 343 lines on the floor because nobody
#     counted both sides. A rule that names the skeleton keeps the next rewrite honest about what a README is for.
#     The first version compared substrings, so renaming 结果 to 结果（原） still matched; it compares heading titles now,
#     and that mutation is what the negative run of this rule looks like.
skeleton_bad=$(python3 - <<'PYV'
import re
text = open('README.md', encoding='utf-8').read()
# Exact heading titles, not substrings: renaming 结果 to 结果（原） kept a substring match and the first version of this
# rule stayed green through that mutation.
headings = {m.strip() for m in re.findall(r'^## (.+)$', text, flags=re.M)}
# Each required section may appear under either name: the root README is English now and docs/readme/README_zh.md
# carries the Chinese page — both are the same product page, and a rewrite of one must not pass by emptying the other.
want = [('为什么', 'Why'), ('安装', 'Install'), ('上手', 'Try it'), ('结果', 'Results'),
        ('它怎么工作', 'How it works'), ('语言', 'Languages'), ('命令', 'Commands'),
        ('安全与隐私', 'Security and privacy'), ('更多', 'More')]
missing = [zh for zh, en in want if zh not in headings and en not in headings]
bad = []
if missing:
    bad.append('README is missing: %s' % ', '.join(missing))
lines = len(text.splitlines())
if lines > 400:
    bad.append('README is %d lines, a product page is under 400 (the log belongs in docs/rounds.md)' % lines)
print('; '.join(bad))
PYV
)
if [ -z "$skeleton_bad" ]; then
  pass "README is a product page: every section a reader arrives for, under 400 lines"
else
  fail "$skeleton_bad"
fi

# 36. The languages on the roadmap are one list in three places: the map in internal/analyze/planned.go (what `analyze`
#     prints), ROADMAP §6 (what the plan says it will wire), and the README table's Planned rows (what a reader is told).
#     Wiring a language means deleting it from all three in the same commit; the first two are compared here, because
#     the README rows are already counted by rule 20's neighbour and the map is what the code actually answers with.
planned_bad=$(python3 - <<'PYX'
import re
src = open('internal/analyze/planned.go', encoding='utf-8').read()
start = src.find('var planned = map[string]string{')
bad = []
if start < 0:
    bad.append('internal/analyze/planned.go: the map was not found')
else:
    body = src[start:]
    end = body.find('}')
    if end < 0:
        bad.append('internal/analyze/planned.go: the map has no closing brace')
        body = ''
    else:
        body = body[:end]
    code = sorted({name for name in re.findall(r'"[^"]+"\s*:\s*"([^"]+)"', body)})
    if code:
        road = open('docs/project/ROADMAP.md', encoding='utf-8').read()
        m = re.search(r'候选是([^。]+)。', road[road.index('## 六、'):])
        if not m:
            bad.append('docs/project/ROADMAP.md: section 六 does not name the candidate languages')
        else:
            road_names = sorted({n.strip() for n in m.group(1).split('、') if n.strip()})
            if code != road_names:
                bad.append('planned.go has %s, ROADMAP §6 says %s' % (', '.join(code), ', '.join(road_names)))
    text = open('README.md', encoding='utf-8').read()
    rows = len(re.findall(r'^\| [^|]+ \| Planned \|', text, flags=re.M))
    if rows != len(code):
        bad.append('README has %d Planned row(s), planned.go has %d' % (rows, len(code)))
print('; '.join(bad))
PYX
)
if [ -z "$planned_bad" ]; then
  pass "the roadmap languages are the same list in the code, the roadmap and the README"
else
  fail "the roadmap language list disagrees: $planned_bad"
fi

# 37. README's roadmap table says how many languages are wired; that has to be the number `LangOf` accepts. Rule 20 counts
#     the takeover rows (9) and rule 36 the planned rows (5); neither notices a language that is readable but missing from
#     the roadmap, which is how a table stops describing the tool.
wired_bad=$(python3 - <<'PYY'
import re
src = open('internal/ts/types.go', encoding='utf-8').read()
body = src[src.index('func LangOf('):]
body = body[:body.index('\n}')]
langs = sorted(set(re.findall(r'return (\w+), true', body)))
# Three JS-family languages are one row for a reader; two C-family languages are two rows, because `enable` differs.
family = {'TSX': 'js', 'TypeScript': 'js', 'JavaScript': 'js', 'Python': 'python', 'Ruby': 'ruby', 'Java': 'java',
          'C': 'c', 'Cpp': 'cpp', 'Php': 'php', 'Kotlin': 'kotlin', 'CSharp': 'csharp', 'PowerShell': 'powershell'}
groups = {family.get(l, l) for l in langs}
# Only the roadmap table, whichever page carries it: the Chinese header is 核对在什么上, the English one is Checked on.
# The takeover table marks the same languages again with a different header, and counting both got 17 on the first try.
section = None
for candidate in ('README.md', 'docs/readme/README_zh.md'):
    readme = open(candidate, encoding='utf-8').read()
    for header in ('| 语言 | 状态 | 核对在什么上 |', '| Language | Status | Checked on |'):
        if header in readme:
            start = readme.index(header)
            section = readme[start:]
            section = section[:section.index('\n\n')]
            break
    if section is not None:
        break
if section is None:
    print('no page carries the roadmap table')
    raise SystemExit(0)
rows = re.findall(r'^\| [^|]+ \| \*{0,2}(Verified|Tested|analyze only)\*{0,2} \|', section, flags=re.M)
bad = []
if not langs:
    bad.append('internal/ts/types.go: LangOf was not found')
elif len(rows) != len(groups):
    bad.append('README lists %d wired language(s), LangOf accepts %d (%s)' % (len(rows), len(groups), ', '.join(sorted(groups))))
print('; '.join(bad))
PYY
)
if [ -z "$wired_bad" ]; then
  pass "README's wired languages are the ones LangOf accepts"
else
  fail "the wired language count disagrees: $wired_bad"
fi

# 38. The language switcher is a promise: every language it names has a file, every file exists, and every translated
#     page carries the same switcher back. Adding a language by linking it and forgetting the file is the failure this
#     rule is for — the link would be dead on GitHub and no other rule reads docs/readme/.
switcher_bad=$(python3 - <<'PYZ'
import glob, os, re
root = 'README.md'
text = open(root, encoding='utf-8').read()
line = re.search(r'^<sub>.*?</sub>$', text, flags=re.M)
bad = []
if not line:
    bad.append('README has no switcher line')
else:
    links = re.findall(r'\]\((docs/readme/README_[^)]+\.md)\)', line.group(0))
    if len(links) < 2:
        bad.append('the switcher names %d translation(s)' % len(links))
    for link in links:
        if not os.path.exists(link):
            bad.append('missing %s' % link)
    files = sorted(glob.glob('docs/readme/README_*.md'))
    extra = [f for f in files if f not in links]
    if extra:
        bad.append('files with no switcher link: %s' % ', '.join(extra))
    for f in files:
        body = open(f, encoding='utf-8').read()
        if not re.search(r'^<sub>.*?</sub>$', body, flags=re.M):
            bad.append('%s has no switcher line' % f)
print('; '.join(bad))
PYZ
)
if [ -z "$switcher_bad" ]; then
  pass "the language switcher names files that exist, and every translation carries it"
else
  fail "the language switcher disagrees: $switcher_bad"
fi

# 39. The hero picture is generated from the tool's own output, so two things can go wrong silently: the file is missing
#     (a broken image on the front page) or it was drawn by hand and no longer matches what `record`/`gate` print. This
#     checks the file exists, that every README shows it, and that regenerating it changes nothing — the same rule
#     `contract` applies to the crates.
hero_bad=""
if [ ! -f docs/assets/readme/hero.svg ]; then
  hero_bad="docs/assets/readme/hero.svg is missing"
else
  for f in README.md docs/readme/README_*.md; do
    grep -q 'assets/readme/hero.svg' "$f" || hero_bad="$hero_bad $f(no hero)"
  done
  before=$(md5 -q docs/assets/readme/hero.svg 2>/dev/null || shasum docs/assets/readme/hero.svg | cut -d' ' -f1)
  ./scripts/hero-svg.sh >/dev/null 2>&1 || hero_bad="$hero_bad hero-svg.sh(failed)"
  after=$(md5 -q docs/assets/readme/hero.svg 2>/dev/null || shasum docs/assets/readme/hero.svg | cut -d' ' -f1)
  [ "$before" = "$after" ] || hero_bad="$hero_bad hero.svg(stale: regenerate with ./scripts/hero-svg.sh)"
fi
if [ -z "$hero_bad" ]; then
  pass "the hero picture is generated from the tool and every README shows it"
else
  fail "the hero picture: $hero_bad"
fi

# 40. The site is generated from source templates/READMEs, so it cannot drift from them — as long as nobody edits a page by hand. This
#     runs the generator in check mode: any page that would change means the site and the READMEs disagree.
site_bad=$(python3 scripts/build-site.py --check 2>&1)
if [ $? -eq 0 ]; then
  pass "the site's fifteen language pages are up to date"
else
  fail "the site is stale: $site_bad"
fi

echo
if [ "$failures" -eq 0 ]; then
  echo "the documents match the tool"
else
  echo "$failures document claim(s) are out of date"
fi
exit $((failures > 0))
