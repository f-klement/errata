package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "firewall"}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// adminRule says the admin port, 8443, is accepted only from the listed
// networks: each rule that accepts it names its sources, all listed, and
// some rule does accept it, so a file that reads as no rules fails.
const adminRule = `checks:
  - id: admin-port-from-listed-networks
    reason: the admin console answers only the office and VPN networks
    scope: repo
    extract:
      fw: {firewall: {file: %s, format: %s}}
    assert: |
      fw.exists(r, r.kind == 'rule' && r.verdict == 'accept' && '8443' in r.dport) &&
      fw.filter(r, r.kind == 'rule' && r.verdict == 'accept' && '8443' in r.dport).all(r,
        size(r.saddr) > 0 && r.saddr.all(s, s in ['10.0.0.0/8', '198.51.100.0/24']))
`

// repo is plug.Repo with an errata.yaml of adminRule over file in format,
// unless files hold their own.
func repo(t *testing.T, file, format string, files map[string]string) string {
	t.Helper()
	all := map[string]string{"errata.yaml": fmt.Sprintf(adminRule, file, format)}
	maps.Copy(all, files)
	return plug.Repo(t, all)
}

// userRules is testdata/user.rules: ufw's user.rules as ufw 0.36.2 writes
// it (backend_iptables.py, _write_rules, at the default log level low),
// for the rules allow 8443/tcp from 10.0.0.0/8, allow 8443/tcp from
// anywhere, limit 22/tcp and allow in on eth0 53/udp from 198.51.100.0/24.
// iptables-restore 1.8.11 loads it.
func userRules(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "user.rules"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// anywhere is the tuple and the rule ufw writes for allow 8443/tcp from
// anywhere.
const anywhere = "\n### tuple ### allow tcp 8443 0.0.0.0/0 any 0.0.0.0/0 in\n-A ufw-user-input -p tcp --dport 8443 -j ACCEPT\n"

// The admin port rule is false on ufw's user.rules with an allow from
// anywhere, naming the rule's line, and holds once the allow is gone.
// Planted break: address dropping the source list, which read every rule
// as from anywhere.
func TestAnAllowFromAnywhereFailsTheAdminPortRule(t *testing.T) {
	rules := userRules(t)
	if !strings.Contains(rules, anywhere) {
		t.Fatal("testdata/user.rules holds no allow 8443/tcp from anywhere")
	}
	code, out := plug.Check(t, repo(t, "etc/ufw/user.rules", "iptables", map[string]string{"etc/ufw/user.rules": rules}))
	if code != cli.ExitErrata || !strings.Contains(out, "etc/ufw/user.rules:24") {
		t.Fatalf("exit %d, want 1 naming etc/ufw/user.rules:24, the allow from anywhere:\n%s", code, out)
	}
	code, out = plug.Check(t, repo(t, "etc/ufw/user.rules", "iptables", map[string]string{"etc/ufw/user.rules": strings.Replace(rules, anywhere, "", 1)}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0 once the allow from anywhere is gone:\n%s", code, out)
	}
}

// nftConf is an nftables.conf with the same rules as testdata/user.rules,
// the admin networks in a define.
const nftConf = `#!/usr/sbin/nft -f
flush ruleset
define admin_nets = { 10.0.0.0/8 }
table inet filter {
	chain input {
		type filter hook input priority filter; policy drop;
		ct state established,related accept
		ip saddr $admin_nets tcp dport 8443 accept
		tcp dport 8443 accept
		iifname "eth0" ip saddr 198.51.100.0/24 udp dport 53 accept
	}
}
`

// The same rule over an nftables config reads the same fields: it is
// false with tcp dport 8443 accept from anywhere, naming the line, and
// holds without it. Planted break: match reading ip saddr into daddr.
func TestTheSameRuleReadsAnNftablesConfig(t *testing.T) {
	code, out := plug.Check(t, repo(t, "etc/nftables.conf", "nftables", map[string]string{"etc/nftables.conf": nftConf}))
	if code != cli.ExitErrata || !strings.Contains(out, "etc/nftables.conf:9") {
		t.Fatalf("exit %d, want 1 naming etc/nftables.conf:9, the accept from anywhere:\n%s", code, out)
	}
	code, out = plug.Check(t, repo(t, "etc/nftables.conf", "nftables", map[string]string{"etc/nftables.conf": strings.Replace(nftConf, "\t\ttcp dport 8443 accept\n", "", 1)}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0 without the accept from anywhere:\n%s", code, out)
	}
}

// A define used in a rule gives the defined value, so the rule holds over
// a source named by $admin_nets; one defined outside the repository is not
// literal, so the rule is unknown rather than read as passing, whether the
// define is missing or comes from an include of a file outside. Planted
// break: define not storing its value. (substitute leaving the read
// resolved is witnessed by TestWhatTheFilesDoNotHoldIsNotLiteral: here the
// rule names the define itself, which element marks not literal anyway.)
func TestADefineGivesItsValueAndAnOutsideOneIsNotLiteral(t *testing.T) {
	only := strings.Replace(nftConf, "\t\ttcp dport 8443 accept\n", "", 1)
	code, out := plug.Check(t, repo(t, "etc/nftables.conf", "nftables", map[string]string{"etc/nftables.conf": only}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0 with the define's value read:\n%s", code, out)
	}
	for name, conf := range map[string]string{
		"a define the files lack":          strings.Replace(only, "define admin_nets = { 10.0.0.0/8 }\n", "", 1),
		"a define from an include outside": strings.Replace(only, "define admin_nets = { 10.0.0.0/8 }\n", "include \"/usr/share/site/admin.nft\"\n", 1),
	} {
		code, out := plug.Check(t, repo(t, "etc/nftables.conf", "nftables", map[string]string{"etc/nftables.conf": conf}))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") {
			t.Errorf("%s: exit %d, want 1 with the rule unknown:\n%s", name, code, out)
		}
	}
}
