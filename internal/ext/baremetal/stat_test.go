package baremetal

import (
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// statSpec is a read's spec of a stat of p on nas1, asking for typ, or
// for a regular file when typ is empty, as JSON.
func statSpec(p, typ string) string {
	if typ == "" {
		return `{"host":"nas1","stat":"` + p + `"}`
	}
	return `{"host":"nas1","stat":"` + p + `","type":"` + typ + `"}`
}

// statDoc is the document a read of spec replied, failing the test unless
// it replied one file under the path without its leading /.
func statDoc(t *testing.T, spec, p string) stat {
	t.Helper()
	r := readReply(t, spec, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != p[1:] {
		t.Fatalf("a read of %s replied %+v, want one document under %s", spec, r, p[1:])
	}
	var st stat
	if err := json.Unmarshal(r.Files[0].Data, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// names are the names this host gives uid and gid, empty where it has
// none, as stat writes UNKNOWN for them; read through os/user, not stat.
func names(uid, gid int) (string, string) {
	u, g := "", ""
	if x, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		u = x.Username
	}
	if x, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
		g = x.Name
	}
	return u, g
}

// stat replies what is at the path, run here through the host's shell,
// stat and readlink: a regular file with its mode in four octal digits,
// setuid among them, and its owner and group by number and name; a
// directory, a character device and a link that dangles, each asked for
// by its type; and a link to a file, followed to the file's own mode,
// when the type is file, as test -e follows it. Planted breaks: the mode
// masked with 0777, so 4755 reads 0755; lstat not asked for a link, so a
// dangling link is nothing there; the mode's type bits read as a
// directory's for every file; the target left out.
func TestStatRepliesTheTypeModeOwnerAndTarget(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	file := filepath.Join(dir, "setuid")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, os.ModeSetuid|0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "iscsi")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	dangling, toFile := filepath.Join(dir, "dangling"), filepath.Join(dir, "tofile")
	if err := os.Symlink("/nonexistent/errata target", dangling); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("setuid", toFile); err != nil {
		t.Fatal(err)
	}
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	u, g := names(os.Getuid(), os.Getgid())
	for _, c := range []struct {
		p, typ string
		want   stat
	}{
		{file, "", stat{Type: "file", Mode: "4755", UID: uid, User: u, GID: gid, Group: g}},
		{sub, "directory", stat{Type: "directory", Mode: "0750", UID: uid, User: u, GID: gid, Group: g}},
		{dangling, "link", stat{Type: "link", Mode: "0777", UID: uid, User: u, GID: gid, Group: g, Target: "/nonexistent/errata target"}},
		{toFile, "file", stat{Type: "file", Mode: "4755", UID: uid, User: u, GID: gid, Group: g}},
	} {
		if got := statDoc(t, statSpec(c.p, c.typ), c.p); got != c.want {
			t.Errorf("a stat of %s for %q replied %+v, want %+v", c.p, c.typ, got, c.want)
		}
	}
	info, err := os.Stat("/dev/null")
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		t.Skip("this host has no character device at /dev/null")
	}
	if got := statDoc(t, statSpec("/dev/null", "char"), "/dev/null"); got.Type != "char" || got.Mode != "0666" || got.Target != "" {
		t.Errorf("a stat of /dev/null replied %+v, want a char device of mode 0666", got)
	}
}

// What is at the path must be of the type the stat asks for, or the read
// is an error naming both, never the document of another type, which a
// rule over a mode alone could pass on: a directory asked for as a file,
// the default; a file asked for as a directory; a file asked for as a
// link; and a link that dangles asked for as a file is nothing there, as
// test -e reads it. Planted breaks: the type not compared; lstat asked in
// every mode, so a link to a file is a link.
func TestStatOfAnotherTypeIsAnError(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{
		statSpec(dir, ""):           dir + " on nas1 is a directory, not a file; name the type to find there with type, such as type: directory",
		statSpec(file, "directory"): file + " on nas1 is a file, not a directory; name the type to find there with type, such as type: file",
		statSpec(file, "link"):      file + " on nas1 is a file, not a link",
	} {
		if r := readReply(t, spec, 1<<20); r.Error == nil || !strings.HasPrefix(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want the error %q", spec, r, want)
		}
	}
	if r := readReply(t, statSpec(dangling, ""), 1<<20); r.Files == nil || len(r.Files) != 0 || r.Error != nil {
		t.Errorf("a stat of a dangling link as a file replied %+v, want no file", r)
	}
}

