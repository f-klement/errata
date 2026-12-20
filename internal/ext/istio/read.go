package istio

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/workload"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the values s selects in files, or why there is none (for a reply
// with no value), or the error that makes the rule unknown.
func (s spec) read(files []wire.File, maxBytes int64) ([]wire.Value, string, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, "", err
	}
	m, err := load(files, maxBytes)
	if err != nil {
		return nil, "", err
	}
	out := &output{limit: maxBytes, values: []wire.Value{}}
	if s.names != "" {
		err = s.list(m, out)
		return out.values, "the files hold nothing " + s.names + " lists, in " + in(files), err
	}
	matched, err := s.selected(m, x, out)
	if matched == 0 {
		return out.values, "no " + s.String() + " in " + in(files), err
	}
	objects := "the 1 object that is"
	if matched > 1 {
		objects = fmt.Sprintf("the %d objects that are", matched)
	}
	return out.values, fmt.Sprintf("the key %s selects nothing in %s %s", core.Quote(s.keyText), objects, s), err
}

// in names files for a message.
func in(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}

// selected adds the values the key selects in each object s selects, in
// the files' order, each object read in the file x holds it in, and
// returns how many objects it selected. A value of an object chosen by a
// field the file only computes is not literal, and so is one a template
// file computes.
func (s spec) selected(m *mesh, x *sent.Files, out *output) (int, error) {
	spent := &core.Spent{}
	matched := 0
	for _, o := range m.objs {
		ok, maybe := s.matches(o)
		if !ok {
			continue
		}
		matched++
		f, _ := x.File(o.file)
		if err := s.readObject(o, f.Data, maybe, spent, out); err != nil {
			return matched, err
		}
	}
	return matched, nil
}

// readObject adds the values the key selects in o, whose file's bytes are
// data, all of them not literal when maybe is set, and each a template
// computes not literal. With route, the destinations of a route whose name
// the file only computes may be the route named, so their values are read
// as not literal too.
func (s spec) readObject(o *object, data []byte, maybe bool, spent *core.Spent, out *output) error {
	sure, unsure, err := s.roots(o)
	if err != nil {
		return err
	}
	if err := s.readRoots(o, data, sure, maybe, spent, out); err != nil {
		return err
	}
	return s.readRoots(o, data, unsure, true, spent, out)
}

// readRoots adds the values the key selects under roots, nodes of o, as
// readObject does.
func (s spec) readRoots(o *object, data []byte, roots []*core.Node, maybe bool, spent *core.Spent, out *output) error {
	if len(roots) == 0 {
		return nil
	}
	src := core.Source{File: o.file, Limit: out.limit}
	vs, err := src.EmbeddedValues(s.key, core.Embedding{}, core.Reading{Last: core.LastLine(data)}, spent, roots...)
	if err != nil {
		return spent.SharedAliases(err)
	}
	for i := range vs {
		vs[i].NotLiteral = vs[i].NotLiteral || maybe || helmTemplated(vs[i].Text)
	}
	if vs, err = workload.MarkTemplated(o.file, data, vs); err != nil {
		return err
	}
	return out.addAll(vs)
}

// matches reports whether s selects o, and whether it may only: o's kind,
// a field s chooses it by or the mapping above that field is one the file
// only computes, so the
// program that loads the file may make it the object s names, and its
// values are read, not literal.
func (s spec) matches(o *object) (bool, bool) {
	if o.kind != s.kind && o.kind != "" {
		return false, false
	}
	maybe := o.kind == ""
	meta := o.node.Member("metadata")
	for _, c := range []struct {
		want, got    string
		node, parent *core.Node
	}{{s.sel.namespace, o.ns, meta.Member("namespace"), meta}, {s.sel.name, o.name, meta.Member("name"), meta}, {s.selHost(o), s.objHost(o), o.spec.Member("host"), o.node.Member("spec")}} {
		switch {
		case c.want == "":
		case slices.ContainsFunc([]*core.Node{c.node, c.parent, meta}, o.marks.computed):
			maybe = true
		case c.want != c.got:
			return false, false
		}
	}
	return true, maybe
}

// selHost is the host s selects a DestinationRule by, read in o's
// namespace as Istio reads a short host, or "" when s names none.
func (s spec) selHost(o *object) string {
	if s.sel.host == "" {
		return ""
	}
	return resolveShort(s.sel.host, o.ns, s.domain)
}

// objHost is o's spec.host read in its namespace.
func (s spec) objHost(o *object) string {
	return resolveShort(text(o.spec, "host"), o.ns, s.domain)
}

