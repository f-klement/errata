package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/truenas"
	"github.com/f-klement/errata/internal/ext/truenas/truenastest"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// The plugin under test, built once for the tests as its release builds
// it, with the lock granting it the key's variable.
var plug = &plugintest.Plugin{Name: truenas.Name, Env: truenas.Env}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline). The
// plugin's read reaches the middleware over TLS, so its package imports
// net, crypto/tls and golang.org/x/net/websocket, and it cannot be held to
// plugin-is-offline: depguard's truenas-reads holds errata's package to an
// allow list, and this test holds what the plugin links, so a new way to
// open a file, start a program or use the network fails here until a
// person reads it and adds its row.
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// The fake's user and key, made up for the tests.
const (
	user = "errata"
	key  = "7-fakeKeyForTestsOnly0123456789abcdefghijklmnopqrstuvwxyzABCDEF"
)

// config is a rule that the host runs a release whose API the storage
// driver's login still supports, 25.10, over the fake m, under pin.
func config(m *truenastest.Middleware, pin string) string {
	return `checks:
  - id: truenas-release
    reason: the storage driver logs in with a method TrueNAS 25.10 still serves
    scope: live
    provider: truenas
    extract:
      release: {live: {provider: truenas, object: {host: '` + m.Host + `', user: ` + user + `, method: system.version, pin: '` + pin + `'}, read: {json: {path: $}}}}
    assert: release.all(r, r.startsWith('25.10.'))
`
}

// The acceptance's check: errata reads system.version from the fake
// middleware through the plugin, with the key from the variable the lock
// grants, and the rule holds on the release it wants and is false on
// another. Planted breaks: the lock's env left out, so the plugin's
// describe was refused; the result replied under a path with a leading /.
func TestTheRuleOverSystemVersionIsTrueOrFalseOnTheRelease(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	t.Setenv(truenas.KeyEnv, key)
	root := plug.Repo(t, map[string]string{"errata.yaml": config(m, m.Pin)})
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
		t.Fatalf("on 25.10.1: exit %d, want 0 with the rule run:\n%s", code, out)
	}
	m.Set("system.version", `"25.04.2"`)
	if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "truenas-release") || strings.Contains(out, "UNKNOWN") {
		t.Errorf("on 25.04.2: exit %d, want 1 with the rule false:\n%s", code, out)
	}
}

// A wrong key skips the rule, a certificate off the pin makes it unknown,
// and neither output holds the key, which the middleware echoes in its
// refusal as JSON escapes it, since it holds a quote. Planted break: the
// pin's mismatch replied as a gap. The key stays out while either of its
// guards holds, the login's gap or redact, and the truenas package's
// tests witness each alone.
func TestAWrongKeySkipsAndAPinMismatchIsUnknownAndNeitherShowsTheKey(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	m.EchoParams()
	wrong := key + `"x`
	t.Setenv(truenas.KeyEnv, wrong)
	root := plug.Repo(t, map[string]string{"errata.yaml": config(m, m.Pin)})
	code, out := plug.Check(t, root)
	if code != cli.ExitOK || !strings.Contains(out, "skipped truenas-release") || !strings.Contains(out, "refused the login of errata") || strings.Contains(out, key) {
		t.Errorf("a wrong key: exit %d, want 0 with the rule skipped and no key:\n%s", code, out)
	}
	t.Setenv(truenas.KeyEnv, key)
	other := "sha256:" + strings.Repeat("0", 64)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), config(m, other), 0o644)
	code, out = plug.Check(t, root)
	if code == cli.ExitOK || !strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "which is not the pin") || strings.Contains(out, key) {
		t.Errorf("a pin off the certificate: exit %d, want the rule unknown and no key:\n%s", code, out)
	}
}