// Every field of the stat line must parse, or the read is an error that
// names it, never a field read as empty or 0: a line cut short, a field
// too many or too few, a mode that is empty, not hex or of no type stat
// knows, an owner or a group that is not a decimal or has an empty name,
// a link with no target, or one cut short, and a file with text after its
// line. UNKNOWN, which stat writes for a number with no name, is an empty
// name, with the number kept. Planted breaks: a mode that does not parse
// read as 0; the type bits not checked; an empty name taken; UNKNOWN kept
// as a name; text after a file's line taken.
func TestAStatThatDoesNotParseIsAnError(t *testing.T) {
	p := "/etc/crowdsec/key.yaml"
	for out, want := range map[string]string{
		"81a4:0:0:root:root":          "has no line break at its end",
		"81a4:0:0:root\n":             `is "81a4:0:0:root", not a mode, two numbers and two names parted by colons`,
		"81a4:0:0:root:root:x\n":      "not a mode, two numbers and two names",
		":0:0:root:root\n":            `has the mode "", no file's mode in hex`,
		"0x81a4:0:0:root:root\n":      "no file's mode in hex",
		"f1a4:0:0:root:root\n":        `has the mode "f1a4", no file's mode in hex`,
		"181a4:0:0:root:root\n":       "no file's mode in hex",
		"81a4::0:root:root\n":         `has the owner "", no decimal number`,
		"81a4:0:-1:root:root\n":       `has the group "-1", no decimal number`,
		"81a4:0:0::root\n":            `has the owner's name "", which is empty or no UTF-8`,
		"81a4:0:0:root:\xff\n":        "has the group's name",
		"a1ff:0:0:root:root\n":        `is a link whose target "" is empty`,
		"a1ff:0:0:root:root\n/x":      "is a link whose target",
		"a1ff:0:0:root:root\n\n":      "is a link whose target",
		"81a4:0:0:root:root\nstray\n": `has "stray\n" after its stat line, which no file of type file has`,
	} {
		typ := "file"
		if strings.HasPrefix(out, "a1ff") {
			typ = "link"
		}
		fakeSSH(t, answering(mark+"stat\n"+out))
		r := readReply(t, statSpec(p, typ), 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, "the stat of "+p+" on nas1 ") || !strings.Contains(*r.Error, want) {
			t.Errorf("the stat line %q replied %+v, want an error naming %q", out, r, want)
		}
	}
	fakeSSH(t, answering(mark+"stat\n81a4:1001:1001:UNKNOWN:UNKNOWN\n"))
	if got := statDoc(t, statSpec(p, ""), p); got != (stat{Type: "file", Mode: "0644", UID: "1001", GID: "1001"}) {
		t.Errorf("a stat of an owner with no name replied %+v, want the numbers and empty names", got)
	}
}

// A stat or a readlink that fails after the script's mark is an error with
// its status and message, never a document of what came before: run here
// through the host's shell with a stat that takes -c, as the script's
// first stat of / finds, and fails on every other path, and a readlink
// that fails on a link. Planted breaks: the || exit 1 after the link's stat
// dropped; the stat run without exec, so the script exits 0.
func TestAStatThatFailsMidAnswerIsAnError(t *testing.T) {
	dir := t.TempDir()
	bin := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/x", link); err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("stat")
	if err != nil {
		t.Skip("this host has no stat")
	}
	if err := os.WriteFile(filepath.Join(bin, "stat"), []byte("#!/bin/sh\nfor p; do :; done\n[ \"$p\" = / ] && exec "+real+" \"$@\"\necho 'stat: cannot statx: Input/output error' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeSSH(t, "PATH="+bin+":$PATH; export PATH; "+thisHost)
	for _, spec := range []string{statSpec(dir, "directory"), statSpec(link, "link")} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, "failed with status 1: stat: cannot statx: Input/output error") {
			t.Errorf("a stat that fails replied %+v, want an error with stat's message", r)
		}
	}
	if err := os.Remove(filepath.Join(bin, "stat")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "readlink"), []byte("#!/bin/sh\necho 'readlink: Input/output error' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := readReply(t, statSpec(link, "link"), 1<<20); r.Error == nil || !strings.Contains(*r.Error, "failed with status 1: readlink: Input/output error") {
		t.Errorf("a readlink that fails replied %+v, want an error with readlink's message", r)
	}
}

