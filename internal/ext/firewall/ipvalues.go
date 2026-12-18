package firewall

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// An option of a match or target that takes a value is checked here as
// the extension's parse in iptables 1.8.11 checks it, where the value is
// one of a closed set or a number: libxtables/xtoptions.c for the
// XTTYPE_* types and each extension's own parse for the rest. A value the
// parse refuses refuses the file, as iptables-restore loads nothing of a
// file with one bad line. An option errata does not check here makes every
// record of the file not literal, since errata cannot tell whether the
// file loads at all; ports, addresses and interfaces are read into the
// record's fields, and checked as they are read.

// valueCheck checks the words an option of an extension takes, in the
// family of the tool.
type valueCheck func(words []string, family string) error

// valueChecks are the options errata checks, by extension and option
// name. An extension's option of the same name in another extension is
// another option.
var valueChecks = map[string]valueCheck{
	"conntrack ctstate":  wordList("ctstate", "INVALID", "NEW", "ESTABLISHED", "RELATED", "UNTRACKED", "SNAT", "DNAT"),
	"conntrack ctstatus": wordList("ctstatus", "NONE", "EXPECTED", "SEEN_REPLY", "ASSURED", "CONFIRMED"),
	"conntrack ctdir":    oneWord("ctdir", "ORIGINAL", "REPLY"),
	"conntrack ctexpire": numberRange(0xffffffff),
	"state state":        wordList("state", "INVALID", "NEW", "ESTABLISHED", "RELATED", "UNTRACKED"),
	"icmp icmp-type":     icmpType(icmpNames),
	"icmp6 icmpv6-type":  icmpType(icmpv6Names),
	"REJECT reject-with": rejectWith,
	"LOG log-level":      logLevel,
	"LOG log-prefix":     nonEmpty,
	"limit limit":        limitRate,
	"limit limit-burst":  number(0, 10000),
	"tcp tcp-flags":      tcpFlags,
	"tcp tcp-option":     number(1, 255),
	"addrtype src-type":  wordList("addrtype", addrTypes...),
	"addrtype dst-type":  wordList("addrtype", addrTypes...),
	"comment comment":    anyWord,
	"recent seconds":     number(1, 0xffffffff),
	"recent hitcount":    number(0, 65535),
	"recent name":        recentName,
	"mark mark":          markMask,
	"connmark mark":      markMask,
	"MARK set-xmark":     markMask,
	"MARK set-mark":      markMask,
	"MARK and-mark":      number(0, 0xffffffff),
	"MARK or-mark":       number(0, 0xffffffff),
	"MARK xor-mark":      number(0, 0xffffffff),
	"pkttype pkt-type":   pktType,
	"length length":      numberRange(0xffff),
	"ttl ttl-eq":         number(0, 255),
	"ttl ttl-lt":         number(0, 255),
	"ttl ttl-gt":         number(0, 255),
	"ttl ttl":            number(0, 255),
	"hl hl-eq":           number(0, 255),
	"hl hl-lt":           number(0, 255),
	"hl hl-gt":           number(0, 255),
	"hl hl":              number(0, 255),
}

// addrTypes are addrtype's types, in rtn_names' order.
var addrTypes = []string{"UNSPEC", "UNICAST", "LOCAL", "BROADCAST", "ANYCAST", "MULTICAST", "BLACKHOLE", "UNREACHABLE", "PROHIBIT", "THROW", "NAT", "XRESOLVE"}

// cSpaces are the blanks of C's isspace, which strtoul and atoi pass over
// before a number.
const cSpaces = " \t\n\v\f\r"

// strtoul reads the number at the start of s as xtables_strtoul_base
// reads it with base 0: blanks, a + but no -, then 0x and hexadecimal
// digits, a 0 and octal digits, or decimal digits. It returns the number
// and the rest of s, and false when s holds no digit there or the number
// is past 64 bits.
func strtoul(s string) (uint64, string, bool) {
	t := strings.TrimLeft(s, cSpaces)
	if strings.HasPrefix(t, "-") {
		return 0, s, false
	}
	base, digits := strtoulBase(strings.TrimPrefix(t, "+"))
	n := leadingDigits(digits, base)
	if n == 0 {
		return 0, s, false
	}
	v, err := strconv.ParseUint(digits[:n], base, 64)
	return v, digits[n:], err == nil
}

