package rsyslog

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The byte classes errata's readers take hold at each edge of their
// ranges. Planted break: isHex taking g.
func TestByteClassesAtTheirEdges(t *testing.T) {
	cases := []struct {
		name string
		f    func(byte) bool
		in   string
		out  string
	}{
		{"alnum", isAlnum, "09azAZ", "/:@[`{"},
		{"hex", isHex, "09afAF", "/:`g@G"},
		{"octal", isOctal, "07", "/8"},
		{"digit", isDigit, "09", "/:"},
	}
	for _, c := range cases {
		for i := range len(c.in) {
			if !c.f(c.in[i]) {
				t.Errorf("%s refuses %q", c.name, c.in[i])
			}
		}
		for i := range len(c.out) {
			if c.f(c.out[i]) {
				t.Errorf("%s takes %q", c.name, c.out[i])
			}
		}
	}
	for _, s := range []string{"0", "9", "auth"} {
		if !knownName(s, facNames) {
			t.Errorf("knownName refuses %q", s)
		}
	}
	for _, s := range []string{"/", ":", "", "x"} {
		if knownName(s, facNames) {
			t.Errorf("knownName takes %q", s)
		}
	}
}

// Escapes read as unescapeStr reads them, an octal escape below \400 and
// each its own byte. Planted break: an octal escape's digits read in
// another base.
func TestEscapesReadAsRsyslogdReadsThem(t *testing.T) {
	reads := map[string]string{
		`\101\x41`: "AA", `\377`: "\xff", `\x7f\x7F`: "\x7f\x7f", `a\nb\tc\\`: "a\nb\tc\\", `\a\$\?`: "\a$?",
		`\001x`: "\x01x", `\100`: "@", `\xaf`: "\xaf",
	}
	for in, want := range reads {
		if got, err := unescape(in); err != nil || got != want {
			t.Errorf("unescape(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`\400`, `\8`, `\v`, `\x0`, `\x00`, `\000`, `\/00`} {
		if got, err := unescape(in); err == nil {
			t.Errorf("unescape(%q) = %q, want a refusal", in, got)
		}
	}
	for c, want := range map[byte]byte{'0': 0, '9': 9, 'a': 10, 'f': 15, 'A': 10, 'F': 15} {
		if got := hexVal(c); got != want {
			t.Errorf("hexVal(%q) = %d, want %d", c, got, want)
		}
	}
}

// The value types of action() take what nvlstGetParams takes, at each
// bound. Planted break: a size taking a second suffix.
func TestValueTypesAtTheirBounds(t *testing.T) {
	takes := map[ptype][]string{
		pSize:     {"0", "9", "10k", "10E", "1", ""},
		pFileMode: {"0644", "0777", "00000", "07777"},
		pPositive: {"1", "010"},
		pNonNeg:   {"0", "07"},
		pInt:      {"-1", "0", "-0", "-07", "9223372036854775807"},
		pBinary:   {"on", "off"},
		pWord:     {"a", ""},
	}
	refuses := map[ptype][]string{
		pSize:     {"10kk", "k1", "/", ":", "10x", "1 "},
		pFileMode: {"644", "0844", "0684", "0648", "06448", "064444", "1644", "064"},
		pPositive: {"0", "-1", "0x1", "0X1"},
		pNonNeg:   {"-1"},
		pInt:      {"9223372036854775808", "-", "0x", "1.0", "08"},
		pBinary:   {"On", "yes", ""},
		pWord:     {"a b", "a\tb", " "},
	}
	for ty, vals := range takes {
		for _, v := range vals {
			if err := checkType(v, ty); err != nil {
				t.Errorf("type %d refuses %q: %v", ty, v, err)
			}
		}
	}
	for ty, vals := range refuses {
		for _, v := range vals {
			if err := checkType(v, ty); err == nil {
				t.Errorf("type %d takes %q", ty, v)
			}
		}
	}
}

// A module's own checks hold at their bounds. Planted break: ziplevel
// taking 11.
func TestModuleChecksAtTheirBounds(t *testing.T) {
	file := param("omfile", "file")
	act := func(params string) map[string]string {
		return withAction("action(type=\"omfwd\" target=\"h\" " + params + ")\n")
	}
	runRefused(t, []refusedCase{
		{"ziplevel 11", act(`ziplevel="11"`), file, "outside what the module takes, 0 to 10"},
		{"ziplevel -1", act(`ziplevel="-1"`), file, "outside what the module takes, 0 to 10"},
		{"verify depth 1", act(`streamdriver.TlsVerifyDepth="1"`), file, "2 to 2147483647"},
		{"delimiter 256", act(`tcp_framedelimiter="256"`), file, "to 255"},
		{"alias mode", act(`streamdriver.mode="1"`), file, "does not handle"},
		{"alias authmode", act(`streamdriver.authmode="anon"`), file, "does not handle"},
		{"send to all with tcp", act(`protocol="tcp" udp.sendtoall="on"`), file, "with protocol tcp"},
		{"address with tcp", act(`protocol="TCP" address="1.2.3.4"`), file, "with protocol tcp"},
		{"compression", act(`compression.mode="gzip"`), file, `"compression.mode" is "gzip"`},
		{"expired certs", act(`streamdriver.permitexpiredcerts="maybe"`), file, "permitexpiredcerts"},
		{"framing", act(`tcp_framing="none"`), file, "tcp_framing"},
		{"threads 33", withAction("module(load=\"imudp\" threads=\"33\")\n"), file, "1 to 32"},
		{"frame size", withAction("module(load=\"imtcp\" maxFrameSize=\"200000001\")\n"), file, "to 200000000"},
		{"imtcp depth", withAction("module(load=\"imtcp\" streamdriver.TlsVerifyDepth=\"1\")\n"), file, "2 to 2147483647"},
		{"deprecated", act(`maxerrormessages="3"`), file, "deprecated"},
		{"empty element", withAction("module(load=\"imudp\")\ninput(type=\"imudp\" port=[\"514\", \"\"])\n"), file, "empty element"},
		{"array of a string", act(`template=["a"]`), file, "takes a string"},
	})
	runReads(t, []readCase{
		{"bounds", act(`ziplevel="10" streamdriver.TlsVerifyDepth="2" tcp_framedelimiter="255" protocol="udp" address="1.2.3.4" udp.sendtoall="on"`), file, "etc/rsyslog.conf:2 /var/log/all [*.*]"},
		{"zero", act(`ziplevel="0" compression.mode="Single" streamdriver.permitexpiredcerts="WARN"`), file, "etc/rsyslog.conf:2 /var/log/all [*.*]"},
		{"module bounds", withAction("module(load=\"imudp\" threads=\"32\")\nmodule(load=\"imtcp\" maxFrameSize=\"200000000\" streamdriver.TlsVerifyDepth=\"2\")\n"), file, "etc/rsyslog.conf:3 /var/log/all [*.*]"},
	})
}

// A $ directive's name, a template's name and a line hold at the lengths
// rsyslogd reads. Planted break: a line of 10239 bytes refused.
func TestLengthsAtTheirBounds(t *testing.T) {
	file := param("omfile", "file")
	name63 := strings.Repeat("a", 63)
	tpl127 := strings.Repeat("t", 127)
	long := "*.* /var/log/" + strings.Repeat("x", maxLine-len("*.* /var/log/")-1) + "\n"
	runRefused(t, []refusedCase{
		{"directive of 63", withAction("$" + name63 + "\n"), file, "knows no directive"},
		{"template of 128", withAction("$template " + tpl127 + "t,\"x\"\n"), file, "longer than the 127 bytes"},
		{"line of 10240", conf(long[:len(long)-1] + "y\n"), file, "line 1: is 10240 bytes long"},
		{"second line too long", conf("*.* /a\n" + long[:len(long)-1] + "y\n"), file, "line 2: is 10240 bytes long"},
		{"CR at the end", conf("*.* /a\n*.* /b\r"), file, "line 2: holds a CR before no LF"},
		{"CR after a CRLF", conf("*.* /a\r\n\r*.* /b\n"), file, "line 2: holds a CR before no LF"},
		{"NUL on line 3", conf("*.* /a\n\n*.* /b\x00\n"), file, "line 3: holds a NUL byte"},
	})
	runReads(t, []readCase{
		{"template of 127", withAction("$template " + tpl127 + ",\"x\"\n*.* /var/log/t;" + tpl127 + "\n"), file, "etc/rsyslog.conf:2 /var/log/t [*.*] | etc/rsyslog.conf:3 /var/log/all [*.*]"},
		{"line of 10239", conf(long), file, "etc/rsyslog.conf:1 " + strings.TrimSuffix(long[4:], "\n") + " [*.*]"},
		{"CRLFs", conf("*.* /a\r\n*.* \\\r\n  /b\r\n"), file, "etc/rsyslog.conf:1 /a [*.*] | etc/rsyslog.conf:2 /b [*.*]"},
	})
}

// clipText cuts a text past 40 bytes for a message. Planted break: a text
// of 40 bytes cut.
func TestClipText(t *testing.T) {
	s40 := strings.Repeat("a", 40)
	if got := clipText(s40); got != s40 {
		t.Errorf("clipText cut %q to %q", s40, got)
	}
	if got := clipText(s40 + "b"); got != s40+"..." {
		t.Errorf("clipText(%q) = %q", s40+"b", got)
	}
}

// A comparison of a facility or a severity with a constant names one,
// within its range, and no other comparison or operand is held to it; a
// comparison's right side is the operand up to an operator that binds
// looser. Planted break: a comparison's right side read as all that
// follows.
func TestFacilityComparisons(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"severity 8", withAction("if $syslogseverity == 8 then /var/log/x\n"), file, "out of 0 to 7"},
		{"facility 25", withAction("if $syslogfacility >= 25 then /var/log/x\n"), file, "out of 0 to 24"},
		{"before and", withAction("if $syslogfacility == 99 and $msg contains 'x' then /var/log/x\n"), file, "out of 0 to 24"},
		{"not equal", withAction("if $syslogseverity-text != 'loud' then /var/log/x\n"), file, "names none"},
		{"diamond", withAction("if $syslogfacility-text <> 'nope' then /var/log/x\n"), file, "names none"},
	})
	runReads(t, []readCase{
		{"in range", withAction("if $syslogseverity == 7 or $syslogseverity == 0 or $syslogfacility < 24 or $syslogseverity-text < 'x' or $syslogseverity == 1 + 99 or $syslogfacility contains 99 or 99 == $syslogfacility or $syslogseverity-text == `echo x` or $syslogfacility-text == 'local7' or not $msg == 'x' then /var/log/x\n"), file,
			"etc/rsyslog.conf:1 /var/log/x [if $syslogseverity == 7 or $syslogseverity == 0 or $syslogfacility < 24 or $syslogseverity-text < 'x' or $syslogseverity == 1 + 99 or $syslogfacility contains 99 or 99 == $syslogfacility or $syslogseverity-text == `echo x` or $syslogfacility-text == 'local7' or not $msg == 'x'] | etc/rsyslog.conf:2 /var/log/all [*.*]"},
	})
}

