package k8s

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// readImages is the images Images reads in data as file, each written
// text@line [origin], a not literal one with a ! before it, and the error.
func readImages(t *testing.T, file, data string) (string, error) {
	t.Helper()
	x, err := Images(file, 0, parsers)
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
		out = append(out, fmt.Sprintf("%s%s@%d [%s]", mark, v.Text, v.At.Line, v.Origin))
	}
	return strings.Join(out, " "), err
}

// Images gives the image of every container of every group of every
// workload, a List's items and a JSON manifest's included, object by
// object in file order and in each the containers before the init
// containers, as workload.Of walks them, each naming its object and container; none for a container with no
// image, a null one or the empty string. Planted breaks: the init
// containers passed over; the List's items not walked; a null image given
// as a value; the empty image given as a value; the origin left off.
func TestImages(t *testing.T) {
	yamlData := `kind: Deployment
metadata: {name: api, namespace: prod}
spec:
  template:
    spec:
      initContainers:
      - name: migrate
        image: ghcr.io/org/migrate:1
      containers:
      - name: api
        image: "ghcr.io/org/api:2.1"
      - name: sidecar
      - name: none
        image: ~
      - name: empty
        image: ""
---
kind: List
items:
- kind: Pod
  metadata: {name: debug}
  spec:
    containers: [{name: c, image: busybox}]
---
kind: Service
metadata: {name: api}
`
	got, err := readImages(t, "deploy.yaml", yamlData)
	if err != nil {
		t.Fatal(err)
	}
	want := `ghcr.io/org/api:2.1@11 [Deployment "prod/api" container "api"] ghcr.io/org/migrate:1@8 [Deployment "prod/api" init container "migrate"] busybox@23 [Pod "debug" container "c"]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got, err = readImages(t, "pod.json", `{"kind": "Pod",
 "spec": {"containers": [{"name": "c",
   "image": "nginx:1.27"}]}}`)
	if err != nil || got != `nginx:1.27@3 [Pod container "c"]` {
		t.Errorf("JSON: %s, %v", got, err)
	}
}

// A manifest whose workloads name no image, or that holds none, gives no
// value and says so; an image that is not a string is refused, as the API
// server refuses it; a file that does not parse is refused. Planted
// breaks: a number image taken as its text; the NoValue left out.
func TestImagesRefuses(t *testing.T) {
	_, err := readImages(t, "values.yaml", "image: {repository: nginx}\n")
	var none *check.NoValue
	if !errors.As(err, &none) {
		t.Errorf("a file with no workload: %v, want no value", err)
	}
	for data, want := range map[string]string{
		"kind: Pod\nspec: {containers: [{name: c, image: 1.27}]}\n":        `m.yaml: line 2: the image of container "c" is a number`,
		"kind: Pod\nspec: {containers: [{name: c, image: true}]}\n":        `is a boolean`,
		"kind: Pod\nspec: {containers: [{name: c, image: {a: b}}]}\n":      `is a mapping`,
		"kind: Pod\nspec: {containers: [{name: c, image: [a]}]}\n":         `is a sequence`,
		"kind: Pod\nspec: {containers: [{name: c, image: x}]}\n  bad: [\n": `m.yaml`,
	} {
		_, err := readImages(t, "m.yaml", data)
		extracttest.WantError(t, err, want)
	}
}

// A value in a template file is not literal when the engine writes it or
// may leave it out, and in any file when it sits under a tag errata does
// not know. Planted breaks: workload.MarkTemplated not called; the image's mark
// dropped.
func TestImagesInATemplate(t *testing.T) {
	got, err := readImages(t, "pod.yaml.j2", "kind: Pod\nspec:\n  containers:\n  - name: c\n    image: app:{{ tag }}\n  - name: d\n    image: app:1\n")
	if err != nil || got != `!app:{{ tag }}@5 [Pod container "c"] app:1@7 [Pod container "d"]` {
		t.Errorf("got %s, %v", got, err)
	}
	got, err = readImages(t, "pod.yaml", "kind: Pod\nspec:\n  containers:\n  - {name: c, image: !Ref img}\n")
	if err != nil || got != `!img@4 [Pod container "c"]` {
		t.Errorf("a tag: got %s, %v", got, err)
	}
}

// The image kind chooses the reader for a name kubectl reads a manifest
// under, a template suffix taken off. Planted break: .yml left out.
func TestImageChoosesManifests(t *testing.T) {
	for file, want := range map[string]bool{
		"deploy.yaml": true, "k/deploy.yml": true, "pod.json": true, "pod.yaml.j2": true, "deploy.yaml.tmpl": true,
		"Dockerfile": false, "values.toml": false, "x.yaml.bak": false, "yaml": false,
	} {
		if got := Kind.Image.Chooses(file); got != want {
			t.Errorf("%s: chosen %t, want %t", file, got, want)
		}
	}
	if Kind.Image.Order != 90 {
		t.Errorf("order %d, want 90, after every narrower reader", Kind.Image.Order)
	}
}

// A generated manifest of several documents, each a workload of one of
// the kinds whose pod spec sits at another depth, with containers of each
// group that name an image or none, the containers written before the
// init containers: every image comes back once, in file order, inside the file at the line its image key is on.
func TestPropertyImagesSitAtTheirLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := extracttest.LineWriter{End: func() string { return "\n" }}
		var want []string
		for d := range rapid.IntRange(1, 4).Draw(t, "documents") {
			if d > 0 {
				w.Add("---")
			}
			kind := rapid.SampledFrom([]string{"Pod", "Deployment", "CronJob"}).Draw(t, "kind")
			w.Add("kind: %s", kind)
			if kind == "CronJob" {
				w.Add("apiVersion: batch/v1")
			}
			pad := map[string]string{"Pod": "", "Deployment": "    ", "CronJob": "        "}[kind]
			for _, l := range map[string][]string{"Deployment": {"spec:", "  template:"}, "CronJob": {"spec:", "  jobTemplate:", "    spec:", "      template:"}}[kind] {
				w.Add("%s", l)
			}
			w.Add("%sspec:", pad)
			for _, group := range []string{"containers", "initContainers"} {
				n := rapid.IntRange(0, 3).Draw(t, group)
				if n == 0 {
					continue
				}
				w.Add("%s  %s:", pad, group)
				for i := range n {
					w.Add("%s  - name: c%d", pad, i)
					if rapid.Bool().Draw(t, "comment") {
						w.Add("%s    # image: no", pad)
					}
					if rapid.Bool().Draw(t, "has image") {
						image := rapid.StringMatching(`[a-z][a-z0-9]{0,5}(:[a-z0-9.]{1,5})?`).Draw(t, "image")
						line := w.Add("%s    image: %s", pad, image)
						want = append(want, fmt.Sprintf("%s@%d", image, line))
					}
				}
			}
		}
		data := w.Text.String()
		x, err := Images("m.yaml", 0, parsers)
		if err != nil {
			t.Fatal(err)
		}
		got, err := x.(core.FileReader).FromShared([]byte(data), &core.Spent{})
		var none *check.NoValue
		if err != nil && !errors.As(err, &none) {
			t.Fatal(err)
		}
		fileLines := strings.Split(data, "\n")
		var texts []string
		for _, v := range got {
			extracttest.CheckLine(t, v, fileLines, []byte(data))
			texts = append(texts, fmt.Sprintf("%s@%d", v.Text, v.At.Line))
		}
		if g, w := strings.Join(texts, " "), strings.Join(want, " "); g != w {
			t.Fatalf("got  %s\nwant %s\n%s", g, w, data)
		}
	})
}
