package baremetal

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The two OpenZFS reads of #374, as toolCases holds the reads of #352:
// each as a spec on admin@nas1, the program it runs, its arguments, the
// reply's path and the fixture under testdata/tool its fake program
// writes.
var zfsCases = []toolCase{
	{"zfs", `{"host":"admin@nas1","zfs":{"dataset":"rpool/ROOT/debian","property":"readonly"}`, "zfs", []string{"get", "-H", "-p", "readonly", "rpool/ROOT/debian"}, "zfs/rpool/ROOT/debian/readonly.json", "zfs-get-readonly.txt", "", nil},
	{"zpool", `{"host":"admin@nas1","zpool":"status"`, "zpool", []string{"status", "-x"}, "zpool/status.json", "zpool-status-x-healthy.txt", "", nil},
}

// zfsReplies are the documents the plugin makes of zfsCases' fixtures.
var zfsReplies = map[string]string{
	"zfs":   `{"name":"rpool/ROOT/debian","property":"readonly","value":"on","source":"local","inherited_from":""}`,
	"zpool": `{"imported":true,"unhealthy":[]}`,
}

// zpool and zfs need no root, so without sudo each runs its program as
// the ssh user, who is not root, with its fixed arguments, and sudo never
// runs; with sudo: true each runs exactly sudo -n -u root, the program by
// the path the system's directories hold it at, and its arguments, once
// sudo -n -l -u root said yes. Planted breaks: the script's mode self dropped, so the user
// who is not root skips; toolMode not giving self for zfs; an argument
// dropped from zfs's argv.
func TestZfsReadsRunAsTheUserAndThroughSudo(t *testing.T) {
	for _, c := range zfsCases {
		h := newToolHost(t, "1000")
		sudo := h.tool(h.sys, "sudo", "", "", 0)
		tool := h.tool(h.sys, c.program, c.fixture, "", 0)
		r := readReply(t, c.spec+`}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != c.reply || string(r.Files[0].Data) != zfsReplies[c.key] {
			t.Errorf("%s as the ssh user: replied %+v", c.key, r)
		}
		if got := logged(t, tool); !slices.Equal(got, c.args) {
			t.Errorf("%s: %s ran with %q, want %q", c.key, c.program, got, c.args)
		}
		if logged(t, sudo) != nil {
			t.Errorf("%s: sudo ran without sudo: true", c.key)
		}
		h = newToolHost(t, "1000")
		calls := filepath.Join(t.TempDir(), "sudo-calls")
		h.program(h.sys, "sudo", "printf '%s\\0' \"$@\" >> "+quote(calls)+"\n"+grants)
		h.tool(h.sys, c.program, c.fixture, "", 0)
		r = readReply(t, c.spec+`,"sudo":true}`, 1<<20)
		if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != zfsReplies[c.key] {
			t.Errorf("%s through sudo: replied %+v", c.key, r)
		}
		line := append([]string{filepath.Join(h.sys, c.program)}, c.args...)
		if got, want := logged(t, calls), slices.Concat([]string{"-n", "-l", "-u", "root"}, line, []string{"-n", "-u", "root"}, line); !slices.Equal(got, want) {
			t.Errorf("%s: sudo ran with %q, want %q", c.key, got, want)
		}
	}
}

// Through sudo, where sudo -n -l -u root says it would not run the command
// without a password, the rule is skipped with the sudoers line that
// grants it, the program by its path; a host without the program is
// unknown. Planted breaks: zfs's argv out of its sudoers line; zfs left
// out of isTool, so sudo: true is refused.
func TestAZfsReadSudoRefusesIsAGapNamingTheGrant(t *testing.T) {
	for _, c := range zfsCases {
		h := newToolHost(t, "1000")
		h.program(h.sys, "sudo", `echo 'sudo: a password is required' >&2; exit 1`)
		tool := h.tool(h.sys, c.program, c.fixture, "", 0)
		r := readReply(t, c.spec+`,"sudo":true}`, 1<<20)
		want := "the sudoers line that grants it is admin ALL=(root) NOPASSWD: " + filepath.Join(h.sys, c.program) + " " + strings.Join(c.args, " ")
		if r.Gap == nil || r.Error != nil || !strings.HasSuffix(*r.Gap, want) {
			t.Errorf("%s: replied %+v, want a gap ending %q", c.key, r, want)
		}
		if logged(t, tool) != nil {
			t.Errorf("%s: %s ran though sudo refused", c.key, c.program)
		}
		newToolHost(t, "1000")
		r = readReply(t, c.spec+`}`, 1<<20)
		if want := "admin@nas1 has no " + c.program + ", in the system's directories"; r.Error == nil || !strings.HasPrefix(*r.Error, want) {
			t.Errorf("%s without %s: replied %+v, want an error naming %q", c.key, c.program, r, want)
		}
	}
}

// Each read sends the fixed script with the mode, self without sudo, and
// the program and each argument as a word of its own, quoted. Planted
// break: zpool's mode left user.
func TestTheZfsCommandQuotesEveryWord(t *testing.T) {
	for _, c := range zfsCases {
		for mode, sudo := range map[string]string{modeSelf: "}", modeSudo: `,"sudo":true}`} {
			f := fakeSSH(t, "exit 0")
			readReply(t, c.spec+sudo, 1<<20)
			args := f.args()
			if want := "sh -c '" + toolScript + "' sh '" + mode + "' '" + c.program + "' '" + strings.Join(c.args, "' '") + "'"; args[len(args)-1] != want {
				t.Errorf("%s in mode %s sent\n%s\nwant\n%s", c.key, mode, args[len(args)-1], want)
			}
		}
	}
}

// An object the plugin would not hand to zfs or zpool is refused with its
// reason before ssh starts: a dataset outside ZFS's grammar (no pool, a
// pool that starts with no letter or is a reserved word, an empty
// component, . or .., a snapshot, a character ZFS does not take), a
// dataset ZFS takes that sudoers reads as syntax (a colon, a space, a
// %), a name past ZFS's bounds, a property that is no native property's
// name or is all, a zfs object that is not exactly dataset and property,
// and a zpool value other than status. Planted breaks: checkDataset not
// called; the reserved words dropped; the . and .. check dropped; the
// colon taken; all taken as a property; the pool's bound dropped; the
// zpool value not checked.
func TestAZfsObjectThePluginWouldNotSendIsRefused(t *testing.T) {
	f := fakeSSH(t, "exit 0")
	zfs := func(dataset, property string) string {
		return `{"host":"nas1","zfs":{"dataset":"` + dataset + `","property":"` + property + `"}}`
	}
	long := strings.Repeat("a", 240)
	for spec, want := range map[string]string{
		zfs("", "readonly"):                             `zfs dataset "" names no pool`,
		zfs("/rpool", "readonly"):                       `zfs dataset "/rpool" names no pool`,
		zfs("1pool/x", "readonly"):                      `zfs dataset "1pool/x" names no pool`,
		zfs("-o/x", "readonly"):                         "names no pool",
		zfs("mirror/x", "readonly"):                     "is none of mirror, raidz, draid",
		zfs("raidz", "readonly"):                        "is none of mirror",
		zfs("rpool//x", "readonly"):                     `zfs dataset "rpool//x" is no file system or volume`,
		zfs("rpool/x/", "readonly"):                     "is no file system or volume",
		zfs("rpool/./x", "readonly"):                    "is no file system or volume",
		zfs("rpool/..", "readonly"):                     "is no file system or volume",
		zfs("rpool/x@snap", "readonly"):                 "is no file system or volume",
		zfs("rpool/x#mark", "readonly"):                 "is no file system or volume",
		zfs("rpool/$(id)", "readonly"):                  "is no file system or volume",
		zfs("rpool/x;y", "readonly"):                    "is no file system or volume",
		zfs("rpool/a:b", "readonly"):                    `zfs dataset "rpool/a:b" holds a colon, a space or %`,
		zfs("rpool/a b", "readonly"):                    "holds a colon, a space or %",
		zfs("rpool/a%b", "readonly"):                    "holds a colon, a space or %",
		zfs(long, "readonly"):                           "is longer than ZFS takes: 255 bytes, and 239 for the pool",
		zfs("p/"+long+long[:14], "readonly"):            "is longer than ZFS takes",
		zfs("rpool", ""):                                `zfs property "" is no native property's name`,
		zfs("rpool", "all"):                             "and one property, not all",
		zfs("rpool", "com.sun:auto-snapshot"):           "a user property, which holds a colon, is not read",
		zfs("rpool", "readonly,mountpoint"):             "is no native property's name",
		zfs("rpool", "Readonly"):                        "is no native property's name",
		zfs("rpool", "userquota@admin"):                 "is no native property's name",
		zfs("rpool", "-o"):                              "is no native property's name",
		zfs("rpool", strings.Repeat("a", 256)):          "is no native property's name",
		`{"host":"nas1","zfs":{"dataset":"rpool"}}`:     "is no native property's name",
		`{"host":"nas1","zfs":{"property":"readonly"}}`: "names no pool",
		`{"host":"nas1","zfs":{"dataset":"rpool","property":"readonly","x":1}}`:            `unknown field "x"`,
		`{"host":"nas1","zfs":{"Dataset":"rpool","property":"readonly"}}`:                  `the member "Dataset" must be written "dataset"`,
		`{"host":"nas1","zfs":"rpool readonly"}`:                                           "zfs names a property as {dataset: rpool/ROOT/debian, property: readonly}",
		`{"host":"nas1","zfs":{"dataset":"rpool","property":"readonly"},"zpool":"status"}`: "exactly one of file",
		`{"host":"nas1","zpool":"list"}`:                                                   `zpool "list" is not status, the one value zpool takes`,
		`{"host":"nas1","zpool":"status","audit":"rules"}`:                                 "exactly one of file",
		`{"host":"ALL@nas1","zpool":"status","sudo":true}`:                                 "the sudoers line for the user ALL grants every user of the host",
	} {
		r := readReply(t, spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, want) {
			t.Errorf("a read of %s replied %+v, want an error naming %q", spec, r, want)
		}
	}
	if f.ran() {
		t.Errorf("ssh ran for a refused spec, with %q", f.args())
	}
	for _, ok := range []string{"rpool", "rpool/ROOT/debian", "Tank_1/a.b-c/x", "p/" + strings.Repeat("a", 253), strings.Repeat("a", 239) + "/x"} {
		if err := checkDataset(ok); err != nil {
			t.Errorf("the dataset %q: %v, want it taken", ok, err)
		}
	}
}

