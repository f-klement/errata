package firewall

import (
	"net/netip"
	"strconv"
	"strings"
)

// A value of a match is written as both tools print it back: an address as
// netip writes it, a prefix with its host bits cleared and a full length
// dropped (10.0.0.1, not 10.0.0.1/32), a port range as lo-hi, a protocol
// by the name iptables-save and nft list ruleset give it.

// protocolNames are the protocols by number, as /etc/protocols names
// them in Debian's netbase and as iptables-save and nft print them.
var protocolNames = map[uint64]string{
	1: "icmp", 2: "igmp", 6: "tcp", 17: "udp", 33: "dccp", 47: "gre", 50: "esp",
	51: "ah", 58: "ipv6-icmp", 132: "sctp", 136: "udplite",
}

// iptablesProtocols are the names of protocolNames iptables 1.8.11 takes
// from its own table (xtables_chain_protos) before it asks the host's
// /etc/protocols, after it lowers -p's case, and the name each is printed
// by. igmp and gre it takes from /etc/protocols alone.
var iptablesProtocols = map[string]string{
	"tcp": "tcp", "sctp": "sctp", "udp": "udp", "udplite": "udplite", "icmp": "icmp",
	"ipv6-icmp": "ipv6-icmp", "icmpv6": "ipv6-icmp", "esp": "esp", "ah": "ah", "dccp": "dccp",
}

// nftProtocols are the names of protocolNames nft 1.1.3 reads as a
// protocol without the host's /etc/protocols: the keywords its scanner
// knows, in lower case, which primary_rhs_expr makes a protocol. Any other
// name, ipv6-icmp, TCP and a quoted "tcp" among them, nft asks
// /etc/protocols for (inet_protocol_type_parse).
var nftProtocols = map[string]string{
	"tcp": "tcp", "udp": "udp", "udplite": "udplite", "esp": "esp", "ah": "ah", "icmp": "icmp",
	"igmp": "igmp", "icmpv6": "ipv6-icmp", "gre": "gre", "dccp": "dccp", "sctp": "sctp",
}

// protocolName is the name a protocol written as text is printed by, and
// whether errata knows it without the host's /etc/protocols: a number of
// protocolNames, or a name the tool's own table, builtin, holds as
// written. A name /etc/protocols decides is kept in lower case.
func protocolName(text string, builtin map[string]string) (string, bool) {
	t := strings.ToLower(text)
	if n, ok := parseUint(t, 255); ok {
		name, known := protocolNames[n]
		return name, known
	}
	if name, ok := builtin[text]; ok {
		return name, true
	}
	return t, false
}

// parseUint reads text as strtoul does with base 0, as both tools read a
// number: 0x and a hexadecimal number, a 0 and an octal one, else a
// decimal one, at most max. No sign and no blank is taken.
func parseUint(text string, max uint64) (uint64, bool) {
	base, digits := numberBase(text)
	if digits == "" || digits[0] == '+' || digits[0] == '-' {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, base, 64)
	if err != nil || n > max {
		return 0, false
	}
	return n, true
}

// numberBase is the base strtoul of base 0 reads text in and the digits
// after its prefix: 16 after 0x, 8 after a leading 0, else 10.
func numberBase(text string) (int, string) {
	switch {
	case len(text) > 2 && (text[:2] == "0x" || text[:2] == "0X"):
		return 16, text[2:]
	case len(text) > 1 && text[0] == '0':
		return 8, text[1:]
	}
	return 10, text
}

// portRange writes the ports lo to hi, one port as itself.
func portRange(lo, hi uint64) string {
	if lo == hi {
		return strconv.FormatUint(lo, 10)
	}
	return strconv.FormatUint(lo, 10) + "-" + strconv.FormatUint(hi, 10)
}

// prefixText writes p with its host bits cleared, and a prefix of the
// address's whole length as the address alone.
func prefixText(p netip.Prefix) string {
	p = p.Masked()
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return p.String()
}

// addrOf reads text as an address of the family, IPv6 when v6: an address
// netip reads, never one with a zone. An IPv4 address mapped into IPv6,
// ::ffff:10.0.0.1, is IPv6, as inet_pton reads it for nft.
func addrOf(text string, v6 bool) (netip.Addr, bool) {
	a, err := netip.ParseAddr(text)
	if err != nil || a.Zone() != "" || a.Is4() == v6 {
		return netip.Addr{}, false
	}
	return a, true
}

// negate leads each of vs with ! when not is set.
func negate(vs []string, not bool) []string {
	if !not {
		return vs
	}
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = "!" + v
	}
	return out
}
