package rsyslog

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// stmtKind is the kind of a statement of a ruleset's script.
type stmtKind uint8

const (
	sAction stmtKind = iota
	sStop
	sBranch // if, a selector, a property filter or foreach: its body under its condition
	sCall
	sNone // set, unset, continue and their kind, which load nothing and end no way
)

// stmt is one statement of a script, as grammar.y builds it.
type stmt struct {
	kind stmtKind
	// cond is a branch's condition as written: if and its expression, the
	// selector, the property filter or foreach and its iterator.
	cond string
	// then and els are a branch's statements, els those after an if's
	// else.
	then, els []*stmt
	act       *action
	// call is the ruleset a call names, "" for call_indirect.
	call string
}

// ruleset is one ruleset and the statements of its script, in order.
type ruleset struct {
	name  string
	stmts []*stmt
}

// object is a module or an input the config loads: its module, its
// parameters as written, and where it is.
type object struct {
	typ    string
	params []*nv
	file   string
	line   int
}

// defaultRuleset is the ruleset a statement outside any ruleset() and
// before any $RuleSet joins.
const defaultRuleset = "RSYSLOG_DefaultRuleset"

// builtinTemplates are the templates rsyslogd defines before it reads the
// config (rsconf.c), which it looks up by their name as written.
var builtinTemplates = []string{
	"RSYSLOG_DebugFormat", "RSYSLOG_SyslogProtocol23Format", "RSYSLOG_SyslogRFC5424Format", "RSYSLOG_FileFormat",
	"RSYSLOG_TraditionalFileFormat", " WallFmt", "RSYSLOG_ForwardFormat", "RSYSLOG_TraditionalForwardFormat",
	" StdUsrMsgFmt", " StdDBFmt", "RSYSLOG_SysklogdFileFormat", " StdPgSQLFmt", " StdJSONFmt", " FullJSONFmt",
	" StdClickHouseFmt", "RSYSLOG_omudpspoofDfltSourceTpl",
}

// config is what a read of the files loads: its modules, inputs and
// rulesets, the templates defined so far, and the rulesets inputs and
// calls name, which rsyslogd checks once it has read every file.
type config struct {
	loaded    map[string]bool
	modules   []*object
	inputs    []*object
	templates map[string]bool
	rulesets  map[string]*ruleset
	order     []string
	current   string
	named     []nameRef
	// actions counts the actions the config loads: rsyslogd refuses to
	// start on a config that loads none.
	actions int
	// defaults are the templates $ActionFileDefaultTemplate and
	// $ActionForwardDefaultTemplate name, under file and forward.
	defaults map[string]string
	// legacy is what the $ directives so far set for the legacy actions
	// after them.
	legacy legacyState
	// netDriver is the stream driver $DefaultNetstreamDriver or global()
	// names last, which a tcp forward that names none uses.
	netDriver *nv
}

// knownDirective refuses a $ directive no module of rsyslog 8.2504.0
// registers, or whose module the config has not loaded before it, which
// rsyslogd reports as an unknown command; a name longer than the 63 bytes
// cfsysline reads is refused too.
func (c *config) knownDirective(name string) error {
	mods, ok := directives[name]
	switch {
	case len(name) > 63:
		return fmt.Errorf("the directive $%s is longer than the 63 bytes rsyslogd reads of a name", name)
	case !ok:
		return fmt.Errorf("rsyslogd knows no directive $%s, and reports it", name)
	case mods == nil || slices.ContainsFunc(mods, func(m string) bool { return c.loaded[m] }):
		return nil
	}
	return fmt.Errorf("the directive $%s is %s's, which no module() or $ModLoad before it loads", name, strings.Join(mods, " or "))
}

// legacyTemplate defines the template of a $template line, as doNameLine
// and tplAddLine read it: its name, up to a comma, with no white space at
// its start, and after the comma a quoted template or = and a module.
// errata judges no more of the template.
func (c *config) legacyTemplate(args string, line int) error {
	name, rest, ok := strings.Cut(args, ",")
	rest = strings.TrimLeft(rest, " \t")
	switch {
	case !ok || rest == "" || rest[0] != '"' && rest[0] != '=':
		return fmt.Errorf("line %d: $template takes a name, a comma and a quoted template", line)
	case len(name) > 127:
		return fmt.Errorf("line %d: the template's name is longer than the 127 bytes rsyslogd reads", line)
	}
	if err := legacyTemplateText(rest); err != nil {
		return fmt.Errorf("line %d: %w", line, err)
	}
	c.templates[name] = true
	return nil
}

