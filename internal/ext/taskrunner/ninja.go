package taskrunner

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The bounds of one ninja read. ninja evaluates a binding as it reads it,
// so x = $x$x doubles x each line, and a file may include another more
// than once; the reader refuses a file past these rather than run out of
// memory as ninja would.
const (
	ninjaMaxValue = 1 << 20  // the longest value a binding or path evaluates to
	ninjaMaxSpent = 64 << 20 // the bytes of every file read and every value evaluated, together
	ninjaMaxDepth = 64       // includes within includes, and rule bindings within each other
)

// ninjaVersion is the ninja whose reading the reader ports, as
// CheckNinjaVersion compares it with a file's ninja_required_version.
var ninjaVersion = [2]int{1, 13}

// ninjaReserved are the names a rule may bind, Rule::IsReservedBinding.
var ninjaReserved = []string{
	"command", "depfile", "dyndep", "description", "deps", "generator", "pool",
	"restat", "rspfile", "rspfile_content", "msvc_deps_prefix",
}

// nBinding is a variable a scope or an edge binds: its value, as ninja
// evaluated it when it read the binding, and where and how the file wrote
// it.
type nBinding struct {
	value string
	at    found
}

// ninjaRule is a rule: its bindings, which ninja evaluates only for an edge.
type ninjaRule struct {
	bindings map[string]evalString
	at       map[string]found
}

// nScope is a BindingEnv: a file's scope, which include shares and
// subninja opens below the scope it stands in.
type nScope struct {
	parent *nScope
	vars   map[string]nBinding
	rules  map[string]*ninjaRule
}

func newScope(parent *nScope) *nScope {
	return &nScope{parent: parent, vars: map[string]nBinding{}, rules: map[string]*ninjaRule{}}
}

// lookup is the binding of name in s or the nearest scope above it.
func (s *nScope) lookup(name string) (nBinding, bool) {
	for ; s != nil; s = s.parent {
		if b, ok := s.vars[name]; ok {
			return b, true
		}
	}
	return nBinding{}, false
}

// rule is the rule of name in s or a scope above it, LookupRule.
func (s *nScope) rule(name string) *ninjaRule {
	for ; s != nil; s = s.parent {
		if r, ok := s.rules[name]; ok {
			return r
		}
	}
	return nil
}

// nEdge is a build edge: its rule, the scope it stands in and its own
// bindings, which ninja evaluated in that scope as it read them.
type nEdge struct {
	rule  *ninjaRule
	scope *nScope
	vars  map[string]nBinding
	ins   []string
	line  int
	file  string
}

// ninjaState is what a read of a root build.ninja builds: the edges by
// each output, the paths an edge names, the pools, and the work spent.
type ninjaState struct {
	t       tree
	dir     string
	outputs map[string]*nEdge
	nodes   map[string]bool
	pools   map[string]bool
	loading []string
	spent   int
}

// readNinja is the value s reads in root, a build.ninja ninja starts from
// in its directory: the binding in force once ninja has read the files, at
// the top or, with in, for the edge that builds in.
func readNinja(s spec, t tree, root wire.File) ([]found, error) {
	st := &ninjaState{t: t, dir: dirOf(root.Path), outputs: map[string]*nEdge{}, nodes: map[string]bool{}, pools: map[string]bool{"console": true}}
	top := newScope(nil)
	top.rules["phony"] = &ninjaRule{bindings: map[string]evalString{}, at: map[string]found{}}
	if err := st.load(root, top); err != nil {
		return nil, err
	}
	if !s.hasIn {
		if b, ok := top.vars[s.name]; ok {
			return []found{b.at}, nil
		}
		return nil, nil
	}
	e, ok := st.outputs[canonicalizePath(s.in)]
	if !ok {
		return nil, fmt.Errorf("%s: no build edge of the files has the output %s", root.Path, strconv.Quote(s.in))
	}
	first, after := e.env()
	if b, ok := first[s.name]; ok {
		return []found{b.at}, nil
	}
	if at, ok := e.rule.at[s.name]; ok {
		if err := ruleCycle(e, s.name, nil); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", at.file, at.line, err)
		}
		return []found{at}, nil
	}
	if b, ok := after.lookup(s.name); ok {
		return []found{b.at}, nil
	}
	return nil, nil
}

