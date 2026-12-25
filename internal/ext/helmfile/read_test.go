package helmfile

import (
	"strings"
	"testing"
)

// A release's chart, version and namespace are read as Helmfile resolves
// them: trimmed of blanks, none when empty, a later part's releases over
// an earlier part's, the top chart: and namespace: over every release,
// though a release with no chart of its own is refused first.
// Planted breaks: releaseField keeping the blanks; mergePart appending a
// later part's releases; resolve skipping the top namespace.
func TestAReleaseIsReadAsHelmfileResolvesIt(t *testing.T) {
	for _, c := range []struct{ text, spec, want string }{
		{"releases:\n- name: web\n  chart: ' repo/web '\n  version: 1.10\n", `{"release":"web","field":"chart"}`, "helmfile.yaml:3=repo/web"},
		{"releases:\n- name: web\n  chart: repo/web\n  version: 1.10\n", `{"release":"web","field":"version"}`, "helmfile.yaml:4=1.10"},
		{"releases:\n- name: web\n  chart: repo/web\n  version: ''\n", `{"release":"web","field":"version"}`, "no value: nothing in helmfile.yaml declares the version of the release web"},
		{"releases:\n- name: web\n  chart: repo/web\n---\nreleases:\n- name: db\n  chart: repo/db\n", `{"release":"web","field":"chart"}`, "no value: nothing in helmfile.yaml declares the chart of the release web"},
		{"namespace: forced\nreleases:\n- name: web\n  chart: repo/web\n  namespace: own\n", `{"release":"web","field":"namespace"}`, "helmfile.yaml:1=forced"},
		{"releases:\n- name: web\n  chart: ''\n", `{"release":"web","field":"version"}`, `error: helmfile.yaml:2: the release "web" has no chart, which Helmfile refuses`},
		{"chart: repo/forced\nreleases:\n- name: web\n  chart: ''\n", `{"release":"web","field":"chart"}`, `error: helmfile.yaml:3: the release "web" has no chart, which Helmfile refuses`},
	} {
		expectCells(t, c.spec, c.want, file("helmfile.yaml", c.text))
	}
}

// A release inherits a template's fields where it sets none, and its own
// win; of several templates, defaultInherit's first, a later one's field
// goes over an earlier one's, as Helmfile 1.9 gives them; values append,
// the templates' first, unless excepted. A template the state lacks and a
// cycle are refused. Planted breaks: take skipped, so the template wins;
// except ignored; inherit filling from each template rather than taking.
func TestAReleaseInheritsItsTemplates(t *testing.T) {
	tpl := "templates:\n  common:\n    chart: repo/tpl\n    version: 9.9.9\n    values:\n    - t.yaml\n"
	two := "templates:\n  t1:\n    chart: ./charts/web\n    version: 1.0.0\n    namespace: one\n  t2:\n    chart: ./charts/forced\n    version: 2.0.0\n    namespace: two\n"
	for _, c := range []struct{ text, spec, want string }{
		{tpl + "releases:\n- name: web\n  inherit: [{template: common}]\n  version: 1.0.0\n", `{"release":"web","field":"version"}`, "helmfile.yaml:10=1.0.0"},
		{tpl + "releases:\n- name: web\n  inherit: [{template: common}]\n", `{"release":"web","field":"version"}`, "helmfile.yaml:4=9.9.9"},
		{tpl + "releases:\n- name: web\n  inherit: [{template: common}]\n  values: [w.yaml]\n", `{"release":"web","field":"values"}`, "helmfile.yaml:6=t.yaml\nhelmfile.yaml:10=w.yaml"},
		{tpl + "releases:\n- name: web\n  inherit: [{template: common, except: [values]}]\n  values: [w.yaml]\n", `{"release":"web","field":"values"}`, "helmfile.yaml:10=w.yaml"},
		{tpl + "defaultInherit: common\nreleases:\n- name: web\n", `{"release":"web","field":"chart"}`, "helmfile.yaml:3=repo/tpl"},
		{tpl + "releases:\n- name: web\n  inherit: [{template: other}]\n", `{"release":"web","field":"chart"}`, `error: helmfile.yaml:9: the release inherits the template "other", which the state does not declare, and Helmfile refuses it`},
		{"templates:\n  a:\n    inherit: [{template: a}]\n    chart: x\nreleases:\n- name: web\n  inherit: [{template: a}]\n", `{"release":"web","field":"chart"}`, `error: helmfile.yaml:3: the template "a" inherits itself, which Helmfile refuses`},
		{two + "releases:\n- name: web\n  inherit: [{template: t1}, {template: t2}]\n", `{"release":"web","field":"version"}`, "helmfile.yaml:8=2.0.0"},
		{two + "releases:\n- name: web\n  inherit: [{template: t2}, {template: t1}]\n", `{"release":"web","field":"namespace"}`, "helmfile.yaml:5=one"},
		{two + "releases:\n- name: web\n  inherit: [{template: t1}, {template: t2}]\n", `{"release":"web","field":"chart"}`, "helmfile.yaml:7=./charts/forced"},
		{two + "defaultInherit: t1\nreleases:\n- name: web\n  inherit: [{template: t2}]\n", `{"release":"web","field":"version"}`, "helmfile.yaml:8=2.0.0"},
		{two + "defaultInherit: t2\nreleases:\n- name: web\n  inherit: [{template: t1}]\n", `{"release":"web","field":"version"}`, "helmfile.yaml:4=1.0.0"},
		{two + "releases:\n- name: web\n  inherit: [{template: t1}, {template: t2}]\n  version: 3.0.0\n", `{"release":"web","field":"version"}`, "helmfile.yaml:13=3.0.0"},
	} {
		expectCells(t, c.spec, c.want, file("helmfile.yaml", c.text))
	}
}

