package firewall

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// A rule is read statement by statement. errata reads the matches a
// record's fields name (ip and ip6 saddr and daddr, ip protocol, ip6
// nexthdr and meta l4proto, the ports of tcp, udp, sctp, dccp, udplite and
// th, and iif, iifname, oif and oifname, with meta or without), the
// verdict, and a vmap over one of those fields, which gives a record for
// each of its elements. counter, log and the rule's comment match nothing
// and are dropped. Any other statement goes to other as written, and must
// start with a word nft starts a statement with.

// starters are the words a statement of a rule starts with: the keywords
// of nft's first state that start an expression or a statement.
var starters = strings.Fields(`ah arp cgroup comp counter cpu ct day dccp dnat drop accept continue dst
dup ecn esp ether exthdr fib frag fwd geneve goto gre gretap hbh hour ibriport ibrname icmp icmpv6
igmp iif iifgroup iifname iiftype ip ip6 ipsec jhash jump last limit log mark masquerade meta meter
mh nftrace notrack numgen obriport obrname oif oifgroup oifname oiftype osf pkttype queue quota random
redirect reject return rt rt0 rt2 rtclassid sctp secmark set skgid skuid snat socket srh symhash
synproxy tcp th time tproxy udp udplite update add delete vlan vxlan xt`)

// portHeaders are the headers whose sport and dport errata reads, each
// naming the protocol; th names none.
var portHeaders = []string{"tcp", "udp", "sctp", "dccp", "udplite", "th"}

// portProtocols are the transport protocols with ports, whose header's
// sport and dport errata reads.
var portProtocols = []string{"tcp", "udp", "sctp", "dccp", "udplite"}

// impliedHeaders are the headers whose use names a protocol even where
// errata does not read the field.
var impliedHeaders = map[string]string{"tcp": "tcp", "udp": "udp", "sctp": "sctp", "dccp": "dccp", "udplite": "udplite", "icmp": "icmp", "icmpv6": "ipv6-icmp"}

// terminal are the verdicts after which nft takes no statement.
var terminal = []string{"accept", "drop", "continue", "return", "jump", "goto", "queue", "reject", "masquerade", "snat", "dnat", "redirect"}

// ruleReader is the state of one rule's read.
type ruleReader struct {
	toks     []tok
	i        int
	table    *nTable
	rec      record
	seen     map[string]bool
	run      []string
	vmap     []vmapEntry
	field    string
	runs     [][]tok  // the statements kept in other, as written, which checkRuns checks
	runToks  []tok    // the tokens of the run being read
	chain    *nChain  // the chain the rule is in, nil for none known
	done     bool     // a terminal verdict was read
	l3       string   // the network layer a header names: ip or ip6
	l4       string   // the transport protocol a header or a match names
	read     *nftRead // the read, which a set the files lack marks unresolved
	protos   []string // the protocols the rule's positive matches all allow
	protoSet bool     // a positive match on the protocol was read
	protoNot []string // the protocols a match excludes
	epoch    int      // the command that added the rule
	key      string   // the construct of the statement being read, which a failure in it checks
	keyAt    tok      // where that statement starts
}

// vmapEntry is one element of a vmap: the field's values and the verdict.
type vmapEntry struct {
	values  []string
	verdict string
}

// readRule reads a rule of table t into its records: one, or one for each
// element of its vmap.
func readRule(rule nRule, t *nTable, c *nChain, r *nftRead) ([]record, error) {
	rr := &ruleReader{toks: rule.toks, table: t, chain: c, seen: map[string]bool{}, read: r, epoch: rule.epoch}
	rr.rec = emptyRecord(rule.file, rule.line, t.family, t.name, "")
	rr.rec.kind, rr.rec.verdict, rr.rec.epoch = kindRule, "continue", rule.epoch
	for _, tk := range rule.toks {
		rr.rec.notLiteral = rr.rec.notLiteral || tk.unresolved
	}
	if err := rr.statements(); err != nil {
		// A statement errata does not model leaves the read not literal:
		// the rule's record holds what came before it.
		if err := r.settle(err, rr.key, rr.keyAt); err != nil {
			return nil, err
		}
		rr.rec.notLiteral = true
		return []record{rr.rec}, nil
	}
	if rr.vmap == nil {
		return []record{rr.rec}, nil
	}
	return rr.vmapRecords(), nil
}

// vmapRecords are the records of a rule that ends in a vmap: one for each
// element the rule's other matches leave a packet, with its verdict.
func (rr *ruleReader) vmapRecords() []record {
	var out []record
	for _, e := range rr.vmap {
		if rr.field == "protocol" && rr.protoSet && len(e.values) == 1 && !slices.Contains(rr.rec.protocol, e.values[0]) {
			continue // the rule's other matches leave this element no packet
		}
		rec := rr.rec
		rec.verdict = e.verdict
		rec.setField(rr.field, e.values)
		out = append(out, rec)
	}
	return out
}

// statements reads the rule's statements and then its protocol field,
// refusing a port on a protocol that has none.
func (rr *ruleReader) statements() error {
	for rr.i < len(rr.toks) {
		if err := rr.statement(); err != nil {
			return err
		}
	}
	rr.endRun()
	if err := rr.checkRuns(); err != nil {
		return err
	}
	protocol, err := rr.protocolField(rr.toks[0])
	if err != nil {
		return err
	}
	rr.rec.protocol = protocol
	return rr.checkPorts(rr.toks[0])
}

// checkPorts refuses ports on a rule whose protocol is known and has no
// ports: th dport after a match on icmp reads bytes of the icmp header
// that nft lists under icmp's names, not a port.
func (rr *ruleReader) checkPorts(at tok) error {
	ports := len(rr.rec.sport) > 0 || len(rr.rec.dport) > 0 || rr.field == "sport" || rr.field == "dport"
	if !ports || !rr.protoSet || slices.ContainsFunc(rr.protos, func(p string) bool { return slices.Contains(portProtocols, p) }) {
		return nil
	}
	return unread(at, "a port on a rule of "+strings.Join(rr.protos, ", "))
}

// runWord refuses t as the next word of a statement errata does not
// read: a define's value where the statement or its field starts, and a
// word that starts no statement where one starts.
func (rr *ruleReader) runWord(t tok, starts bool) error {
	switch {
	case t.defined && (len(rr.run) == 0 || slices.Contains(starters, rr.run[len(rr.run)-1])):
		return fail(t, "a define's value %s where nft wants a statement or a field, and takes a define only as a value", shown(t))
	case len(rr.run) == 0 && !starts:
		return fail(t, "%s where a statement starts, which nft refuses", shown(t))
	}
	return nil
}

// defineAsField refuses a define's value where a match of field starts,
// which nft takes only as a value: as the header, or as the field after
// it.
func defineAsField(t, n tok, field string) error {
	switch {
	case field == "":
	case t.defined:
		return fail(t, "a define's value %s where nft wants a statement, and takes a define only as a value", shown(t))
	case n.defined && !slices.Contains(ifaceFields, t.text):
		return fail(n, "a define's value %s after %s, where nft wants a field and takes no define", shown(n), t.text)
	}
	return nil
}

