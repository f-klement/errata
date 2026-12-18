package firewall

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// An iptables-restore file reads as iptables-save lists what it loads:
// -s with a dotted mask or a short address normalized, a list of sources
// and destinations a rule for each pair, -p 6 as tcp, a port range open at
// one end closed, -I at the head or at its place, and the chain's policy
// on each record. Planted breaks: expand looping destinations outside
// sources, which listed 10.9.0.1 under both sources first; ruleCmd's -I
// appending.
func TestARestoreFileReadsAsTheToolListsIt(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n:INPUT DROP [0:0]\n-A INPUT -s 10.1,198.51.100.0/255.255.255.0 -d 10.9.0.1,10.9.0.2 -j ACCEPT\n-I INPUT -p 6 --dport :1024 -j ACCEPT\n-I INPUT 2 -p udp --sport 1024: -j DROP\nCOMMIT\n")
	want(t, "rules", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=drop verdict=drop
rules.v4:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop protocol=[tcp] dport=[0-1024] verdict=accept
rules.v4:5 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop protocol=[udp] sport=[1024-65535] verdict=drop
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop saddr=[10.1.0.0] daddr=[10.9.0.1] verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop saddr=[10.1.0.0] daddr=[10.9.0.2] verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop saddr=[198.51.100.0/24] daddr=[10.9.0.1] verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop saddr=[198.51.100.0/24] daddr=[10.9.0.2] verdict=accept
`)
	got = read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -m multiport --dports 22,80:90,0x1bb ! -i lo -m conntrack --ctstate NEW -m comment --comment \"web\" -j ACCEPT\nCOMMIT\n")
	want(t, "multiport", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[22,80-90,443] iif=[!lo] verdict=accept other=[-m conntrack --ctstate NEW]
`)
}

// A table opened a second time starts empty, policy and all, as
// iptables-restore flushes it. Planted break: table keeping the earlier
// table.
func TestASecondTableBlockReplacesTheFirst(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n:INPUT DROP [0:0]\n-A INPUT -j ACCEPT\nCOMMIT\n*filter\n:FORWARD DROP [0:0]\nCOMMIT\n")
	want(t, "second block", got, `rules.v4:6 kind=chain family=ip table=filter chain=FORWARD hook=forward policy=drop verdict=drop`)
}

