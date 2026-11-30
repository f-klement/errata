package dotenv

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// jsOrder is keys, in the order they were first set, in the order a
// JavaScript object lists them, which for...in and Object.entries follow:
// each key that is an array index, 0 to 2^32-2 written without a leading
// zero, first, in numeric order, then the others as they were set.
func jsOrder(keys []string) []string {
	var index, other []string
	for _, k := range keys {
		if isArrayIndex(k) {
			index = append(index, k)
		} else {
			other = append(other, k)
		}
	}
	slices.SortFunc(index, func(a, b string) int {
		x, _ := strconv.ParseUint(a, 10, 64)
		y, _ := strconv.ParseUint(b, 10, 64)
		return cmp.Compare(x, y)
	})
	return append(index, other...)
}

// isArrayIndex reports whether k is the canonical text of an array index.
func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || k[0] == '0' && k != "0" {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 1<<32-1
}

// inherited are the names a plain JavaScript object, process.env among
// them, answers from Object.prototype: a reference to one that the file
// does not set reads a function, which dotenv-expand then writes into the
// value as its source text, or calls. The plugin refuses such a file.
var inherited = []string{
	"__proto__", "__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__",
	"constructor", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable", "toLocaleString",
	"toString", "valueOf",
}

// jsVal is a value dotenv-expand holds for a key, and whether it is the
// same whatever the environment holds.
type jsVal struct {
	s       string
	literal bool
}

// jsKeys are a file's keys as dotenv-expand holds them while it expands:
// parsed, the running values, each key's dotenv parse until its turn and
// then its expansion, and env, what process.env holds for a key the file
// sets. The environment holds nothing else errata knows of: a reference
// to a key the file does not set reads the environment, and its value is
// not literal.
type jsKeys struct {
	parsed map[string]jsVal
	env    map[string]string
}

// refusedName is the error of a reference to a name the plugin refuses:
// one JavaScript answers from Object.prototype.
func refusedName(line int, name string) error {
	return errAt(line, "a reference to %s, which the file does not set and JavaScript reads from Object.prototype", strconv.Quote(name))
}

// expandNode expands each value of k as dotenv-expand 11.0.7 does
// (lib/main.js, expand) after dotenv's config has put the file's keys in
// process.env, each key the environment did not already set: for each key
// in the object's order, its value is interpolated and then each \$ read
// as $.
func expandNode(k *keep, b *budget) ([]binding, error) {
	if err := refuseCycles(k); err != nil {
		return nil, err
	}
	js := jsKeys{parsed: map[string]jsVal{}, env: map[string]string{}}
	for _, key := range k.order {
		js.parsed[key] = jsVal{k.by[key].text, true}
		js.env[key] = k.by[key].text
	}
	for _, key := range jsOrder(k.order) {
		bd := k.by[key]
		v, err := js.interpolate(js.parsed[key].s, bd.line, 0, b)
		if err != nil {
			return nil, err
		}
		v.s = strings.ReplaceAll(v.s, `\$`, "$")
		if err := b.value(bd.line, v.s); err != nil {
			return nil, err
		}
		js.parsed[key] = v
		bd.text, bd.literal = v.s, v.literal
		k.by[key] = bd
	}
	return k.all(), nil
}

// expand11 is dotenv-expand 11.0.7's DOTENV_SUBSTITUTION_REGEX, without
// its (?!\() after the $, which can never hold: what follows the $ is { or
// a key's character, and ( is neither. Go's regexp picks the submatches a
// backtracking engine does.
var expand11 = regexp.MustCompile(`(\\)?(\$)(\{?)([\w.]+)(?::?-((?:\$\{(?:\$\{(?:\$\{[^}]*\}|[^}])*\}|[^}])*\}|[^}])+))?(\}?)`)

// maxDepth is how deep interpolate may call itself. node stops it with a
// RangeError some thousands of calls deep, which ends the load; a real
// file nests a few levels.
const maxDepth = 200

// interpolate is dotenv-expand's interpolate of value: each match of the
// expression replaced, and the result literal when no replacement read
// the environment.
func (js jsKeys) interpolate(value string, line, depth int, b *budget) (jsVal, error) {
	if depth > maxDepth {
		return jsVal{}, errAt(line, "the references expand more than %d levels deep, the limit", maxDepth)
	}
	if err := b.spend(len(value) + 1); err != nil {
		return jsVal{}, err
	}
	var out strings.Builder
	last, literal := 0, true
	for _, m := range expand11.FindAllStringSubmatchIndex(value, -1) {
		out.WriteString(value[last:m[0]])
		last = m[1]
		if m[2] >= 0 {
			out.WriteString(value[m[0]+1 : m[1]])
			continue
		}
		def := ""
		if m[10] >= 0 {
			def = value[m[10]:m[11]]
		}
		r, err := js.replace(value, value[m[8]:m[9]], def, line, depth, b)
		if err != nil {
			return jsVal{}, err
		}
		literal = literal && r.literal
		out.WriteString(r.s)
		if err := b.value(line, out.String()); err != nil {
			return jsVal{}, err
		}
	}
	out.WriteString(value[last:])
	return jsVal{out.String(), literal}, nil
}

