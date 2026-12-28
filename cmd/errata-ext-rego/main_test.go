package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "rego", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds the ready-made rule: every image the manifests run comes
// from a registry the admission policy allows, its set named in Rego.
const config = `checks:
  - id: images-from-allowed-registries
    reason: the admission policy refuses an image from any other registry
    scope: repo
    extract:
      images: {image: {files: ["deploy/*.yaml"]}}
      allowed: {rego: {file: policy/images.rego, rule: allowed_registries}}
    assert: images.all(i, image_ref(i).registry in allowed)
`

const imagesRego = `package policy.images

import rego.v1

allowed_registries := {
	"ghcr.io",
	"registry.example.com",
}

deny contains msg if {
	some c in input.request.object.spec.containers
	not startswith(c.image, allowed_registries[_])
	msg := sprintf("%s is from a registry the policy does not allow", [c.image])
}
`

// deployment is a manifest whose one container runs image.
func deployment(image string) string {
	return "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec:\n  template:\n    spec:\n      containers:\n        - name: web\n          image: " + image + "\n"
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the ready-made rule holds when every image comes
// from a registry of the set, and fails naming the image that does not.
// Planted breaks: Version left at its default, which the lock's 0.1.0
// refused; textOf writing a string as Rego quotes it, which made
// "ghcr.io" no registry of the set.
func TestTheReadyMadeRuleHoldsTheImagesToTheSet(t *testing.T) {
	files := map[string]string{"policy/images.rego": imagesRego, "deploy/web.yaml": deployment("ghcr.io/acme/web:1.2")}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["deploy/web.yaml"] = deployment("nginx:1.27")
	code, out := plug.Check(t, plug.Repo(t, files))
	for _, want := range []string{"FALSE images-from-allowed-registries", `images[0] = "nginx:1.27" at deploy/web.yaml:9`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Fatalf("exit %d, want 1 naming %s:\n%s", code, want, out)
		}
	}
}

// A set the policy computes is not compared as text: the rule is unknown,
// naming the not literal value. Planted break: describe saying NotLiteral
// false, which made errata refuse the plugin's not literal value as a
// reply the protocol forbids.
func TestASetThePolicyComputesIsUnknown(t *testing.T) {
	files := map[string]string{
		"policy/images.rego": strings.Replace(imagesRego, "allowed_registries := {", "allowed_registries := data.registries | {", 1),
		"deploy/web.yaml":    deployment("ghcr.io/acme/web:1.2"),
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN images-from-allowed-registries") || !strings.Contains(out, `extractor "allowed" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
}

// A policy that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: parse dropping the
// parser's errors, which held the rule.
func TestAPolicyThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"policy/images.rego": imagesRego + "\nbroken := [\n", "deploy/web.yaml": deployment("ghcr.io/acme/web:1.2")}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN images-from-allowed-registries") || !strings.Contains(out, "policy/images.rego:17: unexpected eof token") {
		t.Fatalf("exit %d, want 1 with the rule unknown at policy/images.rego:17:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The guard is the host's, witnessed by its own
// tests; this test holds the plugin's entry to it.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "images.rego")
	plugintest.Write(t, outside, imagesRego, 0o644)
	text := strings.Replace(config, "file: policy/images.rego", "file: ../images.rego", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "deploy/web.yaml": deployment("ghcr.io/a:1")}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"deploy/web.yaml": deployment("ghcr.io/a:1")})
	if err := os.MkdirAll(filepath.Join(root, "policy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "policy", "images.rego")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// templateConfig holds two rules over a Gatekeeper ConstraintTemplate:
// its kind is the one the Constraints use, and its policy denies by
// default.
const templateConfig = `checks:
  - id: template-kind
    reason: the Constraints name the kind the template defines
    scope: repo
    extract:
      kind: {rego: {files: ["gatekeeper/*.yaml"], template: k8srequiredlabels, key: kind}}
    assert: kind == ['K8sRequiredLabels']
  - id: denies-by-default
    reason: a request the policy does not match is refused
    scope: repo
    extract:
      allow: {rego: {files: ["gatekeeper/*.yaml"], template: k8srequiredlabels, rule: allow, default: true}}
    assert: allow == ['false']
`

const requiredLabels = `apiVersion: templates.gatekeeper.sh/v1
kind: ConstraintTemplate
metadata:
  name: k8srequiredlabels
spec:
  crd:
    spec:
      names:
        kind: K8sRequiredLabels
  targets:
    - target: admission.k8s.gatekeeper.sh
      rego: |
        package k8srequiredlabels

        default allow = false

        allow {
          input.review.object.metadata.labels.owner
        }

        violation[{"msg": "an owner label is required"}] {
          not allow
        }
`

// A rule over a ConstraintTemplate reads the kind it defines and a default
// of its Rego, which Gatekeeper parses as v0, at the lines of the YAML
// file. Planted break: yamlFile parsing as v1, which refused the
// template's allow { ... }.
func TestARuleReadsAConstraintTemplate(t *testing.T) {
	files := map[string]string{"errata.yaml": templateConfig, "gatekeeper/requiredlabels.yaml": requiredLabels}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["gatekeeper/requiredlabels.yaml"] = strings.Replace(requiredLabels, "default allow = false", "default allow = true", 1)
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE denies-by-default") || !strings.Contains(out, `"true" at gatekeeper/requiredlabels.yaml:15`) {
		t.Fatalf("exit %d, want 1 naming the default at gatekeeper/requiredlabels.yaml:15:\n%s", code, out)
	}
}
