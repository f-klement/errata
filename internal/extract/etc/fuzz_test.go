package etc

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// lineDialects are the dialects whose reader reads any file, every one but
// apt, which refuses a file apt refuses and has FuzzApt of its own.
var lineDialects = slices.DeleteFunc(slices.Clone(dialects), func(d *dialect) bool { return d == aptDialect })

// Every dialect's reader of lineDialects reads any file into entries in file order, each
// at a line inside the file that holds its keyword, with a value that holds
// no line end. A value is a part of its line, in lower case for limits,
// which lowers it, and where chrony folds white space, each of its words is; modprobe, whose \ joins lines, is held to
// the lines and the line ends alone. sshd and ssh read a line to its LF,
// and drop quotes and escapes (checkOpenSSHEntry). A read stops on no file
// but one past its work budget, and for sshd and ssh one the tool refuses.
func FuzzEtc(f *testing.F) {
	f.Add("Port=22 #c\nMatch User git\n  X \"a #b\"\r\nHost=*\rInclude a b\n", uint8(0))
	f.Add("Subsystem s 'a\"b' \"c d\" e\\f #x\nForceCommand x # y\n", uint8(0))
	f.Add("ProxyJump = a b\nProxyCommand==x # c\n", uint8(1))
	f.Add("net/ipv4/ip_forward = 1\n -a.b=c=d\n;x\nnoequals\r\n", uint8(2))
	f.Add("nameserver 1.1.1.1#x\ndomain a b\nsearch\ta  b \n", uint8(3))
	f.Add("* soft nofile 1 # c\n@a\t-\tnproc 2\n", uint8(4))
	f.Add("/var/log/a {\n postrotate\n  x\n endscript\n rotate 1\n}\ncompress\n", uint8(5))
	f.Add("hosts: files dns # c\n:x\n", uint8(6))
	f.Add("options snd-x a=1 \\\n b=2\\\r#c\\\nblacklist", uint8(7))
	f.Add("\\\n0", uint8(7))   // a line joined to a \ alone (FuzzEtc, first run)
	f.Add("0 0 0 H", uint8(4)) // a value limits lowers (the gate on 6320dfc2)
	f.Add("Pool  a \t iburst\n%x\nconfdir /etc/chrony/conf.d\n", uint8(8))
	f.Add("server a # c\nincludefile x\n", uint8(9))
	f.Fuzz(func(t *testing.T, data string, which uint8) {
		d := lineDialects[int(which)%len(lineDialects)]
		raw := []byte(data)
		last := core.LastLine(raw)
		prev := 0
		m := core.NewMeter(len(raw))
		err := d.read(raw, m, func(e *entry) error {
			if e.line < 1 || e.line > last || e.line < prev {
				t.Fatalf("%s: an entry at line %d, after line %d, in a file of %d lines", d.name, e.line, prev, last)
			}
			prev = e.line
			checkFuzzEntry(t, d, raw, e)
			return nil
		})
		if err != nil && !errors.Is(err, core.ErrWork) && !refusedByOpenSSH(d, err) {
			t.Fatalf("%s: %v", d.name, err)
		}
	})
}

// checkFuzzEntry holds an entry of raw, read in d, to FuzzEtc's rules for
// its key and value.
func checkFuzzEntry(t *testing.T, d *dialect, raw []byte, e *entry) {
	t.Helper()
	if bytes.ContainsAny(e.value, "\r\n") {
		t.Fatalf("%s: the value %q at line %d holds a line end", d.name, e.value, e.line)
	}
	switch {
	case d == modprobeDialect:
		return // a \ joins lines, so the directive's words may be on the lines after
	case isOpenSSH(d):
		checkOpenSSHEntry(t, d, raw, e)
		return
	}
	line := extracttest.RawLine(raw, e.line)
	if d != sysctlDialect && !strings.Contains(strings.ToLower(line), strings.ToLower(string(e.key))) {
		t.Fatalf("%s: line %d is %q, which does not hold the key %q", d.name, e.line, line, e.key)
	}
	parts := [][]byte{e.value}
	switch d {
	case chronyDialect:
		parts = bytes.Fields(e.value)
	case limitsDialect:
		line = string(lower(nil, []byte(line))) // pam_limits lowers the type, the item and the value, ASCII only
	}
	for _, p := range parts {
		if !strings.Contains(line, string(p)) {
			t.Fatalf("%s: line %d is %q, which does not hold the value %q", d.name, e.line, line, p)
		}
	}
}

