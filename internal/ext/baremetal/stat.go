package baremetal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// statModule is stat: an absolute path whose type, mode and owner the
// read replies as a JSON document, without reading the file; type names
// what it asks to find there.
var statModule = module{
	key: "stat", takes: "an absolute path asked after and not read",
	set:       func(s Spec) bool { return s.Stat != "" },
	modifiers: []modifier{{"type", func(s Spec) bool { return s.Type != "" }, "names what stat asks to find at its path"}},
	parse:     checkStatType,
	path:      func(s Spec) (string, error) { return s.Stat, checkPath("stat", s.Stat) },
	kind:      always(kindStat),
	tool:      noTool,
	sudo:      sudoNever,
	document:  func(s Spec) document { return document{"stat " + s.Stat, "mode"} },
	exists:    thereAlways,
}

// checkStatType refuses a value of type no stat replies, so a misspelt
// type is never read as file.
func checkStatType(s *Spec) error {
	if s.Type != "" && !slices.Contains(statTypes, s.Type) {
		return fmt.Errorf("type %q is none of %s", s.Type, strings.Join(statTypes, ", "))
	}
	return nil
}

// statTypes are the values of a stat's type, the kinds of file stat(2)
// tells apart, in the order the reference lists them. file is a regular
// file, char and block a character and a block device.
var statTypes = []string{"file", "directory", "link", "char", "block", "fifo", "socket"}

// fileTypes are statTypes by the bits of st_mode that S_IFMT masks, as
// Linux and every POSIX system number them.
var fileTypes = map[uint64]string{
	0o100000: "file",
	0o040000: "directory",
	0o120000: "link",
	0o020000: "char",
	0o060000: "block",
	0o010000: "fifo",
	0o140000: "socket",
}

// sIFMT masks the type of a file out of st_mode, and permBits its
// permissions with the setuid, setgid and sticky bits.
const (
	sIFMT    = 0o170000
	permBits = 0o7777
)

// The modes of statScript: stat follows a link at the path to what it
// leads to, as test -e does, and lstat asks after the link itself.
const (
	modeStat  = "stat"
	modeLstat = "lstat"
)

// statWord is the word of the mark statScript writes before its stat.
const statWord = "stat"

// statFormat is what stat -c writes of a file: st_mode in hex, which
// holds the type and the permissions in one number no locale changes, the
// owner's and the group's numbers, and their names, last, since a name
// may hold a space. A name holds no :, which passwd and group(5) use to
// part their fields, so the five fields part at each :. GNU coreutils and
// busybox take the same -c and the same directives, and each writes
// UNKNOWN for a number the host has no name for.
const statFormat = "%f:%u:%g:%U:%G"

// statScript is the program the plugin runs on a host for stat, by sh,
// with the mode as $1 and the path as $2. It first asks stat -c of /: a
// host whose stat takes no -c, such as FreeBSD's or macOS's, answers as
// errata-ext-baremetal v0.2.0 did, by test alone, with the mark
// nostatfile where a regular file is there and nostat where something
// else is, and the plugin replies only what test tells (statAnswer).
// Else, for lstat and a link at the path, it writes the mark stat, the
// link's stat line, and the link's target as readlink writes it, a line
// break after it; where test -e finds something at the path, it writes
// the mark stat and the stat line of what the path leads to. Where
// nothing is there the walk says why, as for a file (walk). A stat or a
// readlink that fails after the mark ends the script with its status,
// which is an error, never a stat read short. Like script it holds no
// single quote, no backslash and no !.
const statScript = `m=$1; f=$2; nc=; ` +
	`say() { echo errata-baremetal:$1; exit 0; }; ` +
	`nosearch() { say nosearch; }; ` +
	`stat -L -c %f -- / >/dev/null 2>&1 || nc=1; ` +
	`if [ "$m" = lstat ] && [ -L "$f" ]; then [ -n "$nc" ] && say nostat; echo errata-baremetal:stat; stat -c ` + statFormat + ` -- "$f" || exit 1; exec readlink -- "$f"; fi; ` +
	`if [ -e "$f" ]; then if [ -n "$nc" ]; then [ -f "$f" ] && say nostatfile; say nostat; fi; echo errata-baremetal:stat; exec stat -L -c ` + statFormat + ` -- "$f"; fi; ` +
	walk

