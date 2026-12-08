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
	dir, err := os.MkdirTemp("", "errata-ext-alertmanager-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-alertmanager")
	ldflags := "-X github.com/f-klement/errata/internal/ext/alertmanager.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-alertmanager: %v\n%s", err, out)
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

// config holds one rule: a critical alert reaches the on-call receiver,
// whatever other route it reaches too.
const config = `checks:
  - id: critical-pages-oncall
    reason: a critical alert must page the person on call
    scope: repo
    extract:
      critical: {alertmanager: {file: alertmanager.yml, route: {severity: critical}, key: receiver}}
    assert: "'oncall' in critical"
`

const alertmanagerYML = `route:
  receiver: default
  routes:
    - matchers: [severity="critical"]
      receiver: oncall
      continue: true
    - match_re:
        severity: critical|warning
      receiver: audit
receivers:
  - name: default
  - name: oncall
  - name: audit
`

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the route Alertmanager
// picks: the critical route, and the next one past its continue. The rule
// fails when the critical route's matcher no longer holds. Planted
// breaks: Version left at its default, which the lock's 0.1.0 refused;
// match stopping at a child with continue, which left the audit route
// out of the second check.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"alertmanager.yml": alertmanagerYML}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["errata.yaml"] = strings.Replace(config, `"'oncall' in critical"`, `"same_set(critical, ['oncall', 'audit'])"`, 1)
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("both routes: exit %d, want 0:\n%s", code, out)
	}
	files["errata.yaml"] = config
	files["alertmanager.yml"] = strings.Replace(alertmanagerYML, `severity="critical"`, `severity="crit"`, 1)
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "critical-pages-oncall") || !strings.Contains(out, "the expression is false") {
		t.Fatalf("exit %d, want 1 with the rule failing:\n%s", code, out)
	}
}

// ready is the ready-made rule docs/reference.md gives for a
// configuration: every receiver a route names exists.
const ready = `checks:
  - id: route-receivers-exist
    reason: Alertmanager refuses a configuration whose route names a receiver it does not define
    scope: repo
    extract:
      named: {alertmanager: {file: alertmanager.yml, names: route_receivers}}
      defined: {alertmanager: {file: alertmanager.yml, names: receivers}}
    assert: subset(named, defined)
`

// The ready-made rule holds when every receiver a route names exists, and
// fails on a route that names one that does not. Planted break:
// routeReceivers leaving out the routes below the root.
func TestTheReadyMadeRuleHolds(t *testing.T) {
	files := map[string]string{"errata.yaml": ready, "alertmanager.yml": alertmanagerYML}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["alertmanager.yml"] = strings.Replace(alertmanagerYML, "receiver: audit", "receiver: audits", 1)
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "route-receivers-exist") || !strings.Contains(out, "the expression is false") {
		t.Fatalf("exit %d, want the rule to fail:\n%s", code, out)
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: routeTree passing
// a root with no receiver, which held the rule on the default route.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"alertmanager.yml": strings.Replace(alertmanagerYML, "  receiver: default\n", "  group_by: [alertname]\n", 1)}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "alertmanager.yml:2: the root route names no receiver") {
		t.Fatalf("exit %d, want 1 with the rule unknown at alertmanager.yml:2:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "alertmanager.yml")
	write(t, outside, alertmanagerYML, 0o644)
	files := map[string]string{"errata.yaml": strings.Replace(config, "file: alertmanager.yml", "file: ../alertmanager.yml", 1)}
	code, out := check(t, repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{})
	if err := os.Symlink(outside, filepath.Join(root, "alertmanager.yml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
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
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "alertmanager", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "alertmanager "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
