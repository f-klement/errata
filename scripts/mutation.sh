#!/bin/sh
# mutation.sh: run gremlins over each package of a scope, each held to its own floors.
#
# Usage: scripts/mutation.sh [--diff <base>] [--deadline <epoch seconds>] [--jobs <n>] [--most <n>]
#                            [--memory-request <quantity>] [--narrow on|off] [--show-killed yes|no]
#                            [--redundant yes|no] all | none | <package directory>[@<k>/<n>]...
#   make mutation                                   every package, as locally and weekly
#   make mutation MUTATION_SCOPE="internal/config"  the packages listed
#   make mutation MUTATION_SCOPE="internal/config" MUTATION_DIFF=<commit>
#                                                   the lines those packages changed since it
#   make mutation ... MUTATION_DEADLINE=<epoch seconds>
#                                                   ending by then, leaving out and naming a
#                                                   package that would not (left_out below)
#   make mutation ... MUTATION_JOBS=<n>             n packages at once (run_slot below); CI's
#                                                   mutation job sets it from its pod (#151)
#   make mutation ... MUTATION_DIFF=<commit> MUTATION_MOST=<n>
#                                                   at most n packages, those with the most
#                                                   changed lines; the rest are left out (#151)
#   make mutation MUTATION_MEMORY_REQUEST=2Gi       the memory guard (ci/README.md, The weekly pass)
#   make mutation ... MUTATION_NARROW=off           every mutant runs its package's whole tests
#                                                   (--narrow off; narrowing below, #264)
#   make mutation ... MUTATION_SHOW_KILLED=yes      the log names each killed mutant too (--show-killed yes), so two
#                                                   runs compare mutant by mutant
#   make mutation MUTATION_SCOPE=<pkg> MUTATION_REDUNDANT=yes
#                                                   after each pass, the tests that add no
#                                                   block and no kill (--redundant yes, below)
#   make mutation MUTATION_SCOPE="internal/extract/core@1/2"
#                                                   shard 1 of 2 of the package (Shards, below)
#
# Each package is one pass, `gremlins unleash <package directory>`, judged alone against its
# floors (scripts/mutation-floors.txt, read below). A package directory is one under internal/
# or scripts/ that holds Go files, nested or not: internal/config, internal/extract,
# internal/extract/ini, scripts/crap. The packages of scripts/ are the gate's own tools, package
# main each, and a mutant of one that lives is a check that passes what it should refuse.
# The path scopes gremlins' coverage pass, its mutants and so its timeout per mutant to that
# package. `all` is every package `go list` finds under internal/ and scripts/, so the weekly
# pass judges each package exactly as a run by hand does. `none` mutates nothing and passes.
# CI's mutation job passes the scope ci/mutation-scope.sh computes, with --diff
# (ci/push-mutation.sh); that script says which packages a pipeline puts in it. A
# package .gremlins.yaml excludes whole, or one under a directory it excludes whole, such as
# internal/heapcap, is listed and skipped.
#
# Gremlins mutates every Go file under the path it is given, and matches exclude-files against
# each file's path relative to that path (gremlins v0.6.0, internal/engine/engine.go walks
# os.DirFS of the path). So a pass over internal/extract would also mutate internal/extract/ini,
# and a pattern such as ^internal/extract/coretest/ matches nothing in it. Each pass's config
# therefore excludes every file below the package's own directory, and repeats each pattern of
# .gremlins.yaml anchored under the package with the package's path taken off (config_for).
# Gremlins' coverage pass still runs the tests under the whole path, ./<path>/..., so a package
# with packages below it has a longer pass, and so a longer timeout per mutant.
#
# Gremlins runs in a copy of the tracked tree under TMPDIR, not in the project directory. It
# copies the module root once per worker, and in CI that root holds Go's module and build
# caches, 1 to 1.5 GB, so a run wrote 2 to 3 GB of copies (measured 2026-10-18). The copy has
# what git tracks plus untracked files it does not ignore, so work not yet committed is
# mutated too. Outside a git checkout there is nothing to list, and gremlins runs in place.
#
# Two go test flags reach gremlins' runs through GOFLAGS, since gremlins passes no flags of
# its own choosing. -vet=off: lint already runs govet, and vet was about 5% of a mutant's
# cost. -count=1: the timeout per mutant is a multiple of the coverage pass's duration, and a
# coverage pass answered from Go's test cache takes a fraction of a second, which would turn
# every slow mutant into a timeout.
#
# --diff <base> mutates only the lines a package changed since <base>: gremlins' own --diff, which
# marks every mutant outside the changed lines Skipped. As gremlins v0.6.0 wires it, it skips
# every mutant here. It runs `git diff --merge-base <base>` in the directory it runs in
# (internal/diff/parse.go), and the copy under TMPDIR has no .git; and it looks a mutant's file up
# in that diff by its path relative to the package (internal/engine/engine.go walks os.DirFS of
# the package, and diff.go keys on the diff's new name), while git names files from the
# repository root. So this script makes each package's diff itself, in the checkout, with
# --relative, and a `git` on PATH for the gremlins call prints it (the shim). A package whose
# own Go code did not change, in scope through its tests, its testdata or a module bump, is
# skipped and left to the weekly pass: an empty diff would make gremlins mutate all of it
# (diff.go: an empty Diff counts every position as changed), and a whole pass can take most of
# an hour (extract/ini, 1500 mutants), past a push's 25 minutes (owner decision 2026-10-24).
# ci/test-ci.sh runs the real gremlins on a module of its own to show that a diff run mutates
# the changed lines and skips the rest.
#
# --jobs <n> runs up to n packages at once (#151). A push that lands several tickets scopes a
# dozen packages, and each pays for its build, its timing and gremlins' coverage pass even when
# its changed lines hold a handful of mutants: pipeline 2986574549 ran 13 packages one after
# the other in 1417 s, over the 25 minutes. ci/push-mutation.sh picks n from the pod's CPUs
# and memory. The mutants that run at once stay at .gremlins.yaml's workers, shared out
# between the packages, so the timing each package measures holds as it does today. Each
# package's verdict, the LEFT OUT for time line and the exit status are the same either way,
# and its log is printed whole, in the order of the scope, once every package has ended. The
# weekly pass runs one package at a time, so each package's memory line is its own.
#
# Shards. A scope entry <package>@<k>/<n> mutates shard k of n of one package, so a package
# whose whole pass would outlast a CI job's timeout can run in n jobs (internal/extract/core in
# the weekly pass, .gitlab-ci.yml). The package's own non-test Go files in the copy below, which
# holds what git lists, are split by line count: largest first, the name breaking a tie,
# each into the shard with the fewest lines so far, the lowest numbered on a tie. Every job
# computes the same split from the same tree, and a new file lands in one shard with no list to
# edit. A shard's pass is the package's pass with the other shards' files excluded (config_for),
# so its coverage pass, its limit per mutant and its narrowing are the package's. It is judged
# alone, against the package's floors, on its own counts, as a diff run is judged on a part of
# a package. Its verdict line names the entry, <package>@<k>/<n>. Each shard times the same
# pass and the same mutant, so only shard 1 prints the package's floors row. gremlins v0.6.0
# selects mutants only by file and by diff, so a shard is a set of files, not a range of
# mutants. A shard's summary line ends with its counts (shard_counts), from which
# ci/land-record.sh judges a package's shards together.
set -eu
GREMLINS=${GREMLINS:-gremlins}

refuse() {
    echo "mutation: REFUSED: $1" >&2
    exit 2
}

# has_go <directory>: it holds a Go file.
has_go() {
    for f in "$1"/*.go; do
        [ -e "$f" ] && return 0
    done
    return 1
}

# quantity_bytes <quantity>: the request in bytes, in the forms ci/README.md (The weekly pass)
# gives; returns 1 on another form and 2 over the 1Ti ceiling, before the product can overflow.
quantity_bytes() {
    n=${1%%[!0-9]*}
    case "$n" in ''|0*) return 1 ;; ???????????????????*) return 2 ;; esac
    case "${1#"$n"}" in
        '') m=1 ;;
        k) m=1000 ;;
        M) m=1000000 ;;
        G) m=1000000000 ;;
        T) m=1000000000000 ;;
        Ki) m=1024 ;;
        Mi) m=1048576 ;;
        Gi) m=1073741824 ;;
        Ti) m=1099511627776 ;;
        *) return 1 ;;
    esac
    [ "$n" -le $((1099511627776 / m)) ] || return 2
    echo $((n * m))
}

# shard_spec <entry>: sets shard_k and shard_n from <package>@<k>/<n>, and refuses any other
# form: k and n whole numbers with no leading zero, n at least 2, k from 1 to n.
shard_spec() {
    spec=${1##*@}
    case "$spec" in
        [1-9]*/[1-9]*) shard_k=${spec%%/*} shard_n=${spec#*/} ;;
        *) refuse "'$1' names no shard: a shard is <package>@<k>/<n>, such as internal/extract/core@1/2" ;;
    esac
    case "$shard_k$shard_n" in
        *[!0-9]*) refuse "'$1' names no shard: a shard is <package>@<k>/<n>, such as internal/extract/core@1/2" ;;
    esac
    [ "$shard_n" -ge 2 ] || refuse "'$1' is one shard of one, the package itself; name the package alone"
    [ "$shard_k" -le "$shard_n" ] || refuse "'$1' names shard $shard_k of $shard_n, past the last"
}

diff_base="" deadline="" jobs=1 most="" mem_request="" narrow=yes show_killed="" reach_ok="" redundant=""
while :; do
    case "${1:-}" in
        --narrow)
            case "${2:-}" in
                on) narrow=yes ;;
                off) narrow="" ;;
                *) refuse "--narrow takes on or off, not '${2:-}'" ;;
            esac
            shift 2 ;;
        --redundant)
            case "${2:-}" in
                yes) redundant=yes ;;
                no) redundant="" ;;
                *) refuse "--redundant takes yes or no, not '${2:-}'" ;;
            esac
            shift 2 ;;
        --show-killed)
            case "${2:-}" in
                yes) show_killed=k ;;
                no) show_killed="" ;;
                *) refuse "--show-killed takes yes or no, not '${2:-}'" ;;
            esac
            shift 2 ;;
        --memory-request)
            [ "$#" -ge 2 ] || refuse "--memory-request takes the pod's memory request, a Kubernetes quantity such as 2Gi"
            mem_request=$2
            shift 2
            request_bytes=$(quantity_bytes "$mem_request") || case $? in
                2) refuse "--memory-request takes at most 1Ti, more memory than any node has, not '$mem_request'" ;;
                *) refuse "--memory-request takes a whole number above 0 with no leading zero, of bytes or with one of the units k M G T Ki Mi Gi Ti, such as 2Gi; the guard reads no decimal, exponent or other unit, not '$mem_request'" ;;
            esac ;;
        --most)
            [ "$#" -ge 2 ] || refuse "--most takes the number of packages a diff run mutates at most"
            most=$2
            shift 2
            case "$most" in
                ''|*[!0-9]*|0*) refuse "--most takes the number of packages a diff run mutates at most, 1 or more, not '$most'" ;;
            esac ;;
        --jobs)
            [ "$#" -ge 2 ] || refuse "--jobs takes a number of packages to run at once"
            jobs=$2
            shift 2
            case "$jobs" in
                ''|*[!0-9]*|0*) refuse "--jobs takes a number of packages to run at once, 1 or more, not '$jobs'" ;;
            esac ;;
        --diff)
            [ "$#" -ge 2 ] || refuse "--diff takes a base commit"
            diff_base=$2
            shift 2
            case "$diff_base" in
                ''|-*) refuse "--diff takes a base commit, not '$diff_base'" ;;
            esac ;;
        --deadline)
            [ "$#" -ge 2 ] || refuse "--deadline takes a time in seconds since the epoch"
            deadline=$2
            shift 2
            case "$deadline" in
                ''|*[!0-9]*) refuse "--deadline takes a time in seconds since the epoch, not '$deadline'" ;;
            esac ;;
        *) break ;;
    esac
