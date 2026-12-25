#!/bin/sh
# The Bun oracle: it reads each file it is given as a project's bun.lock,
# beside a package.json of no dependencies, with bun pm ls --all, and prints
# one line of JSON for each: each entry Bun listed, [key, version], sorted,
# or Bun's refusal.
#
#   sh oracle.sh FILE...
#
# The image pins Bun (oven/bun:1.3.4); the oracle refuses another release.
# CI never runs it: the corpus it writes is committed (oracle_test.go).
set -eu
[ "$(bun --version)" = 1.3.4 ] || { echo "bun is $(bun --version), the corpus pins 1.3.4" >&2; exit 1; }
for f in "$@"; do
    d=$(mktemp -d)
    cp "$f" "$d/bun.lock"
    echo '{"name": "o"}' >"$d/package.json"
    if out=$(cd "$d" && bun pm ls --all 2>&1); then
        printf '%s\n' "$out" | sed -n 's/^.*── //p' | sort | bun -e '
const lines = (await Bun.stdin.text()).split("\n").filter(Boolean)
const entries = lines.map(l => { const i = l.indexOf("@", 1); return [l.slice(0, i), l.slice(i + 1)] })
console.log(JSON.stringify(entries.length ? { entries } : {}))'
    else
        printf '%s\n' "$out" | grep -o 'error: .*' | head -1 | bun -e 'console.log(JSON.stringify({ refused: (await Bun.stdin.text()).trim() || "refused" }))'
    fi
    rm -rf "$d"
done
