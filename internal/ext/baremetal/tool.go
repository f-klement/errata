package baremetal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A tool read runs a fixed command of a host's own tool and replies what
// it writes (#352): nftables, nft -j list table <family> <name>; sshd,
// sshd -T; audit, auditctl -l; fail2ban, fail2ban-client status <jail>
// (fail2ban.go); ufw, ufw status verbose (ufw.go). fail2ban and ufw run a
// further fixed command of the same program, each on an ssh connection of
// its own, where the first one's answer leaves a value unsure (tool.more).
// The plugin builds each argument vector itself, from words it checked
// against the tool's grammar, and never runs a command the config writes.
// Each needs root, so it runs as the ssh user only where that user is
// root, and through sudo -n -u root with exactly its argument vector when
// the object says sudo: true, which errata.lock records, every command the
// read may run, as it records a path (checkSudo, Spec.root). zpool and zfs
// need no root, and run as whoever the ssh user is (zfs.go).

// nftTable is what nftables names: the family and the name of one table.
type nftTable struct {
	Family string `json:"family"`
	Table  string `json:"table"`
}

// nftFamilies are the families nft lists a table of (nft(8), ADDRESS
// FAMILIES).
var nftFamilies = []string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}

// nftName is a table's name the plugin hands nft: a letter or _, then
// letters, digits, _ and -, as nft's own scanner reads an unquoted name.
// nft joins its arguments with spaces and parses them as one line of its
// language, so a ; would start a second command and a # a comment; the
// name holds neither, nor anything else that language reads as syntax.
var nftName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// maxNftName is the longest table name nft takes, NFT_NAME_MAXLEN less its
// NUL.
const maxNftName = 255

// The one value sshd and audit take: the plugin reads one fact of each,
// and a later key may read another.
const (
	sshdEffective = "effective"
	auditRules    = "rules"
)

// parseTable reads raw, the object's nftables, strictly, as the object
// itself is read: a family nft lists and a table's name, both required.
// No nftables is no table.
func parseTable(raw json.RawMessage) (nftTable, error) {
	if raw == nil {
		return nftTable{}, nil
	}
	var t nftTable
	if err := wire.DecodeSpec(raw, &t); err != nil {
		return nftTable{}, fmt.Errorf("nftables names a table as {family: inet, table: crowdsec}: %w", err)
	}
	switch {
	case !slices.Contains(nftFamilies, t.Family):
		return nftTable{}, fmt.Errorf("nftables family %q is none of %s", t.Family, strings.Join(nftFamilies, ", "))
	case len(t.Table) > maxNftName || !nftName.MatchString(t.Table):
		return nftTable{}, fmt.Errorf("nftables table %q is no table name nft takes as a word: a letter or _, then letters, digits, _ and -, at most %d", t.Table, maxNftName)
	}
	return t, nil
}

// nftablesModule is nftables: a table, {family, table}, read strictly as
// the object is (parseTable) into nft, whose rules nft lists as JSON.
var nftablesModule = module{
	key: "nftables", takes: "a table as {family: inet, table: crowdsec}",
	set:       func(s Spec) bool { return s.Nftables != nil },
	modifiers: noModifiers,
	parse: func(s *Spec) (err error) {
		s.nft, err = parseTable(s.Nftables)
		return err
	},
	path: func(s Spec) (string, error) { return "/nftables/" + s.nft.Family + "/" + s.nft.Table + ".json", nil },
	kind: always(kindTool),
	tool: func(s Spec) tool {
		return tool{key: "nftables", argv: []string{"nft", "-j", "list", "table", s.nft.Family, s.nft.Table}, check: alone(run.nftReply), missing: nftMissing}
	},
	sudo: sudoTool,
	document: func(s Spec) document {
		return document{"nftables " + s.nft.Family + " " + s.nft.Table, "'nftables[*].chain.hook'"}
	},
	exists: thereAlways,
}

