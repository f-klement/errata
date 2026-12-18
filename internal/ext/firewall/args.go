package firewall

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// A command line of a restore file is split into arguments as
// add_param_to_argv splits it (iptables/xshared.c): at blanks outside
// double quotes, a quote opening a run that may hold blanks and its closing
// quote ending the word, a backslash in quotes keeping the character after
// it. The arguments are then read as do_parse reads them with getopt_long
// (glibc's process_long_option), one at a time. A long option is its whole
// name, or a prefix whose options are all one option, among do_parse's own
// and those of the extensions the line loaded before it, the last loaded
// first; a prefix of two options is refused as unknown. An option no table
// names loads the match of -p's protocol, once a line as command_default
// does, and is looked up again. Each option takes its argument as its
// table says, a lone ! inverts the option after it, and any other word is
// refused.

// maxArgs is the most words a line may hold: iptables-restore puts its
// name, -t and the table before them in an argv of MAX_ARGC, 255, entries,
// the last NULL.
const maxArgs = 251

// splitArgs splits a command line into its arguments, refusing more than
// maxArgs.
func splitArgs(line string) ([]string, error) {
	var s argSplit
	for _, c := range []byte(line) {
		s.byte(c)
	}
	s.flush(false)
	if len(s.out) > maxArgs {
		return nil, fmt.Errorf("a line of %d words, more than the %d iptables-restore takes", len(s.out), maxArgs)
	}
	return s.out, nil
}

// argSplit is the state of splitArgs: the words so far, the word being
// read, and whether a quote is open and a \ escapes the next byte.
type argSplit struct {
	out           []string
	b             strings.Builder
	open, escaped bool
}

// byte reads one byte of the line.
func (s *argSplit) byte(c byte) {
	if s.open {
		s.quotedByte(c)
		return
	}
	switch c {
	case '"':
		s.open = true
	case ' ', '\t':
		s.flush(false)
	default:
		s.b.WriteByte(c)
	}
}

// quotedByte reads one byte inside quotes, where \ escapes the next and
// the closing quote ends the word, even an empty one.
func (s *argSplit) quotedByte(c byte) {
	switch {
	case s.escaped:
		s.b.WriteByte(c)
		s.escaped = false
	case c == '\\':
		s.escaped = true
	case c == '"':
		s.open = false
		s.flush(true)
	default:
		s.b.WriteByte(c)
	}
}

// flush ends the word being read, when it holds a byte or always is set.
func (s *argSplit) flush(always bool) {
	if s.b.Len() > 0 || always {
		s.out = append(s.out, s.b.String())
	}
	s.b.Reset()
}

// targets are the targets errata takes, by -j name: the standard verdicts
// and the targets iptables 1.8.11 ships (extensions/libxt_*.c, libipt_*.c
// and libip6t_*.c), of which extOptions says which family has which. A
// target is upper case, so a lower case name -j writes that names no chain
// of the table is a chain iptables-restore refuses.
var targets = []string{
	"ACCEPT", "DROP", "RETURN", "QUEUE",
	"AUDIT", "CHECKSUM", "CLASSIFY", "CLUSTERIP", "CONNMARK", "CONNSECMARK", "CT", "DNAT", "DNPT",
	"DSCP", "ECN", "HL", "HMARK", "IDLETIMER", "LED", "LOG", "MARK", "MASQUERADE", "NETMAP", "NFLOG",
	"NFQUEUE", "NOTRACK", "RATEEST", "REDIRECT", "REJECT", "SECMARK", "SET", "SNAT", "SNPT", "SYNPROXY",
	"TCPMSS", "TCPOPTSTRIP", "TEE", "TOS", "TPROXY", "TRACE", "TTL",
}

// standardTargets are the verdicts iptables writes as targets.
var standardTargets = []string{"ACCEPT", "DROP", "RETURN", "QUEUE"}

// isTarget reports whether name is a target of targets that family has.
func isTarget(name, family string) bool {
	_, ok := extension(family, name)
	return slices.Contains(standardTargets, name) || ok && slices.Contains(targets, name)
}

// matches are the matches errata takes, by -m name, of which extOptions
// says which family has which. udplite is none: iptables 1.8.11 ships no
// udplite match, so -p udplite --dport is refused.
var matches = []string{
	"addrtype", "ah", "bpf", "cgroup", "cluster", "comment", "connbytes", "connlabel", "connlimit",
	"connmark", "conntrack", "cpu", "dccp", "devgroup", "dscp", "dst", "ecn", "esp", "eui64", "frag",
	"hashlimit", "hbh", "helper", "hl", "icmp", "icmp6", "ipcomp", "iprange", "ipv6header", "ipvs",
	"length", "limit", "mac", "mark", "mh", "multiport", "nfacct", "osf", "owner", "physdev", "pkttype",
	"policy", "quota", "rateest", "realm", "recent", "rpfilter", "rt", "sctp", "set", "socket", "srh",
	"state", "statistic", "string", "tcp", "tcpmss", "time", "tos", "ttl", "u32", "udp",
}

// extension is the option table of the match or target name in family,
// and whether iptables 1.8.11 ships it there.
func extension(family, name string) ([]extOpt, bool) {
	opts, ok := extOptions[family+" "+name]
	return opts, ok
}

// matchName is the match a -m or -p name loads: icmpv6 and ipv6-icmp load
// icmp6, as xtables_find_match renames them.
func matchName(name string) string {
	if name == "icmpv6" || name == "ipv6-icmp" {
		return "icmp6"
	}
	return name
}

// restorePortMatches are the matches whose --dport and --sport errata
// reads into the record.
var restorePortMatches = []string{"tcp", "udp", "sctp", "dccp"}

