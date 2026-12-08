package baremetal

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a spec holds, one ParseSpec accepts names a destination ssh
// cannot read as an option, and a clean absolute path whose every byte is
// one no shell reads as syntax, so the remote command holds no text of the
// config but the quoted path, or the quoted name of a package, which no
// - starts. Only a file named with sudo goes through sudo, and it reads
// the path file names.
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
		if !strings.HasPrefix(s.path, "/") || path.Clean(s.path) != s.path || strings.Contains(s.path, "..") {
			t.Errorf("ParseSpec(%s) reads %q, no clean absolute path", raw, s.path)
		}
		if i := strings.IndexFunc(s.path, func(r rune) bool { return !safe(r) }); i >= 0 {
			t.Errorf("ParseSpec(%s) reads %q, whose byte %d a shell may read as syntax", raw, s.path, i)
		}
		if (s.mode() == modeSudo) != (s.Sudo && s.File != "" && s.path == s.File) {
			t.Errorf("ParseSpec(%s) reads %q in mode %s", raw, s.path, s.mode())
		}
		if s.Sudo {
			grantsOnlyThePath(t, raw, s)
		}
		if command := s.asked(1, 1, "").command; s.Package != "" && (strings.HasPrefix(s.Package, "-") || command != "sh -c '"+packageScript+"' sh '"+s.Package+"' '"+dpkgFormat+"' '"+rpmFormat+"'") {
			t.Errorf("ParseSpec(%s) took the package %q, sent as %s", raw, s.Package, command)
		}
		if got, want := remoteCommand(s.mode(), s.path), "sh -c '"+script+"' sh '"+s.mode()+"' '"+s.path+"'"; got != want {
			t.Errorf("remoteCommand(%q) = %s, want %s", s.path, got, want)
		}
	})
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
	if !strings.HasPrefix(unitCommand(s.Unit, s.Properties), "sh -c '"+unitScript+"' sh '"+s.Unit+"' 'LoadState,ActiveState") {
		t.Errorf("unitCommand(%q, %q) = %s", s.Unit, s.Properties, unitCommand(s.Unit, s.Properties))
	}
	if strings.Contains(s.path, `\`) {
		t.Errorf("ParseSpec(%s) replies under %q, which holds a \\", raw, s.path)
	}
}

// Whatever an entry of a spec request holds, the plugin's result for it is
// one errata reads: exactly one of root and error, written so a strict
// decode takes it. An entry it takes is one ParseSpec takes; a stat is
// read by exists alone, and exists reads only a stat, a unit or a package,
// so no reader but exists meets the empty file stat replies, and exists
// never meets a read that a file the ssh user may not read would skip. Its
// root is its file exactly when it sets sudo, and [] otherwise.
func FuzzSpecs(f *testing.F) {
	for _, s := range []struct{ reader, object string }{
		{"exists", `{"host":"nas1","stat":"/etc/sudoers.d/x"}`},
		{"exists", `{"host":"nas1","file":"/etc/sudoers.d/x"}`},
		{"text", `{"host":"nas1","stat":"/etc/ssh/sshd_config"}`},
		{"regex", `{"host":"nas1","kernel":"cmdline"}`},
		{"", `{"host":"nas1","sysctl":"vm.swappiness"}`},
		{"ini", `{"host":"nas1","file":"/etc/shadow","sudo":true}`},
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
		if s.Stat != "" && reader != existsReader || reader == existsReader && s.Stat == "" && s.Unit == "" && s.Package == "" {
			t.Errorf("took %s under %q", object, reader)
		}
		if want := []string{}; s.Sudo && !slices.Equal(r.Root, []string{s.File}) || !s.Sudo && (r.Root == nil || !slices.Equal(r.Root, want)) {
			t.Errorf("took %s with root %q, want its file exactly when it sets sudo", object, r.Root)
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