// sshdModule is sshd: effective, the settings sshd -T writes.
var sshdModule = oneValueTool(oneValueRead{
	value: sshdEffective, field: func(s Spec) string { return s.Sshd },
	tool: tool{key: "sshd", argv: []string{"sshd", "-T"}, check: alone(run.sshdReply)},
	path: "/sshd/effective", what: "the settings sshd -T writes", sudo: sudoTool, document: noDocument,
	reader: "regex, such as regex: {pattern: '^permitrootlogin (.+)$'}",
})

// auditModule is audit: rules, the rules auditctl -l writes.
var auditModule = oneValueTool(oneValueRead{
	value: auditRules, field: func(s Spec) string { return s.Audit },
	tool: tool{key: "audit", argv: []string{"auditctl", "-l"}, check: alone(run.auditReply)},
	path: "/audit/rules", what: "the rules auditctl -l writes", sudo: sudoTool, document: noDocument,
	reader: "regex, such as regex: {pattern: '^(.+)$'}",
})

// oneValueRead is a tool read whose key takes one fixed value and whose
// command takes no word from the object: the value, the field of Spec
// that holds it, its tool, the reply's path, what the value reads, for a
// refusal of another value, how it runs as root, the document it replies,
// and the reader a refusal of exists names, since the read always replies
// what its command writes (alwaysReplies); or, where it replies a
// document whatever the host holds, exists, that refusal itself.
type oneValueRead struct {
	value    string
	field    func(Spec) string
	tool     tool
	path     string
	what     string
	sudo     sudoWay
	document func(Spec) document
	reader   string
	exists   func(Spec) error
}

// oneValueTool is the module of r. It panics, at the package's init, on
// an r that lacks a fact (lacks), since the module it builds closes over
// r and hands TestEveryModuleStatesEveryFact whole functions whatever r
// holds.
func oneValueTool(r oneValueRead) module {
	if l := r.lacks(); len(l) > 0 {
		panic(fmt.Sprintf("the one value read of %q states no %s", r.tool.key, strings.Join(l, ", ")))
	}
	toolOf := func(Spec) tool { return r.tool }
	if r.exists == nil {
		r.exists = alwaysReplies(toolOf, r.reader)
	}
	return module{
		key: r.tool.key, takes: r.value,
		set:       func(s Spec) bool { return r.field(s) != "" },
		modifiers: noModifiers, parse: parseNothing,
		path:     func(s Spec) (string, error) { return oneValue(r.tool.key, r.field(s), r.value, r.what, r.path) },
		kind:     always(kindTool),
		tool:     toolOf,
		sudo:     r.sudo,
		document: r.document,
		exists:   r.exists,
	}
}

// lacks names each fact r leaves zero that the module oneValueTool builds
// hides behind a function: the value, its field, the tool's key, argv and
// check, the path, what the value reads, and the reader where r states no
// exists of its own. sudo and document reach the module as they are.
func (r oneValueRead) lacks() []string {
	facts := []struct {
		name string
		zero bool
	}{
		{"value", r.value == ""},
		{"field", r.field == nil},
		{"key", r.tool.key == ""},
		{"argv", len(r.tool.argv) == 0},
		{"check", r.tool.check == nil},
		{"path", r.path == ""},
		{"what", r.what == ""},
		{"reader", r.exists == nil && r.reader == ""},
	}
	var lacks []string
	for _, f := range facts {
		if f.zero {
			lacks = append(lacks, f.name)
		}
	}
	return lacks
}

// isTool reports whether s names a tool read.
func (s Spec) isTool() bool {
	return s.kind() == kindTool
}

// oneValue is the path of a key that takes one value, want: path where
// got, the key's value, is want, and else an error that names what want
// reads.
func oneValue(key, got, want, what, path string) (string, error) {
	if got != want {
		return "", fmt.Errorf("%s %q is not %s, the one value %s takes: %s", key, got, want, key, what)
	}
	return path, nil
}

