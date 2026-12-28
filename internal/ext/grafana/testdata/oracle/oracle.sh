# Provisions each case gen.go wrote under $1 into Grafana 12.3.1, one
# instance a case, and prints what Grafana kept, a dashboard also as the
# v1beta1 dashboard API serves it, after its schema migration: a block a case and
# endpoint, "### <case> <endpoint>" and the endpoint's JSON on one line, or
# "### <case> refused" when Grafana did not start with the case's files.
# gen.go's header says how to run it. Each instance starts from a copy of
# one migrated database, with FOO=bar and DOLLAR=$x in its environment.
set -u
dir=$1
base=/tmp/oracle
mkdir -p "$base/plugins" "$base/logs"

# serve starts Grafana on the provisioning of case $1 and waits until it
# answers, printing nothing; it fails when Grafana exits first.
serve() {
  rm -rf "$base/data" && mkdir -p "$base/data"
  [ -f "$base/grafana.db" ] && cp "$base/grafana.db" "$base/data/grafana.db"
  env GF_PATHS_PROVISIONING="$dir/$1/p" GF_PATHS_DATA="$base/data" GF_PATHS_LOGS="$base/logs" \
    GF_PATHS_PLUGINS="$base/plugins" GF_SECURITY_ADMIN_PASSWORD=admin GF_LOG_MODE=console \
    GF_ANALYTICS_REPORTING_ENABLED=false GF_ANALYTICS_CHECK_FOR_UPDATES=false \
    FOO=bar DOLLAR='$x' grafana server --homepath /usr/share/grafana >"$base/log.$1" 2>&1 &
  pid=$!
  for _ in $(seq 1 180); do
    kill -0 "$pid" 2>/dev/null || return 1
    curl -sf http://localhost:3000/api/health >/dev/null && return 0
    sleep 1
  done
  return 1
}

# stop ends the instance and waits for it to exit.
stop() {
  kill "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
}

# The template database: an instance with no provisioning, migrated once.
mkdir -p "$base/empty"
rm -rf "$base/data" && mkdir -p "$base/data"
env GF_PATHS_PROVISIONING="$base/empty" GF_PATHS_DATA="$base/data" GF_PATHS_LOGS="$base/logs" \
  GF_PATHS_PLUGINS="$base/plugins" GF_SECURITY_ADMIN_PASSWORD=admin GF_LOG_MODE=console \
  grafana server --homepath /usr/share/grafana >"$base/log.template" 2>&1 &
pid=$!
for _ in $(seq 1 180); do curl -sf http://localhost:3000/api/health >/dev/null && break; sleep 1; done
stop
cp "$base/data/grafana.db" "$base/grafana.db"

for c in $(ls "$dir" | sort -n); do
  if ! serve "$c"; then
    echo "### $c refused"
    grep -i "level=error" "$base/log.$c" | grep -v "plugin provisioning" | head -3 >&2
    stop
    continue
  fi
  # Dashboards load from their files a moment after the server answers.
  for _ in $(seq 1 30); do
    [ "$(curl -s -u admin:admin "http://localhost:3000/api/search?type=dash-db" | grep -o '"uid"' | wc -l)" -ge 2 ] && break
    sleep 1
  done
  for ep in /api/datasources /api/search /api/folders /api/v1/provisioning/contact-points /api/v1/provisioning/policies /api/v1/provisioning/alert-rules "/api/dashboards/uid/c$c-x0" "/api/dashboards/uid/c$c-x1" \
    "/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/c$c-x0" \
    "/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/c$c-x1"; do
    echo "### $c $ep"
    curl -s -u admin:admin "http://localhost:3000$ep" | tr -d '\n'
    echo
  done
  stop
done