// legacyTemplateText checks the quoted template of a $template line, and
// what may follow it: a comment, or a comma and options with no =.
func legacyTemplateText(rest string) error {
	if rest[0] != '"' {
		return nil
	}
	after, err := templateText(rest[1:], true)
	if err != nil {
		return err
	}
	if after = strings.TrimLeft(after, " \t\v\f\r"); after != "" && after[0] != '#' && (after[0] != ',' || strings.Contains(after, "=")) {
		return fmt.Errorf("the $template holds %q after its template, which rsyslogd reports", after)
	}
	return nil
}

// directiveValue keeps v, the value of the directive name, for what it
// sets: the default template of the legacy file or forward actions after
// it, the default stream driver, a permitted peer, or a parameter of the
// legacy actions after it. A directive errata keeps the value of refuses
// an empty one, which rsyslogd reads in ways the text does not say.
func (c *config) directiveValue(name, written string, v *nv) error {
	cr, carried := carryOf(name)
	keeps := carried || slices.Contains([]string{"actionfiledefaulttemplate", "actionforwarddefaulttemplate", "defaultnetstreamdriver", "actionsendstreamdriverpermittedpeer"}, name)
	switch {
	case !keeps:
		return nil
	case v.vals[0] == "":
		return fmt.Errorf("line %d: $%s names nothing", v.line, written)
	case name == "defaultnetstreamdriver":
		v.name = "streamdriver"
		c.netDriver = v
	case name == "actionsendstreamdriverpermittedpeer":
		c.legacy.addPeer(v)
	case !carried:
		c.defaults[strings.TrimSuffix(strings.TrimPrefix(name, "action"), "defaulttemplate")] = v.vals[0]
	default:
		v.name = cr.param
		if foldedParams[cr.param] {
			v.vals[0] = strings.ToLower(v.vals[0])
		}
		c.legacy.set(cr, v)
	}
	return nil
}

// nameRef is a ruleset a call or an input names, and where.
type nameRef struct {
	name string
	line int
	file string
}

func newConfig() *config {
	c := &config{loaded: map[string]bool{}, templates: map[string]bool{}, rulesets: map[string]*ruleset{}, defaults: map[string]string{}}
	for _, m := range builtins {
		c.loaded[m] = true
	}
	for _, t := range builtinTemplates {
		c.templates[t] = true
	}
	c.ruleset(defaultRuleset)
	c.current = defaultRuleset
	return c
}

// ruleset is the ruleset named n, made when there is none.
func (c *config) ruleset(n string) *ruleset {
	r := c.rulesets[n]
	if r == nil {
		r = &ruleset{name: n}
		c.rulesets[n] = r
		c.order = append(c.order, n)
	}
	return r
}

// parser reads the tokens of a lexer as grammar.y does, and builds the
// config.
type parser struct {
	lx   *lexer
	la   *token
	conf *config
	// include reads, in place, the files the path names, for include()
	// and $IncludeConfig.
	include func(path string, optional bool, line int) error
}

// peek is the next token, which the parser has not taken.
func (p *parser) peek() (*token, error) {
	if p.la == nil {
		t, err := p.lx.next()
		if err != nil {
			return nil, p.at(err)
		}
		p.la = t
	}
	return p.la, nil
}

// take drops the token peek returned.
func (p *parser) take() { p.la = nil }

// next takes the next token.
func (p *parser) next() (*token, error) {
	t, err := p.peek()
	p.la = nil
	return t, err
}

// at names the lexer's line in err, unless err names its line already.
func (p *parser) at(err error) error {
	var named lined
	if len(p.lx.stack) == 0 || errors.As(err, &named) {
		return err
	}
	return fmt.Errorf("line %d: %w", p.lx.line(), err)
}

// lined is an error that names its line already: a directive's or an
// include's, which the lexer hands on.
type lined struct{ error }

func (e lined) Unwrap() error { return e.error }

// ownLine marks err, from the handler of a line, as naming its line.
func ownLine(err error) error {
	if err == nil {
		return nil
	}
	return lined{err}
}