// A method off the read list is refused when the config loads, naming the
// list, and no connection opens. Planted break: checkMethod taking any
// method.
func TestAMethodOffTheListIsRefusedAtLoad(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"system.version": `"25.10.1"`})
	t.Setenv(truenas.KeyEnv, key)
	root := plug.Repo(t, map[string]string{"errata.yaml": strings.Replace(config(m, m.Pin), "method: system.version", "method: system.reboot", 1)})
	code, out := plug.Check(t, root)
	if code != cli.ExitUsage || !strings.Contains(out, "plugin errata-ext-truenas "+plugintest.Version+" refuses the object") || !strings.Contains(out, "is not on errata-ext-truenas's list of read methods, which is "+strings.Join(truenas.Methods, ", ")) {
		t.Errorf("exit %d, want 2 naming the list:\n%s", code, out)
	}
	if got := m.Calls(); len(got) != 0 {
		t.Errorf("the fake was called with %q, want no call", got)
	}
}

// tunableConfig is a rule that the host sets vm.overcommit_memory to 1
// with a tunable that is enabled, over the fake m: the read asks
// tunable.query for that tunable alone, by a filter written as data.
func tunableConfig(m *truenastest.Middleware) string {
	return `checks:
  - id: overcommit-tunable
    reason: the node's kubelet needs vm.overcommit_memory at 1 on every boot
    scope: live
    provider: truenas
    extract:
      overcommit:
        live:
          provider: truenas
          object: {host: '` + m.Host + `', user: ` + user + `, method: tunable.query, pin: '` + m.Pin + `', filters: [[var, '=', vm.overcommit_memory]]}
          read: {json: {path: "$[?@.var == 'vm.overcommit_memory' && @.enabled == true].value"}}
    allow_empty: [overcommit]
    assert: overcommit == ['1']
`
}

// The acceptance's rule over tunable.query: it holds while the host has
// the tunable, and is false, not skipped or unknown, once the tunable is
// missing or disabled. The filter reaches the middleware as the method's
// params. Planted break: the filters left out of the params.
func TestTheRuleOverTunableQueryIsFalseWhenTheTunableIsMissing(t *testing.T) {
	m := truenastest.Start(t, user, key, map[string]string{"tunable.query": `[{"id":1,"type":"SYSCTL","var":"vm.overcommit_memory","value":"1","enabled":true,"comment":""}]`})
	t.Setenv(truenas.KeyEnv, key)
	root := plug.Repo(t, map[string]string{"errata.yaml": tunableConfig(m)})
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
		t.Fatalf("with the tunable: exit %d, want 0 with the rule run:\n%s", code, out)
	}
	if got := m.Params(); len(got) != 2 || got[1] != `[[["var","=","vm.overcommit_memory"]],{}]` {
		t.Errorf("the params sent = %q, want the filter as data", got)
	}
	for name, result := range map[string]string{
		"missing":  `[]`,
		"disabled": `[{"id":1,"type":"SYSCTL","var":"vm.overcommit_memory","value":"1","enabled":false,"comment":""}]`,
	} {
		m.Set("tunable.query", result)
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "overcommit-tunable") || strings.Contains(out, "UNKNOWN") || strings.Contains(out, "skipped overcommit") {
			t.Errorf("the tunable %s: exit %d, want 1 with the rule false:\n%s", name, code, out)
		}
	}
}

// runbook is the recovery runbook docs/reference.md gives, its rule
// pointed at the fake m.
func runbook(t *testing.T, m *truenastest.Middleware) string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "```yaml\n- id: nas-node-settings\n")
	block, _, closed := strings.Cut(rest, "```")
	if !ok || !closed {
		t.Fatal("docs/reference.md holds no runbook rule nas-node-settings")
	}
	block = strings.ReplaceAll(block, "nas1.example.org", "'"+m.Host+"'")
	block = strings.ReplaceAll(block, "'sha256:<64 hex digits>'", "'"+m.Pin+"'")
	return "checks:\n  - id: nas-node-settings\n" + regexp.MustCompile(`(?m)^(.)`).ReplaceAllString(block, "  $1")
}

