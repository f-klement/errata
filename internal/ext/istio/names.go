package istio

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ref is one reference a VirtualService's route makes: the host of a
// destination, read in the VirtualService's namespace, and the subset or
// port it names. text is the value both sides of a ready-made rule give
// for it, which holds the namespace the reference is read from, since
// exportTo makes what answers a host depend on it.
type ref struct {
	vs         *object
	host       string
	subset     string
	port       string
	node       *core.Node // where the reference is written
	text       string
	notLiteral bool
}

// list adds the values of the list s.names to out.
func (s spec) list(m *mesh, out *output) error {
	if s.names == boundGateways || s.names == gateways {
		return s.listGateways(m, out)
	}
	refs, err := s.refs(m)
	if err != nil {
		return err
	}
	x := newIndex(m, s, out.limit)
	for _, r := range refs {
		if err := s.listRef(x, r, out); err != nil {
			return err
		}
		if x.err != nil {
			return x.err
		}
	}
	return nil
}

// listRef adds what the list says of r: r itself for route_hosts,
// route_subsets and route_ports, and for the resolved lists what answers
// it, when anything does.
func (s spec) listRef(x *index, r ref, out *output) error {
	if strings.HasPrefix(s.names, "route_") {
		cond := r.vs.String()
		if foreignDomain(r.host, s.domain) {
			cond += "; the host is under another cluster domain than " + s.domain + ", the cluster_domain errata reads Services under, so no Service answers it"
		}
		return out.add(wire.Value{File: r.vs.file, Line: r.node.Line, NotLiteral: r.notLiteral}, r.text, cond)
	}
	var a answer
	switch s.names {
	case resolvedHosts:
		a = x.hostAnswer(r)
	case resolvedSubsets:
		a = x.subsetAnswer(r)
	default:
		a = x.portAnswer(r)
	}
	if a.obj == nil {
		return nil
	}
	return out.add(wire.Value{File: a.obj.file, Line: a.line, NotLiteral: r.notLiteral || a.notLiteral}, r.text, a.obj.String())
}

// refs are the references of every VirtualService's routes that s.names
// lists, in the files' order: each destination's host, or its subset or
// port where it names one.
func (s spec) refs(m *mesh) ([]ref, error) {
	var out []ref
	for _, vs := range m.objs {
		if vs.kind != kindVS {
			continue
		}
		dests, err := destinations(vs)
		if err != nil {
			return nil, err
		}
		for _, d := range dests {
			if r, ok := s.refOf(vs, d); ok {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// refOf is the reference the destination d of vs makes, for s.names, and
// whether it makes one: a destination with no host makes none, and one
// with no subset or no port makes none for those lists.
func (s spec) refOf(vs *object, d *core.Node) (ref, bool) {
	h := d.Member("host")
	if !present(h) {
		return ref{}, false
	}
	r := ref{vs: vs, host: resolveShort(h.Text, vs.ns, s.domain), node: h}
	r.text = vs.ns + "/" + r.host
	r.notLiteral = vs.computed || vs.marks.computed(h)
	var part *core.Node
	switch s.names {
	case routeSubsets, resolvedSubsets:
		part = d.Member("subset")
		r.text += " subset "
	case routePorts, resolvedPorts:
		part = portOf(vs, d)
		r.text += " port "
	default:
		return r, true
	}
	if !present(part) {
		return ref{}, false
	}
	r.subset, r.port, r.node, r.text = part.Text, part.Text, part, r.text+part.Text
	r.notLiteral = r.notLiteral || vs.marks.computed(part)
	return r, true
}

// portOf is the node of the port the destination d of vs names: its
// port.number, or port itself when the file only computes it, such as
// port: !Ref p, which may hold any number.
func portOf(vs *object, d *core.Node) *core.Node {
	if p := d.Member("port"); present(p) && vs.marks.computed(p) {
		return p
	}
	return d.Member("port", "number")
}

// destinations are the destination mappings of every route of vs, its
// http, tcp and tls routes in turn, in the file's order. A list, a route,
// a route list's item or a destination on the way that the file only
// computes is an error (routeLists, hidden): it may name any host.
func destinations(vs *object) ([]*core.Node, error) {
	lists, err := routeLists(vs)
	if err != nil {
		return nil, err
	}
	var out []*core.Node
	for _, l := range lists {
		for _, d := range l.items {
			if err := hidden(vs, d.Member("destination")); err != nil {
				return nil, err
			}
			if dest := mapping(d.Member("destination")); dest != nil {
				out = append(out, dest)
			}
		}
	}
	return out, nil
}

// hidden is an error for n when it is a scalar the file only computes
// where vs holds a list or a mapping of references, and nil otherwise.
func hidden(vs *object, n *core.Node) error {
	if present(n) && vs.marks.computed(n) {
		return fmt.Errorf("%s:%d: %s holds the value %s, which the file only computes and which may hold routes or gateways; errata cannot list what they name, so it refuses", vs.file, n.Line, vs, core.Quote(n.Text))
	}
	return nil
}

// present reports whether n is a scalar that is not null.
func present(n *core.Node) bool {
	return n != nil && n.Shape == core.Scalar && n.Type != core.TypeNull
}

// listGateways adds bound_gateways, each gateway a VirtualService binds
// but mesh, as <namespace>/<name>, or gateways, each Gateway object as
// <namespace>/<name> at its name.
func (s spec) listGateways(m *mesh, out *output) error {
	for _, o := range m.objs {
		var err error
		switch {
		case s.names == gateways && (o.kind == kindGateway || o.kind == ""):
			err = out.add(wire.Value{File: o.file, Line: o.line(), NotLiteral: o.computed}, o.ns+"/"+o.name, o.String())
		case s.names == boundGateways && o.kind == kindVS:
			err = bound(o, out)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// bound adds each gateway vs binds (gatewayLists), but the reserved name
// mesh, which is every sidecar and no object.
func bound(vs *object, out *output) error {
	lists, err := gatewayLists(vs)
	if err != nil {
		return err
	}
	for _, l := range lists {
		for _, g := range items(l) {
			if !present(g) || g.Text == "mesh" {
				continue
			}
			v := wire.Value{File: vs.file, Line: g.Line, NotLiteral: vs.computed || vs.marks.computed(g)}
			if err := out.add(v, resolveGateway(g.Text, vs.ns), vs.String()); err != nil {
				return err
			}
		}
	}
	return nil
}

// gatewayLists are the lists of gateways vs binds: spec.gateways, and the
// gateways of each match of its routes. A list, or a node on the way to
// one, that the file only computes is an error (hidden) rather than passed
// over: the spec, a section of routes, a route, its match list or an item
// of that.
func gatewayLists(vs *object) ([]*core.Node, error) {
	way := []*core.Node{vs.node.Member("spec")}
	lists := []*core.Node{vs.spec.Member("gateways")}
	for _, sec := range sections {
		way = append(way, vs.spec.Member(sec))
		for _, r := range items(vs.spec.Member(sec)) {
			way = append(way, r, r.Member("match"))
			for _, m := range items(r.Member("match")) {
				way = append(way, m)
				lists = append(lists, m.Member("gateways"))
			}
		}
	}
	for _, n := range append(way, lists...) {
		if err := hidden(vs, n); err != nil {
			return nil, err
		}
	}
	return lists, nil
}