// env is where ninja looks a name of e up before its rule's bindings, and
// the scopes it looks in after them, as LookupWithFallback does. An edge
// with bindings of its own has them as its environment, below its scope.
// ParseEdge gives an edge with none the scope itself, so the scope's own
// bindings come before the rule's and only the scopes above it after.
func (e *nEdge) env() (map[string]nBinding, *nScope) {
	if len(e.vars) > 0 {
		return e.vars, e.scope
	}
	return e.scope.vars, e.scope.parent
}

// load parses f into scope, as Parser::Load and ManifestParser::Parse do.
func (st *ninjaState) load(f wire.File, scope *nScope) error {
	if err := checkBytes(f); err != nil {
		return err
	}
	if slices.Contains(st.loading, f.Path) || len(st.loading) >= ninjaMaxDepth {
		return fmt.Errorf("%s: the file includes itself, or includes nest deeper than %d", f.Path, ninjaMaxDepth)
	}
	if err := st.spend(len(f.Data)); err != nil {
		return err
	}
	st.loading = append(st.loading, f.Path)
	defer func() { st.loading = st.loading[:len(st.loading)-1] }()
	p := &ninjaParser{st: st, lex: &ninjaLexer{file: f.Path, data: f.Data}, scope: scope}
	return p.parse()
}

// spend counts n bytes of work, and refuses a read past ninjaMaxSpent.
func (st *ninjaState) spend(n int) error {
	if st.spent += n; st.spent > ninjaMaxSpent {
		return fmt.Errorf("reading the files takes more than %d bytes of reading and evaluating, the most the kind spends", ninjaMaxSpent)
	}
	return nil
}

// ninjaParser is a ManifestParser over one file.
type ninjaParser struct {
	st    *ninjaState
	lex   *ninjaLexer
	scope *nScope
}

// parse is ManifestParser::Parse.
func (p *ninjaParser) parse() error {
	for {
		switch tok := p.lex.readToken(); tok {
		case nEOF:
			return nil
		case nError:
			return p.lex.fail("lexing error")
		default:
			if err := p.parseItem(tok); err != nil {
				return err
			}
		}
	}
}

// parseItem reads the item tok starts.
func (p *ninjaParser) parseItem(tok ninjaToken) error {
	switch tok {
	case nPool:
		return p.parsePool()
	case nBuild:
		return p.parseEdge()
	case nRuleTok:
		return p.parseRule()
	case nDefault:
		return p.parseDefault()
	case nIdent:
		p.lex.unread()
		return p.parseTopLet()
	case nInclude, nSubninja:
		return p.parseInclude(tok == nSubninja)
	case nNewline:
		return nil
	default:
		return p.lex.fail("unexpected token")
	}
}

// expect is ManifestParser::ExpectToken.
func (p *ninjaParser) expect(t ninjaToken) error {
	if p.lex.readToken() != t {
		return p.lex.fail("unexpected token")
	}
	return nil
}

// parseLet is ManifestParser::ParseLet: a name, =, and a value.
func (p *ninjaParser) parseLet() (string, int, evalString, error) {
	name, ok := p.lex.readIdent()
	if !ok {
		return "", 0, evalString{}, p.lex.fail("expected variable name")
	}
	line := lineAt(p.lex.data, p.lex.last)
	if err := p.expect(nEquals); err != nil {
		return "", 0, evalString{}, err
	}
	v, err := p.lex.readEvalString(false)
	return name, line, v, err
}

// found is where and how the file wrote v, a binding at line: its text
// when it names no variable, and else the text the file wrote, not
// literal.
func (p *ninjaParser) found(line int, v evalString) found {
	if v.literal() {
		return found{file: p.lex.file, line: line, text: v.text(), literal: true}
	}
	return found{file: p.lex.file, line: line, text: v.raw}
}

