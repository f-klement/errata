package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "openapi", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the API's server URL is the one the ingress
// serves, and the operation the router names is the one the spec's path
// item, which a $ref brings in from another file, declares.
const config = `checks:
  - id: base-url
    reason: clients call the URL the ingress serves
    scope: repo
    extract:
      spec: {openapi: {files: [api/openapi.yaml, api/paths/pets.yaml], select: server_urls}}
      ingress: {yaml: {file: deploy/ingress.yaml, path: url}}
    agree: [spec, ingress]
  - id: operation
    reason: the router dispatches the operation the spec declares
    scope: repo
    extract:
      spec: {openapi: {files: [api/openapi.yaml, api/paths/pets.yaml], path: "paths['/pets'].get.operationId"}}
      router: {yaml: {file: router.yaml, path: list}}
    agree: [spec, router]
`

// spec is the API's document, whose one path comes through a $ref.
const spec = "openapi: 3.1.0\ninfo: {title: t, version: v}\nservers:\n  - url: https://{host}/v1\n    variables:\n      host: {default: api.example.com}\npaths:\n  /pets:\n    $ref: 'paths/pets.yaml'\n"

// pets is the path item the $ref names.
const pets = "get:\n  summary: list\n  operationId: listPets\n"

// files are the repository's files, the rules holding.
func files() map[string]string {
	return map[string]string{
		"api/openapi.yaml": spec, "api/paths/pets.yaml": pets,
		"deploy/ingress.yaml": "url: https://api.example.com/v1\n", "router.yaml": "list: listPets\n",
	}
}

// errata runs the built plugin from the lock's pin in a repository: the
// server's URL with its variable's default put in agrees with the
// ingress, and the operationId read through the $ref with the router.
// When they differ, the rule fails naming the line the value is written
// on, in the file the $ref names. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; arrive keeping the $ref's
// place, which named api/openapi.yaml:9.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	f := files()
	code, out := plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f["router.yaml"] = "list: showPets\n"
	f["deploy/ingress.yaml"] = "url: https://api.example.com/v2\n"
	code, out = plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, `"listPets" at api/paths/pets.yaml:3`) || !strings.Contains(out, `"https://api.example.com/v1" at api/openapi.yaml:4`) {
		t.Fatalf("exit %d, want 1 naming api/paths/pets.yaml:3 and api/openapi.yaml:4:\n%s", code, out)
	}
}

// A $ref to a file the entry does not list, and a file that does not
// parse, make the rule unknown with the plugin's message naming the file
// and the line. Planted break: target naming no file to add.
func TestARefTheEntryDoesNotListMakesTheRuleUnknown(t *testing.T) {
	f := files()
	f["errata.yaml"] = strings.ReplaceAll(config, "files: [api/openapi.yaml, api/paths/pets.yaml]", "file: api/openapi.yaml")
	code, out := plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `api/openapi.yaml:9: the $ref \"paths/pets.yaml\" names api/paths/pets.yaml, which the entry's files do not hold; add it to files`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/openapi.yaml:9:\n%s", code, out)
	}
	f = files()
	f["api/paths/pets.yaml"] = pets + "get: {}\n"
	code, out = plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `api/paths/pets.yaml:4: the key \"get\" is repeated`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/paths/pets.yaml:4:\n%s", code, out)
	}
}
