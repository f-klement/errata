package firewall

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// The forms nft 1.1.3 takes around a statement errata checks (unshare -rn,
// verify pass 2 of #366, W1) are never refused: a mask, a negation, a
// verdict map or an order errata does not read leaves the load not
// literal, with a condition that names the statement, and an order before
// one number of a type of numbers is read and checked. Planted breaks:
// checkRHS not leaving an operator of unreadOps unchecked; checkOrder
// taking a list; checkOrder not checking the number.
func TestFormsAroundACheckedStatementAreNotRefused(t *testing.T) {
	for _, c := range []struct{ stmt, cond string }{
		{"tcp flags & (fin|syn|rst|ack) != syn ct state new drop", "tcp flags"},
		{"tcp flags & (fin|syn|rst|ack) == syn accept", "tcp flags"},
		{"tcp flags & syn == syn accept", "tcp flags"},
		{"ct state vmap { established : accept, related : accept, invalid : drop }", "ct state"},
		{"ct state & established == established accept", "ct state"},
		{"ct mark & 0xff == 1 accept", "ct mark"},
		{"meta mark & 0xff == 0x1 accept", "meta mark"},
		{"tcp flags ! syn accept", "tcp flags"},
		{"ct state < new accept", "ct state"},
		{"ip ttl < 5,6 drop", "ip ttl"},
	} {
		notLiteralThroughout(t, c.stmt, nftSpec, "nftables.conf", nftTable(c.stmt), "the statement "+c.cond+" at nftables.conf:4")
	}
	for _, stmt := range []string{"ip ttl < 5 drop", "ip ttl > 255 drop", "ip ttl <= 255 drop", "ct mark >= 1 accept", "ip6 hoplimit > 254 accept"} {
		literal(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)))
	}
	for _, stmt := range []string{"ip ttl < 256 drop", "ip ttl ge 300 drop", "ip ttl lt foo drop", "meta mark < 0x100000000 accept"} {
		refused(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)), "nftables.conf:4", "nft")
	}
}

// ct in a table of the family netdev, which the kernel refuses, or bridge,
// which it takes only with nf_conntrack_bridge loaded, leaves the load not
// literal (W2); in inet's ingress nft loads it. Planted break:
// checkStatement taking ct in any family.
func TestCtWhereTheKernelMayRefuseItIsNotLiteral(t *testing.T) {
	for _, c := range []struct{ family, chain string }{
		{"netdev", "type filter hook ingress device \"lo\" priority 0;"},
		{"bridge", "type filter hook input priority 0;"},
	} {
		text := "table " + c.family + " t {\n\tchain c {\n\t\t" + c.chain + "\n\t\tct state new accept\n\t}\n}\n"
		notLiteralThroughout(t, c.family, nftSpec, "nftables.conf", text, "the statement ct state at nftables.conf:4")
	}
	literal(t, "inet ingress", read(t, nftSpec, "nftables.conf", "table inet t {\n\tchain c {\n\t\ttype filter hook ingress device \"lo\" priority 0;\n\t\tct state new accept\n\t}\n}\n"))
}