// Two releases of one name, namespace and kube context make Helmfile
// refuse the state; two that may be one, since the file computes a name,
// make every value not literal. Planted breaks: sameRelease ignoring the
// namespace; read dropping twice.
func TestTwoReleasesHelmfileTakesForOneAreRefused(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"releases:\n- name: web\n  chart: repo/a\n- name: ' web'\n  chart: repo/b\n", `error: helmfile.yaml:4: the state declares the release "web" twice in one namespace and kube context, which Helmfile refuses`},
		{"releases:\n- name: web\n  chart: repo/a\n- name: web\n  namespace: other\n  chart: repo/b\n", "helmfile.yaml:3=repo/a\nhelmfile.yaml:6=repo/b"},
		{"releases:\n- name: web\n  chart: repo/a\n- name: web\n  kubeContext: other\n  chart: repo/b\n", "helmfile.yaml:3=repo/a\nhelmfile.yaml:6=repo/b"},
		{"releases:\n- name: web\n  chart: repo/a\n- name: '{{ .Values.n }}'\n  chart: repo/b\n", "helmfile.yaml:3=repo/a (not literal)\nhelmfile.yaml:5=repo/b (not literal)"},
	} {
		expectCells(t, `{"release":"web","field":"chart"}`, c.want, file("helmfile.yaml", c.text))
	}
}

// A values file is a path from the root; an inline mapping names none; a
// glob, a remote path, a prefixed path and a computed one are not literal;
// one outside the repository is refused. Planted breaks: valueFiles
// skipping the glob check; sent.Name not called.
func TestValuesFilesArePathsFromTheRoot(t *testing.T) {
	spec := `{"release":"web","field":"values"}`
	head := "releases:\n- name: web\n  chart: repo/web\n  values:\n"
	for _, c := range []struct{ name, text, want string }{
		{"helmfile.yaml", head + "  - ./values/web.yaml\n  - {replicas: 2}\n  - values/*.yaml\n", "helmfile.yaml:5=values/web.yaml\nhelmfile.yaml:7=values/*.yaml (not literal)"},
		{"deploy/helmfile.yaml", head + "  - web.yaml\n  - git::https://example.com/v.git@x.yaml?ref=main\n  - '{{ .Release.Name }}.yaml'\n", "deploy/helmfile.yaml:5=deploy/web.yaml\ndeploy/helmfile.yaml:6=git::https://example.com/v.git@x.yaml?ref=main (not literal)\ndeploy/helmfile.yaml:7={{ .Release.Name }}.yaml (not literal)"},
		{"helmfile.yaml", head + "  - ../outside.yaml\n", "error: helmfile.yaml:5: "},
		{"helmfile.yaml", "releases:\n- name: web\n  chart: repo/web\n  valuesPathPrefix: v/\n  values: [a.yaml]\n", "helmfile.yaml:5=a.yaml (not literal)"},
	} {
		expectCells(t, spec, c.want, file(c.name, c.text))
	}
}

