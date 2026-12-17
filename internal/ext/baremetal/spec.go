package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Spec is what one read names, as a live entry's object writes it: Host,
// the ssh destination, and one of File, an absolute path on the host,
// Stat, an absolute path whose type, mode and owner the read replies
// (stat.go), Glob, a pattern whose matches it lists or reads (glob.go), Sysctl,
// a key as sysctl(8) writes it, Kernel, cmdline or modules, or mounts or
// listening, a table the plugin parses (table.go), Unit, a
// systemd unit whose Properties systemctl show writes (unit.go), and
// Package, a package whose installed version the read asks dpkg or rpm
// for, and Nftables, Sshd and Audit, each a fixed command of a host's tool
// (tool.go), as are Zfs and Zpool (zfs.go), Ethtool, Journal,
// Needrestart and Systemd (hoststate.go) and Fail2ban and Ufw
// (fail2ban.go, ufw.go). Sudo reads File as root, through exactly
// sudo -n -u root cat -- <File>, or runs a tool's command through
// sudo -n -u root (checkSudo). -u root keeps a sudoers runas_default
// from running either as another user.
type Spec struct {
	Host    string `json:"host"`
	File    string `json:"file,omitempty"`
	Stat    string `json:"stat,omitempty"`
	Sysctl  string `json:"sysctl,omitempty"`
	Kernel  string `json:"kernel,omitempty"`
	Package string `json:"package,omitempty"`
	Sudo    bool   `json:"sudo,omitempty"`

	Unit       string   `json:"unit,omitempty"`
	Properties []string `json:"properties,omitempty"`

	// User reads Unit from the ssh user's own manager, systemctl --user
	// (hoststate.go).
	User bool `json:"user,omitempty"`

	// Type is what stat asks to find at its path, file when it is left
	// out (statTypes); Glob is an absolute pattern whose matches the read
	// lists, or with Contents reads (glob.go).
	Type     string `json:"type,omitempty"`
	Glob     string `json:"glob,omitempty"`
	Contents bool   `json:"contents,omitempty"`

	// Nftables names a table, {family, table}, read strictly as the
	// object is (parseTable) into nft; Sshd takes effective and Audit
	// rules (tool.go).
	Nftables json.RawMessage `json:"nftables,omitempty"`
	Sshd     string          `json:"sshd,omitempty"`
	Audit    string          `json:"audit,omitempty"`
	nft      nftTable

	// Zfs names a dataset's property, {dataset, property}, read strictly
	// as nftables is (parseZfs) into zfs; Zpool takes status (zfs.go).
	Zfs   json.RawMessage `json:"zfs,omitempty"`
	Zpool string          `json:"zpool,omitempty"`
	zfs   zfsProperty
	// Ethtool names an interface and its features, read strictly
	// (parseEthtool); Journal takes boots, Needrestart services and
	// Systemd manager (hoststate.go).
	Ethtool     json.RawMessage `json:"ethtool,omitempty"`
	Journal     string          `json:"journal,omitempty"`
	Needrestart string          `json:"needrestart,omitempty"`
	Systemd     string          `json:"systemd,omitempty"`
	eth         ethtoolSpec
	// Fail2ban names a jail, {jail}, read strictly as the object is
	// (parseJail) into jail; Ufw takes status (fail2ban.go, ufw.go).
	Fail2ban json.RawMessage `json:"fail2ban,omitempty"`
	Ufw      string          `json:"ufw,omitempty"`
	jail     string

	// path is the absolute path on the host the read fetches, or for a
	// package the reply's path with a / before it (packagePath).
	path string
}

// kernelFiles are the files kernel names, by its value.
var kernelFiles = map[string]string{"cmdline": "/proc/cmdline", "modules": "/proc/modules"}