// expect takes a token of kind k and text, and refuses any other.
func (p *parser) expect(k kind, text string) error {
	t, err := p.next()
	if err != nil {
		return err
	}
	if t.kind != k || text != "" && t.text != text {
		return p.unexpected(t)
	}
	return nil
}

// unexpected is the syntax error grammar.y reports at t, after which
// rsyslogd reads no more of the config.
func (p *parser) unexpected(t *token) error {
	if t.kind == tEOF {
		return errors.New("the config ends inside a statement, a syntax error after which rsyslogd reads no more")
	}
	return fmt.Errorf("line %d: %q is a syntax error here, after which rsyslogd reads no more of the config", t.line, clipText(t.text))
}

// run reads the whole config, grammar.y's conf rule.
func (p *parser) run() error {
	for {
		t, err := p.peek()
		if err != nil {
			return err
		}
		if t.kind == tEOF {
			return nil
		}
		if err := p.top(t); err != nil {
			return err
		}
	}
}

// top reads what starts at t outside any script: an object, $RuleSet, or
// a statement of the current ruleset.
func (p *parser) top(t *token) error {
	switch t.kind {
	case tBeginObj, tBeginTpl, tBeginRuleset:
		return p.object()
	case tLegacyRuleset:
		p.take()
		return p.legacyRuleset(t)
	case tBSDTag, tBSDHost:
		return fmt.Errorf("line %d: %s is a BSD-style block, which rsyslogd no longer reads and reports as an error", t.line, strings.TrimSpace(t.text))
	default:
		s, err := p.stmt()
		if err == nil && s != nil {
			r := p.conf.ruleset(p.conf.current)
			r.stmts = append(r.stmts, s)
		}
		return err
	}
}

// legacyRuleset reads $RuleSet: the statements after it join the ruleset
// it names, made when there is none.
func (p *parser) legacyRuleset(t *token) error {
	f := strings.Fields(t.text[len("$ruleset "):])
	if len(f) == 0 || len(f) > 1 && !strings.HasPrefix(f[1], "#") {
		return fmt.Errorf("line %d: $RuleSet names one ruleset", t.line)
	}
	p.conf.ruleset(f[0])
	p.conf.current = f[0]
	return nil
}

// check refuses a config that loads no action, which rsyslogd refuses to
// start on, and a ruleset a call or an input names that the config never
// defines.
func (c *config) check() error {
	if c.actions < 1 {
		return errors.New("the config loads no action, and rsyslogd refuses to start on it")
	}
	return c.checkNames()
}

// checkNames refuses a ruleset a call or an input names that the config
// never defines, which rsyslogd reports once it has read the config.
func (c *config) checkNames() error {
	for _, n := range c.named {
		if c.rulesets[n.name] == nil {
			return fmt.Errorf("%s: line %d: names the ruleset %q, which the config does not define", n.file, n.line, n.name)
		}
	}
	return nil
}

