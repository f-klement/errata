package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// shadowCheck is a rule that reads /etc/shadow on the host through sudo:
// root's password stays locked.
const shadowCheck = `  - id: root-locked
    reason: root on the NAS logs in by key alone, so its password stays locked
    scope: live
    provider: baremetal
    extract:
      root: {live: {provider: baremetal, object: {host: admin@nas1, file: /etc/shadow, sudo: true}, read: {regex: {pattern: '(?m)^root:([^:]*):'}}}}
    assert: root == ['!*']
`

// sudoRecord runs errata plugin sudo in root with flags, as a user runs
// it, and returns its exit status and what it wrote.
func sudoRecord(t *testing.T, root string, flags ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), append([]string{"plugin", "sudo", "--root", root}, flags...), &out, &out)
	return code, out.String()
}

// The acceptance's run: an entry that reads /etc/shadow with sudo: true
// is refused while errata.lock does not record the path, with the path
// and the command that records it, and ssh never runs for it; errata
// plugin sudo adds the path to the lock beside the plugin's pin, and the
// rule then reads the file through sudo; with the entry gone from the
// config, the same command drops the path. Planted breaks: ReadFiles not
// asking rootRecorded; RecordSudo keeping a path no entry reads; Format
// leaving out the sudo lines.
func TestASudoPathRunsOnlyOnceTheLockRecordsIt(t *testing.T) {
	root := plug.Repo(t, nil)
	host(t, "acpi_enforce_resources=lax\n", true)
	plugintest.Write(t, filepath.Join(fakeDir, "shadow"), "root:!*:20000:0:99999:7:::\n", 0o644)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), config+shadowCheck, 0o644)
	code, out := plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "would read /etc/shadow as root") || !strings.Contains(out, "errata plugin sudo records every path the config reads as root") {
		t.Fatalf("an unrecorded sudo path: exit %d, want 1 with the rule refused:\n%s", code, out)
	}
	for _, args := range runs(t) {
		if strings.HasSuffix(args[len(args)-1], " sh 'sudo' '/etc/shadow'") {
			t.Errorf("ssh ran for an unrecorded sudo path: %q", args)
		}
	}
	lock := filepath.Join(root, plugin.LockFile)
	pin := lockText(t, lock)
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal reads /etc/shadow as root: recorded\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo /etc/shadow\n" {
		t.Errorf("the lock after errata plugin sudo:\n%s", got)
	}
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 3, skipped 0") {
		t.Errorf("a recorded sudo path: exit %d, want 0 with the rule run:\n%s", code, out)
	}
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal no longer reads /etc/shadow as root: dropped\n" {
		t.Errorf("errata plugin sudo, the entry gone: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin {
		t.Errorf("the lock after the entry went:\n%s", got)
	}
}

// gshadowConfig is a second config, such as a repository keeps for its
// hosts beside errata.yaml, whose one rule reads /etc/gshadow as root.
const gshadowConfig = `checks:
  - id: gshadow-locked
    reason: no group on the NAS has a password
    scope: live
    provider: baremetal
    extract:
      groups: {live: {provider: baremetal, object: {host: admin@nas1, file: /etc/gshadow, sudo: true}, read: {regex: {pattern: '(?m)^[^:]*:([^:]*):'}}}}
    assert: groups.all(g, g in ['!', '*', '!*'])
`

// errata plugin sudo --check fails naming each difference between the
// lock and the configs, in either direction, and changes nothing; given
// --config twice, errata plugin sudo records both configs' paths, and
// --check over both then passes, while --check over one of them names the
// other's path as one no entry reads (owner, 2026-12-07). Planted breaks:
// --check writing the lock; --check exiting 0 on a difference; the second
// --config replacing the first.
func TestPluginSudoCheckFailsOnDriftAndRecordsTheUnionOfConfigs(t *testing.T) {
	root := plug.Repo(t, nil)
	main, hosts := filepath.Join(root, "errata.yaml"), filepath.Join(root, "hosts.yaml")
	plugintest.Write(t, main, config+shadowCheck, 0o644)
	plugintest.Write(t, hosts, gshadowConfig, 0o644)
	lock := filepath.Join(root, plugin.LockFile)
	pin := lockText(t, lock)
	both := []string{"--config", main, "--config", hosts}
	code, out := sudoRecord(t, root, append([]string{"--check"}, both...)...)
	if want := "errata-ext-baremetal reads /etc/gshadow as root, and errata.lock does not record it\nerrata-ext-baremetal reads /etc/shadow as root, and errata.lock does not record it\nerrata plugin sudo records the configs' paths; commit the lock it writes\n"; code != cli.ExitErrata || out != want {
		t.Fatalf("--check before recording: exit %d, want 1:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin {
		t.Fatalf("--check wrote the lock:\n%s", got)
	}
	if code, out := sudoRecord(t, root, both...); code != cli.ExitOK || out != "errata-ext-baremetal reads /etc/gshadow as root: recorded\nerrata-ext-baremetal reads /etc/shadow as root: recorded\n" {
		t.Fatalf("errata plugin sudo over two configs: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo /etc/gshadow\nbaremetal sudo /etc/shadow\n" {
		t.Errorf("the lock after recording two configs:\n%s", got)
	}
	if code, out := sudoRecord(t, root, append([]string{"--check"}, both...)...); code != cli.ExitOK || out != "errata.lock records every path the configs read as root, and no other\n" {
		t.Errorf("--check after recording: exit %d, want 0:\n%s", code, out)
	}
	if code, out := sudoRecord(t, root, "--check", "--config", main); code != cli.ExitErrata || !strings.HasPrefix(out, "errata.lock records /etc/gshadow for errata-ext-baremetal, and no entry reads it as root\n") {
		t.Errorf("--check over one config: exit %d, want 1 naming /etc/gshadow:\n%s", code, out)
	}
}

// lockText is the text of the lock at path.
func lockText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
