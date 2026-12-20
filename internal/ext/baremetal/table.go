package baremetal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The kernel values whose read replies a table the plugin parses, rather
// than a file's bytes: a regex over mountinfo or /proc/net/tcp cannot be
// reviewed, since the kernel writes a path's space as \040 and a port in
// hex, so the plugin replies them as JSON that the core json reader reads
// with as: record.
const (
	kernelMounts    = "mounts"
	kernelListening = "listening"
)

// kernelTables are the reply paths of the tables, with a / before them as
// Spec's path keeps it: no file on the host holds the JSON.
var kernelTables = map[string]string{kernelMounts: "/kernel/mounts.json", kernelListening: "/kernel/listening.json"}

// kernelFiles are the files kernel names, by its value.
var kernelFiles = map[string]string{"cmdline": "/proc/cmdline", "modules": "/proc/modules"}

// kernelModule is kernel: a file of the kernel's, cmdline or modules,
// whose bytes the read replies as file's, or a table the plugin parses,
// mounts or listening.
var kernelModule = module{
	key: "kernel", takes: "cmdline, modules, mounts or listening",
	set:       func(s Spec) bool { return s.Kernel != "" },
	modifiers: noModifiers, parse: parseNothing,
	path: func(s Spec) (string, error) { return kernelPath(s.Kernel) },
	kind: func(s Spec) kind {
		if kernelTables[s.Kernel] != "" {
			return kindTable
		}
		return kindFile
	},
	tool:     noTool,
	sudo:     sudoNever,
	document: noDocument,
	exists:   kernelExists,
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

// kernelExists refuses exists over a kernel read: a table is always
// there, so exists would read it as true whatever it holds, and a file's
// bytes are read, as file's are (asksStat).
func kernelExists(s Spec) error {
	if kernelTables[s.Kernel] != "" {
		return fmt.Errorf("kernel %s always replies its table, which exists would read as true whatever it holds; read it with json, such as json: {path: '%s[*]', as: record, fields: {...}}", s.Kernel, tableArray(s.Kernel))
	}
	return asksStat(s)
}

// mountsScript is the program the plugin runs on a host for kernel:
// mounts, by sh. It writes init's mountinfo behind the mark mounts where
// the ssh user may read it; else hidden, or noproc on a host with no
// /proc/self/mountinfo. The kernel lets any user read /proc/1/mountinfo
// unless /proc is mounted with hidepid or a security module refuses it.
// The session's own table is never read in its place: the session's mount
// namespace may differ from init's (a unit with PrivateMounts, a
// container), and a rule over init's propagation could pass on it. A cat
// that fails after the mark exits other than 0, which is an error. Like
// script it holds no single quote, no backslash and no !.
const mountsScript = `if cat /proc/1/mountinfo >/dev/null 2>&1; then echo errata-baremetal:mounts; exec cat /proc/1/mountinfo; fi; ` +
	`[ -e /proc/self/mountinfo ] || { echo errata-baremetal:noproc; exit 0; }; ` +
	`echo errata-baremetal:hidden`

// listeningScript is the program the plugin runs on a host for kernel:
// listening, by sh. It opens on the mark order and the host's byte order,
// the two bytes AB as od reads them in one 16-bit word: 4241 on a
// little-endian host, 4142 on a big-endian one. Then for each of tcp,
// tcp6, udp and udp6 in that order, the mark table and the table's name,
// then the table from /proc/net, which is the network namespace of the
// session's shell; or the mark absent and the name where /proc/net has no
// such table, as tcp6 and udp6 on a host booted with IPv6 off. A table cat
// cannot read ends the script with cat's status. The byte order is the
// host's to say, since the plugin runs where errata does and its GOARCH
// is not the host's.
const listeningScript = `echo errata-baremetal:order $(printf AB | od -An -tx2); ` +
	`for t in tcp tcp6 udp udp6; do f=/proc/net/$t; ` +
	`if [ -e $f ]; then echo errata-baremetal:table $t; cat $f || exit 1; else echo errata-baremetal:absent $t; fi; done`

// tableCommand is the command ssh sends the host for the table kernel
// names: sh running its script, which takes no argument.
func tableCommand(kernel string) string {
	s := listeningScript
	if kernel == kernelMounts {
		s = mountsScript
	}
	return "sh -c " + quote(s)
}

// tableBound is the bound on what a table's script may write on stdout:
// its marks, listening's byte order and four tables' at the longest, and
// limit bytes of the kernel's tables. The JSON is held to limit too
// (tableFile), so a table is refused once either passes it.
func tableBound(limit int64) int64 {
	return int64(len(mark+littleEndian+"\n")) + 4*int64(len(mark+"absent tcp6\n")) + limit
}

// mount is one record of the mount table, a line of mountinfo
// (proc_pid_mountinfo(5)): Root, MountPoint, FSType and Source decoded
// from the kernel's octal escapes, Options and SuperOptions as written,
// since a comma escaped inside one would split it if decoded. Propagation
// is shared, slave, unbindable, or private when the line carries none of
// them, and a mount both shared and a slave is both; PeerGroup and Master
// are the peer groups of shared:N and master:N, empty when it carries no
// such tag.
type mount struct {
	ID           string   `json:"id"`
	Parent       string   `json:"parent"`
	Root         string   `json:"root"`
	MountPoint   string   `json:"mount_point"`
	Options      string   `json:"options"`
	Propagation  []string `json:"propagation"`
	PeerGroup    string   `json:"peer_group"`
	Master       string   `json:"master"`
	FSType       string   `json:"fs_type"`
	Source       string   `json:"source"`
	SuperOptions string   `json:"super_options"`
}

// socket is one record of the listening sockets: Protocol tcp or udp,
// Family ipv4 or ipv6, the local Address as netip writes it, and Port in
// decimal.
type socket struct {
	Protocol string `json:"protocol"`
	Family   string `json:"family"`
	Address  string `json:"address"`
	Port     string `json:"port"`
}

// tableAnswer is the reply of a table read that exited 0: its JSON under
// name, a gap, or an error. Every answer the script did not write, a line
// the kernel would not write among them, is an error, never a table with
// fewer rows, since a rule over a table read short could pass on what it
// left out.
func (r run) tableAnswer(name string, maxBytes int64) ([]wire.File, string, error) {
	var doc any
	var gap string
	var err error
	if r.spec.Kernel == kernelMounts {
		doc, gap, err = r.mounts()
	} else {
		doc, err = r.listening()
	}
	if err != nil || gap != "" {
		return nil, gap, err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, "", err
	}
	return r.file(name, data, maxBytes)
}

// mounts reads init's mount table behind the script's mark into its
// document, a record for each line; or the gap of a host whose ssh user
// may not read it, as a file the ssh user may not read is a gap.
func (r run) mounts() (any, string, error) {
	switch string(r.out) {
	case mark + "noproc\n":
		return nil, "", fmt.Errorf("%s has no /proc/self/mountinfo, so no mount table to read", r.spec.Host)
	case mark + "hidden\n":
		return nil, fmt.Sprintf("the ssh user on %s may not read /proc/1/mountinfo, the mount table of init's namespace: /proc is mounted with hidepid, or a security module refuses it; make the ssh user a member of the group hidepid's gid= names", r.spec.Host), nil
	}
	data, ok := bytes.CutPrefix(r.out, []byte(mark+"mounts\n"))
	if !ok {
		return nil, "", r.unmarked()
	}
	where := "the mount table of init on " + r.spec.Host
	lines, err := tableLines(data, where)
	if err != nil {
		return nil, "", err
	}
	if len(lines) == 0 {
		return nil, "", errors.New(where + " is empty")
	}
	ms := make([]mount, len(lines))
	for i, line := range lines {
		if ms[i], err = mountLine(line); err != nil {
			return nil, "", fmt.Errorf("line %d of %s %w", i+1, where, err)
		}
	}
	return struct {
		Mounts []mount `json:"mounts"`
	}{ms}, "", nil
}

// tableLines are the lines of data, without their line breaks, once each
// ends in one: a table cut short is refused, not read without its end.
func tableLines(data []byte, where string) ([]string, error) {
	lines := strings.SplitAfter(string(data), "\n")
	last := lines[len(lines)-1]
	lines = lines[:len(lines)-1]
	if last != "" {
		return nil, fmt.Errorf("line %d of %s has no line break at its end", len(lines)+1, where)
	}
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\n")
	}
	return lines, nil
}