// replace is the replacement of one unescaped reference to key, with its
// default def, in value: process.env's value for the key when it has one,
// as it is when the running value is still the same and interpolated when
// not; else the running value interpolated, unless it is value itself;
// else the default, interpolated when it starts with $; else "". A key the
// file does not set reads the environment: its replacement is the one an
// empty environment gives, not literal, and so is every replacement that
// compares a running value that is not literal. Each is still computed as
// an empty environment computes it, so a reference that recurses without
// end there is refused as dotenv-expand's RangeError ends the load.
func (js jsKeys) replace(value, key, def string, line, depth int, b *budget) (jsVal, error) {
	env, ok := js.env[key]
	if !ok && slices.Contains(inherited, key) {
		return jsVal{}, refusedName(line, key)
	}
	parsed := js.parsed[key]
	r, err := js.resolve(value, env, parsed.s, def, line, depth, b)
	r.literal = r.literal && ok && parsed.literal
	return r, err
}

// resolve is the value a reference takes, from what process.env holds for
// its key, env, and the key's running value, parsed: env as it is when it
// is the parsed value, else env interpolated, else the parsed value
// interpolated when it is not value itself, else the default def,
// interpolated when it starts with $.
func (js jsKeys) resolve(value, env, parsed, def string, line, depth int, b *budget) (jsVal, error) {
	switch {
	case env != "" && env == parsed:
		return jsVal{env, true}, nil
	case env != "":
		return js.interpolate(env, line, depth+1, b)
	case parsed != "" && parsed != value:
		return js.interpolate(parsed, line, depth+1, b)
	case strings.HasPrefix(def, "$"):
		return js.interpolate(def, line, depth+1, b)
	}
	return jsVal{s: def, literal: true}, nil
}

// refuseCycles refuses a file in which a key's value references, through
// the values of the file, the key itself and also a name the file does
// not set, when a key that comes after it in the object's order reaches
// it. dotenv-expand reads each reference to a key from process.env,
// which holds the value as dotenv parsed it, and interpolates that again
// whenever it differs from the key's running value. Until the key itself
// is expanded the two agree and the reference stops there; a key expanded
// after it reads it through process.env again, and once the environment
// sets the name the cycle reads, the two can differ at every turn and the
// load ends in a RangeError: A=$X${A} with B=$A after it fails so once X
// is set. A value the program may never get is not one errata can vouch
// for, so the file is refused. Such a file with no key after the cycle
// that reaches it, A=$X${A} alone, loads in every environment whose
// values hold no reference; one that holds a reference dotenv-expand
// expands again, which can loop through the file or itself and fail the
// load of any file that reads it, and docs/reference.md states that
// errata takes the environment to hold none. A refusal is always sound.
// A cycle that reads no environment, such as A=$A, expands the same in
// every environment and is read.
func refuseCycles(k *keep) error {
	g := refGraph{refs: map[string][]string{}, index: map[string]int{}, low: map[string]int{}, onStack: map[string]bool{}, env: map[string]bool{}, comp: map[string]int{}}
	for _, key := range k.order {
		g.refs[key] = references(k.by[key].text)
	}
	for _, key := range k.order {
		if _, seen := g.index[key]; !seen {
			g.visit(key)
		}
	}
	refused := g.reachedLater(jsOrder(k.order))
	for _, key := range k.order {
		if refused[key] {
			return errAt(k.by[key].line, "%s is on a reference cycle that reads the environment, which dotenv-expand can interpolate without end, as the environment decides", strconv.Quote(key))
		}
	}
	return nil
}

// references are the names value references, those in its defaults
// among them, whether or not dotenv-expand comes to read them.
func references(value string) []string {
	var out []string
	for _, m := range expand11.FindAllStringSubmatchIndex(value, -1) {
		if m[2] >= 0 {
			continue
		}
		out = append(out, value[m[8]:m[9]])
		if m[10] >= 0 {
			out = append(out, references(value[m[10]:m[11]])...)
		}
	}
	return out
}

