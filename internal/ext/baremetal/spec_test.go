package baremetal

import (
	"os/exec"
	"strings"
	"testing"
)

// Each spec the plugin would not hand to ssh is refused with its reason,
// before ssh starts: the fake ssh records no run. A path or a sysctl key
// that is not absolute or holds .., a line break or a character a shell
// reads as syntax, a destination ssh would read as an option, a user or
// host that ssh would hand a ProxyCommand starting with -, a destination
// past maxHost, and an object that names no read or two. Planted breaks:
// the leading - of the host not checked; the user's or the host's leading
// - not checked; a URI user's % let through; maxHost not checked; .. not
// refused; the names of a path not held to pathName; the sysctl key not
// held to sysctlKey; checkPath's case for a glob's wildcard dropped, so
// the refusal names no glob.
func TestASpecThePluginWouldNotSendIsRefusedBeforeSSHRuns(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		`{"host":"-oProxyCommand=touch /tmp/x","kernel":"cmdline"}`:            "starts with -, which ssh would read as an option",
		`{"host":"","kernel":"cmdline"}`:                                       "host names no ssh destination",
		`{"host":"nas1 -v","kernel":"cmdline"}`:                                "is no ssh destination",
		`{"host":"nas1;id","kernel":"cmdline"}`:                                "is no ssh destination",
		`{"host":"admin@-oProxyCommand","kernel":"cmdline"}`:                   "names a host that is empty or starts with -",
		`{"host":"x@-e/usr/bin/id","kernel":"cmdline"}`:                        "names a host that is empty or starts with -",
		`{"host":"ssh://user@-x","kernel":"cmdline"}`:                          "names a host that is empty or starts with -",
		`{"host":"ssh://-x","kernel":"cmdline"}`:                               "names a host that is empty or starts with -",
		`{"host":"ssh://u@[-x]:22","kernel":"cmdline"}`:                        "names a host that is empty or starts with -",
		`{"host":"nas1@","kernel":"cmdline"}`:                                  "names a host that is empty or starts with -",
		`{"host":"ssh://-x@nas1","kernel":"cmdline"}`:                          "names a user that is empty or starts with -",
		`{"host":"ssh://%2Dx@nas1","kernel":"cmdline"}`:                        "names a user with %, which ssh decodes",
		`{"host":"ssh://@nas1","kernel":"cmdline"}`:                            "names a user that is empty or starts with -",
		`{"host":"` + strings.Repeat("a", maxHost+1) + `","kernel":"cmdline"}`: "is no ssh destination",
		`{"host":"nas1","file":"/etc/a","stat":"/etc/a"}`:                      "exactly one of file",
		`{"host":"nas1","stat":"etc/a"}`:                                       `stat "etc/a" is not an absolute path`,
		`{"host":"nas1","stat":"/etc/a;id"}`:                                   "a character a shell reads as syntax",
		`{"host":"nas1"}`:                                                      "exactly one of file",
		`{"host":"nas1","file":"/etc/a","kernel":"cmdline"}`:                   "exactly one of file",
		`{"host":"nas1","kernel":"version"}`:                                   `kernel "version" is none of cmdline, modules, mounts and listening`,
		`{"host":"nas1","path":"/etc/a"}`:                                      "path",
		`{"host":"nas1","file":"etc/fstab"}`:                                   "is not an absolute path",
		`{"host":"nas1","file":"/etc/../root/x"}`:                              "holds ..",
		`{"host":"nas1","file":"/etc/a\nb"}`:                                   "holds a line break",
		`{"host":"nas1","file":"/etc//a"}`:                                     "not a file's path written clean",
		`{"host":"nas1","file":"/etc/a/"}`:                                     "not a file's path written clean",
		`{"host":"nas1","file":"/"}`:                                           "not a file's path written clean",
		`{"host":"nas1","file":"/etc/./a"}`:                                    "not a file's path written clean",
		`{"host":"nas1","file":"/etc/a;id"}`:                                   "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/$(id)"}`:                                  "a character a shell reads as syntax",
		"{\"host\":\"nas1\",\"file\":\"/etc/`id`\"}":                           "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/a b"}`:                                    "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/a'b"}`:                                    "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/a|b"}`:                                    "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/*"}`:                                      `file "/etc/*" holds *, ? or [, which only glob takes; name a pattern with glob`,
		`{"host":"nas1","stat":"/etc/a?"}`:                                     `stat "/etc/a?" holds *, ? or [, which only glob takes`,
		`{"host":"nas1","file":"/etc/[ab]"}`:                                   "which only glob takes",
		`{"host":"nas1","file":"/root/~"}`:                                     "a character a shell reads as syntax",
		`{"host":"nas1","file":"/etc/a\\b"}`:                                   "a character a shell reads as syntax",
		`{"host":"nas1","sysctl":"vm..swappiness"}`:                            "holds ..",
		`{"host":"nas1","sysctl":"vm.swappiness\n"}`:                           "holds a line break",
		`{"host":"nas1","sysctl":"vm.swappiness;id"}`:                          "is no key",
		`{"host":"nas1","sysctl":"/vm/swappiness"}`:                            "is no key",
		`{"host":"nas1","sysctl":"vm.swap piness"}`:                            "is no key",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
}

// A path, a stat, a sysctl key and each kernel file name the file on the
// host the read fetches; a sysctl key is written as sysctl(8) writes it, a
// / inside a name, as in an interface with a VLAN id. A destination whose
// user holds a - after its first character, as ssh splits it at the last
// @, a URI's bracketed address and one of maxHost bytes are taken. Planted
// break: the sysctl key not swapped, so a . stays a . in the path.
func TestASpecNamesTheFileItReads(t *testing.T) {
	for spec, want := range map[string]string{
		`{"host":"nas1","file":"/etc/modprobe.d/zfs.conf"}`:                             "/etc/modprobe.d/zfs.conf",
		`{"host":"nas1","file":"/var/lib/a+b,c:d@e-f_g.h"}`:                             "/var/lib/a+b,c:d@e-f_g.h",
		`{"host":"admin@10.0.0.5","sysctl":"vm.swappiness"}`:                            "/proc/sys/vm/swappiness",
		`{"host":"ssh://admin@nas1:2222","sysctl":"net.ipv4.conf.eth0/100.forwarding"}`: "/proc/sys/net/ipv4/conf/eth0.100/forwarding",
		`{"host":"nas1","kernel":"cmdline"}`:                                            "/proc/cmdline",
		`{"host":"nas1","kernel":"modules"}`:                                            "/proc/modules",
		`{"host":"nas1","stat":"/etc/sudoers.d/x"}`:                                     "/etc/sudoers.d/x",
		`{"host":"a@-b@nas-1","kernel":"cmdline"}`:                                      "/proc/cmdline",
		`{"host":"ssh://admin@[fe80::1]:2222","kernel":"cmdline"}`:                      "/proc/cmdline",
		`{"host":"` + strings.Repeat("a", maxHost) + `","kernel":"cmdline"}`:            "/proc/cmdline",
	} {
		s, err := ParseSpec([]byte(spec))
		if err != nil {
			t.Errorf("ParseSpec(%s): %v", spec, err)
			continue
		}
		if s.path != want {
			t.Errorf("ParseSpec(%s) reads %s, want %s", spec, s.path, want)
		}
	}
}

// quote makes each string one word that a POSIX shell reads back as the
// string, whatever it holds: a single quote, a $( ), a backquote, a
// backslash, a line break, a ; and a glob among them. Each is run through
// sh, which prints the word it read. Planted breaks: quote written as
// strconv.Quote; a single quote left as it is.
func TestQuoteIsOneWordToAShell(t *testing.T) {
	for _, s := range []string{
		"/etc/fstab", "", "a b", "it's", "'", "''", `"`, "$(touch x)", "${HOME}", "`id`", `a\b`,
		"a\nb", "a;b", "*", "~", "!x", "-n", "a'b'c", `'"'"'`,
	} {
		out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", "printf %s "+quote(s)).Output()
		if err != nil {
			t.Errorf("sh read %s: %v", quote(s), err)
			continue
		}
		if string(out) != s {
			t.Errorf("sh read quote(%q), %s, as %q", s, quote(s), out)
		}
	}
}

// The remote command is sh running the one fixed script with the mode and
// the path as its arguments, each word quoted, and the script survives quote whole: it
// holds no single quote and no backslash. Planted break: the path joined
// unquoted.
func TestTheRemoteCommandQuotesEveryWord(t *testing.T) {
	if strings.ContainsAny(script, `'\`) {
		t.Fatalf("the script holds a single quote or a backslash, which a login shell may read in single quotes: %s", script)
	}
	if got, want := remoteCommand(modeRead, "/proc/cmdline"), "sh -c '"+script+"' sh 'read' '/proc/cmdline'"; got != want {
		t.Errorf("remoteCommand = %s, want %s", got, want)
	}
}
