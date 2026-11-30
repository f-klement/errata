package extract

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/dockerfile"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/image"
)

// fakeImage is an image reader of a file named *.fake, declared as a reader
// package declares one, at an Order past every real reader's.
var fakeImage = check.ImageChoice{Order: 1000, Chooses: func(file string) bool { return filepath.Ext(file) == ".fake" }}

// fakeImageRead is the fake image reader's Read: one value naming the file
// and whether the facade handed it the YAML parser.
func fakeImageRead(file string, _ int64, p core.Parsers) (check.Extractor, error) {
	return fakeRead{text: fmt.Sprintf("image of %s, parsed %t", file, p.YAML != nil), file: file}, nil
}

// fakeImageKinds are kinds with a fake kind registered after them, which
// declares i and read as its image reader.
func fakeImageKinds(i *check.ImageChoice, read func(string, int64, core.Parsers) (check.Extractor, error)) table {
	k := core.Kind[fakeSpec]{Key: "fake", Image: i, ImageRead: read}
	return registry(append(slices.Clone(kinds.order), register(k, nil))...)
}

// imageValues extracts an image spec through the facade in root, each value
// as text@file:line [origin], a not literal one with a ! before it.
func imageValues(t *testing.T, s image.Spec, root string) (string, error) {
	t.Helper()
	x, err := Build(Of(image.Kind, s))
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(t.Context(), root)
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, fmt.Sprintf("%s%s@%s:%d [%s]", mark, v.Text, v.At.File, v.At.Line, v.Origin))
	}
	return strings.Join(out, " "), err
}

// image asks the readers kinds declares and the reader of Helm values: a
// Dockerfile's stages, a manifest's containers, a chart's values, a
// Compose project's services, a GitLab CI job's image and services and a
// workflow job's container, each value naming its reader and its place, a
// values file and the CI files read by their reader and the manifest
// reader both, which finds no workload there. Planted breaks: the
// helm-values reader not added; register not handing a kind's Image on;
// the parsers not bound.
func TestImageAsksEveryReader(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"Dockerfile":               "ARG V=1.27\nFROM golang:1.23 AS build\nFROM nginx:$V\nCOPY --from=build /x /x\n",
		"deploy/api.yaml":          "kind: Deployment\nmetadata: {name: api}\nspec:\n  template:\n    spec:\n      containers:\n      - name: web\n        image: nginx:1.27\n",
		"charts/api/values.yaml":   "image:\n  repository: nginx\n  tag: \"1.26\"\n",
		"charts/api/values-x.yml":  "replicas: 1\n",
		"compose.yaml":             "services:\n  web:\n    image: nginx:1.27\n",
		".gitlab-ci.yml":           ".t: &t {script: [x]}\nbuild:\n  <<: *t\n  image: !reference [.img, image]\n  services: [redis:7]\n.img: {image: golang:1.23}\n",
		".github/workflows/ci.yml": "on: push\njobs:\n  test:\n    runs-on: x\n    container: nginx:1.27\n    steps: [{run: t}]\n",
	})
	got, err := imageValues(t, image.Spec{Files: []string{"Dockerfile", "deploy/api.yaml", "charts/api/values.yaml", "charts/api/values-x.yml", "compose.yaml", ".gitlab-ci.yml", ".github/workflows/ci.yml"}}, root)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`golang:1.23@Dockerfile:2 [dockerfile stage "build"]`,
		`nginx:1.27@Dockerfile:3 [dockerfile stage 1]`,
		`nginx:1.27@deploy/api.yaml:8 [k8s Deployment "api" container "web"]`,
		`nginx:1.26@charts/api/values.yaml:2 [helm-values image]`,
		`nginx:1.27@compose.yaml:3 [compose service "web"]`,
		`golang:1.23@.gitlab-ci.yml:6 [gitlab-ci job "build" image]`,
		`redis:7@.gitlab-ci.yml:5 [gitlab-ci job "build" services[0]]`,
		`nginx:1.27@.github/workflows/ci.yml:5 [github-actions job "test" container]`,
	}, " ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	got, err = imageValues(t, image.Spec{Files: []string{"charts/api/values.yaml"}, Readers: map[string]string{"charts/api/values.yaml": "k8s"}}, root)
	if err != nil || got != "" {
		t.Errorf("values read as a manifest alone: %q, %v", got, err)
	}
	x, err := image.Build(image.Spec{Files: []string{"a.fake"}}, imageReadersOf(fakeImageKinds(&fakeImage, fakeImageRead)))
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Repo(t, map[string]string{"a.fake": "x\n"}))
	if err != nil || len(vs) != 1 || vs[0].Text != "image of a.fake, parsed true" || vs[0].Origin != "fake" {
		t.Errorf("the fake reader: %+v, %v", vs, err)
	}
}

