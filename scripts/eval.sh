#!/usr/bin/env bash
# Head-to-head evaluation. Needs both tools, both crates, and node.
set -uo pipefail
. "$(dirname "$0")/env.sh"
# Both tools and both crates have to be there, and a missing one should say so rather than throw a traceback from inside subprocess.
need=${RUST_ANYTHING:-/tmp/ra-39/target/release/rust-anything}
if [ ! -x "$need" ]; then
    echo "eval: nothing to compare — $need is not there" >&2
    echo "      set RUST_ANYTHING and RUST_CRATE to a rust-anything build and its crate, then run scripts/build.sh first" >&2
    exit 2
fi
exec python3 "$(dirname "$0")/eval.py"