// roots are the nodes of o the key is read in: its spec, or with route
// each destination of its routes that route names (routeItems), those of
// a route that may be the one named apart. A spec the file only computes,
// such as spec: !Include s.yaml, is an error: the key may select anything
// in it.
func (s spec) roots(o *object) ([]*core.Node, []*core.Node, error) {
	if s.route == "" {
		if n := o.node.Member("spec"); present(n) && o.marks.computed(n) {
			return nil, nil, fmt.Errorf("%s:%d: the spec of %s is the value %s, which the file only computes; errata cannot read the key %s in it, so it refuses", o.file, n.Line, o, core.Quote(n.Text), core.Quote(s.keyText))
		}
		if o.spec == nil {
			return nil, nil, nil
		}
		return []*core.Node{o.spec}, nil, nil
	}
	return routeItems(o, s.route)
}

// routeItems are the items of the route lists of o's routes: every http,
// tcp and tls route's for "*", else those of the http routes named name,
// and apart those of an http route whose name the file only computes,
// which may be name. A list on the way that the file only computes is an
// error, as for the lists (routeLists).
func routeItems(o *object, name string) ([]*core.Node, []*core.Node, error) {
	lists, err := routeLists(o)
	if err != nil {
		return nil, nil, err
	}
	var sure, unsure []*core.Node
	for _, l := range lists {
		switch {
		case name == "*":
			sure = append(sure, l.items...)
		case l.sec != "http":
		case o.marks.computed(l.route.Member("name")):
			unsure = append(unsure, l.items...)
		case text(l.route, "name") == name:
			sure = append(sure, l.items...)
		}
	}
	return sure, unsure, nil
}

// routeList is the route list of one of a VirtualService's routes, in the
// section sec, http, tcp or tls.
type routeList struct {
	sec   string
	route *core.Node
	items []*core.Node
}

// routeLists are the route lists of vs's routes, its http, tcp and tls
// routes in turn, in the file's order. A spec, a section, a route, a route
// list or an item of one that the file only computes, such as http:
// !Include routes.yaml, is an error (hidden): it may name any host.
func routeLists(vs *object) ([]routeList, error) {
	if err := hidden(vs, vs.node.Member("spec")); err != nil {
		return nil, err
	}
	var out []routeList
	for _, sec := range sections {
		list := vs.spec.Member(sec)
		if err := hidden(vs, list); err != nil {
			return nil, err
		}
		for _, r := range items(list) {
			if err := hidden(vs, r); err != nil {
				return nil, err
			}
			if err := hidden(vs, r.Member("route")); err != nil {
				return nil, err
			}
			l := routeList{sec, r, items(r.Member("route"))}
			for _, d := range l.items {
				if err := hidden(vs, d); err != nil {
					return nil, err
				}
			}
			out = append(out, l)
		}
	}
	return out, nil
}

// sections are the lists of a VirtualService's routes.
var sections = []string{"http", "tcp", "tls"}

// output is the values of one reply, held together to wire.MaxValues and
// max_bytes as errata counts them: each value, and the bytes of its text,
// key and condition.
type output struct {
	limit  int64
	values []wire.Value
	bytes  int64
}

// addAll adds each of vs.
func (o *output) addAll(vs []check.Value) error {
	for _, v := range vs {
		w := wire.Value{File: v.At.File, Line: v.At.Line, NotLiteral: v.NotLiteral}
		if v.HasKey || v.Key != "" {
			key := v.Key
			w.Key = &key
		}
		if err := o.add(w, v.Text, v.Condition); err != nil {
			return err
		}
	}
	return nil
}

// add adds w with text and, when it is not empty, condition, or refuses
// the value past wire.MaxValues or max_bytes in all.
func (o *output) add(w wire.Value, text, condition string) error {
	w.Text = &text
	size := int64(len(text))
	if w.Key != nil {
		size += int64(len(*w.Key))
	}
	if condition != "" {
		w.Condition = &condition
		size += int64(len(condition))
	}
	if len(o.values) >= wire.MaxValues {
		return fmt.Errorf("%s:%d: the files hold more than %d values, the limit; narrow the selector or the files", w.File, w.Line, wire.MaxValues)
	}
	if o.bytes += size; o.bytes > o.limit {
		return fmt.Errorf("%s:%d: the values hold more than %d bytes in all, the entry's max_bytes; narrow the selector or the files, or set max_bytes: higher", w.File, w.Line, o.limit)
	}
	o.values = append(o.values, w)
	return nil
}
