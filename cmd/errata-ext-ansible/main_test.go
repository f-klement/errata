package main

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "ansible", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds two rules: every web host deploys the version the chart
// pins, and the role the requirements file pins is the one the lock
// names.
const config = `checks:
  - id: app-version
    reason: every web host deploys the version the chart ships
    scope: repo
    extract:
      hosts: {ansible: {file: inventories/prod/hosts.ini, group: web, variable: app_version, playbook_dir: playbooks}}
      chart: {yaml: {file: chart.yaml, path: appVersion}}
    agree: [hosts, chart]
  - id: nginx-role
    reason: the role ansible-galaxy installs is the one the lock names
    scope: repo
    extract:
      role: {ansible: {file: requirements.yml, role: nginx, key: version}}
      locked: {yaml: {file: lock.yaml, path: nginx}}
    agree: [role, locked]
`

// repo is a repository whose web hosts take app_version 1.2.3 from the
// web group's group_vars, but for web2, whose host_vars beside the
// playbooks set it again.
var repo = map[string]string{
	"inventories/prod/hosts.ini":               "[web]\nweb[1:2].example.org\n\n[db]\ndb1.example.org\n\n[prod:children]\nweb\ndb\n",
	"inventories/prod/group_vars/all.yml":      "app_version: 0.0.0\n",
	"inventories/prod/group_vars/web.yml":      "app_version: 1.2.3\n",
	"playbooks/host_vars/web2.example.org.yml": "app_version: 1.2.3\n",
	"requirements.yml":                         "roles:\n  - src: https://github.com/example/nginx\n    version: v2.0.1\n",
	"chart.yaml":                               "appVersion: 1.2.3\n",
	"lock.yaml":                                "nginx: v2.0.1\n",
}

// with is repo with the files given replacing theirs.
func with(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range repo {
		out[name] = text
	}
	for name, text := range files {
		out[name] = text
	}
	return out
}

// errata runs the built plugin from the lock's pin in a repository: the
// rules hold, and a host whose host_vars beside the playbooks set another
// version fails the rule naming that file and line. Planted break:
// Version left at its default, which the lock's 0.1.0 refused.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	if code, out := plug.Check(t, plug.Repo(t, with(nil))); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out := plug.Check(t, plug.Repo(t, with(map[string]string{"playbooks/host_vars/web2.example.org.yml": "app_version: 1.2.4\n"})))
	if code != cli.ExitErrata || !strings.Contains(out, "playbooks/host_vars/web2.example.org.yml:1") || !strings.Contains(out, "1.2.4") {
		t.Fatalf("exit %d, want 1 naming the host_vars file and 1.2.4:\n%s", code, out)
	}
}

// What ansible decides when it runs makes the rule unknown, with the
// reason: a template, a vaulted group_vars file, a group_vars directory,
// which errata's search does not list. Planted break: find taking an
// opaque layer for no value, which held the rule on the inventory's
// all.
func TestWhatAnsibleDecidesMakesTheRuleUnknown(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		why   string
	}{
		"template": {map[string]string{"inventories/prod/group_vars/web.yml": "app_version: \"{{ release }}\"\n"}, "not literal value"},
		"vault":    {map[string]string{"inventories/prod/group_vars/web.yml": "$ANSIBLE_VAULT;1.1;AES256\n6162\n"}, "encrypted with ansible-vault"},
		"directory": {map[string]string{
			"inventories/prod/group_vars/web.yml":      "",
			"inventories/prod/group_vars/web/main.yml": "app_version: 1.2.3\n",
		}, "group_vars/web: is a directory"},
	} {
		code, out := plug.Check(t, plug.Repo(t, with(c.files)))
		if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN app-version") || !strings.Contains(out, "0 errata, 1 unknown") || !strings.Contains(out, c.why) {
			t.Errorf("%s: exit %d, want 1 with the rule unknown, saying %q:\n%s", name, code, c.why, out)
		}
	}
}
