package prometheus

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// route is a route of Alertmanager's tree: its mapping, the route above
// it, nil for the root, its path from the top of the file, its matchers
// and whether it sets continue.
type route struct {
	n         *node
	parent    *route
	path      string
	matchers  []matcher
	continues bool
	children  []*route
}

// inherited are the keys a route takes from the route above it when it
// sets none, with the default the root takes when it sets none.
var inherited = map[string]string{"receiver": "", "group_by": "", "group_wait": "30s", "group_interval": "5m", "repeat_interval": "4h"}

// routeTree reads the route of cfg, refusing a tree Alertmanager refuses:
// a root with no receiver, or with matchers or continue, and a matcher it
// cannot read.
func routeTree(file string, cfg *node) (*route, error) {
	n, err := mapOf(file, cfg, "route")
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, fmt.Errorf("%s: has no route, which Alertmanager requires", file)
	}
	root, err := newRoute(file, n, nil, "route", 0)
	switch {
	case err != nil:
		return nil, err
	case !root.sets("receiver"):
		return nil, fmt.Errorf("%s:%d: the root route names no receiver, which Alertmanager requires", file, n.line)
	case len(root.matchers) > 0:
		return nil, fmt.Errorf("%s:%d: the root route has matchers, which Alertmanager refuses", file, n.line)
	case root.continues:
		return nil, fmt.Errorf("%s:%d: the root route sets continue, which Alertmanager refuses", file, n.line)
	}
	return root, nil
}

// newRoute reads the route n below parent, and the routes below it.
func newRoute(file string, n *node, parent *route, path string, depth int) (*route, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%s:%d: routes nested more than %d levels deep, the limit", file, n.line, maxDepth)
	}
	r := &route{n: n, parent: parent, path: path}
	var err error
	if r.matchers, err = routeMatchers(file, n); err != nil {
		return nil, err
	}
	if r.continues, err = boolOf(file, n, "continue"); err != nil {
		return nil, err
	}
	children, err := listOf(file, n, "routes")
	if err != nil {
		return nil, err
	}
	for i, c := range children {
		if c.kind != mappingNode {
			return nil, fmt.Errorf("%s:%d: an item of routes is no route", file, c.line)
		}
		child, err := newRoute(file, c, r, path+".routes["+strconv.Itoa(i)+"]", depth+1)
		if err != nil {
			return nil, err
		}
		r.children = append(r.children, child)
	}
	return r, nil
}

// routeMatchers are the matchers of the route n: each item of matchers,
// then match's labels and match_re's, which Alertmanager still reads.
func routeMatchers(file string, n *node) ([]matcher, error) {
	items, err := listOf(file, n, "matchers")
	if err != nil {
		return nil, err
	}
	var out []matcher
	for _, item := range items {
		if item.kind != scalarNode {
			return nil, fmt.Errorf("%s:%d: an item of matchers is no matcher", file, item.line)
		}
		ms, err := parseMatchers(item.text)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: the matcher %s: %w", file, item.line, q(item.text), err)
		}
		out = append(out, ms...)
	}
	labels, err := labelMatchers(file, n)
	return append(out, labels...), err
}

// labelMatchers are the matchers of the route n's match and match_re, a
// label's value each, which Alertmanager still reads.
func labelMatchers(file string, n *node) ([]matcher, error) {
	var out []matcher
	for _, f := range []struct{ key, op string }{{"match", "="}, {"match_re", "=~"}} {
		m, err := mapOf(file, n, f.key)
		if err != nil {
			return nil, err
		}
		for i, k := range m.keysOf() {
			v := m.vals[i]
			mt, err := newMatcher(k.text, f.op, v.text)
			if err != nil || v.kind != scalarNode {
				return nil, fmt.Errorf("%s:%d: %s %s: %s is no value a label is matched with", file, v.line, f.key, k.text, q(v.text))
			}
			out = append(out, mt)
		}
	}
	return out, nil
}

// keysOf is a mapping's keys, and nil for anything else.
func (n *node) keysOf() []*node {
	if n == nil || n.kind != mappingNode {
		return nil
	}
	return n.keys
}

// match is the routes labels reach below and at r, as Alertmanager's
// dispatcher finds them: none when r's matchers do not hold; else each
// child's routes in order, stopping after the first child that matches
// unless it sets continue; and r itself when no child matches.
func (r *route) match(labels map[string]string) []*route {
	for _, m := range r.matchers {
		if !m.matches(labels) {
			return nil
		}
	}
	var all []*route
	for _, c := range r.children {
		found := c.match(labels)
		all = append(all, found...)
		if found != nil && !c.continues {
			break
		}
	}
	if len(all) == 0 {
		return []*route{r}
	}
	return all
}

// sets reports whether r sets the key name itself. An empty receiver sets
// none: Alertmanager's NewRoute takes the parent's receiver for a route
// whose receiver is "".
func (r *route) sets(name string) bool {
	v := r.n.get(name)
	return v != nil && (name != "receiver" || v.kind != scalarNode || v.text != "")
}