// coreOptions are do_parse's long options in their order in
// original_opts (iptables/xtables.c), each with its short letter as id.
var coreOptions = func() []extOpt {
	var out []extOpt
	for _, w := range strings.Fields(`append=A delete=D check=C insert=I replace=R list?L list-rules?S
flush?F zero?Z new-chain=N delete-chain?X rename-chain=E policy=P source=s destination=d src=s dst=d
protocol=p in-interface=i jump=j table=t match=m numeric#n out-interface=o verbose#v wait?w
wait-interval?W exact#x fragments#f version#V help?h line-numbers#0 modprobe=M set-counters=c goto=g
ipv4#4 ipv6#6`) {
		cut := strings.IndexAny(w, "=?#")
		arg := map[byte]int{'=': argOne, '?': argOptional, '#': argNone}[w[cut]]
		out = append(out, extOpt{name: w[:cut], arg: arg, id: int(w[cut+1])})
	}
	return out
}()

// shortArg are the short options that take an argument (IPT_OPTSTRING).
const shortArg = "ACDEIMNPRcdijopstgm"

// shortFlag are the short options that take none.
const shortFlag = "Vv46fnx"

// shortKnown are the short options do_parse knows (IPT_OPTSTRING), such as
// -F and -X, which iptables-restore loads and errata does not read.
const shortKnown = "ACDRILSMFZNXEPVhopsdjifbvwWntmxcg46"

// instance is one match or target the line loads: its table, the ids of
// the options given it, and the options errata does not read into a field,
// as written after the head that loads it.
type instance struct {
	head   string // -m tcp, -p tcp or -j LOG
	name   string
	opts   []extOpt
	given  uint64
	kept   []string
	values map[string]string // the last value of each option kept, by name, for the checks of the line
	ranges []rangeOpt        // iprange's ranges, placed once the line is read
}

// rangeOpt is a --src-range or --dst-range of iprange.
type rangeOpt struct {
	field, text string
	words       []string // as written, for other
}

// command is one command line as do_parse reads it.
type command struct {
	op        byte // A, I, N or P
	chain     string
	pos       int    // -I's rule number, 1 when it names none
	policy    string // -P's
	skip      bool   // -4 in ip6tables-restore or -6 in iptables-restore
	target    string // -j's
	gotoTo    string // -g's
	rec       record
	seen      map[string]bool // the core options given, by letter, and the fields a match filled
	matched   []string        // the -m names, in order
	loaded    []*instance     // the matches and the target the line loaded, in order
	tgt       *instance       // the target's, nil for a chain or a verdict
	protoUsed bool            // -p's match was loaded on demand, or tried
	family    string
	unchecked string // the first of the line's options whose values, or checks, errata does not check
}

// parseCommand reads one command line's arguments.
func parseCommand(args []string, family string) (*command, error) {
	c := &command{family: family, seen: map[string]bool{}, pos: 1, rec: emptyRecord("", 0, "", "", "")}
	if err := c.options(args); err != nil {
		return nil, err
	}
	if c.skip {
		return c, nil
	}
	if err := c.finish(); err != nil {
		return nil, err
	}
	return c, c.checkProtocols()
}

// targetOpts are the target's options as written, none for a chain.
func (c *command) targetOpts() []string {
	if c.tgt == nil {
		return nil
	}
	return c.tgt.kept
}

// options reads the line's options, each ! inverting the one after it.
func (c *command) options(args []string) error {
	invert := false
	for i := 0; i < len(args) && !c.skip; i++ {
		if args[i] == "!" {
			if invert {
				return errors.New("two ! in a row, which iptables refuses")
			}
			invert = true
			continue
		}
		n, err := c.option(args, i, invert)
		if err != nil {
			return err
		}
		i, invert = n, false
	}
	if invert && !c.skip {
		return errors.New("a ! with no option after it, which iptables refuses")
	}
	return nil
}

// option reads the option at args[i], inverted when invert is set, and
// returns the index of its last word.
func (c *command) option(args []string, i int, invert bool) (int, error) {
	a := args[i]
	switch {
	case a == "--":
		if i+1 < len(args) {
			return 0, errors.New("words after --, which iptables refuses as unknown arguments")
		}
		return i, nil
	case strings.HasPrefix(a, "--"):
		return c.long(args, i, invert)
	case len(a) > 1 && a[0] == '-':
		return c.short(args, i, invert)
	}
	return 0, fmt.Errorf("the word %s where iptables wants an option, which it refuses as a bad argument", strconv.Quote(a))
}

// quoteArg is a as a record's other field writes it: in double quotes
// when it is empty or holds a blank.
func quoteArg(a string) string {
	if a == "" || strings.ContainsAny(a, " \t") {
		return strconv.Quote(a)
	}
	return a
}

// long reads a long option at args[i]: one of do_parse's own or an
// extension's, as getopt_long finds it.
func (c *command) long(args []string, i int, invert bool) (int, error) {
	name, value, hasValue := strings.Cut(args[i][2:], "=")
	owner, opt, err := c.lookup(name)
	switch {
	case err != nil:
		return 0, err
	case owner == nil:
		return c.coreLong(opt, value, hasValue, args, i, invert)
	}
	return c.extOption(owner, opt, value, hasValue, args, i, invert)
}

// How resolve found an option.
const (
	optFound = iota
	optMissing
	optAmbiguous
)