// A base gives the state its environments, repositories and releases
// before the file's own; a base not sent, a remote one and one outside the
// repository are refused. Planted breaks: layer skipping the base's
// releases; base passing a path sent.Resolve refuses.
func TestABaseIsReadFromTheFilesSent(t *testing.T) {
	base := file("base.yaml", "repositories:\n- name: repo\n  url: https://charts.example.com\nreleases:\n- name: db\n  chart: repo/db\n  version: 0.0.1\n")
	root := "bases:\n- base.yaml\nreleases:\n- name: web\n  chart: repo/web\n"
	expectCells(t, `{"release":"db","field":"version","context":["base.yaml"]}`, "base.yaml:7=0.0.1", file("helmfile.yaml", root), base)
	expectCells(t, `{"repository":"repo","field":"url","context":["base.yaml"]}`, "base.yaml:3=https://charts.example.com", file("helmfile.yaml", root), base)
	expectCells(t, `{"release":"web","field":"chart"}`, "error: helmfile.yaml:2: it reads the base base.yaml", file("helmfile.yaml", root))
	expectCells(t, `{"release":"web","field":"chart"}`, `error: helmfile.yaml:2: the base "git::https://example.com/b.git@base.yaml" is remote, which errata never reads`,
		file("helmfile.yaml", "bases:\n- git::https://example.com/b.git@base.yaml\nreleases:\n- name: web\n  chart: repo/web\n"))
	expectCells(t, `{"release":"web","field":"chart"}`, "error: helmfile.yaml:2: ",
		file("helmfile.yaml", "bases:\n- ../base.yaml\nreleases:\n- name: web\n  chart: repo/web\n"))
}

// An environment's values merge over a base's, or under them with the
// fallback strategy; a repository's url is read as written. Planted
// breaks: mergeBase ignoring mergeStrategy; readRepositories matching
// every name.
func TestEnvironmentsAndRepositories(t *testing.T) {
	base := file("base.yaml", "environments:\n  prod:\n    values: [b.yaml]\n")
	expectCells(t, `{"environment":"prod","field":"values","context":["base.yaml"]}`, "base.yaml:3=b.yaml\nhelmfile.yaml:5=p.yaml",
		file("helmfile.yaml", "bases: [base.yaml]\nenvironments:\n  prod:\n    values:\n    - p.yaml\n"), base)
	expectCells(t, `{"environment":"prod","field":"values","context":["base.yaml"]}`, "helmfile.yaml:5=p.yaml\nbase.yaml:3=b.yaml",
		file("helmfile.yaml", "bases: [base.yaml]\nenvironments:\n  prod:\n    values:\n    - p.yaml\n    mergeStrategy: fallback\n"), base)
	expectCells(t, `{"repository":"repo","field":"url"}`, "helmfile.yaml:5=https://b.example",
		file("helmfile.yaml", "repositories:\n- name: other\n  url: https://a.example\n- name: repo\n  url: https://b.example\n"))
}

