package webserver

import (
	"fmt"
	"strings"
	"testing"
)

// includes and mounts take 64 entries and refuse a 65th, and a mount's
// directory holds no control character and no \. Planted break: the
// includes bound taking 64 as too many.
func TestSpecBounds(t *testing.T) {
	var inc, m []string
	for i := range 65 {
		inc = append(inc, fmt.Sprintf("c/%d.conf", i))
		m = append(m, fmt.Sprintf("/m%d", i), "x")
	}
	if b := ext.Build(t, specOf("nginx", "a", inc[:64], m[:128]...)); b.Error != nil {
		t.Fatalf("64 includes and 64 mounts: %s", *b.Error)
	}
	for _, c := range []struct{ spec, err string }{
		{specOf("nginx", "a", inc), "includes names 65 files, more than 64"},
		{specOf("nginx", "a", nil, m...), "mounts names 65 directories, more than 64"},
		{specOf("nginx", "a", nil, "/e\x01", "x"), `mounts: "/e\x01" is no absolute directory written clean`},
		{specOf("nginx", "a", nil, "/e\\f", "x"), `mounts: "/e\\f" is no absolute directory written clean`},
	} {
		if got := ext.Refusal(t, c.spec); !strings.Contains(got, c.err) {
			t.Errorf("got %q, want it to hold %q", got, c.err)
		}
	}
	want(t, read(t, specOf("nginx", "b", []string{"x/i.conf"}, "/", "x"), files("nginx.conf", "include /i.conf;\n", "x/i.conf", "b 1;\n")...), "x/i.conf:1=1")
}

// A file is refused for a NUL or for a CR that ends no CRLF, the last
// byte included, and read with CRLF line ends; a last line without a line
// end is read. Planted break: checkBytes reading a CR at the end of the
// file past its last byte.
func TestFileBytes(t *testing.T) {
	ng := func(conf, path string) []string {
		return read(t, specOf("nginx", path, nil), files("nginx.conf", conf)...)
	}
	ha := func(conf, path string) []string {
		return read(t, specOf("haproxy", path, nil), files("haproxy.cfg", conf)...)
	}
	wantContains(t, ng("a 1;\x00", "a"), "error: nginx.conf:1: the file holds a NUL byte")
	wantContains(t, ng("a 1;\r", "a"), "error: nginx.conf:1: the file holds a CR that ends no CRLF")
	wantContains(t, ng("a 1;\rb 2;\n", "b"), "error: nginx.conf:1: the file holds a CR that ends no CRLF")
	want(t, ng("a 1;\r\nb 2;\r\n", "b"), "nginx.conf:2=2")
	want(t, ha("global\n maxconn 1\r\n", "global.maxconn"), "haproxy.cfg:2=1")
	wantContains(t, ha("global\n maxconn 1\rx\n", "global.maxconn"), "error: haproxy.cfg:2: the file holds a CR that ends no CRLF")
	want(t, ha("global\n maxconn 1", "global.maxconn"), "haproxy.cfg:2=1")
	want(t, ha("global\n\n maxconn 1\n", "global.maxconn"), "haproxy.cfg:3=1")
}

// An index picks from the start or the end within the arguments, and
// selects nothing past them; a variable at the end makes no index before
// it unknown. nginx keeps a \ before nothing it escapes. Planted break:
// pickArgs taking an index equal to the count.
func TestArgumentBounds(t *testing.T) {
	ng := func(conf, path string) []string {
		return read(t, specOf("nginx", path, nil), files("nginx.conf", conf)...)
	}
	want(t, ng("a x y;\n", "a[2]"), "no value: the path a[2] selects nothing in nginx.conf")
	want(t, ng("a x y;\n", "a[-2]"), "nginx.conf:1=x")
	want(t, ng("a x y;\n", "a[-3]"), "no value: the path a[-3] selects nothing in nginx.conf")
	want(t, ng("a x $y;\n", "a[-1]"), "nginx.conf:1=$y (not literal)")
	want(t, ng("a x $y;\n", "a[0]"), "nginx.conf:1=x")
	want(t, ng("a 'x\\\\';\n", "a"), "nginx.conf:1=x\\")
	want(t, ng("a 'x\\q';\n", "a"), "nginx.conf:1=x\\q")
}

// nginx's blocks nest 1000 deep and no deeper. Planted break: the bound
// taking a 1000th block as too deep.
func TestNginxBlockDepth(t *testing.T) {
	ng := func(n int) []string {
		return read(t, specOf("nginx", "a", nil), files("nginx.conf", strings.Repeat("a {", n)+strings.Repeat("}", n))...)
	}
	wantContains(t, ng(1000), "error: ", "which has 0 arguments")
	wantContains(t, ng(1001), "error: ", "1000")
}
