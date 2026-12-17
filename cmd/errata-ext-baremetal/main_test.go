package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/ext/baremetal"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// The plugin, built once for the tests with the release's ldflags and a
// fake ssh in place of the system's: bin its bytes, and fakeDir the
// directory of the fake, which serves the files there (fakeSSH).
var (
	bin     []byte
	fakeDir string
)

func TestMain(m *testing.M) {
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, "the fake ssh is a shell script")
		os.Exit(0)
	}
	dir, err := os.MkdirTemp("", "errata-ext-baremetal-")
	code := 1
	if err == nil {
		fakeDir = dir
		err = setUp(dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	} else {
		code = m.Run()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

// fakeSSH is the ssh the built plugin runs. Each run writes its arguments
// to a file of its own, args.<pid>, each ended by a NUL, since errata may
// run two reads at once. When the file mode holds unresolved it fails as
// ssh does for a name that does not resolve; else it serves the file
// cmdline for a command that reads /proc/cmdline, the file shadow as sudo
// cat reads it for a read of /etc/shadow through sudo, the file gone for
// systemctl show of gone.service and the file unit for any other unit,
// behind the unit mark, the file mountinfo behind the mounts mark for the
// mount table, or the hidden mark where there is no such file, the file
// listening, marks and all, for the sockets, the file sshd_config for a
// read of /etc/ssh/sshd_config, the file under stat at the
// path a stat names, behind the stat mark unless it holds a mark of its
// own, or the missing mark where there is none, the file glob, marks and all, for any glob, and
// replies as the plugin's script does for
// nothing at the path to any other, each behind the script's mark. For the
// package nginx it answers as dpkg-query with the file package, and for
// telnetd as dpkg-query knowing no such package. For a tool read through
// sudo it serves the file named for the program, nft, sshd, auditctl,
// fail2ban-client or ufw, behind the sudo mark with the program's path,
// exiting with the status the file of that name and .status holds, or 0;
// for fail2ban-client's get logpath and get banip and ufw's status
// numbered, the file of the program's name and .logpath, .banip or
// .numbered; and for one as the ssh user it says the program needs root.
// For zpool and zfs, as the ssh user or through sudo, it serves the file
// named for the program behind the run or sudo mark, and the file of that
// name with .err after it on stderr where there is one. For journalctl and
// needrestart through sudo it serves the file of the program's name the
// same way, and for ethtool -k and systemctl show, which run as the ssh
// user, the file of the program's name behind the run mark. errata passes the plugin
// no PATH, so every program is named by its path, and echo is the shell's
// own.
const fakeSSH = `#!/bin/sh
printf '%s\0' "$@" > DIR/args.$$
if [ "$(/bin/cat DIR/mode)" = unresolved ]; then echo 'ssh: Could not resolve hostname nas1: Name or service not known' >&2; exit 255; fi
for last; do :; done
case "$last" in *"systemctl show"*"'gone.service'"*) echo errata-baremetal:unit; exec /bin/cat DIR/gone;; *"systemctl show"*) echo errata-baremetal:unit; exec /bin/cat DIR/unit;; esac
case "$last" in *"/proc/1/mountinfo"*) [ -e DIR/mountinfo ] || { echo errata-baremetal:hidden; exit 0; }; echo errata-baremetal:mounts; exec /bin/cat DIR/mountinfo;; *"/proc/net/"*) exec /bin/cat DIR/listening;; esac
case "$last" in *" 'read' '/proc/cmdline'") echo errata-baremetal:file; exec /bin/cat DIR/cmdline;; esac
case "$last" in *" 'read' '/etc/ssh/sshd_config'") echo errata-baremetal:file; exec /bin/cat DIR/sshd_config;; esac
case "$last" in *" 'stat' '"*|*" 'lstat' '"*) p=${last##*" '"}; f=DIR/stat${p%"'"}; [ -f "$f" ] || { echo errata-baremetal:missing; exit 0; }; case $(/bin/cat "$f") in errata-baremetal:*) exec /bin/cat "$f";; esac; echo errata-baremetal:stat; exec /bin/cat "$f";; esac
case "$last" in *" 'contents' '"*|*" 'paths' '"*) exec /bin/cat DIR/glob;; esac
case "$last" in *" 'sudo' '/etc/shadow'") echo errata-baremetal:sudo; exec /bin/cat DIR/shadow;; esac
case "$last" in *" sh 'sudo' 'fail2ban-client' 'get' "*"'logpath'") echo errata-baremetal:sudo /usr/sbin/fail2ban-client; exec /bin/cat DIR/fail2ban-client.logpath;; *" sh 'sudo' 'fail2ban-client' 'get' "*"'banip' '--with-time'") echo errata-baremetal:sudo /usr/sbin/fail2ban-client; exec /bin/cat DIR/fail2ban-client.banip;; *" sh 'sudo' 'ufw' 'status' 'numbered'") echo errata-baremetal:sudo /usr/sbin/ufw; exec /bin/cat DIR/ufw.numbered;; esac
case "$last" in *" sh 'sudo' 'nft' '-j' "*|*" sh 'sudo' 'sshd' '-T'"|*" sh 'sudo' 'auditctl' '-l'"|*" sh 'sudo' 'fail2ban-client' 'status' "*|*" sh 'sudo' 'ufw' 'status' 'verbose'") p=${last#*" sh 'sudo' '"}; p=${p%%"'"*}; echo errata-baremetal:sudo /usr/sbin/$p; /bin/cat DIR/$p; [ -e DIR/$p.status ] && exit $(/bin/cat DIR/$p.status); exit 0;; *" sh 'user' '"*) p=${last#*" sh 'user' '"}; p=${p%%"'"*}; echo errata-baremetal:needroot /usr/sbin/$p; exit 0;; esac
case "$last" in *" sh 'self' 'zpool' '"*|*" sh 'self' 'zfs' '"*|*" sh 'sudo' 'zpool' '"*|*" sh 'sudo' 'zfs' '"*) m=${last#*" sh '"}; m=${m%%"'"*}; p=${last#*" sh '$m' '"}; p=${p%%"'"*}; [ "$m" = self ] && m=run; echo errata-baremetal:$m /usr/sbin/$p; [ -f DIR/$p.err ] && /bin/cat DIR/$p.err >&2; exec /bin/cat DIR/$p;; esac
case "$last" in *" sh 'sudo' 'journalctl' '--list-boots' '-o' 'json'"|*" sh 'sudo' 'needrestart' '-b'") p=${last#*" sh 'sudo' '"}; p=${p%%"'"*}; echo errata-baremetal:sudo /usr/bin/$p; exec /bin/cat DIR/$p;; *" sh 'self' 'ethtool' '-k' "*|*" sh 'self' 'systemctl' 'show'") p=${last#*" sh 'self' '"}; p=${p%%"'"*}; echo errata-baremetal:run /usr/bin/$p; exec /bin/cat DIR/$p;; esac
case "$last" in *" sh 'nginx' '"*) echo errata-baremetal:dpkg 0; exec /bin/cat DIR/package;; *" sh 'telnetd' '"*) echo errata-baremetal:dpkg 1; exit 0;; esac
echo errata-baremetal:missing
`

// setUp writes the fake ssh into dir and builds the plugin to run it.
func setUp(dir string) error {
	ssh := filepath.Join(dir, "ssh")
	if err := os.WriteFile(ssh, []byte(strings.ReplaceAll(fakeSSH, "DIR", dir)), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "mode"), nil, 0o644); err != nil {
		return err
	}
	exe := filepath.Join(dir, "errata-ext-baremetal")
	pkg := "github.com/f-klement/errata/internal/ext/baremetal"
	ldflags := "-X " + pkg + ".Version=" + version + " -X " + pkg + ".sshProgram=" + ssh
	build := exec.CommandContext(context.Background(), "go", "build", "-ldflags", ldflags, "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("building errata-ext-baremetal: %w\n%s", err, out)
	}
	var err error
	bin, err = os.ReadFile(exe)
	return err
}

// host sets what the fake ssh serves: the host's /proc/cmdline, and
// whether its name resolves.
func host(t *testing.T, cmdline string, resolves bool) {
	t.Helper()
	mode := ""
	if !resolves {
		mode = "unresolved"
	}
	write(t, filepath.Join(fakeDir, "cmdline"), cmdline, 0o644)
	write(t, filepath.Join(fakeDir, "mode"), mode, 0o644)
	old, err := filepath.Glob(filepath.Join(fakeDir, "args.*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
}

// runs are the arguments of each run of the fake ssh since host set it.
func runs(t *testing.T) [][]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(fakeDir, "args.*"))
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"))
	}
	return out
}

