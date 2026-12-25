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
var plug = &plugintest.Plugin{Name: "psd1", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the version a module manifest states is the one
// its publishing workflow installs.
const config = `checks:
  - id: module-version
    reason: the manifest and the publishing workflow name one version
    scope: repo
    extract:
      manifest: {psd1: {file: src/Tools/Tools.psd1, path: ModuleVersion}}
      release: {regex: {file: publish.yml, pattern: 'RequiredVersion ([0-9.]+)'}}
    agree: [manifest, release]
`

const manifest = "@{\n  RootModule = 'Tools.psm1'\n  ModuleVersion = '1.2.3'\n}\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the manifest: it holds
// when the version is the workflow's, and fails naming the file and the
// line when it is not.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"src/Tools/Tools.psd1": manifest, "publish.yml": "run: Install-Module Tools -RequiredVersion 1.2.3\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"src/Tools/Tools.psd1": manifest, "publish.yml": "run: Install-Module Tools -RequiredVersion 1.2.4\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "Tools.psd1:3") || !strings.Contains(out, "1.2.3") {
		t.Fatalf("exit %d, want 1 naming Tools.psd1:3 and 1.2.3:\n%s", code, out)
	}
}

// A version PowerShell looks up is not literal, and the rule is unknown;
// a file PowerShell refuses makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: the reader taking
// a key written twice.
func TestAVersionPowerShellLooksUpMakesTheRuleUnknown(t *testing.T) {
	looked := strings.Replace(manifest, "'1.2.3'", "$Version", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"src/Tools/Tools.psd1": looked, "publish.yml": "run: Install-Module Tools -RequiredVersion 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	twice := strings.Replace(manifest, "}\n", "  moduleversion = '1.2.3'\n}\n", 1)
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"src/Tools/Tools.psd1": twice, "publish.yml": "run: Install-Module Tools -RequiredVersion 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "Tools.psd1:4: the key") {
		t.Fatalf("exit %d, want 1 with the rule unknown at Tools.psd1:4:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The host refuses both, so the plugin sees
// neither.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "Tools.psd1")
	plugintest.Write(t, outside, manifest, 0o644)
	text := strings.Replace(config, "file: src/Tools/Tools.psd1", "file: ../Tools.psd1", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "publish.yml": "run: x\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"publish.yml": "run: x\n"})
	if err := os.MkdirAll(filepath.Join(root, "src", "Tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "src", "Tools", "Tools.psd1")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
