package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "codeowners", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: the owner GitLab and GitHub give infra/main.tf
// is the one the team file names.
const config = `checks:
  - id: infra-owner-gitlab
    reason: the team file names who reviews infra
    scope: repo
    extract:
      owners:
        codeowners: {path: infra/main.tf, forge: gitlab}
      team: {yaml: {file: team.yaml, path: infra}}
    agree: [owners, team]
  - id: infra-owner-github
    reason: the team file names who reviews infra
    scope: repo
    extract:
      owners:
        codeowners: {path: infra/main.tf, forge: github}
      team: {yaml: {file: team.yaml, path: infra}}
    agree: [owners, team]
`

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and its search sends the files each forge looks for:
// GitLab reads the root's CODEOWNERS and GitHub .github/CODEOWNERS, and
// neither reads .gitlab/CODEOWNERS or docs/CODEOWNERS when the first is
// there. Both rules hold when the team file names the owner, and fail
// naming the file and line of the rule when it does not. Planted breaks:
// Version left at its default, which the lock's 0.1.0 refused; gitlab's
// locations set to GitHub's, which named .github/CODEOWNERS:3 for both.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{
		"CODEOWNERS":         "* @all\n/infra/ @ops\n",
		".github/CODEOWNERS": "* @all\n\n/infra/ @ops\n",
		".gitlab/CODEOWNERS": "* @gl\n",
		"docs/CODEOWNERS":    "* @docs\n",
		"infra/main.tf":      "",
		"team.yaml":          "infra: \"@ops\"\n",
	}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["team.yaml"] = "infra: \"@sre\"\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, `"@ops" at CODEOWNERS:2`) || !strings.Contains(out, `"@ops" at .github/CODEOWNERS:3`) {
		t.Fatalf("exit %d, want 1 naming CODEOWNERS:2 and .github/CODEOWNERS:3:\n%s", code, out)
	}
}

// githubRule is config's GitHub rule alone.
var githubRule = "checks:\n  - id: infra-owner-github" + strings.SplitN(config, "  - id: infra-owner-github", 2)[1]

// With no CODEOWNERS where GitHub looks, the rule says GitHub assigns the
// path no owner, and its extractor's empty list makes it unknown, as
// allow_empty does not list it; a line GitHub may read otherwise makes it
// unknown, naming the file and line. Planted break: github passing a
// doubtful rule over, which failed the rule on @all.
func TestGitHubsNoOwnerAndDoubtReachTheReport(t *testing.T) {
	files := map[string]string{"errata.yaml": githubRule, ".gitlab/CODEOWNERS": "* @ops\n", "team.yaml": "infra: \"@ops\"\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "there is no CODEOWNERS file at .github/CODEOWNERS, CODEOWNERS, docs/CODEOWNERS") {
		t.Fatalf("exit %d, want 1 with the rule unknown, saying no CODEOWNERS:\n%s", code, out)
	}
	files["CODEOWNERS"] = "* @all\n!infra/ @ops\n"
	code, out = plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "CODEOWNERS:2: the rule !infra/ may match infra/main.tf") {
		t.Fatalf("exit %d, want 1 with the rule unknown at CODEOWNERS:2:\n%s", code, out)
	}
}
