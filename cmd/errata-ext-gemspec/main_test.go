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
var plug = &plugintest.Plugin{Name: "gemspec", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the gem's version is the one the release notes
// name.
const config = `checks:
  - id: gem-version
    reason: the gemspec and the release notes name one version
    scope: repo
    extract:
      gem: {gemspec: {file: widget.gemspec, attribute: version}}
      release: {yaml: {file: release.yaml, path: version}}
    agree: [gem, release]
`

const widget = "# frozen_string_literal: true\n\nGem::Specification.new do |spec|\n  spec.name = \"widget\"\n  spec.version = \"1.2.0\"\nend\n"

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the gemspec: it holds when the
// version is the release notes', and fails naming the gemspec's file and
// line when it is not. Planted breaks: Version left at its default, which
// the lock's 0.1.0 refused; read counting lines from 0, which named the
// wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"widget.gemspec": widget, "release.yaml": "version: 1.2.0\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"widget.gemspec": widget, "release.yaml": "version: 1.3.0\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "widget.gemspec:5") || !strings.Contains(out, "1.2.0") {
		t.Fatalf("exit %d, want 1 naming widget.gemspec:5 and 1.2.0:\n%s", code, out)
	}
}

// A version the gemspec computes is marked not literal, and the rule
// names the constant rather than agree with it. Planted break: attribute
// reading Widget::VERSION as a literal.
func TestAComputedVersionIsNotLiteral(t *testing.T) {
	text := strings.Replace(widget, `"1.2.0"`, "Widget::VERSION", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"widget.gemspec": text, "release.yaml": "version: Widget::VERSION\n"}))
	if code == cli.ExitOK || !strings.Contains(out, "Widget::VERSION") || !strings.Contains(out, "literal") {
		t.Fatalf("exit %d, want the rule to name Widget::VERSION as not literal:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: lex passing a
// string that is never closed.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"widget.gemspec": widget + "x = \"\n", "release.yaml": "version: 1.2.0\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "widget.gemspec:7: the string that starts here is never closed") {
		t.Fatalf("exit %d, want 1 with the rule unknown at widget.gemspec:7:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "widget.gemspec")
	plugintest.Write(t, outside, widget, 0o644)
	text := strings.Replace(config, "file: widget.gemspec", "file: ../widget.gemspec", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.0\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"release.yaml": "version: 1.2.0\n"})
	if err := os.Symlink(outside, filepath.Join(root, "widget.gemspec")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
