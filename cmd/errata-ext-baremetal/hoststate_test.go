package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// hostStateConfig holds a rule for each tool read of #375, and for a unit
// of the ssh user's own manager: no service holds a library an upgrade
// replaced and the running kernel is the one installed (needrestart, as
// root); the journal holds no boot the maintenance log does not (journal,
// as root); the manager is configured to pet the hardware watchdog, has
// opened it and has pinged it (systemd); an offload
// a driver bug needs off stays off (ethtool); and a user's sync service
// starts with that user's manager (unit with user).
const hostStateConfig = `checks:
  - id: no-stale-libraries
    reason: no service still holds a library an upgrade replaced, and the running kernel is the one installed
    scope: live
    provider: baremetal
    extract:
      services: {live: {provider: baremetal, object: {host: admin@nas1, needrestart: services, sudo: true}, read: {regex: {pattern: '^NEEDRESTART-SVC: (.+)$'}}}}
      kernel: {live: {provider: baremetal, object: {host: admin@nas1, needrestart: services, sudo: true}, read: {regex: {pattern: '^NEEDRESTART-KSTA: (\d+)$'}}}}
    allow_empty: [services]
    assert: services == [] && kernel == ['1']
  - id: no-unseen-reboot
    reason: the host has booted only the times the maintenance log records
    scope: live
    provider: baremetal
    extract:
      boots: {live: {provider: baremetal, object: {host: admin@nas1, journal: boots, sudo: true}, read: {json: {path: '[*].boot_id'}}}}
    assert: boots.all(b, b in ['00000000000000000000000000000001', '00000000000000000000000000000002', '00000000000000000000000000000003'])
  - id: runtime-watchdog
    reason: the manager is configured to pet the hardware watchdog, has opened it and has pinged it, so a hung kernel reboots
    scope: live
    provider: baremetal
    extract:
      watchdog: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^RuntimeWatchdogUSec=(.+)$'}}}}
      device: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^WatchdogDevice=(.+)$'}}}}
      ping: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^WatchdogLastPingTimestampMonotonic=(\d+)$'}}}}
    allow_empty: [device]
    assert: watchdog.size() == 1 && watchdog[0] != '0' && device.size() == 1 && ping.size() == 1 && ping[0] != '18446744073709551615'
  - id: lro-off
    reason: the driver corrupts frames under large receive offload, so it stays off
    scope: live
    provider: baremetal
    extract:
      lro: {live: {provider: baremetal, object: {host: admin@nas1, ethtool: {iface: eth0, features: [large-receive-offload]}}, read: {regex: {pattern: '^large-receive-offload: (\S+)'}}}}
    assert: lro == ['off']
  - id: user-sync-enabled
    reason: the backup user's sync service starts with that user's manager
    scope: live
    provider: baremetal
    extract:
      enabled: {live: {provider: baremetal, object: {host: admin@nas1, unit: syncthing.service, properties: [UnitFileState], user: true}, read: {ini: {key: UnitFileState}}}}
    assert: enabled == ['enabled']
`

// hostStateFixtures are the files the fake ssh serves for hostStateConfig,
// by the name it serves each under, from internal/ext/baremetal/testdata.
var hostStateFixtures = map[string]string{
	"needrestart": "tool/needrestart-b.txt",
	"journalctl":  "tool/journalctl-list-boots.json",
	"systemctl":   "tool/systemctl-show.txt",
	"ethtool":     "tool/ethtool-k.txt",
}

// unseenBoot is the fixture's three boots, numbered back by one, and a
// fourth after them that the maintenance log does not hold.
const unseenBoot = `[{"index":-3,"boot_id":"00000000000000000000000000000001","first_entry":1700001000000000,"last_entry":1700001100500000},` +
	`{"index":-2,"boot_id":"00000000000000000000000000000002","first_entry":1700002000000000,"last_entry":1700002100500000},` +
	`{"index":-1,"boot_id":"00000000000000000000000000000003","first_entry":1700003000000000,"last_entry":1700003100500000},` +
	`{"index":0,"boot_id":"0000000000000000000000000000000a","first_entry":1700004000000000,"last_entry":1700004100500000}]` + "\n"

// noDevice is systemctl show with no watchdog device open, as on a host
// that has none: WatchdogDevice empty (measured, systemd 257.13).
func noDevice(s string) string {
	return strings.Replace(s, "WatchdogDevice=/dev/watchdog0\n", "WatchdogDevice=\n", 1)
}

// noPing is systemctl show of a manager that never pinged its watchdog, as
// where it opened the device and failed to set its timeout: no last ping,
// which systemctl writes as an empty time and the largest number (measured
// on a user manager, systemd 257.13).
func noPing(s string) string {
	s = strings.Replace(s, "WatchdogLastPingTimestamp=Tue 2026-12-15 17:00:52 CET\n", "WatchdogLastPingTimestamp=\n", 1)
	return strings.Replace(s, "WatchdogLastPingTimestampMonotonic=3804700880699\n", "WatchdogLastPingTimestampMonotonic=18446744073709551615\n", 1)
}

// userUnitShow is what systemctl show writes for the user's enabled unit,
// LoadState and ActiveState among its lines, which the fake serves as
// unit.
const userUnitShow = "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n"

