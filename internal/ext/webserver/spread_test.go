package webserver

import "testing"

// An index past the written arguments after a placeholder that may
// stand for several is unknown, since the server may see more. Planted
// break: pickIndex bounding the index before it asks spreadBefore.
func TestIndexPastASpreadIsUnknown(t *testing.T) {
	wantContains(t, read(t, specOf("caddy", "site('x.com').reverse_proxy[1]", nil), files("Caddyfile", "x.com {\n  reverse_proxy {$UP}\n}\n")...),
		"error: Caddyfile:2: {$UP} may stand for no argument or several")
	wantContains(t, read(t, specOf("haproxy", "backend('b').server('a')[2]", nil), files("h.cfg", "backend b\n  server a \"${ADDR[*]}\"\n")...),
		"error: h.cfg:2: \"${ADDR[*]}\" may stand for no argument or several")
	wantContains(t, read(t, specOf("haproxy", "backend('b').server('a')[2]", nil), files("h.cfg", "backend b\n  server a b\n")...), "no value: ")
}
