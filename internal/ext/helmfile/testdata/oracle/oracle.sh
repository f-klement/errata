# Asks Helmfile v1.9.0 about each case gen.go wrote under $1, and prints
# two answers a case: "<case> list <ok|refused> <base64 of the output>"
# for `helmfile --file <root> list --output json`, and the same for
# `helmfile --file <root> build`; refused with the last of its messages.
# Helmfile runs in the case's directory with an environment of PATH and
# HOME alone, so no HELMFILE_ variable changes its reading. The pod
# fetches helmfile_1.9.0_linux_amd64.tar.gz from Helmfile's GitHub release
# and checks it against helmfile_1.9.0_checksums.txt there, and puts
# helm v3.19.0, checked against its .sha256sum, beside it.
set -u
dir=$1
b64() { base64 -w0; }
for c in $(ls "$dir" | sort -n); do
  cd "$dir/$c" || exit 1
  root=$(cat root.txt)
  for op in list build; do
    if [ "$op" = list ]; then set -- list --output json; else set -- build; fi
    if out=$(env -i PATH="$PATH" HOME="$HOME" helmfile --file "$root" "$@" 2>/tmp/err); then
      echo "$c $op ok $(printf %s "$out" | b64)"
    else
      echo "$c $op refused $(b64 </tmp/err)"
    fi
  done
done
