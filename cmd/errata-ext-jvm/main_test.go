package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "jvm"}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: Spring Boot serves on the chart's port under
// the prod profile, and Logback's root logger logs at INFO.
const config = `checks:
  - id: port
    reason: the service listens on the port the chart exposes
    scope: repo
    extract:
      port: {jvm: {tool: spring, key: server.port, profiles: [prod]}}
      chart: {yaml: {file: chart.yaml, path: port}}
    agree: [port, chart]
  - id: level
    reason: production logs at INFO
    scope: repo
    extract:
      level: {jvm: {tool: logback, key: ROOT, select: level}}
    assert: level == ["INFO"]
`

var app = map[string]string{
	"errata.yaml":                        config,
	"chart.yaml":                         "port: 8443\n",
	"src/main/resources/application.yml": "server:\n  port: 8080\n",
	"src/main/resources/application-prod.properties": "server.port=8443\n",
	"src/main/resources/logback.xml":                 "<configuration>\n<root level=\"info\"/>\n</configuration>\n",
}

func with(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range app {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rule holds while the prod profile's file sets the chart's port, and
// fails naming the file and line of the profile's value when it does not.
// Planted break: Version left at its default, which the lock's 0.1.0
// refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, app)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"src/main/resources/config/application-prod.yml": "\nserver.port: 9000\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, "src/main/resources/config/application-prod.yml:2") || !strings.Contains(out, "9000") {
		t.Fatalf("exit %d, want 1 naming config/application-prod.yml:2 and 9000:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, naming the file and
// line, and so does a value an environment variable decides. Planted
// break: a placeholder's default taken as its value.
func TestWhatErrataCannotSeeMakesTheRuleUnknown(t *testing.T) {
	for file, c := range map[string][2]string{
		"src/main/resources/logback.xml":                 {"<configuration>\n<root level=\"info\">\n</configuration>\n", "src/main/resources/logback.xml:"},
		"src/main/resources/application-prod.properties": {"server.port=${PORT:8443}\n", "not literal"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: c[0]})))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, c[1]) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", file, code, c[1], out)
		}
	}
}

// A dir outside the repository is refused when the entry loads.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := strings.Replace(config, "profiles: [prod]}", "profiles: [prod], dir: ../x}", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": outside})))
	if code != cli.ExitUsage || !strings.Contains(out, "below the root") {
		t.Fatalf("exit %d, want 2 naming the dir outside the repository:\n%s", code, out)
	}
}
