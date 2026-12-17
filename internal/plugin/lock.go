package plugin

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// LockFile is the lock file's name in the repository's root.
const LockFile = "errata.lock"

// maxLockBytes is the largest lock file errata reads. A line pins one build
// of one plugin in about 120 bytes, so this holds thousands of them.
const maxLockBytes = 1 << 20

// Pin is what the lock file says of one plugin: its name, the one version a
// run uses, the sha256 of its executable for each platform, as Go names a
// platform (linux/amd64), in lower case hex, and where the builds came
// from.
//
// Source is one of SourceRelease, SourceFile and SourceURL, the same for
// every platform: a release of this repository, tagged
// errata-ext-<name>/v<version>, which a line leaves unsaid; a file the user
// named (source=file); or a URL the user gave with its sum
// (source=url:<url>), one URL for each platform, in URLs. A mirror that
// took the release's place is not recorded, so the lock reads the same
// wherever a build was fetched from. A run checks every build against its
// sum alike, whatever its source.
//
// Env is, for each platform, the names of the variables the read and
// predict requests of the plugin's build for it get
// (docs/plugin-protocol.md, The environment of read and predict), in the
// order a describe reply named them; a platform whose build names none
// has no entry. A plugin may name other variables on another OS, such as
// USERPROFILE for HOME, so each platform has its own. A run refuses a
// plugin whose describe names one its platform's entry lacks, so a
// release that asks for another variable changes the lock, and review
// sees it.
type Pin struct {
	Name    string
	Version string
	Sums    map[string]string
	Source  string
	URLs    map[string]string
	Env     map[string][]string
}

// The sources of a Pin.
const (
	SourceRelease = "release"
	SourceFile    = "file"
	SourceURL     = "url"
)

// readOptions reads the fields of a line after its checksum into ln: at
// most a source and then the env, each optional. No source is a release.
func readOptions(fields []string, ln *lockLine) error {
	ln.source = SourceRelease
	if len(fields) > 0 && strings.HasPrefix(fields[0], "source=") {
		var err error
		if ln.source, ln.url, err = readSource(fields[0]); err != nil {
			return err
		}
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return nil
	}
	list, ok := strings.CutPrefix(fields[0], "env=")
	if !ok || len(fields) > 1 {
		return fmt.Errorf("the field %s is neither a source nor an env: write source=file or source=url:<url>, then env=<NAME>,<NAME> for the variables read and predict get", strconv.Quote(fields[0]))
	}
	ln.env = strings.Split(list, ",")
	return checkEnvNames(ln.env)
}

// readSource reads a line's source field: the source and, for a URL, the
// URL.
func readSource(field string) (source, at string, err error) {
	v, _ := strings.CutPrefix(field, "source=")
	if v == SourceFile {
		return SourceFile, "", nil
	}
	if at, isURL := strings.CutPrefix(v, SourceURL+":"); isURL {
		return SourceURL, at, checkURL(at)
	}
	return "", "", fmt.Errorf("the field %s is no source: write source=file or source=url:<url>, or leave it out for a release", strconv.Quote(field))
}

// checkEnvNames refuses an env field's names that a describe reply's env
// could not hold (wire.DescribeReply.Check).
func checkEnvNames(names []string) error {
	d := wire.DescribeReply{Protocol: wire.Protocol2, Operations: []string{wire.OpRead}, Env: names}
	if err := d.Check(); err != nil {
		return fmt.Errorf("the env field: %w", err)
	}
	return nil
}

// checkURL refuses a source URL that is not https with a host, or that
// carries user info: a lock is committed, so a token in it would be
// published, and the install that reads it fetches from the URL in every
// CI run (ADR 0021).
func checkURL(at string) error {
	u, err := url.Parse(at)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("the source URL %s is no https URL: write source=url:https://<host>/<path>", strconv.Quote(at))
	}
	if u.User != nil {
		return fmt.Errorf("the source URL for %s holds a user name or password, which a committed lock would publish: write the URL without it", u.Host)
	}
	return nil
}

// Platforms are the platforms errata ships for, as the lock names them;
// a line names one of them.
var Platforms = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"}

