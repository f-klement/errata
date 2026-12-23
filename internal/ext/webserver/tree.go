package webserver

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// token is a word of a file: what the tool reads, what the file writes,
// where it starts, whether the tool reads the written text as it stands,
// and whether it may stand for no argument or several once the tool
// expands it. unknown, when set, says why errata cannot give what the
// tool reads of it at all; such a token is not literal either, so no
// match decides on it.
type token struct {
	text    string
	raw     string
	file    string
	line    int
	literal bool
	spread  bool
	unknown string
}

// value is the token as an extract reply carries it: its text when
// literal, else the text as the file writes it, marked not literal; an
// error when errata cannot give it.
func (t token) value(conds []string) (wire.Value, error) {
	if err := t.known(); err != nil {
		return wire.Value{}, err
	}
	text := t.text
	if !t.literal {
		text = t.raw
	}
	v := wire.Value{Text: &text, File: t.file, Line: t.line, NotLiteral: !t.literal}
	if len(conds) > 0 {
		c := strings.Join(conds, ", then ")
		v.Condition = &c
	}
	return v, nil
}

// known is the error of a token errata cannot give, if t is one.
func (t token) known() error {
	if t.unknown == "" {
		return nil
	}
	return fmt.Errorf("%s: %s", t.at(), t.unknown)
}

// at is where t stands, for a message.
func (t token) at() string { return t.file + ":" + strconv.Itoa(t.line) }

// node is a directive: its name, its arguments, the directives of its
// block, and the conditions it is read under. unread says why errata
// cannot list every directive of the block, such as an include it was
// not sent; a step that looks in the block is then unknown.
type node struct {
	name     token
	args     []token
	block    []*node
	hasBlock bool
	unread   string
	conds    []string
	defaults *node  // for HAProxy, the section it inherits from
	unsure   string // for HAProxy, why errata cannot tell what it inherits
	origin   *node  // for HAProxy, the line an inherited copy stands for
	anyArg   bool   // a Caddy site: one argument in ( ) matches any address
}

// tree is a file read as the tool reads it, its top a node with no name.
// kids, when set, is how the dialect lists the directives of a name in a
// block: HAProxy's adds what a proxy inherits from its defaults. vet, when
// set, says why errata cannot tell what a step selects in n's block, given
// the step and kids, the directives kids listed for it: HAProxy's refuses
// a step through an option another name of the section also sets.
type tree struct {
	top  *node
	kids func(n *node, name string, all bool) ([]*node, error)
	vet  func(n *node, st step, kids []*node) error
}

// maxNodes is the most directives a tree may hold once includes and
// imports are read: a file that includes another many times over may
// grow past what its bytes suggest.
const maxNodes = 1 << 20

// children are the directives of n's block that the name selects, every
// one with all: an error when errata cannot list them, or cannot tell
// whether one is of the name.
func (t *tree) children(n *node, name string, all bool) ([]*node, error) {
	if t.kids != nil {
		return t.kids(n, name, all)
	}
	return plainChildren(n, name, all)
}

// plainChildren are the directives of n's own block of the name.
func plainChildren(n *node, name string, all bool) ([]*node, error) {
	if n.unread != "" {
		return nil, fmt.Errorf("%s, so errata cannot list the directives of %s", n.unread, n.where())
	}
	var out []*node
	for _, c := range n.block {
		switch {
		case all:
			out = append(out, c)
		case !c.name.literal:
			return nil, fmt.Errorf("%s: the directive's name %s is not literal, so errata cannot tell whether it is %s", c.name.at(), c.name.raw, strconv.Quote(name))
		case c.name.text == name:
			out = append(out, c)
		}
	}
	return out, nil
}

// where names n for a message: the top of the file, or a directive.
func (n *node) where() string {
	if n.name.file == "" {
		return "the top of the file"
	}
	return "the " + strconv.Quote(n.name.text) + " at " + n.name.at()
}

// selected is a directive a path reached and the conditions along the way.
type selected struct {
	n     *node
	conds []string
}

// selectValues reads the path in t: the arguments the path picks of each
// directive it reaches, in the file's order.
func (t *tree) selectValues(sel selector) ([]wire.Value, error) {
	cur := []selected{{n: t.top}}
	for _, st := range sel.steps {
		var err error
		if cur, err = t.stepFrom(cur, st); err != nil {
			return nil, err
		}
	}
	return collect(cur, sel.pick)
}

// stepFrom is the directives st selects in the blocks of cur.
func (t *tree) stepFrom(cur []selected, st step) ([]selected, error) {
	var next []selected
	for _, c := range cur {
		kids, err := t.children(c.n, st.name, st.all)
		if err != nil {
			return nil, err
		}
		if t.vet != nil {
			if err := t.vet(c.n, st, kids); err != nil {
				return nil, err
			}
		}
		for _, k := range kids {
			ok, err := t.keeps(k, st)
			if err != nil {
				return nil, err
			}
			if ok {
				next = append(next, selected{n: k, conds: joinConds(c.conds, k.conds)})
			}
		}
	}
	return next, nil
}

// collect is the arguments p picks of each directive of cur, refused past
// wire.MaxValues.
func collect(cur []selected, p pick) ([]wire.Value, error) {
	var values []wire.Value
	for _, c := range cur {
		vs, err := pickArgs(c, p)
		if err != nil {
			return nil, err
		}
		values = append(values, vs...)
		if len(values) > wire.MaxValues {
			return nil, fmt.Errorf("the path selects more than %d values", wire.MaxValues)
		}
	}
	return values, nil
}