// tool is what a tool read runs and how it reads the answer: key, the
// object's key; argv, the program's name and its arguments; more, the
// commands of the same program it may run after argv, each as fixed as
// argv, which its check asks for where argv's answer leaves a value it
// cannot read for sure; check, which takes what argv wrote on a status of
// 0 and returns the reply's bytes, asking more for the answer of a
// command of more by its index; missing, which tells from stderr on a
// failure that the thing asked after is not there, nil where the tool has
// no such answer; absent, which tells from the status and stdout of a
// failure that the thing is not there and returns the reply that says so,
// a value rather than no file, nil where the tool has no such answer.
// Whether the command needs root is its module's sudo (sudoWay.noRoot).
// missing and absent read argv's failure alone: a command of more that
// fails makes the rule unknown.
type tool struct {
	key     string
	argv    []string
	more    [][]string
	check   func(r run, data []byte, more toolMore) ([]byte, error)
	missing func(stderr string) bool
	absent  func(r run, code int, data []byte) ([]byte, bool)
}

// toolMore is what a command of a tool's more wrote on a status of 0, by
// its index, run on the host as argv ran; any other end of it, a gap or
// an error, is a *toolStop.
type toolMore func(i int) ([]byte, error)

// toolStop is a command of more that did not answer: the read ends with
// its gap or its error, as its own.
type toolStop struct {
	gap string
	err error
}

// Error is the stop's error, or its gap.
func (s *toolStop) Error() string {
	if s.err != nil {
		return s.err.Error()
	}
	return s.gap
}

// alone is check for a tool whose argv answers everything: read, which
// takes argv's answer, and no command of more.
func alone(read func(r run, data []byte) ([]byte, error)) func(r run, data []byte, more toolMore) ([]byte, error) {
	return func(r run, data []byte, _ toolMore) ([]byte, error) { return read(r, data) }
}

// commands are every command t may run, argv and then more, as
// errata.lock records them and the sudoers lines grant them.
func (t tool) commands() [][]string {
	return append([][]string{t.argv}, t.more...)
}

// tool is the tool read s names, its module's.
func (s Spec) tool() tool {
	return s.module().tool(s)
}

// line is t's command as one line, as errata.lock records it and messages
// name it.
func (t tool) line() string { return strings.Join(t.argv, " ") }

// lines are every command of t as one line each, as errata.lock records
// them.
func (t tool) lines() []string {
	var lines []string
	for _, argv := range t.commands() {
		lines = append(lines, strings.Join(argv, " "))
	}
	return lines
}

// The ways toolScript runs its command but sudo: as the ssh user where
// that user is root, and as the ssh user whoever it is.
const (
	modeUser = "user"
	modeSelf = "self"
)

// toolMode is how toolScript runs s's command: sudo for sudo: true, else
// self for a command any user may run.
func (s Spec) toolMode() string {
	switch {
	case s.Sudo:
		return modeSudo
	case s.module().sudo.noRoot():
		return modeSelf
	}
	return modeUser
}

// systemPath are the system's directories toolScript looks for a program
// in before the ssh user's PATH.
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// rootOnly sets what toolScript holds a program it runs as root to: the
// owner, root's uid, and the directory its walk up the program's path
// stops at once it has checked it, /. A test's fake host swaps it for its
// own user and a directory of its own, as it swaps systemPath.
const rootOnly = `own=0; top=/; `

