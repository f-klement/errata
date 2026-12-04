package kustomize

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// web is the manifest of the Deployment web, of the image nginx.
const web = "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {spec: {containers: [{name: n, image: nginx:1}]}}}\n"

// parsers are the yaml reader's parsers, as the facade hands them.
var parsers = core.Parsers{Noted: yaml.ParseNoted}

// build is Build with those parsers.
func build(s Spec) (check.Extractor, error) { return Build(s, parsers) }

// values lists the values as "text@file:line", with a ! after a not
// literal value.
func values(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s%s@%s", v.Text, mark, v.At))
	}
	return strings.Join(out, " ")
}

// run reads s, with file k/kustomization.yaml when it names none, in a
// repository of files, and fails t on an error.
func run(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	if s.File == "" {
		s.File = "k/kustomization.yaml"
	}
	return values(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
}

// refused reads s as run does, and fails t unless the read is refused
// with a message that holds want.
func refused(t *testing.T, files map[string]string, s Spec, want string) {
	t.Helper()
	if s.File == "" {
		s.File = "k/kustomization.yaml"
	}
	_, err := extracttest.Run(t, build, s, extracttest.Tracked(t, files))
	extracttest.WantError(t, err, want)
}

// overlay is an overlay over a local base and a local component, each
// stating every field the kind reads.
var overlay = map[string]string{
	"k/kustomization.yaml": `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: prod
namePrefix: prod-
resources:
  - ../base
  - extra.yaml
components:
  - ../comp
images:
  - name: nginx
    newTag: "1.25.3"
  - name: redis
    newName: registry.local/redis
    digest: sha256:abc
configMapGenerator:
  - name: app
    literals:
      - LOG_LEVEL=debug
      - QUOTED="a b"
    envs:
      - app.env
    behavior: merge
`,
	"k/extra.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: x}\n",
	"k/app.env":    "# a comment\n  PORT=8080\nEMPTY=\nFROM_ENV\nQUOTE='x'\n",
	"base/kustomization.yml": `namespace: base
images:
  - name: nginx
    newTag: 1.24.0
configMapGenerator:
  - name: app
    literals: [LOG_LEVEL=info]
`,
	"comp/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\nnamePrefix: c-\n",
}

// Each field is read through the file named, its local resources and its
// components, as kustomize build applies them: the overlay's namespace and
// images entry over the base's, the prefixes stacked, the overlay's merge
// over the base's generator, each value at the line that sets it. A Helm
// chart's version is literal in a copy that adds the chart, whose objects
// leave the namespace and the other values not literal.
// Planted breaks:
// components not followed, quotes left on a literal.
func TestEachFieldIsReadThroughTheTree(t *testing.T) {
	charted := maps.Clone(overlay)
	charted["k/kustomization.yaml"] += "helmCharts:\n  - name: ingress-nginx\n    repo: https://kubernetes.github.io/ingress-nginx\n    version: 4.10.1\n"
	if got := run(t, charted, Spec{Read: "helmCharts", Name: "ingress-nginx"}); got != "4.10.1@k/kustomization.yaml:27" {
		t.Errorf("chart: got %q", got)
	}
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Read: "namespace"}, "prod@k/kustomization.yaml:3"},
		{Spec{Read: "namePrefix"}, "prod-c-@k/kustomization.yaml:4"},
		{Spec{Read: "images", Name: "nginx", Field: "newTag"}, "1.25.3@k/kustomization.yaml:12"},
		{Spec{Read: "images", Name: "redis", Field: "newName"}, "registry.local/redis@k/kustomization.yaml:14"},
		{Spec{Read: "images", Name: "redis", Field: "digest"}, "sha256:abc@k/kustomization.yaml:15"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "LOG_LEVEL"}, "debug@k/kustomization.yaml:19"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "QUOTED"}, "a b@k/kustomization.yaml:20"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "PORT"}, "8080@k/app.env:2"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "EMPTY"}, "@k/app.env:3"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "FROM_ENV"}, "!@k/app.env:4"},
		{Spec{Read: "configMapGenerator", Name: "app", Key: "QUOTE"}, "'x'!@k/app.env:5"},
	} {
		if got := run(t, overlay, c.spec); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.spec, got, c.want)
		}
	}
}

