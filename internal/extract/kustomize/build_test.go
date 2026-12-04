package kustomize

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// tag is a kustomization file that names a manifest, d.yaml, and sets the
// newTag of the image nginx after body.
func tag(body, newTag string) string {
	return body + "images:\n  - name: nginx\n    newTag: \"" + newTag + "\"\n"
}

// deployment is the manifest of a Deployment of the name name, which a
// strategic merge patch of the same text names too.
func deployment(name string) string {
	return "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: " + name + "}\n"
}

// withPatch is files with the overlay's patch, k/p.yaml, which names the
// Deployment web.
func withPatch(files map[string]string) map[string]string {
	files["k/p.yaml"] = deployment("web")
	return files
}

// overBase is a tree of the overlay k over the base base, each file's
// body as given, with the base's manifest.
func overBase(k, base string) map[string]string {
	return map[string]string{"k/kustomization.yaml": k, "base/kustomization.yaml": base, "base/d.yaml": web}
}

// A read returns the value kustomize build gives the field, at the line of
// the file that sets it, as kustomize v0.21's accumulateTarget orders the
// steps: a base's transformers, then the overlay's generators, its
// components and its own transformers. Planted breaks: the overlay's tag
// not taking over the base's, a newName that does not rename, the
// component's namespace before the base's, merge read as replace, replace
// read as merge, the prefixes stacked the wrong way, a patch not marking,
// the patch before namespace marking, a tagSuffix not appended, a digest
// leaving the tag, imageTags not read, a dotted name compared as text, a
// regular expression taken as sure, a generator in another namespace
// matching, a merge with no match taken as sure, a generator plugin not
// marking, an unread step after images not marking, a chart's version
// with a build taken as one release.
func TestTheValueIsTheOneTheBuildApplies(t *testing.T) {
	newTag := Spec{Read: "images", Name: "nginx", Field: "newTag"}
	level := Spec{Read: "configMapGenerator", Name: "app", Key: "LOG_LEVEL"}
	base := "resources: [d.yaml]\n"
	over := "resources: [../base]\n"
	for _, c := range []struct {
		name  string
		files map[string]string
		spec  Spec
		want  string
	}{
		{"overlay tag", overBase(tag(over, "2"), tag(base, "1")), newTag, "2@k/kustomization.yaml:4"},
		{"base renames", overBase(tag(over, "2"), base+"images:\n  - name: nginx\n    newName: reg/nginx\n    newTag: \"1\"\n"), newTag, "1@base/kustomization.yaml:5"},
		{"renamed name", overBase(over+"images: [{name: reg/nginx, newTag: \"3\"}]\n", base+"images: [{name: nginx, newName: reg/nginx}]\n"),
			Spec{Read: "images", Name: "nginx", Field: "newName"}, "reg/nginx@base/kustomization.yaml:2"},
		{"overlay's own manifest", map[string]string{"k/kustomization.yaml": tag("resources: [../base, m.yaml]\n", "2"), "k/m.yaml": strings.Replace(web, "name: web", "name: api", 1),
			"base/kustomization.yaml": tag(base, "1"), "base/d.yaml": web}, newTag, "2@k/kustomization.yaml:4"},
		{"component namespace", map[string]string{"k/kustomization.yaml": over + "components: [../comp]\n", "base/kustomization.yaml": base + "namespace: dev\n", "base/d.yaml": "",
			"comp/kustomization.yaml": "kind: Component\nnamespace: prod\n"}, Spec{Read: "namespace"}, "prod@comp/kustomization.yaml:2"},
		{"prefixes stack", overBase(over+"namePrefix: k-\n", base+"namePrefix: b-\n"), Spec{Read: "namePrefix"}, "k-b-@k/kustomization.yaml:2"},
		{"merge", overBase(over+"configMapGenerator: [{name: app, behavior: merge, literals: [OTHER=x]}]\n", "configMapGenerator: [{name: app, literals: [LOG_LEVEL=info]}]\n"),
			level, "info@base/kustomization.yaml:1"},
		{"component merges last", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: app, literals: [LOG_LEVEL=debug]}]\ncomponents: [../comp]\n",
			"comp/kustomization.yaml": "kind: Component\nconfigMapGenerator:\n  - name: app\n    behavior: merge\n    literals: [LOG_LEVEL=trace]\n"}, level, "trace@comp/kustomization.yaml:5"},
		{"merge after a namespace", overBase(over+"configMapGenerator: [{name: app, behavior: merge, literals: [LOG_LEVEL=debug]}]\n",
			"namespace: dev\nnamePrefix: b-\nnameSuffix: -s\nconfigMapGenerator: [{name: app, literals: [LOG_LEVEL=info]}]\n"), level, "debug@k/kustomization.yaml:2"},
		{"merge by the prefixed name", overBase(over+"configMapGenerator: [{name: b-app, behavior: merge, literals: [LOG_LEVEL=debug]}]\n",
			"namePrefix: b-\nconfigMapGenerator: [{name: app, literals: [LOG_LEVEL=info]}]\n"), level, "debug@k/kustomization.yaml:2"},
		{"another namespace", overBase(over+"configMapGenerator: [{name: app, namespace: b, literals: [LOG_LEVEL=debug]}]\n",
			"configMapGenerator: [{name: app, namespace: a, literals: [LOG_LEVEL=info]}]\n"), level, "info@base/kustomization.yaml:1 debug@k/kustomization.yaml:2"},
		{"merge with a manifest", map[string]string{"k/kustomization.yaml": "resources: [c.yaml]\nconfigMapGenerator: [{name: app, behavior: merge, literals: [LOG_LEVEL=x]}]\n",
			"k/c.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: app}\n"}, level, "x!@k/kustomization.yaml:2"},
		{"patch", withPatch(overBase(over+"patches: [{path: p.yaml}]\n", tag(base, "1"))), newTag, "1!@base/kustomization.yaml:4"},
		{"patch then namespace", map[string]string{"k/kustomization.yaml": "resources: [d.yaml]\npatches: [{path: p.yaml}]\nnamespace: prod\n", "k/d.yaml": deployment("web"),
			"k/p.yaml": deployment("web")}, Spec{Read: "namespace"}, "prod@k/kustomization.yaml:3"},
		{"json patch after namespace", map[string]string{"k/kustomization.yaml": "patchesJson6902: [{path: p.yaml}]\nnamespace: prod\n"}, Spec{Read: "namespace"}, "prod!@k/kustomization.yaml:2"},
		{"replacements after images", map[string]string{"k/kustomization.yaml": tag("replacements: [{path: r.yaml}]\n", "1")}, newTag, "1!@k/kustomization.yaml:4"},
		{"generator plugin", map[string]string{"k/kustomization.yaml": "generators: [g.yaml]\nconfigMapGenerator: [{name: app, literals: [LOG_LEVEL=x]}]\n", "k/g.yaml": ""},
			level, "x!@k/kustomization.yaml:2"},
		{"tag suffix", overBase(over+"images: [{name: nginx, tagSuffix: -x}]\n", tag(base, "1")), newTag, "1-x@k/kustomization.yaml:2"},
		{"digest drops the tag", overBase(over+"images: [{name: nginx, digest: \"sha256:a\"}]\n", tag(base, "1")), Spec{Read: "images", Name: "nginx", Field: "digest"},
			"sha256:a@k/kustomization.yaml:2"},
		{"no tag after a digest", overBase(over+"images: [{name: nginx, digest: \"sha256:a\"}]\n", tag(base, "1")), newTag, ""},
		{"imageTags", map[string]string{"k/kustomization.yaml": "imageTags: [{name: nginx, newTag: \"3\"}]\n"}, newTag, "3@k/kustomization.yaml:1"},
		{"dotted name", map[string]string{"k/kustomization.yaml": "images: [{name: ngin., newTag: \"4\"}, {name: nginxa.b, newTag: \"5\"}]\n"}, newTag, "4@k/kustomization.yaml:1"},
		{"pattern", map[string]string{"k/kustomization.yaml": "images: [{name: \"ng.*\", newTag: \"4\"}]\n"}, newTag, "4!@k/kustomization.yaml:1"},
		{"dot past the name", map[string]string{"k/kustomization.yaml": "images: [{name: nginx.1, newTag: \"4\"}]\n"}, newTag, ""},
		{"no newName", map[string]string{"k/kustomization.yaml": "images: [{name: nginx, newTag: \"4\"}]\n"}, Spec{Read: "images", Name: "nginx", Field: "newName"}, ""},
		{"remote's objects", map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [github.com/o/r/base]\n"}, Spec{Read: "namespace"}, "prod!@k/kustomization.yaml:1"},
		{"chart with no repo", map[string]string{"k/kustomization.yaml": "helmCharts: [{name: c, version: 1.2.3}, {name: c, repo: https://h, version: 1.2.4}, {name: c}]\n"},
			Spec{Read: "helmCharts", Name: "c"}, "1.2.3!@k/kustomization.yaml:1 1.2.4@k/kustomization.yaml:1"},
		{"chart with a build", map[string]string{"k/kustomization.yaml": "helmCharts: [{name: c, repo: https://h, version: 1.2.3+b}]\n"},
			Spec{Read: "helmCharts", Name: "c"}, "1.2.3+b!@k/kustomization.yaml:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.want == "" {
				refused(t, c.files, c.spec, "no kustomization file states")
				return
			}
			if got := run(t, c.files, c.spec); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// A tree kustomize build refuses is refused: a generator that makes a
// ConfigMap again with no merge or replace, one that matches two, two
// bases that make one, and a replace that drops the key leaves none.
// Planted breaks: create taken as merge, two matches taken, the bases not
// compared, replace keeping the key.
func TestAGeneratorKustomizeRefusesIsRefused(t *testing.T) {
	level := Spec{Read: "configMapGenerator", Name: "app", Key: "LOG_LEVEL"}
	gen := func(more string) string {
		return "configMapGenerator: [{name: app" + more + ", literals: [LOG_LEVEL=info]}]\n"
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"again", overBase("resources: [../base]\n"+gen(""), gen("")), `k/kustomization.yaml:2: the ConfigMap generator "app" makes again the ConfigMap base/kustomization.yaml:1 makes`},
		{"two matches", map[string]string{"k/kustomization.yaml": "resources: [../a, ../b]\n" + gen(", behavior: merge"),
			"a/kustomization.yaml": "namespace: a\n" + gen(""), "b/kustomization.yaml": "namespace: b\n" + gen("")},
			`the ConfigMap generator "app" matches the ConfigMaps a/kustomization.yaml:2 and b/kustomization.yaml:2 make`},
		{"two bases", map[string]string{"k/kustomization.yaml": "resources: [../a, ../b]\n", "a/kustomization.yaml": gen(""), "b/kustomization.yaml": gen("")},
			`the ConfigMap "app" in the namespace "default", which a/kustomization.yaml:1 and b/kustomization.yaml:1 make, comes in twice`},
		{"replace", overBase("resources: [../base]\nconfigMapGenerator: [{name: app, behavior: replace, literals: [OTHER=x]}]\n", gen("")),
			`no kustomization file states the key "LOG_LEVEL" of the ConfigMap generator "app" for an object kustomize builds`},
		{"computed name", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: 2024-01-02}]\n"}, `the name of a ConfigMap generator is "2024-01-02"`},
		{"merge with no match", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: app, behavior: merge, literals: [LOG_LEVEL=x]}]\n"},
			`k/kustomization.yaml:1: the ConfigMap generator "app" merges into or replaces a ConfigMap in the namespace "default" that no object of the build is`},
	} {
		t.Run(c.name, func(t *testing.T) { refused(t, c.files, level, c.want) })
	}
}

// kustomize resolves a symlinked directory before it joins a path onto it,
// and its load restrictor refuses an env file or a kustomization file
// whose link leads out of the directory. Planted breaks: the path joined
// onto the directory as written, the env file's link not resolved.
func TestALinkIsFollowedAsKustomizeFollowsIt(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"real/x/overlay/kustomization.yaml": "resources: [../base]\n",
		"real/x/base/kustomization.yaml":    "namespace: kustomize-reads-this\n",
		"base/kustomization.yaml":           "namespace: errata-reads-this\n",
		"e/kustomization.yaml":              "configMapGenerator: [{name: g, envs: [app.env]}]\n",
		"other/app.env":                     "K=v\n",
		"f/x.yaml":                          "namespace: n\n",
	})
	extracttest.Symlink(t, "real/x/overlay", filepath.Join(root, "k"))
	extracttest.Symlink(t, "../other/app.env", filepath.Join(root, "e/app.env"))
	extracttest.Symlink(t, "../f/x.yaml", filepath.Join(root, "g/kustomization.yaml"))
	got, err := extracttest.Run(t, build, Spec{OneFile: core.OneFile{File: "k"}, Read: "namespace"}, root)
	if err != nil || values(got) != "kustomize-reads-this@real/x/base/kustomization.yaml:1" {
		t.Errorf("a symlinked directory: got %q, %v", values(got), err)
	}
	_, err = extracttest.Run(t, build, Spec{OneFile: core.OneFile{File: "e"}, Read: "configMapGenerator", Name: "g", Key: "K"}, root)
	extracttest.WantError(t, err, `the env file "app.env" leads to "other/app.env", outside the kustomization file's directory "e"`)
	_, err = extracttest.Run(t, build, Spec{OneFile: core.OneFile{File: "g"}, Read: "namespace"}, root)
	extracttest.WantError(t, err, `g/kustomization.yaml: leads to "f/x.yaml", outside its directory "g"`)
}

// A tree that names one base on more routes than maxWork steps cover is
// refused: 21 levels of two directories that each name both of the next
// level's are 2^21 routes. No generator makes an object, so only the
// steps bound the walk. It takes seconds, so make slow runs it. Planted
// break: the steps not counted.
func TestManyRoutesAreRefused(t *testing.T) {
	slowOnly(t)
	files := map[string]string{"k/kustomization.yaml": "resources: [../a0, ../b0]\n"}
	for i := range 21 {
		next := fmt.Sprintf("resources: [../a%d, ../b%d]\n", i+1, i+1)
		files[fmt.Sprintf("a%d/kustomization.yaml", i)] = next
		files[fmt.Sprintf("b%d/kustomization.yaml", i)] = next
	}
	files["a21/kustomization.yaml"] = "components: [../c]\n"
	files["b21/kustomization.yaml"] = "components: [../c]\n"
	files["c/kustomization.yaml"] = "kind: Component\nnamePrefix: c-\n"
	refused(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "following the kustomization files takes more than 1048576 steps, the limit")
}

