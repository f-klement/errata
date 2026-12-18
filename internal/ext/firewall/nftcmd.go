package firewall

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// nRule is a rule as a read keeps it until its end: its tokens, defines
// substituted, read into records once every set's elements are known, as
// the kernel holds them after the whole file.
type nRule struct {
	toks  []tok
	file  string
	line  int
	epoch int // the command that added it
}

// verdictWords are the words that start a verdict, which no define's value
// may be: nft's grammar takes none of them as an expression.
var verdictWords = []string{"accept", "drop", "continue", "return", "jump", "goto", "queue"}

// verbs are the verbs of nft's base_cmd.
var verbs = []string{"add", "replace", "create", "insert", "delete", "get", "list", "reset", "flush", "rename", "import", "export", "monitor", "describe", "destroy"}

// cmdObjects are the objects the commands of base_cmd name, as add_cmd and
// delete_cmd take them: a word of them after a verb is a command nft's
// grammar may take.
var cmdObjects = []string{"table", "chain", "rule", "set", "map", "element", "flowtable", "counter", "quota",
	"ct", "limit", "secmark", "synproxy", "ruleset", "tables", "chains", "sets", "maps", "counters", "quotas",
	"meters", "meter", "flowtables", "limits", "secmarks", "synproxys", "hooks", "elements"}

// command reads one command, add being the verb when it names none. A verb
// and object of nft's grammar that nftModelled does not hold, such as add
// counter or delete set, is passed over to its separator, and leaves the
// read not literal.
func (r *nftRead) command() error {
	t := r.next()
	verb := "add"
	if t.kind == tWord && slices.Contains(verbs, t.text) {
		verb, t = t.text, r.next()
	}
	switch {
	case verb == "insert" && !t.is("rule"):
		return syntaxError("syntax token", t, "insert %s, which nft refuses: insert takes rule", shown(t))
	case r.unmodelledCommand(verb, t):
		return r.passCommand(verb, t)
	case verb == "flush":
		return r.flush(t)
	case verb == "delete" || verb == "destroy":
		return r.remove(t)
	}
	return r.addCommand(verb, t)
}

// passCommand passes over a command nftModelled does not hold, verb and
// its object t, forgetting a set or map it deletes, so a later create of
// it is no second declaration.
func (r *nftRead) passCommand(verb string, t tok) error {
	toks, err := r.until()
	if err != nil {
		return err
	}
	switch {
	case (verb == "delete" || verb == "destroy") && (t.is("set") || t.is("map")) && !handled(toks):
		r.forgetSet(toks)
	case !slices.Contains(readOnlyVerbs, verb) && slices.Contains(stateObjects, t.text):
		r.lose(r.commandTable(t, toks), fmt.Sprintf("the command %s %s at %s:%d", verb, t.text, t.file, t.line))
	}
	return nil
}

// byHandle reports whether the command at the read's place names its
// object by handle, and leaves the read where it stands.
func (r *nftRead) byHandle() bool {
	start := r.here()
	toks, _ := r.until()
	r.back(start)
	return handled(toks)
}

// handled reports whether toks, the words of a command, name its object
// by handle, which errata cannot tell from the files.
func handled(toks []tok) bool {
	return slices.ContainsFunc(toks, func(x tok) bool { return x.is("handle") })
}

// readOnlyVerbs are the verbs whose commands leave what the tables hold
// as it was: they print it, or reset counters and quotas, which no record
// holds.
var readOnlyVerbs = []string{"list", "get", "reset", "describe", "export", "monitor"}

// stateObjects are the objects of a command that change what the read
// checks of a table: its chains, rules, sets and elements. A command on
// another, such as add counter, leaves them as they were; delete set and
// delete map the read follows itself (forgetSet).
var stateObjects = []string{"table", "chain", "rule", "set", "map", "element", "ruleset", "tables", "chains", "sets", "maps", "elements"}

// commandTable is the table a command on the object t names in toks, its
// family, if any, and its name; nil for one that names no table, such as
// add ruleset.
func (r *nftRead) commandTable(t tok, toks []tok) *nTable {
	family := "ip"
	if len(toks) > 0 && toks[0].kind == tWord && slices.Contains(nftFamilies, toks[0].text) {
		family, toks = toks[0].text, toks[1:]
	}
	if len(toks) == 0 || toks[0].kind != tWord || t.is("ruleset") {
		return nil
	}
	return r.table(family, toks[0].text)
}

// unmodelledCommand reports whether verb and its object t are a command
// of nft's grammar that nftModelled does not hold, noting it if so.
func (r *nftRead) unmodelledCommand(verb string, t tok) bool {
	return t.kind == tWord && slices.Contains(cmdObjects, t.text) && !r.modelled(t, "command "+verb+" "+t.text)
}

// forgetSet drops the set or map that toks, the words of a delete or
// destroy of it, name from the read's state: errata does not model the
// command, so the read is not literal already, and a create of the set
// after it is nft's to judge.
func (r *nftRead) forgetSet(toks []tok) {
	family := "ip"
	if len(toks) > 0 && toks[0].kind == tWord && slices.Contains(nftFamilies, toks[0].text) {
		family, toks = toks[0].text, toks[1:]
	}
	if len(toks) >= 2 {
		delete(r.table(family, toks[0].text).sets, toks[1].text)
	}
}

// addCommand reads what add, create or insert adds, named by t.
func (r *nftRead) addCommand(verb string, t tok) error {
	switch {
	case t.is("table"):
		return r.tableCmd(verb == "create")
	case t.is("chain"):
		return r.chainCmd(verb == "create")
	case t.is("rule"):
		return r.ruleCmd(verb == "insert")
	case t.is("set") || t.is("map"):
		return r.setCmd(t.is("map"), verb == "create")
	case t.is("element"):
		return r.elementCmd()
	}
	return unread(t, "the command "+verb+" "+shown(t))
}

// tableSpec reads a table's family, ip when left out, and name.
func (r *nftRead) tableSpec() (string, tok, error) {
	family := "ip"
	if t := r.peek(); t.kind == tWord && slices.Contains(nftFamilies, t.text) {
		family = r.next().text
	}
	name, err := r.identifier("a table's name")
	return family, name, err
}

// table is the table family name of the read, made when it holds none.
func (r *nftRead) table(family, name string) *nTable {
	for _, t := range r.tables {
		if t.family == family && t.name == name {
			return t
		}
	}
	t := &nTable{family: family, name: name, sets: map[string]*nSet{}}
	r.tables = append(r.tables, t)
	return t
}

// chain is the chain name of t, made at name's place when t holds none:
// known when the file declares it, as a block or add chain does, and then
// at its declaration's place and in the command epoch.
func (t *nTable) chain(name tok, known bool, epoch int) *nChain {
	c := t.find(name.text)
	if c == nil {
		c = &nChain{name: name.text, file: name.file, line: name.line, family: t.family}
		t.chains = append(t.chains, c)
	}
	if known && !c.known {
		c.known, c.file, c.line, c.knownAt = true, name.file, name.line, epoch
	}
	return c
}

// find is the chain name of t, nil when t holds none.
func (t *nTable) find(name string) *nChain {
	for _, c := range t.chains {
		if c.name == name {
			return c
		}
	}
	return nil
}

// regular reports whether t declares the chain name with no hook: nft
// refuses to give it one afterwards.
func (t *nTable) regular(name string) bool {
	c := t.find(name)
	return c != nil && c.known && !c.base
}

// tableCmd reads table, with or without its block. create refuses a table
// the read declares, and one the host may hold leaves the read unresolved,
// as nft refuses it then.
func (r *nftRead) tableCmd(create bool) error {
	family, name, err := r.tableSpec()
	if err != nil {
		return err
	}
	t := r.table(family, name.text)
	r.inTable = t
	switch {
	case create && t.declared && r.knows(t):
		return fail(name, "create table %s %s, which the files declare before, so nft refuses it: it exists", family, name.text)
	case create:
		r.unresolved = r.unresolved || !r.flushed
	}
	t.declared = true
	if r.peek().is("{") {
		return r.tableBlock(t)
	}
	return nil
}