// A directory in file: reads its kustomization file. Planted break: the
// directory read as a file.
func TestADirectoryReadsItsKustomizationFile(t *testing.T) {
	if got := run(t, overlay, Spec{OneFile: core.OneFile{File: "base"}, Read: "namespace"}); got != "base@base/kustomization.yml:1" {
		t.Errorf("got %q", got)
	}
}

// A base two files lead to gives one value once, though kustomize builds
// it on both routes: a Kustomization that names no resource may make no
// object, so the two routes do not clash. Planted breaks: the values not
// taken together, a guessed origin refused.
func TestABaseTwoFilesNameIsReadOnce(t *testing.T) {
	files := map[string]string{
		"k/kustomization.yaml": "resources: [../a, ../b]\n",
		"a/kustomization.yaml": "resources: [../base]\n",
		"b/kustomization.yaml": "resources: [../base]\n",
		"base/Kustomization":   "namespace: ns\n",
	}
	if got := run(t, files, Spec{Read: "namespace"}); got != "ns@base/Kustomization:1" {
		t.Errorf("got %q", got)
	}
}

// A plain scalar YAML 1.1 types as a number or a boolean is refused where
// kustomize reads a string, as its decoder refuses it; a plain timestamp
// and one with a tag of the file's own are not literal, a tag that types
// it as no string is refused; a quoted one and a !!str one are literal,
// and one below a collection with a tag of the file's own is not, nor is
// the version of a chart chosen by a name with such a tag, whatever its
// text. Planted breaks: the node's mark not read, a chart's computed name
// compared by its text, the tag not read, yes read as a
// string, the underscores of -0x1__F kept for the signed parse (Go refuses
// a doubled one, YAML 1.1 drops them all), the underscores of 1_0.5 kept
// for the float pattern, a timestamp refused.
func TestAValueYAMLRetypesIsRefusedOrNotLiteral(t *testing.T) {
	for body, want := range map[string]string{
		"namespace: \"yes\"\n":    "yes@k/kustomization.yaml:1",
		"namespace: !!str 10\n":   "10@k/kustomization.yaml:1",
		"namespace: !foo prod\n":  "prod!@k/kustomization.yaml:1",
		"namespace: 2024-01-02\n": "2024-01-02!@k/kustomization.yaml:1",
		"namespace: 1.2.3\n":      "1.2.3@k/kustomization.yaml:1",
		"namespace: prod\n":       "prod@k/kustomization.yaml:1",
	} {
		if got := run(t, map[string]string{"k/kustomization.yaml": body}, Spec{Read: "namespace"}); got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
	for _, text := range []string{"yes", "1_0", "1_0.5", "-0x1__F", "0x1F", "1.5e3", "18446744073709551615"} {
		refused(t, map[string]string{"k/kustomization.yaml": "namespace: " + text + "\n"}, Spec{Read: "namespace"},
			"line 1: namespace is "+core.Quote(text)+", which kustomize's YAML 1.1 loader reads as a number or a boolean, where kustomize reads a string")
	}
	refused(t, map[string]string{"k/kustomization.yaml": "namespace: !!int 10\n"}, Spec{Read: "namespace"}, `line 1: namespace is "10" tagged !!int`)
	if got := run(t, map[string]string{"k/kustomization.yaml": "images: !foo\n- {name: a, newTag: \"1\"}\n"}, Spec{Read: "images", Name: "a", Field: "newTag"}); got != "1!@k/kustomization.yaml:2" {
		t.Errorf("a tagged list: got %q", got)
	}
	if got := run(t, map[string]string{"k/kustomization.yaml": "helmCharts:\n- {name: !foo x, repo: https://h, version: 1.0.0}\n"}, Spec{Read: "helmCharts", Name: "c"}); got != "1.0.0!@k/kustomization.yaml:2" {
		t.Errorf("a chart chosen by a tagged name: got %q", got)
	}
}

// A value in a template's tags, or inside one of its blocks, is not
// literal, and a resource a template computes is refused. Planted breaks:
// the block not asked, the test not asked.
func TestATemplateComputesItsTagsAndBlocks(t *testing.T) {
	files := map[string]string{"k/kustomization.yaml.j2": "namespace: \"{{ ns }}\"\n# {% if x %}\nnamePrefix: a-\n# {% endif %}\nnameSuffix: b\n"}
	if got := run(t, files, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2"}, Read: "namespace"}); got != "{{ ns }}!@k/kustomization.yaml.j2:1" {
		t.Errorf("namespace: got %q", got)
	}
	if got := run(t, files, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2"}, Read: "namePrefix"}); got != "a-!@k/kustomization.yaml.j2:3" {
		t.Errorf("namePrefix: got %q", got)
	}
	refused(t, map[string]string{"k/kustomization.yaml.j2": "resources: [\"{{ base }}\"]\n"}, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2"}, Read: "namespace"},
		"which a template engine computes")
	refused(t, map[string]string{"k/kustomization.yaml.j2": "configMapGenerator: [{name: a, envs: [\"{{ f }}\"]}]\n"}, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2"}, Read: "configMapGenerator", Name: "a", Key: "K"},
		"a template engine computes")
}

// An entry whose name a template computes matches objects errata cannot
// tell, so no value is literal: a generator's, which may merge into an
// object it does not name, or one kustomize refuses, and a replicas
// entry's, which may match none. Planted breaks: the generator's name
// taken as known, the replicas entry's not marking.
func TestANameATemplateComputesLeavesTheMatchUnsure(t *testing.T) {
	for _, entry := range []string{
		"configMapGenerator: [{name: \"{{ n }}\", literals: [a=b]}]",
		"configMapGenerator: [{name: web, namespace: \"{{ n }}\", behavior: merge}]",
		"replicas: [{name: \"{{ n }}\", count: 2}]",
	} {
		files := map[string]string{"k/kustomization.yaml.j2": "namespace: prod\nresources: [d.yaml]\n" + entry + "\n", "k/d.yaml": matchDeployment}
		if got := run(t, files, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml.j2"}, Read: "namespace"}); got != "prod!@k/kustomization.yaml.j2:1" {
			t.Errorf("%s: got %q", entry, got)
		}
	}
}

// A remote resource is never fetched: the overlay's namespace is the
// remote's objects' too, not literal, since a duplicate kustomize refuses
// may hide among objects errata cannot see, and a read none states is
// refused, naming the remote. A remote component may change what came before it, but not what
// its parent sets after it. Planted breaks: a remote read as a missing
// path, the component not marking.
func TestARemoteIsNeverFetched(t *testing.T) {
	files := map[string]string{
		"k/kustomization.yaml": "namespace: prod\nresources:\n  - https://github.com/o/r//base?ref=v1\n  - github.com/o/r/base\n  - git@github.com:o/r.git\n",
	}
	if got := run(t, files, Spec{Read: "namespace"}); got != "prod!@k/kustomization.yaml:1" {
		t.Errorf("got %q", got)
	}
	refused(t, files, Spec{Read: "namePrefix"}, `no kustomization file in the repository states namePrefix for an object kustomize builds; the remote "https://github.com/o/r//base?ref=v1" at k/kustomization.yaml:3`)
	files["k/kustomization.yaml"] = "namespace: prod\nresources: [../b]\ncomponents: [github.com/o/r/comp]\n"
	files["b/kustomization.yaml"] = "namePrefix: b-\n"
	if got := run(t, files, Spec{Read: "namespace"}); got != "prod!@k/kustomization.yaml:1" {
		t.Errorf("component, a namespace the file sets after it: got %q", got)
	}
	if got := run(t, files, Spec{Read: "namePrefix"}); got != "b-!@b/kustomization.yaml:1" {
		t.Errorf("component, a prefix it may set over: got %q", got)
	}
}

// A path kustomize's git.NewRepoSpecFromURL parses is a remote, which
// kustomize clones, though the repository holds a directory of that path;
// a path under vendor/ is not. A resource the repository holds as a file
// at such a path is refused, naming both readings: kustomize builds the
// remote whenever the file fails to accumulate. Planted breaks: the
// directory's stat asked first, the scp form not taken, a file over HTTP
// not taken, a file at a remote's path read as the file.
func TestAPathKustomizeParsesAsARemoteIsOne(t *testing.T) {
	dir := func(p string) map[string]string {
		return map[string]string{"k/kustomization.yaml": "resources: [" + p + "]\n", "k/" + p + "/kustomization.yaml": "resources: [d.yaml]\nnamespace: local\n", "k/" + p + "/d.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\n"}
	}
	refused(t, dir("github.com/o/r"), Spec{Read: "namespace"}, `no kustomization file in the repository states namespace for an object kustomize builds; the remote "github.com/o/r"`)
	refused(t, dir("git@h:o/r"), Spec{Read: "namespace"}, `the remote "git@h:o/r"`)
	if got := run(t, dir("vendor/github.com/o/r"), Spec{Read: "namespace"}); got != "local@k/vendor/github.com/o/r/kustomization.yaml:2" {
		t.Errorf("vendored: got %q", got)
	}
	if got := run(t, map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [https://example.invalid/x.yaml]\n"}, Spec{Read: "namespace"}); got != "prod!@k/kustomization.yaml:1" {
		t.Errorf("a file over HTTP: got %q", got)
	}
	pod := "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec: {containers: [{name: c, image: nginx}]}\n"
	refused(t, map[string]string{"k/kustomization.yaml": "resources: [github.com/o/r.yaml]\nimages: [{name: nginx, newTag: \"2\"}]\n", "k/github.com/o/r.yaml": pod},
		Spec{Read: "images", Name: "nginx", Field: "newTag"},
		`k/kustomization.yaml:1: resources names "github.com/o/r.yaml", which reads two ways: the repository's file "k/github.com/o/r.yaml", and the git remote "github.com/o/r.yaml"`)
	refused(t, map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [git@h:o/r.yaml]\n", "k/git@h:o/r.yaml": pod}, Spec{Read: "namespace"}, `the git remote "git@h:o/r.yaml"`)
	if got := run(t, map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [vendor/github.com/o/r.yaml]\n", "k/vendor/github.com/o/r.yaml": pod}, Spec{Read: "namespace"}); got != "prod@k/kustomization.yaml:1" {
		t.Errorf("a vendored file: got %q", got)
	}
	files := map[string]string{"k/kustomization.yaml": "namePrefix: k-\nresources: [d.yaml]\ncomponents: [github.com/o/c]\n", "k/d.yaml": web,
		"k/github.com/o/c/kustomization.yaml": "kind: Component\nnamePrefix: local-\n"}
	if got := run(t, files, Spec{Read: "namePrefix"}); got != "k-!@k/kustomization.yaml:1" {
		t.Errorf("a component: got %q", got)
	}
}

// Every way a tree kustomize refuses, or one errata cannot read, is
// refused by name. Planted breaks: an empty file read, the kind not
// checked, the apiVersion not checked.
func TestTheTreeIsRefusedWhereKustomizeRefusesIt(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		spec  Spec
		want  string
	}{
		{"cycle", map[string]string{"k/kustomization.yaml": "resources: [../b]\n", "b/kustomization.yaml": "resources: [../k]\n"}, Spec{Read: "namespace"},
			`names "../k", the directory "k", which is or holds "k" on the way to it: kustomize refuses that as a cycle`},
		{"self", map[string]string{"k/kustomization.yaml": "resources: [.]\n"}, Spec{Read: "namespace"}, "as a cycle"},
		{"parent", map[string]string{"a/kustomization.yaml": "namespace: parent\n", "a/b/kustomization.yaml": "resources: [..]\n"}, Spec{OneFile: core.OneFile{File: "a/b"}, Read: "namespace"},
			`the directory "a", which is or holds "a/b" on the way to it`},
		{"file outside", map[string]string{"k/kustomization.yaml": "namespace: a\nresources: [../m.yaml]\n", "m.yaml": "a: 1\n"}, Spec{Read: "namespace"},
			`names "../m.yaml", a file outside the kustomization file's directory "k"`},
		{"component a file", map[string]string{"k/kustomization.yaml": "namespace: a\ncomponents: [c.yaml]\n", "k/c.yaml": "a: 1\n"}, Spec{Read: "namespace"},
			`components names "c.yaml", a file, where kustomize reads a component's directory`},
		{"ambiguous", map[string]string{"k/kustomization.yaml": "resources: [../b..x]\n", "b..x/kustomization.yaml": "namespace: a\n"}, Spec{Read: "namespace"},
			`names "../b..x", a path kustomize refuses as ambiguous`},
		{"outside", map[string]string{"k/kustomization.yaml": "resources: [../../x]\n"}, Spec{Read: "namespace"}, `names "../../x", outside the repository`},
		{"absolute", map[string]string{"k/kustomization.yaml": "resources: [/etc/x]\n"}, Spec{Read: "namespace"}, "outside the repository"},
		{"missing", map[string]string{"k/kustomization.yaml": "resources: [../gone]\n"}, Spec{Read: "namespace"}, "which the repository does not hold"},
		{"no file", map[string]string{"k/kustomization.yaml": "resources: [../d]\n", "d/x.yaml": "a: 1\n"}, Spec{Read: "namespace"}, `the directory "d" holds no kustomization file`},
		{"two files", map[string]string{"k/kustomization.yaml": "resources: [../d]\n", "d/kustomization.yaml": "", "d/kustomization.yml": ""}, Spec{Read: "namespace"},
			`holds both "d/kustomization.yaml" and "d/kustomization.yml"`},
		{"component as resource", map[string]string{"k/kustomization.yaml": "resources: [../c]\n", "c/kustomization.yaml": "kind: Component\nnamePrefix: c-\n"}, Spec{Read: "namespace"},
			"is a Component, which kustomize reads only under components"},
		{"resource as component", map[string]string{"k/kustomization.yaml": "components: [../c]\n", "c/kustomization.yaml": "kind: Kustomization\nnamePrefix: c-\n"}, Spec{Read: "namespace"},
			"is no Component"},
		{"empty path", map[string]string{"k/kustomization.yaml": "resources: [\"\"]\n"}, Spec{Read: "namespace"}, "names no path"},
		{"none", map[string]string{"k/kustomization.yaml": "namePrefix: a\n"}, Spec{Read: "namespace"}, "k/kustomization.yaml: no kustomization file states namespace"},
		{"two documents", map[string]string{"k/kustomization.yaml": "namespace: a\n---\nnamespace: b\n"}, Spec{Read: "namespace"}, "line 3: a kustomization file holds one document"},
		{"no mapping", map[string]string{"k/kustomization.yaml": "- a\n"}, Spec{Read: "namespace"}, "is a mapping of keys, and this one is not"},
		{"does not parse", map[string]string{"k/kustomization.yaml": "a: [\n"}, Spec{Read: "namespace"}, "k/kustomization.yaml: "},
		{"resources not a list", map[string]string{"k/kustomization.yaml": "resources: a\n"}, Spec{Read: "namespace"}, "resources is a scalar, where kustomize reads a list"},
		{"resource a mapping", map[string]string{"k/kustomization.yaml": "resources: [{a: 1}]\n"}, Spec{Read: "namespace"}, "an item of resources is a mapping, where kustomize reads a string"},
		{"namespace a list", map[string]string{"k/kustomization.yaml": "namespace: [a]\n"}, Spec{Read: "namespace"}, "line 1: namespace is a sequence"},
		{"image not a mapping", map[string]string{"k/kustomization.yaml": "images: [a]\n"}, Spec{Read: "images", Name: "a", Field: "newTag"}, "an item of images is a scalar, where kustomize reads a mapping"},
		{"chart with no version", map[string]string{"k/kustomization.yaml": "helmCharts: [{name: c, repo: https://h}]\n"}, Spec{Read: "helmCharts", Name: "c"},
			`the chart "c" states no version, so helm pulls its latest release`},
		{"bad literal", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, literals: [=a]}]\n"}, Spec{Read: "configMapGenerator", Name: "g", Key: "K"},
			`the literal "=a" is not KEY=VALUE`},
		{"literal a list", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, literals: [[a]]}]\n"}, Spec{Read: "configMapGenerator", Name: "g", Key: "K"},
			"an item of literals of an item of configMapGenerator is a sequence, where kustomize reads a string"},
		{"key twice", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, literals: [K=a], envs: [e.env]}]\n", "k/e.env": "K=b\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, `sets the key "K" more than once, at k/kustomization.yaml:1 and k/e.env:1`},
		{"key from a file", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, files: [K=k.txt, sub/K]}]\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, `is the whole text of the file "K=k.txt"`},
		{"env outside", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, env: ../e.env}]\n", "e.env": "K=b\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, `the env file "../e.env" leads to "e.env", outside the kustomization file's directory "k"`},
		{"env missing", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, `k/kustomization.yaml:1: the env file "e.env": `},
		{"env bad name", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n", "k/e.env": "A B=1\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, `k/e.env: line 1: "A B" is no environment variable name`},
		{"env not UTF-8", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n", "k/e.env": "\n\xff\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "line 2: the line is not UTF-8"},
		{"env lone CR", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n", "k/e.env": "A=1\rK=2\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "line 1: the line holds a carriage return before its end"},
		{"env line too long", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n", "k/e.env": "K=" + strings.Repeat("x", 1<<16-3) + "\r\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "line 1: the line is 65536 bytes long, as long as kustomize's line scanner reads, so kustomize drops it and every line after it"},
		{"empty base", map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [d.yaml, ../base]\n", "k/d.yaml": web,
			"base/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"}, Spec{Read: "namespace"},
			"base/kustomization.yaml: line 1: the kustomization file states nothing but its apiVersion and kind, which kustomize refuses as empty"},
		{"empty folded lists", map[string]string{"k/kustomization.yaml": "bases: []\nimageTags: []\nhelmChartInflationGenerator: []\nnamespace: \"\"\n"}, Spec{Read: "namespace"},
			"kustomize refuses as empty"},
		{"kind Foo", map[string]string{"k/kustomization.yaml": "kind: Foo\nnamespace: prod\n"}, Spec{Read: "namespace"}, `line 1: the kind is "Foo"; kustomize reads only Kustomization or Component`},
		{"kind in lower case", map[string]string{"k/kustomization.yaml": "kind: kustomization\nnamespace: prod\n"}, Spec{Read: "namespace"}, `the kind is "kustomization"`},
		{"apiVersion v1", map[string]string{"k/kustomization.yaml": "apiVersion: v1\nnamespace: prod\n"}, Spec{Read: "namespace"},
			`line 1: the apiVersion is "v1"; kustomize reads a Kustomization only as kustomize.config.k8s.io/v1beta1`},
		{"component of the Kustomization's version", map[string]string{"k/kustomization.yaml": "namespace: k\ncomponents: [../comp]\n",
			"comp/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Component\nnamespace: c\n"}, Spec{Read: "namespace"},
			`comp/kustomization.yaml: line 1: the apiVersion is "kustomize.config.k8s.io/v1beta1"; kustomize reads a Component only as kustomize.config.k8s.io/v1alpha1`},
		{"gh: is no remote", map[string]string{"k/kustomization.yaml": "namespace: prod\ncomponents: [\"gh:o/r/comp\"]\n"}, Spec{Read: "namespace"},
			`components names "gh:o/r/comp", which the repository does not hold`},
		{"host with no scheme is no remote", map[string]string{"k/kustomization.yaml": "namespace: prod\nresources: [example.com/o/r]\n"}, Spec{Read: "namespace"},
			`resources names "example.com/o/r", which the repository does not hold`},
		{"env CR first", map[string]string{"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n", "k/e.env": "\rK=2\n"},
			Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "line 1: the line holds a carriage return before its end"},
	} {
		t.Run(c.name, func(t *testing.T) { refused(t, c.files, c.spec, c.want) })
	}
}

