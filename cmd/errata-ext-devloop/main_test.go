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
var plug = &plugintest.Plugin{Name: "devloop", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the api image is one name in the three dev
// loops, Skaffold's with the profile prod applied, DevSpace's with the
// profile prod applied, and Tilt's docker_build.
const config = `checks:
  - id: api-image
    reason: the dev loops build the image the cluster runs
    scope: repo
    extract:
      skaffold: {devloop: {file: skaffold.yaml, key: "build.artifacts[*].image", profiles: [prod]}}
      devspace: {devloop: {file: devspace.yaml, key: images.api.image, profiles: [prod]}}
      tilt: {devloop: {file: Tiltfile, call: docker_build, arg: ref, where: {context: api}}}
    agree: [skaffold, devspace, tilt]
`

// skaffoldFile builds the image api in the base configuration and image
// in the profile prod, which replaces the artifacts.
func skaffoldFile(image string) string {
	return `apiVersion: skaffold/v4beta14
kind: Config
build:
  artifacts:
  - image: api
profiles:
- name: prod
  build:
    artifacts:
    - image: ` + image + `
      context: api
`
}

const devspaceFile = `version: v2beta1
name: shop
images:
  api:
    image: api
profiles:
- name: prod
  merge:
    images:
      api:
        image: ghcr.io/shop/api
`

const tiltfile = `docker_build('ghcr.io/shop/web', 'web')
docker_build('ghcr.io/shop/api', 'api', dockerfile='api/Dockerfile')
`

// files are the three files with the Skaffold profile's image set to
// image.
func files(image string) map[string]string {
	return map[string]string{"skaffold.yaml": skaffoldFile(image), "devspace.yaml": devspaceFile, "Tiltfile": tiltfile}
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values the
// profiles leave: the three agree when the profile names the image the
// others do, and the rule fails naming the profile's line when it does
// not. Planted break: applySkaffold leaving the named profiles out, which
// read the base image api.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, files("ghcr.io/shop/api")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, files("ghcr.io/shop/api-old")))
	if code != cli.ExitErrata || !strings.Contains(out, "skaffold.yaml:10") || !strings.Contains(out, "api-old") {
		t.Fatalf("exit %d, want 1 naming skaffold.yaml:10 and api-old:\n%s", code, out)
	}
}

// A value the file computes is not compared as text: Skaffold's template
// makes the rule unknown, naming the not literal value, and
// skip_not_literal leaves it out. Planted break: described NotLiteral
// false, which made errata refuse the plugin's not literal value as a
// reply the protocol forbids.
func TestAValueTheFileComputesIsNotComparedAsText(t *testing.T) {
	fs := files(`"{{.REGISTRY}}/api"`)
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "skaffold" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	fs["errata.yaml"] = strings.Replace(config, "    agree:", "    skip_not_literal: [skaffold]\n    allow_empty: [skaffold]\n    agree:", 1)
	code, out = plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file the tool refuses makes the rule unknown, with the plugin's
// message naming the file and the line: a Tiltfile Starlark does not
// parse, and a skaffold.yaml naming a profile it does not define.
// Planted break: readTilt passing a parse error as no values.
func TestAFileTheToolRefusesMakesTheRuleUnknown(t *testing.T) {
	fs := files("ghcr.io/shop/api")
	fs["Tiltfile"] = tiltfile + "docker_build('x' 'y'\n"
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "Tiltfile:3") {
		t.Fatalf("exit %d, want 1 with the rule unknown at Tiltfile:3:\n%s", code, out)
	}
	fs = files("ghcr.io/shop/api")
	fs["errata.yaml"] = strings.Replace(config, "profiles: [prod]}}\n      devspace", "profiles: [stage]}}\n      devspace", 1)
	code, out = plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "stage") {
		t.Fatalf("exit %d, want 1 with the rule unknown naming the profile stage:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: core.CheckSource passing a path
// with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "Tiltfile")
	plugintest.Write(t, outside, tiltfile, 0o644)
	text := strings.Replace(config, "file: Tiltfile", "file: ../Tiltfile", 1)
	fs := files("ghcr.io/shop/api")
	fs["errata.yaml"] = text
	code, out := plug.Check(t, plug.Repo(t, fs))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	fs = files("ghcr.io/shop/api")
	delete(fs, "Tiltfile")
	root := plug.Repo(t, fs)
	if err := os.Symlink(outside, filepath.Join(root, "Tiltfile")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
