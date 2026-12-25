package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "helmfile"}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version of the web release in helmfile.yaml,
// in each file of helmfile.d and in the .gotmpl state is the one the lock
// names, and so is the chart version the dependency kind reads in
// helmfile.d, where no base may change it.
const config = `checks:
  - id: version
    reason: every state deploys the chart version the lock names
    scope: repo
    extract:
      state: {helmfile: {files: [helmfile.yaml, envs/base.yaml], context: [envs/base.yaml], release: web, field: version}}
      dir: {helmfile: {files: ["helmfile.d/*.yaml"], release: web, field: version}}
      gotmpl: {helmfile: {file: deploy/helmfile.yaml.gotmpl, release: web, field: version}}
      dependency: {dependency: {name: nginx, files: [helmfile.d/00-web.yaml]}}
      locked: {yaml: {file: lock.yaml, path: version}}
    agree: [state, dir, gotmpl, dependency, locked]
`

// states are the files each entry reads, deploying version 1.2.3.
var states = map[string]string{
	"helmfile.yaml":               "bases:\n  - envs/base.yaml\nrepositories:\n  - name: bitnami\n    url: https://charts.bitnami.com/bitnami\nreleases:\n  - name: web\n    chart: bitnami/nginx\n    version: 1.2.3\n",
	"envs/base.yaml":              "environments:\n  default:\n    values:\n      - default.yaml\n",
	"helmfile.d/00-web.yaml":      "releases:\n  - name: web\n    chart: bitnami/nginx\n    version: 1.2.3\n",
	"helmfile.d/10-db.yaml":       "releases:\n  - name: db\n    chart: bitnami/postgresql\n    version: 16.0.0\n",
	"deploy/helmfile.yaml.gotmpl": "releases:\n  - name: web\n    chart: bitnami/nginx\n    version: 1.2.3\n    namespace: {{ .Environment.Name | quote }}\n",
	"lock.yaml":                   "version: 1.2.3\n",
}

// with is states with the files given replacing theirs.
func with(files map[string]string) map[string]string {
	out := map[string]string{"errata.yaml": config}
	for name, text := range states {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rule holds while each state deploys the version the lock names, and
// fails naming the file and line of the one that does not. Planted break:
// Version left at its default, which the lock's 0.1.0 refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for file, line := range map[string]string{
		"helmfile.yaml":               "helmfile.yaml:9",
		"helmfile.d/00-web.yaml":      "helmfile.d/00-web.yaml:4",
		"deploy/helmfile.yaml.gotmpl": "deploy/helmfile.yaml.gotmpl:4",
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: strings.Replace(states[file], "1.2.3", "1.2.4", 1)})))
		if code != cli.ExitErrata || !strings.Contains(out, line) || !strings.Contains(out, "1.2.4") {
			t.Errorf("%s: exit %d, want 1 naming %s and 1.2.4:\n%s", file, code, line, out)
		}
	}
}

// A file Helmfile would refuse makes the rule unknown, with the plugin's
// message naming the file and line, and so does a base the entry does not
// send and a version the template computes. Planted break: checkStruct
// passing a key Helmfile does not know.
func TestAFileHelmfileRefusesMakesTheRuleUnknown(t *testing.T) {
	for file, c := range map[string][2]string{
		"helmfile.d/00-web.yaml":      {strings.Replace(states["helmfile.d/00-web.yaml"], "version:", "versio:", 1), `helmfile.d/00-web.yaml:4: releases[0] has the key`},
		"helmfile.yaml":               {strings.Replace(states["helmfile.yaml"], "envs/base.yaml", "envs/other.yaml", 1), "it reads the base envs/other.yaml, which the entry does not send"},
		"deploy/helmfile.yaml.gotmpl": {strings.Replace(states["deploy/helmfile.yaml.gotmpl"], "1.2.3", "{{ .Values.web }}", 1), "unknown"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(map[string]string{file: c[0]})))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, c[1]) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", file, code, c[1], out)
		}
	}
}

// A base outside the repository is refused, and the plugin is never sent a
// file outside it: a file named with .. does not load, and a base with ..
// makes the rule unknown. Planted break: sent.Name passing a path that
// climbs above the root.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := strings.Replace(config, "{file: deploy/helmfile.yaml.gotmpl,", "{file: ../helmfile.yaml.gotmpl,", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": outside})))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, with(map[string]string{"helmfile.yaml": strings.Replace(states["helmfile.yaml"], "envs/base.yaml", "../../etc/base.yaml", 1)})))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a base with ..: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
