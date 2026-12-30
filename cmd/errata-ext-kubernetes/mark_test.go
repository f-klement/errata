package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
)

// markConfig holds a rule over each idiom that once marked a whole
// template not literal, and one over a value of the Capabilities: the
// claim a helper handed the root in a dict writes, the image and args of
// a Deployment that carries a checksum of its ConfigMap, and the
// Kubernetes version Helm assumes.
const markConfig = `checks:
  - id: claim
    reason: the store mounts its own claim
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: Deployment, name: store}, path: "spec.template.spec.volumes[*].persistentVolumeClaim.claimName"}}
      want: {yaml: {file: want.yaml, path: claim}}
    agree: [rendered, want]
  - id: image
    reason: the api runs the release's image
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: Deployment, name: api}, container: api, path: image}}
      want: {yaml: {file: want.yaml, path: image}}
    agree: [rendered, want]
  - id: args
    reason: the api serves
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: Deployment, name: api}, container: api, path: "args[*]"}}
      want: {yaml: {file: want.yaml, path: args}}
    agree: [rendered, want]
  - id: kube
    reason: the chart is built for the cluster's version
    scope: repo
    extract:
      rendered: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: ConfigMap, name: kube}, path: data.version}}
      want: {yaml: {file: want.yaml, path: version}}
    agree: [rendered, want]
`

// markFiles are a chart with both idioms, and the values markConfig's
// rules want of it.
func markFiles() map[string]string {
	return map[string]string{
		"deploy/web/Chart.yaml":  "apiVersion: v2\nname: web\nversion: 0.1.0\n",
		"deploy/web/values.yaml": "image: web:1.0\nmode: claim\nport: 80\n",
		"deploy/web/templates/_helpers.tpl": `{{- define "web.volume" -}}
{{- if eq .root.Values.mode "host" -}}
hostPath: {path: {{ .path }}}
{{- else -}}
persistentVolumeClaim: {claimName: {{ .claim }}}
{{- end -}}
{{- end -}}
`,
		"deploy/web/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: config}\ndata: {port: {{ .Values.port | quote }}}\n",
		"deploy/web/templates/store.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: store}
spec:
  template:
    spec:
      containers: [{name: store, image: {{ .Values.image }}}]
      volumes:
        - name: data
          {{- include "web.volume" (dict "root" $ "claim" "store-data" "path" "/srv") | nindent 10 }}
`,
		"deploy/web/templates/api.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  template:
    metadata:
      annotations:
        checksum/config: {{ include (print $.Template.BasePath "/config.yaml") . | sha256sum }}
    spec:
      containers: [{name: api, image: {{ .Values.image }}, args: [serve]}]
`,
		"deploy/web/templates/kube.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: kube}\ndata: {version: {{ .Capabilities.KubeVersion.Version | quote }}}\n",
		"want.yaml":                      "claim: store-data\nimage: web:1.0\nargs: serve\nversion: v1.20.0\n",
		"errata.yaml":                    markConfig,
	}
}

// A rule over the claim a helper handed the root writes, or over the
// image and args of a Deployment with a checksum annotation, holds on the
// values the chart renders and fails naming the template where they
// differ, while a rule over the Capabilities stays unknown. Planted
// breaks: a dict that holds the root read as all of it, which made claim
// unknown; a base path left unresolved, which made image and args unknown;
// Capabilities left out of cluster, which made kube false.
func TestARuleReadsWhatAnIdiomDoesNotReach(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, markFiles()))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN kube (repo)") || !strings.Contains(out, "0 errata, 1 unknown. Coverage: ran 4, skipped 0.") {
		t.Errorf("exit %d, want 1 with kube unknown and claim, image and args true:\n%s", code, out)
	}
	f := markFiles()
	f["want.yaml"] = "claim: other\nimage: web:2.0\nargs: run\nversion: v1.20.0\n"
	code, out = plug.Check(t, plug.Repo(t, f))
	for _, want := range []string{"FALSE claim (repo)", `"store-data" at deploy/web/templates/store.yaml (rendered)`, "FALSE image (repo)", `"web:1.0" at deploy/web/templates/api.yaml (rendered)`, "FALSE args (repo)", `"serve" at deploy/web/templates/api.yaml (rendered)`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Errorf("exit %d, want 1 with %s:\n%s", code, want, out)
		}
	}
}

// emptyRules are rules under allow_empty over the chart at deploy/<dir>,
// each read selecting no value: a filter in a container's env, beside the
// value a varying source writes there, under each form that passes on an
// empty list; a path below the marked annotation; a field of the object
// marked whole that it does not write; two fields the objects do not
// write, apart from every mark; a read of a literal ConfigMap by name
// beside one the clock marks whole by its name; and a read of a literal
// PodDisruptionBudget by apiVersion beside one whose apiVersion the
// Capabilities choose.
func emptyRules(dir string) string {
	var b strings.Builder
	b.WriteString("checks:\n")
	for _, r := range []struct{ id, object, container, path, assert string }{
		{"exists", "{kind: Deployment, name: api}", "api", "env[?@.value == 'hunter2'].name", "!m.exists(x, x == 'TOKEN')"},
		{"all", "{kind: Deployment, name: api}", "", "metadata.annotations[?@ == 'hunter2']", "m.all(x, x == 'none')"},
		{"size", "{kind: ConfigMap, name: secret}", "", "data[?@ == 'hunter2']", "m.size() == 0"},
		{"below", "{kind: Deployment, name: api}", "", "metadata.annotations.rollme.x", "!m.exists(x, x == 'a')"},
		{"whole", "{kind: StatefulSet, name: clock}", "", "spec.template.spec.hostNetwork", "m.size() == 0"},
		{"apart", "{kind: Deployment, name: api}", "", "spec.template.spec.hostNetwork", "m.size() == 0"},
		{"apart-container", "{kind: Deployment, name: api}", "api", "securityContext.privileged", "!m.exists(x, x == 'true')"},
		{"renamed", "{kind: ConfigMap, name: cfg}", "", "data.debug", "m.all(x, x == 'false')"},
		{"api-old", "{apiVersion: policy/v1beta1, kind: PodDisruptionBudget}", "", "spec.maxUnavailable", "m.size() == 0"},
	} {
		container := ""
		if r.container != "" {
			container = ", container: " + r.container
		}
		fmt.Fprintf(&b, "  - id: %s\n    reason: r\n    scope: repo\n    extract:\n      m: {rendered: {provider: kubernetes, dir: deploy/%s, files: [\"deploy/%s/**\"], object: %s%s, path: %q}}\n    allow_empty: [m]\n    assert: %q\n", r.id, dir, dir, r.object, container, r.path, r.assert)
	}
	return b.String()
}

