package firewall

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// A statement errata keeps in other, and the options of counter, log and
// reject, are checked as nft 1.1.3 checks them, where the values are one of
// a closed set or a number: ct state, status and direction, icmp and icmpv6
// type, tcp flags, limit rate and notrack (src/ct.c, src/proto.c,
// src/parser_bison.y and src/evaluate.c). A value nft refuses refuses the
// file, as nft -f loads nothing of a file with one bad statement. Any other
// statement, and a form of these errata does not read, such as a bitwise
// operation or a named set, makes every record of the file not literal:
// errata cannot tell whether nft loads the file at all.

// errUnchecked is what a check returns for a value it cannot tell nft takes.
var errUnchecked = errors.New("unchecked")

// symbolType is a datatype of a symbol table: its names, whether a comma
// list outside { } is one value of it, a bitmask, its largest number, and
// whether nft takes its names from a file of the host.
type symbolType struct {
	names     []string
	bitmask   bool
	max       uint64
	hostNames bool
}

// statementTypes are the types of the statements errata checks, by their
// first two words.
var statementTypes = map[string]symbolType{
	"ct state":     {names: strings.Fields("invalid new established related untracked"), bitmask: true, max: 1<<32 - 1},
	"ct status":    {names: strings.Fields("expected seen-reply assured confirmed snat dnat dying"), bitmask: true, max: 1<<32 - 1},
	"ct direction": {names: strings.Fields("original reply"), max: 255},
	"ip ttl":       {max: 255},
	"ip6 hoplimit": {max: 255},
	"meta mark":    {max: 1<<32 - 1, hostNames: true},
	"ct mark":      {max: 1<<32 - 1, hostNames: true},
	"tcp flags":    {names: strings.Fields("fin syn rst psh ack urg ecn cwr"), bitmask: true, max: 255},
	"icmp type": {names: strings.Fields(`echo-reply destination-unreachable source-quench redirect echo-request
router-advertisement router-solicitation time-exceeded parameter-problem timestamp-request timestamp-reply
info-request info-reply address-mask-request address-mask-reply`), max: 255},
	"icmpv6 type": {names: strings.Fields(`destination-unreachable packet-too-big time-exceeded parameter-problem
echo-request echo-reply mld-listener-query mld-listener-report mld-listener-done mld-listener-reduction
nd-router-solicit nd-router-advert nd-neighbor-solicit nd-neighbor-advert nd-redirect router-renumbering
ind-neighbor-solicit ind-neighbor-advert mld2-listener-report`), max: 255},
}

// note marks the read unchecked at t, naming what errata does not check:
// every record of the file nft -f loads is then not literal.
func (rr *ruleReader) note(t tok, what string) {
	rr.read.leaveUnchecked(t, what)
}

// checkRuns checks each run of statements the rule keeps in other.
func (rr *ruleReader) checkRuns() error {
	for _, run := range rr.runs {
		for i := 0; i < len(run); {
			rr.setKey("statement "+statementName(run[i:]), run[i])
			n, err := rr.checkStatement(run[i:])
			switch {
			case errors.Is(err, errUnchecked):
				rr.note(run[i], "the statement "+statementName(run[i:]))
				i = len(run)
			case err != nil:
				return err
			default:
				i += n
			}
		}
	}
	return nil
}

// statementName is the first words of a statement, as a message names it.
func statementName(toks []tok) string {
	if len(toks) > 1 && toks[1].kind == tWord {
		return toks[0].text + " " + toks[1].text
	}
	return toks[0].text
}

// checkStatement checks the statement that starts toks, and returns how
// many tokens it takes.
func (rr *ruleReader) checkStatement(toks []tok) (int, error) {
	head := statementName(toks)
	if toks[0].is("ct") {
		if err := rr.ctFamily(toks[0]); err != nil {
			return 0, err
		}
	}
	if _, ok := nftModelled["statement "+head]; !ok {
		return 0, errUnchecked
	}
	switch {
	case toks[0].is("notrack"):
		return 1, nil
	case head == "limit rate":
		return checkLimit(toks)
	}
	typ, ok := statementTypes[head]
	if !ok || len(toks) > 2 && toks[2].is("set") {
		return 0, errUnchecked
	}
	n, err := checkRHS(toks[2:], typ, toks[1])
	return n + 2, err
}

