package gitlabci

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// readImages is what Images reads in a repository of files whose
// .gitlab-ci.yml is the main file, each value as values writes it and its
// origin after it.
func readImages(t *testing.T, files map[string]string) (string, error) {
	t.Helper()
	x, err := Images(".gitlab-ci.yml", 0, yamlParse)
	if err != nil {
		t.Fatalf("Images: %v", err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Repo(t, files))
	var out []string
	for _, v := range vs {
		out = append(out, values([]check.Value{v})+" "+v.Origin)
	}
	return strings.Join(out, "; "), err
}

// Images gives each job's image and services, in the order the file and
// its includes list the jobs: the default's a job inherits, its own over
// it, one through extends, the name of a mapping, a nested list of
// services flattened, a variable not literal, and none for a hidden job,
// a trigger job, a job that inherits no default and one with no image.
// Planted breaks: the default not inherited; the services not read; a
// mapping's name not taken; the trigger job read; the origin's keyword
// left off; a variable taken as literal.
func TestImages(t *testing.T) {
	got, err := readImages(t, map[string]string{
		".gitlab-ci.yml": `include: ci.yml
default:
  image: alpine:3.20
  services: [postgres:16]
.base: {image: {name: "golang:1.23", entrypoint: [""]}}
build: {extends: .base, script: [b]}
test:
  services:
    - redis:7
    - [{name: "mysql:8", alias: db}]
  script: [t]
push: {image: $CI_REGISTRY_IMAGE/app, script: [p]}
down: {trigger: {include: child.yml}}
bare: {inherit: {default: false}, script: [x]}
`,
		"ci.yml": "deploy: {image: \"bitnami/kubectl:1.31\", script: [d]}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`bitnami/kubectl:1.31@ci.yml:1 job "deploy" image`,
		`postgres:16@.gitlab-ci.yml:4 job "deploy" services[0]`,
		`golang:1.23@.gitlab-ci.yml:5 job "build" image`,
		`postgres:16@.gitlab-ci.yml:4 job "build" services[0]`,
		`alpine:3.20@.gitlab-ci.yml:3 job "test" image`,
		`redis:7@.gitlab-ci.yml:9 job "test" services[0]`,
		`mysql:8@.gitlab-ci.yml:10 job "test" services[1]`,
		`$CI_REGISTRY_IMAGE/app!@.gitlab-ci.yml:12 job "push" image`,
		`postgres:16@.gitlab-ci.yml:4 job "push" services[0]`,
	}, "; ")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", strings.ReplaceAll(got, "; ", "\n"), strings.ReplaceAll(want, "; ", "\n"))
	}
}

// A file whose jobs run in no image gives no value; what makes the
// configuration unknown makes the images unknown; and an image in a form
// GitLab refuses is refused. An empty image, which the runner replaces
// with its own default, gives none, as github-actions gives none for one;
// an empty image errata cannot vouch for, such as one !!binary decodes,
// stays not literal. Planted breaks: a mapping with no name taken as none;
// services that are no list read as one; the empty image kept; an empty
// image that is not literal dropped.
func TestImagesRefuses(t *testing.T) {
	if got, err := readImages(t, map[string]string{".gitlab-ci.yml": "build: {script: [b]}\nlint: {image: ~, script: [l]}\nempty: {image: \"\", script: [e]}\nnamed: {image: {name: \"\"}, services: [\"\"], script: [n]}\n"}); err != nil || got != "" {
		t.Errorf("no image: %q, %v", got, err)
	}
	if got, err := readImages(t, map[string]string{".gitlab-ci.yml": "job: {image: !!binary \"\", script: [x]}\n"}); err != nil || got != `!@.gitlab-ci.yml:1 job "job" image` {
		t.Errorf("a binary empty image: %q, %v", got, err)
	}
	for body, want := range map[string]string{
		"include: https://example.com/a.yml\nbuild: {image: a, script: [b]}\n": "which errata cannot read offline",
		"build: {image: {entrypoint: [x]}, script: [b]}\n":                     "image is a mapping with no name",
		"build: {services: redis, script: [b]}\n":                              "services is a scalar, not a list",
		"build: {image: [a], script: [b]}\n":                                   "image is a sequence, not an image's name",
	} {
		_, err := readImages(t, map[string]string{".gitlab-ci.yml": body})
		extracttest.WantError(t, err, want)
	}
}

// The image kind chooses the gitlab-ci reader for .gitlab-ci.yml, after
// Compose and before the manifest reader. Images refuses a path outside
// the repository. Planted break: Kind without its Image.
func TestImageChoice(t *testing.T) {
	if Kind.Image != &imageChoice || Kind.ImageRead == nil || imageChoice.Order != 40 {
		t.Errorf("Kind declares %+v", Kind.Image)
	}
	for file, want := range map[string]bool{".gitlab-ci.yml": true, "a/.gitlab-ci.yml": true, "ci.yml": false, ".gitlab-ci.yaml": false} {
		if got := imageChoice.Chooses(file); got != want {
			t.Errorf("%s: %t, want %t", file, got, want)
		}
	}
	if _, err := Images("../.gitlab-ci.yml", 0, yamlParse); err == nil {
		t.Error("a path outside the repository built")
	}
}
