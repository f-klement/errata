package main

import (
	"path/filepath"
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
	if code != cli.ExitUsage || !strings.Contains(out, "plugin errata-ext-truenas "+plugintest.Version+" refuses the object") || !strings.Contains(out, "is not on errata-ext-truenas's list of read methods, which is system.version") {
		t.Errorf("exit %d, want 2 naming the list:\n%s", code, out)
	}
	if got := m.Calls(); len(got) != 0 {
		t.Errorf("the fake was called with %q, want no call", got)
	}
}
