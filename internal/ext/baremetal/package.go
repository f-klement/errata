package baremetal

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The names a package read takes, each package manager's own rule. dpkg's
// is Debian Policy's (5.6.1): lower case letters, digits and +.-, two
// characters at the least, starting with a letter or digit, and an
// architecture after a colon, as dpkg-query takes libc6:amd64. rpm's is
// the characters rpmbuild takes in a Name, without the % and braces of a
// macro, starting with a letter, digit or _, and an architecture after a
// dot, as rpm -q takes bash.x86_64. Neither starts with -, so no name can
// reach dpkg-query or rpm as an option, and neither holds a character a
// shell reads as syntax, nor a glob, which dpkg-query -W would match
// against every package it knows.
var (
	dpkgName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+(:[a-z0-9-]+)?$`)
	rpmName  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]*$`)
)

// maxPackage is the longest package name a read takes.
const maxPackage = 256

// packageModule is package: a package whose installed version the read
// asks dpkg or rpm for.
var packageModule = module{
	key: "package", takes: "a package's name",
	set:       func(s Spec) bool { return s.Package != "" },
	modifiers: noModifiers, parse: parseNothing,
	path:     func(s Spec) (string, error) { return packagePath(s.Package), checkPackage(s.Package) },
	kind:     always(kindPackage),
	tool:     noTool,
	sudo:     sudoNever,
	document: noDocument,
	exists:   thereAlways,
}

// checkPackage refuses n unless it is a package name by dpkg's rule or by
// rpm's. Which applies is the host's to say, so the read takes a name of
// either, and the answer refuses a name the host's manager would not
// (packageAnswer).
func checkPackage(n string) error {
	if len(n) > maxPackage || !dpkgName.MatchString(n) && !rpmName.MatchString(n) {
		return fmt.Errorf("package %q is no package name: dpkg's are lower case letters, digits and +.-, with an architecture after a colon, and rpm's letters, digits and ._+-, neither starting with -", n)
	}
	if _, arch, _ := strings.Cut(n, ":"); notArch[arch] {
		return fmt.Errorf("package %q names %s, which is no architecture: dpkg-query reads it as a package it does not know, so the package would read as not installed; leave the architecture off to read the package for every architecture", n, arch)
	}
	return nil
}

// notArch are the words dpkg takes after a package's colon in a
// dependency, any and native, which are no architecture a package is
// installed for: dpkg-query -W libc6:any finds no package.
var notArch = map[string]bool{"any": true, "native": true}

// packagePath is the reply's path of a read of package n, with a / before
// it as Spec's path keeps it: no file on the host is read, so the path
// names the package.
func packagePath(n string) string { return "/package/" + n }

// The formats each manager writes a package's state in, handed to the
// script as arguments, since the script holds no $ that sh would expand
// in its place. dpkg-query writes its Status, want, error flag and state,
// and the Version; rpm the Name, the Arch and EPOCH:VERSION-RELEASE, the
// epoch and its colon only where the package has one, as dpkg writes its
// own, since rpm orders an epoch above any version and VERSION-RELEASE
// alone reads 1:3.5.9 as 3.5.9. The Name is there since rpm -q takes
// name-version as a name too, and the Name tells them apart.
// Each \n ends a package's line, and a login shell, fish's and csh's
// among them, keeps it as written inside the single quotes quote writes.
const (
	dpkgFormat = `${Status} ${Version}\n`
	rpmFormat  = `%{NAME} %{ARCH} %|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\n`
)