// What the host decides is not literal: a builtin chain's policy the file
// never declares (the host's under iptables-legacy), a service name and a
// host name. Planted breaks: records leaving a rule of an undeclared
// builtin chain literal; matchPorts reading https as literal.
func TestWhatTheHostDecidesIsNotLiteral(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n-A INPUT -p tcp --dport https -s gateway.example -j ACCEPT\n-A INPUT -p tcp --dport 22 -j ACCEPT\nCOMMIT\n")
	want(t, "host", got, `
rules.v4:1 kind=chain family=ip table=filter chain=INPUT hook=input not literal
rules.v4:2 kind=rule family=ip table=filter chain=INPUT hook=input protocol=[tcp] saddr=[gateway.example] dport=[https] verdict=accept not literal
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input protocol=[tcp] dport=[22] verdict=accept not literal
`)
	got = read(t, ipSpec, "rules.v4", "*filter\n:INPUT - [0:0]\n:x - [0:0]\n-A x -p tcp --dport https -j ACCEPT\n-A x -p tcp --dport 22 -j ACCEPT\nCOMMIT\n")
	want(t, "one rule", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input not literal
rules.v4:3 kind=chain family=ip table=filter chain=x verdict=return
rules.v4:4 kind=rule family=ip table=filter chain=x protocol=[tcp] dport=[https] verdict=accept not literal
rules.v4:5 kind=rule family=ip table=filter chain=x protocol=[tcp] dport=[22] verdict=accept
`)
}

// A byte refusal of a restore file names the read limit it meets: a NUL
// and a CR "limit line", where errata and iptables-restore cut the lines
// apart, a byte that is no UTF-8 "limit text" (verify pass 7 of #366,
// BB3). Planted break: restoreBytes keying every byte "limit line".
func TestARestoreByteRefusalNamesItsLimit(t *testing.T) {
	for _, c := range []struct{ text, key string }{
		{"*filter\n-A INPUT -s 10.0.0.1\r -j ACCEPT\nCOMMIT\n", "limit line"},
		{"*filter\n-A INPUT -s 10.0.0.1\x00 -j ACCEPT\nCOMMIT\n", "limit line"},
		{"*filter\n:\xac - [0:0]\nCOMMIT\n", "limit text"},
	} {
		_, err := readRestore(wire.File{Path: "rules", Data: []byte(c.text)}, "ip")
		var ref *keyedRefusal
		if !errors.As(err, &ref) || ref.key != c.key {
			t.Errorf("%q: refused as %v, want the key %q", c.text, err, c.key)
		}
		if _, ok := readLimits[c.key]; !ok {
			t.Errorf("%q: readLimits holds no %q", c.text, c.key)
		}
	}
}

// A file iptables-restore refuses, or loads otherwise than errata would
// read it, is an error naming the line: each refusal here was measured
// with iptables-restore 1.8.11 (nf_tables), but a CR, which errata
// refuses as a line end it counts and iptables-restore does not, so
// errata's line numbers would point at other lines than the tool's.
// Planted breaks, one a case: checkBytes passing a CR; readRestore passing a missing COMMIT; option
// passing an inline comment; checkLoops off; checkTarget passing
// tcp-reset without -p tcp; address passing ! -s 0.0.0.0/0; ports passing
// --dport without a protocol; multiPorts passing 16 ports; checkBytes
// passing a byte that is no UTF-8, which iptables-restore takes into a
// chain's name and errata refuses, as a record holds text (found by
// FuzzRestore).
func TestARulesetTheToolRefusesIsAnError(t *testing.T) {
	for _, c := range []struct{ name, text, sub string }{
		{"a CR", "*filter\n-A INPUT -s 10.0.0.1\r -j ACCEPT\nCOMMIT\n", "rules.v4:2"},
		{"a byte that is no UTF-8", "*filter\n:\xac - [0:0]\nCOMMIT\n", "rules.v4:2"},
		{"no COMMIT", "*filter\n:INPUT DROP [0:0]\n", "no COMMIT"},
		{"an inline comment", "*filter\n-A INPUT -j ACCEPT # ssh\nCOMMIT\n", "rules.v4:2"},
		{"a loop", "*filter\n:a - [0:0]\n:b - [0:0]\n-A INPUT -j a\n-A a -j b\n-A b -j a\nCOMMIT\n", "loop"},
		{"tcp-reset without tcp", "*filter\n-A INPUT -p udp -j REJECT --reject-with tcp-reset\nCOMMIT\n", "tcp-reset"},
		{"REJECT in nat", "*nat\n-A PREROUTING -j REJECT\nCOMMIT\n", "nat"},
		{"! of every address", "*filter\n-A INPUT ! -s 0.0.0.0/0 -j DROP\nCOMMIT\n", "mask of 0"},
		{"a port without a protocol", "*filter\n-A INPUT --dport 22 -j ACCEPT\nCOMMIT\n", "--dport"},
		{"16 ports", "*filter\n-A INPUT -p tcp -m multiport --dports 1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16 -j ACCEPT\nCOMMIT\n", "15 places"},
		{"an undeclared chain", "*filter\n-A INPUT -j nowhere\nCOMMIT\n", "nowhere"},
		{"-o in INPUT", "*filter\n-A INPUT -o eth0 -j ACCEPT\nCOMMIT\n", "-o in INPUT"},
		{"! -p all", "*filter\n-A INPUT ! -p all -j ACCEPT\nCOMMIT\n", "! -p all"},
	} {
		refused(t, c.name, read(t, ipSpec, "rules.v4", c.text), c.sub)
	}
}

// The ports of tcp are read as strtoul of base 0 reads them, and those of
// udp as getaddrinfo does, decimal alone, which is how iptables 1.8.11
// reads each: --dport 0x16 is 22 for tcp, 053 is 53 for udp, and udp
// refuses 0x35 ("Port "0x35" does not resolve to anything", measured).
// Planted break: matchPorts reading udp's ports with base 0.
func TestEachMatchReadsItsPortsAsIptablesDoes(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n:x - [0:0]\n-A x -p tcp --dport 0x16 -j ACCEPT\n-A x -p udp --dport 053 -j ACCEPT\nCOMMIT\n")
	want(t, "ports", got, `
rules.v4:2 kind=chain family=ip table=filter chain=x verdict=return
rules.v4:3 kind=rule family=ip table=filter chain=x protocol=[tcp] dport=[22] verdict=accept
rules.v4:4 kind=rule family=ip table=filter chain=x protocol=[udp] dport=[53] verdict=accept
`)
	refused(t, "0x35 for udp", read(t, ipSpec, "rules.v4", "*filter\n:x - [0:0]\n-A x -p udp --dport 0x35 -j ACCEPT\nCOMMIT\n"), "0x35")
}

// ip6tables reads IPv6 addresses and refuses IPv4 ones. Planted break:
// address reading every address as IPv4.
func TestIp6tablesReadsIPv6(t *testing.T) {
	got := read(t, ip6Spec, "rules.v6", "*filter\n:INPUT DROP [0:0]\n-A INPUT -s 2001:db8::1/32 -p ipv6-icmp -j ACCEPT\nCOMMIT\n")
	want(t, "v6", got, `
rules.v6:2 kind=chain family=ip6 table=filter chain=INPUT hook=input policy=drop verdict=drop
rules.v6:3 kind=rule family=ip6 table=filter chain=INPUT hook=input policy=drop protocol=[ipv6-icmp] saddr=[2001:db8::/32] verdict=accept
`)
}

// -N declares a chain, one with no rule too, and -P sets a builtin chain's policy inside a
// restore file; -4 and -6 skip a line of the other family; -f goes to
// other; -c sets counters, which say nothing of the match. Measured with
// iptables-restore 1.8.11, which lists the same rules back and refuses -f
// in ip6tables and -N with a rule's options. Planted breaks: newChain
// leaving the chain undeclared, which gave no chain record; flag skipping
// -4 in iptables.
func TestCommandsInsideARestoreFile(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n-N x\n-N y\n-P INPUT DROP\n-A x -f -j ACCEPT\n-A x -4 -p tcp -j ACCEPT\n-A x -6 -p udp -j ACCEPT\n-c 5 10 -A x -p icmp -j ACCEPT\n-A INPUT -j x\nCOMMIT\n")
	want(t, "commands", got, `
rules.v4:4 kind=chain family=ip table=filter chain=INPUT hook=input policy=drop verdict=drop
rules.v4:9 kind=rule family=ip table=filter chain=INPUT hook=input policy=drop verdict=jump x
rules.v4:2 kind=chain family=ip table=filter chain=x verdict=return
rules.v4:5 kind=rule family=ip table=filter chain=x verdict=accept other=[-f]
rules.v4:6 kind=rule family=ip table=filter chain=x protocol=[tcp] verdict=accept
rules.v4:8 kind=rule family=ip table=filter chain=x protocol=[icmp] verdict=accept
rules.v4:3 kind=chain family=ip table=filter chain=y verdict=return
`)
	refused(t, "-f in ip6tables", read(t, ip6Spec, "rules.v6", "*filter\n-N x\n-A x -f -j ACCEPT\nCOMMIT\n"), "rules.v6:3", "-f")
	refused(t, "-N with options", read(t, ipSpec, "rules.v4", "*filter\n-N x -p tcp\nCOMMIT\n"), "rules.v4:2", "-N")
	refused(t, "-P of a user chain", read(t, ipSpec, "rules.v4", "*filter\n-N x\n-P x DROP\nCOMMIT\n"), "rules.v4:3", "-P")
	refused(t, "-N twice", read(t, ipSpec, "rules.v4", "*filter\n-N x\n-N x\nCOMMIT\n"), "rules.v4:3")
	refused(t, "bad counters", read(t, ipSpec, "rules.v4", "*filter\n-c 5 -A INPUT -j ACCEPT\nCOMMIT\n"), "-c")
	refused(t, "a chain name too long", read(t, ipSpec, "rules.v4", "*filter\n:"+strings.Repeat("c", 29)+" - [0:0]\nCOMMIT\n"), "longer")
	refused(t, "a chain named as a target", read(t, ipSpec, "rules.v4", "*filter\n:ACCEPT - [0:0]\nCOMMIT\n"), "target")
	notLiteralThroughout(t, "an unknown flag", ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -n -j ACCEPT\nCOMMIT\n", "the option -n")
}

// Each line was run through iptables-restore 1.8.11 (nf_tables, unshare
// -rn). The ones it refuses errata refuses; a value led by - of an option
// whose values errata does not check leaves the file not literal. Planted breaks:
// multiPort letting a falling range pass; multiPorts counting a range as
// one place; lookup failing an option no table names without loading -p's
// match; extArgs taking a word after an option of one argument; give
// passing an option twice; check passing options multiport excludes
// together; check passing a match without the option it must be given;
// resolve taking the first prefix without checking the others, which read
// --sou as -s.
func TestOptionsAgreeWithIptablesRestore(t *testing.T) {
	for _, c := range []struct{ line, refusal string }{
		{"-A INPUT -p tcp -m multiport --dports 2000:1000 -j ACCEPT", "does not rise"},
		{"-A INPUT -p tcp -m multiport --dports 1:2,3:4,5:6,7:8,9:10,11:12,13:14,15:16 -j ACCEPT", "16 of the 15"},
		{"-A INPUT --mark 1 -j ACCEPT", "neither iptables nor a match"},
		{"-A INPUT -p tcp -m multiport --dports 22,9svc -j ACCEPT", "no service name"},
		{"-A INPUT -p tcp -m tcp --sou 1.2.3.4 -j ACCEPT", "--sou abbreviates"},
		{"-A INPUT -p tcp --dport 22 --so 1.2.3.4 -j ACCEPT", "--so abbreviates"},
		{"-A INPUT -m tcp -p tcp --so 1.2.3.4 -j ACCEPT", "--so abbreviates"},
		{"-A INPUT -p tcp --d 22 -j ACCEPT", "--d abbreviates"},
		{"-A INPUT -p tcp --dport 22 -m comment --comment x --dpo 23 -j ACCEPT", "--dport twice"},
		{"-A INPUT -p tcp -m multiport --sports 1:2 --dports 22 -j ACCEPT", "cannot be used with"},
		{"-A INPUT -m comment --comment 'a b' -j ACCEPT", `"b'"`},
		{`-A INPUT -m comment --comment "a b"c -j ACCEPT`, `"c"`},
		{"-A INPUT -p tcp -m conntrack --ctst NEW --dport 22 -j ACCEPT", "--ctst"},
		{"-A INPUT -p tcp -m conntrack --ctstate NEW --ctstate NEW -j ACCEPT", "--ctstate twice"},
		{"-A INPUT -p tcp -m multiport --po 22 -j ACCEPT", "--po abbreviates"},
		{"-A INPUT -p tcp -m multiport --dports 22 --dports 23 -j ACCEPT", "twice"},
		{"-A INPUT --sport 22 -p tcp -j ACCEPT", "--sport"},
		{"-A INPUT -p tcp --tcp-flags SYN,ACK -j ACCEPT", "two words"},
		{"-A INPUT -m comment -j ACCEPT", "without --comment"},
		{"-A INPUT -p udplite --dport 22 -j ACCEPT", "--dport"},
		{"-A INPUT -m icmp6 --icmpv6-type 1 -j ACCEPT", "icmp6"},
		{"-A INPUT -p tcp --syn=1 -j ACCEPT", "takes no value"},
		{"-A INPUT -m conntrack ! --ctdir ORIGINAL -j ACCEPT", "does not invert"},
		{"-A INPUT " + strings.Repeat("-m mark --mark 1 ", 84), "more than the 251"},
	} {
		refused(t, c.line, read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n"+c.line+"\nCOMMIT\n"), "rules.v4:3", c.refusal)
	}
	notLiteralThroughout(t, "a value led by -", ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m owner --uid-owner -5 -j ACCEPT\nCOMMIT\n", "a value led by - of -m owner")
	got := read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -m multiport --dports 1:2,3:4,5:6,7:8,9:10,11:12,13:14,15 -j ACCEPT\n-A INPUT -p tcp -m multiport --dports 22,ssh:http -j ACCEPT\n-A INPUT -m recent --set -j ACCEPT\n-A INPUT -m mark --mark=1 -j ACCEPT\n-A INPUT -p tcp --syn -j ACCEPT\nCOMMIT\n")
	want(t, "options", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[1-2,3-4,5-6,7-8,9-10,11-12,13-14,15] verdict=accept
rules.v4:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[22,ssh:http] verdict=accept not literal
rules.v4:5 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept other=[-m recent --set]
rules.v4:6 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept other=[-m mark --mark 1]
rules.v4:7 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] verdict=accept other=[-p tcp --syn]
`)
}