// lookup is the option --name stands for and its owner, nil for one of
// do_parse's own. An option no table names, or a prefix of several, loads
// -p's protocol's match once, as command_default does, and is looked up
// again.
func (c *command) lookup(name string) (*instance, extOpt, error) {
	owner, opt, how := c.resolve(name)
	if how != optFound && c.loadProto() {
		owner, opt, how = c.resolve(name)
	}
	switch how {
	case optAmbiguous:
		return nil, extOpt{}, fmt.Errorf("--%s abbreviates more than one option the line takes, which iptables refuses as an unknown option", name)
	case optMissing:
		return nil, extOpt{}, fmt.Errorf("--%s, an option neither iptables nor a match or target loaded before it takes, which iptables refuses as unknown", name)
	}
	return owner, opt, nil
}

// candidate is an option of getopt_long's table and its owner, nil for
// one of do_parse's own.
type candidate struct {
	owner *instance
	opt   extOpt
}

// same reports whether k is the option a is to getopt_long: the same
// owner and id, taking its argument the same way.
func (a candidate) same(k candidate) bool {
	return k.owner == a.owner && k.opt.id == a.opt.id && k.opt.getoptArg() == a.opt.getoptArg()
}

// candidates are getopt_long's options in its order: do_parse's own, then
// each extension's, the last loaded first (xtables_merge_options).
func (c *command) candidates() []candidate {
	var out []candidate
	for _, o := range coreOptions {
		out = append(out, candidate{opt: o})
	}
	for _, in := range slices.Backward(c.loaded) {
		for _, o := range in.opts {
			out = append(out, candidate{owner: in, opt: o})
		}
	}
	return out
}

// resolve finds --name as process_long_option does: the first option of
// that whole name, else the first of which it is a prefix, ambiguous when
// another it prefixes is another option or takes its argument otherwise.
func (c *command) resolve(name string) (*instance, extOpt, int) {
	cands := c.candidates()
	for _, k := range cands {
		if k.opt.name == name {
			return k.owner, k.opt, optFound
		}
	}
	var first *candidate
	for j := range cands {
		k := &cands[j]
		switch {
		case !strings.HasPrefix(k.opt.name, name):
		case first == nil:
			first = k
		case !first.same(*k):
			return nil, extOpt{}, optAmbiguous
		}
	}
	if first == nil {
		return nil, extOpt{}, optMissing
	}
	return first.owner, first.opt, optFound
}

// loadProto loads the match of -p's protocol, as load_proto does: once a
// line, even when the protocol has no match, and inverted or not.
func (c *command) loadProto() bool {
	if c.protoUsed || len(c.rec.protocol) == 0 {
		return false
	}
	c.protoUsed = true
	proto := c.rec.protocol[0]
	name := matchName(strings.TrimPrefix(proto, "!"))
	opts, ok := extension(c.family, name)
	if !ok || !slices.Contains(matches, name) {
		return false
	}
	c.loaded = append(c.loaded, &instance{head: "-p " + proto, name: name, opts: opts})
	return true
}

// coreLong reads a long option of do_parse's own.
func (c *command) coreLong(opt extOpt, value string, hasValue bool, args []string, i int, invert bool) (int, error) {
	short := byte(opt.id) //nolint:gosec // a core option's id is its short letter, below 128
	switch {
	case opt.arg == argNone && hasValue:
		return 0, fmt.Errorf("--%s takes no value, which iptables refuses", opt.name)
	case opt.arg != argOne:
		return i, c.flag(short, invert)
	case !hasValue:
		if i+1 >= len(args) {
			return 0, fmt.Errorf("--%s needs an argument, which iptables refuses without one", opt.name)
		}
		i++
		value = args[i]
	}
	return c.core(short, value, args, i, invert)
}

// short reads a short option at args[i], its argument the rest of its word
// or the next word.
func (c *command) short(args []string, i int, invert bool) (int, error) {
	opt, rest := args[i][1], args[i][2:]
	switch {
	case strings.IndexByte(shortFlag, opt) >= 0:
		if rest != "" {
			return 0, unreadText(strconv.Quote(args[i]) + ", several options in one word")
		}
		return i, c.flag(opt, invert)
	case strings.IndexByte(shortKnown, opt) >= 0 && strings.IndexByte(shortArg, opt) < 0:
		return 0, unreadText(fmt.Sprintf("the option -%c in a restore file", opt))
	case strings.IndexByte(shortArg, opt) < 0:
		return 0, fmt.Errorf("the option -%c, which iptables refuses as unknown", opt)
	}
	if rest == "" {
		if i+1 >= len(args) {
			return 0, fmt.Errorf("-%c needs an argument, which iptables refuses without one", opt)
		}
		i++
		rest = args[i]
	}
	return c.core(opt, rest, args, i, invert)
}

// flag reads a core option that takes no argument.
func (c *command) flag(opt byte, invert bool) error {
	switch opt {
	case '4':
		c.skip = c.family == "ip6"
	case '6':
		c.skip = c.family == "ip"
	case 'f':
		if c.family == "ip6" {
			return errors.New("-f, which ip6tables refuses: write -m frag")
		}
		c.rec.other = append(c.rec.other, invertText(invert)+"-f")
	default:
		return unreadText(fmt.Sprintf("the option -%c in a restore file", opt))
	}
	return nil
}

// invertText is the "! " an inverted option is written after.
func invertText(invert bool) string {
	if invert {
		return "! "
	}
	return ""
}

// core reads a core option that takes value, its argument, the last of
// whose words is args[i].
func (c *command) core(opt byte, value string, args []string, i int, invert bool) (int, error) {
	switch opt {
	case 'A', 'I', 'N', 'P':
		return c.cmd(opt, value, args, i, invert)
	case 'j', 'g':
		return i, c.jump(opt, value, invert)
	case 'm':
		return i, c.match(value, invert)
	case 'c':
		return c.counters(value, args, i)
	}
	if c.seen[string(opt)] {
		return 0, fmt.Errorf("-%c twice, which iptables refuses", opt)
	}
	c.seen[string(opt)] = true
	switch opt {
	case 'p':
		return i, c.protocol(value, invert)
	case 's', 'd':
		return i, c.address(opt, value, invert)
	case 'i', 'o':
		return i, c.iface(opt, value, invert)
	}
	return 0, unreadText(fmt.Sprintf("the option -%c in a restore file", opt))
}

