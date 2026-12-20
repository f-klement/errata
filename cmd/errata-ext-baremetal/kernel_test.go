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

// kernelConfig holds the two rules the acceptance names: / is mounted
// shared, which a Kubernetes node in a system container needs for the CSI
// node plugin and every bidirectional mount, and something listens on
// TCP port 2222, the port the firewall opens for sshd. Each reads the
// plugin's JSON with the core json reader, as records.
const kernelConfig = `checks:
  - id: root-shared
    reason: the CSI node plugin needs / mounted rshared
    scope: live
    provider: baremetal
    extract:
      mounts: {live: {provider: baremetal, object: {host: admin@nas1, kernel: mounts}, read: {json: {path: 'mounts[*]', as: record, fields: {mount_point: mount_point, propagation: propagation}}}}}
    assert: mounts.exists(m, m.mount_point == '/' && 'shared' in m.propagation)
  - id: sshd-listens
    reason: the firewall opens 2222 for sshd, and socket activation may listen elsewhere
    scope: live
    provider: baremetal
    extract:
      sockets: {live: {provider: baremetal, object: {host: admin@nas1, kernel: listening}, read: {json: {path: 'sockets[*]', as: record, fields: {protocol: protocol, port: port}}}}}
    assert: sockets.exists(s, s.protocol == 'tcp' && s.port == '2222')
`

// The headers of the kernel's socket tables, as Linux 6.12 writes them.
const (
	tcpHead  = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	tcp6Head = "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	udpHead  = "   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n"
	rest     = " 00000000:00000000 00:00000000 00000000     0        0 21436 1 0000000000000000 100 0 0 10 0\n"
)

// sockets is what the plugin's script writes on a little-endian host for
// the four tables, each holding the socket lines given after its header.
func sockets(tcp, tcp6, udp, udp6 string) string {
	return "errata-baremetal:order 4241\n" +
		"errata-baremetal:table tcp\n" + tcpHead + tcp +
		"errata-baremetal:table tcp6\n" + tcp6Head + tcp6 +
		"errata-baremetal:table udp\n" + udpHead + udp +
		"errata-baremetal:table udp6\n" + udpHead + udp6
}

// kernelRepo is repo with kernelConfig, the fake ssh serving mountinfo,
// a fixture of the plugin's tests, as init's mount table, or none the ssh
// user may read when mountinfo is empty, and tables as the socket tables.
func kernelRepo(t *testing.T, mountinfo, tables string) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), kernelConfig, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	host(t, "", true)
	if err := os.Remove(filepath.Join(fakeDir, "mountinfo")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if mountinfo != "" {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/mountinfo", mountinfo))
		if err != nil {
			t.Fatal(err)
		}
		plugintest.Write(t, filepath.Join(fakeDir, "mountinfo"), string(data), 0o644)
	}
	plugintest.Write(t, filepath.Join(fakeDir, "listening"), tables, 0o644)
	return root
}

// The acceptance's rules, through errata and the built plugin over the
// fake ssh: / shared holds on a mountinfo where / carries shared:1 and is
// false on one where it carries no tag, private; something listens on TCP
// port 2222 holds when the IPv4 table, or the IPv6 table alone, has a
// socket on 08AE in state 0A, and is false when 2222 is only a
// connection's port, or a UDP socket's. Planted breaks: a mount with no
// tag read as shared; the port read as decimal digits of its hex; a TCP
// socket in any state read as listening.
func TestTheRulesOnMountsAndListeningSocketsReadTheKernelTables(t *testing.T) {
	listen4 := "   0: 00000000:08AE 00000000:0000 0A" + rest
	listen6 := "   0: B80D0120000000000000000001000000:08AE 00000000000000000000000000000000:0000 0A" + rest
	connected := "   1: 0A6433C6:08AE 0B6433C6:D431 01" + rest
	udp := "  2: 00000000:08AE 00000000:0000 07" + rest
	for _, c := range []struct {
		name, mountinfo, tables string
		falseIDs                []string
	}{
		{"/ shared, 2222 on IPv4", "shared-root.txt", sockets(listen4+connected, "", udp, ""), nil},
		{"/ shared, 2222 on IPv6 alone", "shared-root.txt", sockets(connected, listen6, "", ""), nil},
		{"/ private, 2222 only a connection's and UDP's", "private-root.txt", sockets(connected, "", udp, ""), []string{"root-shared", "sshd-listens"}},
	} {
		root := kernelRepo(t, c.mountinfo, c.tables)
		code, out := plug.Check(t, root)
		want := cli.ExitOK
		if c.falseIDs != nil {
			want = cli.ExitErrata
		}
		if code != want || !strings.Contains(out, "ran 2, skipped 0") || strings.Contains(out, "UNKNOWN") {
			t.Errorf("%s: exit %d, want %d with both rules run:\n%s", c.name, code, want, out)
		}
		for _, id := range c.falseIDs {
			if !strings.Contains(out, id) {
				t.Errorf("%s: the output does not name %s false:\n%s", c.name, id, out)
			}
		}
	}
}

// Where the ssh user may not read init's mount table, errata skips the
// rule over it and names /proc/1/mountinfo, as for a file the ssh user may
// not read, and runs the rule over the sockets. Planted break: the hidden
// mark replied as the session's table.
func TestAnUnreadableInitMountTableSkipsTheRule(t *testing.T) {
	listen4 := "   0: 00000000:08AE 00000000:0000 0A" + rest
	udp6 := "  0: 00000000000000000000000000000000:14E9 00000000000000000000000000000000:0000 07" + rest
	root := kernelRepo(t, "", sockets(listen4, "", "", udp6))
	code, out := plug.Check(t, root)
	if code != cli.ExitOK || !strings.Contains(out, "skipped root-shared") || !strings.Contains(out, "the ssh user on admin@nas1 may not read /proc/1/mountinfo") || !strings.Contains(out, "ran 1, skipped 1") {
		t.Errorf("exit %d, want 0 with root-shared skipped and named:\n%s", code, out)
	}
}
