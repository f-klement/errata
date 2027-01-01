package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster/clustertest"
	"github.com/f-klement/errata/internal/plugin"
)

// appliedConfig holds an applied rule: the chart, rendered for prod and
// applied there as Argo CD would apply it, leaves the Deployment paused as
// want.yaml says. The chart sets no paused field: the value is the one
// another manager keeps on the server, which only a predict shows. The
// predict names Argo CD's field manager and no namespace, so it applies in
// the render's.
const appliedConfig = `checks:
  - id: paused
    reason: an apply of the chart keeps the rollout paused
    scope: applied
    provider: kubernetes
    extract:
      applied: {applied: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller}, object: {kind: Deployment, name: api}, path: spec.paused}}
      want: {yaml: {file: want.yaml, path: paused}}
    agree: [applied, want]
`

// appliedRepo is a repository holding appliedConfig, the chart and
// want.yaml's paused, and the environment of errata check naming the
// cluster at server, or none for "".
func appliedRepo(t *testing.T, server, paused string) string {
	t.Helper()
	return placedRepo(t, server, paused, inProd, "")
}

// inProd is the settings and predict of appliedConfig's entry.
const inProd = "settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller}"

// placedRepo is appliedRepo with where, which replaces the entry's
// settings and predict, and template, which replaces the chart's Deployment when it
// is not "".
func placedRepo(t *testing.T, server, paused, where, template string) string {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", t.TempDir()+"/absent")
	if server != "" {
		t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
	}
	f := files()
	f["errata.yaml"] = strings.Replace(appliedConfig, inProd, where, 1)
	f["want.yaml"] = "paused: " + paused + "\n"
	if template != "" {
		f["deploy/web/templates/deploy.yaml"] = template
	}
	return plug.Repo(t, f)
}

// paused is a cluster that runs api in prod with 3 replicas, its rollout
// paused by another manager, and serves Deployments itself.
func paused(t *testing.T) *clustertest.Server {
	t.Helper()
	s := clustertest.New(t, clustertest.Deployments, clustertest.APIServices)
	s.Register("", clustertest.Deployments)
	s.Add(clustertest.Deployments, map[string]any{"metadata": map[string]any{"name": "api", "namespace": "prod"}, "spec": map[string]any{"replicas": 3, "paused": true}})
	return s
}

// errata renders the chart offline, sends the objects to the plugin's
// predict, and an applied rule holds when what the server would store says
// what the repository says, and fails naming the template when it does
// not. Every request the run sends that is no GET is a dry run, and the
// cluster holds what it held. Planted breaks: main handing Main no
// Predict; the rule's scope refused; the render's objects read in place of
// the predict's.
func TestErrataPredictsAnApplyThroughThePlugin(t *testing.T) {
	s := paused(t)
	code, out := plug.Check(t, appliedRepo(t, s.URL, "true"))
	if code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
		t.Fatalf("exit %d, want 0 with the rule run:\n%s", code, out)
	}
	code, out = plug.Check(t, appliedRepo(t, s.URL, "false"))
	if code != cli.ExitErrata || !strings.Contains(out, `"true" at deploy/web/templates/deploy.yaml (applied)`) {
		t.Fatalf("exit %d, want 1 naming the template:\n%s", code, out)
	}
	writes := s.Writes()
	if len(writes) == 0 {
		t.Error("the server got no apply")
	}
	for _, w := range writes {
		if !strings.HasPrefix(w, "PATCH ") || !strings.Contains(w, "dryRun=All") {
			t.Errorf("the run sent %s, which is no dry run", w)
		}
	}
	if held := s.Objects(clustertest.Deployments); len(held) != 1 || held[0]["spec"].(map[string]any)["replicas"] != 3 {
		t.Errorf("the cluster changed: %v", held)
	}
}

