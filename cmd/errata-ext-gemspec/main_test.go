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
	dir, err := os.MkdirTemp("", "errata-ext-gemspec-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-gemspec")
	ldflags := "-X github.com/f-klement/errata/internal/ext/gemspec.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-gemspec: %v\n%s", err, out)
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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "gemspec", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "gemspec "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the gemspec: it holds when the
// version is the release notes', and fails naming the gemspec's file and
// line when it is not. Planted breaks: Version left at its default, which
// the lock's 0.1.0 refused; read counting lines from 0, which named the
// wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"widget.gemspec": widget, "release.yaml": "version: 1.2.0\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"widget.gemspec": widget, "release.yaml": "version: 1.3.0\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "widget.gemspec:5") || !strings.Contains(out, "1.2.0") {
		t.Fatalf("exit %d, want 1 naming widget.gemspec:5 and 1.2.0:\n%s", code, out)
	}
}

// A version the gemspec computes is marked not literal, and the rule
// names the constant rather than agree with it. Planted break: attribute
// reading Widget::VERSION as a literal.
func TestAComputedVersionIsNotLiteral(t *testing.T) {
	text := strings.Replace(widget, `"1.2.0"`, "Widget::VERSION", 1)
	code, out := check(t, repo(t, map[string]string{"widget.gemspec": text, "release.yaml": "version: Widget::VERSION\n"}))
	if code == cli.ExitOK || !strings.Contains(out, "Widget::VERSION") || !strings.Contains(out, "literal") {
		t.Fatalf("exit %d, want the rule to name Widget::VERSION as not literal:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: lex passing a
// string that is never closed.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"widget.gemspec": widget + "x = \"\n", "release.yaml": "version: 1.2.0\n"}))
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
	write(t, outside, widget, 0o644)
	text := strings.Replace(config, "file: widget.gemspec", "file: ../widget.gemspec", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.0\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"release.yaml": "version: 1.2.0\n"})
	if err := os.Symlink(outside, filepath.Join(root, "widget.gemspec")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