// strtoulBase is the base strtoul reads t in with base 0, and the digits:
// 0x and a hexadecimal digit give 16, a leading 0 gives 8.
func strtoulBase(t string) (int, string) {
	switch {
	case len(t) > 2 && (t[:2] == "0x" || t[:2] == "0X") && hexDigit(t[2]):
		return 16, t[2:]
	case strings.HasPrefix(t, "0"):
		return 8, t
	}
	return 10, t
}

// leadingDigits is how many digits of base s starts with.
func leadingDigits(s string, base int) int {
	n := 0
	for n < len(s) && digitOf(s[n], base) {
		n++
	}
	return n
}

// hexDigit reports whether c is a hexadecimal digit.
func hexDigit(c byte) bool {
	return digitOf(c, 16)
}

// digitOf reports whether c is a digit of base 8, 10 or 16.
func digitOf(c byte, base int) bool {
	switch {
	case c >= '0' && c <= '7':
		return true
	case c == '8' || c == '9':
		return base >= 10
	}
	return base == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
}

// whole reads all of s as one number of min to max, as xtables_strtoui
// with no end pointer does.
func whole(s string, min, max uint64) bool {
	v, rest, ok := strtoul(s)
	return ok && rest == "" && v >= min && v <= max
}

// number checks one number of min to max, an XTTYPE_UINT* option's value.
func number(min, max uint64) valueCheck {
	return func(words []string, _ string) error {
		if !whole(words[0], min, max) {
			return fmt.Errorf("the value %s, which iptables refuses: it wants a number of %d to %d", strconv.Quote(words[0]), min, max)
		}
		return nil
	}
}

// numberRange checks an XTTYPE_UINT*RC option's value, as xtopt_parse_mint
// reads it: a number or lo:hi, either left out for 0 and max, hi not below
// lo.
func numberRange(max uint64) valueCheck {
	return func(words []string, _ string) error {
		bad := fmt.Errorf("the value %s, which iptables refuses: it wants a number or lo:hi of 0 to %d", strconv.Quote(words[0]), max)
		lo, hi, isRange := strings.Cut(words[0], ":")
		l, ok := rangeEnd(lo, 0, max, 0)
		if !ok || strings.Contains(hi, ":") {
			return bad
		}
		if _, ok := rangeEnd(hi, l, max, max); isRange && !ok {
			return bad
		}
		return nil
	}
}

// rangeEnd reads one end of a range, def when it is empty.
func rangeEnd(s string, min, max, def uint64) (uint64, bool) {
	if s == "" {
		return def, true
	}
	v, rest, ok := strtoul(s)
	return v, ok && rest == "" && v >= min && v <= max
}

// markMask checks a value and an optional /mask, each a number of 32 bits,
// as xtables_parse_val_mask reads them.
func markMask(words []string, _ string) error {
	v, m, hasMask := strings.Cut(words[0], "/")
	if !whole(v, 0, 0xffffffff) || hasMask && !whole(m, 0, 0xffffffff) {
		return fmt.Errorf("the value %s, which iptables refuses: it wants a number of 32 bits, and a /mask of 32 bits after it if any", strconv.Quote(words[0]))
	}
	return nil
}

// anyWord takes any word: a string iptables keeps, cut to its size.
func anyWord([]string, string) error {
	return nil
}

// recentName checks recent's list name as the kernel's recent_mt_check
// does, after iptables cuts it to 199 bytes: not empty, not . or .., and
// no /. The kernel also refuses a hitcount past 65535, measured on Linux
// 6.12.
func recentName(words []string, _ string) error {
	name := words[0][:min(len(words[0]), 199)]
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return fmt.Errorf("the list name %s, which the kernel refuses: it takes no empty name, no . or .. and no /", strconv.Quote(words[0]))
	}
	return nil
}

