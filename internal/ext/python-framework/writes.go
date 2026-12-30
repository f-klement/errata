package pyframework

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/litparse"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// write is one statement of a file that changes an app's configuration:
// where it stands, the function whose body holds it (the line of its def,
// 0 for the top of the file), whether a condition, a loop, a handler or a
// with rules it, and the keys it sets with their bindings, in its order;
// or, for a change whose keys errata cannot list, what it is.
type write struct {
	line    int
	scope   int
	ruled   bool
	keys    []string
	values  map[string]binding
	unknown string
	// source is whether the change is a source the app reads below what
	// the writes set, as Celery's config_from_object is, rather than a
	// write over them.
	source bool
}

// app is how a framework's app takes its configuration in code: the
// constructor that makes an app, the attribute of the app that holds its
// configuration, the methods of that attribute that set keys from their
// arguments, those that only read, the methods of the app itself that
// load a source, and whether an attribute set on the configuration sets
// the key of its name.
type app struct {
	framework string
	ctor      *regexp.Regexp
	attr      string
	setters   []string
	readers   []string
	sources   []string
	attrSets  bool
	// ctorKeys are the keyword arguments of the constructor that set a key,
	// by the key they set, and ctorSources those that load a source.
	ctorKeys    map[string]string
	ctorSources []string
}

