#!/usr/bin/env bash
# Push the current commit to `dev` through GitHub's Git Data API.
#
# For the times `git push` cannot reach github.com — this machine has hit `HTTP2 framing`, `Empty reply from server`, `SSL connection timeout` and `Could not resolve host` on the same
# afternoon. The hook runs locally, so the commit already exists; only the transport is missing.
#
#   scripts/push-api.sh [remote]        default: origin
#
# How it works, and why in this shape:
#
#   - The tree is built **from the local index**, every file, bottom-up per directory. It is *not* built on top of the remote tree: `base_tree` inherits whatever the remote holds, and
#     with no way to list a remote tree recursively through `gh api` (the `recursive=1` parameter does not reach the API; it answers the root only) the script cannot tell what that is.
#     Pushing on top of a tree it could not read is how this repository lost `docs/`, `scripts/`, `testdata/`, `internal/` and `cmd/` for four commits.
#   - The bytes come from `git cat-file blob HEAD:<path>`, not from the working file: an uncommitted edit would otherwise enter the commit.
#   - **Before anything is sent**, the built tree id is compared with `git rev-parse HEAD^{tree}`. Git ids are content-addressed, so equality means the tree is the commit's tree, byte for
#     byte. A mismatch stops the script and moves no ref: a wrong tree is worse than a failed push.
#   - Blobs go up as base64 of their bytes. `-f content="$(cat FILE)"` loses the trailing newline, which cost a commit and then a fix.
#
# Afterwards: `git fetch origin dev && git reset --hard origin/dev` — the API-made commit has a different id from the local one.
set -euo pipefail

REMOTE=${1:-origin}
SLUG=$(git config --get "remote.$REMOTE.url" | sed -E 's#(git@github.com:|https://github.com/)##; s#\.git$##')
[ -n "$SLUG" ] || { echo "push-api: cannot tell the repository from remote.$REMOTE" >&2; exit 2; }

# SSH first: when the HTTPS transport is what is broken, the same key usually still works, and this is one command instead of twenty. `push-api.sh` stays the name because that is what it is for;
# the SSH attempt is here so the reader does not have to know which of the two is broken tonight.
if git ls-remote "git@github.com:$SLUG.git" HEAD >/dev/null 2>&1; then
  if git push "git@github.com:$SLUG.git" HEAD:dev 2>&1 | tail -1; then
    echo "push-api: sent over SSH; nothing else to do"
    exit 0
  fi
fi
echo "push-api: SSH did not work either; building the commit through the API"

BASESHA=$(gh api "repos/$SLUG/git/ref/heads/dev" -q .object.sha)
WANT=$(git rev-parse 'HEAD^{tree}')
echo "push-api: dev is at ${BASESHA:0:7}; sending $(git rev-parse --short HEAD), tree ${WANT:0:7}"

SLUG="$SLUG" BASESHA="$BASESHA" WANT="$WANT" python3 - <<'PY'
import base64, json, os, subprocess, sys

slug = os.environ['SLUG']; R = 'repos/' + slug
base, want = os.environ['BASESHA'], os.environ['WANT']

def gh(*args, data=None):
    p = subprocess.run(['gh', 'api'] + list(args), input=json.dumps(data) if data else None,
                       capture_output=True, text=True)
    if p.returncode:
        sys.exit('push-api: ' + p.stderr.strip()[:300])
    return p.stdout.strip()

listing = subprocess.run(['git', 'ls-tree', '-r', 'HEAD'], capture_output=True, text=True).stdout.splitlines()
files = []
for line in listing:
    meta, path = line.split('\t', 1)
    mode, kind, _ = meta.split()
    if kind == 'blob':
        files.append((path, mode))

uploaded = {}
for i, (path, mode) in enumerate(files, 1):
    content = subprocess.run(['git', 'cat-file', 'blob', 'HEAD:' + path], capture_output=True).stdout
    sha = json.loads(gh('-X', 'POST', f'{R}/git/blobs', '--input', '-',
                        data={'content': base64.b64encode(content).decode(), 'encoding': 'base64'}))['sha']
    uploaded[path] = (mode, sha)
    if i % 60 == 0:
        print(f'push-api: {i}/{len(files)} blobs', flush=True)

root = {}
for path, value in uploaded.items():
    node = root
    parts = path.split('/')
    for part in parts[:-1]:
        node = node.setdefault(part, {})
    node[parts[-1]] = value

def make(node):
    items = []
    for name, value in sorted(node.items()):
        if isinstance(value, dict):
            items.append({'path': name, 'mode': '040000', 'type': 'tree', 'sha': make(value)})
        else:
            mode, sha = value
            items.append({'path': name, 'mode': mode, 'type': 'blob', 'sha': sha})
    return json.loads(gh('-X', 'POST', f'{R}/git/trees', '--input', '-', data={'tree': items}))['sha']

tree = make(root)
if tree != want:
    sys.exit(f'push-api: built tree {tree[:7]} != HEAD tree {want[:7]}; nothing was pushed')

message = subprocess.run(['git', 'log', '-1', '--pretty=%B'], capture_output=True, text=True).stdout
commit = json.loads(gh('-X', 'POST', f'{R}/git/commits', '--input', '-',
                       data={'message': message, 'tree': tree, 'parents': [base]}))['sha']
gh('-X', 'PATCH', f'{R}/git/refs/heads/dev', '--input', '-', data={'sha': commit, 'force': False})
print(f'push-api: dev -> {commit[:7]}; the tree is HEAD\'s, byte for byte ({len(files)} files)')
PY

echo "push-api: next, and only if the fetch succeeds:  git fetch origin dev && git reset --hard origin/dev"
echo "push-api:   a failed fetch leaves origin/dev at its old value, and the reset would then undo what this script just sent"
