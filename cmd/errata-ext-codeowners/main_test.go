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
	dir, err := os.MkdirTemp("", "errata-ext-codeowners-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-codeowners")
	ldflags := "-X github.com/f-klement/errata/internal/ext/codeowners.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-codeowners: %v\n%s", err, out)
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

// repo is a git repository holding files and errata.yaml, with the plugin
// vendored at its sum and pinned in errata.lock, as errata plugin install
// --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "codeowners", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "codeowners "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
	code, out := check(t, repo(t, files))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["team.yaml"] = "infra: \"@sre\"\n"
	code, out = check(t, repo(t, files))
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
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "there is no CODEOWNERS file at .github/CODEOWNERS, CODEOWNERS, docs/CODEOWNERS") {
		t.Fatalf("exit %d, want 1 with the rule unknown, saying no CODEOWNERS:\n%s", code, out)
	}
	files["CODEOWNERS"] = "* @all\n!infra/ @ops\n"
	code, out = check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "CODEOWNERS:2: the rule !infra/ may match infra/main.tf") {
		t.Fatalf("exit %d, want 1 with the rule unknown at CODEOWNERS:2:\n%s", code, out)
	}
}