// nonEmpty refuses an empty word, as an XTTYPE_STRING option with a min
// of 1 does.
func nonEmpty(words []string, _ string) error {
	if words[0] == "" {
		return errors.New("an empty value, which iptables refuses: it wants at least one character")
	}
	return nil
}

// namePrefix is the first of names whose first characters word is, in any
// case, as strncasecmp(name, word, strlen(word)) finds it, "" for none.
func namePrefix(word string, names []string) string {
	for _, n := range names {
		if len(word) <= len(n) && strings.EqualFold(n[:len(word)], word) {
			return n
		}
	}
	return ""
}

// wordList checks a comma list of words, each the first characters of one
// of names in any case and none empty, as conntrack's and addrtype's parse
// read a list of states or types.
func wordList(what string, names ...string) valueCheck {
	return func(words []string, _ string) error {
		for _, w := range strings.Split(words[0], ",") {
			if w == "" || namePrefix(w, names) == "" {
				return fmt.Errorf("the %s %s, which iptables refuses: it takes %s", what, strconv.Quote(w), strings.Join(names, ", "))
			}
		}
		return nil
	}
}

// oneWord checks one of names, in any case.
func oneWord(what string, names ...string) valueCheck {
	return func(words []string, _ string) error {
		for _, n := range names {
			if strings.EqualFold(words[0], n) {
				return nil
			}
		}
		return fmt.Errorf("the %s %s, which iptables refuses: it takes %s", what, strconv.Quote(words[0]), strings.Join(names, " or "))
	}
}

// pktType checks pkttype's type: one of its names, in any case.
func pktType(words []string, family string) error {
	return oneWord("packet type", "unicast", "broadcast", "multicast", "otherhost", "bcast", "mcast", "host")(words, family)
}

// rejectNames are REJECT's types and their aliases in each family, in
// reject_table's order.
var rejectNames = map[string][]string{
	"ip": {"icmp-net-unreachable", "net-unreach", "icmp-host-unreachable", "host-unreach",
		"icmp-proto-unreachable", "proto-unreach", "icmp-port-unreachable", "port-unreach",
		"icmp-net-prohibited", "net-prohib", "icmp-host-prohibited", "host-prohib", "tcp-reset", "tcp-rst",
		"icmp-admin-prohibited", "admin-prohib"},
	"ip6": {"icmp6-no-route", "no-route", "icmp6-adm-prohibited", "adm-prohibited",
		"icmp6-addr-unreachable", "addr-unreach", "icmp6-port-unreachable", "port-unreach",
		"tcp-reset", "tcp-reset", "icmp6-policy-fail", "policy-fail", "icmp6-reject-route", "reject-route"},
}

// rejectWith checks REJECT's type: the first characters of a type or an
// alias of the family, in any case, as REJECT_parse finds it.
func rejectWith(words []string, family string) error {
	if namePrefix(words[0], rejectNames[family]) == "" {
		return fmt.Errorf("the reject type %s, which iptables refuses as unknown", strconv.Quote(words[0]))
	}
	return nil
}

// logLevels are the names xtopt_parse_sysloglevel takes, as written.
var logLevels = []string{"alert", "crit", "debug", "emerg", "error", "info", "notice", "panic", "warning"}

// logLevel checks LOG's level: a number of 0 to 7 or a name, as written.
func logLevel(words []string, _ string) error {
	for _, n := range logLevels {
		if words[0] == n {
			return nil
		}
	}
	if !whole(words[0], 0, 7) {
		return fmt.Errorf("the log level %s, which iptables refuses: it takes 0 to 7 or %s", strconv.Quote(words[0]), strings.Join(logLevels, ", "))
	}
	return nil
}

