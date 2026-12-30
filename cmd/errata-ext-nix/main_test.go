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
var plug = &plugintest.Plugin{Name: "nix", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the rev flake.nix pins an input to is the rev
// flake.lock locked it at, which the json kind reads.
const config = `checks:
  - id: tool-rev
    reason: flake.nix pins the tool input, and flake.lock must hold that rev
    scope: repo
    extract:
      pin: {nix: {file: flake.nix, path: inputs.tool.rev}}
      lock: {json: {file: flake.lock, path: nodes.tool.locked.rev}}
    agree: [pin, lock]
`

const flakeNix = `{
  description = "a flake";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-24.05";
  inputs.tool = {
    type = "github";
    owner = "example";
    repo = "tool";
    rev = "0123456789abcdef0123456789abcdef01234567";
  };
  outputs = { self, nixpkgs, tool }: { };
}
`

// flakeLock is a flake.lock that locks the tool input at rev.
func flakeLock(rev string) string {
	return `{"nodes": {"root": {"inputs": {"tool": "tool"}}, "tool": {"locked": {"owner": "example", "repo": "tool", "rev": "` + rev + `", "type": "github"}}}, "root": "root", "version": 7}` + "\n"
}

// errata runs the built plugin from the lock's pin in a repository,
// through its host, and the rule holds when flake.lock locked the rev
// flake.nix pins, and fails naming flake.nix's line when it did not.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"flake.nix": flakeNix, "flake.lock": flakeLock("0123456789abcdef0123456789abcdef01234567")}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"flake.nix": flakeNix, "flake.lock": flakeLock("fedcba9876543210fedcba9876543210fedcba98")}))
	if code != cli.ExitErrata || !strings.Contains(out, "flake.nix:8") || !strings.Contains(out, "0123456789abcdef") {
		t.Fatalf("exit %d, want 1 naming flake.nix:8 and the rev:\n%s", code, out)
	}
}

// A rev Nix computes is not literal, and the rule is unknown; a flake Nix
// refuses makes the rule unknown, with the plugin's message naming the
// file and the line. Planted break: inputWhy passing a rev that is no
// string.
func TestARevNixComputesMakesTheRuleUnknown(t *testing.T) {
	lock := flakeLock("0123456789abcdef0123456789abcdef01234567")
	computed := strings.Replace(flakeNix, `rev = "0123456789abcdef0123456789abcdef01234567";`, `rev = "0123456789abcdef" + "0123456789abcdef01234567";`, 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"flake.nix": computed, "flake.lock": lock}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "not literal") {
		t.Fatalf("exit %d, want 1 with the rule unknown on a value not literal:\n%s", code, out)
	}
	broken := strings.Replace(flakeNix, `repo = "tool";`, `repo = "tool"; repo = "x";`, 1)
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"flake.nix": broken, "flake.lock": lock}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "flake.nix:7: the attribute repo is already defined") {
		t.Fatalf("exit %d, want 1 with the rule unknown at flake.nix:7:\n%s", code, out)
	}
	typed := strings.Replace(flakeNix, `rev = "0123456789abcdef0123456789abcdef01234567";`, `rev = null;`, 1)
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"flake.nix": typed, "flake.lock": lock}))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "Nix may refuse the flake") {
		t.Fatalf("exit %d, want 1 with the rule unknown, as Nix may refuse the flake:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The host refuses both, so the plugin sees
// neither.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	lock := flakeLock("0123456789abcdef0123456789abcdef01234567")
	outside := filepath.Join(t.TempDir(), "flake.nix")
	plugintest.Write(t, outside, flakeNix, 0o644)
	text := strings.Replace(config, "file: flake.nix", "file: ../flake.nix", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "flake.lock": lock}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"flake.lock": lock})
	if err := os.Symlink(outside, filepath.Join(root, "flake.nix")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
