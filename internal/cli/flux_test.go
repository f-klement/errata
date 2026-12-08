package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// flux.substitutes: true reaches errata check's run: in a git repository
// that holds no Flux Kustomization, a manifest's ${replicas} is not
// literal, so a rule that agrees it with a file's text is unknown. With
// flux.substitutes false, or no flux key, the scan finds no Kustomization
// and the value is literal, so the rule holds. Planted break: runContext
// leaving the config's flux.substitutes out.
func TestFluxSubstitutesReachesTheRun(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"m.yaml":    "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec:\n  replicas: ${replicas}\n",
		"want.yaml": "replicas: ${replicas}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	const checks = "checks:\n  - id: replicas\n    reason: r\n    scope: repo\n    extract:\n" +
		"      got: {k8s: {file: m.yaml, object: {kind: Deployment}, path: spec.replicas}}\n" +
		"      want: {yaml: {file: want.yaml, path: replicas}}\n    agree: [got, want]\n"
	for _, c := range []struct {
		flux string
		code int
		says string
	}{
		{"flux: {substitutes: true}\n", ExitErrata, "UNKNOWN replicas"},
		{"flux: {substitutes: false}\n", ExitOK, "0 errata, 0 unknown"},
		{"", ExitOK, "0 errata, 0 unknown"},
	} {
		config := filepath.Join(t.TempDir(), "errata.yaml")
		if err := os.WriteFile(config, []byte(c.flux+checks), 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if code := Execute(t.Context(), []string{"check", "--root", root, "--config", config}, &out, &out); code != c.code || !strings.Contains(out.String(), c.says) {
			t.Errorf("%q: exit %d, want %d and %q:\n%s", c.flux, code, c.code, c.says, out.String())
		}
	}
}
