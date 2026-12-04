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
	dir, err := os.MkdirTemp("", "errata-ext-autotools-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-autotools")
	ldflags := "-X github.com/f-klement/errata/internal/ext/autotools.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-autotools: %v\n%s", err, out)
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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "autotools", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "autotools "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
// through its host, and the rule's verdict follows AC_INIT's version: it
// holds when configure.ac's version is the notes', and fails naming its
// file and line when it is not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; read numbering lines from 0,
// which named the wrong line.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"configure.ac": configureAC, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"configure.ac": configureAC, "release.yaml": "version: 1.2.4\n"}))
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
	code, out := check(t, repo(t, map[string]string{"configure.ac": computed, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"configure.ac": strings.ReplaceAll(configureAC, "\n", "\r\n"), "release.yaml": "version: 1.2.3\n"}))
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
	write(t, outside, configureAC, 0o644)
	text := strings.Replace(config, "file: configure.ac", "file: ../configure.ac", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "release.yaml": "version: 1.2.3\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"release.yaml": "version: 1.2.3\n"})
	if err := os.Symlink(outside, filepath.Join(root, "configure.ac")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