var (
	// methodAfter is a dot and the name after it; assignment is = or an
	// operator's =, and keyword a call's keyword argument up to its =.
	methodAfter = regexp.MustCompile(`^\.[ \t]*([A-Za-z_][A-Za-z0-9_]*)`)
	assignment  = regexp.MustCompile(`^(?:[-+*/%&|^@]|//|\*\*|<<|>>)?=[^=]`)
	keyword     = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=[^=]`)

	flaskApp = app{framework: flask, ctor: regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*(?:flask[ \t]*\.[ \t]*)?Flask[ \t]*\(`),
		attr: "config", setters: []string{"from_mapping", "update"}, readers: []string{"get", "get_namespace", "keys", "values", "items", "copy"}}
	celeryApp = app{framework: celery, ctor: regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*(?:celery[ \t]*\.[ \t]*)?Celery[ \t]*\(`),
		attr: "conf", setters: []string{"update"}, readers: []string{"get", "first", "keys", "values", "items", "copy", "find_option", "find_value_for_key", "get_by_parts", "table", "humanize", "without_defaults", "value_set_for", "finalize"},
		sources: []string{"config_from_object", "config_from_envvar", "config_from_cmdline", "add_defaults"}, attrSets: true,
		ctorKeys: map[string]string{"broker": "broker_url", "backend": "result_backend", "include": "include"}, ctorSources: []string{"config_source", "changes"}}
)

// apps are the names the file binds to an app of a, anywhere in it.
func (a app) apps(m *module) []string {
	var out []string
	for _, g := range a.ctor.FindAllStringSubmatch(m.code, -1) {
		if !slices.Contains(out, g[1]) {
			out = append(out, g[1])
		}
	}
	return out
}

// appConfig is the value a Flask app takes for the setting from what the
// file at p writes into the configuration of the apps it makes.
func (s spec) appConfig(r *resolver, p string) ([]wire.Value, string, error) {
	m, err := r.module(p)
	if err != nil {
		return nil, "", err
	}
	if len(flaskApp.apps(m)) == 0 {
		return nil, "", fmt.Errorf("%s makes no Flask app, as app = Flask(__name__); to read a config class, name it in class", p)
	}
	ns, err := r.written(m, flaskApp)
	if err != nil {
		return nil, "", err
	}
	b, found, err := ns.lookup(s.name)
	if err != nil || !found {
		return nil, fmt.Sprintf("%s writes no %s into its app's config, so Flask keeps its default", p, s.name), err
	}
	vs, err := setting{b: b, name: s.name}.values(s.parsed, r.limit)
	return vs, "", err
}

// written is the configuration the writes of m into the apps of a end
// with, as a namespace: each key's last write, not literal when another
// write may come after it, and open when a change whose keys errata cannot
// list may set a key no write names.
func (r *resolver) written(m *module, a app) (*namespace, error) {
	ws, err := r.writes(m, a)
	if err != nil {
		return nil, err
	}
	ns := &namespace{mod: m, names: map[string]binding{}}
	for _, w := range ws {
		if w.unknown != "" && ns.open == "" {
			ns.open = fmt.Sprintf("%s:%d: %s changes the configuration in a way errata cannot list", m.path, w.line, w.unknown)
		}
	}
	for i, w := range ws {
		for _, k := range w.keys {
			if !slices.Contains(ns.keys, k) {
				ns.keys = append(ns.keys, k)
			}
			b := w.values[k]
			if why := overwritten(ws, i, k, a); why != "" {
				b = binding{node: computed(why, w.line), mod: m}
			}
			ns.names[k] = b
		}
	}
	return ns, nil
}

// overwritten says why the value write i sets for k may not be the one
// the app ends with, "" when it is: a condition rules the write, or
// another write that sets k, or one whose keys errata cannot list, stands
// after it in the same function or in another function, whose order
// errata does not know. A source the app reads below its writes, as
// Celery's config_from_object, overwrites none.
func overwritten(ws []write, i int, k string, a app) string {
	w := ws[i]
	if w.ruled {
		return k + " set under a condition"
	}
	sets := func(o write) bool { return !o.source && (o.unknown != "" || slices.Contains(o.keys, k)) }
	elsewhere := func(o write) bool { return sets(o) && o.scope != w.scope }
	if slices.ContainsFunc(ws[i+1:], sets) || slices.ContainsFunc(ws[:i], elsewhere) {
		return fmt.Sprintf("%s set again by another write of %s", k, confName(a))
	}
	return ""
}

// writes are the changes m makes to the configuration of the apps of a, in
// the order they stand in the file.
func (r *resolver) writes(m *module, a app) ([]write, error) {
	names := a.apps(m)
	var out []write
	for _, name := range names {
		ws, err := r.writesOf(m, a, name)
		if err != nil {
			return nil, err
		}
		out = append(out, ws...)
	}
	slices.SortStableFunc(out, func(x, y write) int { return x.line - y.line })
	return out, nil
}

// writesOf are the changes m makes through the app named name: each use of
// name.attr, each source method of the app, and the constructor's
// keyword arguments.
func (r *resolver) writesOf(m *module, a app, name string) ([]write, error) {
	var out []write
	use := regexp.MustCompile(`(^|[^A-Za-z0-9_.])` + regexp.QuoteMeta(name) + `[ \t]*\.[ \t]*([A-Za-z_][A-Za-z0-9_]*)`)
	for _, at := range use.FindAllStringSubmatchIndex(m.code, -1) {
		member := m.code[at[4]:at[5]]
		w, ok, err := r.use(m, a, member, at[1], at[3])
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, w)
		}
	}
	for _, at := range a.ctor.FindAllStringSubmatchIndex(m.code, -1) {
		if m.code[at[2]:at[3]] != name {
			continue
		}
		w, err := r.ctorWrite(m, a, at[1]-1)
		if err != nil {
			return nil, err
		}
		out = append(out, w) // one that sets nothing overwrites nothing
	}
	return out, nil
}

// use reads one use of the app, member being what follows its dot and
// after the offset past member's name, at the offset where the use
// starts: a change to the configuration, a source the app loads, or
// nothing, false, for a use that changes no key.
func (r *resolver) use(m *module, a app, member string, after, start int) (write, bool, error) {
	w := r.placed(m, start)
	switch {
	case slices.Contains(a.sources, member):
		w.unknown, w.source = member+"(...)", true
		return w, true, nil
	case member != a.attr:
		return w, false, nil
	}
	rest := strings.TrimLeft(m.code[after:], " \t")
	off := after + len(m.code[after:]) - len(rest)
	method := methodAfter.FindStringSubmatch(rest)
	switch {
	case method != nil:
		return r.method(m, a, w, method[1], off+len(method[0]))
	case strings.HasPrefix(rest, "["):
		return r.item(m, w, off)
	}
	w.unknown = confName(a) + " handed on whole"
	if plainAssign(rest) {
		w.unknown = confName(a) + " replaced"
	}
	return w, true, nil
}

// confName is the configuration as a message names it.
func confName(a app) string { return "app." + a.attr }

// method reads a call or an assignment of the configuration's member
// method, whose name ends at off: a setter's literal keys, a reader's
// nothing, an attribute set where the configuration takes one, and any
// other use a change errata cannot list.
func (r *resolver) method(m *module, a app, w write, method string, off int) (write, bool, error) {
	rest := strings.TrimLeft(m.code[off:], " \t")
	open := off + len(m.code[off:]) - len(rest)
	switch {
	case strings.HasPrefix(rest, "("):
		return r.methodCall(m, a, w, method, open)
	case a.attrSets && plainAssign(rest):
		at := open + 1
		v, err := r.piece(m, at, statementEnd(m.code, at))
		if err != nil {
			return w, false, err
		}
		w.keys, w.values = []string{method}, map[string]binding{method: v}
		return w, true, nil
	case assigns(rest):
		w.unknown = confName(a) + "." + method + " changed"
		return w, true, nil
	}
	return w, false, nil // an attribute read
}

// methodCall reads a call of the configuration's member method, whose (
// is at open: a reader's nothing, a setter's literal keys, and any other
// call a change errata cannot list.
func (r *resolver) methodCall(m *module, a app, w write, method string, open int) (write, bool, error) {
	if slices.Contains(a.readers, method) {
		return w, false, nil
	}
	if slices.Contains(a.setters, method) {
		return r.setterCall(m, a, w, method, open)
	}
	w.unknown = confName(a) + "." + method + "(...)"
	return w, true, nil
}

// plainAssign reports whether rest, the code after a name, assigns to it
// with a plain =.
func plainAssign(rest string) bool {
	return strings.HasPrefix(rest, "=") && !strings.HasPrefix(rest, "==")
}

// assigns reports whether rest, the code after a name, assigns to it, with
// = or an operator such as +=.
func assigns(rest string) bool {
	return assignment.MatchString(rest)
}

// item reads configuration[key] = value at off, the [: a literal key set
// to its value; a read of an item changes nothing; anything else is a
// change errata cannot list.
func (r *resolver) item(m *module, w write, off int) (write, bool, error) {
	end, ok := closing(m.code, off)
	if !ok {
		return w, false, m.lineError(core.LineOf([]byte(m.data), off), "a [ opens here and never closes")
	}
	rest := strings.TrimLeft(m.code[end+1:], " \t")
	if !assigns(rest) {
		return w, false, nil
	}
	key, err := r.piece(m, off+1, end)
	if err != nil {
		return w, false, err
	}
	k := key.node
	if !strings.HasPrefix(rest, "=") || !literalString(k) {
		w.unknown = "an item set by " + strings.TrimSpace(m.data[off:end+1])
		return w, true, nil
	}
	at := end + 1 + len(m.code[end+1:]) - len(rest) + 1
	v, err := r.piece(m, at, statementEnd(m.code, at))
	if err != nil {
		return w, false, err
	}
	w.keys, w.values = []string{k.Text}, map[string]binding{k.Text: v}
	return w, true, nil
}

// setterCall reads a call of a setter whose ( is at open: each keyword
// argument a key, and a mapping written as a literal before them, as
// update({...}) or from_mapping({...}), its keys. Any other argument, and
// ** or *, is a change errata cannot list.
func (r *resolver) setterCall(m *module, a app, w write, method string, open int) (write, bool, error) {
	end, ok := closing(m.code, open)
	if !ok {
		return w, false, m.lineError(core.LineOf([]byte(m.data), open), "a ( opens here and never closes")
	}
	w.values = map[string]binding{}
	from := open + 1
	for i, arg := range splitTop(m.code[from:end]) {
		at, to := from, from+len(arg)
		from = to + 1
		if strings.TrimSpace(arg) == "" {
			continue
		}
		unknown, err := r.setterArg(m, &w, i, arg, at, to)
		if err != nil {
			return w, false, err
		}
		if unknown != "" {
			w.unknown = confName(a) + "." + method + " with " + unknown
			return w, true, nil
		}
	}
	return w, true, nil
}

// setterArg reads argument i of a setter's call, arg, from offset at to
// to of m, into w: a keyword argument's key, or the keys of a mapping
// written as a literal first. It says what errata cannot list, "" when it
// lists all.
func (r *resolver) setterArg(m *module, w *write, i int, arg string, at, to int) (string, error) {
	if g := keyword.FindStringSubmatchIndex(arg); g != nil {
		v, err := r.piece(m, at+g[1]-1, to)
		w.set(arg[g[2]:g[3]], v)
		return "", err
	}
	if i > 0 || strings.HasPrefix(strings.TrimSpace(arg), "*") {
		return "an argument errata cannot list", nil
	}
	d, err := r.piece(m, at, to)
	if err != nil {
		return "", err
	}
	if _, isCall := d.tree.Called(d.node); isCall || d.node.NotLiteral || d.node.Shape != core.Mapping {
		return "a mapping errata cannot read", nil
	}
	for j, k := range d.node.Keys {
		w.set(k, binding{node: d.node.Vals[j], mod: d.mod, tree: d.tree})
	}
	return "", nil
}

// set records that w sets key k to v.
func (w *write) set(k string, v binding) {
	w.keys = append(w.keys, k)
	w.values[k] = v
}

// literalString reports whether n is a literal string.
func literalString(n *core.Node) bool {
	return scalarOf(n, core.TypeString) && !n.NotLiteral
}

// ctorWrite reads the keyword arguments of the constructor whose ( is at
// open that set a key or load a source.
func (r *resolver) ctorWrite(m *module, a app, open int) (write, error) {
	w := r.placed(m, open)
	end, ok := closing(m.code, open)
	if !ok {
		return w, m.lineError(core.LineOf([]byte(m.data), open), "a ( opens here and never closes")
	}
	w.values = map[string]binding{}
	from := open + 1
	for _, arg := range splitTop(m.code[from:end]) {
		at, to := from, from+len(arg)
		from = to + 1
		if strings.HasPrefix(strings.TrimSpace(arg), "*") {
			w.unknown = "the app's constructor with ** or *"
			return w, nil
		}
		if err := r.ctorArg(m, a, &w, arg, at, to); err != nil {
			return w, err
		}
	}
	return w, nil
}

// ctorArg reads the constructor's argument arg, from offset at to to of
// m, into w: a keyword that loads a source, or one that sets a key to a
// value that is not None. Any other argument sets nothing.
func (r *resolver) ctorArg(m *module, a app, w *write, arg string, at, to int) error {
	g := keyword.FindStringSubmatchIndex(arg)
	if g == nil {
		return nil
	}
	kw := arg[g[2]:g[3]]
	if slices.Contains(a.ctorSources, kw) {
		w.unknown, w.source = kw+"=", true
		return nil
	}
	key, ok := a.ctorKeys[kw]
	if !ok {
		return nil
	}
	v, err := r.piece(m, at+g[1]-1, to)
	if err != nil || scalarOf(v.node, core.TypeNull) && !v.node.NotLiteral {
		return err // __autoset sets nothing for None
	}
	w.set(key, v)
	return nil
}

// placed is a write at offset off of m, with the function that holds it
// and whether a condition rules it.
func (r *resolver) placed(m *module, off int) write {
	line := core.LineOf([]byte(m.data), off)
	scope, ruled := enclosing(m, line)
	return write{line: line, scope: scope, ruled: ruled}
}

// controls are the words whose block runs or not, more than once, or
// under a handler: a write in one may not be the app's last.
var controls = []string{"if", "elif", "else", "for", "while", "try", "except", "finally", "with", "match", "case", "async"}

// enclosing is the line of the def whose body holds line, 0 for the top of
// the file, and whether a control's block holds it: each line further out
// than the one before it, up from line, is a block's header.
func enclosing(m *module, line int) (scope int, ruled bool) {
	ls := lines(m.code)
	indent := indentOf(ls[line-1])
	for j := line - 2; j >= 0 && indent != 0; j-- {
		l := ls[j]
		if strings.TrimSpace(l) == "" || m.cont[j] || indentOf(l) >= indent {
			continue
		}
		indent = indentOf(l)
		def, control := header(l)
		if def && scope == 0 {
			scope = j + 1
		}
		ruled = ruled || control
	}
	return scope, ruled
}

// header reports whether line l, a block's header, opens a def or a
// control's block.
func header(l string) (def, control bool) {
	word := strings.Fields(l)[0]
	if strings.HasPrefix(word, "def") {
		return true, false
	}
	return false, slices.Contains(controls, strings.TrimRight(word, ":"))
}

// indentOf is the width of l's leading blanks.
func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }

// closing is the offset of the bracket that closes the one at open in
// code, false when none does.
func closing(code string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(code); i++ {
		if depth += depthStep[code[i]]; depth == 0 {
			return i, true
		}
	}
	return 0, false
}

// depthStep is what a byte adds to the depth of brackets: one for an
// opening bracket, minus one for a closing one.
var depthStep = [256]int{'(': 1, '[': 1, '{': 1, ')': -1, ']': -1, '}': -1}

// statementEnd is where the statement whose expression starts at off ends
// in code: at a line end outside brackets that no backslash continues, or
// at a ; outside brackets.
func statementEnd(code string, off int) int {
	depth := 0
	for i := off; i < len(code); i++ {
		depth += depthStep[code[i]]
		if depth <= 0 && endsStatement(code, off, i) {
			return i
		}
	}
	return len(code)
}

// endsStatement reports whether the byte at i of code, outside brackets,
// ends the statement whose expression starts at off: a ;, or a line end no
// backslash continues.
func endsStatement(code string, off, i int) bool {
	return code[i] == ';' || code[i] == '\n' && !strings.HasSuffix(strings.TrimRight(code[off:i], " \t"), `\`)
}

// piece is the value of the expression m writes from offset from to to,
// read by the literal reader at the line it stands on.
func (r *resolver) piece(m *module, from, to int) (binding, error) {
	for from < to && strings.IndexByte(" \t\n\\", m.data[from]) >= 0 {
		from++
	}
	line := core.LineOf([]byte(m.data), from)
	src := strings.Repeat("\n", line-1) + "__errata_piece__ = " + strings.TrimSpace(m.data[from:to]) + "\n"
	if err := r.spend(m.path, src); err != nil {
		return binding{}, err
	}
	tree, err := litparse.ParseMembers(m.path, python, []byte(src))
	if err != nil {
		return binding{}, err
	}
	n, ok := tree.Root.Field["__errata_piece__"]
	if !ok {
		n = computed(m.data[from:to], line)
	}
	within(n, line, core.LineOf([]byte(m.data), max(from, to-1)))
	return binding{node: n, mod: m, tree: tree}, nil
}

// within puts each node of n on a line from first to last, the lines the
// piece stands on: a string the piece leaves open ends on the line end the
// piece's source adds after it.
func within(n *core.Node, first, last int) {
	n.Line = min(max(n.Line, first), last)
	for _, v := range n.Vals {
		within(v, first, last)
	}
	for _, it := range n.Items {
		within(it, first, last)
	}
}
