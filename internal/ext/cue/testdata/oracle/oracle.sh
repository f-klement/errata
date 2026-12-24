# Asks cuelang.org/go's cue v0.18.1 for what each case gen.go wrote under $1
# exports, and prints one answer a line: "<case> ok <base64 of the
# output>" or "<case> failed", and when it failed, for each path
# fields.txt names, "<case> field <path> ok <base64>" or "<case>
# field <path> failed". gen.go's header says how to run it; cue runs in the
# entry's directory (dir.txt) with the arguments args.txt holds, one a
# line, and an environment of PATH and a HOME and cache of its own alone,
# so it reads no registry login and no CUE_ variable.
set -u -o pipefail
dir=$1
home=$(mktemp -d)

for c in $(ls "$dir" | sort -n); do
  cd "$dir/$c/$(cat "$dir/$c/dir.txt")" || exit 1
  set --
  while IFS= read -r a; do set -- "$@" "$a"; done <"$dir/$c/args.txt"
  if out=$(env -i PATH="$PATH" HOME="$home" CUE_CACHE_DIR="$home/cache" cue export --out json "$@" 2>/dev/null); then
    echo "$c ok $(printf %s "$out" | base64 -w0)"
  else
    echo "$c failed"
    while IFS= read -r f; do
      [ -n "$f" ] || continue
      if out=$(env -i PATH="$PATH" HOME="$home" CUE_CACHE_DIR="$home/cache" cue export --out json -e "$f" "$@" 2>/dev/null); then
        echo "$c field $f ok $(printf %s "$out" | base64 -w0)"
      else
        echo "$c field $f failed"
      fi
    done <"$dir/$c/fields.txt"
  fi
done