// Kustomization files lead to one another at most maxDepth deep. Planted
// break: the depth not counted, which reads the chain to its end.
func TestTheTreeIsBoundedInDepth(t *testing.T) {
	files := map[string]string{"k/kustomization.yaml": "resources: [../d0]\n"}
	for i := range maxDepth + 1 {
		files[fmt.Sprintf("d%d/kustomization.yaml", i)] = fmt.Sprintf("resources: [../d%d]\n", i+1)
	}
	files[fmt.Sprintf("d%d/kustomization.yaml", maxDepth+1)] = "namespace: ns\n"
	refused(t, files, Spec{Read: "namespace"}, "lead to one another more than 64 deep")
	delete(files, "k/kustomization.yaml")
	if got := run(t, files, Spec{OneFile: core.OneFile{File: "d1"}, Read: "namespace"}); got != fmt.Sprintf("ns@d%d/kustomization.yaml:1", maxDepth+1) {
		t.Errorf("at the limit: got %q", got)
	}
}

// An env file's first line may start with a byte order mark, which comes
// off, and a line ending in CR LF keeps no CR. Planted breaks: the mark
// kept, the CR kept.
func TestAnEnvFileReadsAsKustomizeReadsIt(t *testing.T) {
	files := map[string]string{
		"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\n",
		"k/e.env":              "\uFEFFK=a\r\nL=b\r\n",
	}
	if got := run(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "K"}); got != "a@k/e.env:1" {
		t.Errorf("K: got %q", got)
	}
	if got := run(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "L"}); got != "b@k/e.env:2" {
		t.Errorf("L: got %q", got)
	}
	long := strings.Repeat("x", 1<<16-4)
	files["k/e.env"] = "L=b\nK=" + long + "\r\n"
	if got := run(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "K"}); got != long+"@k/e.env:2" {
		t.Errorf("the longest line kustomize reads: got %d bytes", len(got))
	}
}

