package devloop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// skaffoldBase is a skaffold.yaml of two artifacts and three profiles:
// one that replaces the artifacts, one that patches the first, and one
// that changes the deploy only.
const skaffoldBase = `apiVersion: skaffold/v4beta13
kind: Config
build:
  artifacts:
  - image: api
    context: services/api
    docker:
      dockerfile: Dockerfile.dev
  - image: web
  local:
    push: false
profiles:
- name: prod
  build:
    artifacts:
    - image: api-prod
      context: services/api
- name: patched
  patches:
  - op: replace
    path: /build/artifacts/0/docker/dockerfile
    value: Dockerfile.prod
  - op: add
    path: /build/artifacts/-
    value: {image: worker}
- name: deploy-only
  deploy:
    kubectl: {}
`

// readSkaffold reads key in skaffoldBase with profiles applied.
func readSkaffold(t *testing.T, key string, profiles ...string) []string {
	t.Helper()
	spec := `{"key": "` + key + `"`
	if profiles != nil {
		spec += `, "profiles": ["` + strings.Join(profiles, `", "`) + `"]`
	}
	return shown(ext.Extract(t, spec+"}", accepttest.File("skaffold.yaml", skaffoldBase)))
}

// With no profile the artifacts are the file's; a profile that sets the
// artifacts replaces them whole; a patch changes the one it names and adds
// one, each value at the line its node is written on. Planted breaks:
// overlaySection merging the artifacts item by item; add inserting at -
// in place of appending.
func TestSkaffoldProfilesReplaceAndPatch(t *testing.T) {
	for _, c := range []struct {
		key      string
		profiles []string
		want     string
	}{
		{"build.artifacts[*].image", nil, "skaffold.yaml:5=api skaffold.yaml:9=web"},
		{"build.artifacts[*].image", []string{"prod"}, "skaffold.yaml:16=api-prod"},
		{"build.artifacts[*].context", []string{"prod"}, "skaffold.yaml:17=services/api"},
		{"build.artifacts[*].image", []string{"patched"}, "skaffold.yaml:5=api skaffold.yaml:9=web skaffold.yaml:25=worker"},
		{"build.artifacts[0].docker.dockerfile", []string{"patched"}, "skaffold.yaml:22=Dockerfile.prod"},
		{"build.artifacts[0].docker.dockerfile", []string{"prod", "patched"}, `error: skaffold.yaml:20: Skaffold refuses the patch replace "/build/artifacts/0/docker/dockerfile": no key "docker"`},
		{"build.artifacts[*].image", []string{"deploy-only"}, "skaffold.yaml:5=api skaffold.yaml:9=web"},
	} {
		got := strings.Join(readSkaffold(t, c.key, c.profiles...), " ")
		if !strings.Contains(got, c.want) || strings.HasPrefix(c.want, "skaffold") && got != c.want {
			t.Errorf("%s with %q: got %q, want %q", c.key, c.profiles, got, c.want)
		}
	}
}

// A field other than the artifacts that a profile sets is laid over the
// file's and marked not literal, since Skaffold lays it by its schema's
// types; a field no profile touches stays literal. Planted break:
// overlayMarked leaving the merge literal.
func TestSkaffoldOtherFieldsAreNotLiteral(t *testing.T) {
	if got := readSkaffold(t, "build.local.push"); strings.Join(got, " ") != "skaffold.yaml:11=false" {
		t.Fatalf("got %q", got)
	}
	text := strings.Replace(skaffoldBase, "- name: deploy-only\n", "- name: local\n  build:\n    local: {push: true}\n- name: deploy-only\n", 1)
	got := shown(ext.Extract(t, `{"key": "build.local.push", "profiles": ["local"]}`, accepttest.File("skaffold.yaml", text)))
	if strings.Join(got, " ") != "skaffold.yaml:28=true !" {
		t.Fatalf("got %q", got)
	}
}