// packageScript is the program the plugin runs on a host for a package,
// by sh, with the name as $1 and the two formats as $2 and $3. It asks
// dpkg-query where the host has it, and rpm where the host has it, both
// on a host with both, found by command -v. For each it writes
// errata-baremetal:dpkg or errata-baremetal:rpm with the query's exit
// status on a line of its own, then what the query wrote and a newline;
// on a host with neither it writes errata-baremetal:nomanager. What
// dpkg-query wrote is its stdout. dpkg-query that cannot open its
// database exits 2, which says so on its own.
//
// rpm writes to the host on a read where it finds no database: rpm 4.18 on
// debian:12 keeps it in the user's home, %_dbpath ~/.rpmdb, and makes one
// there of 217 KB on its first query, and rpm as root makes one in an empty
// /var/lib/rpm, which debian:13 ships. A read should not write, so the
// script asks rpm for its %_dbpath first, which writes nothing, and runs no
// query where the host has no database: the directory is not there, or it
// is there, empty, and the ssh user may list it. It then writes the status
// nodb and nothing after it. It reads the directory as not there only where
// its parent is a directory the user may search, so a directory hidden from
// the user is never read as none, and it takes a %_dbpath only of an
// absolute path of letters, digits and /._+@-, so a word rpm did not expand
// or a warning beside the path is never a directory that is not there. Any
// other %_dbpath runs the query as before, so on debian:12 a home whose
// path holds a space gets a ~/.rpmdb.
//
// What rpm's query wrote is its stdout and stderr together. rpm that
// cannot open its database still exits 1 and writes "package X is not
// installed" on stdout, as for a package it knows is not installed, and
// writes why only on stderr. So the answer reads the two together, and
// status 1 with an error beside that line is no answer: rockylinux:9,
// fedora 45 and debian:13 with the directory or the database shut to the
// user, and debian:12 for a user with no home, where its rpm keeps the
// database.
//
// Neither query writes a line that starts with the mark, so the mark
// parts one answer from the next. LC_ALL=C keeps rpm's "is not
// installed" in English, which the answer reads, and the ranges of the
// path's letters ASCII. Like script it holds no single quote and no
// backslash, and no ! that a login shell of csh could read as history.
const packageScript = `n=$1; LC_ALL=C; export LC_ALL; m=; ` +
	`if command -v dpkg-query >/dev/null 2>&1; then m=1; o=$(dpkg-query -W -f "$2" "$n"); s=$?; echo errata-baremetal:dpkg $s; printf %s "$o"; echo; fi; ` +
	`if command -v rpm >/dev/null 2>&1; then m=1; d=$(rpm --eval %_dbpath 2>/dev/null); ` +
	`case $d in /?*) q=${d%/*};; *) d=;; esac; [ -z "$(printf %s "$d" | tr -d /._+@A-Za-z0-9-)" ] || d=; ` +
	`if [ -n "$d" ] && [ -d "${q:-/}" ] && [ -x "${q:-/}" ] && { [ ! -e "$d" ] && [ ! -L "$d" ] || { [ -d "$d" ] && l=$(ls -A "$d" 2>/dev/null) && [ -z "$l" ]; }; }; ` +
	`then s=nodb; o=; else o=$(rpm -q --qf "$3" "$n" 2>&1); s=$?; fi; ` +
	`echo errata-baremetal:rpm $s; printf %s "$o"; echo; fi; ` +
	`[ -n "$m" ] || echo errata-baremetal:nomanager`

// packageCommand is the command ssh sends the host to ask after package
// n: sh running packageScript with n and the formats, every word quoted.
func packageCommand(n string) string {
	return strings.Join([]string{"sh", "-c", quote(packageScript), "sh", quote(n), quote(dpkgFormat), quote(rpmFormat)}, " ")
}

// maxPackageOutput is the most a package query may write after the mark:
// a line for each architecture or version installed, which a host with
// many kernels under rpm writes a few of, and never max_bytes' worth.
const maxPackageOutput = 4096

// packageOutputMax is the bound on a package read's stdout: the longest
// mark and maxPackageOutput.
const packageOutputMax = int64(len(mark+"nomanager\n")) + maxPackageOutput

// packageOutcome is the reply of a package read, which ended with err:
// past its bound behind a mark an error that names the query, a run that
// exited 0 its answer (packageAnswer), and the rest as for a file
// (outcome).
func (r run) packageOutcome(err error, maxBytes int64, name string) ([]wire.File, string, error) {
	switch {
	case r.over && bytes.HasPrefix(r.out, []byte(mark)):
		return nil, "", fmt.Errorf("the queries for %s on %s wrote more than %d bytes", r.spec.Package, r.spec.Host, maxPackageOutput)
	case err == nil && !r.over:
		return r.packageAnswer(name, maxBytes)
	}
	return r.outcome(err, maxBytes, name)
}

// packageAnswer is the reply of a package read that exited 0: the version
// installed, one file under name, no file when the package is not
// installed, a gap on a host with neither dpkg nor rpm, or an error. Its
// version and name come to at most maxBytes, as a file's would.
func (r run) packageAnswer(name string, maxBytes int64) ([]wire.File, string, error) {
	if string(r.out) == mark+"nomanager\n" {
		return nil, r.spec.Host + " has neither dpkg-query nor rpm, so it names no installed package", nil
	}
	version, err := r.packageVersion()
	switch {
	case errors.Is(err, errNotInstalled):
		return []wire.File{}, "", nil
	case err != nil:
		return nil, "", err
	case int64(len(name)+len(version)) > maxBytes:
		return nil, "", fmt.Errorf("the version of %s on %s, with its path, is more than max_bytes, %d", r.spec.Package, r.spec.Host, maxBytes)
	}
	return []wire.File{{Path: name, Data: []byte(version)}}, "", nil
}