// A field errata does not model makes the values it may change not
// literal, and a field kustomize does not know is refused. Planted breaks:
// vars, configurations or crds not marking the whole build, a labels entry
// with fields not marking, an unknown key taken, a key in another case
// taken, the older helmChartInflationGenerator read as no chart, a
// replicas entry that matches marking, an empty one marking.
func TestAFieldErrataDoesNotModelIsNotLiteral(t *testing.T) {
	ns := Spec{Read: "namespace"}
	newTag := Spec{Read: "images", Name: "nginx", Field: "newTag"}
	over := "resources: [../base]\nnamespace: prod\n"
	for _, c := range []struct {
		name, base string
		spec       Spec
		want       string
	}{
		{"vars", "resources: [d.yaml]\nvars: [{name: V, objref: {kind: Deployment, name: d, apiVersion: apps/v1}}]\n", ns, "prod!@k/kustomization.yaml:2"},
		{"configurations", "resources: [d.yaml]\nconfigurations: [c.yaml]\n", ns, "prod!@k/kustomization.yaml:2"},
		{"crds", "resources: [d.yaml]\ncrds: [c.yaml]\n", ns, "prod!@k/kustomization.yaml:2"},
		{"labels with fields", tag("resources: [d.yaml]\nlabels: [{pairs: {a: b}, fields: [{path: spec/x}]}]\n", "1"), newTag, "1!@base/kustomization.yaml:5"},
		{"labels", tag("resources: [d.yaml]\nlabels: [{pairs: {a: b}}]\n", "1"), newTag, "1@base/kustomization.yaml:5"},
		{"inert fields", "resources: [d.yaml]\ncommonLabels: {a: b}\nsortOptions: {order: legacy}\n", ns, "prod@k/kustomization.yaml:2"},
		{"replicas", "resources: [d.yaml]\nreplicas: [{name: web, count: 2}]\n", ns, "prod@k/kustomization.yaml:2"},
		{"empty replicas", "resources: [d.yaml]\nreplicas: []\n", ns, "prod@k/kustomization.yaml:2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := run(t, overBase(over, c.base), c.spec); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	for _, c := range []struct {
		name, body string
		spec       Spec
		want       string
	}{
		{"unknown", "resources: [d.yaml]\nnamespaces: x\n", ns, `kustomize knows no field "namespaces"`},
		{"another case", "resources: [d.yaml]\nNameSpace: x\n", ns, `"NameSpace" is kustomize's field namespace`},
		{"older charts", "helmChartInflationGenerator: [{chartName: c, chartVersion: 1.0.0}]\n", Spec{Read: "helmCharts", Name: "c"}, "errata does not read the older helmChartInflationGenerator"},
	} {
		t.Run(c.name, func(t *testing.T) {
			refused(t, map[string]string{"k/kustomization.yaml": c.body, "k/d.yaml": web}, c.spec, c.want)
		})
	}
}

// Objects that reach the build twice with one id are refused for every
// read, as kustomize's Append refuses them; on routes that give them other
// namespaces they may still clash, as a cluster scoped object, so their
// values are not literal, and a namespace a file sets over them after
// gives them one id, which kustomize's NamespaceTransformer refuses, or
// may, when something errata does not read may have renamed them, so the
// values are not literal. Planted breaks: the namespace's ids not
// compared, a renamed object refused, a strategic merge patch or a
// targeted one taken as renaming or not, the objects of one origin not
// compared, the namespaces not compared, two namespaces taken as sure,
// the names not read for a read of another field, a plugin's objects
// taken as of unknown names.
func TestADiamondKustomizeRefusesIsRefused(t *testing.T) {
	base := "resources: [d.yaml]\nnamespace: dev\nnamePrefix: p-\nimages: [{name: nginx, newTag: \"1\"}]\nconfigMapGenerator: [{name: app, literals: [K=v]}]\nhelmCharts: [{name: c, version: 1.0.0, repo: r}]\n"
	diamond := func(a, b, base string) map[string]string {
		return map[string]string{"k/kustomization.yaml": "resources: [../a, ../b]\n", "a/kustomization.yaml": "resources: [../base]\n" + a,
			"b/kustomization.yaml": "resources: [../base]\n" + b, "base/kustomization.yaml": base, "base/d.yaml": web}
	}
	for _, s := range []Spec{{Read: "namespace"}, {Read: "namePrefix"}, {Read: "images", Name: "nginx", Field: "newTag"},
		{Read: "configMapGenerator", Name: "app", Key: "K"}, {Read: "helmCharts", Name: "c"}} {
		t.Run(s.Read, func(t *testing.T) {
			refused(t, diamond("", "", base), s, "twice")
		})
	}
	t.Run("remote", func(t *testing.T) {
		refused(t, diamond("", "", "resources: [github.com/o/r/x]\nnamespace: dev\n"), Spec{Read: "namespace"}, "reach the build twice")
	})
	t.Run("generator plugin", func(t *testing.T) {
		files := diamond("", "", "generators: [g.yaml]\n")
		files["base/g.yaml"] = ""
		refused(t, files, Spec{Read: "namespace"}, "the objects the generators plugins of base/kustomization.yaml make reach the build twice")
	})
	t.Run("two prefixes", func(t *testing.T) {
		uncharted := strings.Replace(base, "helmCharts: [{name: c, version: 1.0.0, repo: r}]\n", "", 1)
		if got := run(t, diamond("namePrefix: a-\n", "namePrefix: b-\n", uncharted), Spec{Read: "namespace"}); got != "dev@base/kustomization.yaml:2" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a namespace over two", func(t *testing.T) {
		files := diamond("namespace: a\n", "namespace: b\n", "resources: [d.yaml]\n")
		files["top/kustomization.yaml"] = "resources: [../k]\nnamespace: prod\n"
		refused(t, files, Spec{OneFile: core.OneFile{File: "top"}, Read: "namespace"},
			"top/kustomization.yaml: the objects base/kustomization.yaml makes reach the build twice, on two routes that give them the same names and namespace, which kustomize refuses; here its namespace gives them one id, which kustomize's NamespaceTransformer refuses as an ID conflict")
	})
	t.Run("a component twice", func(t *testing.T) {
		refused(t, map[string]string{"k/kustomization.yaml": "components: [../comp, ../comp]\n", "comp/kustomization.yaml": "kind: Component\nresources: [d.yaml]\nnamespace: nx\n", "comp/d.yaml": web},
			Spec{Read: "namespace"}, "NamespaceTransformer refuses as an ID conflict")
	})
	t.Run("two ConfigMaps", func(t *testing.T) {
		gen := "configMapGenerator: [{name: app, literals: [K=v]}]\n"
		refused(t, map[string]string{"k/kustomization.yaml": "resources: [../a, ../b]\nnamespace: prod\n", "a/kustomization.yaml": "namespace: a\n" + gen, "b/kustomization.yaml": "namespace: b\n" + gen},
			Spec{Read: "configMapGenerator", Name: "app", Key: "K"}, `the ConfigMap "app" in the namespace "prod"`)
	})
	t.Run("a namespace over a route a strategic merge patch keeps", func(t *testing.T) {
		files := diamond("namespace: a\npatches: [{path: p.yaml}]\n", "namespace: b\n", "resources: [d.yaml]\n")
		files["a/p.yaml"] = web
		files["top/kustomization.yaml"] = "resources: [../k]\nnamespace: prod\n"
		refused(t, files, Spec{OneFile: core.OneFile{File: "top"}, Read: "namespace"}, "NamespaceTransformer refuses as an ID conflict")
	})
	t.Run("a namespace over a route a targeted strategic merge patch keeps", func(t *testing.T) {
		files := diamond("namespace: a\npatches: [{path: p.yaml, target: {kind: Deployment}}]\n", "namespace: b\n", "resources: [d.yaml]\n")
		files["a/p.yaml"] = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: other}\n"
		files["top/kustomization.yaml"] = "resources: [../k]\nnamespace: prod\n"
		refused(t, files, Spec{OneFile: core.OneFile{File: "top"}, Read: "namespace"}, "NamespaceTransformer refuses as an ID conflict")
	})
	t.Run("a namespace over a route a JSON patch may rename", func(t *testing.T) {
		files := diamond("namespace: a\npatches: [{path: j.yaml, target: {kind: Deployment}}]\n", "namespace: b\n", "resources: [d.yaml]\n")
		files["a/j.yaml"] = "- {op: replace, path: /metadata/name, value: other}\n"
		files["top/kustomization.yaml"] = "resources: [../k]\nnamespace: prod\n"
		if got := run(t, files, Spec{OneFile: core.OneFile{File: "top"}, Read: "namespace"}); got != "prod!@top/kustomization.yaml:2" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("two namespaces", func(t *testing.T) {
		if got := run(t, diamond("namespace: a\n", "namespace: b\n", base), Spec{Read: "images", Name: "nginx", Field: "newTag"}); got != "1!@base/kustomization.yaml:4" {
			t.Errorf("got %q", got)
		}
	})
}

// A key inside an entry is matched as kustomize's decoder matches it, Go's
// encoding/json ignoring case, so a key that is a field in another case,
// which kustomize reads as that field, is refused, and so is a key that is
// no field, which kustomize refuses. A map of free keys, such as a label's
// pairs, takes any. Planted breaks: the entries not checked, a key in
// another case taken, the generator options not checked.
func TestAKeyInsideAnEntryIsReadAsKustomizeDecodesIt(t *testing.T) {
	newTag := Spec{Read: "images", Name: "nginx", Field: "newTag"}
	level := Spec{Read: "configMapGenerator", Name: "app", Key: "LOG_LEVEL"}
	over := "resources: [../base]\n"
	base := "resources: [d.yaml]\n"
	images := overBase(over+"images: [{name: nginx, newTag: \"2\"}]\n", base+"images: [{name: nginx, newTag: \"1\"}]\n")
	merge := func(entry string) map[string]string {
		return overBase(over+"configMapGenerator: [{"+entry+"}]\n", base+"configMapGenerator: [{name: app, literals: [LOG_LEVEL=info]}]\n")
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		spec  Spec
		want  string
	}{
		{"NewTag", overBase(over+"images: [{name: nginx, NewTag: \"2\"}]\n", base+"images: [{name: nginx, newTag: \"1\"}]\n"), newTag,
			`k/kustomization.yaml: line 2: "NewTag" is kustomize's field newTag of an item of images, which it reads in any case`},
		{"newtag", overBase(over+"images: [{name: nginx, newtag: \"2\"}]\n", base+"images: [{name: nginx, newTag: \"1\"}]\n"), newTag, `"newtag" is kustomize's field newTag`},
		{"Name of an image", overBase(over+"images: [{Name: nginx, newTag: \"2\"}]\n", base+"images: [{name: nginx, newTag: \"1\"}]\n"), newTag, `"Name" is kustomize's field name of an item of images`},
		{"NEWNAME", overBase(over+"images: [{name: nginx, newTag: \"2\"}]\n", base+"images: [{name: nginx, NEWNAME: reg/nginx, newTag: \"1\"}]\n"), newTag,
			`base/kustomization.yaml: line 2: "NEWNAME" is kustomize's field newName`},
		{"Literals", merge("name: app, behavior: merge, Literals: [LOG_LEVEL=debug]"), level, `"Literals" is kustomize's field literals of an item of configMapGenerator`},
		{"Name of a generator", merge("Name: app, behavior: merge, literals: [LOG_LEVEL=debug]"), level, `"Name" is kustomize's field name of an item of configMapGenerator`},
		{"Envs", merge("name: app, behavior: merge, Envs: [a.env]"), level, `"Envs" is kustomize's field envs`},
		{"newTags", overBase(over+"images: [{name: nginx, newTags: \"2\"}]\n", base+"images: [{name: nginx, newTag: \"1\"}]\n"), newTag,
			`kustomize knows no field "newTags" of an item of images and refuses the file`},
		{"literal", merge("name: app, behavior: merge, literal: [LOG_LEVEL=debug]"), level, `kustomize knows no field "literal" of an item of configMapGenerator`},
		{"options", merge("name: app, behavior: merge, literals: [LOG_LEVEL=debug], options: {DisableNameSuffixHash: true}"), level,
			`"DisableNameSuffixHash" is kustomize's field disableNameSuffixHash of options of an item of configMapGenerator`},
		{"Version of a chart", map[string]string{"k/kustomization.yaml": "helmCharts: [{name: c, Version: 1.0.0, repo: r}]\n"}, Spec{Read: "helmCharts", Name: "c"},
			`"Version" is kustomize's field version of an item of helmCharts`},
		{"label fields", map[string]string{"k/kustomization.yaml": tag("resources: [d.yaml]\nlabels: [{pairs: {a: b}, fields: [{Path: spec/x}]}]\n", "1"), "k/d.yaml": web}, newTag,
			`"Path" is kustomize's field path of an item of fields of an item of labels`},
		{"secret", map[string]string{"k/kustomization.yaml": tag("resources: [d.yaml]\nsecretGenerator: [{name: s, Type: Opaque}]\n", "1"), "k/d.yaml": web}, newTag,
			`"Type" is kustomize's field type of an item of secretGenerator`},
	} {
		t.Run(c.name, func(t *testing.T) { refused(t, c.files, c.spec, c.want) })
	}
	free := "resources: [d.yaml]\nlabels: [{pairs: {Any: b}, includeSelectors: true}]\nsecretGenerator: [{name: s, type: Opaque, options: {labels: {X: z}}}]\n" +
		"helmCharts: [{name: c, version: 1.0.0, repo: r, valuesInline: {Name: x}}]\n"
	if got := run(t, map[string]string{"k/kustomization.yaml": tag(free, "1"), "k/d.yaml": web}, newTag); got != "1!@k/kustomization.yaml:7" {
		t.Errorf("free keys: got %q", got)
	}
	if got := run(t, images, newTag); got != "2@k/kustomization.yaml:2" {
		t.Errorf("every key in its case: got %q", got)
	}
}

// The JSON keys of the structs kustomize api v0.21.3 decodes a
// kustomization file into, each with its Go type, from its source
// (types/kustomization.go, typemeta.go, image.go, configmapargs.go,
// secretargs.go, generatorargs.go, kvpairsources.go, generatoroptions.go,
// helmchartargs.go, labels.go, fieldspec.go, objectmeta.go, replica.go,
// sortoptions.go, patch.go, selector.go, patchargs.go,
// patchstrategicmerge.go, var.go, replacementfield.go, replacement.go and kyaml's resid/resid.go and resid/gvk.go), the
// inline structs' keys with their holder's. When errata moves to a newer
// kustomize, these lists are read again from that source.
var entryFields = map[string]map[string]string{
	"Kustomization": {
		"kind": "string", "apiVersion": "string", "metadata": "*ObjectMeta", "openapi": "map[string]string",
		"namePrefix": "string", "nameSuffix": "string", "namespace": "string", "commonLabels": "map[string]string",
		"labels": "[]Label", "commonAnnotations": "map[string]string", "patchesStrategicMerge": "[]PatchStrategicMerge",
		"patchesJson6902": "[]Patch", "patches": "[]Patch", "images": "[]Image", "imageTags": "[]Image",
		"replacements": "[]ReplacementField", "replicas": "[]Replica", "vars": "[]Var", "sortOptions": "*SortOptions",
		"resources": "[]string", "components": "[]string", "crds": "[]string", "bases": "[]string",
		"configMapGenerator": "[]ConfigMapArgs", "secretGenerator": "[]SecretArgs", "helmGlobals": "*HelmGlobals",
		"helmCharts": "[]HelmChart", "helmChartInflationGenerator": "[]HelmChartArgs", "generatorOptions": "*GeneratorOptions",
		"configurations": "[]string", "generators": "[]string", "transformers": "[]string", "validators": "[]string",
		"buildMetadata": "[]string",
	},
	"Image": {"name": "string", "newName": "string", "tagSuffix": "string", "newTag": "string", "digest": "string"},
	"ConfigMapArgs": {
		"namespace": "string", "name": "string", "behavior": "string", "literals": "[]string", "files": "[]string",
		"envs": "[]string", "env": "string", "options": "*GeneratorOptions",
	},
	"SecretArgs": {
		"namespace": "string", "name": "string", "behavior": "string", "literals": "[]string", "files": "[]string",
		"envs": "[]string", "env": "string", "options": "*GeneratorOptions", "type": "string",
	},
	"GeneratorOptions": {"labels": "map[string]string", "annotations": "map[string]string", "disableNameSuffixHash": "bool", "immutable": "bool"},
	"HelmChart": {
		"name": "string", "version": "string", "repo": "string", "releaseName": "string", "namespace": "string",
		"additionalValuesFiles": "[]string", "valuesFile": "string", "valuesInline": "map[string]interface{}",
		"valuesMerge": "string", "includeCRDs": "bool", "skipHooks": "bool", "apiVersions": "[]string",
		"kubeVersion": "string", "nameTemplate": "string", "skipTests": "bool", "debug": "bool", "devel": "bool",
	},
	"Label": {
		"pairs": "map[string]string", "includeSelectors": "bool", "includeTemplates": "bool",
		"includeVolumeClaimTemplates": "bool", "fields": "[]FieldSpec",
	},
	"FieldSpec":         {"group": "string", "version": "string", "kind": "string", "path": "string", "create": "bool"},
	"ObjectMeta":        {"name": "string", "namespace": "string", "labels": "map[string]string", "annotations": "map[string]string"},
	"Replica":           {"name": "string", "count": "int64"},
	"SortOptions":       {"order": "SortOrder", "legacySortOptions": "*LegacySortOptions"},
	"LegacySortOptions": {"orderFirst": "[]string", "orderLast": "[]string"},
	"HelmGlobals":       {"chartHome": "string", "configHome": "string"},
	"HelmChartArgs": {
		"chartName": "string", "chartVersion": "string", "chartRepoUrl": "string", "chartHome": "string",
		"chartRepoName": "string", "helmBin": "string", "helmHome": "string", "values": "string",
		"valuesLocal": "map[string]interface{}", "valuesMerge": "string", "releaseName": "string",
		"releaseNamespace": "string", "extraArgs": "[]string",
	},
	"Patch": {"path": "string", "patch": "string", "target": "*Selector", "options": "*PatchArgs"},
	"Selector": {
		"group": "string", "version": "string", "kind": "string", "name": "string", "namespace": "string",
		"annotationSelector": "string", "labelSelector": "string",
	},
	"PatchArgs": {"allowNameChange": "bool", "allowKindChange": "bool"},
	"Var":       {"name": "string", "objref": "Target", "fieldref": "FieldSelector"},
	"Target": {
		"apiVersion": "string", "group": "string", "version": "string", "kind": "string", "name": "string",
		"namespace": "string",
	},
	"FieldSelector":    {"fieldPath": "string"},
	"ReplacementField": {"path": "string", "source": "*SourceSelector", "targets": "[]*TargetSelector", "sourceValue": "*string"},
	"SourceSelector": {
		"group": "string", "version": "string", "kind": "string", "name": "string", "namespace": "string",
		"fieldPath": "string", "options": "*FieldOptions",
	},
	"TargetSelector": {"select": "*Selector", "reject": "[]*Selector", "fieldPaths": "[]string", "options": "*FieldOptions"},
	"FieldOptions":   {"delimiter": "string", "index": "int", "encoding": "string", "create": "bool"},
}

// goShapes are the shapes of the Go types entryFields names that are no
// struct of it: SortOrder and PatchStrategicMerge are strings.
var goShapes = map[string]shape{
	"string": aString, "*string": aString, "SortOrder": aString, "bool": aBool, "int64": anInt, "int": anInt,
	"[]string": strs, "[]PatchStrategicMerge": strs, "map[string]string": strMap, "map[string]interface{}": freeMap,
}

// sameShapes fails t on each key of the struct name whose shape in o is
// not its Go type's, and on a key only one of them holds, going on into
// each struct o holds.
func sameShapes(t *testing.T, name string, o object) {
	t.Helper()
	want := entryFields[name]
	if got, keys := slices.Sorted(maps.Keys(o)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, keys) {
		t.Errorf("%s: errata checks %v, kustomize's keys are %v", name, got, keys)
	}
	for key, goType := range want {
		f := o[key]
		s, ok := goShapes[goType]
		inner, isList := strings.CutPrefix(goType, "[]")
		switch {
		case ok:
		case isList:
			s, inner = structs, strings.TrimPrefix(inner, "*")
		default:
			s, inner = aStruct, strings.TrimPrefix(goType, "*")
		}
		if f.shape != s {
			t.Errorf("%s.%s: errata checks shape %d, kustomize's type is %s", name, key, f.shape, goType)
			continue
		}
		if !ok {
			sameShapes(t, inner, f.keys)
		}
	}
}

// Each struct's keys are the ones errata checks a mapping against, no
// more and no fewer, each in the shape of its Go type, and every key of
// Kustomization has a row of fields. Planted breaks: a key left out of a
// struct, a key in another shape.
func TestEveryFieldOfEachEntryIsKnown(t *testing.T) {
	sameShapes(t, "Kustomization", kustomizationKeys)
	if got, want := slices.Sorted(maps.Keys(fields)), slices.Sorted(maps.Keys(kustomizationKeys)); !slices.Equal(got, want) {
		t.Errorf("fields holds %v, kustomizationKeys %v", got, want)
	}
}

// A file kustomize refuses is refused, or gives only values that are not
// literal, never a literal one: each row is a probe of a field in a shape
// or of a type kustomize's decoder refuses (decode), a replicas item that
// matches nothing, or a key its label transformer cannot write (build), or
// a file it builds (builds), as kubectl kustomize (kustomize v5.8.1, api
// v0.21.3) built each on 2026-11-28, 2026-11-29 and 2026-12-01 with a
// ConfigMap or a Deployment as d.yaml. Each row gives the refusal or the
// values errata reads. vars and replacements entries are checked inside
// as kustomize decodes them. A vars or replacements entry makes every value
// the build writes not literal, since errata cannot tell which entry
// matches nothing; a chart's version stays literal beside one, unless a
// replacements entry names a file, which kustomize decodes and errata
// does not read (mayBeLiteral). A replicas entry that names no object of
// the build is refused; beside a chart, whose objects errata cannot read,
// it leaves the values the build writes not literal.
// Planted breaks: a shape not compared, null not let through, a
// non-mapping item of a list of structs let through, the values of a map
// of strings not checked, a number read as a string, a quoted string read
// as a boolean, a replicas item with no name let through, a plain word
// read as a boolean, a plain fraction read as an integer, a typing tag let
// through where a string goes, a free map's .inf let through, a typed key of a map of
// strings let through, a free map's null key let through, an integer with
// an underscore refused, a !!bool tag refused where a boolean goes, the
// chart's version marked beside a vars entry, a replacements file not
// marking it.
func TestAFieldInAShapeKustomizeRefusesIsRefused(t *testing.T) {
	specs := map[string]Spec{
		"ns": {Read: "namespace"}, "img": {Read: "images", Name: "nginx", Field: "newTag"},
		"chart": {Read: "helmCharts", Name: "c"}, "cm": {Read: "configMapGenerator", Name: "app", Key: "K"},
	}
	for _, line := range strings.Split(strings.TrimSpace(shapeCases), "\n") {
		c := strings.Split(line, "\t")
		t.Run(c[0], func(t *testing.T) {
			s := specs[c[1]]
			s.File = "k/kustomization.yaml"
			files := map[string]string{"k/kustomization.yaml": strings.ReplaceAll(c[3], `\n`, "\n") + "\n", "k/d.yaml": web, "k/p.yaml": "a: 1\n"}
			vs, err := extracttest.Run(t, build, s, extracttest.Tracked(t, files))
			got := values(vs)
			if err != nil {
				got = strings.TrimPrefix(err.Error(), "k/kustomization.yaml: ")
			}
			if got != c[4] {
				t.Errorf("got %q, want %q", got, c[4])
			}
			if !mayBeLiteral(c[1], c[2]) && slices.ContainsFunc(vs, func(v check.Value) bool { return !v.NotLiteral }) {
				t.Errorf("kustomize refuses the file, and errata reads the literal %q", got)
			}
		})
	}
}

// mayBeLiteral reports whether a row of the spec named spec, which
// kustomize gives verdict, may read a literal value: one that builds, and
// a chart's version wherever kustomize decodes the file. The version is
// the file's own text, which no step of the build changes, so a build
// that fails on its objects leaves it literal (the owner, 2026-12-01).
func mayBeLiteral(spec, verdict string) bool {
	return verdict == "builds" || spec == "chart" && verdict != "decode"
}

// shapeCases are the rows of TestAFieldInAShapeKustomizeRefusesIsRefused:
// name, spec, kustomize's verdict, the file with \n for each line break,
// and what errata gives.
const shapeCases = `
metadata-list	ns	decode	namespace: prod\nresources: [d.yaml]\nmetadata: [{name: k}]	line 3: metadata is a sequence, where kustomize reads a mapping
metadata-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nmetadata: k	line 3: metadata is a scalar, where kustomize reads a mapping
metadata-labels-list	ns	decode	namespace: prod\nresources: [d.yaml]\nmetadata: {labels: [a]}	line 3: labels of metadata is a sequence, where kustomize reads a mapping
metadata-name-map	ns	decode	namespace: prod\nresources: [d.yaml]\nmetadata: {name: {a: b}}	line 3: name of metadata is a mapping, where kustomize reads a string
openapi-list	ns	decode	namespace: prod\nresources: [d.yaml]\nopenapi: [a]	line 3: openapi is a sequence, where kustomize reads a mapping
openapi-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nopenapi: a	line 3: openapi is a scalar, where kustomize reads a mapping
commonLabels-list	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: [a]	line 3: commonLabels is a sequence, where kustomize reads a mapping
commonLabels-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: a	line 3: commonLabels is a scalar, where kustomize reads a mapping
commonLabels-nested	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: {a: {b: c}}	line 3: the value of "a" in commonLabels is a mapping, where kustomize reads a string
commonLabels-number	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: {a: 1}	line 3: the value of "a" in commonLabels is "1", which kustomize's YAML 1.1 loader reads as a number or a boolean, where kustomize reads a string; write it in quotes
commonAnnotations-list	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonAnnotations: [a]	line 3: commonAnnotations is a sequence, where kustomize reads a mapping
labels-map	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: {pairs: {a: b}}	line 3: labels is a mapping, where kustomize reads a list
labels-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: a	line 3: labels is a scalar, where kustomize reads a list
labels-item-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [a]	line 3: an item of labels is a scalar, where kustomize reads a mapping
labels-pairs-list	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: [a]}]	line 3: pairs of an item of labels is a sequence, where kustomize reads a mapping
labels-includeSelectors-str	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: "true"}]	line 3: includeSelectors of an item of labels is the string "true", where kustomize reads a boolean
psm-map	ns	decode	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: {a: b}	line 3: patchesStrategicMerge is a mapping, where kustomize reads a list
psm-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: p.yaml	line 3: patchesStrategicMerge is a scalar, where kustomize reads a list
patches-map	ns	decode	namespace: prod\nresources: [d.yaml]\npatches: {path: p.yaml}	line 3: patches is a mapping, where kustomize reads a list
patches-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\npatches: p.yaml	line 3: patches is a scalar, where kustomize reads a list
patches-target-list	ns	decode	namespace: prod\nresources: [d.yaml]\npatches: [{path: p.yaml, target: [{kind: ConfigMap}]}]	line 3: target of an item of patches is a sequence, where kustomize reads a mapping
pj-map	ns	decode	namespace: prod\nresources: [d.yaml]\npatchesJson6902: {path: p.yaml}	line 3: patchesJson6902 is a mapping, where kustomize reads a list
images-map	ns	decode	namespace: prod\nresources: [d.yaml]\nimages: {name: nginx, newTag: "2"}	line 3: images is a mapping, where kustomize reads a list
images-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nimages: nginx	line 3: images is a scalar, where kustomize reads a list
images-item-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nimages: [nginx]	line 3: an item of images is a scalar, where kustomize reads a mapping
images-newTag-list	ns	decode	namespace: prod\nresources: [d.yaml]\nimages: [{name: nginx, newTag: [a]}]	line 3: newTag of an item of images is a sequence, where kustomize reads a string
imageTags-map	ns	decode	namespace: prod\nresources: [d.yaml]\nimageTags: {name: nginx}	line 3: imageTags is a mapping, where kustomize reads a list
replacements-map	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: {path: r.yaml}	line 3: replacements is a mapping, where kustomize reads a list
replicas-map	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: {name: web}	line 3: replicas is a mapping, where kustomize reads a list
replicas-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: web	line 3: replicas is a scalar, where kustomize reads a list
replicas-item-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [web]	line 3: an item of replicas is a scalar, where kustomize reads a mapping
replicas-count-str	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: "2"}]	line 3: count of an item of replicas is the string "2", where kustomize reads an integer
replicas-count-list	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: [2]}]	line 3: count of an item of replicas is a sequence, where kustomize reads an integer
vars-map	ns	decode	namespace: prod\nresources: [d.yaml]\nvars: {name: v}	line 3: vars is a mapping, where kustomize reads a list
sortOptions-list	ns	decode	namespace: prod\nresources: [d.yaml]\nsortOptions: [{order: fifo}]	line 3: sortOptions is a sequence, where kustomize reads a mapping
sortOptions-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nsortOptions: fifo	line 3: sortOptions is a scalar, where kustomize reads a mapping
sortOptions-legacy-list	ns	decode	namespace: prod\nresources: [d.yaml]\nsortOptions: {order: legacy, legacySortOptions: [{orderFirst: [Pod]}]}	line 3: legacySortOptions of sortOptions is a sequence, where kustomize reads a mapping
sortOptions-orderFirst-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nsortOptions: {order: legacy, legacySortOptions: {orderFirst: Pod, orderLast: [Pod]}}	line 3: orderFirst of legacySortOptions of sortOptions is a scalar, where kustomize reads a list
crds-map	ns	decode	namespace: prod\nresources: [d.yaml]\ncrds: {a: b}	line 3: crds is a mapping, where kustomize reads a list
cmg-map	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: {name: c, literals: [a=b]}	line 3: configMapGenerator is a mapping, where kustomize reads a list
cmg-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: c	line 3: configMapGenerator is a scalar, where kustomize reads a list
cmg-item-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [c]	line 3: an item of configMapGenerator is a scalar, where kustomize reads a mapping
cmg-literals-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: c, literals: a=b}]	line 3: literals of an item of configMapGenerator is a scalar, where kustomize reads a list
cmg-options-list	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: c, literals: [a=b], options: [{immutable: true}]}]	line 3: options of an item of configMapGenerator is a sequence, where kustomize reads a mapping
sg-map	ns	decode	namespace: prod\nresources: [d.yaml]\nsecretGenerator: {name: s, literals: [a=b]}	line 3: secretGenerator is a mapping, where kustomize reads a list
sg-literals-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nsecretGenerator: [{name: s, literals: a=b}]	line 3: literals of an item of secretGenerator is a scalar, where kustomize reads a list
helmGlobals-list	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmGlobals: [{chartHome: c}]	line 3: helmGlobals is a sequence, where kustomize reads a mapping
helmGlobals-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmGlobals: c	line 3: helmGlobals is a scalar, where kustomize reads a mapping
helmCharts-map	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: {name: c}	line 3: helmCharts is a mapping, where kustomize reads a list
helmCharts-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: c	line 3: helmCharts is a scalar, where kustomize reads a list
helmCharts-valuesInline-list	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, valuesInline: [a]}]	line 3: valuesInline of an item of helmCharts is a sequence, where kustomize reads a mapping
hcig-map	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmChartInflationGenerator: {chartName: c}	line 3: helmChartInflationGenerator is a mapping, where kustomize reads a list
generatorOptions-list	ns	decode	namespace: prod\nresources: [d.yaml]\ngeneratorOptions: [{immutable: true}]	line 3: generatorOptions is a sequence, where kustomize reads a mapping
generatorOptions-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\ngeneratorOptions: x	line 3: generatorOptions is a scalar, where kustomize reads a mapping
generatorOptions-labels-list	ns	decode	namespace: prod\nresources: [d.yaml]\ngeneratorOptions: {labels: [a]}	line 3: labels of generatorOptions is a sequence, where kustomize reads a mapping
configurations-map	ns	decode	namespace: prod\nresources: [d.yaml]\nconfigurations: {a: b}	line 3: configurations is a mapping, where kustomize reads a list
generators-map	ns	decode	namespace: prod\nresources: [d.yaml]\ngenerators: {a: b}	line 3: generators is a mapping, where kustomize reads a list
transformers-map	ns	decode	namespace: prod\nresources: [d.yaml]\ntransformers: {a: b}	line 3: transformers is a mapping, where kustomize reads a list
validators-map	ns	decode	namespace: prod\nresources: [d.yaml]\nvalidators: {a: b}	line 3: validators is a mapping, where kustomize reads a list
validators-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nvalidators: v.yaml	line 3: validators is a scalar, where kustomize reads a list
buildMetadata-map	ns	decode	namespace: prod\nresources: [d.yaml]\nbuildMetadata: {a: b}	line 3: buildMetadata is a mapping, where kustomize reads a list
buildMetadata-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\nbuildMetadata: originAnnotations	line 3: buildMetadata is a scalar, where kustomize reads a list
resources-map	ns	decode	namespace: prod\nresources: {a: d.yaml}	line 2: resources is a mapping, where kustomize reads a list
components-scalar	ns	decode	namespace: prod\nresources: [d.yaml]\ncomponents: c	line 3: components is a scalar, where kustomize reads a list
bases-map	ns	decode	namespace: prod\nresources: [d.yaml]\nbases: {a: b}	line 3: bases is a mapping, where kustomize reads a list
kind-list	ns	decode	namespace: prod\nresources: [d.yaml]\nkind: [Kustomization]	line 3: kind is a sequence, where kustomize reads a string
apiVersion-map	ns	decode	namespace: prod\nresources: [d.yaml]\napiVersion: {a: b}	line 3: apiVersion is a mapping, where kustomize reads a string
namespace-list	ns	decode	namespace: [prod]\nresources: [d.yaml]	line 1: namespace is a sequence, where kustomize reads a string
namePrefix-map	ns	decode	namespace: prod\nresources: [d.yaml]\nnamePrefix: {a: b}	line 3: namePrefix is a mapping, where kustomize reads a string
null-metadata	ns	builds	namespace: prod\nresources: [d.yaml]\nmetadata: null	prod@k/kustomization.yaml:1
null-replicas-item	ns	build	namespace: prod\nresources: [d.yaml]\nreplicas: [null]	line 3: an item of replicas names no object, which kustomize refuses as matching none
null-helmGlobals	ns	builds	namespace: prod\nresources: [d.yaml]\nhelmGlobals: ~	prod@k/kustomization.yaml:1
null-commonLabels-value	ns	builds	namespace: prod\nresources: [d.yaml]\ncommonLabels: {a: null}	prod@k/kustomization.yaml:1
img-imageTags-map	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nimageTags: {name: x}	line 3: imageTags is a mapping, where kustomize reads a list
img-digest-list	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2", digest: [a]}]	line 2: digest of an item of images is a sequence, where kustomize reads a string
img-item-scalar	img	decode	resources: [d.yaml]\nimages: [nginx, {name: nginx, newTag: "2"}]	line 2: an item of images is a scalar, where kustomize reads a mapping
img-other-name-list	img	decode	resources: [d.yaml]\nimages: [{name: [x]}, {name: nginx, newTag: "2"}]	line 2: name of an item of images is a sequence, where kustomize reads a string
img-replicas-map	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nreplicas: {name: web}	line 3: replicas is a mapping, where kustomize reads a list
chart-valuesInline-list	chart	decode	helmCharts: [{name: c, version: 1.0.0, repo: https://r.example, valuesInline: [a]}]	line 1: valuesInline of an item of helmCharts is a sequence, where kustomize reads a mapping
chart-apiVersions-scalar	chart	decode	helmCharts: [{name: c, version: 1.0.0, repo: https://r.example, apiVersions: v1}]	line 1: apiVersions of an item of helmCharts is a scalar, where kustomize reads a list
chart-includeCRDs-str	chart	decode	helmCharts: [{name: c, version: 1.0.0, repo: https://r.example, includeCRDs: "yes"}]	line 1: includeCRDs of an item of helmCharts is the string "yes", where kustomize reads a boolean
chart-other-name-list	chart	decode	helmCharts: [{name: [c]}, {name: c, version: 1.0.0, repo: https://r.example}]	line 1: name of an item of helmCharts is a sequence, where kustomize reads a string
chart-other-item-scalar	chart	decode	helmCharts: [x, {name: c, version: 1.0.0, repo: https://r.example}]	line 1: an item of helmCharts is a scalar, where kustomize reads a mapping
chart-other-entry-valuesInline	chart	decode	helmCharts: [{name: d, valuesInline: [a]}, {name: c, version: 1.0.0, repo: https://r.example}]	line 1: valuesInline of an item of helmCharts is a sequence, where kustomize reads a mapping
cm-options-list	cm	decode	configMapGenerator: [{name: app, literals: [K=v], options: [{immutable: true}]}]	line 1: options of an item of configMapGenerator is a sequence, where kustomize reads a mapping
cm-options-labels-list	cm	decode	configMapGenerator: [{name: app, literals: [K=v], options: {labels: [a]}}]	line 1: labels of options of an item of configMapGenerator is a sequence, where kustomize reads a mapping
cm-options-hash-str	cm	decode	configMapGenerator: [{name: app, literals: [K=v], options: {disableNameSuffixHash: "true"}}]	line 1: disableNameSuffixHash of options of an item of configMapGenerator is the string "true", where kustomize reads a boolean
cm-item-scalar	cm	decode	configMapGenerator: [x, {name: app, literals: [K=v]}]	line 1: an item of configMapGenerator is a scalar, where kustomize reads a mapping
cm-other-literals-scalar	cm	decode	configMapGenerator: [{name: b, literals: a=b}, {name: app, literals: [K=v]}]	line 1: literals of an item of configMapGenerator is a scalar, where kustomize reads a list
count-plain-str	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: abc}]	line 3: count of an item of replicas is "abc", which kustomize's YAML 1.1 loader does not read as an integer
count-bool	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: true}]	line 3: count of an item of replicas is "true", which kustomize's YAML 1.1 loader does not read as an integer
count-float	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: 2.5}]	line 3: count of an item of replicas is "2.5", which kustomize's YAML 1.1 loader does not read as an integer
count-float-whole	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: 2.0}]	line 3: count of an item of replicas is "2.0", which kustomize's YAML 1.1 loader does not read as an integer
count-hex	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: 0x2}]	prod@k/kustomization.yaml:1
count-int-tag-str	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: !!int "2"}]	prod@k/kustomization.yaml:1
incsel-plain-str	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: maybe}]	line 3: includeSelectors of an item of labels is "maybe", which kustomize's YAML 1.1 loader does not read as a boolean
incsel-number	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: 1}]	line 3: includeSelectors of an item of labels is "1", which kustomize's YAML 1.1 loader does not read as a boolean
dnsh-plain-str	ns	decode	namespace: prod\nresources: [d.yaml]\ngeneratorOptions: {disableNameSuffixHash: abc}	line 3: disableNameSuffixHash of generatorOptions is "abc", which kustomize's YAML 1.1 loader does not read as a boolean
meta-name-int-tag	ns	decode	namespace: prod\nresources: [d.yaml]\nmetadata: {name: !!int 3}	line 3: name of metadata is "3" tagged !!int, which kustomize reads as no string, where it reads a string
label-bool-tag	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: {a: !!bool true}	line 3: the value of "a" in commonLabels is "true" tagged !!bool, which kustomize reads as no string, where it reads a string
label-float-tag	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: {a: !!float 1}	line 3: the value of "a" in commonLabels is "1" tagged !!float, which kustomize reads as no string, where it reads a string
order-int-tag	ns	decode	namespace: prod\nresources: [d.yaml]\nsortOptions: {order: !!int 1}	line 3: order of sortOptions is "1" tagged !!int, which kustomize reads as no string, where it reads a string
meta-name-custom-tag	ns	builds	namespace: prod\nresources: [d.yaml]\nmetadata: {name: !foo bar}	prod@k/kustomization.yaml:1
meta-name-binary-tag	ns	builds	namespace: prod\nresources: [d.yaml]\nmetadata: {name: !!binary aGk=}	prod@k/kustomization.yaml:1
meta-name-ts-tag	ns	builds	namespace: prod\nresources: [d.yaml]\nmetadata: {name: !!timestamp 2024-01-02}	prod@k/kustomization.yaml:1
pt-options-str	ns	decode	namespace: prod\nresources: [d.yaml]\npatches: [{path: p.yaml, options: {allowNameChange: "true"}}]	line 3: allowNameChange of options of an item of patches is the string "true", where kustomize reads a boolean
meta-merge	ns	builds	namespace: prod\nresources: [d.yaml]\nmetadata: {<<: {name: a}}	prod@k/kustomization.yaml:1
dup-ns	ns	builds	namespace: a\nresources: [d.yaml]\nnamespace: prod	line 3: key "namespace" is repeated in one mapping
newtag-int-tag	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: !!int 2}]	line 2: newTag of an item of images is "2" tagged !!int, which kustomize reads as no string, where it reads a string
replicas-nomatch-ns	ns	build	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: nothere, count: 2}]	k/kustomization.yaml:3: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
replicas-match-ns	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: 2}]	prod@k/kustomization.yaml:1
replicas-nomatch-img	img	build	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nreplicas: [{name: nothere, count: 2}]	k/kustomization.yaml:3: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
replicas-nomatch-cm	cm	build	configMapGenerator: [{name: app, literals: [K=v]}]\nreplicas: [{name: nothere, count: 2}]	k/kustomization.yaml:2: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
replicas-nomatch-chart	chart	build	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nreplicas: [{name: nothere, count: 2}]	1.0.0@k/kustomization.yaml:1
vars-map-chart	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nvars: {a: b}	line 2: vars is a mapping, where kustomize reads a list
repl-map-chart	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nreplacements: {path: r.yaml}	line 2: replacements is a mapping, where kustomize reads a list
vars-badkey-chart	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nvars: [{nope: 1}]	line 2: kustomize knows no field "nope" of an item of vars and refuses the file
vars-badkey-ns	ns	decode	namespace: prod\nresources: [d.yaml]\nvars: [{nope: 1}]	line 3: kustomize knows no field "nope" of an item of vars and refuses the file
vars-map-cm	cm	decode	configMapGenerator: [{name: app, literals: [K=v]}]\nvars: {a: b}	line 2: vars is a mapping, where kustomize reads a list
vars-map-img	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nvars: {a: b}	line 3: vars is a mapping, where kustomize reads a list
repl-map-img	img	decode	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nreplacements: {path: r.yaml}	line 3: replacements is a mapping, where kustomize reads a list
repl-badkey-ns	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: [{nope: 1}]	line 3: kustomize knows no field "nope" of an item of replacements and refuses the file
vars-objref-badkey	ns	decode	namespace: prod\nresources: [d.yaml]\nvars: [{name: V, objref: {nope: 1}}]	line 3: kustomize knows no field "nope" of objref of an item of vars and refuses the file
vars-fieldref-badkey	ns	decode	namespace: prod\nresources: [d.yaml]\nvars: [{name: V, objref: {kind: Deployment, name: web}, fieldref: {nope: 1}}]	line 3: kustomize knows no field "nope" of fieldref of an item of vars and refuses the file
vars-fieldref-list	ns	decode	namespace: prod\nresources: [d.yaml]\nvars: [{name: V, objref: {kind: Deployment, name: web}, fieldref: [a]}]	line 3: fieldref of an item of vars is a sequence, where kustomize reads a mapping
repl-source-badkey	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: [{source: {nope: 1}}]	line 3: kustomize knows no field "nope" of source of an item of replacements and refuses the file
repl-select-badkey	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: [{targets: [{select: {nope: 1}}]}]	line 3: kustomize knows no field "nope" of select of an item of targets of an item of replacements and refuses the file
repl-index-str	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: [{source: {kind: Deployment, name: web, options: {index: x}}}]	line 3: index of options of source of an item of replacements is "x", which kustomize's YAML 1.1 loader does not read as an integer
repl-create-str	ns	decode	namespace: prod\nresources: [d.yaml]\nreplacements: [{targets: [{select: {kind: Deployment}, options: {create: "true"}}]}]	line 3: create of options of an item of targets of an item of replacements is the string "true", where kustomize reads a boolean
vars-match-ns	ns	builds	namespace: prod\nresources: [d.yaml]\nvars: [{name: V, objref: {kind: Deployment, name: web, apiVersion: apps/v1}, fieldref: {fieldPath: metadata.name}}]	prod!@k/kustomization.yaml:1
repl-sourcevalue-ns	ns	builds	namespace: prod\nresources: [d.yaml]\nreplacements: [{sourceValue: x, targets: [{select: {kind: Deployment}, reject: [{name: other}], fieldPaths: [metadata.labels.a], options: {create: true, index: 0, delimiter: "-", encoding: ""}}]}]	prod!@k/kustomization.yaml:1
repl-group-ns	ns	builds	namespace: prod\nresources: [d.yaml]\nreplacements: [{source: {group: apps, version: v1, kind: Deployment, name: web, namespace: default}, targets: [{select: {kind: Deployment}, fieldPaths: [metadata.labels.a], options: {create: true}}]}]	prod!@k/kustomization.yaml:1
vars-nomatch-chart	chart	build	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nvars: [{name: V, objref: {kind: Deployment, name: nothere, apiVersion: apps/v1}}]	1.0.0@k/kustomization.yaml:1
repl-nomatch-chart	chart	build	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nreplacements: [{source: {kind: Deployment, name: nothere}, targets: [{select: {kind: Deployment}, fieldPaths: [metadata.labels.a]}]}]	1.0.0@k/kustomization.yaml:1
repl-path-chart	chart	build	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nreplacements: [{path: p.yaml}]	1.0.0@k/kustomization.yaml:1
vinline-inf	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: .inf}}]	line 1: valuesInline of an item of helmCharts holds ".inf", a float kustomize cannot write as JSON, and refuses
vinline-nan-ns	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: .nan}}]	line 3: valuesInline of an item of helmCharts holds ".nan", a float kustomize cannot write as JSON, and refuses
vlocal-inf	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmChartInflationGenerator: [{chartName: c, valuesLocal: {a: .inf}}]	line 3: valuesLocal of an item of helmChartInflationGenerator holds ".inf", a float kustomize cannot write as JSON, and refuses
label-key-int	ns	build	namespace: prod\nresources: [d.yaml]\ncommonLabels: {1: a}	line 3: the key "1" in commonLabels, quoted or not, is one kustomize writes back as no string and refuses
lit-number-item	cm	decode	configMapGenerator: [{name: app, literals: [K=v, 1]}]	line 1: an item of literals of an item of configMapGenerator is "1", which kustomize's YAML 1.1 loader reads as a number or a boolean, where kustomize reads a string; write it in quotes
annot-key-bool	ns	build	namespace: prod\nresources: [d.yaml]\ncommonAnnotations: {true: a}	line 3: the key "true" in commonAnnotations, quoted or not, is one kustomize writes back as no string and refuses
count-custom-tag	ns	decode	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: !foo 2}]	line 3: count of an item of replicas is "2" tagged !foo, where kustomize reads an integer
count-float-tag	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: !!float 2}]	line 3: count of an item of replicas is "2" tagged !!float, where kustomize reads an integer
incsel-custom-tag	ns	decode	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: !foo true}]	line 3: includeSelectors of an item of labels is "true" tagged !foo, where kustomize reads a boolean
incsel-yes	ns	builds	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: yes}]	prod@k/kustomization.yaml:1
label-key-quoted	ns	build	namespace: prod\nresources: [d.yaml]\ncommonLabels: {"1": a}	line 3: the key "1" in commonLabels, quoted or not, is one kustomize writes back as no string and refuses
newtag-str-tag	img	builds	resources: [d.yaml]\nimages: [{name: nginx, newTag: !!str 2}]	2@k/kustomization.yaml:2
pairs-key-int	ns	build	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {2: a}}]	line 3: the key "2" in pairs of an item of labels, quoted or not, is one kustomize writes back as no string and refuses
vinline-float-tag-inf	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: !!float -.inf}}]	line 3: valuesInline of an item of helmCharts holds "-.inf", a float kustomize cannot write as JSON, and refuses
vinline-list-inf	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: [.inf]}}]	line 3: valuesInline of an item of helmCharts holds ".inf", a float kustomize cannot write as JSON, and refuses
vinline-nested-nan	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: {b: .NaN}}}]	line 3: valuesInline of an item of helmCharts holds ".NaN", a float kustomize cannot write as JSON, and refuses
vinline-null-key	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {~: a}}]	line 1: valuesInline of an item of helmCharts holds the key "~", quoted or not, which unquoted is null, no key kustomize takes, and refuses
vinline-nested-null-key	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: {~: b}}}]	line 1: valuesInline of an item of helmCharts holds the key "~", quoted or not, which unquoted is null, no key kustomize takes, and refuses
vlocal-null-key	ns	decode	namespace: prod\nresources: [d.yaml]\nhelmChartInflationGenerator: [{chartName: c, valuesLocal: {a: {~: b}}}]	line 3: valuesLocal of an item of helmChartInflationGenerator holds the key "~", quoted or not, which unquoted is null, no key kustomize takes, and refuses
vinline-quoted-null-key	chart	builds	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {"~": a}}]	line 1: valuesInline of an item of helmCharts holds the key "~", quoted or not, which unquoted is null, no key kustomize takes, and refuses
vinline-null-word-key	chart	decode	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {a: [{Null: b}]}}]	line 1: valuesInline of an item of helmCharts holds the key "Null", quoted or not, which unquoted is null, no key kustomize takes, and refuses
key-null-label	ns	decode	namespace: prod\nresources: [d.yaml]\ncommonLabels: {~: a}	line 3: the key "~" in commonLabels, quoted or not, is one kustomize writes back as no string and refuses
count-underscore	ns	builds	namespace: prod\nresources: [d.yaml]\nreplicas: [{name: web, count: 1_0}]	prod@k/kustomization.yaml:1
incsel-bool-tag	ns	builds	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: !!bool true}]	prod@k/kustomization.yaml:1
verbatim-bool-incsel	ns	builds	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {a: b}, includeSelectors: !<tag:yaml.org,2002:bool> true}]	prod@k/kustomization.yaml:1
`

// An unknown key inside a field errata does not read refuses the file, as
// kustomize's decoder refuses it, though the field changes no value errata
// reads; a map of free keys there takes any key. Planted breaks: each
// table left out of entryKeys.
func TestAnUnknownKeyInAFieldErrataDoesNotReadIsRefused(t *testing.T) {
	ns := Spec{Read: "namespace"}
	head := "namespace: prod\nresources: [d.yaml]\n"
	for _, c := range []struct{ name, field, want string }{
		{"replicas", "replicas: [{name: web, cont: 2}]\n", `kustomize knows no field "cont" of an item of replicas`},
		{"helmGlobals", "helmGlobals: {chartHom: charts}\n", `kustomize knows no field "chartHom" of helmGlobals`},
		{"metadata", "metadata: {name: k, label: {a: b}}\n", `kustomize knows no field "label" of metadata`},
		{"sortOptions", "sortOptions: {order: legacy, legacySortOptions: {orderFirst: [Namespace], orderlast: []}}\n", `"orderlast" is kustomize's field orderLast of legacySortOptions of sortOptions`},
		{"sortOptions order", "sortOptions: {orders: fifo}\n", `kustomize knows no field "orders" of sortOptions`},
		{"helmChartInflationGenerator", "helmChartInflationGenerator: [{chartName: c, chartRepoURL: r}]\n", `"chartRepoURL" is kustomize's field chartRepoUrl of an item of helmChartInflationGenerator`},
		{"patches", "patches: [{path: p.yaml, targets: {kind: Deployment}}]\n", `kustomize knows no field "targets" of an item of patches`},
		{"patches target", "patches: [{path: p.yaml, target: {kind: Deployment, labelselector: a=b}}]\n", `"labelselector" is kustomize's field labelSelector of target of an item of patches`},
		{"patches options", "patches: [{path: p.yaml, options: {allowNameChanges: true}}]\n", `kustomize knows no field "allowNameChanges" of options of an item of patches`},
		{"patchesJson6902", "patchesJson6902: [{path: p.yaml, target: {kind: Deployment, names: web}}]\n", `kustomize knows no field "names" of target of an item of patchesJson6902`},
	} {
		t.Run(c.name, func(t *testing.T) {
			refused(t, map[string]string{"k/kustomization.yaml": head + c.field, "k/d.yaml": web, "k/p.yaml": "a: 1\n"}, ns, c.want)
		})
	}
	known := head + "metadata: {name: k, namespace: ns, labels: {Any: b}, annotations: {X: z}}\n" +
		"sortOptions: {order: legacy, legacySortOptions: {orderFirst: [Namespace], orderLast: [Pod]}}\nhelmGlobals: {chartHome: c, configHome: h}\n" +
		"helmChartInflationGenerator: [{chartName: c, chartHome: c, valuesLocal: {Any: x}}]\n"
	if got := run(t, map[string]string{"k/kustomization.yaml": known, "k/d.yaml": web}, ns); got != "prod!@k/kustomization.yaml:1" {
		t.Errorf("known keys: got %q", got)
	}
	patched := head + "patches: [{path: p.yaml, target: {group: apps, version: v1, kind: Deployment, name: web, namespace: ns, annotationSelector: a, labelSelector: b}, options: {allowNameChange: true, allowKindChange: true}}]\n"
	if got := run(t, map[string]string{"k/kustomization.yaml": patched, "k/d.yaml": web, "k/p.yaml": matchPatch}, ns); got != "prod@k/kustomization.yaml:1" {
		t.Errorf("known patch keys: got %q", got)
	}
}

// A tag errata sets that kustomize's image pattern does not allow, or a
// digest, stops every later entry matching, as kustomize's IsImageMatched
// matches the whole reference; so does a suffix of such bytes after the
// manifest's tag. A digest alone and then a suffix leave the suffix as
// the tag. A newName or newTag kustomize's Split would part otherwise is
// not literal. An entry that matches only by a digest other than sha256,
// which kustomize v5.8.3 matches and v5.8.1 does not, leaves the value
// not literal. Planted breaks: the name matched alone once a file set the
// tag, the suffix after the manifest's tag not read, a digest's suffix
// dropped, a sha512 digest's match taken as sure, any match after a
// digest taken as unsure, a digest no entry matches taken as unsure.
func TestATagKustomizesPatternRejectsStopsLaterEntries(t *testing.T) {
	newTag := Spec{Read: "images", Name: "nginx", Field: "newTag"}
	over := "resources: [../base]\n"
	base := "resources: [d.yaml]\n"
	img := func(entry string) string { return "images: [{name: nginx, " + entry + "}]\n" }
	for _, c := range []struct {
		name  string
		files map[string]string
		spec  Spec
		want  string
	}{
		{"tag with +", overBase(over+img(`newTag: "2"`), base+img(`newTag: "1+b"`)), newTag, "1+b@base/kustomization.yaml:2"},
		{"tag and suffix in one entry", overBase(over+img(`newTag: "2"`), base+img(`newTag: "1", tagSuffix: "+b"`)), newTag, "2@k/kustomization.yaml:2"},
		{"suffix with + on the manifest's tag", overBase(over+img(`newTag: "2"`), base+img(`tagSuffix: "+b"`)), newTag, ""},
		{"suffix with - on the manifest's tag", overBase(over+img(`newTag: "2"`), base+img(`tagSuffix: "-b"`)), newTag, "2@k/kustomization.yaml:2"},
		{"digest with +", overBase(over+img(`digest: "sha256:c"`), base+img(`digest: "sha256:a+b"`)), Spec{Read: "images", Name: "nginx", Field: "digest"}, "sha256:a+b@base/kustomization.yaml:2"},
		{"newTag after a sha512 digest", overBase(over+img(`newTag: "2"`), base+img(`digest: "sha512:a"`)), newTag, "2!@k/kustomization.yaml:2"},
		{"newTag after a sha256 digest", overBase(over+img(`newTag: "2"`), base+img(`digest: "sha256:a"`)), newTag, "2@k/kustomization.yaml:2"},
		{"newTag after a sha512 digest it does not match", overBase(over+img(`newTag: "2"`), base+img(`digest: "sha512:a+"`)), newTag, ""},
		{"a sha512 digest no entry matches", overBase(over+img(`newTag: "2"`), base+img(`digest: "sha512:a+"`)), Spec{Read: "images", Name: "nginx", Field: "digest"}, "sha512:a+@base/kustomization.yaml:2"},
		{"suffix after a digest", overBase(over+img(`tagSuffix: "-x"`), base+img(`digest: "sha256:a"`)), newTag, "-x@k/kustomization.yaml:2"},
		{"tag with @", map[string]string{"k/kustomization.yaml": img(`newTag: "1@a:b"`)}, newTag, "1@a:b!@k/kustomization.yaml:1"},
		{"newName with a tag", map[string]string{"k/kustomization.yaml": img(`newName: "nginx:x"`)}, Spec{Read: "images", Name: "nginx", Field: "newName"}, "nginx:x!@k/kustomization.yaml:1"},
		{"newName with a port", map[string]string{"k/kustomization.yaml": img(`newName: "reg:5000/nginx"`)}, Spec{Read: "images", Name: "nginx", Field: "newName"}, "reg:5000/nginx@k/kustomization.yaml:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.want == "" {
				refused(t, c.files, c.spec, "no kustomization file states")
				return
			}
			if got := run(t, c.files, c.spec); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// diamond is a tree of depth levels of two directories, a and b, that each
// name both of the next level's, under k/kustomization.yaml, k, with the
// leaves leaf; 2^(depth+1) routes reach the leaves.
func diamond(k, leaf string, depth int) map[string]string {
	files := map[string]string{"k/kustomization.yaml": "resources: [../a0, ../b0]\n" + k}
	for i := range depth {
		next := fmt.Sprintf("resources: [../a%d, ../b%d]\n", i+1, i+1)
		files[fmt.Sprintf("a%d/kustomization.yaml", i)] = next
		files[fmt.Sprintf("b%d/kustomization.yaml", i)] = next
	}
	files[fmt.Sprintf("a%d/kustomization.yaml", depth)] = leaf
	files[fmt.Sprintf("b%d/kustomization.yaml", depth)] = leaf
	return files
}

// images is n images entries for names no image has, then one for nginx.
func images(n int) string {
	var b strings.Builder
	b.WriteString("images:\n")
	for i := range n {
		fmt.Fprintf(&b, "  - {name: x%d, newTag: \"1\"}\n", i)
	}
	b.WriteString("  - {name: nginx, newTag: \"2\"}\n")
	return b.String()
}

// Each images entry run over each object is a step, so 2000 entries over
// the 1024 objects a diamond of 9 levels brings to its top are refused at
// the step limit, before errata runs them. Planted break: the entries not
// counted.
func TestTransformWorkIsCounted(t *testing.T) {
	refused(t, diamond(images(2000), "namePrefix: p-\n", 9), Spec{Read: "images", Name: "nginx", Field: "newTag"}, "takes more than 1048576 steps, the limit")
	if got := run(t, diamond(images(20), "namePrefix: p-\n", 9), Spec{Read: "images", Name: "nginx", Field: "newTag"}); got != "2@k/kustomization.yaml:23" {
		t.Errorf("20 entries: got %q", got)
	}
}

// The diamond of the verify pass, whose leaves each hold 2000 entries
// that run on each of the 1024 routes to them, is refused at the step
// limit once about 500 routes have run theirs. It takes a second, so make
// slow runs it. Planted break: the entries not counted.
func TestADiamondOfManyEntriesIsBounded(t *testing.T) {
	slowOnly(t)
	refused(t, diamond("", images(2000), 9), Spec{Read: "images", Name: "nginx", Field: "newTag"}, "takes more than 1048576 steps, the limit")
}

// An entry kustomize matches against the objects of the build, a patch
// with no target, a generator's merge or replace and a replicas entry, is
// refused when it matches none, or more than one where kustomize takes
// one, and a path that names no file is refused, as kubectl kustomize
// (kustomize v5.8.1, api v0.21.3) built each row on 2026-11-29 or
// 2026-12-01: builds or fails. The matching follows kustomize's ids, the names and namespaces an
// object has had included, the cluster scoped kinds and the kinds
// prefixes skip. A row kustomize fails gives no literal value, but for a
// chart's version (mayBeLiteral). An empty patch, and a patch of an empty
// list, does nothing, with a target or none. A patch's $patch and an
// internal annotation count as YAML decodes their keys. Planted
// breaks: an object's previous ids not matched, the namespace not
// compared, the version not compared, a cluster scoped kind given a
// namespace, every kind given the prefix, the namespace not set, the
// prefix not set, a patch's ids not read, a JSON patch with no target let
// through, a generator's merge not matched, a generator's object not
// added, a replicas entry matching any object, a generator's file not
// checked, a plugin's path not checked, a missing file not named so, a
// target over two patches let through, an empty patchesStrategicMerge let
// through, two objects of one id let through on joining and after a
// namespace, a generator with no name let through, the internal
// annotations read in a patch and in a manifest, a $patch not renaming,
// a patch's or a generator's second match let through, a Namespace not
// renamed by a namespace, a List taken as an object, an object errata
// cannot identify not counted (a remote's, a chart's, a plugin's, one a
// step it does not read may rename), a transformers entry not counted, a
// lone renamed object counted, two objects in two namespaces under openapi
// not counted, a JSON patch in flow style read, an empty manifest taken
// as opaque, an empty patch file read, an empty list read as a JSON
// patch, an unsure stream of no objects counted, a patchesStrategicMerge
// entry errata cannot read not counted, an escaped $patch or internal
// annotation key read as written, a patchesStrategicMerge list taken as a
// JSON patch. A patch kustomize may not apply leaves no value literal but
// a chart's version: a JSON patch with an operation, a strategic merge
// patch that states more than its object's id, and a patchesJson6902
// entry, since errata does not read an object's fields. Planted breaks: a
// patch that changes a field not marking, a JSON patch's or a strategic
// merge patch's change not counted, a field beside the id or in metadata
// beside the name not counted, the namespace taken as a change, a
// patchesJson6902 entry not counted, a chart's version marked, a labels
// entry with fields not counted as failing, $patch taken as part of the
// id, the name reference walk or a file's own walks left out, each key
// walked dropped from it, a labels entry with includeVolumeClaimTemplates
// not counted as failing, a list's second item not walked.
func TestAnEntryThatMatchesNoObjectIsRefused(t *testing.T) {
	specs := map[string]Spec{"ns": {Read: "namespace"}, "img": {Read: "images", Name: "nginx", Field: "newTag"}, "chart": {Read: "helmCharts", Name: "c"},
		"cm": {Read: "configMapGenerator", Name: "app", Key: "K"}}
	for _, line := range strings.Split(strings.TrimSpace(matchCases), "\n") {
		c := strings.Split(line, "\t")
		t.Run(c[0], func(t *testing.T) {
			s := specs[c[1]]
			s.File = "k/kustomization.yaml"
			files := map[string]string{"k/kustomization.yaml": lines(c[3]), "outside.yaml": "a: 1\n"}
			dirs := []string{"k/"}
			if c[4] != "-" {
				files["k/base/kustomization.yaml"] = lines(c[4])
				dirs = append(dirs, "k/base/")
			}
			for _, d := range dirs {
				for name, text := range matchFiles {
					files[d+name] = text
				}
			}
			vs, err := extracttest.Run(t, build, s, extracttest.Tracked(t, files))
			got := values(vs)
			if err != nil {
				got = err.Error()
			}
			if got != c[5] {
				t.Errorf("got %q, want %q", got, c[5])
			}
			if !mayBeLiteral(c[1], c[2]) && slices.ContainsFunc(vs, func(v check.Value) bool { return !v.NotLiteral }) {
				t.Errorf("kustomize refuses the tree, and errata reads the literal %q", got)
			}
		})
	}
}

// lines is the row text with \n for each line break, and \\n for a \n in
// a quoted YAML string, as printf %b reads it.
func lines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(text, `\\n`, "\x00"), `\n`, "\n"), "\x00", `\n`) + "\n"
}

// matchFiles are the manifests and patches each directory of a row of
// matchCases holds: the Deployment web, a patch of the Deployment
// nothere, a patch of web, a JSON patch, a ClusterRole and a ConfigMap,
// and a Namespace and a CustomResourceDefinition; then web again, in a
// file of its own and twice in one file, the patch of web twice, a patch
// with no document and one with an empty map, ConfigMaps in other
// namespaces, a ClusterRole in a namespace, a second Namespace, a
// ConfigMap with kustomize's previousNames annotation, a List and a
// StatefulSet; a builtin generator of the ConfigMap cfg, a builtin
// transformer that puts p- before every name, the Deployment p-web, the
// Widget w, of a custom kind, in two namespaces, and an openapi schema
// that makes that kind cluster scoped; last, objects that hold a scalar
// where a builtin transformer's field spec walks on: volumes and envFrom
// (name reference), a Widget's containers (images), a Deployment's spec
// and selector, a CronJob's jobTemplate metadata, and a StatefulSet's
// volumeClaimTemplates metadata, and a CustomResourceDefinition's
// conversion webhook (namespace).
var matchFiles = map[string]string{
	"d.yaml":      matchDeployment,
	"p.yaml":      "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: nothere}\nspec: {replicas: 3}\n",
	"m.yaml":      matchPatch,
	"j.yaml":      "- {op: add, path: /spec/replicas, value: 3}\n",
	"c.yaml":      "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: cr}\n---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg}\n",
	"n.yaml":      "apiVersion: v1\nkind: Namespace\nmetadata: {name: dev}\n---\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: crd}\n",
	"e.yaml":      matchDeployment,
	"dd.yaml":     matchDeployment + "---\n" + matchDeployment,
	"mm.yaml":     matchPatch + "---\n" + matchPatch,
	"x.yaml":      "# nothing\n",
	"o.yaml":      "{}\n",
	"ca.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c, namespace: a}\n",
	"cb.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c, namespace: b}\n",
	"cd.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: cfg, namespace: default}\n",
	"crb.yaml":    "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: cr, namespace: b}\n",
	"ns2.yaml":    "apiVersion: v1\nkind: Namespace\nmetadata: {name: stage}\n",
	"pn.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: new, annotations: {internal.config.kubernetes.io/previousNames: old, internal.config.kubernetes.io/previousKinds: ConfigMap, internal.config.kubernetes.io/previousNamespaces: default}}\n",
	"l.yaml":      "apiVersion: v1\nkind: List\nmetadata: {name: lst}\nitems: [{apiVersion: v1, kind: ConfigMap, metadata: {name: lc}}]\n",
	"s.yaml":      "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: web}\n",
	"g.yaml":      "apiVersion: builtin\nkind: ConfigMapGenerator\nmetadata: {name: cfg}\nliterals: [a=b]\noptions: {disableNameSuffixHash: true}\n",
	"t.yaml":      "apiVersion: builtin\nkind: PrefixSuffixTransformer\nmetadata: {name: t}\nprefix: p-\nfieldSpecs: [{path: metadata/name}]\n",
	"pw.yaml":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: p-web}\n",
	"wa.yaml":     "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w, namespace: a}\n",
	"wb.yaml":     "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w, namespace: b}\n",
	"z.yaml":      "",
	"js.yaml":     `[{"op": "add", "path": "/spec/replicas", "value": 3}]` + "\n",
	"je.yaml":     "[]\n",
	"mp.yaml.j2":  matchPatch,
	"dx.yaml":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\n\"\\x24patch\": delete\n",
	"ax.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n  annotations:\n    \"internal.config.kubernetes.io\\x2FallowNameChange\": enabled\n",
	"af.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n  annotations:\n    ? \"internal.config.kubernetes.io\\\n      /allowNameChange\"\n    : enabled\n",
	"px.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: new\n  annotations:\n    \"internal.config.kubernetes.io\\x2FpreviousNames\": old\n    \"internal.config.kubernetes.io\\x2FpreviousKinds\": ConfigMap\n    \"internal.config.kubernetes.io\\x2FpreviousNamespaces\": default\n",
	"dv.yaml":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {volumes: 5, containers: [{name: n, image: nginx:1}]}}}\n",
	"de.yaml":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {containers: [{name: n, image: nginx:1, envFrom: 5}]}}}\n",
	"wc.yaml":     "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {template: {spec: {containers: 5}}}\n",
	"dsp.yaml":    "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: 5\n",
	"dsel.yaml":   "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {selector: 5, template: {spec: {containers: [{name: n, image: nginx:1}]}}}\n",
	"cj.yaml":     "apiVersion: batch/v1\nkind: CronJob\nmetadata: {name: cj}\nspec: {jobTemplate: {metadata: 5}}\n",
	"sv.yaml":     "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: st}\nspec: {volumeClaimTemplates: [{metadata: 5}]}\n",
	"cv.yaml":     "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: crd}\nspec: {conversion: {webhook: 5}}\n",
	"wd.yaml":     "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {head: {template: {spec: {containers: [5]}}}}\n",
	"wn.yaml":     "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {head: {template: {spec: {containers: [null]}}}}\n",
	"cdd.yaml":    "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: ws.ex.com}\nspec: {a: {containers: [5]}}\n",
	"rbs.yaml":    "apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nmetadata: {name: rb}\nroleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: r}\nsubjects: [5]\n",
	"dg.yaml":     "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {containers: [{name: n, image: \"nginx@sha512:abc\"}]}}}\n",
	"dg2.yaml":    "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {containers: [{name: n, image: \"nginx@sha256:abc\"}]}}}\n",
	"cjv.yaml":    "apiVersion: batch/v1\nkind: CronJob\nmetadata: {name: cj}\nspec: {jobTemplate: {spec: {template: {spec: {volumes: [{name: v, image: 5}]}}}}}\n",
	"pv2.yaml":    "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec: {volumes: [{name: a}, 5], containers: [{name: n, image: busybox}]}\n",
	"sn.yaml":     matchAccount + "namespace: null}]\n" + matchRole,
	"sne.yaml":    matchAccount + "namespace: \"\"}]\n" + matchRole,
	"wim.yaml":    "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {a: {template: {spec: {containers: [{name: n, image: {repository: nginx, tag: \"1\"}}]}}}}\n",
	"wvr.yaml":    "apiVersion: ex.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {volumes: [{name: v, image: {reference: {a: b}}}]}\n",
	"schema.json": `{"swagger": "2.0", "info": {"title": "x", "version": "v1"}, "paths": {"/apis/ex.com/v1/widgets/{name}": {"get": {"x-kubernetes-group-version-kind": {"group": "ex.com", "version": "v1", "kind": "Widget"}}}}}`,
}

