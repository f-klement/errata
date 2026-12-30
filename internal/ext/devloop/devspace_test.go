package devloop

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// devspaceBase is a devspace.yaml of two images, a deployment and four
// profiles: one that merges, one that replaces, one whose parent merges
// first, and one a variable activates.
const devspaceBase = `version: v2beta1
name: shop
images:
  api:
    image: ghcr.io/shop/api
    dockerfile: ./api/Dockerfile
  web:
    image: ghcr.io/shop/web
deployments:
  app:
    helm:
      chart:
        name: ./chart
profiles:
- name: prod
  merge:
    images:
      api:
        dockerfile: ./api/Dockerfile.prod
      web: null
- name: only-db
  replace:
    images:
      db:
        image: postgres
- name: child
  parent: prod
  merge:
    images:
      api:
        image: ghcr.io/shop/api-child
- name: ci
  activation:
  - vars:
      CI: "true"
  merge:
    images:
      api:
        image: ghcr.io/shop/api-ci
`

// readDevspace reads key in text, a devspace.yaml, with profiles applied.
func readDevspace(t *testing.T, text, key string, profiles ...string) string {
	t.Helper()
	spec := `{"key": "` + key + `"`
	if profiles != nil {
		spec += `, "profiles": ["` + strings.Join(profiles, `", "`) + `"]`
	}
	return strings.Join(shown(ext.Extract(t, spec+"}", accepttest.File("devspace.yaml", text))), " ")
}

// noCI is devspaceBase without the profile a variable activates.
var noCI, _, _ = strings.Cut(devspaceBase, "- name: ci")

// A merge merges as a JSON merge patch, a null removing what it names; a
// replace replaces the section whole; a parent applies before its child.
// Planted breaks: mergePatch replacing a mapping whole; devspaceConfig
// applying the chain from its start.
func TestDevspaceProfiles(t *testing.T) {
	for _, c := range []struct {
		key      string
		profiles []string
		want     string
	}{
		{"images[*].image", nil, "devspace.yaml:5=ghcr.io/shop/api devspace.yaml:8=ghcr.io/shop/web"},
		{"images.api.dockerfile", []string{"prod"}, "devspace.yaml:19=./api/Dockerfile.prod"},
		{"images[*].image", []string{"prod"}, "devspace.yaml:5=ghcr.io/shop/api"},
		{"images[*].image", []string{"only-db"}, "devspace.yaml:25=postgres"},
		{"images[*].image", []string{"child"}, "devspace.yaml:31=ghcr.io/shop/api-child"},
		{"images.api.dockerfile", []string{"child"}, "devspace.yaml:19=./api/Dockerfile.prod"},
		{"images[*].image", []string{"child", "only-db"}, "devspace.yaml:25=postgres"},
		{"deployments.app.helm.chart.name", []string{"only-db"}, "devspace.yaml:13=./chart"},
	} {
		if got := readDevspace(t, noCI, c.key, c.profiles...); got != c.want {
			t.Errorf("%s with %q: got %q, want %q", c.key, c.profiles, got, c.want)
		}
	}
}

// A profile a variable or the environment may activate leaves what it
// would change not literal, its values laid over the file's; one whose
// condition is empty always applies. A value that names a variable is
// not literal. Planted breaks: devspaceActivation reading a condition with
// vars as empty; computes ignoring $.
func TestDevspaceActivationAndVariables(t *testing.T) {
	got := readDevspace(t, devspaceBase, "images.api.image")
	if got != "devspace.yaml:39=ghcr.io/shop/api-ci !" {
		t.Fatalf("maybe: got %q", got)
	}
	always := strings.Replace(devspaceBase, "  - vars:\n      CI: \"true\"\n", "  - {}\n", 1)
	if got := readDevspace(t, always, "images.api.image"); got != "devspace.yaml:38=ghcr.io/shop/api-ci" {
		t.Fatalf("always: got %q", got)
	}
	vars := strings.Replace(noCI, "image: ghcr.io/shop/web", "image: ${REGISTRY}/web", 1)
	if got := readDevspace(t, vars, "images.web.image"); got != "devspace.yaml:8=${REGISTRY}/web !" {
		t.Fatalf("vars: got %q", got)
	}
}

// What the plugin does not follow or DevSpace refuses makes the rule
// unknown. Planted breaks: devspaceDoc passing imports; applyDevspace
// applying a profile that patches.
func TestDevspaceRefusals(t *testing.T) {
	for _, c := range []struct{ text, profile, msg string }{
		{strings.Replace(noCI, "v2beta1", "v1beta11", 1), "", `version is "v1beta11"`},
		{noCI + "imports:\n- path: other.yaml\n", "", "imports others"},
		{noCI + "- name: p\n  patches:\n  - op: replace\n    path: images.api.image\n    value: x\n", "p", "patches the configuration"},
		{noCI + "- name: p\n  parents:\n  - profile: prod\n    source: {path: ../other}\n", "p", "from another configuration"},
		{noCI + "- name: p\n  parent: prod\n  parents: [{profile: prod}]\n", "p", "both parent and parents"},
		{noCI + "- name: p\n  parent: p\n", "p", "deeper than 50"},
		{noCI + "- name: p\n  merge:\n    build: {}\n", "p", `"profiles[3].merge.build" is no key of DevSpace's schema`},
		{noCI + "- name: p\n  merge:\n    oldVars: []\n", "p", `sets "oldVars", which DevSpace does not take`},
		{noCI, "staging", `no profile is named "staging"`},
		{noCI + "---\nversion: v2beta1\n", "", "holds 2 documents"},
	} {
		var got string
		if c.profile == "" {
			got = readDevspace(t, c.text, "images[*].image")
		} else {
			got = readDevspace(t, c.text, "images[*].image", c.profile)
		}
		if !strings.Contains(got, c.msg) {
			t.Errorf("%s: got %q, want %q", c.msg, got, c.msg)
		}
	}
}