// limitRate checks limit's rate as parse_rate reads it: a number atoi
// reads, then after a / the first characters of second, minute, hour or
// day in any case, the rate no faster than 10000 a second.
func limitRate(words []string, _ string) error {
	text := words[0]
	num, unit, hasUnit := strings.Cut(text, "/")
	mult := uint64(1)
	if hasUnit {
		mult = map[string]uint64{"second": 1, "minute": 60, "hour": 3600, "day": 86400}[namePrefix(unit, []string{"second", "minute", "hour", "day"})]
	}
	r := atoi(num)
	if hasUnit && (unit == "" || mult == 0) || r == 0 || uint64(r) > 10000*mult {
		return fmt.Errorf("the rate %s, which iptables refuses: it wants a number of 1 to 10000 a second, and /second, /minute, /hour or /day after it if any", strconv.Quote(text))
	}
	return nil
}

// atoi is the number atoi reads at the start of s, as glibc's does:
// blanks, a sign, then decimal digits, past which it stops, the long it
// reads cut to the 32 bits of an int and taken as unsigned, as parse_rate
// stores it.
func atoi(s string) uint32 {
	t := strings.TrimLeft(s, cSpaces)
	neg := strings.HasPrefix(t, "-")
	if neg || strings.HasPrefix(t, "+") {
		t = t[1:]
	}
	n := leadingDigits(t, 10)
	digits := t[:n]
	if neg {
		digits = "-" + digits
	}
	v, err := strconv.ParseInt(digits, 10, 64)
	if err != nil && n > 0 {
		v = map[bool]int64{false: 1<<63 - 1, true: -1 << 63}[neg] // strtol's LONG_MAX or LONG_MIN past a long
	}
	return uint32(v) //nolint:gosec // atoi's int is the long cut to 32 bits
}

// tcpFlagNames are the names parse_tcp_flag takes, in any case.
var tcpFlagNames = []string{"FIN", "SYN", "RST", "PSH", "ACK", "URG", "ALL", "NONE"}

// tcpFlags checks --tcp-flags's two words, the mask and the flags set: each
// a comma list of flag names, an empty entry passed over as strtok does.
func tcpFlags(words []string, _ string) error {
	for _, w := range words {
		for _, f := range strings.Split(w, ",") {
			if f == "" {
				continue
			}
			if !slices.ContainsFunc(tcpFlagNames, func(n string) bool { return strings.EqualFold(n, f) }) {
				return fmt.Errorf("the TCP flag %s, which iptables refuses as unknown", strconv.Quote(f))
			}
		}
	}
	return nil
}

// icmpType checks --icmp-type or --icmpv6-type as __parse_icmp reads it: a
// name of which the value is the first characters in any case and of no
// other name, or a type, a range of one type, and a / with a code or a
// range of codes after it, each a number of 0 to 255.
func icmpType(names []string) valueCheck {
	return func(words []string, _ string) error {
		w := words[0]
		switch found := prefixCount(w, names); {
		case found == 1:
			return nil
		case found > 1:
			return fmt.Errorf("the ICMP type %s, which iptables refuses as ambiguous: it starts more than one name", strconv.Quote(w))
		}
		return icmpNumber(w)
	}
}

// prefixCount is how many of names w starts, in any case.
func prefixCount(w string, names []string) int {
	found := 0
	for _, n := range names {
		if len(w) <= len(n) && strings.EqualFold(n[:len(w)], w) {
			found++
		}
	}
	return found
}

// icmpNumber checks an ICMP type given as a number: one type, and a / with
// a code or a range of codes after it if any.
func icmpNumber(w string) error {
	types, rest, ok := icmpRange(w)
	if !ok || types[0] != types[1] {
		return fmt.Errorf("the ICMP type %s, which iptables refuses: it is no name of a type, and no number of one type of 0 to 255", strconv.Quote(w))
	}
	if rest == "" {
		return nil
	}
	if _, after, ok := icmpRange(strings.TrimPrefix(rest, "/")); !strings.HasPrefix(rest, "/") || !ok || after != "" {
		return fmt.Errorf("the ICMP type %s, which iptables refuses: a code after the type is / and a number or lo:hi of 0 to 255", strconv.Quote(w))
	}
	return nil
}

