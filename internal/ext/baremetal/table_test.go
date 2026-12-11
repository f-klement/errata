package baremetal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fixture is the text of the file name under testdata.
func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// order is the line listeningScript opens on for a little-endian host.
const order = mark + "order 4241\n"

// tables is what listeningScript writes for the fixtures under
// testdata/net on a little-endian host: the byte order, then each table
// behind its mark, in the script's order.
func tables(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(order)
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b.WriteString(mark + "table " + name + "\n" + fixture(t, "net/"+name))
	}
	return b.String()
}

// answering is a fake ssh's body that writes out as the remote command's
// stdout and exits 0.
func answering(out string) string { return "printf %s " + quote(out) }

// The mount table comes back as one JSON document of a record for each
// line of mountinfo, in the kernel's order: the mount point and the root
// with \040 and \134 read as the space and the backslash they stand for,
// the optional fields read into the propagation, whatever their number,
// up to the - that ends them, and the source of a tmpfs mounted with an
// empty name left empty. Planted breaks: the escapes left as
// written; the optional fields read up to a fixed count, so master:1
// beside shared:3 is lost; a mount with no tag read as shared.
func TestTheMountTableComesBackAsRecords(t *testing.T) {
	fakeSSH(t, answering(mark+"mounts\n"+fixture(t, "mountinfo/private-root.txt")))
	r := readReply(t, `{"host":"nas1","kernel":"mounts"}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != "kernel/mounts.json" {
		t.Fatalf("reply = %+v, want one file kernel/mounts.json", r)
	}
	want := `{"mounts":[` +
		`{"id":"61","parent":"1","root":"/","mount_point":"/","options":"rw,relatime","propagation":["private"],"peer_group":"","master":"","fs_type":"zfs","source":"boot-pool/ROOT/25.10","super_options":"rw,xattr,posixacl"},` +
		`{"id":"62","parent":"61","root":"/","mount_point":"/dev","options":"rw,nosuid","propagation":["shared"],"peer_group":"2","master":"","fs_type":"devtmpfs","source":"udev","super_options":"rw,size=1000k,mode=755"},` +
		`{"id":"63","parent":"61","root":"/data","mount_point":"/mnt/my disk","options":"rw,noatime","propagation":["shared","slave"],"peer_group":"3","master":"1","fs_type":"ext4","source":"/dev/sd\\a","super_options":"rw"},` +
		`{"id":"64","parent":"61","root":"net:[4026531840]","mount_point":"/run/netns/a","options":"rw","propagation":["slave"],"peer_group":"","master":"5","fs_type":"nsfs","source":"nsfs","super_options":"rw"},` +
		`{"id":"65","parent":"61","root":"/","mount_point":"/mnt/u","options":"rw","propagation":["unbindable"],"peer_group":"","master":"","fs_type":"tmpfs","source":"","super_options":"rw"}]}`
	if got := string(r.Files[0].Data); got != want {
		t.Errorf("the mount table replied\n%s\nwant\n%s", got, want)
	}
}

// An escape of an ASCII byte is read as that byte, # among them, which
// newer kernels write as \043; only an escape past ASCII is refused.
// Planted break: \043 refused in unescape.
func TestAnEscapedHashIsReadAsAHash(t *testing.T) {
	fakeSSH(t, answering(mark+"mounts\n"+`62 61 0:5 / /a\043b rw - zfs pool rw`+"\n"))
	r := readReply(t, `{"host":"nas1","kernel":"mounts"}`, 1<<20)
	if r.Error != nil || len(r.Files) != 1 || !strings.Contains(string(r.Files[0].Data), `"mount_point":"/a#b"`) {
		t.Errorf("reply = %+v, want the mount point /a#b", r)
	}
}

// Where the ssh user may not read init's mount table, the read is a gap
// that names /proc/1/mountinfo, so errata skips the rule and says why, as
// for a file the ssh user may not read; the session's own table is never
// replied in its place, since a rule over init's propagation could pass
// on it. Planted break: the hidden mark read as no answer of the script's.
func TestAnUnreadableInitMountTableIsAGap(t *testing.T) {
	fakeSSH(t, answering(mark+"hidden\n"))
	r := readReply(t, `{"host":"nas1","kernel":"mounts"}`, 1<<20)
	if r.Error != nil || r.Files != nil || r.Gap == nil || *r.Gap != "the ssh user on nas1 may not read /proc/1/mountinfo, the mount table of init's namespace: /proc is mounted with hidepid, or a security module refuses it; make the ssh user a member of the group hidepid's gid= names" {
		t.Errorf("reply = %+v, want the gap naming /proc/1/mountinfo", r)
	}
}

// The script reads init's mountinfo where the ssh user may read it, run
// here as a host's shell runs it; with a cat that refuses
// /proc/1/mountinfo, as one does under hidepid, the reply is a gap naming
// it and no table. Planted breaks: the script reading /proc/self/mountinfo
// alone; the script falling back to the session's table behind the mark.
func TestTheScriptGivesAGapWhereInitsMountTableIsUnreadable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("mountinfo is Linux's")
	}
	bin := t.TempDir()
	cat := "#!/bin/sh\n[ \"$1\" = /proc/1/mountinfo ] && { echo 'cat: /proc/1/mountinfo: Permission denied' >&2; exit 1; }\nexec /bin/cat \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "cat"), []byte(cat), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeSSH(t, "PATH="+bin+":$PATH; export PATH; "+thisHost)
	r := readReply(t, `{"host":"nas1","kernel":"mounts"}`, 32<<20)
	if r.Error != nil || r.Files != nil || r.Gap == nil || !strings.Contains(*r.Gap, "may not read /proc/1/mountinfo") {
		t.Errorf("with init's table unreadable the read replied %+v, want a gap naming /proc/1/mountinfo", r)
	}
	if _, err := os.ReadFile("/proc/1/mountinfo"); err != nil {
		return
	}
	fakeSSH(t, thisHost)
	r = readReply(t, `{"host":"nas1","kernel":"mounts"}`, 32<<20)
	if len(r.Files) != 1 || !strings.HasPrefix(string(r.Files[0].Data), `{"mounts":[{"id":`) || !strings.Contains(string(r.Files[0].Data), `"mount_point":"/",`) {
		t.Errorf("with init's table readable the read replied %+v, want init's table with /", r)
	}
}

// The listening sockets come back as one record each, from the four
// tables in order: a TCP socket in state 0A and a UDP socket in state 07
// with no peer, its remote address and port all zero. The address is
// written as an address, IPv4 from its one little-endian word and IPv6
// from its four, and the port in decimal from its hex. A TCP connection,
// a connected UDP socket, and one with a remote address and port 0, are
// not listening. Planted breaks: IPv6's words read as one big-endian
// number, so 2001:db8::1 reads 1::b80d:120; IPv4 read big-endian; the
// port read as decimal; UDP's remote address not looked at.
func TestTheListeningSocketsComeBackAsRecords(t *testing.T) {
	fakeSSH(t, answering(tables(t)))
	r := readReply(t, `{"host":"nas1","kernel":"listening"}`, 1<<20)
	if r.Error != nil || r.Gap != nil || len(r.Files) != 1 || r.Files[0].Path != "kernel/listening.json" {
		t.Fatalf("reply = %+v, want one file kernel/listening.json", r)
	}
	want := `{"sockets":[` +
		`{"protocol":"tcp","family":"ipv4","address":"0.0.0.0","port":"2222"},` +
		`{"protocol":"tcp","family":"ipv4","address":"198.51.100.10","port":"22"},` +
		`{"protocol":"tcp","family":"ipv6","address":"2001:db8::1","port":"2222"},` +
		`{"protocol":"tcp","family":"ipv6","address":"::1","port":"631"},` +
		`{"protocol":"tcp","family":"ipv6","address":"::ffff:198.51.100.10","port":"8080"},` +
		`{"protocol":"udp","family":"ipv4","address":"0.0.0.0","port":"53"},` +
		`{"protocol":"udp","family":"ipv6","address":"::","port":"5353"}]}`
	if got := string(r.Files[0].Data); got != want {
		t.Errorf("the sockets replied\n%s\nwant\n%s", got, want)
	}
}

// A host with IPv6 turned off has no tcp6 and no udp6, and its IPv4
// sockets are read; tcp and udp are on every Linux host, so a host
// without them is an error, as on one with no /proc. Planted break: an
// absent tcp read as an empty table.
func TestAnAbsentTableIsAnErrorForIPv4Alone(t *testing.T) {
	v4 := order + mark + "table tcp\n" + fixture(t, "net/tcp") + mark + "absent tcp6\n" + mark + "table udp\n" + fixture(t, "net/udp") + mark + "absent udp6\n"
	fakeSSH(t, answering(v4))
	r := readReply(t, `{"host":"nas1","kernel":"listening"}`, 1<<20)
	if len(r.Files) != 1 || strings.Count(string(r.Files[0].Data), `"protocol"`) != 3 {
		t.Errorf("with IPv6 off the read replied %+v, want the three IPv4 sockets", r)
	}
	fakeSSH(t, answering(order+mark+"absent tcp\n"+mark+"absent tcp6\n"+mark+"absent udp\n"+mark+"absent udp6\n"))
	r = readReply(t, `{"host":"nas1","kernel":"listening"}`, 1<<20)
	if r.Error == nil || *r.Error != "nas1 has no /proc/net/tcp, so no table of its sockets to read" {
		t.Errorf("with no tables the read replied %+v, want the error that tcp is absent", r)
	}
}

// Whatever the script wrote that does not read as the kernel writes its
// tables is an error naming what and where, never a table with fewer
// rows: an empty mount table, a line cut short or of another shape, an
// escape the kernel does not write, a tag of the optional fields it does
// not know, a line that is no UTF-8, and for the sockets a big-endian
// host, an answer with no byte order or an empty one, as from a host
// with no od, a table with no header, a field of the wrong length, odd or
// even, or not hex, the tables out of order or one twice, and no table at
// all. Planted breaks: each check of mountLine, endpoint and the order
// dropped in turn; the byte order not checked.
func TestATableThatDoesNotParseIsAnError(t *testing.T) {
	mounts := `{"host":"nas1","kernel":"mounts"}`
	listening := `{"host":"nas1","kernel":"listening"}`
	line := "61 1 0:52 / / rw - zfs pool rw\n"
	tcp := order + mark + "table tcp\n" + fixture(t, "net/tcp")
	tcpTable := mark + "table tcp\n" + fixture(t, "net/tcp")
	rest := mark + "absent tcp6\n" + mark + "table udp\n" + fixture(t, "net/udp") + mark + "absent udp6\n"
	head := strings.SplitAfter(fixture(t, "net/tcp"), "\n")[0]
	for _, c := range []struct{ spec, out, want string }{
		{mounts, mark + "mounts\n", "the mount table of init on nas1 is empty"},
		{mounts, mark + "mounts\n" + strings.TrimSuffix(line, "\n"), "line 1 of the mount table of init on nas1 has no line break at its end"},
		{mounts, mark + "mounts\n" + "61 1 0:52 / / rw zfs pool rw\n", "line 1 of the mount table of init on nas1 has no - after its optional fields"},
		{mounts, mark + "mounts\n" + "61 1 0:52 / / rw - zfs pool\n", "line 1 of the mount table of init on nas1 has 2 fields after its -, not 3"},
		{mounts, mark + "mounts\n" + "61 x 0:52 / / rw - zfs pool rw\n", `line 1 of the mount table of init on nas1 has the parent "x", no mount id`},
		{mounts, mark + "mounts\n" + "61 1 0:52 / mnt rw - zfs pool rw\n", `line 1 of the mount table of init on nas1 has the mount point "mnt", no absolute path`},
		{mounts, mark + "mounts\n" + line + `62 61 0:5 / /a\x rw - zfs pool rw` + "\n", `line 2 of the mount table of init on nas1 holds "\\x", no escape the kernel writes`},
		{mounts, mark + "mounts\n" + `62 61 0:5 / /a\04 rw - zfs pool rw` + "\n", `holds "\\04", no escape the kernel writes`},
		{mounts, mark + "mounts\n" + `62 61 0:5 / /a\377 rw - zfs pool rw` + "\n", `holds "\\377", no escape the kernel writes`},
		{mounts, mark + "mounts\n" + `62 61 0:5 / /a\200 rw - zfs pool rw` + "\n", `holds "\\200", no escape the kernel writes`},
		{mounts, mark + "mounts\n" + "62 61 0:5 / /a rw shared:1 bound:2 - zfs pool rw\n", `line 1 of the mount table of init on nas1 has the optional field "bound:2", which the plugin does not know`},
		{mounts, mark + "mounts\n" + "62 61 0:5 / /a rw shared:x - zfs pool rw\n", `has the optional field "shared:x", which the plugin does not know`},
		{mounts, mark + "mounts\n" + "62 61 0:5 / /a rw shared:1 shared:2 - zfs pool rw\n", `has the optional field "shared:2" twice`},
		{mounts, mark + "mounts\n" + "62 61 0:5 / /a\xff rw - zfs pool rw\n", "line 1 of the mount table of init on nas1 is no UTF-8"},
		{mounts, mark + "mounts\n" + "62 61 0:5 / /a rw -  pool rw\n", "line 1 of the mount table of init on nas1 names no file system type"},
		{mounts, mark + "noproc\n", "nas1 has no /proc/self/mountinfo, so no mount table to read"},
		{mounts, mark + "mounts init\n" + line, "ssh to nas1 answered without the read script's mark"},
		{listening, order + mark + "table tcp\n" + rest, "the table tcp on nas1 has no header line"},
		{listening, order + mark + "table tcp\n" + "   0: 00000000:08AE 00000000:0000 0A\n" + rest, "the table tcp on nas1 has no header line"},
		{listening, order + mark + "table tcp\n" + head + "   0: 00000000:08AE 00000000:0000\n" + rest, `line 2 of the table tcp on nas1 is no socket: "   0: 00000000:08AE 00000000:0000"`},
		{listening, order + mark + "table tcp\n" + head + "   x 00000000:08AE 00000000:0000 0A\n" + rest, `line 2 of the table tcp on nas1 is no socket`},
		{listening, order + mark + "table tcp\n" + head + "   0: 0000000:08AE 00000000:0000 0A\n" + rest, `line 2 of the table tcp on nas1 has the address "0000000:08AE", not 8 hex digits, a colon and 4`},
		{listening, order + mark + "table tcp\n" + head + "   0: 0000000000:08AE 00000000:0000 0A\n" + rest, `has the address "0000000000:08AE", not 8 hex digits, a colon and 4`},
		{listening, order + mark + "table tcp\n" + head + "   0: 00000000:8AE 00000000:0000 0A\n" + rest, `has the address "00000000:8AE", not 8 hex digits, a colon and 4`},
		{listening, order + mark + "table tcp\n" + head + "   0: 0000000G:08AE 00000000:0000 0A\n" + rest, `has the address "0000000G:08AE", not 8 hex digits, a colon and 4`},
		{listening, order + mark + "table tcp\n" + head + "   0: 00000000:08AE 00000000:0000 A\n" + rest, `line 2 of the table tcp on nas1 has the state "A", not 2 hex digits`},
		{listening, order + mark + "table tcp\n" + head + "   0: 00000000:08AE 00000000:0000 0A" + "\n" + strings.TrimSuffix(rest, "\n"), "has no line break at its end"},
		{listening, mark + "order 4142\n" + tcpTable + rest, "nas1 is big-endian, whose /proc/net addresses the plugin does not read"},
		{listening, mark + "order\n" + tcpTable + rest, "ssh to nas1 answered without the read script's mark"},
		{listening, tcpTable + rest, "ssh to nas1 answered without the read script's mark"},
		{listening, tcp + tcpTable + rest, "the tables came as tcp, tcp, tcp6, udp, udp6, not tcp, tcp6, udp and udp6 once each"},
		{listening, order + rest, "the tables came as tcp6, udp, udp6, not tcp, tcp6, udp and udp6 once each"},
		{listening, tcp + mark + "absent tcp6\n" + mark + "absent udp\n" + mark + "absent udp6\n", "nas1 has no /proc/net/udp, so no table of its sockets to read"},
		{listening, tcp + mark + "missing tcp6\n" + rest, "ssh to nas1 answered without the read script's mark"},
		{listening, order, "ssh to nas1 answered without the read script's mark"},
		{listening, "", "ssh to nas1 answered without the read script's mark"},
	} {
		fakeSSH(t, answering(c.out))
		r := readReply(t, c.spec, 1<<20)
		if r.Error == nil || !strings.Contains(*r.Error, c.want) {
			t.Errorf("%s answered %q: replied %+v, want the error %q", c.spec, c.out, r, c.want)
		}
	}
}

// The listening sockets of this host, read through its shell as a host's
// would be, come back as records the json reader reads: the script finds
// the four tables under /proc/net and the reply parses. Planted break: the
// script reading /proc/net/tcp6 for tcp.
func TestTheScriptReadsThisHostsSockets(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc/net is Linux's")
	}
	fakeSSH(t, thisHost)
	r := readReply(t, `{"host":"nas1","kernel":"listening"}`, 32<<20)
	var doc struct {
		Sockets []map[string]any `json:"sockets"`
	}
	if len(r.Files) != 1 || json.Unmarshal(r.Files[0].Data, &doc) != nil || doc.Sockets == nil {
		t.Errorf("reply = %+v, want this host's sockets", r)
	}
}

// A table whose JSON with its path is more than max_bytes is an error that
// says to raise it, as a file's is, whether the kernel's table already
// passes the bound or only the document does. Planted break: the
// document's length not held to the limit.
func TestATablePastMaxBytesIsAnError(t *testing.T) {
	fakeSSH(t, answering(mark+"mounts\n"+fixture(t, "mountinfo/private-root.txt")))
	for _, maxBytes := range []int64{64, 600} {
		r := readReply(t, `{"host":"nas1","kernel":"mounts"}`, maxBytes)
		if r.Error == nil || !strings.Contains(*r.Error, "kernel mounts on nas1 holds more than max_bytes, ") {
			t.Errorf("max_bytes %d: reply = %+v, want the error past max_bytes", maxBytes, r)
		}
	}
	fakeSSH(t, answering(tables(t)))
	if r := readReply(t, `{"host":"nas1","kernel":"listening"}`, 700); r.Error == nil || !strings.Contains(*r.Error, "kernel listening on nas1 holds more than max_bytes, 700") {
		t.Errorf("reply = %+v, want the error past max_bytes", r)
	}
}

// A kernel table is read by a reader of its JSON, and exists over one is
// refused at load, since a table is always there: the refusal names the
// reader to write rather than a stat of a path no host has. Any other
// kernel value is refused before ssh starts. Planted breaks: readBy's case
// for a table dropped; kernelTables taking any value.
func TestAKernelTableIsReadAsJSONAndOtherValuesAreRefused(t *testing.T) {
	if err := mustSpec(t, `{"host":"nas1","kernel":"mounts"}`).readBy(existsReader); err == nil || err.Error() != "kernel mounts always replies its table, which exists would read as true whatever it holds; read it with json, such as json: {path: 'mounts[*]', as: record, fields: {...}}" {
		t.Errorf("exists over kernel mounts = %v", err)
	}
	if err := mustSpec(t, `{"host":"nas1","kernel":"listening"}`).readBy("json"); err != nil {
		t.Errorf("json over kernel listening = %v, want it taken", err)
	}
	f := fakeSSH(t, "exit 0")
	for _, k := range []string{"sockets", "mountinfo", "Mounts"} {
		r := readReply(t, `{"host":"nas1","kernel":"`+k+`"}`, 1<<20)
		if r.Error == nil || *r.Error != `kernel "`+k+`" is none of cmdline, modules, mounts and listening` {
			t.Errorf("kernel %s: reply = %+v, want the refusal", k, r)
		}
	}
	if f.ran() {
		t.Error("ssh ran for a kernel value the plugin refuses")
	}
}

// mustSpec is the spec raw parses to, failing the test when it does not.
func mustSpec(t *testing.T, raw string) Spec {
	t.Helper()
	s, err := ParseSpec(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A table cat cannot read to its end is an error, never a table of the
// lines cat wrote before it failed: run here as a host's shell runs the
// scripts, with a cat that writes the first line of init's mountinfo or of
// /proc/net/udp and fails, and reads in full where its output goes to
// /dev/null, as the mount script's probe sends it. Planted breaks:
// listeningScript's || exit 1 dropped; mountsScript's exec cat run as cat
// and exit 0.
func TestACatThatFailsMidTableIsAnError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scripts read /proc, which is Linux's")
	}
	if _, err := os.ReadFile("/proc/1/mountinfo"); err != nil {
		t.Skip("this host's /proc/1/mountinfo is not readable")
	}
	bin := t.TempDir()
	cat := "#!/bin/sh\n" +
		"[ \"$(readlink /proc/$$/fd/1)\" = /dev/null ] && exec /bin/cat \"$@\"\n" +
		"case \"$1\" in /proc/1/mountinfo|/proc/net/udp) /bin/cat \"$1\" | head -n 1; exit 1;; esac\n" +
		"exec /bin/cat \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "cat"), []byte(cat), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kernel := range []string{"mounts", "listening"} {
		fakeSSH(t, "PATH="+bin+":$PATH; export PATH; "+thisHost)
		if r := readReply(t, `{"host":"nas1","kernel":"`+kernel+`"}`, 32<<20); r.Error == nil {
			t.Errorf("kernel %s with cat failing after its first line replied %+v, want an error", kernel, r)
		}
	}
}
