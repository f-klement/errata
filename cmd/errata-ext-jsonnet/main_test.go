package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "jsonnet", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline): go-jsonnet
// links os and path/filepath, which the plugin's guards keep it from
// reaching (ADR 0042).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the replicas a Jsonnet environment computes
// from a vendored library and its own argument are the chart's, and the
// API's image a list holds is the Compose file's.
const config = `checks:
  - id: replicas
    reason: the Jsonnet environment runs as many replicas as the chart
    scope: repo
    extract:
      env:
        jsonnet:
          file: environments/prod/main.jsonnet
          path: deployment.spec.replicas
          jpath: [vendor, lib]
          tla: {cluster: prod}
          ext_vars: {region: eu}
      chart: {yaml: {file: values.yaml, path: replicas}}
    agree: [env, chart]
  - id: image
    reason: the environment runs the image Compose builds
    scope: repo
    extract:
      env:
        jsonnet:
          file: environments/prod/main.jsonnet
          path: "deployment.spec.containers[?@.name == 'api'].image"
          jpath: [vendor, lib]
          tla: {cluster: prod}
          ext_vars: {region: eu}
      compose: {yaml: {file: values.yaml, path: image}}
    agree: [env, compose]
`

// files are the repository's files: an environment that imports a
// library through lib, which -J searches after vendor.
func files(values string) map[string]string {
	return map[string]string{
		"environments/prod/main.jsonnet": "local k = import 'k.libsonnet';\n" +
			"function(cluster)\n" +
			"  k.deployment('api', 'api:1.4') + {\n" +
			"    deployment+: { spec+: { replicas: if cluster == 'prod' then 3 else 1 } },\n" +
			"    region: std.extVar('region'),\n" +
			"  }\n",
		"lib/k.libsonnet": "{\n  deployment(name, image):: {\n    deployment: { spec: { containers: [{ name: name, image: image }], replicas: 1 } },\n  },\n}\n",
		"values.yaml":     values,
	}
}

// errata runs the built plugin from the lock's pin in a repository, and
// its searches send the library the -J directory holds, so both rules
// hold when the chart agrees with what the environment evaluates to, and
// the first fails naming the field that computes the replicas when it
// does not. Planted break: describe declaring no searches, which left lib
// unsent and both rules unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, files("replicas: 3\nimage: api:1.4\n")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, files("replicas: 2\nimage: api:1.4\n")))
	if code != cli.ExitErrata || !strings.Contains(out, "environments/prod/main.jsonnet:4") || !strings.Contains(out, "FALSE replicas") {
		t.Fatalf("exit %d, want 1 naming environments/prod/main.jsonnet:4:\n%s", code, out)
	}
}

// An import of a file errata did not look for makes the rule unknown,
// naming what to add to imports. Planted break: resolve passing over a
// candidate errata did not look for, which read lib/x/k.libsonnet.
func TestAnImportErrataDidNotLookForIsUnknown(t *testing.T) {
	fs := files("replicas: 3\nimage: api:1.4\n")
	fs["environments/prod/main.jsonnet"] = strings.Replace(fs["environments/prod/main.jsonnet"], "'k.libsonnet'", "'x/k.libsonnet'", 1)
	fs["lib/x/k.libsonnet"] = fs["lib/k.libsonnet"]
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN replicas") || !strings.Contains(out, "add environments/prod/x/k.libsonnet or environments/prod/x/*.libsonnet to imports") {
		t.Fatalf("exit %d, want 1 with replicas unknown, naming what to add:\n%s", code, out)
	}
}

// A -J directory that is a file fails the import, as it fails the
// command, though a -J directory jsonnet tries after it holds the
// library: errata's search names lib in the request's not_dirs, and the
// plugin reads the import as jsonnet does. Planted break: the host
// leaving not_dirs out of the request, which read vendor's library and
// held both rules.
func TestAJpathDirectoryThatIsAFileFailsTheImport(t *testing.T) {
	fs := files("replicas: 3\nimage: api:1.4\n")
	fs["vendor/k.libsonnet"] = fs["lib/k.libsonnet"]
	delete(fs, "lib/k.libsonnet")
	fs["lib"] = "not a directory\n"
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN replicas") || !strings.Contains(out, "it runs through lib, which is no directory, and jsonnet fails on such a path") {
		t.Fatalf("exit %d, want 1 with replicas unknown, naming lib:\n%s", code, out)
	}
}
