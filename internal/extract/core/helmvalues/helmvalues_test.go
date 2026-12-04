package helmvalues

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parsers are the yaml reader's parsers, as the facade hands them.
var parsers = core.Parsers{YAML: func(data []byte, expanded int) ([]*core.Node, int, error) {
	return yaml.ParseNoted(data, expanded, nil)
}}

// read is the images Images reads in data as values.yaml, each written
// text@line [origin], a not literal one with a ! before it, and the error.
func read(t *testing.T, data string) (string, error) {
	t.Helper()
	x, err := Images("values.yaml", 0, parsers)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.(core.FileReader).FromShared([]byte(data), &core.Spent{})
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		if v.At.File != "values.yaml" {
			t.Errorf("%s at %s", v.Text, v.At.File)
		}
		out = append(out, fmt.Sprintf("%s%s@%d [%s]", mark, v.Text, v.At.Line, v.Origin))
	}
	return strings.Join(out, " "), err
}

// Every shape a chart writes an image in joins into one reference at the
// line of its repository or its string: the registry form, a tag and a
// digest, a string, a key that ends in Image, Image itself among them,
// and an image in a list; a mapping with no tag, one with a digest, a
// number tag and a template's {{ are not literal. Planted breaks: the registry left off; the digest's @ written
// as :; a number tag taken as literal; a missing tag taken as literal; a
// key that ends in image (lower case) taken; the sequence not walked.
func TestWalkJoinsTheShapesChartsWrite(t *testing.T) {
	data := `image:
  registry: ghcr.io
  repository: org/api
  tag: "2.1"
  pullPolicy: IfNotPresent
sidecar:
  image:
    repository: envoyproxy/envoy
    tag: v1.31.0
    digest: sha256:86e0e091d0da6bde2456dbb48306f3956bbeb2eae1b5b9a43045843f69fe4aaa
  initImage: busybox:1.36
  Image: busybox:1.37
  pullimage: no:1
untagged:
  image: {repository: nginx}
numbered:
  image: {repository: redis, tag: 7.10}
templated:
  image: "{{ .Values.global.registry }}/app:1"
extraContainers:
- name: x
  image: alpine:3
"weird.key":
  image: a:1
`
	got, err := read(t, data)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`ghcr.io/org/api:2.1@3 [image]`,
		`!envoyproxy/envoy:v1.31.0@sha256:86e0e091d0da6bde2456dbb48306f3956bbeb2eae1b5b9a43045843f69fe4aaa@8 [sidecar.image]`,
		`busybox:1.36@11 [sidecar.initImage]`,
		`busybox:1.37@12 [sidecar.Image]`,
		`!nginx@15 [untagged.image]`,
		`!redis:7.10@17 [numbered.image]`,
		`!{{ .Values.global.registry }}/app:1@19 [templated.image]`,
		`alpine:3@22 [extraContainers[0].image]`,
		`a:1@24 ["weird.key".image]`,
	}, " ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", strings.ReplaceAll(got, "] ", "]\n"), strings.ReplaceAll(want, "] ", "]\n"))
	}
}

// A mapping under image with no repository is no image, and the walk goes
// on into it; a null, an empty string, a number and a sequence under image
// are none either. A digest with no tag joins, not literal. Planted breaks: a
// mapping with no repository joined; the walk not going on into it.
func TestWalkPassesOverWhatIsNoImage(t *testing.T) {
	got, err := read(t, `image: {pullPolicy: Always, nested: {image: app:1}}
a: {image: ~}
b: {image: ""}
c: {image: 3}
d: {image: [x]}
e: {image: {repository: "", tag: "1"}}
f: {image: {repository: x, tag: "", digest: "sha256:aa"}}
g: {image: {registry: ~, repository: z, tag: "1"}}
`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `app:1@1 [image.nested.image] !x@sha256:aa@7 [f.image] z:1@8 [g.image]`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A tree that sets a global registry, as Bitnami's charts read it, makes
// every image it names not literal, before or after the global and in any
// document that sets one; an empty or null global does not. Planted
// breaks: note taken out of the walk; the global looked for only before
// the images; an empty global taken as set; a null global taken as set.
func TestWalkGlobalRegistry(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"image:\n  registry: docker.io\n  repository: bitnami/nginx\n  tag: \"1.25.0\"\nglobal:\n  imageRegistry: my.registry.example\nsideImage: a:1\n",
			`!docker.io/bitnami/nginx:1.25.0@3 [image] !a:1@7 [sideImage]`},
		{"sub:\n  global: {imageRegistry: r.example}\nimage: {repository: x, tag: \"1\"}\n", `!x:1@3 [image]`},
		{"global: {imageRegistry: \"\"}\nimage: {repository: x, tag: \"1\"}\n", `x:1@2 [image]`},
		{"global: {imageRegistry: ~}\nimage: {repository: x, tag: \"1\"}\n", `x:1@2 [image]`},
		{"global: {imageRegistry: r}\n---\nimage: {repository: x, tag: \"1\"}\n", `x:1@3 [image]`},
	} {
		if got, err := read(t, c.data); err != nil || got != c.want {
			t.Errorf("%q: got %s, %v; want %s", c.data, got, err, c.want)
		}
	}
}

