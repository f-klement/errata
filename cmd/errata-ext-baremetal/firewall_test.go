package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// firewallConfig holds a rule for each tool read of #373, each read as
// root through sudo: ufw is loaded, and its files deny what no rule
// allows and let sshd's port in from the management networks alone, a
// rule over a port list, a range or any port included; and fail2ban runs
// the sshd jail. It is the reference's example.
const firewallConfig = `checks:
  - id: ssh-from-lan-only
    reason: ufw is loaded, and its files deny what no rule allows and open sshd's port to the management networks alone
    scope: live
    provider: baremetal
    extract:
      status: {live: {provider: baremetal, object: {host: admin@nas1, ufw: status, sudo: true}, read: {json: {path: status}}}}
      incoming: {live: {provider: baremetal, object: {host: admin@nas1, ufw: status, sudo: true}, read: {json: {path: default.incoming}}}}
      rules: {live: {provider: baremetal, object: {host: admin@nas1, ufw: status, sudo: true}, read: {json: {path: 'rules[*]', as: record, fields: {action: action, direction: direction, port: to_port, from: from_address}}}}}
    allow_empty: [incoming, rules]
    assert: >-
      status == ['active'] && incoming == ['deny'] &&
      rules.filter(r, r.direction == 'in' && r.action in ['allow', 'limit'] &&
      (r.port == 'any' || r.port.split(',').exists(p, p.split(':').size() == 1 ? int(p) == 22 : int(p.split(':')[0]) <= 22 && int(p.split(':')[1]) >= 22)))
      .all(r, r.from in ['203.0.113.0/24', 'fd00::/8'])
  - id: sshd-jail
    reason: fail2ban runs the sshd jail
    scope: live
    provider: baremetal
    extract:
      running: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: running}}}}
    assert: running == ['true']
`

// jailConfig holds three rules over what a jail watches: its files, its
// journal matches, and the negated question of verify pass 2 of #373, that
// no match names sshd's command, each listed in allow_empty, as a rule
// that reads both kinds of jail must.
const jailConfig = `checks:
  - id: sshd-on-auth-log
    reason: fail2ban's sshd jail watches /var/log/auth.log
    scope: live
    provider: baremetal
    extract:
      files: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'filter.file_list[*]'}}}}
    allow_empty: [files]
    assert: "'/var/log/auth.log' in files"
  - id: sshd-matches-sshd
    reason: fail2ban's sshd jail matches sshd's entries in the journal
    scope: live
    provider: baremetal
    extract:
      matches: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'filter.journal_matches[*][*]'}}}}
    allow_empty: [matches]
    assert: matches.exists(m, m.contains('_COMM=sshd'))
  - id: no-match-names-sshd
    reason: no match of the jail names sshd's command
    scope: live
    provider: baremetal
    extract:
      matches: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'filter.journal_matches[*][*]'}}}}
    allow_empty: [matches]
    assert: "!matches.exists(m, m.contains('_COMM=sshd'))"
`

// firewallRepo is repo with config, and the fake ssh serving each tool's
// fixture (serveFirewall).
func firewallRepo(t *testing.T, config string) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	serveFirewall(t, "ufw-status-verbose.txt", "fail2ban-sshd.txt", nil, "")
	return root
}

// authLog is the jail of fail2ban-files.txt watching /var/log/auth.log in
// place of /srv/a /var/log/auth.log, in its status and get logpath alike.
func authLog(s string) string {
	return strings.ReplaceAll(s, "/srv/a /var/log/auth.log", "/var/log/auth.log")
}