done
[ -z "$redundant" ] || [ -n "$narrow" ] || refuse "--redundant yes reads the index narrowing builds, so it takes --narrow on"
# A diff run kills only the changed lines' mutants, so its kills name too few killers, and the
# list would name a test that alone kills a mutant elsewhere in the package.
[ -z "$redundant" ] || [ -z "$diff_base" ] || refuse "--redundant yes reads the kills of a whole pass, so it takes no --diff"
[ "$#" -gt 0 ] || refuse "no scope given. Usage: scripts/mutation.sh [--diff <base>] [--deadline <epoch seconds>] [--jobs <n>] [--most <n>] [--memory-request <quantity>] [--narrow on|off] [--show-killed yes|no] [--redundant yes|no] all | none | <package directory>..."
# The memory guard reads one package's anon, which only a run of one package at a time gives
# (Memory, below).
[ -z "$mem_request" ] || [ "$jobs" -le 1 ] || refuse "--memory-request bounds each package's own anon, and with --jobs $jobs the packages that run at once share one figure; run them one at a time"
# The weekly pass judges every package whole, so only a diff run, a push's, has a cap.
[ -z "$most" ] || [ -n "$diff_base" ] || refuse "--most caps a diff run's packages; without --diff every package in scope is mutated"
cd "$(dirname "$0")/.."
case "$*" in
    all) [ -z "$diff_base" ] || refuse "--diff takes the packages that changed, not all, which the weekly pass mutates" ;;
    none) ;;
    *)
        for p in "$@"; do
            d=${p%@*}
            [ "$d" = "$p" ] || shard_spec "$p"
            case "$d" in
                all|none) refuse "'$p' stands alone; the scope was: $*" ;;
                */|*//*|./*|*/./*|*/.|../*|*/../*|*/..) refuse "'$p' is not a package directory such as internal/config" ;;
                internal/*|scripts/*)
                    [ -d "$d" ] || refuse "$d is not a package directory in this tree"
                    has_go "$d" || refuse "$d holds no Go file, so it is not a package directory" ;;
                *) refuse "'$p' is not a package directory such as internal/config" ;;
            esac
        done ;;
esac

scope=$*
if [ "$1" = none ]; then
    echo "==> mutation scope: none, so nothing to mutate; passed"
    exit 0
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/errata-mutation.XXXXXX")

# Stopping what the run started (#236). A TERM used to end the script and remove $work while
# the packages run at once ran on. Each slot is a subshell, and with a deadline every command
# that runs tests runs under `timeout` (bounded), which puts itself and what it runs in a process
# group of its own. A TERM to the script's pid alone left the slots running; a TERM to its whole
# process group, as GNU timeout sends when ci/run-on-node.sh's bound runs out, killed the slots,
# and left the timeout groups running as orphans, which no walk from this shell finds. So
# bounded records each timeout's pid, which is its process group, under $work/groups while it
# runs, and on every exit the script stops each process below it by parent and each process in a
# recorded group. It stops them first (SIGSTOP) and looks again until a look finds none it has
# not stopped, so none can start a child it misses: one look on an exit with nothing running,
# two when the first finds processes, three if one forked while the first looked. Then it sends TERM and CONT, which `timeout` hands on to
# its group, waits up to 10 s for them to end, kills the rest, and only then removes $work.
mkdir "$work/groups"
#
# procs_below <file>: into the file, each process below this shell or in a group under
# $work/groups, one pid a line. It runs in the main shell, so the one process that exists only
# for the look is the `cat` that lists the processes, and that one is left out by its pid.
# Linux has /proc; elsewhere ps lists them.
procs_below() {
    if [ -r /proc/self/stat ]; then
        cat /proc/[0-9]*/stat >"$work/procs" 2>/dev/null &
        lister=$!
        wait "$lister" || true
        sed -n 's/^\([0-9]*\) (.*) [A-Za-z] \([0-9]*\) \([0-9]*\) .*/\1 \2 \3/p' "$work/procs" >"$work/procs.table"
    else
        ps -A -o pid= -o ppid= -o pgid= >"$work/procs.table" 2>/dev/null &
        lister=$!
        wait "$lister" || true
    fi
    ls "$work/groups" >"$work/procs.groups"
    awk -v root=$$ -v skip="$lister" -v groups="$work/procs.groups" '
        BEGIN { while ((getline g < groups) > 0) group[g] = 1 }
        { kids[$2] = kids[$2] " " $1; if ($3 in group && $1 != skip && $1 != root) start = start " " $1 }
        END {
            # Every process in a recorded group, then everything below this shell or below one of
            # them, each once.
            seen[root] = 1
            n = split(start, a, " ")
            for (i = 1; i <= n; i++) if (!(a[i] in seen)) { seen[a[i]] = 1; print a[i] }
            q = root start
            while (q != "") {
                n = split(q, a, " "); q = ""
                for (i = 1; i <= n; i++) {
                    m = split(kids[a[i]], c, " ")
                    for (j = 1; j <= m; j++) if (!(c[j] in seen) && c[j] != skip) { seen[c[j]] = 1; print c[j]; q = q " " c[j] }
                }
            }
        }' "$work/procs.table" >"$1"
}
# alive <pid>: the process has not ended. A process that ended and that no parent has reaped
# yet, a zombie, has ended.
alive() {
    if [ -r /proc/self/stat ]; then
        s=$(sed -n 's/^[0-9]* (.*) \([A-Za-z]\) .*/\1/p' "/proc/$1/stat" 2>/dev/null) || return 1
        [ -n "$s" ] && [ "$s" != Z ] && [ "$s" != X ]
    else
        kill -0 "$1" 2>/dev/null
    fi
}
# stop_below: stop every process below this shell and in its recorded groups, as above.
# MUTATION_STOP_LOG, a file, gets the number of looks and of processes stopped, for the tests.
stop_below() {
    stopped="" looks=0
    while [ "$looks" -lt 10 ]; do
        looks=$((looks + 1))
        procs_below "$work/below"
        new=$(awk -v have=" $stopped " 'index(have, " " $1 " ") == 0' "$work/below")
        [ -n "$new" ] || break
        # shellcheck disable=SC2086
        kill -STOP $new 2>/dev/null || true
        stopped="$stopped $(echo $new)"
    done
    [ -z "${MUTATION_STOP_LOG:-}" ] || echo "looks $looks stopped $(echo $stopped | wc -w)" >>"$MUTATION_STOP_LOG"
    [ -n "$stopped" ] || return 0
    # shellcheck disable=SC2086
    { kill -TERM $stopped; kill -CONT $stopped; } 2>/dev/null || true
    i=0 left=$stopped
    while [ "$i" -lt 50 ]; do
        still=""
        for id in $left; do
            if alive "$id"; then still="$still $id"; fi
        done
        left=$still
        [ -n "$left" ] || break
        sleep 0.2
        i=$((i + 1))
    done
    # shellcheck disable=SC2086
    [ -z "$left" ] || kill -KILL $left 2>/dev/null || true
    wait 2>/dev/null || true
}
trap 'stop_below; rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# diff_file <package>: where that package's diff goes.
diff_file() {
    echo "$work/diff/$(echo "$1" | tr / _).diff"
}
# diff_for <package>: when the package's own Go code changed since the base, write its diff, with
# paths relative to the package, to diff_file; nothing otherwise. Run in the checkout, before the
# copy, which has no .git. The diff compares the base with the files as the copy below will hold them: a scratch index
# (GIT_INDEX_FILE) gets every tracked file and every untracked file git does not ignore, so new
# work not yet committed is a change too, and the checkout's own index is left alone.
# --no-renames: a file moved into the package is new code there, so all of it is mutated.
diff_for() {
    : >"$work/diff.names"
    GIT_INDEX_FILE=$work/diff.index git diff --cached --merge-base --no-renames --name-only "$diff_base" -- "$1" >"$work/diff.names"
    if awk -v pre="$1/" 'index($0, pre) == 1 { f = substr($0, length(pre) + 1); if (f !~ /\// && f ~ /\.go$/ && f !~ /_test\.go$/) found = 1 } END { exit !found }' "$work/diff.names"; then
        GIT_INDEX_FILE=$work/diff.index git diff --cached --merge-base --no-renames --relative="$1/" "$diff_base" -- "$1" >"$(diff_file "$1")"
    fi
}
if [ -n "$diff_base" ]; then
    git rev-parse --is-inside-work-tree >/dev/null 2>&1 || refuse "--diff needs a git checkout to compare with $diff_base"
    git rev-parse -q --verify "$diff_base^{commit}" >/dev/null || refuse "--diff $diff_base names no commit in this checkout"
    real_git=$(command -v git)
    mkdir "$work/diff"
    GIT_INDEX_FILE=$work/diff.index git read-tree HEAD
    GIT_INDEX_FILE=$work/diff.index git add -A
    for p in "$@"; do
        diff_for "${p%@*}"
    done
    # The `git` gremlins finds first on PATH. It answers the one call gremlins makes, `git diff
    # --merge-base <base>`, with the package's diff from diff_for, and leaves a mark that it did,
    # so a gremlins that stopped asking cannot pass as a diff run; it hands anything else to git.
    # The path to git is written in, not passed in the environment: gremlins runs the tests, and
    # a test runner such as testscript starts its commands with PATH and little else, so a test
    # that runs git reaches this shim without ERRATA_REAL_GIT. The ERRATA_MUTATION_ variables
    # are read only on gremlins' own call, which has the whole environment.
    mkdir "$work/shim"
    cat >"$work/shim/git" <<'SHIM'
#!/bin/sh
if [ "$#" -eq 3 ] && [ "$1" = diff ] && [ "$2" = --merge-base ]; then
    if [ "$3" != "$ERRATA_MUTATION_BASE" ]; then
        echo "mutation: git shim: asked for a diff from $3, but the base is $ERRATA_MUTATION_BASE" >&2
        exit 1
    fi
    : >"$ERRATA_MUTATION_ASKED"
    exec cat "$ERRATA_MUTATION_DIFF"
fi
SHIM
    printf 'exec %s "$@"\n' "'$(printf '%s' "$real_git" | sed "s/'/'\\\\''/g")'" >>"$work/shim/git"
    chmod +x "$work/shim/git"
fi
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    mkdir "$work/tree"
    # A tracked file deleted from the working tree is still listed; tar would stop on it.
    git ls-files -z --cached --others --exclude-standard \
        | xargs -0 sh -c 'for f; do if [ -e "$f" ]; then printf "%s\0" "$f"; fi; done' _ \
        | tar --null -T - -cf - | tar -xf - -C "$work/tree"
    [ -f "$work/tree/go.mod" ] || refuse "the copy of the tracked tree has no go.mod"
    cd "$work/tree"
    in_copy=yes
    echo "==> mutation: running from a copy of the tracked tree, $(du -sk . | cut -f1) KiB"
else
    echo "==> mutation: not a git checkout, so gremlins runs in the project directory"
fi

# Case expressions. Go's coverage profile has a block for a case clause's body and none for its
# expressions, so gremlins read every mutant in a case expression as not covered and never ran
# it, however the tests ran the arm; seven packages held a lowered mutant coverage floor for it,
# and code chose if over switch to be measured (#209). So the `go` gremlins finds first on PATH
# is a shim, scripts/goshim.sh: on a `go test` with -coverprofile, gremlins' coverage pass, it
# runs go and then scripts/casecover on the profile, which adds a covered block for the
# expressions of each case clause, and the statement of each select arm, whose body the tests
# ran. Gremlins then runs those mutants and
# judges them killed or lived like any other; a clause whose body no test ran stays not covered.
# The profile has no block for a package level const or var either, so a mutant in one read as
# not covered however a test pinned it, and a diff run of such a line alone failed with no test
# reaching it (landing F, wire.go's ExtractTimeout). casecover also covers the values of each
# package level const and var of a package whose tests ran any block of it: its initializers ran
# and its constants are compiled into the binary the tests ran. A func literal in such a value
# keeps the blocks go test gives its body.
# Every other call goes to go unchanged, a mutant's go test among them. The helper is in
# scripts/, not ci/, because the public tree has no ci/ and make mutation runs there too. The
# script's own go test runs (measure_pass, measure_mutant) call go itself, not the shim. The
# paths the shim takes are written into the `go` that calls it, not passed in the environment,
# for the reason the git shim gives below.
[ -f scripts/casecover/main.go ] || refuse "scripts/casecover is missing; it covers case expressions for gremlins"
[ -f scripts/goshim.sh ] || refuse "scripts/goshim.sh is missing; it runs scripts/casecover for gremlins"
[ -f scripts/testreach/main.go ] || refuse "scripts/testreach is missing; it narrows each mutant's tests to those that reach its line"
mkdir "$work/bin"
go build -o "$work/bin/casecover" ./scripts/casecover || refuse "could not build scripts/casecover"
go build -o "$work/bin/testreach" ./scripts/testreach || refuse "could not build scripts/testreach"
# quote <text>: the text as one single quoted word for sh.
quote() {
    printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}
# write_goshim <directory>: the `go` gremlins finds first, in that directory, with the tree it
# runs in, the working directory, as casecover's module root. A package run at once beside
# others runs in a copy of the tree of its own (run_slot) and writes one of its own, so
# casecover reads the files gremlins tests. goshim_dir names the one run_gremlins puts on PATH.
write_goshim() {
    mkdir -p "$1"
    {
        echo '#!/bin/sh'
        echo "exec /bin/sh $(quote "$(pwd)/scripts/goshim.sh") $(quote "$(command -v go)") $(quote "$work/bin/casecover") $(quote "$work/bin/testreach") $(quote "$(pwd)") \"\$@\""
    } >"$1/go"
    chmod +x "$1/go"
    goshim_dir=$1
}
write_goshim "$work/goshim"
# The module's path, which run_gremlins puts before a package directory for the go shim.
module_path=$(go list -m) || refuse "go list -m could not name the module"
# Gremlins' own working copies go under the same directory, and leave with it.
TMPDIR=$work
export TMPDIR
# So does a build cache of its own. Each mutant is a build no later run repeats, and Go keeps
# an entry 5 days after its last use, so in the caller's cache a full pass left gigabytes
# behind: on 2026-10-22 the build node's suite cache held 123.6 GB written since 2026-10-18,
# and CI's restored cache held 196,255 files, against 1,375 for a warm build and test of
# toml. A toml pass grew a cache by 1 MiB a mutant.
# MUTATION_GOCACHE names another cache for this, for ci/tests/mutation.sh alone: each of its runs
# of the real gremlins built the standard library afresh in a cache of its own, so they share one
# in the test's own directory, which goes with it.
GOCACHE=${MUTATION_GOCACHE:-$work/go-build}
export GOCACHE
# -trimpath keeps the directory a package is built in out of Go's cache key, so each worker's
# copy of the tree (gremlins gives each worker a directory of its own) finds the packages its
# mutant leaves alone built, as the timed mutant below assumes. Without it a worker's first
# builds compiled every package of the test binary again: internal/engine's links 73 of the
# module, and a second directory built them in 31.2 s on a workstation, 2.9 s with -trimpath.
# On the weekly pass of 2026-12-08, two workers on 2 CPUs, the first 4 to 6 mutants of engine
# and of internal/live timed out on their build alone, over the cap (#347).
GOFLAGS="${GOFLAGS:+$GOFLAGS }-vet=off -count=1 -trimpath"
export GOFLAGS

