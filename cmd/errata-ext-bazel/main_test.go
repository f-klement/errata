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
var plug = &plugintest.Plugin{Name: "bazel", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the module's own version is the version its
// release package is built as, two entries of the plugin's kind.
const config = `checks:
  - id: version
    reason: the release package carries the module's version
    scope: repo
    extract:
      module: {bazel: {file: MODULE.bazel, call: module, arg: version}}
      release: {bazel: {file: release/BUILD.bazel, call: pkg_tar, arg: package_version, where: {name: release}}}
    agree: [module, release]
`

const moduleFile = `module(
    name = "app",
    version = "1.4.0",
)

bazel_dep(name = "rules_pkg", version = "1.0.1")
`

// buildFile is the release package's BUILD.bazel, packaging version v.
func buildFile(v string) string {
	return `load("@rules_pkg//pkg:tar.bzl", "pkg_tar")

pkg_tar(name = "docs", package_version = "0.1")

pkg_tar(
    name = "release",
    package_version = ` + v + `,
)
`
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values: the
// module's version and the package's agree when they are one version, and
// the rule fails naming the BUILD file's line when they are not, the
// call where selects and not the other. Planted breaks: Version left at
// its default, which the lock's 0.1.0 refused; line counting
// buildtools' lines, which named line 8 for 9.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": buildFile(`"1.4.0"`)}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": "# a\rb\n" + buildFile(`"1.3.0"`)}))
	if code != cli.ExitErrata || !strings.Contains(out, "release/BUILD.bazel:9") || !strings.Contains(out, "1.3.0") {
		t.Fatalf("exit %d, want 1 naming release/BUILD.bazel:9 and 1.3.0:\n%s", code, out)
	}
}

// A value the file computes is not compared as text: the rule is unknown,
// naming the not literal value, and skip_not_literal leaves it out.
// Planted break: built describing NotLiteral false, which made errata
// refuse the plugin's not literal value as a reply the protocol forbids.
func TestAValueTheFileComputesIsNotComparedAsText(t *testing.T) {
	files := map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": buildFile("VERSION")}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "release" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, "    agree:", "    skip_not_literal: [release]\n    allow_empty: [release]\n    agree:", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file Bazel refuses makes the rule unknown, with the plugin's message
// naming the file, the line and what Bazel refuses, though buildtools
// parses it. Planted break: read skipping the check.
func TestAFileBazelRefusesMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"MODULE.bazel": moduleFile + "load(\":x.bzl\", \"y\")\n", "release/BUILD.bazel": buildFile(`"1.4.0"`)}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "MODULE.bazel:7: Bazel refuses the file: load statements may not be used in MODULE.bazel files") {
		t.Fatalf("exit %d, want 1 with the rule unknown at MODULE.bazel:7:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "BUILD.bazel")
	plugintest.Write(t, outside, buildFile(`"1.4.0"`), 0o644)
	text := strings.Replace(config, "file: release/BUILD.bazel", "file: ../BUILD.bazel", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "MODULE.bazel": moduleFile}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"MODULE.bazel": moduleFile})
	plugintest.Write(t, filepath.Join(root, "release", ".keep"), "", 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "release", "BUILD.bazel")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