// A part Helm's YAML 1.1 reads as no string, or as other text, is not
// literal: a plain yes or On tag, a number tag or registry, 0b1 among them; and a
// mapping with a key the shapes do not know is not either, since the
// template may join it. An image or a part under a tag errata does not
// know is not literal either. A quoted "8.0", which YAML 1.2 keeps only
// quoted, and a pullPolicy, pullSecrets or debug key stay literal. Planted
// breaks: retyped reading the type alone; plainText always true; known
// always true; the registry left out of the parts retyped reads; a
// string's or a part's tag mark dropped. A file whose
// other tags hold an LS, which libyaml takes as a line break, and open and
// close a quote still gives the plain yes as not literal: loaded's one
// sequence must not answer it from its neighbour's item (planted break:
// mayRetype not looking past the first byte).
func TestWalkWhatHelmReadsOtherwise(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"image: {repository: nginx, tag: yes}\n", `!nginx:yes@1 [image]`},
		{"image: {repository: nginx, tag: On}\n", `!nginx:On@1 [image]`},
		{"image: {repository: nginx, tag: 0b1}\n", `!nginx:0b1@1 [image]`},
		{"image: {registry: 1e3, repository: nginx, tag: \"1\"}\n", `!1e3/nginx:1@1 [image]`},
		{"image: {registry: on, repository: nginx, tag: \"1\"}\n", `!on/nginx:1@1 [image]`},
		{"image: {repository: nginx, tag: \"8.0\"}\n", `nginx:8.0@1 [image]`},
		{"image: yes\n", `!yes@1 [image]`},
		{"image: !Ref app:1\n", `!app:1@1 [image]`},
		{"image: {repository: !Ref r, tag: \"1\"}\n", `!r:1@1 [image]`},
		{"image: {registry: ghcr.io, repository: org, name: app, tag: \"1\"}\n", `!ghcr.io/org:1@1 [image]`},
		{"image: {repository: org/app, tag: \"1\", pullPolicy: Always, pullSecrets: [s], debug: false}\n", `org/app:1@1 [image]`},
		{"a: {image: {repository: nginx, tag: \"1\\L- 2\", name: z}}\nb: {image: {repository: nginx, tag: yes}}\nc: {image: {repository: nginx, tag: \"- \\\"q\", name: z}}\nd: {image: {repository: nginx, tag: \"1\\\"\", name: z}}\n", "!nginx:1\u2028- 2@1 [a.image] !nginx:yes@2 [b.image] !nginx:- \"q@3 [c.image] !nginx:1\"@4 [d.image]"},
	} {
		if got, err := read(t, c.data); err != nil || got != c.want {
			t.Errorf("%q: got %s, %v; want %s", c.data, got, err, c.want)
		}
	}
}

// A file with no image says so; one that does not parse is refused; a
// file of several documents is read whole. Planted break: only the first
// document read.
func TestImagesReadsAFile(t *testing.T) {
	_, err := read(t, "replicas: 2\n")
	var none *check.NoValue
	if !errors.As(err, &none) || none.Reason != "values.yaml: the values name no image" {
		t.Errorf("no image: %v", err)
	}
	if _, err := read(t, "image: [\n"); err == nil || !strings.HasPrefix(err.Error(), "values.yaml: ") {
		t.Errorf("a file that does not parse: %v", err)
	}
	got, err := read(t, "image: a:1\n---\nimage: b:2\n")
	if err != nil || got != "a:1@1 [image] b:2@3 [image]" {
		t.Errorf("two documents: %s, %v", got, err)
	}
	if _, err := Images("../values.yaml", 0, parsers); err == nil {
		t.Error("a path outside the repository was taken")
	}
}

// images is a sequence of n items, each a mapping whose image is a.
func images(n int) *core.Node {
	item := &core.Node{Shape: core.Mapping, Keys: []string{"image"}, Field: map[string]*core.Node{"image": {Shape: core.Scalar, Text: "a", Line: 1}}}
	l := &core.Node{Shape: core.Sequence, Items: make([]*core.Node, n)}
	for i := range l.Items {
		l.Items[i] = item
	}
	return &core.Node{Shape: core.Mapping, Keys: []string{"l"}, Field: map[string]*core.Node{"l": l}}
}

// The walk refuses past core.MaxValues images, in one document and across
// several, as a parser that makes the trees hands them, and takes exactly
// that many. Planted breaks: either bound dropped; the bound across
// documents taken as >=.
func TestWalkBoundsTheImages(t *testing.T) {
	want := fmt.Sprintf("more than %d images", core.MaxValues)
	if _, err := Walk(images(core.MaxValues + 1)); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("one document: %v", err)
	}
	if vs, err := Walk(images(core.MaxValues)); err != nil || len(vs) != core.MaxValues {
		t.Errorf("at the limit: %d values, %v", len(vs), err)
	}
	half := images(core.MaxValues/2 + 1)
	x := extractor{Source: core.Source{File: "values.yaml", Limit: 1 << 20}, yaml: func([]byte, int) ([]*core.Node, int, error) {
		return []*core.Node{half, half}, 0, nil
	}}
	if _, err := x.FromShared([]byte("l: []\n"), &core.Spent{}); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("two documents: %v", err)
	}
	full, one := images(core.MaxValues-1), images(1)
	x.yaml = func([]byte, int) ([]*core.Node, int, error) { return []*core.Node{full, one}, 0, nil }
	if vs, err := x.FromShared([]byte("l: []\n"), &core.Spent{}); err != nil || len(vs) != core.MaxValues {
		t.Errorf("two documents at the limit: %d values, %v", len(vs), err)
	}
}

// The reader takes the names Helm and helm -f give a values file. Planted
// breaks: values.yml left out; any name that starts with values taken.
func TestChooses(t *testing.T) {
	for file, want := range map[string]bool{
		"values.yaml": true, "charts/api/values.yml": true, "values-prod.yaml": true, "env/values.staging.yaml": true,
		"values.json": false, "valuesx.yaml": false, "my-values.yaml": false, "values.yaml.bak": false, "Chart.yaml": false,
	} {
		if got := Chooses(file); got != want {
			t.Errorf("%s: %t, want %t", file, got, want)
		}
	}
}
