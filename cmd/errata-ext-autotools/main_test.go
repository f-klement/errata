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
var plug = &plugintest.Plugin{Name: "autotools", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version AC_INIT names in configure.ac is the
// one the release notes name.
const config = `checks:
  - id: package-version
    reason: configure.ac and the release notes name one version
    scope: repo
    extract:
      configure: {autotools: {file: configure.ac, macro: AC_INIT, argument: version}}
      notes: {yaml: {file: release.yaml, path: version}}
    agree: [configure, notes]
`

const configureAC = "dnl Process this file with autoconf\nAC_PREREQ([2.69])\nAC_INIT([hello], [1.2.3], [bugs@example.org])\nAM_INIT_AUTOMAKE([foreign])\nAC_OUTPUT\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows AC_INIT's version: it
// holds when configure.ac's version is the notes', and fails naming its
// file and line when it is not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; read numbering lines from 0,
// which named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"configure.ac": configureAC, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"configure.ac": configureAC, "release.yaml": "version: 1.2.4\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "configure.ac:3") || !strings.Contains(out, "1.2.3") {
		t.Fatalf("exit %d, want 1 naming configure.ac:3 and 1.2.3:\n%s", code, out)
	}
}

// A version m4 computes is not literal, and the rule is unknown; a file
// autoconf reads otherwise than errata would makes the rule unknown, with
// the plugin's message naming the file and the line. Planted breaks:
// literal passing every argument, which held the rule on the esyscmd's
// text; checkBytes passing a CR, which held it.
func TestAVersionM4ComputesMakesTheRuleUnknown(t *testing.T) {
	computed := strings.Replace(configureAC, "[1.2.3]", "m4_esyscmd([build-aux/git-version-gen .tarball-version])", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"configure.ac": computed, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"configure.ac": strings.ReplaceAll(configureAC, "\n", "\r\n"), "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "configure.ac:1: a CR") {
		t.Fatalf("exit %d, want 1 with the rule unknown at configure.ac:1:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "configure.ac")
	plugintest.Write(t, outside, configureAC, 0o644)
	text := strings.Replace(config, "file: configure.ac", "file: ../configure.ac", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"release.yaml": "version: 1.2.3\n"})
	if err := os.Symlink(outside, filepath.Join(root, "configure.ac")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
