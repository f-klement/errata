package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "terraform", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds the reference's ready-made rule, that the provider version
// the lock file pins satisfies the constraint required_providers writes,
// and a rule that the region production's variables resolve to is the one
// the docs name.
const config = `checks:
  - id: lock-satisfies-constraint
    reason: terraform init refuses a lock file whose version the constraint does not allow
    scope: repo
    extract:
      locked: {terraform: {dir: infra/prod, provider: hashicorp/aws, key: version}}
      wanted: {terraform: {dir: infra/prod, provider: hashicorp/aws, key: constraint}}
    agree: [locked, wanted]
    compare: semver
    syntax: rubygems
  - id: region
    reason: production runs in the region the docs name
    scope: repo
    extract:
      prod: {terraform: {dir: infra/prod, variable: region, var_files: [envs/prod.tfvars]}}
      docs: {yaml: {file: docs.yaml, path: region}}
    agree: [prod, docs]
`

// repo is a root module with a lock file that pins aws at version, and a
// region its default, an auto file and the var file set.
func repo(version, autoRegion string) map[string]string {
	return map[string]string{
		"infra/prod/main.tf":             "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 5.40\"\n    }\n  }\n}\n\nvariable \"region\" {\n  default = \"eu-west-1\"\n}\n",
		"infra/prod/.terraform.lock.hcl": "provider \"registry.terraform.io/hashicorp/aws\" {\n  version     = \"" + version + "\"\n  constraints = \"~> 5.40\"\n}\n",
		"infra/prod/zz.auto.tfvars":      "region = \"" + autoRegion + "\"\n",
		"infra/prod/envs/prod.tfvars":    "# production\nregion = \"us-east-2\"\n",
		"docs.yaml":                      "region: us-east-2\n",
	}
}

// errata runs the built plugin from the lock's pin in a repository, and
// the plugin's searches send the module's files, its auto file and its
// lock file, which the entries never list. Both rules hold when the lock
// file pins 5.82.2 and the var file sets the documented region over the
// auto file. A pin of 6.0.0 fails the ready-made rule, naming both lines,
// the lock file's and the constraint's. Planted breaks: Version left at
// its default, which the lock's 0.1.0 refused; describe declaring no
// searches, which sent the plugin no file and made both rules unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, repo("5.82.2", "ap-south-1")))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, repo("6.0.0", "ap-south-1")))
	for _, want := range []string{"FALSE lock-satisfies-constraint", `"6.0.0" (version 6.0.0) at infra/prod/.terraform.lock.hcl:2 key "version" (locked)`, `"~> 5.40" (range >=5.40 <6-0) at infra/prod/main.tf:5 key "constraint" (wanted)`} {
		if code != cli.ExitErrata || !strings.Contains(out, want) {
			t.Fatalf("exit %d, want 1 with %q:\n%s", code, want, out)
		}
	}
}

// A value the files only compute is not compared as text: a var file
// that sets the region by an interpolation makes the rule unknown, naming
// its line. Planted break: literalShape taking any expression, which
// compared the interpolation's value to us-east-2 and held.
func TestAComputedValueMakesTheRuleUnknown(t *testing.T) {
	files := repo("5.82.2", "ap-south-1")
	files["infra/prod/envs/prod.tfvars"] = "region = \"${\"us-east-2\"}\"\n"
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN region") || !strings.Contains(out, "infra/prod/envs/prod.tfvars:1") {
		t.Fatalf("exit %d, want 1 with region unknown at infra/prod/envs/prod.tfvars:1:\n%s", code, out)
	}
}
