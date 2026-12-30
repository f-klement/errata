# The sops oracle: in alpine:3.22, sh run.sh in a directory holding keys.txt
# writes sops.tsv. For each text it encrypts a file whose one key is the text
# written plain, and prints the text, ok and the key as sops wrote it or
# sops's error, the decrypted file as JSON, and what sops makes of a file
# it encrypted under the key k whose key was then edited to the text.
set -u
wget -qO sops https://github.com/getsops/sops/releases/download/v3.13.3/sops-v3.13.3.linux.amd64 && chmod +x sops
wget -qO- https://github.com/FiloSottile/age/releases/download/v1.2.1/age-v1.2.1-linux-amd64.tar.gz | tar xz
./age/age-keygen -o key.txt 2>/dev/null
R=$(./age/age-keygen -y key.txt)
export SOPS_AGE_KEY_FILE=key.txt
echo "[\"#sops\", \"$(./sops --disable-version-check --version 2>/dev/null | head -1)\"]"
printf 'k: x\n' > base.yaml
./sops encrypt --age "$R" base.yaml > base.enc.yaml
while IFS= read -r t; do
  [ -n "$t" ] || continue
  printf '%s: x\n' "$t" > p.yaml
  if ./sops encrypt --age "$R" p.yaml > e.yaml 2> err.txt; then
    enc="ok:$(head -1 e.yaml | sed 's/: ENC.*//')"
    dec=$(./sops decrypt --output-type json e.yaml 2>&1 | tr -d '\n ')
  else
    enc="ERROR:$(tr -d '\n' < err.txt | cut -c1-90)"; dec=-
  fi
  # an encrypted file whose key was edited to t by hand
  awk -v t="$t" 'NR==1{sub(/^k:/, t ":")} {print}' base.enc.yaml > h.yaml
  hand=$(./sops decrypt --output-type json h.yaml 2>&1 | tr -d '\n' | cut -c1-90)
  printf '%s\t%s\t%s\t%s\n' "$t" "$enc" "$dec" "$hand"
done < keys.txt