// eval is EvalString::Evaluate against look, bounded.
func (p *ninjaParser) eval(v evalString, look func(string) (string, error)) (string, error) {
	var b strings.Builder
	for _, piece := range v.pieces {
		text := piece.text
		if piece.isVar {
			var err error
			if text, err = look(piece.text); err != nil {
				return "", err
			}
		}
		if b.Len()+len(text) > ninjaMaxValue {
			return "", fmt.Errorf("%s:%d: the binding evaluates to more than %d bytes, the most the kind evaluates", p.lex.file, lineAt(p.lex.data, v.start), ninjaMaxValue)
		}
		b.WriteString(text)
	}
	if err := p.st.spend(b.Len()); err != nil {
		return "", err
	}
	return b.String(), nil
}

// inScope looks a name up in a scope, as BindingEnv::LookupVariable does:
// a name nothing binds is empty.
func inScope(s *nScope) func(string) (string, error) {
	return func(name string) (string, error) {
		b, _ := s.lookup(name)
		return b.value, nil
	}
}

// parseTopLet reads a binding at the top of a scope, evaluated at once.
func (p *ninjaParser) parseTopLet() error {
	name, line, v, err := p.parseLet()
	if err != nil {
		return err
	}
	value, err := p.eval(v, inScope(p.scope))
	if err != nil {
		return err
	}
	if name == "ninja_required_version" {
		if err := p.checkVersion(value, line); err != nil {
			return err
		}
	}
	p.scope.vars[name] = nBinding{value: value, at: p.found(line, v)}
	return nil
}

// checkVersion is CheckNinjaVersion: ninja refuses a file that requires a
// newer major, or a newer minor of its major.
func (p *ninjaParser) checkVersion(version string, line int) error {
	major, minor := parseNinjaVersion(version)
	if ninjaVersion[0] > major {
		return nil
	}
	if ninjaVersion[0] < major || ninjaVersion[1] < minor {
		return fmt.Errorf("%s:%d: %w: it requires ninja %s, newer than the %d.%d the kind reads as", p.lex.file, line, errNinja, version, ninjaVersion[0], ninjaVersion[1])
	}
	return nil
}

// parseNinjaVersion is ParseVersion: the leading numbers of the text up to
// the first dot and between it and the next, as atoi reads them.
func parseNinjaVersion(version string) (int, int) {
	major, rest, dotted := strings.Cut(version, ".")
	minor := 0
	if dotted {
		minor = atoi(strings.SplitN(rest, ".", 2)[0])
	}
	return atoi(major), minor
}

// atoi is C's atoi on what ParseVersion hands it: blanks, a sign, then the
// digits, and 0 for anything else. A number past int's range is clamped,
// where C's is undefined; either way it is not a version ninja knows.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	sign := 1
	if s != "" && (s[0] == '-' || s[0] == '+') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if n = n*10 + int(s[i]-'0'); n > 1<<30 {
			n = 1 << 30
		}
	}
	return sign * n
}

// parsePool is ManifestParser::ParsePool.
func (p *ninjaParser) parsePool() error {
	name, ok := p.lex.readIdent()
	if !ok {
		return p.lex.fail("expected pool name")
	}
	if err := p.expect(nNewline); err != nil {
		return err
	}
	if p.st.pools[name] {
		return p.lex.fail("duplicate pool '%s'", name)
	}
	depth, err := p.poolDepth()
	if err != nil {
		return err
	}
	if depth < 0 {
		return p.lex.fail("expected 'depth =' line")
	}
	p.st.pools[name] = true
	return nil
}

// poolDepth reads a pool's bindings, of which depth is the only one, and
// is its depth, or -1 when none is set.
func (p *ninjaParser) poolDepth() (int, error) {
	depth := -1
	for p.lex.peek(nIndent) {
		key, _, v, err := p.parseLet()
		if err != nil {
			return 0, err
		}
		if key != "depth" {
			return 0, p.lex.fail("unexpected variable '%s'", key)
		}
		text, err := p.eval(v, inScope(p.scope))
		if err != nil {
			return 0, err
		}
		if depth = atoi(text); depth < 0 {
			return 0, p.lex.fail("invalid pool depth")
		}
	}
	return depth, nil
}