// ctFamily refuses ct at t in a table of the family arp, which the kernel
// refuses, and leaves it unchecked in a family not of ctFamilies.
func (rr *ruleReader) ctFamily(t tok) error {
	switch {
	case rr.table.family == "arp":
		return fail(t, "ct in a table of the family arp, which the kernel refuses")
	case !slices.Contains(ctFamilies, rr.table.family):
		return errUnchecked
	}
	return nil
}

// ctFamilies are the families whose tables take ct in every chain: the
// kernel's nft_ct_get_init calls nf_ct_netns_get, which refuses netdev
// (nf_conntrack_proto.c), and takes bridge only when nf_conntrack_bridge
// is loaded, so ct there is unchecked (nft 1.1.3 measured: netdev
// ingress refused, inet ingress loaded).
var ctFamilies = []string{"ip", "ip6", "inet"}

// orderOps are the relational operators that compare by order; nft takes
// one before a single value of a number type.
var orderOps = []string{"<", ">", "<=", ">=", "lt", "gt", "le", "ge"}

// unreadOps are the operators and forms errata does not read after a
// checked statement: a binary operation, a negation, a map or verdict map,
// a range or a concatenation. A statement with one is unchecked, never
// refused, as nft takes them.
var unreadOps = []string{"&", "|", "^", "<<", ">>", "and", "or", "xor", "lshift", "rshift", "(", "!", "map", "vmap", "."}

// checkRHS checks the right side of a match of typ at toks: an equality or
// inequality, then a value, a comma list of values of a bitmask, or a set
// in { }; or an order and one number. An operator or form errata does not
// read leaves the statement unchecked.
func checkRHS(toks []tok, typ symbolType, at tok) (int, error) {
	if len(toks) > 0 && slices.ContainsFunc(orderOps, toks[0].is) {
		return checkOrder(toks, typ)
	}
	i := 0
	if len(toks) > 0 && slices.ContainsFunc([]string{"==", "!=", "eq", "ne"}, toks[0].is) {
		i++
	}
	switch {
	case i < len(toks) && slices.ContainsFunc(unreadOps, toks[i].is):
		return 0, errUnchecked
	case i < len(toks) && toks[i].is("{"):
		return checkSet(toks, i, typ)
	}
	return checkValueList(toks, i, typ, at)
}

// checkSet checks the set in { } at toks[i], and returns where it ends; a
// set with no } is unchecked.
func checkSet(toks []tok, i int, typ symbolType) (int, error) {
	end := closing(toks, i)
	if end < 0 {
		return 0, errUnchecked
	}
	return end + 1, checkSetValues(toks[i+1:end], typ, toks[i])
}

// checkOrder checks an order operator and the one number after it, of a
// type with no names: nft refuses a number past the type's maximum there
// (ip ttl < 256), and takes any up to it (ip ttl < 0, ip ttl > 255). A
// type with names, a list, a set or other punctuation after it is
// unchecked.
func checkOrder(toks []tok, typ symbolType) (int, error) {
	if len(typ.names) > 0 || len(toks) < 2 || toks[1].kind == tPunct || len(toks) > 2 && toks[2].is(",") {
		return 0, errUnchecked
	}
	return 2, checkSymbol(toks[1], typ)
}

// checkValueList checks a value at toks[i], and for a bitmask the values
// joined to it by commas, and returns where they end.
func checkValueList(toks []tok, i int, typ symbolType, at tok) (int, error) {
	for {
		if i >= len(toks) {
			return 0, fail(at, "%s with no value after it, which nft refuses", shown(at))
		}
		if err := checkSymbol(toks[i], typ); err != nil {
			return 0, err
		}
		i++
		if i >= len(toks) || !toks[i].is(",") {
			return i, nil
		}
		if !typ.bitmask {
			return 0, fail(toks[i], "a comma list outside { }, which nft refuses here: it takes one only of flags")
		}
		i++
	}
}

// checkSetValues checks the elements of an anonymous set, each a value,
// joined by commas, the last comma optional.
func checkSetValues(inner []tok, typ symbolType, at tok) error {
	if len(inner) == 0 {
		return fail(at, "an empty set, which nft refuses")
	}
	for i := 0; i < len(inner); i += 2 {
		if err := checkSymbol(inner[i], typ); err != nil {
			return err
		}
		if i+1 < len(inner) && !inner[i+1].is(",") {
			return fail(inner[i+1], "%s after an element of a set, where nft wants a comma or }", shown(inner[i+1]))
		}
	}
	return nil
}

