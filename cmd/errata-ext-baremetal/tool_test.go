package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// toolConfig holds a rule for each tool read of #352, each read as root
// through sudo, each a fact found drifting on real hosts: the
// firewall bouncer's table hooks forward, so a ban reaches routed traffic
// too; sshd's effective settings, after its drop-ins, refuse root and
// passwords, and neither sshd_config nor a drop-in holds a Match block,
// which sshd -T leaves out; and the audit rules the kernel holds are the
// ones the repository's rules file names.
const toolConfig = `checks:
  - id: bouncer-forward
    reason: the bouncer's table hooks forward, so a ban reaches routed traffic too
    scope: live
    provider: baremetal
    extract:
      hooks: {live: {provider: baremetal, object: {host: admin@nas1, nftables: {family: inet, table: crowdsec}, sudo: true}, read: {json: {path: 'nftables[*].chain.hook'}}}}
    assert: "'forward' in hooks && 'input' in hooks"
  - id: sshd-keys-only
    reason: sshd takes no root login and no password, and no Match block can turn either back on
    scope: live
    provider: baremetal
    extract:
      root: {live: {provider: baremetal, object: {host: admin@nas1, sshd: effective, sudo: true}, read: {regex: {pattern: '^permitrootlogin (.+)$'}}}}
      password: {live: {provider: baremetal, object: {host: admin@nas1, sshd: effective, sudo: true}, read: {regex: {pattern: '^passwordauthentication (.+)$'}}}}
      main_match: {live: {provider: baremetal, object: {host: admin@nas1, file: /etc/ssh/sshd_config}, read: {regex: {pattern: '(?i)(^[ \t"=]*m"*a"*t"*c"*h(?:[ \t="]|$)|\x00)'}}}}
      dropin_match: {live: {provider: baremetal, object: {host: admin@nas1, glob: /etc/ssh/sshd_config.d/*.conf, contents: true}, read: {regex: {pattern: '(?i)(^[ \t"=]*m"*a"*t"*c"*h(?:[ \t="]|$)|\x00)'}}}}
    allow_empty: [main_match, dropin_match]
    assert: root == ['no'] && password == ['no'] && main_match == [] && dropin_match == []
  - id: audit-rules-loaded
    reason: the kernel holds the audit rules the role installs, no more and no fewer
    scope: live
    provider: baremetal
    extract:
      loaded: {live: {provider: baremetal, object: {host: admin@nas1, audit: rules, sudo: true}, read: {regex: {pattern: '^(-[aw] .+)$'}}}}
      file: {regex: {file: roles/audit/files/hardening.rules, pattern: '^(-[aw] .+)$'}}
    assert: loaded.all(r, r in file) && file.all(r, r in loaded)
`

// hardeningRules is the rules file of the role, with the control lines
// auditctl -l never lists.
const hardeningRules = `-D
-b 8192
-w /etc/sudoers -p wa -k scope
-w /etc/sudoers.d -p wa -k scope
-a always,exit -F arch=b64 -S execve -F euid=0 -F key=rootcmd
-w /etc/ssh/sshd_config -p wa -k sshd
-e 2
`

// toolRepo is repo with toolConfig and the role's rules file, and the fake
// ssh serving each tool's fixture from internal/ext/baremetal/testdata/tool
// as edit changes it, by program.
func toolRepo(t *testing.T, edit map[string]func(string) string) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), toolConfig, 0o644)
	plugintest.Write(t, filepath.Join(root, "roles/audit/files/hardening.rules"), hardeningRules, 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	serve(t, edit)
	return root
}

// sshdConfig is Debian's sshd_config as the rule reads it, its one Match
// block commented out.
const sshdConfig = "Include /etc/ssh/sshd_config.d/*.conf\nKbdInteractiveAuthentication no\nUsePAM yes\n#Match User anoncvs\n#\tX11Forwarding no\n"

// dropin is a drop-in that turns root logins and passwords off.
const dropin = "PermitRootLogin no\nPasswordAuthentication no\n"