// parseRule is ManifestParser::ParseRule.
func (p *ninjaParser) parseRule() error {
	name, ok := p.lex.readIdent()
	if !ok {
		return p.lex.fail("expected rule name")
	}
	if err := p.expect(nNewline); err != nil {
		return err
	}
	if _, ok := p.scope.rules[name]; ok {
		return p.lex.fail("duplicate rule '%s'", name)
	}
	r, err := p.ruleBindings()
	if err != nil {
		return err
	}
	if r.bindings["rspfile"].empty() != r.bindings["rspfile_content"].empty() {
		return p.lex.fail("rspfile and rspfile_content need to be both specified")
	}
	if r.bindings["command"].empty() {
		return p.lex.fail("expected 'command =' line")
	}
	p.scope.rules[name] = r
	return nil
}

// ruleBindings reads a rule's bindings, each of a reserved name.
func (p *ninjaParser) ruleBindings() (*ninjaRule, error) {
	r := &ninjaRule{bindings: map[string]evalString{}, at: map[string]found{}}
	for p.lex.peek(nIndent) {
		key, line, v, err := p.parseLet()
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ninjaReserved, key) {
			return nil, p.lex.fail("unexpected variable '%s'", key)
		}
		r.bindings[key], r.at[key] = v, p.found(line, v)
	}
	return r, nil
}

// parseDefault is ManifestParser::ParseDefault.
func (p *ninjaParser) parseDefault() error {
	v, err := p.lex.readEvalString(true)
	if err != nil {
		return err
	}
	if v.empty() {
		return p.lex.fail("expected target name")
	}
	for !v.empty() {
		path, err := p.eval(v, inScope(p.scope))
		if err != nil {
			return err
		}
		if path == "" {
			return p.lex.fail("empty path")
		}
		if path = canonicalizePath(path); !p.st.nodes[path] {
			return p.lex.fail("unknown target '%s'", path)
		}
		if v, err = p.lex.readEvalString(true); err != nil {
			return err
		}
	}
	return p.expect(nNewline)
}

// readPaths reads paths until one is empty, as ParseEdge's loops do.
func (p *ninjaParser) readPaths() ([]evalString, error) {
	var out []evalString
	for {
		v, err := p.lex.readEvalString(true)
		if err != nil || v.empty() {
			return out, err
		}
		out = append(out, v)
	}
}

// edgeHead is what a build line names: its outputs, its rule and its
// inputs, the explicit ones counted, and its validations.
type edgeHead struct {
	outs, ins, validations []evalString
	rule                   *ninjaRule
	explicit               int
}

// parseEdgeHead reads a build line up to its line end.
func (p *ninjaParser) parseEdgeHead() (edgeHead, error) {
	var h edgeHead
	var err error
	if h.outs, err = p.readPathsAfter(nil, nError); err != nil {
		return h, err
	}
	if h.outs, err = p.readPathsAfter(h.outs, nPipe); err != nil {
		return h, err
	}
	if len(h.outs) == 0 {
		return h, p.lex.fail("expected path")
	}
	if err := p.expect(nColon); err != nil {
		return h, err
	}
	if h.rule, err = p.edgeRule(); err != nil {
		return h, err
	}
	if err := p.edgeInputs(&h); err != nil {
		return h, err
	}
	if h.validations, err = p.readPathsAfter(nil, nPipeAt); err != nil {
		return h, err
	}
	return h, p.expect(nNewline)
}

// edgeInputs reads a build line's inputs into h: the explicit ones, then
// the implicit ones after | and the order-only ones after ||.
func (p *ninjaParser) edgeInputs(h *edgeHead) error {
	var err error
	if h.ins, err = p.readPathsAfter(nil, nError); err != nil {
		return err
	}
	h.explicit = len(h.ins)
	for _, t := range []ninjaToken{nPipe, nPipe2} {
		if h.ins, err = p.readPathsAfter(h.ins, t); err != nil {
			return err
		}
	}
	return nil
}

// readPathsAfter adds to vs the paths after the token t, when t comes
// next, or the paths that come next when t is nError.
func (p *ninjaParser) readPathsAfter(vs []evalString, t ninjaToken) ([]evalString, error) {
	if t != nError && !p.lex.peek(t) {
		return vs, nil
	}
	more, err := p.readPaths()
	return append(vs, more...), err
}