// hostStateRepo is repo with hostStateConfig, and the fake ssh serving
// each fixture as edit changes it, by the name it is served under.
func hostStateRepo(t *testing.T) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), hostStateConfig, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	serveHostState(t, nil)
	return root
}

// serveHostState has the fake ssh serve each of hostStateFixtures, and
// userUnitShow as unit, as edit changes them by name.
func serveHostState(t *testing.T, edit map[string]func(string) string) {
	t.Helper()
	host(t, "", true)
	files := map[string]string{"unit": userUnitShow}
	for name, file := range hostStateFixtures {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(data)
	}
	for name, text := range files {
		if e := edit[name]; e != nil {
			text = e(text)
		}
		plugintest.Write(t, filepath.Join(fakeDir, name), text, 0o644)
	}
}

// The acceptance's runs: the rules over journal and needrestart read
// through sudo only once errata.lock records their commands, as errata
// plugin sudo records them, and ssh never runs either before; ethtool,
// systemd and the user's unit run as the ssh user and need no record.
// Then each rule holds on the fixtures as captured (needrestart's host
// lines written to its 3.11 source, the rest captured: journalctl 257,
// systemctl 257, ethtool 6.14), and each is false, not unknown, on its
// fixture with the break planted: a service needrestart lists, a kernel
// whose upgrade is pending (KSTA 3), a boot the maintenance log does not
// hold, the runtime watchdog off, a host with no watchdog device, whose
// manager has none open and never pinged though 1min is configured, a
// device open and never pinged, a device no longer open, large receive
// offload on though the state asked for is off, and the user's unit
// disabled. The user's unit is asked of systemctl --user --machine=admin@. Planted breaks: root
// declaring no command for journal; ethtoolLine refusing [requested off],
// so the break is unknown and not false; unitScope dropped; the
// watchdog rule asking no device, or no ping.
func TestEachHostStateRuleRunsAndIsFalseOnItsBreak(t *testing.T) {
	root := hostStateRepo(t)
	code, out := plug.Check(t, root)
	for _, command := range []string{"journalctl --list-boots -o json", "needrestart -b"} {
		if !strings.Contains(out, "would read the output of "+command+" as root") {
			t.Errorf("an unrecorded %s: exit %d, want the run refusing it:\n%s", command, code, out)
		}
	}
	for _, args := range runs(t) {
		if strings.Contains(args[len(args)-1], " sh 'sudo' '") {
			t.Errorf("ssh ran for an unrecorded command: %q", args)
		}
	}
	lock := filepath.Join(root, plugin.LockFile)
	pin := lockText(t, lock)
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal reads the output of journalctl --list-boots -o json as root: recorded\nerrata-ext-baremetal reads the output of needrestart -b as root: recorded\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo journalctl --list-boots -o json\nbaremetal sudo needrestart -b\n" {
		t.Errorf("the lock after errata plugin sudo:\n%s", got)
	}
	host(t, "", true)
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 5, skipped 0") {
		t.Fatalf("the fixtures as captured: exit %d, want 0 with the five rules run:\n%s", code, out)
	}
	user := false
	for _, args := range runs(t) {
		user = user || strings.HasSuffix(args[len(args)-1], " 'syncthing.service' 'LoadState,ActiveState,UnitFileState' '--user' '--machine=admin@'")
	}
	if !user {
		t.Errorf("no run asked the ssh user's own manager for syncthing.service: %q", runs(t))
	}
	breaks := []struct {
		id   string
		edit map[string]func(string) string
	}{
		{"no-stale-libraries", map[string]func(string) string{"needrestart": func(s string) string { return s + "NEEDRESTART-SVC: ssh.service\n" }}},
		{"no-stale-libraries", map[string]func(string) string{"needrestart": func(s string) string {
			return strings.Replace(s, "NEEDRESTART-KSTA: 1\n", "NEEDRESTART-KSTA: 3\n", 1)
		}}},
		{"no-unseen-reboot", map[string]func(string) string{"journalctl": func(string) string { return unseenBoot }}},
		{"runtime-watchdog", map[string]func(string) string{"systemctl": func(s string) string {
			return strings.Replace(s, "RuntimeWatchdogUSec=1min\n", "RuntimeWatchdogUSec=0\n", 1)
		}}},
		{"runtime-watchdog", map[string]func(string) string{"systemctl": func(s string) string { return noPing(noDevice(s)) }}},
		{"runtime-watchdog", map[string]func(string) string{"systemctl": noPing}},
		{"runtime-watchdog", map[string]func(string) string{"systemctl": noDevice}},
		{"lro-off", map[string]func(string) string{"ethtool": func(s string) string {
			return strings.Replace(s, "large-receive-offload: off [fixed]\n", "large-receive-offload: on [requested off]\n", 1)
		}}},
		{"user-sync-enabled", map[string]func(string) string{"unit": func(s string) string {
			return strings.Replace(s, "UnitFileState=enabled", "UnitFileState=disabled", 1)
		}}},
	}
	for _, b := range breaks {
		serveHostState(t, b.edit)
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, b.id) || strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "ran 5, skipped 0") {
			t.Errorf("%s with its break: exit %d, want 1 with the rule false:\n%s", b.id, code, out)
		}
	}
}