// tableBlock reads a table's block: chains, sets, maps and the objects
// that hold no rule, each with the separator nft wants after it.
func (r *nftRead) tableBlock(t *nTable) error {
	r.next()
	r.scopes = append(r.scopes, map[string][]tok{})
	defer func() { r.scopes = r.scopes[:len(r.scopes)-1] }()
	t.commented = false
	return r.block(tableKey, func() error {
		if err := r.tableMember(t); err != nil {
			return err
		}
		return r.separator(false)
	})
}

// block reads the members of a block up to its }: member reads each, as
// the construct keyOf names by its first token, and the separators and the
// defines, includes and other commands any block takes are read here. A
// member errata does not model is passed over (recovering).
func (r *nftRead) block(keyOf func(tok) string, member func() error) error {
	for {
		m := r.peek()
		switch {
		case m.kind < 0:
			return syntaxError("syntax brace", m, "a block with no closing }, which nft refuses")
		case m.is("}"):
			r.next()
			return nil
		case m.sep():
			r.next()
		case r.common(m):
			if err := r.commonBlock(); err != nil {
				return err
			}
		default:
			if err := r.recovering(keyOf(m), false, member); err != nil {
				return err
			}
		}
	}
}

// tableKey, chainKey and setKey are the constructs a member of a table's,
// a chain's and a set's block reads, by its first token: the keys of
// nftModelled, or of a member it does not hold.
func tableKey(m tok) string { return "table " + m.text }

func chainKey(m tok) string {
	if m.kind == tWord && slices.Contains([]string{"type", "policy", "comment", "flags", "devices"}, m.text) {
		return "chain " + m.text
	}
	return "chain rule"
}

func setKey(m tok) string { return "set " + m.text }

// commandKey is the construct the command at the read's place names: its
// verb, add when it names none, and its object.
func (r *nftRead) commandKey() string {
	s := r.stack[len(r.stack)-1]
	t, n := s.toks[s.pos], eof
	if s.pos+1 < len(s.toks) {
		n = s.toks[s.pos+1]
	}
	if t.kind == tWord && slices.Contains(verbs, t.text) {
		return "command " + t.text + " " + n.text
	}
	return "command add " + t.text
}

// objects are the table members that hold no rule and no element errata
// reads: their blocks are passed over whole.
var objects = []string{"flowtable", "counter", "quota", "limit", "secmark", "synproxy"}

// tableMember reads one member of a table's block.
func (r *nftRead) tableMember(t *nTable) error {
	m := r.next()
	switch {
	case m.is("chain") || m.is("set") || m.is("map"):
		return r.namedMember(t, m)
	case m.is("flags"):
		return r.tableFlags(m)
	case m.is("comment"):
		return r.comment(m, &t.commented)
	case m.is("ct"):
		return r.ctObject()
	case m.kind == tWord && slices.Contains(objects, m.text):
		return r.object(m.text)
	}
	return unread(m, shown(m)+" in a table's block")
}

// tableFlagNames are the flags a table takes (table_flags_name, rule.c);
// parse_table_flag refuses any other word.
var tableFlagNames = []string{"dormant", "owner", "persist"}

// tableFlags reads a table's flags after m, refusing a word nft does not
// take as one. nftModelled holds none of them: a dormant table registers
// no hook, so its base chains filter nothing; an owner table goes when nft
// exits; and kernels before 6.9 refuse persist. So each leaves the read
// not literal: the kernel's checks of a flag across the table's commands
// (nf_tables_updtable) decide whether the load passes at all.
func (r *nftRead) tableFlags(m tok) error {
	toks, err := r.until()
	if err != nil {
		return err
	}
	for i, t := range toks {
		if err := r.tableFlag(i, t); err != nil {
			return err
		}
	}
	if len(toks)%2 == 0 {
		return syntaxError("syntax flags", m, "flags with no flag after it, which nft refuses")
	}
	return nil
}

// tableFlag reads t, the token at i of a table's flags: a flag at an even
// i, which it notes, and a comma at an odd one.
func (r *nftRead) tableFlag(i int, t tok) error {
	switch {
	case i%2 == 1 && t.is(","):
	case i%2 == 0 && t.kind == tWord && slices.Contains(tableFlagNames, t.text):
		r.modelled(t, "table flags "+t.text)
	default:
		return syntaxError("syntax flags", t, "%s in a table's flags, which nft refuses: it takes %s", shown(t), strings.Join(tableFlagNames, ", "))
	}
	return nil
}

// comment reads the string after comment, m, refusing one nft refuses
// (checkCommentValue), a second string, and a second comment of the
// declaration, which nft takes once; commented is whether one came
// before.
func (r *nftRead) comment(m tok, commented *bool) error {
	toks, err := r.until()
	if err != nil {
		return err
	}
	return commentOnce(m, toks, commented)
}

// commentOnce checks a declaration's comment, m and the tokens after it,
// and that the declaration gave none before, as commented says.
func commentOnce(m tok, toks []tok, commented *bool) error {
	if *commented {
		return fail(m, "a second comment of one declaration, which nft refuses: it takes one")
	}
	*commented = true
	if len(toks) > 1 {
		return fail(toks[1], "%s after the comment's string, which nft refuses", shown(toks[1]))
	}
	return checkCommentValue(m, firstOr(toks), len(toks) > 0)
}

// firstOr is the first of toks, or eof for none.
func firstOr(toks []tok) tok {
	if len(toks) == 0 {
		return eof
	}
	return toks[0]
}

// ctObjects are the ct objects a table's block takes.
var ctObjects = []string{"helper", "timeout", "expectation"}

// ctObject reads a ct helper, timeout or expectation of a table's block.
func (r *nftRead) ctObject() error {
	kind := r.next()
	if kind.kind != tWord || !slices.Contains(ctObjects, kind.text) {
		return syntaxError("syntax token", kind, "ct %s in a table's block, which nft refuses", shown(kind))
	}
	return r.object("ct " + kind.text)
}

// namedMember reads a chain, set or map of a table's block, m naming
// which, with its name and block.
func (r *nftRead) namedMember(t *nTable, m tok) error {
	name, err := r.identifier("the name of a " + m.text)
	if err != nil {
		return err
	}
	if m.is("chain") {
		regular := t.regular(name.text)
		return r.chainBlock(t.chain(name, true, r.epoch), regular)
	}
	return r.setBlock(t, name, m.is("map"))
}

// object passes over the name and block of an object of kind. errata
// checks a counter's block, empty or packets n bytes n; any other block it
// does not check, as nft and the kernel check its values and resolve some
// against the host (a flowtable's devices, a ct helper's module, a
// secmark's context), so every record of the read is not literal.
func (r *nftRead) object(kind string) error {
	name, err := r.identifier("the object's name")
	if err != nil {
		return err
	}
	body, err := r.objectBody()
	if err != nil {
		return err
	}
	if kind != "counter" || !counterBody(body) {
		r.leaveUnchecked(name, "the "+kind+" "+name.text)
	}
	return nil
}

// objectBody reads an object's block, { to its }, and returns its tokens
// but its separators.
func (r *nftRead) objectBody() ([]tok, error) {
	if err := r.expect("{"); err != nil {
		return nil, err
	}
	var body []tok
	depth := 1
	for depth > 0 {
		t := r.next()
		switch {
		case t.kind < 0:
			return nil, fail(t, "a block with no closing }, which nft refuses")
		case t.is("{"):
			depth++
		case t.is("}"):
			depth--
		}
		if depth > 0 && !t.sep() {
			body = append(body, t)
		}
	}
	return body, nil
}

// counterBody reports whether body is a counter's that nft takes: none, or
// packets and bytes, each with a number.
func counterBody(body []tok) bool {
	if len(body) == 0 {
		return true
	}
	if len(body) != 4 || !body[0].is("packets") || !body[2].is("bytes") {
		return false
	}
	_, pok := nftNumber(body[1].text)
	_, bok := nftNumber(body[3].text)
	return pok && bok && body[1].kind == tWord && body[3].kind == tWord
}

// chainBlock reads a chain's block: its type, hook and priority, its
// policy, and its rules, each with the separator nft wants after it.
// regular is whether the files declared the chain before with no hook,
// which nft refuses to give one now.
func (r *nftRead) chainBlock(c *nChain, regular bool) error {
	if err := r.expect("{"); err != nil {
		return err
	}
	r.scopes = append(r.scopes, map[string][]tok{})
	defer func() { r.scopes = r.scopes[:len(r.scopes)-1] }()
	c.policyHere, c.commented = false, false
	if err := r.block(chainKey, func() error { return r.chainMember(c) }); err != nil {
		return err
	}
	if regular && c.base {
		return fmt.Errorf("%s:%d: the chain %s, declared before with no hook, declared again with one, which nft refuses", c.file, c.line, c.name)
	}
	return checkPolicy(c)
}