// A profile that may activate itself from the environment leaves what it
// would change not literal, its own values beside the file's; one whose
// condition holds whatever the environment is applied before those named.
// A profile named that may also activate applies once, as named. Planted
// breaks: activation reading an empty condition as maybe; mayApply
// skipping the artifacts; applySkaffold applying a named profile again as
// one that may activate.
func TestSkaffoldActivation(t *testing.T) {
	maybe := strings.Replace(skaffoldBase, "- name: prod\n", "- name: prod\n  activation: [{env: CI=true}]\n", 1)
	got := shown(ext.Extract(t, `{"list": "images"}`, accepttest.File("skaffold.yaml", maybe)))
	if strings.Join(got, " ") != "skaffold.yaml:5=api ! skaffold.yaml:9=web ! skaffold.yaml:17=api-prod !" {
		t.Fatalf("maybe: got %q", got)
	}
	got = readSkaffold2(t, maybe, "prod")
	if strings.Join(got, " ") != "skaffold.yaml:17=api-prod" {
		t.Fatalf("maybe and named: got %q", got)
	}
	always := strings.Replace(skaffoldBase, "- name: prod\n", "- name: prod\n  activation: [{}]\n", 1)
	got = shown(ext.Extract(t, `{"list": "images"}`, accepttest.File("skaffold.yaml", always)))
	if strings.Join(got, " ") != "skaffold.yaml:17=api-prod" {
		t.Fatalf("always: got %q", got)
	}
}

// What the plugin does not follow or Skaffold refuses makes the rule
// unknown: an older apiVersion, a required configuration, a profile no
// configuration defines, a test patch, a key=value path. Planted break:
// checkSkaffold passing requires.
func TestSkaffoldRefusals(t *testing.T) {
	for text, msg := range map[string]string{
		strings.Replace(skaffoldBase, "v4beta13", "v2beta29", 1):                                       "apiVersion is \"skaffold/v2beta29\"",
		strings.Replace(skaffoldBase, "kind: Config\n", "kind: Config\nrequires:\n- path: other\n", 1): "requires others",
		strings.Replace(skaffoldBase, "op: replace", "op: test", 1):                                    "does not apply test",
		strings.Replace(skaffoldBase, "/build/artifacts/0/", "/build/artifacts/image=api/", 1):         "matches list items by a value",
		"- a\n": "no mapping",
	} {
		got := shown(ext.Extract(t, `{"key": "build.artifacts[*].image", "profiles": ["patched"]}`, accepttest.File("skaffold.yaml", text)))
		if len(got) != 1 || !strings.Contains(got[0], msg) {
			t.Errorf("%q: got %q, want %q", text, got, msg)
		}
	}
	got := readSkaffold(t, "build.artifacts[*].image", "staging")
	if len(got) != 1 || !strings.Contains(got[0], `no configuration defines the profile "staging"`) {
		t.Fatalf("got %q", got)
	}
}

// Each document is a configuration, read in the file's order, and the
// profiles list names every profile of each. Planted break:
// skaffoldConfigs reading the first document only.
func TestSkaffoldConfigs(t *testing.T) {
	text := skaffoldBase + "---\napiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: db\nprofiles:\n- name: prod\n"
	got := shown(ext.Extract(t, `{"list": "images", "profiles": ["prod"]}`, accepttest.File("skaffold.yaml", text)))
	if strings.Join(got, " ") != "skaffold.yaml:16=api-prod skaffold.yaml:34=db" {
		t.Fatalf("images: got %q", got)
	}
	got = shown(ext.Extract(t, `{"list": "profiles"}`, accepttest.File("skaffold.yaml", text)))
	if strings.Join(got, " ") != "skaffold.yaml:13=prod skaffold.yaml:18=patched skaffold.yaml:26=deploy-only skaffold.yaml:36=prod" {
		t.Fatalf("profiles: got %q", got)
	}
}

// A value Skaffold reads as a template, and a null it reads as a zero
// value and may fill a default for, are not literal. Planted break:
// computes ignoring {{.
func TestSkaffoldTemplatesAndNulls(t *testing.T) {
	text := strings.Replace(skaffoldBase, "context: services/api\n    docker", "context: \"{{.DIR}}\"\n    docker", 1)
	text = strings.Replace(text, "  - image: web\n", "  - image: web\n    context:\n", 1)
	got := shown(ext.Extract(t, `{"key": "build.artifacts[*].context"}`, accepttest.File("skaffold.yaml", text)))
	if strings.Join(got, " ") != "skaffold.yaml:6={{.DIR}} ! skaffold.yaml:10= !" {
		t.Fatalf("got %q", got)
	}
}

// Skaffold reads the configuration a profile leaves into its types again:
// a field holding what its type cannot hold is refused, and a patch finds
// no field that holds a null, an empty string or an empty list, which
// Skaffold's schema leaves out when it writes the configuration. Planted
// breaks: checkTypes taking any shape; dropZero keeping empty strings.
func TestSkaffoldTypesAndZeroFields(t *testing.T) {
	for text, msg := range map[string]string{
		strings.Replace(skaffoldBase, "value: Dockerfile.prod", "value: {a: b}", 1):                                                                                                             "build.artifacts[0].docker.dockerfile is no string",
		strings.Replace(skaffoldBase, "context: services/api\n    docker", "context: \"\"\n    docker", 1) + "- name: drop\n  patches:\n  - op: remove\n    path: /build/artifacts/0/context\n": "context",
	} {
		profile := "patched"
		if strings.Contains(text, "name: drop") {
			profile = "drop"
		}
		got := readSkaffold2(t, text, profile)
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], msg) {
			t.Errorf("%s: got %q, want an error naming %q", msg, got, msg)
		}
	}
}