// cmd reads the command, which names a chain: -I with the rule number that
// may follow, -P with the policy that must.
func (c *command) cmd(opt byte, chain string, args []string, i int, invert bool) (int, error) {
	if invert {
		return 0, fmt.Errorf("a ! before -%c, which iptables refuses", opt)
	}
	if c.op != 0 {
		return 0, errors.New("two commands on one line, which iptables refuses")
	}
	c.op, c.chain = opt, chain
	next := nextWord(args, i)
	switch {
	case opt == 'P' && !next:
		return 0, errors.New("-P needs a chain and a policy")
	case !next || opt != 'I' && opt != 'P':
		return i, nil
	}
	return i + 1, c.cmdArg(opt, args[i+1])
}

// nextWord reports whether the word after args[i] is one an option's
// parse takes as its own (xs_has_arg): there, and led by neither - nor !.
func nextWord(args []string, i int) bool {
	return i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && !strings.HasPrefix(args[i+1], "!")
}

// cmdArg reads the word after -I's chain, its rule number, or after -P's,
// its policy.
func (c *command) cmdArg(opt byte, text string) error {
	if opt == 'P' {
		c.policy = text
		return nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return fmt.Errorf("the rule number %s, which iptables refuses", strconv.Quote(text))
	}
	c.pos = n
	return nil
}

// counters reads -c packets bytes, the counters a rule starts with.
func (c *command) counters(packets string, args []string, i int) (int, error) {
	if !decimal(packets) || i+1 >= len(args) || !decimal(args[i+1]) {
		return 0, errors.New("-c needs the packets and bytes a rule starts with, each a decimal number")
	}
	return i + 1, nil
}

// jump reads -j, a chain or a target, whose options it loads, or -g, a
// chain.
func (c *command) jump(opt byte, name string, invert bool) error {
	if invert {
		return fmt.Errorf("a ! before -%c, which iptables refuses", opt)
	}
	if c.target != "" || c.gotoTo != "" {
		return errors.New("two of -j and -g, which iptables refuses")
	}
	if opt == 'g' {
		c.gotoTo = name
		return nil
	}
	c.target = name
	if opts, ok := extension(c.family, name); ok && slices.Contains(targets, name) {
		c.tgt = &instance{head: "-j " + name, name: name, opts: opts}
		c.loaded = append(c.loaded, c.tgt)
	}
	return nil
}

// match reads -m, loading a match whose options the words after it may
// name.
func (c *command) match(name string, invert bool) error {
	if invert {
		return errors.New("a ! before -m, which iptables refuses")
	}
	name = matchName(name)
	opts, ok := extension(c.family, name)
	if !ok || !slices.Contains(matches, name) {
		return fmt.Errorf("the match %s is none iptables 1.8.11 ships for %s", strconv.Quote(name), map[string]string{"ip": "iptables", "ip6": "ip6tables"}[c.family])
	}
	c.matched = append(c.matched, name)
	c.loaded = append(c.loaded, &instance{head: "-m " + name, name: name, opts: opts})
	return nil
}

// extOption reads an option of an extension the line loaded: its words,
// as its table says it takes them, into the record or the extension's
// kept options.
func (c *command) extOption(in *instance, opt extOpt, value string, hasValue bool, args []string, i int, invert bool) (int, error) {
	values, i, err := extArgs(opt, value, hasValue, args, i)
	if err != nil {
		return 0, err
	}
	if err := in.give(opt, invert); err != nil {
		return 0, err
	}
	if in.name == "multiport" && len(c.rec.protocol) == 0 {
		return 0, fmt.Errorf("--%s of -m multiport before -p, which iptables refuses: multiport reads the protocol when it reads its ports, so -p goes first", opt.name)
	}
	field := fieldOption(in.name, opt.name)
	switch {
	case field == "":
		if err := c.checkValues(in, opt, values); err != nil {
			return 0, err
		}
		in.keep(opt.name, invert, values)
		in.value(opt.name, values)
		return i, nil
	case in.name == "iprange":
		return i, c.addrRange(in, opt.name, field, values[0], invert)
	}
	return i, c.ports(in, opt.name, field, values[0], invert)
}

// checkValues checks the values of an option errata keeps in other, as
// valueChecks says, or notes the first option of the line whose values it
// does not check: the file may then load or not, and its records are not
// literal. An unchecked value led by - is refused, as errata cannot tell
// it from the tool's next option.
func (c *command) checkValues(in *instance, opt extOpt, values []string) error {
	if check, ok := valueChecks[in.name+" "+opt.name]; ok {
		if err := check(values, c.family); err != nil {
			return fmt.Errorf("--%s of %s: %w", opt.name, in.head, err)
		}
		return nil
	}
	switch {
	case len(values) == 0:
		// A flag: what the kernel checks of it is its extension's, which
		// finalCheck notes unchecked unless kernelModelled models it.
	case slices.ContainsFunc(values, optionLike):
		return unreadText(fmt.Sprintf("--%s %s, a value led by - of %s, whose values errata does not check", opt.name, values[0], in.head))
	case c.unchecked == "":
		c.unchecked = fmt.Sprintf("the values of --%s of %s", opt.name, in.head)
	}
	return nil
}

// optionLike reports whether text reads as an option: - and more.
func optionLike(text string) bool {
	return len(text) > 1 && text[0] == '-'
}