// A long option is read as getopt_long reads it over the options of
// iptables and of the matches the line loaded so far, measured with
// iptables-restore 1.8.11, which lists each of these back as errata reads
// it: --dpo, --dp and --destination-p after -p tcp are tcp's --dport,
// which -p loads on demand; --so and --des are -s and -d while no match
// is loaded, and --proto is -p; a quoted ! inverts. The first case is
// the one the issue's admin port rule missed. Planted breaks: lookup
// never loading -p's match, which refused --dpo; extArgs leaving
// --tcp-flags its second word.
func TestALongOptionReadsAsGetoptLongFindsIt(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", `*filter
:INPUT ACCEPT [0:0]
-A INPUT -p tcp --dpo 8443 -j ACCEPT
-A INPUT -p tcp --dp=22 -j ACCEPT
-A INPUT -p tcp --destination-p 23 -j ACCEPT
-A INPUT -p tcp --so 1.2.3.4 -j ACCEPT
-A INPUT -p tcp --des 10.0.0.1 -j ACCEPT
-A INPUT --proto udp -j ACCEPT
-A INPUT "!" -s 10.0.0.1 -j ACCEPT
-A INPUT -p tcp -m conntrack --ctstate NEW --dport 24 -j LOG --log-p x
-A INPUT -p tcp --tcp-flags SYN,ACK SYN -j REJECT --reject-with tcp-reset --dpo 25
COMMIT
`)
	want(t, "long options", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[8443] verdict=accept
rules.v4:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[22] verdict=accept
rules.v4:5 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[23] verdict=accept
rules.v4:6 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] saddr=[1.2.3.4] verdict=accept
rules.v4:7 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] daddr=[10.0.0.1] verdict=accept
rules.v4:8 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[udp] verdict=accept
rules.v4:9 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[!10.0.0.1] verdict=accept
rules.v4:10 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[24] verdict=log other=[-m conntrack --ctstate NEW]
rules.v4:11 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] dport=[25] verdict=reject other=[-p tcp --tcp-flags SYN,ACK SYN]
`)
}