# Floors per package, judged here from the counts gremlins prints, not by gremlins. Each pass
# reads a copy of .gremlins.yaml with both thresholds at 0 and the package's timeout
# coefficient written in, given as --config, so .gremlins.yaml's own thresholds apply only to
# gremlins run by hand. Not --threshold-efficacy and --threshold-mcover: gremlins v0.6.0
# defines them as float flags, viper hands a float flag back as a string, and gremlins then
# reads the threshold as 0, which turns it off (measured 2026-10-18). Gremlins' own figures
# count a timed out mutant in neither, so one false timeout took check from 72.73% to 71.88%,
# under its floor; here a timed out mutant counts as covered and killed:
#   mutant coverage  (killed + lived + timed out) / (those + not covered)
#   efficacy         (killed + timed out) / (killed + lived + timed out)
# The timeout cap below keeps a limit that is too short from passing on timeouts, judged on a
# second pass when the first is over it (unleash). A figure at or below its floor fails. A floor
# may only rise: ci/test-ci.sh refuses one lower than at the release tag before HEAD, from the
# first release tag that holds the table, unless the line above the row records the owner's
# approval. Before that tag the comparison is skipped; in CI a clone with no release tag fails
# it, and outside CI it is skipped. scripts/mutation-floors.txt's header gives the line's form.
#
# On a diff run (--diff) the same floors judge only the mutants on the changed lines, so the
# figures are those of the new code alone, over a denominator that may be a handful: one lived
# mutant of six is 83.33% efficacy, under 85, and fails the run until a test kills it. That is
# the intent: new code meets the bar the package meets. The other side of a small denominator:
# a mutant after a statement's first func literal always reads as not covered, so a change made
# only of such lines can fall under its package's mutant coverage floor with every line tested.
# (A mutant in a package level const or var read so too until casecover covered their values.)
# So a diff
# run judges mutant coverage only from MCOVER_MIN_DIFF mutants on its changed lines, and
# efficacy always (owner decision 2026-10-24); a whole run judges both at any count. Efficacy
# needs a mutant some test reaches, so a diff run whose changed lines hold mutants and no test
# reaches any of them, new code with no test, fails, naming those lines: gremlins prints each
# mutant not covered on a diff run (-S ltc).
MCOVER_MIN_DIFF=10

# A pass in which no mutant built judges nothing: no test ran against any of them. Until scrmut a
# mutant that did not compile counted as killed, so such a pass read 100% and went green; commit
# 054d7a41 made it fail instead (crapclos review, finding 3). Now such mutants are not viable and
# the figures leave them out, so the failure stays only where it still tells something: at
# UNBUILT_MIN mutants or more, a pass with none built points to a broken build environment
# (GOFLAGS, a missing tool, the go shim), and the package fails. Below it, a package whose few
# mutants all fail to build is code gremlins cannot mutate into Go that compiles (the one mutant
# of internal/provider, a string + turned -), and it passes with a verdict that says so. The
# threshold is MCOVER_MIN_DIFF's ten, the count below which a diff run already holds mutants too
# few to judge coverage by.
#
# The two kinds of run differ. On a whole pass, a broken build breaks every package, and all but
# three hold ten mutants or more (internal/provider 1, extract/literal 7, extract/filestat 8),
# so the run fails. On a push's diff run, fewer than ten mutants on the changed lines is
# ordinary, so the guard does not see a broken build there: a package passes with "none of its
# 4 mutants builds" even when no mutant could have built. Two other checks catch that break:
# ci/tests/mutation.sh's real gremlins checks, run by ci-test on any change to the mutation
# machinery or the Makefile, where GREMLINS_VERSION lives; and the weekly whole passes. The
# threshold also ends a false failure: under 054d7a41, a push whose changed lines held only
# mutants that do not compile, such as string concatenations, failed with every test sound.
UNBUILT_MIN=$MCOVER_MIN_DIFF

# The floors themselves sit in one table, scripts/mutation-floors.txt: one row a package, its
# efficacy floor, its mutant coverage floor and its least timeout coefficient, each with its
# reason. floors_for reads a package's row; a package with no row is refused before any pass
# runs.
FLOORS_FILE=scripts/mutation-floors.txt
[ -f "$FLOORS_FILE" ] || refuse "$FLOORS_FILE is missing; it holds every package's floors"
floors_table=$(sed -e 's/#.*//' -e '/^[[:space:]]*$/d' "$FLOORS_FILE")

# The form of a row: the package directory and three whole numbers, its efficacy floor, its
# mutant coverage floor and its least coefficient. After them a row may hold, once each and in
# any order, `from <package>`, the package it came from, which only the ratchet in
# ci/tests/mutation.sh reads (#215), and three fields that come together or not at all (#247):
# `mutant <seconds>`, the time a mutant of the package took at one worker, `measuring
# <seconds>`, the time its measuring took (measure_pass and measure_mutant), both of which the
# schedule of packages at once reads (alone_look, #236), and `measured <pipeline id or
# YYYY-MM-DD>`, where they were taken. With those three a row may hold `pass <seconds>`, the
# package's coverage pass in the same run, which narrowing's rule reads beside `mutant`
# (narrow_or_not, #264). Every row is checked here, before any pass and whatever the scope, so
# a malformed row anywhere in the table refuses every run, the tests' among them.
FLOORS_FORM="a row is a package and three whole numbers, then, once each and in any order, 'from <package>' and the three fields 'mutant <seconds>', 'measuring <seconds>' and 'measured <pipeline id or YYYY-MM-DD>', which come together or not at all, and with those three 'pass <seconds>'"
bad_rows=$(printf '%s\n' "$floors_table" | awk '{
    ok = (NF >= 4 && (NF - 4) % 2 == 0 && $1 ~ /^(internal|scripts)\/[^ ]*[^\/]$/ && $2 ~ /^[0-9]+$/ && $3 ~ /^[0-9]+$/ && $4 ~ /^[0-9]+$/)
    split("", had); timed = 0; pass = 0
    for (i = 5; i < NF; i += 2) {
        if ($i in had) ok = 0
        had[$i] = 1
        if ($i == "from") { if ($(i + 1) !~ /^(internal|scripts)\/[^ ]*[^\/]$/) ok = 0 }
        else if ($i == "pass") { if ($(i + 1) !~ /^[0-9]+(\.[0-9]+)?$/) ok = 0; pass = 1 }
        else if ($i == "mutant" || $i == "measuring") { if ($(i + 1) !~ /^[0-9]+(\.[0-9]+)?$/) ok = 0; timed++ }
        else if ($i == "measured") { if ($(i + 1) !~ /^([0-9]+|[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9])$/) ok = 0; timed++ }
        else ok = 0
    }
    if (timed != 0 && timed != 3) ok = 0
    if (pass && timed != 3) ok = 0
    if (!ok) print $1
}')
# shellcheck disable=SC2086
[ -z "$bad_rows" ] || refuse "$FLOORS_FILE has a row of the wrong form for$(printf ' %s' $bad_rows): $FLOORS_FORM"

# floors_for <package>: efficacy, mcover, base_coef, row_mutant, row_measuring and row_pass from
# the package's row, whose form is checked above; false when the table has no row for it, or
# more than one. The times are empty when the row has none. A shard, <package>@<k>/<n>, reads
# its package's row.
floors_for() {
    row=$(printf '%s\n' "$floors_table" | awk -v p="${1%@*}" '$1 == p {
        n++; r = $2 " " $3 " " $4; m = "-"; g = "-"; q = "-"
        for (i = 5; i < NF; i += 2) {
            if ($i == "mutant") m = $(i + 1)
            else if ($i == "measuring") g = $(i + 1)
            else if ($i == "pass") q = $(i + 1)
        }
    } END { if (n != 1) exit 1; print r, m, g, q }') || return 1
    set -- $row
    efficacy=$1 mcover=$2 base_coef=$3 row_mutant=$4 row_measuring=$5 row_pass=$6
    [ "$row_mutant" != - ] || row_mutant=""
    [ "$row_measuring" != - ] || row_measuring=""
    [ "$row_pass" != - ] || row_pass=""
}

# A package fails when more than TIMEOUT_CAP percent of its mutants that ran timed out, and
# more than TIMEOUT_MIN of them. A timed out mutant counts as killed, so without a cap a run
# whose limit is too short would pass on mutants no test failed. The minimum count is for small
# runs, a diff run above all: 1 timeout of 12 is 8%, and a mutant that hangs (a loop condition
# turned so it never ends) times out at any limit, so the percentage alone would fail a run on
# one or two genuine hangs. Three timeouts in any run is over the cap when they are over 5%.
TIMEOUT_CAP=5
TIMEOUT_MIN=2

# A run under ci/run-on-node.sh on a node GitLab CI jobs share gives way to them, and its yielder
# keeps the seconds yielded so far in the pod's /tmp/yielded (yield_to_ci_jobs, ci/ci-jobs.sh),
# updated at each of its looks, 10 s apart. A mutant starved by a yield times out, and a timed out
# mutant counts as killed, so up to TIMEOUT_MIN of them would hide survivors in a run that passed.
# A package whose passes ran while the run yielded and that has a timed out mutant is therefore
# INCONCLUSIVE, named with the rerun that settles it (judge_pass). MUTATION_YIELDED names the
# file, for the tests; with none, as in CI's own jobs and in a run that never yielded, nothing
# yielded. The default is ci/ci-jobs.sh's CI_YIELDED_FILE, and ci/tests/mutation.sh holds it so.
YIELDED_FILE=${MUTATION_YIELDED:-/tmp/yielded}
# yielded_s: the seconds the run has yielded so far, 0 when it never did.
yielded_s() {
    _y=$(cat "$YIELDED_FILE" 2>/dev/null) || _y=0
    case $_y in ""|*[!0-9]*) _y=0 ;; esac
    echo "$_y"
}

# over_cap: the pass's timeouts are over both TIMEOUT_CAP and TIMEOUT_MIN.
over_cap() {
    [ "$timedout" -gt "$TIMEOUT_MIN" ] && [ $((timedout * 100)) -gt $((ran * TIMEOUT_CAP)) ]
}

# The limit per mutant. Gremlins gives each mutant its timeout coefficient times the duration
# of its coverage pass, the first thing it runs, so a short pass gives a short limit: on
# 2026-10-24 a warm build cache made internal/semver's pass 0.24 s, coefficient 5 gave 1.2 s,
# and 297 of its 314 mutants timed out, though they take 1.2 to 2.7 s. So every package gets at
# least LIMIT_FLOOR seconds a mutant. Gremlins takes no limit in seconds, only a coefficient, so
# the script measures the pass first, the same `go test -tags <tags> -cover -coverprofile
# ./<package>/...` with the same GOFLAGS and GOCACHE, and gives gremlins the coefficient that
# makes LIMIT_AIM seconds of it (measure_pass, coefficient_for). The measured run comes after
# a run with the same flags that runs no test (-run '^$'), so it and gremlins' own pass after
# it both find every test binary built. The flags must match: -cover builds other binaries,
# and a warm-up without it left the measured run compiling them, twice gremlins' pass
# (internal/rule 1.64 s against 0.86 s, semver 0.54 against 0.23, on 2026-10-24), so the
# limit came out at 8.6 s. LIMIT_AIM is half again the floor because
# gremlins' pass is a second measurement of the same thing and comes out shorter as often as
# longer; on top of that, a pass that ends with a timeout under LIMIT_FLOOR, from gremlins'
# own figure, runs once more with the coefficient taken from that figure (unleash).
LIMIT_FLOOR=10
LIMIT_AIM=15
#
# The coverage pass times the tests alone, on a warm build. A mutant also rebuilds its package,
# links the test binary, and builds beside the other workers; and when the mutation changes the
# package's export data (an inlinable function), it rebuilds every package of the test binary
# that imports it too. For internal/extract/core that is 19
# more packages, every reader and the facade, since core's tests read files through
# extract.Build. On a CI node with an i7-6500U,
# the job held to 2 CPUs, on 2026-10-28, core's pass measured 3.156 s, so the limit was 15.8 s,
# and 103 of its 123 mutants timed out at it, the job at its CPU limit and throttled in 80 to
# 100% of its periods; on the build node the same mutants took 4.3 s each and all but one were
# killed (#193). So the script also times a mutant (measure_mutant), and the limit is at least
# MUTANT_FLOOR times that, aiming at half again as much, as LIMIT_AIM is to LIMIT_FLOOR.
MUTANT_FLOOR=2
# With a deadline, a package starts only when MEASURE_LEAST seconds are left: timing its pass
# and a mutant took 17 s for internal/extract/core on the build node held to one CPU, and the
# measuring stops at the deadline in any case (bounded).
# MUTATION_MEASURE_LEAST sets it otherwise; ci/test-ci.sh lowers it for its deadline tests.
MEASURE_LEAST=${MUTATION_MEASURE_LEAST:-60}
case "$MEASURE_LEAST" in ''|*[!0-9]*) refuse "MUTATION_MEASURE_LEAST is '$MEASURE_LEAST', not a number of seconds" ;; esac

# measure_pass <package>: pass_s, the seconds of the package's coverage pass as gremlins runs
# it, the shorter of two runs after one that builds it; empty when the tests fail, which
# gremlins then reports itself. The shorter, because gremlins' pass came out shorter than one
# measured run: internal/semver's 0.23 s against 0.88 s on 2026-10-24, which put its limit at
# 4.2 s and cost a second pass of 3.3 minutes.
measure_pass() {
    tags=$(sed -n 's/^  tags: *\([^ #]*\).*/\1/p' .gremlins.yaml)
    bounded go test ${tags:+-tags "$tags"} -cover -coverprofile "$pw/measure.cov" -run '^$' "./$1/..." >/dev/null 2>&1 || true
    pass_s=""
    for _ in 1 2; do
        start=$(date +%s%N)
        bounded go test ${tags:+-tags "$tags"} -cover -coverprofile "$pw/measure.cov" "./$1/..." >/dev/null 2>&1 || { pass_s=""; return 0; }
        pass_s=$(awk -v a="$start" -v b="$(date +%s%N)" -v p="$pass_s" 'BEGIN { s = (b - a) / 1e9; if (p != "" && p + 0 < s) s = p; printf "%.3f", s }')
    done
}

# workers: how many mutants a package's gremlins runs at once: pkg_workers, set below from
# .gremlins.yaml and the packages that run at once.
workers() {
    echo "$pkg_workers"
}