// image lists its readers by their Order: dockerfile, helm-values,
// compose, gitlab-ci, github-actions, k8s.
// Planted break: helm-values' Order past k8s's.
func TestImageListsItsReadersInOrder(t *testing.T) {
	_, err := Build(Of(image.Kind, image.Spec{Files: []string{"a"}, Readers: map[string]string{"a": "yaml"}}))
	extracttest.WantError(t, err, `readers gives "a" the reader "yaml"; write one of dockerfile, helm-values, compose, gitlab-ci, github-actions, k8s`)
}

// imageReadersOf refuses two image readers at one Order, the values
// reader's included, one with no Chooses or no ImageRead, and an ImageRead
// with no Image, by its panic. Planted breaks: each check dropped; the
// values reader's Order not taken.
func TestImageReadersOfRefuses(t *testing.T) {
	same, values, noChooses := fakeImage, fakeImage, fakeImage
	same.Order = dockerfile.Kind.Image.Order
	values.Order = 20
	noChooses.Chooses = nil
	for name, c := range map[string]struct {
		i    *check.ImageChoice
		read func(string, int64, core.Parsers) (check.Extractor, error)
		want string
	}{
		"order":    {&same, fakeImageRead, `extract: the image readers "dockerfile" and "fake" are both at order 10`},
		"values":   {&values, fakeImageRead, `extract: the image readers "helm-values" and "fake" are both at order 20`},
		"chooses":  {&noChooses, fakeImageRead, `extract: the image reader "fake" has no Chooses or no ImageRead`},
		"read":     {&fakeImage, nil, `extract: the image reader "fake" has no Chooses or no ImageRead`},
		"no image": {nil, fakeImageRead, `extract: the kind "fake" has an ImageRead and no Image`},
	} {
		func() {
			defer func() {
				if r := recover(); r != c.want {
					t.Errorf("%s: recovered %v, want %s", name, r, c.want)
				}
			}()
			imageReadersOf(fakeImageKinds(c.i, c.read))
		}()
	}
}

// register hands on a kind's image reader declaration as the kind wrote
// it. Planted break: register copying the declaration.
func TestRegisterHandsOnTheImageDeclaration(t *testing.T) {
	if got := fakeImageKinds(&fakeImage, fakeImageRead).byKey["fake"].Image; got != &fakeImage {
		t.Errorf("the registry holds %p, not the declaration %p", got, &fakeImage)
	}
}

