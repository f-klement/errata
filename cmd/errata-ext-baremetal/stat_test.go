package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// statConfig holds the acceptance's rules over a path's metadata: the
// bouncer's config, which holds its API key, is mode 0600 and owned by
// root; the CSI node plugin's /etc/iscsi is a directory; the VPN
// sidecar's /dev/net/tun is a character device; and /etc/resolv.conf is a
// link to systemd-resolved's stub, which dangles while resolved is down.
const statConfig = `checks:
  - id: bouncer-key-private
    reason: the bouncer's config holds its API key, so root alone may read it
    scope: live
    provider: baremetal
    extract:
      mode: {live: {provider: baremetal, object: {host: admin@nas1, stat: /etc/crowdsec/bouncer.yaml}, read: {json: {path: mode}}}}
      owner: {live: {provider: baremetal, object: {host: admin@nas1, stat: /etc/crowdsec/bouncer.yaml}, read: {json: {path: user}}}}
    assert: mode == ['0600'] && owner == ['root']
  - id: iscsi-dir
    reason: the CSI node plugin does not start without /etc/iscsi
    scope: live
    provider: baremetal
    extract:
      iscsi: {live: {provider: baremetal, object: {host: admin@nas1, stat: /etc/iscsi, type: directory}, read: {json: {path: type}}}}
    assert: iscsi == ['directory']
  - id: tun-device
    reason: the VPN sidecar opens /dev/net/tun
    scope: live
    provider: baremetal
    extract:
      tun: {live: {provider: baremetal, object: {host: admin@nas1, stat: /dev/net/tun, type: char}, read: {json: {path: type}}}}
    assert: tun == ['char']
  - id: resolv-stub
    reason: resolv.conf points at systemd-resolved's stub
    scope: live
    provider: baremetal
    extract:
      resolv: {live: {provider: baremetal, object: {host: admin@nas1, stat: /etc/resolv.conf, type: link}, read: {json: {path: target}}}}
    assert: resolv == ['/run/systemd/resolve/stub-resolv.conf']
`

// statRepo is repo with config, and the fake ssh answering a stat of each
// path of stats with its stat line, and a stat of any other path with
// nothing there.
func statRepo(t *testing.T, config string, stats map[string]string) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	host(t, "", true)
	if err := os.RemoveAll(filepath.Join(fakeDir, "stat")); err != nil {
		t.Fatal(err)
	}
	for p, line := range stats {
		plugintest.Write(t, filepath.Join(fakeDir, "stat", p), line, 0o644)
	}
	return root
}

// The acceptance's rules on a path's metadata, through errata and the
// built plugin over the fake ssh, which answers as stat -c writes on the
// host: each holds where the bouncer's config is 0600 and root's, a
// directory, a character device and a dangling link are where the rules
// name them; the first is false where the config is 0644, and false where
// it is 0600 but owned by a user the host has no name for; the second is
// unknown where /etc/iscsi is a regular file. Planted breaks: the mode
// read from the hex as decimal; the type not compared, so a file passes
// for /etc/iscsi.
func TestTheRulesOnAModeAnOwnerAndATypeReadTheStat(t *testing.T) {
	good := map[string]string{
		"/etc/crowdsec/bouncer.yaml": "8180:0:0:root:root\n",
		"/etc/iscsi":                 "41ed:0:0:root:root\n",
		"/dev/net/tun":               "21b6:0:0:root:root\n",
		"/etc/resolv.conf":           "a1ff:0:0:root:root\n/run/systemd/resolve/stub-resolv.conf\n",
	}
	root := statRepo(t, statConfig, good)
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 4, skipped 0") {
		t.Fatalf("every path as the rules name it: exit %d, want 0 with the four rules run:\n%s", code, out)
	}
	for name, c := range map[string]struct {
		path, line, want string
		code             int
	}{
		"0644":     {"/etc/crowdsec/bouncer.yaml", "81a4:0:0:root:root\n", "bouncer-key-private", cli.ExitErrata},
		"unnamed":  {"/etc/crowdsec/bouncer.yaml", "8180:1001:0:UNKNOWN:root\n", "bouncer-key-private", cli.ExitErrata},
		"iscsi":    {"/etc/iscsi", "81a4:0:0:root:root\n", "/etc/iscsi on admin@nas1 is a file, not a directory", cli.ExitErrata},
		"relinked": {"/etc/resolv.conf", "a1ff:0:0:root:root\n/etc/resolv.conf.old\n", "resolv-stub", cli.ExitErrata},
	} {
		stats := map[string]string{}
		for p, line := range good {
			stats[p] = line
		}
		stats[c.path] = c.line
		root := statRepo(t, statConfig, stats)
		if code, out := plug.Check(t, root); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d naming %q:\n%s", name, code, c.code, c.want, out)
		}
	}
}