// serve has the fake ssh serve each tool's fixture, as edit changes it,
// and sshd_config and one drop-in, 10-keys.conf, as edit changes them
// under the names sshd_config and dropin.
func serve(t *testing.T, edit map[string]func(string) string) {
	t.Helper()
	host(t, "", true)
	files := map[string]string{"sshd_config": sshdConfig, "dropin": dropin}
	for name := range files {
		if e := edit[name]; e != nil {
			files[name] = e(files[name])
		}
	}
	plugintest.Write(t, filepath.Join(fakeDir, "sshd_config"), files["sshd_config"], 0o644)
	plugintest.Write(t, filepath.Join(fakeDir, "glob"), "errata-baremetal:glob\nerrata-baremetal:path\n"+hexOf("/etc/ssh/sshd_config.d/10-keys.conf")+"errata-baremetal:data\n"+hexOf(files["dropin"])+"errata-baremetal:end\n", 0o644)
	for program, file := range map[string]string{"nft": "nft-crowdsec.json", "sshd": "sshd-T.txt", "auditctl": "auditctl-l.txt"} {
		data, err := os.ReadFile(filepath.Join("../../internal/ext/baremetal/testdata/tool", file))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if e := edit[program]; e != nil {
			text = e(text)
		}
		plugintest.Write(t, filepath.Join(fakeDir, program), text, 0o644)
	}
}

// matchSpellings are first lines of a Match block that OpenSSH 10.0p2
// reads as Match User *, so that with -C user=x a drop-in's
// PasswordAuthentication yes under it applies, while sshd -T without -C
// still writes no (measured with sshd -T -f, the drop-in through
// Include): one pair of double quotes in the keyword, the closing one
// ending the word, a CR as white space, and one = before the keyword.
// sshd keeps a physical line only up to its first NUL and joins the next
// line to it, so the last four are one Match line to sshd and two lines,
// neither one a Match line, to errata.
var matchSpellings = []string{
	"Match User *",
	`"Match" User *`,
	`Ma"tch" User *`,
	`""Match User *`,
	`"" Match User *`,
	`Match"" User *`,
	`"Match"User *`,
	`"Match""User" *`,
	"Match\rUser *",
	"\rMatch User *",
	"Match=User *",
	"MATCH user *",
	"Match User *\r",
	"=Match User *",
	` = "Match" User *`,
	"Ma\x00\ntch User *",
	"M\x00junk\natch User *",
	`"Ma` + "\x00\n" + `tch" User *`,
	`Ma"` + "\x00\n" + `tch" User *`,
}

// matchGrid is every line of a small grid: a prefix of up to three of
// space, tab, CR, = and ", then the letters of match with up to two double
// quotes between them in all, then a tail: what comes after the keyword
// (13 of them). The letters' case runs through all 32 choices as the line's
// index counts up. testdata/sshd-match-verdicts.txt holds what OpenSSH
// 10.0p2 made of each line, in this order.
func matchGrid() []string {
	symbols := []string{" ", "\t", "\r", "=", `"`}
	prefixes := []string{""}
	for start := 0; len(prefixes[len(prefixes)-1]) < 3; {
		end := len(prefixes)
		for _, p := range prefixes[start:end] {
			for _, s := range symbols {
				prefixes = append(prefixes, p+s)
			}
		}
		start = end
	}
	var gaps [][4]int
	for n := range 81 {
		g := [4]int{n / 27, n / 9 % 3, n / 3 % 3, n % 3}
		if g[0]+g[1]+g[2]+g[3] <= 2 {
			gaps = append(gaps, g)
		}
	}
	tails := []string{" User *", "\tUser *", "=User *", " = User *", `"User *`, `" User *`, `""User *`, `"" User *`, "\rUser *", "User *", "", "x User *", `"x" User *`}
	var grid []string
	for _, p := range prefixes {
		for _, g := range gaps {
			for _, tail := range tails {
				var w strings.Builder
				w.WriteString(p)
				for i, letter := range "match" {
					if len(grid)>>i&1 == 1 {
						letter = unicode.ToUpper(letter)
					}
					w.WriteRune(letter)
					if i < 4 {
						w.WriteString(strings.Repeat(`"`, g[i]))
					}
				}
				grid = append(grid, w.String()+tail)
			}
		}
	}
	return grid
}

