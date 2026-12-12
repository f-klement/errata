package gitopsres

import (
	"fmt"
	"strings"
	"testing"
)

// placedFiles lists the value files of every document of src as "path in
// repository@line", or "text!@line" for one valueFile marks not literal
// (Hit.NotLiteral), or the error. It asks the mark alone, not
// NotLiteralIn, whose YAML 1.1 reading makes an empty entry not literal
// whatever valueFile does.
func placedFiles(t *testing.T, src string) string {
	t.Helper()
	var out []string
	for _, d := range docs(t, src) {
		hs, err := Read(d, ValueFiles)
		if err != nil {
			return "error: " + err.Error()
		}
		for _, h := range hs {
			if h.NotLiteral {
				out = append(out, fmt.Sprintf("%s!@%d", h.Node.Text, h.Node.Line))
				continue
			}
			out = append(out, fmt.Sprintf("%s in %s@%d", h.Path, h.Repository, h.Node.Line))
		}
	}
	return strings.Join(out, ", ")
}

// A single source's value file is relative to the source's path, or with a
// leading / to the top of its repository, as
// pathutil.ResolveValueFilePathOrUrl reads it; a quoted entry and an entry
// of a flow list read as a plain one does. A path that climbs above the
// top keeps its ../. What is no file errata can place is not literal: a
// URL, an entry with a $ that Argo CD's env substitution may replace (a
// $values/ in spec.source among them, though that source writes ref:
// values, since Argo CD takes refs from spec.sources alone), an empty
// entry, and / itself, which Argo CD refuses. Planted breaks: the source's
// path left out of a relative entry; the leading / read from the source's
// path; the URL test dropped; the $ test dropped; the empty test dropped;
// the top refused no longer; spec.source's ref read as a ref.
func TestValueFilesOfOneSource(t *testing.T) {
	const src = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  source:
    repoURL: https://git.example.com/deploy.git
    path: charts/web
    ref: values
    helm:
      valueFiles:
      - values-prod.yaml
      - "/common/values.yaml"
      - ../../shared/v.yaml
      - ../../../out.yaml
      - https://example.com/v.yaml
      - values-$ARGOCD_APP_NAME.yaml
      - $values/v.yaml
      - ""
      - /
      - ~
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: flow}
spec:
  source: {repoURL: https://git.example.com/deploy.git, helm: {valueFiles: [a.yaml, "b.yaml", 'c/d.yaml']}}
`
	const repo = "https://git.example.com/deploy.git"
	want := strings.Join([]string{
		"charts/web/values-prod.yaml in " + repo + "@11",
		"common/values.yaml in " + repo + "@12",
		"shared/v.yaml in " + repo + "@13",
		"../out.yaml in " + repo + "@14",
		"https://example.com/v.yaml!@15",
		"values-$ARGOCD_APP_NAME.yaml!@16",
		"$values/v.yaml!@17",
		"!@18",
		"/!@19",
		"a.yaml in " + repo + "@26",
		"b.yaml in " + repo + "@26",
		"c/d.yaml in " + repo + "@26",
	}, ", ")
	if got := placedFiles(t, src); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A relative entry of a source whose path is absolute is placed nowhere,
// since Argo CD refuses such a path; an entry with a leading / is still
// read from the top. Sources whose ref the file only computes write no
// ref, so two that compute it alike are not refused as sharing one, as
// the program that fills them may give each its own. Planted breaks: the
// absolute path test dropped, which read v.yaml as /charts/v.yaml; the
// computed ref test dropped, which refused the shared ref.
func TestValueFilesOfAbsoluteAndComputed(t *testing.T) {
	const src = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  sources:
  - {repoURL: https://git.example.com/deploy.git, path: /charts, helm: {valueFiles: [v.yaml, /top.yaml]}}
  - {repoURL: https://git.example.com/deploy.git, ref: '{{ .Values.ref }}'}
  - {repoURL: https://git.example.com/other.git, ref: '{{ .Values.ref }}'}
`
	want := "v.yaml!@6, top.yaml in https://git.example.com/deploy.git@6"
	if got := placedFiles(t, src); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// In spec.sources an entry $name/rest is rest from the top of the
// repository of the source whose ref is name, whatever that source's path,
// as resolveRefValueFile reads it; an entry without one is relative to its
// own source's path. A source that names a chart holds its relative
// entries in the chart, a ref no source writes keeps its $, and a source
// whose repoURL or path a template computes is placed nowhere: each is
// not literal. Planted breaks: the ref read against the ref source's path;
// the chart test dropped, which placed local.yaml in the chart's
// repository; the computed repoURL read as written; the computed path read
// as written.
func TestValueFilesOfSources(t *testing.T) {
	const src = `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata: {name: web}
spec:
  source: {repoURL: https://git.example.com/other.git, ref: other}
  sources:
  - repoURL: https://charts.example.com
    chart: web
    targetRevision: 1.0.0
    helm:
      valueFiles: ["$values/infra/vals/web.yaml", $values/b.yaml, local.yaml, $other/x.yaml, $values/../up.yaml]
  - repoURL: https://git.example.com/deploy.git
    path: ignored/here
    ref: values
  - repoURL: '{{ .Values.repo }}'
    path: app
    helm: {valueFiles: [v.yaml]}
  - repoURL: https://git.example.com/deploy.git
    path: '{{ .Values.dir }}'
    helm: {valueFiles: [v.yaml, /top.yaml]}
`
	const repo = "https://git.example.com/deploy.git"
	want := strings.Join([]string{
		"infra/vals/web.yaml in " + repo + "@11",
		"b.yaml in " + repo + "@11",
		"local.yaml!@11",
		"$other/x.yaml!@11",
		"../up.yaml in " + repo + "@11",
		"v.yaml!@17",
		"v.yaml!@20",
		"top.yaml in " + repo + "@20",
	}, ", ")
	if got := placedFiles(t, src); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Argo CD refuses sources that share a ref, and a source hydrator, whose
// sync source errata does not read; errata refuses both. A ref source
// that names a chart is pulled from a chart repository, so its value files
// are not literal. Planted break: the shared ref test dropped, which
// placed the file in the last source's repository.
func TestValueFilesRefusals(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`spec:
  sources:
  - {repoURL: https://a.example.com/a.git, ref: values}
  - {repoURL: https://b.example.com/b.git, ref: values}
  - {chart: web, repoURL: https://charts.example.com, helm: {valueFiles: [$values/x.yaml]}}
`, `error: line 4: spec.sources[1].ref "values" is the ref of another source too, and Argo CD refuses sources that share a ref`},
		{`spec:
  sourceHydrator: {drySource: {repoURL: https://a.example.com/a.git}}
`, "error: line 2: spec.sourceHydrator is set; Argo CD syncs from its syncSource, which errata does not read"},
		{`spec:
  sources:
  - {repoURL: https://charts.example.com, chart: vals, ref: values}
  - {chart: web, repoURL: https://charts.example.com, helm: {valueFiles: [$values/x.yaml]}}
`, "$values/x.yaml!@4"},
	} {
		src := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata: {name: web}\n" + c.src
		want := strings.Replace(c.want, "line 4", "line 7", 1)
		want = strings.Replace(want, "line 2", "line 5", 1)
		want = strings.Replace(want, "@4", "@7", 1)
		if got := placedFiles(t, src); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
