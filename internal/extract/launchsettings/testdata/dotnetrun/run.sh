# Runs each case of cases/<id>/ (case.json naming the profile, root/ the
# project's files) with dotnet run --launch-profile and prints the
# environment Program.cs dumps, as R <id> {"keys": ...}, or NORUN <id>, and
# each line dotnet run printed besides, as # <id>: ... In a pod:
#   scripts/run-in-pod.sh --image mcr.microsoft.com/dotnet/sdk:10.0.404 --memory 2Gi --cpu 2 --copy <dir> -- sh /work/run.sh
set -u
export DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1 HOME=/tmp/home
mkdir -p /tmp/home /tmp/app
cp /work/app/* /tmp/app/
cd /tmp/app
dotnet build -c Release >/tmp/build.log 2>&1 || { tail -40 /tmp/build.log; exit 1; }
dotnet --version | sed 's/^/# sdk /'
dotnet --list-runtimes | sed 's/^/# /'
clean() { env -i PATH="$PATH" HOME=/tmp/home DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1 DOTNET_hostBuilder__reloadConfigOnChange=false "$@"; }
for c in /work/cases/*/; do
  id=$(basename "$c")
  if grep -q '"mode": "env"' "$c/case.json"; then
    e=$(sed -n 's/.*"env": "\([^"]*\)".*/\1/p' "$c/case.json")
    out=$(cd "$c/root" && clean ASPNETCORE_ENVIRONMENT="$e" dotnet /tmp/app/bin/Release/net10.0/Probe.dll 2>&1)
  else
    p=$(sed -n 's/.*"profile": "\([^"]*\)".*/\1/p' "$c/case.json")
    rm -rf /tmp/app/Properties /tmp/app/appsettings*.json
    cp -r "$c/root/." /tmp/app/
    if [ -n "$p" ]; then out=$(clean dotnet run --no-build -c Release --launch-profile "$p" 2>&1)
    else out=$(clean dotnet run --no-build -c Release 2>&1); fi
  fi
  line=$(printf '%s\n' "$out" | grep '^PROBE:' | head -1)
  if [ -n "$line" ]; then printf '%s\n' "$line" | sed "s/^PROBE:/R $id /"; else printf 'NORUN %s %s\n' "$id" "$(printf '%s' "$out" | tr '\n' ' ' | head -c 1500)"; fi
  printf '%s\n' "$out" | grep -v '^PROBE:' | head -3 | sed "s/^/# $id: /"
done