// checkPolicy refuses a policy on a chain that is no base chain, naming
// the policy's place, as nft does.
func checkPolicy(c *nChain) error {
	if c.policySet && !c.base {
		return fail(c.policyAt, "the chain %s sets a policy and no hook, which nft refuses: only a base chain has a policy", c.name)
	}
	return nil
}

// chainMember reads one member of a chain's block and its separator.
func (r *nftRead) chainMember(c *nChain) error {
	m := r.peek()
	switch {
	case m.is("type"):
		r.next()
		return r.hookSpec(c)
	case m.is("policy"):
		r.next()
		return r.policySpec(c, m)
	case m.is("comment"):
		r.next()
		if err := r.comment(m, &c.commented); err != nil {
			return err
		}
		return r.separator(false)
	case m.is("flags"):
		r.next()
		return r.chainFlags(m)
	case m.is("devices"):
		r.next()
		return r.passMember(m)
	}
	toks, err := r.until()
	if err != nil {
		return err
	}
	if len(toks) > 0 {
		c.rules = append(c.rules, nRule{toks: toks, file: m.file, line: m.line, epoch: r.epoch})
	}
	return r.separator(false)
}

// hookSpec reads type T hook H [device D] priority P after type. A chain
// declared again keeps its type and hook, as nft refuses another.
func (r *nftRead) hookSpec(c *nChain) error {
	typ, hook, err := r.typeAndHook()
	if err != nil {
		return err
	}
	rest, err := r.until()
	if err != nil {
		return err
	}
	if err := c.setHook(typ, hook, rest); err != nil {
		return err
	}
	if i := slices.IndexFunc(rest, func(t tok) bool { return t.is("priority") }); i > 0 {
		r.consult("chain " + rest[0].text)
		r.devices(rest[1:i])
	}
	return r.separator(false)
}

// passMember passes over the devices of a chain after devices, m, and
// its separator, noting the devices.
func (r *nftRead) passMember(m tok) error {
	toks, err := r.until()
	if err != nil {
		return err
	}
	if r.modelled(m, "chain devices") {
		r.devices(toks)
	}
	return r.separator(false)
}

// chainFlags reads flags offload after flags, m, which flags_spec alone
// takes, and nftModelled does not hold: the kernel wants a device that
// offloads.
func (r *nftRead) chainFlags(m tok) error {
	toks, err := r.until()
	if err != nil {
		return err
	}
	if len(toks) != 1 || !toks[0].is("offload") {
		return syntaxError("syntax flags", m, "chain flags other than offload, which nft refuses")
	}
	r.modelled(toks[0], "chain flags offload")
	return r.separator(false)
}

// devices notes the read as the host's when a base chain names a device
// other than lo, which every network namespace holds: the kernel looks the
// device up when nft loads the chain, and refuses one the host lacks
// (nft_chain_parse_netdev, Linux 6.12), so a chain on wg0 fails at boot
// when nft loads before wg0 exists.
func (r *nftRead) devices(toks []tok) {
	for _, t := range toks {
		if (t.kind == tWord || t.kind == tString || t.kind == tVar) && t.text != "lo" {
			r.hostDecides(t, "the device "+tokText(t))
			return
		}
	}
}

// hostDecides notes the read as the host's at t, naming what nft or the
// kernel resolves against the host when nft loads the file: every record of
// the file is then not literal.
func (r *nftRead) hostDecides(t tok, what string) {
	if r.unchecked == "" {
		r.unchecked = fmt.Sprintf("nft loads %s at %s:%d only where the host holds it", what, t.file, t.line)
	}
}

// leaveUnchecked notes the read unchecked at t, naming what errata does not
// check: every record of the file nft -f loads is then not literal.
func (r *nftRead) leaveUnchecked(t tok, what string) {
	if r.unchecked == "" {
		r.unchecked = fmt.Sprintf("nft accepts %s at %s:%d, which errata does not check", what, t.file, t.line)
	}
}

// setHook makes c a base chain of typ on hook, rest the words after the
// hook, after checking them, and refuses another type, hook or priority
// than an earlier declaration gave it.
func (c *nChain) setHook(typ, hook tok, rest []tok) error {
	if err := checkPriority(hook, rest); err != nil {
		return err
	}
	if err := checkChainType(c.family, typ, hook, rest); err != nil {
		return err
	}
	prio, known, err := priority(c.family, hook, rest)
	if err != nil {
		return err
	}
	if typ.is("nat") && known && prio <= natPriorityMin {
		return fail(typ, "a chain of type nat at the priority %d, which the kernel refuses: nat wants one past %d", prio, natPriorityMin)
	}
	if err := c.sameDeclaration(typ, hook, prio, known); err != nil {
		return err
	}
	c.base, c.typ, c.hook = true, typ.text, hook.text
	c.prio, c.prioKnown = prio, known
	return nil
}

// sameDeclaration refuses a base chain declared again with another type,
// hook or priority, of which known says whether errata read it.
func (c *nChain) sameDeclaration(typ, hook tok, prio int64, known bool) error {
	switch {
	case !c.base:
		return nil
	case c.typ != typ.text || c.hook != hook.text:
		return fail(typ, "the chain %s declared again with another type or hook, which nft refuses", c.name)
	case known && c.prioKnown && prio != c.prio:
		return fail(typ, "the chain %s declared again with another priority, which nft refuses", c.name)
	}
	return nil
}

// natPriorityMin is NF_IP_PRI_CONNTRACK: nft_chain_parse_hook (Linux
// 6.12) refuses a chain of type nat at that priority or below, as it would
// run before conntrack.
const natPriorityMin = -200

// typeHooks are the hooks each type of chain takes in each family (measured with nft 1.1.3: route takes
// output alone, nat no forward, and a device only ingress and egress).
var typeHooks = map[string]map[string][]string{
	"filter": {
		"ip": {"prerouting", "input", "forward", "output", "postrouting"}, "ip6": {"prerouting", "input", "forward", "output", "postrouting"},
		"inet": {"prerouting", "input", "forward", "output", "postrouting", "ingress"}, "arp": {"input", "output"},
		"bridge": {"prerouting", "input", "forward", "output", "postrouting"}, "netdev": {"ingress", "egress"},
	},
	"nat":   {"ip": {"prerouting", "input", "output", "postrouting"}, "ip6": {"prerouting", "input", "output", "postrouting"}, "inet": {"prerouting", "input", "output", "postrouting"}},
	"route": {"ip": {"output"}, "ip6": {"output"}, "inet": {"output"}},
}

// checkChainType refuses a base chain whose type the family does not take
// with its hook, and a device on a hook that takes none.
func checkChainType(family string, typ, hook tok, rest []tok) error {
	if !slices.Contains(typeHooks[typ.text][family], hook.text) {
		return fail(typ, "a chain of type %s on the hook %s in the family %s, which nft refuses", typ.text, hook.text, family)
	}
	if (rest[0].is("device") || rest[0].is("devices")) && hook.text != "ingress" && hook.text != "egress" {
		return fail(rest[0], "a device on the hook %s, which nft refuses: only ingress and egress take one", hook.text)
	}
	return nil
}

// stdPriorities are the named priorities and their values, those of the
// family bridge apart (std_prios and bridge_std_prios).
var stdPriorities = map[bool]map[string]int64{
	false: {"raw": -300, "mangle": -150, "dstnat": -100, "filter": 0, "security": 50, "srcnat": 100},
	true:  {"dstnat": -300, "filter": -200, "out": 100, "srcnat": 300},
}

// stdPriorityFits reports whether nft takes the named priority name in the
// family on the hook (std_prio_family_hook_compat).
func stdPriorityFits(name, family, hook string) bool {
	switch family {
	case "bridge":
		h, ok := bridgePriorityHooks[name]
		return ok && (h == "" || h == hook)
	case "arp", "netdev":
		return name == "filter"
	}
	hooks, ok := ipPriorityHooks[name]
	return ok && (hooks == nil || slices.Contains(hooks, hook))
}