// Each Match pattern of toolConfig finds every line of matchGrid that
// OpenSSH 10.0p2 reads as a Match line. The verdicts were measured with
// sshd -T -f over a file of HostKey, the line, then X11Forwarding yes: M
// where sshd -T wrote x11forwarding no and, with -C
// user=x,host=y,addr=1.2.3.4, yes; I where it ignored the line and wrote
// yes; R where it refused the file. The pattern also finds lines sshd
// ignores or refuses, and that is the safe side: such a line makes the rule
// false, where an ignored one leaves the settings under it global, for
// sshd -T to show, and a refused file leaves sshd without a configuration.
// Each pattern also finds every line of matchSpellings, all measured as
// Match, those a NUL splits among them. Planted breaks: = or " out of the
// pattern's leading class; the NUL alternative dropped.
func TestTheMatchPatternFindsEveryLineSshdReadsAsMatch(t *testing.T) {
	data, err := os.ReadFile("testdata/sshd-match-verdicts.txt")
	if err != nil {
		t.Fatal(err)
	}
	verdicts := strings.ReplaceAll(string(data), "\n", "")
	grid := matchGrid()
	if len(verdicts) != len(grid) {
		t.Fatalf("%d verdicts for %d lines", len(verdicts), len(grid))
	}
	patterns := regexp.MustCompile(`_match: .*pattern: '([^']*)'`).FindAllStringSubmatch(toolConfig, -1)
	if len(patterns) != 2 {
		t.Fatalf("toolConfig has %d Match patterns, want 2", len(patterns))
	}
	for _, p := range patterns {
		search, err := core.CompileSearchAt("regex", core.Source{}, p[1])
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range grid {
			values, err := search.FromData([]byte(line + "\n\tPasswordAuthentication yes\n"))
			if err != nil {
				t.Fatal(err)
			}
			if verdicts[i] == 'M' && len(values) == 0 {
				t.Errorf("%s misses line %d, %q, which sshd reads as Match", p[1], i, line)
			}
		}
		for _, line := range matchSpellings {
			values, err := search.FromData([]byte(line + "\n\tPasswordAuthentication yes\n"))
			if err != nil {
				t.Fatal(err)
			}
			if len(values) == 0 {
				t.Errorf("%s misses %q, which sshd reads as Match", p[1], line)
			}
		}
	}
}