// A copy patch sets a clone, so a later patch of the copy leaves the
// original as Skaffold 2.26 does (the review's s25). Planted break:
// transfer setting the copied node itself.
func TestSkaffoldCopyIsAClone(t *testing.T) {
	text := "apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\nprofiles:\n- name: p\n  patches:\n" + copyThenPatch
	if got := strings.Join(readSkaffold2(t, text, "p"), " "); got != "skaffold.yaml:5=api skaffold.yaml:14=copied" {
		t.Fatalf("got %q", got)
	}
}

// A key Skaffold's schema for the file's apiVersion lacks makes the rule
// unknown wherever the file writes it, in a profile no one names too; one
// a patch adds does not, as Skaffold reads what its patches leave without
// holding it to its keys (the review's s01 to s06, s26, s27). Two
// configurations of one name are refused, and an empty requires is read
// (s17, s20). A struct of no fields, such as the sha256 tagger, and one
// the schema writes with no additionalProperties, such as a custom
// action's executionMode, take no key they lack (the verify pass's k10);
// a map, such as a Helm release's setValues, takes any, and so do the
// cluster build and a kaniko artifact, which Skaffold reads leniently, a
// key below them too (the second verify pass's s08). Planted breaks:
// checkSkaffold skipping checkKeys; schema_keys.go without ShaTagger;
// unknownKey passing over the items of a list; configName passing a
// second name; checkSkaffold refusing an empty requires.
func TestSkaffoldKeysAndNames(t *testing.T) {
	head := "apiVersion: skaffold/v4beta13\nkind: Config\n"
	art := "build:\n  artifacts:\n  - image: api\n"
	for _, c := range []struct{ text, profile, want string }{
		{head + "bogus: 1\n" + art, "", `skaffold.yaml:3: "bogus" is no key of Skaffold's schema for skaffold/v4beta13`},
		{head + art + "    contxt: x\n", "", `skaffold.yaml:6: "build.artifacts[0].contxt" is no key`},
		{head + art + "    docker:\n      dockerfile: D\n      bogus: 2\n", "", `"build.artifacts[0].docker.bogus" is no key`},
		{head + art + "profiles:\n- name: p\n  build:\n    artifacts:\n    - image: web\n      bogus: 1\n", "", `"profiles[0].build.artifacts[0].bogus" is no key`},
		{head + art + "profiles:\n- name: p\n  bogus: 1\n", "p", `"profiles[0].bogus" is no key`},
		{head + art + "profiles:\n- name: p\n  patches:\n  - op: add\n    path: /build/artifacts/0/bogus\n    value: 1\n", "p", "skaffold.yaml:5=api"},
		{"apiVersion: skaffold/v4beta1\nkind: Config\ncustomActions: []\n" + art, "", `"customActions" is no key of Skaffold's schema for skaffold/v4beta1`},
		{head + "customActions: []\n" + art, "", "skaffold.yaml:6=api"},
		{head + "metadata: {name: one}\n" + art + "---\n" + head + "metadata: {name: one}\n" + art, "", `two configurations are named "one"`},
		{head + "metadata: {name: one}\n" + art + "---\n" + head + "metadata: {name: two}\n" + art, "", "skaffold.yaml:6=api skaffold.yaml:13=api"},
		{head + "requires: []\n" + art, "", "skaffold.yaml:6=api"},
		{head + art + "  tagPolicy:\n    sha256: {bogus: 1}\n", "", `"build.tagPolicy.sha256.bogus" is no key`},
		{head + art + "  tagPolicy:\n    sha256: {}\n", "", "skaffold.yaml:5=api"},
		{head + art + "  tagPolicy:\n    inputDigest: {bogus: 1}\n", "", `"build.tagPolicy.inputDigest.bogus" is no key`},
		{head + art + "customActions:\n- name: a\n  executionMode:\n    bogus: 1\n", "", `"customActions[0].executionMode.bogus" is no key`},
		{head + art + "customActions:\n- name: a\n  executionMode:\n    local: {}\n", "", "skaffold.yaml:5=api"},
		{head + art + "deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      setValues: {any.key: v}\n", "", "skaffold.yaml:5=api"},
		{head + art + "  cluster: {bogus: 1}\n", "", "skaffold.yaml:5=api"},
		{head + art + "  cluster:\n    resources:\n      requests: {bogus: 1}\n", "", "skaffold.yaml:5=api"},
		{head + art + "    kaniko:\n      bogus: 1\n      cache: {bogus: 1}\n", "", "skaffold.yaml:5=api"},
		{head + art + "  googleCloudBuild: {bogus: 1}\n", "", `"build.googleCloudBuild.bogus" is no key`},
	} {
		spec := `{"key": "build.artifacts[*].image"}`
		if c.profile != "" {
			spec = `{"key": "build.artifacts[*].image", "profiles": ["` + c.profile + `"]}`
		}
		if got := strings.Join(shown(ext.Extract(t, spec, accepttest.File("skaffold.yaml", c.text))), " "); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

// readSkaffold2 reads the artifacts' images in text with profiles
// applied.
func readSkaffold2(t *testing.T, text string, profiles ...string) []string {
	t.Helper()
	spec, _ := json.Marshal(map[string]any{"key": "build.artifacts[*].image", "profiles": profiles})
	return shown(ext.Extract(t, string(spec), accepttest.File("skaffold.yaml", text)))
}

// A value of a shape its Go type cannot hold is refused, as Skaffold's
// yaml.v3 decode refuses it, in a profile and after a patch too: a list or
// a mapping where a scalar goes, a scalar or a list where a struct or a
// map goes, a scalar or a mapping where a list goes, and a scalar yaml.v3
// does not decode into a bool or an int. The top of build.cluster and of
// a kaniko artifact takes any node, and an IntOrString any. The rows up
// to u12 are i95-verify3's. Planted breaks: checkSkaffold skipping
// checkShapes; patch skipping checkShapes; holds taking a string for an
// int; yamlBools without yes; intCast taking a float past 2^63; badShape passing over
// the items of a list; badValues passing over a map's values.
func TestSkaffoldShapesOfValues(t *testing.T) {
	head := "apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n"
	for _, c := range []struct{ text, profile, want string }{
		// i95-verify3's Skaffold cases, s01 to s24 and u01 to u12, with Skaffold 2.26.0's verdicts.
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    namespace: [a, b]\n", "", "error: "},                                                                                 // s01
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      dockerfile: [x]\n  cluster: {}\n", "", "error: "},                                                                 // s02
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      cache: 5\n  cluster: {}\n", "", "error: "},                                                                        // s03
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    resources: 3\n", "", "error: "},                                                                                      // s04
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    tolerations: {a: 1}\n", "", "error: "},                                                                               // s05
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      buildArgs: [a]\n  cluster: {}\n", "", "error: "},                                                                  // s06
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      dockerfile: 5\n  cluster: {}\n", "", "=api"},                                                                      // s07
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    namespace: a\n    namespace: b\n", "", "error: "},                                                                    // s08
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    Namespace: a\n    pullSecretPath: [1]\n", "", "error: "},                                                             // s09
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    timeout: {a: b}\n", "", "error: "},                                                                                   // s10
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      volumeMounts: 5\n  cluster: {}\n", "", "error: "},                                                                 // s11
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    volumes: 5\n", "", "error: "},                                                                                        // s12
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    randomPullSecret: notabool\n", "", "error: "},                                                                        // s13
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\nprofiles:\n- name: p\n  build:\n    cluster:\n      namespace: [1]\n", "p", "error: "},                                               // s14
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster: {}\nprofiles:\n- name: p\n  patches:\n  - op: add\n    path: /build/cluster/namespace\n    value: [1]\n", "p", "error: "}, // s15
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      cache:\n        ttl: [1]\n  cluster: {}\n", "", "error: "},                                                        // s16
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      env: 5\n  cluster: {}\n", "", "error: "},                                                                          // s17
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko: 5\n  cluster: {}\n", "", "=api"},                                                                                         // s18
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster: 5\n", "", "=api"},                                                                                                         // s19
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      dockerfile: ~\n  cluster:\n    namespace: ~\n", "", "=api"},                                                       // s20
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    concurrency: \"3\"\n", "", "error: "},                                                                                // s21
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    concurrency: 3.5\n", "", "=api"},                                                                                     // s22
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  cluster:\n    randomDockerConfigSecret: yes\n", "", "=api"},                                                                        // s23
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    kaniko:\n      cache: {}\n      cache: {}\n  cluster: {}\n", "", "error: "},                                                      // s24
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  local:\n    concurrency: [1]\n", "", "error: "},                                                                                    // u01
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  local:\n    push: notabool\n", "", "error: "},                                                                                      // u02
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  tagPolicy: 5\n", "", "error: "},                                                                                                    // u03
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\ndeploy:\n  kubectl: 5\n", "", "error: "},                                                                                             // u04
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\nmanifests:\n  rawYaml: 5\n", "", "error: "},                                                                                          // u05
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\nportForward: 5\n", "", "error: "},                                                                                                    // u06
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    docker:\n      buildArgs: [a]\n", "", "error: "},                                                                                 // u07
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    sync: 5\n", "", "error: "},                                                                                                       // u08
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  local:\n    useBuildkit: [true]\n", "", "error: "},                                                                                 // u09
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\ntest: {a: 1}\n", "", "error: "},                                                                                                      // u10
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  tagPolicy:\n    gitCommit:\n      variant: [a]\n", "", "error: "},                                                                  // u11
		{"apiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n    docker:\n      target: {a: b}\n", "", "error: "},                                                                                 // u12
		{head + "  local:\n    push: 'true'\n", "", `"build.local.push" holds the string "true" where Skaffold's type for skaffold/v4beta13 takes a bool`},
		{head + "  local:\n    push: OFF\n    concurrency: -.inf\n    useBuildkit: 'yes'\n  googleCloudBuild: {diskSizeGb: -1e300, concurrency: 9.223372036854775808e18}\n", "", "skaffold.yaml:5=api"},
		{head + "  local:\n    concurrency: 0x10\n  googleCloudBuild: {diskSizeGb: 9223372036854775807}\n", "", "skaffold.yaml:5=api"},
		{head + "  local:\n    concurrency: .inf\n", "", `holds the number ".inf" where Skaffold's type for skaffold/v4beta13 takes an int`},
		{head + "  local:\n    concurrency: 9.3e18\n", "", "takes an int"},
		{head + "  local:\n    concurrency: 9223372036854775808\n", "", "takes an int"},
		{head + "  local:\n    concurrency: .nan\n", "", "takes an int"},
		{head + "  local:\n    concurrency: true\n", "", `holds the bool "true"`},
		{head + "    context: !!binary '!!'\n", "", "is not a valid !!binary"},
		{head + "  local:\n    push: !!binary eWVz\n", "", "holds !!binary data where Skaffold's type for skaffold/v4beta13 takes a bool"},
		{head + "manifests:\n  transform: [{name: a, configMap: [b]}]\n  validate: [{name: a, bogus: 1}]\n", "", `"manifests.validate[0].bogus" is no key`},
		{head + "  cluster:\n    tolerations: [a]\n", "", `"build.cluster.tolerations[0]" holds the string "a" where`},
		{head + "    context: !!binary aGk=\n", "", "skaffold.yaml:5=api"},
		{head + "    context: 2001-12-14\n    platforms: [linux/amd64, 5]\n", "", "skaffold.yaml:5=api"},
		{head + "    platforms: [[a]]\n", "", `"build.artifacts[0].platforms[0]" holds a list`},
		{head + "    docker:\n      buildArgs: {A: [b]}\n", "", `"build.artifacts[0].docker.buildArgs.A" holds a list`},
		{head + "portForward:\n- resourceType: deployment\n  resourceName: api\n  port: {a: b}\n", "", "skaffold.yaml:5=api"},
		{head + "deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      setValues: {a: {b: [c]}}\n      overrides: {a: {b: c}}\n", "", "skaffold.yaml:5=api"},
		{head + "deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      setValues: [a]\n", "", `"deploy.helm.releases[0].setValues" holds a list`},
		{head + "profiles:\n- name: p\n  patches:\n  - op: add\n    path: /build/local\n    value: {push: [1]}\n", "p", `"build.local.push" holds a list`},
		{head + "profiles:\n- name: p\n  patches:\n  - op: replace\n    path: /apiVersion\n    value: x\n  - op: add\n    path: /build/local\n    value: {push: [1]}\n", "p", "skaffold.yaml:5=api"},
		{"apiVersion: skaffold/v4beta1\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n  local: {push: [1]}\n", "", "for skaffold/v4beta1 takes a bool"},
	} {
		if got := strings.Join(readSkaffold2(t, c.text, profilesFor(c.profile)...), " "); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

// profilesFor is the profiles of a row: none for "", or the one named.
func profilesFor(name string) []string {
	if name == "" {
		return []string{}
	}
	return []string{name}
}