// extArgs are the words an extension's option takes, as getopt_long and
// the extension's parse take them, and the index of the last.
func extArgs(opt extOpt, value string, hasValue bool, args []string, i int) ([]string, int, error) {
	values, i, err := getoptArgs(opt, value, hasValue, args, i)
	if err != nil {
		return nil, 0, err
	}
	switch {
	case opt.arg == argTwo && !nextWord(args, i):
		return nil, 0, fmt.Errorf("--%s takes two words, and iptables refuses it with one", opt.name)
	case opt.arg == argTwo || opt.arg == argWord && nextWord(args, i):
		i++
		values = append(values, args[i])
	}
	return values, i, nil
}

// getoptArgs is the argument getopt_long gives opt, from --name=value or
// the next word, and the index of the last word it took.
func getoptArgs(opt extOpt, value string, hasValue bool, args []string, i int) ([]string, int, error) {
	switch {
	case hasValue && opt.getoptArg() == 0:
		return nil, 0, fmt.Errorf("--%s takes no value, which iptables refuses", opt.name)
	case hasValue:
		return []string{value}, i, nil
	case opt.getoptArg() != 1:
		return nil, i, nil
	case i+1 >= len(args):
		return nil, 0, fmt.Errorf("--%s needs an argument, which iptables refuses without one", opt.name)
	}
	return []string{args[i+1]}, i + 1, nil
}

// give records opt given to in, refusing what xtables_option_parse
// refuses: an option given twice that may be given once, and ! before
// one that is not inverted.
func (in *instance) give(opt extOpt, invert bool) error {
	bit := uint64(1) << opt.id
	switch {
	case in.given&bit != 0 && (!opt.multi || opt.excl&bit != 0):
		return fmt.Errorf("--%s twice after %s, which iptables refuses: it takes it once", opt.name, in.head)
	case invert && !opt.invert:
		return fmt.Errorf("! before --%s, which %s does not invert, so iptables refuses it", opt.name, in.head)
	}
	in.given |= bit
	return nil
}

// keep adds an option errata does not read into a field to in's kept
// options.
func (in *instance) keep(name string, invert bool, values []string) {
	in.kept = append(in.kept, invertText(invert)+"--"+name)
	for _, v := range values {
		in.kept = append(in.kept, quoteArg(v))
	}
}

// value keeps the last of values as the value of the option name.
func (in *instance) value(name string, values []string) {
	if len(values) == 0 {
		return
	}
	if in.values == nil {
		in.values = map[string]string{}
	}
	in.values[name] = values[len(values)-1]
}

// fieldOption is the record field the option name of the match fills, ""
// for none: a protocol match's or multiport's ports, and iprange's
// ranges. multiport's --ports, either port, fills none.
func fieldOption(match, name string) string {
	switch {
	case slices.Contains(restorePortMatches, match) || match == "multiport":
		return map[string]string{"source-port": "sport", "sport": "sport", "source-ports": "sport", "sports": "sport",
			"destination-port": "dport", "dport": "dport", "destination-ports": "dport", "dports": "dport"}[name]
	case match == "iprange":
		return map[string]string{"src-range": "saddr", "dst-range": "daddr"}[name]
	}
	return ""
}

// finish checks what xtables_options_fcheck checks of each extension once
// the line is read, places iprange's ranges, and puts each match's kept
// options in other, after the head that loads it; a comment's go nowhere,
// as they match nothing.
func (c *command) finish() error {
	for _, in := range c.loaded {
		if err := in.check(); err != nil {
			return err
		}
		if err := c.finalCheck(in); err != nil {
			return err
		}
		c.placeRanges(in)
		if in != c.tgt && in.name != "comment" && len(in.kept) > 0 {
			c.rec.other = append(c.rec.other, in.head+" "+strings.Join(in.kept, " "))
		}
	}
	return nil
}

// check refuses an extension's options that xtables_options_fcheck
// refuses: one that must be given and is not, one given without another it
// also requires, or with another it excludes.
func (in *instance) check() error {
	for _, o := range in.opts {
		bit := uint64(1) << o.id
		given := in.given&bit != 0
		switch {
		case o.mand && !given:
			return fmt.Errorf("%s without --%s, which iptables refuses: the option must be given", in.head, o.name)
		case !given:
		case o.also&^in.given != 0:
			return fmt.Errorf("--%s of %s without an option it requires, which iptables refuses", o.name, in.head)
		case o.excl&^bit&in.given != 0:
			return fmt.Errorf("--%s of %s with an option it cannot be used with, which iptables refuses", o.name, in.head)
		}
	}
	return nil
}

// placeRanges puts each of iprange's ranges in its field, or in other
// with the match when -s or -d already names an address there: the rule
// needs both, and a list of addresses says either. -s 0/0 names none.
func (c *command) placeRanges(in *instance) {
	for _, r := range in.ranges {
		if slices.ContainsFunc(c.rec.getField(r.field), func(a string) bool { return a != anyAddress }) {
			in.kept = append(in.kept, r.words...)
			continue
		}
		c.rec.setField(r.field, []string{r.text})
	}
}

// ports reads a port option of a protocol's match or multiport's into
// field, refusing a second match on it.
func (c *command) ports(in *instance, name, field, value string, invert bool) error {
	if c.seen[field] {
		return unreadText("a second match on the " + field + " port, which a list cannot hold with the first")
	}
	c.seen[field] = true
	out, literal, err := readPorts(value, in.name)
	if err != nil {
		return fmt.Errorf("--%s: %w", name, err)
	}
	c.rec.notLiteral = c.rec.notLiteral || !literal
	c.rec.setField(field, negate(out, invert))
	return nil
}

