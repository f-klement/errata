package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "make", Versioned: "github.com/f-klement/errata/internal/ext/makefile", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the Go the Makefile builds with, which an
// included file sets, is the one CI runs, and the Makefile's test target
// runs the go test CI runs.
const config = `checks:
  - id: go-version
    reason: CI and make build with the same Go
    scope: repo
    extract:
      make: {make: {file: Makefile, variable: GO_VERSION, includes: [mk/*.mk]}}
      ci: {yaml: {file: ci.yaml, path: go}}
    agree: [make, ci]
  - id: test-races
    reason: make test runs what CI runs
    scope: repo
    extract:
      recipe: {make: {file: Makefile, target: test, recipe: '^go test', includes: [mk/*.mk]}}
      want: {yaml: {file: ci.yaml, path: test}}
    agree: [recipe, want]
`

// errata runs the built plugin from the lock's pin in a repository, and
// its search sends the Makefile and the files the spec's includes match,
// so a variable an included file sets reaches the check at that file's
// line; a recipe line reaches it as make runs it. Both rules hold when CI
// agrees, and the first fails naming
// mk/go.mk:2 when it does not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; build searching no includes,
// which made GO_VERSION unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"Makefile":  "include mk/go.mk\n\ntest:\n\tgo test -race ./...\n",
		"mk/go.mk":  "# the Go to build with\nGO_VERSION := 1.27.2\n",
		"ci.yaml":   "go: 1.27.2\ntest: go test -race ./...\n",
		"README.md": "GO_VERSION := 1.0\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["ci.yaml"] = "go: 1.28.0\ntest: go test -race ./...\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "mk/go.mk:2") {
		t.Fatalf("exit %d, want 1 naming mk/go.mk:2:\n%s", code, out)
	}
}

// A value make may resolve otherwise reaches the report as not literal,
// naming why: ?= keeps what the environment sets, so the rule is unknown.
// Planted break: wireValue dropping the condition, which left the report
// no reason.
func TestWhatMakeMayResolveOtherwiseReachesTheReport(t *testing.T) {
	files := map[string]string{
		"Makefile": "GO_VERSION ?= 1.27.2\ntest:\n\tgo test -race ./...\n",
		"ci.yaml":  "go: 1.27.2\ntest: go test -race ./...\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN go-version") || !strings.Contains(out, `at Makefile:1 when "unless the environment`) || strings.Contains(out, "test-races") {
		t.Fatalf("exit %d, want 1 with go-version unknown at Makefile:1 and test-races holding:\n%s", code, out)
	}
}
