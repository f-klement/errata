package dependency

import (
	"strings"
	"testing"
)

// A Helmfile state gives the version each release asks for its chart when
// the chart's last name is the package's, after a repository's name or an
// OCI path, as a range: literal only when it names one release and nothing
// beyond the release may change it. A {{ }}, an inherited template, a
// defaultInherit, a base, a top chart: and a second document of releases
// make it not literal; a chart the file computes is read whatever its
// text; a release with no version or an empty one gives none; a file of
// other YAML gives none, and a document that is no mapping is refused.
// helmfile.d's files are read too. Planted breaks: chartName keeping the
// repository's name; unsure ignoring a second document of releases; the
// inherit not looked at.
func TestDependencyReadsHelmfileReleases(t *testing.T) {
	run(t, []readCase{
		{"helmfile.yaml", "nginx", "helmfile.yaml", "repositories:\n- name: bitnami\n  url: https://charts.bitnami.com/bitnami\nreleases:\n- name: web\n  chart: bitnami/nginx\n  version: 15.4.2\n- name: db\n  chart: bitnami/postgresql\n  version: 12.0.0\n- name: edge\n  chart: oci://registry.example.com/charts/nginx\n  version: ~15.4.0\n- name: local\n  chart: ./charts/nginx\n- name: blank\n  chart: bitnami/nginx\n  version: ' '\n",
			"15.4.2@helmfile.yaml:7 [helmfile release \"web\" (range)]; ~15.4.0!@helmfile.yaml:13 [helmfile release \"edge\" (range)]"},
		{"computed", "nginx", "helmfile.yaml", "releases:\n- name: web\n  chart: bitnami/nginx\n  version: '{{ .Values.v }}'\n- name: any\n  chart: '{{ .Values.chart }}'\n  version: 1.0.0\n- name: t\n  chart: bitnami/nginx\n  inherit: [{template: x}]\n  version: 1.0.1\n",
			"{{ .Values.v }}!@helmfile.yaml:4 [helmfile release \"web\" (range)]; 1.0.0!@helmfile.yaml:7 [helmfile release \"any\" (range)]; 1.0.1!@helmfile.yaml:11 [helmfile release \"t\" (range)]"},
		{"two documents of releases", "nginx", "helmfile.yaml", "releases:\n- name: web\n  chart: bitnami/nginx\n  version: 1.0.0\n---\nreleases:\n- name: web2\n  chart: bitnami/nginx\n  version: 2.0.0\n",
			"1.0.0!@helmfile.yaml:4 [helmfile release \"web\" (range)]; 2.0.0!@helmfile.yaml:9 [helmfile release \"web2\" (range)]"},
		{"environments then releases", "nginx", "helmfile.yaml", "environments:\n  default: {}\n---\nreleases:\n- name: web\n  chart: bitnami/nginx\n  version: 1.0.0\n",
			"1.0.0@helmfile.yaml:7 [helmfile release \"web\" (range)]"},
		{"a top chart", "nginx", "helmfile.yaml", "chart: bitnami/nginx\nreleases:\n- name: web\n  chart: bitnami/nginx\n  version: 1.0.0\n",
			"1.0.0!@helmfile.yaml:5 [helmfile release \"web\" (range)]"},
		{"helmfile.d", "nginx", "helmfile.d/10-web.yaml", "releases:\n- name: web\n  chart: bitnami/nginx\n  version: 1.0.0\n",
			"1.0.0@helmfile.d/10-web.yaml:4 [helmfile release \"web\" (range)]"},
		{"helmfile.d yml", "nginx", "helmfile.d/web.yml", "releases:\n- name: web\n  chart: bitnami/nginx\n  version: 1.0.0\n",
			"1.0.0@helmfile.d/web.yml:4 [helmfile release \"web\" (range)]"},
		{"no releases", "nginx", "helmfile.yaml", "helmDefaults:\n  wait: true\n", ""},
		{"a null document", "nginx", "helmfile.yaml", "~\n---\nreleases:\n- name: web\n  chart: repo/nginx\n  version: 1.0.0\n- name: v\n  chart: repo/nginx\n- name: n\n  chart: ~\n  version: 1.0.0\n",
			"1.0.0@helmfile.yaml:6 [helmfile release \"web\" (range)]"},
	})
}

// A document of a state that is no mapping is refused, as Helmfile
// refuses it. Planted break: readHelmfile passing a list document.
func TestDependencyRefusesAStateThatIsNoMapping(t *testing.T) {
	got := refusal(t, map[string]string{"helmfile.yaml": "releases: []\n---\n- web\n"}, of("nginx", "helmfile.yaml"))
	if !strings.Contains(got, "no mapping of keys") {
		t.Errorf("refusal %q, want one naming no mapping of keys", got)
	}
}

// A local chart gives no version, since Helm reads the chart's own from its
// directory: one under ./ or ../, an absolute one, and one of one name or
// more than three, as Helmfile's isLocalChart tells them. A repository's
// chart, of two names or three, and an OCI one are read. Planted breaks:
// localChart taking ./ alone; localChart counting names without the URL
// check.
func TestDependencyReadsNoVersionOfALocalChart(t *testing.T) {
	rel := func(name, chart string) string {
		return "- name: " + name + "\n  chart: " + chart + "\n  version: 9.9.9\n"
	}
	body := "releases:\n" + rel("a", "./charts/nginx") + rel("b", "../nginx") + rel("c", "/srv/charts/nginx") + rel("d", "nginx") +
		rel("e", "a/b/c/nginx") + rel("f", "repo/nginx") + rel("g", "repo/sub/nginx") + rel("h", "oci://registry.example.com/a/b/c/nginx")
	run(t, []readCase{{"local charts", "nginx", "helmfile.yaml", body,
		"9.9.9@helmfile.yaml:19 [helmfile release \"f\" (range)]; 9.9.9@helmfile.yaml:22 [helmfile release \"g\" (range)]; 9.9.9@helmfile.yaml:25 [helmfile release \"h\" (range)]"}})
}

