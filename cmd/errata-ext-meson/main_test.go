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
	dir, err := os.MkdirTemp("", "errata-ext-meson-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-meson")
	ldflags := "-X github.com/f-klement/errata/internal/ext/meson.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-meson: %v\n%s", err, out)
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

// config holds one rule: the version project() names in meson.build is
// the one the release notes name.
const config = `checks:
  - id: package-version
    reason: meson.build and the release notes name one version
    scope: repo
    extract:
      meson: {meson: {file: meson.build, call: project, kwarg: version}}
      notes: {yaml: {file: release.yaml, path: version}}
    agree: [meson, notes]
`

const mesonBuild = "project('hello', 'c',\n  version: '1.2.3',\n  license: 'MIT')\n"

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "meson", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "meson "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
// through its host, and the rule's verdict follows project()'s version,
// it holds when the version is the notes', and fails naming its file
// and the line when it is not.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"meson.build": mesonBuild, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"meson.build": mesonBuild, "release.yaml": "version: 1.2.4\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "meson.build:2") || !strings.Contains(out, "1.2.3") {
		t.Fatalf("exit %d, want 1 naming meson.build:2 and 1.2.3:\n%s", code, out)
	}
}

// A version Meson computes is not literal, and the rule is unknown; a
// file Meson's parser refuses makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: lex passing a
// double quote.
func TestAVersionMesonComputesMakesTheRuleUnknown(t *testing.T) {
	computed := strings.Replace(mesonBuild, "'1.2.3'", "'1.2' + '.3'", 1)
	code, out := check(t, repo(t, map[string]string{"meson.build": computed, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	broken := strings.Replace(mesonBuild, "'1.2.3'", `"1.2.3"`, 1)
	code, out = check(t, repo(t, map[string]string{"meson.build": broken, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "meson.build:2: a double quote") {
		t.Fatalf("exit %d, want 1 with the rule unknown at meson.build:2:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The host refuses both, so the plugin sees
// neither.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "meson.build")
	write(t, outside, mesonBuild, 0o644)
	text := strings.Replace(config, "file: meson.build", "file: ../meson.build", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"release.yaml": "version: 1.2.3\n"})
	if err := os.Symlink(outside, filepath.Join(root, "meson.build")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
