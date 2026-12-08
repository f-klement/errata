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
	dir, err := os.MkdirTemp("", "errata-ext-prometheus-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "errata-ext-prometheus")
	ldflags := "-X github.com/f-klement/errata/internal/ext/prometheus.Version=" + version
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building errata-ext-prometheus: %v\n%s", err, out)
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

// config holds one rule: every alert on the node job waits at least two
// scrapes of it before it fires, which the job's interval, taken from
// global, and the alert's for say.
const config = `checks:
  - id: alert-waits-two-scrapes
    reason: an alert that fires within two scrapes fires on one lost scrape
    scope: repo
    extract:
      interval: {prometheus: {file: prometheus.yml, job: node, key: scrape_interval}}
      wait: {prometheus: {files: [rules/*.yml], alert: NodeDown, key: for}}
    assert: duration(wait[0]) >= duration(interval[0]) * 2
`

const prometheusYML = `global:
  scrape_interval: 30s
rule_files:
  - rules/*.yml
scrape_configs:
  - job_name: node
    static_configs:
      - targets: [node:9100]
`

const nodeRules = `groups:
  - name: node
    rules:
      - alert: NodeDown
        expr: up{job="node"} == 0
        for: 5m
        annotations:
          runbook_url: https://runbooks.example.com/node-down
`

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule's verdict follows the values: the job's
// interval comes from global, and the rule fails naming the rule file's
// line when the alert waits less than two of them. Planted breaks: Version
// left at its default, which the lock's 0.1.0 refused; scrapeTimes
// ignoring global, which made the interval no value and the rule unknown.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	files := map[string]string{"prometheus.yml": prometheusYML, "rules/node.yml": nodeRules}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	files["rules/node.yml"] = strings.Replace(nodeRules, "for: 5m", "for: 45s", 1)
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "rules/node.yml:6") || !strings.Contains(out, "the expression is false") {
		t.Fatalf("exit %d, want 1 naming rules/node.yml:6:\n%s", code, out)
	}
}

// ready are the ready-made rules docs/reference.md gives for a
// configuration and its rule files: every rule_files pattern matches a
// file, and every alert has a runbook_url.
const ready = `checks:
  - id: rule-files-exist
    reason: a rule_files pattern that matches no file loads no rule, and Prometheus says nothing
    scope: repo
    extract:
      unmatched: {prometheus: {files: [prometheus.yml, "rules/**"], names: unmatched_rule_files}}
    allow_empty: [unmatched]
    assert: size(unmatched) == 0
  - id: alerts-have-runbooks
    reason: the person paged at night opens the runbook first
    scope: repo
    extract:
      alerts: {prometheus: {files: ["rules/**/*.yml"], names: alerts}}
      with_runbook: {prometheus: {files: ["rules/**/*.yml"], names: alerts, annotation: runbook_url}}
    allow_empty: [alerts, with_runbook]
    assert: subset(alerts, with_runbook)
`

// The ready-made rules hold on a configuration whose rule files exist and
// whose alerts each name a runbook, and each fails on a pattern that
// matches no file and on an alert without one. Planted breaks:
// unmatchedRuleFiles listing every pattern; ruleNames ignoring the
// annotation.
func TestTheReadyMadeRulesHold(t *testing.T) {
	files := map[string]string{"errata.yaml": ready, "prometheus.yml": prometheusYML, "rules/node.yml": nodeRules}
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for name, broken := range map[string]map[string]string{
		"rule-files-exist":     {"prometheus.yml": strings.Replace(prometheusYML, "rules/*.yml", "rule/*.yml", 1)},
		"alerts-have-runbooks": {"rules/api.yml": "groups:\n  - name: api\n    rules:\n      - alert: ApiDown\n        expr: up == 0\n"},
	} {
		f := map[string]string{}
		for k, v := range files {
			f[k] = v
		}
		for k, v := range broken {
			f[k] = v
		}
		code, out := check(t, repo(t, f))
		if code != cli.ExitErrata || !strings.Contains(out, name) || !strings.Contains(out, "the expression is false") {
			t.Errorf("exit %d, want the rule %s to fail:\n%s", code, name, out)
		}
	}
}

// A file that does not parse makes the rule unknown, with the plugin's
// message naming the file and the line. Planted break: checkKey passing a
// repeated key, which held the rule.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"prometheus.yml": prometheusYML + "global: {}\n", "rules/node.yml": nodeRules}
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, `prometheus.yml:9: the key \"global\" is repeated`) {
		t.Fatalf("exit %d, want 1 with the rule unknown at prometheus.yml:9:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "prometheus.yml")
	write(t, outside, prometheusYML, 0o644)
	files := map[string]string{"errata.yaml": strings.Replace(config, "file: prometheus.yml", "file: ../prometheus.yml", 1), "rules/node.yml": nodeRules}
	code, out := check(t, repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := repo(t, map[string]string{"rules/node.yml": nodeRules})
	if err := os.Symlink(outside, filepath.Join(root, "prometheus.yml")); err != nil {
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
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "prometheus", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "prometheus "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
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