// config holds the rule the acceptance names: the NAS boots with
// acpi_enforce_resources=lax, which the vendor's update reverts, read
// from /proc/cmdline over ssh; and a rule that a file stays off the host,
// which a missing file passes (ADR 0006), asked with stat.
const config = `checks:
  - id: acpi-lax
    reason: the fan driver loads only while the NAS boots with acpi_enforce_resources=lax
    scope: live
    provider: baremetal
    extract:
      cmdline: {live: {provider: baremetal, object: {host: admin@nas1, kernel: cmdline}, read: {regex: {pattern: '(?:^| )acpi_enforce_resources=(\S+)'}}}}
    allow_empty: [cmdline]
    assert: cmdline == ['lax']
  - id: no-stray-conf
    reason: the NAS loads no module options beside the ones its role writes
    scope: live
    provider: baremetal
    extract:
      stray: {live: {provider: baremetal, object: {host: admin@nas1, stat: /etc/modprobe.d/stray.conf}, read: {exists: {}}}}
    assert: stray == ['false']
`

// repo is a git repository holding config, with the plugin vendored at its
// sum and pinned in errata.lock with the variables its read names, as
// errata plugin install --vendor leaves one.
func repo(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), baremetal.Name, version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "baremetal "+version+" "+plugin.Platform()+" sha256:"+sum+" env="+strings.Join(baremetal.Env, ",")+"\n", 0o644)
	write(t, filepath.Join(root, "errata.yaml"), config, 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}

