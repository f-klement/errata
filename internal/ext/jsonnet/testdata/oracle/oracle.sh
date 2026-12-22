# Asks go-jsonnet's jsonnet 0.22.0 for what each case gen.go wrote under $1
# evaluates to, and prints one answer a line: "<case> ok <base64 of the
# output>" or "<case> failed". gen.go's header says how to run it; jsonnet
# runs in the case's directory with the arguments args.txt holds, one a
# line, and an environment of PATH alone.
set -u -o pipefail
dir=$1

for c in $(ls "$dir" | sort -n); do
  cd "$dir/$c" || exit 1
  set --
  while IFS= read -r a; do set -- "$@" "$a"; done <args.txt
  if out=$(env -i PATH="$PATH" jsonnet "$@" 2>/dev/null); then
    echo "$c ok $(printf %s "$out" | base64 -w0)"
  else
    echo "$c failed"
  fi
done