// edgeRule reads the name of a build line's rule and is that rule.
func (p *ninjaParser) edgeRule() (*ninjaRule, error) {
	name, ok := p.lex.readIdent()
	if !ok {
		return nil, p.lex.fail("expected build command name")
	}
	r := p.scope.rule(name)
	if r == nil {
		return nil, p.lex.fail("unknown build rule '%s'", name)
	}
	return r, nil
}

// parseEdge is ManifestParser::ParseEdge: the edge's bindings, evaluated
// in the scope, then its outputs, pool, inputs and dyndep, evaluated in the
// edge's own.
func (p *ninjaParser) parseEdge() error {
	line := lineAt(p.lex.data, p.lex.last)
	h, err := p.parseEdgeHead()
	if err != nil {
		return err
	}
	e := &nEdge{rule: h.rule, scope: p.scope, vars: map[string]nBinding{}, line: line, file: p.lex.file}
	if err := p.edgeBindings(e); err != nil {
		return err
	}
	if err := p.edgePool(e); err != nil {
		return err
	}
	if err := p.edgeOutputs(e, h.outs); err != nil {
		return err
	}
	if e.ins, err = p.paths(e, h.ins); err != nil {
		return err
	}
	validations, err := p.paths(e, h.validations)
	if err != nil {
		return err
	}
	for _, n := range append(slices.Clone(e.ins), validations...) {
		p.st.nodes[n] = true
	}
	return p.edgeDyndep(e)
}

// edgeBindings reads an edge's bindings, each evaluated in the scope.
func (p *ninjaParser) edgeBindings(e *nEdge) error {
	for p.lex.peek(nIndent) {
		key, kline, v, err := p.parseLet()
		if err != nil {
			return err
		}
		value, err := p.eval(v, inScope(p.scope))
		if err != nil {
			return err
		}
		e.vars[key] = nBinding{value: value, at: p.found(kline, v)}
	}
	return nil
}

// edgeOutputs evaluates an edge's outputs and makes e their edge,
// refusing an output another edge or this one already names.
func (p *ninjaParser) edgeOutputs(e *nEdge, vs []evalString) error {
	outs, err := p.paths(e, vs)
	if err != nil {
		return err
	}
	for i, out := range outs {
		if p.st.outputs[out] != nil || slices.Contains(outs[:i], out) {
			return p.lex.fail("multiple rules generate %s", out)
		}
		p.st.outputs[out], p.st.nodes[out] = e, true
	}
	return nil
}

// edgeLook looks a name up in e's own scope, its bindings then the scope's,
// as BindingEnv does when ninja evaluates the edge's paths.
func edgeLook(e *nEdge) func(string) (string, error) {
	return func(name string) (string, error) {
		if b, ok := e.vars[name]; ok {
			return b.value, nil
		}
		b, _ := e.scope.lookup(name)
		return b.value, nil
	}
}

// paths evaluates vs in e's scope and canonicalizes each, refusing an
// empty one.
func (p *ninjaParser) paths(e *nEdge, vs []evalString) ([]string, error) {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		path, err := p.eval(v, edgeLook(e))
		if err != nil {
			return nil, err
		}
		if path == "" {
			return nil, p.lex.fail("empty path")
		}
		out = append(out, canonicalizePath(path))
	}
	return out, nil
}

// edgeBinding is Edge::GetBinding: the edge's environment's binding,
// else its rule's, evaluated in the edge's scope, else the scopes after,
// as env has them. A rule binding
// that names $in, $out or $in_newline is refused: ninja quotes the paths
// for the shell there, which the kind does not.
func (p *ninjaParser) edgeBinding(e *nEdge, name string, depth int) (string, error) {
	first, after := e.env()
	if b, ok := first[name]; ok {
		return b.value, nil
	}
	v, ok := e.rule.bindings[name]
	if !ok {
		b, _ := after.lookup(name)
		return b.value, nil
	}
	if depth > ninjaMaxDepth {
		return "", fmt.Errorf("%s:%d: the rule's bindings name each other deeper than %d", e.file, e.line, ninjaMaxDepth)
	}
	return p.eval(v, func(inner string) (string, error) {
		if inner == "in" || inner == "out" || inner == "in_newline" {
			return "", fmt.Errorf("%s:%d: the edge's %s names $%s, which ninja quotes for the shell and the kind does not evaluate", e.file, e.line, name, inner)
		}
		return p.edgeBinding(e, inner, depth+1)
	})
}