// The acceptance's check: errata reads /proc/cmdline through the plugin
// over ssh, and the rule holds on a host booted with
// acpi_enforce_resources=lax and is false on one booted without it, or
// with another value. ssh is run with the destination after -- and the
// fixed script reading /proc/cmdline. A file that is not on the host is
// false for exists, a value errata takes, and the rule that it stays off
// holds. Planted breaks: the lock's env left out, so the plugin's describe
// was refused; the plugin replying the cmdline under the path with its
// leading /, which errata refuses; the missing mark replied as an error.
func TestTheRuleThatTheHostBootsLaxReadsTheCmdlineOverSSH(t *testing.T) {
	root := repo(t)
	host(t, "BOOT_IMAGE=/boot/vmlinuz root=ZFS=boot-pool/ROOT acpi_enforce_resources=lax quiet\n", true)
	if code, out := check(t, root); code != cli.ExitOK || !strings.Contains(out, "ran 2, skipped 0") {
		t.Fatalf("booted lax: exit %d, want 0 with the rule run:\n%s", code, out)
	}
	var cmdline []string
	for _, args := range runs(t) {
		if strings.HasSuffix(args[len(args)-1], " sh 'read' '/proc/cmdline'") {
			cmdline = args
		}
	}
	if n := len(cmdline); n < 3 || cmdline[n-2] != "admin@nas1" || cmdline[n-3] != "--" {
		t.Errorf("ssh ran with %q, want a run with -- admin@nas1 and the script reading /proc/cmdline last", runs(t))
	}
	for _, booted := range []string{"BOOT_IMAGE=/boot/vmlinuz root=ZFS=boot-pool/ROOT quiet\n", "root=ZFS=boot-pool/ROOT acpi_enforce_resources=strict\n"} {
		host(t, booted, true)
		if code, out := check(t, root); code != cli.ExitErrata || !strings.Contains(out, "acpi-lax") || strings.Contains(out, "no-stray-conf") || strings.Contains(out, "UNKNOWN") {
			t.Errorf("booted with %q: exit %d, want 1 with the rule false:\n%s", booted, code, out)
		}
	}
}

// A host whose name does not resolve skips the rule with ssh's message:
// the run lacked the host, so the rule is neither unknown nor an erratum.
// Planted break: Could not resolve hostname left out of unreachable.
func TestAHostThatDoesNotResolveSkipsTheRule(t *testing.T) {
	root := repo(t)
	host(t, "", false)
	code, out := check(t, root)
	if code != cli.ExitOK || !strings.Contains(out, "skipped acpi-lax") || !strings.Contains(out, "skipped no-stray-conf") || !strings.Contains(out, "ssh cannot reach admin@nas1: ssh: Could not resolve hostname nas1") {
		t.Errorf("exit %d, want 0 with the rule skipped:\n%s", code, out)
	}
}

// An object the plugin would not read is refused when the config loads,
// through protocol 4's spec request, before ssh runs: a path that is not
// absolute, exists over file, which reads the file's bytes where stat
// asks only whether it is there, and stat under a reader other than
// exists and json, which would not read the document it replies. Planted
// breaks: the spec request left unanswered, so the load failed the entry
// for unknown at run; readBy taking every reader.
func TestAnObjectThePluginWouldNotReadIsRefusedAtLoad(t *testing.T) {
	root := repo(t)
	host(t, "quiet\n", true)
	for entry, want := range map[string]string{
		"object: {host: admin@nas1, kernel: cmdline}, read: {text: {pattern: '(x)'}}":            "",
		"object: {host: admin@nas1, file: etc/hosts}, read: {text: {pattern: '(x)'}}":            `file \"etc/hosts\" is not an absolute path`,
		"object: {host: admin@nas1, file: /etc/sudoers.d/x}, read: {exists: {}}":                 "exists asks whether a file is there, which stat asks without reading the file; write stat: /etc/sudoers.d/x",
		"object: {host: admin@nas1, sysctl: vm.swappiness}, read: {exists: {}}":                  "write stat: /proc/sys/vm/swappiness",
		"object: {host: admin@nas1, stat: /etc/ssh/sshd_config}, read: {text: {pattern: '(x)'}}": `stat /etc/ssh/sshd_config replies a JSON document, which text would not read as its fields; read it with json`,
	} {
		write(t, filepath.Join(root, "errata.yaml"), "checks:\n  - id: r\n    reason: r\n    scope: live\n    provider: baremetal\n    extract:\n      x: {live: {provider: baremetal, "+entry+"}}\n    allow_empty: [x]\n    assert: size(x) == 0\n", 0o644)
		code, out := check(t, root)
		if want == "" {
			if code != cli.ExitOK {
				t.Errorf("%s: exit %d, want 0:\n%s", entry, code, out)
			}
			continue
		}
		if code != cli.ExitUsage || !strings.Contains(out, "plugin errata-ext-baremetal "+version+" refuses the object") || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, want 2 naming %q:\n%s", entry, code, want, out)
		}
	}
	if got := runs(t); len(got) != 1 {
		t.Errorf("ssh ran %d times, want once, for the entry the plugin takes: %q", len(got), got)
	}
}