// serveFirewall has the fake ssh serve ufw, the fixture of that name under
// internal/ext/baremetal/testdata/tool, and fail2ban-client, f2b's as edit
// changes it, exiting with status, or 0 where status is ""; for get
// logpath and get banip the files of fail2ban-files.txt, and for get
// failregex, ignoreregex and actions the lab's stock sshd filter, none to
// ignore and the action dummy, each as edit changes it.
func serveFirewall(t *testing.T, ufw, f2b string, edit func(string) string, status string) {
	t.Helper()
	host(t, "", true)
	for program, file := range map[string]string{"ufw": ufw, "fail2ban-client": f2b, "fail2ban-client.logpath": "fail2ban-files-logpath.txt", "fail2ban-client.banip": "fail2ban-files-banip.txt",
		"fail2ban-client.failregex": "fail2ban-sshd-failregex.txt", "fail2ban-client.ignoreregex": "fail2ban-ignoreregex-none.txt", "fail2ban-client.actions": "fail2ban-sshd-actions.txt"} {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/tool", file))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if edit != nil && strings.HasPrefix(program, "fail2ban-client") {
			text = edit(text)
		}
		plugintest.Write(t, filepath.Join(fakeDir, program), text, 0o644)
	}
	statusFile := filepath.Join(fakeDir, "fail2ban-client.status")
	if err := os.Remove(statusFile); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if status != "" {
		plugintest.Write(t, statusFile, status, 0o644)
	}
}

// The acceptance's runs for #373: each rule reads its tool's command
// through sudo only once errata.lock records the command, and until then
// the run refuses it, naming the command, and ssh never runs it. Then each
// rule holds on its fixture as ufw 0.36.2 and fail2ban 1.1.0 wrote it,
// the jail Debian 13's default on the journal, whose matches the plugin
// cannot split, and is false, not unknown, with each break, each captured
// from the tool in the lab: sshd's port open from anywhere; a range that
// holds it open from anywhere; the default policy for incoming allow; the
// firewall off; and the jail not there, which fail2ban-client says with
// status 255. Planted breaks: the ufw
// reply's status left active for an inactive firewall; f2bAbsent's
// reply replaced by an error; the spec reply declaring no root read for
// ufw.
func TestEachFirewallRuleRunsOnceRecordedAndIsFalseOnItsBreak(t *testing.T) {
	root := firewallRepo(t, firewallConfig)
	code, out := plug.Check(t, root)
	for _, command := range []string{"ufw status ", "fail2ban-client "} {
		if !strings.Contains(out, "would read the output of "+command) {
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
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal reads the output of fail2ban-client get sshd actions as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd banip --with-time as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd failregex as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd ignoreregex as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd logpath as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client status sshd as root: recorded\nerrata-ext-baremetal reads the output of ufw status numbered as root: recorded\nerrata-ext-baremetal reads the output of ufw status verbose as root: recorded\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo fail2ban-client get sshd actions\nbaremetal sudo fail2ban-client get sshd banip --with-time\nbaremetal sudo fail2ban-client get sshd failregex\nbaremetal sudo fail2ban-client get sshd ignoreregex\nbaremetal sudo fail2ban-client get sshd logpath\nbaremetal sudo fail2ban-client status sshd\nbaremetal sudo ufw status numbered\nbaremetal sudo ufw status verbose\n" {
		t.Errorf("the lock after errata plugin sudo:\n%s", got)
	}
	serveFirewall(t, "ufw-status-verbose.txt", "fail2ban-sshd.txt", nil, "")
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 2, skipped 0") {
		t.Fatalf("the fixtures as captured: exit %d, want 0 with the two rules run:\n%s", code, out)
	}
	breaks := []struct {
		id, ufw, f2b, status string
		edit                 func(string) string
	}{
		{"ssh-from-lan-only", "ufw-ssh-anywhere.txt", "fail2ban-sshd.txt", "", nil},
		{"ssh-from-lan-only", "ufw-ssh-range.txt", "fail2ban-sshd.txt", "", nil},
		{"ssh-from-lan-only", "ufw-default-allow.txt", "fail2ban-sshd.txt", "", nil},
		{"ssh-from-lan-only", "", "fail2ban-sshd.txt", "", nil},
		{"sshd-jail", "ufw-status-verbose.txt", "fail2ban-nope.stdout", "255", func(s string) string { return strings.Replace(s, "'nope'", "'sshd'", 1) }},
	}
	for _, b := range breaks {
		if b.ufw == "" {
			serveFirewall(t, "ufw-status-verbose.txt", b.f2b, b.edit, b.status)
			plugintest.Write(t, filepath.Join(fakeDir, "ufw"), "Status: inactive\n", 0o644)
		} else {
			serveFirewall(t, b.ufw, b.f2b, b.edit, b.status)
		}
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, b.id) || strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "ran 2, skipped 0") {
			t.Errorf("%s with %s %s: exit %d, want 1 with the rule false:\n%s", b.id, b.ufw, b.f2b, code, out)
		}
	}
}

