package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "tool-config", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: rustfmt and Clippy's line width settings agree,
// each read from the file its tool would read from the root up.
const config = `checks:
  - id: width
    reason: rustfmt wraps at the width Clippy's too_many_lines counts by
    scope: repo
    extract:
      rustfmt: {tool-config: {tool: rustfmt, key: max_width, dir: crates/a}}
      ruby: {tool-config: {tool: rubocop, key: Layout/LineLength.Max, files: [base.yml]}}
    agree: [rustfmt, ruby]
`

// errata runs the built plugin from the lock's pin, and errata's search
// sends the files each tool reads: rustfmt's nearest rustfmt.toml from
// crates/a up, and RuboCop's .rubocop.yml with the base.yml it inherits,
// which the entry lists. A .rustfmt.toml beside rustfmt.toml, which
// rustfmt reads first, fails the rule naming its line. Planted break:
// rustfmt's names in the other order, which held the rule.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"rustfmt.toml":    "max_width = 100\n",
		"crates/a/lib.rs": "\n",
		".rubocop.yml":    "inherit_from: base.yml\n",
		"base.yml":        "Layout/LineLength:\n  Max: 100\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files[".rustfmt.toml"] = "# a\nmax_width = 80\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, ".rustfmt.toml:2") || !strings.Contains(out, "80") {
		t.Fatalf("exit %d, want 1 naming .rustfmt.toml:2 and 80:\n%s", code, out)
	}
}

// A file the inheritance names that the entry does not list makes the
// rule unknown, naming the file to list, and one outside the repository
// is refused. Planted break: inherited passing over a file not sent.
func TestAnInheritedFileMustBeListedAndInside(t *testing.T) {
	text := strings.Replace(config, ", files: [base.yml]", "", 1)
	files := map[string]string{"errata.yaml": text, "rustfmt.toml": "max_width = 100\n", "crates/a/lib.rs": "\n", ".rubocop.yml": "inherit_from: base.yml\n", "base.yml": "Layout/LineLength:\n  Max: 100\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "list it in the entry's files") {
		t.Fatalf("exit %d, want 1 with the rule unknown, naming the file to list:\n%s", code, out)
	}
	files["errata.yaml"] = config
	files[".rubocop.yml"] = "inherit_from: ../base.yml\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "outside the repository") {
		t.Fatalf("exit %d, want 1 naming the path outside the repository:\n%s", code, out)
	}
}
