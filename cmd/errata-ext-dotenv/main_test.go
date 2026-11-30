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
	dir, err := os.MkdirTemp("", "errata-ext-dotenv-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-dotenv")
	ldflags := "-X github.com/f-klement/errata/internal/ext/dotenv.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-dotenv: %v\n%s", err, out)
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

// config holds one rule: the API URL a Node app's .env sets agrees with
// the one the deploy names.
const config = `checks:
  - id: api-url
    reason: the app and its deploy name one API
    scope: repo
    extract:
      app: {dotenv: {file: app/.env, name: API_URL, dialect: node, expand: true}}
      deploy: {yaml: {file: deploy.yaml, path: api.url}}
    agree: [app, deploy]
`

const appEnv = "# the API\nHOST=api.example.com\nAPI_URL=https://${HOST}/v1\n"

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "dotenv", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "dotenv "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
// its host, and the rule's verdict follows the value: it holds when the
// expanded URL is the deploy's, and fails naming the key's file and line
// when it is not. Planted breaks: Version left at its default, which the
// lock's 0.1.0 refused; read giving each value the line of the file's
// first key.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"app/.env": appEnv, "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = check(t, repo(t, map[string]string{"app/.env": appEnv, "deploy.yaml": "api: {url: https://api.example.org/v1}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "app/.env:3") || !strings.Contains(out, "https://api.example.com/v1") {
		t.Fatalf("exit %d, want 1 naming app/.env:3 and the URL:\n%s", code, out)
	}
}

// A value that reads the environment is not literal: errata does not
// compare its text, so the rule is unknown, and skip_not_literal leaves the
// value out. Planted break: expandNode marking every value literal, which
// compared https:///v1, the value an empty environment gives.
func TestAValueTheFileComputesIsNotComparedAsText(t *testing.T) {
	files := map[string]string{"app/.env": "API_URL=https://${HOST}/v1\n", "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "app" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, "    agree:", "    skip_not_literal: [app]\n    allow_empty: [app]\n    agree:", 1)
	code, out = check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A line the loader skips makes the rule unknown, with the plugin's message
// naming the file and the line. Planted break: skipped passing every line,
// which held the rule on the line node's dotenv reads.
func TestALineTheLoaderSkipsMakesTheRuleUnknown(t *testing.T) {
	code, out := check(t, repo(t, map[string]string{"app/.env": appEnv + "API_URL https://api.example.org/v1\n", "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "app/.env:4: node's dotenv skips this line") {
		t.Fatalf("exit %d, want 1 with the rule unknown at app/.env:4:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), ".env")
	write(t, outside, appEnv, 0o644)
	text := strings.Replace(config, "file: app/.env", "file: ../.env", 1)
	code, out := check(t, repo(t, map[string]string{"errata.yaml": text, "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"deploy.yaml": "api: {url: https://api.example.com/v1}\n"})
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "app", ".env")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
