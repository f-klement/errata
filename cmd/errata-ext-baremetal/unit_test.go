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

// unitConfig reads the four properties the acceptance names of k3s.service
// with ini, as systemctl show writes them, and holds each to the values
// of the host the rule is for: STATE, FILESTATE, the count of ExecStart
// lines and the argv of the last, ENV. gone.service, which the fake shows
// as not-found, is false for exists. Every object names the four, as the
// fake ssh serves the same lines whatever the object asks.
const unitConfig = `checks:
  - id: k3s-unit
    reason: the NAS runs k3s as its role sets it up
    scope: live
    provider: baremetal
    extract:
      state: {live: {provider: baremetal, object: {host: admin@nas1, unit: k3s.service, properties: [ActiveState, UnitFileState, ExecStart, Environment]}, read: {ini: {key: ActiveState}}}}
      filestate: {live: {provider: baremetal, object: {host: admin@nas1, unit: k3s.service, properties: [ActiveState, UnitFileState, ExecStart, Environment]}, read: {ini: {key: UnitFileState}}}}
      exec: {live: {provider: baremetal, object: {host: admin@nas1, unit: k3s.service, properties: [ActiveState, UnitFileState, ExecStart, Environment]}, read: {ini: {key: ExecStart}}}}
      env: {live: {provider: baremetal, object: {host: admin@nas1, unit: k3s.service, properties: [ActiveState, UnitFileState, ExecStart, Environment]}, read: {ini: {key: Environment}}}}
    assert: state == ['STATE'] && filestate == ['FILESTATE'] && size(exec) == EXECS && exec[EXECS - 1].contains('argv[]=ARGV ;') && env == [r'ENV']
  - id: no-legacy-unit
    reason: the old agent's unit stays off the NAS
    scope: live
    provider: baremetal
    extract:
      gone: {live: {provider: baremetal, object: {host: admin@nas1, unit: gone.service, properties: [ActiveState, UnitFileState, ExecStart, Environment]}, read: {exists: {}}}}
    assert: gone == ['false']
`

// unitRepo is repo with unitConfig for the host the fixture show was
// captured on, its values filled in, and the fake ssh serving show for
// k3s.service and systemd 252's not-found unit for gone.service. A file
// under 252/ is a capture that ends with the command's status, rc=0, which
// is not systemctl's and is cut.
func unitRepo(t *testing.T, show string, values ...string) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), strings.NewReplacer(values...).Replace(unitConfig), 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	host(t, "", true)
	for name, file := range map[string]string{"unit": show, "gone": "252/nothere.props.txt"} {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/show", file))
		if err != nil {
			t.Fatal(err)
		}
		plugintest.Write(t, filepath.Join(fakeDir, name), strings.TrimSuffix(string(data), "rc=0\n"), 0o644)
	}
	return root
}

// The acceptance's properties, ActiveState, UnitFileState, ExecStart and
// Environment, read with ini from systemctl show of systemd 252 and 257
// as captured (TestSystemctlShowOf252And257IsReadAsWritten in
// internal/ext/baremetal names the units): each value as systemctl wrote
// it, every ExecStart line, Environment's quoted words whole, an empty
// Environment as the empty value, and a unit systemctl reports not-found
// false for exists. The rule for one host is false on the other's output. Planted
// break: the unit's lines replied under a path ending in .service, which
// ini reads in its systemd dialect and refuses without a section.
func TestAUnitsPropertiesReadWithIniFromSystemd252And257(t *testing.T) {
	hosts := map[string][]string{
		"252/probe.props.txt": {"STATE", "active", "FILESTATE", "enabled", "EXECS", "1", "ARGV", "/bin/sleep 600", "ENV", `A=1 "B=two words" C=3`},
		"252/fails.props.txt": {"STATE", "failed", "FILESTATE", "static", "EXECS", "1", "ARGV", "/bin/false", "ENV", ``},
		"257-oneshot.txt":     {"STATE", "active", "FILESTATE", "transient", "EXECS", "2", "ARGV", "/bin/true three", "ENV", `"A=b c" D=e "Q=x\\y"`},
	}
	for show, values := range hosts {
		root := unitRepo(t, show, values...)
		if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 2, skipped 0") {
			t.Errorf("%s: exit %d, want 0 with both rules run:\n%s", show, code, out)
		}
	}
	root := unitRepo(t, "257-oneshot.txt", hosts["252/probe.props.txt"]...)
	if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "k3s-unit") || strings.Contains(out, "UNKNOWN") {
		t.Errorf("the 252 host's rule on 257's output: exit %d, want 1 with the rule false:\n%s", code, out)
	}
}