// Lock is the plugins the lock file pins, in the order of their first line,
// and Header, the lines before the first of them that are blank or
// comments, as the file has them. errata plugin install writes Header back
// as it was and drops every other comment (owner, 2026-11-20).
//
// Sudo is, for each plugin by name, the root reads its read requests may
// make, each a path or a command (CheckRootRead), which the plugin
// declares in its spec reply (declared),
// in the order the lock lists them. They belong to the repository's
// config, not to a build, so a plugin has one list whatever its platform
// and version, and an install leaves it as it was; errata plugin sudo
// writes it from the config (RecordSudo). A run refuses a read of a path
// the list lacks (Plugin.rootRecorded), so a config change that widens
// what is read as root changes the lock too, and review sees it (owner,
// 2026-12-05).
type Lock struct {
	Header []string
	Pins   []Pin
	Sudo   map[string][]string
}

// Pin is the pin of the plugin name, and whether the lock has one.
func (l Lock) Pin(name string) (Pin, bool) {
	i := slices.IndexFunc(l.Pins, func(p Pin) bool { return p.Name == name })
	if i < 0 {
		return Pin{}, false
	}
	return l.Pins[i], true
}

// ReadLock reads the lock file in root. A repository with no lock file pins
// no plugin, so a missing file is an empty lock; one errata cannot read, or
// one past maxLockBytes, is an error.
func ReadLock(root string) (Lock, error) {
	f, err := os.Open(filepath.Join(root, LockFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Lock{}, nil
	}
	if err != nil {
		return Lock{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLockBytes+1))
	if err != nil {
		return Lock{}, err
	}
	if len(data) > maxLockBytes {
		return Lock{}, fmt.Errorf("%s: the file is over %d bytes, the largest lock file errata reads", LockFile, maxLockBytes)
	}
	return ParseLock(data)
}

// ParseLock reads a lock file's bytes. Each line that is not blank and does
// not start with # pins one build of one plugin, in four fields and two
// optional ones:
//
//	csv 0.1.0 linux/amd64 sha256:<64 hex digits>
//	nginx 0.3.0 linux/amd64 sha256:<64 hex digits> source=file
//	kubernetes 0.1.0 linux/amd64 sha256:<64 hex digits> env=KUBECONFIG,HOME
//
// the plugin's name, its version, the platform, the sha256 of the
// executable, where it came from when that is not a release of this
// repository, and the variables its read and predict get when it names
// any (Pin). Every line of one name names the same version and the same
// kind of source, and no platform twice; each line has its own env. A
// line whose second field is sudo, after the lines that pin a plugin,
// records a root read its read requests may make (Lock.Sudo): a path, or a
// command, its program's name and arguments (CheckRootRead):
//
//	baremetal sudo /etc/shadow
//	baremetal sudo nft -j list table inet crowdsec
//
// A line that breaks any of this is refused with its number, and so is
// the whole file. The blank and comment lines before the first line that
// pins a build are the Header.
func ParseLock(data []byte) (Lock, error) {
	var l Lock
	at := map[string]int{}
	for i, line := range lockLines(data) {
		text := strings.TrimSpace(string(line))
		if text == "" || strings.HasPrefix(text, "#") {
			l.keepHeader(line)
			continue
		}
		if err := l.addLine(text, at); err != nil {
			return Lock{}, fmt.Errorf("%s:%d: %w", LockFile, i+1, err)
		}
	}
	return l, nil
}

// lockLines are the lines of a lock file's data, with no empty line after
// its last newline.
func lockLines(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	return bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
}

// keepHeader adds line, a blank or comment line, to l's Header while no
// line has pinned a build yet.
func (l *Lock) keepHeader(line []byte) {
	if len(l.Pins) == 0 {
		l.Header = append(l.Header, string(line))
	}
}

// addLine reads one line of the lock into l: a sudo line (addSudo) or
// one that pins a build (add).
func (l *Lock) addLine(text string, at map[string]int) error {
	f := strings.Fields(text)
	switch {
	case len(f) == 3 && f[1] == sudoField:
		return l.addSudo(f[0], f[2], at)
	case len(f) > 3 && f[1] == sudoField && !strings.HasPrefix(f[2], "/"):
		return l.addSudo(f[0], strings.Join(f[2:], " "), at)
	case len(f) > 1 && f[1] == sudoField:
		return fmt.Errorf("%s holds %d fields; a sudo line is the plugin's name, sudo and one path, such as baremetal sudo /etc/shadow, or a command, such as baremetal sudo auditctl -l", strconv.Quote(text), len(f))
	}
	return l.add(text, at)
}

// sudoField is the second field of a sudo line, which no version is.
const sudoField = "sudo"

// addSudo records p, a path or a command, as a root read one plugin name's
// read requests may make, from a sudo line: name, sudo and p, after a line
// that pins the plugin. A p that CheckRootRead refuses, or one the
// plugin's list holds already, is refused.
func (l *Lock) addSudo(name, p string, at map[string]int) error {
	if _, pinned := at[name]; !pinned {
		return fmt.Errorf("the sudo line of %s comes before any line that pins %s; write it after the plugin's lines", name, name)
	}
	if err := CheckRootRead(p); err != nil {
		return fmt.Errorf("the sudo line of %s: %w", name, err)
	}
	if slices.Contains(l.Sudo[name], p) {
		return fmt.Errorf("the sudo line of %s names %s twice", name, p)
	}
	if l.Sudo == nil {
		l.Sudo = map[string][]string{}
	}
	l.Sudo[name] = append(l.Sudo[name], p)
	return nil
}

// CheckRootRead refuses r as a root read a plugin declares: a path read
// through sudo -n -u root cat -- <path> (CheckRootPath), or a command run
// through sudo -n -u root as it is written, a program's name and its
// arguments (checkRootCommand). r is a command when its first word is a program's
// name, and a path otherwise, so a path the plugin wrote wrong, such as
// etc/shadow, is refused as a path.
func CheckRootRead(r string) error {
	if program, _, _ := strings.Cut(r, " "); programName.MatchString(program) {
		return checkRootCommand(r)
	}
	return CheckRootPath(r)
}

// programName is a program's name as a root read's command starts with
// it: no /, so the plugin finds it on the host, and the sudoers line names
// it by the path the host has it at.
var programName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.+-]*$`)

// commandWord is an argument of a root read's command: none of the
// characters sudoers reads as syntax in a command's arguments
// (sudoersSyntax), nor =, which sudoers asks to escape there, nor a quote
// or a space, so the lock's line, the sudoers line and the argument vector
// the plugin runs are one list of words.
var commandWord = regexp.MustCompile(`^[A-Za-z0-9._/+@-]+$`)

// checkRootCommand refuses c, a root read's command, unless it is a
// program's name and at least one argument, each joined to the next by one
// space, each argument a commandWord. A sudoers line that names a program
// without arguments grants it with any, so the lock's line would read as
// one command and grant every use of the program; and sudo or sudoedit as
// the program would grant another command, or editing a file, as root.
func checkRootCommand(c string) error {
	words := strings.Split(c, " ")
	switch {
	case words[0] == "sudo" || words[0] == "sudoedit":
		return fmt.Errorf("the command %s runs %s, which sudoers reads as more than one fixed command", strconv.Quote(c), words[0])
	case len(words) == 1:
		return fmt.Errorf("the command %s has no argument, and a sudoers line that names a program without arguments grants it with any", strconv.Quote(c))
	}
	for _, w := range words[1:] {
		if !commandWord.MatchString(w) {
			return fmt.Errorf("the command %s holds an argument %s that is empty or holds a character other than letters, digits and ._/+@-, which a lock line or a sudoers line could not hold as one argument", strconv.Quote(c), strconv.Quote(w))
		}
	}
	return nil
}

// CheckRootPath refuses p as a path a read requests as root: one that is
// not absolute, not written clean, the root itself, or holds a space or
// a control character, which a line of the lock could not hold as one
// field, or a character sudoers reads as syntax in a command's arguments
// (sudoersSyntax).
func CheckRootPath(p string) error {
	if !strings.HasPrefix(p, "/") || p == "/" || path.Clean(p) != p {
		return fmt.Errorf("the path %s is not absolute and written clean, with no . or .. and no / at the end", strconv.Quote(p))
	}
	if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("the path %s holds a space or a control character", strconv.Quote(p))
	}
	if i := strings.IndexAny(p, sudoersSyntax); i >= 0 {
		return fmt.Errorf("the path %s holds %q, which sudoers reads as syntax in a command's arguments, so the sudoers line that grants the path would grant another command or other paths, or fail", strconv.Quote(p), p[i])
	}
	return nil
}

// sudoersSyntax are the characters sudoers reads as syntax in a command's
// arguments, measured on sudo 1.9.16p2 against the line
// admin ALL=(root) NOPASSWD: /usr/bin/cat -- <path>: a , starts another
// command, so /root/x,/bin/sh grants a root shell; a # starts a comment,
// so /etc/a#b grants /etc/a; *, ? and [ match other paths as a glob, so
// /etc/a*b grants /etc/aXb; ] closes a [; and : and \ make visudo refuse
// the line. Paths that hold none of them are matched as written. A path a
// read requests as root may hold none, so no lock line can name one and
// no gap prints a sudoers line that grants more than the path (#342).
const sudoersSyntax = ",:#\\*?[]"

// add reads one line of the lock into l. at is where each name's pin is in
// l.Pins.
func (l *Lock) add(text string, at map[string]int) error {
	ln, err := parseLine(text)
	if err != nil {
		return err
	}
	i, seen := at[ln.name]
	if !seen {
		at[ln.name] = len(l.Pins)
		l.Pins = append(l.Pins, Pin{Name: ln.name, Version: ln.version, Sums: map[string]string{}, Source: ln.source, URLs: map[string]string{}, Env: map[string][]string{}})
		i = len(l.Pins) - 1
	}
	return l.Pins[i].merge(ln)
}

// lockLine is one line of the lock: one build of a plugin.
type lockLine struct {
	name, version, platform, sum, source, url string
	env                                       []string
}

// parseLine reads one line of the lock, refusing a field that is not what
// its place asks for.
func parseLine(text string) (lockLine, error) {
	f := strings.Fields(text)
	if len(f) < 4 || len(f) > 6 {
		return lockLine{}, fmt.Errorf("%s holds %d fields; a line is a name, a version, a platform and a checksum, such as csv 0.1.0 linux/amd64 sha256:<64 hex digits>, a source when it is not a release, and the env its read and predict get when it names any", strconv.Quote(text), len(f))
	}
	ln := lockLine{name: f[0], version: f[1], platform: f[2]}
	if err := readOptions(f[4:], &ln); err != nil {
		return lockLine{}, err
	}
	var err error
	if err := CheckName(ln.name); err != nil {
		return lockLine{}, err
	}
	if err := CheckVersion(ln.version); err != nil {
		return lockLine{}, fmt.Errorf("%s: %w", ln.name, err)
	}
	if !slices.Contains(Platforms, ln.platform) {
		return lockLine{}, fmt.Errorf("the platform %s is none errata ships for: write one of %s", strconv.Quote(ln.platform), strings.Join(Platforms, ", "))
	}
	ln.sum, err = readSum(f[3])
	return ln, err
}

// readSum is the hex digits of sum, a checksum as the lock writes it:
// sha256: and 64 lower case hex digits.
func readSum(sum string) (string, error) {
	hexSum, ok := strings.CutPrefix(sum, "sha256:")
	if b, err := hex.DecodeString(hexSum); !ok || err != nil || len(b) != 32 || hexSum != strings.ToLower(hexSum) {
		return "", fmt.Errorf("the checksum %s is no checksum: write sha256: and 64 lower case hex digits", strconv.Quote(sum))
	}
	return hexSum, nil
}

// merge adds the build ln pins to p, refusing a line that disagrees with
// an earlier line of the same plugin.
func (p *Pin) merge(ln lockLine) error {
	if p.Version != ln.version {
		return fmt.Errorf("%s is pinned at %s on an earlier line and at %s here; a run uses one version of a plugin", p.Name, p.Version, ln.version)
	}
	if p.Source != ln.source {
		return fmt.Errorf("%s has another source here than on an earlier line; every build of one version comes from one kind of source", p.Name)
	}
	if _, dup := p.Sums[ln.platform]; dup {
		return fmt.Errorf("%s pins %s twice; write one checksum for each platform", p.Name, ln.platform)
	}
	if p.Source == SourceFile && len(p.Sums) > 0 {
		return fmt.Errorf("%s pins a file the user named for more than one platform; a file is the build of one platform", p.Name)
	}
	p.Sums[ln.platform] = ln.sum
	p.addURL(ln.platform, ln.url)
	if len(ln.env) > 0 {
		p.Env[ln.platform] = ln.env
	}
	return nil
}

// addURL records url as where the build for platform came from, when the
// pin's source is a URL.
func (p *Pin) addURL(platform, url string) {
	if url != "" {
		p.URLs[platform] = url
	}
}

// CheckVersion refuses a version that is not semantic versioning 2.0.0, or
// is longer than 64 bytes, with no v before it: 0.1.0, 1.2.0-rc.1. A version
// is a part of the path errata looks for a build at, so one such as ../..
// never reaches a path.
func CheckVersion(version string) error {
	if len(version) > 64 || !versionPattern.MatchString(version) {
		return fmt.Errorf("the version %s is no semantic version: write the release's version, such as 0.1.0, with no v", strconv.Quote(version))
	}
	return nil
}

var (
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	// versionPattern is semantic versioning 2.0.0's own expression
	// (semver.org), without its named groups.
	versionPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)
)

// CheckName refuses a plugin name the protocol does not allow: 1 to 64
// bytes of lower case ASCII letters, digits, _ and -, starting with a
// letter.
func CheckName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("the plugin name %s is not 1 to 64 lower case letters, digits, _ and -, starting with a letter", strconv.Quote(name))
	}
	return nil
}

// Put sets the pin of p's name to p, in its place when the lock pins that
// name already, else after the others.
func (l *Lock) Put(p Pin) {
	i := slices.IndexFunc(l.Pins, func(q Pin) bool { return q.Name == p.Name })
	if i < 0 {
		l.Pins = append(l.Pins, p)
		return
	}
	l.Pins[i] = p
}

// Format is the lock file that pins what l pins, as ParseLock reads it: a
// line for each build, the plugins in l's order and each plugin's
// platforms in the order of Platforms, then a line for each path the
// plugin may read as root, after the lines of l's Header. A comment
// between the lines that pin builds is not kept.
func (l Lock) Format() []byte {
	var b strings.Builder
	for _, line := range l.Header {
		b.WriteString(line + "\n")
	}
	for _, p := range l.Pins {
		for _, platform := range Platforms {
			if sum, ok := p.Sums[platform]; ok {
				b.WriteString(p.Name + " " + p.Version + " " + platform + " sha256:" + sum + p.sourceField(platform) + p.envField(platform) + "\n")
			}
		}
		for _, root := range l.Sudo[p.Name] {
			b.WriteString(p.Name + " " + sudoField + " " + root + "\n")
		}
	}
	return []byte(b.String())
}

// sourceField is the fifth field of p's line for platform, after its
// space, or "" for a release.
func (p Pin) sourceField(platform string) string {
	switch p.Source {
	case SourceFile:
		return " source=file"
	case SourceURL:
		return " source=url:" + p.URLs[platform]
	}
	return ""
}

// WriteLock writes l as the lock file in root, through a temporary file
// beside it renamed over it, so the lock is the old file or the whole new
// one, never a part. It refuses a lock that ParseLock would not read back
// as l, before it writes anything.
func WriteLock(root string, l Lock) error {
	data := l.Format()
	back, err := ParseLock(data)
	if err != nil {
		return err
	}
	if !slices.Equal(back.Header, l.Header) || !slices.EqualFunc(back.Pins, l.Pins, Pin.same) || !maps.EqualFunc(back.Sudo, l.Sudo, slices.Equal[[]string]) {
		return fmt.Errorf("%s would not read back as the pins errata means to write", LockFile)
	}
	return writeRenamed(filepath.Join(root, LockFile), data)
}

// envField is the env field of p's line for platform, after its space,
// or "" for a build that names no variable.
func (p Pin) envField(platform string) string {
	if len(p.Env[platform]) == 0 {
		return ""
	}
	return " env=" + strings.Join(p.Env[platform], ",")
}

// same reports whether p and q pin the same builds from the same source,
// whose read and predict get the same variables.
func (p Pin) same(q Pin) bool {
	return p.Name == q.Name && p.Version == q.Version && p.Source == q.Source && maps.Equal(p.Sums, q.Sums) && maps.Equal(p.URLs, q.URLs) && maps.EqualFunc(p.Env, q.Env, slices.Equal[[]string])
}

// writeRenamed writes data to path by a temporary file in its directory,
// synced and renamed over it. The file keeps the mode of the one it
// replaces, and a new one is 0644, so a lock is readable as a committed
// file is.
func writeRenamed(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(writeSynced(f, data, modeOf(path)), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// writeSynced gives f mode, writes data to it and syncs it.
func writeSynced(f *os.File, data []byte, mode fs.FileMode) error {
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// modeOf is the permission bits of the file at path, or 0644 for none.
func modeOf(path string) fs.FileMode {
	if info, err := os.Stat(path); err == nil {
		return info.Mode().Perm()
	}
	return 0o644
}
