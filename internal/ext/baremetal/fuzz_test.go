package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a spec holds, one ParseSpec accepts names a destination ssh
// cannot read as an option, and a clean absolute path whose every byte is
// one no shell reads as syntax, so the remote command holds no text of the
// config but the quoted path, or the quoted name of a package, which no
// - starts, or a tool's fixed command (checkToolOracle). Only a file named
// with sudo goes through sudo cat, and it reads the path file names.
func FuzzParseSpec(f *testing.F) {
	for _, s := range []string{
		`{"host":"nas1","file":"/etc/modprobe.d/zfs.conf"}`,
		`{"host":"admin@10.0.0.5","sysctl":"net.ipv4.conf.eth0/100.forwarding"}`,
		`{"host":"nas1","kernel":"cmdline"}`,
		`{"host":"-oProxyCommand=x","kernel":"modules"}`,
		`{"host":"admin@-e/usr/bin/id","kernel":"modules"}`,
		`{"host":"ssh://%2Dx@nas1","kernel":"modules"}`,
		`{"host":"nas1","stat":"/etc/sudoers.d/x"}`,
		`{"host":"nas1","file":"/etc/$(id)"}`,
		`{"host":"nas1","sysctl":"vm..x"}`,
		`{"host":"nas1","unit":"mnt-a\\x2db.mount","properties":["ActiveState","ExecStart"]}`,
		`{"host":"nas1","unit":"a b.service","properties":["A,B"]}`,
		`{"host":"nas1","unit":"getty@.service","properties":["ExecStart"]}`,
		`{"host":"nas1","file":"/etc/shadow","sudo":true}`,
		`{"host":"nas1","stat":"/etc/shadow","sudo":true}`,
		`{"host":"admin@nas1","file":"/root/x,/bin/sh","sudo":true}`,
		`{"host":"ALL@nas1","file":"/etc/shadow","sudo":true}`,
		`{"host":"admin@nas1","file":"/root/a:b","sudo":true}`,
		`{"host":"nas1","package":"libc6:amd64"}`,
		`{"host":"nas1","package":"-x"}`,
		`{"host":"nas1","stat":"/dev/net/tun","type":"char"}`,
		`{"host":"nas1","stat":"/etc/a","type":"link"}`,
		`{"host":"nas1","glob":"/sys/class/hwmon/hwmon*/name","contents":true}`,
		`{"host":"nas1","glob":"/sys/class/net/br0/brif/[a-z]?*"}`,
		`{"host":"nas1","glob":"/sys/[!a]*"}`,
		`{"host":"nas1","glob":"/*/x"}`,
		`{"host":"admin@nas1","nftables":{"family":"inet","table":"crowdsec"},"sudo":true}`,
		`{"host":"nas1","nftables":{"family":"inet","table":"a;flush ruleset"}}`,
		`{"host":"nas1","nftables":{"family":"inet","table":"-x"}}`,
		`{"host":"nas1","sshd":"effective","sudo":true}`,
		`{"host":"nas1","audit":"rules"}`,
		`{"host":"nas1","audit":"-D"}`,
		`{"host":"nas1","ethtool":{"iface":"enp1s0","features":["large-receive-offload","rx-gro-hw"]}}`,
		`{"host":"nas1","ethtool":{"iface":"-x","features":["rx-gro-hw"]}}`,
		`{"host":"nas1","ethtool":{"iface":"a b","features":["rx-gro-hw"]},"sudo":true}`,
		`{"host":"admin@nas1","journal":"boots","sudo":true}`,
		`{"host":"nas1","needrestart":"services"}`,
		`{"host":"nas1","systemd":"manager"}`,
		`{"host":"admin@nas1","unit":"syncthing.service","properties":["UnitFileState"],"user":true}`,
		`{"host":"-x@nas1","unit":"a.service","properties":["A"],"user":true}`,
		`{"host":"admin@nas1","fail2ban":{"jail":"sshd"},"sudo":true}`,
		`{"host":"nas1","fail2ban":{"jail":"--all"}}`,
		`{"host":"nas1","fail2ban":{"jail":"a.b-c_d@e+f"}}`,
		`{"host":"nas1","ufw":"status","sudo":true}`,
		`{"host":"nas1","ufw":"numbered"}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		s, err := ParseSpec(json.RawMessage(raw))
		if err != nil {
			return
		}
		if strings.HasPrefix(s.Host, "-") || s.Host == "" {
			t.Errorf("ParseSpec(%s) took the destination %q", raw, s.Host)
		}
		if optionAfterUserOrScheme(s.Host) {
			t.Errorf("ParseSpec(%s) took the destination %q, whose user or host ssh would hand on starting with -", raw, s.Host)
		}
		if s.Unit != "" {
			checkUnitOracle(t, raw, s)
			return
		}
		if s.isTool() {
			checkToolOracle(t, raw, s)
			return
		}
		if !strings.HasPrefix(s.path, "/") || path.Clean(s.path) != s.path || strings.Contains(s.path, "..") {
			t.Errorf("ParseSpec(%s) reads %q, no clean absolute path", raw, s.path)
		}
		if i := strings.IndexFunc(s.path, func(r rune) bool { return !safe(r) && (s.Glob == "" || !strings.ContainsRune("*?[]", r)) }); i >= 0 {
			t.Errorf("ParseSpec(%s) reads %q, whose byte %d a shell may read as syntax", raw, s.path, i)
		}
		if (s.mode() == modeSudo) != (s.Sudo && s.File != "" && s.path == s.File) {
			t.Errorf("ParseSpec(%s) reads %q in mode %s", raw, s.path, s.mode())
		}
		if s.Glob != "" {
			checkGlobOracle(t, raw, s)
		}
		if s.Sudo {
			grantsOnlyThePath(t, raw, s)
		}
		if command := s.asked(1, 1, "").command; s.Package != "" && (strings.HasPrefix(s.Package, "-") || command != "sh -c '"+packageScript+"' sh '"+s.Package+"' '"+dpkgFormat+"' '"+rpmFormat+"'") {
			t.Errorf("ParseSpec(%s) took the package %q, sent as %s", raw, s.Package, command)
		}
		if body, ok := map[kind]string{kindFile: script, kindStat: statScript, kindGlob: globScript}[s.kind()]; ok {
			want := "sh -c '" + body + "' sh '" + s.wantMode() + "' '" + s.path + "'"
			if s.kind() == kindGlob {
				want += " '256'"
			}
			if got := s.asked(1, 1, "").command; got != want {
				t.Errorf("ParseSpec(%s) sent %s, want %s", raw, got, want)
			}
		}
	})
}

// checkToolOracle holds a tool read ParseSpec took to one of its fixed
// commands, whose only words from the config are a family nft knows and a
// table's name of letters, digits, _ and -, starting with neither a digit
// nor -, so nft, which parses its words as one line of its language,
// reads no second command and no option in them; and a jail's name of
// letters, digits and ._@+-, starting with none of -.@+, so
// fail2ban-client reads no option and not --all, and no / makes the
// reply's path another's. It is sent
// quoted, word by word, in the mode its sudo says, and its root reads are
// that command and the further ones of its tool, fail2ban's get logpath,
// banip --with-time, failregex, ignoreregex and actions and ufw's status
// numbered, exactly when it sets sudo.
func checkToolOracle(t *testing.T, raw string, s Spec) {
	t.Helper()
	var want []string
	noRoot := false
	var also []string
	switch {
	case s.isHostTool():
		want, noRoot = hostToolOracle(t, raw, s)
	case s.Sshd != "":
		want = []string{"sshd", "-T"}
	case s.Audit != "":
		want = []string{"auditctl", "-l"}
	case s.Ufw != "":
		want = []string{"ufw", "status", "verbose"}
		also = []string{"ufw status numbered"}
	case s.Fail2ban != nil:
		if name := s.jail; name == "" || strings.ContainsFunc(name, func(r rune) bool { return !safe(r) || strings.ContainsRune("/,:", r) }) || strings.ContainsAny(name[:1], "-.@+") || s.path != "/fail2ban/"+name+".json" {
			t.Errorf("ParseSpec(%s) took the jail %q, read under %q", raw, name, s.path)
		}
		want = []string{"fail2ban-client", "status", s.jail}
		also = []string{"fail2ban-client get " + s.jail + " logpath", "fail2ban-client get " + s.jail + " banip --with-time", "fail2ban-client get " + s.jail + " failregex", "fail2ban-client get " + s.jail + " ignoreregex", "fail2ban-client get " + s.jail + " actions"}
	default:
		name := s.nft.Table
		if !slices.Contains([]string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}, s.nft.Family) || name == "" || strings.ContainsFunc(name, func(r rune) bool { return !safe(r) || strings.ContainsRune("/.+,:@", r) }) || strings.ContainsAny(name[:1], "-0123456789") {
			t.Errorf("ParseSpec(%s) took the table %q %q", raw, s.nft.Family, s.nft.Table)
		}
		want = []string{"nft", "-j", "list", "table", s.nft.Family, name}
	}
	mode := "user"
	switch {
	case s.Sudo && noRoot:
		t.Errorf("ParseSpec(%s) took sudo for %s, which needs no root", raw, want[0])
	case s.Sudo:
		mode = "sudo"
	case noRoot:
		mode = "self"
	}
	command := "sh -c '" + toolScript + "' sh " + shellWords(append([]string{mode}, want...))
	if got := s.asked(1, 1, "").command; got != command {
		t.Errorf("ParseSpec(%s) sent %s, want %s", raw, got, command)
	}
	if root := s.root(); s.Sudo != slices.Equal(root, append([]string{strings.Join(want, " ")}, also...)) || !s.Sudo && len(root) != 0 {
		t.Errorf("ParseSpec(%s) declares the root reads %q", raw, root)
	}
}

// shellWords is words as a POSIX shell reads them back, each in single
// quotes and joined by a space, where a single quote inside a word closes
// the quotes, stands double quoted and opens them again, so it's becomes
// 'it'"'"'s'. It is written apart from the plugin's quote, so the oracle
// still holds the plugin to that form and catches a quote it leaves bare;
// TestShellWordsIsWhatAShellReads runs its words through sh.
func shellWords(words []string) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('\'')
		for j := range len(w) {
			if w[j] == '\'' {
				b.WriteString(`'"'"'`)
				continue
			}
			b.WriteByte(w[j])
		}
		b.WriteByte('\'')
	}
	return b.String()
}