// joinConds is outer's conditions, then those of inner it does not hold.
func joinConds(outer, inner []string) []string {
	out := append([]string(nil), outer...)
	for _, c := range inner {
		if !containsString(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// containsString reports whether ss holds s.
func containsString(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// keeps reports whether k passes the step's arguments and filters, or
// why errata cannot tell.
func (t *tree) keeps(k *node, st step) (bool, error) {
	args := st.args
	if k.anyArg && len(args) == 1 {
		ok, err := anyArgIs(k, args[0])
		if err != nil || !ok {
			return false, err
		}
		args = nil
	}
	if ok, err := argsMatch(k, args); err != nil || !ok {
		return false, err
	}
	return t.passesAll(k, st.filters)
}

// passesAll reports whether k passes every filter of fs, or why errata
// cannot tell.
func (t *tree) passesAll(k *node, fs []filter) (bool, error) {
	for _, f := range fs {
		ok, err := t.passes(k, f)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// argsMatch reports whether the first arguments of k are args, or why
// errata cannot tell.
func argsMatch(k *node, args []string) (bool, error) {
	for i, want := range args {
		if i >= len(k.args) {
			return false, nil
		}
		a := k.args[i]
		if err := spreadBefore(k, i); err != nil {
			return false, err
		}
		if err := a.known(); err != nil {
			return false, err
		}
		if !a.literal {
			return false, fmt.Errorf("%s: argument %d of %s, %s, is not literal, so errata cannot tell whether it is %s", a.at(), i, strconv.Quote(k.name.text), a.raw, strconv.Quote(want))
		}
		if a.text != want {
			return false, nil
		}
	}
	return true, nil
}

// anyArgIs reports whether an argument of k is want: one that is literal
// and equal decides it; otherwise one that is not literal leaves it
// unknown.
func anyArgIs(k *node, want string) (bool, error) {
	match, unsure := firstMatch(k.args, want)
	if match {
		return true, nil
	}
	if unsure != nil {
		return false, fmt.Errorf("%s: %s is not literal, so errata cannot tell whether %s is %s", unsure.at(), unsure.raw, strconv.Quote(k.name.text), strconv.Quote(want))
	}
	return false, nil
}

// passes reports whether the block of k holds a directive f.child with an
// argument equal to f.value. One that is literal and equal decides it;
// otherwise one that is not literal leaves it unknown.
func (t *tree) passes(k *node, f filter) (bool, error) {
	if !k.hasBlock && k.defaults == nil {
		return false, nil
	}
	kids, err := t.children(k, f.child, false)
	if err != nil {
		return false, err
	}
	var unsure *token
	for _, c := range kids {
		match, u := firstMatch(c.args, f.value)
		if match {
			return true, nil
		}
		if unsure == nil {
			unsure = u
		}
	}
	if unsure != nil {
		if err := unsure.known(); err != nil {
			return false, err
		}
		return false, fmt.Errorf("%s: %s is not literal, so errata cannot tell whether %s holds %s", unsure.at(), unsure.raw, strconv.Quote(f.child), strconv.Quote(f.value))
	}
	return false, nil
}

// firstMatch reports whether an argument of args is literal and want,
// and otherwise the first argument that is not literal, if any.
func firstMatch(args []token, want string) (bool, *token) {
	var unsure *token
	for i, a := range args {
		if a.literal && a.text == want {
			return true, nil
		}
		if !a.literal && unsure == nil {
			unsure = &args[i]
		}
	}
	return false, unsure
}

// spreadBefore is the error of an argument at or before index i of k that
// may stand for no argument or several, which leaves the argument at i
// unknown.
func spreadBefore(k *node, i int) error {
	for j := 0; j <= i && j < len(k.args); j++ {
		if a := k.args[j]; a.spread {
			return fmt.Errorf("%s: %s may stand for no argument or several once expanded, so errata cannot tell which argument of %s is number %d", a.at(), a.raw, strconv.Quote(k.name.text), i)
		}
	}
	return nil
}

// pickArgs is the arguments p picks of the directive c reached.
func pickArgs(c selected, p pick) ([]wire.Value, error) {
	k := c.n
	switch {
	case p.all:
		out := make([]wire.Value, 0, len(k.args))
		for _, a := range k.args {
			v, err := a.value(c.conds)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case p.set:
		return pickIndex(c, p.index)
	case len(k.args) != 1:
		return nil, fmt.Errorf("%s: the path ends at %s, which has %d arguments; add [n] for argument n, from 0, or [*] for every one", k.name.at(), strconv.Quote(k.name.text), len(k.args))
	case k.args[0].spread:
		return nil, spreadBefore(k, 0)
	}
	return one(k.args[0], c.conds)
}

// pickIndex is argument i of the directive c reached, from the end when
// negative, or none past the arguments. An argument at or before i that
// may stand for several makes it unknown, past the written arguments
// too, since the server may see more arguments than are written.
func pickIndex(c selected, i int) ([]wire.Value, error) {
	k := c.n
	if i < 0 {
		if err := spreadBefore(k, len(k.args)-1); err != nil {
			return nil, err
		}
		i += len(k.args)
	}
	if err := spreadBefore(k, i); err != nil {
		return nil, err
	}
	if i < 0 || i >= len(k.args) {
		return nil, nil
	}
	return one(k.args[i], c.conds)
}

// one is the value of a, the one argument a path picks, or why errata
// cannot give it.
func one(a token, conds []string) ([]wire.Value, error) {
	v, err := a.value(conds)
	if err != nil {
		return nil, err
	}
	return []wire.Value{v}, nil
}

// counter counts the directives a tree grows to, refusing past maxNodes.
type counter struct{ n int }

// add counts one directive more.
func (c *counter) add() error {
	c.n++
	if c.n > maxNodes {
		return fmt.Errorf("the files hold more than %d directives once includes and imports are read", maxNodes)
	}
	return nil
}
