package webserver

import (
	"strings"
	"testing"
)

// A quoted nginx word loses the \ of \", \' and \\, takes \t, \r and \n
// as the character, and keeps a \ before anything else. Planted break:
// ngxEscapes taking n for a line end's r.
func TestNginxUnescapes(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`"a\"b"`, `a"b`},
		{`"a\'b"`, `a'b`},
		{`'a\\b'`, `a\b`},
		{`"a\tb"`, "a\tb"},
		{`"a\rb"`, "a\rb"},
		{`"a\nb"`, "a\nb"},
		{`"a\qb"`, `a\qb`},
		{`a\;b`, `a\;b`},
	} {
		want(t, read(t, specOf("nginx", "x", nil), files("nginx.conf", "x "+c.in+";\n")...), "nginx.conf:1="+c.want)
	}
}

// haEscape reads each sequence parse_line reads outside single quotes,
// \$ only inside double quotes, and refuses a \x without two hex digits.
// Planted break: haEscapes taking \r for a line end.
func TestHAProxyEscapes(t *testing.T) {
	for _, c := range []struct {
		in     string
		dquote bool
		b      byte
		n      int
	}{
		{`\ `, false, ' ', 2},
		{`\\`, false, '\\', 2},
		{`\#`, false, '#', 2},
		{`\'`, false, '\'', 2},
		{`\"`, false, '"', 2},
		{`\t`, false, '\t', 2},
		{`\n`, false, '\n', 2},
		{`\r`, false, '\r', 2},
		{`\$`, true, '$', 2},
		{`\$`, false, '\\', 1},
		{`\x41`, false, 'A', 4},
		{`\xfF`, true, 0xff, 4},
		{`\`, false, '\\', 1},
		{`\q`, false, '\\', 1},
	} {
		b, n, err := haEscape([]byte(c.in), c.dquote)
		if err != nil || b != c.b || n != c.n {
			t.Errorf("%q in double quotes %v: got %q, %d, %v; want %q, %d", c.in, c.dquote, b, n, err, c.b, c.n)
		}
	}
	for _, in := range []string{`\x4`, `\xg1`, `\x1g`, `\x`} {
		if _, _, err := haEscape([]byte(in), false); err == nil || !strings.Contains(err.Error(), "invalid or incomplete hex sequence") {
			t.Errorf("%q: got %v, want a hex sequence error", in, err)
		}
	}
	ha := func(conf string) []string {
		return read(t, specOf("haproxy", "global.a[*]", nil), files("haproxy.cfg", conf)...)
	}
	want(t, ha("global\n a \"x\\$y\" x\\$y 'p\\tq' \"m n\"#c\n"), `haproxy.cfg:2=x$y`, `haproxy.cfg:2=x\$y`, `haproxy.cfg:2=p\tq`, "haproxy.cfg:2=m n")
	wantContains(t, ha("global\n a \\x4\n"), "error: haproxy.cfg:2: invalid or incomplete hex sequence")
	wantContains(t, ha("global\n a \"$\"\n"), "error: haproxy.cfg:2: forbidden first char")
	wantContains(t, ha("global\n a \"x\n"), "error: haproxy.cfg:2: unmatched quote")
	wantContains(t, ha("global\n a \"\"\n"), "error: haproxy.cfg:2: an argument is empty")
	wantContains(t, ha("global\n a \\x00\n"), "error: haproxy.cfg:2: an argument holds \\x00")
}

// Each conditional directive HAProxy refuses out of place is refused at
// its line. Planted break: haBranch taking a .else after a .else.
func TestHAProxyDirectiveRefusals(t *testing.T) {
	for _, c := range []struct{ conf, err string }{
		{"global\n.elif x\n", "haproxy.cfg:2: .elif with no matching .if"},
		{"global\n.else\n", "haproxy.cfg:2: .else with no matching .if"},
		{"global\n.if x\n.else\n.else\n.endif\n", "haproxy.cfg:4: .else after .else"},
		{"global\n.endif\n", "haproxy.cfg:2: .endif with no matching .if"},
		{"global\n.alert x\n", "haproxy.cfg:2: .alert stops HAProxy"},
		{"global\n.bogus\n", `haproxy.cfg:2: unknown directive ".bogus"`},
		{"global\n.if x\n", "haproxy.cfg:2: the .if opened here has no .endif"},
		{"global\n" + strings.Repeat(".if x\n", 129), "haproxy.cfg:130: too many nested .if blocks"},
		{"global\n [x]\n", "haproxy.cfg:2: a line starting with [ opens a scope"},
		{"a b\n", `unknown keyword "a" out of section`},
		{"global\n\"$A\" b\n", "is not literal"},
	} {
		wantContains(t, read(t, specOf("haproxy", "global.a", nil), files("haproxy.cfg", c.conf)...), "error: ", c.err)
	}
	want(t, read(t, specOf("haproxy", "global.a", nil), files("haproxy.cfg", "global\n.if x\n.alert y\n.diag z\n a 1\n.endif\n")...), "haproxy.cfg:5=1 when .if x")
}