// readPorts reads a port option's value: multiport's list, or the port
// or range of a protocol's match.
func readPorts(value, match string) ([]string, bool, error) {
	if match == "multiport" {
		return multiPorts(value)
	}
	return matchPorts(value, match == "tcp" || match == "sctp")
}

// checkProtocols refuses what the matches check of -p once the line is
// read: a protocol's match wants -p of that protocol, and multiport -p of
// one whose ports it reads, neither inverted. A protocol's match after -p
// of its protocol inverted is invertedMatch's.
func (c *command) checkProtocols() error {
	proto := ""
	if len(c.rec.protocol) == 1 {
		proto = c.rec.protocol[0]
	}
	for _, m := range c.matched {
		if err := matchProtocol(m, proto); err != nil {
			return err
		}
	}
	for _, in := range c.loaded {
		if err := c.invertedMatch(in, proto); err != nil {
			return err
		}
	}
	return nil
}

// matchProtocol refuses -m m on a line whose -p is proto where the match
// wants another protocol.
func matchProtocol(m, proto string) error {
	switch {
	case proto == "!"+m:
	case slices.Contains(restorePortMatches, m) && proto != m:
		return fmt.Errorf("-m %s without -p %s, which iptables refuses", m, m)
	case m == "multiport" && !slices.Contains(multiportProtocols, proto):
		return errors.New("-m multiport without -p tcp, udp, udplite, sctp or dccp, which iptables refuses")
	}
	return nil
}

// invertedMatch reads in when it is a protocol's match and proto is -p of
// that protocol inverted, which the kernel's xt_tcpudp, xt_sctp and xt_dccp refuse
// (.proto). iptables-nft writes tcp or udp given a port or flags as nft's
// own payload, which takes it, so iptables-legacy refuses the line and
// iptables-nft loads it: errata leaves it unchecked. tcp or udp given no
// option, or tcp given --tcp-option, iptables-nft hands to the kernel's
// match (add_nft_tcp, add_nft_udp), as it does sctp and dccp, so both
// refuse it.
func (c *command) invertedMatch(in *instance, proto string) error {
	if in == c.tgt || proto != "!"+in.name || !slices.Contains(restorePortMatches, in.name) {
		return nil
	}
	native := nftPayloadMatch(in)
	switch {
	case !native:
		return fmt.Errorf("a %s match after ! -p %s, which the kernel refuses under both backends of iptables", in.name, in.name)
	case c.unchecked == "":
		c.unchecked = fmt.Sprintf("a %s match after ! -p %s under iptables-nft alone", in.name, in.name)
	}
	return nil
}

// nftPayloadMatch reports whether iptables-nft writes in, tcp or udp
// given an option, as nft's payload rather than the kernel's match: not
// when the match is all zero or tcp gives --tcp-option.
func nftPayloadMatch(in *instance) bool {
	return (in.name == "tcp" || in.name == "udp") && in.given != 0 && in.given&in.bits("tcp-option") == 0
}

// multiportProtocols are the protocols multiport reads the ports of.
var multiportProtocols = []string{"tcp", "udp", "udplite", "sctp", "dccp"}

// matchPorts reads the value of a protocol match's --dport or --sport: a
// port, or lo:hi, either end left out for 0 and 65535. tcp and sctp read
// each port with xtables_parse_port, strtoul of base 0 (so 0x16 and 026
// are 22); udp and dccp with getaddrinfo, decimal digits alone. A port
// that is no number is a service name, which the host's /etc/services
// resolves: not literal.
func matchPorts(text string, base0 bool) ([]string, bool, error) {
	parts := strings.Split(text, ":")
	if len(parts) > 2 {
		return nil, false, fmt.Errorf("%s holds more than lo:hi", strconv.Quote(text))
	}
	if text == "" && base0 {
		return nil, false, errors.New("an empty port, which iptables refuses")
	}
	bounds := []uint64{0, 65535}
	for i, p := range parts {
		if p == "" {
			continue
		}
		n, ok := matchPort(p, base0)
		if !ok {
			return []string{text}, false, checkService(p)
		}
		bounds[i] = n
	}
	if len(parts) == 1 {
		bounds[1] = bounds[0]
	}
	if bounds[0] > bounds[1] {
		return nil, false, fmt.Errorf("the range %s ends before it starts, which iptables refuses", strconv.Quote(text))
	}
	return []string{portRange(bounds[0], bounds[1])}, true, nil
}

// matchPort reads one port of a protocol match's value, with base 0 or in
// decimal alone.
func matchPort(p string, base0 bool) (uint64, bool) {
	if base0 {
		return parseUint(p, 65535)
	}
	return decimalPort(p)
}