# measure_mutant <package>: mutant_s, the seconds a mutant takes as gremlins runs one, its
# build and its tests, with as many at once as gremlins has workers; empty when it cannot be
# measured. Gremlins runs a mutant as `go test -tags <tags> -timeout <t> -failfast <package>`
# with GOFLAGS as here. The stand-in for a mutant is an exported function appended to one of
# the package's Go files: it changes the package's export data, so every package that imports
# it rebuilds, the most a mutant costs to build (a comment would rebuild the package alone). The
# tests then all run, as for a mutant that lives. A run with the same flags that runs no test
# comes first, so the timed runs find the packages that did not change built, as a worker
# does after its first mutant. Only in the copy of the tree: it edits the file, then puts it
# back.
measure_mutant() {
    mutant_s="" mutant1_s="" rule1_s=""
    [ -n "${in_copy:-}" ] || return 0
    tags=$(sed -n 's/^  tags: *\([^ #]*\).*/\1/p' .gremlins.yaml)
    # The first Go file the build takes, as go list names it with gremlins' tags: a file a build
    # constraint leaves out, or one whose name starts with _ or ., would change nothing that is
    # built, and the probe would time the tests alone.
    src=$(go list ${tags:+-tags "$tags"} -f '{{if .GoFiles}}{{index .GoFiles 0}}{{end}}' "./$1" 2>/dev/null) || return 0
    [ -n "$src" ] || return 0
    src=$1/$src
    bounded go test ${tags:+-tags "$tags"} -run '^$' "./$1" >/dev/null 2>&1 || return 0
    cp "$src" "$pw/probe.keep"
    w=$(workers)
    probe_at "$1" "$w" Probe "$pw/probe.failed"
    mutant_s=$took
    weekly=""
    [ -n "$diff_base" ] || [ -n "$deadline" ] || weekly=yes
    # Narrowing's rule compares the pass with a mutant at one worker, as a floors row holds it
    # (narrow_or_not). Where the row has no such pair and this run takes no such time (a weekly
    # run does, below), one more mutant is timed, at one worker, for the rule alone (#264, delta
    # review 2, E2). It has a failure marker of its own: a rule probe that fails leaves the rule
    # without a figure, and so the package whole, and never the measured mutant, which sets the
    # limit per mutant (delta review 3, G2).
    rm -f "$pw/rule.failed"
    if [ -z "$weekly" ] && [ ! -e "$pw/probe.failed" ] && [ -n "$narrow" ] && { [ -z "$row_pass" ] || [ -z "$row_mutant" ]; }; then
        if [ "$w" -eq 1 ]; then
            rule1_s=$mutant_s
        else
            probe_at "$1" 1 ProbeRule "$pw/rule.failed"
            rule1_s=$took
            if [ -e "$pw/rule.failed" ]; then
                rm -f "$pw/rule.failed"
                rule1_s=""
            fi
        fi
    fi
    # The measuring a push's pass makes ends here, the rule probe's included, so this is where
    # its time is taken.
    measuring_s=$(awk -v a="$measure_start" -v b="$(date +%s%N)" 'BEGIN { s = (b - a) / 1e9; r = int(s); if (r < s) r++; printf "%d", r }')
    # A run of whole packages with no deadline, the weekly pass's, also times a mutant at one
    # worker, the time a floors row holds (#247), and the rule reads it too. Another function, so
    # the package is built again.
    if [ ! -e "$pw/probe.failed" ] && [ -n "$weekly" ]; then
        if [ "$w" -eq 1 ]; then mutant1_s=$mutant_s; else probe_at "$1" 1 ProbeAlone "$pw/probe.failed"; mutant1_s=$took; fi
        rule1_s=$mutant1_s
    fi
    cp "$pw/probe.keep" "$src"
    if [ -e "$pw/probe.failed" ]; then
        rm -f "$pw/probe.failed"
        mutant_s="" mutant1_s="" rule1_s=""
        echo "==> mutation: $1: could not time a mutant: its tests failed with a function added to $src"
    fi
}
# probe_at <package> <n> <name> <marker>: took, the seconds n runs at once of the package's
# tests take, with a function ErrataMutation<name> added to src; the marker file when one failed.
probe_at() {
    printf '\nfunc ErrataMutation%s() {}\n' "$3" >>"$src"
    start=$(date +%s%N)
    i=0 probes=""
    while [ "$i" -lt "$2" ]; do
        { bounded go test ${tags:+-tags "$tags"} -failfast "./$1" >/dev/null 2>&1 || : >"$4"; } &
        probes="$probes $!"
        i=$((i + 1))
    done
    # Each probe by its own id: a bare wait would also wait for the memory sampler, which
    # never ends.
    for id in $probes; do wait "$id" || true; done
    end=$(date +%s%N)
    took=$(awk -v a="$start" -v b="$end" 'BEGIN { printf "%.3f", (b - a) / 1e9 }')
}
# floors_row <package> <mutant seconds> <measuring seconds> [<pass seconds>]: the package's
# floors row, aligned as scripts/mutation-floors.txt aligns it, with its mutant, pass and
# measuring times set to those, measured in this pipeline, or on today's date outside CI (#247,
# #264). The pass goes in when it was timed.
floors_row() {
    printf '%s\n' "$floors_table" | awk -v p="$1" -v m="$2" -v g="$3" -v q="${4:-}" -v id="${CI_PIPELINE_ID:-$(date -u +%Y-%m-%d)}" '$1 == p {
        r = sprintf("%-34s %-9s %-7s %-6s ", $1, $2, $3, $4)
        for (i = 5; i < NF; i += 2) if ($i != "mutant" && $i != "measuring" && $i != "measured" && $i != "pass") r = r $i " " $(i + 1) " "
        printf "%smutant %.1f %smeasuring %d measured %s\n", r, m, (q == "" ? "" : sprintf("pass %.1f ", q)), g, id
    }'
}

# limit_floor: the least limit per mutant, in seconds: LIMIT_FLOOR, or MUTANT_FLOOR times the
# measured mutant when that is more.
limit_floor() {
    awk -v f="$LIMIT_FLOOR" -v k="$MUTANT_FLOOR" -v m="${mutant_s:-0}" 'BEGIN { l = k * m; if (l < f) l = f; s = sprintf("%.1f", l); sub(/\.0$/, "", s); print s }'
}

# coefficient_for <package> <pass seconds>: the larger of the least coefficient in the package's
# floors row (base_coef, from floors_for) and the one that makes a pass that long half again the
# least limit (LIMIT_AIM, unless the measured mutant asks for more). A pass under 10 ms counts
# as 10 ms.
coefficient_for() {
    base=$base_coef
    if [ -z "$2" ]; then
        echo "$base"
        return
    fi
    awk -v b="$base" -v aim="$(awk -v l="$(limit_floor)" -v a="$LIMIT_AIM" -v f="$LIMIT_FLOOR" 'BEGIN { print l * a / f }')" -v s="$2" 'BEGIN {
        if (s < 0.01) s = 0.01
        c = int(aim / s); if (c < aim / s) c++
        print (c > b ? c : b)
    }'
}

# gremlins_pass_s: the seconds of the coverage pass gremlins timed, from its "done in" line, a
# Go duration such as 812.3ms, 4.3s or 1m2.5s; empty when it printed none.
gremlins_pass_s() {
    sed -n 's/.*Gathering coverage\.\.\. *done in \([0-9.hmsµun]*\).*/\1/p; s/^done in \([0-9.hmsµun]*\)$/\1/p' "$pw/out" | head -n 1 | awk '
        NF {
            d = $0; t = 0
            while (match(d, /^[0-9.]+(h|ms|µs|us|ns|m|s)/)) {
                part = substr(d, 1, RLENGTH); d = substr(d, RLENGTH + 1)
                match(part, /[0-9.]+/); v = substr(part, 1, RLENGTH) + 0; u = substr(part, RLENGTH + 1)
                if (u == "h") t += v * 3600; else if (u == "m") t += v * 60; else if (u == "s") t += v
                else if (u == "ms") t += v / 1000; else t += v / 1000000
            }
            printf "%.3f", t
        }'
}

# seconds <coefficient> <pass seconds>: the limit they give, with one decimal.
seconds() {
    awk -v c="$1" -v s="$2" 'BEGIN { printf "%.1f", c * s }'
}

# count <label>: the number gremlins printed after "<label>: ", or 0.
count() {
    n=$(sed -n "s/.*$1: \([0-9]*\).*/\1/p" "$pw/out" | head -n 1)
    echo "${n:-0}"
}

# config_for <package> <coefficient>: .gremlins.yaml with both thresholds at 0 and that
# coefficient, as a file, or half again that coefficient with an index of the package's tests
# (narrowing, below), the two written to the index's limits for testreach. Its exclude-files gain, first, the pattern `/`: gremlins matches a
# path relative to the package, so a path with a slash is a file below the package's own
# directory, in a package nested under it or in testdata. Then each pattern .gremlins.yaml
# anchors under the package, ^<package>/<rest>, as ^<rest>, so it excludes in this pass what
# it excludes in a run from the module root.
config_for() {
    coef=$2 gcoef=$2
    if [ -n "$reach_ok" ]; then
        gcoef=$(narrow_coefficient "$2")
        echo "$2 $gcoef" >"$pw/reach/limits"
    fi
    sed -e "s/^    efficacy: [0-9]*/    efficacy: 0/" \
        -e "s/^    mutant-coverage: [0-9]*/    mutant-coverage: 0/" \
        -e "s/^  timeout-coefficient: [0-9]*/  timeout-coefficient: $gcoef/" \
        -e "s/^  workers: [0-9]*/  workers: $pkg_workers/" \
        .gremlins.yaml >"$pw/gremlins.base"
    {
        echo "    - /"
        awk -v pre="    - ^$1/" 'index($0, pre) == 1 && length($0) > length(pre) { print "    - ^" substr($0, length(pre) + 1) }' .gremlins.yaml
        # A shard's pass leaves out the other shards' files (Shards, above).
        [ ! -e "$pw/shard.out" ] || sed -e 's/[].[\\*^$+?(){}|]/\\&/g' -e 's/^/    - ^/' -e 's/$/$/' "$pw/shard.out"
    } >"$pw/excludes"
    awk -v extra="$pw/excludes" '
        { print }
        /^  exclude-files:$/ { while ((getline line < extra) > 0) print line; n++ }
        END { if (n != 1) exit 1 }
    ' "$pw/gremlins.base" >"$pw/gremlins.yaml" \
        || refuse "a copy of .gremlins.yaml has no single '  exclude-files:' line to add the package's exclusions to"
    for key in "    efficacy: 0" "    mutant-coverage: 0" "  timeout-coefficient: $gcoef" "  workers: $pkg_workers"; do
        grep -q "^$key\( \|\$\)" "$pw/gremlins.yaml" || refuse "could not write '$key' into a copy of .gremlins.yaml"
    done
}

# excluded_whole <package>: .gremlins.yaml excludes the package's directory, or one above
# it, whole.
excluded_whole() {
    d=$1
    while :; do
        grep -qxF "    - ^$d/" .gremlins.yaml && return 0
        case "$d" in
            */*) d=${d%/*} ;;
            *) return 1 ;;
        esac
    done
}

# percent <part> <whole>: part over whole as a percentage with two decimals.
percent() {
    awk -v p="$1" -v w="$2" 'BEGIN { printf "%.2f%%", 100 * p / w }'
}

# Memory (#152). The pod's cgroup, MUTATION_CGROUP (default /sys/fs/cgroup, the job's own
# under cgroup v2), is read each second while a package runs: memory.current, which counts the
# page cache, and anon from memory.stat, the working set that reclaim cannot give back. Each
# package's line gives the highest of each. anon is the package's own, since the processes of
# the package before it have exited. memory.current is the pod's: the kernel keeps the page
# cache earlier packages read until it reclaims it, so after a few packages it reads near the
# limit whatever the package needs, and the line says so. memory.peak is the cgroup's highest
# since the pod started, so the line quotes it as the pod's so far. A whole pass of core
# or ini reached memory.peak at the 4 GiB limit on 2026-10-25 and passed: the page cache may
# make up much of that, and the anon beside it says how much. When packages run at once the
# cgroup holds them all, and the one line covers them together.
#
# The guard (#152): with --memory-request, memory_guard fails a package whose anon passes half
# the request. Why, the figures and the job's part: ci/README.md, The weekly pass.
CGROUP=${MUTATION_CGROUP:-/sys/fs/cgroup}
sampler=""
bound=""
[ -z "$mem_request" ] || bound=$((request_bytes / 2))

# mib <bytes>: in MiB, whole.
mib() {
    awk -v b="$1" 'BEGIN { printf "%d", b / 1048576 }'
}

# memory_readable: the cgroup has the two files the samples read.
memory_readable() {
    [ -r "$CGROUP/memory.current" ] && [ -r "$CGROUP/memory.stat" ]
}

# memory_note: once, before the first package, the line that says memory is not measured.
memory_note() {
    guard=""
    [ -z "$bound" ] || guard="; the guard of $(mib "$bound") MiB, half the pod's memory request of $mem_request, checks nothing"
    if ! memory_readable; then
        echo "==> mutation: memory not measured: $CGROUP has no readable memory.current and memory.stat$guard"
    elif [ -n "$bound" ]; then
        echo "==> mutation: memory guard: a package whose anon passes $(mib "$bound") MiB, half the pod's memory request of $mem_request, fails"
    fi
}

# memory_sample <file>: the file holds the highest memory.current and anon seen, in bytes. Packages
# run at once sample into one file, so each write goes through a temporary file of its own beside
# it: with one shared `.new`, one sampler's mv could take the other's half-written file, or find
# it gone.
memory_sample() {
    memory_readable || return 0
    c=$(cat "$CGROUP/memory.current" 2>/dev/null) || return 0
    a=$(sed -n 's/^anon //p' "$CGROUP/memory.stat" 2>/dev/null) || return 0
    old="0 0"
    [ ! -s "$1" ] || old=$(cat "$1")
    _new=$(mktemp "$1.XXXXXX") || return 0
    if echo "$old ${c:-0} ${a:-0}" | awk '{ print ($3 > $1 ? $3 : $1), ($4 > $2 ? $4 : $2) }' >"$_new"; then
        mv "$_new" "$1"
    else
        rm -f "$_new"
    fi
}

# memory_start <file>: sample now and then each second, in the background, into the file.
memory_start() {
    rm -f "$1"
    memory_readable || return 0
    memory_sample "$1"
    (while :; do sleep 1; memory_sample "$1"; done) &
    sampler=$!
}

# memory_stop <file>: stop the samples, and take a last one.
memory_stop() {
    [ -n "$sampler" ] || return 0
    kill "$sampler" 2>/dev/null || true
    wait "$sampler" 2>/dev/null || true
    sampler=""
    memory_sample "$1"
}

# memory_line <what> <file>: the line for one package, or for the packages that ran at once.
memory_line() {
    [ -s "$2" ] || return 0
    set -- "$1" $(cat "$2")
    limit=$(cat "$CGROUP/memory.max" 2>/dev/null || true)
    case "$limit" in
        ''|*[!0-9]*) limit="no limit" ;;
        *) limit="a $(mib "$limit") MiB limit" ;;
    esac
    peak=$(cat "$CGROUP/memory.peak" 2>/dev/null || true)
    case "$peak" in
        ''|*[!0-9]*) peak="" ;;
        *) peak="; the pod's memory.peak so far $(mib "$peak") MiB" ;;
    esac
    echo "==> memory $1: anon at most $(mib "$3") MiB; the pod's memory.current at most $(mib "$2") MiB while it ran, the page cache earlier packages left included; sampled each second, of $limit$peak"
}

# memory_guard <package> <file>: with a request, fail a package whose highest anon passes the
# bound, with a line that says so and a FAILED summary line beside its verdict. A package with
# no samples passes: memory_note has said why.
memory_guard() {
    [ -n "$bound" ] && [ -s "$2" ] || return 0
    anon=$(awk '{ print $2 }' "$2")
    # [ -gt ] on a value that is not a number exits 2, and `|| return 0` would pass the package,
    # so such a reading fails it first.
    case "$anon" in ''|*[!0-9]*)
        echo "==> memory $1: FAILED: its anon reading '$anon' is not a whole number of bytes, so the guard cannot clear it against half the pod's memory request of $mem_request. Look at memory_sample in scripts/mutation.sh and the cgroup's memory.stat"
        echo "$1: FAILED for memory, its anon reading '$anon' is not a whole number of bytes." >>"$pw/summary"
        return 1 ;;
    esac
    [ "$anon" -gt "$bound" ] || return 0
    echo "==> memory $1: FAILED: anon at most $(mib "$anon") MiB passes $(mib "$bound") MiB, half the pod's memory request of $mem_request. Its working set has grown toward an OOM kill: find what grew from its memory lines in earlier weekly passes, and shrink it or take a larger request to the owner (ci/README.md, The weekly pass)"
    echo "$1: FAILED for memory, anon at most $(mib "$anon") MiB passes $(mib "$bound") MiB, half the pod's memory request of $mem_request." >>"$pw/summary"
    return 1
}

# memory_summary: the memory lines again, after the verdicts, one a package in the order of
# the scope, so the weekly pass's figures sit together at the end of its log.
memory_summary() {
    memory_readable || return 0
    echo "==> mutation: memory of each pass (anon, the working set, is the package's own; memory.current is the pod's and counts the page cache earlier packages left):"
    for i in $all_run; do
        [ ! -e "$work/p/$i/memory.line" ] || cat "$work/p/$i/memory.line"
    done
    [ ! -e "$work/memory.line" ] || cat "$work/memory.line"
}

# rows_summary: the floors rows the pass timed, after the memory lines, in the order of the scope.
rows_summary() {
    set -- "$work"/p/*/row.line
    [ -e "$1" ] || return 0
    echo "==> mutation: each package's floors row with the times this pass took, a mutant at one worker and the measuring; a row copied into scripts/mutation-floors.txt refreshes its times:"
    for i in $all_run; do
        [ ! -e "$work/p/$i/row.line" ] || cat "$work/p/$i/row.line"
    done
}

