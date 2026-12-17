# Asks just 1.43.1, go-task 3.45.5 and ninja 1.13.2 each query of the cases
# gen.go wrote under $1, and prints one answer a line:
# "<format> <case> <query> <status> [<base64 of the value>]", the status
# refused (the tool refuses the file), expr (just keeps an expression, not
# a string), unset (go-task or just sets nothing), varies (go-task gives
# it differently in five runs) or ok. gen.go's header
# says how to run it; each tool runs in the case's directory with an
# environment of PATH alone.
set -u -o pipefail
dir=$1
b64() { base64 -w0; }

for c in $(ls "$dir/just" | sort -n); do
  cd "$dir/just/$c" || exit 1
  if ! env -i PATH="$PATH" just --dump --dump-format json >/tmp/dump.json 2>/dev/null; then
    while read -r qi what name in; do echo "just $c $qi refused"; done <queries.txt
    continue
  fi
  while read -r qi what name in; do
    case $what in
    var)
      if ! jq -e --arg n "$name" '.assignments | has($n)' /tmp/dump.json >/dev/null; then echo "just $c $qi unset"; continue; fi
      if v=$(env -i PATH="$PATH" just --evaluate "$name" 2>/dev/null && echo x); then echo "just $c $qi ok $(printf %s "${v%x}" | b64)"; else echo "just $c $qi refused"; fi ;;
    param)
      t=$(jq -r --arg r "$in" --arg n "$name" '.recipes[$r].parameters[]? | select(.name == $n) | .default | if . == null then "unset" elif type == "string" then "ok" else "expr" end' /tmp/dump.json)
      case $t in
      ok) echo "just $c $qi ok $(jq -j --arg r "$in" --arg n "$name" '.recipes[$r].parameters[] | select(.name == $n) | .default' /tmp/dump.json | b64)" ;;
      unset|expr) echo "just $c $qi $t" ;;
      *) echo "just $c $qi unset" ;;
      esac ;;
    setting)
      k=$(printf %s "$name" | tr - _)
      v=$(jq -j --arg k "$k" '.settings[$k] | if type == "object" then ([.command] + .arguments | join("\u0000")) elif . == null then "\u0001" else tostring end' /tmp/dump.json)
      if [ "$v" = "$(printf '\001')" ]; then echo "just $c $qi unset"; else echo "just $c $qi ok $(printf %s "$v" | b64)"; fi ;;
    esac
  done <queries.txt
done

for c in $(ls "$dir/task" | sort -n); do
  cd "$dir/task/$c" || exit 1
  : >/tmp/task.out
  while read -r qi what name in; do
    t=$in; [ "$t" = - ] && t=oracle
    if [ ! -e "/tmp/ran.$c.$t" ]; then
      if env -i PATH="$PATH" go-task --silent "$t" 2>/dev/null | sed 's/^\[[^]]*\] //' >"/tmp/out.$c.$t" && [ -s "/tmp/out.$c.$t" ]; then : >"/tmp/ran.$c.$t"; else echo refused >"/tmp/ran.$c.$t"; fi
      # go-task merges sibling includes in an order that varies between
      # runs; four more runs catch a value that changes with it.
      for n in 1 2 3 4; do env -i PATH="$PATH" go-task --silent "$t" 2>/dev/null | sed 's/^\[[^]]*\] //' >"/tmp/out.$c.$t.$n"; done
    fi
    if [ -s "/tmp/ran.$c.$t" ]; then echo "task $c $qi refused"; continue; fi
    key=V; [ "$what" = env ] && key=E
    varies=
    for n in 1 2 3 4; do
      if [ "$(grep "^$key:$name:" "/tmp/out.$c.$t" | head -n1)" != "$(grep "^$key:$name:" "/tmp/out.$c.$t.$n" | head -n1)" ]; then varies=1; fi
    done
    if [ -n "$varies" ]; then echo "task $c $qi varies"; continue; fi
    if [ "$what" = var ]; then
      j=$(grep "^V:$name:" "/tmp/out.$c.$t" | head -n1 | cut -d: -f3 | base64 -d)
      case $j in
      null) echo "task $c $qi unset" ;;
      \"*) echo "task $c $qi ok $(printf %s "$j" | jq -j . | b64)" ;;
      *) echo "task $c $qi ok $(printf %s "$j" | b64)" ;;
      esac
    else
      l=$(grep "^E:$name:" "/tmp/out.$c.$t" | head -n1)
      set=$(printf %s "$l" | cut -d: -f3); val=$(printf %s "$l" | cut -d: -f4)
      if [ "$set" = set ]; then echo "task $c $qi ok $val"; else echo "task $c $qi unset"; fi
    fi
  done <queries.txt
  rm -f /tmp/ran.$c.* /tmp/out.$c.*
done

for c in $(ls "$dir/ninja" | sort -n); do
  cd "$dir/ninja/$c" || exit 1
  while read -r qi what name in; do
    t=$in; [ "$t" = -top ] && t=__oracle_top
    if out=$(ninja -t commands -s "$t" 2>/dev/null); then
      v=${out#@}; v=${v%@}
      echo "ninja $c $qi ok $(printf %s "$v" | b64)"
    else
      echo "ninja $c $qi refused"
    fi
  done <queries.txt
done
