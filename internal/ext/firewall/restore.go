package firewall

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// An iptables-restore file is read as iptables-restore and
// ip6tables-restore 1.8.11 read one (iptables/xtables-restore.c): a line at
// a time, a # at the start of a line a comment, *table opening a table, a
// :chain policy line declaring a chain, COMMIT closing the table, and every
// other line in a table a command, split into arguments as
// add_param_to_argv splits it and parsed as do_parse parses a command
// line. A table opened again later in the file starts empty: without
// --noflush each *table flushes what the table held, so the earlier block's
// chains and rules are gone and its builtin chains' policies reset.

// maxRestoreLine is the longest line iptables-restore reads whole: it
// reads with fgets into 10240 bytes, so a longer line is read as two.
const maxRestoreLine = 10238

// builtinChains are the chains each table iptables-restore knows holds
// from the start, by table, in the order iptables-save prints them
// (iptables/nft.c, the builtin tables of iptables-nft).
var builtinChains = map[string][]string{
	"filter":   {"INPUT", "FORWARD", "OUTPUT"},
	"nat":      {"PREROUTING", "INPUT", "OUTPUT", "POSTROUTING"},
	"mangle":   {"PREROUTING", "INPUT", "FORWARD", "OUTPUT", "POSTROUTING"},
	"raw":      {"PREROUTING", "OUTPUT"},
	"security": {"INPUT", "FORWARD", "OUTPUT"},
}

// ipTable is one table of a restore file as its block builds it.
type ipTable struct {
	name   string
	chains []*ipChain
	lost   string // the first line errata does not read in the table, after which its chains and rules may differ from the read's
}

// knows is err, a check of what the table t holds, its chains and their
// rules, when errata knows that: no line of t it does not read came
// before, such as -X, -E, -F or a rule it cannot place. After one, the
// check settles as one errata does not model, and never refuses the file
// in the tool's name. Every check of t's state goes through it, which
// TestNoStateRefusalAfterALostTable holds.
func (t *ipTable) knows(err error) error {
	if err == nil || t.lost == "" {
		return err
	}
	return unreadText(fmt.Sprintf("the chains of the table %s after %s, which %q checks", t.name, t.lost, err.Error()))
}

// ipChain is one chain: its declaration's line, its policy as the file
// sets it ("" for a builtin chain whose policy the file leaves to the host,
// and for every other chain), and its rules in the order the kernel holds
// them.
type ipChain struct {
	name     string
	builtin  bool
	declared bool // the file declares it with a :name line
	line     int
	policy   string
	rules    []record
}

// chain is the chain of t named name, nil when t has none. A builtin
// chain is there from the table's start, at the table's line, even when
// the file never declares it.
func (t *ipTable) chain(name string) *ipChain {
	for _, c := range t.chains {
		if c.name == name {
			return c
		}
	}
	return nil
}

// restore is the state of one file's read.
type restore struct {
	file      string
	family    string
	tables    []*ipTable
	cur       *ipTable
	unchecked string // what errata does not check of the first line it leaves unchecked, which leaves every record not literal
}