// A match or target whose checks in the kernel errata does not model,
// flags and bare extensions among them, leaves every record of the file
// not literal (verify pass 2 of #366, W2); iptables-restore 1.8.11 refuses
// each of these in the table and chain given (unshare -rn). The ones
// errata models read literal. Planted breaks: finalCheck taking any
// extension as modelled; protocolIs taking any protocol; addrtypeModelled
// taking the limit-iface options or IPv6's BROADCAST; limitModelled taking
// a burst of 0; checkTarget not noting
// MASQUERADE in a user chain.
func TestAnExtensionTheKernelRestrictsLeavesTheFileNotLiteral(t *testing.T) {
	for _, c := range []struct {
		spec, table, chain, line, cond string
	}{
		{ipSpec, "filter", "INPUT", "-j CT --notrack", "-j CT"},
		{ipSpec, "filter", "INPUT", "-j NOTRACK", "-j NOTRACK"},
		{ipSpec, "filter", "INPUT", "-m conntrack --ctstate NEW -j CT --notrack", "-j CT"},
		{ip6Spec, "filter", "INPUT", "-j CT --notrack", "-j CT"},
		{ipSpec, "filter", "INPUT", "-j ECN --ecn-tcp-remove", "-j ECN"},
		{ipSpec, "filter", "INPUT", "-j CHECKSUM --checksum-fill", "-j CHECKSUM"},
		{ipSpec, "filter", "INPUT", "-j CONNSECMARK --save", "-j CONNSECMARK"},
		{ipSpec, "filter", "FORWARD", "-j TCPMSS --clamp-mss-to-pmtu", "-j TCPMSS"},
		{ipSpec, "filter", "INPUT", "-p tcp --syn -j TCPMSS --clamp-mss-to-pmtu", "-j TCPMSS"},
		{ipSpec, "filter", "INPUT", "-m rpfilter -j ACCEPT", "-m rpfilter"},
		{ipSpec, "mangle", "INPUT", "-m rpfilter -j ACCEPT", "-m rpfilter"},
		{ip6Spec, "filter", "INPUT", "-m rpfilter -j ACCEPT", "-m rpfilter"},
		{ipSpec, "filter", "OUTPUT", "-m socket -j ACCEPT", "-m socket"},
		{ipSpec, "filter", "OUTPUT", "-m addrtype --src-type LOCAL --limit-iface-in -j ACCEPT", "-m addrtype"},
		{ip6Spec, "filter", "INPUT", "-m addrtype --dst-type BROADCAST -j ACCEPT", "-m addrtype"},
		{ipSpec, "filter", "INPUT", "-m icmp --icmp-type 8 -j ACCEPT", "-m icmp"},
		{ipSpec, "filter", "INPUT", "-p tcp -m icmp --icmp-type 8 -j ACCEPT", "-m icmp"},
		{ipSpec, "filter", "INPUT", "-m limit --limit 3/s --limit-burst 0 -j ACCEPT", "-m limit"},
		{ipSpec, "filter", "INPUT", "-m limit --limit 1/day -j ACCEPT", "-m limit"},
	} {
		text := "*" + c.table + "\n:" + c.chain + " ACCEPT [0:0]\n-A " + c.chain + " " + c.line + "\nCOMMIT\n"
		notLiteralThroughout(t, c.line, c.spec, "rules", text, c.cond+" once the line is read at rules:3")
	}
	notLiteralThroughout(t, "MASQUERADE in a user chain", ipSpec, "rules", "*nat\n:PREROUTING ACCEPT [0:0]\n:F - [0:0]\n-A F -j MASQUERADE\n-A PREROUTING -j F\nCOMMIT\n", "-j MASQUERADE in the user chain F")
	for _, line := range []string{
		"-p icmp -m icmp --icmp-type 8 -j ACCEPT",
		"-m limit --limit 1/day --limit-burst 1 -j ACCEPT",
		"-m limit --limit 3/min --limit-burst 10 -j LOG --log-uid",
		"-m addrtype --dst-type LOCAL -j RETURN",
		"-m recent --name x --update --seconds 60 --hitcount 4 --rttl -j DROP",
		"-m recent --name x --set --hitcount 0 -j ACCEPT",
		"-m conntrack --ctstate NEW -m mark --mark 1 -j MARK --set-mark 2",
	} {
		literal(t, line, read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT "+line+"\nCOMMIT\n"))
	}
	literal(t, "REJECT in a user chain", read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n:F - [0:0]\n-A F -j REJECT\n-A INPUT -j F\nCOMMIT\n"))
}

// recent's --set and --remove with --seconds, a --hitcount past 0 or
// --reap are refused, as recent_mt_check refuses them. Planted break:
// recentCheck taking any options.
func TestRecentsKernelCheckIsModelled(t *testing.T) {
	for _, opts := range []string{"--set --seconds 5", "--set --hitcount 3", "--remove --seconds 0x1", "--set --reap --seconds 5"} {
		refused(t, opts, read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m recent --name x "+opts+" -j ACCEPT\nCOMMIT\n"), "rules:3", "the kernel refuses")
	}
}

// xtLimitRefuses is limit_mt_check of xt_limit.c (Linux 6.12) at the given
// HZ, in its u32 arithmetic: a burst of 0, or user2credits(avg*burst)
// below user2credits(avg), where the product and user2credits's divide
// first step may wrap.
func xtLimitRefuses(avg, burst, hz uint32) bool {
	k := hz * creditsPerJiffy(hz)
	credits := func(user uint32) uint32 {
		if user > 0xFFFFFFFF/k {
			return (user / 10000) * k
		}
		return user * k / 10000
	}
	return burst == 0 || credits(avg*burst) < credits(avg)
}

// creditsPerJiffy is xt_limit.c's CREDITS_PER_JIFFY at hz: the power of 2
// at or below 0xFFFFFFFF / (hz*60*60*24).
func creditsPerJiffy(hz uint32) uint32 {
	x := uint32(0xFFFFFFFF) / (hz * 60 * 60 * 24)
	for _, s := range []uint{1, 2, 4, 8, 16} {
		x |= x >> s
	}
	return x>>1 + 1
}

// limitHZ are the HZ the test runs every pair at: the HZ kernels are built
// with, 24 and 48, whose factor of 49152 is past 38400, 1200, and 49710,
// whose factor is limitCreditFactor itself.
var limitHZ = []uint32{24, 48, 100, 250, 300, 1000, 1200, 49710}

// limit is literal only where xt_limit's check takes it whatever the
// kernel's HZ (verify pass 3 of #366, X1, and verify pass 4's 49710 fold).
// iptables-legacy-restore 1.8.11 on a kernel of HZ 250 refuses the first
// four lines, which iptables-nft loads; at --limit 1/hour, errata reads a
// burst of 24 literal and 25 not. limitCreditFactor bounds HZ *
// CREDITS_PER_JIFFY for every HZ of 1 to 49710, and HZ 49710 reaches it.
// The u32 model of the kernel's check, at the edge HZ 250 puts at a burst
// of 38, over every rate of 1 to 60, 100, 1000 and 10000 a second, minute,
// hour and day and every burst errata took before X1's fix: no pair errata
// reads literal is refused at any HZ of limitHZ, and the pairs it took are
// the 373, 250 and 377 the verifier counted at HZ 250, 100 and 300.
// Planted breaks: limitCreditsFit holding the product to 32 bits alone,
// and limitCreditFactor at 38400.
func TestLimitIsLiteralWhereNoHZRefusesIt(t *testing.T) {
	for _, opts := range []string{"--limit 3/day", "--limit 1/day --limit-burst 4", "--limit 1/hour --limit-burst 38", "--limit 1/minute --limit-burst 2237", "--limit 1/hour --limit-burst 25"} {
		text := "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit " + opts + " -j ACCEPT\nCOMMIT\n"
		notLiteralThroughout(t, opts, ipSpec, "rules", text, "-m limit once the line is read at rules:3")
	}
	literal(t, "1/hour burst 24", read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m limit --limit 1/hour --limit-burst 24 -j ACCEPT\nCOMMIT\n"))
	for burst, refuses := range map[uint32]bool{37: false, 38: true, 39: false} {
		if got := xtLimitRefuses(36000000, burst, 250); got != refuses {
			t.Errorf("1/hour burst %d at HZ 250: refused %v, want %v", burst, got, refuses)
		}
	}
	for hz := uint32(1); hz <= 49710; hz++ {
		if factor := hz * creditsPerJiffy(hz); factor > limitCreditFactor || hz == 49710 && factor != limitCreditFactor {
			t.Fatalf("HZ %d: HZ * CREDITS_PER_JIFFY is %d, limitCreditFactor %d", hz, factor, limitCreditFactor)
		}
	}
	took := map[uint32]int{}
	for _, unit := range []string{"second", "minute", "hour", "day"} {
		for _, n := range append(seq(1, 60), 100, 1000, 10000) {
			avg := limitAverage(strconv.Itoa(n) + "/" + unit)
			for burst := uint64(1); burst <= 10000 && avg*burst <= 0xFFFFFFFF; burst++ {
				fits := limitCreditsFit(avg * burst)
				for _, hz := range limitHZ {
					refused := xtLimitRefuses(uint32(avg), uint32(burst), hz)
					if refused && fits {
						t.Fatalf("%d/%s burst %d: literal, and the kernel refuses it at HZ %d", n, unit, burst, hz)
					}
					if refused {
						took[hz]++
					}
				}
			}
		}
	}
	if took[250] != 373 || took[100] != 250 || took[300] != 377 {
		t.Errorf("the kernel refuses %v of the pairs errata took before, want 373 at HZ 250, 250 at 100 and 377 at 300", took)
	}
}

// seq is the numbers lo to hi.
func seq(lo, hi int) []int {
	var out []int
	for n := lo; n <= hi; n++ {
		out = append(out, n)
	}
	return out
}

// multiport reads -p when it reads its ports, so iptables-restore 1.8.11
// refuses a port option of multiport before -p (verify pass 3 of #366,
// X2), and takes -m multiport before -p with its ports after. Planted
// break: extOption not refusing multiport's ports before -p.
func TestMultiportsPortsBeforeTheProtocolAreRefused(t *testing.T) {
	for _, opt := range []string{"--dports 22", "--sports 22", "--ports 22", "--destination-ports 22"} {
		text := "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m multiport " + opt + " -p tcp -j ACCEPT\nCOMMIT\n"
		refused(t, opt, read(t, ipSpec, "rules", text), "rules:3", "before -p, which iptables refuses")
	}
	literal(t, "-p after -m", read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m multiport -p tcp --dports 22 -j ACCEPT\nCOMMIT\n"))
}

// A protocol name that is in neither tool's own table, which each asks
// the host's /etc/protocols for, leaves its rule not literal (verify pass
// 3 of #366, X3): icmp6 both tools refuse on Debian, igmp and gre
// iptables takes from /etc/protocols alone, and nft any name but its
// lower case keywords. A number or a name of the tool's table reads
// literal. Planted breaks: iptablesProtocols holding icmp6; protocolName
// lowering the name before it looks in the table; fieldValue taking a
// quoted name as a keyword.
func TestAProtocolNameOnlyTheHostKnowsIsNotLiteral(t *testing.T) {
	restoreRule := func(spec, p string) string {
		return read(t, spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p "+p+" -j ACCEPT\nCOMMIT\n")
	}
	for _, c := range []struct{ spec, family, p, name string }{
		{ip6Spec, "ip6", "icmp6", "icmp6"}, {ipSpec, "ip", "igmp", "igmp"}, {ipSpec, "ip", "GRE", "gre"},
	} {
		head := "kind=%s family=" + c.family + " table=filter chain=INPUT hook=input policy=accept"
		want(t, c.p, restoreRule(c.spec, c.p), fmt.Sprintf("rules:2 "+head+" verdict=accept\nrules:3 "+head+" protocol=[%s] verdict=accept not literal", "chain", "rule", c.name))
	}
	for _, c := range []struct{ spec, p string }{{ip6Spec, "icmpv6"}, {ip6Spec, "IPv6-ICMP"}, {ipSpec, "TCP"}, {ipSpec, "esp"}, {ipSpec, "0x2f"}} {
		literal(t, c.p, restoreRule(c.spec, c.p))
	}
	for _, stmt := range []string{"meta l4proto icmp6", "ip6 nexthdr icmp6", "meta l4proto Tcp", "meta l4proto TCP", "meta l4proto \"tcp\"", "meta l4proto ipv6-icmp", "meta l4proto { tcp, ipv6-icmp }"} {
		got := read(t, nftSpec, "nftables.conf", nftTable(stmt+" accept"))
		if !strings.Contains(got, "kind=rule") || !strings.HasSuffix(got, "not literal") {
			t.Errorf("%s: read as\n%s\nwant its rule not literal", stmt, got)
		}
	}
	for _, stmt := range []string{"meta l4proto icmpv6", "ip6 nexthdr icmpv6", "meta l4proto igmp", "ip protocol gre", "meta l4proto 6", "meta l4proto { tcp, udp }"} {
		literal(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt+" accept")))
	}
}

// In a table of the family arp nft 1.1.3 refuses a transport header,
// unless a positive meta l4proto of its protocol comes first (verify pass
// 3 of #366, X4). Planted break: checkFamily refusing it whatever comes
// first.
func TestATransportHeaderInArpAfterItsL4proto(t *testing.T) {
	arp := func(stmt string) string {
		return read(t, nftSpec, "nftables.conf", "table arp t {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\t"+stmt+"\n\t}\n}\n")
	}
	for _, stmt := range []string{"meta l4proto tcp tcp dport 22 accept", "meta l4proto 6 tcp flags syn accept", "meta l4proto icmpv6 icmpv6 type echo-request accept"} {
		literal(t, stmt, arp(stmt))
	}
	for _, stmt := range []string{"tcp dport 22 accept", "meta l4proto udp tcp dport 22 accept", "meta l4proto != tcp tcp dport 22 accept", "meta l4proto { tcp, udp } tcp dport 22 accept", "meta l4proto tcp ip saddr 10.0.0.1 accept"} {
		refused(t, stmt, arp(stmt), "nftables.conf:4", "which nft refuses")
	}
}

// After -p of a protocol inverted, the protocol's own match is refused by
// iptables-legacy's kernel (xt_tcpudp's .proto); iptables-nft 1.8.11 loads
// tcp or udp given a port or flags, which it writes as nft's payload, and
// refuses the rest, which it hands to the kernel's match (verify pass 3 of
// #366, X5; measured with both backends under unshare -rn). The first
// read not literal, the rest are refused naming the kernel. Planted
// breaks: invertedMatch refusing every match; invertedMatch taking every
// match.
func TestAMatchAfterItsProtocolInvertedFollowsTheBackends(t *testing.T) {
	rule := func(line string) string { return "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT " + line + "\nCOMMIT\n" }
	for _, c := range []struct{ line, proto string }{
		{"! -p tcp -m tcp --dport 22 -j ACCEPT", "tcp"}, {"! -p udp --dport 53 -j ACCEPT", "udp"},
		{"-m tcp --dport 22 ! -p tcp -j ACCEPT", "tcp"}, {"! -p tcp --syn -j ACCEPT", "tcp"},
	} {
		notLiteralThroughout(t, c.line, ipSpec, "rules", rule(c.line), "a "+c.proto+" match after ! -p "+c.proto+" under iptables-nft alone at rules:3")
	}
	for _, line := range []string{"! -p tcp -m tcp -j ACCEPT", "! -p tcp -m tcp --tcp-option 2 -j ACCEPT", "! -p sctp -m sctp --dport 1 -j ACCEPT", "! -p dccp -m dccp --dport 1 -j ACCEPT"} {
		refused(t, line, read(t, ipSpec, "rules", rule(line)), "rules:3", "the kernel refuses under both backends")
	}
}

// ruleNotLiteral fails the test unless the read loads and each rule's
// record is not literal, as a value the host decides makes it.
func ruleNotLiteral(t *testing.T, name, got string) {
	t.Helper()
	if !strings.Contains(got, "kind=rule") || strings.HasPrefix(got, "error: ") {
		t.Fatalf("%s: read as\n%s\nwant rules", name, got)
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "kind=rule") && !strings.HasSuffix(line, "not literal") {
			t.Errorf("%s: %s, want its rule not literal", name, line)
		}
	}
}

// nft looks the interface of iif and oif up when it loads the file, and
// refuses one the host lacks, so a name other than lo is the host's (verify
// pass 4 of #366, Y1); nft 1.1.3 under unshare -rn, with no eth0, refuses
// each of the first lines. iifname and oifname, lo, and an index load
// unlooked; index 1 is lo, so a vmap keyed by both is refused. Planted
// breaks: ifaceIndexText taking any name; ifaceIndexText keeping 1 as 1.
func TestAnInterfaceNftLooksUpIsNotLiteral(t *testing.T) {
	output := func(stmt string) string {
		return "table inet f {\n\tchain output {\n\t\ttype filter hook output priority 0;\n\t\t" + stmt + "\n\t}\n}\n"
	}
	for _, text := range []string{
		nftTable(`iif "eth0" accept`), nftTable("meta iif eth0 accept"), nftTable(`iif != "eth0" accept`),
		nftTable("iif { lo, eth0 } accept"), "define IF = eth0\n" + nftTable("iif $IF accept"),
		"table inet f {\n\tset s { type iface_index; elements = { eth0 } }\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\tiif @s accept\n\t}\n}\n",
		output(`oif "eth0" accept`), nftTable("iif vmap { lo : accept, eth0 : drop }"),
	} {
		ruleNotLiteral(t, text, read(t, nftSpec, "nftables.conf", text))
	}
	for _, text := range []string{nftTable("iif lo accept"), nftTable(`iif "lo" accept`), nftTable("iif 7 accept"), nftTable(`iifname "eth0" accept`), output("oifname eth0 accept"), output("meta oif { lo } accept")} {
		literal(t, text, read(t, nftSpec, "nftables.conf", text))
	}
	if got := read(t, nftSpec, "nftables.conf", nftTable("iif 1 accept")); !strings.Contains(got, "iif=[lo]") {
		t.Errorf("iif 1: read as\n%s\nwant iif [lo], as nft lists it", got)
	}
	refused(t, "lo and 1", read(t, nftSpec, "nftables.conf", nftTable("iif vmap { lo : accept, 1 : drop }")), "nftables.conf:4", "which nft refuses")
}

// nft_limit_init of Linux 6.12 refuses a rate in packets whose tokens, the
// unit's nanoseconds over the rate times the burst, pass 64 bits
// (EOVERFLOW); older kernels take it, so such a rate is the host's (verify
// pass 4 of #366, Y2). nft 1.1.3 refuses the first lines and loads the
// last, each at its edge. Planted break: packetsFit taking any rate.
func TestAPacketLimitPastTheKernelsTokensIsNotLiteral(t *testing.T) {
	for _, rate := range []string{"1/day burst 213504", "1/week burst 30501", "over 1/week burst 30501", "2/week burst 61002", "1/hour burst 5124096", "1/day burst 4294967295"} {
		notLiteralThroughout(t, rate, nftSpec, "nftables.conf", nftTable("limit rate "+rate+" packets accept"), "the statement limit rate")
	}
	for _, rate := range []string{"1/day burst 213503", "1/week burst 30500", "2/week burst 61001", "1/hour burst 5124095", "1/second burst 4294967295"} {
		literal(t, rate, read(t, nftSpec, "nftables.conf", nftTable("limit rate "+rate+" packets accept")))
	}
}

// A port nft asks /etc/services for is the host's, and nft 1.1.3 loads
// each of these (verify pass 4 of #366, Y3): a quoted name, a quoted
// range, a word led by a letter, - and all (http-alt is Debian's 8080),
// and a number, a - and a name, which its scanner reads as a range, in a
// rule, a set, a vmap and a named set. A word led by a digit that is none
// of these nft refuses. Planted breaks: service refusing a range to a
// name; quotedPort refusing a name; elementSpan refusing a range to a
// name in a named set.
func TestAServiceNameNftLoadsIsNotLiteral(t *testing.T) {
	for _, stmt := range []string{
		`tcp dport "ssh" accept`, `udp dport "domain" accept`, `tcp dport { "ssh", 80 } accept`, "tcp dport 22-http accept",
		"tcp dport 1-ssh accept", "tcp dport { 22-http } accept", `tcp dport 22-"http" accept`, "tcp dport http-alt accept",
		`tcp dport != "ssh" accept`, `tcp dport vmap { "ssh" : accept }`, `tcp dport { 22-"http" } accept`, "tcp dport 0x16-http accept", "tcp dport ssh-http accept",
	} {
		ruleNotLiteral(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)))
	}
	set := "table inet f {\n\tset s { type inet_service; flags interval; elements = { 22-http } }\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\ttcp dport @s accept\n\t}\n}\n"
	ruleNotLiteral(t, "a named set", read(t, nftSpec, "nftables.conf", set))
	if got := read(t, nftSpec, "nftables.conf", nftTable(`tcp dport "22" accept`)); !strings.Contains(got, "dport=[22]") || strings.Contains(got, "not literal") {
		t.Errorf(`"22": read as %s, want dport [22], literal`, got)
	}
	refused(t, "22x", read(t, nftSpec, "nftables.conf", nftTable("tcp dport 22x accept")), "nftables.conf:4", `the port "22x", which nft refuses`)
}

// What nft or the kernel resolves against the host when nft loads the
// file leaves every record of the load not literal, where no rule's record
// carries it: a base chain's device other than lo, which the kernel looks
// up (nft 1.1.3 on Linux 6.12 refuses eth0 under unshare -rn and loads
// lo); an object's block, which errata does not check (a flowtable's
// devices, a ct helper's module, a limit object past the kernel's tokens);
// a set no rule names whose elements errata does not read as literal
// values; and a mark's name, which nft reads from rt_marks. A quoted
// address is read whole, as getaddrinfo reads it. Planted breaks: devices
// noting nothing; object noting nothing; unreadSets noting nothing;
// notANumber refusing a mark's name; quotedAddress cutting a prefix.
func TestWhatNftResolvesAgainstTheHostLeavesTheLoadNotLiteral(t *testing.T) {
	netdev := func(hook string) string {
		return "table netdev f {\n\tchain c {\n\t\ttype filter hook ingress " + hook + " priority 0;\n\t\taccept\n\t}\n}\n"
	}
	member := func(m string) string {
		return "table inet f {\n\t" + m + "\n\tchain input {\n\t\ttype filter hook input priority 0;\n\t\taccept\n\t}\n}\n"
	}
	for _, c := range []struct{ text, cond string }{
		{netdev(`device "eth0"`), `nft loads the device "eth0" at nftables.conf:3 only where the host holds it`},
		{netdev("devices = { lo, eth0 }"), "the device eth0"},
		{"table netdev f {\n\tchain c {\n\t\ttype filter hook ingress priority 0; devices = { eth0 }\n\t\taccept\n\t}\n}\n", "the device eth0 at nftables.conf:3"},
		{member("flowtable ft { hook ingress priority 0; devices = { eth0 } }"), "nft accepts the flowtable ft at nftables.conf:2"},
		{member(`ct helper h { type "ftp" protocol tcp; }`), "the ct helper h"},
		{member("limit l { rate 1/day burst 213504 packets }"), "the limit l"},
		{member("set s { type ipv4_addr; elements = { localhost } }"), "the elements of s, a set no rule names, at nftables.conf:2"},
		{member("set s { type iface_index; elements = { eth0 } }"), "the elements of s"},
		{member("map m { type ipv4_addr : verdict; elements = { 10.0.0.1 : accept } }"), "the elements of m"},
		{nftTable("meta mark foo accept"), "the statement meta mark"},
		{nftTable("ct mark { foo } accept"), "the statement ct mark"},
	} {
		notLiteralThroughout(t, c.text, nftSpec, "nftables.conf", c.text, c.cond)
	}
	for _, text := range []string{
		netdev("device lo"), member("set s { type ipv4_addr; flags interval; elements = { 10.0.0.1, 10.1.0.0/16 } }"),
		member("set s { type iface_index; elements = { lo, 2 } }"), member("set s { type inet_service; elements = { 22 } }"),
		nftTable(`ip saddr "10.0.0.1" accept`), nftTable("meta mark 0x10 accept"),
	} {
		literal(t, text, read(t, nftSpec, "nftables.conf", text))
	}
	for _, stmt := range []string{`ip saddr "10.0.0.0/8" accept`, `ip saddr "localhost" accept`, `ip saddr { "10.0.0.1-10.0.0.9" } accept`} {
		ruleNotLiteral(t, stmt, read(t, nftSpec, "nftables.conf", nftTable(stmt)))
	}
	refused(t, `"::1"`, read(t, nftSpec, "nftables.conf", nftTable(`ip saddr "::1" accept`)), "nftables.conf:4", "which nft refuses")
}

// multiport reads each end of a range alone, a number or else a service
// name, so iptables-restore 1.8.11 loads a range of a number and a name
// under both backends (verify pass 4 of #366, Y4): the name is the
// host's. Planted break: multiPort checking both ends as names when one
// is no number.
func TestAMultiportRangeToAServiceIsNotLiteral(t *testing.T) {
	rule := func(ports string) string {
		return read(t, ipSpec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -m multiport --dports "+ports+" -j ACCEPT\nCOMMIT\n")
	}
	for _, ports := range []string{"22:http", "http:22", "0x16:http", "22,http-alt"} {
		ruleNotLiteral(t, ports, rule(ports))
	}
	refused(t, "2x:http", rule("2x:http"), `the port "2x:http" is no number and no service name`)
}

// iprange cuts its value at the first -, takes one address alone as a
// range of it, and reads each end as xtables_numeric_to_ipaddr does, so
// 10.1 is 10.1.0.0 (verify pass 4 of #366, Y5); iptables-restore 1.8.11
// loads each of these under both backends and refuses the last. Planted
// breaks: addrRange reading each end as netip does; addrRange refusing a
// value with no -.
func TestAnIprangeReadsAsIptablesCompletesIt(t *testing.T) {
	rule := func(spec, rng string) string {
		return read(t, spec, "rules", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m iprange --src-range "+rng+" -j ACCEPT\nCOMMIT\n")
	}
	for _, c := range []struct{ spec, rng, saddr string }{
		{ipSpec, "10.1-10.2", "10.1.0.0-10.2.0.0"}, {ipSpec, "10.0.0.1", "10.0.0.1-10.0.0.1"},
		{ipSpec, "010.0.0.1-10.0.0.2", "8.0.0.1-10.0.0.2"}, {ip6Spec, "::1", "::1-::1"},
	} {
		got := rule(c.spec, c.rng)
		literal(t, c.rng, got)
		if !strings.Contains(got, "saddr=["+c.saddr+"]") {
			t.Errorf("%s: read as\n%s\nwant saddr [%s]", c.rng, got, c.saddr)
		}
	}
	refused(t, "10.0.0.256", rule(ipSpec, "10.0.0.256-10.0.0.2"), "which iptables refuses")
}

// nftMember is a table inet f holding the member m and a base chain whose
// one rule is rule.
func nftMember(m, rule string) string {
	return "table inet f {\n\t" + m + "\n\tchain input {\n\t\ttype filter hook input priority 0; policy drop;\n\t\t" + rule + "\n\t}\n}\n"
}

// A table's flags each switch what the table does: a dormant table
// registers no hook, so its drop policy drops nothing (measured: ping
// answers through it); an owner table goes when nft exits (measured: nft
// list ruleset shows none); kernels before 6.9 refuse persist. nftModelled
// holds none, so each leaves every record not literal, in its own block or
// in a later one, and a word that is no flag nft refuses (verify pass 5 of
// #366, Z1). Planted breaks: tableFlags noting nothing; tableFlags taking
// any word.
func TestATableFlagLeavesTheLoadNotLiteral(t *testing.T) {
	for _, c := range []struct{ text, cond string }{
		{nftMember("flags dormant", "tcp dport 22 accept"), "nft accepts the table flags dormant at nftables.conf:2, which errata does not check"},
		{nftMember("flags owner", "tcp dport 22 accept"), "the table flags owner at nftables.conf:2"},
		{nftMember("flags persist", "tcp dport 22 accept"), "the table flags persist"},
		{nftMember("flags owner,persist", "tcp dport 22 accept"), "the table flags owner"},
		{"table inet f { flags dormant; }\n" + nftMember("", "tcp dport 22 accept"), "the table flags dormant at nftables.conf:1"},
		{"add table inet f { flags dormant; }\nadd chain inet f c { type filter hook input priority 0; policy drop; }\nadd rule inet f c tcp dport 22 accept\n", "the table flags dormant"},
	} {
		notLiteralThroughout(t, c.text, nftSpec, "nftables.conf", c.text, c.cond)
	}
	refused(t, "flags foo", read(t, nftSpec, "nftables.conf", nftMember("flags foo", "accept")), "nftables.conf:2", `"foo" in a table's flags, which nft refuses`)
	refused(t, "flags dormant,foo", read(t, nftSpec, "nftables.conf", nftMember("flags dormant,foo", "accept")), "nftables.conf:2", "which nft refuses")
	literal(t, "a comment", read(t, nftSpec, "nftables.conf", nftMember(`comment "x"`, "accept")))
}

// A chain's members that switch it: flags offload, which nftModelled does
// not hold, as the kernel wants a device that offloads; and a nat chain at
// the priority of conntrack or below, which the kernel refuses
// (nft_chain_parse_hook; measured with nft 1.1.3 under unshare -rn).
// Planted breaks: chainFlags noting nothing; setHook passing a nat chain at
// -200.
func TestWhatSwitchesAChainIsReadAsTheKernelReadsIt(t *testing.T) {
	text := "table netdev n {\n\tchain c {\n\t\ttype filter hook ingress device lo priority 0;\n\t\tflags offload\n\t\taccept\n\t}\n}\n"
	notLiteralThroughout(t, "flags offload", nftSpec, "nftables.conf", text, "the chain flags offload at nftables.conf:4")
	refused(t, "flags foo", read(t, nftSpec, "nftables.conf", "table netdev n {\n\tchain c {\n\t\ttype filter hook ingress device lo priority 0;\n\t\tflags foo\n\t}\n}\n"), "nftables.conf:4", "which nft refuses")
	nat := func(prio string) string {
		return read(t, nftSpec, "nftables.conf", "table ip n {\n\tchain c {\n\t\ttype nat hook prerouting priority "+prio+";\n\t\taccept\n\t}\n}\n")
	}
	refused(t, "nat at -200", nat("-200"), "nftables.conf:3", "the priority -200, which the kernel refuses")
	refused(t, "nat at raw", nat("raw"), "nftables.conf:3", "the priority -300, which the kernel refuses")
	refused(t, "nat at dstnat - 100", nat("dstnat - 100"), "nftables.conf:3", "which the kernel refuses")
	literal(t, "nat at -199", nat("-199"))
	literal(t, "nat at dstnat", nat("dstnat"))
}

// A set's element takes options and statements after its key
// (set_elem_option, set_elem_stmt): a comment errata reads, and checks for
// its 128 bytes; any other, a timeout, an expiry or a counter, nftModelled
// does not hold, so the load is not literal. None glues onto the key, which
// errata once refused as "10.0.0.1commentx" in nft's name (verify pass 5
// of #366, Z2). Planted breaks: cutOptions cutting nothing; noteOptions
// noting nothing; setElement not passing an element's options.
func TestAnElementsOptionsAreReadOrLeftUnchecked(t *testing.T) {
	set := func(members, elems, rule string) string {
		return nftMember("set s {\n\t\ttype ipv4_addr\n\t\t"+members+"\n\t\telements = { "+elems+" }\n\t}", rule)
	}
	got := read(t, nftSpec, "nftables.conf", set("", `10.0.0.1 comment "x", 10.0.0.2`, "ip saddr @s accept"))
	if !strings.Contains(got, "saddr=[10.0.0.1,10.0.0.2] verdict=accept") || strings.Contains(got, "not literal") {
		t.Errorf("a commented element: read as\n%s\nwant saddr=[10.0.0.1,10.0.0.2], literal", got)
	}
	literal(t, "a commented element no rule names", read(t, nftSpec, "nftables.conf", set("", `10.0.0.1 comment "x"`, "accept")))
	literal(t, "an anonymous set", read(t, nftSpec, "nftables.conf", nftMember("", `ip saddr { 10.0.0.1 comment "x", 10.0.0.2 } accept`)))
	refused(t, "a comment of 129 bytes", read(t, nftSpec, "nftables.conf", set("", `10.0.0.1 comment "`+strings.Repeat("a", 129)+`"`, "accept")), "nftables.conf:5", "a comment of 129 bytes, which nft refuses")
	literal(t, "a comment of 128 bytes", read(t, nftSpec, "nftables.conf", set("", `10.0.0.1 comment "`+strings.Repeat("a", 128)+`"`, "accept")))
	for _, c := range []struct{ text, cond string }{
		{set("flags timeout", "10.0.0.1 timeout 10s", "ip saddr @s accept"), "the element timeout at nftables.conf:5"},
		{set("flags timeout", "10.0.0.1 timeout 10s expires 5s", "accept"), "the element timeout"},
		{set("counter", "10.0.0.1 counter packets 1 bytes 2", "ip saddr @s accept"), "the element counter"},
		{nftMember("", "ip saddr { 10.0.0.1 counter } accept"), "the element counter at nftables.conf:5"},
	} {
		notLiteralThroughout(t, c.text, nftSpec, "nftables.conf", c.text, c.cond)
	}
}

// nft reads an IPv6 address with inet_pton, which takes an IPv4 address
// mapped into IPv6, and a quoted one with getaddrinfo, which resolves a
// zone against the host's interfaces and, in an ip match, maps a mapped
// address back to IPv4. nft 1.1.3 loads each of these, which errata
// refused in nft's name (verify pass 5 of #366, Z3). Planted breaks: addrOf
// refusing a mapped address; quotedAddress refusing a zone.
func TestMappedAndScopedIPv6ReadAsNftReadsThem(t *testing.T) {
	ip6 := func(rule string) string {
		return read(t, nftSpec, "nftables.conf", "table ip6 f {\n\tchain c {\n\t\t"+rule+"\n\t}\n}\n")
	}
	for rule, saddr := range map[string]string{
		"ip6 saddr ::ffff:10.0.0.1 accept":                 "saddr=[::ffff:10.0.0.1]",
		`ip6 saddr "::ffff:10.0.0.1" accept`:               "saddr=[::ffff:10.0.0.1]",
		"ip6 saddr { ::ffff:10.0.0.1 } accept":             "saddr=[::ffff:10.0.0.1]",
		"ip6 saddr ::ffff:10.0.0.1/128 accept":             "saddr=[::ffff:10.0.0.1]",
		"ip6 saddr ::ffff:0:0/96 accept":                   "saddr=[::ffff:0.0.0.0/96]",
		"ip6 saddr ::ffff:10.0.0.1-::ffff:10.0.0.9 accept": "saddr=[::ffff:10.0.0.1-::ffff:10.0.0.9]",
	} {
		got := ip6(rule)
		if !strings.Contains(got, saddr+" verdict=accept") || strings.Contains(got, "not literal") {
			t.Errorf("%s: read as\n%s\nwant %s, literal", rule, got, saddr)
		}
	}
	literal(t, "a named set", read(t, nftSpec, "nftables.conf", "table ip6 f {\n\tset s {\n\t\ttype ipv6_addr\n\t\telements = { ::ffff:10.0.0.1 }\n\t}\n\tchain c {\n\t\tip6 saddr @s accept\n\t}\n}\n"))
	for _, rule := range []string{`ip6 saddr "fe80::1%lo" accept`, `ip6 saddr "fe80::1%1" accept`, `ip6 saddr "fe80::1%eth0" accept`} {
		ruleNotLiteral(t, rule, ip6(rule))
	}
	ruleNotLiteral(t, "a mapped address in ip", read(t, nftSpec, "nftables.conf", "table ip f {\n\tchain c {\n\t\tip saddr \"::ffff:10.0.0.1\" accept\n\t}\n}\n"))
	refused(t, "an IPv4 address in ip6", ip6("ip6 saddr 10.0.0.1 accept"), "nftables.conf:3", "which nft refuses")
}

// nft refuses an interface name of iifname or oifname of 16 bytes or more,
// a * that ends it counted, an empty one and a lone * (expr_evaluate_string),
// in a rule, a vmap and a set, and errata refuses each as it does (verify
// pass 5 of #366, Z4). Planted breaks: checkIfname taking 16 bytes;
// checkIfname taking a lone *; checkElements not checking an ifname set.
func TestAnInterfaceNameNftRefusesIsRefused(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	for _, rule := range []string{
		`iifname "` + a(16) + `" accept`, `iifname "` + a(17) + `" accept`, `oifname "` + a(16) + `" accept`,
		`iifname "` + a(15) + `*" accept`, `iifname "*" accept`, `iifname "" accept`,
		`iifname vmap { "` + a(16) + `" : accept }`, `iifname { "a", "` + a(16) + `" } accept`,
	} {
		refused(t, rule, read(t, nftSpec, "nftables.conf", nftMember("", rule)), "nftables.conf:5", "which nft refuses")
	}
	for _, rule := range []string{"iifname @s accept", "accept"} {
		text := nftMember("set s {\n\t\ttype ifname\n\t\telements = { \""+a(16)+"\" }\n\t}", rule)
		refused(t, "a named set: "+rule, read(t, nftSpec, "nftables.conf", text), "nftables.conf:4", "of 16 bytes, which nft refuses")
	}
	for _, rule := range []string{`iifname "` + a(15) + `" accept`, `iifname "a*" accept`, `iifname "\*" accept`, `oifname "` + a(14) + `*" accept`} {
		literal(t, rule, read(t, nftSpec, "nftables.conf", nftMember("", rule)))
	}
}

// A set's members and the comments of every block, as nft and the kernel
// check them (verify pass 5 of #366, Z5): a comment of 129 bytes is
// refused on a rule, a chain, a table and a set (comment_spec); a flag or
// a policy nft's grammar does not take is refused; a size, a timeout, a
// gc-interval and a statement other than a bare counter nftModelled does
// not hold, so the load is not literal. Planted breaks: checkComment taking
// 129 bytes; checkMemberWords taking any word; setMember passing a size
// over; statefulMember noting a bare counter.
func TestASetsMembersAndCommentsAreCheckedAsNftChecksThem(t *testing.T) {
	long := `comment "` + strings.Repeat("a", 129) + `"`
	for name, c := range map[string]struct{ text, at string }{
		"a rule's comment":  {nftMember("", "accept "+long), "nftables.conf:5"},
		"a chain's comment": {"table inet f {\n\tchain c {\n\t\t" + long + "\n\t}\n}\n", "nftables.conf:3"},
		"a table's comment": {nftMember(long, "accept"), "nftables.conf:2"},
		"a set's comment":   {nftMember("set s {\n\t\ttype ipv4_addr\n\t\t"+long+"\n\t}", "accept"), "nftables.conf:4"},
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", c.text), c.at, "a comment of 129 bytes, which nft refuses")
	}
	set := func(member string) string {
		return nftMember("set s {\n\t\ttype ipv4_addr\n\t\t"+member+"\n\t\telements = { 10.0.0.1 }\n\t}", "ip saddr @s accept")
	}
	refused(t, "policy foo", read(t, nftSpec, "nftables.conf", set("policy foo")), "nftables.conf:4", `"foo" in the policy of a set, which nft refuses`)
	refused(t, "flags foo", read(t, nftSpec, "nftables.conf", set("flags foo")), "nftables.conf:4", `"foo" in the flags of a set, which nft refuses`)
	for _, m := range []string{"policy memory", "flags constant", "counter", `comment "` + strings.Repeat("a", 128) + `"`} {
		literal(t, m, read(t, nftSpec, "nftables.conf", set(m)))
	}
	for m, cond := range map[string]string{
		"size 1": "the set size at nftables.conf:4", "gc-interval 1m": "the set gc-interval", "timeout 1h": "the set timeout",
		"quota 10 mbytes": "the statement quota of a set", "counter packets 1 bytes 2": "the statement counter of a set",
	} {
		notLiteralThroughout(t, m, nftSpec, "nftables.conf", set(m), cond)
	}
}

// A command of nft's grammar that nftModelled does not hold, such as add
// counter, delete set or list ruleset, is passed over and leaves the load
// not literal, where errata refused it as one it does not read. Planted
// break: command refusing a verb and object nftModelled does not hold.
func TestACommandErrataDoesNotModelLeavesTheLoadNotLiteral(t *testing.T) {
	for cmd, cond := range map[string]string{
		"add counter inet f k":                 "the command add counter at nftables.conf:10",
		"add quota inet f q { 10 mbytes }":     "the command add quota",
		"delete set inet f s":                  "the command delete set",
		"delete rule inet f input handle 9999": "the command delete rule",
		"list ruleset":                         "the command list ruleset",
	} {
		text := nftMember("set s {\n\t\ttype ipv4_addr\n\t}", "accept") + cmd + "\n"
		notLiteralThroughout(t, cmd, nftSpec, "nftables.conf", text, cond)
	}
	refused(t, "insert table", read(t, nftSpec, "nftables.conf", "insert table inet f\n"), "nftables.conf:1", "which nft refuses")
}

// Every statement whose values checkStatement checks is a key of
// nftModelled, so the allowlist and the check stay one list. Planted
// break: an entry of statementTypes with no key.
func TestEveryCheckedStatementIsModelled(t *testing.T) {
	for head := range statementTypes {
		if _, ok := nftModelled["statement "+head]; !ok {
			t.Errorf("checkStatement checks %q, which nftModelled does not hold", head)
		}
	}
}

// literalElement reads each type of a set's key as nft reads it: a value
// the host resolves, a quoted protocol or an index past lo for one, is not
// literal, and neither is a type errata does not read. Planted break:
// literalElement taking any index.
func TestLiteralElementReadsEachKeyType(t *testing.T) {
	for _, c := range []struct {
		typ  string
		e    tok
		want bool
	}{
		{"ifname", tok{kind: tString, text: "eth0"}, true}, {"ifname", tok{kind: tString, text: "*"}, false},
		{"ipv4_addr", tok{kind: tWord, text: "10.0.0.1"}, true}, {"ipv4_addr", tok{kind: tString, text: "10.0.0.1"}, false},
		{"inet_service", tok{kind: tWord, text: "ssh"}, false}, {"iface_index", tok{kind: tWord, text: "lo"}, true},
		{"iface_index", tok{kind: tWord, text: "eth0"}, false}, {"inet_proto", tok{kind: tWord, text: "tcp"}, true},
		{"inet_proto", tok{kind: tString, text: "tcp"}, false}, {"mark", tok{kind: tWord, text: "1"}, false},
	} {
		if got := literalElement(c.typ, c.e); got != c.want {
			t.Errorf("literalElement(%s, %q): %v, want %v", c.typ, c.e.text, got, c.want)
		}
	}
}
