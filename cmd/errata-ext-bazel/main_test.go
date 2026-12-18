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
	"regexp"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags;
// symbols the names go tool nm lists in it.
var (
	bin     []byte
	symbols []string
)

func TestMain(m *testing.M) {
	if err := setup(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// setup builds the plugin as the release does, but for the symbols -s -w
// strip, and reads it into bin and its symbols into symbols.
func setup() error {
	dir, err := os.MkdirTemp("", "errata-ext-bazel-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "errata-ext-bazel")
	ldflags := "-X github.com/f-klement/errata/internal/ext/bazel.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("building errata-ext-bazel: %w\n%s", err, out)
	}
	nm, err := exec.CommandContext(context.Background(), "go", "tool", "nm", path).Output()
	if err != nil {
		return fmt.Errorf("go tool nm: %w", err)
	}
	for line := range strings.Lines(string(nm)) {
		if f := strings.Fields(line); len(f) >= 3 {
			symbols = append(symbols, f[2])
		}
	}
	bin, err = os.ReadFile(path)
	return err
}

// config holds one rule: the module's own version is the version its
// release package is built as, two entries of the plugin's kind.
const config = `checks:
  - id: version
    reason: the release package carries the module's version
    scope: repo
    extract:
      module: {bazel: {file: MODULE.bazel, call: module, arg: version}}
      release: {bazel: {file: release/BUILD.bazel, call: pkg_tar, arg: package_version, where: {name: release}}}
    agree: [module, release]
`

const moduleFile = `module(
    name = "app",
    version = "1.4.0",
)

bazel_dep(name = "rules_pkg", version = "1.0.1")
`

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "bazel", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "bazel "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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

// buildFile is the release package's BUILD.bazel, packaging version v.
func buildFile(v string) string {
	return `load("@rules_pkg//pkg:tar.bzl", "pkg_tar")

pkg_tar(name = "docs", package_version = "0.1")

pkg_tar(
    name = "release",
    package_version = ` + v + `,
)
`
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values: the
// module's version and the package's agree when they are one version, and
// the rule fails naming the BUILD file's line when they are not, the
// call where selects and not the other. Planted breaks: Version left at
// its default, which the lock's 0.1.0 refused; line counting
// buildtools' lines, which named line 8 for 9.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": buildFile(`"1.4.0"`)}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": "# a\rb\n" + buildFile(`"1.3.0"`)}))
	if code != cli.ExitErrata || !strings.Contains(out, "release/BUILD.bazel:9") || !strings.Contains(out, "1.3.0") {
		t.Fatalf("exit %d, want 1 naming release/BUILD.bazel:9 and 1.3.0:\n%s", code, out)
	}
}

// A value the file computes is not compared as text: the rule is unknown,
// naming the not literal value, and skip_not_literal leaves it out.
// Planted break: built describing NotLiteral false, which made errata
// refuse the plugin's not literal value as a reply the protocol forbids.
func TestAValueTheFileComputesIsNotComparedAsText(t *testing.T) {
	files := map[string]string{"MODULE.bazel": moduleFile, "release/BUILD.bazel": buildFile("VERSION")}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "release" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, "    agree:", "    skip_not_literal: [release]\n    allow_empty: [release]\n    agree:", 1)
	code, out = check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file Bazel refuses makes the rule unknown, with the plugin's message
// naming the file, the line and what Bazel refuses, though buildtools
// parses it. Planted break: read skipping the check.
func TestAFileBazelRefusesMakesTheRuleUnknown(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"MODULE.bazel": moduleFile + "load(\":x.bzl\", \"y\")\n", "release/BUILD.bazel": buildFile(`"1.4.0"`)}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "MODULE.bazel:7: Bazel refuses the file: load statements may not be used in MODULE.bazel files") {
		t.Fatalf("exit %d, want 1 with the rule unknown at MODULE.bazel:7:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "BUILD.bazel")
	write(t, outside, buildFile(`"1.4.0"`), 0o644)
	text := strings.Replace(config, "file: release/BUILD.bazel", "file: ../BUILD.bazel", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "MODULE.bazel": moduleFile}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"MODULE.bazel": moduleFile})
	write(t, filepath.Join(root, "release", ".keep"), "", 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "release", "BUILD.bazel")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}

// readsOut matches a function through which a program opens, creates,
// lists or changes a path, or starts one, and buildtools' parsers of its
// JSON tables, which read a file their caller names.
var readsOut = regexp.MustCompile(`^(os\.(Open|OpenFile|OpenInRoot|OpenRoot|ReadFile|ReadDir|Create|CreateTemp|Stat|Lstat|Readlink|Mkdir|MkdirAll|Remove|RemoveAll|Rename|Chdir|StartProcess|DirFS|CopyFS)|os/exec\..*|net[./].*|github\.com/bazel-contrib/buildtools/v10/tables\.Parse.*)$`)

// The plugin links buildtools' tables, which imports os to read its JSON
// tables from a file, so the offline test excuses that import
// (internal/plugin/install's excused). The linker leaves out every
// function the plugin cannot call, so the executable holds none that
// opens a path, starts a program or reaches the network, and none of
// tables' parsers. The test finds main.main and bazel.Main among the
// symbols first, so a list that read nothing passes no executable.
// Planted break: main calling tables.ParseJSONDefinitions before it
// answers.
func TestTheExecutableLinksNoReadOfAFile(t *testing.T) {
	for _, want := range []string{"main.main", "github.com/f-klement/errata/internal/ext/bazel.Main"} {
		if !strings.Contains("\n"+strings.Join(symbols, "\n")+"\n", "\n"+want+"\n") {
			t.Fatalf("the executable's symbols lack %s", want)
		}
	}
	for _, s := range symbols {
		if readsOut.MatchString(s) {
			t.Errorf("the executable links %s", s)
		}
	}
}