// peekAt is the token n past the current one, eof past the rule's end.
func (rr *ruleReader) peekAt(n int) tok {
	if rr.i+n < len(rr.toks) {
		return rr.toks[rr.i+n]
	}
	return eof
}

// setKey makes key, of the statement that starts at at, the construct a
// failure checks.
func (rr *ruleReader) setKey(key string, at tok) {
	rr.key, rr.keyAt = key, at
	rr.read.consult(key)
}

// matchKey is the construct of nftModelled a match at t, n reads: the
// header and its field, or the interface match, with meta or without.
func matchKey(t, n tok) string {
	switch {
	case slices.Contains(ifaceFields, t.text):
		return "statement " + t.text
	case t.is("meta") && slices.Contains(ifaceFields, n.text):
		return "statement " + n.text
	}
	return "statement " + t.text + " " + n.text
}

// statement reads the statement at the current token, or adds the token
// to the run of other. A token after the verdict is the verdict's to
// check: nft refuses a statement after a terminal one.
func (rr *ruleReader) statement() error {
	t, n := rr.peekAt(0), rr.peekAt(1)
	if rr.done && !t.is("comment") {
		return fail(t, "%s after the rule's verdict, which nft refuses", shown(t))
	}
	field, proto := matchField(t, n)
	switch {
	case field != "":
		rr.endRun()
		rr.setKey(matchKey(t, n), t)
		if err := defineAsField(t, n, field); err != nil {
			return err
		}
		return rr.match(t, field, proto)
	case t.kind == tWord && slices.Contains(terminal, t.text) && !rr.statusValue(t):
		rr.endRun()
		rr.setKey("statement "+t.text, t)
		return rr.verdict(t)
	}
	return rr.unmatched(t, n)
}

// statusValue reports whether t, snat or dnat, is a value of the ct status
// being read rather than a verdict, as nft's grammar takes both words as a
// value after ct status.
func (rr *ruleReader) statusValue(t tok) bool {
	k := len(rr.runToks)
	if !t.is("snat") && !t.is("dnat") || k < 2 || statementName(rr.runToks) != "ct status" {
		return false
	}
	return slices.ContainsFunc([]string{"status", ",", "==", "!=", "eq", "ne"}, rr.runToks[k-1].is)
}

// unmatched reads a statement that matches nothing errata keeps in a
// field: a counter, log or comment, which say nothing of the match, or
// another errata keeps whole in other.
func (rr *ruleReader) unmatched(t, n tok) error {
	switch {
	case t.is("counter") || t.is("log") || t.is("comment"):
		rr.endRun()
		rr.setKey("statement "+t.text, t)
		return rr.dropped(t)
	case t.is("{") && len(rr.run) > 0:
		rr.braceRun()
		return nil
	}
	return rr.other(t, n)
}

// braceRun adds a { } group of a statement errata does not read, such as
// the key of add @set { ip saddr }, to the run whole: what it holds names
// the key, and matches nothing.
func (rr *ruleReader) braceRun() {
	depth := 0
	for rr.i < len(rr.toks) {
		t := rr.toks[rr.i]
		rr.run, rr.runToks, rr.i = append(rr.run, tokText(t)), append(rr.runToks, t), rr.i+1
		if depth, _ = nesting(t, depth); depth == 0 {
			return
		}
	}
}

// fieldOf is the record field each match errata reads fills, by its
// header and field: ip and ip6 saddr and daddr, the protocol, the ports of
// each header portHeaders names, and meta's interfaces.
var fieldOf = func() map[string]string {
	m := map[string]string{"ip saddr": "ip saddr", "ip daddr": "ip daddr", "ip6 saddr": "ip6 saddr", "ip6 daddr": "ip6 daddr",
		"ip protocol": "protocol", "ip6 nexthdr": "protocol", "meta l4proto": "protocol"}
	for _, h := range portHeaders {
		m[h+" sport"], m[h+" dport"] = "sport", "dport"
	}
	for _, f := range ifaceFields {
		m["meta "+f] = f
	}
	return m
}()

// ifaceFields are the interface matches, which nft takes with meta before
// them or alone.
var ifaceFields = []string{"iif", "iifname", "oif", "oifname"}

// matchField is the record field the statement at t, n reads, "" for none,
// and the protocol its header names.
func matchField(t, n tok) (string, string) {
	if t.kind != tWord {
		return "", ""
	}
	if f, ok := fieldOf[t.text+" "+n.text]; ok && n.kind == tWord {
		return f, impliedHeaders[t.text]
	}
	if slices.Contains(ifaceFields, t.text) {
		return t.text, ""
	}
	return "", ""
}

// endRun ends the run of other, adding it as one entry: its words joined
// by a blank, a comma with none around it, as nft list ruleset writes a
// list.
func (rr *ruleReader) endRun() {
	if len(rr.run) == 0 {
		return
	}
	var b strings.Builder
	for i, w := range rr.run {
		if i > 0 && w != "," && rr.run[i-1] != "," {
			b.WriteByte(' ')
		}
		b.WriteString(w)
	}
	rr.rec.other = append(rr.rec.other, b.String())
	rr.runs = append(rr.runs, rr.runToks)
	rr.run, rr.runToks = nil, nil
}

// other adds t to the run of other: a run starts with a word a statement
// starts with, and a header's word starts a new one before a field of its
// own, naming its protocol.
func (rr *ruleReader) other(t, n tok) error {
	starts := starter(t)
	if len(rr.run) == 0 {
		rr.setKey("statement "+statementName(rr.toks[rr.i:]), t)
	}
	if err := rr.runWord(t, starts); err != nil {
		return err
	}
	if starts && n.kind == tWord && !starter(n) && !slices.Contains(terminal, n.text) {
		if err := rr.header(t); err != nil {
			return err
		}
	}
	rr.run, rr.runToks = append(rr.run, tokText(t)), append(rr.runToks, t)
	rr.i++
	return nil
}

// starter reports whether t is a word a statement starts with.
func starter(t tok) bool {
	return t.kind == tWord && slices.Contains(starters, t.text)
}

// header records what a header errata does not read a field of names: a
// transport protocol, which starts a new run of other, or a network layer.
func (rr *ruleReader) header(t tok) error {
	if err := rr.checkFamily(t, t.text); err != nil {
		return err
	}
	if p, ok := impliedHeaders[t.text]; ok {
		rr.endRun()
		rr.setKey("statement "+statementName(rr.toks[rr.i:]), t)
		if err := rr.layer(t, "", p); err != nil {
			return err
		}
		return rr.constrain(t, []string{p})
	}
	if t.text == "ip" || t.text == "ip6" {
		return rr.layer(t, t.text, "")
	}
	return nil
}

// tokText is t as other writes it.
func tokText(t tok) string {
	switch t.kind {
	case tString:
		return strconv.Quote(t.text)
	case tVar:
		return "$" + t.text
	case tSetRef:
		return "@" + t.text
	}
	return t.text
}