// A generated repository of a Dockerfile, a manifest and a values file,
// each naming images among lines that name none: the image kind gives
// every image once, each inside its file at a line that holds its text,
// or for a values mapping its repository, in the order the files are
// listed.
func TestPropertyImageValuesSitAtTheirLine(tt *testing.T) {
	rapid.Check(tt, func(t *rapid.T) {
		word := rapid.StringMatching(`[a-z][a-z0-9]{0,5}`)
		files := map[string]*extracttest.LineWriter{}
		want := map[string][]string{}
		order := []string{"Dockerfile", "deploy.yaml", "values.yaml"}
		for _, f := range order {
			files[f] = &extracttest.LineWriter{End: func() string { return "\n" }}
		}
		files["Dockerfile"].Add("FROM scratch")
		files["deploy.yaml"].Add("kind: Pod")
		files["deploy.yaml"].Add("spec:")
		files["deploy.yaml"].Add("  containers:")
		for i := range rapid.IntRange(1, 6).Draw(t, "images") {
			ref := word.Draw(t, "repository") + ":" + word.Draw(t, "tag")
			switch rapid.IntRange(0, 2).Draw(t, "file") {
			case 0:
				w := files["Dockerfile"]
				w.Add("# FROM no")
				line := w.Add("FROM %s AS s%d", ref, i)
				want["Dockerfile"] = append(want["Dockerfile"], fmt.Sprintf("Dockerfile:%d:%s", line, ref))
			case 1:
				w := files["deploy.yaml"]
				w.Add("  - name: c%d", i)
				line := w.Add("    image: %s", ref)
				want["deploy.yaml"] = append(want["deploy.yaml"], fmt.Sprintf("deploy.yaml:%d:%s", line, ref))
			default:
				w := files["values.yaml"]
				w.Add("s%d:", i)
				w.Add("  image:")
				repo, tag, _ := strings.Cut(ref, ":")
				line := w.Add("    repository: %s", repo)
				w.Add("    tag: %q", tag)
				want["values.yaml"] = append(want["values.yaml"], fmt.Sprintf("values.yaml:%d:%s", line, ref))
			}
		}
		contents := map[string]string{}
		for f, w := range files {
			contents[f] = w.Text.String()
		}
		root := tt.TempDir()
		for f, c := range contents {
			if err := os.WriteFile(filepath.Join(root, f), []byte(c), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := extracttest.MustExtract(t, func(s image.Spec) (check.Extractor, error) { return Build(Of(image.Kind, s)) },
			image.Spec{Files: []string{"Dockerfile", "deploy.yaml", "values.yaml"}}, root)
		var texts []string
		for _, v := range got {
			data := []byte(contents[v.At.File])
			extracttest.CheckLine(t, v, strings.Split(string(data), "\n"), data)
			texts = append(texts, fmt.Sprintf("%s:%d:%s", v.At.File, v.At.Line, v.Text))
		}
		var all []string
		for _, f := range order {
			all = append(all, want[f]...)
		}
		if g, w := strings.Join(texts, " "), strings.Join(all, " "); g != w {
			t.Fatalf("got  %s\nwant %s\n%v", g, w, contents)
		}
	})
}

// Any file the image kind's readers read gives images each inside the file
// at a line of it, each naming its reader, or is refused, never a crash:
// the same bytes as a Dockerfile, a manifest and a values file.
func FuzzImage(f *testing.F) {
	f.Add("ARG V=1\nFROM a:$V AS b\nFROM b\nFROM scratch\n")
	f.Add("kind: Pod\nspec: {containers: [{name: c, image: \"x:1\"}], initContainers: [{image: ~}]}\n")
	f.Add("image: {registry: r, repository: a, tag: 1.10}\nl: [{image: b}]\n")
	root := f.TempDir()
	names := []string{"Dockerfile", "deploy.yaml", "values.yaml"}
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 1<<16 {
			return
		}
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(root, n), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		x, err := Build(Of(image.Kind, image.Spec{Files: names, MaxBytes: 1 << 20}))
		if err != nil {
			t.Fatal(err)
		}
		vs, err := x.Extract(t.Context(), root)
		if err != nil {
			return
		}
		lines := core.LastLine([]byte(body))
		for _, v := range vs {
			reader, _, _ := strings.Cut(v.Origin, " ")
			if !slices.Contains(names, v.At.File) || v.At.Line < 1 || v.At.Line > lines || !slices.Contains([]string{"dockerfile", "k8s", "helm-values"}, reader) {
				t.Fatalf("%q at %s:%d of %d lines, from %q", v.Text, v.At.File, v.At.Line, lines, v.Origin)
			}
		}
	})
}
