package webserver

import (
	"strconv"
	"strings"
	"testing"
)

// A proxy copies from its defaults only the settings of its capability,
// as proxy_defproxy_cpy does: a backend takes no log format, maxconn or
// timeout client, a frontend no timeout server, balance or retries, and a
// listen takes both. HAProxy 3.3.20 warned of a backend's inherited
// option httplog only when the backend set it itself (found by the
// differential of #399). Planted breaks: haInherited without the haCopies
// filter, which gave b the defaults' httplog and 5s; haCopies taking a
// listen as a backend, which dropped l's httplog.
func TestHAProxyInheritsByCapability(t *testing.T) {
	cfg := "defaults\n  option httplog\n  maxconn 10\n  timeout client 5s\n  timeout server 7s\n  balance roundrobin\n  mode http\n" +
		"frontend f\n  bind :80\nbackend b\n  server s 127.0.0.1:80\nlisten l\n  bind :81\n"
	fs := files("h.cfg", cfg)
	p := func(path string) string { return specOf("haproxy", path, nil) }
	want(t, read(t, p("frontend('f').option[*]"), fs...), "h.cfg:2=httplog")
	want(t, read(t, p("backend('b').option[*]"), fs...), "no value: the path backend('b').option[*] selects nothing in h.cfg")
	want(t, read(t, p("listen('l').option[*]"), fs...), "h.cfg:2=httplog")
	want(t, read(t, p("backend('b').maxconn"), fs...), "no value: the path backend('b').maxconn selects nothing in h.cfg")
	want(t, read(t, p("backend('b').timeout('client')[1]"), fs...), "no value: the path backend('b').timeout('client')[1] selects nothing in h.cfg")
	want(t, read(t, p("backend('b').timeout('server')[1]"), fs...), "h.cfg:5=7s")
	want(t, read(t, p("frontend('f').timeout('server')[1]"), fs...), "no value: the path frontend('f').timeout('server')[1] selects nothing in h.cfg")
	want(t, read(t, p("frontend('f').timeout('client')[1]"), fs...), "h.cfg:4=5s")
	want(t, read(t, p("frontend('f').balance"), fs...), "no value: the path frontend('f').balance selects nothing in h.cfg")
	want(t, read(t, p("listen('l').balance"), fs...), "h.cfg:6=roundrobin")
	want(t, read(t, p("backend('b').mode"), fs...), "h.cfg:7=http")
	want(t, read(t, p("frontend('f').mode"), fs...), "h.cfg:7=http")
}

// Every setting proxy_defproxy_cpy copies to one side only (proxy.c 1848
// to 1965 of 3.3.0) reaches that side and no other: a defaults that sets
// it gives its line to a frontend for a frontend setting, to a backend for
// a backend one, and to a listen for both. The test above reads five of
// them; mutation leaves a map literal's entries alone, so this one reads
// them all, from a list of its own, so an entry dropped from haCapOnly is
// still read. Planted break: haCapOnly without retries, which gave a
// frontend the defaults' retries.
var haCapSides = map[string]string{
	"maxconn": "frontend", "backlog": "frontend", "default_backend": "frontend", "monitor-uri": "frontend",
	"rate-limit sessions": "frontend", "log-format": "frontend", "option httplog": "frontend",
	"option tcplog": "frontend", "option httpslog": "frontend", "timeout client": "frontend",
	"timeout client-fin": "frontend", "timeout client-hs": "frontend",
	"balance": "backend", "hash-type": "backend", "fullconn": "backend", "retries": "backend",
	"cookie": "backend", "timeout connect": "backend", "timeout server": "backend",
	"timeout server-fin": "backend", "timeout check": "backend", "timeout queue": "backend",
	"timeout tunnel": "backend",
}

func TestHAProxyCapOnlyEverySetting(t *testing.T) {
	if len(haCapOnly) != len(haCapSides) {
		t.Errorf("haCapOnly holds %d settings, proxy_defproxy_cpy copies %d to one side", len(haCapOnly), len(haCapSides))
	}
	for _, setting := range mapKeys(haCapSides) {
		side := haCapSides[setting]
		kw, arg, two := strings.Cut(setting, " ")
		path := kw + "[*]"
		if two {
			path = kw + "(" + strconv.Quote(arg) + ")[*]"
		}
		cfg := "defaults\n  " + setting + " x\nfrontend f\n  bind :80\nbackend b\n  server s 127.0.0.1:80\nlisten l\n  bind :81\n"
		fs := files("h.cfg", cfg)
		for _, proxy := range []string{"frontend", "backend", "listen"} {
			got := read(t, specOf("haproxy", proxy+"('"+proxy[:1]+"')."+path, nil), fs...)
			copied := len(got) > 0 && strings.HasPrefix(got[0], "h.cfg:2=")
			if copied != (proxy == side || proxy == "listen") {
				t.Errorf("%s in defaults: a %s reads %q, want it copied only to a %s and a listen", setting, proxy, got, side)
			}
		}
	}
}