// toolScript is the program the plugin runs on a host for a tool read, by
// sh, with the mode as $1, the program's name as $2 and its arguments
// after. It finds the program by command -v, on the system's directories
// first, the sbin ones among them, which an ordinary user's PATH leaves out
// on Debian, and then on the user's PATH, so a program in a directory the
// user may write never shadows the system's. A relative entry of that
// PATH, such as . or an empty one, finds a program by the directory the
// script runs in, the ssh user's home; command -v then gives a relative
// path, which the script makes absolute with readlink -f and holds to the
// same checks as any other, rather than read as no program at all.
//
// A program it would run as root through sudo, or name in a sudoers line,
// must be root's alone: it resolves the path with readlink -f, so no link
// leads elsewhere, and the program and every directory up to / must be
// owned by root and writable by neither group nor others, as ls -ldn
// shows them. Whoever may change any of them could put another program in
// its place and run it as root, which a sudoers line naming the path would
// grant; a program the ssh user's PATH alone holds, such as one in
// ~/.nix-profile/bin, fails this. The resolved path must also end in the
// program's own name: else a link on the ssh user's PATH, such as
// ~/bin/auditctl to /usr/bin/bash, would pick which of root's programs
// sudo runs and the sudoers line grants, and every directory on the way
// to bash is root's alone. A program the ssh user runs as root itself is
// held to neither, since that user's PATH is root's own, and nor is one
// it runs in mode self, which needs no root and runs as whoever the ssh
// user is.
//
// It writes one mark line:
//
//   - notinstalled: the host has no such program;
//   - unsafe and a path: the program, or a directory on the way to it, or
//     the path the program resolves to, is not root's alone;
//   - renamed and the resolved path: the program resolves to one of
//     another name;
//   - nosudo: sudo: true, and the host has no sudo;
//   - needroot and the program's resolved path: the ssh user is not root,
//     and the object did not say sudo: true;
//   - denied and the resolved path: sudo -n -l -u root <path> <arguments>, asked
//     whether sudo runs that command without a password, said no, and the
//     script exits with its status, sudo's words on stderr;
//   - sudo and the resolved path, once sudo -n -l -u root said yes, then what
//     sudo -n -u root <path> <arguments> writes, the script's last word, so a
//     sudoers line that names that command grants it and nothing wider.
//     sudo answers before the program runs, so a failure after this mark
//     is the program's, whatever its stderr says, and a sudoers line that
//     wants a password for the command, beside one that does not for
//     another, lets -l say yes and the run fail, which is unknown;
//   - run and the path, then what the program writes, run as the ssh user,
//     who is root, or in mode self as whoever the ssh user is.
//
// The command's exit status is the script's. LC_ALL=C keeps the tools'
// messages, which the answer reads, in English. Like script it holds no
// single quote, no backslash and no !.
const toolScript = `m=$1; c=$2; shift 2; LC_ALL=C; export LC_ALL; ` +
	`PATH=` + systemPath + `:$PATH; export PATH; ` + rootOnly +
	`say() { echo "errata-baremetal:$1"; exit 0; }; ` +
	`mine() { set -f; set -- $(ls -ldn "$1" 2>/dev/null); set +f; [ "$3" = "$own" ] && case $1 in ?????w*|????????w*) false;; esac; }; ` +
	`p=$(command -v "$c") || say notinstalled; case $p in /*) ;; *) p=$(readlink -f "$p") || say notinstalled;; esac; ` +
	`if [ "$m" = self ] || { [ "$m" = user ] && [ "$(id -u)" = 0 ]; }; then echo "errata-baremetal:run $p"; exec "$p" "$@"; fi; ` +
	`q=$(readlink -f "$p") || say "unsafe $p"; case ${q##*/} in "$c") ;; *) say "renamed $q";; esac; d=$q; ` +
	`while :; do mine "$d" || say "unsafe $d"; [ "$d" = "$top" ] || [ "$d" = / ] && break; d=${d%/*}; d=${d:-/}; done; ` +
	`if [ "$m" = sudo ]; then command -v sudo >/dev/null 2>&1 || say nosudo; sudo -n -l -u root "$q" "$@" >/dev/null || { s=$?; echo "errata-baremetal:denied $q"; exit $s; }; echo "errata-baremetal:sudo $q"; exec sudo -n -u root "$q" "$@"; fi; ` +
	`say "needroot $q"`

// toolCommand is the command ssh sends the host for argv in mode: sh
// running toolScript with the mode, the program and its arguments, every
// word quoted.
func toolCommand(mode string, argv []string) string {
	words := []string{"sh", "-c", quote(toolScript), "sh", quote(mode)}
	for _, a := range argv {
		words = append(words, quote(a))
	}
	return strings.Join(words, " ")
}

