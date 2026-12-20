package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "alertmanager", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: a critical alert reaches the on-call receiver,
// whatever other route it reaches too.
const config = `checks:
  - id: critical-pages-oncall
    reason: a critical alert must page the person on call
    scope: repo
    extract:
      critical: {alertmanager: {file: alertmanager.yml, route: {severity: critical}, key: receiver}}
    assert: "'oncall' in critical"
`

const alertmanagerYML = `route:
  receiver: default
  routes:
    - matchers: [severity="critical"]
      receiver: oncall
      continue: true
    - match_re:
        severity: critical|warning
      receiver: audit
receivers:
  - name: default
  - name: oncall
  - name: audit
`

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the route Alertmanager
// picks: the critical route, and the next one past its continue. The rule
// fails when the critical route's matcher no longer holds. Planted
// breaks: Version left at its default, which the lock's 0.1.0 refused;
// match stopping at a child with continue, which left the audit route
// out of the second check.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"alertmanager.yml": alertmanagerYML}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, `"'oncall' in critical"`, `"same_set(critical, ['oncall', 'audit'])"`, 1)
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("both routes: exit %d, want 0:\n%s", code, out)
	}
	files["errata.yaml"] = config
	files["alertmanager.yml"] = strings.Replace(alertmanagerYML, `severity="critical"`, `severity="crit"`, 1)
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "critical-pages-oncall") || !strings.Contains(out, "the expression is false") {
		t.Fatalf("exit %d, want 1 with the rule failing:\n%s", code, out)
	}
}

// ready is the ready-made rule docs/reference.md gives for a
// configuration: every receiver a route names exists.
const ready = `checks:
  - id: route-receivers-exist
    reason: Alertmanager refuses a configuration whose route names a receiver it does not define
    scope: repo
    extract:
      named: {alertmanager: {file: alertmanager.yml, names: route_receivers}}
      defined: {alertmanager: {file: alertmanager.yml, names: receivers}}
    assert: subset(named, defined)
`

// The ready-made rule holds when every receiver a route names exists, and
// fails on a route that names one that does not. Planted break:
// routeReceivers leaving out the routes below the root.
func TestTheReadyMadeRuleHolds(t *testing.T) {
	files := map[string]string{"errata.yaml": ready, "alertmanager.yml": alertmanagerYML}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["alertmanager.yml"] = strings.Replace(alertmanagerYML, "receiver: audit", "receiver: audits", 1)
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "route-receivers-exist") || !strings.Contains(out, "the expression is false") {
		t.Fatalf("exit %d, want the rule to fail:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: routeTree passing
// a root with no receiver, which held the rule on the default route.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"alertmanager.yml": strings.Replace(alertmanagerYML, "  receiver: default\n", "  group_by: [alertname]\n", 1)}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "alertmanager.yml:2: the root route names no receiver") {
		t.Fatalf("exit %d, want 1 with the rule unknown at alertmanager.yml:2:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "alertmanager.yml")
	plugintest.Write(t, outside, alertmanagerYML, 0o644)
	files := map[string]string{"errata.yaml": strings.Replace(config, "file: alertmanager.yml", "file: ../alertmanager.yml", 1)}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{})
	if err := os.Symlink(outside, filepath.Join(root, "alertmanager.yml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
