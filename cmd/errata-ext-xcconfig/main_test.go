package main

import (
	"maps"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "xcconfig", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version the Release configuration builds,
// which its xcconfig takes from a shared file and may override in a local
// one that is not committed, is the one the changelog names.
const config = `checks:
  - id: app-version
    reason: the app is built as the version the changelog releases
    scope: repo
    extract:
      built: {xcconfig: {file: Config/Release.xcconfig, setting: MARKETING_VERSION, config: Release, srcroot: ., includes: ["Config/*.xcconfig", "*.xcconfig"]}}
      released: {regex: {file: CHANGELOG.md, pattern: '^## (\S+)'}}
    agree: [built, released]
`

var repo = map[string]string{
	"CHANGELOG.md":            "## 2.4.0\n",
	"Config/Release.xcconfig": "#include \"Shared.xcconfig\"\n#include? \"Local.xcconfig\"\n",
	"Config/Shared.xcconfig":  "MAJOR = 2\nMARKETING_VERSION = $(MAJOR).4.0\nMARKETING_VERSION[config=Debug] = $(MAJOR).4.0-dev\n",
}

// errata runs the built plugin from the lock's pin, and the rule follows
// the fixtures: it holds while the shared file gives the Release version
// the changelog names and no local file is there; it fails naming the
// local file's line once one overrides the version; and it is unknown
// when the shared file takes the version from a setting the files do not
// set.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := maps.Clone(repo)
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["Config/Local.xcconfig"] = "\n\nMARKETING_VERSION = 9.9.9\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "Config/Local.xcconfig:3") || !strings.Contains(out, "9.9.9") {
		t.Fatalf("exit %d, want 1 naming Config/Local.xcconfig:3 and 9.9.9:\n%s", code, out)
	}
	files = maps.Clone(repo)
	files["Config/Shared.xcconfig"] = strings.Replace(repo["Config/Shared.xcconfig"], "MAJOR = 2\n", "", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "MAJOR") {
		t.Fatalf("exit %d, want the rule unknown on $(MAJOR):\n%s", code, out)
	}
}
