#!/bin/bash
# run.sh <cases>: answer the nix kind's oracle cases with Nix itself, in the official image
# nixos/nix:2.36.1 pinned by digest (oracle_test.go, oracleImage, says how a run starts it).
#
# <cases> is the directory TestRegenerateOracle wrote. Each case directory holds the case's Nix
# file, named in its file `case`, and the expressions to ask: `expr`, whose value is the value
# at the spec's path, or `base` and `rest`, the set before a * and the selection after it. The
# script asks Nix whether its parser takes the file (nix-instantiate --parse), for a flake.nix
# whether nix flake metadata takes the flake (flake, below), and then what the
# expression evaluates to: its type, and for a string, a number, a boolean or null its value as
# JSON, for a list each element's. A failure is an answer like any other, so the script fails only
# when it cannot run. It writes the answers to stdout as a txtar archive, a file <case>/oracle for
# each case, and Nix's version first. With `globals` in place of <cases> it prints instead each
# name of builtins that Nix's base environment binds, bare or with __ before it.
#
# Nix evaluates with restrict-eval on, only the case directory on its search path and no NIX_PATH,
# so no import, file or URL outside the case is read, and in read-only mode, so nothing is added to
# the store: an expression that would need either fails, and its answer says so.
set -u

cases=${1:?usage: run.sh <cases>|globals}
export NIX_PATH= HOME=/tmp

if [ "$cases" = globals ]; then
    names=$(nix-instantiate --eval --json -E 'builtins.attrNames builtins' | tr -d '[]"' | tr ',' ' ')
    for n in $names; do
        for c in "$n" "__$n"; do
            if nix-instantiate --parse -E "$c" >/dev/null 2>&1; then echo "$c"; fi
        done
    done
    exit 0
fi

# ev evaluates the expression $1 in the current directory, with --json when $2 is json.
ev() {
    local json=
    [ "${2:-}" = json ] && json=--json
    nix-instantiate --eval $json --readonly-mode --option restrict-eval true \
        --option allow-import-from-derivation false -I "$PWD" -E "$1" 2>.err
}

# flake prints whether nix flake metadata takes the flake in the current directory, writing no
# lock file: "flake 0", or "flake 1" and Nix's error on one line, from its first "error:", so the
# warnings and git's lines before it do not fill the line. It reads a copy of the case in
# /tmp/flake-case, every file dated 1970, so the flake's path, narHash and lastModified, which
# Nix's error names, are the same at every run, and the path is written as ".". The network is
# cut, a proxy that refuses for curl and a failing ssh for git, and the flake registry is an empty
# file, so every input Nix must download fails and every indirect one fails to resolve without
# reaching the outside; the caller tells a refusal of the flake as written from those by the
# error's trace (oracle_test.go, refusedAsWritten).
flake() {
    local dir=/tmp/flake-case msg
    rm -rf "$dir" && mkdir "$dir" && cp -r . "$dir" && rm -f "$dir/oracle" "$dir/.err"
    find "$dir" -exec touch -h -d @1 {} +
    echo '{"flakes": [], "version": 2}' >/tmp/registry.json
    if env http_proxy=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 all_proxy=http://127.0.0.1:9 \
        GIT_SSH_COMMAND=false nix --extra-experimental-features 'nix-command flakes' flake metadata \
        --offline --option flake-registry /tmp/registry.json --no-write-lock-file "path:$dir" \
        >/dev/null 2>/tmp/flake.err; then
        echo "flake 0"
    else
        msg=$(cat /tmp/flake.err)
        [[ $msg == *error:* ]] && msg="error:${msg#*error:}"
        echo "flake 1 $(printf '%s' "${msg//"$dir"/.}" | tr -s ' \n' '  ' | cut -c1-1000)"
    fi
}

# fail prints the answer of subject $1 whose evaluation failed: Nix's first error line.
fail() {
    echo "$1 error $(tr -s ' \n' '  ' <.err | cut -c1-300)"
}

# describe prints the answers of subject $1, the expression $2, and with $3 = deep each
# element of a list.
describe() {
    local id=$1 e=$2 t n i
    if ! t=$(ev "builtins.typeOf ($e)"); then
        fail "$id"
        return
    fi
    t=${t//\"/}
    echo "$id type $t"
    case $t in
        string | int | bool | null | float)
            if v=$(ev "$e" json); then echo "$id value $v"; else fail "$id"; fi
            ;;
        list)
            [ "${3:-}" = deep ] || return
            if ! n=$(ev "builtins.length ($e)"); then
                fail "$id"
                return
            fi
            echo "$id length $n"
            for ((i = 0; i < n; i++)); do describe "${id}e$i" "builtins.elemAt ($e) $i"; done
            ;;
    esac
}

# answer prints the answers of the case in directory $1.
answer() {
    cd "$1" || exit 2
    local file n i names
    file=$(grep -m1 "^file " case)
    file=${file#file }
    if nix-instantiate --parse "./$file" >/dev/null 2>.err; then echo "parse 0"; else echo "parse 1 $(tr -s " \n" "  " <.err | cut -c1-300)"; fi
    [ "$file" = flake.nix ] && flake
    if [ -f expr ]; then
        describe "." "$(cat expr)" deep
    elif [ -f base ]; then
        if ! names=$(ev "builtins.attrNames ($(cat base))" json); then
            fail "names"
        else
            echo "names $names"
            n=$(ev "builtins.length (builtins.attrNames ($(cat base)))")
            for ((i = 0; i < n; i++)); do
                describe "n$i" "(builtins.elemAt (builtins.attrValues ($(cat base))) $i)$(cat rest)" deep
            done
        fi
    fi
    rm -f .err
}

cd "$cases" || exit 2
echo "-- nix.version --"
nix --version
for dir in */; do
    dir=${dir%/}
    (answer "$dir" >"$dir/oracle")
done
for dir in */; do
    echo "-- ${dir}oracle --"
    cat "$dir/oracle"
done
