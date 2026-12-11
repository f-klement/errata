package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
)

// fakeRepo is a repository with each config of configs, by file name, and
// the fake plugin of package plugin's tests vendored and pinned under each
// of names, which chooses how it describes itself.
func fakeRepo(t *testing.T, configs map[string]string, names ...string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../plugin/testdata/fake").CombinedOutput(); err != nil {
		t.Fatalf("building the fake plugin: %v\n%s", err, out)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(data)
	sum := hex.EncodeToString(s[:])
	var lock strings.Builder
	for _, name := range names {
		path := plugin.BuildPath(filepath.Join(root, plugin.VendorDir), name, "0.1.0", plugin.Platform(), sum)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
		lock.WriteString(name + " 0.1.0 " + plugin.Platform() + " sha256:" + sum + "\n")
	}
	configs[plugin.LockFile] = lock.String()
	for name, body := range configs {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// hostCheck is a config of one live rule of provider over the objects of
// entries, each read with ini.
func hostCheck(provider string, objects ...string) string {
	var text strings.Builder
	text.WriteString("checks:\n  - id: host\n    reason: r\n    scope: live\n    provider: " + provider + "\n    extract:\n")
	var names []string
	for i, o := range objects {
		name := string(rune('a' + i))
		names = append(names, name)
		text.WriteString("      " + name + ": {live: {provider: " + provider + ", object: " + o + ", read: {ini: {key: k}}}}\n")
	}
	return text.String() + "    agree: [" + strings.Join(names, ", ") + "]\n"
}

// RootReads are the paths each provider plugin declared in its spec
// reply at load, sorted and each once, by plugin. A config that does not
// load is an error: one with a plugin of protocol 2, which no spec request
// asks, a provider that is no string, an unquoted YAML 1.1 bool, or an
// object the plugin refuses. So is a plugin errata could not ask: one
// whose spec request failed, or one the lock does not pin. None of them
// reads as a config that reads nothing as root. Planted breaks: RootReads
// dropping the load's error; RootReads reading RootPaths' error as no
// path.
func TestRootReadsAreThePathsEachPluginDeclares(t *testing.T) {
	root := fakeRepo(t, map[string]string{
		"four.yaml": hostCheck("metal4",
			"{host: a, file: /etc/x, root: [/etc/shadow, /etc/gshadow]}",
			"{host: b, file: /etc/y, root: [/etc/shadow]}",
			"{host: c, file: /etc/z}"),
		"two.yaml":    hostCheck("baremetal", "{host: a, file: /etc/x}"),
		"seven.yaml":  "checks:\n  - id: host\n    reason: r\n    scope: live\n    provider: metal4\n    extract:\n      a: {live: {provider: 7, object: {host: a, file: /etc/x}, read: {ini: {key: k}}}}\n    agree: [a]\n",
		"no.yaml":     hostCheck("metal4", "{host: a, file: /etc/x, sudo: no}"),
		"refuse.yaml": hostCheck("metal4", "{host: a, file: /etc/x, refuse: no-such-file}"),
		"failed.yaml": hostCheck("metal4", "{host: a, file: /etc/x, spec: fail}"),
		"ghost.yaml":  hostCheck("ghost", "{host: a, file: /etc/x}"),
	}, "metal4", "baremetal")
	got, err := RootReads(t.Context(), root, filepath.Join(root, "four.yaml"))
	if want := map[string][]string{"metal4": {"/etc/gshadow", "/etc/shadow"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("RootReads = %q, %v; want %q", got, err, want)
	}
	for file, want := range map[string]string{
		"two.yaml":    "plugin errata-ext-baremetal 0.1.0 speaks protocol 2",
		"seven.yaml":  "provider",
		"no.yaml":     "YAML 1.1",
		"refuse.yaml": "refuses the object",
		"failed.yaml": "plugin errata-ext-metal4 0.1.0 cannot say which paths its reads read as root",
		"ghost.yaml":  "plugin errata-ext-ghost cannot say which paths its reads read as root",
	} {
		if got, err := RootReads(t.Context(), root, filepath.Join(root, file)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("RootReads of %s = %q, %v; want an error naming %q", file, got, err, want)
		}
	}
}

// A live entry's hosts load as a list or as from, and the load asks the
// provider about its object once for each listed host; hosts from an
// extractor are asked about when the rule runs. A host that is no string
// does not load. Planted breaks: the object without its hosts asked once;
// Hosts' own decode bypassed.
func TestALiveEntrysHostsLoadAndEachListedHostIsAsked(t *testing.T) {
	log := filepath.Join(t.TempDir(), "metal4")
	entry := func(hosts string) string {
		return "checks:\n  - id: fleet\n    reason: r\n    scope: live\n    provider: metal4\n    extract:\n" +
			"      nodes: {yaml: {file: inventory.yaml, path: 'hosts[*]'}}\n" +
			"      a: {live: {provider: metal4, hosts: " + hosts + ", object: {file: /etc/x, root: [/etc/shadow], log: " + quoteJSON(log) + "}, read: {ini: {key: k}}}}\n" +
			"    assert: size(by_host(a)) == size(nodes)\n"
	}
	root := fakeRepo(t, map[string]string{
		"listed.yaml":    entry("[web1, web2]"),
		"from.yaml":      entry("{from: nodes}"),
		"number.yaml":    entry("[web1, 5]"),
		"inventory.yaml": "hosts: [web1, web2]\n",
	}, "metal4")
	got, err := RootReads(t.Context(), root, filepath.Join(root, "listed.yaml"))
	if want := map[string][]string{"metal4": {"/etc/shadow"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("RootReads of a list = %q, %v; want %q", got, err, want)
	}
	if data, err := os.ReadFile(log); err != nil || string(data) != "ini ini \n" {
		t.Errorf("the spec request of a list: %q, %v; want one entry for each host", data, err)
	}
	if got, err := RootReads(t.Context(), root, filepath.Join(root, "from.yaml")); err != nil || len(got) != 0 {
		t.Errorf("RootReads of hosts from nodes = %q, %v; want no root path asked at load", got, err)
	}
	if _, err := RootReads(t.Context(), root, filepath.Join(root, "number.yaml")); err == nil || !strings.Contains(err.Error(), "hosts[1] is 5, not a string; write it quoted") {
		t.Errorf("a host that is a number: %v", err)
	}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
