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
var plug = &plugintest.Plugin{Name: "azure-pipelines", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the Node version the test job's setup step
// installs, which a step template reads from a variable, is the one
// .nvmrc pins.
const config = `checks:
  - id: node-agrees
    reason: CI tests on the node version .nvmrc pins
    scope: repo
    extract:
      ci: {azure-pipelines: {file: azure-pipelines.yml, job: test, step: setup_node, key: inputs.versionSpec, templates: [ci/*.yml]}}
      nvm: {regex: {file: .nvmrc, pattern: '^(\S+)'}}
    agree: [ci, nvm]
`

const pipeline = `variables:
  NODE_VERSION: 20.11.1
jobs:
- job: test
  pool:
    vmImage: ubuntu-24.04
  steps:
  - checkout: self
  - template: ci/node.yml
`

const nodeTemplate = `steps:
- task: UseNode@1
  name: setup_node
  inputs:
    versionSpec: $(NODE_VERSION)
`

// files is the repository the tests check, with the pipeline written as
// pipe.
func files(pipe string) map[string]string {
	return map[string]string{"azure-pipelines.yml": pipe, "ci/node.yml": nodeTemplate, ".nvmrc": "20.11.1\n"}
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host: the input reads the variable through the template, and
// the rule fails naming the variable's line when it differs, and is
// unknown when the variable is a runtime expression. Planted breaks:
// Version left at its default, which the lock's pin refused; expand
// returning the input as written, which made the rule unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, files(pipeline))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out := plug.Check(t, plug.Repo(t, files(strings.Replace(pipeline, "20.11.1", "18.20.4", 1))))
	if code != cli.ExitErrata || !strings.Contains(out, "azure-pipelines.yml:2") || !strings.Contains(out, "the values differ") {
		t.Fatalf("exit %d, want 1 naming azure-pipelines.yml:2:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, files(strings.Replace(pipeline, "20.11.1", "$[ variables.other ]", 1))))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line, and so does a template the entry
// does not send. Planted break: checkKey passing a repeated key, which
// held the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, files(pipeline+"jobs: []\n")))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `azure-pipelines.yml:10: the key \"jobs\" is repeated`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at azure-pipelines.yml:10:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, files(strings.Replace(pipeline, "ci/node.yml", "build/node.yml", 1))))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "add build/node.yml to templates") {
		t.Fatalf("exit %d, want 1 with the rule unknown, naming the template to send:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "azure-pipelines.yml")
	plugintest.Write(t, outside, pipeline, 0o644)
	f := files(pipeline)
	f["errata.yaml"] = strings.Replace(config, "file: azure-pipelines.yml", "file: ../azure-pipelines.yml", 1)
	code, out := plug.Check(t, plug.Repo(t, f))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	f = files(pipeline)
	delete(f, "azure-pipelines.yml")
	root := plug.Repo(t, f)
	if err := os.Symlink(outside, filepath.Join(root, "azure-pipelines.yml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