// The row refuses what Helmfile refuses in the one file
// (core/helmfilestate): the order of its top keys, a key or a value
// Helmfile's types do not take, and two releases of one name, namespace and
// kube context, each release's context after the top kubeContext:, the
// default environment's and helmDefaults', the message naming the release
// trimmed. Planted breaks: readHelmfile skipping CheckPolicy;
// helmfileUnsure skipping CheckDocument; helmfileTwice leaving out
// helmDefaults' context; helmfileTwice naming the release untrimmed.
func TestDependencyRefusesWhatHelmfileRefusesInTheFile(t *testing.T) {
	web := "- name: web\n  chart: repo/nginx\n  version: 1.0.0\n"
	for body, want := range map[string]string{
		"releases:\n" + web + "bases: []\n":                                                                  "line 1: the top key bases comes after releases",
		"environments: {}\nreleases:\n" + web:                                                                "line 1: environments and releases are in one part",
		"releases:\n" + web + "  chartVersion: 1.0.0\n":                                                      `line 5: releases[0] has the key "chartVersion", which Helmfile does not know`,
		"releases:\n" + web + "  wait: maybe\n":                                                              `line 5: releases[0].wait is the string "maybe", where Helmfile takes a bool`,
		"releases:\n" + web + web:                                                                            `line 5: the state declares the release "web" twice`,
		"releases:\n" + web + "- name: ' web'\n  chart: repo/nginx\n":                                        `line 5: the state declares the release "web" twice`,
		"kubeContext: one\nreleases:\n" + web + web + "  kubeContext: b\n":                                   `line 6: the state declares the release "web" twice`,
		"helmDefaults:\n  kubeContext: a\nreleases:\n" + web + web + "  kubeContext: a\n":                    `line 7: the state declares the release "web" twice`,
		"environments:\n  default:\n    kubeContext: a\n---\nreleases:\n" + web + web + "  kubeContext: a\n": `line 9: the state declares the release "web" twice`,
		"namespace: n\nreleases:\n" + web + web + "  namespace: other\n":                                     `line 6: the state declares the release "web" twice`,
	} {
		got := refusal(t, map[string]string{"helmfile.yaml": body}, of("nginx", "helmfile.yaml"))
		if !strings.Contains(got, want) {
			t.Errorf("%q: refusal %q, want %q", body, got, want)
		}
	}
}

// Two releases that may be one to Helmfile make every version not literal:
// one whose name, namespace or context the file computes, or one that may
// inherit what it does not set; two that look like one where a base or a
// later part may change the releases are only that. Releases told apart
// by namespace or context stay literal, a context compared as written.
// Planted breaks: helmfileTwice ignoring maybe; inherited ignoring a
// release's own inherit; helmfileField trimming a context.
func TestDependencyMarksReleasesThatMayBeOne(t *testing.T) {
	web := "- name: web\n  chart: repo/nginx\n  version: 1.0.0\n"
	run(t, []readCase{
		{"computed name", "nginx", "helmfile.yaml", "releases:\n" + web + "- name: '{{ .Values.n }}'\n  chart: repo/nginx\n  version: 2.0.0\n",
			"1.0.0!@helmfile.yaml:4 [helmfile release \"web\" (range)]; 2.0.0!@helmfile.yaml:7 [helmfile release \"{{ .Values.n }}\" (range)]"},
		{"inherited namespace", "nginx", "helmfile.yaml", "templates:\n  t: {namespace: x}\nreleases:\n" + web + "  namespace: x\n" + web + "  inherit: [{template: t}]\n",
			"1.0.0!@helmfile.yaml:6 [helmfile release \"web\" (range)]; 1.0.0!@helmfile.yaml:10 [helmfile release \"web\" (range)]"},
		{"two documents", "nginx", "helmfile.yaml", "releases:\n" + web + "---\nreleases:\n" + web,
			"1.0.0!@helmfile.yaml:4 [helmfile release \"web\" (range)]; 1.0.0!@helmfile.yaml:9 [helmfile release \"web\" (range)]"},
		{"apart", "nginx", "helmfile.yaml", "helmDefaults:\n  kubeContext: a\nreleases:\n" + web + web + "  kubeContext: b\n" + web + "  namespace: n\n",
			"1.0.0@helmfile.yaml:6 [helmfile release \"web\" (range)]; 1.0.0@helmfile.yaml:9 [helmfile release \"web\" (range)]; 1.0.0@helmfile.yaml:13 [helmfile release \"web\" (range)]"},
		{"contexts as written", "nginx", "helmfile.yaml", "releases:\n" + web + "  kubeContext: a\n" + web + "  kubeContext: ' a'\n",
			"1.0.0@helmfile.yaml:4 [helmfile release \"web\" (range)]; 1.0.0@helmfile.yaml:8 [helmfile release \"web\" (range)]"},
	})
}