// bridgePriorityHooks are the hooks of the family bridge each named
// priority fits, "" for any.
var bridgePriorityHooks = map[string]string{"filter": "", "dstnat": "prerouting", "out": "output", "srcnat": "postrouting"}

// ipPriorityHooks are the hooks of the families ip, ip6 and inet each
// named priority fits, nil for any.
var ipPriorityHooks = map[string][]string{
	"raw": nil, "mangle": nil, "filter": nil, "security": nil,
	"dstnat": {"prerouting", "output"}, "srcnat": {"input", "postrouting"},
}

// priority is the value of a hook spec's priority, a number, a name, or a
// name and + or - and a number, cut to the 32 bits the kernel keeps;
// known is false for one errata does not read, such as a define it could
// not resolve. A name nft does not take on the hook is refused.
func priority(family string, hook tok, rest []tok) (int64, bool, error) {
	i := slices.IndexFunc(rest, func(t tok) bool { return t.is("priority") })
	v, err := priorityWords(rest[i+1:])
	if err != nil {
		return 0, false, err
	}
	if n, ok := plainPriority(v); ok || v[0].kind != tWord || v[0].unresolved {
		return n, ok, nil
	}
	base, named := stdPriorities[family == "bridge"][v[0].text]
	if !named || !stdPriorityFits(v[0].text, family, hook.text) {
		return 0, false, fail(v[0], "the priority %s, which nft refuses on the hook %s in the family %s", shown(v[0]), hook.text, family)
	}
	if len(v) == 1 {
		return base, true, nil
	}
	return offsetPriority(base, v)
}

// priorityWords are the words of a priority, v, as nft reads them:
// prio_spec takes a number, a name, a name with + or - and a number, or a
// define alone, and a define's string unquoted (measured with nft 1.1.3:
// define P = "-300" is the priority -300). A string written there and a
// define with an offset after it are syntax errors, which it refuses.
func priorityWords(v []tok) ([]tok, error) {
	defined := 0
	for defined < len(v) && v[defined].defined {
		defined++
	}
	switch {
	case defined == 0 && v[0].kind == tString:
		return nil, fail(v[0], "the priority %s in quotes, which nft refuses: write a number or a name", shown(v[0]))
	case defined > 0 && defined < len(v):
		return nil, fail(v[defined], "%s after a define's priority, which nft refuses: it takes a define alone", shown(v[defined]))
	case v[0].kind == tString && !v[0].unresolved:
		v = slices.Clone(v)
		v[0].kind = tWord
	}
	return v, nil
}

// plainPriority is the value of a priority given as a number alone, cut
// to the 32 bits the kernel keeps.
func plainPriority(v []tok) (int64, bool) {
	n, ok := signedNumber(v[0].text)
	if !ok || len(v) != 1 || v[0].kind != tWord {
		return 0, false
	}
	return int64(int32(n)), true //nolint:gosec // the kernel keeps 32 bits of it
}

// offsetPriority is the value of a named priority, base, with + or - and a
// number after it, v the words from the name on.
func offsetPriority(base int64, v []tok) (int64, bool, error) {
	off, ok := nftNumber(v[2].text)
	switch {
	case !v[1].is("+") && !v[1].is("-") || !digitLed(v[2]):
		return 0, false, fail(v[1], "the priority %s %s %s, which nft refuses: write a name, + or - and a number", v[0].text, v[1].text, v[2].text)
	case !ok:
		return 0, false, nil
	case v[1].is("-"):
		return int64(int32(base - int64(off))), true, nil //nolint:gosec // the kernel keeps 32 bits of it
	}
	return int64(int32(base + int64(off))), true, nil //nolint:gosec // the kernel keeps 32 bits of it
}

// signedNumber reads a number with a - before it if any, as nftNumber
// reads one.
func signedNumber(s string) (int64, bool) {
	neg := strings.HasPrefix(s, "-")
	n, ok := nftNumber(strings.TrimPrefix(s, "-"))
	if !ok || n > 1<<62 {
		return 0, false
	}
	if neg {
		return -int64(n), true
	}
	return int64(n), true
}

// typeAndHook reads a chain's type, hook and the hook's name.
func (r *nftRead) typeAndHook() (tok, tok, error) {
	typ := r.next()
	if typ.kind != tWord || !slices.Contains(chainTypes, typ.text) {
		return tok{}, tok{}, fail(typ, "the chain type %s, which nft does not know: filter, nat or route", shown(typ))
	}
	if err := r.expect("hook"); err != nil {
		return tok{}, tok{}, err
	}
	hook := r.next()
	if hook.kind != tWord || !slices.Contains(chainHooks, hook.text) {
		return tok{}, tok{}, fail(hook, "the hook %s, which nft does not know", shown(hook))
	}
	return typ, hook, nil
}

// checkPriority refuses a hook spec's rest that holds no priority: a
// device and then priority and its value, a number, a name or a name with
// + or - and a number.
func checkPriority(at tok, rest []tok) error {
	i := slices.IndexFunc(rest, func(t tok) bool { return t.is("priority") })
	if i < 0 || i == len(rest)-1 {
		return fail(at, "a hook with no priority, which nft refuses")
	}
	if i > 0 && !rest[0].is("device") && !rest[0].is("devices") {
		return fail(rest[0], "%s between the hook and its priority, which nft refuses", shown(rest[0]))
	}
	if err := danglingOffset(rest); err != nil {
		return err
	}
	if n := len(rest) - i - 1; n != 1 && n != 3 {
		return unread(rest[i], "a priority of other than a number, a name or a name + a number")
	}
	return nil
}

// danglingOffset refuses a priority that ends in + or -, a syntax error
// nft reports for every priority of that shape.
func danglingOffset(rest []tok) error {
	if last := rest[len(rest)-1]; last.is("+") || last.is("-") {
		return syntaxError("syntax token", last, "%s with no number after it in a priority, which nft refuses", last.text)
	}
	return nil
}

// policySpec reads policy accept or drop, or a define, after policy. A
// define errata cannot resolve leaves the chain's record not literal. One
// declaration sets the policy once; a later one sets it again, as nft
// does.
func (r *nftRead) policySpec(c *nChain, at tok) error {
	if c.policyHere {
		return fail(at, "the policy of %s set twice in one declaration, which nft refuses", c.name)
	}
	t := r.next()
	toks, err := r.substitute(t)
	if err != nil {
		return err
	}
	if len(toks) != 1 {
		return fail(t, "the policy %s, which nft refuses: write accept or drop", shown(t))
	}
	switch v := toks[0]; {
	case v.unresolved:
		c.policy, c.policyNotLt = "$"+v.text, true
	case v.kind != tVar && (v.text == "accept" || v.text == "drop"):
		c.policy = v.text
	default:
		return fail(t, "the policy %s, which nft refuses: write accept or drop", shown(t))
	}
	c.policySet, c.policyHere, c.policyAt = true, true, at
	return r.separator(false)
}

// chainSpec reads a chain's family, table and name.
func (r *nftRead) chainSpec() (*nTable, tok, error) {
	family, name, err := r.tableSpec()
	if err != nil {
		return nil, tok{}, err
	}
	chain, err := r.identifier("a chain's name")
	return r.table(family, name.text), chain, err
}

// chainCmd reads chain, with or without its block. create refuses a
// chain the read declares, and one the host may hold leaves the read
// unresolved, as nft refuses it then.
func (r *nftRead) chainCmd(create bool) error {
	t, name, err := r.chainSpec()
	if err != nil {
		return err
	}
	r.inTable = t
	if err := r.needTable(t, name); err != nil {
		return err
	}
	regular := t.regular(name.text)
	if create && r.declared(t, name.text) {
		return fail(name, "create chain %s, which the files declare before, so nft refuses it: it exists", name.text)
	}
	r.unresolved = r.unresolved || create && !r.flushed
	c := t.chain(name, true, r.epoch)
	if r.peek().is("{") {
		return r.chainBlock(c, regular)
	}
	return nil
}

// declared reports whether a command before declared the chain name of
// t, as far as the read knows what t holds (knows).
func (r *nftRead) declared(t *nTable, name string) bool {
	old := t.find(name)
	return old != nil && old.known && r.knows(t)
}