// apt's reader reads any file into entries in statement order, each at a
// line inside the file, with a value that holds no line end but one a %0A
// or %0D writes, and whose first byte, when it is not white space, is on
// that line as written or as apt reads a word, %XX as its byte and quotes
// dropped (unquote). Or it refuses the file at a line inside it, or stops
// past its work budget.
func FuzzApt(f *testing.F) {
	f.Add("Unattended-Upgrade::Automatic-Reboot \"false\";\nUnattended-Upgrade {\n  Origins-Pattern { \"o=${distro_id}\"; \"b\"; };\n};\n")
	f.Add("#clear A::B;\n#include /etc/apt/x;\nA \"x//y\" // c\n/* a\n b */ A::B:: z%20y; # c\n")
	f.Add("A \"a\"\n  \"b\";\r\nT::A:: { \"a\"; };\nU [a b]x;\n#x-apt-configure-index \"/f\";\n")
	f.Add("A { B \"x\";\n")
	f.Add("}\n/*")
	at := regexp.MustCompile(`^line (\d+): `)
	f.Fuzz(func(t *testing.T, data string) {
		raw := []byte(data)
		last := core.LastLine(raw)
		prev := 0
		err := aptDialect.read(raw, core.NewMeter(len(raw)), func(e *entry) error {
			if e.line < 1 || e.line > last || e.line < prev {
				t.Fatalf("an entry at line %d, after line %d, in a file of %d lines", e.line, prev, last)
			}
			prev = e.line
			checkFuzzApt(t, raw, e)
			return nil
		})
		if err == nil || errors.Is(err, core.ErrWork) {
			return
		}
		m := at.FindStringSubmatch(err.Error())
		if m == nil {
			t.Fatalf("a refusal that names no line: %v", err)
		}
		if n, _ := strconv.Atoi(m[1]); n < 1 || n > last {
			t.Fatalf("a refusal at line %d of a file of %d lines: %v", n, last, err)
		}
	})
}

// checkFuzzApt holds an entry of raw to FuzzApt's rules for its value. A
// line end in the value is one an unquoted %0A or %0D writes, which apt
// reads as that byte (the seat-check's fuzz found "%0A;"). The
// line is read as apt reads it, its tabs as eight spaces and its /* */
// comments dropped, and as apt reads a word, so a %XX the value reads as
// its byte, or one a comment splits, is found; a #clear's name is folded,
// so the line and the value are compared in lower case.
func checkFuzzApt(t *testing.T, raw []byte, e *entry) {
	t.Helper()
	line := []byte(strings.ReplaceAll(extracttest.RawLine(raw, e.line), "\t", "        "))
	if bytes.ContainsAny(e.value, "\r\n") && !bytes.Contains(lower(nil, line), []byte("%0")) {
		t.Fatalf("the value %q at line %d holds a line end that no %%0A or %%0D on the line writes", e.value, e.line)
	}
	if len(e.value) == 0 || cSpace(e.value[0]) {
		return
	}
	var r aptReader
	r.dropBlockComments(e.line, line)
	first := lower(nil, e.value[:1])
	for _, read := range [][]byte{line, unquote(line, nil), r.frag, unquote(r.frag, nil)} {
		if bytes.Contains(lower(nil, read), first) {
			return
		}
	}
	t.Fatalf("line %d is %q, which does not hold the start of the value %q", e.line, line, e.value)
}

func isOpenSSH(d *dialect) bool { return d == sshdDialect || d == sshDialect }

// refusedByOpenSSH reports a read of d that stopped on a line sshd or ssh
// refuses (sshRefusal).
func refusedByOpenSSH(d *dialect, err error) bool {
	var refused sshRefusal
	return isOpenSSH(d) && errors.As(err, &refused)
}

// checkOpenSSHEntry holds an entry of raw, read in sshd or ssh, to the line
// OpenSSH reads, which runs from LF to LF and holds errata's line e.line:
// the line, its double quotes dropped, holds the key, and its bytes hold
// the value's, but its spaces, in order, as the words keep their bytes and
// drop only quotes and escapes, and sshd's Subsystem writes some back. A
// header has no value: its block is the words written again
// (assembleWords).
func checkOpenSSHEntry(t *testing.T, d *dialect, raw []byte, e *entry) {
	t.Helper()
	off := 0
	for range e.line - 1 {
		off = core.NextLine(raw, off)
	}
	start := bytes.LastIndexByte(raw[:off], '\n') + 1
	end := len(raw)
	if i := bytes.IndexByte(raw[off:], '\n'); i >= 0 {
		end = off + i
	}
	line := string(raw[start:end])
	if !strings.Contains(string(lower(nil, []byte(strings.ReplaceAll(line, `"`, "")))), string(e.key)) { // ASCII only, as the reader lowers: strings.ToLower rewrites bytes that are not UTF-8
		t.Fatalf("%s: the line at %d is %q, which does not hold the key %q", d.name, e.line, line, e.key)
	}
	rest := line
	value := strings.ReplaceAll(string(e.value), " ", "")
	if string(e.key) == "subsystem" && d == sshdDialect {
		// argv_assemble writes quotes and escapes of its own.
		value = strings.NewReplacer(`"`, "", `\`, "").Replace(value)
	}
	for _, c := range []byte(value) {
		i := strings.IndexByte(rest, c)
		if i < 0 {
			t.Fatalf("%s: the line at %d is %q, which does not hold the value %q", d.name, e.line, line, e.value)
		}
		rest = rest[i+1:]
	}
}