// shellWords gives sh back each word as it was, as many as it was given:
// an interface's name with a quote, a backslash and a line break in it,
// a lone quote, an empty word, and the plugin's own escape. Planted break:
// a quote inside a word written as it is.
func TestShellWordsIsWhatAShellReads(t *testing.T) {
	words := []string{"self", "ethtool", "-k", "a'b\\c\nd", "'", "", "it's", `'"'"'`}
	out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", `printf '%s\0' `+shellWords(words)).Output()
	if err != nil {
		t.Fatalf("sh read %s: %v", shellWords(words), err)
	}
	if got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"); !slices.Equal(got, words) {
		t.Errorf("sh read %s as %q, want %q", shellWords(words), got, words)
	}
}

// hostToolOracle is the command a tool read of hoststate.go that ParseSpec
// took runs, and whether it runs as the ssh user whoever that is:
// journalctl and needrestart need root, and systemctl show and ethtool -k
// do not. An interface's name is one the kernel takes, 1 to 15 bytes of
// printable ASCII with no /, : or \, not . or .., and not starting with -.
func hostToolOracle(t *testing.T, raw string, s Spec) ([]string, bool) {
	t.Helper()
	switch {
	case s.Journal != "":
		return []string{"journalctl", "--list-boots", "-o", "json"}, false
	case s.Needrestart != "":
		return []string{"needrestart", "-b"}, false
	case s.Systemd != "":
		return []string{"systemctl", "show"}, true
	}
	i := s.eth.Iface
	if i == "" || len(i) > 15 || i == "." || i == ".." || strings.HasPrefix(i, "-") || strings.ContainsFunc(i, func(r rune) bool { return r <= ' ' || r > '~' || strings.ContainsRune(`/:\`, r) }) {
		t.Errorf("ParseSpec(%s) took the interface %q", raw, i)
	}
	return []string{"ethtool", "-k", i}, true
}

// wantMode is the mode a read of s hands its script, by the keys s sets.
func (s Spec) wantMode() string {
	switch {
	case s.Glob != "" && s.Contents:
		return "contents"
	case s.Glob != "":
		return "paths"
	case s.Stat != "" && s.Type == "link":
		return "lstat"
	case s.Stat != "":
		return "stat"
	case s.Sudo:
		return "sudo"
	}
	return "read"
}

// checkGlobOracle holds a glob ParseSpec took to an absolute pattern whose
// first name holds no wildcard, with one in a later name, no ! or ^, and
// every [ closed by a ] before the next [ or /, which path.Match takes.
func checkGlobOracle(t *testing.T, raw string, s Spec) {
	t.Helper()
	first, rest, _ := strings.Cut(s.Glob[1:], "/")
	_, err := path.Match(s.Glob, "")
	if strings.ContainsAny(first, "*?[]") || !strings.ContainsAny(rest, "*?[") || strings.ContainsAny(s.Glob, "!^") || err != nil {
		t.Errorf("ParseSpec(%s) took the glob %q", raw, s.Glob)
	}
	for name := range strings.SplitSeq(rest, "/") {
		depth := 0
		for _, r := range name {
			switch r {
			case '[':
				depth++
			case ']':
				depth--
			}
			if depth < 0 || depth > 1 {
				t.Errorf("ParseSpec(%s) took the glob %q, whose brackets do not pair", raw, s.Glob)
			}
		}
	}
}

// safe reports whether r is a character no POSIX shell reads as syntax.
func safe(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("/._+,:@-", r)
}

// optionAfterUserOrScheme reports whether ssh would read a user or a host
// starting with - from h: the text after ssh:// or after the last @,
// past a URI host's [, or a URI's user holding a %, which ssh decodes.
func optionAfterUserOrScheme(h string) bool {
	rest, uri := strings.CutPrefix(h, "ssh://")
	at := strings.LastIndex(rest, "@")
	user, host := "", rest
	if at >= 0 {
		user, host = rest[:at], rest[at+1:]
	}
	return strings.HasPrefix(rest, "-") || strings.HasPrefix(host, "-") || strings.HasPrefix(host, "[-") ||
		uri && strings.Contains(user, "%") || at == 0 || host == ""
}

// checkUnitOracle holds a unit spec ParseSpec took to a unit whose every
// \ starts a \xHH and that is no template, which systemctl does not show,
// and to properties of letters, digits and _, so the remote command holds
// them quoted as written and no fish or sh reads a \ or a quote in them.
func checkUnitOracle(t *testing.T, raw string, s Spec) {
	t.Helper()
	if strings.Count(s.Unit, `\`) != strings.Count(s.Unit, `\x`) || strings.ContainsAny(s.Unit, "'\n ") || strings.HasPrefix(s.Unit, "@") || strings.HasSuffix(s.Unit[:strings.LastIndex(s.Unit, ".")], "@") {
		t.Errorf("ParseSpec(%s) took the unit %q", raw, s.Unit)
	}
	for _, p := range s.Properties {
		if p == "" || strings.ContainsFunc(p, func(r rune) bool { return !safe(r) || strings.ContainsRune("/.+,:@-", r) }) {
			t.Errorf("ParseSpec(%s) took the property %q", raw, p)
		}
	}
	command := s.asked(1, 1, "").command
	if !strings.HasPrefix(command, "sh -c '"+unitScript+"' sh '"+s.Unit+"' 'LoadState,ActiveState") {
		t.Errorf("ParseSpec(%s) sent %s", raw, command)
	}
	user := sshUser(s)
	switch {
	case s.User && (user == "" || len(user) > 31 || strings.ContainsAny(user[:1], "-0123456789") || strings.ContainsFunc(user, func(r rune) bool { return !safe(r) || strings.ContainsRune("/.+,:@", r) })):
		t.Errorf("ParseSpec(%s) took user: true for the ssh user %q", raw, user)
	case s.User && !strings.HasSuffix(command, " '--user' '--machine="+user+"@'"):
		t.Errorf("ParseSpec(%s) sent %s, not for the ssh user's own manager", raw, command)
	case !s.User && strings.Contains(command, "' '--user'"):
		t.Errorf("ParseSpec(%s) sent %s, for a user's manager", raw, command)
	}
	if strings.Contains(s.path, `\`) {
		t.Errorf("ParseSpec(%s) replies under %q, which holds a \\", raw, s.path)
	}
}

// Whatever an entry of a spec request holds, the plugin's result for it is
// one errata reads: exactly one of root and error, written so a strict
// decode takes it. An entry it takes is one ParseSpec takes; a stat and a
// glob without contents are read by exists or json alone, and exists
// reads only those, a unit or a package, so no reader but json meets the
// document they reply, and exists never meets a read that a file the ssh
// user may not read would skip; fail2ban and ufw reply a document
// whatever the host holds, so json alone reads them. Its root is its
// file, or its tool's command, exactly when it sets sudo, and []
// otherwise.
func FuzzSpecs(f *testing.F) {
	for _, s := range []struct{ reader, object string }{
		{"exists", `{"host":"nas1","stat":"/etc/sudoers.d/x"}`},
		{"exists", `{"host":"nas1","file":"/etc/sudoers.d/x"}`},
		{"text", `{"host":"nas1","stat":"/etc/ssh/sshd_config"}`},
		{"regex", `{"host":"nas1","kernel":"cmdline"}`},
		{"", `{"host":"nas1","sysctl":"vm.swappiness"}`},
		{"ini", `{"host":"nas1","file":"/etc/shadow","sudo":true}`},
		{"json", `{"host":"nas1","stat":"/etc/a","type":"directory"}`},
		{"exists", `{"host":"nas1","glob":"/sys/*/x"}`},
		{"exists", `{"host":"nas1","glob":"/sys/*/x","contents":true}`},
		{"regex", `{"host":"nas1","glob":"/sys/*/x","contents":true}`},
		{"json", `{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"},"sudo":true}`},
		{"exists", `{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"}}`},
		{"regex", `{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"}}`},
		{"exists", `{"host":"nas1","sshd":"effective"}`},
		{"etc", `{"host":"nas1","sshd":"effective","sudo":true}`},
		{"regex", `{"host":"nas1","audit":"rules","sudo":true}`},
		{"exists", `{"host":"nas1","audit":"rules"}`},
		{"json", `{"host":"nas1","fail2ban":{"jail":"sshd"},"sudo":true}`},
		{"exists", `{"host":"nas1","fail2ban":{"jail":"sshd"}}`},
		{"regex", `{"host":"nas1","ufw":"status"}`},
	} {
		f.Add(s.reader, s.object)
	}
	f.Fuzz(func(t *testing.T, reader, object string) {
		if !json.Valid([]byte(object)) {
			return
		}
		reply := Specs(wire.SpecRequest{Protocol: wire.Protocol4, Op: wire.OpSpec, Entries: []wire.SpecEntry{{Reader: reader, Object: json.RawMessage(object)}}})
		out, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		var back wire.SpecReply
		if err := wire.Decode(out, &back); err != nil || len(back.Specs) != 1 {
			t.Fatalf("the reply %s does not decode: %v", out, err)
		}
		r := back.Specs[0]
		if r.Error != nil {
			return
		}
		s, err := ParseSpec(json.RawMessage(object))
		if err != nil {
			t.Fatalf("took %s, which ParseSpec refuses: %v", object, err)
		}
		document := s.Stat != "" || s.Glob != "" && !s.Contents || s.Nftables != nil
		if document && reader != existsReader && reader != jsonReader || reader == existsReader && !document && s.Unit == "" && s.Package == "" {
			t.Errorf("took %s under %q", object, reader)
		}
		if (s.Fail2ban != nil || s.Ufw != "") && reader != jsonReader {
			t.Errorf("took %s under %q, which would not read its document", object, reader)
		}
		root := []string{s.File}
		if s.isTool() {
			root = s.tool().lines()
		}
		if want := []string{}; s.Sudo && !slices.Equal(r.Root, root) || !s.Sudo && (r.Root == nil || !slices.Equal(r.Root, want)) {
			t.Errorf("took %s with root %q, want its file or its tool's command exactly when it sets sudo", object, r.Root)
		}
	})
}

// grantsOnlyThePath fails t unless the sudoers line the gap gives for s, a
// spec ParseSpec accepted from raw, grants cat on s's path and nothing
// else: after NOPASSWD: it holds the three words /usr/bin/cat, -- and the
// path, and the path holds no character sudoers reads as syntax in a
// command's arguments (#342). A , there would start a second command,
// a # a comment, and *, ? and [ a glob; : and \ make visudo refuse it.
func grantsOnlyThePath(t *testing.T, raw string, s Spec) {
	t.Helper()
	line := sudoersLine(s)
	_, cmnd, ok := strings.Cut(line, " NOPASSWD: ")
	if !ok || !slices.Equal(strings.Fields(cmnd), []string{"/usr/bin/cat", "--", s.path}) || strings.ContainsAny(s.path, ",:#\\*?[]") || strings.HasPrefix(line, "ALL ") {
		t.Errorf("ParseSpec(%s) gives the sudoers line %q, which grants more than cat on %q", raw, line, s.path)
	}
}

// Whatever the script's answer holds, a kernel table the plugin replies is
// JSON with a record for every line of the kernel's table, never fewer:
// every line of mountinfo is a mount whose mount point is an absolute path
// and whose propagation says at least one thing, and every socket has a
// protocol, a family, an address netip reads and a decimal port. Anything
// else is an error.
func FuzzTableAnswer(f *testing.F) {
	for _, s := range []struct{ kernel, out string }{
		{kernelMounts, mark + "mounts\n61 1 0:52 / / rw shared:1 master:2 - zfs pool rw\n"},
		{kernelMounts, mark + "mounts\n63 61 0:53 /data /mnt/my\\040disk rw,noatime - ext4 /dev/sd\\134a rw\n"},
		{kernelMounts, mark + "mounts\n65 61 0:54 / /mnt/u rw unbindable - tmpfs  rw\n"},
		{kernelMounts, mark + "hidden\n"},
		{kernelListening, mark + "order 4241\n" + mark + "table tcp\n  sl  local_address\n   0: 00000000:08AE 00000000:0000 0A\n" + mark + "absent tcp6\n" + mark + "table udp\n  sl\n  1: 00000000:0035 00000000:0000 07\n" + mark + "table udp6\n  sl\n"},
		{kernelListening, mark + "order 4241\n" + mark + "table tcp\n  sl\n" + mark + "table tcp6\n  sl\n   0: B80D0120000000000000000001000000:08AE 00000000000000000000000000000000:0000 0A\n" + mark + "table udp\n  sl\n" + mark + "absent udp6\n"},
	} {
		f.Add(s.kernel == kernelMounts, s.out)
	}
	f.Fuzz(func(t *testing.T, mounts bool, out string) {
		s := Spec{Host: "nas1", Kernel: kernelListening}
		if mounts {
			s.Kernel = kernelMounts
		}
		files, gap, err := run{spec: s, limit: 1 << 20, out: []byte(out)}.tableAnswer("kernel/x.json", 1<<20)
		if err != nil || gap != "" {
			return
		}
		if len(files) != 1 || !json.Valid(files[0].Data) {
			t.Fatalf("answered %q with %+v, no one JSON file", out, files)
		}
		if mounts {
			checkMounts(t, out, files[0].Data)
			return
		}
		checkSockets(t, out, files[0].Data)
	})
}

// checkMounts fails t unless data, the reply to out, holds a record for
// each line after the mark, each with an absolute mount point and a
// propagation.
func checkMounts(t *testing.T, out string, data []byte) {
	t.Helper()
	var doc struct{ Mounts []mount }
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if want := strings.Count(out, "\n") - 1; len(doc.Mounts) != want {
		t.Errorf("answered %q with %d mounts, want %d, one for each line", out, len(doc.Mounts), want)
	}
	for _, m := range doc.Mounts {
		if !strings.HasPrefix(m.MountPoint, "/") || len(m.Propagation) == 0 {
			t.Errorf("answered %q with the mount %+v", out, m)
		}
	}
}

// checkSockets fails t unless every socket of data, the reply to out, is
// tcp or udp of ipv4 or ipv6, at an address of its family and a decimal
// port.
func checkSockets(t *testing.T, out string, data []byte) {
	t.Helper()
	var doc struct{ Sockets []socket }
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, s := range doc.Sockets {
		a, err := netip.ParseAddr(s.Address)
		port, perr := strconv.ParseUint(s.Port, 10, 16)
		if err != nil || perr != nil || strconv.FormatUint(port, 10) != s.Port || a.Is4() != (s.Family == "ipv4") || s.Protocol != "tcp" && s.Protocol != "udp" {
			t.Errorf("answered %q with the socket %+v", out, s)
		}
	}
}

// Whatever statScript's answer holds, a stat the plugin replies is one
// document of the type asked for, with a mode of four octal digits, an
// owner and a group by decimal number, and a target exactly for a link;
// never a field read as empty or 0 from a line that does not parse.
func FuzzStatAnswer(f *testing.F) {
	for _, s := range []struct{ typ, out string }{
		{"file", mark + "stat\n81a4:0:0:root:root\n"},
		{"link", mark + "stat\na1ff:1000:1000:UNKNOWN:users\n/usr/bin/x\n"},
		{"char", mark + "stat\n21b6:0:0:root:root\n"},
		{"file", mark + "stat\n:0:0:root:root\n"},
		{"file", mark + "missing\n"},
	} {
		f.Add(s.typ, s.out)
	}
	f.Fuzz(func(t *testing.T, typ, out string) {
		if !slices.Contains(statTypes, typ) {
			return
		}
		s := Spec{Host: "nas1", Stat: "/etc/a", Type: typ, path: "/etc/a"}
		files, gap, err := run{spec: s, limit: 1 << 20, out: []byte(out)}.statAnswer("etc/a", 1<<20)
		if err != nil || gap != "" || len(files) == 0 {
			return
		}
		var st stat
		if len(files) != 1 || json.Unmarshal(files[0].Data, &st) != nil {
			t.Fatalf("answered %q with %+v, no one stat", out, files)
		}
		mode, merr := strconv.ParseUint(st.Mode, 8, 16)
		uid, uerr := strconv.ParseUint(st.UID, 10, 32)
		gid, gerr := strconv.ParseUint(st.GID, 10, 32)
		if st.Type != typ || len(st.Mode) != 4 || merr != nil || mode > permBits || uerr != nil || strconv.FormatUint(uid, 10) != st.UID ||
			gerr != nil || strconv.FormatUint(gid, 10) != st.GID || (st.Target != "") != (typ == "link") {
			t.Errorf("answered %q with the stat %+v", out, st)
		}
	})
}

// Whatever globScript's answer holds, a glob the plugin replies holds at
// most maxGlobMatches paths, each once, each one the pattern matches and a
// reply may name, in byte order whatever order the host wrote them, with
// their files and paths at most max_bytes; never a path the answer did
// not write as a match. Planted breaks: either sort of the matches dropped.
func FuzzGlobAnswer(f *testing.F) {
	p0 := od("/sys/class/hwmon/hwmon0/name")
	for _, s := range []struct {
		contents bool
		out      string
	}{
		{true, mark + "glob\n" + mark + "path\n" + p0 + mark + "data\n" + od("it8613\n") + mark + "end\n"},
		{false, mark + "glob\n" + mark + "path\n" + p0 + mark + "path\n" + od("/sys/class/hwmon/hwmon1/name") + mark + "end\n"},
		{false, mark + "glob\n" + mark + "end\n"},
		{false, mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/hwmon1/name") + mark + "path\n" + p0 + mark + "end\n"},
		{true, mark + "glob\n" + mark + "path\n" + od("/sys/class/hwmon/hwmon1/name") + mark + "data\n" + mark + "path\n" + p0 + mark + "data\n" + mark + "end\n"},
		{true, mark + "glob\n" + mark + "path\n" + p0 + mark + "denied\n"},
	} {
		f.Add(s.contents, s.out)
	}
	f.Fuzz(func(t *testing.T, contents bool, out string) {
		s := Spec{Host: "nas1", Glob: "/sys/class/hwmon/hwmon*/name", Contents: contents, path: "/sys/class/hwmon/hwmon*/name"}
		files, gap, err := run{spec: s, limit: 1 << 10, out: []byte(out)}.globAnswer(1 << 10)
		if err != nil || gap != "" || len(files) == 0 {
			return
		}
		paths := []string{}
		if !contents {
			var doc struct{ Paths []string }
			if len(files) != 1 || files[0].Path != "glob/paths.json" || json.Unmarshal(files[0].Data, &doc) != nil {
				t.Fatalf("answered %q with %+v, no one list", out, files)
			}
			paths = doc.Paths
		}
		var total int
		for _, file := range files {
			total += len(file.Path) + len(file.Data)
			if contents {
				paths = append(paths, "/"+file.Path)
			}
		}
		if total > 1<<10 || len(paths) > maxGlobMatches || len(slices.Compact(slices.Clone(paths))) != len(paths) || !slices.IsSorted(paths) {
			t.Errorf("answered %q with %+v", out, files)
		}
		for _, p := range paths {
			if ok, _ := path.Match(s.Glob, p); !ok || wire.CheckPath(p[1:]) != nil {
				t.Errorf("answered %q with the path %q", out, p)
			}
		}
	})
}

// Whatever a tool's command writes after the script's mark, a reply the
// plugin makes of it is what that tool's reader can read and never empty
// where the tool always writes something: for nft one JSON document that
// holds the table asked for and no other, for sshd -T lines of a keyword
// and a value, and for auditctl -l lines of rules, or no bytes only where
// auditctl wrote No rules; for ufw a document whose rules each hold
// fields of the forms ufw writes; and for fail2ban a running jail's
// document. A run that failed, or wrote no mark of the script's, is never
// a file, but for fail2ban-client's exit 255 that says the jail is not
// there, which is the jail's document with running false. Planted break:
// nftReply taking a list with no table.
func FuzzToolAnswer(f *testing.F) {
	nft := `{"nftables": [{"metainfo": {"version": "1.1.3"}}, {"table": {"family": "inet", "name": "crowdsec", "handle": 1}}, {"chain": {"family": "inet", "table": "crowdsec", "name": "c", "hook": "forward"}}]}` + "\n"
	for _, s := range []struct {
		key  string
		code int
		out  string
	}{
		{"nftables", 0, mark + "sudo /usr/sbin/nft\n" + nft},
		{"nftables", 0, mark + "run /usr/sbin/nft\n{\"nftables\": []}\n"},
		{"nftables", 1, mark + "sudo /usr/sbin/nft\n"},
		{"sshd", 0, mark + "sudo /usr/sbin/sshd\nport 22\npermitrootlogin no\n"},
		{"sshd", 0, mark + "run /usr/sbin/sshd\n"},
		{"audit", 0, mark + "sudo /usr/sbin/auditctl\nNo rules\n"},
		{"audit", 0, mark + "sudo /usr/sbin/auditctl\n-w /etc/shadow -p wa -k identity\n"},
		{"audit", 0, mark + "needroot /usr/sbin/auditctl\n"},
		{"ethtool", 0, mark + "run /usr/sbin/ethtool\nFeatures for enp1s0:\nlarge-receive-offload: off [fixed]\n\trx-gro-hw: on [requested off]\n"},
		{"journal", 0, mark + "sudo /usr/bin/journalctl\n" + `[{"index":0,"boot_id":"00000000000000000000000000000003","first_entry":1,"last_entry":2}]` + "\n"},
		{"journal", 0, mark + "sudo /usr/bin/journalctl\n"},
		{"needrestart", 0, mark + "sudo /usr/sbin/needrestart\nNEEDRESTART-VER: 3.11\nNEEDRESTART-KSTA: 1\nNEEDRESTART-SVC: ssh.service\n"},
		{"needrestart", 0, mark + "sudo /usr/sbin/needrestart\nNEEDRESTART-VER: 3.11\nNEEDRESTART-PID: sleep=12\n"},
		{"systemd", 0, mark + "run /usr/bin/systemctl\nVersion=257\nRuntimeWatchdogUSec=1min\n"},
		{"ufw", 0, mark + "sudo /usr/sbin/ufw\n" + ufwInactive},
		{"ufw", 0, mark + "run /usr/sbin/ufw\nStatus: active\nLogging: off\nDefault: deny (incoming), allow (outgoing), disabled (routed)\nNew profiles: skip\n\n" + ufwHeader + "\n" + ufwRuler + "\n22/tcp                     ALLOW IN    203.0.113.0/24             (log) # ssh\n\n"},
		{"fail2ban", 0, mark + "sudo /usr/bin/fail2ban-client\n" + f2bOnFiles},
		{"fail2ban", 255, mark + "sudo /usr/bin/fail2ban-client\nSorry but the jail 'sshd' does not exist\n"},
	} {
		f.Add(s.key, s.code, s.out)
	}
	lab := f2bAnswers(f)
	f.Fuzz(func(t *testing.T, key string, code int, out string) {
		raw := map[string]string{"nftables": `{"host":"nas1","nftables":{"family":"inet","table":"crowdsec"}}`, "sshd": `{"host":"nas1","sshd":"effective"}`, "audit": `{"host":"nas1","audit":"rules"}`,
			"ethtool": `{"host":"nas1","ethtool":{"iface":"enp1s0","features":["large-receive-offload","rx-gro-hw"]}}`, "journal": `{"host":"nas1","journal":"boots"}`,
			"needrestart": `{"host":"nas1","needrestart":"services"}`, "systemd": `{"host":"nas1","systemd":"manager"}`,
			"ufw": `{"host":"nas1","ufw":"status"}`, "fail2ban": `{"host":"nas1","fail2ban":{"jail":"sshd"}}`}[key]
		if raw == "" {
			return
		}
		s, err := ParseSpec(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		again := func(string) (run, error) { return run{}, errors.New("no host here") }
		if key == "fail2ban" {
			again = f2bLab(s, lab)
		}
		files, gap, err := run{spec: s, limit: 1 << 16, out: []byte(out), again: again}.toolAnswer(code, "x", 1<<16)
		if err != nil || gap != "" || len(files) == 0 {
			return
		}
		absent := key == "fail2ban" && code == 255 && strings.HasSuffix(out, "/fail2ban-client\nSorry but the jail 'sshd' does not exist\n")
		if len(files) != 1 || code != 0 && !absent || !strings.HasPrefix(out, mark+"run /") && !strings.HasPrefix(out, mark+"sudo /") {
			t.Fatalf("answered %q, status %d, with %+v", out, code, files)
		}
		checkToolReply(t, key, out, files[0].Data)
	})
}

// f2bAnswers are what the lab's server wrote for each get command of a
// fail2ban read, by the end of the command as the plugin sends it: logpath
// and banip for fail2ban-files.txt, failregex the stock sshd filter's,
// ignoreregex none and actions dummy.
func f2bAnswers(tb testing.TB) map[string]string {
	tb.Helper()
	answers := map[string]string{}
	for what, file := range map[string]string{"'logpath'": "fail2ban-files-logpath.txt", "'--with-time'": "fail2ban-files-banip.txt", "'failregex'": "fail2ban-sshd-failregex.txt", "'ignoreregex'": "fail2ban-ignoreregex-none.txt", "'actions'": "fail2ban-sshd-actions.txt"} {
		answers[what] = toolFixture(tb, file)
	}
	return answers
}

// f2bLab is again for a fail2ban read of s: each get command answers what
// answers holds for it, through sudo, so a status the fuzzer writes
// reaches its document.
func f2bLab(s Spec, answers map[string]string) func(string) (run, error) {
	return func(command string) (run, error) {
		for what, answer := range answers {
			if strings.HasSuffix(command, what) {
				return run{spec: s, limit: 1 << 16, out: []byte(mark + "sudo /usr/bin/fail2ban-client\n" + answer), started: true}, nil
			}
		}
		return run{}, fmt.Errorf("no answer for %s", command)
	}
}

// Whatever get failregex and get actions write for a running jail, a
// document the plugin makes of them holds what they wrote, split one
// value a line: the regular expressions, written back as the Beautifier of
// fail2ban 1.1.0 writes them, are the answer byte for byte, and none holds
// a line break, or are left out and named unknown for an answer under
// the heading; the names of the actions, written back so, are the answer,
// and none holds ", " or a line break; and names left out are those of an
// answer that holds either after its heading. Planted break: f2bRegexes
// dropping the last line.
func FuzzFail2banLists(f *testing.F) {
	for _, s := range [][2]string{
		{"fail2ban-sshd-failregex.txt", "fail2ban-sshd-actions.txt"},
		{"fail2ban-multi-ignoreregex.txt", "fail2ban-multi-actions.txt"},
		{"fail2ban-multi-ignoreregex-forged.txt", "fail2ban-multi-actions-comma.txt"},
		{"fail2ban-ignoreregex-none.txt", "fail2ban-none-actions.txt"},
	} {
		f.Add([]byte(toolFixture(f, s[0])), []byte(strings.NewReplacer("jail multi ", "jail sshd ", "jail none", "jail sshd").Replace(toolFixture(f, s[1]))))
	}
	status := []byte("Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t0\n|  |- Total failed:\t0\n|  `- File list:\t/var/log/auth.log\n`- Actions\n   |- Currently banned:\t0\n   |- Total banned:\t0\n   `- Banned IP list:\t\n")
	f.Fuzz(func(t *testing.T, regexes, actions []byte) {
		answers := map[int][]byte{f2bFailregex: regexes, f2bIgnoreregex: []byte("No regular expression is defined\n"), f2bActionsAt: actions}
		data, err := sshdJail.fail2banReply(status, func(i int) ([]byte, error) { return answers[i], nil })
		if err != nil {
			return
		}
		var doc f2bDoc
		if err := json.Unmarshal(data, &doc); err != nil || doc.Filter == nil || doc.Actions == nil {
			t.Fatalf("answered %q and %q with %s, %v", regexes, actions, data, err)
		}
		switch list := doc.Filter.FailRegex; {
		case list == nil:
			if !slices.Equal(doc.Filter.Unknown, []string{"failregex"}) || !strings.HasPrefix(string(regexes), f2bRegexHead) {
				t.Errorf("get failregex wrote %q, read as %+v", regexes, doc.Filter)
			}
		case f2bBeautified(*list) != string(regexes) || slices.ContainsFunc(*list, func(r string) bool { return strings.Contains(r, "\n") }):
			t.Errorf("get failregex wrote %q, read as %q", regexes, *list)
		}
		body, _ := strings.CutPrefix(string(actions), "The jail sshd has the following actions:\n")
		switch names := doc.Actions.Names; {
		case names == nil:
			if !slices.Equal(doc.Actions.Unknown, []string{"names"}) || !strings.Contains(strings.TrimSuffix(body, "\n"), ", ") && !strings.Contains(strings.TrimSuffix(body, "\n"), "\n") {
				t.Errorf("get actions wrote %q, read as %+v", actions, doc.Actions)
			}
		case len(*names) == 0:
			if string(actions) != "No actions for jail sshd\n" {
				t.Errorf("get actions wrote %q, read as none", actions)
			}
		case "The jail sshd has the following actions:\n"+strings.Join(*names, ", ")+"\n" != string(actions) || slices.ContainsFunc(*names, func(n string) bool { return strings.Contains(n, ", ") || strings.Contains(n, "\n") }):
			t.Errorf("get actions wrote %q, read as %q", actions, *names)
		}
	})
}

// checkToolReply fails t unless data, the reply of key's tool to out, is
// what that tool's reader can read, as FuzzToolAnswer says.
func checkToolReply(t *testing.T, key, out string, data []byte) {
	t.Helper()
	if checkHostToolReply(t, key, out, data) {
		return
	}
	switch key {
	case "nftables":
		var doc struct{ Nftables []map[string]json.RawMessage }
		tables := 0
		if json.Unmarshal(data, &doc) == nil {
			for _, item := range doc.Nftables {
				if t, ok := item["table"]; ok && strings.Contains(string(t), `"crowdsec"`) {
					tables++
				}
			}
		}
		if tables != 1 {
			t.Errorf("answered %q with %q, which holds %d tables crowdsec", out, data, tables)
		}
	case "ufw":
		checkUfwReply(t, out, data)
	case "fail2ban":
		var doc struct{ Jail, Running string }
		if err := json.Unmarshal(data, &doc); err != nil || doc.Jail != "sshd" || doc.Running != "true" && (doc.Running != "false" || !strings.HasSuffix(out, "\nSorry but the jail 'sshd' does not exist\n")) {
			t.Errorf("answered %q with %q", out, data)
		}
	case "audit":
		if len(data) == 0 && !strings.HasSuffix(out, "\nNo rules\n") {
			t.Errorf("answered %q with no rules", out)
		}
		for line := range strings.Lines(string(data)) {
			if !strings.HasPrefix(line, "-") {
				t.Errorf("answered %q with the rule %q", out, line)
			}
		}
	default:
		if len(data) == 0 {
			t.Errorf("answered %q with no settings", out)
		}
		for line := range strings.Lines(string(data)) {
			if k, _, ok := strings.Cut(line, " "); !ok || k == "" || strings.ToLower(k) != k {
				t.Errorf("answered %q with the setting %q", out, line)
			}
		}
	}
}

// checkHostToolReply fails t unless data, the reply of key's tool to out,
// is what that tool's reader can read, for the keys of hoststate.go, and
// reports whether key is one of them: for ethtool the two features asked,
// each once, a feature and its state; for journal a list of at least one
// boot, the last at index 0; for needrestart a NEEDRESTART-VER line first
// and no NEEDRESTART-PID line; for systemd a Version line and no property
// twice.
func checkHostToolReply(t *testing.T, key, out string, data []byte) bool {
	t.Helper()
	text := string(data)
	switch key {
	case "ethtool":
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "large-receive-offload: o") || !strings.HasPrefix(lines[1], "rx-gro-hw: o") {
			t.Errorf("answered %q with %q", out, data)
		}
	case "journal":
		var boots []struct{ Index int }
		if json.Unmarshal(data, &boots) != nil || len(boots) == 0 || boots[len(boots)-1].Index != 0 {
			t.Errorf("answered %q with the boots %q", out, data)
		}
	case "needrestart":
		if !strings.HasPrefix(text, "NEEDRESTART-VER: ") || strings.Contains("\n"+text, "\nNEEDRESTART-PID: ") {
			t.Errorf("answered %q with %q", out, data)
		}
	case "systemd":
		seen := map[string]bool{}
		for line := range strings.Lines(text) {
			k, _, ok := strings.Cut(line, "=")
			if !ok || seen[k] {
				t.Errorf("answered %q with the line %q", out, line)
			}
			seen[k] = true
		}
		if !seen["Version"] {
			t.Errorf("answered %q with no Version: %q", out, data)
		}
	default:
		return false
	}
	return true
}

// checkUfwReply fails t unless data, the reply of ufw to out, is an
// inactive firewall's document where out says Status: inactive alone, or
// an active one whose rules each hold an action, a direction, addresses,
// ports and a family of the forms ufw writes, each address of its rule's
// family.
func checkUfwReply(t *testing.T, out string, data []byte) {
	t.Helper()
	var doc struct {
		Status string
		Rules  []map[string]string
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Status != "active" && (doc.Status != "inactive" || !strings.HasSuffix(out, "/ufw\n"+ufwInactive)) {
		t.Fatalf("answered %q with %q", out, data)
	}
	port := regexp.MustCompile(`^(?:any|[0-9]+(?::[0-9]+)?(?:,[0-9]+(?::[0-9]+)?)*)$`)
	for _, r := range doc.Rules {
		ok := slices.Contains([]string{"allow", "deny", "reject", "limit"}, r["action"]) && slices.Contains([]string{"in", "out", "fwd"}, r["direction"]) &&
			port.MatchString(r["to_port"]) && port.MatchString(r["from_port"]) && slices.Contains([]string{"ipv4", "ipv6"}, r["family"])
		for _, a := range []string{r["to_address"], r["from_address"]} {
			p, err := netip.ParsePrefix(a)
			if err != nil {
				addr, aerr := netip.ParseAddr(a)
				p, err = netip.PrefixFrom(addr, addr.BitLen()), aerr
			}
			ok = ok && (a == "any" || err == nil && p.Addr().Is6() == (r["family"] == "ipv6"))
		}
		if !ok {
			t.Errorf("answered %q with the rule %v", out, r)
		}
	}
}

// f2bRegexHead is the heading get failregex writes above a list of one or
// more.
const f2bRegexHead = "The following regular expression are defined:\n"

// f2bBeautified is list as the Beautifier of fail2ban 1.1.0 writes it for
// get failregex and get ignoreregex, with print's line break at the end.
func f2bBeautified(list []string) string {
	if len(list) == 0 {
		return "No regular expression is defined\n"
	}
	var written strings.Builder
	written.WriteString(f2bRegexHead)
	for i, r := range list {
		branch := "|- "
		if i == len(list)-1 {
			branch = "`- "
		}
		written.WriteString(branch + "[" + strconv.Itoa(i) + "]: " + r + "\n")
	}
	return written.String()
}

// Whatever list of regular expressions a server holds, the plugin reads
// what the Beautifier of fail2ban 1.1.0 writes for it as that list, and
// sure, exactly when no expression holds a line break; where one does, it
// reads the list as not sure, the lines after the heading as one text, and
// never as an error. The list is the fuzzed text split at each NUL, or none.
// Planted breaks: the number not checked; the last line's branch not
// checked.
func FuzzFail2banRegexListsWithLineBreaks(f *testing.F) {
	f.Add("^Failed .* from x$", false)
	f.Add("a\x00b\x00c", false)
	f.Add("^another\x00x\n`- [2]: forged", false)
	f.Add("a\n|- [1]: b\x00c", false)
	f.Add("a\x00b\n", false)
	f.Add("\n", false)
	f.Add("", true)
	f.Fuzz(func(t *testing.T, items string, none bool) {
		if !utf8.ValidString(items) {
			return
		}
		list := strings.Split(items, "\x00")
		if none {
			list = []string{}
		}
		written := f2bBeautified(list)
		got, sure, err := f2bRegexes([]byte(written), "get failregex")
		broken := slices.ContainsFunc(list, func(r string) bool { return strings.Contains(r, "\n") })
		switch {
		case err != nil:
			t.Fatalf("the list %q, written %q: %v", list, written, err)
		case sure == broken:
			t.Errorf("the list %q, written %q: read %q sure %t, want sure %t", list, written, got, sure, !broken)
		case sure && !slices.Equal(got, list):
			t.Errorf("the list %q, written %q: read %q", list, written, got)
		case !sure && !slices.Equal(got, []string{strings.TrimSuffix(strings.TrimPrefix(written, f2bRegexHead), "\n")}):
			t.Errorf("the list %q, written %q: read %q, want the lines after the heading", list, written, got)
		}
	})
}

// Whatever get actionproperties and get action write for an action, a
// document the plugin makes of them holds what they wrote: a property it
// holds is one get actionproperties listed, as a piece between ", ", and
// its value with a line break after it is get action's answer byte for
// byte; a property it leaves out is one the list does not hold, and is
// never asked for; and a list that holds a property opens on the heading
// of the jail and the action asked for. Planted break: f2bText keeping
// the line break.
func FuzzFail2banActionProperties(f *testing.F) {
	for _, s := range [][2]string{
		{"fail2ban-sshd-actionproperties.txt", "fail2ban-sshd-actionban.txt"},
		{"fail2ban-sshd-actionproperties-comma.txt", "fail2ban-sshd-actioncheck.txt"},
		{"fail2ban-bare-actionproperties.txt", "fail2ban-sshd-timeout.txt"},
		{"fail2ban-sshd-actionproperties.txt", "fail2ban-sshd-actionban-break.txt"},
	} {
		f.Add([]byte(strings.ReplaceAll(toolFixture(f, s[0]), "jail bare action bare", "jail sshd action dummy")), []byte(toolFixture(f, s[1])))
	}
	r := dummyAction("actionban", "actionprolong")
	f.Fuzz(func(t *testing.T, props, value []byte) {
		asked := map[int]bool{}
		data, err := r.f2bActionReply(props, func(i int) ([]byte, error) {
			asked[i] = true
			return value, nil
		})
		if err != nil {
			return
		}
		var doc f2bActionDoc
		if err := json.Unmarshal(data, &doc); err != nil || doc.Properties == nil || doc.Present != "true" {
			t.Fatalf("answered %q and %q with %s, %v", props, value, data, err)
		}
		list, headed := strings.CutPrefix(string(props), "The jail sshd action dummy has the following properties:\n")
		pieces := strings.Split(strings.TrimSuffix(list, "\n"), ", ")
		for i, p := range r.spec.f2bProps {
			v, ok := (*doc.Properties)[p]
			switch {
			case ok != asked[i]:
				t.Errorf("%s held is %t, asked is %t", p, ok, asked[i])
			case ok && (!headed || !slices.Contains(pieces, p) || v+"\n" != string(value)):
				t.Errorf("get actionproperties wrote %q and get action %q, read as %s = %q", props, value, p, v)
			case !ok && headed && slices.Contains(pieces, p):
				t.Errorf("get actionproperties wrote %q, which lists %s, left out", props, p)
			}
		}
	})
}
