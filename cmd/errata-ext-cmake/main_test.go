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
var plug = &plugintest.Plugin{Name: "cmake", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version project() names in CMakeLists.txt
// is the one the release notes name.
const config = `checks:
  - id: package-version
    reason: CMakeLists.txt and the release notes name one version
    scope: repo
    extract:
      cmake: {cmake: {file: CMakeLists.txt, command: project, arg: VERSION}}
      notes: {yaml: {file: release.yaml, path: version}}
    agree: [cmake, notes]
`

const cmakeLists = "cmake_minimum_required(VERSION 3.20)\nset(HELLO_VERSION 1.2.3)\nproject(hello\n  VERSION ${HELLO_VERSION}\n  LANGUAGES NONE)\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows project()'s version,
// resolved from the literal set() before it: it holds when the version is
// the notes', and fails naming its file and the set()'s line when it is
// not. Planted break: lines numbered from 0, which named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"CMakeLists.txt": cmakeLists, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"CMakeLists.txt": cmakeLists, "release.yaml": "version: 1.2.4\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "CMakeLists.txt:2") || !strings.Contains(out, "1.2.3") {
		t.Fatalf("exit %d, want 1 naming CMakeLists.txt:2 and 1.2.3:\n%s", code, out)
	}
}

// A version CMake computes is not literal, and the rule is unknown; a
// file CMake's parser refuses makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: lex passing a
// second command on a line.
func TestAVersionCMakeComputesMakesTheRuleUnknown(t *testing.T) {
	computed := strings.Replace(cmakeLists, "set(HELLO_VERSION 1.2.3)", "file(READ VERSION HELLO_VERSION)", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"CMakeLists.txt": computed, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	broken := strings.Replace(cmakeLists, "set(HELLO_VERSION 1.2.3)", "set(A 1) set(HELLO_VERSION 1.2.3)", 1)
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"CMakeLists.txt": broken, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "CMakeLists.txt:2: a command that does not start its line") {
		t.Fatalf("exit %d, want 1 with the rule unknown at CMakeLists.txt:2:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The host refuses both, so the plugin sees
// neither.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "CMakeLists.txt")
	plugintest.Write(t, outside, cmakeLists, 0o644)
	text := strings.Replace(config, "file: CMakeLists.txt", "file: ../CMakeLists.txt", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"release.yaml": "version: 1.2.3\n"})
	if err := os.Symlink(outside, filepath.Join(root, "CMakeLists.txt")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
