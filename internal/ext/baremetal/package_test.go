package baremetal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pkgSpec is a read's spec of package n on nas1, as JSON.
func pkgSpec(n string) string { return `{"host":"nas1","package":"` + n + `"}` }

// A package name is taken when it is one by dpkg's rule or by rpm's, an
// architecture after it included, and names the reply's path
// package/<name>. Any other is refused before ssh starts: a leading -, a
// glob, a character a shell reads as syntax, a macro's % and braces, a /,
// an upper case architecture, a dpkg name of one character that rpm's
// rule refuses too, a name past maxPackage, any and native after the
// colon, which dpkg-query reads as no package, and a package beside a
// file. Planted breaks: the name not checked; rpm's rule letting a
// leading - through; maxPackage not checked; any let through.
func TestAPackageNameIsTakenByDpkgsOrRpmsRule(t *testing.T) {
	for n, want := range map[string]string{
		"openssh-server": "/package/openssh-server",
		"libc6:amd64":    "/package/libc6:amd64",
		"g++":            "/package/g++",
		"NetworkManager": "/package/NetworkManager",
		"bash.x86_64":    "/package/bash.x86_64",
		"_x":             "/package/_x",
		"a":              "/package/a",
	} {
		s, err := ParseSpec([]byte(pkgSpec(n)))
		if err != nil || s.path != want {
			t.Errorf("ParseSpec(%s) = %q, %v; want %s", pkgSpec(n), s.path, err, want)
		}
	}
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		pkgSpec("-oProxyCommand"):                          `package "-oProxyCommand" is no package name`,
		pkgSpec("ssh*"):                                    "is no package name",
		pkgSpec("ssh[d]"):                                  "is no package name",
		pkgSpec("ssh;id"):                                  "is no package name",
		pkgSpec("ssh id"):                                  "is no package name",
		pkgSpec("$(id)"):                                   "is no package name",
		pkgSpec("%{name}"):                                 "is no package name",
		pkgSpec("a/b"):                                     "is no package name",
		pkgSpec(".x"):                                      "is no package name",
		pkgSpec("libc6:AMD64"):                             "is no package name",
		pkgSpec("libc6:any"):                               `package "libc6:any" names any, which is no architecture`,
		pkgSpec("libc6:native"):                            `package "libc6:native" names native, which is no architecture`,
		pkgSpec(strings.Repeat("a", maxPackage+1)):         "is no package name",
		`{"host":"nas1","package":"x","file":"/x"}`:        "exactly one of file",
		`{"host":"nas1","package":"x","kernel":"cmdline"}`: "exactly one of file",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused package, with %q", f.args())
	}
	if _, err := ParseSpec([]byte(pkgSpec(strings.Repeat("a", maxPackage)))); err != nil {
		t.Errorf("a name of maxPackage bytes: %v", err)
	}
}