// One rule's options are one record holding every match: -s with
// iprange's --src-range keeps -s's address in saddr and the range with
// the match in other, as iptables-save lists one rule; a range alone
// fills saddr. A list of sources holding a mask of 0 is a rule for each,
// the one of every address with no saddr, as iptables-save lists two;
// -s 0/0 beside a range names no address, and the range fills saddr.
// Planted breaks: placeRanges putting the range in saddr beside -s's,
// which expand split into two records; placeRanges reading -s 0/0 as an
// address; expand dropping the list for its mask of 0.
func TestOneRulesMatchesAreOneRecord(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", `*filter
:INPUT ACCEPT [0:0]
-A INPUT -s 10.0.0.0/8 -m iprange --src-range 172.20.0.1-172.20.0.5 -p tcp --dport 22 -j ACCEPT
-A INPUT -m iprange ! --src-range 172.20.0.1-172.20.0.5 ! -s 10.0.0.1 -j ACCEPT
-A INPUT -m iprange --dst-range 10.0.0.1-10.0.0.9 -j ACCEPT
-A INPUT -s 10.0.0.0/8,0.0.0.0/0 -j ACCEPT
-A INPUT -s 0/0 -m iprange --src-range 10.0.0.1-10.0.0.9 -j ACCEPT
COMMIT
`)
	want(t, "one record", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept protocol=[tcp] saddr=[10.0.0.0/8] dport=[22] verdict=accept other=[-m iprange --src-range 172.20.0.1-172.20.0.5]
rules.v4:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[!10.0.0.1] verdict=accept other=[-m iprange ! --src-range 172.20.0.1-172.20.0.5]
rules.v4:5 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept daddr=[10.0.0.1-10.0.0.9] verdict=accept
rules.v4:6 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[10.0.0.0/8] verdict=accept
rules.v4:6 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:7 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[10.0.0.1-10.0.0.9] verdict=accept
`)
}