// maxProgramPath is the longest path of a program the script's mark may
// name, the PATH_MAX of Linux.
const maxProgramPath = 4096

// toolBound is the bound on what a tool read may write on stdout for a
// reply of limit bytes: the longest mark, with a program's path, and limit
// bytes after it.
func toolBound(limit int64) int64 {
	return int64(len(mark+"needroot \n")) + maxProgramPath + limit
}

// toolOutcome is the reply of a tool read, which ended with err: a run of
// the script whose command exited other than 0, after the script's mark,
// is read by toolAnswer, as its status says what the tool found; the rest
// is read as a file's run is (outcome), which hands a status of 0 to
// toolAnswer too (answer). A status of 255 after the mark is the tool's
// too, never ssh's own, since ssh connected and the script ran: sshd -T
// exits 255 on any error in its config, and its message, such as
// Permission denied, must not pass for ssh's refusal and skip the rule.
func (r run) toolOutcome(err error, maxBytes int64, name string) ([]wire.File, string, error) {
	var exit *exec.ExitError
	if !r.over && !r.timedOut && errors.As(err, &exit) && bytes.HasPrefix(r.out, []byte(mark)) {
		return r.toolAnswer(exit.ExitCode(), name, maxBytes)
	}
	return r.outcome(err, maxBytes, name)
}

// toolMark is the mark line of out, the word and the program's path, and
// what follows it. A word that names no path has none and nothing after
// it, needroot, denied and unsafe have a path and nothing after it, and run and
// sudo have a path; any other line is not the script's, and ok is false.
func toolMark(out []byte) (word, program string, data []byte, ok bool) {
	line, data, found := bytes.Cut(out, []byte("\n"))
	rest, marked := bytes.CutPrefix(line, []byte(mark))
	if !found || !marked {
		return "", "", nil, false
	}
	word, program, _ = strings.Cut(string(rest), " ")
	switch word {
	case "notinstalled", "nosudo":
		return word, "", nil, program == "" && len(data) == 0 && !bytes.Contains(rest, []byte(" "))
	case "needroot", "denied", "unsafe", "renamed":
		return word, program, nil, programPath(program) && len(data) == 0
	case modeSudo, "run":
		return word, program, data, programPath(program)
	}
	return "", "", nil, false
}

// programPath reports whether p is a path the script's mark may name: an
// absolute path checkPath takes, of at most maxProgramPath bytes.
func programPath(p string) bool {
	return len(p) <= maxProgramPath && checkPath("program", p) == nil
}

// toolAnswer is the reply of a tool read whose script exited with code:
// by its mark, an error for a program the plugin will not run
// (toolRefused), a gap where it would need root and has no way to it, and
// for a command that ran, its answer (toolRan). A run that failed after a
// mark line the script does not write is an error, whatever its status,
// since the script had started.
func (r run) toolAnswer(code int, name string, maxBytes int64) ([]wire.File, string, error) {
	t := r.tool()
	word, program, data, ok := toolMark(r.out)
	switch {
	case !ok && code != 0:
		return nil, "", fmt.Errorf("reading %s on %s failed with status %d%s", r.spec.subject(), r.spec.Host, code, r.said())
	case !ok:
		return nil, "", r.unmarked()
	}
	if err := r.toolRefused(word, program, t); err != nil {
		return nil, "", err
	}
	switch word {
	case "nosudo":
		return nil, fmt.Sprintf("%s has no sudo, so %s cannot run as root there", r.spec.Host, t.line()), nil
	case "needroot":
		return nil, fmt.Sprintf("%s needs root, and the ssh user on %s is not root: write sudo: true beside %s, record it with errata plugin sudo, and grant it on the host with %s", t.line(), r.spec.Host, t.key, toolGrants(r.spec, program)), nil
	case "denied":
		return r.toolDenied(code, program, t)
	}
	return r.toolRan(code, data, name, maxBytes)
}

