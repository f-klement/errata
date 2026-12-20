package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "python-tool", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: ruff and black wrap lines at one width, each
// read from the file the tool would read among the root's files.
const config = `checks:
  - id: line-length
    reason: ruff and black wrap lines at one width
    scope: repo
    extract:
      ruff: {python-tool: {files: ["*"], tool: ruff, key: line-length}}
      black: {python-tool: {files: ["*"], tool: black, key: line-length}}
    agree: [ruff, black]
`

const pyproject = "[tool.black]\nline-length = 100\n\n[tool.ruff]\nline-length = 100\n"

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the file each tool
// reads: the two widths of pyproject.toml agree, and a ruff.toml, which
// ruff reads before pyproject.toml, fails the rule naming its line.
// Planted breaks: Version left at its default, which the lock's 0.1.0
// refused; ruff's sources with pyproject.toml first, which held the rule.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"pyproject.toml": pyproject}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "# a\r\nline-length = 88\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "ruff.toml:2") || !strings.Contains(out, "88") {
		t.Fatalf("exit %d, want 1 naming ruff.toml:2 and 88:\n%s", code, out)
	}
}

// A value the tool would expand is not compared as text: the rule is
// unknown, naming the not literal value. Planted break: values marking
// no value not literal, which let the two equal texts pass.
func TestAValueTheToolExpandsIsNotComparedAsText(t *testing.T) {
	text := strings.ReplaceAll(strings.ReplaceAll(config, "black", "mypy"), "line-length]", "cache_dir]")
	text = strings.Replace(text, "tool: ruff, key: line-length", "tool: ruff, key: cache-dir", 1)
	text = strings.Replace(text, "tool: mypy, key: line-length", "tool: mypy, key: cache_dir", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "ruff.toml": "cache-dir = \"$HOME/c\"\n", "mypy.ini": "[mypy]\ncache_dir = $HOME/c\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
}

// A file the tool reads that does not parse makes the rule unknown, with
// the plugin's message naming the file and the line. Planted break: read
// passing over a parse error, which took pyproject.toml instead.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "line-length = 100\nline-length = 100\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "ruff.toml:2: ") {
		t.Fatalf("exit %d, want 1 with the rule unknown at ruff.toml:2:\n%s", code, out)
	}
}

// A path outside the repository is refused: a files entry with .. does
// not load, and a ruff extend that climbs out makes the rule unknown.
// Planted break: base passing a path that climbs out of the root, which
// asked for a file the entry does not hold.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	text := strings.Replace(config, `files: ["*"], tool: ruff`, `files: ["../pyproject.toml"], tool: ruff`, 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "pyproject.toml": pyproject}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "extend = \"../ruff.toml\"\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `ruff.toml:1: extend: the path \"../ruff.toml\" names a file outside the repository`) {
		t.Fatalf("an extend out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// filesConfig reads mypy's strict for a service below the root: its own
// directory, then the root.
const filesConfig = `checks:
  - id: strict
    reason: the api service type checks strictly
    scope: repo
    extract:
      strict: {python-tool: {files: ["services/api/*", "*"], tool: mypy, key: strict, dir: services/api}}
    assert: strict == ["True"]
`

// An entry over a service's directory and the root reads the file mypy
// would read from the service's directory: the root's setup.cfg until the
// service has a mypy.ini of its own. Planted break: walk off for mypy.
func TestADirIsSearchedUpToTheRoot(t *testing.T) {
	files := map[string]string{"errata.yaml": filesConfig, "setup.cfg": "[mypy]\nstrict = True\n", "services/api/main.py": "\n"}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["services/api/mypy.ini"] = "[mypy]\nstrict = False\n"
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitErrata || !strings.Contains(out, "services/api/mypy.ini:2") {
		t.Fatalf("exit %d, want 1 naming services/api/mypy.ini:2:\n%s", code, out)
	}
}