// query is what the script wrote for one package manager: its name, the
// query's exit status, and what the query wrote on stdout.
type query struct{ manager, status, out string }

// queries are the answers out holds, one for each package manager the
// script asked, and false for output of any other shape: not starting
// with the mark, or naming managers other than dpkg, rpm, or dpkg then
// rpm.
func queries(out string) ([]query, bool) {
	var qs []query
	for line := range strings.Lines(out) {
		word, ok := strings.CutPrefix(line, mark)
		switch {
		case ok:
			manager, status, _ := strings.Cut(strings.TrimSuffix(word, "\n"), " ")
			qs = append(qs, query{manager: manager, status: status})
		case len(qs) == 0:
			return nil, false
		default:
			qs[len(qs)-1].out += line
		}
	}
	managers := make([]string, len(qs))
	for i := range qs {
		managers[i] = qs[i].manager
		qs[i].out = strings.TrimSuffix(qs[i].out, "\n")
	}
	switch strings.Join(managers, " ") {
	case "dpkg", "rpm", "dpkg rpm":
		return qs, true
	}
	return nil, false
}

// packageVersion is the version the host's package managers say is
// installed: the one version where one manager has the package, an
// error where both have it, errNotInstalled where every manager asked
// says it is not installed, and an error for a run without the mark or
// any answer that is an error.
func (r run) packageVersion() (string, error) {
	qs, ok := queries(string(r.out))
	if !ok {
		return "", r.unmarked()
	}
	var installed []string
	for _, q := range qs {
		v, err := r.managerVersion(q, len(qs) == 1)
		switch {
		case errors.Is(err, errNotInstalled):
		case err != nil:
			return "", err
		default:
			installed = append(installed, q.manager+" "+v)
		}
	}
	switch len(installed) {
	case 0:
		return "", errNotInstalled
	case 1:
		_, v, _ := strings.Cut(installed[0], " ")
		return v, nil
	}
	return "", fmt.Errorf("%s on %s is installed through both dpkg and rpm, as %s, so no one version is the host's", r.spec.Package, r.spec.Host, strings.Join(installed, " and "))
}

// managerVersion is the version q, one manager's answer, says is
// installed. A query that exited 0 and wrote nothing is an error: both
// write a line for each package they match, so the empty answer is no
// answer, and never a package not installed. A name the manager's rule
// refuses is an error where the manager is the host's only one, alone;
// beside the other manager it is asked all the same, and the manager's
// answer stands.
func (r run) managerVersion(q query, alone bool) (string, error) {
	switch {
	case q.status == "0" && strings.TrimSpace(q.out) == "":
		return "", fmt.Errorf("%s on %s exited 0 and wrote nothing for %s, which says neither that it is installed nor that it is not", q.manager, r.spec.Host, r.spec.Package)
	case q.manager == "dpkg":
		return r.dpkgVersion(q.status, q.out, alone)
	}
	return r.rpmVersion(q.status, q.out, alone)
}

// errNotInstalled is a query's answer that the package is not installed.
var errNotInstalled = errors.New("not installed")

// dpkgVersion is the version dpkg-query's status and output say is
// installed, refusing a name dpkg's rule does not take on a host where
// dpkg is alone: errNotInstalled when it knows no such package (status 1) or
// none of its lines is installed, else the one version installed.
func (r run) dpkgVersion(status, out string, alone bool) (string, error) {
	switch {
	case alone && !dpkgName.MatchString(r.spec.Package):
		return "", fmt.Errorf("package %q is no dpkg package name, and %s has dpkg: lower case letters, digits and +.-, with an architecture after a colon", r.spec.Package, r.spec.Host)
	case status == "1":
		return "", errNotInstalled
	case status != "0":
		return "", r.queryFailed("dpkg-query", status, out)
	}
	var versions []string
	for line := range strings.Lines(out) {
		v, err := r.dpkgLine(line)
		if err != nil {
			return "", err
		}
		if v != "" {
			versions = append(versions, v)
		}
	}
	return r.oneVersion(versions)
}

