package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// zfsConfig holds a rule for each OpenZFS read of #374, each run as the
// ssh user, who needs no root to ask: every pool is imported and none is
// unhealthy, and the boot dataset is read only by a setting of its own,
// which no change to a parent can take back.
const zfsConfig = `checks:
  - id: pools-healthy
    reason: every pool is imported and zpool reports none unhealthy
    scope: live
    provider: baremetal
    extract:
      imported: {live: {provider: baremetal, object: {host: admin@nas1, zpool: status}, read: {json: {path: imported}}}}
      unhealthy: {live: {provider: baremetal, object: {host: admin@nas1, zpool: status}, read: {json: {path: 'unhealthy[*].name'}}}}
    allow_empty: [unhealthy]
    assert: imported == ['true'] && unhealthy == []
  - id: boot-readonly
    reason: the boot dataset is read only by its own setting, which no parent can take back
    scope: live
    provider: baremetal
    extract:
      readonly: {live: {provider: baremetal, object: {host: admin@nas1, zfs: {dataset: rpool/ROOT/debian, property: readonly}}, read: {json: {path: value}}}}
      source: {live: {provider: baremetal, object: {host: admin@nas1, zfs: {dataset: rpool/ROOT/debian, property: readonly}}, read: {json: {path: source}}}}
    assert: readonly == ['on'] && source == ['local']
`

// zfsRepo is repo with zfsConfig, and the fake ssh serving each program's
// fixture from internal/ext/baremetal/testdata/tool (serveZfs).
func zfsRepo(t *testing.T) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), zfsConfig, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	return root
}

// serveZfs has the fake ssh serve zpool's answer zpool, with stderr on
// its stderr, and zfs's answer zfs: each the fixture of that name in
// testdata/tool where it ends in .txt, else the text as given.
func serveZfs(t *testing.T, zpool, stderr, zfs string) {
	t.Helper()
	host(t, "", true)
	for program, text := range map[string]string{"zpool": zpool, "zfs": zfs} {
		if strings.HasSuffix(text, ".txt") {
			data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/tool", text))
			if err != nil {
				t.Fatal(err)
			}
			text = string(data)
		}
		plugintest.Write(t, filepath.Join(fakeDir, program), text, 0o644)
	}
	plugintest.Write(t, filepath.Join(fakeDir, "zpool.err"), stderr, 0o644)
}

// The acceptance's runs: each rule holds on its fixture as recorded, run
// as the ssh user with no sudo and no line in errata.lock, and is false,
// not unknown, with its break planted: a pool zpool reports, DEGRADED or
// ONLINE with data errors; no pool imported, which zpool status -x says
// on stderr alone and which must not pass as all pools healthy; the boot
// dataset writable; and read only by a value it inherits. Planted breaks:
// no pools available read as imported; an inherited value read as local;
// an unhealthy pool not read; zpool and zfs run in mode user, so the ssh
// user who is not root skips them.
func TestEachZfsRuleRunsAsTheUserAndIsFalseOnItsBreak(t *testing.T) {
	root := zfsRepo(t)
	serveZfs(t, "zpool-status-x-healthy.txt", "", "zfs-get-readonly.txt")
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 2, skipped 0") {
		t.Fatalf("the fixtures as recorded: exit %d, want 0 with the two rules run:\n%s", code, out)
	}
	for _, c := range []struct {
		id, zpool, stderr, zfs string
	}{
		{"pools-healthy", "zpool-status-x-unhealthy.txt", "", "zfs-get-readonly.txt"},
		{"pools-healthy", "", "no pools available\n", "zfs-get-readonly.txt"},
		{"boot-readonly", "zpool-status-x-healthy.txt", "", "rpool/ROOT/debian\treadonly\toff\tdefault\n"},
		{"boot-readonly", "zpool-status-x-healthy.txt", "", "rpool/ROOT/debian\treadonly\ton\tinherited from rpool/ROOT\n"},
	} {
		serveZfs(t, c.zpool, c.stderr, c.zfs)
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, c.id) || strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "ran 2, skipped 0") {
			t.Errorf("%s on zpool %q, %q and zfs %q: exit %d, want 1 with the rule false:\n%s", c.id, c.zpool, c.stderr, c.zfs, code, out)
		}
	}
}