# left_s: the seconds left before the deadline, 0 when it has passed.
left_s() {
    l=$((deadline - $(date +%s)))
    [ "$l" -gt 0 ] || l=0
    echo "$l"
}

# fits <seconds>: that long, from now, ends before the deadline; always, with no deadline.
fits() {
    [ -z "$deadline" ] || awk -v s="$1" -v l="$(left_s)" 'BEGIN { exit !(s <= l) }'
}

# bounded <command...>: the command, stopped at the deadline when there is one (exit 124, as
# `timeout` gives, or 137 when it had to kill). timeout signals its whole process group, so the
# go test runs under gremlins stop too. Every command that runs tests, the measuring included,
# runs this way, so no package runs past the deadline.
bounded() {
    if [ -n "$deadline" ]; then
        # timeout takes 0 as no limit at all. It runs in the background, so its pid, which is its
        # process group, can be recorded for stop_below while it runs; the wait gives its status.
        # The process records its own pid and then becomes timeout, so the record exists before
        # timeout leaves this script's process group: a TERM to the group either reaches it there
        # or finds it recorded. When this shell wrote the record after the fork, a TERM in between
        # ended the shell first and left the pass running unseen (#248).
        sh -c ': >"$1/$$" && shift && exec "$@"' sh "$work/groups" timeout -k 10 "$(left_s | sed 's/^0$/1/')" "$@" &
        tg=$!
        trc=0
        wait "$tg" || trc=$?
        rm -f "$work/groups/$tg"
        return "$trc"
    else
        "$@"
    fi
}

# Narrowing (#264). A mutant used to run its package's whole tests: in pipeline 3036899801 a
# mutant of internal/extract/core took 11.5 s against a coverage pass of 6.9 s. So before
# gremlins' pass, scripts/testreach builds an index of the lines each test of the package runs
# (`testreach index`: the package's test binary built with -cover and run once per test, Example
# and Fuzz target, each alone with a profile of its own, which casecover then reads as it reads
# gremlins'). During the pass the go shim hands each mutant's go test to `testreach run`. That
# builds the mutant's test binary once and runs only the tests the index says reach the
# mutant's line, once those have passed together on the original code. When one of them fails
# the mutant is killed: the same test fails in the whole package's run, whose verdict that is.
# When they pass, or end any other way, it runs the whole package's tests, and their status is
# the mutant's. So a mutant lives only when the whole package's tests pass; the index decides
# only how much is run first. A test the index misses (one that reaches the line in a
# subprocess, say) costs a narrowed run before the whole one, not a verdict. ci/README.md,
# Narrowing, lists what the index cannot see.
#
# The limit. Gremlins gets a coefficient half again the planned one (narrow_coefficient).
# testreach builds the mutant's test binary once, bounded at the planned limit, and runs the
# whole tests bounded at the planned limit less the build's time, so build and tests are charged
# against the planned limit term for term as one cold go test is; a build or a whole run past
# its bound is timed out, and that is final. The narrowed run and its check get half a limit, and
# a narrowed run past it goes to the whole run (review of #264, delta review 2, E1). A test
# binary's output is drained for go test's own wait, and output held past it fails the test, as
# under go test. A run past its bound is stopped and testreach waits for gremlins' limit, so
# gremlins reads the timeout; a mutant that times out holds its worker for one and a half
# limits. The log lines and the timeout cap speak of the planned limit. When testreach cannot
# read the limits it hands the mutant to go under gremlins' limit, and the package fails
# (reach_line).
#
# A package gets no index, and every mutant its whole tests as before, when its pass is under a
# third of a mutant (narrow_or_not), when its tests fail run one alone (a test that needs an
# earlier one would fail every narrowed run it is in), when it has no test files, when --narrow
# off (MUTATION_NARROW=off) is given, or when building the index fails; the log says which.
# testreach logs each mutant, and after each pass a line counts how they ran (reach_line).

# narrow_coefficient <coefficient>: the one gremlins gets when narrowing, half again as much,
# rounded up: the planned limit for the build and the whole run, and half of it for the
# narrowed run and its check.
narrow_coefficient() {
    echo $(($1 + ($1 + 1) / 2))
}

# narrow_or_not <package>: build_reach when the package's tests are a real part of a mutant's
# cost, a line saying why not otherwise. A mutant's cost is mostly its build, which narrowing does
# not shorten, while a survivor runs its tests twice and a mutant that hangs holds its worker
# for half a limit more; so a package is narrowed only when its pass, the whole tests, is at least a
# third of the measured mutant (review of #264, owner question 1; the conservative reading until
# the owner decides).
narrow_or_not() {
    reach_ok="" reach_failed=""
    [ -n "$narrow" ] || return 0
    # The floors row's pair when it has both, timed in one weekly run with one worker; this
    # run's otherwise. A probe under load (61.9 s for core on 2026-11-06, against 9 s) would
    # otherwise decide alone.
    if [ -n "$row_pass" ] && [ -n "$row_mutant" ]; then
        rule_pass=$row_pass rule_mutant=$row_mutant from="its floors row's"
    else
        # The row's mutant was timed with one worker, and so is this run's rule1_s.
        rule_pass=$pass_s rule_mutant=${rule1_s:-} from="this run's"
    fi
    if [ -z "$pass_s" ] || [ -z "$rule_pass" ] || [ -z "$rule_mutant" ]; then
        echo "==> mutation: $1: not narrowed: its pass or a mutant could not be timed; every mutant runs the whole package's tests"
        return 0
    fi
    if [ -n "$redundant" ]; then
        echo "==> mutation: $1: narrowed: --redundant yes reads the index of its tests"
    elif awk -v p="$rule_pass" -v m="$rule_mutant" 'BEGIN { exit !(3 * p < m) }'; then
        echo "==> mutation: $1: not narrowed: by $from times, its tests, a pass of $rule_pass s, are under a third of a mutant's $rule_mutant s, so narrowing them would save little; every mutant runs the whole package's tests"
        return 0
    else
        echo "==> mutation: $1: narrowed: by $from times, its tests, a pass of $rule_pass s, are at least a third of a mutant's $rule_mutant s"
    fi
    build_reach "$1" "$(seconds "$coef" "$pass_s")"
    [ -z "${measuring_s:-}" ] || measuring_s=$(awk -v m="$measuring_s" -v t="$took" 'BEGIN { s = m + t; r = int(s); if (r < s) r++; printf "%d", r }')
}

# build_reach <package> <limit seconds>: reach_ok set when the index of the package's tests is
# built in $pw/reach, each test bounded at the planned limit; a log line either way.
# reach_failed is set when building the index failed: the package's tests did not build or run
# under testreach, so its mutants' builds may fail the same way, and the pass that follows, not
# narrowed, writes no log to tell (crapclos verify). The package is then INCONCLUSIVE and fails
# before its gremlins pass (unleash), which would spend the deadline on a verdict already known.
# Exit 3 is testreach's own reason not to narrow, not a failure.
build_reach() {
    reach_ok=""
    rm -rf "$pw/reach"
    mkdir "$pw/reach"
    tags=$(sed -n 's/^  tags: *\([^ #]*\).*/\1/p' .gremlins.yaml)
    start=$(date +%s%N)
    rrc=0
    bounded "$work/bin/testreach" index "$(command -v go)" "$work/bin/casecover" "$tags" "$(pwd)" "$1" "$pw/reach" "$pkg_workers" "$2" >"$pw/reach.out" 2>&1 || rrc=$?
    took=$(awk -v a="$start" -v b="$(date +%s%N)" 'BEGIN { printf "%.1f", (b - a) / 1e9 }')
    if [ "$rrc" -eq 0 ] && [ -s "$pw/reach/index" ]; then
        reach_ok=yes
        echo "==> mutation: $1: narrowing: the index of the lines its $(grep -c '^test ' "$pw/reach/index") tests run took $took s"
    elif [ "$rrc" -eq 3 ]; then
        echo "==> mutation: $1: not narrowed: $(head -n 1 "$pw/reach.out"); every mutant runs the whole package's tests"
    elif [ "$rrc" -eq 0 ]; then
        reach_failed="testreach exited 0 and wrote no index"
        echo "==> mutation: $1: not narrowed: testreach exited 0 after $took s but wrote no index of its tests, and the package is INCONCLUSIVE:"
        sed 's/^/==>     /' "$pw/reach.out" | head -n 20
    else
        reach_failed="exit $rrc"
        echo "==> mutation: $1: not narrowed: building the index of its tests failed (exit $rrc) after $took s, and the package is INCONCLUSIVE:"
        sed 's/^/==>     /' "$pw/reach.out" | head -n 20
    fi
}

# reach_line <package>: after a pass, how its mutants ran, from testreach's log, which the next
# pass starts afresh.
reach_line() {
    reach_bad=""
    if [ -z "$reach_ok" ]; then
        no_list "$1" "the package has no index of its tests, for the reason above"
        return 0
    fi
    if [ ! -s "$pw/reach/log" ]; then
        echo "==> mutation: $1: narrowing: no mutant ran"
        no_list "$1" "no mutant ran"
        rm -f "$pw/reach/kills"
        return 0
    fi
    # testreach could not read the limits, so gremlins' limit, more than the planned one, went
    # to go unchecked: the package fails (judge_pass).
    reach_bad=$(grep -c '^- 0/0 - - - - limits unreadable' "$pw/reach/log" || true)
    [ "$reach_bad" != 0 ] || reach_bad=""
    # A mutant whose build fails is not viable: testreach and the go shim exit 2 for it, and
    # gremlins counts it so, narrowed or not. judge_pass reads the case where none built from
    # gremlins' counts alone. A package whose test index fails to build is INCONCLUSIVE and fails
    # before any pass (build_reach, unleash).
    awk -v p="$1" '
        # A timeout, which holds the worker past the planned limit until the limit gremlins has: counted
        # with that time, and the line kept whole, so a later comparison can tell the load from
        # the mutant.
        /; held [0-9.]+ past the planned limit/ {
            to++; h = $0; sub(/.*; held /, "", h); held += h + 0; kept[++nkept] = $0
        }
        $3 != "-" && $5 == "-" { nk++; next }
        $3 != "-" { rr++; if ($5 == "killed") rk++; else if ($5 == "lived") rl++; else ro++; next }
        {
            w++
            why = $7; for (i = 8; i <= NF; i++) why = why " " $i
            sub(/; held [0-9.]+ past the planned limit$/, "", why)
            sub(/ \(set checked in [0-9.]+\)/, "", why); sub(/ \(build [0-9.]+\)$/, "", why)
            if (!(why in n)) order[++k] = why
            n[why]++
        }
        END {
            printf "==> mutation: %s: narrowing: %d mutants killed by the tests that reach their line; %d passed those and ran the whole package (%d killed, %d lived, %d other); %d ran the whole package alone", p, nk, rr, rk, rl, ro, w
            for (i = 1; i <= k; i++) printf "%s%s: %d", (i == 1 ? " (" : "; "), order[i], n[order[i]]
            printf "%s\n", (k > 0 ? ")" : "")
            if (to > 0) {
                printf "==> mutation: %s: narrowing: %d mutants timed out, holding their workers %.1f s past the planned limit\n", p, to, held
                for (i = 1; i <= nkept; i++) printf "==> mutation: %s: narrowing: timed out: %s\n", p, kept[i]
            }
        }' "$pw/reach/log"
    rm -f "$pw/reach/log"
    redundant_lines "$1"
}