// mountLine reads one line of mountinfo: six fields, the optional fields
// up to a field of -, and three after it, split at each space, since the
// kernel escapes a space inside a field and an empty source is an empty
// field. Its error completes "line N of the table".
func mountLine(line string) (mount, error) {
	fields := strings.Split(line, " ")
	if strings.ToValidUTF8(line, "") != line {
		return mount{}, errors.New("is no UTF-8, which a record cannot hold unchanged")
	}
	sep := -1
	if len(fields) > 6 {
		sep = slices.Index(fields[6:], "-")
	}
	if sep < 0 {
		return mount{}, errors.New("has no - after its optional fields")
	}
	sep += 6
	if n := len(fields) - sep - 1; n != 3 {
		return mount{}, fmt.Errorf("has %d fields after its -, not 3", n)
	}
	m := mount{ID: fields[0], Parent: fields[1], Options: fields[5], SuperOptions: fields[sep+3]}
	if err := m.checkIDs(); err != nil {
		return mount{}, err
	}
	if err := m.propagation(fields[6:sep]); err != nil {
		return mount{}, err
	}
	return m.decode(fields[3], fields[4], fields[sep+1], fields[sep+2])
}

// checkIDs refuses m when its id or parent is no mount id, a decimal.
func (m mount) checkIDs() error {
	for _, f := range [][2]string{{"id", m.ID}, {"parent", m.Parent}} {
		if _, err := strconv.ParseUint(f[1], 10, 64); err != nil {
			return fmt.Errorf("has the %s %q, no mount id", f[0], f[1])
		}
	}
	return nil
}

