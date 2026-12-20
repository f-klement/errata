package firewall

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// A define gives its value where a rule names it, in the scope nft gives
// it: one in a table's block stands only inside it. Planted break: lookup
// searching only the innermost scope, which lost a top-level define inside
// the table.
func TestADefineGivesItsValueInItsScope(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ndefine admin = { 10.0.0.0/8, 198.51.100.0/24 }\ntable inet f {\n\tdefine web = { 80, 443 }\n\tchain i {\n\t\ttype filter hook input priority filter; policy drop;\n\t\tip saddr $admin tcp dport 22 accept\n\t\ttcp dport $web accept\n\t}\n}\n")
	want(t, "defines", got, `
nftables.conf:5 kind=chain family=inet table=f chain=i hook=input policy=drop verdict=drop
nftables.conf:7 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] saddr=[10.0.0.0/8,198.51.100.0/24] dport=[22] verdict=accept
nftables.conf:8 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] dport=[80,443] verdict=accept
`)
}

// A define nothing before it gives is refused, as nft refuses it with no
// -D, and so is one of another table's block: nft refuses each, whatever
// the host holds. After an include errata cannot resolve, which may give
// it, the define is not literal, and so is every record of the read; so
// too after a set or a chain the files never declare, which the host may
// hold. Planted breaks: substitute leaving a define after an unresolved
// include resolved; substitute reading a define nothing gives as not
// literal; include leaving the read resolved; readRule's missing set left
// literal.
func TestWhatTheFilesDoNotHoldIsNotLiteral(t *testing.T) {
	refused(t, "a define the files lack", read(t, nftSpec, "nftables.conf", "table inet f {\n\tchain i {\n\t\ttype filter hook input priority 0; policy drop;\n\t\tip saddr $admin tcp dport 22 accept\n\t}\n}\n"), "nftables.conf:4", "$admin", "unknown identifier")
	refused(t, "a define of another table", read(t, nftSpec, "nftables.conf", "table ip a {\n\tdefine n = 10.0.0.1\n}\ntable ip b {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\n"), "nftables.conf:6", "$n")
	refused(t, "a define used before it", read(t, nftSpec, "nftables.conf", "table ip b {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\ndefine n = 10.0.0.1\n"), "nftables.conf:3", "$n")
	refused(t, "a define after undefine", read(t, nftSpec, "nftables.conf", "define n = 10.0.0.1\nundefine n\ntable ip b {\n\tchain c {\n\t\tip saddr $n accept\n\t}\n}\n"), "nftables.conf:5", "$n")
	got := read(t, nftSpec, "nftables.conf", "include \"/etc/site.d/*.nft\"\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0; policy drop;\n\t\tip saddr $admin tcp dport 22 accept\n\t\ttcp dport 80 accept\n\t}\n}\n")
	want(t, "a define an include may give", got, `
nftables.conf:3 kind=chain family=inet table=f chain=i hook=input policy=drop verdict=drop not literal
nftables.conf:5 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] saddr=[$admin] dport=[22] verdict=accept not literal
nftables.conf:6 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] dport=[80] verdict=accept not literal
nftables.conf:1 kind=include other=[/etc/site.d/*.nft] not literal
`)
	got = read(t, nftSpec, "nftables.conf", "include \"/usr/share/site/*.nft\"\ntable ip t {\n\tchain c {\n\t\tip saddr 10.0.0.1 accept\n\t}\n}\n")
	want(t, "an include outside", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c verdict=return not literal
nftables.conf:4 kind=rule family=ip table=t chain=c saddr=[10.0.0.1] verdict=accept not literal
nftables.conf:1 kind=include other=[/usr/share/site/*.nft] not literal
`)
	got = read(t, nftSpec, "nftables.conf", "table ip t {\n\tchain c {\n\t\tip saddr @blocked drop\n\t}\n}\n")
	want(t, "a set the files lack", got, `
nftables.conf:2 kind=chain family=ip table=t chain=c verdict=return not literal
nftables.conf:3 kind=rule family=ip table=t chain=c saddr=[@blocked] verdict=drop not literal
`)
}

// After flush ruleset the read holds the whole ruleset, so a set, a
// chain or a jump target it lacks is one nft refuses. Planted break:
// checkJumps passing a missing chain after a flush.
func TestAfterAFlushWhatIsMissingIsRefused(t *testing.T) {
	for name, text := range map[string]string{
		"a missing set":   "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip saddr @blocked drop\n\t}\n}\n",
		"a missing chain": "flush ruleset\ntable ip t {\n\tchain c {\n\t\tjump nowhere\n\t}\n}\n",
		"a rule of none":  "flush ruleset\ntable ip t {\n}\nadd rule ip t c accept\n",
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", text), "nftables.conf:")
	}
}

// A named set the files fill stands for its elements; one the packets
// fill (flags dynamic, or a timeout) is not literal. Planted break:
// markDynamic off, which read a dynamic set's elements as all of it.
func TestANamedSetGivesItsElements(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tset k {\n\t\ttype ipv4_addr\n\t\telements = { 10.1.0.1, 10.1.0.2 }\n\t}\n\tset d {\n\t\ttype ipv4_addr\n\t\tflags dynamic\n\t}\n\tchain c {\n\t\tip daddr @k accept\n\t\tip saddr @d drop\n\t}\n}\n")
	want(t, "sets", got, `
nftables.conf:11 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:12 kind=rule family=ip table=t chain=c daddr=[10.1.0.1,10.1.0.2] verdict=accept
nftables.conf:13 kind=rule family=ip table=t chain=c saddr=[@d] verdict=drop not literal
`)
}

// A vmap over a field gives a record for each element, and a base chain
// without a policy falls through to accept. Planted break: readRule
// returning the rule's record alone for a vmap.
func TestAVmapGivesARecordForEachElement(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0;\n\t\ttcp dport vmap { 22 : jump ssh, 23 : drop }\n\t}\n\tchain ssh {\n\t\tip saddr 10.0.0.0/8 accept\n\t}\n}\n")
	want(t, "vmap", got, `
nftables.conf:3 kind=chain family=inet table=f chain=i hook=input policy=accept verdict=accept
nftables.conf:5 kind=rule family=inet table=f chain=i hook=input policy=accept protocol=[tcp] dport=[22] verdict=jump ssh
nftables.conf:5 kind=rule family=inet table=f chain=i hook=input policy=accept protocol=[tcp] dport=[23] verdict=drop
nftables.conf:7 kind=chain family=inet table=f chain=ssh verdict=return
nftables.conf:8 kind=rule family=inet table=f chain=ssh saddr=[10.0.0.0/8] verdict=accept
`)
}

// An include resolves as nft -f resolves it: a relative path against the
// main file's directory and then /etc, which etc names in the repository,
// each wildcard match from both, so a wildcard from /etc itself includes
// each file twice (measured with nft 1.1.3 over a bind mount of /etc).
// Planted break: resolve stopping at the first directory for a wildcard.
func TestAnIncludeResolvesAsNftDoes(t *testing.T) {
	part := accepttest.File("etc/nftables.d/a.nft", "add rule inet f i tcp dport 22 accept\n")
	got := rows(ext.Extract(t, nftSpec, accepttest.File("etc/nftables.conf", "flush ruleset\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0;\n\t}\n}\ninclude \"nftables.d/*.nft\"\n"), part))
	want(t, "twice from /etc", got, `
etc/nftables.conf:3 kind=chain family=inet table=f chain=i hook=input policy=accept verdict=accept
etc/nftables.d/a.nft:1 kind=rule family=inet table=f chain=i hook=input policy=accept protocol=[tcp] dport=[22] verdict=accept
etc/nftables.d/a.nft:1 kind=rule family=inet table=f chain=i hook=input policy=accept protocol=[tcp] dport=[22] verdict=accept
`)
	got = rows(ext.Extract(t, `{"format": "nftables", "etc": "etc"}`, accepttest.File("srv/fw/main.nft", "flush ruleset\ntable inet f {\n\tchain i {\n\t\ttype filter hook input priority 0;\n\t}\n}\ninclude \"nftables.d/*.nft\"\n"), part))
	want(t, "once from elsewhere", got, `
srv/fw/main.nft:3 kind=chain family=inet table=f chain=i hook=input policy=accept verdict=accept
etc/nftables.d/a.nft:1 kind=rule family=inet table=f chain=i hook=input policy=accept protocol=[tcp] dport=[22] verdict=accept
`)
}

// A file nft refuses is an error naming the line: each was measured with
// nft 1.1.3. Planted breaks, one a case: checkBytes passing a CR;
// separator passing a missing one; defineValue passing a verdict; the
// redefinition check off; layer passing tcp after udp; checkSetMember
// passing two members on a line; checkBytes passing a byte that is no
// UTF-8, which nft takes into a string and errata refuses.
func TestAConfigNftRefusesIsAnError(t *testing.T) {
	for _, c := range []struct{ name, text, sub string }{
		{"CRLF", "table ip t {\r\n}\r\n", "nftables.conf:1"},
		{"a byte that is no UTF-8", "table ip t {\n\tchain c {\n\t\tiifname \"\xac\" accept\n\t}\n}\n", "nftables.conf:3"},
		{"no separator", "table ip t { chain c { accept } }\n", "nftables.conf:1"},
		{"a verdict defined", "define p = drop\n", "nftables.conf:1"},
		{"a define twice", "define a = 1\ndefine a = 2\n", "nftables.conf:2"},
		{"tcp after udp", "table ip t {\n\tchain c {\n\t\tudp dport 53 tcp dport 22 accept\n\t}\n}\n", "nftables.conf:3: tcp after udp"},
		{"a table after }", "table ip t {\n}\ntable ip u {\n} table ip v {\n}\n", "nftables.conf:4"},
		{"two set members on a line", "table ip t {\n\tset s {\n\t\ttype ipv4_addr flags interval\n\t}\n}\n", "nftables.conf:3"},
		{"a statement after the verdict", "table ip t {\n\tchain c {\n\t\taccept counter\n\t}\n}\n", "nftables.conf:3"},
		{"a policy on a regular chain", "table ip t {\n\tchain c {\n\t\tpolicy drop;\n\t}\n}\n", "nftables.conf:3"},
	} {
		refused(t, c.name, read(t, nftSpec, "nftables.conf", c.text), c.sub)
	}
}

// The commands a file may hold besides its blocks: table flags, comments,
// counters and ct helpers, which hold no rule; add element; insert rule,
// which goes first; flush and delete of chains and tables. Measured with
// nft 1.1.3 (unshare -rn, nft -f then nft list ruleset), which lists the
// same rules. A set with no element, which the host fills, is not literal.
// Planted breaks: flushTable leaving the rules; remove leaving the deleted
// chain; namedSet reading a set with no element as literal.
func TestCommandsBesideTheBlocks(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable inet f {\n\tflags dormant\n\tcomment \"edge\"\n\tcounter hits { }\n\tct helper ftp { type \"ftp\" protocol tcp; }\n\tset k {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.1 }\n\t}\n\tchain i {\n\t\ttype filter hook input priority 0; policy drop;\n\t\ttcp dport 22 accept\n\t\tip saddr @k counter packets 0 bytes 0 log prefix \"k \" flags all accept\n\t\ttcp dport ssh accept\n\t}\n\tchain old {\n\t\taccept\n\t}\n}\nadd element inet f k { 10.0.0.2 }\ninsert rule inet f i iifname \"lo\" accept\nflush chain inet f old\ndelete chain inet f old\ntable ip gone {\n\tchain c {\n\t\taccept\n\t}\n}\ndelete table ip gone\ntable ip kept {\n\tchain c {\n\t\taccept\n\t}\n}\nflush table ip kept\n")
	// The ct helper is the kernel's to resolve, so the load is not literal
	// (verify pass 4 of #366, the class hunt); the counter errata checks.
	want(t, "commands", got, `
nftables.conf:11 kind=chain family=inet table=f chain=i hook=input policy=drop verdict=drop not literal
nftables.conf:22 kind=rule family=inet table=f chain=i hook=input policy=drop iif=[lo] verdict=accept not literal
nftables.conf:13 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] dport=[22] verdict=accept not literal
nftables.conf:14 kind=rule family=inet table=f chain=i hook=input policy=drop saddr=[10.0.0.1,10.0.0.2] verdict=accept not literal
nftables.conf:15 kind=rule family=inet table=f chain=i hook=input policy=drop protocol=[tcp] dport=[ssh] verdict=accept not literal
nftables.conf:32 kind=chain family=ip table=kept chain=c verdict=return not literal
`)
	if r := ext.Extract(t, nftSpec, accepttest.File("nftables.conf", nftTable("accept")+"table ip c {\n\tcounter a { }\n\tcounter b { packets 0 bytes 0 }\n}\n")); r.Error != nil || r.Values[0].NotLiteral {
		t.Errorf("counters: read as %s, want literal", rows(r))
	}
	refused(t, "flush set after its elements", read(t, nftSpec, "nftables.conf", "table ip t {\n\tset k {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.1 }\n\t}\n}\nflush set ip t k\n"), "nftables.conf:7", "crashes")
	refused(t, "add element after a flush", read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n}\nadd element ip t k { 10.0.0.1 }\n"), "nftables.conf:4")
	refused(t, "ct of no object", read(t, nftSpec, "nftables.conf", "table ip t {\n\tct state x { }\n}\n"), "nftables.conf:2")
	got = read(t, nftSpec, "nftables.conf", "table ip t {\n\tset k {\n\t\ttype ipv4_addr\n\t}\n\tchain c {\n\t\tip saddr @k accept\n\t}\n}\nflush set ip t k\nadd element ip t extra { 10.0.0.1 }\n")
	want(t, "add element to a set the files lack", got, `
nftables.conf:5 kind=chain family=ip table=t chain=c verdict=return not literal
nftables.conf:6 kind=rule family=ip table=t chain=c saddr=[@k] verdict=accept not literal
`)
}

// Each case was run through nft 1.1.3 -c (unshare -rn) inside table inet
// t; the ones nft refuses errata refuses at the same line. < 0 and > 65535
// on a port nft takes, and errata reads not literal, as matching no port. Planted breaks: checkJoined taking the join word as a value, which
// refused type ipv4_addr . inet_service; setElement taking a verdict as a
// host name; the rule reader reading the key of add @k { ip saddr } as a
// match; markDynamic off, which read @k, which the rule fills, as its one
// element.
func TestTheBlocksAgreeWithNft(t *testing.T) {
	for _, c := range []struct{ name, block, refusedAt string }{
		{"between", "\tchain c {\n\t\ttype filter hook input foo priority 0;\n\t}", "3"},
		{"comment-chain", "\tchain c {\n\t\tcomment \"x\"\n\t\taccept\n\t}", ""},
		{"dyn-add", "\tset k {\n\t\ttype ipv4_addr\n\t\tsize 100\n\t\telements = { 10.0.0.1 }\n\t}\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t\ttcp dport 22 add @k { ip saddr }\n\t\tip saddr @k drop\n\t}", ""},
		{"elems-nocomma", "\tchain c {\n\t\tip saddr { 10.0.0.1 10.0.0.2 } accept\n\t}", "3"},
		{"elems-verdict", "\tchain c {\n\t\tip saddr { accept } accept\n\t}", "3"},
		{"elems", "\tchain c {\n\t\tip saddr { 10.0.0.0/8, 10.1.0.1-10.1.0.9 } accept\n\t}", ""},
		{"gt65535", "\tchain c {\n\t\ttcp dport > 65535 accept\n\t}", ""},
		{"l3conflict", "\tchain c {\n\t\tip6 saddr ::1 ip saddr 10.0.0.1 accept\n\t}", "3"},
		{"lt", "\tchain c {\n\t\ttcp dport < 1024 accept\n\t\ttcp dport <= 1023 accept\n\t\ttcp dport > 1023 accept\n\t\ttcp dport >= 1024 accept\n\t}", ""},
		{"lt0", "\tchain c {\n\t\ttcp dport < 0 accept\n\t}", ""},
		{"mac", "\tchain c {\n\t\tether saddr aa:bb:cc:dd:ee:ff accept\n\t}", ""},
		{"nopriority", "\tchain c {\n\t\ttype filter hook input; policy drop;\n\t}", "3"},
		{"prio-dangling", "\tchain c {\n\t\ttype filter hook input priority filter +;\n\t}", "3"},
		{"prio-plus", "\tchain c {\n\t\ttype filter hook input priority filter + 10;\n\t}", ""},
		{"set-automerge-arg", "\tset k {\n\t\ttype ipv4_addr\n\t\tauto-merge 1\n\t}", "4"},
		{"set-concat", "\tset k {\n\t\ttype ipv4_addr . inet_service\n\t\tflags interval,timeout\n\t\tauto-merge\n\t\tcounter\n\t\tsize 100\n\t}", ""},
		{"set-flags-trailing", "\tset k {\n\t\ttype ipv4_addr\n\t\tflags interval,\n\t}", "4"},
		{"set-size-empty", "\tset k {\n\t\ttype ipv4_addr\n\t\tsize\n\t}", "4"},
		{"set-type-nojoin", "\tset k {\n\t\ttype ipv4_addr inet_service\n\t}", "3"},
		{"set-typeof", "\tset k {\n\t\ttypeof ip saddr\n\t}", ""},
		{"set-unknown", "\tset k {\n\t\ttype ipv4_addr\n\t\tbogus 1\n\t}", "4"},
		{"udp-implied", "\tchain c {\n\t\tudp dport 53 accept\n\t\tsctp dport 9 accept\n\t}", ""},
	} {
		got := read(t, nftSpec, "nftables.conf", "table inet t {\n"+c.block+"\n}\n")
		if c.refusedAt != "" {
			refused(t, c.name, got, "nftables.conf:"+c.refusedAt+":")
		} else if strings.HasPrefix(got, "error:") {
			t.Errorf("%s: nft reads it, errata %s", c.name, got)
		}
	}
	got := read(t, nftSpec, "nftables.conf", "table inet t {\n\tset k {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.1 }\n\t}\n\tchain c {\n\t\ttcp dport 22 add @k { ip saddr }\n\t\tip saddr @k drop\n\t\ttcp dport < 1024 accept\n\t\ttcp dport >= 1024 accept\n\t}\n}\n")
	want(t, "a set the rules fill, and ports compared", got, `
nftables.conf:6 kind=chain family=inet table=t chain=c verdict=return not literal
nftables.conf:7 kind=rule family=inet table=t chain=c protocol=[tcp] dport=[22] verdict=continue other=[add @k { ip saddr }] not literal
nftables.conf:8 kind=rule family=inet table=t chain=c saddr=[@k] verdict=drop not literal
nftables.conf:9 kind=rule family=inet table=t chain=c protocol=[tcp] dport=[0-1023] verdict=accept not literal
nftables.conf:10 kind=rule family=inet table=t chain=c protocol=[tcp] dport=[1024-65535] verdict=accept not literal
`)
}

// Headers named by a statement errata keeps in other set the protocol
// context as a match does, and a define is refused as nft refuses it.
// Measured with nft 1.1.3 -c. Planted breaks: header leaving the protocol
// unconstrained, which read tcp flags syn as any protocol; define taking a
// second define of one name.
func TestHeadersAndDefinesAgreeWithNft(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "define a = 1\nredefine a = 2\ntable inet t {\n\tchain c {\n\t\ttcp flags syn accept\n\t\tip ttl 1 accept\n\t\ttcp dport $a accept\n\t}\n}\n")
	want(t, "headers", got, `
nftables.conf:4 kind=chain family=inet table=t chain=c verdict=return
nftables.conf:5 kind=rule family=inet table=t chain=c protocol=[tcp] verdict=accept other=[tcp flags syn]
nftables.conf:6 kind=rule family=inet table=t chain=c verdict=accept other=[ip ttl 1]
nftables.conf:7 kind=rule family=inet table=t chain=c protocol=[tcp] dport=[2] verdict=accept
`)
	for name, c := range map[string]struct{ text, at string }{
		"two network layers":   {"table inet t {\n\tchain c {\n\t\tip6 hoplimit 1 ip ttl 1 accept\n\t}\n}\n", "3"},
		"two transport layers": {"table inet t {\n\tchain c {\n\t\tudp dport 53 tcp flags syn accept\n\t}\n}\n", "3"},
		"a define twice":       {"define a = 1\ndefine a = 2\ntable ip t {\n}\n", "2"},
		"a define of nothing":  {"define a =\ntable ip t {\n}\n", "1"},
		"a define with no =":   {"define a 1\ntable ip t {\n}\n", "1"},
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", c.text), "nftables.conf:"+c.at+":")
	}
}

// A prefix of length 0 matches every address, as -s 0/0 does in a restore
// file, and both formats read it as no address: in a match, in a set with
// other addresses, and as a vmap's key. One a match excludes matches no
// packet, which leaves the read not literal: nft loads it. Planted breaks: value keeping 0.0.0.0/0;
// vmapEntries keeping a key of every address; everyAddressMatch passing
// != 0.0.0.0/0.
func TestAPrefixOfLengthZeroIsNoAddress(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip saddr 0.0.0.0/0 accept\n\t\tip daddr { 10.0.0.0/8, 0.0.0.0/0 } drop\n\t\tip saddr vmap { 0.0.0.0/0 : accept }\n\t}\n}\n")
	want(t, "every address", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:4 kind=rule family=ip table=t chain=c verdict=accept
nftables.conf:5 kind=rule family=ip table=t chain=c verdict=drop
nftables.conf:6 kind=rule family=ip table=t chain=c verdict=accept
`)
	notLiteralThroughout(t, "no address", nftSpec, "nftables.conf", "flush ruleset\ntable ip6 t {\n\tchain c {\n\t\tip6 saddr != ::/0 accept\n\t}\n}\n", "at nftables.conf:4, so nft decides")
}

// One declaration sets a chain's policy once, and a later one may set it
// again, as nft 1.1.3 does. Planted break: policySpec refusing a policy
// any earlier declaration set.
func TestAPolicyIsSetOnceADeclaration(t *testing.T) {
	refused(t, "twice in one", read(t, nftSpec, "nftables.conf", "table ip t {\n\tchain c {\n\t\ttype filter hook input priority 0; policy drop; policy accept;\n\t}\n}\n"), "nftables.conf:3", "twice in one declaration")
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\ttype filter hook input priority 0; policy drop;\n\t}\n}\ntable ip t {\n\tchain c {\n\t\tpolicy accept;\n\t}\n}\n")
	want(t, "once in each", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c hook=input policy=accept verdict=accept
`)
}

// A named verdict map whose elements the files give reads as an anonymous
// vmap does; a define of a set holding a set gives the inner set's
// elements; a bitwise operation on a field errata does not read, so the
// read is not literal. Planted
// breaks: namedVmap leaving every named map not literal; braceElements
// reading a nested { as an element; elements passing a bitwise operator.
func TestNamedMapsNestedSetsAndBitwise(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ndefine inner = { 10.1.0.1, 10.1.0.2 }\ndefine outer = { $inner, 10.2.0.1 }\ntable ip t {\n\tmap m {\n\t\ttype inet_service : verdict\n\t\telements = { 22 : accept, 80 : drop }\n\t}\n\tchain c {\n\t\ttcp dport vmap @m\n\t\tip saddr $outer accept\n\t}\n}\n")
	want(t, "named vmap and nested set", got, `
nftables.conf:9 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:10 kind=rule family=ip table=t chain=c protocol=[tcp] dport=[22] verdict=accept
nftables.conf:10 kind=rule family=ip table=t chain=c protocol=[tcp] dport=[80] verdict=drop
nftables.conf:11 kind=rule family=ip table=t chain=c saddr=[10.1.0.1,10.1.0.2,10.2.0.1] verdict=accept
`)
	notLiteralThroughout(t, "bitwise", nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tip saddr & 255.0.0.0 == 10.0.0.0 accept\n\t}\n}\n", "a bitwise operation & on ip saddr at nftables.conf:4")
}

// A named set's or map's elements nft refuses, measured with nft 1.1.3:
// a prefix or a range with no flags interval, and two that overlap unless
// the set merges them, or two keys of a vmap that overlap or one key with
// two verdicts. One element given twice alike nft takes. Planted breaks:
// checkElements passing a prefix with no interval; conflict passing an
// overlap; conflict refusing an element given twice; vmapConflict passing
// one key with two verdicts; checkElements passing an element of no type
// or of another family; setMember passing auto-merge in a map, or wanting
// a separator after it in a set, which nft's grammar does not.
func TestElementsNftRefuses(t *testing.T) {
	for name, c := range map[string]struct{ text, at string }{
		"a prefix, no interval":  {"table ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.0/8 }\n\t}\n}\n", "nftables.conf:4"},
		"a range, no interval":   {"table ip t {\n\tset s {\n\t\ttype inet_service\n\t\telements = { 20-30 }\n\t}\n}\n", "nftables.conf:4"},
		"a map's prefix":         {"table ip t {\n\tmap m {\n\t\ttype ipv4_addr : verdict\n\t\telements = { 10.0.0.0/8 : accept }\n\t}\n}\n", "nftables.conf:4"},
		"an overlap":             {"table ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 10.0.0.0/8, 10.1.0.0/16 }\n\t}\n}\n", "nftables.conf:2"},
		"an added overlap":       {"table ip t {\n\tset s {\n\t\ttype inet_service\n\t\tflags interval\n\t\telements = { 20-30 }\n\t}\n}\nadd element ip t s { 25 }\n", "nftables.conf:8"},
		"vmap keys that overlap": {"table ip t {\n\tchain c {\n\t\tip saddr vmap { 10.0.0.0/8 : accept, 10.1.0.1 : drop }\n\t}\n}\n", "nftables.conf:3"},
		"one key, two verdicts":  {"table ip t {\n\tmap m {\n\t\ttype ipv4_addr : verdict\n\t\telements = { 10.0.0.1 : accept, 10.0.0.1 : drop }\n\t}\n}\n", "nftables.conf:2"},
		"one port, two verdicts": {"table ip t {\n\tchain c {\n\t\ttcp dport vmap { 22 : accept, 22 : drop }\n\t}\n}\n", "nftables.conf:3"},
		"a name, two verdicts":   {"table ip t {\n\tchain c {\n\t\tiifname vmap { \"eth0\" : accept, \"eth0\" : drop }\n\t}\n}\n", "nftables.conf:3"},
		"a set of another type":  {"table ip t {\n\tset s {\n\t\ttype inet_service\n\t\telements = { 22 }\n\t}\n\tchain c {\n\t\tip saddr @s accept\n\t}\n}\n", "nftables.conf:7"},
		"a word led by a digit":  {"table ip t {\n\tchain c {\n\t\tip saddr 1nosuch.example accept\n\t}\n}\n", "nftables.conf:3"},
		"a map's auto-merge":     {"table ip t {\n\tmap m {\n\t\ttype ipv4_addr : verdict\n\t\tauto-merge\n\t}\n}\n", "nftables.conf:4"},
		"an element of no type":  {"table ip t {\n\tset s {\n\t\ttype inet_service\n\t\telements = { 10.9.0.1 }\n\t}\n}\n", "nftables.conf:4"},
		"of another family":      {"table ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\telements = { 2001:db8::1 }\n\t}\n}\n", "nftables.conf:4"},
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", c.text), c.at)
	}
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { 10.0.0.0/8, 10.0.0.0/8, 172.20.0.0/16 }\n\t}\n\tset m {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\tauto-merge elements = { 10.0.0.0/8, 10.1.0.0/16 }\n\t}\n\tchain c {\n\t\tip saddr @s accept\n\t\tip saddr vmap { 10.0.0.1 : accept, 10.0.0.1 : accept }\n\t}\n}\n")
	want(t, "alike twice, merged", got, `
nftables.conf:13 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:14 kind=rule family=ip table=t chain=c saddr=[10.0.0.0/8,10.0.0.0/8,172.20.0.0/16] verdict=accept
nftables.conf:15 kind=rule family=ip table=t chain=c saddr=[10.0.0.1] verdict=accept
`)
}

// A define holds a value, values joined by an operator, or a set; nft
// refuses anything else, and a define's value where its grammar wants a
// statement or a field, and a list of values joined by commas outside
// { } where the field is no set of flags. Measured with nft 1.1.3.
// Planted breaks: braceElements passing a define's comma list;
// defineValue passing a prefix in a list joined by commas;
// defineValue passing two adjacent values; statement passing a define
// after a header word; statement passing a define where a statement
// starts; checkSetMember passing a define in a set's type.
func TestADefineIsOnlyAValue(t *testing.T) {
	for name, c := range map[string]struct{ text, at string }{
		"two values":         {"define x = 10.0.0.1 10.0.0.2\n", "nftables.conf:1"},
		"three values":       {"define x = 10.0.0.1 10.0.0.2 10.0.0.3\n", "nftables.conf:1"},
		"a dangling join":    {"define x = 10.0.0.1 ,\n", "nftables.conf:1"},
		"after a set":        {"define x = { 1 } 2\n", "nftables.conf:1"},
		"a prefix in a list": {"define admin = 10.0.0.0/8, 198.51.100.0/24\n", "nftables.conf:1"},
		"as a field":         {"define f = saddr\ntable ip t {\n\tchain c {\n\t\tip $f 10.0.0.1 accept\n\t}\n}\n", "nftables.conf:4"},
		"as a header":        {"define h = tcp\ntable ip t {\n\tchain c {\n\t\t$h dport 22 accept\n\t}\n}\n", "nftables.conf:4"},
		"as a set's type":    {"define ty = ipv4_addr\ntable ip t {\n\tset s {\n\t\ttype $ty\n\t}\n}\n", "nftables.conf:4"},
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", c.text), c.at)
	}
	for name, text := range map[string]string{
		"a list in a set": "define ports = 22, 80\ntable ip t {\n\tchain c {\n\t\ttcp dport { $ports } accept\n\t}\n}\n",
		"a list alone":    "define ports = 22, 80\ntable ip t {\n\tchain c {\n\t\ttcp dport $ports accept\n\t}\n}\n",
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", text), "nftables.conf:4")
	}
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ndefine ports = { 22, 80 }\ndefine any = @s\ntable ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.1 }\n\t}\n\tchain c {\n\t\ttcp dport $ports accept\n\t\tip saddr $any drop\n\t}\n}\n")
	want(t, "values", got, `
nftables.conf:9 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:10 kind=rule family=ip table=t chain=c protocol=[tcp] dport=[22,80] verdict=accept
nftables.conf:11 kind=rule family=ip table=t chain=c saddr=[10.0.0.1] verdict=drop
`)
}

// A chain or a set must exist when the rule naming it comes in: one a
// table block declares is there for every rule of that block, one a later
// command declares is not. nft refuses that once the read holds the whole
// ruleset; before, the host may hold it, and the read is not literal, as
// it is for a chain the files never declare. An include read after the
// rule declares later too, and /etc's wildcard reads it twice. create
// refuses what
// exists. A chain declared with no hook takes none later. Measured with
// nft 1.1.3. Planted breaks: jumps ignoring knownAt; lookupSet ignoring
// knownAt; checkJumps leaving a missing chain literal; tableCmd passing a
// second create; chainCmd passing a create the host may refuse;
// chainBlock passing a hook on a regular chain; needTable passing a table
// no command declares; ruleCmd passing a chain that does not exist yet.
func TestWhatARuleNamesMustExistBeforeIt(t *testing.T) {
	for name, c := range map[string]struct{ text, at string }{
		"a later chain":           {"flush ruleset\ntable ip t {\n\tchain c {\n\t\tjump d\n\t}\n}\ntable ip t {\n\tchain d {\n\t}\n}\n", "nftables.conf:4"},
		"a later add chain":       {"flush ruleset\ntable ip t {\n\tchain c {\n\t}\n}\nadd rule ip t c jump d\nadd chain ip t d\n", "nftables.conf:6"},
		"a later set":             {"flush ruleset\ntable ip t {\n\tchain c {\n\t\tip saddr @s accept\n\t}\n}\ntable ip t {\n\tset s {\n\t\ttype ipv4_addr\n\t}\n}\n", "nftables.conf:4"},
		"add chain, no table":     {"flush ruleset\nadd chain inet f c\n", "nftables.conf:2"},
		"add set, no table":       {"flush ruleset\nadd set inet f s { type ipv4_addr; }\n", "nftables.conf:2"},
		"a rule before its chain": {"flush ruleset\ntable inet f {\n}\nadd rule inet f c accept\nadd chain inet f c\n", "nftables.conf:4"},
		"create twice":            {"create table ip t\ncreate table ip t\n", "nftables.conf:2"},
		"create a chain twice":    {"table ip t {\n\tchain c {\n\t}\n}\ncreate chain ip t c\n", "nftables.conf:5"},
		"a hook later":            {"table ip t {\n\tchain c {\n\t}\n\tchain c {\n\t\ttype filter hook input priority 0;\n\t}\n}\n", "nftables.conf:2"},
	} {
		refused(t, name, read(t, nftSpec, "nftables.conf", c.text), c.at)
	}
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tjump d\n\t\tip saddr @s accept\n\t}\n\tchain d {\n\t}\n\tset s {\n\t\ttype ipv4_addr\n\t\telements = { 10.0.0.1 }\n\t}\n}\n")
	want(t, "one block", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:4 kind=rule family=ip table=t chain=c verdict=jump d
nftables.conf:5 kind=rule family=ip table=t chain=c saddr=[10.0.0.1] verdict=accept
nftables.conf:7 kind=chain family=ip table=t chain=d verdict=return
`)
	got = read(t, nftSpec, "nftables.conf", "table ip t {\n\tchain c {\n\t\tjump nowhere\n\t}\n}\n")
	want(t, "an undeclared chain", got, `
nftables.conf:2 kind=chain family=ip table=t chain=c verdict=return not literal
nftables.conf:3 kind=rule family=ip table=t chain=c verdict=jump nowhere not literal
`)
	services := accepttest.File("etc/nftables.d/s.nft", "table inet f {\n\tchain services {\n\t\ttcp dport 22 accept\n\t}\n}\n")
	main := "table inet f {\n\tchain i {\n\t\ttype filter hook input priority 0;\n\t\tjump services\n\t}\n}\ninclude \"nftables.d/*.nft\"\n"
	refused(t, "a chain an include declares later", rows(ext.Extract(t, nftSpec, accepttest.File("etc/nftables.conf", "flush ruleset\n"+main), services)), "etc/nftables.conf:5", "later command")
	got = rows(ext.Extract(t, nftSpec, accepttest.File("etc/nftables.conf", main), services))
	want(t, "a chain an include declares later, no flush", got, `
etc/nftables.conf:2 kind=chain family=inet table=f chain=i hook=input policy=accept verdict=accept not literal
etc/nftables.conf:4 kind=rule family=inet table=f chain=i hook=input policy=accept verdict=jump services not literal
etc/nftables.d/s.nft:2 kind=chain family=inet table=f chain=services verdict=return not literal
etc/nftables.d/s.nft:3 kind=rule family=inet table=f chain=services protocol=[tcp] dport=[22] verdict=accept not literal
etc/nftables.d/s.nft:3 kind=rule family=inet table=f chain=services protocol=[tcp] dport=[22] verdict=accept not literal
`)
	got = read(t, nftSpec, "nftables.conf", "add chain inet f c\nadd rule inet f c accept\n")
	want(t, "a table the host may hold", got, `
nftables.conf:1 kind=chain family=inet table=f chain=c verdict=return not literal
nftables.conf:2 kind=rule family=inet table=f chain=c verdict=accept not literal
`)
	got = read(t, nftSpec, "nftables.conf", "create table ip t\nadd chain ip t c\nadd rule ip t c accept\n")
	want(t, "a create the host may refuse", got, `
nftables.conf:2 kind=chain family=ip table=t chain=c verdict=return not literal
nftables.conf:3 kind=rule family=ip table=t chain=c verdict=accept not literal
`)
}

// A comment on a line of its own after a line that a backslash continues
// joins the next line to the rule, as nft's scanner drops the whole line,
// its newline too. Planted break: comment leaving the newline.
func TestACommentLineAfterAContinuation(t *testing.T) {
	got := read(t, nftSpec, "nftables.conf", "flush ruleset\ntable ip t {\n\tchain c {\n\t\tmeta mark 1 \\\n# a note\n\t\taccept\n\t}\n}\n")
	want(t, "one rule", got, `
nftables.conf:3 kind=chain family=ip table=t chain=c verdict=return
nftables.conf:4 kind=rule family=ip table=t chain=c verdict=accept other=[meta mark 1]
`)
}

// A file of the request that an include errata cannot resolve may name,
// by its base name, is one the host may load from nft's working directory:
// it is read as a main, with every record not literal. Planted break:
// namedByUnresolved naming nothing.
func TestAFileAnUnresolvedIncludeMayNameIsNotLiteral(t *testing.T) {
	got := rows(ext.Extract(t, nftSpec, accepttest.File("nftables.conf", "flush ruleset\ninclude \"./rules.nft\"\n"), accepttest.File("fw/rules.nft", "table ip t {\n\tchain c {\n\t\taccept\n\t}\n}\n")))
	want(t, "named by base name", got, `
nftables.conf:2 kind=include other=[./rules.nft] not literal
fw/rules.nft:2 kind=chain family=ip table=t chain=c verdict=return not literal
fw/rules.nft:3 kind=rule family=ip table=t chain=c verdict=accept not literal
`)
}