// readRestore returns the records of one iptables-restore file: for each
// table, each chain's record and its rules. family is ip for
// iptables-restore and ip6 for ip6tables-restore.
func readRestore(f wire.File, family string) ([]record, error) {
	if err := restoreBytes(f); err != nil {
		return nil, err
	}
	r := &restore{file: f.Path, family: family}
	lines := strings.Split(string(f.Data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, text := range lines {
		if err := r.settle(r.line(i+1, text), i+1, text); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", f.Path, i+1, err)
		}
	}
	if r.cur != nil {
		return nil, fmt.Errorf("%s:%d: the table %s has no COMMIT, and iptables-restore loads nothing of a file that ends without one", f.Path, len(lines)+1, r.cur.name)
	}
	for _, t := range r.tables {
		if err := t.checkLoops(); err != nil && t.lost == "" {
			return nil, fmt.Errorf("%s:%w", f.Path, err)
		}
	}
	return r.records(), nil
}

// restoreBytes is checkBytes keyed by the read limit it meets: a NUL or
// a CR "limit line", a byte that is no UTF-8 "limit text".
func restoreBytes(f wire.File) error {
	err := checkBytes(f)
	switch {
	case err == nil:
		return nil
	case strings.ContainsAny(string(f.Data), "\x00\r"):
		return &keyedRefusal{key: "limit line", err: err}
	}
	return &keyedRefusal{key: "limit text", err: err}
}

// unreadText is a construct of a restore line that errata does not model,
// what naming it: settle leaves the read not literal for it, and never
// refuses it.
func unreadText(what string) error {
	return &keyedRefusal{what: what, err: errors.New(what + ", which errata does not model")}
}

// settle is the one place a restore read refuses a line, n, text: errata
// models iptables-restore's parser and the extensions it reads whole, so
// every failure of a line is a check the tool makes, but one of a
// construct errata does not model (unreadText). That leaves the read not
// literal, with a condition naming it and its line, and a rule line
// keeps its place in its chain as a record not literal, so settle returns
// nil.
func (r *restore) settle(err error, n int, text string) error {
	var ref *keyedRefusal
	if err == nil || !errors.As(err, &ref) || ref.key != "" {
		return err
	}
	if r.unchecked == "" {
		r.unchecked = fmt.Sprintf("errata does not model %s at %s:%d, so iptables-restore decides whether the file loads", ref.what, r.file, n)
	}
	if r.cur != nil && r.cur.lost == "" {
		r.cur.lost = fmt.Sprintf("%s at %s:%d", ref.what, r.file, n)
	}
	r.placeholder(n, text)
	return nil
}

// placeholder adds the rule of line n, text, that errata does not read,
// where -A or -I puts it in its chain, as a record that is not literal, so
// the chain holds as many rules as the tool's.
func (r *restore) placeholder(n int, text string) {
	text, err := dropCounters(text)
	if err != nil || r.cur == nil {
		return
	}
	args, err := splitArgs(text)
	if err != nil {
		return
	}
	op, chain, pos := commandOf(args, r.family)
	ch := r.cur.chain(chain)
	if ch == nil || op != 'A' && op != 'I' {
		return
	}
	rec := emptyRecord(r.file, n, r.family, r.cur.name, ch.name)
	rec.kind, rec.verdict, rec.notLiteral = kindRule, "continue", true
	at := len(ch.rules)
	if op == 'I' {
		at = min(len(ch.rules), max(0, pos-1))
	}
	ch.rules = slices.Insert(ch.rules, at, rec)
}

// commandOf is the command of a line, args, as errata's own parse reads it
// up to the option it fails on: -A or -I in any form getopt takes
// (-AINPUT, --append=INPUT, --app INPUT), its chain and -I's rule number.
func commandOf(args []string, family string) (byte, string, int) {
	c := &command{family: family, seen: map[string]bool{}, pos: 1, rec: emptyRecord("", 0, "", "", "")}
	if err := c.options(args); err == nil || c.op != 0 {
		return c.op, c.chain, c.pos
	}
	// The parse failed before the command: take -A or -I where it stands
	// as a word of its own, as getopt would once past the failing option.
	i := slices.IndexFunc(args, func(a string) bool { return slices.Contains([]string{"-A", "--append", "-I", "--insert"}, a) })
	if i < 0 || i+1 >= len(args) {
		return 0, "", 0
	}
	pos := 1
	if i+2 < len(args) && decimal(args[i+2]) {
		pos, _ = strconv.Atoi(args[i+2])
	}
	if args[i] == "-I" || args[i] == "--insert" {
		return 'I', args[i+1], pos
	}
	return 'A', args[i+1], pos
}

// checkLoops refuses chains that jump in a loop a builtin chain reaches,
// which the kernel refuses at COMMIT (ELOOP, "Too many links").
func (t *ipTable) checkLoops() error {
	edges := map[string][]string{}
	line := map[string]int{}
	for _, c := range t.chains {
		for _, rule := range c.rules {
			if target, ok := jumpTarget(rule.verdict); ok {
				edges[c.name] = append(edges[c.name], target)
				line[c.name] = cmp.Or(line[c.name], rule.line)
			}
		}
	}
	for _, c := range t.chains {
		if !c.builtin {
			continue
		}
		if loop := cycle(edges, c.name, map[string]int{}); loop != "" {
			return fmt.Errorf("%d: the chains of the table %s jump in a loop through %s, which the kernel refuses", line[loop], t.name, loop)
		}
	}
	return nil
}

// checkBytes refuses a file that holds a NUL or a CR. iptables-restore
// stops a line at a NUL, and reads a CR inside a line, as part of the word
// before it, where errata ends a line at it; nft reads a CRLF as no line end
// it takes.
func checkBytes(f wire.File) error {
	data := string(f.Data)
	if i := strings.IndexByte(data, 0); i >= 0 {
		return fmt.Errorf("%s:%d: a NUL byte, which the tool reads as the end of the line", f.Path, lineOf(f.Data, i))
	}
	if i := strings.IndexByte(data, '\r'); i >= 0 {
		return fmt.Errorf("%s:%d: a CR, which the tool reads inside a line where errata ends one", f.Path, lineOf(f.Data, i))
	}
	if i := invalidUTF8(data); i >= 0 {
		return fmt.Errorf("%s:%d: a byte that is no UTF-8, which the tool takes into a name and errata does not read: a record holds text", f.Path, lineOf(f.Data, i))
	}
	return nil
}

// invalidUTF8 is the offset of the first byte of data that is no part of
// valid UTF-8, or -1.
func invalidUTF8(data string) int {
	for i, r := range data {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(data[i:]); n <= 1 {
				return i
			}
		}
	}
	return -1
}

