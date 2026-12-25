#!/bin/sh
# The Deno oracle: it reads each file it is given as a project's deno.json,
# installs what its imports name, with Deno resolving each from its
# registry, and prints one line of JSON for each: the deno.lock Deno wrote,
# ["lock", text], and the version of each package Deno resolved, as deno
# info reads it, ["npm", name, version] or ["jsr", name, version], sorted.
# main.ts imports every import of the file.
#
#   sh oracle.sh VERSION FILE...
#
# The image pins Deno (denoland/deno:VERSION); the oracle refuses another
# release. CI never runs it: the corpora it writes are committed
# (oracle_test.go).
set -eu
want=$1; shift
got=$(deno --version | sed -n 's/^deno \([^ ]*\).*/\1/p')
[ "$got" = "$want" ] || { echo "deno is $got, the corpus pins $want" >&2; exit 1; }
export DENO_DIR=$(mktemp -d)
for f in "$@"; do
    d=$(mktemp -d)
    cp "$f" "$d/deno.json"
    (cd "$d" && deno eval --no-config 'const c = JSON.parse(Deno.readTextFileSync("deno.json")); Deno.writeTextFileSync("main.ts", Object.keys(c.imports).map((k, i) => `import * as m${i} from "${k}"; console.log(m${i});`).join("\n"))')
    if [ "${want%%.*}" = 1 ]; then (cd "$d" && deno cache main.ts >/dev/null 2>&1) || true; else (cd "$d" && deno install --entrypoint main.ts >/dev/null 2>&1) || true; fi
    (cd "$d" && deno info --json main.ts 2>/dev/null || echo '{}') >"$d/info.json"
    (cd "$d" && deno eval --no-config '
const lock = (() => { try { return Deno.readTextFileSync("deno.lock") } catch { return "" } })()
const info = JSON.parse(Deno.readTextFileSync("info.json"))
const out = []
for (const p of Object.values(info.npmPackages ?? {})) out.push(["npm", p.name, p.version])
for (const m of info.modules ?? []) {
  const g = /^https:\/\/jsr\.io\/(@[^/]+\/[^/]+)\/([^/]+)\//.exec(m.specifier ?? "")
  if (g) out.push(["jsr", g[1], g[2]])
}
const seen = new Set()
const entries = out.filter(e => { const k = JSON.stringify(e); if (seen.has(k)) return false; seen.add(k); return true })
entries.sort((a, b) => JSON.stringify(a) < JSON.stringify(b) ? -1 : 1)
if (lock === "") console.log(JSON.stringify({ refused: "no lock" }))
else console.log(JSON.stringify({ entries: [["lock", lock], ...entries] }))')
    rm -rf "$d"
done