// toolRefused is the error for a mark that names a program the plugin
// will not run or name in a sudoers line, or nil: one the host does not
// have, one that is not root's alone, one that resolves to a program of
// another name, and a needroot, denied or sudo mark whose path does not end in
// t's program's name, which the script never writes, so the sudoers line
// a gap prints names a program of t's name alone, whatever the host says.
func (r run) toolRefused(word, program string, t tool) error {
	switch {
	case word == "notinstalled":
		return fmt.Errorf("%s has no %s, in the system's directories or on the ssh user's PATH, so %s cannot run", r.spec.Host, t.argv[0], t.line())
	case word == "unsafe":
		return fmt.Errorf("%s needs root, and on %s the %s it would run is not root's alone: %s, on its path or the path it resolves to, is owned by another user, writable by group or others, or does not resolve. Whoever may change it could run anything as root, so the plugin neither runs it through sudo nor names a sudoers line for it; install %s where root owns every directory up to / and no group or other may write one", t.line(), r.spec.Host, t.argv[0], program, t.argv[0])
	case word == "renamed":
		return fmt.Errorf("%s needs root, and on %s the %s it finds resolves to %s, a program of another name, which a link on the ssh user's PATH may choose; the plugin neither runs it through sudo nor names a sudoers line for it. Install %s under its own name where root owns every directory up to /", t.line(), r.spec.Host, t.argv[0], program, t.argv[0])
	case (word == "needroot" || word == "denied" || word == modeSudo) && path.Base(program) != t.argv[0]:
		return fmt.Errorf("%s on %s: the read script's mark %s names %s, which is not %s, and the script never writes that", t.line(), r.spec.Host, word, program, t.argv[0])
	}
	return nil
}

// toolDenied is the reply where sudo -n -l -u root, asked whether it runs
// t's command by program without a password, exited with code: a gap
// naming the sudoers line where sudo said no, with its status 1 and on
// stderr nothing, as where another argument vector is granted, or words it
// writes for a refusal; else an error, so a sudo that fails in words the
// plugin does not know makes the rule unknown rather than skip it. No
// program ran, so the stderr is sudo's own.
func (r run) toolDenied(code int, program string, t tool) ([]wire.File, string, error) {
	if code != 1 || (r.said() != "" && !sudoRefused(r.stderr)) {
		return nil, "", fmt.Errorf("sudo -n -l -u root on %s, asked whether it runs %s without a password, failed with status %d%s", r.spec.Host, t.line(), code, r.toolSaid())
	}
	why := "sudo -n -l -u root does not list it"
	if r.said() != "" {
		why = r.message()
	}
	return nil, fmt.Sprintf("sudo on %s will not run %s without a password: %s; the sudoers line that grants it is %s", r.spec.Host, t.line(), why, toolSudoersLine(r.spec, program, t)), nil
}

// toolRan is the reply of t's command that ran, as the ssh user or through
// sudo, and exited with code: on 0, what check makes of what it wrote, as
// one file under name, which with its path comes to at most maxBytes, and
// for a command of more, what it wrote, which toolMoreOf hands check;
// else toolFailed's. A command of more that stops the read stops it with
// its own gap or error.
func (r run) toolRan(code int, data []byte, name string, maxBytes int64) ([]wire.File, string, error) {
	t := r.tool()
	switch {
	case code != 0:
		return r.toolFailed(code, data, name, maxBytes, t)
	case int64(len(data)) > r.limit:
		return nil, "", r.pastMaxBytes(maxBytes)
	case r.step > 0:
		return []wire.File{{Path: name, Data: data}}, "", nil
	}
	reply, err := t.check(r, data, r.toolMoreOf(name, maxBytes))
	var stop *toolStop
	switch {
	case errors.As(err, &stop):
		return nil, stop.gap, stop.err
	case err != nil:
		return nil, "", fmt.Errorf("%s on %s wrote %w%s", t.line(), r.spec.Host, err, r.said())
	}
	return []wire.File{{Path: name, Data: reply}}, "", nil
}