// constrain adds a match on the protocol: the positive values intersect
// what the rule's earlier matches allow, as a packet must pass each, and
// the excluded ones are kept apart. A rule whose matches allow no
// protocol at all errata refuses rather than read as a record.
func (rr *ruleReader) constrain(at tok, values []string) error {
	var pos []string
	for _, v := range values {
		if n, ok := strings.CutPrefix(v, "!"); ok {
			rr.protoNot = append(rr.protoNot, n)
		} else if !slices.Contains(pos, v) {
			pos = append(pos, v)
		}
	}
	if len(pos) == 0 {
		return nil
	}
	if rr.protoSet {
		pos = slices.DeleteFunc(pos, func(p string) bool { return !slices.Contains(rr.protos, p) })
		if len(pos) == 0 {
			return unread(at, "a protocol match that leaves the rule no protocol to match")
		}
	}
	rr.protos, rr.protoSet = pos, true
	return nil
}

// protocolField is the record's protocol field: the protocols allowed,
// less those excluded, or the excluded ones led by ! when nothing names
// the protocols allowed.
func (rr *ruleReader) protocolField(at tok) ([]string, error) {
	if !rr.protoSet {
		var out []string
		for _, n := range rr.protoNot {
			if !slices.Contains(out, "!"+n) {
				out = append(out, "!"+n)
			}
		}
		return out, nil
	}
	out := slices.DeleteFunc(slices.Clone(rr.protos), func(p string) bool { return slices.Contains(rr.protoNot, p) })
	if len(out) == 0 {
		return nil, unread(at, "protocol matches that leave the rule no protocol to match")
	}
	return out, nil
}

// dropped reads counter, log or comment and what they take, none of which
// decides what the rule matches.
func (rr *ruleReader) dropped(t tok) error {
	rr.i++
	switch t.text {
	case "comment":
		if err := checkCommentValue(t, rr.peekAt(0), rr.i < len(rr.toks)); err != nil {
			return err
		}
		rr.i++
		if rr.i < len(rr.toks) {
			return fail(rr.peekAt(0), "%s after the rule's comment, which nft refuses", shown(rr.peekAt(0)))
		}
		return nil
	case "counter":
		return rr.checkCounter()
	case "log":
		return rr.checkLog(t)
	}
	return nil
}

// jump reads the chain after jump or goto, t.
func (rr *ruleReader) jump(t tok) error {
	c := rr.peekAt(0)
	if c.kind != tWord && c.kind != tString {
		return unread(c, t.text+" "+shown(c))
	}
	if c.kind == tWord && slices.Contains(keywords, c.text) {
		return fail(c, "%s %s, which nft refuses: a chain's name is no keyword, unless in double quotes", t.text, c.text)
	}
	rr.rec.verdict = t.text + " " + c.text
	rr.i++
	return nil
}

// verdict reads a verdict: accept, drop, continue or return, jump or goto
// and a chain, or queue, reject or a NAT statement with what it takes.
// Nothing but the rule's comment may follow.
func (rr *ruleReader) verdict(t tok) error {
	rr.i++
	rr.done = true
	switch t.text {
	case "jump", "goto":
		return rr.jump(t)
	case "accept", "drop", "continue", "return":
		rr.rec.verdict = t.text
		return nil
	case "reject":
		rr.rec.verdict = t.text
		return rr.checkReject(t)
	}
	rr.note(t, "the statement "+t.text)
	rr.rec.verdict = t.text
	for rr.i < len(rr.toks) && !rr.peekAt(0).is("comment") {
		rr.i++
	}
	return nil
}

// match reads a match on field: an operator, then a value, a set, a named
// set or a define, or a vmap over the field.
func (rr *ruleReader) match(at tok, field, proto string) error {
	rr.i += 2
	if slices.Contains(ifaceFields, at.text) {
		rr.i--
	}
	if err := rr.matchHeader(at, proto); err != nil {
		return err
	}
	if p := rr.peekAt(0); p.is("set") || p.is("map") {
		return unread(p, "the statement "+at.text+" "+field+" "+p.text)
	}
	if rr.peekAt(0).is("vmap") {
		return rr.readVmap(field)
	}
	values, err := rr.value(at, field)
	if err != nil {
		return err
	}
	return rr.set(at, field, values)
}

// matchHeader checks the header of a match at at against the table and
// the rule's context, and adds the protocol it names.
func (rr *ruleReader) matchHeader(at tok, proto string) error {
	if err := rr.checkFamily(at, at.text); err != nil {
		return err
	}
	if err := rr.layer(at, at.text, proto); err != nil {
		return err
	}
	if rr.peekAt(0).is(".") {
		return unread(rr.peekAt(0), "a concatenation")
	}
	if proto == "" {
		return nil
	}
	return rr.constrain(at, []string{proto})
}

// layer records the network layer and the transport protocol a header
// names, refusing a header of another protocol than the rule's context
// holds, which nft refuses as conflicting protocols. The context is what
// the last header or positive match on the protocol named: one protocol,
// or * for a set of several, after which nft takes no header of that
// layer.
func (rr *ruleReader) layer(at tok, header, proto string) error {
	if err := rr.network(at, header); err != nil {
		return err
	}
	switch {
	case proto == "":
	case rr.l4 == "*":
		return fail(at, "%s after a match on a set of protocols, which nft refuses as conflicting protocols", proto)
	case rr.l4 != "" && rr.l4 != proto:
		return fail(at, "%s after %s in one rule, which nft refuses as conflicting transport protocols", proto, rr.l4)
	}
	if proto != "" {
		rr.l4 = proto
	}
	return nil
}

// network records the network layer an ip or ip6 header names, refusing
// the other after one.
func (rr *ruleReader) network(at tok, header string) error {
	if header != "ip" && header != "ip6" {
		return nil
	}
	if rr.l3 != "" && rr.l3 != header {
		return fail(at, "%s after %s in one rule, which nft refuses as conflicting network layers", header, rr.l3)
	}
	rr.l3 = header
	return nil
}

// checkFamily refuses an ip match in an ip6 table and an ip6 match in an
// ip table, which nft refuses as conflicting network layers, and a header
// of arpConflicts in an arp table.
func (rr *ruleReader) checkFamily(at tok, header string) error {
	family := rr.table.family
	if header == "ip" && family == "ip6" || header == "ip6" && family == "ip" || family == "arp" && slices.Contains(arpConflicts, header) && !rr.l4Holds(header) {
		return fail(at, "%s in a table of the family %s, which nft refuses as conflicting protocols", header, family)
	}
	return nil
}

// l4Holds reports whether the rule's context holds the one transport
// protocol header names, as a positive meta l4proto of it leaves it: nft
// then takes the header in a table of the family arp too.
func (rr *ruleReader) l4Holds(header string) bool {
	return rr.l4 != "" && rr.l4 == impliedHeaders[header]
}