// The characters a read takes. A path and a sysctl key reach the remote
// shell, which reads ssh's command line, so each holds only characters no
// shell reads as syntax, and is quoted besides (quote). The destination
// reaches the local ssh as an argument of its own, where no shell reads
// it, and ssh hands its host and user on to a ProxyCommand's %h and %r,
// where they may reach another program's options (checkParts).
var (
	pathName  = regexp.MustCompile(`^[A-Za-z0-9._+,:@-]+$`)
	sysctlKey = regexp.MustCompile(`^[A-Za-z0-9_-]+([./][A-Za-z0-9_-]+)*$`)
	host      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:/%\[\]-]*$`)
)

// maxHost is the longest destination a read takes, a host name's 253
// bytes with a user and a port beside it.
const maxHost = 512

// ParseSpec reads a read request's spec strictly, as the protocol asks,
// and refuses a host, path or sysctl key the plugin would not hand to ssh.
func ParseSpec(raw json.RawMessage) (Spec, error) {
	var s Spec
	if err := wire.DecodeSpec(raw, &s); err != nil {
		return Spec{}, err
	}
	if err := checkHost(s.Host); err != nil {
		return Spec{}, err
	}
	if err := checkModifiers(s); err != nil {
		return Spec{}, err
	}
	t, err := parseTable(s.Nftables)
	if err != nil {
		return Spec{}, err
	}
	s.nft = t
	if s.zfs, err = parseZfs(s.Zfs); err != nil {
		return Spec{}, err
	}
	if err := s.parseHostState(); err != nil {
		return Spec{}, err
	}
	if s.jail, err = parseJail(s.Fail2ban); err != nil {
		return Spec{}, err
	}
	p, err := target(s)
	if err != nil {
		return Spec{}, err
	}
	s.path = p
	return s, checkSudo(s)
}

// checkModifiers refuses a key that says how to read another key, beside
// an object without that key: properties without unit, type without stat
// and contents without glob. A value of type no stat replies is refused
// too, so a misspelt type is never read as file.
func checkModifiers(s Spec) error {
	switch {
	case s.Unit == "" && s.Properties != nil:
		return errors.New("properties names what to read of a unit, and the object names no unit")
	case s.Stat == "" && s.Type != "":
		return errors.New("type names what stat asks to find at its path, and the object names no stat")
	case s.Glob == "" && s.Contents:
		return errors.New("contents reads each file a glob matches, and the object names no glob")
	case s.Type != "" && !slices.Contains(statTypes, s.Type):
		return fmt.Errorf("type %q is none of %s", s.Type, strings.Join(statTypes, ", "))
	}
	return nil
}

// checkSudo refuses sudo on any key but file and the tool reads. The
// plugin runs exactly sudo -n -u root cat -- <file>, so a sudoers rule grants that
// command for the paths it names and nothing wider (owner, 2026-12-05):
// stat would need another command than cat, and a sysctl or kernel read
// names a path the config does not write, which the sudoers rule and
// errata.lock would have to name apart from it. A tool read runs its one
// fixed command, which errata.lock records whole, as sudo -n -u root
// <program> <arguments> (ADR 0039). It refuses a file read with sudo that holds
// a , or a :, the two characters checkPath takes that sudoers reads as
// syntax in a command's arguments: the gap's sudoers line for
// /root/x,/bin/sh grants a root shell beside the file, and visudo refuses
// one with a :. errata's lock refuses both too (plugin.CheckRootPath). It
// refuses the ssh user ALL, since sudoers reads that user as every user of
// the host, and the gap's line would grant the read to each of them.
func checkSudo(s Spec) error {
	switch {
	case s.Sudo && s.File == "" && !s.isTool():
		return errors.New("sudo reads a file as root through sudo -n -u root cat, or runs a tool read's command through sudo -n -u root, so it goes with those alone; name the path with file, such as file: /proc/sys/kernel/kptr_restrict for a sysctl")
	case s.Sudo && sshUser(s) == "ALL":
		return errors.New("sudo reads as the ssh user, and the sudoers line for the user ALL grants every user of the host; log in as a named user")
	case s.Sudo && strings.ContainsAny(s.File, ",:"):
		return fmt.Errorf("file %q holds , or :, which sudoers reads as syntax in a command's arguments, so the sudoers line that grants the read would grant another command, or fail; a file read with sudo takes neither", s.File)
	}
	return nil
}

// existsReader is the key of the reader that says whether a file is
// there, which a stat replies to (ADR 0006).
const existsReader = "exists"

// jsonReader is the key of the reader of a JSON document, which reads
// what stat and a glob's list reply.
const jsonReader = "json"

// readBy refuses s under reader, the key of the reader that reads its
// reply, where the two do not go together: stat and a glob without
// contents reply a JSON document, which exists reads as there and json
// reads the fields of, and in which any other reader would find no value
// or a value of the document's syntax; and exists where it would not ask
// whether the thing is there (existsRefusal). A spec request carries the
// reader; a read does not, so only the load refuses these.
func (s Spec) readBy(reader string) error {
	if reader == existsReader {
		return s.existsRefusal()
	}
	if s.document() && reader != jsonReader {
		return fmt.Errorf("%s replies a JSON document, which %s would not read as its fields; read it with json, such as json: {path: %s}%s", s.documentName(), reader, s.documentField(), s.orExists())
	}
	return nil
}

// orExists ends readBy's refusal of a reader over a document: exists
// goes there too, unless s always replies one, as zpool does.
func (s Spec) orExists() string {
	if s.asksThere() {
		return ", or with exists"
	}
	return ""
}

// existsRefusal refuses exists over s where it would not ask whether the
// thing s names is there: a kernel table is always there, so exists would
// read it as true whatever it holds; a glob with contents reads each
// match's bytes, so a match the ssh user may not read would skip the rule
// that the glob without contents says true of; and file, sysctl and
// kernel read the file's bytes, likewise, where stat asks only after it.
// A unit is read by systemctl show, which needs no permission on the
// unit's file, and a package by dpkg or rpm, which read the package
// database; each replies no file only for a unit that is not there or a
// package not installed, and an error where it cannot tell, a package
// database the ssh user may not read among them, so exists reads them too
// (unit.go, package.go).
func (s Spec) existsRefusal() error {
	switch {
	case kernelTables[s.Kernel] != "":
		return fmt.Errorf("kernel %s always replies its table, which exists would read as true whatever it holds; read it with json, such as json: {path: '%s[*]', as: record, fields: {...}}", s.Kernel, tableArray(s.Kernel))
	case s.Contents:
		return fmt.Errorf("exists asks whether glob %s matches anything, which the glob asks without contents; leave contents out, since a read of each match's bytes skips the rule when the ssh user may not read one", s.Glob)
	case s.toolAlwaysReplies():
		return fmt.Errorf("%s always replies what %s writes while it runs, which exists would read as true whatever it holds; read it with %s", s.tool().key, s.tool().line(), toolReader(s))
	case s.Zpool != "":
		return fmt.Errorf("zpool always replies a document of what %s writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: 'unhealthy[*].name'}", s.tool().line())
	case !s.asksThere():
		return fmt.Errorf("exists asks whether a file is there, which stat asks without reading the file; write stat: %s, since a read of the file's bytes skips the rule when the ssh user may not read it, where exists says true", s.path)
	}
	return nil
}

// toolAlwaysReplies reports whether s is a tool read that always replies
// what its command writes, which exists would read as true whatever it
// holds: sshd, audit, fail2ban, ufw and those of hoststate.go.
func (s Spec) toolAlwaysReplies() bool {
	return s.Sshd != "" || s.Audit != "" || s.Fail2ban != nil || s.Ufw != "" || s.isHostTool()
}

// asksThere reports whether s asks whether something is there without
// reading a file's bytes, which exists reads: stat, glob, unit, package,
// nftables, whose table nft lists or says is not there, and zfs, whose
// dataset zfs get reads or says is not there.
func (s Spec) asksThere() bool {
	return s.Stat != "" || s.Glob != "" || s.Unit != "" || s.Package != "" || s.Nftables != nil ||
		s.Zfs != nil
}

// toolReader is the reader a refusal of exists over s, a tool read that
// always replies, names.
func toolReader(s Spec) string {
	if s.isHostTool() {
		return hostToolReader(s)
	}
	switch {
	case s.Sshd != "":
		return "regex, such as regex: {pattern: '^permitrootlogin (.+)$'}"
	case s.Fail2ban != nil:
		return "json, such as json: {path: running}, which is false for a jail the server does not run"
	case s.Ufw != "":
		return "json, such as json: {path: status}, which is inactive for a firewall that is off"
	}
	return "regex, such as regex: {pattern: '^(.+)$'}"
}

// document reports whether s replies a JSON document of its own: stat,
// a glob without contents, nftables, zfs, zpool, journal, fail2ban and
// ufw.
func (s Spec) document() bool {
	return s.Stat != "" || s.Glob != "" && !s.Contents || s.Nftables != nil ||
		s.Zfs != nil || s.Zpool != "" || s.Journal != "" || s.Fail2ban != nil || s.Ufw != ""
}

// documentName is the key and the value of s that reply a document, as
// a refusal names them.
func (s Spec) documentName() string {
	switch {
	case s.Stat != "":
		return "stat " + s.Stat
	case s.Nftables != nil:
		return "nftables " + s.nft.Family + " " + s.nft.Table
	case s.Zfs != nil:
		return "zfs " + s.zfs.Dataset + " " + s.zfs.Property
	case s.Zpool != "":
		return "zpool " + s.Zpool
	case s.Journal != "":
		return "journal " + s.Journal
	case s.Fail2ban != nil:
		return "fail2ban jail " + s.jail
	case s.Ufw != "":
		return "ufw " + s.Ufw
	}
	return "glob " + s.Glob
}

// documentField is a path of json into the document s replies, for a
// refusal to name.
func (s Spec) documentField() string {
	switch {
	case s.Stat != "":
		return "mode"
	case s.Nftables != nil:
		return "'nftables[*].chain.hook'"
	case s.Zfs != nil:
		return "value"
	case s.Zpool != "":
		return "'unhealthy[*].name'"
	case s.Journal != "":
		return "'[*].boot_id'"
	case s.Fail2ban != nil:
		return "running"
	case s.Ufw != "":
		return "'rules[*]', as: record, fields: {action: action, port: to_port, from: from_address}"
	}
	return "'paths[*]'"
}

// root is the root reads of s, as errata.lock records them: when sudo is
// set, each command a tool may run, the program's name and its
// arguments, which the read hands to sudo -n -u root as written, or else
// its file, which the read hands to sudo -n -u root cat (checkSudo); and
// none otherwise, since every other read runs as the ssh user.
func (s Spec) root() []string {
	switch {
	case s.Sudo && s.isTool():
		return s.tool().lines()
	case s.Sudo:
		return []string{s.File}
	}
	return []string{}
}

// checkHost refuses h, the destination, when it is empty, could be read
// as an option of ssh, or holds a character no host name, user or port
// does, or when its host or user could be read as an option where ssh
// hands them on (checkParts).
func checkHost(h string) error {
	switch {
	case h == "":
		return errors.New("host names no ssh destination; write the host as ssh reaches it, such as nas1 or admin@10.0.0.5")
	case strings.HasPrefix(h, "-"):
		return fmt.Errorf("host %q starts with -, which ssh would read as an option", h)
	case len(h) > maxHost || !host.MatchString(h):
		return fmt.Errorf("host %q is no ssh destination: a host name or address, with a user before @ and a port after a colon", h)
	}
	return checkParts(h)
}

// checkParts refuses h when the user or the host ssh reads from it is empty
// or starts with -. ssh puts them into a ProxyCommand's %r and %h, and a
// command such as nc %h %p would read a host of -e/usr/bin/id as an option;
// OpenSSH refuses such names only from 9.6. ssh splits a destination as
// here: an ssh:// URI's scheme dropped, the user before the last @ (an
// ssh:// URI's before the first, but ssh refuses a URI host holding @ or
// starting with -, so the first character checked is the same), and the
// brackets of a URI's host dropped. It decodes a URI's user from %XX, so a
// URI's user may hold no %, which ssh://%2Dx@nas1 would turn into -x.
func checkParts(h string) error {
	rest, uri := strings.CutPrefix(h, "ssh://")
	name := rest
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		user := rest[:i]
		name = rest[i+1:]
		switch {
		case user == "" || strings.HasPrefix(user, "-"):
			return fmt.Errorf("host %q names a user that is empty or starts with -, which a ProxyCommand's %%r would hand on as an option", h)
		case uri && strings.Contains(user, "%"):
			return fmt.Errorf("host %q names a user with %%, which ssh decodes in an ssh:// destination; write the user as it is", h)
		}
	}
	if n := strings.TrimLeft(name, "["); n == "" || strings.HasPrefix(n, "-") {
		return fmt.Errorf("host %q names a host that is empty or starts with -, which a ProxyCommand's %%h would hand on as an option", h)
	}
	return nil
}

// target is the absolute path on the host that s names, from exactly one
// of file, stat, glob, sysctl, kernel, unit and package; for a glob its
// pattern; for a unit or a
// package, the path its reply goes under, which is no file on the host
// (unitPath, packagePath).
func target(s Spec) (string, error) {
	if keys(s) != 1 {
		return "", errors.New("the object names exactly one of file, an absolute path, stat, an absolute path asked after and not read, glob, an absolute pattern, sysctl, a key such as vm.swappiness, kernel, cmdline, modules, mounts or listening, unit, a systemd unit with its properties, package, a package's name, nftables, a table as {family: inet, table: crowdsec}, sshd, effective, audit, rules, zfs, a property as {dataset: rpool/ROOT/debian, property: readonly}, zpool, status, ethtool, an interface and its features as {iface: enp1s0, features: [large-receive-offload]}, journal, boots, needrestart, services, systemd, manager, fail2ban, a jail as {jail: sshd}, and ufw, status")
	}
	switch {
	case s.isTool():
		return toolPath(s)
	case s.File != "":
		return s.File, checkPath("file", s.File)
	case s.Stat != "":
		return s.Stat, checkPath("stat", s.Stat)
	case s.Glob != "":
		return s.Glob, checkGlob(s.Glob)
	case s.Sysctl != "":
		return sysctlPath(s.Sysctl)
	case s.Unit != "":
		return unitPath(s.Unit, s.Properties)
	case s.Package != "":
		return packagePath(s.Package), checkPackage(s.Package)
	}
	return kernelPath(s.Kernel)
}

// kernelPath is the path a kernel value reads: a kernel file's, or a
// table's reply path.
func kernelPath(kernel string) (string, error) {
	if p, ok := kernelFiles[kernel]; ok {
		return p, nil
	}
	if p, ok := kernelTables[kernel]; ok {
		return p, nil
	}
	return "", fmt.Errorf("kernel %q is none of cmdline, modules, mounts and listening", kernel)
}

// keys is how many of the keys that name what a read asks s sets.
func keys(s Spec) int {
	set := 0
	for _, v := range []string{s.File, s.Stat, s.Glob, s.Sysctl, s.Kernel, s.Unit, s.Package, s.Sshd, s.Audit, s.Journal, s.Needrestart, s.Systemd} {
		if v != "" {
			set++
		}
	}
	if s.Nftables != nil {
		set++
	}
	for _, v := range []bool{s.Zfs != nil, s.Zpool != "", s.Ethtool != nil, s.Fail2ban != nil, s.Ufw != ""} {
		if v {
			set++
		}
	}
	return set
}

// checkPath refuses p, the value of key, unless it is an absolute path,
// written clean, whose names hold only the characters of pathName: a
// newline, a .., a glob's wildcard and any character a shell reads as
// syntax are refused by name.
func checkPath(key, p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("%s %q is not an absolute path", key, p)
	case strings.Contains(p, ".."):
		return fmt.Errorf("%s %q holds .., which the plugin does not follow", key, p)
	case strings.ContainsAny(p, "\n\r"):
		return fmt.Errorf("%s %q holds a line break", key, p)
	case p == "/" || path.Clean(p) != p:
		return fmt.Errorf("%s %q is not a file's path written clean, with no empty name, no . and no / at the end", key, p)
	case strings.ContainsAny(p, "*?["):
		return fmt.Errorf("%s %q holds *, ? or [, which only glob takes; name a pattern with glob", key, p)
	}
	for _, name := range strings.Split(p[1:], "/") {
		if !pathName.MatchString(name) {
			return fmt.Errorf("%s %q holds a character a shell reads as syntax, or a space; a name takes letters, digits and the characters ._+,:@-", key, p)
		}
	}
	return nil
}

// sysctlPath is the file under /proc/sys of key, written as sysctl(8)
// writes it: a . between names, and a / inside a name, as in
// net.ipv4.conf.eth0/100.forwarding, which is the file
// net/ipv4/conf/eth0.100/forwarding.
func sysctlPath(key string) (string, error) {
	switch {
	case strings.Contains(key, ".."):
		return "", fmt.Errorf("sysctl %q holds .., which names no key", key)
	case strings.ContainsAny(key, "\n\r"):
		return "", fmt.Errorf("sysctl %q holds a line break", key)
	case !sysctlKey.MatchString(key):
		return "", fmt.Errorf("sysctl %q is no key: names of letters, digits, _ and -, joined by . or /", key)
	}
	swap := strings.NewReplacer(".", "/", "/", ".")
	return "/proc/sys/" + swap.Replace(key), nil
}

// replyPath is the path a file read from p goes under in the reply: p
// without its leading /, as errata reads a reply's paths.
func replyPath(p string) string { return strings.TrimPrefix(p, "/") }

// quote is s as one word of a POSIX shell, in single quotes, each single
// quote of s written '"'"'. The remote shell reads ssh's command line,
// which ssh joins from its arguments with spaces, so every argument the
// plugin sends is quoted, whatever checkPath already refused.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// The ways script asks after its path: read writes the file's bytes, and
// sudo writes them as sudo -n -u root cat -- <path> writes them. stat asks with a
// script of its own (stat.go).
const (
	modeRead = "read"
	modeSudo = "sudo"
)

// mode is how script asks after s's path: sudo for a file read through
// sudo, read for the rest.
func (s Spec) mode() string {
	if s.Sudo {
		return modeSudo
	}
	return modeRead
}

// fileWord is the word of the mark that opens a file's bytes in s's
// answer: sudo for a read through sudo, file for the rest. A read takes
// its own word alone, so an answer of the other was not the script's
// answer to it.
func (s Spec) fileWord() string {
	if s.Sudo {
		return modeSudo
	}
	return "file"
}

// walk is the end of script and statScript, run where nothing the path
// names is there as test -e follows it: it says why, with the marks
// missing, nosearch (by the function of that name, which the script
// defines), loop and noreadlink. The walk tells a dangling link from a
// loop, which test -e reads alike, by following each link with readlink
// itself.
const walk = `n=0; while [ $n -lt 40 ]; do ` +
	`d=$f; while [ "$d" != / ]; do d=${d%/*}; d=${d:-/}; [ -e "$d" ] && break; done; ` +
	`[ -d "$d" ] || say missing; [ -x "$d" ] || nosearch; ` +
	`c=${f#"$d"}; c=${c#/}; c=${d%/}/${c%%/*}; ` +
	`[ -L "$c" ] || say missing; t=$(readlink -- "$c") || say noreadlink; ` +
	`case $t in /*) f=$t;; *) f=${d%/}/$t;; esac; n=$((n+1)); done; ` +
	`say loop`

// script is the one program the plugin runs on a host to read a file, by
// sh, with the mode as $1 and the path as $2. Its first line on stdout is
// a mark, errata-baremetal: and a word, and the plugin takes no answer
// without one: a forced command of authorized_keys, or a login shell that
// writes a banner, answers in its place, and a bare exit status could not
// tell them from the script. The marks:
//
//   - file, then the file's bytes: a regular file is at the path;
//   - sudo, for sudo alone, then what sudo -n -u root cat -- <path> writes, the
//     script's last word: the ssh user finds a regular file at the path,
//     or may not search the directory that would hold it, and the script
//     runs exactly that command with the path as the config wrote it, so
//     a sudoers rule that names the path grants it. Its exit status is
//     the script's, and stdout holds the file only when it is 0 (run.sudoFailure);
//   - notfile: something that is no regular file is there, such as a
//     directory;
//   - denied: the ssh user may not read the file;
//   - nosearch: the ssh user may not search the directory that would
//     hold the file, the nearest on the way that is there;
//   - missing: nothing is there (ENOENT and ENOTDIR, as exists reads
//     them, ADR 0006): the nearest name on the way that is there is a
//     directory that does not hold the next name, or no directory at all,
//     and a link on the way that dangles is followed to the name it misses;
//   - loop: the links on the way still lead on after 40 of them, as the
//     kernel's ELOOP, which exists reads as unknown (ADR 0006);
//   - noreadlink: a link on the way could not be followed, since the host
//     has no readlink or refused it.
//
// The script holds no single quote and no backslash, so quote leaves it
// as written, and each login shell reads it, sh's, fish's and csh's
// alike, as one word.
const script = `m=$1; f=$2; p=$2; ` +
	`say() { echo errata-baremetal:$1; exit 0; }; ` +
	`root() { echo errata-baremetal:sudo; exec sudo -n -u root cat -- "$p"; }; ` +
	`nosearch() { [ "$m" = sudo ] && root; say nosearch; }; ` +
	`if [ -e "$f" ]; then [ -f "$f" ] || say notfile; [ "$m" = sudo ] && root; ` +
	`[ -r "$f" ] || say denied; echo errata-baremetal:file; exec cat -- "$f"; fi; ` +
	walk

// mark is what the script writes before the word of each of its marks.
const mark = "errata-baremetal:"

// longestFileMark is the longest mark line script writes, which a read
// of a file kind may answer with whatever its limit.
const longestFileMark = "noreadlink\n"

// kind is what a read asks of the host, which decides the command ssh
// sends, the bound on what it may write and how its answer is read.
type kind int

const (
	kindFile    kind = iota // file, sysctl, kernel cmdline and modules, and file with sudo: script
	kindUnit                // unit: unitScript (unit.go)
	kindPackage             // package: packageScript (package.go)
	kindTable               // kernel mounts and listening: mountsScript and listeningScript (table.go)
	kindStat                // stat: statScript (stat.go)
	kindGlob                // glob: globScript (glob.go)
	kindTool                // nftables, sshd, audit, zfs, zpool, hoststate.go's, fail2ban and ufw: toolScript (tool.go)
)

// kind is the kind of read s names. ParseSpec takes exactly one key, so
// at most one of these is set.
func (s Spec) kind() kind {
	switch {
	case s.Package != "":
		return kindPackage
	case s.Unit != "":
		return kindUnit
	case kernelTables[s.Kernel] != "":
		return kindTable
	case s.Stat != "":
		return kindStat
	case s.Glob != "":
		return kindGlob
	case s.isTool():
		return kindTool
	}
	return kindFile
}

// ask is what fetch needs of a read's kind: the command ssh sends the
// host, the bound on what the run may write on stdout, and the reply of
// the run, which ended with the error given.
type ask struct {
	command string
	bound   int64
	reply   func(r run, err error) ([]wire.File, string, error)
}

// asked is what a read of s asks, by its kind, for a reply of at most
// maxBytes under name, of which limit are left after name. Each kind's
// bound is sized for its own answer, so no kind's bound rests on the
// length of another's mark: a file kind's is the longest mark the script
// writes, or its file mark and limit bytes after it, whichever is longer,
// and answer holds the file to limit, and a stat's likewise, its stat
// mark before the document; a glob's is globBound's; a unit's is the unit
// mark and limit; a package's is the longest mark and its query's lines, whatever
// max_bytes says, since packageAnswer holds the version to max_bytes
// itself. The switch has no default, so the exhaustive linter fails a
// kind that misses a case.
func (s Spec) asked(maxBytes, limit int64, name string) ask {
	outcome := func(r run, err error) ([]wire.File, string, error) { return r.outcome(err, maxBytes, name) }
	switch s.kind() {
	case kindPackage:
		return ask{packageCommand(s.Package), packageOutputMax, func(r run, err error) ([]wire.File, string, error) {
			return r.packageOutcome(err, maxBytes, name)
		}}
	case kindUnit:
		return ask{unitCommand(s.Unit, s.Properties, unitScope(s)), int64(len(mark+"unit\n")) + limit, outcome}
	case kindTable:
		return ask{tableCommand(s.Kernel), tableBound(limit), outcome}
	case kindStat:
		return ask{statCommand(s.statMode(), s.path), fileBound(statWord, limit), outcome}
	case kindGlob:
		return ask{globCommand(s.globMode(), s.Glob), globBound(maxBytes), outcome}
	case kindTool:
		return ask{toolCommand(s.toolMode(), s.tool().argv), toolBound(limit), func(r run, err error) ([]wire.File, string, error) {
			return r.toolOutcome(err, maxBytes, name)
		}}
	case kindFile:
		return ask{remoteCommand(s.mode(), s.path), fileBound(s.fileWord(), limit), outcome}
	}
	panic("unreachable")
}

// fileBound is the bound on what script or statScript may write for a
// reply of limit bytes behind the mark word: the longest mark the scripts
// write, or the mark and limit bytes after it, whichever is longer.
func fileBound(word string, limit int64) int64 {
	return int64(len(mark)) + max(int64(len(longestFileMark)), int64(len(word+"\n"))+limit)
}

// subject is what s reads, as an error names it: the unit for a unit and
// the package for a package and the kernel value for a table, whose reply
// paths are no file on the host, the pattern for a glob, else the path.
func (s Spec) subject() string {
	switch s.kind() {
	case kindPackage:
		return "package " + s.Package
	case kindUnit:
		return "unit " + s.Unit
	case kindTable:
		return "kernel " + s.Kernel
	case kindGlob:
		return "glob " + s.Glob
	case kindTool:
		return s.tool().line()
	case kindFile, kindStat:
	}
	return s.path
}

// remoteCommand is the command ssh sends the host to ask after p in mode:
// sh running script with mode and p as its arguments, every word quoted.
func remoteCommand(mode, p string) string {
	return strings.Join([]string{"sh", "-c", quote(script), "sh", quote(mode), quote(p)}, " ")
}