// toolMoreOf runs a command of more on the host as r's ran, through ssh
// again, and returns what it wrote on a status of 0; any other end, read
// as r's own would be, is a *toolStop.
func (r run) toolMoreOf(name string, maxBytes int64) toolMore {
	return func(i int) ([]byte, error) {
		n, err := r.again(toolCommand(r.spec.toolMode(), r.spec.tool().more[i]))
		if !n.started {
			return nil, &toolStop{err: fmt.Errorf("cannot run ssh: %w", err)}
		}
		n.step = i + 1
		files, gap, err := n.toolOutcome(err, maxBytes, name)
		if gap != "" || err != nil {
			return nil, &toolStop{gap: gap, err: err}
		}
		return files[0].Data, nil
	}
}

// tool is the tool read r ran: its spec's, with the command r ran as its
// argv, which for a command of more answers neither missing nor absent.
func (r run) tool() tool {
	t := r.spec.tool()
	if r.step > 0 {
		t.argv, t.missing, t.absent = t.more[r.step-1], nil, nil
	}
	return t
}

// toolFailed is the reply of t's command that ran, wrote data on stdout
// and exited with code, not 0: no file where the tool says the thing
// asked after is not there (missing), the reply that says so where that
// is a value (absent), as one file under name, and an error otherwise,
// never a gap. Through sudo, sudo -n -l -u root had said yes before it
// ran, so the failure is the tool's whatever its stderr says: sshd -T
// writes paths and words of the config there, and a HostKey path that
// holds a password is required must not skip the rule.
func (r run) toolFailed(code int, data []byte, name string, maxBytes int64, t tool) ([]wire.File, string, error) {
	if t.missing != nil && t.missing(r.stderr) {
		return []wire.File{}, "", nil
	}
	if t.absent != nil {
		if reply, ok := t.absent(r, code, data); ok {
			return r.file(name, reply, maxBytes)
		}
	}
	return nil, "", fmt.Errorf("%s on %s failed with status %d%s", t.line(), r.spec.Host, code, r.toolSaid())
}

// toolSaid is ": " and what the tool wrote on stderr, or that it wrote
// nothing there: the script ran, so the stderr is the tool's or sudo's,
// never ssh's, as message words an empty one.
func (r run) toolSaid() string {
	if said := r.said(); said != "" {
		return said
	}
	return " and wrote nothing on stderr"
}

// sudoRefusals are the words sudo writes when it does not run a command
// or list it: it would ask for a password, which -n refuses, or its rules
// do not grant the command or the user (sudo 1.9). sudo-rs 0.2.9 and later
// say interactive authentication is required where a password is wanted
// (measured, 0.2.16). Earlier sudo-rs writes the same words there only when
// PAM's auth stack fails with an authentication error, as Debian 13's stock
// common-auth does through pam_deny (measured, 0.2.5; 0.2.8 read in its
// source, not run). Another stack may write a PAM error, which any fault of
// PAM writes too, so those words stay out and the rule is unknown.
// They are read on the stderr of sudo -n -l -u root alone, where no
// program has written: a refusal sudo words otherwise makes the rule
// unknown with its message, never skipped in silence.
var sudoRefusals = []string{
	"a password is required",
	"a terminal is required",
	"interactive authentication is required",
	" is not allowed to execute ",
	" is not in the sudoers file",
	" may not run sudo on ",
}

// sudoRefused reports whether stderr says sudo refused to run the command.
func sudoRefused(stderr string) bool {
	for _, words := range sudoRefusals {
		if strings.Contains(stderr, words) {
			return true
		}
	}
	return false
}

// toolSudoersLine is the sudoers line that lets the ssh user of s run t's
// command as root through sudo -n -u root and nothing wider: the program by the
// path the host has it at, and its arguments as the plugin runs them.
func toolSudoersLine(s Spec, program string, t tool) string {
	user := sshUser(s)
	if user == "" {
		user = "<ssh user>"
	}
	return user + " ALL=(root) NOPASSWD: " + strings.Join(append([]string{program}, t.argv[1:]...), " ")
}