// icmpRange reads a number or n:m of 0 to 255 at the start of s, as
// parse_range does, and the rest.
func icmpRange(s string) ([2]uint64, string, bool) {
	lo, rest, ok := strtoul(s)
	if !ok || lo > 255 {
		return [2]uint64{}, "", false
	}
	hi := lo
	if after, isRange := strings.CutPrefix(rest, ":"); isRange {
		if hi, rest, ok = strtoul(after); !ok || hi > 255 {
			return [2]uint64{}, "", false
		}
	}
	return [2]uint64{lo, hi}, rest, true
}

// icmpNames and icmpv6Names are icmp_codes and icmpv6_codes of
// extensions/libxt_icmp.h: the names of types and codes, aliases among
// them.
var (
	icmpNames = strings.Fields(`any echo-reply pong destination-unreachable network-unreachable
host-unreachable protocol-unreachable port-unreachable fragmentation-needed source-route-failed
network-unknown host-unknown network-prohibited host-prohibited TOS-network-unreachable
TOS-host-unreachable communication-prohibited host-precedence-violation precedence-cutoff
source-quench redirect network-redirect host-redirect TOS-network-redirect TOS-host-redirect
echo-request ping router-advertisement router-solicitation time-exceeded ttl-exceeded
ttl-zero-during-transit ttl-zero-during-reassembly parameter-problem ip-header-bad
required-option-missing timestamp-request timestamp-reply address-mask-request address-mask-reply`)
	icmpv6Names = strings.Fields(`destination-unreachable no-route communication-prohibited beyond-scope
address-unreachable port-unreachable failed-policy reject-route packet-too-big time-exceeded
ttl-exceeded ttl-zero-during-transit ttl-zero-during-reassembly parameter-problem bad-header
unknown-header-type unknown-option echo-request ping echo-reply pong mld-listener-query
mld-listener-report mld-listener-done mld-listener-reduction router-solicitation
router-advertisement neighbour-solicitation neighbor-solicitation neighbour-advertisement
neighbor-advertisement redirect`)
)

// needOneOf are the extensions whose final check (x6_fcheck) refuses a
// line that gives none of some of their options, by name: the options, or
// nil for any of them. tcp's parse refuses --syn with --tcp-flags, which
// share its flag.
var needOneOf = map[string][]string{
	"multiport": nil, "iprange": nil, "owner": nil, "physdev": nil, "conntrack": nil, "devgroup": nil,
	"dscp": nil, "ecn": nil, "TCPMSS": nil, "DSCP": nil, "ECN": nil, "CONNSECMARK": nil, "MARK": nil,
	"HL": nil, "TTL": nil, "TOS": nil,
	"hl":        {"hl-eq", "hl-lt", "hl-gt"},
	"ttl":       {"ttl-eq", "ttl-lt", "ttl-gt"},
	"addrtype":  {"src-type", "dst-type"},
	"string":    {"string", "hex-string"},
	"connlimit": {"connlimit-upto", "connlimit-above"},
	"recent":    {"set", "rcheck", "update", "remove"},
	"CONNMARK":  {"set-mark", "save-mark", "restore-mark", "and-mark", "or-mark", "xor-mark", "set-xmark"},
}

