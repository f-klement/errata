package main

import (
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