// A release's kube context, which tells two releases apart, is the top
// kubeContext: over every release's own, then its own, then the default
// environment's, merged across parts and bases, then helmDefaults', as
// Helmfile gives it; two releases that take one context are refused, and
// two that may, since the file computes a context, are not literal. A
// context is compared as written, so `a` and `' a'` are two. Planted
// breaks: contexts leaving out the override; mergeBase dropping a base
// environment's context; contexts ignoring an environment whose name the
// file computes; fieldOf trimming a context.
func TestKubeContextsTellReleasesApart(t *testing.T) {
	two := "- name: web\n  chart: repo/a\n  kubeContext: a\n- name: web\n  chart: repo/b\n"
	twice := `error: helmfile.yaml:5: the state declares the release "web" twice in one namespace and kube context`
	spec := `{"release":"web","field":"chart"}`
	for _, c := range []struct{ name, text, want string }{
		{"helmfile.yaml", "releases:\n" + two, "helmfile.yaml:3=repo/a\nhelmfile.yaml:6=repo/b"},
		{"helmfile.yaml", "releases:\n" + two + "  kubeContext: b\n", "helmfile.yaml:3=repo/a\nhelmfile.yaml:6=repo/b"},
		{"helmfile.yaml", "releases:\n" + two + "  kubeContext: ' a'\n", "helmfile.yaml:3=repo/a\nhelmfile.yaml:6=repo/b"},
		{"helmfile.yaml", "kubeContext: one\nreleases:\n" + two + "  kubeContext: b\n", strings.Replace(twice, ":5:", ":6:", 1)},
		{"helmfile.yaml", "helmDefaults:\n  kubeContext: a\nreleases:\n" + two, strings.Replace(twice, ":5:", ":7:", 1)},
		{"helmfile.yaml", "environments:\n  default:\n    kubeContext: a\n---\nreleases:\n" + two, strings.Replace(twice, ":5:", ":9:", 1)},
		{"helmfile.yaml", "environments:\n  prod:\n    kubeContext: a\n---\nreleases:\n" + two, "helmfile.yaml:7=repo/a\nhelmfile.yaml:10=repo/b"},
		{"helmfile.yaml", "kubeContext: '{{ .Values.c }}'\nreleases:\n" + two + "  kubeContext: b\n", "helmfile.yaml:4=repo/a (not literal)\nhelmfile.yaml:7=repo/b (not literal)"},
		{"helmfile.yaml.gotmpl", "environments:\n  '{{ .Values.e }}':\n    kubeContext: a\n---\nreleases:\n" + two, "helmfile.yaml.gotmpl:7=repo/a (not literal)\nhelmfile.yaml.gotmpl:10=repo/b (not literal)"},
	} {
		expectCells(t, spec, c.want, file(c.name, c.text))
	}
	base := file("base.yaml", "environments:\n  default:\n    kubeContext: a\n")
	expectCells(t, `{"release":"web","field":"chart","context":["base.yaml"]}`, `error: helmfile.yaml:9: the state declares the release "web" twice`,
		file("helmfile.yaml", "bases: [base.yaml]\nenvironments:\n  default: {}\n---\nreleases:\n"+two), base)
}

// A sub-helmfile is a state of its own, which Helmfile reads after the
// root, and the kind does not follow one: an entry reads it by naming it.
// The root's releases are read as if it named none. Planted break:
// checkStruct refusing the helmfiles key.
func TestASubHelmfileIsNotFollowed(t *testing.T) {
	root := "helmfiles:\n- sub.yaml\nreleases:\n- name: web\n  chart: repo/web\n"
	sub := file("sub.yaml", "releases:\n- name: web\n  namespace: sub\n  chart: repo/sub\n")
	expectCells(t, `{"release":"web","field":"chart"}`, "helmfile.yaml:5=repo/web", file("helmfile.yaml", root))
	expectCells(t, `{"release":"web","field":"chart","context":["sub.yaml"]}`, "helmfile.yaml:5=repo/web", file("helmfile.yaml", root), sub)
	expectCells(t, `{"release":"web","field":"chart"}`, "sub.yaml:4=repo/sub", sub)
}

// With HELMFILE_RENDER_YAML set Helmfile renders a plain .yaml file as a
// template too, and a {{ outside every scalar, as in a comment, may then
// write any YAML, so every value of such a part is not literal; a {{ in a
// scalar or a key is not literal alone. Planted break: hiddenAction
// taking a part whose scalars hold every {{ for wide.
func TestAnActionInAPlainYAMLCommentMakesItsPartWide(t *testing.T) {
	spec := `{"release":"web","field":"version"}`
	expectCells(t, spec, "helmfile.yaml:4=1.0.0 (not literal)", file("helmfile.yaml", "releases:\n- name: web\n  chart: repo/web\n  version: 1.0.0\n  # {{ if false }}\n"))
	expectCells(t, spec, "helmfile.yaml:4=1.0.0", file("helmfile.yaml", "releases:\n- name: web\n  chart: repo/web\n  version: 1.0.0\n  namespace: '{{ .N }}'\n"))
	keyed := "releases:\n- name: web\n  chart: repo/web\n  version: 1.0.0\n  values:\n  - {'{{ k }}': 1}\n"
	expectCells(t, spec, "helmfile.yaml:4=1.0.0", file("helmfile.yaml", keyed))
	expectCells(t, spec, "helmfile.yaml:4=1.0.0 (not literal)", file("helmfile.yaml", keyed+"# {{ c }}\n"))
}