// checkSymbol checks one value of typ: one of its names as written, or a
// number no larger than its largest. A define errata could not resolve, a
// named set, or a number errata does not read as nft does, is unchecked.
func checkSymbol(t tok, typ symbolType) error {
	switch {
	case (t.kind == tWord || t.kind == tString) && slices.Contains(typ.names, t.text) && !t.unresolved:
		return nil
	case opaque(t):
		return errUnchecked
	}
	if n, ok := nftNumber(t.text); ok {
		return typ.fits(t, n)
	}
	return typ.notANumber(t)
}

// opaque reports whether t is a value errata does not check: a string, a
// named set, or a define, given or not.
func opaque(t tok) bool {
	return t.unresolved || t.kind == tString || t.kind == tSetRef || t.kind == tVar
}

// fits refuses a number past the type's maximum.
func (typ symbolType) fits(t tok, n uint64) error {
	if n > typ.max {
		return fail(t, "the value %s, past the %d nft takes here, so it refuses it", t.text, typ.max)
	}
	return nil
}

// notANumber refuses a word that is no name of the type and no number,
// and leaves one led by a digit, which errata does not read as nft does,
// unchecked. So is any word of a type whose names the host holds: nft
// reads a mark's names from /etc/iproute2/rt_marks (mark_type_parse).
func (typ symbolType) notANumber(t tok) error {
	if digitLed(t) || typ.hostNames {
		return errUnchecked
	}
	if len(typ.names) == 0 {
		return fail(t, "the value %s, which nft refuses: it takes a number", shown(t))
	}
	return fail(t, "the value %s, which nft refuses: it takes %s or a number", shown(t), strings.Join(typ.names, ", "))
}