// A function takes the count of arguments its table gives, the fewest and
// the most. Planted break: an argument not counted.
func TestFunctionArguments(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"too few", withAction("if substring($msg, 1) == 'x' then /var/log/x\n"), file, "takes 3 to 3 arguments, not 2"},
		{"too many", withAction("if wrap($msg, 'a', 'b', 'c') == 'x' then /var/log/x\n"), file, "takes 2 to 3 arguments, not 4"},
		{"fewest", withAction("if wrap($msg) == 'x' then /var/log/x\n"), file, "takes 2 to 3 arguments, not 1"},
	})
	runReads(t, []readCase{
		{"counts", withAction("if wrap($msg, 'a') == wrap($msg, 'a', 'b') and script_error() == 0 then /var/log/x\n"), file,
			"etc/rsyslog.conf:1 /var/log/x [if wrap($msg, 'a') == wrap($msg, 'a', 'b') and script_error() == 0] | etc/rsyslog.conf:2 /var/log/all [*.*]"},
	})
}

// The forms at the edges of the grammar read or are refused as grammar.y
// takes them: a foreach and a set missing a part, a block of no statement,
// a config that ends inside a statement or loads only a disabled action,
// a condition that runs on into the next file, an include on the line
// after $IncludeConfig. Planted break: a disabled action counted as one
// the config loads.
func TestGrammarEdges(t *testing.T) {
	file := param("omfile", "file")
	runRefused(t, []refusedCase{
		{"foreach of no (", withAction("foreach $!x in $!a) do /var/log/x\n"), file, "syntax error"},
		{"foreach of no in", withAction("foreach ($!x $!a) do /var/log/x\n"), file, "syntax error"},
		{"foreach of no list", withAction("foreach ($!x in ) do /var/log/x\n"), file, "syntax error"},
		{"foreach of no )", withAction("foreach ($!x in $!a do /var/log/x\n"), file, "syntax error"},
		{"foreach of no do", withAction("foreach ($!x in $!a) /var/log/x\n"), file, "syntax error"},
		{"set of no =", withAction("set $!x 'y';\n"), file, "syntax error"},
		{"set of no value", withAction("set $!x = ;\n"), file, "syntax error"},
		{"empty block", withAction("if $msg contains 'x' then {\n}\n"), file, "syntax error"},
		{"ends inside", conf("*.* /a\nif $msg contains 'x' then"), file, "the config ends inside a statement"},
		{"only disabled", conf("action(type=\"omfile\" file=\"/x\" config.enabled=\"off\")\n"), file, "loads no action"},
		{"none", conf("set $!x = 'y';\n"), file, "loads no action"},
		{"runs on into the next file", map[string]string{
			"etc/rsyslog.conf":     "$IncludeConfig /etc/rsyslog.d/a.conf\nthen /var/log/x\n",
			"etc/rsyslog.d/a.conf": "if $msg contains 'x'\n",
		}, file, "runs on into another file"},
		{"include of a file with a slash", map[string]string{
			"etc/rsyslog.conf":     "include(file=\"/etc/rsyslog.d/a.conf/\")\n*.* /b\n",
			"etc/rsyslog.d/a.conf": "*.* /a\n",
		}, file, "which the repository does not hold"},
		{"NUL first", conf("\x00*.* /a\n"), file, "line 1: holds a NUL byte"},
		{"CR first", conf("\r*.* /a\n"), file, "line 1: holds a CR before no LF"},
	})
	runReads(t, []readCase{
		{"set and unset", conf("set $!x = 'y';\nunset $!x;\nreset $.y = 1;\n*.* /a\n"), file, "etc/rsyslog.conf:4 /a [*.*]"},
		{"unary and brackets", conf("if -$!n == 1 or ($msg == 'x') then /a\n"), file, "etc/rsyslog.conf:1 /a [if -$!n == 1 or ($msg == 'x')]"},
		{"enabled in other forms", conf("action(type=\"omfile\" file=\"/x\" config.enabled=\"On\")\naction(type=\"omfile\" file=\"/y\" config.enabled=[\"on\"])\n*.* /a\naction(type=\"omfile\" file=\"/z\" config.enabled=\"on\")\n"), file, "etc/rsyslog.conf:3 /a [*.*] | etc/rsyslog.conf:4 /z"},
		{"path on the next line", map[string]string{
			"etc/rsyslog.conf":     "$IncludeConfig\n/etc/rsyslog.d/a.conf\n*.* /b\n",
			"etc/rsyslog.d/a.conf": "*.* /a\n",
		}, file, "etc/rsyslog.d/a.conf:1 /a [*.*] | etc/rsyslog.conf:3 /b [*.*]"},
		{"blank line ends a join", conf("*.* /a \\\n   \n*.* /b\n"), file, "etc/rsyslog.conf:1 /a [*.*] | etc/rsyslog.conf:3 /b [*.*]"},
		{"module template", conf("$template T2,=StdJSONFmt\n*.* /a;T2\n"), file, "etc/rsyslog.conf:2 /a [*.*]"},
		{"one template option", conf("template(name=\"t\" type=\"string\" string=\"x\" option.json=\"on\" option.sql=\"off\")\n*.* /a;t\n"), file, "etc/rsyslog.conf:2 /a [*.*]"},
	})
}

// The values held to the limit may reach it. Planted break: values
// refused at the limit.
func TestValuesUpToTheLimit(t *testing.T) {
	x, err := Build(param("omfile", "file"))
	if err != nil {
		t.Fatal(err)
	}
	e := x.(extractor)
	e.valueLimit = 3
	vs, err := e.Extract(t.Context(), extracttest.Tracked(t, conf("*.* /a\n*.* /b\n*.* /c\n")))
	if err != nil || len(vs) != 3 {
		t.Fatalf("read %d values, %v; want 3", len(vs), err)
	}
}