// statCommand is the command ssh sends the host to stat p in mode: sh
// running statScript with mode and p as its arguments, every word quoted.
func statCommand(mode, p string) string {
	return strings.Join([]string{"sh", "-c", quote(statScript), "sh", quote(mode), quote(p)}, " ")
}

// statType is the type s asks to find at its path: its type, or file
// when it names none.
func (s Spec) statType() string {
	if s.Type == "" {
		return "file"
	}
	return s.Type
}

// statMode is the mode statScript runs in for s: lstat when s asks for a
// link, which following it would never find, and stat otherwise.
func (s Spec) statMode() string {
	if s.statType() == "link" {
		return modeLstat
	}
	return modeStat
}

// stat is the document a stat replies: every field a string, as the
// kernel tables' records are. Mode is the permissions in four octal
// digits, such as 0644 or 4755. User and Group are the names the host
// gives the owner's and the group's numbers, empty where it has none.
// Target is a link's target as readlink writes it, empty for anything
// but a link.
type stat struct {
	Type   string `json:"type"`
	Mode   string `json:"mode"`
	UID    string `json:"uid"`
	User   string `json:"user"`
	GID    string `json:"gid"`
	Group  string `json:"group"`
	Target string `json:"target"`
}

// statAnswer is the reply of a stat that exited 0: the document under
// name, when what is at the path is of the type s asks for; the answer of
// a host whose stat takes no -c (bareAnswer); no file, a gap or an error
// by the walk's mark; or an error. Every field must parse: a mode, a
// number or a name that does not is an error, never a field left empty
// or 0, since a rule over an owner or a mode could pass on it.
func (r run) statAnswer(name string, maxBytes int64) ([]wire.File, string, error) {
	switch string(r.out) {
	case mark + "nostatfile\n":
		return r.bareAnswer(name, true, maxBytes)
	case mark + "nostat\n":
		return r.bareAnswer(name, false, maxBytes)
	}
	data, ok := bytes.CutPrefix(r.out, []byte(mark+statWord+"\n"))
	if !ok {
		return r.walkAnswer()
	}
	st, err := r.parseStat(string(data))
	if err != nil {
		return nil, "", err
	}
	if want := r.spec.statType(); st.Type != want {
		return nil, "", fmt.Errorf("%s on %s is a %s, not a %s; name the type to find there with type, such as type: %s", r.spec.path, r.spec.Host, st.Type, want, st.Type)
	}
	doc, err := json.Marshal(st)
	if err != nil {
		return nil, "", err
	}
	return r.file(name, doc, maxBytes)
}

// unread are the fields of stat's document that a host whose stat takes
// no -c cannot give, which its document leaves out and names under
// unknown (bareStat).
var unread = []string{"mode", "uid", "user", "gid", "group"}

// bareStat is the document of a regular file on a host whose stat takes
// no -c: its type and its empty target, which test tells, and the fields
// test cannot tell named under Unknown and left out, so a rule over one
// finds no value there, never an empty mode or owner it could pass on.
type bareStat struct {
	Type    string   `json:"type"`
	Target  string   `json:"target"`
	Unknown []string `json:"unknown"`
}

// markedStat is bareStat in a reply of protocol 7: every field of stat's
// document, those test cannot tell empty, and the reply marks them not
// literal (marks.go).
type markedStat struct {
	stat
	Unknown []string `json:"unknown"`
}

