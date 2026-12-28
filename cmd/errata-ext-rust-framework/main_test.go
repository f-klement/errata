package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "rust-framework", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the port Rocket serves on in release is the one
// the deployment's manifest exposes.
const config = `checks:
  - id: rocket-port
    reason: the release build serves on the port the manifest exposes
    scope: repo
    extract:
      served: {rust-framework: {framework: rocket, dir: api, profile: release, key: port}}
      exposed: {yaml: {file: deploy.yaml, path: port}}
    agree: [served, exposed]
`

// errata runs the built plugin from the lock's pin, sends it the
// Rocket.toml its search finds above the entry's dir, and the rule follows
// the merged profile: it holds when the release port is the manifest's,
// and fails naming the line of the release table that sets it when it is
// not. Planted breaks: Version left at its default, which the lock's 0.1.0
// refused; describe's search without up, which found no Rocket.toml.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	rocket := "[default]\nport = 8000\n\n[release]\nport = 80\n"
	files := map[string]string{"Rocket.toml": rocket, "api/src/main.rs": "fn main() {}\n", "deploy.yaml": "port: 80\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["deploy.yaml"] = "port: 8000\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "Rocket.toml:5") || !strings.Contains(out, "80") {
		t.Fatalf("exit %d, want 1 naming Rocket.toml:5 and 80:\n%s", code, out)
	}
}