// propagation reads the optional fields into m's propagation: shared:N,
// master:N, propagate_from:N and unbindable, each once. proc(5) asks a
// parser to pass over a field it does not know, but a tag a later kernel
// adds could say a mount propagates in a way the plugin would then report
// as private, so an unknown field is refused.
func (m *mount) propagation(tags []string) error {
	seen := map[string]bool{}
	for _, tag := range tags {
		name, group, err := optionalField(tag)
		switch {
		case err != nil:
			return err
		case seen[name]:
			return fmt.Errorf("has the optional field %q twice", tag)
		}
		seen[name] = true
		m.tag(name, group)
	}
	if len(m.Propagation) == 0 {
		m.Propagation = []string{"private"}
	}
	return nil
}

// tag records the optional field name, with its peer group, in m.
func (m *mount) tag(name, group string) {
	switch name {
	case "shared":
		m.Propagation = append(m.Propagation, "shared")
		m.PeerGroup = group
	case "master":
		m.Propagation = append(m.Propagation, "slave")
		m.Master = group
	case "unbindable":
		m.Propagation = append(m.Propagation, "unbindable")
	}
}

// optionalField is the name and the peer group of tag, a field of
// mountinfo's optional fields, which the kernel writes as unbindable or
// as shared, master or propagate_from, a colon and a decimal.
func optionalField(tag string) (string, string, error) {
	if tag == "unbindable" {
		return tag, "", nil
	}
	name, group, _ := strings.Cut(tag, ":")
	if _, err := strconv.ParseUint(group, 10, 64); err == nil && (name == "shared" || name == "master" || name == "propagate_from") {
		return name, group, nil
	}
	return "", "", fmt.Errorf("has the optional field %q, which the plugin does not know", tag)
}

// decode sets m's root, mount point, file system type and source from
// their fields as the kernel escapes them, and refuses a mount point that
// is no absolute path and a file system with no type.
func (m mount) decode(root, point, fsType, source string) (mount, error) {
	var err error
	for _, f := range []struct {
		to   *string
		text string
	}{{&m.Root, root}, {&m.MountPoint, point}, {&m.FSType, fsType}, {&m.Source, source}} {
		if *f.to, err = unescape(f.text); err != nil {
			return mount{}, err
		}
	}
	switch {
	case !strings.HasPrefix(m.MountPoint, "/"):
		return mount{}, fmt.Errorf("has the mount point %q, no absolute path", m.MountPoint)
	case m.FSType == "":
		return mount{}, errors.New("names no file system type")
	}
	return m, nil
}

