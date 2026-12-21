package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "webserver", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the port the API's nginx server listens on,
// which a file nginx.conf includes through its absolute path sets, is the
// one the Compose file publishes; and the HAProxy backend's connect
// timeout, which its defaults section sets, is the documented one.
const config = `checks:
  - id: api-port
    reason: nginx listens where Compose publishes
    scope: repo
    extract:
      nginx:
        webserver:
          file: deploy/nginx.conf
          format: nginx
          path: "http.server[?@.server_name == 'api.example.com'].listen[0]"
          includes: [deploy/conf.d/*.conf]
          mounts: {/etc/nginx: deploy}
      compose: {yaml: {file: compose.yaml, path: port}}
    agree: [nginx, compose]
  - id: connect-timeout
    reason: HAProxy's backend times out as documented
    scope: repo
    extract:
      haproxy: {webserver: {file: haproxy.cfg, format: haproxy, path: "backend('api').timeout('connect')[1]"}}
      doc: {yaml: {file: compose.yaml, path: timeout}}
    agree: [haproxy, doc]
`

// errata runs the built plugin from the lock's pin in a repository, and
// its search sends the files the include's pattern matches, so the
// listen a mounted include sets reaches the check at that file's line,
// and the timeout a backend inherits reaches it at the defaults line.
// Both rules hold when Compose agrees, and the first fails naming
// deploy/conf.d/api.conf:3 when it does not. Planted breaks: Version
// left at its default, which the lock's 0.1.0 refused; describe
// declaring no searches, which made the include unsent and the rule
// unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"deploy/nginx.conf":      "events {}\nhttp {\n  include /etc/nginx/conf.d/*.conf;\n}\n",
		"deploy/conf.d/api.conf": "server {\n  server_name api.example.com;\n  listen 8443 ssl;\n}\n",
		"deploy/conf.d/www.conf": "server {\n  server_name www.example.com;\n  listen 80;\n}\n",
		"haproxy.cfg":            "defaults\n  timeout connect 5s\nbackend api\n  server a 10.0.0.1:80\n",
		"compose.yaml":           "port: 8443\ntimeout: 5s\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["compose.yaml"] = "port: 443\ntimeout: 5s\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "deploy/conf.d/api.conf:3") {
		t.Fatalf("exit %d, want 1 naming deploy/conf.d/api.conf:3:\n%s", code, out)
	}
}

// A value nginx computes reaches the report as not literal, so the rule
// is unknown and names where the variable stands. Planted break:
// token.value dropping NotLiteral, which compared $port to 8443.
func TestAVariableReachesTheReportAsNotLiteral(t *testing.T) {
	files := map[string]string{
		"deploy/nginx.conf":      "http {\n  include /etc/nginx/conf.d/*.conf;\n}\n",
		"deploy/conf.d/api.conf": "server {\n  server_name api.example.com;\n  listen $port;\n}\n",
		"haproxy.cfg":            "defaults\n  timeout connect 5s\nbackend api\n",
		"compose.yaml":           "port: 8443\ntimeout: 5s\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN api-port") || !strings.Contains(out, "deploy/conf.d/api.conf:3") {
		t.Fatalf("exit %d, want 1 with api-port unknown at deploy/conf.d/api.conf:3:\n%s", code, out)
	}
}
