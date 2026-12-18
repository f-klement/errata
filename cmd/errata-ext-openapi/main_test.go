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
	dir, err := os.MkdirTemp("", "errata-ext-openapi-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-openapi")
	ldflags := "-X github.com/f-klement/errata/internal/ext/openapi.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-openapi: %v\n%s", err, out)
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

// config holds two rules: the API's server URL is the one the ingress
// serves, and the operation the router names is the one the spec's path
// item, which a $ref brings in from another file, declares.
const config = `checks:
  - id: base-url
    reason: clients call the URL the ingress serves
    scope: repo
    extract:
      spec: {openapi: {files: [api/openapi.yaml, api/paths/pets.yaml], select: server_urls}}
      ingress: {yaml: {file: deploy/ingress.yaml, path: url}}
    agree: [spec, ingress]
  - id: operation
    reason: the router dispatches the operation the spec declares
    scope: repo
    extract:
      spec: {openapi: {files: [api/openapi.yaml, api/paths/pets.yaml], path: "paths['/pets'].get.operationId"}}
      router: {yaml: {file: router.yaml, path: list}}
    agree: [spec, router]
`

// spec is the API's document, whose one path comes through a $ref.
const spec = "openapi: 3.1.0\ninfo: {title: t, version: v}\nservers:\n  - url: https://{host}/v1\n    variables:\n      host: {default: api.example.com}\npaths:\n  /pets:\n    $ref: 'paths/pets.yaml'\n"

// pets is the path item the $ref names.
const pets = "get:\n  summary: list\n  operationId: listPets\n"

// files are the repository's files, the rules holding.
func files() map[string]string {
	return map[string]string{
		"api/openapi.yaml": spec, "api/paths/pets.yaml": pets,
		"deploy/ingress.yaml": "url: https://api.example.com/v1\n", "router.yaml": "list: listPets\n",
	}
}

// errata runs the built plugin from the lock's pin in a repository: the
// server's URL with its variable's default put in agrees with the
// ingress, and the operationId read through the $ref with the router.
// When they differ, the rule fails naming the line the value is written
// on, in the file the $ref names. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; arrive keeping the $ref's
// place, which named api/openapi.yaml:9.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	f := files()
	code, out := check(t, repo(t, f))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	f["router.yaml"] = "list: showPets\n"
	f["deploy/ingress.yaml"] = "url: https://api.example.com/v2\n"
	code, out = check(t, repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, `"listPets" at api/paths/pets.yaml:3`) || !strings.Contains(out, `"https://api.example.com/v1" at api/openapi.yaml:4`) {
		t.Fatalf("exit %d, want 1 naming api/paths/pets.yaml:3 and api/openapi.yaml:4:\n%s", code, out)
	}
}

// A $ref to a file the entry does not list, and a file that does not
// parse, make the rule unknown with the plugin's message naming the file
// and the line. Planted break: target naming no file to add.
func TestARefTheEntryDoesNotListMakesTheRuleUnknown(t *testing.T) {
	f := files()
	f["errata.yaml"] = strings.ReplaceAll(config, "files: [api/openapi.yaml, api/paths/pets.yaml]", "file: api/openapi.yaml")
	code, out := check(t, repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `api/openapi.yaml:9: the $ref \"paths/pets.yaml\" names api/paths/pets.yaml, which the entry's files do not hold; add it to files`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/openapi.yaml:9:\n%s", code, out)
	}
	f = files()
	f["api/paths/pets.yaml"] = pets + "get: {}\n"
	code, out = check(t, repo(t, f))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `api/paths/pets.yaml:4: the key \"get\" is repeated`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at api/paths/pets.yaml:4:\n%s", code, out)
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
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "openapi", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "openapi "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