// arpConflicts are the headers nft refuses in a table of the family arp,
// whose packets hold no IP header, unless a meta l4proto of the header's
// protocol comes first (measured with nft 1.1.3: th and meta l4proto it
// takes).
var arpConflicts = []string{"ip", "ip6", "tcp", "udp", "sctp", "dccp", "udplite", "icmp", "icmpv6"}

// protoContext sets the context a positive match on the protocol leaves,
// as proto_ctx_update does: the one protocol, or * for several.
func (rr *ruleReader) protoContext(values []string) {
	if len(values) == 0 || strings.HasPrefix(values[0], "!") {
		return
	}
	rr.l4 = values[0]
	if len(values) > 1 {
		rr.l4 = "*"
	}
}

// set puts values in the record's field, a protocol as constrain reads it,
// refusing a second positive match
// on it, which would have to hold with the first and which a list cannot
// say.
func (rr *ruleReader) set(at tok, field string, values []string) error {
	key := fieldKey(field)
	if key == "protocol" {
		rr.protoContext(values)
		return rr.constrain(at, values)
	}
	positive := slices.ContainsFunc(values, func(v string) bool { return !strings.HasPrefix(v, "!") })
	if positive && rr.seen[key] {
		return unread(at, "a second match on "+key+", which a list cannot hold with the first")
	}
	rr.seen[key] = rr.seen[key] || positive
	rr.rec.setField(key, append(rr.rec.getField(key), values...))
	return nil
}

// fieldKey is the record's field a match's field fills.
func fieldKey(field string) string {
	switch field {
	case "ip saddr", "ip6 saddr":
		return "saddr"
	case "ip daddr", "ip6 daddr":
		return "daddr"
	case "iif", "iifname":
		return "iif"
	case "oif", "oifname":
		return "oif"
	}
	return field
}

// getField is the list field key of r.
func (r *record) getField(key string) []string {
	switch key {
	case "saddr":
		return r.saddr
	case "daddr":
		return r.daddr
	case "sport":
		return r.sport
	case "dport":
		return r.dport
	case "iif":
		return r.iif
	case "oif":
		return r.oif
	}
	return r.protocol
}

// setField sets the list field key of r, a match's field written as
// fieldKey writes it or as it is.
func (r *record) setField(field string, v []string) {
	switch fieldKey(field) {
	case "saddr":
		r.saddr = v
	case "daddr":
		r.daddr = v
	case "sport":
		r.sport = v
	case "dport":
		r.dport = v
	case "iif":
		r.iif = v
	case "oif":
		r.oif = v
	default:
		r.protocol = v
	}
}

