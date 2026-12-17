package baremetal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// globSpec is a read's spec of the glob pattern on nas1, with contents
// when contents is set, as JSON.
func globSpec(pattern string, contents bool) string {
	if contents {
		return `{"host":"nas1","glob":"` + pattern + `","contents":true}`
	}
	return `{"host":"nas1","glob":"` + pattern + `"}`
}

// hwmon is a tree under a temporary directory standing in for
// /sys/class/hwmon: hwmon0 and hwmon1 with a name each, hwmon2 with
// none, and "hwmon 3", whose name holds a space, with an empty name.
// It returns the directory.
func hwmon(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hwmon")
	for sub, name := range map[string]string{"hwmon0": "nct6775\n", "hwmon1": "it8613\n", "hwmon 3": ""} {
		write(t, filepath.Join(dir, sub, "name"), name)
	}
	if err := os.MkdirAll(filepath.Join(dir, "hwmon2"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// write writes text to the file p, with the directories that lead to it.
func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A glob with contents reads each file it matches, run here through the
// host's shell and od, as its own file under its path, byte for byte,
// in the order of the paths; one whose name holds a space among them, and
// an empty one. Without contents it replies the paths alone, as the JSON
// document glob/paths.json. A directory that holds no name is no match.
// Planted breaks: the pattern quoted in the script, so nothing matches;
// a match's bytes read as its path's; the paths not sorted.
func TestAGlobReadsEachFileItMatches(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := hwmon(t)
	pattern := filepath.Join(dir, "hwmon*", "name")
	r := readReply(t, globSpec(pattern, true), 1<<20)
	want := []wire.File{
		{Path: filepath.Join(dir, "hwmon 3", "name")[1:], Data: []byte{}},
		{Path: filepath.Join(dir, "hwmon0", "name")[1:], Data: []byte("nct6775\n")},
		{Path: filepath.Join(dir, "hwmon1", "name")[1:], Data: []byte("it8613\n")},
	}
	if r.Error != nil || r.Gap != nil || fmt.Sprintf("%q", r.Files) != fmt.Sprintf("%q", want) {
		t.Errorf("the glob with contents replied %+v, want %q", r, want)
	}
	r = readReply(t, globSpec(pattern, false), 1<<20)
	doc := `{"paths":["` + filepath.Join(dir, "hwmon 3", "name") + `","` + filepath.Join(dir, "hwmon0", "name") + `","` + filepath.Join(dir, "hwmon1", "name") + `"]}`
	if r.Error != nil || len(r.Files) != 1 || r.Files[0].Path != "glob/paths.json" || string(r.Files[0].Data) != doc {
		t.Errorf("the glob replied %+v, want glob/paths.json holding %s", r, doc)
	}
}

// A glob that matches nothing is no file, with contents or without, which
// exists reads as false and any other reader as unknown, never an empty
// list a rule could pass on; so is a pattern whose only word is a file
// named as the pattern is written, [a] beside the pattern [a], which sh
// leaves as it is when nothing matches. A file named * is a match of *.
// Planted breaks: the -e test dropped, so the pattern itself is a match;
// the case test dropped, so [a] is one.
func TestAGlobThatMatchesNothingIsNoFile(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "lit", "[a]"), "x")
	write(t, filepath.Join(dir, "star", "*"), "y")
	for _, spec := range []string{
		globSpec(filepath.Join(dir, "none*"), true),
		globSpec(filepath.Join(dir, "none*"), false),
		globSpec(filepath.Join(dir, "lit", "[a]"), true),
	} {
		if r := readReply(t, spec, 1<<20); r.Files == nil || len(r.Files) != 0 || r.Error != nil || r.Gap != nil {
			t.Errorf("a read of %s replied %+v, want no file", spec, r)
		}
	}
	if r := readReply(t, globSpec(filepath.Join(dir, "star", "*"), true), 1<<20); len(r.Files) != 1 || string(r.Files[0].Data) != "y" {
		t.Errorf("a glob of * over a file named * replied %+v, want the file", r)
	}
}

// A glob past maxGlobMatches is an error that says so, never the first
// matches, and one of exactly maxGlobMatches is read. check refuses past
// the bound on its own too, with the same message, so the script's count
// saves only the reading of what is past it, and dropping it fails no
// test. Planted breaks: check's count dropped with the script's; the
// bound read as one fewer.
func TestAGlobPastTheCountBoundIsAnError(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	for i := range maxGlobMatches {
		write(t, filepath.Join(dir, fmt.Sprintf("d%03d", i)), "")
	}
	pattern := filepath.Join(dir, "d*")
	if r := readReply(t, globSpec(pattern, false), 1<<20); r.Error != nil || len(r.Files) != 1 || strings.Count(string(r.Files[0].Data), `"`+dir) != maxGlobMatches {
		t.Fatalf("a glob of %d matches replied %+v, want them all", maxGlobMatches, r)
	}
	write(t, filepath.Join(dir, "d999"), "")
	want := fmt.Sprintf("glob %s on nas1 matches more than %d paths, which the plugin does not read; name a narrower pattern", pattern, maxGlobMatches)
	for _, contents := range []bool{false, true} {
		if r := readReply(t, globSpec(pattern, contents), 1<<20); r.Error == nil || *r.Error != want {
			t.Errorf("a glob of %d matches replied %+v, want %q", maxGlobMatches+1, r, want)
		}
	}
	var out strings.Builder
	out.WriteString(mark + "glob\n")
	for i := range maxGlobMatches + 1 {
		out.WriteString(mark + "path\n" + od(filepath.Join(dir, fmt.Sprintf("d%03d", i))))
	}
	out.WriteString(mark + "end\n")
	fakeSSH(t, answering(out.String()))
	if r := readReply(t, globSpec(pattern, false), 1<<20); r.Error == nil || *r.Error != want {
		t.Errorf("an answer of %d matches with no toomany replied %+v, want %q", maxGlobMatches+1, r, want)
	}
}

// With contents, a match that is no regular file is an error naming it,
// and one the ssh user may not read is a gap naming it, as a file is.
// root reads every file, so the gap's half skips under root. Planted
// breaks: the script's -f test dropped, so od reads a directory and fails
// with its own status; denied read as an error.
func TestAGlobsMatchThatIsNoFileOrUnreadable(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := hwmon(t)
	pattern := filepath.Join(dir, "hwmon*")
	if r := readReply(t, globSpec(pattern, true), 1<<20); r.Error == nil || *r.Error != fmt.Sprintf("glob %s on nas1 matches %q, which is not a regular file, so contents cannot read it", pattern, filepath.Join(dir, "hwmon 3")) {
		t.Errorf("a glob with contents over directories replied %+v, want an error", r)
	}
	if os.Geteuid() == 0 {
		return
	}
	secret := filepath.Join(dir, "hwmon0", "name")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	pattern = filepath.Join(dir, "hwmon0", "nam?")
	if r := readReply(t, globSpec(pattern, true), 1<<20); r.Gap == nil || *r.Gap != fmt.Sprintf("the ssh user on nas1 may not read %q, which glob %s matches", secret, pattern) {
		t.Errorf("a glob with contents over a file the user may not read replied %+v, want a gap", r)
	}
}

// od is what od -An -tx1 writes of s: each byte as a space and two hex
// digits, 16 to a line.
func od(s string) string {
	var b strings.Builder
	for i := range len(s) {
		fmt.Fprintf(&b, " %02x", s[i])
		if i%16 == 15 || i == len(s)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Whatever the script wrote that is not its answer is an error, never a
// list with fewer or other matches: no glob mark, no end mark, a line
// after it, od's bytes before a path, a line that is not od's, a path the
// pattern does not match or that no reply may name, the same path twice,
// data where contents was not asked for or none where it was, a mark the
// script does not write, a notfile with no path before it, and a mark
// that ends the walk with no absolute path after it, with a path that is
// not UTF-8, or with a mark after its path. A link readlink cannot follow
// is an error naming it. Planted breaks: each case of checkMatch dropped
// in turn; the end mark not required; the duplicate check dropped; a mark
// after a halt's path taken; a halt path that is not UTF-8 taken.
func TestAGlobAnswerThatDoesNotParseIsAnError(t *testing.T) {
	pattern := "/sys/class/hwmon/hwmon*/name"
	p0, p1 := od("/sys/class/hwmon/hwmon0/name"), od("/sys/class/hwmon/hwmon1/name")
	for _, c := range []struct {
		out      string
		contents bool
		want     string
	}{
		{mark + "path\n" + p0 + mark + "end\n", false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "path\n" + p0, false, "has no end mark, so it was cut short"},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "end\n" + p1, false, "answered without the read script's mark"},
		{mark + "glob\n" + p0 + mark + "end\n", false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "path\n 2f 7\n" + mark + "end\n", false, `has the line " 2f 7", which is not od's bytes in hex`},
		{mark + "glob\n" + mark + "path\n 2f 7x\n" + mark + "end\n", false, "which is not od's bytes in hex"},
		{mark + "glob\n" + mark + "path\n\n" + mark + "end\n", false, "has an empty line where od's bytes are due"},
		{mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/name") + mark + "end\n", false, `answered with "/sys/class/hwmon/name", which the pattern does not match`},
		{mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/hwmon\x01/name") + mark + "end\n", false, "which is no path a reply may name"},
		{mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/hwmon\xff/name") + mark + "end\n", false, "which is no path a reply may name"},
		{mark + "glob\n" + mark + "path\n" + mark + "end\n", false, `matches "", which is no path a reply may name`},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "path\n" + p0 + mark + "end\n", false, "matches \"/sys/class/hwmon/hwmon0/name\" twice"},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "data\n" + od("x") + mark + "end\n", false, "with its file's bytes where the glob asks for none"},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "end\n", true, "or without them where it asks for contents"},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "data\n" + mark + "data\n" + mark + "end\n", true, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "missing\n", true, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "notfile\n", true, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "path\n" + p0 + mark + "end", false, "has no line break at its end"},
		{mark + "glob\n" + mark + "dirdenied\n", false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "dirdenied\n" + od("sys"), false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "dirdenied\n" + od("/sys") + mark + "end\n", false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "dirdenied\n" + od("/sys/\xff"), false, "answered without the read script's mark"},
		{mark + "glob\n" + mark + "noreadlink\n" + od("/sys/class/hwmon/l"), false, `"/sys/class/hwmon/l" on nas1, which glob /sys/class/hwmon/hwmon*/name reaches, leads through a link the host's readlink cannot follow`},
	} {
		fakeSSH(t, answering(c.out))
		r := readReply(t, globSpec(pattern, c.contents), 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, c.want) || r.Files != nil {
			t.Errorf("the answer %q replied %+v, want an error naming %q", c.out, r, c.want)
		}
	}
}

// A glob whose files or list, with their paths, come to more than
// max_bytes is an error that says to raise it; at exactly max_bytes the
// files are read. Planted break: within's sum leaving out the paths.
func TestAGlobPastMaxBytesIsAnError(t *testing.T) {
	pattern := "/sys/class/hwmon/hwmon*/name"
	out := mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/hwmon0/name") + mark + "data\n" + od("it8613\n") + mark + "end\n"
	fakeSSH(t, answering(out))
	size := int64(len("sys/class/hwmon/hwmon0/name") + len("it8613\n"))
	if r := readReply(t, globSpec(pattern, true), size); r.Error != nil || len(r.Files) != 1 {
		t.Errorf("a glob of %d bytes within max_bytes replied %+v, want its file", size, r)
	}
	if r := readReply(t, globSpec(pattern, true), size-1); r.Error == nil || !strings.Contains(*r.Error, "glob "+pattern+" on nas1 holds more than max_bytes, "+strconv.FormatInt(size-1, 10)) {
		t.Errorf("a glob past max_bytes replied %+v, want an error", r)
	}
	fakeSSH(t, answering(mark+"glob\n"+mark+"path\n"+od("/sys/class/hwmon/hwmon0/name")+mark+"end\n"))
	if r := readReply(t, globSpec(pattern, false), 40); r.Error == nil || !strings.Contains(*r.Error, "holds more than max_bytes, 40") {
		t.Errorf("a glob's list past max_bytes replied %+v, want an error", r)
	}
}

// A glob is an absolute pattern written clean, its first name in full,
// with a wildcard in a later name, and of names whose characters no shell
// reads as syntax: *, ? and [...] of pathName's characters, with no !, no
// ^ and no nested [. Anything else is refused before ssh starts, and so
// are contents without glob and sudo with it. Planted breaks: the first
// name not checked; path.Match's check dropped, so [a is taken; globName
// taking !.
func TestAGlobThePluginWouldNotSendIsRefused(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	for spec, want := range map[string]string{
		globSpec("sys/class/*", false):                                `glob "sys/class/*" is not an absolute pattern`,
		globSpec("/sys/../etc/*", false):                              "holds .., which the plugin does not follow",
		globSpec(`/sys/a\nb*`, false):                                 "holds a line break",
		globSpec("/sys//a*", false):                                   "is not a pattern written clean",
		globSpec("/sys/a*/", false):                                   "is not a pattern written clean",
		globSpec("/sys/class/hwmon", false):                           `glob "/sys/class/hwmon" holds no *, ? or [...]; name one path with file or stat`,
		globSpec("/*/hwmon", false):                                   `glob "/*/hwmon" has a wildcard in its first name`,
		globSpec("/s?s/hwmon", false):                                 "has a wildcard in its first name",
		globSpec("/sys/[!a]*", false):                                 "holds a character a shell reads as syntax",
		globSpec("/sys/[^a]*", false):                                 "holds a character a shell reads as syntax",
		globSpec("/sys/[[:alpha:]]*", false):                          "holds a character a shell reads as syntax",
		globSpec("/sys/a b*", false):                                  "holds a character a shell reads as syntax",
		globSpec("/sys/$(id)*", false):                                "holds a character a shell reads as syntax",
		globSpec("/sys/a;id*", false):                                 "holds a character a shell reads as syntax",
		globSpec("/sys/[a*", false):                                   "holds a character a shell reads as syntax",
		globSpec("/sys/a]*", false):                                   "holds a character a shell reads as syntax",
		globSpec("/sys/[]*", false):                                   "holds a character a shell reads as syntax",
		globSpec("/sys/[-a]*", false):                                 `glob "/sys/[-a]*" is no pattern: syntax error in pattern`,
		`{"host":"nas1","file":"/a","contents":true}`:                 "contents reads each file a glob matches, and the object names no glob",
		`{"host":"nas1","glob":"/sys/*","file":"/a"}`:                 "exactly one of file",
		`{"host":"nas1","glob":"/sys/*","contents":true,"sudo":true}`: "sudo reads a file as root through sudo -n cat, or runs the command of nftables, sshd, audit, zfs or zpool through sudo -n, so it goes with those alone",
	} {
		if r := readReply(t, spec, 1<<20); r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %q replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	for _, p := range []string{"/sys/class/hwmon/hwmon*/name", "/sys/class/net/br0/brif/*", "/etc/apt/sources.list.d/*.list", "/dev/sd[a-z]", "/a/b?/c[0-9_x]d/e*"} {
		if _, err := ParseSpec([]byte(globSpec(p, true))); err != nil {
			t.Errorf("glob %s: %v", p, err)
		}
	}
}

// A glob's list is read by json or exists, as stat's document is; a glob
// with contents by any reader but exists, which the glob without contents
// answers, as stat answers it for file. The command is sh running
// globScript, every word quoted, maxGlobMatches its last, and the script
// survives quote whole. Planted breaks: existsRefusal's contents case
// dropped; document true with contents.
func TestAGlobIsReadByJSONOrExistsAndWithContentsByAFilesReader(t *testing.T) {
	list, files := mustSpec(t, globSpec("/sys/*", false)), mustSpec(t, globSpec("/sys/*", true))
	for _, c := range []struct {
		s      Spec
		reader string
		want   string
	}{
		{list, "json", ""},
		{list, "exists", ""},
		{list, "regex", "glob /sys/* replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: 'paths[*]'}, or with exists"},
		{files, "regex", ""},
		{files, "json", ""},
		{files, "exists", "exists asks whether glob /sys/* matches anything, which the glob asks without contents; leave contents out"},
	} {
		if err := c.s.readBy(c.reader); c.want == "" && err != nil || c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)) {
			t.Errorf("glob with contents %v under %s: %v, want %q", c.s.Contents, c.reader, err, c.want)
		}
	}
	if strings.ContainsAny(globScript, `'\`) || strings.Contains(strings.ReplaceAll(globScript, "!=", ""), "!") {
		t.Fatalf("globScript holds a single quote, a backslash or a ! that csh reads as history: %s", globScript)
	}
	if got, want := files.asked(1<<20, 1<<20, "").command, fmt.Sprintf("sh -c '%s' sh 'contents' '/sys/*' '%d'", globScript, maxGlobMatches); got != want {
		t.Errorf("a glob sent %s, want %s", got, want)
	}
	if got := list.asked(1<<20, 1<<20, "").command; !strings.HasSuffix(got, " sh 'paths' '/sys/*' '256'") {
		t.Errorf("a glob without contents sent %s", got)
	}
}

// closedDirs makes each directory of modes take its mode, and gives each
// back 0755 when the test ends, so TempDir can remove what they hold.
func closedDirs(t *testing.T, modes map[string]os.FileMode) {
	t.Helper()
	for dir, mode := range modes {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
}

// A glob through a directory the ssh user may not list or search is a
// gap naming the directory, as a file the user may not read is, never a
// list without what it holds, which exists would read as false: a
// directory of mode 0300, which the user may search but not list, under a
// name with a wildcard; one of mode 0600, which he may list but not
// search, under a name with a wildcard and under a name written in full;
// a home among several under /home/*/.ssh; and a link on the way that
// leads through a directory the user may not search. root reads every
// directory, so the test skips under root. Planted breaks: the -r test
// dropped, so sh lists nothing in the 0300 directory; cd's failure passed
// over; the -x test of a name written in full dropped; the walk of a link
// that leads nowhere passed over.
func TestAGlobThroughADirectoryItMayNotReadIsAGap(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	for _, p := range []string{"wo/secret.bak", "rw/sub/x.conf", "home/a/.ssh/authorized_keys", "home/b/.ssh/authorized_keys"} {
		write(t, filepath.Join(dir, p), "x")
	}
	if err := os.MkdirAll(filepath.Join(dir, "links"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "rw", "sub"), filepath.Join(dir, "links", "l")); err != nil {
		t.Fatal(err)
	}
	closedDirs(t, map[string]os.FileMode{filepath.Join(dir, "wo"): 0o300, filepath.Join(dir, "rw"): 0o600, filepath.Join(dir, "home", "b"): 0})
	denied := func(d, pattern string) string {
		return fmt.Sprintf("the ssh user on nas1 may not list or search %q, so glob %s cannot tell what it matches there", d, pattern)
	}
	for pattern, want := range map[string]string{
		filepath.Join(dir, "wo", "*.bak"):                          denied(filepath.Join(dir, "wo"), filepath.Join(dir, "wo", "*.bak")),
		filepath.Join(dir, "rw", "*", "x.conf"):                    denied(filepath.Join(dir, "rw"), filepath.Join(dir, "rw", "*", "x.conf")),
		filepath.Join(dir, "rw", "sub", "*.conf"):                  denied(filepath.Join(dir, "rw"), filepath.Join(dir, "rw", "sub", "*.conf")),
		filepath.Join(dir, "home", "*", ".ssh", "authorized_keys"): denied(filepath.Join(dir, "home", "b"), filepath.Join(dir, "home", "*", ".ssh", "authorized_keys")),
		filepath.Join(dir, "links", "*", "x.conf"):                 fmt.Sprintf("the ssh user on nas1 may not search a directory on the way to %q, which glob %s reaches", filepath.Join(dir, "links", "l"), filepath.Join(dir, "links", "*", "x.conf")),
	} {
		for _, contents := range []bool{false, true} {
			if r := readReply(t, globSpec(pattern, contents), 1<<20); r.Gap == nil || *r.Gap != want || r.Files != nil {
				t.Errorf("a glob of %s replied %+v, want the gap %q", pattern, r, want)
			}
		}
	}
}

// A link on the glob's way that loops is an error naming it, never a
// directory passed over; one that dangles leads nowhere and is passed
// over, as a regular file is. A link the pattern's last name matches is
// a match whatever it leads to, as the directory lists it, so a glob's
// exists is true over a link that dangles, where stat, which follows it,
// finds nothing there; with contents it is no regular file, an error.
// Planted breaks: the walk's loop passed over; -L dropped from the test
// of a match, so a dangling link is no match.
func TestAGlobOverLinksThatLeadNowhere(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a", "f"), "x")
	for link, to := range map[string]string{"loop": "loop", "dangling": "/nonexistent/errata", "file": "f"} {
		if err := os.Symlink(to, filepath.Join(dir, "a", link)); err != nil {
			t.Fatal(err)
		}
	}
	loop := filepath.Join(dir, "a", "*", "name")
	if r := readReply(t, globSpec(loop, false), 1<<20); r.Error == nil || *r.Error != fmt.Sprintf("%q on nas1, which glob %s reaches, leads through more than 40 links, a loop of links", filepath.Join(dir, "a", "loop"), loop) {
		t.Errorf("a glob through a link that loops replied %+v, want an error naming it", r)
	}
	pattern := filepath.Join(dir, "a", "d*")
	r := readReply(t, globSpec(pattern, false), 1<<20)
	if doc := `{"paths":["` + filepath.Join(dir, "a", "dangling") + `"]}`; r.Error != nil || len(r.Files) != 1 || string(r.Files[0].Data) != doc {
		t.Errorf("a glob over a link that dangles replied %+v, want %s", r, doc)
	}
	if r := readReply(t, globSpec(pattern, true), 1<<20); r.Error == nil || !strings.Contains(*r.Error, "which is not a regular file") {
		t.Errorf("a glob with contents over a link that dangles replied %+v, want an error", r)
	}
	write(t, filepath.Join(dir, "b", "c", "name"), "y")
	if err := os.Symlink("/nonexistent/errata", filepath.Join(dir, "b", "dangling")); err != nil {
		t.Fatal(err)
	}
	if r := readReply(t, globSpec(filepath.Join(dir, "b", "*", "name"), true), 1<<20); r.Error != nil || len(r.Files) != 1 || string(r.Files[0].Data) != "y" {
		t.Errorf("a glob past a link that dangles replied %+v, want the one name", r)
	}
}

// fakeBin is a directory of fake programs, each a shell script of its
// name in progs that ends by running the real program, which the fake
// ssh puts first on PATH before it runs the command as this host would.
func fakeBin(t *testing.T, progs map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, body := range progs {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("this host has no %s", name)
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\nexec "+real+` "$@"`+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fakeSSH(t, "PATH="+bin+":$PATH; export PATH; "+thisHost)
}

// What changes on the host while the glob reads it is an error, never a
// shorter list: a match that sh listed and that is gone when the script
// tests it, a directory gone before the script enters it, a directory ls
// cannot list though the ssh user may read it, and a match whose bytes od
// fails to read. Run here through the host's shell with an od or an ls
// that removes a path or fails. Planted breaks: the vanished test of a
// match dropped; gone's -d test dropped, so a vanished directory is a
// gap; ls's || exit 1 dropped; the || exit 1 after od reads a match
// dropped, so the match reads as an empty file.
func TestWhatChangesWhileAGlobReadsIsAnError(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "x1"), "a")
	write(t, filepath.Join(dir, "x2"), "b")
	fakeBin(t, map[string]string{"od": "rm -f " + quote(filepath.Join(dir, "x2"))})
	pattern := filepath.Join(dir, "x*")
	if r := readReply(t, globSpec(pattern, false), 1<<20); r.Error == nil || *r.Error != fmt.Sprintf("%q on nas1 vanished while glob %s read it", filepath.Join(dir, "x2"), pattern) {
		t.Errorf("a glob whose match vanished replied %+v, want an error naming it", r)
	}
	write(t, filepath.Join(dir, "d", "a", "n1"), "a")
	write(t, filepath.Join(dir, "d", "b", "n2"), "b")
	fakeBin(t, map[string]string{"ls": `[ "$PWD" = ` + quote(filepath.Join(dir, "d", "a")) + ` ] && rm -rf ` + quote(filepath.Join(dir, "d", "b"))})
	pattern = filepath.Join(dir, "d", "*", "n*")
	if r := readReply(t, globSpec(pattern, false), 1<<20); r.Error == nil || *r.Error != fmt.Sprintf("%q on nas1 vanished while glob %s read it", filepath.Join(dir, "d", "b"), pattern) {
		t.Errorf("a glob whose directory vanished replied %+v, want an error naming it", r)
	}
	fakeBin(t, map[string]string{"ls": "echo 'ls: reading directory .: Input/output error' >&2; exit 2"})
	if r := readReply(t, globSpec(pattern, false), 1<<20); r.Error == nil || !strings.Contains(*r.Error, "failed with status 1: ls: reading directory .: Input/output error") {
		t.Errorf("a glob whose ls failed replied %+v, want an error with ls's message", r)
	}
	fakeBin(t, map[string]string{"od": "[ -p /dev/stdin ] || { echo 'od: read error: Input/output error' >&2; exit 1; }"})
	pattern = filepath.Join(dir, "d", "a", "n*")
	if r := readReply(t, globSpec(pattern, true), 1<<20); r.Error == nil || !strings.Contains(*r.Error, "failed with status 1: od: read error") {
		t.Errorf("a glob whose od failed on a match replied %+v, want an error with od's message", r)
	}
}

// A glob with contents writes four characters of od for each byte of a
// file at most, so the bound on what it may write leaves room for a
// match whose file and path come to max_bytes, read here from a file of
// 60 kB through the host's od. Planted break: globBound's factor of 4
// written as 1, so od's three characters a byte are cut off.
func TestAGlobOfAFileNearMaxBytesIsRead(t *testing.T) {
	fakeSSH(t, thisHost)
	dir := t.TempDir()
	data := strings.Repeat("0123456789abcdef", 60000/16)
	write(t, filepath.Join(dir, "big"), data)
	pattern := filepath.Join(dir, "bi?")
	if r := readReply(t, globSpec(pattern, true), int64(len(dir)+len(data)+3)); r.Error != nil || len(r.Files) != 1 || string(r.Files[0].Data) != data {
		t.Errorf("a glob of a file at max_bytes replied an error or other bytes: %v", r.Error)
	}
}

// A glob with contents of maxGlobMatches empty files under short paths
// writes two marks for each match, more than od writes for its path, so
// the bound on what it may write leaves room for the marks beside four
// characters a byte, and a max_bytes of just the paths reads them all.
// The directory is made under /tmp, as short a path as the host has, so
// the marks outweigh the paths. Planted break: globBound taking the marks
// away from four characters a byte, not adding them.
func TestAGlobOfTheMostShortMatchesIsRead(t *testing.T) {
	fakeSSH(t, thisHost)
	dir, err := os.MkdirTemp("/tmp", "g") //nolint:usetesting // t.TempDir names the test in its path, too long for the marks to outweigh the paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var total int64
	for i := range maxGlobMatches {
		p := filepath.Join(dir, fmt.Sprintf("%02x", i))
		write(t, p, "")
		total += int64(len(replyPath(p)))
	}
	r := readReply(t, globSpec(filepath.Join(dir, "??"), true), total)
	if r.Error != nil || len(r.Files) != maxGlobMatches {
		t.Errorf("a glob of %d empty files under %s replied %d files and the error %v, want every file", maxGlobMatches, dir, len(r.Files), r.Error)
	}
}