// dpkgLine is the version a line of dpkg-query's output says is
// installed, "" for a package dpkg knows and has not installed, or has
// removed and kept the configuration of, and an error for one dpkg left
// half way, whose files may or may not be there.
func (r run) dpkgLine(line string) (string, error) {
	f := strings.Fields(line)
	if len(f) != 4 && len(f) != 3 {
		return "", fmt.Errorf("dpkg-query on %s wrote %q for %s, not a package's status and version", r.spec.Host, line, r.spec.Package)
	}
	switch f[2] {
	case "not-installed", "config-files":
		return "", nil
	case "installed", "triggers-pending", "triggers-awaited":
		if len(f) == 3 {
			return "", fmt.Errorf("dpkg-query on %s says %s is installed and writes no version", r.spec.Host, r.spec.Package)
		}
		return f[3], nil
	}
	return "", fmt.Errorf("%s on %s is %s, neither installed nor removed", r.spec.Package, r.spec.Host, f[2])
}

// rpmVersion is the version rpm's status and output say is installed,
// refusing a name rpm's rule does not take on a host where rpm is alone:
// errNotInstalled where rpmStatus says so or no line names the package by
// its name, or its name and architecture, else the one version installed.
func (r run) rpmVersion(status, out string, alone bool) (string, error) {
	if alone && !rpmName.MatchString(r.spec.Package) {
		return "", fmt.Errorf("package %q is no rpm package name, and %s has rpm: letters, digits and ._+-, starting with a letter, a digit or _", r.spec.Package, r.spec.Host)
	}
	if err := r.rpmStatus(status, out); err != nil {
		return "", err
	}
	var versions []string
	for line := range strings.Lines(out) {
		v, err := r.rpmLine(line)
		if err != nil {
			return "", err
		}
		if v != "" {
			versions = append(versions, v)
		}
	}
	return r.oneVersion(versions)
}

// rpmStatus is what rpm's status and output say before any line is read:
// nil for status 0, whose lines name the versions; errNotInstalled when
// rpm says the package is not installed (status 1) and wrote nothing
// else, or the host has no rpm database (status nodb), where the script
// ran no query and so wrote nothing; and an error for any other, status 1
// with rpm's errors about a database it may not open among them, and
// nodb with anything written after it (packageScript).
func (r run) rpmStatus(status, out string) error {
	switch {
	case status == "0":
		return nil
	case status == "1" && out == "package "+r.spec.Package+" is not installed":
		return errNotInstalled
	case status == "nodb" && out == "":
		return errNotInstalled
	}
	return r.queryFailed("rpm", status, out)
}

// rpmLine is the version a line of rpm's output gives the package, ""
// for a line of another package, which rpm -q matched by its name and
// version, such as bash-5.1 for bash.
func (r run) rpmLine(line string) (string, error) {
	f := strings.Fields(line)
	switch {
	case len(f) != 3:
		return "", fmt.Errorf("rpm on %s wrote %q for %s, not a package's name, architecture and version", r.spec.Host, line, r.spec.Package)
	case f[0] == r.spec.Package || f[0]+"."+f[1] == r.spec.Package:
		// rpm writes an epoch set to 0, which orders as none; dpkg never
		// writes one, so neither does the reply.
		return strings.TrimPrefix(f[2], "0:"), nil
	}
	return "", nil
}

// oneVersion is the version among versions, errNotInstalled when there is
// none, and an error when the package is installed in more than one: a
// version for each of two architectures, or two kernels side by side,
// which no one value states.
func (r run) oneVersion(versions []string) (string, error) {
	slices.Sort(versions)
	versions = slices.Compact(versions)
	switch len(versions) {
	case 0:
		return "", errNotInstalled
	case 1:
		return versions[0], nil
	}
	return "", fmt.Errorf("%s on %s is installed in %d versions, %s; where they differ by architecture, name one, as name:arch for dpkg or name.arch for rpm", r.spec.Package, r.spec.Host, len(versions), strings.Join(versions, ", "))
}

// queryFailed is the error of a package query that exited with status,
// which says neither that the package is installed nor that it is not.
// It names what the query wrote, out, where rpm's errors are, and what
// ssh wrote on stderr, where dpkg-query's are.
func (r run) queryFailed(query, status, out string) error {
	if out = strings.TrimSpace(out); out != "" {
		out = ", writing " + strconv.Quote(out)
	}
	return fmt.Errorf("%s on %s failed with status %s asking after %s%s%s", query, r.spec.Host, status, r.spec.Package, out, r.said())
}