// The host the runbook's rule holds on, as each method answers it.
var runbookHost = map[string]string{
	"tunable.query":            `[{"id":1,"type":"SYSCTL","var":"vm.overcommit_memory","value":"1","enabled":true,"comment":""}]`,
	"initshutdownscript.query": `[{"id":1,"type":"COMMAND","command":"modprobe br_netfilter overlay","script":"","when":"PREINIT","enabled":true,"timeout":10,"comment":""}]`,
	"cronjob.query":            `[{"id":1,"command":"/root/fan_control.sh","user":"root","enabled":true,"description":"","schedule":{"minute":"*","hour":"*","dom":"*","month":"*","dow":"*"}}]`,
	"sharing.nfs.query":        `[{"id":1,"path":"/mnt/tank/media","hosts":["192.0.2.11","192.0.2.12","192.0.2.13"],"networks":[],"enabled":true},{"id":2,"path":"/mnt/tank/books","hosts":["192.0.2.13","192.0.2.12","192.0.2.11"],"networks":[],"enabled":true}]`,
	"system.advanced.config":   `{"fqdn_syslog":false,"sysloglevel":"F_INFO","syslogservers":[{"host":"192.0.2.40:5140","transport":"UDP","tls_certificate":null}],"syslog_audit":false}`,
	"container.query":          `[{"id":1,"name":"node1","autostart":true,"devices":[{"id":1,"attributes":{"dtype":"FILESYSTEM","source":"/mnt/tank/k3s","target":"/var/lib/rancher"}},{"id":2,"attributes":{"dtype":"NIC","nic_attach":"br0","mac":null,"type":"VIRTIO","trust_guest_rx_filters":false}}]}]`,
}

// The reference's recovery runbook loads and holds over a host that keeps
// every setting, and is false, not unknown, when an update reverts any
// one of them: a share that lost a node, a cron job gone, a container
// that no longer starts on boot, its NIC or its bind mount moved. The
// device check asks for the node container by its name. Planted breaks:
// the filters left out of the params, which the runbook's methods are
// sent; the runbook's device check not tied to the node container.
func TestTheReferencesRunbookHoldsAndFailsOnEachRevert(t *testing.T) {
	m := truenastest.Start(t, user, key, maps.Clone(runbookHost))
	t.Setenv(truenas.KeyEnv, key)
	root := plug.Repo(t, map[string]string{"errata.yaml": runbook(t, m)})
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 1, skipped 0") {
		t.Fatalf("on a host that keeps every setting: exit %d, want 0:\n%s", code, out)
	}
	if got := m.Params(); !slices.Contains(got, `[[["type","=","SYSCTL"],["enabled","=",true]],{}]`) {
		t.Errorf("tunable.query was not sent the runbook's filters as data: %q", got)
	}
	if got := m.Params(); !slices.Contains(got, `[[["name","=","node1"]],{"select":["devices"]}]`) {
		t.Errorf("the device check did not ask for the node container by its name: %q", got)
	}
	for _, c := range []struct{ name, method, reverted string }{
		{"a share lost a node", "sharing.nfs.query", strings.Replace(runbookHost["sharing.nfs.query"], `"192.0.2.13","192.0.2.12"`, `"192.0.2.12"`, 1)},
		{"the cron job is gone", "cronjob.query", `[]`},
		{"autostart is off", "container.query", strings.Replace(runbookHost["container.query"], `"autostart":true`, `"autostart":false`, 1)},
		{"the pre-init task is gone", "initshutdownscript.query", `[]`},
		{"the NIC moved", "container.query", strings.Replace(runbookHost["container.query"], `"br0"`, `"eno1"`, 1)},
		{"the bind mount moved", "container.query", strings.Replace(runbookHost["container.query"], `"/mnt/tank/k3s"`, `"/mnt/tank/other"`, 1)},
	} {
		m.Set(c.method, c.reverted)
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "nas-node-settings") || strings.Contains(out, "UNKNOWN") {
			t.Errorf("%s: exit %d, want 1 with the rule false:\n%s", c.name, code, out)
		}
		m.Set(c.method, runbookHost[c.method])
	}
}