// lineOf is the line, from 1, of the byte at off, in data that holds no CR.
func lineOf(data []byte, off int) int {
	return strings.Count(string(data[:off]), "\n") + 1
}

// line reads one line, n, of the file.
func (r *restore) line(n int, text string) error {
	switch {
	case len(text) > maxRestoreLine:
		return fmt.Errorf("a line of %d bytes, which iptables-restore reads as two past %d", len(text), maxRestoreLine)
	case text == "" || text[0] == '#':
		return nil
	}
	return r.statement(n, text)
}

// statement reads a line that is no comment: COMMIT, a table, a chain or
// a command.
func (r *restore) statement(n int, text string) error {
	switch {
	case r.cur != nil && text == "COMMIT":
		r.cur = nil
		return nil
	case text[0] == '*' && r.cur == nil:
		return r.table(n, text[1:])
	case text[0] == ':' && r.cur != nil:
		return r.declare(n, text[1:])
	case r.cur != nil:
		return r.command(n, text)
	}
	return errors.New("a line outside a table, which iptables-restore fails on: open the table with *filter first")
}

// table opens the table text names at line n, with its builtin chains,
// whose policy is the host's until the file declares it. A table the file
// opened before starts empty again, as iptables-restore flushes it.
func (r *restore) table(n int, text string) error {
	name, _, _ := strings.Cut(strings.TrimLeft(text, " \t"), " ")
	name, _, _ = strings.Cut(name, "\t")
	if _, ok := builtinChains[name]; !ok {
		return fmt.Errorf("the table name %s is none iptables-restore knows: filter, nat, mangle, raw or security", strconv.Quote(name))
	}
	r.tables = slices.DeleteFunc(r.tables, func(t *ipTable) bool { return t.name == name })
	r.cur = &ipTable{name: name}
	for _, c := range builtinChains[name] {
		r.cur.chains = append(r.cur.chains, &ipChain{name: c, builtin: true, line: n})
	}
	r.tables = append(r.tables, r.cur)
	return nil
}

// declare reads a :chain policy line. A builtin chain takes ACCEPT or
// DROP, or - to keep the policy the host holds; any other chain takes any
// word, which iptables-restore ignores. A builtin chain's counters, when
// written, are [packets:bytes].
func (r *restore) declare(n int, text string) error {
	words := strings.FieldsFunc(text, func(c rune) bool { return c == ' ' || c == '\t' })
	if len(words) == 0 {
		return errors.New("a chain line with no chain name")
	}
	if err := checkChainName(words[0], r.family); err != nil {
		return err
	}
	if len(words) < 2 {
		return fmt.Errorf("the chain %s has no policy; write ACCEPT, DROP or -", words[0])
	}
	c := r.cur.chain(words[0])
	if c == nil {
		c = &ipChain{name: words[0]}
		r.cur.chains = append(r.cur.chains, c)
	}
	c.line, c.declared = n, true
	if !c.builtin {
		return nil
	}
	if len(words) > 2 && !counters(words[2]) {
		return fmt.Errorf("the counters %s of %s are not [packets:bytes]", strconv.Quote(words[2]), c.name)
	}
	return c.setPolicy(words[1], "-")
}

// setPolicy sets a builtin chain's policy from word, ACCEPT or DROP; keep,
// when it is not "", is the word that leaves the host's policy in place.
func (c *ipChain) setPolicy(word, keep string) error {
	switch {
	case word == "ACCEPT" || word == "DROP":
		c.policy = strings.ToLower(word)
	case keep != "" && word == keep:
		c.policy = ""
	default:
		return fmt.Errorf("the policy %s of %s is none iptables-restore sets: write ACCEPT or DROP", strconv.Quote(word), c.name)
	}
	return nil
}