# redundant_lines <package>: with --redundant yes, the tests of the package that cover no block
# no other test covers and kill no mutant no other test kills, from the index and the kills
# testreach wrote during the pass (`testreach redundant`), which the next pass starts afresh.
# It lists them and deletes nothing (#287). A pass the deadline stopped killed only some of its
# mutants, so it gets no list.
redundant_lines() {
    if [ -n "$ran_out" ]; then
        no_list "$1" "the deadline stopped the pass, so its kills are not all of them"
    elif [ -n "$redundant" ]; then
        "$work/bin/testreach" redundant "$pw/reach" 2>&1 | sed 's/^/==> mutation: /' || true
    fi
    rm -f "$pw/reach/kills"
}

# no_list <package> <why>: with --redundant yes, the line that says why the pass lists no tests.
no_list() {
    [ -z "$redundant" ] || echo "==> mutation: $1: redundant: no list: $2"
}

# run_gremlins <diff file> <arguments...>: gremlins with those arguments, bounded, with the go
# shim first on PATH, and with --diff and the git shim when there is a diff file. With an index
# of the package's tests, ERRATA_MUTATION_REACH names it for the shim.
run_gremlins() {
    d=$1
    shift
    reach=""
    [ -z "$reach_ok" ] || reach=$pw/reach
    # The package is the last argument. The go shim gives each mutant's go test its import path,
    # which gremlins gets wrong for package main (scripts/goshim.sh says how).
    for pkg_dir do :; done
    if [ -n "$d" ]; then
        PATH="$goshim_dir:$work/shim:$PATH" ERRATA_MUTATION_BASE=$diff_base ERRATA_MUTATION_DIFF=$d \
            ERRATA_MUTATION_ASKED="$pw/asked" ERRATA_MUTATION_REACH=$reach ERRATA_MUTATION_PKG="$module_path/$pkg_dir" \
            bounded "$GREMLINS" unleash --config "$pw/gremlins.yaml" --diff "$diff_base" "$@"
    else
        PATH="$goshim_dir:$PATH" ERRATA_MUTATION_REACH=$reach ERRATA_MUTATION_PKG="$module_path/$pkg_dir" \
            bounded "$GREMLINS" unleash --config "$pw/gremlins.yaml" "$@"
    fi
}

