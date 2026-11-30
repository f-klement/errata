package githubactions

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// readImages is what Images reads in the workflow, each value as values
// writes it and its origin after it.
func readImages(t *testing.T, workflow string) (string, error) {
	t.Helper()
	x, err := Images(wf, 0, yamlParse)
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Repo(t, map[string]string{wf: workflow}))
	var out []string
	for _, v := range vs {
		if v.At.File != wf {
			t.Errorf("%s at %s", v.Text, v.At.File)
		}
		out = append(out, values([]check.Value{v})+" "+v.Origin)
	}
	return strings.Join(out, "; "), err
}

// Images gives each job's container and services in the file's order: a
// string, a mapping's image, one for each combination of the matrix it
// names, an expression not literal, and none for a job with no container,
// a reusable workflow's job, and a service whose image is the empty
// string. Planted breaks: the services not read; a mapping's image not
// taken; the matrix not expanded; the empty image kept; the origin's key
// left off.
func TestImages(t *testing.T) {
	got, err := readImages(t, `on: push
jobs:
  build:
    runs-on: x
    container: node:22
    services:
      db: {image: "postgres:16"}
      off: {image: ""}
    steps: [{run: b}]
  test:
    runs-on: x
    strategy: {matrix: {img: ["alpine:3.20", "alpine:3.21"]}}
    container: {image: "${{ matrix.img }}", options: --cpus 1}
    steps: [{run: t}]
  push:
    runs-on: x
    container: ghcr.io/${{ github.repository }}:1
    steps: [{run: p}]
  plain:
    runs-on: x
    steps: [{run: x}]
  call:
    uses: ./.github/workflows/other.yml
`)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`node:22@5 job "build" container`,
		`postgres:16@7 job "build" service "db"`,
		`alpine:3.20@12[test (alpine:3.20)] job "test" container`,
		`alpine:3.21@12[test (alpine:3.21)] job "test" container`,
		`ghcr.io/${{ github.repository }}:1!@17 job "push" container`,
	}, "; ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", strings.ReplaceAll(got, "; ", "\n"), strings.ReplaceAll(want, "; ", "\n"))
	}
}

// A container or a service in a form GitHub refuses is refused, and a
// workflow with no container gives no value. Planted breaks: a mapping
// with no image taken as none; services that are no mapping read as none;
// a service's error passed over.
func TestImagesRefuses(t *testing.T) {
	if got, err := readImages(t, "on: push\njobs:\n  a: {runs-on: x, container: ~, steps: [{run: a}]}\n"); err != nil || got != "" {
		t.Errorf("no container: %q, %v", got, err)
	}
	for body, want := range map[string]string{
		"on: push\njobs:\n  a: {runs-on: x, container: {options: x}, steps: [{run: a}]}\n": `job "a" container has no image`,
		"on: push\njobs:\n  a: {runs-on: x, services: [db], steps: [{run: a}]}\n":          `the services of job "a" are a sequence`,
		"on: push\njobs:\n  a: {runs-on: x, container: [x], steps: [{run: a}]}\n":          `job "a" container is a sequence, not an image's name`,
		"on: push\njobs:\n  a: [x]\n": `job "a" is a sequence, not a mapping`,
		"on: push\njobs:\n  a: {runs-on: x, services: {db: {options: x}}, steps: [{run: a}]}\n": `job "a" service "db" has no image`,
	} {
		_, err := readImages(t, body)
		extracttest.WantError(t, err, want)
	}
}

// The image kind chooses the github-actions reader for a workflow, after
// the GitLab CI reader and before the manifest reader. Images refuses a
// path outside the repository. Planted break: Kind without its Image.
func TestImageChoice(t *testing.T) {
	if Kind.Image != &imageChoice || Kind.ImageRead == nil || imageChoice.Order != 50 {
		t.Errorf("Kind declares %+v", Kind.Image)
	}
	for file, want := range map[string]bool{wf: true, ".github/workflows/a.yaml": true, ".github/workflows/x/a.yml": false, "ci.yml": false} {
		if got := imageChoice.Chooses(file); got != want {
			t.Errorf("%s: %t, want %t", file, got, want)
		}
	}
	if _, err := Images("../ci.yml", 0, yamlParse); err == nil {
		t.Error("a path outside the repository built")
	}
}