// ruleCmd reads add rule or insert rule: a rule at the end of its chain,
// or at its start. A rule placed by position, handle or index is refused,
// as errata cannot tell the rules a handle names.
func (r *nftRead) ruleCmd(insert bool) error {
	t, name, err := r.chainSpec()
	if err != nil {
		return err
	}
	r.inTable = t
	if err := r.needChain(t, name); err != nil {
		return err
	}
	if p := r.peek(); p.is("position") || p.is("handle") || p.is("index") {
		return unread(p, "a rule placed by "+p.text)
	}
	at := r.peek()
	toks, err := r.until()
	if err != nil {
		return err
	}
	if len(toks) == 0 {
		return fail(at, "a rule with no statement, which nft refuses")
	}
	c := t.chain(name, false, r.epoch)
	rule := nRule{toks: toks, file: at.file, line: at.line, epoch: r.epoch}
	if insert {
		c.rules = slices.Insert(c.rules, 0, rule)
	} else {
		c.rules = append(c.rules, rule)
	}
	return nil
}

// needChain refuses, or leaves the read unresolved, as missing does, a
// rule added to a chain of t that no command before it declared.
func (r *nftRead) needChain(t *nTable, name tok) error {
	if c := t.find(name.text); c != nil && c.known {
		return nil
	}
	return r.missing(t, name, "add rule to the chain "+name.text+", which the table does not hold yet")
}

// setCmd reads add set or add map and its block. create refuses a set
// the read declares, and one the host may hold leaves the read
// unresolved, as nft refuses it then.
func (r *nftRead) setCmd(isMap, create bool) error {
	family, table, err := r.tableSpec()
	if err != nil {
		return err
	}
	name, err := r.identifier("a set's name")
	if err != nil {
		return err
	}
	t := r.table(family, table.text)
	r.inTable = t
	if err := r.needTable(t, name); err != nil {
		return err
	}
	if create && t.sets[name.text] != nil && r.knows(t) {
		return fail(name, "create %s %s, which the files declare before, so nft refuses it: it exists", map[bool]string{false: "set", true: "map"}[isMap], name.text)
	}
	r.unresolved = r.unresolved || create && !r.flushed
	return r.setBlock(t, name, isMap)
}

// needTable refuses, or leaves the read unresolved, as missing does, a
// command into the table t when no command before it declared the table:
// nft refuses add chain or add set into a table that does not exist.
func (r *nftRead) needTable(t *nTable, at tok) error {
	if t.declared {
		return nil
	}
	return r.missing(t, at, fmt.Sprintf("%s into the table %s %s, which no command before it declares", shown(at), t.family, t.name))
}

// missing refuses what names a table, a chain or a set that does not
// exist when it comes in, once the read holds the whole ruleset, and
// leaves the read unresolved before, as the host may hold it.
func (r *nftRead) missing(t *nTable, at tok, what string) error {
	if r.whole(t) {
		return fail(at, "%s, which nft refuses: it does not exist", what)
	}
	r.unresolved = true
	return nil
}

// setBlock reads a set's block: its elements, and the flags and timeout
// that let the kernel change them. A map's elements are not read.
func (r *nftRead) setBlock(t *nTable, name tok, isMap bool) error {
	s := t.sets[name.text]
	if s == nil {
		s = &nSet{knownAt: r.epoch, at: name}
		t.sets[name.text] = s
	}
	s.isMap = s.isMap || isMap
	if err := r.expect("{"); err != nil {
		return err
	}
	s.here = setDecl{}
	if err := r.block(setKey, func() error { return r.setMember(s) }); err != nil {
		return err
	}
	if s.here.autoMerge && !s.here.interval {
		return refuse("set auto-merge", s.here.autoMergeAt, "auto-merge in a set with no flags interval, which nft refuses: it merges intervals alone")
	}
	return checkElements(name, s, r.knows(t))
}

// setMember reads one member of a set's block: its elements, or its type,
// flags and the like, which take no define.
func (r *nftRead) setMember(s *nSet) error {
	m := r.next()
	switch {
	case m.is("elements"):
		if err := r.expect("="); err != nil {
			return err
		}
		return r.elements(s)
	case m.is("auto-merge") && s.isMap:
		return fail(m, "auto-merge in a map's block, which nft refuses: it takes it only in a set's")
	case m.is("auto-merge"):
		// nft's grammar wants no separator after it.
		s.autoMerge, s.here.autoMerge, s.here.autoMergeAt = true, true, m
		return nil
	}
	return r.setValueMember(s, m)
}

// setValueMember reads a member m of a set's block that takes values up to
// its separator: a stateful statement, or its type, flags and the like.
func (r *nftRead) setValueMember(s *nSet, m tok) error {
	rest, err := r.until()
	if err != nil {
		return err
	}
	if m.kind == tWord && slices.Contains(statefulWords, m.text) {
		r.statefulMember(m, rest)
		return r.separator(false)
	}
	if m.is("comment") {
		if err := commentOnce(m, rest, &s.here.comment); err != nil {
			return err
		}
		return r.separator(false)
	}
	if err := checkSetMember(m, rest, s.isMap); err != nil {
		return err
	}
	r.modelled(m, "set "+m.text)
	s.member(m, rest)
	return r.separator(false)
}

// statefulWords are the words that start a stateful_stmt, which a set's
// block takes for its elements.
var statefulWords = []string{"counter", "limit", "quota", "connlimit", "last"}

// statefulMember notes a stateful statement of a set's block, m and rest,
// unchecked, but a bare counter, which nftModelled holds.
func (r *nftRead) statefulMember(m tok, rest []tok) {
	if m.is("counter") && len(rest) == 0 {
		r.modelled(m, "set counter")
		return
	}
	r.leaveUnchecked(m, "the statement "+m.text+" of a set")
}

// member keeps what a member of a set's block says of the set: its type,
// whether it holds intervals and merges them, and whether the kernel may
// change its elements.
func (s *nSet) member(m tok, rest []tok) {
	has := func(w string) bool { return slices.ContainsFunc(rest, func(t tok) bool { return t.is(w) }) }
	switch {
	case m.is("type"):
		s.typ = tokensText(rest)
	case m.is("typeof"):
		s.typ = typeofTypes[tokensText(rest)]
	case m.is("flags"):
		s.interval = s.interval || has("interval")
		s.here.interval = s.here.interval || has("interval")
		s.dynamic = s.dynamic || has("dynamic") || has("timeout")
	case m.is("timeout"):
		s.dynamic = true
	}
}

// tokensText is toks' texts joined by blanks.
func tokensText(toks []tok) string {
	texts := make([]string, len(toks))
	for i, t := range toks {
		texts[i] = t.text
	}
	return strings.Join(texts, " ")
}

// typeofTypes are the types nft gives a set declared by typeof and the
// expression of a field errata reads.
var typeofTypes = func() map[string]string {
	m := map[string]string{"ip saddr": "ipv4_addr", "ip daddr": "ipv4_addr", "ip6 saddr": "ipv6_addr", "ip6 daddr": "ipv6_addr",
		"ip protocol": "inet_proto", "ip6 nexthdr": "inet_proto", "meta l4proto": "inet_proto"}
	for _, h := range portHeaders {
		m[h+" sport"], m[h+" dport"] = "inet_service", "inet_service"
	}
	for _, f := range ifaceFields {
		m[f], m["meta "+f] = ifaceType(f), ifaceType(f)
	}
	return m
}()

// ifaceType is the type of an interface match: a name or an index.
func ifaceType(field string) string {
	if strings.HasSuffix(field, "name") {
		return "ifname"
	}
	return "iface_index"
}

// checkElements refuses a set's or map's elements nft refuses: a prefix
// or a range with no flags interval, and, unless it merges them, two
// elements that overlap, but where a set or a map gives the same element
// twice alike.
func checkElements(name tok, s *nSet, knows bool) error {
	keyType, _, _ := strings.Cut(s.typ, ":")
	keyType = strings.TrimSpace(keyType)
	kind := spanKinds[keyType]
	var spans []span
	for _, e := range elementKeys(s.elems) {
		if keyType == "ifname" {
			if err := checkIfname(e.key); err != nil {
				return err
			}
		}
		sp, ok, err := elementSpan(name, s, keyType, kind, e)
		if err != nil {
			return err
		}
		if ok {
			spans = append(spans, sp)
		}
	}
	if a, b, ok := conflict(spans); ok && !s.autoMerge && knows {
		return fail(name, "the elements %s and %s of %s overlap, which nft refuses", a, b, name.text)
	}
	return nil
}

