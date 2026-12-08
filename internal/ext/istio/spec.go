package istio

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the istio kind: a selector of one of the four
// objects and the key read in each object it selects (or in each route
// destination of a VirtualService, with route), or names, one of the lists
// the ready-made rules compare.
type spec struct {
	kind     string // the kind the selector names, "" with names
	field    string // the selector's key in the entry
	sel      selector
	route    string
	keyText  string
	key      core.Path
	names    string
	domain   string
	rootNS   string
	selector []wire.KeyValue // the selector as the entry wrote it
}

// selector picks objects of one kind by the fields it sets.
type selector struct {
	namespace, name, host string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	VirtualService  []wire.KeyValue `json:"virtualservice"`
	DestinationRule []wire.KeyValue `json:"destinationrule"`
	Gateway         []wire.KeyValue `json:"gateway"`
	ServiceEntry    []wire.KeyValue `json:"serviceentry"`
	Route           *string         `json:"route"`
	Key             *string         `json:"key"`
	Names           *string         `json:"names"`
	ClusterDomain   *string         `json:"cluster_domain"`
	RootNamespace   *string         `json:"root_namespace"`
}

// The lists names takes, each a list of references or of what answers
// them.
const (
	routeHosts      = "route_hosts"
	resolvedHosts   = "resolved_hosts"
	routeSubsets    = "route_subsets"
	resolvedSubsets = "resolved_subsets"
	routePorts      = "route_ports"
	resolvedPorts   = "resolved_ports"
	boundGateways   = "bound_gateways"
	gateways        = "gateways"
)

// lists are the names names takes, in the order the docs give them.
var lists = []string{routeHosts, resolvedHosts, routeSubsets, resolvedSubsets, routePorts, resolvedPorts, boundGateways, gateways}

// maxName is the longest selector value, route, cluster domain or root
// namespace that loads, in bytes: as the k8s kind's, past any name
// Kubernetes allows, so each comparison is a constant cost.
const maxName = 1024

