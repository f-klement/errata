package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags.
var bin []byte

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-python-tool-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-python-tool")
	ldflags := "-X github.com/f-klement/errata/internal/ext/python-tool.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-python-tool: %v\n%s", err, out)
		os.Exit(1)
	}
	bin, err = os.ReadFile(path)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "python-tool", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "python-tool "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the file each tool
// reads: the two widths of pyproject.toml agree, and a ruff.toml, which
// ruff reads before pyproject.toml, fails the rule naming its line.
// Planted breaks: Version left at its default, which the lock's 0.1.0
// refused; ruff's sources with pyproject.toml first, which held the rule.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"pyproject.toml": pyproject}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "# a\r\nline-length = 88\n"}))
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
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "ruff.toml": "cache-dir = \"$HOME/c\"\n", "mypy.ini": "[mypy]\ncache_dir = $HOME/c\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
}

// A file the tool reads that does not parse makes the rule unknown, with
// the plugin's message naming the file and the line. Planted break: read
// passing over a parse error, which took pyproject.toml instead.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "line-length = 100\nline-length = 100\n"}))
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
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "pyproject.toml": pyproject}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"pyproject.toml": pyproject, "ruff.toml": "extend = \"../ruff.toml\"\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "ruff.toml:1: extend is") || !strings.Contains(out, "a path outside the repository") {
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
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["services/api/mypy.ini"] = "[mypy]\nstrict = False\n"
	if code, out := check(t, repo(t, files)); code != cli.ExitErrata || !strings.Contains(out, "services/api/mypy.ini:2") {
		t.Fatalf("exit %d, want 1 naming services/api/mypy.ini:2:\n%s", code, out)
	}
}
