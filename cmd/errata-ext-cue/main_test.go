package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "cue", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline):
// cuelang.org/go's loader links os and a registry client, which the
// plugin's guards keep it from reaching (ADR 0044).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the replicas a CUE package computes from a
// library package of its module and a tag are the chart's, and the API's
// image a list holds is the Compose file's.
const config = `checks:
  - id: replicas
    reason: the CUE environment runs as many replicas as the chart
    scope: repo
    extract:
      env:
        cue:
          file: deploy/prod/main.cue
          path: deployment.spec.replicas
          tags: [cluster=prod]
          imports: [deploy/lib]
      chart: {yaml: {file: values.yaml, path: replicas}}
    agree: [env, chart]
  - id: image
    reason: the environment runs the image Compose builds
    scope: repo
    extract:
      env:
        cue:
          file: deploy/prod/main.cue
          path: "deployment.spec.containers[?@.name == 'api'].image"
          tags: [cluster=prod]
          imports: [deploy/lib]
      compose: {yaml: {file: values.yaml, path: image}}
    agree: [env, compose]
`

// files are the repository's files: a module in deploy whose prod package
// imports a library package of the module and reads a tag.
func files(values string) map[string]string {
	return map[string]string{
		"deploy/cue.mod/module.cue": "module: \"example.com/deploy\"\nlanguage: version: \"v0.18.0\"\n",
		"deploy/prod/main.cue": "package prod\n\n" +
			"import \"example.com/deploy/lib\"\n\n" +
			"cluster: *\"dev\" | string @tag(cluster)\n" +
			"deployment: lib.#Deployment & {\n" +
			"\tspec: replicas: [if cluster == \"prod\" {3}, 1][0]\n" +
			"\tspec: containers: [{name: \"api\", image: \"api:1.4\"}]\n" +
			"}\n",
		"deploy/lib/lib.cue": "package lib\n\n#Deployment: {\n\tspec: replicas: int\n\tspec: containers: [...{name: string, image: string}]\n}\n",
		"values.yaml":        values,
	}
}

// errata runs the built plugin from the lock's pin in a repository, and
// its searches send the module's file and the library package imports
// names, so both rules hold when the chart agrees with what the package
// evaluates to, and the first fails naming the field that computes the
// replicas when it does not. Planted break: describe declaring no
// searches, which left the module and the library unsent and both rules
// unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, files("replicas: 3\nimage: api:1.4\n")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, files("replicas: 2\nimage: api:1.4\n")))
	if code != cli.ExitErrata || !strings.Contains(out, "deploy/prod/main.cue:7") || !strings.Contains(out, "FALSE replicas") {
		t.Fatalf("exit %d, want 1 naming deploy/prod/main.cue:7:\n%s", code, out)
	}
}

// An import of a package whose directory imports does not name makes the
// rule unknown, naming what to add. Planted break: lookedFor taking a
// path errata did not look at as missing, which failed on a missing
// package instead.
func TestAnImportErrataDidNotLookForIsUnknown(t *testing.T) {
	fs := files("replicas: 3\nimage: api:1.4\n")
	fs["errata.yaml"] = strings.ReplaceAll(config, "imports: [deploy/lib]", "imports: []")
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN replicas") || !strings.Contains(out, "add deploy/lib to imports") {
		t.Fatalf("exit %d, want 1 with replicas unknown, naming what to add:\n%s", code, out)
	}
}

// A cue.mod that is a file is the module's root to the cue command, which
// then reads the package's files up to it: errata's search names it in
// not_dirs, and the plugin reads the replicas a file there sets. Planted
// break: the host leaving not_dirs out of the request, which read the
// package as one outside any module and found no replicas.
func TestACueModThatIsAFileIsTheModulesRoot(t *testing.T) {
	fs := map[string]string{
		"deploy/cue.mod":       "module: \"example.com/deploy\"\n",
		"deploy/top.cue":       "package prod\n\nreplicas: 3\n",
		"deploy/prod/main.cue": "package prod\n\nname: \"api\"\n",
		"values.yaml":          "replicas: 3\n",
		"errata.yaml": `checks:
  - id: replicas
    reason: the CUE package sets the chart's replicas
    scope: repo
    extract:
      env: {cue: {file: deploy/prod/main.cue, path: replicas}}
      chart: {yaml: {file: values.yaml, path: replicas}}
    agree: [env, chart]
`,
	}
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
}

// A cue.mod with no module.cue in the entry's directory is the module's
// root to the cue command, which then has no import to make. errata's
// walk stops there, so the module file the walk of imports sends never
// names itself through the entry's walk, and the rules are unknown rather
// than read through the module above. The first test's pass shows that
// errata names the module file when the entry's walk reaches it. Planted
// break: checkRoot passing a root with a module file.
func TestACueModWithoutAModuleFileStopsTheModule(t *testing.T) {
	fs := files("replicas: 3\nimage: api:1.4\n")
	fs["deploy/prod/cue.mod/README"] = "no module here\n"
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN replicas") || !strings.Contains(out, "stopped below the module's root deploy, whose cue.mod/module.cue it did not reach") {
		t.Fatalf("exit %d, want 1 with replicas unknown, naming where the walk stopped:\n%s", code, out)
	}
}