// matchDeployment and matchPatch are the Deployment web and a patch of it
// that states only its id, so it changes no field and leaves a value
// literal.
const (
	matchDeployment = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {replicas: 1, selector: {matchLabels: {a: b}}, template: {metadata: {labels: {a: b}}, spec: {containers: [{name: n, image: nginx:1}]}}}\n"
	matchPatch      = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\n"
)

// matchAccount is a RoleBinding up to its ServiceAccount subject's
// namespace, and matchRole the Role it binds, after it.
const (
	matchAccount = "apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nmetadata: {name: rb}\nroleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: r}\nsubjects: [{kind: ServiceAccount, name: a, "
	matchRole    = "---\napiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata: {name: r}\n"
)

// matchCases are the rows of TestAnEntryThatMatchesNoObjectIsRefused:
// name, spec, kustomize's verdict, the kustomization file with \n for each
// line break, the base's at k/base or -, and what errata gives. The
// verdict is that of every supported release, kustomize v5.8.1 (kubectl
// kustomize) to v5.8.3, or parts where they differ: one fails, or they
// write different values.
const matchCases = `
base-replicas-ns	ns	fails	namespace: prod\nresources: [base]	resources: [d.yaml]\nreplicas: [{name: nothere, count: 2}]	k/base/kustomization.yaml:2: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
cm-env-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, envs: [missing.env]}]	-	k/kustomization.yaml:3: a generator names "missing.env", which the repository does not hold; kustomize refuses it
cm-files-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, files: [missing.txt]}]	-	k/kustomization.yaml:3: a generator names "missing.txt", which the repository does not hold; kustomize refuses it
cm-merge-nobase	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, behavior: merge, literals: [a=b]}]	-	k/kustomization.yaml:3: the ConfigMap generator "x" merges into or replaces a ConfigMap in the namespace "default" that no object of the build is, which kustomize refuses
cm-merge-nobase-cm	cm	fails	configMapGenerator: [{name: app, literals: [K=v]}, {name: x, behavior: merge, literals: [a=b]}]	-	k/kustomization.yaml:1: the ConfigMap generator "x" merges into or replaces a ConfigMap in the namespace "default" that no object of the build is, which kustomize refuses
cm-replace-nobase	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, behavior: replace, literals: [a=b]}]	-	k/kustomization.yaml:3: the ConfigMap generator "x" merges into or replaces a ConfigMap in the namespace "default" that no object of the build is, which kustomize refuses
configurations-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigurations: [missing.yaml]	-	prod!@k/kustomization.yaml:1
crds-missing	ns	fails	namespace: prod\nresources: [d.yaml]\ncrds: [missing.yaml]	-	prod!@k/kustomization.yaml:1
generators-missing	ns	fails	namespace: prod\nresources: [d.yaml]\ngenerators: [missing.yaml]	-	k/kustomization.yaml:3: generators names "missing.yaml", which the repository does not hold; kustomize refuses it
inline-smp-nomatch	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: nothere}, spec: {replicas: 3}}"}]	-	k/kustomization.yaml:3: the patch names the Deployment "nothere" of apps/v1 in the namespace "default", which no object of the build is, which kustomize refuses
pe-empty	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: z.yaml}]	-	prod@k/kustomization.yaml:1
pe-empty-tgt	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: z.yaml, target: {kind: Deployment}}]	-	prod@k/kustomization.yaml:1
j-empty-notgt	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: je.yaml}]	-	prod@k/kustomization.yaml:1
j-empty-tgt	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: je.yaml, target: {kind: Deployment}}]	-	prod@k/kustomization.yaml:1
j-empty-inline	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "[]"}]	-	prod@k/kustomization.yaml:1
psm-json	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [js.yaml]	-	k/kustomization.yaml:3: the patchesStrategicMerge entry holds a list, where kustomize reads objects, and refuses it as missing their metadata
psm-json-empty	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [je.yaml]	-	k/kustomization.yaml:3: the patchesStrategicMerge entries hold no patch, which kustomize refuses as empty
psm-tmpl-empty	ns	builds	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [z.yaml, mp.yaml.j2]	-	prod!@k/kustomization.yaml:1
hid-empty	ns	builds	namespace: prod\nresources: [base, d.yaml, s.yaml]	resources: [x.yaml]\npatches: [{path: m.yaml, target: {kind: Deployment}, options: {allowNameChange: true}}]	prod@k/kustomization.yaml:1
pd-x24	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: dx.yaml}]\nreplicas: [{name: web, count: 2}]	-	prod!@k/kustomization.yaml:1
ae-x2f	ns	fails	namespace: prod\nresources: [base]\nconfigMapGenerator: [{name: b, literals: [x=y]}]	resources: [c.yaml]\npatches: [{target: {kind: ConfigMap, name: cfg}, path: ax.yaml}]	prod!@k/kustomization.yaml:1
ae-fold	ns	fails	namespace: prod\nresources: [base]\nconfigMapGenerator: [{name: b, literals: [x=y]}]	resources: [c.yaml]\npatches: [{target: {kind: ConfigMap, name: cfg}, path: af.yaml}]	prod!@k/kustomization.yaml:1
ae-prev-x2f	ns	fails	namespace: prod\nresources: [px.yaml]\nconfigMapGenerator: [{name: old, literals: [x=y]}]	-	prod!@k/kustomization.yaml:1
patch-missing-file	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: missing.yaml}]	-	k/kustomization.yaml:3: patches names "missing.yaml", which the repository does not hold; kustomize refuses it
pj-missing	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesJson6902: [{path: missing.yaml, target: {kind: Deployment, name: web}}]	-	prod!@k/kustomization.yaml:1
psm-missing	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [missing.yaml]	-	k/kustomization.yaml:3: patchesStrategicMerge names "missing.yaml", which the repository does not hold; kustomize refuses it
secret-merge-nobase	img	fails	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nsecretGenerator: [{name: x, behavior: merge, literals: [a=b]}]	-	k/kustomization.yaml:3: the Secret generator "x" merges into or replaces a Secret in the namespace "default" that no object of the build is, which kustomize refuses
smp-legacy-nomatch-ns	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [p.yaml]	-	k/kustomization.yaml:3: the patch names the Deployment "nothere" of apps/v1 in the namespace "default", which no object of the build is, which kustomize refuses
smp-nomatch-ns	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: p.yaml}]	-	k/kustomization.yaml:3: the patch names the Deployment "nothere" of apps/v1 in the namespace "default", which no object of the build is, which kustomize refuses
target-nomatch-ns	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: j.yaml, target: {kind: Deployment, name: nothere}}]	-	prod!@k/kustomization.yaml:1
transformers-missing	ns	fails	namespace: prod\nresources: [d.yaml]\ntransformers: [missing.yaml]	-	k/kustomization.yaml:3: transformers names "missing.yaml", which the repository does not hold; kustomize refuses it
validators-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nvalidators: [missing.yaml]	-	k/kustomization.yaml:3: validators names "missing.yaml", which the repository does not hold; kustomize refuses it
smp-match-ns	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: m.yaml}]	-	prod@k/kustomization.yaml:1
psm-match-ns	ns	builds	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [m.yaml]	-	prod@k/kustomization.yaml:1
psm-inline-match	ns	builds	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: ["apiVersion: apps/v1\\nkind: Deployment\\nmetadata: {name: web}\\nspec: {replicas: 2}"]	-	prod!@k/kustomization.yaml:1
psm-inline-nomatch	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: ["apiVersion: apps/v1\\nkind: Deployment\\nmetadata: {name: nothere}\\nspec: {replicas: 2}"]	-	k/kustomization.yaml:3: the patch names the Deployment "nothere" of apps/v1 in the namespace "default", which no object of the build is, which kustomize refuses
smp-prefixed-old-name	ns	builds	namespace: prod\nresources: [base]\npatches: [{path: m.yaml}]	namePrefix: b-\nresources: [d.yaml]	prod@k/kustomization.yaml:1
smp-prefixed-new-name	ns	builds	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: b-web}}"}]	namePrefix: b-\nresources: [d.yaml]	prod@k/kustomization.yaml:1
smp-suffixed-wrong	ns	fails	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web-s-x}}"}]	nameSuffix: -s\nresources: [d.yaml]	k/kustomization.yaml:3: the patch names the Deployment "web-s-x" of apps/v1 in the namespace "default", which no object of the build is, which kustomize refuses
smp-base-ns-no-ns	ns	builds	namespace: prod\nresources: [base]\npatches: [{path: m.yaml}]	namespace: dev\nresources: [d.yaml]	prod@k/kustomization.yaml:1
smp-base-ns-dev	ns	builds	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, namespace: dev}}"}]	namespace: dev\nresources: [d.yaml]	prod@k/kustomization.yaml:1
smp-other-ns	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, namespace: other}}"}]	-	k/kustomization.yaml:3: the patch names the Deployment "web" of apps/v1 in the namespace "other", which no object of the build is, which kustomize refuses
smp-default-ns	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, namespace: default}}"}]	-	prod@k/kustomization.yaml:1
smp-version-mismatch	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1beta1, kind: Deployment, metadata: {name: web}}"}]	-	k/kustomization.yaml:3: the patch names the Deployment "web" of apps/v1beta1 in the namespace "default", which no object of the build is, which kustomize refuses
smp-cluster-ns	ns	builds	namespace: prod\nresources: [c.yaml]\npatches: [{patch: "{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRole, metadata: {name: cr, namespace: x}}"}]	-	prod@k/kustomization.yaml:1
smp-after-ns-cluster	ns	builds	resources: [base]\npatches: [{patch: "{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRole, metadata: {name: cr}}"}]\nnamespace: prod	namespace: dev\nresources: [c.yaml]	prod@k/kustomization.yaml:3
smp-namespace-kind	ns	builds	resources: [base]\npatches: [{patch: "{apiVersion: v1, kind: Namespace, metadata: {name: dev}}"}]\nnamespace: prod	namespace: dev\nresources: [n.yaml]	prod@k/kustomization.yaml:3
smp-crd-no-prefix	ns	builds	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apiextensions.k8s.io/v1, kind: CustomResourceDefinition, metadata: {name: crd}}"}]	namePrefix: b-\nresources: [n.yaml]	prod@k/kustomization.yaml:1
smp-crd-prefixed-name	ns	fails	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apiextensions.k8s.io/v1, kind: CustomResourceDefinition, metadata: {name: b-crd}}"}]	namePrefix: b-\nresources: [n.yaml]	k/kustomization.yaml:3: the patch names the CustomResourceDefinition "b-crd" of apiextensions.k8s.io/v1, which no object of the build is, which kustomize refuses
smp-generated-cm	ns	builds	namespace: prod\nconfigMapGenerator: [{name: g, literals: [a=b]}]\npatches: [{patch: "{apiVersion: v1, kind: ConfigMap, metadata: {name: g}}"}]	-	prod@k/kustomization.yaml:1
json-no-target	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: j.yaml}]	-	k/kustomization.yaml:3: the patch is a JSON patch with no target, which kustomize refuses
json-inline-no-target	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: '[{"op": "add", "path": "/spec/replicas", "value": 3}]'}]	-	k/kustomization.yaml:3: the patch is a JSON patch with no target, which kustomize refuses
cm-merge-manifest	img	builds	resources: [d.yaml, c.yaml]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: cfg, behavior: merge, literals: [a=b]}]	-	2@k/kustomization.yaml:2
cm-create-clash-manifest	img	fails	resources: [d.yaml, c.yaml]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: cfg, literals: [a=b]}]	-	k/kustomization.yaml:3: the ConfigMap generator "cfg" makes again a ConfigMap the build holds, which kustomize refuses unless its behavior is merge or replace
secret-merge-cm	img	fails	resources: [d.yaml, c.yaml]\nimages: [{name: nginx, newTag: "2"}]\nsecretGenerator: [{name: cfg, behavior: merge, literals: [a=b]}]	-	k/kustomization.yaml:3: the Secret generator "cfg" merges into or replaces a Secret in the namespace "default" that no object of the build is, which kustomize refuses
cm-merge-base	img	builds	resources: [base]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: x, behavior: replace, literals: [a=b]}]	resources: [d.yaml]\nconfigMapGenerator: [{name: x, literals: [a=c]}]	2@k/kustomization.yaml:2
cm-merge-base-prefixed	img	builds	resources: [base]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: x, behavior: merge, literals: [a=b]}]	namePrefix: b-\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, literals: [a=c]}]	2@k/kustomization.yaml:2
cm-merge-other-ns	img	fails	resources: [d.yaml, c.yaml]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: cfg, namespace: other, behavior: merge, literals: [a=b]}]	-	k/kustomization.yaml:3: the ConfigMap generator "cfg" merges into or replaces a ConfigMap in the namespace "other" that no object of the build is, which kustomize refuses
cm-merge-twice-entries	img	builds	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\nconfigMapGenerator: [{name: yy, literals: [a=b]}, {name: yy, behavior: merge, literals: [c=d]}]	-	2@k/kustomization.yaml:2
replicas-prefixed	ns	builds	namespace: prod\nresources: [base]\nreplicas: [{name: web, count: 2}]	namePrefix: b-\nresources: [d.yaml]	prod@k/kustomization.yaml:1
replicas-prefixed-new	ns	builds	namespace: prod\nresources: [base]\nreplicas: [{name: b-web, count: 2}]	namePrefix: b-\nresources: [d.yaml]	prod@k/kustomization.yaml:1
replicas-other-kind	ns	fails	namespace: prod\nresources: [c.yaml]\nreplicas: [{name: cfg, count: 2}]	-	k/kustomization.yaml:3: replicas names "cfg", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
replicas-in-base-nomatch	ns	fails	namespace: prod\nresources: [base]	resources: [d.yaml]\nreplicas: [{name: nothere, count: 2}]	k/base/kustomization.yaml:2: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
replicas-after-json	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: j.yaml, target: {kind: Deployment}}]\nreplicas: [{name: nothere, count: 2}]	-	k/kustomization.yaml:4: replicas names "nothere", which no Deployment, ReplicationController, ReplicaSet or StatefulSet of the build has been named, which kustomize refuses
cm-files-key-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: x, files: [k=missing.txt]}]	-	k/kustomization.yaml:3: a generator names "missing.txt", which the repository does not hold; kustomize refuses it
secret-env-missing	ns	fails	namespace: prod\nresources: [d.yaml]\nsecretGenerator: [{name: x, env: missing.env}]	-	k/kustomization.yaml:3: a generator names "missing.env", which the repository does not hold; kustomize refuses it
psm-missing-dir	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [../outside.yaml]	-	k/kustomization.yaml:3: patchesStrategicMerge names "../outside.yaml", a file outside the kustomization file's directory "k", which kustomize's default load restrictor refuses
transformers-inline	ns	builds	namespace: prod\nresources: [d.yaml]\ntransformers: ["apiVersion: builtin\\nkind: LabelTransformer\\nmetadata: {name: l}\\nlabels: {a: b}\\nfieldSpecs: [{path: metadata/labels, create: true}]"]	-	prod!@k/kustomization.yaml:1
target-multidoc-ns	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{path: mm.yaml, target: {kind: Deployment, name: web}}]	-	k/kustomization.yaml:3: the patch states a target over 2 strategic merge patches, which kustomize refuses
target-multidoc-img	img	fails	resources: [d.yaml]\nimages: [{name: nginx, newTag: "2"}]\npatches: [{path: mm.yaml, target: {kind: Deployment, name: web}}]	-	k/kustomization.yaml:3: the patch states a target over 2 strategic merge patches, which kustomize refuses
target-multidoc-inline	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}}\\n---\\n{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}}"}]	-	k/kustomization.yaml:3: the patch states a target over 2 strategic merge patches, which kustomize refuses
target-noname	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "{apiVersion: apps/v1, kind: Deployment, spec: {replicas: 3}}"}]	-	prod!@k/kustomization.yaml:1
target-one-doc	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{path: m.yaml, target: {kind: Deployment}}]	-	prod@k/kustomization.yaml:1
psm-comment-file	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [x.yaml]	-	k/kustomization.yaml:3: the patchesStrategicMerge entries hold no patch, which kustomize refuses as empty
psm-emptymap-file	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [o.yaml]	-	k/kustomization.yaml:3: the patchesStrategicMerge entries hold no patch, which kustomize refuses as empty
psm-empty-and-real	ns	builds	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: [x.yaml, m.yaml]	-	prod@k/kustomization.yaml:1
dup-manifests	ns	fails	namespace: prod\nresources: [d.yaml, e.yaml]	-	k/kustomization.yaml: the build holds the Deployment "web" of apps/v1 in the namespace "default" twice, which kustomize refuses
dup-twodocs	ns	fails	namespace: prod\nresources: [dd.yaml]	-	k/kustomization.yaml: the build holds the Deployment "web" of apps/v1 in the namespace "default" twice, which kustomize refuses
dup-base-overlay	ns	fails	namespace: prod\nresources: [base, d.yaml]	resources: [d.yaml]	k/kustomization.yaml: the build holds the Deployment "web" of apps/v1 in the namespace "default" twice, which kustomize refuses
dup-after-json	ns	fails	namespace: prod\nresources: [base, d.yaml]	resources: [d.yaml]\npatches: [{path: j.yaml, target: {kind: Deployment}}]	k/kustomization.yaml: the build holds the Deployment "web" of apps/v1 in the namespace "default" twice, which kustomize refuses
dup-two-namespaces	img	builds	resources: [d.yaml, ca.yaml, cb.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
ns-conflict-manifests	ns	fails	namespace: prod\nresources: [ca.yaml, cb.yaml]	-	k/kustomization.yaml: the build holds the ConfigMap "c" of v1 in the namespace "prod" twice, which kustomize refuses
ns-two-namespaces	ns	fails	namespace: prod\nresources: [n.yaml, ns2.yaml]	-	k/kustomization.yaml: the build holds the Namespace "prod" of v1 twice, which kustomize refuses
cluster-dup	ns	fails	resources: [c.yaml, crb.yaml]\nnamespace: prod	-	k/kustomization.yaml: the build holds the ClusterRole "cr" of rbac.authorization.k8s.io/v1 twice, which kustomize refuses
dup-default-ns	ns	fails	namespace: prod\nresources: [c.yaml, cd.yaml]	-	k/kustomization.yaml: the build holds the ConfigMap "cfg" of v1 in the namespace "default" twice, which kustomize refuses
gen-noname	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{literals: [a=b]}]	-	k/kustomization.yaml: line 3: the ConfigMap generator entry states no name, which kustomize refuses
secret-noname	ns	fails	namespace: prod\nresources: [d.yaml]\nsecretGenerator: [{literals: [a=b]}]	-	k/kustomization.yaml: line 3: the Secret generator entry states no name, which kustomize refuses
gen-emptyname	ns	fails	namespace: prod\nresources: [d.yaml]\nconfigMapGenerator: [{name: "", literals: [a=b]}]	-	k/kustomization.yaml: line 3: the ConfigMap generator entry states no name, which kustomize refuses
secret-emptyname	ns	fails	namespace: prod\nresources: [d.yaml]\nsecretGenerator: [{name: "", literals: [a=b]}]	-	k/kustomization.yaml: line 3: the Secret generator entry states no name, which kustomize refuses
gen-noname-cm	cm	fails	configMapGenerator: [{name: app, literals: [K=v]}, {literals: [a=b]}]	-	k/kustomization.yaml: line 1: the ConfigMap generator entry states no name, which kustomize refuses
annot-rename-create	ns	fails	namespace: prod\nresources: [base]\nconfigMapGenerator: [{name: b, literals: [x=y]}]	resources: [c.yaml]\npatches: [{target: {kind: ConfigMap, name: cfg}, patch: "{apiVersion: v1, kind: ConfigMap, metadata: {name: b, annotations: {internal.config.kubernetes.io/allowNameChange: enabled}}}"}]	prod!@k/kustomization.yaml:1
prevname-create	ns	fails	namespace: prod\nresources: [pn.yaml]\nconfigMapGenerator: [{name: old, literals: [x=y]}]	-	prod!@k/kustomization.yaml:1
annot-kind-dup	ns	fails	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: apps/v1, kind: StatefulSet, metadata: {name: web}}"}]	resources: [d.yaml, s.yaml]\npatches: [{target: {kind: Deployment}, patch: "{apiVersion: apps/v1, kind: StatefulSet, metadata: {name: web, annotations: {internal.config.kubernetes.io/allowKindChange: enabled}}}"}]	prod!@k/kustomization.yaml:1
delete-replicas	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, $patch: delete}"}]\nreplicas: [{name: web, count: 2}]	-	prod!@k/kustomization.yaml:1
patch-two-matches	ns	fails	namespace: prod\nresources: [base, d.yaml]\npatches: [{path: m.yaml}]	namePrefix: p-\nresources: [d.yaml]	k/kustomization.yaml:3: the patch names the Deployment "web", which 2 objects of the build have been, which kustomize refuses
gen-two-matches	ns	fails	namespace: prod\nresources: [base, c.yaml]\nconfigMapGenerator: [{name: cfg, behavior: merge, literals: [a=b]}]	namePrefix: p-\nresources: [c.yaml]	k/kustomization.yaml:3: the ConfigMap generator "cfg" matches 2 objects of the build, which kustomize refuses
ns-kind-renamed	ns	builds	namespace: prod\nresources: [base]\npatches: [{patch: "{apiVersion: v1, kind: Namespace, metadata: {name: stage}}"}]	namespace: stage\nresources: [n.yaml]	prod@k/kustomization.yaml:1
list-create	ns	fails	namespace: prod\nresources: [l.yaml]\nconfigMapGenerator: [{name: lc, literals: [a=b]}]	-	prod!@k/kustomization.yaml:1
remote-dup	ns	fails	namespace: prod\nresources: [d.yaml, github.com/o/r/x]	-	prod!@k/kustomization.yaml:1
remote-nodup	ns	builds	namespace: prod\nresources: [d.yaml, github.com/o/r/z]	-	prod!@k/kustomization.yaml:1
remote-ns-conflict	ns	fails	namespace: prod\nresources: [d.yaml, github.com/o/r/y]	-	prod!@k/kustomization.yaml:1
remote-base-ns-conflict	ns	fails	namespace: prod\nresources: [d.yaml, base]	resources: [github.com/o/r/y]	prod!@k/kustomization.yaml:1
remote-comp-dup	ns	fails	namespace: prod\nresources: [d.yaml]\ncomponents: [github.com/o/r/w]	-	prod!@k/kustomization.yaml:1
chart-dup	ns	fails	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]	-	prod!@k/kustomization.yaml:1
chart-dup-version	chart	fails	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]	-	1.0.0@k/kustomization.yaml:3
chart-nodup	ns	builds	namespace: prod\nresources: [d.yaml]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0, valuesInline: {nm: other}}]	-	prod!@k/kustomization.yaml:1
gen-plugin-dup	ns	fails	namespace: prod\nresources: [d.yaml, c.yaml]\ngenerators: [g.yaml]	-	prod!@k/kustomization.yaml:1
gen-plugin-nodup	ns	builds	namespace: prod\nresources: [d.yaml]\ngenerators: [g.yaml]	-	prod!@k/kustomization.yaml:1
transformer-dup	ns	fails	resources: [base, pw.yaml]\nnamespace: prod	resources: [d.yaml]\ntransformers: [t.yaml]	prod!@k/kustomization.yaml:2
transformer-nodup	ns	builds	resources: [base, d.yaml]\nnamespace: prod	resources: [d.yaml]\ntransformers: [t.yaml]	prod!@k/kustomization.yaml:2
transformer-may-add	cm	builds	configMapGenerator: [{name: app, literals: [K=v]}]\nresources: [base]	transformers: [t.yaml]	v!@k/kustomization.yaml:1
openapi-dup	img	fails	resources: [d.yaml, wa.yaml, wb.yaml]\nimages: [{name: nginx, newTag: "2"}]\nopenapi: {path: schema.json}	-	2!@k/kustomization.yaml:2
openapi-none	img	builds	resources: [d.yaml, wa.yaml, wb.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
json-rename-dup	ns	fails	resources: [base, pw.yaml]\nnamespace: prod	resources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "replace", "path": "/metadata/name", "value": "p-web"}]'}]	prod!@k/kustomization.yaml:2
json-move-name	ns	fails	resources: [base, pw.yaml]\nnamespace: prod	resources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "add", "path": "/spec/x", "value": "p-web"}, {"op": "move", "from": "/spec/x", "path": "/metadata/name"}]'}]	prod!@k/kustomization.yaml:2
json-annotations	ns	builds	resources: [base, pw.yaml]\nnamespace: prod	resources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "add", "path": "/metadata/annotations", "value": {"x": "y"}}]'}]	prod!@k/kustomization.yaml:2
empty-manifest	ns	builds	namespace: prod\nresources: [d.yaml, x.yaml]	-	prod@k/kustomization.yaml:1
json-rename-alone	ns	builds	resources: [base]\nnamespace: prod	resources: [d.yaml]\npatches: [{path: m.yaml, target: {kind: Deployment}, options: {allowNameChange: true}}]	prod@k/kustomization.yaml:2
json-spec	ns	builds	resources: [base, pw.yaml]\nnamespace: prod	resources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "add", "path": "/spec/replicas", "value": 3}]'}]	prod!@k/kustomization.yaml:2
apply-json-remove-missing	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "remove", "path": "/spec/nope"}]'}]	-	prod!@k/kustomization.yaml:1
apply-json-test-fails	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "test", "path": "/spec/replicas", "value": 9}]'}]	-	prod!@k/kustomization.yaml:1
apply-json-add-noparent	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "add", "path": "/spec/x/y", "value": 1}]'}]	-	prod!@k/kustomization.yaml:1
apply-json-empty-obj	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "[{}]"}]	-	prod!@k/kustomization.yaml:1
apply-json-null-item	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "[null]"}]	-	prod!@k/kustomization.yaml:1
apply-json-applies	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "add", "path": "/spec/paused", "value": true}]'}]	-	prod!@k/kustomization.yaml:1
apply-json-nomatch	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Service}, patch: '[{"op": "remove", "path": "/spec/nope"}]'}]	-	prod!@k/kustomization.yaml:1
apply-smp-clash	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {replicas: [1]}}"}]	-	prod!@k/kustomization.yaml:1
apply-smp-clash-tgt	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {template: 5}}"}]	-	prod!@k/kustomization.yaml:1
apply-psm-clash	ns	fails	namespace: prod\nresources: [d.yaml]\npatchesStrategicMerge: ["{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {template: {spec: {containers: 5}}}}"]	-	prod!@k/kustomization.yaml:1
apply-smp-later-step	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web}, spec: {template: {spec: {volumes: 5}}}}"}]	-	prod!@k/kustomization.yaml:1
apply-smp-id	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, namespace: default}}"}]	-	prod@k/kustomization.yaml:1
apply-smp-labels	ns	builds	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment, metadata: {name: web, labels: {a: b}}}"}]	-	prod!@k/kustomization.yaml:1
apply-pj-remove-missing	img	fails	resources: [d.yaml]\npatchesJson6902: [{target: {group: apps, version: v1, kind: Deployment, name: web}, patch: '[{"op": "remove", "path": "/spec/nope"}]'}]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:3
apply-pj-empty	img	fails	resources: [d.yaml]\npatchesJson6902: [{target: {group: apps, version: v1, kind: Deployment, name: web}, path: je.yaml}]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:3
apply-pj-applies	img	builds	resources: [d.yaml]\npatchesJson6902: [{target: {group: apps, version: v1, kind: Deployment, name: web}, path: js.yaml}]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:3
apply-pj-base-ns	ns	fails	namespace: prod\nresources: [base]	resources: [d.yaml]\npatchesJson6902: [{target: {group: apps, version: v1, kind: Deployment, name: web}, patch: '[{"op": "remove", "path": "/spec/nope"}]'}]	prod!@k/kustomization.yaml:1
lf-clash-base	ns	fails	namespace: prod\nresources: [base]	resources: [d.yaml]\nlabels: [{pairs: {q: r}, fields: [{path: spec/replicas/x, create: true}]}]	prod!@k/kustomization.yaml:1
psm-delete-then-patch	ns	fails	namespace: prod\nresources: [base]\npatches: [{path: m.yaml}]	resources: [d.yaml]\npatchesStrategicMerge: [dx.yaml]	prod!@k/kustomization.yaml:1
man-volumes-scalar	ns	fails	namespace: prod\nresources: [dv.yaml]	-	prod!@k/kustomization.yaml:1
man-volumes-base	ns	fails	namespace: prod\nresources: [base]	resources: [dv.yaml]	prod!@k/kustomization.yaml:1
man-envfrom-scalar	ns	fails	namespace: prod\nresources: [de.yaml]	-	prod!@k/kustomization.yaml:1
man-containers-images	img	fails	resources: [d.yaml, wc.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
man-containers-imagetags	img	fails	resources: [d.yaml, wc.yaml]\nimageTags: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
man-containers-images-base	ns	fails	namespace: prod\nresources: [base]	resources: [d.yaml, wc.yaml]\nimages: [{name: nginx, newTag: "2"}]	prod!@k/kustomization.yaml:1
man-containers-noimages	ns	builds	namespace: prod\nresources: [d.yaml, wc.yaml]	-	prod@k/kustomization.yaml:1
man-spec-replicas	ns	fails	namespace: prod\nresources: [dsp.yaml]\nreplicas: [{name: web, count: 2}]	-	prod!@k/kustomization.yaml:1
man-selector-labels	ns	fails	namespace: prod\nresources: [dsel.yaml]\nlabels: [{pairs: {q: r}, includeSelectors: true}]	-	prod!@k/kustomization.yaml:1
man-selector-common	ns	fails	namespace: prod\nresources: [dsel.yaml]\ncommonLabels: {q: r}	-	prod!@k/kustomization.yaml:1
man-selector-labels-meta	ns	builds	namespace: prod\nresources: [dsel.yaml]\nlabels: [{pairs: {q: r}}]	-	prod@k/kustomization.yaml:1
man-selector-none	ns	builds	namespace: prod\nresources: [dsel.yaml]	-	prod@k/kustomization.yaml:1
man-jobtemplate-annotations	ns	fails	namespace: prod\nresources: [cj.yaml]\ncommonAnnotations: {a: b}	-	prod!@k/kustomization.yaml:1
man-jobtemplate-templates	ns	fails	namespace: prod\nresources: [cj.yaml]\nlabels: [{pairs: {q: r}, includeTemplates: true}]	-	prod!@k/kustomization.yaml:1
man-jobtemplate-none	ns	builds	namespace: prod\nresources: [cj.yaml]	-	prod@k/kustomization.yaml:1
man-claim-templates	ns	parts	namespace: prod\nresources: [sv.yaml]\nlabels: [{pairs: {q: r}, includeTemplates: true}]	-	prod!@k/kustomization.yaml:1
man-claim-none	ns	builds	namespace: prod\nresources: [sv.yaml]	-	prod@k/kustomization.yaml:1
man-crd-conversion	ns	fails	namespace: prod\nresources: [cv.yaml]	-	prod!@k/kustomization.yaml:1
man-crd-none	img	builds	resources: [d.yaml, cv.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
man-selector-nopairs	ns	builds	namespace: prod\nresources: [dsel.yaml]\nlabels: [{includeSelectors: true}]	-	prod@k/kustomization.yaml:1
img-widget-deep	img	fails	resources: [d.yaml, wd.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
img-widget-deep-null	img	builds	resources: [d.yaml, wn.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
img-crd-deep	img	builds	resources: [d.yaml, cdd.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
base-legacy	ns	fails	namespace: prod\nresources: [d.yaml, base]	resources: [wd.yaml]\nimages: [{name: foo, newTag: "3"}]	prod!@k/kustomization.yaml:1
nr-rb-subjects-item	ns	fails	namespace: prod\nresources: [d.yaml, rbs.yaml]	-	prod!@k/kustomization.yaml:1
rb-subjects-item-nons	img	fails	resources: [d.yaml, rbs.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
s5-second-item	ns	fails	namespace: prod\nresources: [d.yaml, pv2.yaml]	-	prod!@k/kustomization.yaml:1
sa-ns-null	img	fails	resources: [d.yaml, sn.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
sa-ns-null-ns	ns	fails	namespace: prod\nresources: [d.yaml, sn.yaml]	-	prod!@k/kustomization.yaml:1
sa-ns-empty	img	builds	resources: [d.yaml, sne.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
w-img-map-deep	img	fails	resources: [d.yaml, wim.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
w-img-map-noimages	ns	builds	namespace: prod\nresources: [d.yaml, wim.yaml]	-	prod@k/kustomization.yaml:1
w-vol-ref-map	img	fails	resources: [d.yaml, wvr.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
img-digest-other	img	parts	resources: [dg.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
img-digest-sha256	img	builds	resources: [dg2.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2@k/kustomization.yaml:2
img-cj-vol-image	img	parts	resources: [d.yaml, cjv.yaml]\nimages: [{name: nginx, newTag: "2"}]	-	2!@k/kustomization.yaml:2
vct-flag-false	ns	parts	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {q: r}, includeVolumeClaimTemplates: false}]	-	prod!@k/kustomization.yaml:1
vct-flag-null	ns	parts	namespace: prod\nresources: [d.yaml]\nlabels: [{pairs: {q: r}, includeVolumeClaimTemplates: null}]	-	prod!@k/kustomization.yaml:1
vct-flag-base	ns	parts	namespace: prod\nresources: [base]	resources: [d.yaml]\nlabels: [{pairs: {q: r}, includeVolumeClaimTemplates: true}]	prod!@k/kustomization.yaml:1
apply-smp-noname	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{patch: "{apiVersion: apps/v1, kind: Deployment}"}]	-	prod!@k/kustomization.yaml:1
apply-chart-json	chart	fails	helmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '[{"op": "remove", "path": "/spec/nope"}]'}]	-	1.0.0@k/kustomization.yaml:1
json-flow-yaml	ns	fails	namespace: prod\nresources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: "[{op: add, path: /spec/replicas, value: 3}]"}]	-	prod!@k/kustomization.yaml:1
`