// The remote command for a package is sh running packageScript with the
// name and the two formats, each word quoted, and the script and the
// formats survive quote whole: no single quote, and no backslash but the
// format's \n. Planted break: the name joined unquoted.
func TestThePackageCommandQuotesEveryWord(t *testing.T) {
	if strings.ContainsAny(packageScript, `'\`) {
		t.Fatalf("the package script holds a single quote or a backslash: %s", packageScript)
	}
	for _, format := range []string{dpkgFormat, rpmFormat} {
		if strings.Contains(format, "'") || strings.Count(format, `\`) != 1 || !strings.HasSuffix(format, `\n`) {
			t.Errorf("the format %s holds a single quote, or a backslash other than its closing \\n", format)
		}
	}
	f := fakeSSH(t, "exit 0")
	readReply(t, pkgSpec("openssh-server"), 1<<20)
	args := f.args()
	want := "sh -c '" + packageScript + "' sh 'openssh-server' '${Status} ${Version}\\n' '%{NAME} %{ARCH} %|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\\n'"
	if got := args[len(args)-1]; got != want {
		t.Errorf("the remote command is\n%s\nwant\n%s", got, want)
	}
}

// managers puts a directory first on PATH for the test, holding sh and a
// fake program for each of programs, a shell script that records its
// arguments, each ended by a NUL, in <dir>/<name>.args and runs the body
// given. PATH holds nothing else, so the script finds only these by
// command -v. It returns the directory.
func managers(t *testing.T, programs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink("/bin/sh", filepath.Join(dir, "sh")); err != nil {
		t.Fatal(err)
	}
	for name, body := range programs {
		text := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + quote(filepath.Join(dir, name+".args")) + "\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// recorded are the arguments the fake program name ran with.
func recorded(t *testing.T, dir, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name+".args"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

// Fake package managers for the script's test: dpkg-query and rpm with
// the package installed, dpkg-query knowing no such package, as an rpm
// host with dpkg installed for building debs answers, and rpm saying it
// is not installed, in German unless LC_ALL is C, as rpm 4.16 on Rocky 9
// with its language files writes under LANG=de_DE.UTF-8. $4 is the name.
const (
	dpkgInstalled   = `printf 'install ok installed 1:9.2p1-2+deb12u3\n'`
	dpkgUnknown     = `echo "dpkg-query: no packages found matching $4" >&2; exit 1`
	rpmNotInstalled = `if [ "$LC_ALL" = C ]; then echo "package $4 is not installed"; else echo "Das Paket $4 ist nicht installiert"; fi; exit 1`
)

// rpmInstalled is a fake rpm with the package installed at 8.7p1-38.el9
// and no epoch.
var rpmInstalled = rpmAt("", "8.7p1-38.el9")

// rpmAt is a fake rpm with the package $4 installed at epoch e, "" for
// none, and VERSION-RELEASE v. It writes the line rpm 4.16 on Rocky 9
// writes for each of two query formats: the plugin's, which writes e and
// a colon before v where e is not "", and the one before it,
// %{VERSION}-%{RELEASE}, which writes v alone whatever the epoch, as
// openssl-libs 3.5.9-1.el9_9 for 1:3.5.9-1.el9_9 in rockylinux:9. Any
// other format is no answer.
func rpmAt(e, v string) string {
	if e != "" {
		e += ":"
	}
	return `case "$3" in ` +
		`'%{NAME} %{ARCH} %|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\n') printf '%s x86_64 ` + e + v + `\n' "$4";; ` +
		`'%{NAME} %{ARCH} %{VERSION}-%{RELEASE}\n') printf '%s x86_64 ` + v + `\n' "$4";; ` +
		`*) echo "the fake rpm knows no format $3" >&2; exit 9;; esac`
}

// rpm writes a package's epoch before its version, as dpkg-query does,
// since an epoch orders the version above every one without it, and a
// package with no epoch is written without one. Planted break: the
// format asks for VERSION-RELEASE alone, which reads openssl-libs 1:3.5.9
// as 3.5.9.
func TestAnRpmVersionKeepsItsEpoch(t *testing.T) {
	fakeSSH(t, thisHost)
	for _, c := range []struct{ epoch, want string }{
		{"1", "1:3.5.9-1.el9_9"},
		{"2", "2:3.5.9-1.el9_9"},
		{"", "3.5.9-1.el9_9"},
	} {
		managers(t, map[string]string{"rpm": rpmAt(c.epoch, "3.5.9-1.el9_9")})
		r := readReply(t, pkgSpec("openssl-libs"), 1<<20)
		if r.Error != nil || len(r.Files) != 1 || string(r.Files[0].Data) != c.want {
			t.Errorf("openssl-libs at epoch %q replied %+v, want %s", c.epoch, r, c.want)
		}
	}
}

// The script, run by the host's shell, asks dpkg-query where the host has
// it and rpm where the host has it, each with the format and the name as
// their own arguments, and under LC_ALL=C whatever locale the login
// brings. A host with neither is a gap. On a host with both, the version
// is the one manager's that has the package installed, no file comes only
// when both say it is not installed, and both having it is an error.
// Planted breaks: the format handed to dpkg-query unquoted in the script,
// so sh splits it at its space; rpm asked first; nomanager replied as no
// file; rpm left unasked where dpkg-query is on the host (the review's
// P3); LC_ALL=C dropped; one manager's version taken where both have the
// package.
func TestTheScriptAsksDpkgAndRpmElseIsAGap(t *testing.T) {
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	fakeSSH(t, thisHost)
	const none, gap = "<none>", "<gap>"
	for _, c := range []struct {
		dpkg, rpm, want string
	}{
		{dpkgInstalled, "", "1:9.2p1-2+deb12u3"},
		{dpkgUnknown, "", none},
		{"", rpmInstalled, "8.7p1-38.el9"},
		{"", rpmNotInstalled, none},
		{"", "", gap},
		{dpkgUnknown, rpmInstalled, "8.7p1-38.el9"},
		{dpkgInstalled, rpmNotInstalled, "1:9.2p1-2+deb12u3"},
		{dpkgUnknown, rpmNotInstalled, none},
		{dpkgInstalled, rpmInstalled, "error: openssh-server on nas1 is installed through both dpkg and rpm, as dpkg 1:9.2p1-2+deb12u3 and rpm 8.7p1-38.el9"},
	} {
		programs := map[string]string{}
		if c.dpkg != "" {
			programs["dpkg-query"] = c.dpkg
		}
		if c.rpm != "" {
			programs["rpm"] = c.rpm
		}
		dir := managers(t, programs)
		r := readReply(t, pkgSpec("openssh-server"), 1<<20)
		var ok bool
		switch {
		case c.want == none:
			ok = r.Files != nil && len(r.Files) == 0 && r.Error == nil && r.Gap == nil
		case c.want == gap:
			ok = r.Gap != nil && *r.Gap == "nas1 has neither dpkg-query nor rpm, so it names no installed package" && r.Error == nil
		case strings.HasPrefix(c.want, "error: "):
			ok = r.Error != nil && strings.Contains(*r.Error, strings.TrimPrefix(c.want, "error: "))
		default:
			ok = r.Error == nil && len(r.Files) == 1 && r.Files[0].Path == "package/openssh-server" && string(r.Files[0].Data) == c.want
		}
		if !ok {
			t.Errorf("a host with dpkg-query %q and rpm %q replied %+v, want %s", c.dpkg, c.rpm, r, c.want)
		}
		if c.dpkg != "" {
			if got, want := recorded(t, dir, "dpkg-query"), []string{"-W", "-f", `${Status} ${Version}\n`, "openssh-server"}; !slices.Equal(got, want) {
				t.Errorf("dpkg-query ran with %q, want %q", got, want)
			}
		}
		if c.rpm != "" {
			if got, want := recorded(t, dir, "rpm"), []string{"-q", "--qf", `%{NAME} %{ARCH} %|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\n`, "openssh-server"}; !slices.Equal(got, want) {
				t.Errorf("rpm ran with %q, want %q", got, want)
			}
		}
	}
}

// rpmOpenFailed is a fake rpm that cannot open its database, as rpm
// 4.16 on rockylinux:9 writes for a user that may not read
// /var/lib/rpm: its errors on stderr, then on stdout that the package is
// not installed, installed or not, and status 1. Asked for its %_dbpath
// it names db.
func rpmOpenFailed(db string) string {
	return `case "$1" in --eval) printf '%s\n' ` + quote(db) + `;; *) ` +
		`printf 'error: Unable to open sqlite database /var/lib/rpm/rpmdb.sqlite: unable to open database file\nerror: cannot open Packages index using sqlite - Operation not permitted (1)\nerror: cannot open Packages database in /var/lib/rpm\n' >&2; ` +
		`echo "package $4 is not installed"; exit 1;; esac`
}

// A host with no rpm database is not asked: where rpm's %_dbpath is not
// there, under a directory the user may search, or is an empty directory
// the user may list, the read runs no query, which could make the database,
// and the package is not installed, or dpkg's version beside dpkg. Anything
// else runs the query, and rpm that cannot open its database says on stdout
// that the package is not installed, so its stderr decides: an error,
// beside dpkg too, where the directory holds a database, cannot be listed,
// is a file or a link to nothing, sits under a parent that is no directory,
// or where %_dbpath is no clean absolute path: a relative one, or one
// followed by a warning. Planted breaks: rpm's stderr left out of what the
// script reads; a directory that cannot be listed taken as empty; one that
// holds a database taken as empty; the error left without what rpm wrote; a
// link to nothing taken as no directory; the parent's test dropped; the
// test of the path's letters dropped; a relative path taken; the @ of a
// home realmd makes left out of the path's letters.
func TestAnRpmWithNoDatabaseIsNotAsked(t *testing.T) {
	fakeSSH(t, thisHost)
	held, empty, files := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(held, "rpmdb.sqlite"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(files, "rpm")
	if err := os.WriteFile(file, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	// realmd and SSSD make a home such as /home/u@corp.example.
	home := filepath.Join(files, "u@corp.example")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(files, "dangling")
	if err := os.Symlink(filepath.Join(files, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	const none = "<none>"
	const failed = "error: rpm on nas1 failed with status 1 asking after openssh-server, writing \"error: Unable to open sqlite database"
	listFails := `exit 2`
	tr, err := exec.LookPath("tr")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		db, dpkg, ls, want string
	}{
		{held, "", "", failed},
		{held, dpkgInstalled, "", failed},
		{filepath.Join(empty, "none"), "", "", none},
		{filepath.Join(empty, "none"), dpkgUnknown, "", none},
		{filepath.Join(empty, "none"), dpkgInstalled, "", "1:9.2p1-2+deb12u3"},
		{empty, "", "", none},
		{filepath.Join(home, ".rpmdb"), "", "", none},
		{empty, dpkgUnknown, "", none},
		{empty, dpkgInstalled, "", "1:9.2p1-2+deb12u3"},
		{empty, "", listFails, failed},
		{empty, dpkgInstalled, listFails, failed},
		{file, "", "", failed},
		{dangling, "", "", failed},
		{filepath.Join(file, "none"), "", "", failed},
		{filepath.Join(empty, "none") + "\nwarning: a macro file is unreadable", "", "", failed},
		{"./errata-no-such-rpmdb", "", "", failed},
		{"%_dbpath", "", "", failed},
		{"", "", "", failed},
	} {
		programs := map[string]string{"rpm": rpmOpenFailed(c.db), "ls": `exec /bin/ls "$@"`, "tr": "exec " + quote(tr) + ` "$@"`}
		if c.ls != "" {
			programs["ls"] = c.ls
		}
		if c.dpkg != "" {
			programs["dpkg-query"] = c.dpkg
		}
		dir := managers(t, programs)
		r := readReply(t, pkgSpec("openssh-server"), 1<<20)
		var ok bool
		switch {
		case c.want == none:
			ok = r.Files != nil && len(r.Files) == 0 && r.Error == nil && r.Gap == nil
		case strings.HasPrefix(c.want, "error: "):
			ok = r.Error != nil && strings.Contains(*r.Error, strings.TrimPrefix(c.want, "error: "))
		default:
			ok = r.Error == nil && len(r.Files) == 1 && string(r.Files[0].Data) == c.want
		}
		if !ok {
			t.Errorf("rpm whose %%_dbpath is %q, beside dpkg-query %q, replied %+v, want %s", c.db, c.dpkg, r, c.want)
		}
		if queried := recorded(t, dir, "rpm")[0] == "-q"; queried != (c.want == failed) {
			t.Errorf("rpm whose %%_dbpath is %q: queried %t, want %t", c.db, queried, c.want == failed)
		}
	}
}

// On a host with dpkg, as the machine running the test may be, the read
// gives the version dpkg-query gives for dpkg itself, which a dpkg host
// always has installed, and no file for a package no repository names.
func TestTheRealDpkgQueryReadsAVersionAndNoFile(t *testing.T) {
	want, err := exec.CommandContext(t.Context(), "dpkg-query", "-W", "-f", "${Version}", "dpkg").Output()
	if err != nil {
		t.Skip("this machine has no dpkg:", err)
	}
	fakeSSH(t, thisHost)
	if r := readReply(t, pkgSpec("dpkg"), 1<<20); len(r.Files) != 1 || string(r.Files[0].Data) != string(want) {
		t.Errorf("a read of dpkg replied %+v, want %s", r, want)
	}
	if r := readReply(t, pkgSpec("errata-no-such-package"), 1<<20); r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
		t.Errorf("a read of a package dpkg does not know replied %+v, want no file", r)
	}
}

// rpmCannotOpen is what rpm writes on stderr when it cannot open its
// database, which the script reads with its stdout and before it: rpm
// 4.16 on rockylinux:9 as a user /var/lib/rpm or rpmdb.sqlite is shut
// to, and rpm 4.20 on debian:13 with no database at all. rpm 4.18 on
// debian:12 keeps its database in the user's home and writes one line
// where the user has none.
const rpmCannotOpen = "error: Unable to open sqlite database /var/lib/rpm/rpmdb.sqlite: unable to open database file\n" +
	"error: cannot open Packages index using sqlite - Operation not permitted (1)\n" +
	"error: cannot open Packages database in /var/lib/rpm\n"

// What dpkg-query and rpm write is read as the package manager means it: a
// version for a package installed, no file for one that is not, which
// exists reads as false and every other reader as unknown, and an error for
// anything that is neither, never an empty version that a rule with
// allow_empty would pass. Planted breaks: config-files read as installed; a
// half-configured package read as not installed; an installed line with no
// version read as an empty version; dpkg-query's status 2 read as not
// installed; rpm's status 1 read as not installed whatever it wrote; rpm's
// status nodb read as not installed whatever came after it; a line of
// another package rpm matched by its version taken; two versions read as
// the first; an upper case name read through dpkg; triggers-awaited read as
// an error; a query that exited 0 and wrote nothing read as not installed;
// a manager whose rule refuses the name refused beside the other; a version
// taken where both managers have one; answers in another order or twice
// read as answers; rpm's epoch of 0 kept; one version of two architectures
// read as two versions.
func TestAQuerysAnswerIsAVersionNoFileOrAnError(t *testing.T) {
	const none, gap = "<none>", "<gap>"
	for _, c := range []struct {
		pkg, out, want string
	}{
		{"nginx", "dpkg 0\ninstall ok installed 1.22.1-9", "1.22.1-9"},
		{"nginx", "dpkg 0\ninstall ok triggers-pending 1.22.1-9", "1.22.1-9"},
		{"nginx", "dpkg 0\ninstall ok triggers-awaited 1.22.1-9", "1.22.1-9"},
		{"nginx", "dpkg 0\nhold ok installed 1.22.1-9\n", "1.22.1-9"},
		{"libc6", "dpkg 0\ninstall ok installed 2.36-9\ninstall ok installed 2.36-9\n", "2.36-9"},
		{"nginx", "dpkg 0\ndeinstall ok config-files 1.22.1-9", none},
		{"nginx", "dpkg 0\nunknown ok not-installed ", none},
		{"nginx", "dpkg 1\n", none},
		{"nginx", "dpkg 0\ninstall ok half-configured 1.22.1-9", "error: nginx on nas1 is half-configured, neither installed nor removed"},
		{"nginx", "dpkg 0\ninstall ok installed ", "error: dpkg-query on nas1 says nginx is installed and writes no version"},
		{"nginx", "dpkg 0\n1.22.1-9", `error: dpkg-query on nas1 wrote "1.22.1-9" for nginx, not a package's status and version`},
		{"nginx", "dpkg 2\n", "error: dpkg-query on nas1 failed with status 2 asking after nginx"},
		{"libc6", "dpkg 0\ninstall ok installed 2.36-9\ninstall ok installed 2.37-1\n", "error: libc6 on nas1 is installed in 2 versions, 2.36-9, 2.37-1; where they differ by architecture, name one"},
		{"NetworkManager", "dpkg 1\n", `error: package "NetworkManager" is no dpkg package name, and nas1 has dpkg`},
		{"nginx", "dpkg 0\n", "error: dpkg on nas1 exited 0 and wrote nothing for nginx"},
		{"nginx", "dpkg 0\n\n", "error: dpkg on nas1 exited 0 and wrote nothing for nginx"},
		{"bash", "rpm 0\nbash x86_64 5.1.8-9.el9", "5.1.8-9.el9"},
		{"openssl-libs", "rpm 0\nopenssl-libs x86_64 1:3.5.9-1.el9_9", "1:3.5.9-1.el9_9"},
		{"perl-base", "rpm 0\nperl-base x86_64 0:2.27-481.el9", "2.27-481.el9"},
		{"march", "rpm 0\nmarch i686 1.0-1\nmarch x86_64 1.0-1\n", "1.0-1"},
		{"bash.x86_64", "rpm 0\nbash x86_64 5.1.8-9.el9", "5.1.8-9.el9"},
		{"bash", "rpm 1\npackage bash is not installed", none},
		{"bash-5.1", "rpm 0\nbash x86_64 5.1.8-9.el9", none},
		{"bash", "rpm 1\n" + rpmCannotOpen + "package bash is not installed\n", `error: rpm on nas1 failed with status 1 asking after bash, writing "error: Unable to open sqlite database`},
		{"bash", "rpm nodb\n\n", none},
		{"bash", "rpm nodb\n", none},
		{"bash", "dpkg 0\ninstall ok installed 5.2.15-2+b13\n\nerrata-baremetal:rpm 1\nerror: cannot open Packages database in /nonexistent/.rpmdb\npackage bash is not installed\n", "error: rpm on nas1 failed with status 1 asking after bash"},
		{"bash", "rpm nodb\n" + rpmCannotOpen, "error: rpm on nas1 failed with status nodb asking after bash"},
		{"bash", "rpm nodb\npackage bash is not installed\n", "error: rpm on nas1 failed with status nodb asking after bash"},
		{"bash", "rpm 1\npackage bash is not installed\nerror: cannot open Packages database in /var/lib/rpm\n", "error: rpm on nas1 failed with status 1 asking after bash"},
		{"bash", "dpkg 0\ninstall ok installed 5.2.37-2+b10\n\nerrata-baremetal:rpm 1\n" + rpmCannotOpen + "package bash is not installed\n", "error: rpm on nas1 failed with status 1 asking after bash"},
		{"bash", "dpkg 0\ninstall ok installed 5.2.37-2+b10\n\nerrata-baremetal:rpm nodb\n\n", "5.2.37-2+b10"},
		{"errata-nope", "dpkg 1\n\nerrata-baremetal:rpm nodb\n\n", none},
		{"bash", "dpkg 2\n\nerrata-baremetal:rpm nodb\n\n", "error: dpkg-query on nas1 failed with status 2"},
		{"kernel", "rpm 0\nkernel x86_64 5.14.0-1.el9\nkernel x86_64 5.14.0-2.el9\n", "error: kernel on nas1 is installed in 2 versions"},
		{"bash", "rpm 0\nbash 5.1.8-9.el9", `error: rpm on nas1 wrote "bash 5.1.8-9.el9" for bash, not a package's name, architecture and version`},
		{"libc6:amd64", "rpm 1\npackage libc6:amd64 is not installed\n", `error: package "libc6:amd64" is no rpm package name, and nas1 has rpm`},
		{"bash", "rpm 0\n", "error: rpm on nas1 exited 0 and wrote nothing for bash"},
		{"bash", "rpm 1\nDas Paket bash ist nicht installiert\n", "error: rpm on nas1 failed with status 1 asking after bash"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:rpm 1\npackage nginx is not installed\n", none},
		{"nginx", "dpkg 0\ninstall ok installed 1.22.1-9\n\nerrata-baremetal:rpm 1\npackage nginx is not installed\n", "1.22.1-9"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:rpm 0\nnginx x86_64 1.22.1-3.el9\n", "1.22.1-3.el9"},
		{"nginx", "dpkg 0\ninstall ok installed 1.22.1-9\n\nerrata-baremetal:rpm 0\nnginx x86_64 1.22.1-3.el9\n", "error: nginx on nas1 is installed through both dpkg and rpm, as dpkg 1.22.1-9 and rpm 1.22.1-3.el9"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:rpm 0\n\n", "error: rpm on nas1 exited 0 and wrote nothing for nginx"},
		{"nginx", "dpkg 0\n\nerrata-baremetal:rpm 1\npackage nginx is not installed\n", "error: dpkg on nas1 exited 0 and wrote nothing for nginx"},
		{"nginx", "dpkg 2\n\nerrata-baremetal:rpm 0\nnginx x86_64 1.22.1-3.el9\n", "error: dpkg-query on nas1 failed with status 2 asking after nginx"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:rpm\n\n", "error: rpm on nas1 failed with status  asking after nginx"},
		{"NetworkManager", "dpkg 1\n\nerrata-baremetal:rpm 0\nNetworkManager x86_64 1.46.0-1.el9\n", "1.46.0-1.el9"},
		{"libc6:amd64", "dpkg 0\ninstall ok installed 2.36-9\n\nerrata-baremetal:rpm 1\npackage libc6:amd64 is not installed\n", "2.36-9"},
		{"nginx", "rpm 1\npackage nginx is not installed\n\nerrata-baremetal:dpkg 0\ninstall ok installed 1.22.1-9\n", "error: ssh to nas1 answered without the read script's mark"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:dpkg 0\ninstall ok installed 1.22.1-9\n", "error: ssh to nas1 answered without the read script's mark"},
		{"nginx", "dpkg 1\n\nerrata-baremetal:nomanager\n", "error: ssh to nas1 answered without the read script's mark"},
		{"bash", "nomanager\n", gap},
		{"bash", "file\n5.1", "error: ssh to nas1 answered without the read script's mark"},
		{"bash", "apt 0\n5.1", "error: ssh to nas1 answered without the read script's mark"},
	} {
		fakeSSH(t, "printf %s "+quote(mark+c.out))
		r := readReply(t, pkgSpec(c.pkg), 1<<20)
		var ok bool
		switch {
		case c.want == none:
			ok = r.Files != nil && len(r.Files) == 0 && r.Error == nil && r.Gap == nil
		case c.want == gap:
			ok = r.Gap != nil && r.Error == nil
		case strings.HasPrefix(c.want, "error: "):
			ok = r.Error != nil && strings.Contains(*r.Error, strings.TrimPrefix(c.want, "error: "))
		default:
			ok = len(r.Files) == 1 && r.Files[0].Path == "package/"+c.pkg && string(r.Files[0].Data) == c.want
		}
		if !ok {
			t.Errorf("package %s answered %q replied %+v, want %s", c.pkg, c.out, r, c.want)
		}
	}
}

// A package read's stdout is bound by its own answer, not by the file
// bound max_bytes sets: a version and its path that come to max_bytes
// exactly are read, though the status line around the version is longer;
// one byte less is an error; and a query that writes past
// maxPackageOutput is an error that names the query, under any max_bytes.
// A read that fails otherwise names the package, not its reply path.
// Planted breaks: the bound sized as a file's, from max_bytes; the
// version's check against max_bytes left out; the bound's error left to
// the file's message; subject naming a package by its reply path.
func TestAPackageReadIsBoundByItsOwnAnswer(t *testing.T) {
	fakeSSH(t, "printf %s "+quote(mark+"dpkg 0\ninstall ok installed 1.22.1-9\n"))
	fits := int64(len("package/nginx") + len("1.22.1-9"))
	if r := readReply(t, pkgSpec("nginx"), fits); len(r.Files) != 1 || string(r.Files[0].Data) != "1.22.1-9" {
		t.Errorf("a version within max_bytes %d replied %+v", fits, r)
	}
	if r := readReply(t, pkgSpec("nginx"), fits-1); r.Error == nil || *r.Error != "the version of nginx on nas1, with its path, is more than max_bytes, 20" {
		t.Errorf("a version past max_bytes replied %+v, want an error", r)
	}
	fakeSSH(t, `echo errata-baremetal:rpm 0; printf "%5000s" x; exec sleep 60`)
	if r := readReply(t, pkgSpec("kernel"), 1<<20); r.Error == nil || *r.Error != "the queries for kernel on nas1 wrote more than 4096 bytes" {
		t.Errorf("a query past its bound replied %+v, want its error", r)
	}
	fakeSSH(t, "exit 3")
	if r := readReply(t, pkgSpec("nginx"), 1<<20); r.Error == nil || *r.Error != "reading package nginx on nas1 failed with status 3" {
		t.Errorf("a read that failed replied %+v, want its error to name the package", r)
	}
}
