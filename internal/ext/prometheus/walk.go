package prometheus

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// collector gathers the values of one request, held to wire.MaxValues and
// to max_bytes of text, keys and conditions in all, and its walks to one
// node for each byte of max_bytes, and the reasons a selection found no
// value, which a no_value reply names.
type collector struct {
	values []wire.Value
	bytes  int64
	visits int64
	hints  []string
}

// newCollector is a collector for a request of max_bytes maxBytes.
func newCollector(maxBytes int64) *collector {
	return &collector{values: []wire.Value{}, bytes: maxBytes, visits: maxBytes}
}

// hint adds why a selection may have found no value, once.
func (c *collector) hint(why string) {
	if !slices.Contains(c.hints, why) {
		c.hints = append(c.hints, why)
	}
}

// why is the hints as a no_value reply ends with them.
func (c *collector) why() string {
	if len(c.hints) == 0 {
		return ""
	}
	return "; " + strings.Join(c.hints, "; ")
}

// add appends a value at file and line, refusing it past the bounds.
func (c *collector) add(file string, line int, text string, notLiteral bool, key, condition *string) error {
	if len(c.values) >= wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit", file, line, wire.MaxValues)
	}
	c.bytes -= int64(len(text))
	for _, s := range []*string{key, condition} {
		if s != nil {
			c.bytes -= int64(len(*s))
		}
	}
	if c.bytes < 0 {
		return fmt.Errorf("%s:%d: the values pass max_bytes in all; raise max_bytes to read them", file, line)
	}
	c.values = append(c.values, wire.Value{Text: &text, File: file, Line: line, NotLiteral: notLiteral, Key: key, Condition: condition})
	return nil
}

// visit spends one node of the walk's budget.
func (c *collector) visit(file string, line int) error {
	if c.visits--; c.visits < 0 {
		return fmt.Errorf("%s:%d: the walk visits more nodes than max_bytes allows; raise max_bytes to read this file", file, line)
	}
	return nil
}

// templates says which scalars below a node the tool reads as a template:
// sign is the text that marks one, "{{" for a Go template and "$" for an
// environment variable, or "" for none; below is the templates of the
// value of a key, nil for none.
type templates struct {
	sign  string
	below func(name string) templates
}

// child is the templates below the key name.
func (t templates) child(name string) templates {
	if t.below == nil {
		return templates{}
	}
	return t.below(name)
}

// everywhere marks sign in every scalar below.
func everywhere(sign string) templates {
	return templates{sign: sign, below: func(string) templates { return everywhere(sign) }}
}

// under marks sign below any of the keys names, and nothing elsewhere.
func under(sign string, names ...string) templates {
	return templates{below: func(name string) templates {
		if slices.Contains(names, name) {
			return everywhere(sign)
		}
		return templates{}
	}}
}

// trail is the steps a walk took from where it started, the last first,
// written out only for a value, so a deep walk costs its nodes and not its
// depth.
type trail struct {
	up *trail
	st step
}

// text writes the trail as a key, from where the walk started.
func (t *trail) text() string {
	var steps []step
	for ; t != nil; t = t.up {
		steps = append(steps, t.st)
	}
	slices.Reverse(steps)
	return pathText(steps)
}

// start is where a walk starts: its file, the selection as a value's
// condition names it, whether every value names its condition, and the
// templates below.
type start struct {
	file  string
	where string
	fans  bool
	tpl   templates
}

// walking is one walk's state at a node: the steps it took, the templates
// that apply, and the key the value is set under.
type walking struct {
	t   *trail
	tpl templates
	key *string
}