// unescape is s with each of the kernel's escapes, a \ and three octal
// digits such as \040 for a space, read as the byte it stands for. The
// kernel escapes every \ it writes, so a \ before anything else is no
// escape of the kernel's, and is refused. So is an escape of a byte past
// ASCII, which no kernel writes: it would decode to a byte that is no
// UTF-8, which JSON would turn into U+FFFD in silence.
func unescape(s string) (string, error) {
	if !strings.Contains(s, `\`) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		code := s[i+1 : min(i+4, len(s))]
		n, err := strconv.ParseUint(code, 8, 8)
		if len(code) != 3 || err != nil || n >= 0x80 {
			return "", fmt.Errorf("holds %q, no escape the kernel writes", `\`+code)
		}
		b.WriteByte(byte(n))
		i += 3
	}
	return b.String(), nil
}

// The tables listening reads, in the order the script writes them, and
// those whose absence is the host's IPv6 being off.
var (
	socketTables = []string{"tcp", "tcp6", "udp", "udp6"}
	optional     = map[string]bool{"tcp6": true, "udp6": true}
)

// The marks of the host's byte order that listeningScript opens on: od
// reads the bytes AB as the word 0x4241 on a little-endian host and 0x4142
// on a big-endian one.
const (
	littleEndian = "order 4241"
	bigEndian    = "order 4142"
)

// listening reads the script's tables into the document of the sockets
// that listen, in the order of the tables and their lines.
func (r run) listening() (any, error) {
	lines, err := tableLines(r.out, "the answer of "+r.spec.subject()+" on "+r.spec.Host)
	if err != nil {
		return nil, err
	}
	if err := r.byteOrder(lines); err != nil {
		return nil, err
	}
	tables, err := r.splitTables(lines[1:])
	if err != nil {
		return nil, err
	}
	out := []socket{}
	for _, t := range tables {
		ss, err := r.tableSockets(t.name, t.lines)
		if err != nil {
			return nil, err
		}
		out = append(out, ss...)
	}
	return struct {
		Sockets []socket `json:"sockets"`
	}{out}, nil
}

// byteOrder refuses lines unless the first says the host is little-endian.
// A big-endian host, such as s390x, writes each word of an address in the
// other order, so a rule over a specific address could pass on the address
// reversed; the plugin does not read it. Any other first line, as from a
// host with no od, is no answer of the script's.
func (r run) byteOrder(lines []string) error {
	switch {
	case len(lines) > 0 && lines[0] == mark+littleEndian:
		return nil
	case len(lines) > 0 && lines[0] == mark+bigEndian:
		return fmt.Errorf("%s is big-endian, whose /proc/net addresses the plugin does not read", r.spec.Host)
	}
	return r.unmarked()
}

// table is one table the script wrote: its name and lines, nil for a
// table /proc/net does not have.
type table struct {
	name  string
	lines []string
}

// splitTables parts lines at the script's marks into its tables, which
// come as socketTables in order, once each, and refuses tcp or udp absent:
// every Linux host has them, so a host without is not one whose table
// the plugin reads.
func (r run) splitTables(lines []string) ([]table, error) {
	var ts []table
	for _, line := range lines {
		word, ok := strings.CutPrefix(line, mark)
		if !ok && len(ts) == 0 {
			return nil, r.unmarked()
		}
		if !ok {
			ts[len(ts)-1].lines = append(ts[len(ts)-1].lines, line)
			continue
		}
		t, err := r.tableMark(word)
		if err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	if len(ts) == 0 {
		return nil, r.unmarked()
	}
	return ts, r.checkOrder(ts)
}

// tableMark is the table word, the script's mark without its prefix,
// opens: table and a name for a table that follows, absent and a name
// for one /proc/net does not have.
func (r run) tableMark(word string) (table, error) {
	kind, name, _ := strings.Cut(word, " ")
	switch {
	case !slices.Contains(socketTables, name):
	case kind == "table":
		return table{name: name, lines: []string{}}, nil
	case kind == "absent" && optional[name]:
		return table{name: name}, nil
	case kind == "absent":
		return table{}, fmt.Errorf("%s has no /proc/net/%s, so no table of its sockets to read", r.spec.Host, name)
	}
	return table{}, r.unmarked()
}

// checkOrder refuses ts unless it holds socketTables in order, once each.
func (r run) checkOrder(ts []table) error {
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = t.name
	}
	if !slices.Equal(names, socketTables) {
		return fmt.Errorf("the answer of %s on %s is no table: the tables came as %s, not tcp, tcp6, udp and udp6 once each", r.spec.subject(), r.spec.Host, strings.Join(names, ", "))
	}
	return nil
}

// tableSockets are the listening sockets of the table name, whose lines
// are its header and a line for each socket.
func (r run) tableSockets(name string, lines []string) ([]socket, error) {
	where := fmt.Sprintf("the table %s on %s", name, r.spec.Host)
	if lines == nil {
		return nil, nil
	}
	if len(lines) == 0 || !strings.HasPrefix(strings.TrimLeft(lines[0], " "), "sl ") {
		return nil, errors.New(where + " has no header line")
	}
	var out []socket
	for i, line := range lines[1:] {
		s, listens, err := socketLine(name, line)
		if err != nil {
			return nil, fmt.Errorf("line %d of %s %w", i+2, where, err)
		}
		if listens {
			out = append(out, s)
		}
	}
	return out, nil
}

// The states of a socket that listens, as /proc/net writes them in hex:
// TCP_LISTEN for TCP, and TCP_CLOSE for UDP, which an unconnected socket
// stays in, and which the plugin counts only with no remote peer.
const (
	tcpListen = 0x0A
	udpClose  = 0x07
)

// socketLine reads one socket of the table name: whether it listens and,
// when it does, its record. Its error completes "line N of the table".
func socketLine(name, line string) (socket, bool, error) {
	fields := strings.Fields(line)
	if len(fields) < 4 || !slotField(fields[0]) {
		return socket{}, false, fmt.Errorf("is no socket: %q", line)
	}
	v6 := strings.HasSuffix(name, "6")
	local, port, err := endpoint(fields[1], v6)
	if err != nil {
		return socket{}, false, err
	}
	remote, remotePort, err := endpoint(fields[2], v6)
	if err != nil {
		return socket{}, false, err
	}
	state, err := strconv.ParseUint(fields[3], 16, 8)
	if len(fields[3]) != 2 || err != nil {
		return socket{}, false, fmt.Errorf("has the state %q, not 2 hex digits", fields[3])
	}
	s := socket{Protocol: strings.TrimSuffix(name, "6"), Family: "ipv4", Address: local.String(), Port: strconv.FormatUint(uint64(port), 10)}
	if v6 {
		s.Family = "ipv6"
	}
	return s, listens(s.Protocol, state, remote, remotePort), nil
}

// slotField reports whether f is the first field of a socket's line, its
// slot in the table: decimal digits and a colon.
func slotField(f string) bool {
	return len(f) >= 2 && strings.HasSuffix(f, ":") && strings.Trim(f, "0123456789") == ":"
}

// listens reports whether a socket of protocol, in state with the remote
// address and port given, listens: TCP in TCP_LISTEN, and UDP in
// TCP_CLOSE with no remote peer, since a connected UDP socket has one.
func listens(protocol string, state uint64, remote netip.Addr, remotePort uint16) bool {
	if protocol == "tcp" {
		return state == tcpListen
	}
	return state == udpClose && remote.IsUnspecified() && remotePort == 0
}

// endpoint reads an address and port as /proc/net writes them on a
// little-endian host, x86 and Arm among them, the only kind byteOrder
// lets through: the address in hex as the host's 32-bit words lie in
// memory, one for IPv4 and four for IPv6, each word's bytes in reverse;
// then a colon and the port, a 16-bit number in hex.
func endpoint(text string, v6 bool) (netip.Addr, uint16, error) {
	n := 8
	if v6 {
		n = 32
	}
	addr, port, ok := strings.Cut(text, ":")
	p, perr := strconv.ParseUint(port, 16, 16)
	if !ok || len(addr) != n || len(port) != 4 || perr != nil {
		return netip.Addr{}, 0, fmt.Errorf("has the address %q, not %d hex digits, a colon and 4", text, n)
	}
	raw, err := hexBytes(addr)
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("has the address %q, not %d hex digits, a colon and 4", text, n)
	}
	for w := 0; w < len(raw); w += 4 {
		slices.Reverse(raw[w : w+4])
	}
	a, _ := netip.AddrFromSlice(raw)
	return a, uint16(p), nil
}

// tableArray is the member of kernel's document that holds its records.
func tableArray(kernel string) string {
	if kernel == kernelMounts {
		return "mounts"
	}
	return "sockets"
}

// hexBytes is the bytes the hex digits of s write, two digits a byte, for
// an s of an even count of digits, which endpoint checks first. It parses
// with strconv rather than encoding/hex, since the plugin links no package
// beyond those its read was reviewed for (tree_test.go).
func hexBytes(s string) ([]byte, error) {
	out := make([]byte, len(s)/2)
	for i := range out {
		b, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, err
		}
		out[i] = byte(b)
	}
	return out, nil
}