// An address iptables refuses whatever the host holds is refused, not
// read as a host name; one getaddrinfo reads, or a mask whose ones are not
// contiguous, leaves the file not literal (verify pass 6 of #366, AA3): each refusal measured with iptables-restore and
// ip6tables-restore 1.8.11. An IPv4 address's parts are numbers of base 0,
// so 010.0.0.1 is 8.0.0.1 and 0x16 22.0.0.0, as iptables-save lists them;
// ip6tables refuses 0x16, which getaddrinfo reads as an IPv4 address.
// Planted breaks: maskBits passing a mask past the address's length;
// checkHostName passing an IPv6 address in IPv4; inetAton reading no
// number; cNumber reading every part in decimal.
func TestAnAddressTheToolCannotReadIsRefused(t *testing.T) {
	for _, c := range []struct{ spec, addr, refusal string }{
		{ipSpec, "10.0.0.1/33", "mask"},
		{ipSpec, "10.0.0.1/abc", "mask"},
		{ipSpec, "10.0.0.1/08", "mask"},
		{ipSpec, "::1", "no IPv4 address"},
		{ip6Spec, "10.0.0.1", "IPv4 address"},
		{ip6Spec, "::1/129", "mask"},
		{ip6Spec, "0x16", "IPv4 address"},
		{ipSpec, "10.0.0.0/8,", "empty address"},
	} {
		refused(t, c.addr, read(t, c.spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s "+c.addr+" -j ACCEPT\nCOMMIT\n"), "rules:3", c.refusal)
	}
	for _, c := range []struct{ spec, addr, cond string }{
		{ip6Spec, "fe80::1%lo", "which getaddrinfo reads"},
		{ipSpec, "10.0.0.256", "which getaddrinfo reads"},
		{ipSpec, "10.0.0.0/255.0.255.0", "not contiguous"},
	} {
		notLiteralThroughout(t, c.addr, c.spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s "+c.addr+" -j ACCEPT\nCOMMIT\n", c.cond)
	}
	got := read(t, ip6Spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s ::ffff:10.0.0.1 -j ACCEPT\nCOMMIT\n")
	want(t, "v4 in v6", got, `
rules:2 kind=chain family=ip6 table=filter chain=INPUT hook=input policy=accept verdict=accept
rules:3 kind=rule family=ip6 table=filter chain=INPUT hook=input policy=accept saddr=[::ffff:10.0.0.1] verdict=accept
`)
	got = read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s 010.0.0.1 -j ACCEPT\n-A INPUT -s 0x16 -j ACCEPT\nCOMMIT\n")
	want(t, "base 0", got, `
rules:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[8.0.0.1] verdict=accept
rules:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[22.0.0.0] verdict=accept
`)
}

// A rule errata does not read keeps its place in its chain, a record not
// literal: -A puts it last, -I first or where its number says, in any
// form getopt takes. Planted breaks: placeholder putting an -I rule last;
// commandOf reading the command only as a word of its own.
func TestARuleErrataDoesNotReadKeepsItsPlace(t *testing.T) {
	got := read(t, ip6Spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -j ACCEPT\n-I INPUT -s fe80::1%lo -j DROP\n-I INPUT 2 -s fe80::2%lo -j DROP\n-A INPUT -s fe80::3%lo -j DROP\nCOMMIT\n")
	var lines []string
	for _, row := range strings.Split(got, "\n") {
		lines = append(lines, strings.Fields(row)[0])
	}
	if strings.Join(lines, " ") != "rules:2 rules:4 rules:5 rules:3 rules:6" {
		t.Errorf("read as\n%s\nwant the rules in the order rules:4 rules:5 rules:3 rules:6", got)
	}
	// The command in a form getopt takes, as errata's own parse reads it
	// (verify pass 7 of #366, BB1).
	got = read(t, ip6Spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -j ACCEPT\n-IINPUT -s fe80::1%lo -j DROP\n--append=INPUT -s fe80::2%lo -j DROP\n-m comment --comment -I -A INPUT -s fe80::3%lo -j DROP\nCOMMIT\n")
	lines = nil
	for _, row := range strings.Split(got, "\n") {
		lines = append(lines, strings.Fields(row)[0])
	}
	if strings.Join(lines, " ") != "rules:2 rules:4 rules:3 rules:5 rules:6" {
		t.Errorf("read as\n%s\nwant the rules in the order rules:4 rules:3 rules:5 rules:6", got)
	}
}
