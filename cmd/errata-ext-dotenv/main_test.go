package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "dotenv", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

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

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the value: it holds when the
// expanded URL is the deploy's, and fails naming the key's file and line
// when it is not. Planted breaks: Version left at its default, which the
// lock's 0.1.0 refused; read giving each value the line of the file's
// first key.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"app/.env": appEnv, "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"app/.env": appEnv, "deploy.yaml": "api: {url: https://api.example.org/v1}\n"}))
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
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `extractor "app" returned 1 not literal value`) {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, "    agree:", "    skip_not_literal: [app]\n    allow_empty: [app]\n    agree:", 1)
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A line the loader skips makes the rule unknown, with the plugin's message
// naming the file and the line. Planted break: skipped passing every line,
// which held the rule on the line node's dotenv reads.
func TestALineTheLoaderSkipsMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"app/.env": appEnv + "API_URL https://api.example.org/v1\n", "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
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
	plugintest.Write(t, outside, appEnv, 0o644)
	text := strings.Replace(config, "file: app/.env", "file: ../.env", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "deploy.yaml": "api: {url: https://api.example.com/v1}\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"deploy.yaml": "api: {url: https://api.example.com/v1}\n"})
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "app", ".env")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