// No cluster, a cluster that refuses the credentials, and a provider that
// is not installed skip the applied rule with the gap, as for a live rule.
// Planted breaks: the applied extractor returning the reply's gap as an
// error, which made the rule unknown; the engine not asking an applied
// rule's provider for predict before it runs.
func TestNoClusterOrNoPermissionSkipsTheAppliedRule(t *testing.T) {
	code, out := plug.Check(t, appliedRepo(t, "", "true"))
	if code != cli.ExitOK || !strings.Contains(out, "skipped paused (applied): ") || !strings.Contains(out, "no cluster: no kubeconfig names one") {
		t.Errorf("no cluster: exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
	s := paused(t)
	s.Fail(http.StatusForbidden)
	code, out = plug.Check(t, appliedRepo(t, s.URL, "true"))
	if code != cli.ExitOK || !strings.Contains(out, "skipped paused (applied): ") {
		t.Errorf("403: exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
	root := appliedRepo(t, s.URL, "true")
	for _, p := range []string{plugin.LockFile, plugin.VendorDir} {
		if err := os.RemoveAll(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitOK || !strings.Contains(out, "skipped paused (applied): ") || !strings.Contains(out, "not installed") {
		t.Errorf("no plugin: exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
}

// releaseNamespace is the chart's Deployment written in the release's
// namespace, as most library charts write their objects.
const releaseNamespace = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: {{ .Release.Name }}, namespace: {{ .Release.Namespace }}}\nspec: {replicas: {{ .Values.replicas }}}\n"

// An applied chart is rendered for the namespace its predict applies in,
// so a template that writes .Release.Namespace sends the dry run to the
// object in prod, whether the entry names prod under settings or under
// predict, and so does an object that writes no namespace. Two
// namespaces, and none, make the rule unknown with the plugin's word:
// errata does not guess default. Planted breaks: the render not told the
// predict's settings (D1: the chart rendered for default, where the
// cluster holds no api); the predict not told the render's.
func TestAnAppliedChartIsRenderedWhereItIsApplied(t *testing.T) {
	s := paused(t)
	for _, tc := range []struct{ name, where, template string }{
		{"D1, the predict naming prod", "settings: {release: api}, predict: {field_manager: argocd-controller, namespace: prod}", releaseNamespace},
		{"D2, the render naming prod", inProd, releaseNamespace},
		{"D3, no namespace written", "settings: {release: api}, predict: {field_manager: argocd-controller, namespace: prod}", ""},
		{"the render naming prod, no namespace written", inProd, ""},
	} {
		if code, out := plug.Check(t, placedRepo(t, s.URL, "true", tc.where, tc.template)); code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
			t.Errorf("%s: exit %d, want 0 with the rule run:\n%s", tc.name, code, out)
		}
	}
	for _, tc := range []struct{ name, where, want string }{
		{"two", "settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller, namespace: staging}", "settings render for the namespace prod and predict applies in staging"},
		{"none", "settings: {release: api}, predict: {field_manager: argocd-controller}", "neither settings nor predict names one"},
	} {
		if code, out := plug.Check(t, placedRepo(t, s.URL, "true", tc.where, releaseNamespace)); code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN paused") || !strings.Contains(out, tc.want) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming %q:\n%s", tc.name, code, tc.want, out)
		}
	}
	for _, w := range s.Writes() {
		if !strings.Contains(w, "/namespaces/prod/") {
			t.Errorf("the run sent %s, outside prod", w)
		}
	}
}

// An applied entry whose predict names no field_manager makes the rule
// unknown, with the plugin's word naming the managers of Argo CD and Flux,
// and nothing reaches the cluster: a default manager would be the wrong
// one for every user of another reconciler, and its prediction would keep
// the fields that reconciler's apply removes. Planted break: no
// field_manager let through.
func TestAnAppliedEntryNamesItsFieldManager(t *testing.T) {
	s := paused(t)
	for _, where := range []string{"settings: {release: api, namespace: prod}", "settings: {release: api}, predict: {namespace: prod}"} {
		code, out := plug.Check(t, placedRepo(t, s.URL, "true", where, ""))
		if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN paused") || !strings.Contains(out, "names no field_manager") ||
			!strings.Contains(out, "argocd-controller for Argo CD, kustomize-controller for a Flux Kustomization, helm-controller for a Flux HelmRelease") {
			t.Errorf("%s: exit %d, want 1 with the rule unknown naming the managers:\n%s", where, code, out)
		}
	}
	if r := s.Requests(); len(r) != 0 {
		t.Errorf("the run asked the cluster %v", r)
	}
}

// refusal is a Status of code and reason, with details for the Deployment
// api, as the API server writes one when it refuses its apply.
func refusal(code int, reason, message string, causes ...map[string]any) map[string]any {
	details := map[string]any{"name": "api", "group": "apps", "kind": "Deployment"}
	if len(causes) > 0 {
		details["causes"] = causes
	}
	return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": code, "reason": reason, "message": message, "details": details}
}

// An apply kube-apiserver's own validation refuses, such as a change to an
// immutable field, makes the applied rule false before the push, naming
// the object and printing the server's message as it wrote it, whatever
// the repository says the apply would store. Every other refusal, an
// admission webhook's denial, a timeout and an admission plugin not ready
// among them, makes the rule unknown, never false and never true, and so
// does a refusal of an object the reconciler recreates, by the entry's
// force: true. Planted breaks: the plugin replying with the
// refusal as its error; the plugin host reading a refusal as an error;
// rule.Run keeping the extractors' verdict; force not read.
func TestAnApplyTheServerRefusesIsAnErratum(t *testing.T) {
	immutable := `Deployment.apps "api" is invalid: spec.selector: Invalid value: {"matchLabels":{"app":"web"}}: field is immutable`
	selectorCause := map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: {"matchLabels":{"app":"web"}}: field is immutable`, "field": "spec.selector"}
	for _, tc := range []struct {
		name, want, reason string
		status             map[string]any
		where              string
	}{
		{"immutable", "FALSE paused (applied)", "deploy/web/templates/deploy.yaml: object 1, Deployment api: " + immutable,
			refusal(422, "Invalid", immutable, selectorCause), inProd},
		{"webhook", "UNKNOWN paused (applied)", "deploy/web/templates/deploy.yaml: object 1, Deployment api: the server refused the apply: admission webhook",
			refusal(403, "Forbidden", `admission webhook "policy.example.com" denied the request: replicas must be 2`), inProd},
		{"timeout", "UNKNOWN paused (applied)", "unable to return a response in the time allotted",
			refusal(504, "Timeout", "the server was unable to return a response in the time allotted"), inProd},
		{"not ready", "UNKNOWN paused (applied)", "not yet ready to handle request",
			refusal(403, "Forbidden", `deployments.apps "api" is forbidden: not yet ready to handle request`), inProd},
		{"recreated", "UNKNOWN paused (applied)", "the entry's predict sets force, so the reconciler deletes and recreates it",
			refusal(422, "Invalid", immutable, selectorCause), "settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller, force: true}"},
	} {
		s := paused(t)
		s.RefuseApplies(tc.status)
		code, out := plug.Check(t, placedRepo(t, s.URL, "true", tc.where, ""))
		if code != cli.ExitErrata || !strings.Contains(out, tc.want) || !strings.Contains(out, "deploy/web/templates/deploy.yaml: object 1, Deployment api") || !strings.Contains(out, tc.reason) {
			t.Errorf("%s: exit %d, want 1 with %q, the object and %q:\n%s", tc.name, code, tc.want, tc.reason, out)
		}
		if held := s.Objects(clustertest.Deployments); len(held) != 1 || held[0]["spec"].(map[string]any)["replicas"] != 3 {
			t.Errorf("%s: the cluster changed: %v", tc.name, held)
		}
	}
}

// emptyAppliedRepo is a repository whose chart, applied in prod, holds a
// literal Deployment api, a Deployment that sets hostNetwork and whose
// metadata is {name: canary} and a literal ConfigMap cfg, with rules under
// allow_empty that each read no value: hostNetwork of the Deployment api,
// a key cfg does not write, and a field of the Deployment api-canary that
// it does not write. The environment of errata check names the cluster at
// server.
func emptyAppliedRepo(t *testing.T, server, canary string) string {
	t.Helper()
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", clustertest.WriteKubeconfig(t, server))
	var b strings.Builder
	b.WriteString("checks:\n")
	for _, r := range []struct{ id, object, path, assert string }{
		{"renamed", "{kind: Deployment, name: api}", "spec.template.spec.hostNetwork", "!m.exists(x, x == 'true')"},
		{"other-kind", "{kind: ConfigMap, name: cfg}", "data.debug", "m.size() == 0"},
		{"itself", "{kind: Deployment, name: api-canary}", "spec.template.spec.securityContext.runAsUser", "m.size() == 0"},
	} {
		fmt.Fprintf(&b, "  - id: %s\n    reason: r\n    scope: applied\n    provider: kubernetes\n    extract:\n      m: {applied: {provider: kubernetes, dir: deploy/web, files: [\"deploy/web/**\"], %s, object: %s, path: %q}}\n    allow_empty: [m]\n    assert: %q\n", r.id, inProd, r.object, r.path, r.assert)
	}
	return plug.Repo(t, map[string]string{
		"deploy/web/Chart.yaml":            "apiVersion: v2\nname: web\nversion: 0.1.0\n",
		"deploy/web/values.yaml":           "{}\n",
		"deploy/web/templates/api.yaml":    "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec:\n  template:\n    spec:\n      containers: [{name: api, image: web:1.0}]\n",
		"deploy/web/templates/canary.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: " + canary + "}\nspec:\n  template:\n    spec:\n      hostNetwork: true\n      containers: [{name: api, image: web:1.0}]\n",
		"deploy/web/templates/cfg.yaml":    "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg}\ndata: {mode: plain}\n",
		"errata.yaml":                      b.String(),
	})
}

// An applied read that selects no value is unknown beside an object of
// the kind that the render marks whole, since the mark may hold its name:
// a Deployment named by the clock is api-canary in every year but 1970,
// and a chart whose clock reads 1970 names it api, so a rule that the
// Deployment api sets no hostNetwork must not pass while api-canary sets
// it (#462). A rule over another kind still reads empty, and so does the
// same chart with the name written out. A Deployment whose render marks
// only a path, a rollme annotation from randAlphaNum, keeps its name
// literal, so the rule over api reads empty beside it, while a read of
// no value from that Deployment itself is unknown, since an applied
// entry reads a varying object at the object's grain. Planted breaks: the
// applied kind's empty read left unchecked; the selector's name kept for
// an object marked whole; the kind dropped from the check; the name
// cleared for an object whose render marks only a path.
func TestAnEmptyAppliedReadBesideAWholeMarkIsUnknown(t *testing.T) {
	s := clustertest.New(t, clustertest.Deployments, clustertest.ConfigMaps, clustertest.APIServices)
	s.Register("", clustertest.Deployments, clustertest.ConfigMaps)
	for _, c := range []struct {
		name, canary string
		unknown      []string
	}{
		{"by the clock", `{{ ternary "api" "api-canary" (eq (now | date "2006") "1970") }}`, []string{"renamed", "itself"}},
		{"written out", "api-canary", nil},
		{"a path marked", "api-canary, annotations: {rollme: {{ randAlphaNum 5 | quote }}}", []string{"itself"}},
	} {
		code, out := plug.Check(t, emptyAppliedRepo(t, s.URL, c.canary))
		want, wantCode := fmt.Sprintf("0 errata, %d unknown. Coverage: ran 3, skipped 0.", len(c.unknown)), cli.ExitOK
		if len(c.unknown) > 0 {
			wantCode = cli.ExitErrata
		}
		if code != wantCode || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, want %d with %s:\n%s", c.name, code, wantCode, want, out)
		}
		for _, id := range c.unknown {
			if !strings.Contains(out, "UNKNOWN "+id+" (applied)") || !strings.Contains(out, "Deployment api-canary") {
				t.Errorf("%s: want %s unknown naming api-canary:\n%s", c.name, id, out)
			}
		}
	}
}