// A jail's files read end to end, and its journal matches never pass a
// rule where the plugin cannot split them: on the jail on
// /var/log/auth.log, the files rule holds; on the jail on /srv/a
// /var/log/auth.log, which status writes as two words, one of them
// /var/log/auth.log, it is false; and on Debian 13's default jail on the
// journal, _SYSTEMD_UNIT=ssh.service + _COMM=sshd, both rules over the
// matches are unknown, the negated one too, which allow_empty made true
// while the document left the matches out: the plugin speaks protocol 7
// with this errata, writes them whole and marks them. A jail on files
// has no matches, so the matches rule is false there and the negated one
// true. Planted breaks: f2bMatches splitting at a space followed by a
// field; the plugin choosing protocol 4.
func TestAJailsFilesReadAndItsUnsureMatchesNeverPass(t *testing.T) {
	root := firewallRepo(t, jailConfig)
	if code, out := sudoRecord(t, root); code != cli.ExitOK {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	ids := []string{"sshd-on-auth-log", "sshd-matches-sshd", "no-match-names-sshd"}
	for _, c := range []struct {
		f2b             string
		edit            func(string) string
		fails, unknowns []string
	}{
		{"fail2ban-files.txt", authLog, []string{"sshd-matches-sshd"}, nil},
		{"fail2ban-files.txt", nil, []string{"sshd-on-auth-log", "sshd-matches-sshd"}, nil},
		{"fail2ban-sshd.txt", nil, []string{"sshd-on-auth-log"}, []string{"sshd-matches-sshd", "no-match-names-sshd"}},
	} {
		serveFirewall(t, "ufw-status-verbose.txt", c.f2b, c.edit, "")
		code, out := plug.Check(t, root)
		if code != cli.ExitErrata || !strings.Contains(out, "ran 3, skipped 0") {
			t.Errorf("%s: exit %d, want 1 with the three rules run:\n%s", c.f2b, code, out)
		}
		for _, id := range ids {
			if got := strings.Contains(out, "FALSE "+id); got != slices.Contains(c.fails, id) {
				t.Errorf("%s: %s false is %t, want %t:\n%s", c.f2b, id, got, !got, out)
			}
			if got := strings.Contains(out, "UNKNOWN "+id); got != slices.Contains(c.unknowns, id) {
				t.Errorf("%s: %s unknown is %t, want %t:\n%s", c.f2b, id, got, !got, out)
			}
		}
		if len(c.unknowns) > 0 && !strings.Contains(out, "baremetal could not read it for sure") {
			t.Errorf("%s: the unknown rules do not name the plugin as the cause:\n%s", c.f2b, out)
		}
	}
}

// filterConfig holds three rules over a jail's filter and actions: that
// its failregex catches sshd's failed passwords, that it bans with the
// action dummy, the lab's ban action, and the negated question of the
// review of #377, that no action of the jail mails. The failregex
// extractor is listed in allow_empty, so a filter of none is false; the
// first actions rule's is not, so no names are unknown; the negated
// rule's is, as a rule that reads a jail of no actions must.
const filterConfig = `checks:
  - id: sshd-catches-failed-passwords
    reason: fail2ban's sshd jail counts sshd's failed passwords
    scope: live
    provider: baremetal
    extract:
      failregex: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'filter.failregex[*]'}}}}
    allow_empty: [failregex]
    assert: failregex.exists(r, r.startsWith('^Failed '))
  - id: sshd-bans-with-dummy
    reason: fail2ban's sshd jail bans with the action dummy
    scope: live
    provider: baremetal
    extract:
      actions: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'actions.names[*]'}}}}
    assert: "'dummy' in actions"
  - id: no-sendmail-action
    reason: no action of fail2ban's sshd jail mails
    scope: live
    provider: baremetal
    extract:
      actions: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd}, sudo: true}, read: {json: {path: 'actions.names[*]'}}}}
    allow_empty: [actions]
    assert: "!actions.exists(a, a.startsWith('sendmail'))"
`

// The acceptance of #377: a rule asserts a jail's failregex and its ban
// action, end to end through sudo, on what fail2ban 1.1.0 wrote in the
// lab: all three hold on the stock sshd filter and the action dummy. The
// failregex rule is false on a filter of none, and on two that do not
// open on ^Failed. On the lab's two actions, dummy and second, which get
// actions joins with ", " as it would one name holding it, both actions
// rules are unknown, the negated one too, which allow_empty made true
// while the document left the names out: the plugin speaks protocol 7
// with this errata, writes them whole and marks them. On no actions the
// dummy rule is unknown and the negated one true. Planted breaks:
// f2bRegexes reading get ignoreregex's answer for failregex;
// f2bActionNames splitting at ", "; unknownAt leaving out /actions.
func TestAJailsFailregexAndBanActionAreAsserted(t *testing.T) {
	root := firewallRepo(t, filterConfig)
	if code, out := sudoRecord(t, root); code != cli.ExitOK {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	serveFirewall(t, "ufw-status-verbose.txt", "fail2ban-sshd.txt", nil, "")
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 3, skipped 0") {
		t.Fatalf("the lab's captures: exit %d, want 0 with the three rules run:\n%s", code, out)
	}
	lab := "../../internal/ext/baremetal/testdata/tool"
	ids := []string{"sshd-catches-failed-passwords", "sshd-bans-with-dummy", "no-sendmail-action"}
	for _, c := range []struct {
		file, as        string
		fails, unknowns []string
	}{
		{"fail2ban-ignoreregex-none.txt", "failregex", ids[:1], nil},
		{"fail2ban-multi-ignoreregex.txt", "failregex", ids[:1], nil},
		{"fail2ban-multi-actions.txt", "actions", nil, ids[1:]},
		{"fail2ban-none-actions.txt", "actions", nil, ids[1:2]},
	} {
		serveFirewall(t, "ufw-status-verbose.txt", "fail2ban-sshd.txt", nil, "")
		data, err := os.ReadFile(filepath.Join(lab, c.file))
		if err != nil {
			t.Fatal(err)
		}
		plugintest.Write(t, filepath.Join(fakeDir, "fail2ban-client."+c.as), strings.NewReplacer("jail multi ", "jail sshd ", "jail none", "jail sshd").Replace(string(data)), 0o644)
		code, out := plug.Check(t, root)
		if code != cli.ExitErrata || !strings.Contains(out, "ran 3, skipped 0") {
			t.Errorf("get %s writing %s: exit %d, want 1 with the three rules run:\n%s", c.as, c.file, code, out)
		}
		for _, id := range ids {
			if got := strings.Contains(out, "FALSE "+id); got != slices.Contains(c.fails, id) {
				t.Errorf("get %s writing %s: %s false is %t, want %t:\n%s", c.as, c.file, id, got, !got, out)
			}
			if got := strings.Contains(out, "UNKNOWN "+id); got != slices.Contains(c.unknowns, id) {
				t.Errorf("get %s writing %s: %s unknown is %t, want %t:\n%s", c.as, c.file, id, got, !got, out)
			}
		}
	}
}

// actionConfig holds three rules over the sshd jail's action dummy
// (#414): that it bans by writing to its own file, that its ban takes no
// more than 120 seconds to time out, and that the jail has it.
const actionConfig = `checks:
  - id: dummy-bans-to-its-file
    reason: the sshd jail's action dummy bans by writing to its own file
    scope: live
    provider: baremetal
    extract:
      ban: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd, action: dummy, properties: [actionban, timeout]}, sudo: true}, read: {json: {path: properties.actionban}}}}
    assert: ban.size() == 1 && ban[0].contains('>> /var/run/fail2ban/fail2ban.dummy')
  - id: dummy-times-out-soon
    reason: the sshd jail's action dummy times out within 120 seconds
    scope: live
    provider: baremetal
    extract:
      timeout: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd, action: dummy, properties: [actionban, timeout]}, sudo: true}, read: {json: {path: properties.timeout}}}}
    assert: int(timeout[0]) <= 120
  - id: dummy-is-present
    reason: the sshd jail has the action dummy
    scope: live
    provider: baremetal
    extract:
      present: {live: {provider: baremetal, object: {host: admin@nas1, fail2ban: {jail: sshd, action: dummy, properties: [actionban, timeout]}, sudo: true}, read: {json: {path: present}}}}
    assert: present == ['true']
`

// serveAction has the fake ssh answer get sshd actionproperties dummy with
// the lab's capture props, exiting with status, or 0 where status is "",
// and get action for actionban and timeout with the lab's captures.
func serveAction(t *testing.T, props, status string) {
	t.Helper()
	serveFirewall(t, "ufw-status-verbose.txt", "fail2ban-sshd.txt", nil, "")
	for program, file := range map[string]string{"fail2ban-client.actionproperties": props, "fail2ban-client.action.actionban": "fail2ban-sshd-actionban.txt", "fail2ban-client.action.timeout": "fail2ban-sshd-timeout.txt"} {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/tool", file))
		if err != nil {
			t.Fatal(err)
		}
		plugintest.Write(t, filepath.Join(fakeDir, program), string(data), 0o644)
	}
	statusFile := filepath.Join(fakeDir, "fail2ban-client.actionproperties.status")
	if err := os.Remove(statusFile); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if status != "" {
		plugintest.Write(t, statusFile, status, 0o644)
	}
}

// The acceptance of #414: a rule asserts properties of a jail's action
// by its name, end to end through sudo, on what fail2ban 1.1.0 wrote in
// the lab. errata plugin sudo records get actionproperties and one get
// action for each property, each a fixed command of the object's words,
// and the three rules hold on the action dummy's captures. On an action
// the jail does not have, and on a jail the server does not run, each of
// which fail2ban-client says with status 255, the rule over present is
// false and the two over properties find no value, so are unknown; on
// a property list that names neither property, as the lab's Python
// action wrote it, present holds and the other two are unknown. Planted
// breaks: f2bActionAbsent's reply replaced by an error; present left out
// for a jail the server does not run; a property read with its line
// break.
func TestAnActionsPropertiesAreAssertedByName(t *testing.T) {
	root := firewallRepo(t, actionConfig)
	lock := filepath.Join(root, plugin.LockFile)
	pin := lockText(t, lock)
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal reads the output of fail2ban-client get sshd action dummy actionban as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd action dummy timeout as root: recorded\nerrata-ext-baremetal reads the output of fail2ban-client get sshd actionproperties dummy as root: recorded\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo fail2ban-client get sshd action dummy actionban\nbaremetal sudo fail2ban-client get sshd action dummy timeout\nbaremetal sudo fail2ban-client get sshd actionproperties dummy\n" {
		t.Errorf("the lock after errata plugin sudo:\n%s", got)
	}
	serveAction(t, "fail2ban-sshd-actionproperties.txt", "")
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 3, skipped 0") {
		t.Fatalf("the lab's captures: exit %d, want 0 with the three rules run:\n%s", code, out)
	}
	ids := []string{"dummy-bans-to-its-file", "dummy-times-out-soon", "dummy-is-present"}
	for _, c := range []struct {
		props, status   string
		fails, unknowns []string
	}{
		{"fail2ban-nope-action.stdout", "255", ids[2:], ids[:2]},
		{"fail2ban-nojail-actionproperties.stdout", "255", ids[2:], ids[:2]},
		{"fail2ban-bare-actionproperties.txt", "", nil, ids[:2]},
	} {
		serveAction(t, c.props, c.status)
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/tool", c.props))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer("'Invalid Action name: nope'", "'Invalid Action name: dummy'", "jail 'nojail'", "jail 'sshd'", "jail bare action bare", "jail sshd action dummy").Replace(string(data))
		plugintest.Write(t, filepath.Join(fakeDir, "fail2ban-client.actionproperties"), text, 0o644)
		code, out := plug.Check(t, root)
		for _, id := range ids {
			if got := strings.Contains(out, "FALSE "+id); got != slices.Contains(c.fails, id) {
				t.Errorf("get actionproperties writing %s: exit %d, %s false is %t, want %t:\n%s", c.props, code, id, got, !got, out)
			}
			if got := strings.Contains(out, "UNKNOWN "+id); got != slices.Contains(c.unknowns, id) {
				t.Errorf("get actionproperties writing %s: exit %d, %s unknown is %t, want %t:\n%s", c.props, code, id, got, !got, out)
			}
		}
	}
}