// zfs get writes one line of four fields, and the plugin replies it as a
// document only once the line is the dataset and property asked for and
// its source one zfs writes: - in both value and source, as zfs writes
// for a property with no value, is an empty value of source none, never
// the value -; inherited from names the dataset above. No line, as where
// zfs writes No such property on stderr and exits 0, two lines, another
// field count, an alias zfs writes by the property's full name, a source
// it does not write, an inherited from that names no dataset above, and
// one at the 127 bytes zfs cuts it at, are errors, and so is an empty
// value, which the reply's empty value for none would hide. The answers
// are written as zprop_print_one_property prints them in OpenZFS 2.2.7
// and 2.3.4. Planted breaks: - - replied as the value -; - read as no
// value beside a source of local; the line count unchecked; the dataset
// not compared; the ancestor check dropped; the cut-at bound dropped; an
// empty value taken.
func TestAZfsAnswerIsReadByItsSourceColumn(t *testing.T) {
	spec := `{"host":"nas1","zfs":{"dataset":"rpool/ROOT/debian","property":"readonly"}}`
	run := mark + "run /usr/sbin/zfs\n"
	doc := func(value, source, from string) string {
		return `{"name":"rpool/ROOT/debian","property":"readonly","value":"` + value + `","source":"` + source + `","inherited_from":"` + from + `"}`
	}
	deep := "rpool/" + strings.Repeat("d", 105)
	for _, c := range []struct{ spec, out, want, err string }{
		{spec, "rpool/ROOT/debian\treadonly\ton\tlocal\n", doc("on", "local", ""), ""},
		{spec, "rpool/ROOT/debian\treadonly\toff\tdefault\n", doc("off", "default", ""), ""},
		{spec, "rpool/ROOT/debian\treadonly\ton\ttemporary\n", doc("on", "temporary", ""), ""},
		{spec, "rpool/ROOT/debian\treadonly\ton\treceived\n", doc("on", "received", ""), ""},
		{spec, "rpool/ROOT/debian\treadonly\ton\tinherited from rpool/ROOT\n", doc("on", "inherited", "rpool/ROOT"), ""},
		{spec, "rpool/ROOT/debian\treadonly\ton\tinherited from rpool\n", doc("on", "inherited", "rpool"), ""},
		{spec, "rpool/ROOT/debian\treadonly\t-\t-\n", doc("", "none", ""), ""},
		{spec, "rpool/ROOT/debian\treadonly\t-\tlocal\n", doc("-", "local", ""), ""},
		{`{"host":"nas1","zfs":{"dataset":"` + deep + `/x","property":"readonly"}}`, deep + "/x\treadonly\ton\tinherited from " + deep + "\n",
			`{"name":"` + deep + `/x","property":"readonly","value":"on","source":"inherited","inherited_from":"` + deep + `"}`, ""},
		{spec, "", "", "wrote nothing, where it writes one line for the property"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tlocal", "", "which is not one line of the property"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tlocal\nrpool/ROOT/debian\treadonly\toff\tlocal\n", "", "which is not one line of the property"},
		{spec, "rpool/ROOT/debian\treadonly\ton\n", "", "which is not 4 fields joined by tabs"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tlocal\tx\n", "", "which is not 4 fields joined by tabs"},
		{spec, "rpool/ROOT/debian  readonly  on  local\n", "", "which is not 4 fields joined by tabs"},
		{spec, "rpool/ROOT\treadonly\ton\tlocal\n", "", "the property readonly of rpool/ROOT, where the one asked for is readonly of rpool/ROOT/debian"},
		{`{"host":"nas1","zfs":{"dataset":"rpool","property":"compress"}}`, "rpool\tcompression\tlz4\tlocal\n", "", "the property compression of rpool, where the one asked for is compress of rpool; name the property as zfs writes it"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tLOCAL\n", "", `the source "LOCAL", which zfs get does not write`},
		{spec, "rpool/ROOT/debian\treadonly\ton\t\n", "", `the source "", which zfs get does not write`},
		{spec, "rpool/ROOT/debian\treadonly\t\tlocal\n", "", "an empty value, where zfs get writes - for none"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tinherited from rpool/ROOT/debian\n", "", "which names no dataset above rpool/ROOT/debian"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tinherited from rpool/RO\n", "", "which names no dataset above"},
		{spec, "rpool/ROOT/debian\treadonly\ton\tinherited from \n", "", "which names no dataset above"},
		{`{"host":"nas1","zfs":{"dataset":"` + deep + `d/x","property":"readonly"}}`, deep + "d/x\treadonly\ton\tinherited from " + deep + "d\n", "", "which zfs get cuts at 127 bytes"},
	} {
		fakeSSH(t, "printf %s "+quote(run+c.out))
		r := readReply(t, c.spec, 1<<20)
		switch {
		case c.err == "" && (r.Error != nil || r.Gap != nil || len(r.Files) != 1 || string(r.Files[0].Data) != c.want):
			t.Errorf("zfs wrote %q: replied %+v, want %s", c.out, r, c.want)
		case c.err != "" && (r.Error == nil || !strings.Contains(*r.Error, c.err)):
			t.Errorf("zfs wrote %q: replied %+v, want an error naming %q", c.out, r, c.err)
		}
	}
}

// A dataset zfs says is not there, in libzfs's words for that dataset, is
// no file, which exists reads as false; any other failure of zfs is
// unknown with its message, another dataset's absence among them. zpool
// status -x that fails is unknown too. Planted breaks: zfsMissing taking
// any dataset; missing not set for zfs.
func TestADatasetZfsDoesNotHaveIsNoFile(t *testing.T) {
	for _, c := range []struct{ program, spec, stderr, want string }{
		{"zfs", zfsCases[0].spec + `}`, "cannot open 'rpool/ROOT/debian': dataset does not exist\n", ""},
		{"zfs", zfsCases[0].spec + `}`, "cannot open 'rpool/ROOT': dataset does not exist\n", "zfs get -H -p readonly rpool/ROOT/debian on admin@nas1 failed with status 1: cannot open 'rpool/ROOT': dataset does not exist"},
		{"zfs", zfsCases[0].spec + `}`, "The ZFS modules cannot be auto-loaded.\n", "zfs get -H -p readonly rpool/ROOT/debian on admin@nas1 failed with status 1: The ZFS modules cannot be auto-loaded."},
		{"zpool", zfsCases[1].spec + `}`, "Failed to initialize the libzfs library.\n", "zpool status -x on admin@nas1 failed with status 1: Failed to initialize the libzfs library."},
	} {
		h := newToolHost(t, "1000")
		h.tool(h.sys, c.program, "", c.stderr, 1)
		r := readReply(t, c.spec, 1<<20)
		switch {
		case c.want == "" && (r.Error != nil || r.Gap != nil || r.Files == nil || len(r.Files) != 0):
			t.Errorf("%s writing %q: replied %+v, want no file", c.program, c.stderr, r)
		case c.want != "" && (r.Error == nil || *r.Error != c.want):
			t.Errorf("%s writing %q: replied %+v, want the error %q", c.program, c.stderr, r, c.want)
		}
	}
}

// zpool status -x is replied as a document of whether any pool is
// imported and of each pool it reports, every one of which is not
// healthy, by its name and state, ONLINE among them for a pool with data
// errors. No pools available, which zpool writes on stderr alone, is no
// pool imported, never all pools healthy, behind a Banner sshd sends too;
// an empty answer without that line on stderr is an error, and so is a report that does not open on a
// pool's name, a pool with no state or one zpool does not write, a pool
// with no blank line before it, and a last line cut short. The unhealthy
// answer is the fixture recorded in OpenZFS's documentation; the rest are
// written as zpool_do_status and status_callback print them in 2.2.7 and
// 2.3.4. Planted breaks: no pools read as imported; the stderr of no
// pools left unread; stderr compared whole, so a Banner hides the line; a state zpool does not write taken; the first line
// not required to open a pool; the blank line check dropped.
func TestAZpoolAnswerTellsNoPoolsFromHealthy(t *testing.T) {
	run := mark + "run /usr/sbin/zpool\n"
	unhealthy := toolFixture(t, "zpool-status-x-unhealthy.txt")
	for _, c := range []struct{ out, stderr, want, err string }{
		{"all pools are healthy\n", "", `{"imported":true,"unhealthy":[]}`, ""},
		{"", "no pools available\n", `{"imported":false,"unhealthy":[]}`, ""},
		{"", "Authorized use only.\nno pools available\n", `{"imported":false,"unhealthy":[]}`, ""},
		{unhealthy, "", `{"imported":true,"unhealthy":[{"name":"tank","state":"DEGRADED"},{"name":"test","state":"ONLINE"}]}`, ""},
		{"  pool: tank\n state: SUSPENDED\nstatus: One or more devices are faulted in response to IO failures.\n", "", `{"imported":true,"unhealthy":[{"name":"tank","state":"SUSPENDED"}]}`, ""},
		{"", "", "", "wrote nothing, where it writes all pools are healthy, or no pools available on stderr"},
		{"", "no pools available", "", "wrote nothing"},
		{"", "Permission denied\n", "", "wrote nothing"},
		{"all pools are healthy", "", "", "a last line with no line break"},
		{"All pools are healthy\n", "", "", `"All pools are healthy", where a pool's report opens with pool: and its name`},
		{"pool 'tank' is healthy\n", "", "", "where a pool's report opens with pool:"},
		{"\n  pool: tank\n state: ONLINE\n", "", "", `"", where a pool's report opens`},
		{"  \x1b[1mpool:\x1b[0m tank\n state: DEGRADED\n", "", "", "where a pool's report opens with pool:"},
		{"  pool: tank\n", "", "", "the pool tank with no state"},
		{"  pool: \n state: ONLINE\n", "", "", "a pool's report with no name"},
		{"  pool: tank\nstatus: x\n", "", "", `the pool tank with "status: x", where its state follows`},
		{"  pool: tank\n state: HEALTHY\n", "", "", "where its state follows, one of ONLINE"},
		{"  pool: tank\n state: degraded\n", "", "", "where its state follows"},
		{"  pool: tank\n state: \x1b[0;33mDEGRADED\x1b[0m\n", "", "", "where its state follows"},
		{"  pool: tank\n state: DEGRADED\n  pool: test\n state: ONLINE\n", "", "", "the pool test with no blank line before it"},
		{"  pool: tank\n state: DEGRADED\n\n  pool: test\n state: OK\n", "", "", "the pool test with"},
	} {
		fakeSSH(t, "printf %s "+quote(run+c.out)+"; printf %s "+quote(c.stderr)+" >&2")
		r := readReply(t, `{"host":"nas1","zpool":"status"}`, 1<<20)
		switch {
		case c.err == "" && (r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != "zpool/status.json" || string(r.Files[0].Data) != c.want):
			t.Errorf("zpool wrote %q, %q: replied %+v, want %s", c.out, c.stderr, r, c.want)
		case c.err != "" && (r.Error == nil || !strings.Contains(*r.Error, c.err)):
			t.Errorf("zpool wrote %q, %q: replied %+v, want an error naming %q", c.out, c.stderr, r, c.err)
		}
	}
}

// A spec request takes each read with sudo and declares its command as
// the root read errata.lock records, and none without. Both reply JSON,
// so they go with json and exists alone; exists asks whether the dataset
// is there, and is refused for zpool, which always replies, and never
// offered in a refusal of another reader there. Planted breaks: zfsModule's
// document noDocument; zfsModule's exists asksStat; the zpool refusal dropped,
// so exists reads it as true; exists offered beside zpool's document.
func TestASpecRequestDeclaresAZfsCommandAsItsRootRead(t *testing.T) {
	var reply wire.SpecReply
	req := `{"protocol":4,"op":"spec","entries":[` +
		`{"reader":"json","object":{"host":"admin@nas1","zfs":{"dataset":"rpool/ROOT/debian","property":"readonly"},"sudo":true}},` +
		`{"reader":"json","object":{"host":"admin@nas1","zpool":"status","sudo":true}},` +
		`{"reader":"exists","object":{"host":"admin@nas1","zfs":{"dataset":"rpool/data","property":"mountpoint"}}},` +
		`{"reader":"regex","object":{"host":"nas1","zfs":{"dataset":"rpool","property":"readonly"}}},` +
		`{"reader":"regex","object":{"host":"nas1","zpool":"status"}},` +
		`{"reader":"exists","object":{"host":"nas1","zpool":"status"}}]}`
	if err := wire.Decode([]byte(respond(t, req)), &reply); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"=zfs get -H -p readonly rpool/ROOT/debian",
		"=zpool status -x",
		"=",
		"zfs rpool readonly replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: value}, or with exists",
		"zpool status replies a JSON document, which regex would not read as its fields; read it with json, such as json: {path: 'unhealthy[*].name'}",
		"zpool always replies a document of what zpool status -x writes while it runs, which exists would read as true whatever it holds; read it with json, such as json: {path: 'unhealthy[*].name'}",
	}
	if len(reply.Specs) != len(want) {
		t.Fatalf("%d results for %d entries", len(reply.Specs), len(want))
	}
	for i, w := range want {
		r := reply.Specs[i]
		root, isRoot := strings.CutPrefix(w, "=")
		switch {
		case isRoot && root == "" && (r.Error != nil || r.Root == nil || len(r.Root) != 0):
			t.Errorf("entry %d: %+v, want root []", i, r)
		case isRoot && root != "" && (r.Error != nil || !slices.Equal(r.Root, []string{root})):
			t.Errorf("entry %d: %+v, want root [%s]", i, r, root)
		case !isRoot && (r.Error == nil || *r.Error != w):
			t.Errorf("entry %d: %+v, want the error %q", i, r, w)
		}
	}
}

// Whatever zfs get or zpool status -x write after the script's mark, a
// reply the plugin makes of it is one document: for zfs the dataset and
// property asked for, a source zfs writes, and an empty value only of
// source none; for zpool no pool unhealthy where none is imported, and
// each pool with a state zpool writes. Planted break: zfsReply taking
// another dataset.
func FuzzZfsAnswer(f *testing.F) {
	for _, s := range []struct {
		zpool bool
		out   string
	}{
		{false, mark + "run /usr/sbin/zfs\nrpool/ROOT/debian\treadonly\ton\tlocal\n"},
		{false, mark + "sudo /usr/sbin/zfs\nrpool/ROOT/debian\treadonly\t-\t-\n"},
		{false, mark + "run /usr/sbin/zfs\nrpool/ROOT/debian\treadonly\ton\tinherited from rpool/ROOT\n"},
		{false, mark + "run /usr/sbin/zfs\nrpool/ROOT\treadonly\ton\tlocal\n"},
		{true, mark + "run /usr/sbin/zpool\nall pools are healthy\n"},
		{true, mark + "run /usr/sbin/zpool\n  pool: tank\n state: DEGRADED\n\n  pool: b\n state: ONLINE\nerrors: x\n"},
	} {
		f.Add(s.zpool, s.out)
	}
	f.Fuzz(func(t *testing.T, zpool bool, out string) {
		raw := `{"host":"nas1","zfs":{"dataset":"rpool/ROOT/debian","property":"readonly"}}`
		if zpool {
			raw = `{"host":"nas1","zpool":"status"}`
		}
		s, err := ParseSpec(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		files, gap, err := run{spec: s, limit: 1 << 16, out: []byte(out)}.toolAnswer(0, "x", 1<<16)
		if err != nil || gap != "" || len(files) == 0 {
			return
		}
		if len(files) != 1 {
			t.Fatalf("answered %q with %+v", out, files)
		}
		if zpool {
			checkZpoolReply(t, out, files[0].Data)
			return
		}
		var v zfsValue
		if err := json.Unmarshal(files[0].Data, &v); err != nil || v.Name != "rpool/ROOT/debian" || v.Property != "readonly" || v.Value == "" && v.Source != "none" ||
			v.Source == "" || (v.InheritedFrom != "") != (v.Source == "inherited") {
			t.Errorf("answered %q with %s", out, files[0].Data)
		}
	})
}

// checkZpoolReply fails t unless data, the reply of zpool status -x to
// out, says no pool is unhealthy where none is imported and names each
// pool with a state zpool writes.
func checkZpoolReply(t *testing.T, out string, data []byte) {
	t.Helper()
	var doc struct {
		Imported  bool
		Unhealthy []pool
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Unhealthy == nil || !doc.Imported && len(doc.Unhealthy) != 0 {
		t.Fatalf("answered %q with %s", out, data)
	}
	for _, p := range doc.Unhealthy {
		if p.Name == "" || !slices.Contains(poolStates, p.State) {
			t.Errorf("answered %q with the pool %+v", out, p)
		}
	}
}