// A read follows at most core.MaxValues objects, here ConfigMaps of one
// name in as many namespaces. It parses a 4 MB file, seconds of work, so
// make slow runs it. Planted break: a generator's ConfigMaps not counted.
func TestTheValuesAreCapped(t *testing.T) {
	slowOnly(t)
	var gens strings.Builder
	for i := range core.MaxValues {
		fmt.Fprintf(&gens, "{name: g, namespace: n%d, literals: [K=a]},", i)
	}
	files := map[string]string{
		"k/kustomization.yaml": "configMapGenerator: [{name: g, envs: [e.env]}]\nresources: [../b]\n",
		"k/e.env":              "K=a\n",
		"b/kustomization.yaml": "configMapGenerator: [" + gens.String() + "{name: g, literals: [K=a]}]\n",
	}
	refused(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "K"}, "b/kustomization.yaml: the extractor selects more than 100000 values, the limit")
}

// The files of one read hold at most max_bytes in all. Planted break: each
// file given the whole limit.
func TestTheFilesShareMaxBytes(t *testing.T) {
	files := map[string]string{
		"k/kustomization.yaml": "resources: [../b]\n# " + strings.Repeat("x", 40) + "\n",
		"b/kustomization.yaml": "namespace: ns\n# " + strings.Repeat("x", 40) + "\n",
	}
	refused(t, files, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml", MaxBytes: 100}, Read: "namespace"}, "hold at most max_bytes, 100, in all")
	if got := run(t, files, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml", MaxBytes: 200}, Read: "namespace"}); got != "ns@b/kustomization.yaml:1" {
		t.Errorf("got %q", got)
	}
	_, err := extracttest.Run(t, build, Spec{OneFile: core.OneFile{File: "k/kustomization.yaml", MaxBytes: 40}, Read: "namespace"}, extracttest.Tracked(t, files))
	if err == nil || strings.Contains(err.Error(), "in all") {
		t.Errorf("the first file over max_bytes: got %v, want the reader's own refusal, which names no share", err)
	}
}

// An empty file, a null document and a file of comments state nothing,
// and kustomize refuses each as an empty kustomization; a null list
// states nothing, and a literal of two quotes is the empty text. Planted
// breaks: an empty file read, a null list refused as a scalar, two quotes
// left on.
func TestEmptyAndNullStateNothing(t *testing.T) {
	for _, body := range []string{"", "~\n", "# c\n"} {
		refused(t, map[string]string{"k/kustomization.yaml": body}, Spec{Read: "namespace"}, "k/kustomization.yaml: line 1: the kustomization file states nothing but its apiVersion and kind")
	}
	refused(t, map[string]string{"k/kustomization.yaml": ""}, Spec{Read: "helmCharts", Name: "c"}, "kustomize refuses as empty")
	refused(t, map[string]string{"k/kustomization.yaml": "namespace: \"\"\nresources: []\n"}, Spec{Read: "namespace"}, "k/kustomization.yaml: no kustomization file states namespace")
	files := map[string]string{"k/kustomization.yaml": "resources: ~\ncomponents:\nnamespace: ns\nconfigMapGenerator: [{name: g, literals: ['K=\"\"']}]\n"}
	if got := run(t, files, Spec{Read: "namespace"}); got != "ns@k/kustomization.yaml:3" {
		t.Errorf("namespace: got %q", got)
	}
	if got := run(t, files, Spec{Read: "configMapGenerator", Name: "g", Key: "K"}); got != "@k/kustomization.yaml:4" {
		t.Errorf("K: got %q", got)
	}
}

// A spec is refused at load where it names no field, leaves out a selector
// its field needs, sets one it does not take, names an image field
// kustomize does not set, or is past the length limit.
func TestASpecIsCheckedAtLoad(t *testing.T) {
	long := strings.Repeat("a", maxName+1)
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Read: "nameSuffix"}, `read is "nameSuffix"; write one of images, namespace, namePrefix, configMapGenerator, helmCharts`},
		{Spec{Read: "images", Field: "newTag"}, "read: images needs name"},
		{Spec{Read: "images", Name: "a"}, "read: images needs field"},
		{Spec{Read: "images", Name: "a", Field: "tag"}, `field is "tag"; an image's fields are newName, newTag, digest`},
		{Spec{Read: "namespace", Name: "a"}, "read: namespace takes no name"},
		{Spec{Read: "namespace", Key: "a"}, "read: namespace takes no key"},
		{Spec{Read: "helmCharts", Name: "a", Field: "version"}, "read: helmCharts takes no field"},
		{Spec{Read: "configMapGenerator", Name: "a"}, "read: configMapGenerator needs key"},
		{Spec{Read: "namespace", Name: long}, "name \"" + long[:10]},
		{Spec{Read: "namespace", OneFile: core.OneFile{File: "../k"}}, "outside the repository"},
	} {
		if c.spec.File == "" {
			c.spec.File = "k"
		}
		_, err := build(c.spec)
		extracttest.WantError(t, err, c.want)
	}
	if _, err := build(Spec{OneFile: core.OneFile{File: "k"}, Read: "namespace", Name: strings.Repeat("a", maxName)}); err == nil || !strings.Contains(err.Error(), "takes no name") {
		t.Errorf("a name of the limit's length: %v", err)
	}
}