// toolGrants names the sudoers line of each command s's tool may run, as
// a gap that asks for them all words it: the sudoers line, or the sudoers
// lines, joined by and.
func toolGrants(s Spec, program string) string {
	t := s.tool()
	var lines []string
	for _, argv := range t.commands() {
		t.argv = argv
		lines = append(lines, toolSudoersLine(s, program, t))
	}
	if len(lines) == 1 {
		return "the sudoers line " + lines[0]
	}
	return "the sudoers lines " + strings.Join(lines, " and ")
}

// nftMissing reports whether nft's stderr says the table it was asked to
// list is not there: nft writes Error: No such file or directory, and from
// 1.0 a guess at the table meant after it.
func nftMissing(stderr string) bool {
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "Error: No such file or directory") {
			return true
		}
	}
	return false
}

// nftReply is the reply of nft -j list table: what nft wrote, once it is
// one JSON object of the member nftables alone, a list, which holds the
// table asked for and no other. An empty answer, a list with no table and
// another table's list are errors, so a rule over the table's chains never
// reads a list with none as the table's.
func (r run) nftReply(data []byte) ([]byte, error) {
	var doc struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&doc); err != nil {
		return nil, fmt.Errorf("no JSON document of nftables: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	var tables []string
	for _, item := range doc.Nftables {
		raw, ok := item["table"]
		if !ok {
			continue
		}
		var t struct {
			Family string `json:"family"`
			Name   string `json:"name"`
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("a table that is no family and name: %w", err)
		}
		tables = append(tables, t.Family+" "+t.Name)
	}
	if want := r.spec.nft.Family + " " + r.spec.nft.Table; !slices.Equal(tables, []string{want}) {
		return nil, fmt.Errorf("the tables %q, where the table asked for is %s alone", tables, want)
	}
	return data, nil
}

// sshdLine is a line of sshd -T: a keyword in lower case, then a space and
// its value.
var sshdLine = regexp.MustCompile(`^[a-z][a-z0-9]* .*$`)

// sshdReply is the reply of sshd -T: what it wrote, once that is at least
// one line and every line is a keyword and its value, ending in a line
// break. sshd -T writes every setting, so an empty answer is no settings
// at all, which a rule allowing an empty value would read as passing.
func (r run) sshdReply(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing, where it writes every setting")
	}
	return data, everyLine(data, func(line string) bool { return sshdLine.MatchString(line) }, "a keyword and its value")
}

// noAuditRules is what auditctl -l writes where the kernel holds no rule.
const noAuditRules = "No rules\n"

// auditReply is the reply of auditctl -l: no bytes where it says the kernel
// holds no rule, else what it wrote, once that is at least one line and
// every line is a rule as auditctl writes it, starting with -, ending in a
// line break. A reader finds no value in no bytes, so the rule is unknown
// unless allow_empty lists its extractor, and never reads No rules as a
// rule.
func (r run) auditReply(data []byte) ([]byte, error) {
	switch {
	case string(data) == noAuditRules:
		return []byte{}, nil
	case len(data) == 0:
		return nil, errors.New("nothing, where it writes No rules for none")
	}
	return data, everyLine(data, func(line string) bool { return strings.HasPrefix(line, "-") }, "a rule")
}

// everyLine refuses data unless it ends in a line break and ok holds of
// each line without it; the error names the first line that is not what,
// or the last line's missing break.
func everyLine(data []byte, ok func(string) bool, what string) error {
	if data[len(data)-1] != '\n' {
		return errors.New("a last line with no line break")
	}
	for line := range strings.Lines(string(data)) {
		if l := strings.TrimSuffix(line, "\n"); !ok(l) {
			return fmt.Errorf("%q, which is not %s", l, what)
		}
	}
	return nil
}