// list: images lists each image's image, and list: profiles each
// profile's name, as written. Planted break: listPaths reading images'
// keys.
func TestDevspaceLists(t *testing.T) {
	got := strings.Join(shown(ext.Extract(t, `{"list": "images", "profiles": ["only-db"]}`, accepttest.File("devspace.yaml", noCI))), " ")
	if got != "devspace.yaml:25=postgres" {
		t.Fatalf("images: got %q", got)
	}
	got = strings.Join(shown(ext.Extract(t, `{"list": "profiles"}`, accepttest.File("devspace.yaml", noCI))), " ")
	if got != "devspace.yaml:15=prod devspace.yaml:21=only-db devspace.yaml:26=child" {
		t.Fatalf("profiles: got %q", got)
	}
}

// DevSpace refuses an image its profiles leave with no image name, and a
// maybe profile's null over an image the configuration lacks adds none.
// A profile the named ones apply, also as a parent, applies once. Planted
// breaks: imageNames taking a missing image; union setting what a null
// leaves; profileChain keeping applied profiles among the maybe ones.
func TestDevspaceImageNames(t *testing.T) {
	gone := noCI + "- name: p\n  merge:\n    images:\n      api:\n        image: null\n"
	if got := readDevspace(t, gone, "images[*].image", "p"); !strings.Contains(got, `the image "api" names no image`) {
		t.Errorf("an image with its name removed: got %q", got)
	}
	maybeNull := noCI + "- name: p\n  activation:\n  - env: {CI: \"true\"}\n  merge:\n    images:\n      gone: null\n"
	if got := readDevspace(t, maybeNull, "images[*].image"); strings.Contains(got, "error") || strings.Contains(got, "gone") {
		t.Errorf("a maybe profile's null: got %q", got)
	}
	maybeKid := noCI + "- name: base\n  merge:\n    images:\n      api:\n        image: base-api\n- name: kid\n  parent: base\n  activation:\n  - env: {CI: \"true\"}\n"
	if got := readDevspace(t, maybeKid, "images.api.image", "base"); got != "devspace.yaml:"+strconv.Itoa(strings.Count(noCI, "\n")+5)+"=base-api" {
		t.Errorf("a named profile that is the parent of one that may activate: got %q", got)
	}
	parent := noCI + "- name: base\n  activation:\n  - env: {CI: \"true\"}\n  merge:\n    images:\n      api:\n        image: base-api\n- name: kid\n  parent: base\n"
	if got := readDevspace(t, parent, "images.api.image", "kid"); strings.Contains(got, "!") || !strings.Contains(got, "base-api") {
		t.Errorf("a parent the chain applies, which may also activate: got %q", got)
	}
}

// A key DevSpace's schema lacks makes the rule unknown: one a profile
// writes, and one the configuration its profiles leave holds, the file's
// own or one a merge adds, since DevSpace reads that into its types (the
// review's d01, d02, d12, d19). A key a replace takes away does not, and
// one the schema leaves out but DevSpace reads, such as an image's
// injectRestartHelper, is read. Planted breaks: devspaceDoc not checking
// the profiles; devspaceConfig not checking the keys its profiles leave;
// unknownValue passing over a map's values.
func TestDevspaceKeys(t *testing.T) {
	for _, c := range []struct{ text, profile, want string }{
		{strings.Replace(noCI, "name: shop\n", "name: shop\nbogus: 1\n", 1), "", `devspace.yaml:3: "bogus" is no key of DevSpace's schema for v2beta1`},
		{strings.Replace(noCI, "    image: ghcr.io/shop/web\n", "    image: ghcr.io/shop/web\n    contxt: x\n", 1), "", `"images.web.contxt" is no key`},
		{noCI + "- name: p\n  bogus: 1\n", "", `"profiles[3].bogus" is no key`},
		{noCI + "- name: p\n  merge:\n    images:\n      api:\n        bogus: 1\n", "p", `"images.api.bogus" is no key`},
		{noCI + "- name: p\n  merge:\n    images:\n      api:\n        bogus: 1\n", "", "devspace.yaml:5=ghcr.io/shop/api"},
		{strings.Replace(noCI, "    image: ghcr.io/shop/web\n", "    image: ghcr.io/shop/web\n    injectRestartHelper: true\n", 1), "", "devspace.yaml:8=ghcr.io/shop/web"},
		{strings.Replace(noCI, "    image: ghcr.io/shop/web\n", "    image: ghcr.io/shop/web\n    contxt: x\n", 1), "only-db", "devspace.yaml:26=postgres"},
		{strings.Replace(noCI, "name: shop\n", "name: shop\nbogus: 1\n", 1) + "", "", `"bogus" is no key`},
	} {
		var got string
		if c.profile == "" {
			got = readDevspace(t, c.text, "images[*].image")
		} else {
			got = readDevspace(t, c.text, "images[*].image", c.profile)
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.want, got, c.want)
		}
	}
}