// dnsName is a cluster domain as Kubernetes takes one: DNS labels of lower
// case letters, digits and hyphens, joined by dots. label is a namespace.
var (
	dnsName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	label   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	s := spec{domain: "cluster.local", rootNS: "istio-system"}
	if err := s.chooseSelector(r); err != nil {
		return spec{}, err
	}
	for _, f := range []struct {
		to   *string
		from *string
	}{{&s.route, r.Route}, {&s.keyText, r.Key}, {&s.names, r.Names}, {&s.domain, r.ClusterDomain}, {&s.rootNS, r.RootNamespace}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if err := s.check(r); err != nil {
		return spec{}, err
	}
	return s, nil
}

// chooseSelector takes the one selector r sets, if any.
func (s *spec) chooseSelector(r rawSpec) error {
	for _, c := range []struct {
		field, kind string
		kvs         []wire.KeyValue
	}{
		{"virtualservice", kindVS, r.VirtualService}, {"destinationrule", kindDR, r.DestinationRule},
		{"gateway", kindGateway, r.Gateway}, {"serviceentry", kindSE, r.ServiceEntry},
	} {
		if c.kvs == nil {
			continue
		}
		if s.kind != "" {
			return fmt.Errorf("istio: %s and %s are both set; an entry selects one kind of object", s.field, c.field)
		}
		s.kind, s.field, s.selector = c.kind, c.field, c.kvs
		if err := s.readSelector(); err != nil {
			return err
		}
	}
	return nil
}

// readSelector reads the selector's keys: namespace and name, and host
// for a DestinationRule, each once.
func (s *spec) readSelector() error {
	for i, kv := range s.selector {
		if slices.ContainsFunc(s.selector[:i], func(o wire.KeyValue) bool { return o.Key == kv.Key }) {
			return fmt.Errorf("istio: %s names %s twice", s.field, strconv.Quote(kv.Key))
		}
		if len(kv.Value) > maxName {
			return fmt.Errorf("istio: %s.%s is %d bytes long, over the limit of %d", s.field, kv.Key, len(kv.Value), maxName)
		}
		switch {
		case kv.Key == "namespace":
			s.sel.namespace = kv.Value
		case kv.Key == "name":
			s.sel.name = kv.Value
		case kv.Key == "host" && s.kind == kindDR:
			s.sel.host = kv.Value
		default:
			return fmt.Errorf("istio: %s takes %s, not %s", s.field, s.selectorKeys(), strconv.Quote(kv.Key))
		}
	}
	return nil
}

// selectorKeys names the keys the spec's selector takes, for a message.
func (s *spec) selectorKeys() string {
	if s.kind == kindDR {
		return "namespace, name and host"
	}
	return "namespace and name"
}

// check refuses a spec that sets no selector and no names, or both, a
// route without a VirtualService, a selector without a key, and a cluster
// domain or root namespace Kubernetes would not take.
func (s *spec) check(r rawSpec) error {
	for _, f := range []func(rawSpec) error{s.checkChoice, s.checkRoute, s.checkDefaults} {
		if err := f(r); err != nil {
			return err
		}
	}
	if s.kind == "" {
		return nil
	}
	if r.Key == nil {
		return errors.New("istio: key is required with a selector; write the path to read, such as hosts")
	}
	var err error
	s.key, err = core.CheckPath(Name, s.keyText)
	return err
}

// checkChoice refuses a spec with neither a selector nor names, or both,
// and names that is not one of lists or comes with a key or a route.
func (s *spec) checkChoice(r rawSpec) error {
	switch {
	case s.kind == "" && r.Names == nil:
		return errors.New("istio: set one of virtualservice, destinationrule, gateway and serviceentry with a key, or names")
	case r.Names == nil:
		return nil
	case s.kind != "":
		return fmt.Errorf("istio: names reads every object; leave out %s", s.field)
	case !slices.Contains(lists, s.names):
		return fmt.Errorf("istio: names %s is not one the kind lists; write one of %s", core.Quote(s.names), joined(lists))
	case r.Key != nil || r.Route != nil:
		return errors.New("istio: names takes no key or route; it lists what the routes name")
	}
	return nil
}

// checkRoute refuses a route without a VirtualService, and an empty or
// overlong one.
func (s *spec) checkRoute(r rawSpec) error {
	switch {
	case r.Route == nil:
		return nil
	case s.kind != kindVS:
		return errors.New("istio: route is a VirtualService's; write virtualservice")
	case s.route == "" || len(s.route) > maxName:
		return fmt.Errorf("istio: route is the name of an http route, or \"*\" for every route, of at most %d bytes", maxName)
	}
	return nil
}

// checkDefaults refuses a cluster domain or a root namespace Kubernetes
// would not take.
func (s *spec) checkDefaults(rawSpec) error {
	if len(s.domain) > maxName || !dnsName.MatchString(s.domain) {
		return fmt.Errorf("istio: cluster_domain %s is no DNS name, such as cluster.local", core.Quote(s.domain))
	}
	if !label.MatchString(s.rootNS) {
		return fmt.Errorf("istio: root_namespace %s is no namespace name, such as istio-system", core.Quote(s.rootNS))
	}
	return nil
}

// joined is names, quoted and joined for a message.
func joined(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}

// written is the spec as a build reply carries it, with the cluster domain
// and the root namespace written out.
func (s spec) written() json.RawMessage {
	w := map[string]any{"cluster_domain": s.domain, "root_namespace": s.rootNS}
	if s.kind != "" {
		w[s.field] = s.selector
		w["key"] = s.keyText
		if s.route != "" {
			w["route"] = s.route
		}
	} else {
		w["names"] = s.names
	}
	out, _ := json.Marshal(w)
	return out
}

// String is the selector as a message names it: its kind, and each field
// it sets, as VirtualService with namespace "shop", name "reviews".
func (s spec) String() string {
	var parts []string
	for _, f := range []struct{ what, v string }{{"namespace", s.sel.namespace}, {"name", s.sel.name}, {"host", s.sel.host}} {
		if f.v != "" {
			parts = append(parts, f.what+" "+core.Quote(f.v))
		}
	}
	if len(parts) == 0 {
		return s.kind
	}
	return s.kind + " with " + strings.Join(parts, ", ")
}