// nvlist reads the parameters of an object up to its ), and returns them
// with the ) taken.
func (p *parser) nvlist() ([]*nv, error) {
	var out []*nv
	for {
		t, err := p.next()
		if err != nil {
			return nil, err
		}
		switch t.kind {
		case tEndObj:
			return out, nil
		case tName:
		default:
			return nil, p.unexpected(t)
		}
		if err := p.expect(tPunct, "="); err != nil {
			return nil, err
		}
		v, err := p.value(t)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

// value reads a parameter's value, a string or an array of strings.
func (p *parser) value(name *token) (*nv, error) {
	t, err := p.next()
	if err != nil {
		return nil, err
	}
	v := &nv{name: name.text, line: name.line, file: name.file}
	switch {
	case t.kind == tString:
		v.vals, v.computed = []string{t.val}, t.computed
		return v, nil
	case !t.punct("["):
		return nil, p.unexpected(t)
	}
	v.array = true
	if err := p.list("]", func() error { return p.element(v) }); err != nil {
		return nil, err
	}
	return v, nil
}

// element reads one string of an array into v.
func (p *parser) element(v *nv) error {
	t, err := p.next()
	if err != nil {
		return err
	}
	if t.kind != tString {
		return p.unexpected(t)
	}
	v.vals = append(v.vals, t.val)
	v.computed = v.computed || t.computed
	return nil
}

// enabled reports whether an object's config.enabled leaves it on, and
// returns its other parameters: rsyslogd loads an object only when
// config.enabled is left out or is exactly on. A config.enabled from a
// backtick is refused, since the host decides it.
func enabled(list []*nv) (bool, []*nv, error) {
	var rest []*nv
	on := true
	for _, v := range list {
		if !strings.EqualFold(v.name, "config.enabled") {
			rest = append(rest, v)
			continue
		}
		if v.computed {
			return false, nil, fmt.Errorf("line %d: config.enabled comes from a backtick, so the host decides whether rsyslogd loads the object", v.line)
		}
		on = !v.array && v.vals[0] == "on"
	}
	return on, rest, nil
}

// object reads an object outside the script: module(), input(),
// template(), ruleset() and the rest, grammar.y's obj rule, and loads it
// as cnfDoObj does.
func (p *parser) object() error {
	t, _ := p.next()
	list, err := p.nvlist()
	if err != nil {
		return err
	}
	switch t.kind {
	case tBeginTpl:
		return p.template(t, list)
	case tBeginRuleset:
		return p.rulesetObject(t, list)
	default:
		return p.loadObject(t, list)
	}
}

// loadObject loads module(), input(), global() and the other objects
// that config.enabled may disable, unless it does.
func (p *parser) loadObject(t *token, list []*nv) error {
	on, list, err := enabled(list)
	if err != nil || !on {
		return err
	}
	switch t.val {
	case "module":
		return p.module(t, list)
	case "input":
		return p.input(t, list)
	case "global":
		p.global(list)
	}
	return nil
}

// global reads what errata takes of global(): the default stream driver,
// which glblProcessCnf sets as it reads the object.
func (p *parser) global(list []*nv) {
	for _, v := range list {
		if strings.EqualFold(v.name, "defaultnetstreamdriver") && !v.array {
			p.conf.netDriver = &nv{name: "streamdriver", vals: v.vals, computed: v.computed, line: v.line, file: v.file}
		}
	}
}

// rulesetObject reads ruleset() and its script in { }, and defines the
// ruleset. A second definition of one name is refused.
func (p *parser) rulesetObject(t *token, list []*nv) error {
	if err := p.expect(tPunct, "{"); err != nil {
		return err
	}
	stmts, err := p.script(true)
	if err != nil {
		return err
	}
	on, list, err := enabled(list)
	if err != nil || !on {
		return err
	}
	name, _ := cut(list, "name")
	switch {
	case name == "":
		return fmt.Errorf("line %d: ruleset() has no name errata can read, which rsyslogd requires", t.line)
	case p.conf.rulesets[name] != nil:
		return fmt.Errorf("line %d: the ruleset %q is defined twice", t.line, name)
	}
	p.conf.ruleset(name).stmts = stmts
	return nil
}

// cut parts list into the last parameter named n and the others. It
// returns that parameter's value when it is one string errata can read,
// and "" when it is left out, an array or from a backtick.
func cut(list []*nv, n string) (string, []*nv) {
	var v *nv
	var rest []*nv
	for _, x := range list {
		if strings.EqualFold(x.name, n) {
			v = x
		} else {
			rest = append(rest, x)
		}
	}
	if v == nil || v.array || v.computed {
		return "", rest
	}
	return v.vals[0], rest
}

// module reads module(): the module it loads, once in a config, and for a
// module errata reads, its parameters.
func (p *parser) module(t *token, list []*nv) error {
	name, rest := cut(list, "load")
	if name == "" {
		return fmt.Errorf("line %d: module() names no module errata can read in load", t.line)
	}
	return p.load(name, rest, t.file, t.line)
}

// load loads the module name, as module() and $ModLoad do. A module loaded
// twice is refused, as rsyslogd refuses it; the parameters of a module
// errata reads are checked.
func (p *parser) load(name string, list []*nv, file string, line int) error {
	name, err := p.checkLoad(name, line)
	if err != nil {
		return err
	}
	if m, ok := modules[name]; ok {
		if _, err := checkObject(m.modChecks, list, m.mod); err != nil {
			return fmt.Errorf("line %d: module %s: %w", line, name, err)
		}
	}
	p.conf.loaded[name] = true
	p.conf.modules = append(p.conf.modules, &object{typ: name, params: list, file: file, line: line})
	return nil
}

// checkLoad refuses a module name rsyslog does not ship, and a module the
// config loads already, and returns the name without its builtin: prefix.
func (p *parser) checkLoad(name string, line int) (string, error) {
	short, prefixed := strings.CutPrefix(name, "builtin:")
	isBuiltin := slices.Contains(builtins, short)
	switch {
	case checkWord(name) != nil:
		return "", fmt.Errorf("line %d: the module name %q holds white space", line, name)
	case !shippedModules[short] || prefixed && !isBuiltin:
		return "", fmt.Errorf("line %d: loads the module %q, which rsyslog does not ship", line, name)
	case p.conf.loaded[short] && !isBuiltin:
		return "", fmt.Errorf("line %d: loads the module %s a second time, which rsyslogd refuses", line, name)
	}
	return short, nil
}

// checkWord refuses a word holding white space.
func checkWord(s string) error { return checkType(s, pWord) }

// checkObject reads list against tables and runs checks on what it reads,
// when there are checks.
func checkObject(checks func(*params) error, list []*nv, tables ...[]pdesc) (*params, error) {
	pr, err := readParams(list, tables...)
	if err != nil {
		return nil, err
	}
	if checks != nil {
		if err := checks(pr); err != nil {
			return nil, err
		}
	}
	pr.fold()
	return pr, nil
}

// input reads input(): its module must be loaded before it, and for a
// module errata reads, its parameters are checked.
func (p *parser) input(t *token, list []*nv) error {
	name, rest := cut(list, "type")
	switch {
	case name == "":
		return fmt.Errorf("line %d: input() names no module errata can read in type", t.line)
	case !p.conf.loaded[name]:
		return fmt.Errorf("line %d: input() of %s, which no module() or $ModLoad before it loads, as rsyslogd requires", t.line, name)
	}
	if m, ok := modules[name]; ok && m.input {
		if err := p.inputParams(t, name, m, rest); err != nil {
			return err
		}
	}
	p.conf.inputs = append(p.conf.inputs, &object{typ: name, params: rest, file: t.file, line: t.line})
	return nil
}

// inputParams checks the parameters of an input of a module errata reads,
// and notes the ruleset it names.
func (p *parser) inputParams(t *token, name string, m module, list []*nv) error {
	pr, err := checkObject(m.checks, list, m.inst)
	if err != nil {
		return fmt.Errorf("line %d: input %s: %w", t.line, name, err)
	}
	if rs, ok := pr.text("ruleset"); ok && !pr.get("ruleset").computed {
		p.conf.named = append(p.conf.named, nameRef{rs, t.line, t.file})
	}
	return nil
}

// stmt reads one statement of a script, grammar.y's stmt rule. It
// returns nil for an include, whose files the lexer reads next.
func (p *parser) stmt() (*stmt, error) {
	t, err := p.peek()
	if err != nil {
		return nil, err
	}
	switch t.kind {
	case tIF:
		return p.ifStmt()
	case tFOREACH:
		return p.foreach()
	case tSet, tReset, tUnset:
		p.take()
		return p.set(t.kind != tUnset)
	case tPriFilt, tPropFilt:
		p.take()
		return p.filter(t)
	case tBeginInclude:
		p.take()
		return nil, p.includeObject(t)
	case tReload, tBeginObj:
		return nil, refusedInScript(t)
	default:
		return p.actions()
	}
}

// refusedInScript refuses reload_lookup_table, which errata does not
// read, and an object rsyslogd does not permit inside a script.
func refusedInScript(t *token) error {
	if t.kind == tReload {
		return fmt.Errorf("line %d: errata does not read reload_lookup_table", t.line)
	}
	return fmt.Errorf("line %d: %s() is not permitted inside a script, and rsyslogd reports it", t.line, t.val)
}

// filterChecks check a selector and a property filter as rsyslogd reads
// them.
var filterChecks = map[kind]func(string) error{tPriFilt: checkPriFilter, tPropFilt: checkPropFilter}

// filter checks the selector or property filter t and reads its body.
func (p *parser) filter(t *token) (*stmt, error) {
	if err := filterChecks[t.kind](t.val); err != nil {
		return nil, fmt.Errorf("line %d: %w", t.line, err)
	}
	return p.branch(t.val)
}

// branch reads the body of a selector or a property filter written as cond.
func (p *parser) branch(cond string) (*stmt, error) {
	body, err := p.block()
	if err != nil {
		return nil, err
	}
	return &stmt{kind: sBranch, cond: cond, then: body}, nil
}

// block reads one statement, or a script in { }, which holds one at least.
func (p *parser) block() ([]*stmt, error) {
	t, err := p.peek()
	if err != nil {
		return nil, err
	}
	if !t.punct("{") {
		s, err := p.stmt()
		return keep(nil, s), err
	}
	p.take()
	return p.script(false)
}

// script reads the statements of a script up to the } that closes it, and
// takes the }. A block's script holds one statement at least; a ruleset's
// may be empty.
func (p *parser) script(empty bool) ([]*stmt, error) {
	var out []*stmt
	for n := 0; ; n++ {
		t, err := p.peek()
		if err != nil {
			return nil, err
		}
		if t.punct("}") && (empty || n > 0) {
			p.take()
			return out, nil
		}
		s, err := p.stmt()
		if err != nil {
			return nil, err
		}
		out = keep(out, s)
	}
}

// keep is list with s added, unless s is nil.
func keep(list []*stmt, s *stmt) []*stmt {
	if s == nil {
		return list
	}
	return append(list, s)
}

// ifStmt reads if, its expression, then, a block and an optional else and
// block, binding an else to the nearest if, as bison's shift does.
func (p *parser) ifStmt() (*stmt, error) {
	start, _ := p.next()
	cond, err := p.condition(start, tThen)
	if err != nil {
		return nil, err
	}
	s := &stmt{kind: sBranch, cond: cond}
	if s.then, err = p.block(); err != nil {
		return nil, err
	}
	t, err := p.peek()
	if err != nil {
		return nil, err
	}
	if t.kind == tElse {
		p.take()
		if s.els, err = p.block(); err != nil {
			return nil, err
		}
		if s.els == nil {
			s.els = []*stmt{}
		}
	}
	return s, nil
}

// condition reads the expression after start up to the token of kind end
// and takes that token. It returns the text from start to end as written.
func (p *parser) condition(start *token, end kind) (string, error) {
	if err := p.expr(); err != nil {
		return "", err
	}
	return p.condition0(start, end)
}

// between is the text from the start of a to the start of b as written,
// trimmed; both must be in one buffer, b after a.
func (p *parser) between(a, b *token) (string, error) {
	if a.buf != b.buf {
		return "", fmt.Errorf("line %d: the condition runs on into another file, which errata does not read", a.line)
	}
	return strings.TrimSpace(string(a.buf.text[a.off:b.off])), nil
}

// foreach reads foreach ( VAR in expr ) do and a block.
func (p *parser) foreach() (*stmt, error) {
	start, _ := p.next()
	if err := p.expect(tPunct, "("); err != nil {
		return nil, err
	}
	if _, err := p.variable(); err != nil {
		return nil, err
	}
	if err := p.expect(tIn, ""); err != nil {
		return nil, err
	}
	if err := p.expr(); err != nil {
		return nil, err
	}
	if err := p.expect(tPunct, ")"); err != nil {
		return nil, err
	}
	cond, err := p.condition0(start, tDo)
	if err != nil {
		return nil, err
	}
	body, err := p.block()
	if err != nil {
		return nil, err
	}
	return &stmt{kind: sBranch, cond: cond, then: body}, nil
}

// variable takes a variable.
func (p *parser) variable() (*token, error) {
	v, err := p.next()
	if err != nil {
		return nil, err
	}
	if v.kind != tVar {
		return nil, p.unexpected(v)
	}
	return v, nil
}

// condition0 takes the token of kind end and returns the text from start
// to it.
func (p *parser) condition0(start *token, end kind) (string, error) {
	t, err := p.next()
	if err != nil {
		return "", err
	}
	if t.kind != end {
		return "", p.unexpected(t)
	}
	return p.between(start, t)
}

// set reads set, reset or unset after its keyword: a variable rsyslogd
// sets, the JSON tree's or a local or global one, and for set and reset
// = and an expression, up to the ;.
func (p *parser) set(assign bool) (*stmt, error) {
	v, err := p.variable()
	if err != nil {
		return nil, err
	}
	if !settable(v.text) {
		return nil, fmt.Errorf("line %d: rsyslogd sets only a variable of the JSON tree or a local or global variable, not %s", v.line, v.text)
	}
	if assign {
		if err := p.expect(tPunct, "="); err != nil {
			return nil, err
		}
		if err := p.expr(); err != nil {
			return nil, err
		}
	}
	if err := p.expect(tPunct, ";"); err != nil {
		return nil, err
	}
	return &stmt{kind: sNone}, nil
}

// settable reports a variable of the JSON tree or a local or global one,
// $! $. or $/, which rsyslogd reads with one $ more too.
func settable(v string) bool {
	n := strings.TrimPrefix(v[1:], "$")
	return n != "" && strings.ContainsAny(n[:1], "!./")
}

// actions reads an action list, actions joined by &, grammar.y's actlst.
func (p *parser) actions() (*stmt, error) {
	var list []*stmt
	for {
		s, err := p.action()
		if err != nil {
			return nil, err
		}
		list = append(list, s)
		t, err := p.peek()
		if err != nil {
			return nil, err
		}
		if t.kind != tPunct || t.text != "&" {
			break
		}
		p.take()
	}
	if len(list) == 1 {
		return list[0], nil
	}
	return &stmt{kind: sBranch, then: list}, nil
}

// action reads one action or action-like statement, grammar.y's s_act.
func (p *parser) action() (*stmt, error) {
	t, err := p.next()
	if err != nil {
		return nil, err
	}
	switch t.kind {
	case tBeginAction:
		return p.actionObject(t)
	case tLegacyAction:
		return p.legacy(t)
	case tStop:
		return &stmt{kind: sStop}, nil
	case tCall:
		return p.callStmt()
	case tCallIndirect:
		return p.callIndirect()
	case tContinue:
		return &stmt{kind: sNone}, nil
	default:
		return nil, p.unexpected(t)
	}
}

// legacy reads a legacy action, a file, a forward and the rest.
func (p *parser) legacy(t *token) (*stmt, error) {
	a, err := legacyAction(t.text, t.line)
	if err != nil {
		return nil, fmt.Errorf("line %d: %w", t.line, err)
	}
	a.file = t.file
	p.conf.legacy.into(a)
	return p.loaded(a)
}

// callStmt reads call and the ruleset it names, which the config must
// define.
func (p *parser) callStmt() (*stmt, error) {
	n, err := p.next()
	if err != nil {
		return nil, err
	}
	if n.kind != tName {
		return nil, p.unexpected(n)
	}
	p.conf.named = append(p.conf.named, nameRef{n.text, n.line, n.file})
	return &stmt{kind: sCall, call: n.text}, nil
}

// callIndirect reads call_indirect, its expression and the ;.
func (p *parser) callIndirect() (*stmt, error) {
	if err := p.expr(); err != nil {
		return nil, err
	}
	if err := p.expect(tPunct, ";"); err != nil {
		return nil, err
	}
	return &stmt{kind: sCall}, nil
}

// loaded checks a legacy action's template and parameters and returns its
// statement; ~ is a stop.
func (p *parser) loaded(a *action) (*stmt, error) {
	p.conf.actions++
	if a.stop {
		return &stmt{kind: sStop, act: a}, nil
	}
	if err := p.checkAction(a); err != nil {
		return nil, err
	}
	if err := a.queueMarks(); err != nil {
		return nil, err
	}
	cond, err := a.gate()
	if err != nil {
		return nil, err
	}
	a.cond = cond
	return &stmt{kind: sAction, act: a}, nil
}

// actionObject reads action(): its type, loaded before it, and for a
// module errata reads, its parameters. An action whose config.enabled
// is not on loads nothing, but its parameters are checked as rsyslogd
// checks them.
func (p *parser) actionObject(t *token) (*stmt, error) {
	list, err := p.nvlist()
	if err != nil {
		return nil, err
	}
	on, list, err := enabled(list)
	if err != nil {
		return nil, err
	}
	s, err := p.instance(t, list)
	if err != nil || on {
		return s, err
	}
	// rsyslogd builds a disabled action, and reports its errors, but
	// loads nothing.
	if s.kind != sNone {
		p.conf.actions--
	}
	return &stmt{kind: sNone}, nil
}

// instance builds the action of action()'s parameters list.
func (p *parser) instance(t *token, list []*nv) (*stmt, error) {
	typ, err := actionType(t, list)
	if err != nil {
		return nil, err
	}
	a := &action{file: t.file, line: t.line, typ: typ}
	p.conf.legacy.built(false, typ)
	if !p.conf.loaded[typ] {
		return nil, fmt.Errorf("line %d: action() of %s, which no module() or $ModLoad before it loads, as rsyslogd requires", t.line, typ)
	}
	m, ok := modules[typ]
	if !ok || m.input {
		a.params = list
		a.typ = "?" + typ
		p.conf.actions++
		return &stmt{kind: sAction, act: a}, nil
	}
	pr, err := checkObject(m.checks, list, m.inst, actionParams)
	if err != nil {
		return nil, fmt.Errorf("line %d: action %s: %w", t.line, typ, err)
	}
	for _, n := range pr.names {
		if n != "type" {
			a.params = append(a.params, pr.get(n))
		}
	}
	return p.loaded(a)
}

// actionType is the type of action()'s parameters list, which rsyslogd
// requires.
func actionType(t *token, list []*nv) (string, error) {
	typ := ""
	for _, v := range list {
		if !strings.EqualFold(v.name, "type") {
			continue
		}
		if v.array || v.computed {
			return "", fmt.Errorf("line %d: the action's type is no word errata can read", v.line)
		}
		typ = v.vals[0]
	}
	if typ == "" {
		return "", fmt.Errorf("line %d: action() has no type, which rsyslogd requires", t.line)
	}
	return typ, nil
}

// checkAction refuses an action whose template, or a dynafile's, the
// config does not define before it, as rsyslogd's addAction does. It adds
// the forward's defaults, port 514 over udp.
func (p *parser) checkAction(a *action) error {
	if err := p.checkDefault(a); err != nil {
		return err
	}
	for _, v := range a.params {
		n := strings.ToLower(v.name)
		if (n == "template" || n == "dynafile") && !v.computed && !p.conf.templates[v.vals[0]] {
			return fmt.Errorf("line %d: names the template %q, which the config does not define before it, and rsyslogd disables the action", v.line, v.vals[0])
		}
	}
	if a.typ == "omfwd" {
		a.defaults = []*nv{{name: "port", vals: []string{"514"}, line: a.line}, {name: "protocol", vals: []string{"udp"}, line: a.line}}
	}
	return nil
}

// checkDefault refuses an omfile or omfwd action, legacy or action(), that
// names no template when the template a $ directive before it names for
// such actions is one the config does not define: each module's
// newActInst and parseSelectorAct fall back to that template
// (getDfltTpl), and rsyslogd's addAction refuses it.
func (p *parser) checkDefault(a *action) error {
	key := map[string]string{"omfile": "file", "omfwd": "forward"}[a.typ]
	t, ok := p.conf.defaults[key]
	if !ok || p.conf.templates[t] {
		return nil
	}
	for _, v := range a.params {
		if strings.EqualFold(v.name, "template") {
			return nil
		}
	}
	return fmt.Errorf("line %d: takes the template %q a $ directive before it names, which the config does not define, and rsyslogd disables the action", a.line, t)
}

// includeObject reads include(): file and an optional mode. errata does
// not read include(text=...).
func (p *parser) includeObject(t *token) error {
	list, err := p.nvlist()
	if err != nil {
		return err
	}
	on, list, err := enabled(list)
	if err != nil || !on {
		return err
	}
	file, optional, err := includeArgs(list)
	if err != nil {
		return fmt.Errorf("line %d: %w", t.line, err)
	}
	return p.include(file, optional, t.line)
}

// includeModes are the modes of include(), true for optional.
var includeModes = map[string]bool{"optional": true, "required": false, "abort-if-missing": false}

// includeArgs reads the file include() names and whether its mode is
// optional.
func includeArgs(list []*nv) (string, bool, error) {
	pr, err := readParams(list, []pdesc{{name: "file", t: pString}, {name: "text", t: pString}, {name: "mode", t: pWord}})
	if err != nil {
		return "", false, fmt.Errorf("include(): %w", err)
	}
	if pr.get("text") != nil {
		return "", false, errors.New("errata does not read include(text=...)")
	}
	f := pr.get("file")
	if f == nil || f.computed {
		return "", false, errors.New("include() names no file errata can read")
	}
	m, ok := pr.text("mode")
	optional, known := includeModes[m]
	if ok && !known {
		return "", false, fmt.Errorf("include()'s mode %q is none rsyslogd reads", m)
	}
	return f.vals[0], optional, nil
}