// elementSpan is the span of the element e of the set s, whose key is of
// keyType and of kind, refusing one nft refuses: of no type or another
// family, or a prefix or a range with no flags interval. ok is false for
// an element errata reads no span of, such as a name.
func elementSpan(name tok, s *nSet, keyType, kind string, e keyed) (span, bool, error) {
	sp, interval, ok := spanOf(kind, e.key.text)
	switch {
	case kind != "" && !ok && noneOfType(kind, e.key):
		return sp, false, fail(e.key, "%s in %s, a set of %s, which nft refuses: it is none", e.key.text, name.text, keyType)
	case !ok:
		return sp, false, nil
	case !sp.fits(keyType):
		return sp, false, fail(e.key, "%s in %s, a set of %s, which nft refuses: it is of another family", e.key.text, name.text, keyType)
	case interval && !s.interval:
		return sp, false, fail(e.key, "%s, a prefix or a range, in %s, which has no flags interval, so nft refuses it", e.key.text, name.text)
	}
	sp.data = e.data
	return sp, true, nil
}

// keyed is one element of a set's or map's list: its key, its parts
// joined, a map's value as written, and its options and statements.
type keyed struct {
	key  tok
	data string
	opts []tok
}

// elementKeys are the elements of a set's list, { ... } with sets in it
// opened, each key's / and - joined to it.
func elementKeys(toks []tok) []keyed {
	var out []keyed
	var cur []tok
	end := func() {
		if len(cur) == 0 {
			return
		}
		colon := slices.IndexFunc(cur, func(t tok) bool { return t.is(":") })
		key, data := cur, []tok(nil)
		if colon >= 0 {
			key, data = cur[:colon], cur[colon+1:]
		}
		key, opts := cutOptions(key)
		if len(key) > 0 {
			k := key[0]
			k.text = strings.ReplaceAll(tokensText(key), " ", "")
			out = append(out, keyed{key: k, data: tokensText(data), opts: opts})
		}
		cur = nil
	}
	for _, t := range toks {
		switch {
		case t.is("{") || t.is("}") || t.is(","):
			end()
		default:
			cur = append(cur, t)
		}
	}
	end()
	return out
}

// elementOptions are the words that start an option or a statement of a
// set's element, after its key: set_elem_option and set_elem_stmt.
var elementOptions = []string{"timeout", "expires", "comment", "counter", "limit", "connlimit", "quota", "last"}

// cutOptions cuts the tokens of an element's key at its first option or
// statement, and returns the key and the rest.
func cutOptions(key []tok) ([]tok, []tok) {
	for i := 1; i < len(key); i++ {
		if key[i].kind == tWord && slices.Contains(elementOptions, key[i].text) {
			return key[:i], key[i:]
		}
	}
	return key, nil
}

// checkOptions checks an element's options and statements, opts, up to
// the first nftModelled does not hold, which it returns with ok false: a
// comment, which it holds, as checkCommentValue checks one, and once, as
// nft takes it.
func checkOptions(opts []tok) (tok, bool, error) {
	commented := false
	for i := 0; i < len(opts); i++ {
		if !opts[i].is("comment") {
			return opts[i], false, nil
		}
		if commented {
			return tok{}, false, fail(opts[i], "a second comment of one element, which nft refuses: it takes one")
		}
		commented = true
		if err := checkCommentValue(opts[i], firstOr(opts[i+1:]), i+1 < len(opts)); err != nil {
			return tok{}, false, err
		}
		i++
	}
	return tok{}, true, nil
}

// noteOptions checks the options of each element of toks, a set's list,
// and leaves the read unchecked at the first that nftModelled does not
// hold, such as a timeout or a counter.
func (r *nftRead) noteOptions(toks []tok) error {
	for _, e := range elementKeys(toks) {
		if err := r.noteElementOptions(e.opts); err != nil {
			return err
		}
	}
	return nil
}

// noteElementOptions checks the options of one element, opts, and leaves
// the read unchecked at the first that nftModelled does not hold.
func (r *nftRead) noteElementOptions(opts []tok) error {
	if len(opts) > 0 && opts[0].is("comment") {
		r.consult("element comment")
	}
	at, ok, err := checkOptions(opts)
	if err == nil && !ok {
		r.modelled(at, "element "+at.text)
	}
	return err
}

// noneOfType reports whether an element of kind errata reads no span of
// is of no type nft takes: led by a digit, as ofNoType says, but for a
// range of a port and a service name, which nft reads as a range.
func noneOfType(kind string, t tok) bool {
	return ofNoType(t) && (kind != "port" || !serviceRange(t.text))
}

// ofNoType reports whether an element errata reads no span of can be of
// no type it reads one of: a word led by a digit, which nft's scanner
// reads as no name, so no host or service name either.
func ofNoType(t tok) bool {
	return t.kind == tWord && strings.ContainsAny(t.text[:1], "0123456789")
}

// spanKinds are the set types whose elements errata reads as spans.
var spanKinds = map[string]string{"ipv4_addr": "addr", "ipv6_addr": "addr", "inet_service": "port"}

// setJoins are the members of a set's block and the word that joins the
// words of each one's value: "" for a member that takes one word.
var setJoins = map[string]string{"type": ".", "flags": ",", "timeout": "", "gc-interval": "", "size": "", "policy": "", "comment": ""}

// setWords are the words set_flag and set_policy_spec take, by member;
// nft's grammar refuses any other.
var setWords = map[string][]string{"flags": {"constant", "interval", "timeout", "dynamic"}, "policy": {"performance", "memory"}}

// checkSetMember refuses a member of a set's block that nft's grammar
// does not take: an unknown word, a define, or a value of another shape
// than the member takes; a map's type is a key's type, a :, and a value's.
// typeof takes an expression, which errata passes over.
func checkSetMember(m tok, rest []tok, isMap bool) error {
	join, ok := setJoins[m.text]
	if i := slices.IndexFunc(rest, func(t tok) bool { return t.defined }); i >= 0 {
		return fail(rest[i], "a define in the %s of a set, where nft takes none", m.text)
	}
	switch {
	case m.is("typeof"):
		return nil
	case m.kind != tWord || !ok:
		return syntaxError("syntax token", m, "%s in a set's block, which nft refuses", shown(m))
	case m.is("type") && isMap:
		return checkMapType(m, rest)
	}
	if err := checkMemberValue(m, join, rest); err != nil {
		return err
	}
	return checkMemberWords(m, rest)
}

// checkMemberWords refuses a flag or a policy nft's grammar does not take.
func checkMemberWords(m tok, rest []tok) error {
	words, ok := setWords[m.text]
	for i := 0; ok && i < len(rest); i += 2 {
		if rest[i].kind != tWord || !slices.Contains(words, rest[i].text) {
			return fail(rest[i], "%s in the %s of a set, which nft refuses: it takes %s", shown(rest[i]), m.text, strings.Join(words, ", "))
		}
	}
	return nil
}

// checkMemberValue refuses the value of a set's member m, whose words
// join joins, that is not of the shape it takes.
func checkMemberValue(m tok, join string, rest []tok) error {
	if len(rest) == 0 {
		return syntaxError("syntax token", m, "%s with no value, which nft refuses", m.text)
	}
	return checkJoined(m, join, rest)
}

// checkMapType refuses a map's type that is not two types joined by :,
// each words joined by a dot.
func checkMapType(m tok, rest []tok) error {
	colon := slices.IndexFunc(rest, func(t tok) bool { return t.is(":") })
	if colon <= 0 || colon == len(rest)-1 {
		return fail(m, "a map's type with no key : value, which nft refuses")
	}
	if err := checkJoined(m, ".", rest[:colon]); err != nil {
		return err
	}
	data := rest[colon+1:]
	if len(data) > 1 && data[0].is("interval") {
		data = data[1:] // map_block_data_interval
	}
	return checkJoined(m, ".", data)
}

