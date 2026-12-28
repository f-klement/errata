# Asks opa 1.23.3 about each case gen.go wrote under $1, and prints one
# answer a line: "<case> <parsed|unparsed> <checked|unchecked> ok <base64
# of the output>" or "<case> <parsed|unparsed> <checked|unchecked>
# failed". After a failed answer, a line "<case> rule <rule> ok <base64>"
# or "<case> rule <rule> failed" for each rule the case defines. gen.go's
# header says how to run it. parsed is whether opa parse reads the
# module, and checked whether opa check accepts it; the output is the
# value of data that opa eval prints with no input, in the case's syntax,
# the arguments args.txt holds, or of [data.gen.<rule>] when data fails
# as a whole, as it does when one rule produces conflicting values: the
# array keeps a string's quotes, which raw drops, and is empty output for
# a rule opa leaves undefined.
set -u
dir=$1
opa version | head -1 >&2

for c in $(ls "$dir" | sort -n); do
  cd "$dir/$c" || exit 1
  args=$(cat args.txt)
  if opa parse $args policy.rego >/dev/null 2>&1; then p=parsed; else p=unparsed; fi
  if opa check $args policy.rego >/dev/null 2>&1; then k=checked; else k=unchecked; fi
  if out=$(opa eval $args --format raw -d policy.rego data 2>&1); then
    echo "$c $p $k ok $(printf %s "$out" | base64 | tr -d '\n')"
    continue
  fi
  echo "$c $p $k failed"
  [ "$k" = checked ] || continue
  for r in $(cat rules.txt); do
    if out=$(opa eval $args --format raw -d policy.rego "[data.gen.$r]" 2>&1); then
      echo "$c rule $r ok $(printf %s "$out" | base64 | tr -d '\n')"
    else
      echo "$c rule $r failed"
    fi
  done
done