// counters reports whether word is counters as parse_counters reads them,
// [packets:bytes] in decimal.
func counters(word string) bool {
	inner, ok := strings.CutPrefix(word, "[")
	if !ok {
		return false
	}
	inner, ok = strings.CutSuffix(inner, "]")
	p, b, colon := strings.Cut(inner, ":")
	return ok && colon && decimal(p) && decimal(b)
}

// decimal reports whether s is a run of decimal digits.
func decimal(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// maxChainName is the longest chain name iptables takes,
// XT_EXTENSION_MAXNAMELEN less its NUL.
const maxChainName = 28

// checkChainName refuses a name iptables refuses for a chain
// (assert_valid_chain_name): too long, led by - or !, or a target's name.
func checkChainName(name, family string) error {
	switch {
	case len(name) > maxChainName:
		return fmt.Errorf("the chain name %s is longer than the %d bytes iptables takes", strconv.Quote(name), maxChainName)
	case name[0] == '-' || name[0] == '!':
		return fmt.Errorf("the chain name %s starts with %c, which iptables refuses", strconv.Quote(name), name[0])
	case isTarget(name, family):
		return fmt.Errorf("the chain name %s is a target's, which iptables refuses", strconv.Quote(name))
	}
	return nil
}

// records are the file's records: for each table, each chain's record
// followed by its rules, each with its chain's hook and policy as the file
// leaves them.
func (r *restore) records() []record {
	var out []record
	for _, t := range r.tables {
		for _, c := range t.chains {
			if !c.declared && len(c.rules) == 0 {
				continue // a builtin chain the file never names says nothing
			}
			out = append(out, r.chainRecord(t, c))
			for _, rule := range c.rules {
				rule.hook, rule.policy = r.chainOf(t, c)
				rule.notLiteral = rule.notLiteral || c.builtin && c.policy == ""
				out = append(out, rule)
			}
		}
	}
	return uncheckedAll(out, r.unchecked)
}

// uncheckedAll marks every record not literal, with the condition that
// names what errata did not check, when unchecked names something: a file
// the tool refuses loads nothing, so no record of it holds unless the tool
// takes what errata could not check.
func uncheckedAll(recs []record, unchecked string) []record {
	if unchecked == "" {
		return recs
	}
	for i := range recs {
		recs[i].notLiteral, recs[i].condition = true, unchecked
	}
	return recs
}

// chainOf is the hook and policy of chain c: a builtin chain's hook is its
// name in lower case, and any other chain has neither.
func (r *restore) chainOf(_ *ipTable, c *ipChain) (string, string) {
	if !c.builtin {
		return "", ""
	}
	return strings.ToLower(c.name), c.policy
}

// chainRecord is c's record: a builtin chain's hook, policy and verdict,
// its policy, or a return for any other chain. A builtin chain whose
// policy the file leaves to the host is not literal.
func (r *restore) chainRecord(t *ipTable, c *ipChain) record {
	rec := emptyRecord(r.file, c.line, r.family, t.name, c.name)
	rec.kind = kindChain
	rec.hook, rec.policy = r.chainOf(t, c)
	rec.verdict = "return"
	if c.builtin {
		rec.verdict = c.policy
		rec.notLiteral = c.policy == ""
	}
	return rec
}

// emptyRecord is a record at file and line of a chain that matches
// everything: each list field empty.
func emptyRecord(file string, line int, family, table, chain string) record {
	return record{
		file: file, line: line, family: family, table: table, chain: chain,
		protocol: []string{}, saddr: []string{}, daddr: []string{}, sport: []string{},
		dport: []string{}, iif: []string{}, oif: []string{}, other: []string{},
	}
}

// dropCounters is a command line without the [packets:bytes] counters
// that may lead it, refusing a [ that leads no counters.
func dropCounters(text string) (string, error) {
	if text[0] != '[' {
		return text, nil
	}
	end := strings.IndexByte(text, ']')
	if end < 0 || !counters(text[:end+1]) {
		return "", errors.New("a line that starts with [ and no counters [packets:bytes], which iptables-restore refuses")
	}
	return text[end+1:], nil
}

// command reads a command line of the table: -A or -I adds a rule, -N
// declares a chain and -P sets a builtin chain's policy. A line may start
// with the rule's counters, [packets:bytes].
func (r *restore) command(n int, text string) error {
	text, err := dropCounters(text)
	if err != nil {
		return err
	}
	args, err := splitArgs(text)
	if err != nil {
		return err
	}
	c, err := parseCommand(args, r.family)
	if err != nil {
		return err
	}
	r.noteUnchecked(n, c)
	switch {
	case c.skip:
		return nil
	case c.op == 0:
		return errors.New("a line with no command, which iptables-restore refuses: write -A, -I, -N or -P")
	case c.op == 'N':
		return r.newChain(n, c)
	case c.op == 'P':
		return r.setPolicy(n, c)
	}
	return r.addRule(n, c)
}

// noteUnchecked keeps the first option of the file whose values errata
// does not check, for the condition of every record.
func (r *restore) noteUnchecked(n int, c *command) {
	if c.unchecked != "" && r.unchecked == "" {
		r.unchecked = fmt.Sprintf("iptables-restore accepts %s at %s:%d, which errata does not check", c.unchecked, r.file, n)
	}
}

// hasRuleSpec reports whether c holds anything of a rule: a match, a
// target or a field.
func (c *command) hasRuleSpec() bool {
	return c.target != "" || c.gotoTo != "" || len(c.matched) > 0 || len(c.seen) > 0 || len(c.rec.other) > 0
}

// newChain reads -N, a chain the table does not hold yet.
func (r *restore) newChain(n int, c *command) error {
	if c.hasRuleSpec() {
		return errors.New("-N with a rule's options, which iptables refuses")
	}
	if err := checkChainName(c.chain, r.family); err != nil {
		return err
	}
	if r.cur.chain(c.chain) != nil {
		return r.cur.knows(fmt.Errorf("-N %s, a chain the table already holds, which iptables refuses", c.chain))
	}
	r.cur.chains = append(r.cur.chains, &ipChain{name: c.chain, line: n, declared: true})
	return nil
}

// setPolicy reads -P, a builtin chain's policy.
func (r *restore) setPolicy(n int, c *command) error {
	if c.hasRuleSpec() {
		return errors.New("-P with a rule's options, which iptables refuses")
	}
	ch := r.cur.chain(c.chain)
	if ch == nil || !ch.builtin {
		return fmt.Errorf("-P %s, which is no builtin chain of the table %s", c.chain, r.cur.name)
	}
	if !ch.declared {
		ch.line, ch.declared = n, true
	}
	return ch.setPolicy(c.policy, "")
}

// addRule reads -A or -I: a rule of a chain the table holds, put last or
// at -I's rule number.
func (r *restore) addRule(n int, c *command) error {
	ch := r.cur.chain(c.chain)
	if ch == nil {
		return r.cur.knows(fmt.Errorf("the chain %s does not exist in the table %s, which iptables-restore refuses: declare it with :%s - first", c.chain, r.cur.name, c.chain))
	}
	if err := r.checkRule(ch, c); err != nil {
		return err
	}
	r.noteUnchecked(n, c)
	verdict, err := r.verdict(c)
	if err != nil {
		return err
	}
	rec := c.rec
	rec.file, rec.line, rec.kind, rec.verdict = r.file, n, kindRule, verdict
	rec.family, rec.table, rec.chain = r.family, r.cur.name, ch.name
	if c.op == 'I' && c.pos > len(ch.rules)+1 {
		return r.cur.knows(fmt.Errorf("-I %s %d, past the %d rules the chain holds, which iptables refuses", ch.name, c.pos, len(ch.rules)))
	}
	for _, one := range expand(rec) {
		if c.op == 'I' {
			ch.rules = slices.Insert(ch.rules, c.pos-1, one)
		} else {
			ch.rules = append(ch.rules, one)
		}
	}
	return nil
}

// expand is the rules iptables makes of rec: one for each source address
// and, within it, each destination address, as add_entry loops. -I puts
// each at the same place, so they end up in reverse.
func expand(rec record) []record {
	one := func(v []string) [][]string {
		if len(v) == 0 {
			return [][]string{{}}
		}
		var out [][]string
		for _, x := range v {
			if x == anyAddress {
				out = append(out, []string{})
			} else {
				out = append(out, []string{x})
			}
		}
		return out
	}
	var out []record
	for _, s := range one(rec.saddr) {
		for _, d := range one(rec.daddr) {
			r := rec
			r.saddr, r.daddr = s, d
			r.protocol, r.sport, r.dport, r.iif, r.oif, r.other = slices.Clone(r.protocol), slices.Clone(r.sport), slices.Clone(r.dport), slices.Clone(r.iif), slices.Clone(r.oif), slices.Clone(r.other)
			out = append(out, r)
		}
	}
	return out
}

// checkRule refuses what do_parse refuses of a rule's chain and table: an
// output interface where packets come in, an input one where they go out,
// and DROP in the nat table.
func (r *restore) checkRule(ch *ipChain, c *command) error {
	in := ch.name == "PREROUTING" || ch.name == "INPUT"
	out := ch.name == "POSTROUTING" || ch.name == "OUTPUT"
	switch {
	case in && len(c.rec.oif) > 0:
		return fmt.Errorf("-o in %s, where packets come in, which iptables refuses", ch.name)
	case out && len(c.rec.iif) > 0:
		return fmt.Errorf("-i in %s, where packets go out, which iptables refuses", ch.name)
	case r.cur.name == "nat" && c.target == "DROP":
		return errors.New("DROP in the nat table, which iptables refuses")
	}
	return checkTarget(r.cur.name, ch, c)
}

// targetPlaces are the tables, and the builtin chains of them, where the
// kernel lets a target be used (its xt_target's table and hooks).
var targetPlaces = map[string]struct {
	table  string
	chains []string
}{
	"REJECT":     {"filter", []string{"INPUT", "FORWARD", "OUTPUT"}},
	"MASQUERADE": {"nat", []string{"POSTROUTING"}},
	"SNAT":       {"nat", []string{"POSTROUTING", "INPUT"}},
	"DNAT":       {"nat", []string{"PREROUTING", "OUTPUT"}},
	"REDIRECT":   {"nat", []string{"PREROUTING", "OUTPUT"}},
}

// checkTarget refuses a target the kernel refuses where the rule puts it:
// in another table, in a builtin chain of another hook, or REJECT with
// tcp-reset on a rule that does not match tcp alone. A user chain's
// hooks are those of the chains that reach it, which errata does not
// follow: a target that works in some of its table's chains alone is
// unchecked there, and REJECT, which works in all of filter's, is not.
func checkTarget(table string, ch *ipChain, c *command) error {
	place, ok := targetPlaces[c.target]
	switch {
	case !ok:
		return nil
	case place.table != table:
		return fmt.Errorf("-j %s in the %s table, which the kernel refuses: it belongs to %s", c.target, table, place.table)
	case ch.builtin && !slices.Contains(place.chains, ch.name):
		return fmt.Errorf("-j %s in %s, which the kernel refuses: it works in %s", c.target, ch.name, strings.Join(place.chains, ", "))
	case !ch.builtin && c.target != "REJECT" && c.unchecked == "":
		c.unchecked = "-j " + c.target + " in the user chain " + ch.name + ", whose hooks errata does not follow"
	}
	return checkReset(c)
}

// checkReset refuses REJECT with tcp-reset on a rule that does not match
// tcp alone.
func checkReset(c *command) error {
	reset := slices.ContainsFunc(c.targetOpts(), func(o string) bool { return o == "tcp-reset" || o == "tcp-rst" })
	if reset && !slices.Equal(c.rec.protocol, []string{"tcp"}) {
		return errors.New("-j REJECT --reject-with tcp-reset on a rule that does not match -p tcp, which the kernel refuses")
	}
	return nil
}

// verdict is what the rule does with a packet it matches: a standard
// verdict or a target in lower case, jump or goto and a chain, or continue
// when it names none.
func (r *restore) verdict(c *command) (string, error) {
	if c.gotoTo != "" {
		ch := r.cur.chain(c.gotoTo)
		switch {
		case ch == nil:
			return "", r.cur.knows(fmt.Errorf("-g %s, which is no chain of the table %s that -g takes", c.gotoTo, r.cur.name))
		case ch.builtin:
			return "", fmt.Errorf("-g %s, which is no chain of the table %s that -g takes", c.gotoTo, r.cur.name)
		}
		return "goto " + c.gotoTo, nil
	}
	switch {
	case c.target == "":
		return "continue", nil
	case isTarget(c.target, r.family):
		return strings.ToLower(c.target), nil
	}
	ch := r.cur.chain(c.target)
	err := fmt.Errorf("-j %s, which is no target iptables 1.8.11 ships and no chain of the table %s, so iptables-restore refuses it", c.target, r.cur.name)
	switch {
	case ch == nil:
		return "", r.cur.knows(err)
	case ch.builtin:
		return "", err
	}
	return "jump " + c.target, nil
}