// decimalPort reads a port as getaddrinfo reads a numeric service: decimal
// digits, leading zeros and all, at most 65535.
func decimalPort(s string) (uint64, bool) {
	if !decimal(s) {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil && n <= 65535
}

// multiPorts reads multiport's list: ports and lo:hi ranges joined by
// commas, a range taking two of the 15 places, each port read by
// xtables_parse_port, strtoul with base 0 or else a service name.
func multiPorts(text string) ([]string, bool, error) {
	var out []string
	literal, places := true, 0
	for _, p := range strings.Split(text, ",") {
		text, n, lit, err := multiPort(p)
		if err != nil {
			return nil, false, err
		}
		out, places, literal = append(out, text), places+n, literal && lit
	}
	if places > 15 {
		return nil, false, fmt.Errorf("%s takes %d of the 15 places multiport has", strconv.Quote(text), places)
	}
	return out, literal, nil
}

// multiPort reads one entry of multiport's list: a port or lo:hi, the
// places it takes, and whether it is literal, a service name not.
func multiPort(p string) (string, int, bool, error) {
	lo, hi, isRange := strings.Cut(p, ":")
	l, lok := parseUint(lo, 65535)
	h, hok, places := l, lok, 1
	if isRange {
		h, hok = parseUint(hi, 65535)
		places = 2
	}
	switch {
	case badPortEnd(lo, lok), isRange && badPortEnd(hi, hok):
		return "", 0, false, fmt.Errorf("the port %s is no number and no service name", strconv.Quote(p))
	case !lok || !hok:
		return p, places, false, nil
	case isRange && l >= h:
		return "", 0, false, fmt.Errorf("the range %s does not rise, which multiport refuses", strconv.Quote(p))
	}
	return portRange(l, h), places, true, nil
}

// badPortEnd reports whether one end of a multiport entry, ok when it
// is a number, is neither a number nor a service name.
func badPortEnd(end string, ok bool) bool {
	return !ok && checkService(end) != nil
}

// checkService refuses a port that can be no service name: empty, or led
// by a digit or a sign.
func checkService(text string) error {
	if text == "" || strings.ContainsAny(text[:1], "0123456789+-") {
		return fmt.Errorf("the port %s is no number and no service name", strconv.Quote(text))
	}
	return nil
}

// addrRange reads iprange's --src-range or --dst-range, which placeRanges
// places once the line is read; a second range on the field errata does
// not read. iprange_parse_range cuts the value at its first -, and takes
// one address with none as a range of it alone; each end is read as
// xtables_numeric_to_ipaddr reads it, so 10.1 is 10.1.0.0, or for IPv6
// as inet_pton reads it.
func (c *command) addrRange(in *instance, name, field, value string, invert bool) error {
	lo, hi, ok := strings.Cut(value, "-")
	if !ok {
		hi = lo
	}
	l, lok := iptHost(lo, c.family == "ip6")
	h, hok := iptHost(hi, c.family == "ip6")
	switch {
	case !lok || !hok:
		return fmt.Errorf("--%s %s is no address or range of two addresses, which iptables refuses", name, strconv.Quote(value))
	case c.seen["range "+field]:
		return unreadText("a second address range on " + field + ", which a list cannot hold with the first")
	}
	c.seen["range "+field] = true
	text := negate([]string{l.String() + "-" + h.String()}, invert)[0]
	in.ranges = append(in.ranges, rangeOpt{field: field, text: text, words: []string{invertText(invert) + "--" + name, value}})
	return nil
}

// protocol reads -p: all or 0 for any protocol, else a protocol's name or
// number; a name errata does not know the host's /etc/protocols resolves,
// so the record is not literal.
func (c *command) protocol(value string, invert bool) error {
	v := strings.ToLower(value)
	if v == "all" || v == "0" {
		if invert {
			return errors.New("! -p all, which iptables refuses as a rule that would never match")
		}
		return nil
	}
	name, known := protocolName(v, iptablesProtocols)
	c.rec.notLiteral = c.rec.notLiteral || !known
	c.rec.protocol = negate([]string{name}, invert)
	return nil
}

// anyAddress stands, in -s or -d's list, for an address with a mask of 0:
// expand makes of it a rule whose field is empty, which matches every
// address, as iptables makes a rule of each address of the list.
const anyAddress = ""

// address reads -s or -d: a comma list of addresses, each with a mask of
// bits or a mask written as an address. iptables makes a rule of each,
// which expand makes a record of; a host name makes the record not
// literal.
func (c *command) address(opt byte, value string, invert bool) error {
	parts := strings.Split(value, ",")
	if invert && len(parts) > 1 {
		return errors.New("! before several addresses, which iptables refuses")
	}
	var out []string
	for _, p := range parts {
		text, kind, err := iptAddress(strings.TrimLeft(p, " \t"), c.family == "ip6")
		switch {
		case err != nil:
			return fmt.Errorf("-%c %w", opt, err)
		case kind == addrAny && invert:
			return fmt.Errorf("! -%c of a mask of 0, a rule that matches no address, which iptables-nft refuses", opt)
		}
		c.rec.notLiteral = c.rec.notLiteral || kind == addrName
		out = append(out, text)
	}
	c.rec.setField(map[byte]string{'s': "saddr", 'd': "daddr"}[opt], negate(out, invert))
	return nil
}

// The kinds of an address iptables reads.
const (
	addrLiteral = iota
	addrAny     // a mask of 0, whatever the address
	addrName    // a host or network name the host resolves
)

// iptAddress reads one address of -s or -d as xtables_ipparse_multiple and
// xtables_ip6parse_multiple read it: the address, then after the last / a
// mask, which iptables reads first. An IPv4 address may leave out its last
// parts, which are 0, as 10.1 for 10.1.0.0; one errata does not read as an
// address is a name the host resolves, unless it can be no name.
func iptAddress(text string, v6 bool) (string, int, error) {
	host, mask, hasMask := cutLast(text, "/")
	bits := 32
	if v6 {
		bits = 128
	}
	if hasMask {
		var err error
		if bits, err = maskBits(mask, v6, bits); err != nil {
			return "", 0, err
		}
		if bits == 0 {
			return anyAddress, addrAny, nil
		}
	}
	a, ok := iptHost(host, v6)
	if !ok && !v6 {
		a, ok = atonAddr(host)
	}
	if !ok {
		return text, addrName, checkHostName(host, v6)
	}
	return prefixText(netip.PrefixFrom(a, bits)), addrLiteral, nil
}

// checkHostName refuses an address iptables cannot resolve as a host
// name, whatever the host holds: an empty one, an IPv6 address in IPv4 and
// an IPv4 address in IPv6; and one of digits and dots, or one with a : in
// IPv6, which getaddrinfo reads in ways errata does not follow.
func checkHostName(host string, v6 bool) error {
	if host == "" {
		return errors.New("of an empty address, which iptables refuses as a host it cannot find")
	}
	if err := checkHostFamily(host, v6); err != nil {
		return err
	}
	if strings.Trim(host, "0123456789.") == "" || v6 && strings.Contains(host, ":") {
		return unreadText("the address " + strconv.Quote(host) + ", which getaddrinfo reads")
	}
	return nil
}

// checkHostFamily refuses an address of the other family than the
// tool's: an IPv6 one in iptables, and in ip6tables an IPv4 one or a
// number getaddrinfo reads as one.
func checkHostFamily(host string, v6 bool) error {
	a, err := netip.ParseAddr(host)
	switch {
	case !v6 && strings.Contains(host, ":"):
		return fmt.Errorf("%s, which iptables refuses: it is no IPv4 address and no host name", strconv.Quote(host))
	case v6 && (err == nil && a.Is4() || inetAton(host)):
		return fmt.Errorf("%s, an IPv4 address, which ip6tables refuses", strconv.Quote(host))
	}
	return nil
}

// inetAton reports whether getaddrinfo reads host as an IPv4 address, as
// inet_aton does: one to four parts joined by dots, each a number in base
// 0, such as 0x16 or 012.
func inetAton(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if _, ok := cNumber(p); !ok {
			return false
		}
	}
	return true
}