# pass_once <package> [<diff file>]: one gremlins pass, its output shown and kept, and its
# counts. With a diff file, gremlins runs with --diff and the shim first on PATH. ran_out is
# set when the deadline stopped it.
pass_once() {
    rm -f "$pw/rc" "$pw/asked"
    {
        rc=0
        if [ -n "${2:-}" ]; then
            run_gremlins "$2" -S "${show_killed}ltc" "$1" || rc=$?
        else
            run_gremlins "" -S "${show_killed}lt" "$1" || rc=$?
        fi
        echo "$rc" >"$pw/rc"
    } 2>&1 | tee "$pw/out"
    rc=$(cat "$pw/rc")
    ran_out=""
    if [ -n "$deadline" ] && { [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; } && [ "$(left_s)" -eq 0 ]; then
        ran_out=yes
    fi
    killed=$(count Killed) lived=$(count Lived) timedout=$(count "Timed out") uncovered=$(count "Not covered")
    skipped=$(count Skipped) notviable=$(count "Not viable")
    ran=$((killed + lived + timedout))
    reach_line "$1"
}

# dry_once <package> [<diff file>]: gremlins' dry run, which runs its coverage pass and counts
# the mutants without running them: runnable, the mutants a pass would run, and dry_pass,
# gremlins' pass in seconds. runnable is empty when the dry run printed no count.
dry_once() {
    rc=0
    run_gremlins "${2:-}" --dry-run "$1" >"$pw/out" 2>&1 || rc=$?
    runnable=$(sed -n 's/.*Runnable: \([0-9]*\).*/\1/p' "$pw/out" | head -n 1)
    dry_pass=$(gremlins_pass_s)
    [ "$rc" -eq 0 ] || runnable=""
}

# per_mutant: the seconds a mutant takes, as many at once as gremlins has workers: the measured
# mutant, or the whole limit when there is none.
per_mutant() {
    echo "${mutant_s:-$(seconds "$coef" "${pass_s:-$LIMIT_AIM}")}"
}

# estimate <mutants> <pass seconds>: the seconds a pass of that many mutants takes, gremlins'
# coverage pass and then the mutants, per_mutant for each round of as many as it has workers.
estimate() {
    awk -v n="$1" -v w="$(workers)" -v per="$(per_mutant)" -v g="${2:-0}" 'BEGIN { r = int(n / w); if (r * w < n) r++; printf "%d", g + r * per + 1 }'
}

# left_out <package> <why>: the package is not judged, for want of time, and the summary
# says so and why; the weekly pass judges it whole.
left_out() {
    echo "==> mutation: $1: LEFT OUT, $2; the weekly pass judges it"
    echo "$1: LEFT OUT for time, $2; left to the weekly pass." >>"$pw/summary"
    echo "$1" >"$pw/left"
}

# scope_note: what a summary line adds for a run over the changed lines, after judge_pass: the
# mutants outside them, and mutant coverage left unjudged when they hold too few. It is empty
# for a run over whole packages.
scope_note() {
    [ -n "$diff" ] || return 0
    printf ' Outside the changed lines: %s skipped.' "$skipped"
    if [ "$all" -gt 0 ] && [ "$all" -lt "$MCOVER_MIN_DIFF" ]; then
        printf ' Mutant coverage not judged: the changed lines hold %s of the %s mutants it needs.' "$all" "$MCOVER_MIN_DIFF"
    fi
}

# shard_counts <ran> <killed> <timed out> <not covered> <not viable>: what a shard's summary line
# adds, its counts, so that the shards of one package can be judged together: ci/land-record.sh
# sums them to file one record of the package once every shard passed (#468). The line of a
# whole package adds nothing.
shard_counts() {
    [ -e "$pw/shard" ] || return 0
    printf ' Counts: ran %s, killed %s, timed out %s, not covered %s, not viable %s.' "$@"
}

# judge_pass <package> [no-cap]: the verdict on the pass's counts, against the package's floors:
# figures, verdict and rc (0 when it passed). no-cap leaves out the timeout cap, the one check a
# busy node can fail on its own; every other check fails on what the tests did, whatever the
# timeouts, since a timed out mutant counts as covered and killed.
judge_pass() {
    all=$((ran + uncovered))
    # unbuilt: the count of mutants when none of them built: gremlins ran none, found some not
    # viable, which is how a mutant that does not compile reads, narrowed or not (reach_line), and
    # found none that no test reaches. A pass with mutants no test reaches fails on mutant
    # coverage, or on no test reaching its changed lines, and its verdict names that, not a
    # broken build (scrmut verify 2). Until scrmut a narrowed pass read this from testreach's log,
    # since gremlins then counted such a mutant as killed.
    unbuilt=""
    if [ "$ran" -eq 0 ] && [ "$uncovered" -eq 0 ] && [ "${notviable:-0}" -gt 0 ]; then
        unbuilt=$notviable
    fi
    if [ "$all" -gt 0 ]; then
        figures="Mutant coverage: $(percent "$ran" "$all")."
    elif [ -n "$unbuilt" ]; then
        figures="No mutant built."
    else
        figures="No mutants."
    fi
    if [ "$ran" -gt 0 ]; then
        figures="$figures Efficacy: $(percent $((killed + timedout)) "$ran")."
    fi
    verdict="passed"
    if [ "$rc" -ne 0 ]; then
        verdict="FAILED, gremlins exit $rc"
    elif ! grep -q 'Killed: [0-9]' "$pw/out" && grep -q '^No results to report\.$' "$pw/out"; then
        # What gremlins prints, and all it prints, for a package with no mutants.
        figures="No mutants."
    elif ! grep -q 'Killed: [0-9]' "$pw/out"; then
        verdict="FAILED, gremlins printed no counts"
        rc=1
    elif [ -n "$unbuilt" ] && [ "$unbuilt" -ge "$UNBUILT_MIN" ]; then
        verdict="FAILED, none of its $unbuilt mutants built, so no test ran against any and its figures judge nothing; at $UNBUILT_MIN or more that points to a broken build"
        rc=1
    elif [ -n "$diff" ] && [ "$ran" -eq 0 ] && [ "$uncovered" -gt 0 ]; then
        lines=$(sed -n 's/.*NOT COVERED .* at \([^ ]*\):[0-9]*$/\1/p' "$pw/out" | sort -u | head -n 10 | tr '\n' ' ' | sed 's/ $//; s/ /, /g')
        verdict="FAILED, no test reaches any of its $uncovered mutants on the changed lines (${lines:-lines not printed})"
        rc=1
    elif [ "$all" -gt 0 ] && { [ -z "$diff" ] || [ "$all" -ge "$MCOVER_MIN_DIFF" ]; } && [ $((ran * 100)) -le $((all * mcover)) ]; then
        verdict="FAILED, mutant coverage at or below $mcover"
        rc=1
    elif [ "$ran" -gt 0 ] && [ $(((killed + timedout) * 100)) -le $((ran * efficacy)) ]; then
        verdict="FAILED, efficacy at or below $efficacy"
        rc=1
    elif [ "${2:-}" != no-cap ] && over_cap; then
        verdict="FAILED, $timedout of $ran mutants timed out, over $TIMEOUT_CAP% and over $TIMEOUT_MIN$again"
        rc=1
    elif [ "${2:-}" != no-cap ] && [ "$timedout" -gt 0 ] && [ "$(yielded_s)" -gt "${yielded_from:-0}" ]; then
        verdict="FAILED, INCONCLUSIVE: $timedout of $ran mutants timed out while the run yielded $(($(yielded_s) - ${yielded_from:-0})) s to GitLab CI jobs, and a mutant starved by a yield times out and counts as killed; run it again where no GitLab CI job takes the CPU, on the node the runner's verdict names: make mutation MUTATION_SCOPE=$1${diff_base:+ MUTATION_DIFF=$diff_base}"
        rc=1
    elif [ -n "${reach_bad:-}" ]; then
        verdict="FAILED, testreach could not read the limits for $reach_bad mutants, so they ran under gremlins' limit, more than the planned one"
        rc=1
    elif [ -n "$diff" ] && [ ! -e "$pw/asked" ]; then
        # The shim was not asked for the diff, so gremlins judged every mutant, not the changed
        # lines: it no longer calls git as the shim expects.
        verdict="FAILED, gremlins never asked the git shim for the diff"
        rc=1
    elif [ -n "$unbuilt" ]; then
        verdict="passed, $(unbuilt_verdict "$unbuilt")"
    fi
}

# unbuilt_verdict <n>: why a pass of n mutants, none of which built, passed.
unbuilt_verdict() {
    if [ "$1" -eq 1 ]; then
        echo "its 1 mutant does not build, so it has none to judge"
    else
        echo "none of its $1 mutants builds, so it has none to judge"
    fi
}

# nothing_to_judge <package>: with a diff and a deadline, the dry run counts no mutant to run on
# the changed lines and none that no test reaches, so there is nothing to judge. Its pass would
# have measured the tests, timed a mutant, built the index and run gremlins' coverage twice only to
# say "No mutants": on a push pipeline that held a package's slot for 14.6
# minutes. A mutant no test reaches still takes the pass, which fails on it. Without a deadline no
# dry run is made, as before, since the pass would then be its only cost. The dry run's counts go to
# the pass's deadline check, which then makes none of its own (alone_look's is not made again).
nothing_to_judge() {
    [ -n "$diff_base" ] && [ -n "$deadline" ] || return 1
    if [ -s "$pw/dry" ]; then
        read -r runnable dry_pass <"$pw/dry"
        [ "$runnable" = 0 ] || return 1
    fi
    diff=$(diff_file "$1")
    config_for "$1" "$base_coef"
    dry_once "$1" "$diff"
    [ -n "$runnable" ] || return 1
    echo "$runnable ${dry_pass:-0}" >"$pw/dry"
    uncovered=$(sed -n 's/.*Not covered: \([0-9]*\).*/\1/p' "$pw/out" | head -n 1)
    [ "$runnable" = 0 ] && [ "${uncovered:-}" = 0 ]
}

# unleash <package>: a gremlins pass judged against the package's floors. A package over the
# timeout cap runs once more, and the second pass is judged: a mutant times out when the node
# is busy as well as when it hangs, and one that hangs times out on both passes. On the build
# node, CI's test jobs and image builds running side by side timed out 2 of json's 13 mutants
# on 2026-10-22 and 14 and 20 of config's 110 on 2026-10-23; each package had none on a rerun.
unleash() {
    p=$1
    if ! fits "$MEASURE_LEAST"; then
        left_out "$p" "$(left_s) s were left before the deadline, under the $MEASURE_LEAST s its pass and a mutant take to time"
        return 0
    fi
    floors_for "$p"
    reach_ok=""
    if nothing_to_judge "$p"; then
        echo "==> mutation: $p: its dry run counts no mutant on the changed lines since $diff_base, and none that no test reaches, so no pass runs"
        echo "$p: passed. No mutants on its changed lines, by the dry run; no pass ran.$(shard_counts 0 0 0 0 0)" >>"$pw/summary"
        return 0
    fi
    yielded_from=$(yielded_s)
    measure_start=$(date +%s%N)
    measure_pass "$p"
    measure_mutant "$p"
    if ! fits 1; then
        left_out "$p" "the deadline came while its pass and a mutant were timed"
        return 0
    fi
    coef=$(coefficient_for "$p" "$pass_s")
    # After the timed mutant, whose edit is put back by then, and with the planned limit; the
    # index's time counts in the measuring.
    narrow_or_not "$p"
    # A failed index settles the verdict, so the package spends none of the deadline on a pass.
    if [ -n "$reach_failed" ]; then
        echo "$p: FAILED, INCONCLUSIVE: building the index of its tests failed ($reach_failed), so its mutants may not have built; no pass ran" >>"$pw/summary"
        return 1
    fi
    if [ -n "$pass_s" ]; then
        limit="limit per mutant $(seconds "$coef" "$pass_s") s: coefficient $coef times a pass of $pass_s s"
        [ -z "$reach_ok" ] || limit="$limit, and gremlins coefficient $(narrow_coefficient "$coef") to leave a narrowed run the rest"
    else
        limit="limit per mutant unknown: the tests failed when measured; coefficient $coef"
    fi
    name="$p (floors: efficacy $efficacy, mutant coverage $mcover; $limit)"
    diff=""
    if [ -n "$diff_base" ]; then
        diff=$(diff_file "$p")
        name="$name, the lines changed since $diff_base"
    fi
    echo "==> mutation: $name"
    if [ -e "$pw/shard" ]; then
        read -r shard_k shard_n <"$pw/shard"
        echo "==> mutation: $p@$shard_k/$shard_n: shard $shard_k of $shard_n, by line count, mutates $(tr '\n' ' ' <"$pw/shard.in")and leaves out $(tr '\n' ' ' <"$pw/shard.out" | sed 's/ $//')"
    fi
    if [ -n "$mutant_s" ]; then
        echo "==> mutation: $p: a mutant took $mutant_s s to build and test, $(workers) at once, so each gets at least $(limit_floor) s"
    fi
    if [ -n "$mutant1_s" ]; then
        [ "$(workers)" -eq 1 ] || echo "==> mutation: $p: a mutant took $mutant1_s s to build and test, 1 at once"
        # Every shard times the package's pass and mutant; one row is the package's.
        if [ ! -e "$pw/shard" ] || [ "$(cut -d' ' -f1 "$pw/shard")" = 1 ]; then
            floors_row "$p" "$mutant1_s" "$measuring_s" "$pass_s" >"$pw/row.line"
        fi
    fi
    config_for "$p" "$coef"
    # With a deadline, a dry run counts the mutants first, and a package whose pass would not
    # end before the deadline is left out whole rather than stopped halfway.
    # alone_look's dry run, made before the slots started, is not made again.
    if [ -n "$deadline" ]; then
        if [ -s "$pw/dry" ]; then
            read -r runnable dry_pass <"$pw/dry"
        else
            dry_once "$p" "$diff"
        fi
        if [ -n "$runnable" ]; then
            need=$(estimate "$runnable" "$dry_pass")
            if ! fits "$need"; then
                # At a share of the workers, the figures a second chance alone reads (second_look).
                [ "$(workers)" -ge "$yaml_workers" ] || echo "$runnable ${dry_pass:-0} $(per_mutant) ${measuring_s:-0}" >"$pw/again"
                left_out "$p" "its $runnable mutants need about $need s, $(workers) at once at $(per_mutant) s each, and $(left_s) s are left before the deadline"
                return 0
            fi
            echo "==> mutation: $p: $runnable mutants, about $need s of the $(left_s) s left before the deadline"
        fi
    fi
    pass_once "$p" "$diff"
    if [ -n "$ran_out" ]; then
        left_out "$p" "the deadline came during its pass"
        return 0
    fi
    again=""
    # The limit gremlins gave, from its own pass. Under the floor with a mutant timed out, the
    # timeout may be the short limit's: the package runs once more, its coefficient taken from
    # gremlins' figure, and the second pass is judged.
    short=""
    gpass=$(gremlins_pass_s)
    if [ -n "$gpass" ] && [ "$timedout" -gt 0 ] \
        && awk -v l="$(seconds "$coef" "$gpass")" -v f="$(limit_floor)" 'BEGIN { exit !(l < f) }'; then
        short=yes
    fi
    if [ "$rc" -eq 0 ] && grep -q 'Killed: [0-9]' "$pw/out" && { over_cap || [ -n "$short" ]; }; then
        need=$(estimate "$ran" "$gpass")
        if ! fits "$need"; then
            # A timeout may be the node's and not the mutant's, which is why a second pass
            # judges; with no time for it the package is left out, as when the deadline stops
            # that pass, and never failed on the first pass's timeouts. A check the timeouts
            # cannot move still fails it: mutant coverage, efficacy (a failure there is
            # mutants that lived, which no timeout caused, since a timeout counts as killed),
            # a changed line no test reaches, the shim never asked.
            echo "==> mutation: $p: limit per mutant $(seconds "$coef" "$gpass") s: coefficient $coef times gremlins' pass of $gpass s"
            judge_pass "$p" no-cap
            if [ "$rc" -ne 0 ]; then
                echo "$p: $verdict, judged on its first pass, with no time for the second. $figures Timed out: $timedout of $ran.$(scope_note)" >>"$pw/summary"
                return 1
            fi
            if [ -n "$short" ] && ! over_cap; then
                why="its limit of $(seconds "$coef" "$gpass") s came out under the floor of $(limit_floor) s with $timedout mutants timed out"
            else
                why="$timedout of its $ran mutants timed out"
            fi
            left_out "$p" "$why, and the second pass that judges them needs about $need s, more than the $(left_s) s left before the deadline"
            return 0
        else
            if [ -n "$short" ]; then
                was=$(seconds "$coef" "$gpass")
                coef=$(coefficient_for "$p" "$gpass")
                config_for "$p" "$coef"
                echo "==> mutation: $p: $timedout of $ran mutants timed out under a limit of $was s, below the floor of $(limit_floor) s; running the package once more at coefficient $coef"
            else
                echo "==> mutation: $p: $timedout of $ran mutants timed out, over $TIMEOUT_CAP% and over $TIMEOUT_MIN; running the package once more"
            fi
            pass_once "$p" "$diff"
            if [ -n "$ran_out" ]; then
                left_out "$p" "the deadline came during its second pass"
                return 0
            fi
            gpass=$(gremlins_pass_s)
            again=", on its second pass too"
        fi
    fi
    if [ -n "$gpass" ]; then
        echo "==> mutation: $p: limit per mutant $(seconds "$coef" "$gpass") s: coefficient $coef times gremlins' pass of $gpass s"
    fi
    judge_pass "$p"
    echo "$p: $verdict. $figures Timed out: $timedout of $ran.$(scope_note)$(shard_counts "$ran" "$killed" "$timedout" "$uncovered" "${notviable:-0}")" >>"$pw/summary"
    [ "$rc" -eq 0 ]
}

if [ "$1" = all ]; then
    mod=$(go list -m)
    go list ./internal/... ./scripts/... >"$work/packages"
    set -- $(sed "s|^$mod/||" "$work/packages")
    [ "$#" -gt 0 ] || refuse "go list found no package under internal/ or scripts/"
    echo "==> mutation: every package: $*"
fi

# A package with no row is refused before the first pass, not an hour into a run.
for p in "$@"; do
    excluded_whole "${p%@*}" || floors_for "$p" \
        || refuse "${p%@*} has no row in $FLOORS_FILE, or more than one: add one, with its efficacy floor, mutant coverage floor and least coefficient; $FLOORS_FORM"
done

# Each package in scope gets a directory of its own, $work/p/<its place in the scope>: its name,
# its scratch files (pw), its summary line, and a file `left` when it was left out for time.
# The summary is put together from them in the order of the scope, however the packages ran.
# shard_split <package> <k> <n> <directory>: into <directory>, shard.in, the files of shard k of
# n of the package, and shard.out, the other shards' files, each a name relative to the package
# (Shards, above); refuses a split that leaves shard k with no file.
shard_split() {
    # The run is in the copy by now, which holds what git lists: tracked files and untracked
    # ones git does not ignore.
    for f in "$1"/*.go; do echo "$f"; done >"$4/shard.listed"
    awk -v pre="$1/" 'index($0, pre) == 1 { f = substr($0, length(pre) + 1); if (f !~ /\// && f ~ /\.go$/ && f !~ /_test\.go$/) print f }' \
        "$4/shard.listed" >"$4/shard.names"
    : >"$4/shard.lines"
    while IFS= read -r f; do
        [ ! -e "$1/$f" ] || echo "$(wc -l <"$1/$f") $f" >>"$4/shard.lines"
    done <"$4/shard.names"
    LC_ALL=C sort -k1,1nr -k2,2 "$4/shard.lines" >"$4/shard.sorted"
    : >"$4/shard.in"
    : >"$4/shard.out"
    awk -v k="$2" -v n="$3" -v in_f="$4/shard.in" -v out_f="$4/shard.out" '{
        best = 1
        for (s = 2; s <= n; s++) if (tot[s] + 0 < tot[best] + 0) best = s
        tot[best] += $1
        if (best == k) print $2 > in_f; else print $2 > out_f
    }' "$4/shard.sorted"
    [ -s "$4/shard.in" ] || refuse "$1@$2/$3 holds no file: the package's $(grep -c . "$4/shard.sorted") Go files split $3 ways leave shard $2 empty"
}

mkdir "$work/p"
i=0 run=""
for p in "$@"; do
    i=$((i + 1))
    mkdir "$work/p/$i"
    echo "${p%@*}" >"$work/p/$i/name"
    if [ "${p%@*}" != "$p" ]; then
        shard_spec "$p"
        echo "$shard_k $shard_n" >"$work/p/$i/shard"
        shard_split "${p%@*}" "$shard_k" "$shard_n" "$work/p/$i"
    fi
    p=${p%@*}
    if excluded_whole "$p"; then
        echo "$p: skipped, .gremlins.yaml excludes it whole." >"$work/p/$i/summary"
        continue
    fi
    if [ -n "$diff_base" ] && [ ! -e "$(diff_file "$p")" ]; then
        echo "==> mutation: $p: its Go code is as at $diff_base, so there are no changed lines to mutate; the weekly pass judges it whole"
        echo "$p: skipped, its Go code is as at $diff_base; left to the weekly pass." >"$work/p/$i/summary"
        continue
    fi
    run="$run $i"
done
count=$(echo $run | wc -w)

# The cap (--most, #151). A push mutates at most that many packages, so its job ends inside its
# 25 minutes however many tickets it lands; ci/push-mutation.sh says how the number was picked.
# The packages with the most changed lines run, the lines a diff adds or changes in the
# package's own Go code: those hold most of the mutants a push brings, and a package with a few
# changed lines leaves the least unjudged until the weekly pass. Counting mutants would take a
# gremlins dry run, a coverage pass, for every package, the cost the cap is there to save. A tie
# goes to the package first in the scope. The rest are left out as for time, named, and the run
# exits 3. The packages that run start with the most changed lines, so the longest start first
# when they run at once.
# changed_lines <diff file>: the lines it adds to the package's own Go code, not its tests. The
# diff also holds the files of packages nested below, which this package's pass excludes.
changed_lines() {
    awk '/^\+\+\+ / { f = substr($0, 7); own = (f !~ /\// && f ~ /\.go$/ && f !~ /_test\.go$/); next }
        own && /^\+/ { n++ }
        END { print n + 0 }' "$1"
}
if [ -n "$most" ] && [ "$count" -gt "$most" ]; then
    ranked=$(for i in $run; do
        printf '%s %s\n' "$(changed_lines "$(diff_file "$(cat "$work/p/$i/name")")")" "$i"
    done | sort -k1,1nr -k2,2n -s)
    run=$(printf '%s\n' "$ranked" | head -n "$most" | awk '{ printf " %s", $2 }')
    printf '%s\n' "$ranked" | tail -n +"$((most + 1))" | while read -r lines i; do
        pw=$work/p/$i
        left_out "$(cat "$pw/name")" "over the push's cap of $most packages, which go to those with the most changed lines; it has $lines"
    done
    count=$most
fi

# Packages at once: --jobs, and no more than there are packages to run. The mutants that run
# at once stay at .gremlins.yaml's workers, which were sized for the CI job pod's two cores, so
# each package's gremlins gets an equal share of them, and at least one.
yaml_workers=$(sed -n 's/^  workers: *\([0-9]*\).*/\1/p' .gremlins.yaml)
yaml_workers=${yaml_workers:-1}
at_once=$jobs
[ "$at_once" -le "$count" ] || at_once=$count
# No more packages at once than there are workers, so no more mutants run at once than one
# package at a time runs: a pod with more CPUs than that would otherwise give each package one
# worker and run more mutants at once than the limit per mutant was ever measured at (#193).
if [ "$at_once" -gt "$yaml_workers" ]; then
    echo "==> mutation: --jobs $jobs, but at most $yaml_workers packages run at once, the gremlins workers .gremlins.yaml sets, so no more mutants run at once than one package at a time runs"
    at_once=$yaml_workers
fi
[ "$at_once" -ge 1 ] || at_once=1
pkg_workers=$((yaml_workers / at_once))
[ "$pkg_workers" -ge 1 ] || pkg_workers=1
all_run=$run

# A package too big for one worker runs alone with all of them, when that leaves time for the
# rest (#236, owner decisions 2026-10-31). Packages at once each get a share of the workers, and
# at its share a big package's estimate can miss the deadline where at all of them it fits:
# pipeline 3010608824 left out internal/extract/core, whose 40 mutants needed about 1074 s at one
# worker, 26.3 s each, with 719 s left. So under a deadline, before the slots start, each package
# whose floors row holds a mutant time (`mutant <seconds>`, measured at one worker in a pipeline)
# has its mutants counted by the dry run its pass makes anyway, kept for the pass. Each estimate
# is the seconds the package's measuring takes before its pass, its row's `measuring`, gremlins' coverage
# pass, and a round of mutants per as many as the package has workers: a round of one mutant
# takes the row's time, and a round of two or more ROUND_COST times it (core: 28.8 s for a round
# of two against 26.3 s alone, pipelines 3009308601 and 3010608824).
#
# A package whose estimate at its share of the workers does not fit the time left, and at all of
# them does, runs alone with all the workers before the others, but only when what it needs
# alone still leaves time for every other package in scope at today's scheduling; otherwise the
# schedule is today's. The others' time is their estimates' sum over the slots they run in, or
# the longest of them when that is more, since one package holds its slot for all its time: a
# package with a mutant time and a count its estimate at its share, or only its measuring when
# that does not fit, since it is then left out after it; any other package PER_PACKAGE seconds.
# A package with no time in its row, or whose dry run gives no count, keeps today's scheduling,
# and so does one that fits at its share or would not fit at all of them; its own measured
# estimate decides it in its slot.
ROUND_COST=1.1
# PER_PACKAGE: the seconds a package without times in its row is counted at in a slot, measuring
# and pass together. Pipeline 3010608824's four such packages took 55.12, 90.24, 65.62 and
# 15.03 s in their slots (check, engine, config, protocol: each from its "started" to its "ended"
# line), 226.0 s together, 56.5 s a package, rounded up (delta review 2 of #236, finding 5; review
# of #247, F4). Once the weekly pass's rows are copied in, every package has times and this counts
# a new one alone. ci/push-mutation.sh's cap counts a whole job's package at a figure of its own.
# MUTATION_PER_PACKAGE sets it otherwise; ci/test-ci.sh lowers it.
PER_PACKAGE=${MUTATION_PER_PACKAGE:-57}
case "$PER_PACKAGE" in ''|*[!0-9]*) refuse "MUTATION_PER_PACKAGE is '$PER_PACKAGE', not a number of seconds" ;; esac
# need_at <mutants> <row time> <coverage pass> <workers>: the estimate above, whole seconds, with
# the row's measuring time.
need_at() {
    awk -v n="$1" -v t="$2" -v g="${3:-0}" -v w="$4" -v m="$row_measuring" -v k="$ROUND_COST" 'BEGIN {
        full = int(n / w); rest = n - full * w
        c = full * t * (w > 1 ? k : 1)
        if (rest == 1) c += t; else if (rest > 1) c += t * k
        printf "%d", m + g + c + 1
    }'
}
# alone_look <index>: the package's estimates, logged, into $pw/alone: "share <s> all <s>" when
# it has a time and a count, nothing otherwise; and its cost in a slot into $pw/slot_cost.
alone_look() {
    pw=$work/p/$1
    p=$(cat "$pw/name")
    rm -f "$pw/alone"
    echo "$PER_PACKAGE" >"$pw/slot_cost"
    reach_ok=""
    floors_for "$p"
    if [ -z "$row_mutant" ]; then
        echo "==> mutation: $p: no mutant time in its floors row, so it runs in a slot, counted at $PER_PACKAGE s"
        return 0
    fi
    diff=""
    [ -z "$diff_base" ] || diff=$(diff_file "$p")
    config_for "$p" "$base_coef"
    dry_once "$p" "$diff"
    if [ -z "$runnable" ]; then
        echo "==> mutation: $p: its dry run gave no count, so it runs in a slot, counted at $PER_PACKAGE s"
        return 0
    fi
    echo "$runnable $dry_pass" >"$pw/dry"
    share=$(need_at "$runnable" "$row_mutant" "$dry_pass" "$pkg_workers")
    all=$(need_at "$runnable" "$row_mutant" "$dry_pass" "$yaml_workers")
    why="$runnable mutants at its floors row's $row_mutant s need about $share s at its $pkg_workers of the $yaml_workers workers and $all s at all $yaml_workers, and $(left_s) s are left"
    if fits "$share"; then
        echo "$share" >"$pw/slot_cost"
        echo "==> mutation: $p: $why, so it runs in a slot"
        return 0
    fi
    awk -v m="$row_measuring" -v g="${dry_pass:-0}" 'BEGIN { printf "%d", m + g + 1 }' >"$pw/slot_cost"
    if ! fits "$all"; then
        echo "==> mutation: $p: $why, so it does not fit either way and runs in a slot"
        return 0
    fi
    echo "share $share all $all" >"$pw/alone"
    echo "==> mutation: $p: $why"
}
# others_s <index...>: the seconds the packages take in the slots: their slot costs over the
# slots, rounded up, or the longest of them when that is more (delta review 2 of #236, finding 1).
others_s() {
    for i; do cat "$work/p/$i/slot_cost"; done | awk -v k="$at_once" '
        { s += $1; n++; if ($1 > most) most = $1 }
        END { if (n < k) k = n; if (k < 1) k = 1; e = int(s / k); if (e * k < s) e++; if (most > e) e = most; printf "%d", e }'
}
alone=""
if [ "$at_once" -gt 1 ] && [ -n "$deadline" ]; then
    for i in $run; do alone_look "$i"; done
    # Each package that may run alone, in the order of the scope, runs alone when it, those
    # already taken to run alone, and every other package in slots fit the time left.
    taken=0
    for i in $run; do
        [ -e "$work/p/$i/alone" ] || continue
        p=$(cat "$work/p/$i/name")
        read -r _ _ _ all_i <"$work/p/$i/alone"
        rest=$(for j in $run; do case " $alone $i " in *" $j "*) ;; *) printf ' %s' "$j" ;; esac; done)
        # shellcheck disable=SC2086
        o=$(others_s $rest)
        if fits $((taken + all_i + o)); then
            alone="$alone $i"
            taken=$((taken + all_i))
            echo "==> mutation: $p: it runs alone with all $yaml_workers workers, before the others: its $all_i s and the others' $o s in slots fit the $(left_s) s left"
        else
            echo "==> mutation: $p: alone with all $yaml_workers workers its $all_i s and the others' $o s in slots would not fit the $(left_s) s left, so it runs in a slot"
        fi
    done
