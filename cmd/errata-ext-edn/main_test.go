package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "edn", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the Clojure version deps.edn names is the one the
// CI image carries.
const config = `checks:
  - id: clojure-version
    reason: deps.edn builds with the Clojure the CI image carries
    scope: repo
    extract:
      deps: {edn: {file: deps.edn, path: ":deps['org.clojure/clojure'].:mvn/version"}}
      image: {yaml: {file: ci.yaml, path: clojure}}
    agree: [deps, image]
`

const deps = `{:paths ["src"]
 :deps {org.clojure/clojure {:mvn/version "1.12.0"}}}
`

// errata runs the built plugin from the lock's pin, and the rule follows
// the fixture: it holds when deps.edn names the image's version, and fails
// naming deps.edn's line when it does not; a reader conditional makes the
// rule unknown, naming the line. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; dispatch reading #? as a tag.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	ci := "clojure: 1.12.0\n"
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"deps.edn": deps, "ci.yaml": ci}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"deps.edn": strings.Replace(deps, "1.12.0", "1.11.4", 1), "ci.yaml": ci}))
	if code != cli.ExitErrata || !strings.Contains(out, "deps.edn:2") || !strings.Contains(out, "1.11.4") {
		t.Fatalf("exit %d, want 1 naming deps.edn:2 and 1.11.4:\n%s", code, out)
	}
	cond := strings.Replace(deps, `"1.12.0"`, `#?(:clj "1.12.0")`, 1)
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"deps.edn": cond, "ci.yaml": ci}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "deps.edn:2: #? opens a reader conditional") {
		t.Fatalf("exit %d, want 1 with the rule unknown at deps.edn:2:\n%s", code, out)
	}
}