// kernelModelled are the matches and targets whose checks errata models
// whole: the checks of iptables 1.8.11 once the line is read (its
// extensions' x6_fcheck), and the kernel's, which are the xt_match's or
// xt_target's table, hooks and protocol and its checkentry (Linux 6.12).
// Each entry names where it is read, and is a test of the line where the
// model depends on it. Any other extension a line loads leaves the file
// not literal: CT and NOTRACK (the raw table), ECN, CHECKSUM and
// CONNSECMARK (mangle or security), TCPMSS (tcp and SYN), rpfilter,
// socket, owner and mac (their hooks), and the final checks of SNAT,
// DNAT, hashlimit, set and others.
var kernelModelled = map[string]func(c *command, in *instance) bool{
	// xt_comment.c: no checkentry, no table, hooks or protocol.
	"comment": always,
	// xt_conntrack.c, xt_state.c and xt_connmark.c: their checkentry
	// takes conntrack for the family (nf_ct_netns_get), and nothing else.
	"conntrack": always, "state": always, "connmark": always, "CONNMARK": always,
	// xt_mark.c (mark and MARK revision 2), xt_iprange.c, xt_length.c,
	// xt_pkttype.c, xt_hl.c (ttl and hl): no checkentry, no table.
	"mark": always, "MARK": always, "iprange": always, "length": always, "pkttype": always,
	"ttl": always, "hl": always,
	// xt_tcpudp.c: .proto, which checkProtocols checks; checkentry
	// refuses invflags iptables never sets. iptables-nft writes tcp and
	// udp as nft's payload (iptables/nft.c add_nft_tcp, add_nft_udp).
	"tcp": always, "udp": always,
	// xt_tcpudp.c: .proto IPPROTO_ICMP and IPPROTO_ICMPV6, not inverted.
	"icmp":  protocolIs("icmp"),
	"icmp6": protocolIs("ipv6-icmp"),
	// xt_multiport.c check(): -p of a protocol with ports, not inverted,
	// which checkProtocols checks, and flags and a count iptables sets.
	"multiport": always,
	// xt_addrtype.c addrtype_mt_checkentry_v1: the limit-iface options by
	// hook, and the types IPv6 has no route of.
	"addrtype": addrtypeModelled,
	// xt_limit.c limit_mt_check: limitModelled. iptables-nft writes nft's
	// own limit (add_nft_limit), which takes what iptables-legacy's
	// kernel refuses.
	"limit": limitModelled,
	// xt_recent.c recent_mt_check: recentCheck.
	"recent": always,
	// xt_LOG.c log_tg_check: a level of 0 to 7, which logLevel checks, and
	// a prefix iptables ends.
	"LOG": always,
	// ipt_REJECT.c and ip6t_REJECT.c: the filter table, its three chains,
	// and tcp-reset on -p tcp alone, which checkTarget checks; echo-reply
	// is no name rejectWith takes.
	"REJECT": always,
	// xt_MASQUERADE.c and xt_REDIRECT.c: the nat table and its hooks,
	// which checkTarget checks; checkentry refuses flags iptables never
	// sets.
	"MASQUERADE": always, "REDIRECT": always,
}

// always models an extension whatever the line.
func always(*command, *instance) bool { return true }

// protocolIs models a match whose kernel check wants -p name, not
// inverted, when the line gives it.
func protocolIs(name string) func(c *command, _ *instance) bool {
	return func(c *command, _ *instance) bool {
		return slices.Equal(c.rec.protocol, []string{name})
	}
}

// addrtypeModelled models addrtype with no limit-iface option, whose
// hooks errata does not check, and in IPv6 with no type the kernel
// refuses there: BROADCAST, BLACKHOLE, and PROHIBIT and the types after it.
func addrtypeModelled(c *command, in *instance) bool {
	if in.given&in.bits("limit-iface-in", "limit-iface-out") != 0 {
		return false
	}
	if c.family != "ip6" {
		return true
	}
	for _, opt := range []string{"src-type", "dst-type"} {
		for _, t := range strings.Split(in.values[opt], ",") {
			if slices.Contains([]string{"BROADCAST", "BLACKHOLE", "PROHIBIT", "THROW", "NAT", "XRESOLVE"}, namePrefix(t, addrTypes)) {
				return false
			}
		}
	}
	return true
}

// limitModelled models limit when xt_limit's check takes it under every
// HZ. limit_mt_check refuses a burst of 0, and a rate whose credits
// user2credits(avg*burst) counts below user2credits(avg), all in u32: the
// product wraps, and so does user2credits's (user/10000) * HZ *
// CREDITS_PER_JIFFY, whose factor depends on the kernel's HZ. Neither
// wraps while avg*burst/10000 times the largest factor stays within 32
// bits, and then the credits grow with the product, so the check passes.
// Past that the verdict hangs on the host's HZ and the backend (iptables-nft
// takes it), so the line is not literal. avg is 10000 times the unit's
// seconds over the number (parse_rate); the defaults are 3/hour and 5. So
// --limit 1/day with the default burst is not literal, and --limit 1/hour
// is literal up to a burst of 24.
func limitModelled(_ *command, in *instance) bool {
	avg := uint64(10000 * 3600 / 3)
	if v, ok := in.values["limit"]; ok {
		avg = limitAverage(v)
	}
	burst := uint64(5)
	if v, ok := in.values["limit-burst"]; ok {
		burst, _ = parseUint(strings.TrimLeft(v, cSpaces+"+"), 0xffffffff)
	}
	return burst > 0 && limitCreditsFit(avg*burst)
}