// An object errata cannot read, or a field that may scope a kind or rename
// an object other than kustomize's builtin configuration does, leaves an
// entry's match unsure, so no value is literal, where the entry would be
// refused beside objects errata reads: a remote, a chart, a generator
// plugin, a manifest over max_bytes, crds, configurations and openapi.
// A chart's objects come after the ConfigMaps and Secrets kustomize
// generates, so a merge with nothing to merge into is refused beside one.
// Planted breaks: an opaque stream taken as known, a chart's objects taken
// as known, a manifest over the limits refused, the whole fields not read
// as unsure.
func TestAnObjectErrataCannotReadLeavesTheMatchUnsure(t *testing.T) {
	nomatch := "namespace: prod\npatches: [{path: p.yaml}]\nresources: [d.yaml"
	for _, c := range []struct {
		name, kustomization string
		max                 int64
	}{
		{"remote", nomatch + ", github.com/o/r/x]\n", 0},
		{"chart", nomatch + "]\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\n", 0},
		{"generator plugin", nomatch + "]\ngenerators: [g.yaml]\n", 0},
		{"over max_bytes", nomatch + "]\n", 300},
		{"crds", nomatch + "]\ncrds: [n.yaml]\n", 0},
		{"configurations", nomatch + "]\nconfigurations: [c.yaml]\n", 0},
		{"openapi", nomatch + "]\nopenapi: {path: c.yaml}\n", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"k/kustomization.yaml": c.kustomization, "k/g.yaml": "apiVersion: builtin\nkind: ConfigMapGenerator\nmetadata: {name: g}\n"}
			for name, text := range matchFiles {
				files["k/"+name] = text
			}
			if c.max > 0 {
				files["k/d.yaml"] += "# " + strings.Repeat("x", 400) + "\n"
			}
			s := Spec{OneFile: core.OneFile{File: "k/kustomization.yaml", MaxBytes: c.max}, Read: "namespace"}
			if got := run(t, files, s); got != "prod!@k/kustomization.yaml:1" {
				t.Errorf("got %q", got)
			}
		})
	}
	files := map[string]string{"k/kustomization.yaml": nomatch + "]\n"}
	for name, text := range matchFiles {
		files["k/"+name] = text
	}
	refused(t, files, Spec{Read: "namespace"}, `the patch names the Deployment "nothere" of apps/v1 in the namespace "default"`)
	files["k/kustomization.yaml"] = "namespace: prod\nhelmCharts: [{name: c, repo: https://x.example, version: 1.0.0}]\nconfigMapGenerator: [{name: x, behavior: merge}]\n"
	refused(t, files, Spec{Read: "namespace"}, `k/kustomization.yaml:3: the ConfigMap generator "x" merges into or replaces a ConfigMap`)
}

