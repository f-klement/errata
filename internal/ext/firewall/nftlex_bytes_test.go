package firewall

import "testing"

// The byte classes of nft's scanner errata ports, at each edge of each
// range: a word's bytes, a name's first byte, and the six hex pairs of a
// MAC address. Planted breaks: wordByte, nameStart and macAddr each with
// a range's edge moved by one, which no ruleset test reached.
func TestTheScannersByteClassesAtTheirEdges(t *testing.T) {
	for _, c := range []struct {
		b         byte
		word, sta bool
	}{
		{'a', true, true}, {'z', true, true}, {'A', true, true}, {'Z', true, true},
		{'0', true, false}, {'9', true, false}, {'_', true, true}, {'.', true, true},
		{'/', true, false}, {':', true, false}, {'-', true, false}, {'*', true, false},
		{'`', false, false}, {'{', false, false}, {'@', false, false}, {'[', false, false},
		{',', false, false}, {':' + 1, false, false}, {'$', false, false}, {' ', false, false},
	} {
		if got := wordByte(c.b); got != c.word {
			t.Errorf("wordByte(%q) = %v, want %v", c.b, got, c.word)
		}
		if got := nameStart(string(c.b)); got != c.sta {
			t.Errorf("nameStart(%q) = %v, want %v", c.b, got, c.sta)
		}
	}
	for w, want := range map[string]bool{
		"00:11:22:33:44:ff": true, "0:1:2:3:4:5": true, "00:11:22:33:44": false, "00:11:22:33:44:55:66": false,
		"00:11:22:33:44:": false, "00:11:22:33:44:100": false, "00:11:22:33:44:fg": false, "00:11:22:33:44:FF": true,
	} {
		if got := macAddr(w); got != want {
			t.Errorf("macAddr(%q) = %v, want %v", w, got, want)
		}
	}
}

// A port match on a rule whose protocol has no ports leaves the read not
// literal, as nft 1.1.3 loads it (verify pass 6 of #366, AA3), and one
// whose protocols include one with ports is read. Planted break: checkPorts
// passing a field of ports read by a vmap.
func TestAPortNeedsAProtocolWithPorts(t *testing.T) {
	notLiteralThroughout(t, "icmp then a port", nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip protocol icmp th dport 22 accept\n\t}\n}\n", "a port on a rule of icmp at nftables.conf:4")
	notLiteralThroughout(t, "icmp then a vmap of ports", nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip protocol icmp th dport vmap { 22 : accept }\n\t}\n}\n", "a port on a rule of icmp at nftables.conf:4")
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip protocol { icmp, udp } th sport 53 accept\n\t}\n}\n")
	want(t, "a protocol with ports", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:4 kind=rule family=ip table=t chain=c protocol=[icmp,udp] sport=[53] verdict=accept
`)
}
