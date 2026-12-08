package istio

import (
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// answer is what answers a reference: the object, the line of the node in
// it that does (a Service's name, a ServiceEntry's host, a subset's name, a
// port), and whether the answer is not literal. A zero answer is none.
type answer struct {
	obj        *object
	line       int
	notLiteral bool
}

// hostEntry is one host an object answers: a Service's
// <name>.<namespace>.svc.<domain>, or a ServiceEntry's host as written.
type hostEntry struct {
	host string
	obj  *object
	node *core.Node
}

// drEntry is one DestinationRule and its host, read in its namespace.
type drEntry struct {
	host string
	obj  *object
}

// maxHost is the longest host the index looks up by its suffixes, as many
// bytes as a DNS name may hold, so a lookup costs a constant. A longer host
// is no DNS name, Istio refuses the object that writes it, and only an
// equal host answers it here.
const maxHost = 255

// index is the objects of a mesh that answer references, by host and by
// namespace, and the first object whose kind, name, hosts, exports,
// subsets or ports the files only compute, which may answer any reference
// the literal objects leave unanswered (maybeHost, maybeDR). Its lookups
// compare at most work entries in all, one for each byte of max_bytes,
// and err is the refusal past that.
type index struct {
	s         spec
	exact     map[string][]hostEntry
	wild      map[string][]hostEntry // by a host of the form * or *.suffix
	odd       []hostEntry            // a wildcard of another form, such as *foo.com, compared one by one
	all       []hostEntry
	drs       map[string][]drEntry // by namespace
	scoped    map[string][]drEntry // by namespace, each with a workloadSelector
	maybeHost *object
	maybeDR   *object
	work      int64
	budget    int64
	err       error
}

// newIndex indexes the objects of m for the lookups of s.
func newIndex(m *mesh, s spec, work int64) *index {
	x := &index{s: s, exact: map[string][]hostEntry{}, wild: map[string][]hostEntry{}, drs: map[string][]drEntry{}, scoped: map[string][]drEntry{}, work: work, budget: work}
	for _, o := range m.objs {
		if o.computed {
			x.noteComputed(o)
			continue
		}
		switch o.kind {
		case kindService:
			x.addHost(hostEntry{serviceHost(o, s.domain), o, o.node.Member("metadata", "name")})
		case kindSE:
			for _, h := range items(o.spec.Member("hosts")) {
				if present(h) {
					x.addHost(hostEntry{h.Text, o, h})
				}
			}
		case kindDR:
			x.addDR(drEntry{resolveShort(text(o.spec, "host"), o.ns, s.domain), o})
		}
	}
	return x
}

// addDR indexes d by its namespace: with the rules Istio picks among by
// host, or apart when d has a workloadSelector, which Istio applies only
// to the workloads it selects (subsetAnswer).
func (x *index) addDR(d drEntry) {
	if sel := d.obj.spec.Member("workloadSelector"); sel != nil && sel.Type != core.TypeNull {
		x.scoped[d.obj.ns] = append(x.scoped[d.obj.ns], d)
		return
	}
	x.drs[d.obj.ns] = append(x.drs[d.obj.ns], d)
}

// noteComputed keeps o, an object whose deciding fields the files only
// compute, as the first that may answer a host or a subset.
func (x *index) noteComputed(o *object) {
	if x.maybeHost == nil && (o.kind == kindService || o.kind == kindSE || o.kind == "") {
		x.maybeHost = o
	}
	if x.maybeDR == nil && (o.kind == kindDR || o.kind == "") {
		x.maybeDR = o
	}
}

// addHost indexes e by its host.
func (x *index) addHost(e hostEntry) {
	x.all = append(x.all, e)
	switch {
	case !wildcard(e.host):
		x.exact[e.host] = append(x.exact[e.host], e)
	case e.host == "*" || strings.HasPrefix(e.host, "*."):
		x.wild[e.host] = append(x.wild[e.host], e)
	default:
		x.odd = append(x.odd, e)
	}
}

// charge spends n of the work, and keeps the refusal once it runs out.
func (x *index) charge(n int) bool {
	x.work -= int64(n)
	if x.work < 0 && x.err == nil {
		x.err = fmt.Errorf("matching the routes' hosts takes more than the %d comparisons max_bytes allows, one for each byte; set max_bytes: higher", x.budget)
	}
	return x.err == nil
}

// lookup is every host entry that matches host as Istio matches hosts
// (hostMatches): the equal one, and each wildcard whose suffix ends host.
// A wildcard host is compared with every entry.
func (x *index) lookup(host string) []hostEntry {
	if wildcard(host) {
		return x.scan(host, x.all)
	}
	out := slices.Clone(x.exact[host])
	if len(host) <= maxHost {
		out = append(out, x.wild["*"]...)
		for i := range len(host) {
			if host[i] == '.' {
				out = append(out, x.wild["*"+host[i:]]...)
			}
		}
	}
	return append(out, x.scan(host, x.odd)...)
}

// scan is each of es whose host matches host, charging one comparison
// each.
func (x *index) scan(host string, es []hostEntry) []hostEntry {
	var out []hostEntry
	for _, e := range es {
		if !x.charge(1) {
			return out
		}
		if hostMatches(e.host, host) {
			out = append(out, e)
		}
	}
	return out
}

// hosts are the entries that answer r's host and that r's namespace sees.
func (x *index) hosts(r ref) []hostEntry {
	var out []hostEntry
	for _, e := range x.lookup(r.host) {
		if visible(exports(e.obj), e.obj.ns, r.vs.ns) {
			out = append(out, e)
		}
	}
	return out
}

// maybe is the not literal answer of o, an object the files only compute,
// or none when o is nil.
func maybe(o *object) answer {
	if o == nil {
		return answer{}
	}
	return answer{obj: o, line: o.line(), notLiteral: true}
}

// hostAnswer is the first Service or ServiceEntry that answers r's host
// and that r's namespace sees, at its name or host.
func (x *index) hostAnswer(r ref) answer {
	if es := x.hosts(r); len(es) > 0 {
		return answer{obj: es[0].obj, line: es[0].node.Line}
	}
	return maybe(x.maybeHost)
}

// portAnswer is the first port of a Service or ServiceEntry that answers
// r's host, which r's namespace sees, that is r's port: a Service's port,
// or a ServiceEntry's number.
func (x *index) portAnswer(r ref) answer {
	for _, e := range x.hosts(r) {
		key := "number"
		if e.obj.kind == kindService {
			key = "port"
		}
		for _, p := range items(e.obj.spec.Member("ports")) {
			if n := p.Member(key); present(n) && samePort(n.Text, r.port) {
				return answer{obj: e.obj, line: n.Line}
			}
		}
	}
	return maybe(x.maybeHost)
}

// subsetAnswer is the subset of r's name in the DestinationRules Istio
// applies to r's host (destinationRules), at the subset's name. With a
// DestinationRule the files only compute, which may be the one Istio
// applies, the answer is not literal. So is it with a rule of a
// workloadSelector for the host (scopedRule): Istio applies that rule in
// place of the others to the workloads it selects, and errata cannot tell
// which workloads send the route's requests. With no subset found, such a
// rule is the not literal answer. A subset found in a group of rules whose
// exportTo lists differ is not literal either (mixedExports).
func (x *index) subsetAnswer(r ref) answer {
	scoped := x.scopedRule(r)
	drs, mixed := x.destinationRules(r)
	for _, d := range drs {
		for _, sub := range items(d.obj.spec.Member("subsets")) {
			if n := sub.Member("name"); present(n) && n.Text == r.subset {
				return answer{obj: d.obj, line: n.Line, notLiteral: x.maybeDR != nil || scoped != nil || mixed}
			}
		}
	}
	if scoped != nil {
		return maybe(scoped)
	}
	return maybe(x.maybeDR)
}

// scopedRule is the first DestinationRule with a workloadSelector whose
// host matches r's in a namespace destinationRules looks in: the client's,
// the service's or the root namespace. It is nil when there is none.
func (x *index) scopedRule(r ref) *object {
	for _, ns := range []string{r.vs.ns, x.serviceNamespace(r), x.s.rootNS} {
		for _, d := range x.scoped[ns] {
			if !x.charge(1) {
				return nil
			}
			if hostMatches(d.host, r.host) {
				return d.obj
			}
		}
	}
	return nil
}

// destinationRules are the DestinationRules Istio applies to r's host for
// a client in r's namespace, as its push context picks them: the most
// specific match among the rules of the client's namespace that it sees
// itself, else among those the host's namespace exports, else among those
// the root namespace exports, each kept only when the client's namespace
// sees it. The rules of one host in one namespace are merged, so each is
// returned, and with them whether the group the namespace answers with
// mixes exportTo lists, which Istio may not merge (mixedExports).
func (x *index) destinationRules(r ref) ([]drEntry, bool) {
	client := r.vs.ns
	local := slices.DeleteFunc(slices.Clone(x.drs[client]), func(d drEntry) bool { return !x.localTo(d, client) })
	if drs := x.mostSpecific(r.host, local); len(drs) > 0 {
		return drs, mixedExports(drs)
	}
	for _, ns := range []string{x.serviceNamespace(r), x.s.rootNS} {
		exported := slices.DeleteFunc(slices.Clone(x.drs[ns]), func(d drEntry) bool { return privateOnly(exports(d.obj), ns) })
		group := x.mostSpecific(r.host, exported)
		drs := slices.DeleteFunc(slices.Clone(group), func(d drEntry) bool { return !visible(exports(d.obj), ns, client) })
		if len(drs) > 0 {
			return drs, mixedExports(group)
		}
	}
	return nil, false
}

// mixedExports reports whether the rules of drs, one namespace's rules of
// one host, at least one, differ in their exportTo, as sets. With its enhanced merge, on
// by default, Istio merges a rule into another of its host only when their
// exportTo sets are equal or the new one's holds the old one's, and keeps
// it apart otherwise, so a client gets one of them, by the order they were
// created in, which the files do not carry. Their subsets together may
// then hold one the rule Istio applies lacks.
func mixedExports(drs []drEntry) bool {
	set := func(d drEntry) []string {
		e := slices.Clone(exports(d.obj))
		slices.Sort(e)
		return slices.Compact(e)
	}
	for _, d := range drs[1:] {
		if !slices.Equal(set(d), set(drs[0])) {
			return true
		}
	}
	return false
}

// localTo reports whether the client's namespace looks d up among its own
// rules: one exported to every namespace or its own, or, for a client in
// the root namespace, one the root namespace keeps to itself.
func (x *index) localTo(d drEntry, client string) bool {
	exp := exports(d.obj)
	if client == x.s.rootNS {
		return privateOnly(exp, client)
	}
	return len(exp) == 0 || slices.ContainsFunc(exp, func(e string) bool { return e == "*" || e == "." || e == client })
}

// serviceNamespace is the namespace of the service r's host names: that of
// the first Service or ServiceEntry that answers it, else the namespace a
// Service's host name.<ns>.svc.<domain> writes, else "".
func (x *index) serviceNamespace(r ref) string {
	if es := x.hosts(r); len(es) > 0 {
		return es[0].obj.ns
	}
	return hostNamespace(r.host, x.s.domain)
}

// mostSpecific is the rules of drs whose host is host, else those of the
// longest wildcard host that matches it, as Istio's MostSpecificHostMatch
// picks them.
func (x *index) mostSpecific(host string, drs []drEntry) []drEntry {
	var exact, best []drEntry
	for _, d := range drs {
		if !x.charge(1) {
			return nil
		}
		if d.host == host {
			exact = append(exact, d)
			continue
		}
		best = longest(best, d, host)
	}
	if len(exact) > 0 {
		return exact
	}
	return best
}

// longest is best, the rules of the longest wildcard host matching host
// so far, with d: in their place when d's host is a longer wildcard that
// matches, beside them when it is theirs.
func longest(best []drEntry, d drEntry, host string) []drEntry {
	switch {
	case !wildcard(d.host) || !hostMatches(d.host, host):
		return best
	case len(best) == 0 || len(d.host) > len(best[0].host):
		return []drEntry{d}
	case d.host == best[0].host:
		return append(best, d)
	}
	return best
}