// On a host whose stat takes no -c, as FreeBSD's and macOS's do not, the
// rule that a file stays off the host reads exists over stat as
// errata-ext-baremetal v0.2.0 did: false where a regular file is there,
// true where nothing is. A rule over the mode is unknown there, naming the
// plugin as the cause, never a verdict over an empty mode: the plugin
// speaks protocol 7 with this errata, writes the mode empty and marks it.
// The fake ssh answers as the stat script does on such a host. Planted
// break: the marks left out of the reply, so the rule over the empty mode
// is false, not unknown.
func TestAHostWhoseStatTakesNoCKeepsExists(t *testing.T) {
	stray := map[string]string{"/etc/modprobe.d/stray.conf": "errata-baremetal:nostatfile\n"}
	if code, out := plug.Check(t, statRepo(t, config, stray)); code != cli.ExitErrata || !strings.Contains(out, "FALSE no-stray-conf") {
		t.Errorf("a stray file on a host with no stat -c: exit %d, want no-stray-conf false:\n%s", code, out)
	}
	if _, out := plug.Check(t, statRepo(t, config, nil)); strings.Contains(out, "no-stray-conf") || !strings.Contains(out, "ran 2, skipped 0") {
		t.Errorf("no stray file: want no-stray-conf to hold:\n%s", out)
	}
	key := map[string]string{"/etc/crowdsec/bouncer.yaml": "errata-baremetal:nostatfile\n"}
	if code, out := plug.Check(t, statRepo(t, statConfig, key)); code == cli.ExitOK || !strings.Contains(out, "UNKNOWN bouncer-key-private") || !strings.Contains(out, `extractor "mode" returned 1 not literal value`) || !strings.Contains(out, `"" at etc/crowdsec/bouncer.yaml:1: baremetal could not read it for sure`) {
		t.Errorf("a rule over the mode on a host with no stat -c: exit %d, want it unknown with the mode not literal:\n%s", code, out)
	}
}

// globConfig holds the acceptance's rule over a glob: the fan controller
// chip, it8613, has registered a hwmon device, which only the it87 driver
// does, so the fans are driven; each name is read with its path.
const globConfig = `checks:
  - id: fan-chip
    reason: the fans are driven only while the it87 driver has registered its chip
    scope: live
    provider: baremetal
    extract:
      chips: {live: {provider: baremetal, object: {host: admin@nas1, glob: /sys/class/hwmon/hwmon*/name, contents: true}, read: {regex: {pattern: '^(\S+)$'}}}}
    assert: by_file(chips)['sys/class/hwmon/hwmon2/name'] == ['it8613']
`

// hexOf is s as od -An -tx1 writes it, 16 bytes to a line.
func hexOf(s string) string {
	var b strings.Builder
	for i := range len(s) {
		fmt.Fprintf(&b, " %02x", s[i])
		if i%16 == 15 || i == len(s)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// hwmonAnswer is what the glob script writes for a fake /sys/class/hwmon
// whose devices hwmon0, hwmon1, ... are named names, in order, behind
// each match's path; with end the mark it ends on.
func hwmonAnswer(end string, names ...string) string {
	var out strings.Builder
	out.WriteString("errata-baremetal:glob\n")
	for i, name := range names {
		out.WriteString("errata-baremetal:path\n" + hexOf(fmt.Sprintf("/sys/class/hwmon/hwmon%d/name", i)) + "errata-baremetal:data\n" + hexOf(name+"\n"))
	}
	out.WriteString("errata-baremetal:" + end + "\n")
	return out.String()
}

// The acceptance's rule over a glob, through errata and the built plugin
// over the fake ssh, which answers as the glob script does over a fake
// /sys/class/hwmon: it holds where hwmon2's name is it8613, each name
// read under its own path, and is false where it8613 is hwmon1's; a glob
// past the bound on its count is unknown, never read over the matches
// before it. Planted breaks: each match replied under the pattern's path;
// toomany read as the end.
func TestTheRuleOnAGlobReadsEachMatchUnderItsPath(t *testing.T) {
	root := statRepo(t, globConfig, nil)
	for answer, c := range map[string]struct {
		code int
		want string
	}{
		hwmonAnswer("end", "acpitz", "nvme", "it8613"):                  {cli.ExitOK, "ran 1, skipped 0"},
		hwmonAnswer("end", "acpitz", "it8613", "nvme"):                  {cli.ExitErrata, "fan-chip"},
		hwmonAnswer("toomany", "acpitz", "nvme", "it8613", "drivetemp"): {cli.ExitErrata, "glob /sys/class/hwmon/hwmon*/name on admin@nas1 matches more than 256 paths"},
	} {
		plugintest.Write(t, filepath.Join(fakeDir, "glob"), answer, 0o644)
		if code, out := plug.Check(t, root); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("exit %d, want %d naming %q:\n%s", code, c.code, c.want, out)
		}
	}
}