// walk adds the scalars that steps select from n. A step that finds no
// key or item adds nothing; a null adds nothing, as the tools read it as a
// key left out. A key that ends at a mapping or a list is an error, since
// it holds no value to compare, and so is a step n's shape cannot take,
// since the tools refuse a value of the wrong shape where they read
// another.
func (c *collector) walk(s start, n *node, steps []step, w walking) error {
	if err := c.visit(s.file, n.line); err != nil {
		return err
	}
	if len(steps) == 0 {
		return c.leaf(s, n, w)
	}
	if n.null {
		return nil
	}
	st := steps[0]
	if err := s.takes(n, st, w.t); err != nil {
		return err
	}
	switch st.kind {
	case stepName:
		return c.name(s, n, steps, w, st.name)
	case stepIndex:
		if st.index < len(n.vals) {
			return c.walk(s, n.vals[st.index], steps[1:], walking{&trail{w.t, st}, w.tpl, w.key})
		}
		return nil
	default: // stepAll
		return c.all(s, n, steps[1:], w)
	}
}

// stepShapes are the shape each step takes, and none for [*], which takes
// a mapping or a list.
var stepShapes = map[stepKind]nodeKind{stepName: mappingNode, stepIndex: sequenceNode}

// stepWords name a step in a message.
var stepWords = map[stepKind]string{stepName: "key ", stepIndex: "item ", stepAll: "items for "}

// takes refuses the step st at n, which the walk reached by t, when n's
// shape has no such step: a name of a scalar or a list, an index of a
// scalar or a mapping, and [*] of a scalar.
func (s start) takes(n *node, st step, t *trail) error {
	k, one := stepShapes[st.kind]
	if one && n.kind == k || !one && n.kind != scalarNode {
		return nil
	}
	place := s.label(t)
	if place == "" {
		place = "the top"
	}
	return fmt.Errorf("%s:%d: %s is %s, which has no %s%s", s.file, n.line, place, shapes[n.kind], stepWords[st.kind], pathText([]step{st}))
}

// name walks on to the value of the key name in n.
func (c *collector) name(s start, n *node, steps []step, w walking, name string) error {
	v := n.get(name)
	if v == nil {
		return nil
	}
	return c.walk(s, v, steps[1:], walking{&trail{w.t, nameStep(name)}, w.tpl.child(name), &name})
}

// all walks on to every value of the mapping n, or every item of the list.
func (c *collector) all(s start, n *node, rest []step, w walking) error {
	for i, v := range n.vals {
		next := walking{&trail{w.t, step{kind: stepIndex, index: i}}, w.tpl, w.key}
		if n.kind == mappingNode {
			k := n.keys[i].text
			next = walking{&trail{w.t, nameStep(k)}, w.tpl.child(k), &k}
		}
		if v.null {
			continue
		}
		if err := c.walk(s, v, rest, next); err != nil {
			return err
		}
	}
	return nil
}

// leaf adds n, where a walk's steps end, or refuses a mapping or a list.
func (c *collector) leaf(s start, n *node, w walking) error {
	switch {
	case n.kind == mappingNode:
		return fmt.Errorf("%s:%d: %s selects a mapping, which holds no value to compare; name one of its keys, or [*] for each", s.file, n.line, s.label(w.t))
	case n.kind == sequenceNode:
		return fmt.Errorf("%s:%d: %s selects a list, which holds no value to compare; name an item, such as [0], or [*] for each", s.file, n.line, s.label(w.t))
	case n.null:
		return nil
	}
	notLiteral := !n.literal() || w.tpl.sign != "" && strings.Contains(n.text, w.tpl.sign)
	var cond *string
	if s.fans {
		text := s.label(w.t)
		cond = &text
	}
	return c.add(s.file, n.line, n.text, notLiteral, w.key, cond)
}

// label names the place a walk reached: the selection, then the key the
// trail took.
func (s start) label(t *trail) string {
	key := t.text()
	switch {
	case s.where == "":
		return key
	case key == "":
		return s.where
	}
	return s.where + ", " + key
}

// q is s in double quotes, as a message names a name.
func q(s string) string { return strconv.Quote(s) }

// fans reports whether steps may select many values: one holds [*].
func fans(steps []step) bool {
	return slices.ContainsFunc(steps, func(st step) bool { return st.kind == stepAll })
}