// atonAddr is the IPv4 address getaddrinfo reads host as when
// xtables_numeric_to_ipaddr reads none, as inet_aton does: one to four
// parts of base 0, the last filling the bytes the others leave, so 8443
// is 0.0.32.251 and 10.65536 is 10.1.0.0.
func atonAddr(host string) (netip.Addr, bool) {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i, p := range parts {
		n, ok := cNumber(p)
		if !ok || !atonPart(&b, i, n, i == len(parts)-1) {
			return netip.Addr{}, false
		}
	}
	return netip.AddrFrom4(b), true
}

// atonPart puts the part n at index i of an inet_aton address in b: a byte
// of its own, or for the last part the bytes from i on, and reports
// whether it fits there.
func atonPart(b *[4]byte, i int, n uint64, last bool) bool {
	if !last {
		b[i] = byte(n & 0xff)
		return n <= 255
	}
	if n>>(8*(4-i)) != 0 {
		return false
	}
	for j := 3; j >= i; j-- {
		b[j], n = byte(n&0xff), n>>8
	}
	return true
}

// cutLast cuts s around the last sep.
func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// maskBits reads a mask as parse_ipmask and parse_ip6mask read it: a count
// of bits with strtoul of base 0, or one written as an address, with a .
// for IPv4 and a : for IPv6, of contiguous leading ones. Any other mask
// iptables refuses; one of other ones errata does not read.
func maskBits(mask string, v6 bool, full int) (int, error) {
	if n, ok := parseUint(mask, uint64(full)); ok { //nolint:gosec // full is 32 or 128
		return int(n), nil //nolint:gosec // n is at most full, 128
	}
	m, ok := iptHost(mask, v6)
	if !ok || !strings.Contains(mask, map[bool]string{false: ".", true: ":"}[v6]) {
		return 0, fmt.Errorf("of the mask %s, which iptables refuses", strconv.Quote(mask))
	}
	b, ones := m.AsSlice(), 0
	for ones < full && b[ones/8]&(0x80>>(ones%8)) != 0 {
		ones++
	}
	if !allOnes(m, ones, full) {
		return 0, unreadText("the mask " + strconv.Quote(mask) + ", whose ones are not contiguous")
	}
	return ones, nil
}

// allOnes reports whether m is ones in its first n bits and zeros after.
func allOnes(m netip.Addr, n, full int) bool {
	b := m.AsSlice()
	for i := range full {
		set := b[i/8]&(0x80>>(i%8)) != 0
		if set != (i < n) {
			return false
		}
	}
	return true
}

// iptHost reads an address: for IPv4, one to four dotted parts, each a
// number of base 0 at most 255, as xtables_numeric_to_ipaddr reads them,
// the parts left out 0, so 010.0.0.1 is 8.0.0.1 and 0x16 is 22.0.0.0;
// for IPv6, one netip reads, an IPv4 address mapped into IPv6 among them,
// with no zone.
func iptHost(text string, v6 bool) (netip.Addr, bool) {
	if v6 {
		a, err := netip.ParseAddr(text)
		return a, err == nil && a.Is6() && a.Zone() == ""
	}
	parts := strings.Split(text, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i, p := range parts {
		n, ok := cNumber(p)
		if !ok || n > 255 {
			return netip.Addr{}, false
		}
		b[i] = byte(n)
	}
	return netip.AddrFrom4(b), true
}

// cNumber reads a number as strtoul of base 0 reads all of a word: hex
// after 0x or 0X, octal after a 0, else decimal.
func cNumber(p string) (uint64, bool) {
	base, digits := 10, p
	switch {
	case len(p) > 2 && (p[:2] == "0x" || p[:2] == "0X"):
		base, digits = 16, p[2:]
	case len(p) > 1 && p[0] == '0':
		base, digits = 8, p[1:]
	}
	if digits == "" || strings.ContainsAny(digits, "+-_") {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, base, 32)
	return n, err == nil
}

// iface reads -i or -o: an interface name of at most 15 bytes, a + at its
// end matching every name it starts.
func (c *command) iface(opt byte, value string, invert bool) error {
	if value == "" || len(value) > 15 {
		return fmt.Errorf("-%c %s is no interface name of 1 to 15 bytes", opt, strconv.Quote(value))
	}
	c.rec.setField(map[byte]string{'i': "iif", 'o': "oif"}[opt], negate([]string{value}, invert))
	return nil
}
