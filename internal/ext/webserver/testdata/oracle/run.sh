#!/bin/sh
# run.sh <server> <cases>: answer the webserver differential's cases for one server, in the
# server's official image (ci/job-images.txt pins it; oracle_test.go says what the differential
# compares).
#
#   nginx    nginx -t for a tok case, nginx -T for an inc case
#   haproxy  haproxy -c
#   caddy    caddy adapt, beside caddyfile.Parse, which testdata/oracle/caddy.go asks
#
# <cases> is the directory TestOracleCases wrote. Each case under <cases>/<server> is copied to
# /tmp/webserver-oracle, the path its absolute includes name (oracleRoot), and run there under
# only the environment its case file lists. The server's output and exit status go to the case's
# answer, or for caddy its adapt, and the server's version to <cases>/<server>.version. A case
# the server refuses is an answer like any other, so the script fails only when it cannot run.
set -eu

server=${1:?usage: run.sh <server> <cases>}
cases=${2:?usage: run.sh <server> <cases>}
root=/tmp/webserver-oracle
[ -d "$cases/$server" ] || { echo "run.sh: $cases/$server holds no case" >&2; exit 2; }
# Absolute, since caddy adapt runs from the case's directory and writes its answer from there:
# the weekly job passes oracle, relative, and every adapt went nowhere.
cases=$(cd "$cases" && pwd)
bin=$(command -v "$server") || { echo "run.sh: no $server on PATH" >&2; exit 2; }
case $server in
    nginx) "$bin" -v >"$cases/$server.version" 2>&1 ;;
    haproxy) "$bin" -v | head -n 1 >"$cases/$server.version" ;;
    caddy) "$bin" version >"$cases/$server.version" ;;
    *) echo "run.sh: $server is none of nginx, haproxy and caddy" >&2; exit 2 ;;
esac

n=0
for dir in "$cases/$server"/*/; do
    dir=${dir%/}
    kind=$(sed -n 's/^kind //p' "$dir/case")
    entry=$(sed -n 's/^entry //p' "$dir/case")
    rm -rf "$root"
    mkdir -p "$root"
    cp -R "$dir/files/." "$root/"
    # The case's environment and nothing else, so a variable the runner sets cannot change what
    # HAProxy's ${NAME} or Caddy's {$NAME} reads.
    set --
    while IFS= read -r line; do
        case $line in "env "*) set -- "$@" "${line#env }" ;; esac
    done <"$dir/case"
    out=$dir/answer
    status=0
    case $server/$kind in
        nginx/inc) env -i "$@" "$bin" -T -c "$root/$entry" -p "$root/" >"$out" 2>&1 || status=$? ;;
        nginx/*) env -i "$@" "$bin" -t -c "$root/$entry" -p "$root/" >"$out" 2>&1 || status=$? ;;
        haproxy/*) env -i "$@" "$bin" -c -f "$root/$entry" >"$out" 2>&1 || status=$? ;;
        caddy/*)
            out=$dir/adapt
            (cd "$root" && env -i HOME=/tmp "$@" "$bin" adapt --config "$entry" --adapter caddyfile >"$out" 2>&1) || status=$?
            ;;
    esac
    echo "exit $status" >>"$out"
    n=$((n + 1))
done
rm -rf "$root"
echo "run.sh: $server answered $n cases ($(cat "$cases/$server.version"))"
