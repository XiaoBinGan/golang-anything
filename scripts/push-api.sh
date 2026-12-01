#!/usr/bin/env bash
# Push the working commit to `dev` through GitHub's Git Data API.
#
# For the times `git push` cannot reach github.com — this machine has hit `HTTP2 framing`, `Empty reply from server`, `SSL connection timeout` and `Could not resolve host` on the same
# afternoon. The hook runs locally, so the commit already exists; only the transport is missing.
#
#   scripts/push-api.sh [remote]        default: origin
#
# It compares the local tree with the remote tree **by blob id**, which git computes from content, so it needs no shared history: the API-made commits and the local ones have
# different ids for the same bytes. Files whose id differs are uploaded as base64 of their bytes — `-f content="$(cat FILE)"` loses the trailing newline, which cost a commit and a fix.
#
# Afterwards run `git fetch && git reset --hard origin/dev`: the API-made commit has a different id from the local one.
set -euo pipefail

REMOTE=${1:-origin}
SLUG=$(git config --get "remote.$REMOTE.url" | sed -E 's#(git@github.com:|https://github.com/)##; s#\.git$##')
[ -n "$SLUG" ] || { echo "push-api: cannot tell the repository from remote.$REMOTE" >&2; exit 2; }

BASESHA=$(gh api "repos/$SLUG/git/ref/heads/dev" -q .object.sha)
# `/git/commits/{sha}` answers a commit object (`tree.sha`); `/commits/{sha}` would answer `.commit.tree.sha`. Two endpoints, two shapes.
BASETREE=$(gh api "repos/$SLUG/git/commits/$BASESHA" -q .tree.sha)
# Two listings in a directory of their own per run: `/tmp/push-api-*.txt` would be shared with any other run on this machine, which is the hazard the gate scripts lost a round to.
WORK=$(mktemp -d "${TMPDIR:-/tmp}/push-api.XXXXXX")
trap 'rm -rf "$WORK"' EXIT
gh api "repos/$SLUG/git/trees/$BASETREE?recursive=1" --paginate -q '.tree[] | .path + " " + .sha' > "$WORK/remote.txt"
git ls-tree -r HEAD | awk '{print $3" "$4}' | awk '{print $2" "$1}' | sort > "$WORK/local.txt"

FILES=$(python3 - "$WORK" <<'PY'
import sys, os
work = sys.argv[1]
local = {}
for line in open(os.path.join(work, 'local.txt')):
    path, sha = line.split()
    local[path] = sha
remote = {}
for line in open(os.path.join(work, 'remote.txt')):
    path, sha = line.split()
    remote[path] = sha
changed = [p for p, s in local.items() if remote.get(p) != s]
print(' '.join(changed))
PY
)

if [ -z "$FILES" ]; then
  echo "push-api: the trees already agree; nothing to send (dev is ${BASESHA:0:7})"
  exit 0
fi
echo "push-api: dev is at ${BASESHA:0:7}; sending $(echo "$FILES" | wc -w | tr -d ' ') file(s) from $(git rev-parse --short HEAD)"

SLUG="$SLUG" BASESHA="$BASESHA" BASETREE="$BASETREE" FILES="$FILES" python3 - <<'PY'
import base64, json, os, subprocess, sys

slug = os.environ['SLUG']; R = 'repos/' + slug
base, basetree = os.environ['BASESHA'], os.environ['BASETREE']

def gh(*args, data=None):
    p = subprocess.run(['gh', 'api'] + list(args), input=json.dumps(data) if data else None,
                       capture_output=True, text=True)
    if p.returncode:
        sys.exit('push-api: ' + p.stderr.strip()[:300])
    return p.stdout.strip()

tree = []
for path in os.environ['FILES'].split():
    mode = '100755' if os.access(path, os.X_OK) else '100644'
    sha = json.loads(gh('-X', 'POST', f'{R}/git/blobs', '--input', '-',
                        data={'content': base64.b64encode(open(path, 'rb').read()).decode(),
                              'encoding': 'base64'}))['sha']
    tree.append({'path': path, 'mode': mode, 'type': 'blob', 'sha': sha})

newtree = json.loads(gh('-X', 'POST', f'{R}/git/trees', '--input', '-',
                        data={'base_tree': basetree, 'tree': tree}))['sha']
message = subprocess.run(['git', 'log', '-1', '--pretty=%B'], capture_output=True, text=True).stdout
commit = json.loads(gh('-X', 'POST', f'{R}/git/commits', '--input', '-',
                       data={'message': message, 'tree': newtree, 'parents': [base]}))['sha']
gh('-X', 'PATCH', f'{R}/git/refs/heads/dev', '--input', '-', data={'sha': commit, 'force': False})
print(f'push-api: dev -> {commit[:7]} ({len(tree)} file(s))')
PY

echo "push-api: now run: git fetch origin dev && git reset --hard origin/dev"