// The acceptance's runs: each rule reads its tool's command through sudo
// only once errata.lock records the command, as errata plugin sudo
// records a path; until then the run refuses it, naming the command and
// errata plugin sudo, and ssh never runs it. Then each rule holds on the
// fixtures as captured (nft 1.1.3, OpenSSH 10.0p2; auditctl's by hand),
// and each is false, not unknown, on its fixture with the break planted:
// the bouncer's forward chain gone (captured), a drop-in that no longer
// turns passwords off, a drop-in whose Match User * turns them on for
// every user while sshd -T still says no (OpenSSH 10.0p2), in each
// spelling of matchSpellings, a Match block in sshd_config, plain, as
// = "Match" and split by a NUL, and a rule the kernel lost. With no audit rules loaded the
// rule does not hold. Planted breaks: the spec reply declaring
// no root read for a tool; the messages naming a command as a path; the
// Match pattern without the double quote at either end of the keyword,
// either Match pattern without = in its leading class, and either without
// its NUL alternative.
func TestEachToolsRuleRunsOnceRecordedAndIsFalseOnItsBreak(t *testing.T) {
	root := toolRepo(t, nil)
	code, out := plug.Check(t, root)
	for _, command := range []string{"nft -j list table inet crowdsec", "sshd -T", "auditctl -l"} {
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
	if code, out := sudoRecord(t, root); code != cli.ExitOK || out != "errata-ext-baremetal reads the output of auditctl -l as root: recorded\nerrata-ext-baremetal reads the output of nft -j list table inet crowdsec as root: recorded\nerrata-ext-baremetal reads the output of sshd -T as root: recorded\n" {
		t.Fatalf("errata plugin sudo: exit %d:\n%s", code, out)
	}
	if got := lockText(t, lock); got != pin+"baremetal sudo auditctl -l\nbaremetal sudo nft -j list table inet crowdsec\nbaremetal sudo sshd -T\n" {
		t.Errorf("the lock after errata plugin sudo:\n%s", got)
	}
	if code, out := plug.Check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 3, skipped 0") {
		t.Fatalf("the fixtures as captured: exit %d, want 0 with the three rules run:\n%s", code, out)
	}
	type planted struct {
		id   string
		edit map[string]func(string) string
	}
	breaks := []planted{
		{"bouncer-forward", map[string]func(string) string{"nft": func(string) string {
			data, err := os.ReadFile("../../internal/ext/baremetal/testdata/tool/nft-crowdsec-input-only.json")
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}}},
		{"sshd-keys-only", map[string]func(string) string{"sshd": func(s string) string {
			return strings.Replace(s, "passwordauthentication no\n", "passwordauthentication yes\n", 1)
		}}},
		{"sshd-keys-only", map[string]func(string) string{"sshd_config": func(s string) string { return s + "match address 10.0.0.0/8\n  PermitRootLogin yes\n" }}},
		{"sshd-keys-only", map[string]func(string) string{"sshd_config": func(s string) string { return s + "= \"Match\" Address 10.0.0.0/8\n  PermitRootLogin yes\n" }}},
		{"sshd-keys-only", map[string]func(string) string{"sshd_config": func(s string) string { return s + "Ma\x00\ntch Address 10.0.0.0/8\n  PermitRootLogin yes\n" }}},
		{"audit-rules-loaded", map[string]func(string) string{"auditctl": func(s string) string { return strings.Replace(s, "-w /etc/sudoers.d -p wa -k scope\n", "", 1) }}},
	}
	for _, match := range matchSpellings {
		breaks = append(breaks, planted{"sshd-keys-only", map[string]func(string) string{"dropin": func(s string) string {
			return s + match + "\n\tPasswordAuthentication yes\n"
		}}})
	}
	for _, b := range breaks {
		serve(t, b.edit)
		if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, b.id) || strings.Contains(out, "UNKNOWN") || !strings.Contains(out, "ran 3, skipped 0") {
			t.Errorf("%s with its break: exit %d, want 1 with the rule false:\n%s", b.id, code, out)
		}
	}
	serve(t, map[string]func(string) string{"auditctl": func(string) string { return "No rules\n" }})
	if code, out := plug.Check(t, root); code == cli.ExitOK || !strings.Contains(out, "audit-rules-loaded") {
		t.Errorf("no audit rules loaded: exit %d, want the rule not to hold:\n%s", code, out)
	}
}

// A tool read without sudo, where the ssh user is not root, skips the
// rule with the grant to add. Planted break: needroot read as an error.
func TestAToolReadWithoutSudoSkipsNamingTheGrant(t *testing.T) {
	root := toolRepo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), strings.ReplaceAll(toolConfig, ", sudo: true}", "}"), 0o644)
	code, out := plug.Check(t, root)
	if code != cli.ExitOK || !strings.Contains(out, "skipped bouncer-forward") || !strings.Contains(out, "nft -j list table inet crowdsec needs root, and the ssh user on admin@nas1 is not root: write sudo: true beside nftables, record it with errata plugin sudo, and grant it on the host with the sudoers line admin ALL=(root) NOPASSWD: /usr/sbin/nft -j list table inet crowdsec") {
		t.Errorf("exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
}