// type goes with stat alone and takes the seven types stat tells apart,
// and stat is read by json or exists, and refused under any other reader
// at load, naming json. Planted breaks: checkModifiers' type cases
// dropped; readBy taking every reader for stat.
func TestTypeGoesWithStatAndStatWithJSON(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		`{"host":"nas1","file":"/etc/a","type":"directory"}`: "type names what stat asks to find at its path, and the object names no stat",
		`{"host":"nas1","stat":"/etc/a","type":"dir"}`:       `type "dir" is none of file, directory, link, char, block, fifo, socket`,
		`{"host":"nas1","stat":"/etc/a","type":"File"}`:      `type "File" is none of`,
	} {
		if r := readReply(t, spec, 1<<20); r.Error == nil || *r.Error != want && !strings.HasPrefix(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want the error %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	for _, typ := range statTypes {
		if _, err := ParseSpec([]byte(statSpec("/dev/x", typ))); err != nil {
			t.Errorf("type %s: %v", typ, err)
		}
	}
	s := mustSpec(t, statSpec("/etc/a", ""))
	for reader, want := range map[string]string{"json": "", "exists": "", "regex": "stat /etc/a replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: mode}, or with exists"} {
		if err := s.readBy(reader); want == "" && err != nil || want != "" && (err == nil || err.Error() != want) {
			t.Errorf("stat under %s: %v, want %q", reader, err, want)
		}
	}
}

// The command of a stat is sh running statScript, every word quoted, in
// lstat for a link alone, and the script survives quote whole. Planted
// break: statMode giving lstat for every type.
func TestTheStatCommandQuotesEveryWord(t *testing.T) {
	if strings.ContainsAny(statScript, `'\`) || strings.Contains(strings.ReplaceAll(statScript, "!=", ""), "!") {
		t.Fatalf("statScript holds a single quote, a backslash or a ! that csh reads as history: %s", statScript)
	}
	for typ, mode := range map[string]string{"": "stat", "directory": "stat", "link": "lstat"} {
		s := mustSpec(t, statSpec("/etc/a", typ))
		if got, want := s.asked(1<<20, 1<<20, "etc/a").command, "sh -c '"+statScript+"' sh '"+mode+"' '/etc/a'"; got != want {
			t.Errorf("type %q sent %s, want %s", typ, got, want)
		}
	}
}

// statScript and globScript read alike under busybox, whose sh, stat, od
// and readlink a NAS vendor or Alpine may ship in place of GNU's: run
// here through busybox alone on PATH, a stat of a directory, of a link
// that dangles and of a file of mode 0640, and a glob with contents, reply
// as they do under GNU coreutils. CI's image installs busybox, so the test
// fails in CI where it finds none, and skips only on a machine of a
// developer's that has none. Planted break: stat called with GNU's long
// option --format=, which busybox does not take.
func TestTheScriptsReadAlikeUnderBusybox(t *testing.T) {
	busybox, err := exec.LookPath("busybox")
	switch {
	case err != nil && os.Getenv("CI") != "":
		t.Fatal("CI's image installs busybox (ci/image/Dockerfile), and this run finds none on PATH")
	case err != nil:
		t.Skip("this host has no busybox")
	}
	bin := t.TempDir()
	for _, applet := range []string{"sh", "stat", "od", "readlink", "cat", "ls"} {
		if err := os.Symlink(busybox, filepath.Join(bin, applet)); err != nil {
			t.Fatal(err)
		}
	}
	fakeSSH(t, "PATH="+bin+"; export PATH; "+thisHost)
	dir := hwmon(t)
	file := filepath.Join(dir, "hwmon0", "name")
	for p, mode := range map[string]os.FileMode{file: 0o640, dir: 0o755} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink("/nonexistent", dangling); err != nil {
		t.Fatal(err)
	}
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	u, g := names(os.Getuid(), os.Getgid())
	for _, c := range []struct {
		p, typ string
		want   stat
	}{
		{file, "", stat{Type: "file", Mode: "0640", UID: uid, User: u, GID: gid, Group: g}},
		{dir, "directory", stat{Type: "directory", Mode: "0755", UID: uid, User: u, GID: gid, Group: g}},
		{dangling, "link", stat{Type: "link", Mode: "0777", UID: uid, User: u, GID: gid, Group: g, Target: "/nonexistent"}},
	} {
		if got := statDoc(t, statSpec(c.p, c.typ), c.p); got != c.want {
			t.Errorf("under busybox a stat of %s replied %+v, want %+v", c.p, got, c.want)
		}
	}
	r := readReply(t, `{"host":"nas1","glob":"`+filepath.Join(dir, "hwmon[01]", "name")+`","contents":true}`, 1<<20)
	if r.Error != nil || len(r.Files) != 2 || string(r.Files[0].Data) != "nct6775\n" || string(r.Files[1].Data) != "it8613\n" {
		t.Errorf("under busybox the glob replied %+v, want the two names", r)
	}
}

// noStatC is a stat that takes no -c, as FreeBSD's and macOS's do not,
// which the fake ssh puts first on PATH before it runs the command as
// this host would.
func noStatC(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "stat"), []byte("#!/bin/sh\necho 'stat: illegal option -- c' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeSSH(t, "PATH="+bin+":$PATH; export PATH; "+thisHost)
}

// On a host whose stat takes no -c, stat with no type, or type file,
// answers as errata-ext-baremetal v0.2.0 did, by test alone: a regular
// file, or a link to one, is there, as a document of its type and its
// empty target that names the fields it cannot read under unknown and
// holds none of them, so exists reads true and a rule over the mode finds
// no value; a directory there is an error; a link that dangles and a
// path with nothing there are no file. Any other type is an error naming
// the host's stat, where something is there. Run here through the host's
// shell with a stat that refuses -c. Planted breaks: the probe of stat -c
// dropped, so stat's refusal is the answer; nostatfile read as nostat;
// the type not compared on such a host.
func TestAHostWhoseStatTakesNoCAnswersAsBefore(t *testing.T) {
	noStatC(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	toFile, dangling := filepath.Join(dir, "tofile"), filepath.Join(dir, "dangling")
	if err := os.Symlink("f", toFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("gone", dangling); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, toFile} {
		for _, typ := range []string{"", "file"} {
			r := readReply(t, statSpec(p, typ), 1<<20)
			if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != `{"type":"file","target":"","unknown":["mode","uid","user","gid","group"]}` {
				t.Errorf("a stat of %s for %q with no stat -c replied %+v, want the document of a file with its unread fields named", p, typ, r)
			}
		}
	}
	for _, p := range []string{dangling, filepath.Join(dir, "none")} {
		if r := readReply(t, statSpec(p, ""), 1<<20); r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
			t.Errorf("a stat of %s with no stat -c replied %+v, want no file", p, r)
		}
	}
	if r := readReply(t, statSpec(dir, ""), 1<<20); r.Error == nil || *r.Error != dir+" on nas1 is not a regular file" {
		t.Errorf("a stat of a directory with no stat -c replied %+v, want v0.2.0's error", r)
	}
	for p, typ := range map[string]string{dir: "directory", dangling: "link", file: "directory"} {
		want := "the stat on nas1 takes no -c, as FreeBSD's and macOS's do not, so stat cannot ask for type " + typ + " at " + p + " there"
		if r := readReply(t, statSpec(p, typ), 1<<20); r.Error == nil || !strings.HasPrefix(*r.Error, want) {
			t.Errorf("a stat of %s for type %s with no stat -c replied %+v, want an error naming the host's stat", p, typ, r)
		}
	}
}

// Read in protocol 7, the stat of a regular file on a host whose stat
// takes no -c writes the fields it cannot read empty, still names them
// under unknown, and marks each not literal, so a rule over the mode is
// unknown rather than empty; read in protocol 4 it answers as before, with
// no mark. A stat on a host whose stat takes -c reads every field and
// marks none. Planted breaks: Spec.marks set for protocol 4; markedStat
// left unused.
func TestAStatThatCannotReadAFieldMarksItInProtocol7(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fakeSSH(t, thisHost)
	if r := readReplyIn(t, wire.Protocol7, statSpec(file, ""), 1<<20); r.Error != nil || len(r.Files) != 1 || r.NotLiteral != nil {
		t.Errorf("a stat that reads every field in protocol 7 replied %+v, want no mark", r)
	}
	noStatC(t)
	r := readReplyIn(t, wire.Protocol7, statSpec(file, ""), 1<<20)
	want := `{"type":"file","mode":"","uid":"","user":"","gid":"","group":"","target":"","unknown":["mode","uid","user","gid","group"]}`
	if r.Error != nil || len(r.Files) != 1 || string(r.Files[0].Data) != want {
		t.Fatalf("a stat with no stat -c in protocol 7 replied %+v, want %s", r, want)
	}
	marks := []wire.NotLiteral{{File: r.Files[0].Path, Paths: []string{"/mode", "/uid", "/user", "/gid", "/group"}}}
	if !reflect.DeepEqual(r.NotLiteral, marks) {
		t.Errorf("not_literal %+v, want %+v", r.NotLiteral, marks)
	}
	if r := readReply(t, statSpec(file, ""), 1<<20); r.NotLiteral != nil || string(r.Files[0].Data) != `{"type":"file","target":"","unknown":["mode","uid","user","gid","group"]}` {
		t.Errorf("a stat with no stat -c in protocol 4 replied %+v, want the document as before and no mark", r)
	}
}
