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
	dir, err := os.MkdirTemp("", "errata-ext-make-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-make")
	ldflags := "-X github.com/f-klement/errata/internal/ext/makefile.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-make: %v\n%s", err, out)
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

// config holds two rules: the Go the Makefile builds with, which an
// included file sets, is the one CI runs, and the Makefile's test target
// runs the go test CI runs.
const config = `checks:
  - id: go-version
    reason: CI and make build with the same Go
    scope: repo
    extract:
      make: {make: {file: Makefile, variable: GO_VERSION, includes: [mk/*.mk]}}
      ci: {yaml: {file: ci.yaml, path: go}}
    agree: [make, ci]
  - id: test-races
    reason: make test runs what CI runs
    scope: repo
    extract:
      recipe: {make: {file: Makefile, target: test, recipe: '^go test', includes: [mk/*.mk]}}
      want: {yaml: {file: ci.yaml, path: test}}
    agree: [recipe, want]
`

// errata runs the built plugin from the lock's pin in a repository, and
// its search sends the Makefile and the files the spec's includes match,
// so a variable an included file sets reaches the check at that file's
// line; a recipe line reaches it as make runs it. Both rules hold when CI
// agrees, and the first fails naming
// mk/go.mk:2 when it does not. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; build searching no includes,
// which made GO_VERSION unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"Makefile":  "include mk/go.mk\n\ntest:\n\tgo test -race ./...\n",
		"mk/go.mk":  "# the Go to build with\nGO_VERSION := 1.27.2\n",
		"ci.yaml":   "go: 1.27.2\ntest: go test -race ./...\n",
		"README.md": "GO_VERSION := 1.0\n",
	}
	code, out := check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["ci.yaml"] = "go: 1.28.0\ntest: go test -race ./...\n"
	code, out = check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "mk/go.mk:2") {
		t.Fatalf("exit %d, want 1 naming mk/go.mk:2:\n%s", code, out)
	}
}

// A value make may resolve otherwise reaches the report as not literal,
// naming why: ?= keeps what the environment sets, so the rule is unknown.
// Planted break: wireValue dropping the condition, which left the report
// no reason.
func TestWhatMakeMayResolveOtherwiseReachesTheReport(t *testing.T) {
	files := map[string]string{
		"Makefile": "GO_VERSION ?= 1.27.2\ntest:\n\tgo test -race ./...\n",
		"ci.yaml":  "go: 1.27.2\ntest: go test -race ./...\n",
	}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN go-version") || !strings.Contains(out, `at Makefile:1 when "unless the environment`) || strings.Contains(out, "test-races") {
		t.Fatalf("exit %d, want 1 with go-version unknown at Makefile:1 and test-races holding:\n%s", code, out)
	}
}

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "make", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "make "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	if _, ok := files["errata.yaml"]; !ok {
		write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	}
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	return root
}

// gitIn runs git with args in root, with no configuration of the system's
// or the user's.
func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	git := exec.CommandContext(t.Context(), "git", args...)
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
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