// A JSON patch may rename what it patches only by an operation on the
// object's kind, apiVersion, metadata, or its name, namespace or
// annotations, or by one errata cannot read. Where it may, errata cannot
// tell whether the overlay's patch of nothere matches the base's object,
// and no value is literal; where it may not, the ids stay known and errata
// refuses the patch, as kubectl refuses the tree. Planted breaks: every JSON patch taken as renaming, none taken
// as renaming, a move's from not read, the annotations and the name not
// taken as the id's.
func TestAJSONPatchRenamesByAnOperationOnTheId(t *testing.T) {
	for patch, renames := range map[string]bool{
		`[{"op": "test", "path": "/metadata/name", "value": "web"}]`:    false,
		`[{"op": "copy", "from": "/metadata/name", "path": "/spec/x"}]`: false,
		`[{"op": "add", "path": "/metadata/labels/a", "value": "b"}]`:   false,
		`[{"op": "replace", "path": "/spec/replicas", "value": 2}]`:     false,
		`["x"]`:                                                            true,
		`[{"op": ["x"], "path": "/spec/x"}]`:                               true,
		`[{"op": "frob", "path": "/spec/x"}]`:                              true,
		`[{"op": "add", "path": ["/spec"], "value": 1}]`:                   true,
		`[{"op": "add", "path": "spec/x", "value": 1}]`:                    true,
		`[{"op": "replace", "path": "", "value": {}}]`:                     true,
		`[{"op": "remove", "path": "/kind"}]`:                              true,
		`[{"op": "replace", "path": "/apiVersion", "value": "v2"}]`:        true,
		`[{"op": "add", "path": "/metadata", "value": {}}]`:                true,
		`[{"op": "replace", "path": "/metadata/namespace", "value": "x"}]`: true,
		`[{"op": "move", "from": "/metadata/name", "path": "/spec/x"}]`:    true,
	} {
		files := map[string]string{"k/kustomization.yaml": "resources: [base]\nnamespace: prod\npatches: [{path: p.yaml}]\n", "k/p.yaml": matchFiles["p.yaml"],
			"k/base/kustomization.yaml": "resources: [d.yaml]\npatches: [{target: {kind: Deployment}, patch: '" + patch + "'}]\n", "k/base/d.yaml": matchDeployment}
		want := `k/kustomization.yaml:3: the patch names the Deployment "nothere"`
		if renames {
			want = "prod!@k/kustomization.yaml:2"
		}
		vs, err := extracttest.Run(t, build, Spec{Read: "namespace", OneFile: core.OneFile{File: "k/kustomization.yaml"}}, extracttest.Tracked(t, files))
		got := values(vs)
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", patch, got, want)
		}
	}
}
