# Builds Program.cs and asks ASP.NET Core about the cases gen.go wrote,
# printing one answer line for each case. Run it in a pod of
# mcr.microsoft.com/dotnet/sdk:10.0, with this directory and the cases
# copied to /work:
#
#   go run gen.go cases <dir>/cases && cp oracle.sh Oracle.csproj Program.cs <dir>/
#   scripts/run-in-pod.sh --image mcr.microsoft.com/dotnet/sdk:10.0 --memory 2Gi --cpu 2 --timeout 3000 --copy <dir> -- sh /work/oracle.sh >answers.txt
#   go run gen.go merge <dir>/cases answers.txt testdata/oracle/corpus.jsonl
#
# Every run starts from an environment of a few variables alone (env -i),
# so what the pod's environment holds reaches no answer but those few,
# which the merge drops by the baseline case's answer.
set -eu
export DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1 HOME=/tmp/home
mkdir -p /tmp/home /tmp/app
cp /work/Oracle.csproj /work/Program.cs /tmp/app/
cd /tmp/app
dotnet build -c Release >/tmp/build.log 2>&1 || { tail -40 /tmp/build.log >&2; exit 1; }
dotnet --version | sed 's/^/# sdk /'
dotnet --list-runtimes | sed 's/^/# /'
clean() {
	env -i PATH="$PATH" HOME=/tmp/home DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1 DOTNET_hostBuilder__reloadConfigOnChange=false "$@"
}
clean dotnet bin/Release/net10.0/Oracle.dll --cases /work/cases
for c in /work/cases/*/; do
	id=$(basename "$c")
	grep -q '"mode": *"profile"' "$c/case.json" || continue
	profile=$(sed -n 's/.*"profile": *"\([^"]*\)".*/\1/p' "$c/case.json")
	rm -rf /tmp/app/Properties /tmp/app/appsettings*.json
	cp -r "$c/root/." /tmp/app/
	if [ -n "$profile" ]; then
		out=$(clean dotnet run --no-build -c Release --launch-profile "$profile" 2>&1) || true
	else
		out=$(clean dotnet run --no-build -c Release 2>&1) || true
	fi
	line=$(printf '%s\n' "$out" | grep '^ORACLE:' | head -1)
	if [ -n "$line" ]; then
		printf '%s\n' "$line" | sed "s/^ORACLE:- /ORACLE:$id /"
	else
		printf 'NORUN:%s %s\n' "$id" "$(printf '%s' "$out" | tr '\n' ' ' | head -c 2000)"
	fi
	printf '%s\n' "$out" | grep -v '^ORACLE:' | sed "s/^/# $id run: /" | head -5
done