// checkJoined refuses a member's value that is not words joined by join,
// or one word where join is "".
func checkJoined(m tok, join string, rest []tok) error {
	for i, t := range rest {
		if i%2 == 0 && (!valueTok(t) || t.is(join)) || i%2 == 1 && (join == "" || !t.is(join)) {
			return fail(t, "%s in the value of %s, which nft refuses", shown(t), m.text)
		}
	}
	if len(rest)%2 == 0 {
		return fail(rest[len(rest)-1], "%s ends the value of %s, which nft refuses", shown(rest[len(rest)-1]), m.text)
	}
	return nil
}

// elements reads a set's elements, { ... } or a define, and adds them.
func (r *nftRead) elements(s *nSet) error {
	t := r.peek()
	if !t.is("{") && t.kind != tVar {
		return fail(t, "%s where nft wants the elements in { }", shown(t))
	}
	toks, err := r.untilClose()
	if err != nil {
		return err
	}
	for _, e := range toks {
		s.dynamic = s.dynamic || e.unresolved
	}
	if err := r.noteOptions(toks); err != nil {
		return err
	}
	s.elems = joinElements(s.elems, toks)
	return nil
}

// joinElements adds the elements of toks to those of elems, each a value
// or values in { }, as one { } list: a set given elements twice, by its
// block and by add element, holds both.
func joinElements(elems, toks []tok) []tok {
	if len(elems) == 0 {
		return toks
	}
	inner := func(x []tok) []tok {
		if len(x) > 1 && x[0].is("{") && x[len(x)-1].is("}") {
			return x[1 : len(x)-1]
		}
		return x
	}
	out := append([]tok{{kind: tPunct, text: "{", file: elems[0].file, line: elems[0].line}}, inner(elems)...)
	out = append(out, tok{kind: tPunct, text: ",", file: toks[0].file, line: toks[0].line})
	out = append(out, inner(toks)...)
	return append(out, tok{kind: tPunct, text: "}", file: toks[0].file, line: toks[0].line})
}

// untilClose takes { ... } whole, or one define's value.
func (r *nftRead) untilClose() ([]tok, error) {
	t := r.next()
	if t.kind == tVar {
		return r.substitute(t)
	}
	out := []tok{t}
	depth := 1
	for depth > 0 {
		t = r.next()
		switch {
		case t.kind < 0:
			return nil, fail(t, "a { with no closing }, which nft refuses")
		case t.is("{"):
			depth++
		case t.is("}"):
			depth--
		case t.kind == tNewline:
			continue
		}
		toks, err := r.substitute(t)
		if err != nil {
			return nil, err
		}
		out = append(out, toks...)
	}
	return out, nil
}

// elementCmd reads add element. A set the read does not hold the host
// may, with elements errata does not see, so the set is dynamic and the
// read unresolved; after flush ruleset nft refuses it.
func (r *nftRead) elementCmd() error {
	family, table, err := r.tableSpec()
	if err != nil {
		return err
	}
	name, err := r.identifier("a set's name")
	if err != nil {
		return err
	}
	t := r.table(family, table.text)
	r.inTable = t
	s := t.sets[name.text]
	if s == nil {
		if r.whole(t) {
			return fail(name, "add element to %s, a set the table does not hold, which nft refuses", name.text)
		}
		s = &nSet{dynamic: true, at: name}
		t.sets[name.text], r.unresolved = s, true
	}
	if err := r.elements(s); err != nil {
		return err
	}
	return checkElements(name, s, r.knows(t))
}

// flush reads flush ruleset, table, chain, set or map.
func (r *nftRead) flush(t tok) error {
	switch {
	case t.is("ruleset"):
		r.flushRuleset()
	case t.is("table"):
		return r.flushTable()
	case t.is("chain"):
		tb, name, err := r.chainSpec()
		if err != nil {
			return err
		}
		tb.chain(name, false, r.epoch).rules = nil
	case t.is("set") || t.is("map"):
		return r.flushSet()
	default:
		return unread(t, "flush "+shown(t))
	}
	return nil
}

// flushTable reads flush table, which empties each of its chains.
func (r *nftRead) flushTable() error {
	family, name, err := r.tableSpec()
	if err != nil {
		return err
	}
	for _, c := range r.table(family, name.text).chains {
		c.rules = nil
	}
	return nil
}

// flushRuleset reads flush ruleset and its family, if any: every table of
// the family goes, or every table, after which the read holds the whole
// ruleset.
func (r *nftRead) flushRuleset() {
	family := ""
	if p := r.peek(); p.kind == tWord && slices.Contains(nftFamilies, p.text) {
		family = r.next().text
	}
	r.tables = slices.DeleteFunc(r.tables, func(x *nTable) bool { return family == "" || x.family == family })
	r.flushed = r.flushed || family == ""
	if family == "" {
		r.lostAll = ""
	}
}

// flushSet reads flush set or map, which empties it.
func (r *nftRead) flushSet() error {
	family, table, err := r.tableSpec()
	if err != nil {
		return err
	}
	name, err := r.identifier("a set's name")
	if err != nil {
		return err
	}
	s := r.table(family, table.text).sets[name.text]
	switch {
	case s == nil:
	case len(s.elems) > 0:
		return fail(name, "flush set %s, which the same file gives elements: nft 1.1.3 crashes on it (measured), so it loads nothing", name.text)
	default:
		s.elems = nil
	}
	return nil
}

// remove reads delete or destroy of a table or a chain. One that names
// its object by handle errata does not model: it cannot tell what the
// handle names, so every table is lost (knows).
func (r *nftRead) remove(t tok) error {
	switch {
	case r.byHandle():
		return unread(t, "delete "+shown(t)+" by handle")
	case t.is("table"):
		family, name, err := r.tableSpec()
		if err != nil {
			return err
		}
		r.tables = slices.DeleteFunc(r.tables, func(x *nTable) bool { return x.family == family && x.name == name.text })
	case t.is("chain"):
		tb, name, err := r.chainSpec()
		if err != nil {
			return err
		}
		tb.chains = slices.DeleteFunc(tb.chains, func(c *nChain) bool { return c.name == name.text })
	default:
		return unread(t, "delete "+shown(t))
	}
	return nil
}

