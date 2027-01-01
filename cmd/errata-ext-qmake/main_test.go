package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "qmake", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the VERSION the project and the file it includes
// set is the one the release notes name.
const config = `checks:
  - id: package-version
    reason: the qmake project and the release notes name one version
    scope: repo
    extract:
      qmake: {qmake: {files: [app.pro, version.pri], variable: VERSION}}
      notes: {yaml: {file: release.yaml, path: version}}
    agree: [qmake, notes]
`

const appPro = "TEMPLATE = app\nQT += widgets\ninclude(version.pri)\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the VERSION the
// included file sets: it holds when the version is the notes', and fails
// naming the .pri and its line when it is not.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"app.pro": appPro, "version.pri": "# the release\nVERSION = 1.2.3\n", "release.yaml": "version: 1.2.3\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["release.yaml"] = "version: 1.2.4\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "version.pri:2") || !strings.Contains(out, "1.2.3") {
		t.Fatalf("exit %d, want 1 naming version.pri:2 and 1.2.3:\n%s", code, out)
	}
}

// A VERSION a scope sets is not literal, and the rule is unknown. Planted
// break: a scope's assignment read as unconditional.
func TestAVersionAScopeSetsMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"app.pro": appPro, "version.pri": "unix: VERSION = 1.2.3\n", "release.yaml": "version: 1.2.3\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
}