// limitCreditFactor bounds HZ * CREDITS_PER_JIFFY of xt_limit.c for every
// HZ up to 49710. CREDITS_PER_JIFFY is the power of 2 at or below
// 0xFFFFFFFF/(HZ*86400), so the factor is at most 0xFFFFFFFF/86400, 49710,
// which HZ 49710 reaches; HZ 100 gives 25600, 250 and 1000 32000, 300
// 38400, and 24 and 48 49152.
const limitCreditFactor = 49710

// limitCreditsFit reports whether user2credits(product) wraps in no u32
// step at any HZ up to 49710: the product within 32 bits, and its credits
// divided first, as user2credits divides a large one, within 32 bits too.
func limitCreditsFit(product uint64) bool {
	return product <= 0xffffffff && product/10000*limitCreditFactor <= 0xffffffff
}

// limitAverage is the average parse_rate stores for a rate limitRate
// took: 10000 times the unit's seconds over the number; past 32 bits for
// none, which limitRate refuses first.
func limitAverage(text string) uint64 {
	num, unit, hasUnit := strings.Cut(text, "/")
	mult := uint64(1)
	if hasUnit {
		mult = map[string]uint64{"second": 1, "minute": 60, "hour": 3600, "day": 86400}[namePrefix(unit, []string{"second", "minute", "hour", "day"})]
	}
	r := uint64(atoi(num))
	if r == 0 {
		return 1 << 32
	}
	return 10000 * mult / r
}

// recentCheck refuses what recent_mt_check refuses: --set or --remove
// with --seconds, a --hitcount past 0, or --reap.
func recentCheck(in *instance) error {
	hit, _, _ := strtoul(in.values["hitcount"])
	switch {
	case in.given&in.bits("set", "remove") == 0:
	case in.given&in.bits("seconds", "reap") != 0 || hit > 0:
		return errors.New("-m recent --set or --remove with --seconds, --hitcount or --reap, which the kernel refuses: they go with --rcheck or --update")
	}
	return nil
}

// finalCheck refuses what the final check of in refuses that errata
// models, and notes one it does not model.
func (c *command) finalCheck(in *instance) error {
	c.noteModelled(in)
	if err := ownCheck(in); err != nil {
		return err
	}
	return needOne(in)
}

// noteModelled notes in unchecked when kernelModelled does not model it
// on this line.
func (c *command) noteModelled(in *instance) {
	if model, ok := kernelModelled[in.name]; (!ok || !model(c, in)) && c.unchecked == "" {
		c.unchecked = "the checks of " + in.head + " once the line is read"
	}
}

// ownCheck refuses what recent's kernel check refuses, and tcp's --syn
// beside --tcp-flags, which share its flag.
func ownCheck(in *instance) error {
	switch {
	case in.name == "recent":
		return recentCheck(in)
	case in.name == "tcp" && in.given&in.bits("syn") != 0 && in.given&in.bits("tcp-flags") != 0:
		return errors.New("--syn with --tcp-flags, which iptables refuses: it takes one of them")
	}
	return nil
}

// needOne refuses a line that gives in none of the options needOneOf
// says it wants one of.
func needOne(in *instance) error {
	names, ok := needOneOf[in.name]
	if !ok {
		return nil
	}
	want := in.bits(names...)
	if names == nil {
		want = ^uint64(0)
	}
	if in.given&want == 0 {
		return fmt.Errorf("%s with none of its options that iptables wants one of, so it refuses the line", in.head)
	}
	return nil
}

// bits are the flags of the options of in named names.
func (in *instance) bits(names ...string) uint64 {
	var out uint64
	for _, o := range in.opts {
		if slices.Contains(names, o.name) {
			out |= 1 << o.id
		}
	}
	return out
}