// bareAnswer is the reply of a stat on a host whose stat takes no -c,
// where test found a regular file at the path when file is set, and
// something else there when it is not. For the type file, which stat asks
// for when the object names none, it is what errata-ext-baremetal v0.2.0
// replied, so exists reads as it did: a regular file is there, and
// anything else is an error. Any other type, which v0.2.0 did not take,
// is an error naming the host's stat.
func (r run) bareAnswer(name string, file bool, maxBytes int64) ([]wire.File, string, error) {
	switch {
	case r.spec.statType() != "file":
		return nil, "", fmt.Errorf("the stat on %s takes no -c, as FreeBSD's and macOS's do not, so stat cannot ask for type %s at %s there; with no type named it asks only whether a regular file is there", r.spec.Host, r.spec.statType(), r.spec.path)
	case !file:
		return nil, "", fmt.Errorf("%s on %s is not a regular file", r.spec.path, r.spec.Host)
	}
	var bare any = bareStat{Type: "file", Unknown: unread}
	if r.spec.marks {
		bare = markedStat{stat: stat{Type: "file"}, Unknown: unread}
	}
	doc, err := json.Marshal(bare)
	if err != nil {
		return nil, "", err
	}
	return r.file(name, doc, maxBytes)
}

// parseStat reads data, what statScript wrote after its mark: the stat
// line, then for a link its target and a line break.
func (r run) parseStat(data string) (stat, error) {
	line, rest, ok := strings.Cut(data, "\n")
	if !ok {
		return stat{}, fmt.Errorf("the stat of %s on %s has no line break at its end", r.spec.path, r.spec.Host)
	}
	st, err := statLine(line)
	if err != nil {
		return stat{}, fmt.Errorf("the stat of %s on %s %w", r.spec.path, r.spec.Host, err)
	}
	if st.Target, err = linkTarget(st.Type, rest); err != nil {
		return stat{}, fmt.Errorf("the stat of %s on %s %w", r.spec.path, r.spec.Host, err)
	}
	return st, nil
}

// statLine reads a line statFormat wrote. Its error completes "the stat
// of <path>".
func statLine(line string) (stat, error) {
	f := strings.Split(line, ":")
	if len(f) != 5 {
		return stat{}, fmt.Errorf("is %q, not a mode, two numbers and two names parted by colons", line)
	}
	raw, err := strconv.ParseUint(f[0], 16, 32)
	if err != nil || fileTypes[raw&sIFMT] == "" || raw > sIFMT|permBits {
		return stat{}, fmt.Errorf("has the mode %q, no file's mode in hex", f[0])
	}
	st := stat{Type: fileTypes[raw&sIFMT], Mode: fmt.Sprintf("%04o", raw&permBits)}
	if st.UID, st.User, err = owner("owner", f[1], f[3]); err != nil {
		return stat{}, err
	}
	if st.GID, st.Group, err = owner("group", f[2], f[4]); err != nil {
		return stat{}, err
	}
	return st, nil
}

// unnamed is what stat -c writes for %U or %G of a number the host has no
// name for, in GNU coreutils and busybox alike.
const unnamed = "UNKNOWN"

// owner is the number and the name of what, the owner or the group, from
// the decimal number and the name stat wrote: the name empty for unnamed.
// An empty name is no name stat writes, so it is refused, not read as
// none. Its error completes "the stat of <path>".
func owner(what, number, name string) (string, string, error) {
	n, err := strconv.ParseUint(number, 10, 32)
	switch {
	case err != nil:
		return "", "", fmt.Errorf("has the %s %q, no decimal number", what, number)
	case name == "" || strings.ToValidUTF8(name, "") != name:
		return "", "", fmt.Errorf("has the %s's name %q, which is empty or no UTF-8", what, name)
	case name == unnamed:
		name = ""
	}
	return strconv.FormatUint(n, 10), name, nil
}

// linkTarget is a link's target from rest, what readlink wrote after the
// stat line: the target and one line break, the break dropped. A link
// with no target is none Linux makes. Anything after a stat line of
// another type is no answer of the script's. Its error completes "the
// stat of <path>".
func linkTarget(typ, rest string) (string, error) {
	if typ != "link" {
		if rest != "" {
			return "", fmt.Errorf("has %q after its stat line, which no file of type %s has", rest, typ)
		}
		return "", nil
	}
	target, ok := strings.CutSuffix(rest, "\n")
	if !ok || target == "" || strings.ToValidUTF8(target, "") != target {
		return "", fmt.Errorf("is a link whose target %q is empty, cut short or no UTF-8", rest)
	}
	return target, nil
}
