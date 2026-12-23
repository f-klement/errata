package webserver

import (
	"testing"
)

const haproxyCfg = `global
    maxconn 4096

defaults
    mode http
    timeout connect 5s
    timeout client 30s
    option httplog
    option redispatch

frontend web
    bind :80
    default_backend api

backend api
    timeout connect 2s
    no option redispatch
    server web1 10.0.0.1:8080 check
    server web2 10.0.0.2:8080 check
`

// The ticket's example: a backend's servers, and what it takes from its
// defaults section: a timeout it does not set, an option it does not turn
// off, never one it sets itself or turns off, and never a frontend's
// setting such as timeout client or the log format. Planted breaks: haLast
// keeping a setting the proxy sets, which gave timeout connect twice;
// haKey ignoring no, which inherited redispatch.
func TestHAProxyReadsTheTicketsExample(t *testing.T) {
	fs := files("haproxy.cfg", haproxyCfg)
	want(t, read(t, specOf("haproxy", "backend('api').server[*]", nil), fs...)[:2], "haproxy.cfg:18=web1", "haproxy.cfg:18=10.0.0.1:8080")
	want(t, read(t, specOf("haproxy", "backend('api').server('web2')[1]", nil), fs...), "haproxy.cfg:19=10.0.0.2:8080")
	want(t, read(t, specOf("haproxy", "backend('api').timeout('connect')[1]", nil), fs...), "haproxy.cfg:16=2s")
	want(t, read(t, specOf("haproxy", "frontend('web').timeout('client')[1]", nil), fs...), "haproxy.cfg:7=30s")
	want(t, read(t, specOf("haproxy", "backend('api').timeout('client')[1]", nil), fs...), "no value: the path backend('api').timeout('client')[1] selects nothing in haproxy.cfg")
	want(t, read(t, specOf("haproxy", "frontend('web').option[*]", nil), fs...), "haproxy.cfg:8=httplog", "haproxy.cfg:9=redispatch")
	want(t, read(t, specOf("haproxy", "backend('api').option[*]", nil), fs...), "no value: the path backend('api').option[*] selects nothing in haproxy.cfg")
	want(t, read(t, specOf("haproxy", "frontend('web').mode", nil), fs...), "haproxy.cfg:5=http")
	want(t, read(t, specOf("haproxy", "global.maxconn", nil), fs...), "haproxy.cfg:2=4096")
	want(t, read(t, specOf("haproxy", "defaults.timeout('connect')[1]", nil), fs...), "haproxy.cfg:6=5s")
}

// A proxy inherits from the last defaults section before it, or the one
// from names, through a chain; the last line of a chain's section wins,
// and a defaults section errata cannot place makes inheritance unknown.
// Planted break: linkDefaults taking the first defaults section.
func TestHAProxyDefaultsChain(t *testing.T) {
	cfg := "defaults base\n  mode tcp\n  timeout server 1m\n  timeout server 2m\n" +
		"defaults http from base\n  mode http\n" +
		"defaults other\n  mode tcp\n" +
		"backend a from http\n  balance roundrobin\n" +
		"backend b\n  balance first\n"
	fs := files("h.cfg", cfg)
	want(t, read(t, specOf("haproxy", "backend('a').mode", nil), fs...), "h.cfg:6=http")
	want(t, read(t, specOf("haproxy", "backend('a').timeout('server')[1]", nil), fs...), "h.cfg:4=2m")
	want(t, read(t, specOf("haproxy", "backend('b').mode", nil), fs...), "h.cfg:8=tcp")
	wantContains(t, read(t, specOf("haproxy", "backend('a').mode", nil), files("h.cfg", "backend a from nope\n  mode tcp\n")...), "error: h.cfg:1: backend a takes its defaults from \"nope\"")
	cond := "defaults\n  mode tcp\n.if defined(X)\ndefaults\n  mode http\n.endif\nbackend a\n  mode health\n  server s 1.2.3.4\n"
	wantContains(t, read(t, specOf("haproxy", "backend('a').mode", nil), files("h.cfg", cond)...), "error: h.cfg:4: the defaults section there stands under .if defined(X)")
	want(t, read(t, specOf("haproxy", "backend('a').server[1]", nil), files("h.cfg", cond)...), "h.cfg:9=1.2.3.4")
}