// edgePool refuses a pool the edge names that no pool statement declared.
func (p *ninjaParser) edgePool(e *nEdge) error {
	pool, err := p.edgeBinding(e, "pool", 0)
	if err != nil {
		return err
	}
	if pool != "" && !p.st.pools[pool] {
		return p.lex.fail("unknown pool name '%s'", pool)
	}
	return nil
}

// edgeDyndep refuses a dyndep that is none of the edge's inputs.
func (p *ninjaParser) edgeDyndep(e *nEdge) error {
	dyndep, err := p.edgeBinding(e, "dyndep", 0)
	if err != nil || dyndep == "" {
		return err
	}
	if d := canonicalizePath(dyndep); !slices.Contains(e.ins, d) {
		return p.lex.fail("dyndep '%s' is not an input", d)
	}
	return nil
}

// parseInclude is ManifestParser::ParseFileInclude: include reads a file
// into the scope, subninja into a new scope below it. ninja opens the
// path from the directory it runs in, which for the kind is the root
// file's.
func (p *ninjaParser) parseInclude(subninja bool) error {
	line := lineAt(p.lex.data, p.lex.last)
	v, err := p.lex.readEvalString(true)
	if err != nil {
		return err
	}
	name, err := p.eval(v, inScope(p.scope))
	if err != nil {
		return err
	}
	f, err := p.st.t.file(p.lex.file, line, p.st.dir, name)
	if err != nil {
		return err
	}
	scope := p.scope
	if subninja {
		scope = newScope(p.scope)
	}
	if err := p.st.load(f, scope); err != nil {
		return err
	}
	return p.expect(nNewline)
}

// canonicalizePath is ninja's CanonicalizePath on a platform whose only
// separator is /: it drops empty and . names, takes a .. back over the
// name before it where there is one, keeps a leading /, and leaves "."
// for a path that names nothing else.
func canonicalizePath(p string) string {
	if p == "" {
		return p
	}
	abs := strings.HasPrefix(p, "/")
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	var out []string
	if !abs {
		for len(parts) > 1 && parts[0] == ".." {
			out, parts = append(out, ".."), parts[1:]
		}
	}
	joined := strings.Join(resolveDots(out, parts), "/")
	if abs {
		return "/" + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

// resolveDots adds parts to out, dropping each . and empty name, and
// taking back for a .. the name before it that out holds, unless that is
// a .. itself.
func resolveDots(out, parts []string) []string {
	kept := 0 // names out holds that a .. may take back, as component_count counts
	for _, name := range parts {
		switch name {
		case "", ".":
		case "..":
			if kept > 0 {
				out, kept = out[:len(out)-1], kept-1
			} else {
				out = append(out, "..")
			}
		default:
			out, kept = append(out, name), kept+1
		}
	}
	return out
}

// ruleCycle refuses a rule binding of e's that names itself through the
// rule's other bindings, which ninja's EdgeEnv stops on with "cycle in
// rule variables" when it evaluates the edge. A name the edge binds
// itself, or no rule binding holds, ends the chain, as it does there.
func ruleCycle(e *nEdge, name string, chain []string) error {
	if slices.Contains(chain, name) {
		return fmt.Errorf("ninja refuses the file: cycle in rule variables: %s", strings.Join(append(chain, name), " -> "))
	}
	b, ok := e.rule.bindings[name]
	first, _ := e.env()
	if _, own := first[name]; own || !ok {
		return nil
	}
	for _, p := range b.pieces {
		if p.isVar {
			if err := ruleCycle(e, p.text, append(chain, name)); err != nil {
				return err
			}
		}
	}
	return nil
}