fi

# second_look <index>: a second chance alone, once the slots have ended. A package its slot left out
# for time at its share of the workers, whose estimate at all of them fits the time left, runs
# again alone with all of them; its pass measures again and decides again by its own estimate. The
# estimate is need_at's, from the figures the slot measured: its count, its coverage pass, its
# mutant at the share, and its measuring. alone_look decides this before the slots only for a
# package whose floors row holds a mutant time, and few rows do: on 2026-11-20 a landing gate
# running two packages at once left internal/ext/hcl out four times, its 218 mutants about 2873 s
# at one worker, 13.1 s each beside the other slot, with 2768 s left; at two workers they needed
# about half that, and the other slot's packages had ended within minutes. Run alone, the same
# scope took 7 min 53 s on the slowest node and passed. A package that still does not fit stays
# left out, and the log says why.
second_look() {
    pw=$work/p/$1
    [ -e "$pw/again" ] || return 0
    p=$(cat "$pw/name")
    read -r sl_n sl_pass sl_mutant sl_measuring <"$pw/again"
    row_measuring=$sl_measuring
    sl_all=$(need_at "$sl_n" "$sl_mutant" "$sl_pass" "$yaml_workers")
    sl_why="its $sl_n mutants at $sl_mutant s need about $sl_all s at all $yaml_workers workers, and $(left_s) s are left"
    if ! fits "$sl_all"; then
        echo "==> mutation: $p: left out at its share of the workers; $sl_why, so it stays left out"
        return 0
    fi
    echo "==> mutation: $p: left out at its share of the workers; $sl_why, so it runs again alone with all of them"
    rm -f "$pw/left" "$pw/summary" "$pw/again"
    echo "$sl_n $sl_pass" >"$pw/dry"
    pkg_workers=$yaml_workers
    run_one "$1"
}

# run_one <index>: the package alone, with its memory line.
run_one() {
    pw=$work/p/$1
    p=$(cat "$pw/name")
    memory_start "$pw/memory"
    unleash "$p" || failed=1
    memory_stop "$pw/memory"
    memory_line "$p" "$pw/memory" | tee "$pw/memory.line"
    memory_guard "$p" "$pw/memory" || failed=1
}
memory_note
failed=0
if [ -n "$alone" ]; then
    pkg_workers=$yaml_workers
    for i in $alone; do run_one "$i"; done
    # The others run at once as before, the share taken again from those left.
    run=$(for i in $run; do case " $alone " in *" $i "*) ;; *) printf ' %s' "$i" ;; esac; done)
    count=$(echo $run | wc -w)
    [ "$at_once" -le "$count" ] || at_once=$count
    [ "$at_once" -ge 1 ] || at_once=1
    pkg_workers=$((yaml_workers / at_once))
fi
if [ "$at_once" -le 1 ]; then
    for i in $run; do run_one "$i"; done
else
    # run_slot: run the packages no other slot has claimed, one after the other. A claim is a
    # directory, which mkdir makes for one caller only. Each package runs in a copy of the tree
    # of its own, since timing a mutant edits a file of the package (measure_mutant), and its
    # output goes to its log, shown whole once every package has ended. The build cache is
    # shared: go keeps it safe for builds running at once, and one package then reuses what
    # another built.
    run_slot() {
        for i in $run; do
            mkdir "$work/claim/$i" 2>/dev/null || continue
            pw=$work/p/$i
            p=$(cat "$pw/name")
            echo "==> mutation: $p: started"
            status=0
            if [ -n "${in_copy:-}" ]; then
                cp -R "$work/tree" "$pw/tree"
                (cd "$pw/tree" && write_goshim "$pw/goshim" && unleash "$p") >"$pw/log" 2>&1 || status=$?
            else
                (unleash "$p") >"$pw/log" 2>&1 || status=$?
            fi
            echo "$status" >"$pw/status"
            echo "==> mutation: $p: ended"
        done
        date +%s >"$work/slots/$1"
    }
    # idle_line: the workers the slots that ended first left idle until the last one ended
    # (#236, review of #151, F7). A gremlins pass keeps the workers it started with to its end,
    # so a package still running when the others have ended keeps its share and the rest sit
    # idle; workers cannot be handed on to it. The line measures that cost on every run, so the
    # pipelines show whether it is worth more than the measurement. The first push that ran
    # packages at once, pipeline 3010608824 (c2e3d88), ran 8 packages in 467 s, and its two
    # slots ended 18 s apart: 18 of the 934 worker seconds, 2%. A slot that died wrote no time.
    idle_line() {
        set -- "$work"/slots/*
        [ -e "$1" ] || return 0
        last=$(cat "$@" | sort -n | tail -n 1)
        first=$(cat "$@" | sort -n | head -n 1)
        idle=0
        for f; do idle=$((idle + (last - $(cat "$f")) * pkg_workers)); done
        total=$(((last - started) * yaml_workers))
        echo "==> mutation: workers idle while the last slot ran on: $idle of the $total worker seconds the run took, the first slot ending $((last - first)) s before the last; a gremlins pass keeps the workers it started with"
    }
    echo "==> mutation: $at_once of the $count packages run at once, each with $pkg_workers of the $yaml_workers gremlins workers .gremlins.yaml sets; each package's log follows once all have ended"
    mkdir "$work/claim" "$work/slots"
    memory_start "$work/memory"
    started=$(date +%s)
    k=0 slots=""
    while [ "$k" -lt "$at_once" ]; do
        run_slot "$k" &
        slots="$slots $!"
        k=$((k + 1))
    done
    # Each slot by its own id, not a bare wait, which would wait for the memory sampler too.
    for id in $slots; do wait "$id" || true; done
    memory_stop "$work/memory"
    idle_line
    # A package whose run stopped before its verdict, a refusal (exit 2) above all, wrote no
    # summary line: it gets one here, and a refusal makes the run exit 2, as it does when
    # packages run one at a time.
    names="" refused=""
    for i in $run; do
        pw=$work/p/$i
        p=$(cat "$pw/name")
        names="$names $p"
        echo "==> mutation: $p: its log"
        cat "$pw/log" 2>/dev/null || echo "==> mutation: $p: no log, since its slot ended before it ran the package"
        status=$(cat "$pw/status" 2>/dev/null || echo none)
        [ "$status" = 0 ] || failed=1
        [ "$status" != 2 ] || refused=yes
        if [ "$status" != 0 ] && [ ! -e "$pw/summary" ]; then
            if [ "$status" = none ]; then
                echo "$p: FAILED, its slot ended before it ran the package." >"$pw/summary"
            else
                echo "$p: FAILED, its run stopped with exit $status before a verdict; its log above says why." >"$pw/summary"
            fi
        fi
    done
    memory_line "$at_once at once:$names" "$work/memory" | tee "$work/memory.line"
    for i in $run; do second_look "$i"; done
fi

: >"$work/summary"
left=""
i=0
for p in "$@"; do
    i=$((i + 1))
    # A shard's lines name its entry, <package>@<k>/<n>, not the package.
    [ ! -e "$work/p/$i/summary" ] || awk -v b="${p%@*}: " -v e="$p: " 'index($0, b) == 1 { $0 = e substr($0, length(b) + 1) } { print }' \
        "$work/p/$i/summary" >>"$work/summary"
    [ ! -e "$work/p/$i/left" ] || left="$left $p"
done

echo "==> mutation scope: $scope"
sed 's/^/==>   /' "$work/summary"
memory_summary
rows_summary
if [ "$failed" -ne 0 ]; then
    [ -z "$left" ] || echo "==> mutation: left out for time, and judged only by the weekly pass:$left"
    if [ -n "${refused:-}" ]; then
        echo "==> mutation: REFUSED in a package run at once, its log above says why; FAILED"
        exit 2
    fi
    echo "==> mutation: FAILED"
    exit 1
fi
# Packages left out for time and none failed: exit 3, which CI's mutation job allows as a
# warning (.gitlab-ci.yml), naming them; MUTATION_LEFT_OUT, a file, gets the list, so that
# ci/push-mutation.sh can tell this 3 from a failure once make has turned both into 2.
if [ -n "$left" ]; then
    [ -z "${MUTATION_LEFT_OUT:-}" ] || echo "${left# }" >"$MUTATION_LEFT_OUT"
    echo "==> mutation: LEFT OUT for time, and judged only by the weekly pass:$left"
    exit 3
fi
# None judged and none left out: no changed line is Go code gremlins mutates (tests only, or
# code .gremlins.yaml excludes), or what it mutates there builds into no mutant a test could run
# against, below UNBUILT_MIN (judge_pass's `passed, ... none to judge`). ci/gate.sh reads this
# line as GREEN, apart from a run that judged nothing for lack of time (owner decision
# 2026-10-29). Until 2026-12-18 a package with none built counted as judged here and not in the
# gate, which read such a run as judging nothing without saying why: INCONCLUSIVE.
if ! grep -q '^[^ ]*: \(passed\.\|FAILED\)' "$work/summary"; then
    if grep -q '^[^ ]*: passed, ' "$work/summary"; then
        echo "==> mutation: nothing in scope: no changed line holds a mutant that builds, so no test could run against one; every package above was skipped or has fewer than $UNBUILT_MIN mutants, none of which builds"
    else
        echo "==> mutation: nothing in scope: no changed line is Go code that mutation tests, every package above was skipped"
    fi
fi
echo "==> mutation: passed"
