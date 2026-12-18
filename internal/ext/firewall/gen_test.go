package firewall

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The oracle's cases are rulesets made from the grammar errata reads, each
// written with a fixed seed, and some of them broken on purpose: a
// separator dropped, a brace lost, a word a statement does not start with,
// a CR; and nftables trees of several files with includes.
// testdata/oracle/run.py hands each to the tools and records what they
// did; TestTheReaderAgreesWithTheTools compares errata's read with it.
// The cases are written again with
//
//	ERRATA_FIREWALL_CASES=1 go test -run TestWriteOracleCases ./internal/ext/firewall/
//
// and run.py run after it on a host with nft and iptables.

// caseSep is the line that ends each case in a cases file: a comment to
// both tools, so a case is the same bytes alone and in the file.
const caseSep = "#---- case end"

// nftCases, restoreCases and treeCases are how many cases each file
// holds.
const (
	nftCases     = 1000
	restoreCases = 1000
	treeCases    = 400
	formCases    = 200 // of nft and restore each, from genNftForm and genRestoreForm
)

// fileSep leads each file of a tree case, followed by its path.
const fileSep = "#---- file "

func TestWriteOracleCases(t *testing.T) {
	if os.Getenv("ERRATA_FIREWALL_CASES") == "" {
		t.Skip("set ERRATA_FIREWALL_CASES to write the oracle's cases again")
	}
	write := func(name string, n int, gen, form func(*rand.Rand) string, grammar []string) {
		r := rand.New(rand.NewPCG(366, uint64(len(name))))
		var b strings.Builder
		for range n {
			b.WriteString(gen(r))
			b.WriteString(caseSep + "\n")
		}
		for _, c := range handCases[name] {
			b.WriteString(c + caseSep + "\n")
		}
		// The forms come last, from a stream of their own, so the cases
		// before them stay as they were.
		fr := rand.New(rand.NewPCG(367, uint64(len(name))))
		for range map[bool]int{true: 0, false: formCases}[form == nil] {
			b.WriteString(form(fr))
			b.WriteString(caseSep + "\n")
		}
		// The grammar's cases come after the forms, for the same reason.
		for _, c := range grammar {
			b.WriteString(c + caseSep + "\n")
		}
		if err := os.WriteFile(filepath.Join("testdata", "oracle", name), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("nft-cases.txt", nftCases, genNft, genNftForm, genNftGrammar(rand.New(rand.NewPCG(368, 0))))
	write("restore-cases.txt", restoreCases, genRestore, genRestoreForm, slices.Concat(casesOf("restore-verify7-cases.txt"), lostCases("restore")))
	write("tree-cases.txt", treeCases, genTree, nil, nil)
}

// handCases are written after the generated cases of each file: the
// inputs of review 1 of #366, each of which errata once misread.
var handCases = map[string][]string{
	"nft-cases.txt": {
		"table ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.0/8 }\n\t}\n\tchain c {\n\t\tip saddr @s accept\n\t}\n}\n",
		"define x = 10.0.0.1 tcp dport 22\ntable ip t {\n\tchain c {\n\t\tip saddr $x accept\n\t}\n}\n",
		"define x = saddr\ntable ip t {\n\tchain c {\n\t\tip $x 10.0.0.1 accept\n\t}\n}\n",
		"flush ruleset\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0;\n\t\tjump s\n\t}\n}\ntable inet f {\n\tchain s {\n\t}\n}\n",
		"table inet f {\n\tchain i {\n\t}\n}\ncreate table inet f\n",
		"table inet f {\n\tchain i {\n\t}\n}\ncreate chain inet f i\n",
		"table ip t {\n\tchain c {\n\t\ttcp dport vmap { 20-30 : accept, 22 : drop }\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr vmap { 10.0.0.1 : accept, 0.0.0.0/0 : drop }\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t}\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t}\n}\n",
		"table ip t {\n\tmap m {\n\t\ttype inet_service : verdict\n\t\telements = { 22 : accept, 80 : drop }\n\t}\n\tchain c {\n\t\ttcp dport vmap @m\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr & 255.0.0.0 == 10.0.0.0 accept\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\ttype filter hook input priority 0; policy drop;\n\t}\n}\ntable ip t {\n\tchain c {\n\t\tpolicy accept;\n\t}\n}\n",
		"define a = { 10.0.0.1 }\ndefine b = { $a, 10.0.0.2 }\ntable ip t {\n\tchain c {\n\t\tip saddr { $b, 10.0.0.3 } accept\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr 10.0.0.1 \\\n\t\t# x\n\t\ttcp dport 22 accept\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\ndefine n = 10.0.0.1\n",
		"define n = 10.0.0.1\nundefine n\ntable ip t {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\n",
		"table ip a {\n\tdefine n = 10.0.0.1\n}\ntable ip b {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr 10.1 accept\n\t}\n}\n",
		"table ip t {\n\tset s {\n\t\ttype inet_service\n\t\telements = { 22 }\n\t}\n\tchain c {\n\t\tip saddr @s accept\n\t}\n}\n",
		"table ip t {\n\tchain c {\n\t\tip saddr 0.0.0.0/0 tcp dport 22 accept\n\t\tip saddr 10.0.0.1/0 accept\n\t}\n}\n",
	},
	"restore-cases.txt": {
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -m multiport --sports 1:2 --dports 22 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -m comment --comment 'a b' -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp --dport 22 -m comment --comment x --dpo 23 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -p tcp -j ACCEPT\n-A INPUT -p tcp -m tcp --sou 172.20.0.0/16 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n:ufw-user-input - [0:0]\n-A ufw-user-input -p tcp --dpo 8443 -j ACCEPT\n-A INPUT -p tcp -m tcp --sp 22 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s 10.0.0.0/8 -m iprange --src-range 172.20.0.1-172.20.0.5 -p tcp --dport 22 -j ACCEPT\n-A INPUT ! -s 10.0.0.1 -m iprange --src-range 172.20.0.1-172.20.0.5 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT \"!\" -s 10.0.0.1 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s 10.0.0.1/33 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s ::1 -j ACCEPT\nCOMMIT\n",
		"# ip6tables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s 10.0.0.1 -j ACCEPT\nCOMMIT\n",
		"# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -s 10.0.0.0/8,0.0.0.0/0 -j ACCEPT\nCOMMIT\n",
	},
}

// nftForms are the forms around a statement errata checks that it reads
// or leaves unchecked: masks, negations, verdict maps, orders and ranges
// after it (verify pass 2 of #366, W1), some with a value nft refuses.
var nftForms = []string{
	"tcp flags & (fin|syn|rst|ack) != syn ct state new drop", "tcp flags & (fin|syn|rst|ack) == syn accept",
	"tcp flags & syn == syn accept", "tcp flags & (syn|akc) == syn accept", "tcp flags ! syn accept",
	"tcp flags syn / syn,ack accept", "tcp flags > syn accept",
	"ct state vmap { established : accept, related : accept, invalid : drop }",
	"ct state vmap { established : accept, relatd : accept }", "ct state & established == established accept",
	"ct state < new accept", "ct mark & 0xff == 1 accept", "meta mark & 0xff == 0x1 accept",
	"meta mark > 0xffffffff accept", "meta mark < 0x100000000 accept", "ct mark >= 1 accept",
	"ip ttl < 5 drop", "ip ttl < 256 drop", "ip ttl > 255 drop", "ip ttl <= 255 drop", "ip ttl ge 300 drop",
	"ip ttl lt foo drop", "ip ttl < { 5 } drop", "ip ttl < 5,6 drop", "ip ttl 1-5 drop", "ip ttl 5 - 6 drop",
	"ip ttl != 1 drop", "ip6 hoplimit > 254 accept", "ip6 hoplimit < 256 accept", "ct state new accept",
	"ct mark 1 accept", "ct state established,related accept",
}

// genNftForm writes a ruleset of one chain whose rule holds a form of
// nftForms, in a table of a family the kernel may restrict it in (ct in
// netdev or bridge, W2).
func genNftForm(r *rand.Rand) string {
	family := pick(r, "inet", "inet", "ip", "ip6", "netdev", "bridge")
	chain := "type filter hook input priority 0;"
	if family == "netdev" {
		chain = "type filter hook ingress device \"lo\" priority 0;"
	}
	return fmt.Sprintf("flush ruleset\ntable %s t {\n\tchain c {\n\t\t%s\n\t\t%s\n\t}\n}\n", family, chain, pick(r, nftForms...))
}

// restoreForms are lines whose match or target the kernel restricts by
// table, hook or protocol, or checks beyond what iptables does (verify
// pass 2 of #366, W2), and lines of extensions errata models whole.
var restoreForms = []string{
	"-j CT --notrack", "-j NOTRACK", "-m conntrack --ctstate NEW -j CT --notrack", "-j ECN --ecn-tcp-remove",
	"-j CHECKSUM --checksum-fill", "-j CONNSECMARK --save", "-j TCPMSS --clamp-mss-to-pmtu",
	"-p tcp --syn -j TCPMSS --clamp-mss-to-pmtu", "-m rpfilter -j DROP", "-m socket -j ACCEPT",
	"-m addrtype --src-type LOCAL --limit-iface-in -j ACCEPT", "-m addrtype --dst-type BROADCAST -j DROP",
	"-m addrtype --dst-type LOCAL -j RETURN", "-m recent --name x --set --seconds 5 -j ACCEPT",
	"-m recent --name x --set --hitcount 3 -j ACCEPT", "-m recent --name x --set --hitcount 0 -j ACCEPT",
	"-m recent --name x --update --seconds 60 --hitcount 4 -j DROP", "-m recent --name x --set -j ACCEPT",
	"-m limit --limit 3/s --limit-burst 0 -j ACCEPT", "-m limit --limit 1/day --limit-burst 10000 -j ACCEPT",
	"-m limit --limit 3/min --limit-burst 10 -j LOG", "-m icmp --icmp-type 8 -j ACCEPT",
	"-p icmp -m icmp --icmp-type 8 -j ACCEPT", "-j MASQUERADE", "-p tcp -j REDIRECT --to-ports 8080",
	"-j TRACE", "-m owner --uid-owner 0 -j ACCEPT", "-j MARK --set-mark 1", "-j LOG --log-uid",
	"-m conntrack --ctstate NEW -j ACCEPT", "-p tcp -j REJECT --reject-with tcp-reset",
}

// genRestoreForm writes a file of one table whose rule, in a builtin chain
// or a user chain a builtin chain jumps to, holds a line of restoreForms.
func genRestoreForm(r *rand.Rand) string {
	v6r := r.IntN(3) == 0
	table := pick(r, "filter", "filter", "raw", "mangle", "nat")
	chain := pick(r, builtinChains[table]...)
	var b strings.Builder
	b.WriteString(map[bool]string{true: "# ip6tables\n", false: "# iptables\n"}[v6r])
	fmt.Fprintf(&b, "*%s\n:%s ACCEPT [0:0]\n", table, chain)
	line := pick(r, restoreForms...)
	if r.IntN(4) == 0 {
		fmt.Fprintf(&b, ":F - [0:0]\n-A F %s\n-A %s -j F\n", line, chain)
	} else {
		fmt.Fprintf(&b, "-A %s %s\n", chain, line)
	}
	b.WriteString("COMMIT\n")
	return b.String()
}

// pick is one of xs.
func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

// v4 and v6 are addresses, prefixes (some with host bits set) and ranges
// of each family that do not overlap one another.
var (
	v4 = []string{"10.0.0.1", "10.1.0.0/16", "10.2.3.4/16", "198.51.100.0/24", "172.16.0.1-172.16.0.9", "203.0.113.7/32", "0.0.0.0/0"}
	v6 = []string{"2001:db8::1", "2001:db8:1::/48", "fd00::/8", "fe80::1-fe80::9", "2001:db8:2::5/128", "::/0"}
)

// genNft writes one nftables ruleset.
func genNft(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(3) == 0 {
		b.WriteString("flush ruleset\n")
	}
	// risky is a case that may hold the forms nft refuses or errata
	// once misread; the others keep to forms both read, so that most
	// cases compare records field by field.
	risky := r.IntN(3) == 0
	if !risky || r.IntN(2) == 0 {
		def := nftDefines[0]
		if risky {
			def = pick(r, nftDefines...)
		}
		b.WriteString(def + "define port = 22\n")
	}
	family := pick(r, "ip", "ip6", "inet", "inet")
	if risky && r.IntN(4) == 0 {
		fmt.Fprintf(&b, "create table %s t\n", family)
	}
	fmt.Fprintf(&b, "table %s t {\n", family)
	if r.IntN(3) == 0 {
		b.WriteString(genNftSet(r, family, risky))
	}
	if risky && r.IntN(3) == 0 {
		b.WriteString("\tmap m {\n\t\ttype inet_service : verdict\n\t\telements = { " + pick(r, "22 : accept, 80 : drop", "20-30 : accept, 22 : drop", "22 : accept, 22 : drop") + " }\n\t}\n")
	}
	hook := pick(r, "input", "forward", "output")
	fmt.Fprintf(&b, "\tchain c {\n\t\ttype filter hook %s priority %s;", hook, pick(r, "0", "filter", "-100", "filter + 10"))
	policies := []string{"", " policy drop;", " policy accept;"}
	if risky {
		policies = append(policies, " policy drop; policy accept;")
	}
	b.WriteString(pick(r, policies...) + "\n")
	for range r.IntN(5) + 1 {
		b.WriteString("\t\t" + genNftRule(r, family, hook, risky) + pick(r, "\n", ";\n", "\n\n", "\n"))
	}
	b.WriteString("\t}\n\tchain d {\n\t\t" + genNftRule(r, family, hook, risky) + "\n\t}\n")
	if r.IntN(3) == 0 {
		b.WriteString("\tchain e {\n\t\tcounter\n\t}\n")
	}
	b.WriteString("}\n")
	switch r.IntN(map[bool]int{true: 4, false: 16}[risky]) {
	case 0:
		fmt.Fprintf(&b, "table %s t {\n\tchain e {\n\t\tcounter\n\t}\n\tchain c {\n\t\tpolicy %s;\n\t}\n}\n", family, pick(r, "accept", "drop"))
	case 1:
		fmt.Fprintf(&b, "%s table %s t\n", pick(r, "create", "add"), family)
	case 2:
		fmt.Fprintf(&b, "add chain %s t e\n", family)
	}
	if r.IntN(4) == 0 {
		fmt.Fprintf(&b, "add rule %s t c %s\n", family, genNftRule(r, family, hook, risky))
	}
	return mutate(r, b.String(), 5)
}

// nftDefines are the defines a ruleset may start with: values nft takes
// and values it refuses, and one of each that holds a set of another
// define.
var nftDefines = []string{
	"define admin = { 10.0.0.0/8, 198.51.100.0/24 }\n",
	"define admin = { 10.0.0.0/8, 198.51.100.0/24 }\n",
	"define inner = { 10.0.0.0/8 }\ndefine admin = { $inner, 198.51.100.0/24 }\n",
	"define admin = 10.0.0.0/8, 198.51.100.0/24\n",
	"define admin = 10.0.0.1 10.0.0.2\n",
	"define admin = accept\n",
	"define admin = @s\n",
	"define admin = 10.0.0.1 tcp dport 22\n",
}

// genNftSet writes the set s of a table of family: its flags as nft
// wants them or not, and elements that overlap or repeat now and then.
func genNftSet(r *rand.Rand, family string, risky bool) string {
	addr := pick(r, "10.9.0.1, 10.9.0.2", "10.8.0.0/16", "10.9.0.1, 10.9.0.1", "0.0.0.0/0, 10.9.0.1")
	if risky {
		addr = pick(r, addr, "10.8.0.0/16, 10.8.1.0/24", "10.8.0.0/16, 10.8.0.0/16")
	}
	if family == "ip6" {
		addr = pick(r, "2001:db8:9::1, 2001:db8:9::2", "2001:db8::/32, 2001:db8:1::/48")
	}
	typ := map[bool]string{true: "ipv6_addr", false: "ipv4_addr"}[family == "ip6"]
	flags := pick(r, "\t\tflags interval\n", "\t\tflags interval\n\t\tauto-merge\n")
	if risky {
		flags = pick(r, flags, "")
	}
	if risky && r.IntN(4) == 0 {
		typ = "inet_service"
	}
	return fmt.Sprintf("\tset s {\n\t\ttype %s\n%s\t\telements = { %s }\n\t}\n", typ, flags, addr)
}

// genNftRule writes one rule of a chain at hook in a table of family.
func genNftRule(r *rand.Rand, family, hook string, risky bool) string {
	var parts []string
	kinds := r.Perm(7)[:r.IntN(3)+1]
	for _, k := range kinds {
		parts = append(parts, genNftMatch(r, family, hook, k, risky))
	}
	if r.IntN(4) == 0 {
		parts = append(parts, pick(r, "counter", "log prefix \"fw \"", "ct state established,related", "ct state new"))
	}
	verdicts := []string{"accept", "drop", "return", "jump d", "goto d", "", "reject", "counter accept", "tcp dport vmap { 25 : drop, 26 : accept }", "tcp dport vmap { 22 : accept, 22 : accept }"}
	if risky {
		verdicts = append(verdicts, "jump e", "tcp dport vmap @m", "tcp dport vmap { 20-30 : accept, 22 : drop }")
	}
	verdict := pick(r, verdicts...)
	if verdict != "" {
		parts = append(parts, verdict)
	}
	if r.IntN(6) == 0 {
		parts = append(parts, "comment \"why\"")
	}
	if len(parts) > 1 && r.IntN(10) == 0 {
		// A comment line after a continuation, which joins the lines
		// on either side of it.
		i := r.IntN(len(parts)-1) + 1
		return strings.Join(parts[:i], " ") + " \\\n\t\t# note\n\t\t" + strings.Join(parts[i:], " ")
	}
	return strings.Join(parts, " ")
}

// genNftMatch writes one match of a rule.
func genNftMatch(r *rand.Rand, family, hook string, kind int, risky bool) string {
	l3 := family
	if family == "inet" {
		l3 = pick(r, "ip", "ip6")
	}
	addrs := v4
	if l3 == "ip6" {
		addrs = v6
	}
	op := pick(r, "", "", "== ", "!= ")
	if r.IntN(8) == 0 {
		kind = r.IntN(7) // now and then a second match on a field
	}
	switch kind {
	case 0, 1:
		v := pick(r, addrs...)
		switch r.IntN(4) {
		case 0:
			v = "{ " + pick(r, addrs[:3]...) + ", " + addrs[3] + " }"
		case 1:
			switch {
			case l3 == "ip" && risky:
				v = pick(r, "$admin", "@s", v, "{ $admin, 10.3.0.1 }", "10.1", "& 255.0.0.0 == 10.0.0.0", "1nosuch.example")
			case l3 == "ip":
				v = pick(r, "$admin", "@s", v, "{ $admin, 10.3.0.1 }")
			}
		}
		if strings.HasPrefix(v, "&") {
			op = ""
		}
		return l3 + " " + pick(r, "saddr", "daddr") + " " + op + v
	case 2:
		return protoMatch(r, family, l3, op)
	case 3, 4:
		v := pick(r, "22", "1000-2000", "{ 80, 443 }", "0x16", "017", "$port", "< 1024", ">= 1024")
		if strings.HasPrefix(v, "<") || strings.HasPrefix(v, ">") {
			op = ""
		}
		return pick(r, "tcp", "udp", "th", "sctp") + " " + pick(r, "dport", "sport") + " " + op + v
	case 5:
		if hook == "output" {
			return "oifname " + op + pick(r, "lo", "\"eth0\"", "\"wg*\"")
		}
		return "iifname " + op + pick(r, "lo", "\"eth0\"", "\"wg*\"")
	}
	return "meta iifname " + op + "\"br0\""
}

// protoMatch writes a match on the transport protocol.
func protoMatch(r *rand.Rand, family, l3, op string) string {
	v := pick(r, "tcp", "udp", "6", "17", "icmp", "{ tcp, udp }")
	switch {
	case family == "inet" || r.IntN(2) == 0:
		return "meta l4proto " + op + v
	case l3 == "ip":
		return "ip protocol " + op + v
	}
	return "ip6 nexthdr " + op + v
}

// genRestore writes one iptables-restore file, for iptables or, at random,
// ip6tables: the file's first line is a comment naming which.
func genRestore(r *rand.Rand) string {
	v6r := r.IntN(3) == 0
	var b strings.Builder
	b.WriteString(map[bool]string{true: "# ip6tables\n", false: "# iptables\n"}[v6r])
	table := pick(r, "filter", "filter", "filter", "nat", "mangle")
	b.WriteString("*" + table + "\n")
	chains := builtinChains[table]
	for _, c := range chains {
		if r.IntN(4) != 0 {
			fmt.Fprintf(&b, ":%s %s [0:0]\n", c, pick(r, "ACCEPT", "DROP", "ACCEPT"))
		}
	}
	b.WriteString(":ufw-user-input - [0:0]\n")
	risky := r.IntN(3) == 0 // as in genNft
	for range r.IntN(6) + 1 {
		if r.IntN(5) == 0 {
			b.WriteString("### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in\n")
		}
		chain := pick(r, append([]string{"ufw-user-input"}, chains...)...)
		b.WriteString(genRestoreRule(r, table, chain, v6r, risky) + "\n")
	}
	b.WriteString("COMMIT\n")
	return mutate(r, b.String(), 5)
}

// genRestoreRule writes one command line of chain.
func genRestoreRule(r *rand.Rand, table, chain string, v6r, risky bool) string {
	cmd := pick(r, "-A", "-A", "-A", "-I")
	parts := []string{cmd, chain}
	if cmd == "-I" && r.IntN(2) == 0 {
		parts = append(parts, "1")
	}
	addr := func() string {
		if v6r {
			return pick(r, "2001:db8::1", "2001:db8::/32", "fd00::1/8", "::/0", "2001:db8::1,fd00::/8")
		}
		v4 := []string{"10.0.0.1", "10.1", "10.2.3.4/16", "198.51.100.0/255.255.255.0", "0.0.0.0/0", "10.0.0.0/8,172.16.0.0/12", "0/0", "10.0.0.0/8,0/0", "10.0.0.1/0x8", "010.0.0.1", "22"}
		if risky {
			v4 = append(v4, "10.0.0.1/33", "10.0.0.1/08", "10.0.0.0/255.0.255.0", "::1", "0x16")
		}
		return pick(r, v4...)
	}
	proto := ""
	if r.IntN(3) != 0 {
		proto = pick(r, "tcp", "udp", "TCP", "6", "icmp", "all")
		parts = append(parts, pick(r, "", "! ")+"-p", proto)
	}
	if r.IntN(2) == 0 {
		spellings := []string{"-s", "--source", "-d", "--dst", "--so", "--des", "--src"}
		if risky {
			spellings = append(spellings, "--d")
		}
		parts = append(parts, pick(r, "", "", "! ", "\"!\" ")+pick(r, spellings...), addr())
	}
	if (proto == "tcp" || proto == "udp" || proto == "6") && r.IntN(3) != 0 {
		spellings := []string{"--dport", "--sport", "--destination-port", "--dpo", "--sp", "--destination-p"}
		if risky {
			spellings = append(spellings, "--sou")
		}
		parts = append(parts, pick(r, "", "-m tcp ", "-m udp ")+pick(r, "", "! ")+pick(r, spellings...), pick(r, "22", "1000:2000", ":1024", "1024:", "0x16", "017"))
	}
	if r.IntN(4) == 0 {
		matches := []string{"-m multiport --dports 22,80:90", "-m conntrack --ctstate NEW", "-m comment --comment \"a b\"", "-m iprange --src-range 10.0.0.1-10.0.0.9", "-m limit --limit 3/min",
			"-m iprange --dst-range 10.0.0.1-10.0.0.9 --src-range 10.1.0.1-10.1.0.2"}
		if risky {
			matches = append(matches, "-m multiport --sports 1:2 --dports 22", "-m comment --comment 'a b'", "-m comment --comment x --dpo 23", "-m multiport --po 22")
		}
		parts = append(parts, pick(r, matches...))
	}
	if r.IntN(3) == 0 {
		parts = append(parts, ifaceOption(r, chain), pick(r, "eth0", "wg+", "lo"))
	}
	if t := genTarget(r, table, proto); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, " ")
}

// ifaceOption is -i or -o, mostly the one the chain's hook takes.
func ifaceOption(r *rand.Rand, chain string) string {
	switch {
	case r.IntN(8) == 0:
		return pick(r, "-i", "-o")
	case chain == "INPUT" || chain == "PREROUTING":
		return "-i"
	case chain == "OUTPUT" || chain == "POSTROUTING":
		return "-o"
	}
	return pick(r, "-i", "-o")
}

// genTarget is a target, mostly one the table takes.
func genTarget(r *rand.Rand, table, proto string) string {
	common := []string{"-j ACCEPT", "-j RETURN", "-j ufw-user-input", "-j LOG --log-prefix \"[UFW] \"", "", "-g ufw-user-input"}
	if r.IntN(8) == 0 {
		return pick(r, "-j BOGUS", "-j accept", "-j REJECT --reject-with tcp-reset", "-j DROP", "-j MASQUERADE")
	}
	switch {
	case table == "filter" && proto == "tcp":
		common = append(common, "-j DROP", "-j REJECT --reject-with tcp-reset", "-j REJECT")
	case table == "filter":
		common = append(common, "-j DROP", "-j REJECT")
	case table == "mangle":
		common = append(common, "-j DROP", "-j MARK --set-mark 1")
	}
	return pick(r, common...)
}

// mutate breaks text one time in n: a line end lost, a brace or a
// bracket dropped, a word put before a line, a CR, a line repeated or a
// line dropped.
func mutate(r *rand.Rand, text string, n int) string {
	if r.IntN(n) != 0 {
		return text
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	i := r.IntN(len(lines))
	switch r.IntN(6) {
	case 0:
		if i+1 < len(lines) {
			lines[i] += " " + lines[i+1]
			lines = append(lines[:i+1], lines[i+2:]...)
		}
	case 1:
		lines[i] = strings.Replace(strings.Replace(lines[i], "}", "", 1), "{", "", 1)
	case 2:
		lines[i] = pick(r, "bogus ", "-X ", "policy ", "accept ") + lines[i]
	case 3:
		lines[i] += "\r"
	case 4:
		lines = append(lines[:i+1], lines[i:]...)
	default:
		lines = append(lines[:i], lines[i+1:]...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// splitCases are the cases of a cases file, each with its index.
func splitCases(data string) []string {
	parts := strings.Split(data, caseSep+"\n")
	return parts[:len(parts)-1]
}

// genTree writes one nftables tree: /etc/nftables.conf and the files it
// includes, each led by fileSep and its path under etc. The forms are
// those of a split config: a wildcard include, which /etc reads twice, an
// include by name or by an absolute path, nested includes, a chain or a
// define one file declares and another uses, before or after it.
func genTree(r *rand.Rand) string {
	var main strings.Builder
	if r.IntN(3) != 0 {
		main.WriteString("flush ruleset\n")
	}
	if r.IntN(3) == 0 {
		main.WriteString("define admin = { 10.0.0.0/8 }\n")
	}
	early := r.IntN(2) == 0
	include := "include \"" + pick(r, "nftables.d/*.nft", "nftables.d/*.nft", "nftables.d/*.nft", "/etc/nftables.d/*.nft", "nftables.d/a.nft", "/etc/nftables.d/a.nft",
		pick(r, "./nftables.d/a.nft", "nftables.d/none*.nft", "missing.nft")) + "\"\n"
	if early {
		main.WriteString(include)
	}
	main.WriteString("table inet f {\n\tchain input {\n\t\ttype filter hook input priority 0; policy drop;\n")
	for range r.IntN(3) + 1 {
		main.WriteString("\t\t" + pick(r, "jump services", "ip saddr $admin accept", "tcp dport $web accept", "ip saddr @blocked drop", "tcp dport 22 accept", "iifname lo accept") + "\n")
	}
	main.WriteString("\t}\n")
	if r.IntN(3) == 0 {
		main.WriteString("\tchain services {\n\t}\n")
	}
	main.WriteString("}\n")
	if !early {
		main.WriteString(include)
	}
	if r.IntN(3) == 0 {
		main.WriteString("add rule inet f input " + pick(r, "jump services", "tcp dport $web accept", "ip saddr @blocked drop") + "\n")
	}
	files := map[string]string{"nftables.conf": main.String()}
	a := pick(r, "define web = { 80, 443 }\n", "", "")
	a += pick(r, "table inet f {\n\tchain services {\n\t\ttcp dport 22 accept\n\t}\n}\n", "add chain inet f services\nadd rule inet f services tcp dport 22 accept\n", "table inet f {\n\tset blocked {\n\t\ttype ipv4_addr\n\t\telements = { 192.0.2.1 }\n\t}\n}\n")
	if r.IntN(3) == 0 {
		a += "include \"" + pick(r, "nftables.d/b.nft", "b.nft", "/etc/nftables.d/b.nft") + "\"\n"
	}
	files["nftables.d/a.nft"] = a
	if r.IntN(2) == 0 {
		files["nftables.d/b.nft"] = pick(r, "add rule inet f services udp dport 53 accept\n", "define web = { 8080 }\n", "table inet f {\n\tchain services {\n\t\tudp dport 53 accept\n\t}\n}\n")
	}
	var b strings.Builder
	for _, name := range []string{"nftables.conf", "nftables.d/a.nft", "nftables.d/b.nft"} {
		if text, ok := files[name]; ok {
			b.WriteString(fileSep + "etc/" + name + "\n" + text)
		}
	}
	return b.String()
}

// splitTree is the files of a tree case.
func splitTree(text string) []wire.File {
	var out []wire.File
	for _, part := range strings.Split(text, fileSep)[1:] {
		name, data, _ := strings.Cut(part, "\n")
		out = append(out, wire.File{Path: name, Data: []byte(data)})
	}
	return out
}

// grammarProduction is one production of nft 1.1.3's grammar
// (src/parser_bison.y) that genNftGrammar writes into a ruleset: where it
// stands, the key of nftModelled it is, "" for one errata does not model,
// and its text. where is table, chain or set for a member of that block;
// type for a chain's hook spec, settype for a set's key, element for an
// element of the set s, rule for a rule of the chain c, command for a
// command after the table, and ruleset for a ruleset whole.
type grammarProduction struct {
	where, key, text string
}

// long is a string of n bytes.
func long(n int) string { return strings.Repeat("a", n) }

// grammarProductions are the productions of the table, chain, set,
// element and statement rules of nft's grammar: each that nftModelled
// holds, with values nft takes and values it refuses, and a sample of
// those it does not hold. TestTheGrammarCasesCoverTheAllowlist holds the
// list to every key of nftModelled.
var grammarProductions = []grammarProduction{
	// table_block
	{"table", "table comment", `comment "x"`}, {"table", "table comment", `comment "` + long(128) + `"`},
	{"table", "table comment", `comment "` + long(129) + `"`}, {"table", "table chain", "chain y {\n\t}"},
	{"table", "table set", "set z {\n\t\ttype ipv4_addr\n\t}"},
	{"table", "table map", "map m {\n\t\ttype inet_service : verdict\n\t\telements = { 22 : accept }\n\t}"},
	{"table", "table counter", "counter k {\n\t}"}, {"table", "table counter", "counter k {\n\t\tpackets 1 bytes 2\n\t}"},
	{"table", "", "flags dormant"}, {"table", "", "flags owner"}, {"table", "", "flags persist"},
	{"table", "", "flags dormant,owner"}, {"table", "", "flags foo"}, {"table", "", "quota q {\n\t\t10 mbytes\n\t}"},
	{"table", "", "limit l {\n\t\trate 1/second\n\t}"}, {"table", "", "ct helper h {\n\t\ttype \"ftp\" protocol tcp\n\t}"},
	{"table", "", "synproxy sp {\n\t\tmss 1460\n\t\twscale 7\n\t}"},
	{"table", "", "flowtable ft {\n\t\thook ingress priority 0\n\t\tdevices = { lo }\n\t}"},
	// hook_spec
	{"type", "chain type", "type filter hook input priority 0"}, {"type", "chain type", "type filter hook input priority filter + 10"},
	{"type", "chain type", "type filter hook input priority raw"}, {"type", "chain type", "type filter hook forward priority security"},
	{"type", "chain type", "type nat hook prerouting priority dstnat"}, {"type", "chain type", "type nat hook prerouting priority -200"},
	{"type", "chain type", "type nat hook prerouting priority -199"}, {"type", "chain type", "type nat hook output priority raw"},
	{"type", "chain type", "type nat hook postrouting priority srcnat"}, {"type", "chain type", "type route hook output priority mangle"},
	{"type", "chain type", "type filter hook input priority dstnat"}, {"type", "chain type", "type nat hook input priority 100"},
	// chain_block
	{"chain", "chain policy", "policy drop"}, {"chain", "chain policy", "policy accept"},
	{"chain", "chain comment", `comment "x"`}, {"chain", "chain comment", `comment "` + long(128) + `"`},
	{"chain", "chain comment", `comment "` + long(129) + `"`}, {"chain", "", "flags offload"},
	{"ruleset", "chain device", "flush ruleset\ntable netdev n {\n\tchain c {\n\t\ttype filter hook ingress device lo priority 0;\n\t\taccept\n\t}\n}\n"},
	{"ruleset", "chain devices", "flush ruleset\ntable netdev n {\n\tchain c {\n\t\ttype filter hook ingress devices = { lo } priority 0;\n\t\taccept\n\t}\n}\n"},
	{"ruleset", "chain devices", "flush ruleset\ntable netdev n {\n\tchain c {\n\t\ttype filter hook ingress priority 0;\n\t\tdevices = { lo }\n\t\taccept\n\t}\n}\n"},
	{"ruleset", "", "flush ruleset\ntable netdev n {\n\tchain c {\n\t\ttype filter hook ingress device lo priority 0;\n\t\tflags offload\n\t}\n}\n"},
	{"ruleset", "", "flush ruleset\ntable netdev n {\n\tchain c {\n\t\ttype filter hook ingress device \"eth9\" priority 0;\n\t}\n}\n"},
	// set_block and the set's key
	{"settype", "set type", "type ipv4_addr"}, {"settype", "set typeof", "typeof ip saddr"},
	{"set", "set flags", "flags interval"}, {"set", "set flags", "flags constant"}, {"set", "set flags", "flags timeout"},
	{"set", "set flags", "flags dynamic"}, {"set", "set flags", "flags interval,timeout"}, {"set", "set flags", "flags foo"},
	{"set", "set auto-merge", "flags interval\n\t\tauto-merge"}, {"set", "set policy", "policy memory"},
	{"set", "set policy", "policy performance"}, {"set", "set policy", "policy foo"},
	{"set", "set comment", `comment "x"`}, {"set", "set comment", `comment "` + long(128) + `"`},
	{"set", "set comment", `comment "` + long(129) + `"`}, {"set", "set counter", "counter"},
	{"set", "", "counter packets 1 bytes 2"}, {"set", "", "quota 10 mbytes"}, {"set", "", "limit rate 1/second"},
	{"set", "", "last"}, {"set", "", "size 1"}, {"set", "", "size 64"}, {"set", "", "timeout 1h"},
	{"set", "", "gc-interval 1m"}, {"set", "", "flags timeout\n\t\tgc-interval 1m"},
	// set_elem_expr and its options
	{"element", "set elements", "10.0.0.1, 10.0.0.2"}, {"element", "set elements", "10.0.0.0/8"},
	{"element", "element comment", `10.0.0.1 comment "x"`}, {"element", "element comment", `10.0.0.1 comment "` + long(128) + `"`},
	{"element", "element comment", `10.0.0.1 comment "` + long(129) + `"`}, {"element", "", "10.0.0.1 timeout 10s"},
	{"element", "", "10.0.0.1 expires 5s"}, {"element", "", "10.0.0.1 counter"}, {"element", "", "10.0.0.1 counter packets 1 bytes 2"},
	{"element", "", "10.0.0.1 limit rate 1/second"}, {"element", "", "10.0.0.1 quota 10 mbytes"}, {"element", "", "10.0.0.1 last"},
	// stmt: the matches a record reads
	{"rule", "chain rule", "accept"}, {"rule", "statement ip saddr", "ip saddr 10.0.0.1 accept"},
	{"rule", "statement ip saddr", "ip saddr != { 10.0.0.0/8, 192.0.2.1 } drop"},
	{"rule", "statement ip saddr", `ip saddr { 10.0.0.1 comment "x" } accept`}, {"rule", "", "ip saddr { 10.0.0.1 counter } accept"},
	{"rule", "", "ip saddr { 10.0.0.1 timeout 1s } accept"}, {"rule", "statement ip daddr", "ip daddr 192.0.2.0/24 drop"},
	{"rule", "statement ip6 saddr", "ip6 saddr ::ffff:10.0.0.1 accept"}, {"rule", "statement ip6 saddr", "ip6 saddr ::ffff:0:0/96 drop"},
	{"rule", "statement ip6 saddr", `ip6 saddr "fe80::1%lo" accept`}, {"rule", "statement ip6 daddr", "ip6 daddr 2001:db8::/32 accept"},
	{"rule", "statement ip saddr", `ip saddr "::ffff:10.0.0.1" accept`}, {"rule", "statement ip protocol", "ip protocol tcp accept"},
	{"rule", "statement ip6 nexthdr", "ip6 nexthdr udp accept"}, {"rule", "statement meta l4proto", "meta l4proto { tcp, udp } accept"},
	{"rule", "statement tcp sport", "tcp sport 1024-65535 accept"}, {"rule", "statement tcp dport", "tcp dport 22 accept"},
	{"rule", "statement udp sport", "udp sport 53 accept"}, {"rule", "statement udp dport", "udp dport { 53, 123 } accept"},
	{"rule", "statement sctp sport", "sctp sport 9 accept"}, {"rule", "statement sctp dport", "sctp dport 9 accept"},
	{"rule", "statement dccp sport", "dccp sport 9 accept"}, {"rule", "statement dccp dport", "dccp dport 9 accept"},
	{"rule", "statement udplite sport", "udplite sport 9 accept"}, {"rule", "statement udplite dport", "udplite dport 9 accept"},
	{"rule", "statement th sport", "meta l4proto tcp th sport 9 accept"}, {"rule", "statement th dport", "meta l4proto udp th dport 9 accept"},
	{"rule", "statement iif", "iif lo accept"}, {"rule", "statement oif", "oif lo accept"},
	{"rule", "statement iifname", `iifname "eth0" accept`}, {"rule", "statement iifname", `iifname "` + long(15) + `" accept`},
	{"rule", "statement iifname", `iifname "` + long(16) + `" accept`}, {"rule", "statement iifname", `iifname "eth*" accept`},
	{"rule", "statement iifname", `iifname "*" accept`}, {"rule", "statement iifname", `iifname "" accept`},
	{"rule", "statement oifname", `oifname { "lo", "` + long(14) + `*" } accept`}, {"rule", "statement oifname", `oifname "` + long(15) + `*" accept`},
	{"rule", "statement vmap", "tcp dport vmap { 22 : accept, 80 : drop }"}, {"rule", "statement vmap", `iifname vmap { "lo" : accept, "` + long(16) + `" : drop }`},
	// stmt: the verdicts and the statements that match nothing
	{"rule", "statement accept", "tcp dport 22 accept"}, {"rule", "statement drop", "drop"}, {"rule", "statement continue", "continue"},
	{"rule", "statement return", "return"}, {"rule", "statement jump", "jump d"}, {"rule", "statement goto", "goto d"},
	{"rule", "statement reject", "reject"}, {"rule", "statement reject", "meta l4proto tcp reject with tcp reset"},
	{"rule", "statement reject", "reject with icmpx admin-prohibited"}, {"rule", "statement counter", "counter accept"},
	{"rule", "statement counter", "counter packets 1 bytes 2 accept"}, {"rule", "statement log", `log prefix "x " accept`},
	{"rule", "statement log", "log level warn accept"}, {"rule", "statement log", "log flags all accept"},
	{"rule", "statement comment", `accept comment "x"`}, {"rule", "statement comment", `accept comment "` + long(128) + `"`},
	{"rule", "statement comment", `accept comment "` + long(129) + `"`}, {"rule", "statement notrack", "notrack"},
	{"rule", "statement limit rate", "limit rate 10/second accept"}, {"rule", "statement limit rate", "limit rate over 1 mbytes/second drop"},
	{"rule", "statement limit rate", "limit rate 1/fortnight accept"},
	{"rule", "statement ct state", "ct state established,related accept"}, {"rule", "statement ct state", "ct state foo accept"},
	{"rule", "statement ct status", "ct status assured accept"}, {"rule", "statement ct direction", "ct direction original accept"},
	{"rule", "statement ct mark", "ct mark 1 accept"}, {"rule", "statement meta mark", "meta mark 0x10 accept"},
	{"rule", "statement ip ttl", "ip ttl 64 accept"}, {"rule", "statement ip ttl", "ip ttl 300 accept"},
	{"rule", "statement ip6 hoplimit", "ip6 hoplimit 255 accept"}, {"rule", "statement tcp flags", "tcp flags syn accept"},
	{"rule", "statement tcp flags", "tcp flags & (syn|ack) == syn accept"}, {"rule", "statement icmp type", "icmp type echo-request accept"},
	{"rule", "statement icmpv6 type", "icmpv6 type nd-neighbor-solicit accept"},
	// stmt: a sample of those nftModelled does not hold
	{"rule", "", "meta skuid 0 accept"}, {"rule", "", "fib saddr type local accept"}, {"rule", "", "meta pkttype host accept"},
	{"rule", "", "ip dscp cs1 accept"}, {"rule", "", "tcp option maxseg size 1460 accept"}, {"rule", "", "udp length 100 accept"},
	{"rule", "", `ct helper "ftp" accept`}, {"rule", "", "meta nfproto ipv4 accept"}, {"rule", "", "ether saddr 00:11:22:33:44:55 accept"},
	{"rule", "", "queue num 1"}, {"rule", "", "meta priority set 1"}, {"rule", "", "quota 10 mbytes accept"},
	{"rule", "", "ct count 10 accept"}, {"rule", "", "socket transparent 1 accept"},
	// base_cmd
	{"command", "command add table", "add table inet u"}, {"command", "command create table", "create table inet u"},
	{"command", "command create table", "create table inet t"}, {"command", "command add chain", "add chain inet t w"},
	{"command", "command create chain", "create chain inet t w"}, {"command", "command add rule", "add rule inet t c tcp dport 23 drop"},
	{"command", "command insert rule", "insert rule inet t c tcp dport 24 drop"}, {"command", "command add set", "add set inet t v { type ipv4_addr; }"},
	{"command", "command create set", "create set inet t v { type ipv4_addr; }"}, {"command", "command add map", "add map inet t n { type ipv4_addr : verdict; }"},
	{"command", "command create map", "create map inet t n { type ipv4_addr : verdict; }"}, {"command", "command add element", "add element inet t s { 10.0.0.9 }"},
	{"command", "command flush ruleset", "flush ruleset"}, {"command", "command flush table", "flush table inet t"},
	{"command", "command flush chain", "flush chain inet t c"}, {"command", "command flush set", "flush set inet t e"},
	{"command", "command flush map", "flush map inet t em"}, {"command", "command delete table", "delete table inet t"},
	{"command", "command destroy table", "destroy table inet u"}, {"command", "command delete chain", "delete chain inet t x"},
	{"command", "command destroy chain", "destroy chain inet t w"}, {"command", "", "add counter inet t k2"},
	{"command", "", "add quota inet t q2 { 10 mbytes }"}, {"command", "", "delete set inet t e"},
	{"command", "", "delete element inet t s { 10.0.0.1 }"}, {"command", "", "delete rule inet t c handle 9999"},
	{"command", "", "rename chain inet t x x2"}, {"command", "", "delete map inet t em"}, {"command", "", "reset counters"},
}

// laterProductions are productions added after the first grammar cases
// were recorded, written alone after the combinations so the cases before
// them stay as they were: the comments, auto-merge, verdict maps, set
// statements and priorities verify pass 6 of #366 found misread (AA1 to
// AA6).
var laterProductions = []grammarProduction{
	{"table", "table comment", "comment 5"}, {"table", "table comment", "comment x"},
	{"table", "table comment", "comment \"x\"\n\tcomment \"y\""}, {"chain", "chain comment", "comment 5"},
	{"chain", "chain comment", "comment x"}, {"chain", "chain comment", "comment \"x\"\n\t\tcomment \"y\""},
	{"set", "set comment", "comment 5"}, {"set", "set comment", "comment x"},
	{"set", "set comment", "comment \"x\"\n\t\tcomment \"y\""}, {"element", "element comment", "10.0.0.1 comment"},
	{"element", "element comment", "10.0.0.1 comment 5"}, {"element", "element comment", "10.0.0.1 comment x"},
	{"element", "element comment", `10.0.0.1 comment "x" comment "y"`}, {"rule", "statement comment", "accept comment x"},
	{"rule", "statement comment", "accept comment 5"}, {"rule", "statement ip saddr", "ip saddr { 10.0.0.1 comment } accept"},
	{"set", "set auto-merge", "auto-merge"}, {"set", "set auto-merge", "auto-merge\n\t\tflags interval"},
	{"rule", "statement vmap", `tcp dport vmap { 22 comment "x" : accept }`}, {"rule", "", "ip saddr vmap { 10.0.0.1 counter : drop }"},
	{"rule", "", "ip saddr set 10.0.0.1 accept"}, {"rule", "", "tcp dport 22 tcp dport set 23 accept"},
	{"rule", "", "meta mark set tcp dport map { 22 : 1 } accept"}, {"rule", "", "@th,16,16 22 accept"},
	{"rule", "", "ip saddr . tcp dport { 10.0.0.1 . 22 } accept"}, {"rule", "", "ip saddr & 255.0.0.0 == 10.0.0.0 accept"},
	{"rule", "", "ip saddr < 10.0.0.1 accept"}, {"command", "", "reset rules"}, {"command", "", "describe tcp dport"},
	{"command", "", "delete set inet t e\ncreate set inet t e { type ipv4_addr; }"},
	{"type", "chain type", `type nat hook prerouting priority "-300"`}, {"type", "chain type", `type filter hook input priority "raw"`},
	{"type", "chain type", "type filter hook input priority filter"},
}

// grammarCombos is how many cases genNftGrammar writes of several
// productions together, after one case for each production alone.
const grammarCombos = 150

// verifyCases are the rulesets of verify pass 6 of #366
// (~/.cache/errata-wave/i366-ver6-run/v6, a1 to a4): rules that nest other
// expressions in the matches errata reads, sets, maps, defines and
// commands, comments and priorities, and everyday lines. genNftGrammar
// writes them last.
func verifyCases() []string {
	return slices.Concat(casesOf("nft-verify6-cases.txt"), casesOf("nft-verify7-cases.txt"), lostCases("nft"))
}

// casesOf is the cases of the file name of testdata/oracle.
func casesOf(name string) []string {
	data, err := os.ReadFile(filepath.Join("testdata", "oracle", name))
	if err != nil {
		panic(err)
	}
	return splitCases(string(data))
}

// lostRestore and lostNft build the cases of lostCases: a prefix, a line
// errata does not read that may change what the table holds, or none, and
// a line whose check depends on what it holds. Every line is one the tool
// parses, so only that state can refuse it.
var (
	lostRestorePrefix = "# iptables\n*filter\n:INPUT ACCEPT [0:0]\n:foo - [0:0]\n-A INPUT -j ACCEPT\n"
	lostRestoreLines  = []string{"-X foo", "-X", "--delete-chain=foo", "-E foo bar", "-F INPUT", "-D INPUT 1", "-Z",
		"-AINPUT -s 10.0.0.0/255.0.255.0 -j ACCEPT", "-s 10.0.0.0/255.0.255.0 -I INPUT -j ACCEPT"}
	lostRestoreChecks = []string{"-N foo", "-A bar -j ACCEPT", "-A foo -j ACCEPT", "-I INPUT 2 -j DROP", "-I INPUT 3 -j DROP",
		"-A INPUT -j foo", "-A INPUT -j bar", "-A INPUT -g foo", "-A INPUT -g bar"}
	lostNftPrefix = "flush ruleset\ntable inet t {\n\tset s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 10.0.0.0/8 }\n\t}\n" +
		"\tmap m {\n\t\ttype ipv4_addr : verdict\n\t\telements = { 10.0.0.1 : accept }\n\t}\n\tchain x {\n\t}\n" +
		"\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tjump x\n\t}\n}\n"
	lostNftLines = []string{"delete element inet t m { 10.0.0.1 }", "delete element inet t s { 10.0.0.0/8 }",
		"rename chain inet t x x2", "delete rule inet t c handle 2", "destroy element inet t m { 10.0.0.1 }", "replace rule inet t c handle 2 accept",
		"destroy element inet t s { 10.0.0.0/8 }", "rename chain inet t c x3"}
	lostNftChecks = []string{"add element inet t m { 10.0.0.1 : drop }", "add element inet t s { 10.1.0.0/16 }",
		"create chain inet t x2", "create set inet t s { type ipv4_addr; }", "add rule inet t x2 accept",
		"add rule inet t c jump x2", "create chain inet t x", "add rule inet t x jump c", "add element inet t s2 { 10.0.0.1 }"}
)

// lostCases are the oracle's cases of a check of what a table holds after
// a line errata does not read touched the table (BB1 and BB2 of #366):
// kind is "restore" or "nft".
func lostCases(kind string) []string {
	prefix, lines, checks := lostRestorePrefix, lostRestoreLines, lostRestoreChecks
	suffix := "COMMIT\n"
	if kind == "nft" {
		prefix, lines, checks, suffix = lostNftPrefix, lostNftLines, lostNftChecks, ""
	}
	var out []string
	for _, l := range lines {
		for _, c := range checks {
			out = append(out, prefix+l+"\n"+c+"\n"+suffix)
		}
	}
	return out
}

// After a line errata does not read that may change what its table holds,
// errata never refuses a check of that state in the tool's name: each
// case of lostCases is a line the tool parses after such a line, so a
// refusal could only come from state errata no longer knows. The oracle
// holds these cases to the tools. Planted breaks: knows refusing whatever
// came before; lose noting nothing; passCommand losing no table.
func TestNoStateRefusalAfterALostTable(t *testing.T) {
	for _, kind := range []string{"restore", "nft"} {
		for i, text := range lostCases(kind) {
			if _, err := readCase(kind, text); err != nil {
				t.Errorf("%s lost case %d: errata refuses it: %v\n%s", kind, i, err, text)
			}
		}
	}
}

// The same checks still refuse in a table no such line touched: the
// verifier's witnesses of BB1 and BB2, an -I past the rules, -N of a chain
// the table holds, an element that overlaps with no delete before it, and
// a line errata does not read in another table, which leaves this one
// known, and add counter, which holds no chain, set or element. Planted
// breaks: knows settling every check; stateObjects holding counter.
func TestAKnownTableStillRefuses(t *testing.T) {
	set := "flush ruleset\ntable inet t {\n\tset s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 10.0.0.0/8 }\n\t}\n}\n"
	for _, c := range []struct{ kind, text string }{
		{"restore", "# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -j ACCEPT\n-I INPUT 3 -j DROP\nCOMMIT\n"},
		{"restore", "# iptables\n*filter\n:INPUT ACCEPT [0:0]\n-N foo\n-N foo\nCOMMIT\n"},
		{"restore", "# iptables\n*nat\n:PREROUTING ACCEPT [0:0]\n-F PREROUTING\nCOMMIT\n*filter\n:INPUT ACCEPT [0:0]\n-N foo\n-N foo\nCOMMIT\n"},
		{"nft", set + "add element inet t s { 10.1.0.0/16 }\n"},
		{"nft", set + "add counter inet t k\nadd element inet t s { 10.1.0.0/16 }\n"},
		{"nft", set + "table inet u {\n\tset v {\n\t\ttype ipv4_addr\n\t}\n}\ndelete element inet u v { 10.0.0.1 }\nadd element inet t s { 10.1.0.0/16 }\n"},
	} {
		if _, err := readCase(c.kind, c.text); err == nil || strings.Contains(err.Error(), "errata does not model") {
			t.Errorf("%s: read as %v, want a refusal of the state\n%s", c.kind, err, c.text)
		}
	}
}

// An include errata cannot resolve, and a delete that names its object by
// handle, may change what any table holds, so no later check of that state
// refuses (verify pass 8 of #366). Each loads in nft 1.1.3 under unshare
// -rn (measured), the include's file holding the chain x, holding the
// chain c, or deleting c, and handle 2 naming s and 1 naming c and t.
// After flush ruleset the include no longer counts. Planted breaks:
// include losing no table; remove reading a handle as a name;
// passCommand forgetting a set it deletes by handle.
func TestNoStateRefusalAfterAnIncludeOrAHandle(t *testing.T) {
	set := "flush ruleset\ntable inet t {\n\tset s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 10.0.0.0/8 }\n\t}\n" +
		"\tchain c {\n\t\ttype filter hook input priority 0;\n\t}\n}\n"
	jump := "table inet t {\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\tjump x\n\t}\n}\n"
	include := "include \"/opt/x/*.nft\"\n"
	for _, text := range []string{
		"flush ruleset\n" + include + jump,
		"flush ruleset\n" + include + "add rule inet t c accept\n",
		set + include + "create chain inet t c\n",
		set + "delete set inet t handle 2\ncreate set inet t s { type ipv4_addr; }\n",
		set + "delete chain inet t handle 1\ncreate chain inet t c\n",
		set + "delete table inet handle 1\ncreate table inet t\n",
	} {
		if _, err := readCase("nft", text); err != nil {
			t.Errorf("errata refuses it: %v\n%s", err, text)
		}
	}
	if _, err := readCase("nft", include+"flush ruleset\n"+jump); err == nil || strings.Contains(err.Error(), "errata does not model") {
		t.Errorf("read as %v after flush ruleset, want the missing chain x refused", err)
	}
}

// genNftGrammar writes the oracle's grammar cases: a ruleset for each
// production of grammarProductions alone, then rulesets of two to four of
// them together, picked by r.
func genNftGrammar(r *rand.Rand) []string {
	var out []string
	for _, p := range grammarProductions {
		out = append(out, grammarCase([]grammarProduction{p}))
	}
	for range grammarCombos {
		var ps []grammarProduction
		for range r.IntN(3) + 2 {
			if p := pick(r, grammarProductions...); p.where != "ruleset" {
				ps = append(ps, p)
			}
		}
		out = append(out, grammarCase(ps))
	}
	for _, p := range laterProductions {
		out = append(out, grammarCase([]grammarProduction{p}))
	}
	return append(out, verifyCases()...)
}

// grammarCase writes the productions ps into one ruleset: the table inet t
// with the set s, read by the base chain c, the empty set e and map em, the
// regular chains d and x, and the commands after it.
func grammarCase(ps []grammarProduction) string {
	by := map[string][]string{}
	for _, p := range ps {
		by[p.where] = append(by[p.where], p.text)
	}
	if rs := by["ruleset"]; len(rs) > 0 {
		return rs[0]
	}
	first := func(where, dflt string) string {
		if v := by[where]; len(v) > 0 {
			return v[0]
		}
		return dflt
	}
	var b strings.Builder
	b.WriteString("flush ruleset\ntable inet t {\n")
	for _, m := range by["table"] {
		b.WriteString("\t" + m + "\n")
	}
	fmt.Fprintf(&b, "\tset s {\n\t\t%s\n", first("settype", "type ipv4_addr"))
	for _, m := range by["set"] {
		b.WriteString("\t\t" + m + "\n")
	}
	elems := "10.0.0.1"
	if e := by["element"]; len(e) > 0 {
		elems = strings.Join(e, ", ")
	}
	if elems != "" {
		fmt.Fprintf(&b, "\t\telements = { %s }\n", elems)
	}
	b.WriteString("\t}\n")
	b.WriteString("\tset e {\n\t\ttype ipv4_addr\n\t}\n\tmap em {\n\t\ttype ipv4_addr : verdict\n\t}\n\tchain d {\n\t}\n\tchain x {\n\t}\n")
	fmt.Fprintf(&b, "\tchain c {\n\t\t%s;\n", first("type", "type filter hook input priority 0"))
	for _, m := range by["chain"] {
		b.WriteString("\t\t" + m + "\n")
	}
	b.WriteString("\t\tip saddr @s accept\n")
	for _, m := range by["rule"] {
		b.WriteString("\t\t" + m + "\n")
	}
	b.WriteString("\t}\n}\n")
	for _, c := range by["command"] {
		b.WriteString(c + "\n")
	}
	return b.String()
}

// The grammar cases hold a production of every key of nftModelled, so the
// oracle loads each construct errata models into nft, and each production
// names a key nftModelled holds. Planted break: a key added to
// nftModelled with no production.
func TestTheGrammarCasesCoverTheAllowlist(t *testing.T) {
	covered := map[string]bool{}
	for _, p := range slices.Concat(grammarProductions, laterProductions) {
		if _, ok := nftModelled[p.key]; p.key != "" && !ok {
			t.Errorf("the production %q names %q, which nftModelled does not hold", p.text, p.key)
		}
		covered[p.key] = true
	}
	for key := range nftModelled {
		if !covered[key] {
			t.Errorf("nftModelled holds %q, and no production of grammarProductions writes it", key)
		}
	}
}

// Each production that names a key reaches it: errata's read of the
// production's case consults the key more often than its read of the same
// case with the production left out, so a production tagged with a key its
// text never reaches fails (verify pass 6 of #366, AA7). Planted break: a
// production of ip saddr tagged with the key of ip daddr.
func TestEachProductionReachesItsKey(t *testing.T) {
	for _, p := range slices.Concat(grammarProductions, laterProductions) {
		if p.key == "" {
			continue
		}
		base := grammarCase([]grammarProduction{{where: p.where}})
		if got, was := consulted(grammarCase([]grammarProduction{p}))[p.key], consulted(base)[p.key]; got <= was {
			t.Errorf("the production %q names %q, which its read reaches %d times, as often as without it", p.text, p.key, got)
		}
	}
}

// consulted is how often errata's read of the nftables file text reaches
// each construct.
func consulted(text string) map[string]int {
	r := &nftRead{files: map[string][]byte{"nftables.conf": []byte(text)}, paths: []string{"nftables.conf"},
		lexed: map[string][]tok{}, budget: 32 << 20, keys: map[string]int{}}
	if _, err := r.mains(); err == nil {
		_, _ = r.load("nftables.conf")
	}
	return r.keys
}

// errata refuses an nftables file only for a check of a construct
// nftModelled holds or an error nft's scanner or parser reports for every
// input of its shape (settle): each refusal of the grammar's cases, the
// verifier's among them, and of the generated rulesets names a key
// refusable holds. This test sees keys, not checks: a plain fail written
// inside a modelled statement takes that statement's key (verify pass 7 of
// #366, BB4), so whether nft makes that check is TestTheReaderAgreesWithTheTools's
// to see, on the inputs its corpus reaches. Planted break: settle refusing
// whatever key a failure has.
func TestEveryRefusalNamesAnAllowlistedKey(t *testing.T) {
	cases := genNftGrammar(rand.New(rand.NewPCG(368, 0)))
	r := rand.New(rand.NewPCG(366, uint64(len("nft-cases.txt"))))
	for range nftCases {
		cases = append(cases, genNft(r))
	}
	refused := 0
	for i, text := range cases {
		_, err := readNftables([]wire.File{{Path: "nftables.conf", Data: []byte(text)}}, "", 32<<20)
		if err == nil {
			continue
		}
		refused++
		var ref *keyedRefusal
		if !errors.As(err, &ref) || !refusable(ref.key) {
			t.Errorf("case %d: a refusal of no key refusable holds: %v\n%s", i, err, text)
		}
	}
	if refused == 0 {
		t.Error("no case refused; the check checked nothing")
	}
}