// Place keeps only the cleaned file, and Resolve writes out max_bytes.
func TestPlaceAndResolve(t *testing.T) {
	s := Spec{OneFile: core.OneFile{File: "k/./kustomization.yaml", MaxBytes: 9}, Read: "namespace"}
	if p := Place(s); p.File != "k/kustomization.yaml" || p.MaxBytes != 0 || p.Read != "namespace" {
		t.Errorf("Place: %+v", p)
	}
	if r := Resolve(Spec{Read: "namespace"}); r.MaxBytes != core.DefaultMaxBytes {
		t.Errorf("Resolve: %+v", r)
	}
	if d := Describe(s); d.Label != "kustomize" || !d.NotLiteral {
		t.Errorf("Describe: %+v", d)
	}
}

// gitRemote takes the forms kustomize api v0.21.3's
// git.NewRepoSpecFromURL parses, in any case, and no local path, and
// httpFile the URLs its loader fetches as files. Planted breaks: the user
// form not taken, a github.com host taken only in lower case, a path of
// one name taken as a repository.
func TestRemote(t *testing.T) {
	for p, want := range map[string]bool{
		"https://github.com/o/r": true, "ssh://git@h/o/r": true, "git@github.com:o/r": true, "git::https://h/o/r": true, "GIT::HTTPS://h/o/r": true,
		"github.com/o/r//d?ref=v1": true, "GitHub.com/o/r": true, "github.com:o/r": true, "git@h:o/r": true, "a@b/c/d": true,
		"https://h/_git/r/sub": true, "https://h/r.git": true, "file:///srv/repo": true, "git@/o/r": true, "git@:a/b": false, "https://h/o/r//../x": false,
		"ssh://git@h/r": false, "github.com/o": false, "gh:o/r": false, "example.com/o/r": false, "vendor/github.com/o/r": false,
		"../base": false, "base": false, "./a.b/c": false, ".hidden/x": false, "a.yaml": false, "/abs/github.com/o/r": false, "https://": false,
	} {
		if got := gitRemote(p); got != want {
			t.Errorf("gitRemote(%q): got %v, want %v", p, got, want)
		}
	}
	for p, want := range map[string]bool{"https://h/x.yaml": true, "HTTP://h/x": true, "ssh://h/x": false, "github.com/o/r": false, "x.yaml": false} {
		if got := httpFile(p); got != want {
			t.Errorf("httpFile(%q): got %v, want %v", p, got, want)
		}
	}
}