// refGraph is Tarjan's search for the strongly connected components of the
// graph from each key to the names its value references. env is whether a
// key reaches a name the file does not set; comps are the components in
// the order the search closes them, each before any that reaches it, and
// comp is the index of each key's.
type refGraph struct {
	refs       map[string][]string
	index, low map[string]int
	onStack    map[string]bool
	stack      []string
	next       int
	env        map[string]bool
	comps      [][]string
	comp       map[string]int
}

// visit runs the search from root, with a stack of its own rather than
// Go's, since a file's chain of references can be as long as the file
// has lines. Each frame is a key and the next of its references to
// follow; a key not yet seen is opened and followed first, and a key whose
// references are all followed closes its component when it is the root
// of one, and is then followed from the key that reached it.
func (g *refGraph) visit(root string) {
	g.open(root)
	call := []refFrame{{key: root}}
	for len(call) > 0 {
		top := &call[len(call)-1]
		if top.next < len(g.refs[top.key]) {
			r := g.refs[top.key][top.next]
			top.next++
			if g.unseen(r) {
				g.open(r)
				call = append(call, refFrame{key: r})
			} else {
				g.follow(top.key, r)
			}
			continue
		}
		key := top.key
		call = call[:len(call)-1]
		if g.low[key] == g.index[key] {
			g.close(key)
		}
		if len(call) > 0 {
			g.follow(call[len(call)-1].key, key)
		}
	}
}

// refFrame is a key of visit's stack, and the index of the next of its
// references to follow.
type refFrame struct {
	key  string
	next int
}

// open numbers key and puts it on the stack of its component.
func (g *refGraph) open(key string) {
	g.index[key], g.low[key] = g.next, g.next
	g.next++
	g.stack = append(g.stack, key)
	g.onStack[key] = true
}

// unseen is whether r is a key of the file the search has not yet opened.
func (g *refGraph) unseen(r string) bool {
	_, set := g.refs[r]
	_, seen := g.index[r]
	return set && !seen
}

// follow is the edge from key to the name r, once r is opened when the
// file sets it: a name the file does not set reads the environment; a key
// still on the stack is in key's component. A key whose component is
// closed has its env settled, which key then reaches.
func (g *refGraph) follow(key, r string) {
	if _, set := g.refs[r]; !set {
		g.env[key] = true
		return
	}
	if g.onStack[r] {
		g.low[key] = min(g.low[key], g.low[r])
		return
	}
	g.env[key] = g.env[key] || g.env[r]
}

// close pops the component whose root is root. Every key in it reaches
// what any of them reaches.
func (g *refGraph) close(root string) {
	i := len(g.stack) - 1
	for g.stack[i] != root {
		i--
	}
	members := slices.Clone(g.stack[i:])
	g.stack = g.stack[:i]
	env := false
	for _, m := range members {
		g.onStack[m] = false
		env = env || g.env[m]
	}
	for _, m := range members {
		g.env[m] = env
		g.comp[m] = len(g.comps)
	}
	g.comps = append(g.comps, members)
}

// reachedLater is the keys of each component that is a cycle reading the
// environment and that a key later in order reaches through one reference
// or more. A component of more keys is always reached so, from its last
// key; one key that references itself is reached so when a later key
// leads to it. One pass over the components, each before those it
// reaches, carries to each the latest position of a key that reaches it.
func (g *refGraph) reachedLater(order []string) map[string]bool {
	pos := map[string]int{}
	for i, key := range order {
		pos[key] = i
	}
	reach := make([]int, len(g.comps))
	for i := range reach {
		reach[i] = -1
	}
	refused := map[string]bool{}
	for i := len(g.comps) - 1; i >= 0; i-- {
		members := g.comps[i]
		last := reach[i]
		for _, m := range members {
			last = max(last, pos[m])
		}
		g.spread(members, i, last, reach)
		g.refuse(members, reach[i] > pos[members[0]], refused)
	}
	return refused
}

// refuse marks refused each of a component's members when it is a cycle
// that reads the environment and a key later than one of them reaches it:
// always for more keys than one, and for one key that references itself
// when reachedAfter, a key after it reaching it from outside.
func (g *refGraph) refuse(members []string, reachedAfter bool, refused map[string]bool) {
	cycle := len(members) > 1 || slices.Contains(g.refs[members[0]], members[0])
	later := len(members) > 1 || reachedAfter
	for _, m := range members {
		refused[m] = cycle && later && g.env[m]
	}
}

// spread carries last, the latest position of a key that reaches the
// component i or is in it, to each other component its members reference.
func (g *refGraph) spread(members []string, i, last int, reach []int) {
	for _, m := range members {
		for _, r := range g.refs[m] {
			if c, set := g.comp[r]; set && c != i {
				reach[c] = max(reach[c], last)
			}
		}
	}
}
