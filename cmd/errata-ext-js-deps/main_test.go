package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "js-deps", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the range of zod a pnpm workspace's package
// takes from its catalog is the range the Deno service imports.
const config = `checks:
  - id: zod-range
    reason: the web package and the Deno service take zod from one range
    scope: repo
    extract:
      web: {js-deps: {name: zod, files: [web/package.json, pnpm-workspace.yaml]}}
      svc: {js-deps: {name: zod, files: [svc/deno.json]}}
    agree: [web, svc]
`

const (
	pkg       = `{"name": "web", "dependencies": {"zod": "catalog:"}}` + "\n"
	workspace = "packages: [web]\ncatalog:\n  zod: ^3.22.0\n"
	deno      = `{"imports": {"zod": "npm:zod@^3.22.0"}}` + "\n"
)

// errata runs the built plugin from the lock's pin, and the rule follows
// the fixture: it holds when the catalog and the import agree, fails
// naming the catalog's line when they do not, and is unknown when the
// package.json names a catalog the workspace file does not define.
// Planted breaks: Version left at its default, which the lock's 0.1.0
// refused; catalogRef placing the range at the package.json's line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"web/package.json": pkg, "pnpm-workspace.yaml": workspace, "svc/deno.json": deno}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["pnpm-workspace.yaml"] = strings.Replace(workspace, "^3.22.0", "^3.21.0", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || strings.Count(out, "pnpm-workspace.yaml:3") < 2 || !strings.Contains(out, "^3.21.0") {
		t.Fatalf("exit %d, want 1 naming pnpm-workspace.yaml:3 twice, the catalog and the package.json's range, and ^3.21.0:\n%s", code, out)
	}
	files["web/package.json"] = strings.Replace(pkg, "catalog:", "catalog:next", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "1 unknown") || !strings.Contains(out, `web/package.json:1: the catalog \"next\"`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at web/package.json:1:\n%s", code, out)
	}
}
