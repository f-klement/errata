package firewall

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// literal fails the test unless the read loads with every record literal.
func literal(t *testing.T, name, got string) {
	t.Helper()
	if strings.HasPrefix(got, "error: ") || strings.Contains(got, "not literal") {
		t.Errorf("%s: read as\n%s\nwant literal records", name, got)
	}
}

// notLiteralThroughout fails the test unless every record of the reply is
// not literal, with a condition that holds cond.
func notLiteralThroughout(t *testing.T, name string, spec string, path, text, cond string) {
	t.Helper()
	r := ext.Extract(t, spec, accepttest.File(path, text))
	if r.Error != nil || len(r.Values) == 0 {
		t.Fatalf("%s: read as %s, want records", name, rows(r))
	}
	for _, v := range r.Values {
		if !v.NotLiteral || v.Condition == nil || !strings.Contains(*v.Condition, cond) {
			t.Errorf("%s: %s, condition %v, want not literal with a condition holding %q", name, row(v), v.Condition, cond)
		}
	}
}

// The values of the options errata checks, each refused by
// iptables-restore 1.8.11 (nf_tables, unshare -rn), are refused, and
// values it takes read literal. Planted breaks: checkValues not running
// the check; namePrefix taking no prefix; icmpType taking an unknown
// name; limitRate passing a rate past 10000 a second; tcpFlags passing an
// unknown flag; recentName passing /.
func TestRestoreValuesAreCheckedAsIptablesChecksThem(t *testing.T) {
	for _, c := range []struct{ line, refusal string }{
		{"-A INPUT -m conntrack --ctstate ESTABLISHD -j ACCEPT", "--ctstate of -m conntrack"},
		{"-A INPUT -m state --state RELATD -j ACCEPT", "--state of -m state"},
		{"-A INPUT -p icmp --icmp-type echo-requst -j ACCEPT", "--icmp-type"},
		{"-A INPUT -p tcp -j REJECT --reject-with foo", "--reject-with"},
		{"-A INPUT -j LOG --log-level 99", "--log-level"},
		{"-A INPUT -m limit --limit 3/fortnight -j ACCEPT", "--limit of -m limit"},
		{"-A INPUT -m limit --limit 10001/second -j ACCEPT", "--limit of -m limit"},
		{"-A INPUT -m limit --limit-burst x -j ACCEPT", "--limit-burst"},
		{"-A INPUT -m recent --update --seconds x --name n -j DROP", "--seconds"},
		{"-A INPUT -m recent --update --hitcount 65536 --name n -j DROP", "--hitcount"},
		{"-A INPUT -m recent --set --name a/b -j DROP", "--name of -m recent"},
		{"-A INPUT -p tcp -m tcp --tcp-flags FOO SYN -j ACCEPT", "--tcp-flags"},
		{"-A INPUT -m addrtype --src-type LOCL -j ACCEPT", "--src-type"},
		{"-A INPUT -m pkttype --pkt-type unicst -j ACCEPT", "--pkt-type"},
		{"-A INPUT -m mark --mark 1/x -j ACCEPT", "--mark of -m mark"},
		{"-A INPUT -m ttl --ttl-eq 256 -j ACCEPT", "--ttl-eq"},
	} {
		refused(t, c.line, read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n"+c.line+"\nCOMMIT\n"), "rules.v4:3", c.refusal)
	}
	for _, line := range []string{
		"-A INPUT -m conntrack --ctstate estab,REL -j ACCEPT",
		"-A INPUT -p icmp --icmp-type echo-req -j ACCEPT",
		"-A INPUT -p icmp --icmp-type 3/1 -j ACCEPT",
		"-A INPUT -p tcp -j REJECT --reject-with tcp-reset",
		"-A INPUT -j LOG --log-level warning --log-prefix \"fw: \"",
		"-A INPUT -m limit --limit 3/min --limit-burst 5 -j ACCEPT",
		"-A INPUT -p tcp -m tcp --tcp-flags syn,ack SYN -j ACCEPT",
		"-A INPUT -m recent --set --name ufw_limit -j ACCEPT",
		"-A INPUT -m mark --mark 0x1/0xff -j ACCEPT",
	} {
		literal(t, line, read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n"+line+"\nCOMMIT\n"))
	}
}

// A match iptables refuses without one of its options, and tcp's --syn
// with --tcp-flags, are refused. Planted breaks: finalCheck passing a
// match given none of needOneOf's options; finalCheck passing --syn with
// --tcp-flags.
func TestAMatchWithoutTheOptionItNeedsIsRefused(t *testing.T) {
	for _, c := range []struct{ line, refusal string }{
		{"-A INPUT -p tcp -m multiport -j ACCEPT", "multiport"},
		{"-A INPUT -p tcp -m multiport --source 10.0.0.1 -j ACCEPT", "multiport"},
		{"-A INPUT -m iprange -j ACCEPT", "iprange"},
		{"-A INPUT -m recent --name x -j DROP", "recent"},
		{"-A INPUT -p tcp --syn --tcp-flags SYN SYN -j DROP", "--syn"},
	} {
		refused(t, c.line, read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n"+c.line+"\nCOMMIT\n"), "rules.v4:3", c.refusal)
	}
}

// A file with an option whose values errata does not check, or a match
// iptables checks as a whole in a way errata does not, reads with every
// record not literal and a condition that names it. Planted breaks:
// checkValues leaving unchecked unset; uncheckedAll returning the records
// as they are; finalCheck not noting a match of uncheckedFinal.
func TestAnUncheckedOptionLeavesTheFileNotLiteral(t *testing.T) {
	text := "*filter\n:INPUT DROP [0:0]\n-A INPUT -p tcp --dport 22 -j ACCEPT\n%s\nCOMMIT\n"
	notLiteralThroughout(t, "owner", ipSpec, "rules.v4", strings.Replace(text, "%s", "-A INPUT -m owner --uid-owner 0 -j ACCEPT", 1), "--uid-owner of -m owner at rules.v4:4")
	notLiteralThroughout(t, "statistic", ipSpec, "rules.v4", strings.Replace(text, "%s", "-A INPUT -m statistic --mode random -j ACCEPT", 1), "at rules.v4:4, which errata does not check")
	notLiteralThroughout(t, "time with no options", ipSpec, "rules.v4", strings.Replace(text, "%s", "-A INPUT -m time -j ACCEPT", 1), "the checks of -m time once the line is read")
}

// -F, -X and -Z, which iptables-restore takes, leave the file not literal
// with a condition naming the letter, and are never refused (verify pass 6
// of #366, AA3). Planted break: short using its old message for a letter
// it knows.
func TestALetterErrataDoesNotReadIsNotBlamedOnIptables(t *testing.T) {
	for _, line := range []string{"-F", "-X FOO", "-Z"} {
		notLiteralThroughout(t, line, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n"+line+"\nCOMMIT\n", "the option "+line[:2]+" in a restore file at rules.v4:3")
	}
}

// An IPv4 address in a form inet_aton takes, as iptables reads one, is
// read as the address it stands for. Planted break: iptAddress not falling
// back to atonAddr.
func TestAnAddressInAnInetAtonFormReadsAsIptablesReadsIt(t *testing.T) {
	got := read(t, ipSpec, "rules.v4", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -d 8443 -j ACCEPT\n-A INPUT -s 10.65536 -j ACCEPT\nCOMMIT\n")
	want(t, "inet_aton forms", got, `
rules.v4:2 kind=chain family=ip table=filter chain=INPUT hook=input policy=accept verdict=accept
rules.v4:3 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept daddr=[0.0.32.251] verdict=accept
rules.v4:4 kind=rule family=ip table=filter chain=INPUT hook=input policy=accept saddr=[10.1.0.0] verdict=accept
`)
}

// nftTable wraps a statement in an input chain of an inet table.
func nftTable(stmt string) string {
	return "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\t" + stmt + "\n\t}\n}\n"
}

// The values of the statements errata checks, each refused by nft 1.1.3
// (unshare -rn), are refused, and values it takes read literal. Planted
// breaks: checkSymbol taking any word; checkLimit taking any unit;
// logLevel taking any word; logFlags taking any flag; rejectCode taking
// any code; number passing a word; keywordValue reporting none;
// typedKeyword reporting none; verdict taking a keyword as a chain;
// tcpReset leaving the rule's protocol open; fieldValue taking a protocol
// past 255.
func TestNftValuesAreCheckedAsNftChecksThem(t *testing.T) {
	for _, stmt := range []string{
		"ct state establishd accept",
		"meta l4proto 300 accept",
		"ip protocol { tcp, 256 } accept",
		"ct state { established related } accept",
		"tcp flags syn,akc accept",
		"icmp type echo-requst accept",
		"limit rate 3/fortnight accept",
		"limit rate x3/second accept",
		"log level foo accept",
		"log flags tcp sequence,foo accept",
		"log flags accept",
		"log level warn group 2 accept",
		"log flags all group 2 accept",
		"log level audit prefix \"x\" accept",
		"log group foo accept",
		"counter packets foo bytes 0 accept",
		"tcp dport 22 reject with icmp type foo",
		"ip ttl 256 accept",
		"tcp dport accept",
		"iifname accept",
		"ip saddr tcp accept",
		"jump accept",
	} {
		refused(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)), "nftables.conf:4")
	}
	for _, stmt := range []string{
		"ct state established,related accept",
		"ct status snat accept",
		"limit rate 3/second burst 5packets accept",
		"limit rate 10 kbytes/second burst 1kbytes accept",
		"log level warn prefix \"fw: \" flags tcp sequence,options accept",
		"meta mark 0x10 accept",
		"log group 2 snaplen 10 accept",
		"iifname ether accept",
		"meta l4proto tcp accept",
	} {
		literal(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)))
	}
	// nft adds meta l4proto tcp before reject with tcp reset and lists it.
	if got := read(t, nftSpec, "nftables.conf", nftTable("reject with tcp reset")); !strings.Contains(got, "nftables.conf:4 kind=rule family=inet table=f chain=input hook=input policy=accept protocol=[tcp] verdict=reject") {
		t.Errorf("reject with tcp reset: read as\n%s\nwant a rule of protocol tcp", got)
	}
}

// A statement whose values errata does not check leaves every record of
// the load not literal, with a condition that names it. Planted breaks:
// note leaving unchecked unset; records not calling uncheckedAll.
func TestAnUncheckedStatementLeavesTheLoadNotLiteral(t *testing.T) {
	notLiteralThroughout(t, "fib", nftSpec, "nftables.conf", "table inet f {\n\tchain c {\n\t\ttcp dport 22 accept\n\t}\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tfib daddr type local accept\n\t}\n}\n", "fib daddr at nftables.conf:7")
}

// A comment that ends the file with no line end is refused, as nft's
// scanner needs the line end. Planted break: comment returning no error
// at the end of the data.
func TestACommentAtTheEndOfTheDataIsRefused(t *testing.T) {
	refused(t, "comment at the end", read(t, nftSpec, "nftables.conf", nftTable("tcp dport 22 accept")+"# end"), "nftables.conf:7", "no line end")
	literal(t, "brace at the end", read(t, nftSpec, "nftables.conf", strings.TrimSuffix(nftTable("tcp dport 22 accept"), "\n")))
}

// A base chain's type and hook must go together in its family, its named
// priority must fit the hook, and a chain declared again keeps its
// priority; create refuses a set declared before. Each is refused by nft
// 1.1.3. Planted breaks: checkChainType taking any hook; stdPriorityFits
// taking any name; hookSpec passing another priority; setCmd passing
// create of a declared set.
func TestNftChainsAndSetsAreCheckedAsNftChecksThem(t *testing.T) {
	for _, c := range []struct{ name, text, at string }{
		{"route on input", "table ip f {\n\tchain c {\n\t\ttype route hook input priority 0;\n\t}\n}\n", "nftables.conf:3"},
		{"filter ingress in ip", "table ip f {\n\tchain c {\n\t\ttype filter hook ingress priority 0;\n\t}\n}\n", "nftables.conf:3"},
		{"dstnat on input", "table inet f {\n\tchain c {\n\t\ttype filter hook input priority dstnat;\n\t}\n}\n", "nftables.conf:3"},
		{"another priority", "flush ruleset\ntable inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t}\n}\ntable inet f {\n\tchain c {\n\t\ttype filter hook input priority 10;\n\t}\n}\n", "nftables.conf:9"},
		{"create a declared set", "flush ruleset\ntable inet f {\n\tset s {\n\t\ttype ipv4_addr\n\t}\n}\ncreate set inet f s { type ipv4_addr; }\n", "nftables.conf:7"},
	} {
		refused(t, c.name, read(t, nftSpec, "nftables.conf", c.text), c.at)
	}
	literal(t, "the same priority by name", read(t, nftSpec, "nftables.conf", "flush ruleset\ntable inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t}\n}\ntable inet f {\n\tchain c {\n\t\ttype filter hook input priority filter;\n\t}\n}\n"))
	literal(t, "srcnat on input", read(t, nftSpec, "nftables.conf", "table ip f {\n\tchain c {\n\t\ttype nat hook input priority srcnat + 5;\n\t}\n}\n"))
}

// A file of the request in a directory an include reads from, which the
// include does not name, is not literal: a .bak beside a glob's matches,
// and a file under a directory include. Planted break: besideInclude
// reporting false.
func TestAFileBesideAnIncludeIsNotLiteral(t *testing.T) {
	rule := "table inet t {\n\tchain c {\n\t\taccept\n\t}\n}\n"
	got := rows(ext.Extract(t, nftSpec, accepttest.File("etc/nftables.conf", "flush ruleset\ninclude \"/etc/d/*.nft\"\n"), accepttest.File("etc/d/a.nft", rule), accepttest.File("etc/d/old.nft.bak", rule)))
	want(t, "a .bak beside the glob", got, `
etc/d/a.nft:2 kind=chain family=inet table=t chain=c verdict=return
etc/d/a.nft:3 kind=rule family=inet table=t chain=c verdict=accept
etc/d/old.nft.bak:2 kind=chain family=inet table=t chain=c verdict=return not literal
etc/d/old.nft.bak:3 kind=rule family=inet table=t chain=c verdict=accept not literal
`)
	got = rows(ext.Extract(t, nftSpec, accepttest.File("etc/nftables.conf", "flush ruleset\ninclude \"/etc/d/\"\n"), accepttest.File("etc/d/a.nft", rule)))
	want(t, "a directory include", got, `
etc/nftables.conf:2 kind=include other=[/etc/d/] not literal
etc/d/a.nft:2 kind=chain family=inet table=t chain=c verdict=return not literal
etc/d/a.nft:3 kind=rule family=inet table=t chain=c verdict=accept not literal
`)
}

// Values at the edges of what each tool takes, each run through nft 1.1.3
// and iptables-restore 1.8.11 (unshare -rn): the ones the tool refuses
// errata refuses, and the ones it loads errata reads. They hold the
// bounds of the value checks, the numbers of the named priorities and
// the hooks each name fits, against mutation.
func TestValuesAtTheEdgesAgreeWithTheTools(t *testing.T) {
	for _, c := range []struct {
		nft, loads bool
		text       string
	}{
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority raw;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -300;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority mangle;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -150;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook prerouting priority dstnat;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook prerouting priority -100;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority security;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority 50;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook postrouting priority srcnat;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook postrouting priority 100;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable bridge f {\n\tchain c {\n\t\ttype filter hook prerouting priority dstnat;\n\t}\n}\ntable bridge f {\n\tchain c {\n\t\ttype filter hook prerouting priority -300;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable bridge f {\n\tchain c {\n\t\ttype filter hook input priority filter;\n\t}\n}\ntable bridge f {\n\tchain c {\n\t\ttype filter hook input priority -200;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable bridge f {\n\tchain c {\n\t\ttype filter hook output priority out;\n\t}\n}\ntable bridge f {\n\tchain c {\n\t\ttype filter hook output priority 100;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable bridge f {\n\tchain c {\n\t\ttype filter hook postrouting priority srcnat;\n\t}\n}\ntable bridge f {\n\tchain c {\n\t\ttype filter hook postrouting priority 300;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority filter + 10;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority 10;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority filter - 5;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -5;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority mangle - 5;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -155;\n\t}\n}\n"},
		{true, false, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority raw;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -299;\n\t}\n}\n"},
		{true, false, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority filter - 5;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority 5;\n\t}\n}\n"},
		{true, true, "flush ruleset\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -0x10;\n\t}\n}\ntable ip f {\n\tchain c {\n\t\ttype filter hook input priority -16;\n\t}\n}\n"},
		{true, true, "table arp f {\n\tchain c {\n\t\ttype filter hook input priority filter;\n\t}\n}\n"},
		{true, true, "table netdev f {\n\tchain c {\n\t\ttype filter hook ingress device lo priority filter;\n\t}\n}\n"},
		{true, false, "table ip f {\n\tchain c {\n\t\ttype filter hook input device lo priority filter;\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain c {\n\t\ttype filter hook ingress device lo priority filter;\n\t}\n}\n"},
		{true, true, "table ip f {\n\tchain c {\n\t\ttype filter hook input priority srcnat;\n\t}\n}\n"},
		{true, false, "table ip f {\n\tchain c {\n\t\ttype filter hook forward priority srcnat;\n\t}\n}\n"},
		{true, true, "table ip f {\n\tchain c {\n\t\ttype filter hook output priority dstnat;\n\t}\n}\n"},
		{true, false, "table arp f {\n\tchain c {\n\t\ttype filter hook input priority raw;\n\t}\n}\n"},
		{true, false, "table bridge f {\n\tchain c {\n\t\ttype filter hook input priority out;\n\t}\n}\n"},
		{true, true, "table bridge f {\n\tchain c {\n\t\ttype filter hook output priority out;\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state 4294967295 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state 4294967296 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct direction 255 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct direction 256 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tip6 hoplimit 255 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tip6 hoplimit 256 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tmeta mark 4294967295 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tmeta mark 4294967296 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct mark 4294967295 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct mark 4294967296 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\ttcp flags 255 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\ttcp flags 256 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\ticmp type 255 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\ticmp type 256 accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct status 4294967296 accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state != established accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state == { new, established, } accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state { new established } accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state { } accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tct state established, accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tlimit rate 1/second burst 4294967295 packets accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tlimit rate 0/second accept\n\t}\n}\n"},
		{true, false, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tlimit rate 1/second burst 0 packets accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tlimit rate 1 / second accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tlimit rate 4294967295/second accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tip ttl 0x0ff accept\n\t}\n}\n"},
		{true, true, "table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tip ttl 00 accept\n\t}\n}\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 10000/second -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 10001/second -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 600000/minute -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 600001/minute -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 99999999999999999999 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit -99999999999999999999 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit +5/s -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit -5/s -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 5/ -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 4294967297/s -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit-burst 10000 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit-burst 10001 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0x7 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0x -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 08 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 07 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0xff -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0xFF -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0xfg -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0x100 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 9 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq a -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0XA -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq 0x0G -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq \"\t5\" -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq \"\u000e5\" -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m ttl --ttl-eq \" 5\" -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m length --length 0 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m length --length 65535 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m length --length 65536 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m length --length 5:4 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m length --length 4:4 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type echo-requestx -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3:3 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3:4 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 255 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 256 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3/255 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3/256 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3/1:255 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3/1:256 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p icmp --icmp-type 3x -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --update --seconds 4294967295 --name n -j DROP\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --update --seconds 4294967296 --name n -j DROP\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --update --seconds 0 --name n -j DROP\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --update --hitcount 65535 --name n -j DROP\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --set --name xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx/ -j DROP\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --set --name .. -j DROP\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --tcp-option 0 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --tcp-option 1 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --tcp-option 255 -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --tcp-option 256 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --tcp-flags ,SYN, SYN -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m mark --mark 0xffffffff -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m mark --mark 0x100000000 -j ACCEPT\nCOMMIT\n"},
		{false, true, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m mark --mark 1/0xffffffff -j ACCEPT\nCOMMIT\n"},
		{false, false, "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m mark --mark 1/0x100000000 -j ACCEPT\nCOMMIT\n"},
	} {
		spec, path := ipSpec, "rules.v4"
		if c.nft {
			spec, path = nftSpec, "nftables.conf"
		}
		got := read(t, spec, path, c.text)
		if loaded := !strings.HasPrefix(got, "error: "); loaded != c.loads {
			t.Errorf("%q: the tool loads it: %v; errata reads it as\n%s", c.text, c.loads, got)
		}
	}
}

// The number readers read as the C functions they stand for: strtoul with
// base 0, glibc's atoi cut to 32 bits, and nft's numbers, decimal with no
// leading 0 or 0x and hexadecimal. Planted breaks are any of their bounds
// moved by one.
func TestTheNumberReadersReadAsTheirCFunctions(t *testing.T) {
	for _, c := range []struct {
		in   string
		v    uint64
		rest string
		ok   bool
	}{
		{"\t\r 7", 7, "", true}, {"\x0e7", 0, "\x0e7", false}, {"\b7", 0, "\b7", false}, {"+0x1fz", 31, "z", true},
		{"0x", 0, "x", true}, {"0X", 0, "X", true}, {"0xg", 0, "xg", true}, {"017", 15, "", true}, {"018", 1, "8", true},
		{"09", 0, "9", true}, {"19", 19, "", true}, {"0xaF", 175, "", true}, {"0xAf", 175, "", true}, {"-1", 0, "-1", false},
		{"18446744073709551616", 0, "", false}, {"", 0, "", false},
	} {
		v, rest, ok := strtoul(c.in)
		if ok != c.ok || ok && (v != c.v || rest != c.rest) {
			t.Errorf("strtoul(%q) = %d, %q, %v; want %d, %q, %v", c.in, v, rest, ok, c.v, c.rest, c.ok)
		}
	}
	for _, c := range []struct {
		in string
		v  uint32
	}{
		{" +12x", 12}, {"-1", 0xffffffff}, {"4294967297", 1}, {"99999999999999999999", 0xffffffff}, {"-99999999999999999999", 0}, {"x", 0}, {"", 0}, {"\t9", 9},
	} {
		if v := atoi(c.in); v != c.v {
			t.Errorf("atoi(%q) = %d, want %d", c.in, v, c.v)
		}
	}
	for _, c := range []struct {
		in string
		v  uint64
		ok bool
	}{
		{"0", 0, true}, {"00", 0, false}, {"10", 10, true}, {"0x10", 16, true}, {"0x", 0, false}, {"1a", 0, false}, {"18446744073709551615", 1<<64 - 1, true}, {"18446744073709551616", 0, false},
	} {
		if v, ok := nftNumber(c.in); ok != c.ok || ok && v != c.v {
			t.Errorf("nftNumber(%q) = %d, %v; want %d, %v", c.in, v, ok, c.v, c.ok)
		}
	}
	for _, c := range []struct {
		in string
		v  int64
		ok bool
	}{
		{"-5", -5, true}, {"5", 5, true}, {"-0x10", -16, true}, {"4611686018427387904", 1 << 62, true}, {"4611686018427387905", 0, false}, {"x", 0, false},
	} {
		if v, ok := signedNumber(c.in); ok != c.ok || v != c.v {
			t.Errorf("signedNumber(%q) = %d, %v; want %d, %v", c.in, v, ok, c.v, c.ok)
		}
	}
	for _, c := range []struct {
		r, mult, burst, secs uint64
		fits                 bool
	}{
		{1, 1, 0, 1, true}, {0, 1, 0, 1, false}, {1 << 63, 2, 0, 1, false}, {1<<64 - 1, 1, 1, 1, false}, {1 << 35, 1, 0, 1, false}, {1 << 34, 1, 0, 1, true},
	} {
		if fits := fitsKernel(c.r, c.mult, c.burst, c.secs); fits != c.fits {
			t.Errorf("fitsKernel(%d, %d, %d, %d) = %v, want %v", c.r, c.mult, c.burst, c.secs, fits, c.fits)
		}
	}
}

// reject and set elements, each run through nft 1.1.3 (unshare -rn):
// errata loads what nft loads, literal where errata can tell, and refuses
// what nft refuses. Planted breaks: tcpReset passing tcp reset after udp;
// rejectFamily passing icmp in ip6; rejectWithWhat taking any word;
// rejectChain passing a hook the kernel refuses; setElement passing two
// elements with no comma.
func TestRejectAndSetElementsAgreeWithNft(t *testing.T) {
	for _, c := range []struct {
		text           string
		loads, literal bool
	}{
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\ttcp dport 22 reject with tcp reset\n\t}\n}\n", true, true},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tudp dport 53 reject with tcp reset\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with tcp rst\n\t}\n}\n", false, false},
		{"table bridge f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with tcp reset\n\t}\n}\n", true, false},
		{"table ip f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmp port-unreachable\n\t}\n}\n", true, true},
		{"table ip6 f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmp port-unreachable\n\t}\n}\n", false, false},
		{"table ip f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmpv6 port-unreachable\n\t}\n}\n", false, false},
		{"table ip f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmpx port-unreachable\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip6 saddr ::1 reject with icmp port-unreachable\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmpx no-route\n\t}\n}\n", true, true},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmp type 3\n\t}\n}\n", true, true},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with icmp foo\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject with udp\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject counter\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject comment \"x\"\n\t}\n}\n", true, true},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook postrouting priority 0;\n\t\treject\n\t}\n}\n", false, false},
		{"table bridge f {\n\tchain c {\n\t\ttype filter hook forward priority 0;\n\t\treject\n\t}\n}\n", false, false},
		{"table arp f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject\n\t}\n}\n", false, false},
		{"table ip f {\n\tchain c {\n\t\ttype route hook output priority 0;\n\t\treject\n\t}\n}\n", true, false},
		{"table inet f {\n\tchain p {\n\t\ttype filter hook postrouting priority 0;\n\t}\n\tchain r {\n\t\treject\n\t}\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\treject\n\t}\n}\n", true, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip saddr { 10.0.0.1 accept } accept\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip saddr { 10.0.0.1 10.0.0.2 } accept\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip saddr { 10.0.0.1, accept } accept\n\t}\n}\n", false, false},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip saddr { 10.0.0.0/8, 10.1.0.1-10.1.0.9 } accept\n\t}\n}\n", true, true},
		{"table inet f {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tip saddr { 10.0.0.1, add } accept\n\t}\n}\n", false, false},
	} {
		got := read(t, nftSpec, "nftables.conf", c.text)
		if loaded := !strings.HasPrefix(got, "error: "); loaded != c.loads || c.literal && strings.Contains(got, "not literal") {
			t.Errorf("%q: nft loads it: %v, literal: %v; errata reads it as\n%s", c.text, c.loads, c.literal, got)
		}
	}
}