// value reads a match's operator and value, each element written as the
// field's type prints it.
func (rr *ruleReader) value(at tok, field string) ([]string, error) {
	op := rr.peekAt(0)
	cmp, ok := operators[op.text]
	if ok && op.is(op.text) {
		rr.i++
	} else {
		cmp = ""
	}
	elems, err := rr.elements(at, field)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range elems {
		v, err := rr.element(e, field, cmp)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if fk := fieldKey(field); (fk == "saddr" || fk == "daddr") && slices.ContainsFunc(out, everyAddress) {
		return everyAddressMatch(at, field, cmp)
	}
	return negate(out, cmp == "!="), nil
}

// everyAddress reports whether v is a prefix of length 0, which matches
// every address of its family.
func everyAddress(v string) bool {
	return v == "0.0.0.0/0" || v == "::/0"
}

// everyAddressMatch is a match on addresses that holds a prefix of length
// 0: no address, as iptables reads -s 0/0, so that one rule reads alike in
// both formats. One that excludes it matches no packet, which errata does
// not read.
func everyAddressMatch(at tok, field, cmp string) ([]string, error) {
	if cmp == "!=" {
		return nil, unread(at, field+" != a prefix of length 0, which no address passes")
	}
	return []string{}, nil
}

// operators are the relational operators of a match, each as errata
// writes it: "" for equality, which is the default.
var operators = map[string]string{"==": "", "eq": "", "!=": "!=", "ne": "!=", "<": "<", "lt": "<", ">": ">", "gt": ">", "<=": "<=", "le": "<=", ">=": ">=", "ge": ">="}

// elements reads a value: one element, { a, b, ... }, @set or a define
// errata could not resolve. A named set's elements stand in for it when
// the files show them all; else the set's name stands, not literal.
func (rr *ruleReader) elements(at tok, field string) ([]tok, error) {
	t := rr.peekAt(0)
	switch {
	case t.kind == tSetRef:
		rr.i++
		return rr.namedSet(t, field)
	case t.is("{"):
		return rr.braced(t)
	case keywordValue(t):
		return nil, fail(t, "%s where %s wants a value, a keyword nft refuses there", t.text, shown(at))
	case typedKeyword(t, field):
		return nil, fail(t, "%s on %s, a constant of another type, which nft refuses", t.text, field)
	case valueTok(t) && rr.peekAt(1).flagList:
		return nil, fail(rr.peekAt(1), "a define's values joined by commas outside { }, a list nft takes only of flags, which %s holds none of, so nft refuses it", shown(at))
	case valueTok(t):
		rr.i++
		return []tok{rr.joined(t)}, nil
	case slices.ContainsFunc(bitwise, t.is):
		return nil, unread(t, "a bitwise operation "+t.text+" on "+field)
	}
	return nil, fail(t, "%s where %s wants a value, which nft refuses", shown(t), shown(at))
}

// braced reads the elements of the { at t.
func (rr *ruleReader) braced(t tok) ([]tok, error) {
	end := closing(rr.toks, rr.i)
	if end < 0 {
		return nil, fail(t, "a { with no closing }, which nft refuses")
	}
	if err := rr.read.noteOptions(rr.toks[rr.i : end+1]); err != nil {
		return nil, err
	}
	got, err := braceElements(rr.toks[rr.i:end+1], t)
	rr.i = end + 1
	return got, err
}

// bitwise are the operators of a bitwise operation on a field.
var bitwise = []string{"&", "|", "^", "<<", ">>"}

// namedSet is the elements of the set @t names, or t itself, not literal,
// when the packets fill the set or the files do not declare it.
func (rr *ruleReader) namedSet(t tok, field string) ([]tok, error) {
	s, err := rr.lookupSet(t, field)
	if err != nil {
		return nil, err
	}
	// A set the files give no element matches nothing until the host
	// fills it, as fail2ban and sshguard do: the rule is not literal, never
	// one that matches every address.
	if s == nil || s.dynamic || s.isMap || len(s.elems) == 0 {
		rr.rec.notLiteral = true
		return []tok{t}, nil
	}
	return braceElements(s.elems, t)
}

// lookupSet is the set or map @t names, nil when the table does not hold
// it when the rule comes in: declared nowhere, or by a later command than
// the rule's. Once the read holds the whole ruleset nft refuses that, and
// before it the host may hold the set, so the read is unresolved. A set of
// another type than field's nft refuses. Once a construct errata does not
// model touched the table, the set is nil too (knows).
func (rr *ruleReader) lookupSet(t tok, field string) (*nSet, error) {
	s := rr.table.sets[t.text]
	missing := s == nil || s.knownAt > rr.epoch
	switch {
	case !rr.read.knows(rr.table):
		// What the set holds, and its type, may differ from the read's.
		return nil, nil
	case missing && rr.read.whole(rr.table):
		return nil, fail(t, "@%s, a set the table does not hold when the rule comes in, which nft refuses", t.text)
	case missing:
		rr.read.unresolved = true
		return nil, nil
	}
	keyType, _, _ := strings.Cut(s.typ, ":")
	if want := fieldTypes[field]; s.typ != "" && want != "" && strings.TrimSpace(keyType) != want {
		return nil, fail(t, "@%s holds %s, and %s wants %s, a datatype mismatch nft refuses", t.text, strings.TrimSpace(keyType), field, want)
	}
	return s, nil
}

// fieldTypes are the types of the fields errata reads, by match field.
var fieldTypes = map[string]string{"ip saddr": "ipv4_addr", "ip daddr": "ipv4_addr", "ip6 saddr": "ipv6_addr", "ip6 daddr": "ipv6_addr",
	"protocol": "inet_proto", "sport": "inet_service", "dport": "inet_service",
	"iif": "iface_index", "oif": "iface_index", "iifname": "ifname", "oifname": "ifname"}

// joined is t with a / or - and the word after it joined to it, as nft
// reads 10.0.0.0 / 8 and 1 - 9 as one prefix and one range.
func (rr *ruleReader) joined(t tok) tok {
	if n := rr.peekAt(0); quotedRange(t, n) {
		rr.i++
		return quotedEnd(t, n)
	}
	for rr.peekAt(0).is("/") || rr.peekAt(0).is("-") {
		n := rr.peekAt(1)
		if n.kind != tWord {
			break
		}
		t.text += rr.peekAt(0).text + n.text
		rr.i += 2
	}
	return t
}

// quotedRange reports whether t, a word that ends in -, and the string n
// after it are a range to a quoted end.
func quotedRange(t, n tok) bool {
	return t.kind == tWord && strings.HasSuffix(t.text, "-") && n.kind == tString
}

// quotedEnd joins the string n to t, a word that ends in -, as nft reads
// 22-"http": a range to a quoted end, which nft resolves as it resolves a
// string, so the joined element is read as one.
func quotedEnd(t, n tok) tok {
	t.text += n.text
	t.kind = tString
	return t
}

// closing is the index of the } that closes the { at i, -1 for none.
func closing(toks []tok, i int) int {
	depth := 0
	for j := i; j < len(toks); j++ {
		switch {
		case toks[j].is("{"):
			depth++
		case toks[j].is("}"):
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// braceElements are the elements of { a, b, ... }, refusing an element
// that is no single value: a nested set or an element with options.
func braceElements(toks []tok, at tok) ([]tok, error) {
	if len(toks) < 2 || !toks[0].is("{") || !toks[len(toks)-1].is("}") {
		return nil, unread(at, "the elements of "+shown(at)+" other than { ... }")
	}
	var out []tok
	inner := toks[1 : len(toks)-1]
	for i := 0; i < len(inner); i++ {
		if inner[i].flagList {
			return nil, fail(inner[i], "a define's values joined by commas outside { }, a list nft takes only of flags, which %s holds none of, so nft refuses it", shown(at))
		}
		if inner[i].is(",") {
			continue
		}
		got, next, err := nextElements(inner, i, at)
		if err != nil {
			return nil, err
		}
		out, i = append(out, got...), next
	}
	if len(out) == 0 {
		return nil, syntaxError("syntax token", at, "an empty set, which nft refuses")
	}
	return out, nil
}

// afterElement are the words nft's grammar takes after an element of a
// set before a comma: the element's options and statements
// (set_elem_options, set_elem_stmt) and the operators of a value
// (basic_rhs_expr). Any other value there is a syntax error.
var afterElement = strings.Fields(`timeout expires comment counter limit quota last ct and or xor lshift rshift .`)

// rhsKeywords are the keywords nft's grammar takes as a value
// (primary_rhs_expr: keyword_expr, boolean_keys and the protocols).
var rhsKeywords = strings.Fields(`ether ip ip6 vlan arp dnat snat ecn reset destroy original reply
label last exists missing tcp udp udplite esp ah icmp igmp icmpv6 gre comp dccp sctp redirect`)

// protoKeywords are the keywords nft's grammar reads as a protocol's
// number, which only a field of protocols takes.
var protoKeywords = strings.Fields(`tcp udp udplite esp ah icmp igmp icmpv6 gre comp dccp sctp`)

// typedKeyword reports whether t, outside braces, is a keyword nft reads
// as a constant of its own type that field's type is not: a protocol on
// any field but one of protocols, and exists, missing and redirect (a
// boolean and an ICMP type) on any field errata reads.
func typedKeyword(t tok, field string) bool {
	if t.kind != tWord || t.unresolved {
		return false
	}
	return slices.Contains(protoKeywords, t.text) && fieldKey(field) != "protocol" || t.is("exists") || t.is("missing") || t.is("redirect")
}

// keywordValue reports whether t is a keyword where a value stands that
// nft's grammar takes as none, such as accept in tcp dport accept.
func keywordValue(t tok) bool {
	return t.kind == tWord && !t.unresolved && slices.Contains(keywords, t.text) && !slices.Contains(rhsKeywords, t.text)
}

// valueTok reports whether t can be a value: a word, a string or a define.
func valueTok(t tok) bool {
	return t.kind == tWord || t.kind == tString || t.kind == tVar
}

// elementTok reports whether e can be a set's element: a value that is no
// verdict, which nft's grammar takes as a keyword.
func elementTok(e tok) bool {
	return valueTok(e) && (e.kind != tWord || !slices.Contains(terminal, e.text))
}

// nextElements are the elements of a set's list that start at inner[i],
// and the index of their last token: one element, or the elements of a
// set in the set, as a define of a set gives one, which nft merges.
func nextElements(inner []tok, i int, at tok) ([]tok, int, error) {
	if !inner[i].is("{") {
		e, next, err := setElement(inner, i)
		return []tok{e}, next, err
	}
	end := closing(inner, i)
	if end < 0 {
		return nil, 0, syntaxError("syntax brace", inner[i], "a { with no closing }, which nft refuses")
	}
	got, err := braceElements(inner[i:end+1], at)
	return got, end, err
}

// setElement is the element of a set at inner[i], a prefix or a range
// joined to it, and the index of its last token, refusing an element
// that is no single value.
func setElement(inner []tok, i int) (tok, int, error) {
	e := inner[i]
	if e.kind == tWord && slices.Contains(terminal, e.text) {
		return tok{}, 0, syntaxError("syntax token", e, "the verdict %s in a set, which nft's grammar takes as no element", e.text)
	}
	if !elementTok(e) {
		return tok{}, 0, unread(e, shown(e)+" in a set")
	}
	if keywordValue(e) {
		return tok{}, 0, fail(e, "%s in a set, a keyword nft refuses as an element", e.text)
	}
	e, i = joinedElement(inner, i)
	i = skipOptions(inner, i)
	if i+1 < len(inner) {
		return e, i, afterAnElement(inner[i+1])
	}
	return e, i, nil
}

// afterAnElement checks n, what follows an element of a set and its
// options: a comma, or a value nft's grammar takes there by no rule, which
// it refuses, or something errata does not read.
func afterAnElement(n tok) error {
	switch {
	case n.is(","):
		return nil
	case valueTok(n) && !slices.Contains(afterElement, n.text):
		return syntaxError("syntax token", n, "%s after an element of a set with no comma between, which nft refuses", shown(n))
	}
	return unread(n, shown(n)+" after an element of a set")
}

// skipOptions is the index of the last option or statement after the
// element ending at inner[i], or i when none follows. They match nothing
// of the key, and noteOptions checks them.
func skipOptions(inner []tok, i int) int {
	if i+1 < len(inner) && inner[i+1].kind == tWord && slices.Contains(elementOptions, inner[i+1].text) {
		for i+1 < len(inner) && !inner[i+1].is(",") {
			i++
		}
	}
	return i
}

// joinedElement is the element at inner[i] with a quoted end, or a / or -
// and the word after it, joined to it, and the index of its last token.
func joinedElement(inner []tok, i int) (tok, int) {
	e := inner[i]
	if i+1 < len(inner) && quotedRange(e, inner[i+1]) {
		e, i = quotedEnd(e, inner[i+1]), i+1
	}
	for i+2 < len(inner) && (inner[i+1].is("/") || inner[i+1].is("-")) && inner[i+2].kind == tWord {
		e.text += inner[i+1].text + inner[i+2].text
		i += 2
	}
	return e, i
}

// element writes one element of field as its type prints it. A value the
// host decides (a host name, a service name, a protocol name errata does
// not know, a named set the packets fill or a define errata could not
// resolve) is kept as written and makes the record not literal.
func (rr *ruleReader) element(e tok, field, cmp string) (string, error) {
	if e.kind == tSetRef || e.kind == tVar {
		rr.rec.notLiteral = true
		return tokText(e), nil
	}
	return rr.fieldValue(e, field, cmp)
}

// fieldValue writes the element e of field as its type prints it.
func (rr *ruleReader) fieldValue(e tok, field, cmp string) (string, error) {
	key := fieldKey(field)
	switch {
	case key == "sport" || key == "dport":
		return rr.port(e, cmp)
	case ordered(cmp):
		return "", unread(e, cmp+" "+shown(e)+" on "+field)
	case key == "saddr" || key == "daddr":
		return rr.address(e, strings.HasPrefix(field, "ip6"))
	case field == "iif" || field == "oif":
		return rr.ifaceIndex(e), nil
	case key == "protocol":
		return rr.protocolElement(e)
	}
	return e.text, checkIfname(e)
}

// ifnameMax is the longest interface name iifname and oifname take, in
// bytes: IFNAMSIZ less its NUL.
const ifnameMax = 15

// checkIfname refuses an interface name of iifname or oifname that
// expr_evaluate_string refuses (evaluate.c): an empty one, one past
// ifnameMax bytes, a * that ends it counted, and a lone *.
func checkIfname(e tok) error {
	switch {
	case e.kind == tSetRef || e.kind == tVar:
		return nil
	case e.text == "":
		return fail(e, "an empty interface name, which nft refuses")
	case len(e.text) > ifnameMax:
		return fail(e, "the interface name %s of %d bytes, which nft refuses: it takes %d at most", shown(e), len(e.text), ifnameMax)
	case e.text == "*":
		return fail(e, "the interface name *, which nft refuses: it takes no name that is all wildcard")
	}
	return nil
}

// protocolElement is a protocol's element, refusing a number past 255,
// which nft refuses as out of range.
func (rr *ruleReader) protocolElement(e tok) (string, error) {
	if n, ok := parseUint(e.text, 1<<64-1); ok && n > 255 && e.kind == tWord {
		return "", fail(e, "the protocol %s, which nft refuses: it takes 255 at most", e.text)
	}
	return rr.protocolValue(e), nil
}

// protocolValue writes a protocol as nft names it; one nft asks
// /etc/protocols for makes the record not literal.
func (rr *ruleReader) protocolValue(e tok) string {
	builtin := nftProtocols
	if e.kind == tString {
		builtin = nil // a quoted name is no keyword, so /etc/protocols decides it
	}
	name, known := protocolName(e.text, builtin)
	rr.rec.notLiteral = rr.rec.notLiteral || !known
	return name
}

// ifaceIndex writes an element of iif or oif, as ifaceIndexText writes it;
// a name makes the record not literal.
func (rr *ruleReader) ifaceIndex(e tok) string {
	text, ok := ifaceIndexText(e.text)
	rr.rec.notLiteral = rr.rec.notLiteral || !ok
	return text
}

// ifaceIndexText writes an interface of iif or oif, and reports whether it
// is literal. nft looks a name up among the host's interfaces when it
// loads the file (ifindex_type_parse), and refuses one the host lacks, so a
// ruleset naming wg0 fails at boot when nft loads before wg0 exists. lo,
// which every network namespace holds, and an index in decimal, which nft
// takes unlooked, are literal; index 1 is lo's, and nft lists it so.
func ifaceIndexText(text string) (string, bool) {
	if text == "lo" {
		return text, true
	}
	n, err := strconv.ParseUint(text, 10, 31)
	switch {
	case err != nil || !decimal(text):
		return text, false
	case n == 1:
		return "lo", true
	}
	return strconv.FormatUint(n, 10), true
}

// ordered reports whether cmp is <, <=, > or >=.
func ordered(cmp string) bool {
	return cmp != "" && cmp != "!="
}

// address writes an address, prefix or range of the family, IPv6 when v6.
// A word that is none is a host name, which nft resolves.
func (rr *ruleReader) address(e tok, v6 bool) (string, error) {
	if e.kind == tString {
		return rr.quotedAddress(e, v6)
	}
	if text, ok, err := addrRangeText(e, v6); ok || err != nil {
		return text, err
	}
	host, bits, isPrefix := strings.Cut(e.text, "/")
	if a, ok := addrOf(host, v6); ok {
		return prefixOf(e, a, bits, isPrefix)
	}
	switch _, err := netip.ParseAddr(host); {
	case err == nil:
		return "", fail(e, "%s is no address of the family the match reads, which nft refuses", shown(e))
	case strings.ContainsAny(e.text[:1], "0123456789"):
		return "", fail(e, "%s, which nft's scanner reads as neither an address nor a host name, so nft refuses it", shown(e))
	}
	rr.rec.notLiteral = true
	return e.text, nil
}

// quotedAddress writes an address in quotes. nft hands the whole string
// to getaddrinfo, a / or a - in it and all, so an address of the family is
// literal, one of the other family nft refuses, and anything else is a host
// name the host resolves: not literal. So is an address with a zone, whose
// scope getaddrinfo looks up among the host's interfaces, and an IPv4
// address mapped into IPv6 in an ip match, which glibc's getaddrinfo maps
// back (measured: nft 1.1.3 loads ip saddr "::ffff:10.0.0.1").
func (rr *ruleReader) quotedAddress(e tok, v6 bool) (string, error) {
	if a, ok := addrOf(e.text, v6); ok {
		return a.String(), nil
	}
	if a, err := netip.ParseAddr(e.text); err == nil && a.Zone() == "" && (v6 || !a.Is4In6()) {
		return "", fail(e, "%s is no address of the family the match reads, which nft refuses", shown(e))
	}
	rr.rec.notLiteral = true
	return e.text, nil
}

// addrRangeText writes e as a range lo-hi of addresses of the family, and
// reports whether it is one.
func addrRangeText(e tok, v6 bool) (string, bool, error) {
	lo, hi, ok := strings.Cut(e.text, "-")
	if !ok {
		return "", false, nil
	}
	l, lok := addrOf(lo, v6)
	h, hok := addrOf(hi, v6)
	switch {
	case !lok || !hok:
		return "", false, nil
	case h.Less(l):
		return "", false, fail(e, "the range %s ends before it starts, which nft refuses", e.text)
	}
	return l.String() + "-" + h.String(), true, nil
}

// prefixOf writes the address a, or the prefix of bits from it when
// isPrefix, as nft lists it.
func prefixOf(e tok, a netip.Addr, bits string, isPrefix bool) (string, error) {
	if !isPrefix {
		return a.String(), nil
	}
	n, err := strconv.Atoi(bits)
	if err != nil || n < 0 || n > a.BitLen() {
		return "", fail(e, "the prefix %s, which nft refuses", e.text)
	}
	return prefixText(netip.PrefixFrom(a, n)), nil
}

// port writes a port or a range lo-hi, or a comparison as the range it
// matches. A word that is no number is a service name, which the host's
// /etc/services resolves.
func (rr *ruleReader) port(e tok, cmp string) (string, error) {
	if e.kind == tString {
		return rr.quotedPort(e, cmp)
	}
	lo, hi, isRange := strings.Cut(e.text, "-")
	l, lok := parseUint(lo, 65535)
	h, hok := l, lok
	if isRange {
		h, hok = parseUint(hi, 65535)
	}
	switch {
	case !lok || !hok:
		return rr.service(e)
	case h < l:
		return "", fail(e, "the range %s ends before it starts, which nft refuses", e.text)
	case isRange && ordered(cmp):
		return "", unread(e, cmp+" before a range")
	}
	return compareRange(e, l, h, cmp)
}

// service reads a port that is no number as nft's scanner reads it: a word
// led by a letter, - and all, is one service name, such as http-alt; a
// number, a - and a name is a range up to a service. The host's
// /etc/services resolves the name, so the record is not literal. Any other
// word led by a digit nft refuses.
func (rr *ruleReader) service(e tok) (string, error) {
	if digitLed(e) && !serviceRange(e.text) {
		return "", fail(e, "the port %s, which nft refuses", shown(e))
	}
	rr.rec.notLiteral = true
	return e.text, nil
}

// serviceRange reports whether text is a range of a port and a service
// name, lo-name, which nft's scanner reads as a number, a - and a name.
func serviceRange(text string) bool {
	lo, hi, ok := strings.Cut(text, "-")
	_, lok := parseUint(lo, 65535)
	return ok && lok && hi != "" && (hi[0] < '0' || hi[0] > '9')
}

// quotedPort reads a port in quotes, which nft reads with strtoumax of base
// 0 and else asks the host's /etc/services for: a number is the port, and
// anything else, a range among them, a service name, not literal.
func (rr *ruleReader) quotedPort(e tok, cmp string) (string, error) {
	if n, ok := parseUint(e.text, 65535); ok {
		return compareRange(e, n, n, cmp)
	}
	rr.rec.notLiteral = true
	return e.text, nil
}

// compareRange writes the ports lo to hi, or what a comparison with one
// port matches.
func compareRange(e tok, l, h uint64, cmp string) (string, error) {
	switch cmp {
	case "<":
		if l == 0 {
			return "", unread(e, "< 0, which matches no port")
		}
		return portRange(0, l-1), nil
	case "<=":
		return portRange(0, l), nil
	case ">":
		if l == 65535 {
			return "", unread(e, "> 65535, which matches no port")
		}
		return portRange(l+1, 65535), nil
	case ">=":
		return portRange(l, 65535), nil
	}
	return portRange(l, h), nil
}

// readVmap reads vmap { key : verdict, ... } over field, each key and
// verdict one of the rule's records. A named map's elements the files do
// not show, so the rule's record is not literal.
func (rr *ruleReader) readVmap(field string) error {
	rr.i++
	rr.done = true
	rr.setKey("statement vmap", rr.peekAt(-1))
	t := rr.peekAt(0)
	switch t.kind {
	case tSetRef:
		rr.i++
		return rr.namedVmap(t, field)
	case tVar:
		rr.i++
		rr.rec.notLiteral = true
		rr.rec.verdict = "vmap " + tokText(t)
		return nil
	}
	end := closing(rr.toks, rr.i)
	if !t.is("{") || end < 0 {
		return unread(t, "vmap "+shown(t))
	}
	inner := rr.toks[rr.i+1 : end]
	rr.i = end + 1
	return rr.vmapEntries(t, inner, field)
}

// namedVmap reads vmap @m: the elements of a verdict map the files give
// whole, as an anonymous vmap's, or else the map's name, not literal.
func (rr *ruleReader) namedVmap(t tok, field string) error {
	s, err := rr.lookupSet(t, field)
	if err != nil {
		return err
	}
	if s == nil || !s.isMap || !strings.HasSuffix(s.typ, ": verdict") || s.dynamic || len(s.elems) < 2 {
		rr.rec.notLiteral = true
		rr.rec.verdict = "vmap " + tokText(t)
		return nil
	}
	return rr.vmapEntries(t, s.elems[1:len(s.elems)-1], field)
}

// vmapEntries reads a vmap's elements over field, refusing an empty one
// and keys that overlap or name one value twice with two verdicts, which
// nft refuses. A key of every address is no address, as a match's is.
func (rr *ruleReader) vmapEntries(at tok, inner []tok, field string) error {
	rr.field = fieldKey(field)
	for len(inner) > 0 {
		entry, rest, err := rr.vmapEntry(inner, field)
		if err != nil {
			return err
		}
		// One element given twice alike nft keeps once.
		if !slices.ContainsFunc(rr.vmap, func(e vmapEntry) bool { return slices.Equal(e.values, entry.values) && e.verdict == entry.verdict }) {
			rr.vmap = append(rr.vmap, entry)
		}
		inner = rest
	}
	if len(rr.vmap) == 0 {
		return fail(at, "an empty vmap, which nft refuses")
	}
	if a, b, ok := vmapConflict(rr.field, rr.vmap); ok {
		return fail(at, "the vmap's keys %s and %s overlap, which nft refuses", a, b)
	}
	for i, e := range rr.vmap {
		if everyAddress(e.values[0]) {
			rr.vmap[i].values = []string{}
		}
	}
	return nil
}

// vmapConflict is two keys of a vmap over field that nft refuses
// together: spans that overlap, or one value with two verdicts.
func vmapConflict(field string, entries []vmapEntry) (string, string, bool) {
	kind := map[string]string{"saddr": "addr", "daddr": "addr", "sport": "port", "dport": "port"}[field]
	var spans []span
	verdicts := map[string]string{}
	for _, e := range entries {
		v := e.values[0]
		if sp, _, ok := spanOf(kind, v); ok {
			sp.data = e.verdict
			spans = append(spans, sp)
		} else if old, seen := verdicts[v]; seen && old != e.verdict {
			return v, v, true
		}
		verdicts[v] = e.verdict
	}
	return conflict(spans)
}

// span is the values an element matches, lo to hi, each as 16 bytes in
// order, with the element's text and a map's value for it.
type span struct {
	lo, hi     [16]byte
	text, data string
	family     int // 4 or 6 for an address, 0 for a port
}

// fits reports whether the span is of the set type typ: an IPv4 address
// in ipv4_addr, an IPv6 one in ipv6_addr, and a port in inet_service.
func (sp span) fits(typ string) bool {
	return map[string]int{"ipv4_addr": 4, "ipv6_addr": 6, "inet_service": 0}[typ] == sp.family
}

// spanOf is the span of an element of kind, "addr" for an address, a
// prefix or a range of them and "port" for a port or a range of them, and
// whether it is a prefix or a range; ok is false for an element errata
// reads no span of, such as a name.
func spanOf(kind, text string) (span, bool, bool) {
	switch kind {
	case "addr":
		return addrSpan(text)
	case "port":
		return portSpan(text)
	}
	return span{}, false, false
}

// addrSpan is the span of an address, a prefix or a range of addresses.
func addrSpan(text string) (span, bool, bool) {
	sp := span{text: text}
	if p, err := netip.ParsePrefix(text); err == nil {
		p = p.Masked()
		sp.lo, sp.hi, sp.family = p.Addr().As16(), p.Addr().As16(), addrFamily(p.Addr())
		for i := p.Bits() + 128 - p.Addr().BitLen(); i < 128; i++ {
			sp.hi[i/8] |= 0x80 >> (i % 8)
		}
		return sp, true, true
	}
	lo, hi, isRange := strings.Cut(text, "-")
	l, err := netip.ParseAddr(lo)
	h, herr := l, err
	if isRange {
		h, herr = netip.ParseAddr(hi)
	}
	if err != nil || herr != nil {
		return sp, false, false
	}
	sp.lo, sp.hi, sp.family = l.As16(), h.As16(), addrFamily(l)
	return sp, isRange, true
}

// addrFamily is 4 for an IPv4 address and 6 for any other.
func addrFamily(a netip.Addr) int {
	if a.Is4() {
		return 4
	}
	return 6
}

// portSpan is the span of a port or a range of ports.
func portSpan(text string) (span, bool, bool) {
	sp := span{text: text}
	lo, hi, isRange := strings.Cut(text, "-")
	l, lok := parseUint(lo, 65535)
	h, hok := l, lok
	if isRange {
		h, hok = parseUint(hi, 65535)
	}
	sp.lo[14], sp.lo[15], sp.hi[14], sp.hi[15] = byte(l>>8), byte(l), byte(h>>8), byte(h) //nolint:gosec // l and h are at most 65535
	return sp, isRange, lok && hok
}

// conflict is two of spans that overlap, but where both are one element
// given alike, with the same value.
func conflict(spans []span) (string, string, bool) {
	slices.SortFunc(spans, func(a, b span) int { return bytes.Compare(a.lo[:], b.lo[:]) })
	top := 0
	for i := 1; i < len(spans); i++ {
		a, b := spans[top], spans[i]
		switch {
		case bytes.Compare(b.lo[:], a.hi[:]) > 0:
		case a.lo == b.lo && a.hi == b.hi && a.data == b.data:
		default:
			return a.text, b.text, true
		}
		if bytes.Compare(b.hi[:], a.hi[:]) > 0 {
			top = i
		}
	}
	return "", "", false
}

// vmapEntry reads one key : verdict of a vmap's elements and returns the
// rest after its comma.
func (rr *ruleReader) vmapEntry(toks []tok, field string) (vmapEntry, []tok, error) {
	colon := slices.IndexFunc(toks, func(t tok) bool { return t.is(":") })
	if colon < 1 {
		return vmapEntry{}, nil, unread(toks[0], "a vmap element of no key : verdict")
	}
	keyToks, opts := cutOptions(toks[:colon])
	if err := rr.read.noteElementOptions(opts); err != nil {
		return vmapEntry{}, nil, err
	}
	if len(keyToks) != 1 && len(keyToks) != 3 {
		return vmapEntry{}, nil, unread(toks[0], "a vmap element's key of other than a value, a prefix or a range")
	}
	key := keyToks[0]
	if len(keyToks) == 3 {
		key.text += keyToks[1].text + keyToks[2].text
	}
	v, err := rr.element(key, field, "")
	if err != nil {
		return vmapEntry{}, nil, err
	}
	verdict, rest, err := vmapVerdict(toks[colon], toks[colon+1:])
	if err != nil {
		return vmapEntry{}, nil, err
	}
	return vmapEntry{values: []string{v}, verdict: verdict}, rest, nil
}

// mapVerdict is the verdict at the start of rest, and how many tokens it
// takes: accept, drop, continue or return, or jump or goto and a chain.
func mapVerdict(rest []tok) (string, int, error) {
	verdict := rest[0].text
	switch {
	case verdict == "jump" || verdict == "goto":
		if len(rest) < 2 || rest[1].kind != tWord {
			return "", 0, fail(rest[0], "%s with no chain, which nft refuses", verdict)
		}
		return verdict + " " + rest[1].text, 2, nil
	case !slices.Contains([]string{"accept", "drop", "continue", "return"}, verdict):
		return "", 0, fail(rest[0], "the verdict %s, which nft refuses in a vmap", shown(rest[0]))
	}
	return verdict, 1, nil
}

// vmapVerdict reads the verdict of a vmap element from rest, after the
// colon at, and returns the rest after the element's comma.
func vmapVerdict(at tok, rest []tok) (string, []tok, error) {
	if len(rest) == 0 || rest[0].kind != tWord {
		return "", nil, fail(at, "a vmap element with no verdict, which nft refuses")
	}
	verdict, n, err := mapVerdict(rest)
	if err != nil {
		return "", nil, err
	}
	rest = rest[n:]
	if len(rest) == 0 {
		return verdict, nil, nil
	}
	if !rest[0].is(",") {
		return "", nil, unread(rest[0], shown(rest[0])+" after a vmap element")
	}
	return verdict, rest[1:], nil
}