// records are the read's records: for each table, each chain's record and
// its rules, then a record for each include errata could not resolve.
// Each record is not literal when the read met something the files do not
// hold: an include errata could not resolve, which may define, add or
// flush anything; or a define, a named set or a chain the files never
// declare, which only the host or nft -D can supply, and without which
// nft refuses the whole file.
func (r *nftRead) records() ([]record, error) {
	var out []record
	for _, t := range r.tables {
		markDynamic(t)
		r.unreadSets(t)
		var recs []record
		for _, c := range t.chains {
			got, err := r.chainRecords(t, c)
			if err != nil {
				return nil, err
			}
			recs = append(recs, got...)
		}
		if err := r.checkJumps(t, recs); err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	out = append(out, r.includes...)
	if r.unresolved || r.maybeIncluded {
		for i := range out {
			out[i].notLiteral = true
		}
	}
	return uncheckedAll(out, r.unchecked), nil
}

// checkJumps refuses a jump or goto into a loop a base chain reaches,
// which the kernel refuses, and one to a chain the table does not hold
// when the read holds the whole ruleset; else such a jump marks the read
// unresolved, as the host may hold the chain.
func (r *nftRead) checkJumps(t *nTable, recs []record) error {
	known := map[string]*nChain{}
	for _, c := range t.chains {
		if c.known {
			known[c.name] = c
		}
	}
	edges, err := r.jumps(t, recs, known)
	if err != nil {
		return err
	}
	for _, c := range t.chains {
		if !c.base {
			continue // the kernel checks the chains a base chain reaches
		}
		if loop := cycle(edges, c.name, map[string]int{}); loop != "" && r.knows(t) {
			return &keyedRefusal{key: "statement jump", err: fmt.Errorf("%s:%d: the chains of %s %s jump in a loop through %s, which the kernel refuses", c.file, c.line, t.family, t.name, loop)}
		}
	}
	return nil
}

// missingTarget is the refusal of rec's jump to target, a chain c that a
// later command declares or, nil, one the table t does not hold.
func missingTarget(t *nTable, rec record, target string, c *nChain) error {
	key := "statement " + strings.Fields(rec.verdict)[0]
	if c != nil {
		return &keyedRefusal{key: key, err: fmt.Errorf("%s:%d: %s to the chain %s, which a later command declares, so nft refuses it: the chain does not exist when the rule comes in", rec.file, rec.line, rec.verdict, target)}
	}
	return &keyedRefusal{key: key, err: fmt.Errorf("%s:%d: %s to the chain %s, which the table %s %s does not hold, so nft refuses it", rec.file, rec.line, rec.verdict, target, t.family, t.name)}
}

// jumps are the chains each chain of recs jumps or goes to. A target the
// table does not hold when the rule comes in, declared nowhere or by a
// later command than the rule's (a table block makes its chains before
// its rules), is refused once the read holds the whole ruleset, and marks
// the read unresolved before, as the host may hold it.
func (r *nftRead) jumps(t *nTable, recs []record, known map[string]*nChain) (map[string][]string, error) {
	edges := map[string][]string{}
	for _, rec := range recs {
		target, ok := jumpTarget(rec.verdict)
		if !ok {
			continue
		}
		c := known[target]
		missing := c == nil || c.knownAt > rec.epoch
		if missing && r.whole(t) {
			return nil, missingTarget(t, rec, target, c)
		}
		r.unresolved = r.unresolved || missing
		edges[rec.chain] = append(edges[rec.chain], target)
	}
	return edges, nil
}

// jumpTarget is the chain a verdict jumps or goes to.
func jumpTarget(verdict string) (string, bool) {
	if v, ok := strings.CutPrefix(verdict, "jump "); ok {
		return v, true
	}
	return strings.CutPrefix(verdict, "goto ")
}

// cycle is a chain on a loop reachable from c, "" for none; state marks
// each chain 1 while its walk is open and 2 once it is done.
func cycle(edges map[string][]string, c string, state map[string]int) string {
	switch state[c] {
	case 1:
		return c
	case 2:
		return ""
	}
	state[c] = 1
	for _, n := range edges[c] {
		if loop := cycle(edges, n, state); loop != "" {
			return loop
		}
	}
	state[c] = 2
	return ""
}

// unreadSets notes the read unchecked when a set no rule names holds an
// element errata does not read as a literal value of its type: nft
// resolves it when it loads the file, and refuses the file when the host
// cannot, though no record reads the set. A map no rule names is
// unchecked whole, as errata does not read its values.
func (r *nftRead) unreadSets(t *nTable) {
	named := map[string]bool{}
	for _, c := range t.chains {
		for _, rule := range c.rules {
			for _, tk := range rule.toks {
				named[tk.text] = named[tk.text] || tk.kind == tSetRef
			}
		}
	}
	names := make([]string, 0, len(t.sets))
	for name := range t.sets {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		s := t.sets[name]
		if !named[name] && !literalElements(s) {
			r.leaveUnchecked(s.at, "the elements of "+name+", a set no rule names,")
		}
	}
}

// literalElements reports whether each element of s is a literal value of
// its type: an address, a prefix or a range of them, a port or a range of
// them, lo or an index, a protocol nft holds, or an interface's name. A map
// with elements is not, as errata does not read its values.
func literalElements(s *nSet) bool {
	keyType, _, _ := strings.Cut(s.typ, ":")
	keyType = strings.TrimSpace(keyType)
	for _, e := range elementKeys(s.elems) {
		if s.isMap || !literalElement(keyType, e.key) {
			return false
		}
	}
	return true
}

// literalElement reports whether e is a literal value of keyType.
func literalElement(keyType string, e tok) bool {
	if keyType == "ifname" {
		return checkIfname(e) == nil
	}
	switch keyType {
	case "ipv4_addr", "ipv6_addr", "inet_service":
		_, _, ok := spanOf(spanKinds[keyType], e.text)
		return ok && e.kind == tWord
	case "iface_index":
		_, ok := ifaceIndexText(e.text)
		return ok
	case "inet_proto":
		builtin := nftProtocols
		if e.kind == tString {
			builtin = nil
		}
		_, known := protocolName(e.text, builtin)
		return known
	}
	return false
}

// markDynamic marks each set of t a rule adds to, updates or deletes from:
// the packets decide its elements.
func markDynamic(t *nTable) {
	for _, c := range t.chains {
		for _, rule := range c.rules {
			for i := 1; i < len(rule.toks); i++ {
				prev := rule.toks[i-1]
				if rule.toks[i].kind == tSetRef && (prev.is("add") || prev.is("update") || prev.is("delete")) {
					if s := t.sets[rule.toks[i].text]; s != nil {
						s.dynamic = true
					}
				}
			}
		}
	}
}

// chainRecords are c's record, when the read declares c, and its rules'
// records.
func (r *nftRead) chainRecords(t *nTable, c *nChain) ([]record, error) {
	var out []record
	hook, policy := c.hookPolicy()
	if c.known {
		rec := emptyRecord(c.file, c.line, t.family, t.name, c.name)
		rec.kind, rec.hook, rec.policy, rec.notLiteral = kindChain, hook, policy, c.policyNotLt
		rec.verdict = cmp.Or(policy, "return")
		out = append(out, rec)
	}
	if err := r.checkKnown(t, c); err != nil {
		return nil, err
	}
	for _, rule := range c.rules {
		recs, err := readRule(rule, t, c, r)
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			rec.chain, rec.hook, rec.policy = c.name, hook, policy
			rec.notLiteral = rec.notLiteral || c.policyNotLt
			out = append(out, rec)
		}
	}
	return out, nil
}

// hookPolicy is the hook and policy of c: a base chain's policy is
// accept unless it sets one, and any other chain has neither.
func (c *nChain) hookPolicy() (string, string) {
	if !c.base {
		return "", ""
	}
	if c.policySet {
		return c.hook, c.policy
	}
	return c.hook, "accept"
}

// checkKnown refuses rules of a chain the files never declare once the
// read holds the whole ruleset, and else marks the read unresolved, as
// the host may hold the chain.
func (r *nftRead) checkKnown(t *nTable, c *nChain) error {
	if c.known || len(c.rules) == 0 {
		return nil
	}
	if r.whole(t) {
		return &keyedRefusal{key: "command add rule", err: fmt.Errorf("%s:%d: a rule of the chain %s, which the table %s %s does not hold, so nft refuses it", c.rules[0].file, c.rules[0].line, c.name, t.family, t.name)}
	}
	r.unresolved = true
	return nil
}

// defineValue refuses a define whose value nft's grammar takes as no
// initializer: a verdict, or anything but one set in { }, a named set, or
// values joined by a list's comma, a concatenation's dot or a bitwise
// operator.
func defineValue(name tok, value []tok) error {
	switch {
	case value[0].kind == tWord && slices.Contains(verdictWords, value[0].text):
		return fail(value[0], "define %s = %s, which nft refuses: a verdict is no value", name.text, strings.ToLower(value[0].text))
	case len(value) == 1 && value[0].kind == tSetRef:
		return nil
	case value[0].is("{"):
		if end := closing(value, 0); end != len(value)-1 {
			return fail(value[end+1], "%s after the set define %s holds, which nft refuses", shown(value[end+1]), name.text)
		}
		return nil
	}
	return joinedValues(name, value)
}

// joinedValues refuses a define's value that is not values joined by the
// operators of defineJoins, or a list joined by commas that holds a
// prefix or a range.
func joinedValues(name tok, value []tok) error {
	list := slices.ContainsFunc(value, func(t tok) bool { return t.is(",") })
	for i, t := range value {
		if list && i%2 == 0 && t.kind == tWord && strings.ContainsAny(t.text, "/-") {
			return fail(t, "%s, a prefix or a range, in a list of values joined by commas, which nft refuses: such a list takes values alone", t.text)
		}
		if !defineTerm(i, t) {
			return fail(t, "%s in the value of define %s, which nft refuses: a define holds a value, values joined by , . | & ^ << or >>, or a set", shown(t), name.text)
		}
	}
	if len(value)%2 == 0 {
		return fail(value[len(value)-1], "define %s ends with %s, which nft refuses", name.text, shown(value[len(value)-1]))
	}
	return nil
}

// defineTerm reports whether t may stand at place i of a define's
// values: a value at an even place, an operator of defineJoins at an odd.
func defineTerm(i int, t tok) bool {
	if i%2 == 0 {
		return valueTok(t)
	}
	return slices.ContainsFunc(defineJoins, t.is)
}

// defineJoins are the operators that join the values of a define.
var defineJoins = []string{",", ".", "|", "&", "^", "<<", ">>"}