// owner is the route at or above r that sets the key name, which r takes
// when name is inherited, and nil when none does.
func (r *route) owner(name string) *route {
	_, inherits := inherited[name]
	for at := r; at != nil; at = at.parent {
		if at.sets(name) {
			return at
		}
		if !inherits {
			return nil
		}
	}
	return nil
}

// each calls f with r and every route below it, depth first, in the
// file's order.
func (r *route) each(f func(*route) error) error {
	if err := f(r); err != nil {
		return err
	}
	for _, c := range r.children {
		if err := c.each(f); err != nil {
			return err
		}
	}
	return nil
}

// read is the values s selects in files, in the files' order and each
// file's order, and why it found none.
func (s *amSpec) read(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	c := newCollector(maxBytes)
	for _, f := range files {
		cfg, err := config(f, maxBytes)
		if err == nil {
			err = s.readConfig(c, f.Path, cfg)
		}
		if err != nil {
			return nil, "", err
		}
	}
	return c.values, c.why(), nil
}

// readConfig adds the values s selects in the configuration cfg of file.
func (s *amSpec) readConfig(c *collector, file string, cfg *node) error {
	r := s.raw
	switch {
	case r.Names != nil && *r.Names == "receivers":
		return c.receiverNames(file, cfg)
	case r.Names != nil:
		return c.routeReceivers(file, cfg)
	case r.Receiver != nil:
		return s.readReceivers(c, file, cfg)
	case r.Route != nil:
		return s.readRoutes(c, file, cfg)
	}
	return c.walk(start{file: file, fans: fans(s.key)}, cfg, s.key, walking{})
}

// receivers are the receivers of cfg by name, in its order, refusing one
// with no name and a name two share, as Alertmanager does.
func receivers(file string, cfg *node) ([]*node, error) {
	items, err := listOf(file, cfg, "receivers")
	if err != nil {
		return nil, err
	}
	var out []*node
	seen := map[string]bool{}
	for _, r := range items {
		name := r.get("name")
		if name == nil || name.kind != scalarNode {
			return nil, fmt.Errorf("%s:%d: a receiver has no name, which Alertmanager requires", file, r.line)
		}
		if seen[name.text] {
			return nil, fmt.Errorf("%s:%d: two receivers are named %s, which Alertmanager refuses", file, name.line, q(name.text))
		}
		seen[name.text] = true
		out = append(out, r)
	}
	return out, nil
}

// readReceivers adds the values s's key selects in each receiver s names.
func (s *amSpec) readReceivers(c *collector, file string, cfg *node) error {
	rs, err := receivers(file, cfg)
	if err != nil {
		return err
	}
	for _, r := range rs {
		name := r.get("name").text
		if *s.raw.Receiver != "*" && *s.raw.Receiver != name {
			continue
		}
		st := start{file: file, where: "receiver " + q(name), fans: *s.raw.Receiver == "*" || fans(s.key)}
		if err := c.walk(st, r, s.key, walking{}); err != nil {
			return err
		}
	}
	return nil
}

// readRoutes adds the values s's key selects in each route s's label set
// reaches: the key the route sets, or for an inherited key the one the
// nearest route above it sets.
func (s *amSpec) readRoutes(c *collector, file string, cfg *node) error {
	root, err := routeTree(file, cfg)
	if err != nil {
		return err
	}
	reached := root.match(s.labels)
	for _, r := range reached {
		owner := r
		if s.key[0].kind == stepName {
			owner = r.owner(s.key[0].name)
		}
		if owner == nil {
			s.hintDefault(c, r)
			continue
		}
		st := start{file: file, where: "route " + r.path, fans: len(reached) > 1 || fans(s.key)}
		if err := c.walk(st, owner.n, s.key, walking{}); err != nil {
			return err
		}
	}
	return nil
}

// hintDefault says, when s's key is one a route inherits and no route on
// r's way sets, that it is Alertmanager's default.
func (s *amSpec) hintDefault(c *collector, r *route) {
	if inherited[s.key[0].name] == "" {
		return
	}
	c.hint(r.path + " and the routes above it set no " + s.key[0].name + ", so it is Alertmanager's default, " + inherited[s.key[0].name] + ", which no line holds")
}

// receiverNames adds the name of each receiver.
func (c *collector) receiverNames(file string, cfg *node) error {
	rs, err := receivers(file, cfg)
	if err != nil {
		return err
	}
	key := "name"
	for _, r := range rs {
		n := r.get(key)
		if err := c.add(file, n.line, n.text, !n.literal(), &key, nil); err != nil {
			return err
		}
	}
	return nil
}

// routeReceivers adds the receiver each route of the tree names itself,
// the root's first; a route whose receiver is "" names none.
func (c *collector) routeReceivers(file string, cfg *node) error {
	root, err := routeTree(file, cfg)
	if err != nil {
		return err
	}
	key := "receiver"
	return root.each(func(r *route) error {
		if !r.sets(key) {
			return nil
		}
		n := r.n.get(key)
		if n.kind != scalarNode {
			return errors.New(file + ":" + strconv.Itoa(n.line) + ": the receiver of " + r.path + " is no name")
		}
		cond := r.path
		return c.add(file, n.line, n.text, !n.literal(), &key, &cond)
	})
}