// A keyword errata does not know how a proxy inherits makes the rule
// unknown when its defaults chain sets it, and * cannot list a proxy
// that inherits. Planted break: haChildren returning the proxy's own
// lines for any keyword.
func TestHAProxyUnknownInheritance(t *testing.T) {
	fs := files("h.cfg", "defaults\n  http-request set-header X a\nbackend b\n  http-request set-header Y b\n  server s 1.1.1.1\n")
	wantContains(t, read(t, specOf("haproxy", "backend('b')['http-request'][2]", nil), fs...), "error: ", "errata does not know how a proxy inherits \"http-request\"")
	wantContains(t, read(t, specOf("haproxy", "backend('b').*[0]", nil), fs...), "error: ", "so * cannot list its lines")
	want(t, read(t, specOf("haproxy", "backend('b').server[1]", nil), fs...), "h.cfg:5=1.1.1.1")
}

// A line under .if carries the branch as its condition, and a setting a
// proxy makes only under .if is inherited unless it holds. Planted break:
// haLast skipping a setting the proxy makes only under .if.
func TestHAProxyConditions(t *testing.T) {
	cfg := "defaults\n  timeout connect 5s\nbackend b\n.if defined(FAST)\n  timeout connect 1s\n.elif streq(\"$X\",y)\n  timeout connect 2s\n.else\n  timeout connect 3s\n.endif\n"
	want(t, read(t, specOf("haproxy", "backend('b').timeout('connect')[1]", nil), files("h.cfg", cfg)...),
		"h.cfg:2=5s when unless .if defined(FAST) (the line at h.cfg:5), then unless .if defined(FAST) .elif streq(\"$X\",y) (the line at h.cfg:7), then unless .if defined(FAST) .elif streq(\"$X\",y) .else (the line at h.cfg:9)",
		"h.cfg:5=1s when .if defined(FAST)",
		"h.cfg:7=2s when .if defined(FAST) .elif streq(\"$X\",y)",
		"h.cfg:9=3s when .if defined(FAST) .elif streq(\"$X\",y) .else")
	for _, c := range []struct{ cfg, err string }{
		{"global\n.if 1\n", "h.cfg:2: the .if opened here has no .endif"},
		{"global\n.endif\n", ".endif with no matching .if"},
		{"global\n.if 1\n.else\n.else\n.endif\n", ".else after .else"},
		{"global\n.alert stop\n", ".alert stops HAProxy"},
		{"global\n.foo\n", "unknown directive \".foo\""},
	} {
		wantContains(t, read(t, specOf("haproxy", "global.x", nil), files("h.cfg", c.cfg)...), "error: ", c.err)
	}
}

// parse_line's words: quotes, escapes and comments; an environment
// variable inside double quotes is not literal and ${X[*]} may stand for
// several words, while a $ outside double quotes is the character.
// Planted break: haWords expanding $ outside double quotes, which marked
// $HOME/x not literal.
func TestHAProxyWords(t *testing.T) {
	cfg := "global\n  a \"x y\" 'z w' v\\ w # c\n  b $HOME/x \"${PORT-80}\"\n  c \"${LIST[*]}\" last\n  d \\x41\\#\n"
	fs := files("h.cfg", cfg)
	want(t, read(t, specOf("haproxy", "global.a[*]", nil), fs...), "h.cfg:2=x y", "h.cfg:2=z w", "h.cfg:2=v w")
	want(t, read(t, specOf("haproxy", "global.b[*]", nil), fs...), "h.cfg:3=$HOME/x", `h.cfg:3="${PORT-80}" (not literal)`)
	wantContains(t, read(t, specOf("haproxy", "global.c[1]", nil), fs...), "error: h.cfg:4: \"${LIST[*]}\" may stand for no argument or several")
	want(t, read(t, specOf("haproxy", "global.d", nil), fs...), "h.cfg:5=A#")
	for _, c := range []struct{ cfg, err string }{
		{"global\n  a \"x\n", "h.cfg:2: unmatched quote"},
		{"global\n  a \"\"\n", "an argument is empty"},
		{"global\n  a \\xZZ\n", "invalid or incomplete hex sequence"},
		{"global\n  a \"${X\"\n", "unmatched brace"},
		{"global\n  a \"$1\"\n", "forbidden first char"},
		{"maxconn 1\n", "unknown keyword \"maxconn\" out of section"},
		{"global\n  a \\x00\n", "holds \\x00"},
		{"[scope]\n", "opens a scope"},
	} {
		wantContains(t, read(t, specOf("haproxy", "global.x", nil), files("h.cfg", c.cfg)...), "error: ", c.err)
	}
}
