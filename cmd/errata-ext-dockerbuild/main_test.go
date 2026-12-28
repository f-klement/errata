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
var plug = &plugintest.Plugin{Name: "dockerbuild", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the bake target tags the version the version
// file names, and the frontend the Dockerfile asks for is the one pinned;
// and the ready-made rule that nothing the Dockerfile copies is ignored.
const config = `checks:
  - id: version
    reason: the image is tagged with the version the release names
    scope: repo
    extract:
      tag: {dockerbuild: {file: docker-bake.hcl, target: app, key: "tags[0]"}}
      version: {regex: {file: VERSION, pattern: '^(.+)$'}}
      syntax: {dockerbuild: {file: Dockerfile, directive: syntax}}
    assert: tag[0] == "r.example/app:" + version[0] && syntax[0] == "docker/dockerfile:1.7"
  - id: copies-not-ignored
    reason: a COPY of a path the .dockerignore excludes fails the build
    scope: repo
    extract:
      ignored: {dockerbuild: {file: Dockerfile, ignored: copies}}
    allow_empty: [ignored]
    assert: size(ignored) == 0
`

// files are a repository the rules hold on.
var files = map[string]string{
	"VERSION":         "1.2.3\n",
	"docker-bake.hcl": "variable \"TAG\" {\n  default = \"1.2.3\"\n}\ntarget \"app\" {\n  tags = [\"r.example/app:${TAG}\"]\n}\n",
	"Dockerfile":      "# syntax=docker/dockerfile:1.7\nFROM golang\nCOPY go.mod ./\nCOPY cmd ./cmd\n",
	".dockerignore":   "# build output\nbin\n",
}

// with is files with the files given replacing theirs.
func with(more map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range files {
		out[name] = text
	}
	for name, text := range more {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository, and
// the rules hold while the bake tag, the version and the syntax agree and
// nothing copied is ignored; each fails naming the file and the line of
// what breaks it. Planted break: describe declaring no searches for
// copies, which sent no .dockerignore and held the second rule.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"docker-bake.hcl": strings.Replace(files["docker-bake.hcl"], "1.2.3", "1.2.4", 1)})))
	if code != cli.ExitErrata || !strings.Contains(out, "docker-bake.hcl:5") || !strings.Contains(out, "r.example/app:1.2.4") {
		t.Fatalf("exit %d, want 1 naming docker-bake.hcl:5 and the tag:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, with(map[string]string{".dockerignore": "bin\ncmd\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, `"cmd" at Dockerfile:4 key "COPY" when ".dockerignore"`) {
		t.Fatalf("exit %d, want 1 naming the COPY of cmd at Dockerfile:4:\n%s", code, out)
	}
}

// A bake file that does not parse makes the rule unknown, with the
// plugin's message naming the file and the line, and so does a value the
// file computes, as the plugin marks it.
func TestABakeFileThatDoesNotParseOrComputesIsUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"docker-bake.hcl": files["docker-bake.hcl"] + "target \"x\" {\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN version") || !strings.Contains(out, "docker-bake.hcl:7") {
		t.Fatalf("exit %d, want 1 with the rule unknown at docker-bake.hcl:7:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, with(map[string]string{"docker-bake.hcl": "target \"app\" {\n  tags = [upper(\"x\")]\n}\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN version") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown for a not literal value:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown. errata refuses
// both before the plugin runs; the test pins that the plugin's entries go
// through those checks.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "docker-bake.hcl")
	plugintest.Write(t, outside, files["docker-bake.hcl"], 0o644)
	text := strings.Replace(config, "file: docker-bake.hcl", "file: ../docker-bake.hcl", 1)
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"errata.yaml": text})))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	more := with(nil)
	delete(more, "docker-bake.hcl")
	root := plug.Repo(t, more)
	if err := os.Symlink(outside, filepath.Join(root, "docker-bake.hcl")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