// nftNumber reads a number errata reads alike in decimal and in nft's
// base 0: decimal digits with no leading 0, or 0x and hexadecimal digits.
func nftNumber(s string) (uint64, bool) {
	if h, ok := strings.CutPrefix(s, "0x"); ok {
		n, err := strconv.ParseUint(h, 16, 64)
		return n, err == nil
	}
	if len(s) > 1 && s[0] == '0' || !decimal(s) {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

// timeUnits are limit's units of time, in seconds.
var timeUnits = map[string]uint64{"second": 1, "minute": 60, "hour": 3600, "day": 86400, "week": 604800}

// byteUnits are limit's units of data, in bytes.
var byteUnits = map[string]uint64{"bytes": 1, "kbytes": 1024, "mbytes": 1024 * 1024}

// glued is the text of the tokens at the start of toks that nft's scanner
// reads as one rate, n/unit with blanks about the /, and how many tokens
// it takes.
func glued(toks []tok) (string, int) {
	if len(toks) == 0 || toks[0].kind != tWord {
		return "", 0
	}
	text, n := toks[0].text, 1
	for n < len(toks) && toks[n].kind == tWord && (strings.HasSuffix(text, "/") || strings.HasPrefix(toks[n].text, "/")) {
		text += toks[n].text
		n++
	}
	return text, n
}

// checkLimit checks limit rate [over] and its rate, in packets, n/unit, or
// in data, n bytes/unit, with a burst after it in packets or in data.
func checkLimit(toks []tok) (int, error) {
	i := 2
	if i < len(toks) && toks[i].is("over") {
		i++
	}
	rate, n := glued(toks[i:])
	if n == 0 || !digitLed(toks[i]) {
		return 0, fail(toks[0], "limit rate with no number after it, which nft refuses")
	}
	at := toks[i]
	i += n
	if num, unit, ok := strings.Cut(rate, "/"); ok {
		m, err := checkPacketRate(at, num, unit, toks[i:])
		return i + m, err
	}
	data, m := glued(toks[i:])
	if m == 0 {
		return 0, fail(at, "the rate %s with no unit after it, which nft refuses", rate)
	}
	k, err := checkByteRate(at, rate, data, toks[i+m:])
	return i + m + k, err
}

// checkPacketRate checks a rate in packets and its burst, burst n packets.
// A rate in packets whose tokens pass 64 bits is left unchecked, as one in
// data is.
func checkPacketRate(at tok, num, unit string, rest []tok) (int, error) {
	r, ok := nftNumber(num)
	secs, known := timeUnits[unit]
	switch {
	case !known:
		return 0, fail(at, "the unit of time %s, which nft refuses: it takes second, minute, hour, day or week", strconv.Quote(unit))
	case !ok || r > 1<<32-1:
		return 0, errUnchecked
	case r == 0:
		return 0, fail(at, "a rate of 0, which the kernel refuses")
	case len(rest) == 0 || !rest[0].is("burst"):
		return 0, nil
	}
	n, b, err := packetBurst(rest)
	if err == nil && !packetsFit(r, b, secs) {
		return 0, errUnchecked
	}
	return n, err
}

// packetBurst checks burst n packets at rest and returns how many tokens
// it takes and the burst.
func packetBurst(rest []tok) (int, uint64, error) {
	num, unit, n := numberAndUnit(rest[1:])
	if unit != "packets" {
		return 0, 0, fail(rest[0], "a burst of a rate in packets with no packets after its number, which nft refuses")
	}
	b, ok := nftNumber(num)
	switch {
	case !ok || b > 1<<32-1:
		return 0, 0, errUnchecked
	case b == 0:
		return 0, 0, fail(rest[1], "a burst of 0 packets, which nft refuses")
	}
	return 1 + n, b, nil
}

// packetsFit reports whether a rate of r packets over secs seconds, with
// burst packets, keeps its tokens within 64 bits: nft_limit_init of Linux
// 6.12 counts them as the unit's nanoseconds divided by the rate, times
// the burst, and refuses the rule (EOVERFLOW) past that. Older kernels make
// no such check, so a rate past it is the host's.
func packetsFit(r, burst, secs uint64) bool {
	_, fits := mul64(secs*1e9/r, burst)
	return fits
}

// numberAndUnit reads a number and the word after it at the start of toks,
// as two tokens or as one, such as 5packets, which nft's scanner reads as
// a number and a word, and how many tokens they take.
func numberAndUnit(toks []tok) (string, string, int) {
	if len(toks) == 0 {
		return "", "", 0
	}
	w := toks[0].text
	digits := strings.IndexFunc(w, func(r rune) bool { return r < '0' || r > '9' })
	if digits > 0 && toks[0].kind == tWord && w[digits] >= 'a' && w[digits] <= 'z' {
		return w[:digits], w[digits:], 1
	}
	if len(toks) < 2 {
		return w, "", 1
	}
	return w, toks[1].text, 2
}

// checkByteRate checks a rate in data, n unit/time, and its burst, burst n
// unit. The kernel refuses a rate whose bytes and burst, times the time's
// nanoseconds, are past 64 bits; errata leaves such a rate unchecked.
func checkByteRate(at tok, num, data string, rest []tok) (int, error) {
	unit, per, ok := strings.Cut(data, "/")
	mult, known := byteUnits[unit]
	secs, knownTime := timeUnits[per]
	switch {
	case !ok:
		return 0, fail(at, "the rate %s %s, which nft refuses: write a unit of data, a / and a unit of time", num, data)
	case !known:
		return 0, fail(at, "the unit %s, which nft refuses: it takes bytes, kbytes or mbytes", strconv.Quote(unit))
	case !knownTime:
		return 0, fail(at, "the unit of time %s, which nft refuses: it takes second, minute, hour, day or week", strconv.Quote(per))
	}
	r, ok := nftNumber(num)
	if !ok {
		return 0, errUnchecked
	}
	burst, n, err := byteBurst(rest)
	if err != nil {
		return 0, err
	}
	if !fitsKernel(r, mult, burst, secs) {
		return 0, errUnchecked
	}
	return n, nil
}

// byteBurst reads burst n unit after a rate in data: the burst in bytes and
// how many tokens it takes.
func byteBurst(rest []tok) (uint64, int, error) {
	if len(rest) == 0 || !rest[0].is("burst") {
		return 0, 0, nil
	}
	num, unit, n := numberAndUnit(rest[1:])
	mult, known := byteUnits[unit]
	b, ok := nftNumber(num)
	switch {
	case !known:
		return 0, 0, fail(rest[0], "a burst of a rate in data with no bytes, kbytes or mbytes after its number, which nft refuses")
	case !ok:
		return 0, 0, errUnchecked
	}
	lo, fits := mul64(b, mult)
	if !fits {
		return 0, 0, errUnchecked
	}
	return lo, 1 + n, nil
}

// fitsKernel reports whether a rate of r times mult bytes, with burst
// bytes, over secs seconds, stays within the 64 bits the kernel counts its
// tokens in, as nft_limit_init wants.
func fitsKernel(r, mult, burst, secs uint64) bool {
	bytes, fits := mul64(r, mult)
	sum := bytes + burst
	_, fitsAll := mul64(sum, secs*1e9)
	return fits && sum >= bytes && fitsAll && r > 0
}

// mul64 is a times b and whether it fits in 64 bits.
func mul64(a, b uint64) (uint64, bool) {
	if a != 0 && b > (1<<64-1)/a {
		return 0, false
	}
	return a * b, true
}

// logLevelNames are the levels level_type takes, as written.
var logLevelNames = strings.Fields("emerg alert crit err warn notice info debug audit")

// logRead is what a log statement sets, which stmt_evaluate_log checks
// together.
type logRead struct {
	level, group, flags bool
	audit               bool
	others              int // the options but level
}

// checkLog reads log's options at the current token, checking each
// value, then what stmt_evaluate_log refuses of them together.
func (rr *ruleReader) checkLog(at tok) error {
	var lr logRead
	for {
		done, err := rr.logOption(&lr)
		if err != nil {
			return err
		}
		if done {
			return lr.conflict(at)
		}
	}
}

// conflict refuses the options of one log statement nft takes only apart.
func (lr logRead) conflict(at tok) error {
	switch {
	case lr.level && lr.group:
		return fail(at, "log with a level and a group, snaplen or queue-threshold, which nft refuses: they are mutually exclusive")
	case lr.flags && lr.group:
		return fail(at, "log with flags and a group, snaplen or queue-threshold, which nft refuses: they are mutually exclusive")
	case lr.audit && lr.others > 0:
		return fail(at, "log level audit with other options, which nft refuses")
	}
	return nil
}

// logOption reads one of log's options and its value, and reports whether
// none stands at the current token.
func (rr *ruleReader) logOption(lr *logRead) (bool, error) {
	t, v := rr.peekAt(0), rr.peekAt(1)
	switch {
	case t.is("level"):
		rr.i += 2
		lr.level, lr.audit = true, v.text == "audit"
		return false, rr.logLevel(t, v)
	case t.is("prefix"):
		rr.i += 2
		lr.others++
		return false, rr.logPrefix(t, v)
	case t.is("group") || t.is("snaplen") || t.is("queue-threshold"):
		rr.i += 2
		lr.group = true
		lr.others++
		return false, rr.number(t, v)
	case t.is("flags"):
		rr.i++
		lr.flags = true
		lr.others++
		return false, rr.logFlags()
	}
	return true, nil
}

// logLevel checks a log level: one of logLevelNames as written.
func (rr *ruleReader) logLevel(t, v tok) error {
	switch {
	case v.unresolved || v.kind == tVar:
		rr.note(t, "log level "+shown(v))
	case (v.kind == tWord || v.kind == tString) && slices.Contains(logLevelNames, v.text):
	default:
		return fail(v, "the log level %s, which nft refuses: it takes %s", shown(v), strings.Join(logLevelNames, ", "))
	}
	return nil
}

// logPrefix checks a log prefix in quotes: 1 to 127 bytes. A prefix
// errata does not read, a word or one that holds a define, is unchecked.
func (rr *ruleReader) logPrefix(t, v tok) error {
	switch {
	case v.kind != tString || strings.Contains(v.text, "$"):
		rr.note(t, "log prefix "+shown(v))
	case v.text == "" || len(v.text) >= 128:
		return fail(v, "a log prefix of %d bytes, which nft refuses: it takes 1 to 127", len(v.text))
	}
	return nil
}

// number checks that v is a number: a word nft's scanner reads as none,
// one that starts with no digit, is refused; one errata does not read as
// nft does, such as 012, notes the read unchecked.
func (rr *ruleReader) number(t, v tok) error {
	switch _, ok := nftNumber(v.text); {
	case ok && v.kind == tWord:
	case !digitLed(v):
		return fail(v, "%s after %s, where nft wants a number", shown(v), t.text)
	default:
		rr.note(t, t.text+" "+shown(v))
	}
	return nil
}

// digitLed reports whether t is a word that starts with a digit, which
// nft's scanner reads as a number, and the rest, if any, as more tokens.
func digitLed(t tok) bool {
	return t.kind == tWord && t.text != "" && t.text[0] >= '0' && t.text[0] <= '9'
}

// logFlags reads log's flags after flags, as log_flags takes them: all,
// skuid, ether, ip options, or tcp and sequence or options joined by
// commas.
func (rr *ruleReader) logFlags() error {
	t := rr.peekAt(0)
	switch {
	case t.is("all") || t.is("skuid") || t.is("ether"):
		rr.i++
	case t.is("ip") && rr.peekAt(1).is("options"):
		rr.i += 2
	case t.is("tcp") && tcpLogFlag(rr.peekAt(1)):
		rr.i += 2
		return rr.tcpLogFlags()
	default:
		return fail(t, "the log flags %s, which nft refuses: it takes all, skuid, ether, ip options and tcp sequence or options", shown(t))
	}
	return nil
}

// tcpLogFlags reads the flags joined by commas after log flags tcp and
// its first flag.
func (rr *ruleReader) tcpLogFlags() error {
	for rr.peekAt(0).is(",") {
		if !tcpLogFlag(rr.peekAt(1)) {
			return fail(rr.peekAt(1), "the log flag tcp %s, which nft refuses: it takes sequence and options", shown(rr.peekAt(1)))
		}
		rr.i += 2
	}
	return nil
}

// tcpLogFlag reports whether t is a flag of log flags tcp.
func tcpLogFlag(t tok) bool {
	return t.is("sequence") || t.is("options")
}

// checkCounter reads counter's packets and bytes, each with a number; a
// counter by name names an object, which errata does not check.
func (rr *ruleReader) checkCounter() error {
	for {
		t, v := rr.peekAt(0), rr.peekAt(1)
		switch {
		case t.is("packets") || t.is("bytes"):
			if err := rr.number(t, v); err != nil {
				return err
			}
		case t.is("name"):
			rr.note(t, "counter name "+shown(v))
		default:
			return nil
		}
		rr.i += 2
	}
}

// rejectHooks are the hooks of a filter chain in which the kernel takes
// reject, by family (measured with nft 1.1.3: postrouting refused in ip,
// ip6 and inet; forward, output and postrouting in bridge).
var rejectHooks = map[string][]string{
	"ip":     {"prerouting", "input", "forward", "output"},
	"ip6":    {"prerouting", "input", "forward", "output"},
	"inet":   {"prerouting", "input", "forward", "output", "ingress"},
	"bridge": {"prerouting", "input"},
}

// rejectCodes are the codes reject with icmp, icmpv6 and icmpx take by
// name (icmp_code_tbl, icmpv6_code_tbl and icmpx_code_tbl).
var rejectCodes = map[string][]string{
	"icmp":   strings.Fields("net-unreachable host-unreachable prot-unreachable port-unreachable net-prohibited host-prohibited admin-prohibited frag-needed"),
	"icmpv6": strings.Fields("no-route admin-prohibited addr-unreachable port-unreachable policy-fail reject-route"),
	"icmpx":  strings.Fields("port-unreachable admin-prohibited no-route host-unreachable"),
}

// checkReject checks reject at t: the family and the chain it stands in,
// and what it rejects with.
func (rr *ruleReader) checkReject(t tok) error {
	family := rr.table.family
	hooks, ok := rejectHooks[family]
	switch {
	case family == "arp":
		return fail(t, "reject in a table of the family arp, which nft refuses")
	case !ok:
		rr.note(t, "reject in a table of the family "+family)
	default:
		if err := rr.rejectChain(t, hooks); err != nil {
			return err
		}
	}
	return rr.rejectWith(t)
}

// rejectChain refuses reject in a filter chain of a hook the kernel does
// not take it in. In a chain errata does not know, or one of another type,
// or a regular chain that a chain of either may jump to, it is unchecked.
func (rr *ruleReader) rejectChain(t tok, hooks []string) error {
	c := rr.chain
	switch {
	case c == nil || !c.known:
		rr.note(t, "reject in a chain the files do not declare")
	case c.base && c.typ != "filter":
		rr.note(t, "reject in a chain of type "+c.typ)
	case c.base && !slices.Contains(hooks, c.hook):
		return fail(t, "reject in a chain of the hook %s, which the kernel refuses in the family %s", c.hook, rr.table.family)
	case !c.base:
		rr.regularRejectChain(t, hooks)
	}
	return nil
}

// regularRejectChain notes reject in a regular chain unchecked when a base
// chain of its table takes no reject, as the chain may be jumped to from it.
func (rr *ruleReader) regularRejectChain(t tok, hooks []string) {
	for _, b := range rr.table.chains {
		if b.base && (b.typ != "filter" || !slices.Contains(hooks, b.hook)) {
			rr.note(t, "reject in a regular chain of a table whose chain "+b.name+" the kernel takes no reject in")
			return
		}
	}
}

// rejectWith checks what follows reject: nothing, with tcp reset, or with
// icmp, icmpv6 or icmpx, type if written, and a code; then nothing but the
// rule's comment.
func (rr *ruleReader) rejectWith(t tok) error {
	if rr.peekAt(0).is("with") {
		if err := rr.rejectWithWhat(t); err != nil {
			return err
		}
	}
	if n := rr.peekAt(0); rr.i < len(rr.toks) && !n.is("comment") {
		return fail(n, "%s after the rule's verdict, which nft refuses", shown(n))
	}
	return nil
}

// rejectWithWhat reads with and what reject rejects with.
func (rr *ruleReader) rejectWithWhat(t tok) error {
	w := rr.peekAt(1)
	rr.i += 2
	switch {
	case w.is("tcp"):
		return rr.tcpReset(t)
	case w.is("icmp") || w.is("icmpv6") || w.is("icmpx"):
		return rr.rejectCode(w)
	}
	return fail(w, "reject with %s, which nft refuses", shown(w))
}

// tcpReset checks reset after reject with tcp, in a rule whose protocol
// may be tcp, and holds the rule to tcp, as nft adds a match on it (nft
// 1.1.3 lists reject with tcp reset alone as meta l4proto tcp reject with
// tcp reset).
func (rr *ruleReader) tcpReset(t tok) error {
	r := rr.peekAt(0)
	if !r.is("reset") {
		return fail(r, "reject with tcp %s, which nft refuses: write tcp reset", shown(r))
	}
	rr.i++
	switch {
	case rr.table.family == "bridge":
		rr.note(t, "reject with tcp reset in a table of the family bridge")
	case rr.l4 != "" && rr.l4 != "tcp":
		return fail(t, "reject with tcp reset after a match on %s, which nft refuses", rr.l4)
	}
	return rr.constrain(t, []string{"tcp"})
}

// rejectCode checks the code after reject with icmp, icmpv6 or icmpx, w,
// and the family it rejects in.
func (rr *ruleReader) rejectCode(w tok) error {
	if rr.peekAt(0).is("type") {
		rr.i++
	}
	code := rr.peekAt(0)
	rr.i++
	if err := checkSymbol(code, symbolType{names: rejectCodes[w.text], max: 255}); errors.Is(err, errUnchecked) {
		rr.note(code, "reject with "+w.text+" "+shown(code))
	} else if err != nil {
		return err
	}
	return rr.rejectFamily(w)
}

// otherFamily reports whether reject with w, icmp or icmpv6, stands in a
// rule of the other IP family, by its table or its matches; l4 is true for
// its matches on the other ICMP.
func (rr *ruleReader) otherFamily(w tok) (byFamily, byL4 bool) {
	family := rr.table.family
	if w.is("icmp") {
		return family == "ip6" || rr.l3 == "ip6", rr.l4 == "ipv6-icmp"
	}
	return w.is("icmpv6") && (family == "ip" || rr.l3 == "ip"), w.is("icmpv6") && rr.l4 == "icmp"
}

// rejectFamily checks reject with w in the family of its table and rule.
func (rr *ruleReader) rejectFamily(w tok) error {
	family := rr.table.family
	byFamily, byL4 := rr.otherFamily(w)
	switch {
	case family == "bridge" || byL4:
		rr.note(w, "reject with "+w.text+" here")
	case byFamily:
		return fail(w, "reject with %s in a rule of the other IP family, which nft refuses as conflicting protocols", w.text)
	case w.is("icmpx") && (family == "ip" || family == "ip6"):
		return fail(w, "reject with icmpx in a table of the family %s, which nft refuses: it takes icmpx in inet and bridge", family)
	}
	return nil
}