// emptyChart is a chart whose Deployment api writes v[0] as its rollme
// annotation and v[1] as its container's TOKEN, whose ConfigMap secret
// writes v[2] as its password, whose StatefulSet clock writes v[3] as an
// annotation, whose ConfigMap beside the literal cfg is named v[4], and
// whose PodDisruptionBudget pdb, beside the literal policy/v1beta1 old,
// has the apiVersion v[5].
func emptyChart(dir string, v [6]string) map[string]string {
	return map[string]string{
		"deploy/" + dir + "/Chart.yaml":  "apiVersion: v2\nname: " + dir + "\nversion: 0.1.0\n",
		"deploy/" + dir + "/values.yaml": "{}\n",
		"deploy/" + dir + "/templates/api.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\n  annotations: {rollme: " + v[0] + "}\nspec:\n  template:\n    spec:\n      containers:\n" +
			"        - name: api\n          image: web:1.0\n          env: [{name: TOKEN, value: " + v[1] + "}]\n",
		"deploy/" + dir + "/templates/secret.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: secret}\ndata: {mode: plain, password: " + v[2] + "}\n",
		"deploy/" + dir + "/templates/cfg.yaml":    "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg}\ndata: {debug: 'false'}\n",
		"deploy/" + dir + "/templates/next.yaml":   "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + v[4] + "}\ndata: {debug: 'true'}\n",
		"deploy/" + dir + "/templates/old.yaml":    "apiVersion: policy/v1beta1\nkind: PodDisruptionBudget\nmetadata: {name: old}\nspec: {minAvailable: 1}\n",
		"deploy/" + dir + "/templates/pdb.yaml":    "apiVersion: " + v[5] + "\nkind: PodDisruptionBudget\nmetadata: {name: pdb}\nspec: {maxUnavailable: 1}\n",
		"deploy/" + dir + "/templates/clock.yaml":  "apiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: clock\n  annotations: {day: " + v[3] + "}\nspec:\n  template:\n    spec:\n      containers: [{name: clock, image: web:1.0}]\n",
	}
}

// A read that selects no value of a rendered object whose source varies
// is unknown where its path may reach a value the source writes: a filter
// beside a marked value, under the negated exists, the all and the
// size() == 0 that allow_empty passed on such a read before (#416), a path
// below a mark, any path into an object marked whole, and a read by name
// beside an object of the kind whose name the mark may hold, and a read by
// apiVersion beside one whose apiVersion the Capabilities choose. A field apart
// from every mark that the object does not write still reads empty, and
// the same chart with each varying value written out keeps every rule
// true. Planted breaks: the check of an empty read left out; every empty
// read of a varying object made unknown; the object selector left
// unchecked; the selector's name kept for an object marked whole; the
// selector's apiVersion kept for an object marked whole.
func TestAnEmptyReadOfAVaryingRenderIsUnknown(t *testing.T) {
	for _, c := range []struct {
		dir     string
		values  [6]string
		code    int
		unknown []string
	}{
		{"vary", [6]string{"{{ randAlphaNum 5 | quote }}", "{{ randAlphaNum 8 | quote }}", "{{ randAlphaNum 10 | b64enc | quote }}", `{{ now | date "2006" | quote }}`, `{{ ternary "cfg" "cfg-next" (eq (now | date "2006") "2027") }}`, `{{ ternary "policy/v1" "policy/v1beta1" (.Capabilities.APIVersions.Has "policy/v1") }}`}, cli.ExitErrata, []string{"exists", "all", "size", "below", "whole", "renamed", "api-old"}},
		{"steady", [6]string{"aB3xQ", "t0k3n123", "c2VjcmV0", "'2026'", "cfg-next", "policy/v1"}, cli.ExitOK, nil},
	} {
		f := emptyChart(c.dir, c.values)
		f["errata.yaml"] = emptyRules(c.dir)
		code, out := plug.Check(t, plug.Repo(t, f))
		total := fmt.Sprintf("0 errata, %d unknown. Coverage: ran 9, skipped 0.", len(c.unknown))
		if code != c.code || !strings.Contains(out, total) {
			t.Errorf("%s: exit %d, want %s:\n%s", c.dir, code, total, out)
		}
		for _, id := range c.unknown {
			if !strings.Contains(out, "UNKNOWN "+id+" (repo)") {
				t.Errorf("%s: want %s unknown:\n%s", c.dir, id, out)
			}
		}
	}
}
