package istio

import (
	"strconv"
	"strings"
)

// The rules of this file are Istio's, ported from istio/istio's main
// branch as read on 2026-12-06: ResolveShortnameToFQDN and
// resolveGatewayName in pilot/pkg/model, host.Name.Matches in
// pkg/config/host, and the exportTo sets as setDestinationRules and
// getExportedDestinationRuleFromNamespace in pilot/pkg/model's push
// context apply them.

// exportAnnotation is where a Service names the namespaces it is exported
// to, separated by commas, since a Service has no exportTo of its own.
const exportAnnotation = "networking.istio.io/exportTo"

// resolveShort is host as Istio reads it in an object of namespace ns: a
// name with no dot, such as reviews, is reviews.<ns>.svc.<domain>, and any
// other is as written, "*" and an IPv6 address among them (an IPv4 address
// has dots). Istio checks for an IP address; a name with a colon can only
// be IPv6, since no DNS name holds one.
func resolveShort(host, ns, domain string) string {
	if host == "" || host == "*" || strings.ContainsAny(host, ".:") {
		return host
	}
	return host + "." + ns + ".svc." + domain
}

// wildcard reports whether host is one a * opens, such as *.example.com.
func wildcard(host string) bool { return strings.HasPrefix(host, "*") }

// hostMatches reports whether the hosts n and o match as Istio matches
// them: equal when neither is a wildcard, and else when what follows the
// * of one ends the other, so *.example.com matches a.b.example.com and
// *.b.example.com, and * matches every host.
func hostMatches(n, o string) bool {
	nw, ow := wildcard(n), wildcard(o)
	switch {
	case !nw && !ow:
		return n == o
	case nw && ow && len(n) < len(o):
		return strings.HasSuffix(o[1:], n[1:])
	case nw && ow:
		return strings.HasSuffix(n[1:], o[1:])
	case nw:
		return strings.HasSuffix(o, n[1:])
	}
	return strings.HasSuffix(n, o[1:])
}

// visible reports whether an object of namespace own, exported to the
// namespaces of exportTo, is seen from the namespace client: with no
// exportTo, or "*", from every namespace, the mesh's default when its
// configuration sets none; "." from its own; "~" from none; and a name
// from that namespace.
func visible(exportTo []string, own, client string) bool {
	if len(exportTo) == 0 {
		return true
	}
	for _, e := range exportTo {
		if e == "*" || e == client || e == "." && own == client {
			return true
		}
	}
	return false
}

// privateOnly reports whether exportTo sends the object of namespace own to
// its own namespace alone, "." or own written once, so another namespace's
// lookup passes over it, as setDestinationRules decides.
func privateOnly(exportTo []string, own string) bool {
	return len(exportTo) == 1 && (exportTo[0] == "." || exportTo[0] == own)
}

// exports is the exportTo of o: a Service's annotation, split at commas
// and trimmed, or the scalars of spec.exportTo.
func exports(o *object) []string {
	if o.kind != kindService {
		return scalars(o.spec.Member("exportTo"))
	}
	a := text(o.node.Member("metadata", "annotations"), exportAnnotation)
	if a == "" {
		return nil
	}
	parts := strings.Split(a, ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return parts
}

// serviceHost is the host of the Service o: <name>.<namespace>.svc.<domain>.
func serviceHost(o *object, domain string) string {
	return o.name + "." + o.ns + ".svc." + domain
}

// hostNamespace is the namespace of a Service's host name.<ns>.svc.<domain>,
// or "" for a host of any other form.
func hostNamespace(host, domain string) string {
	rest, ok := strings.CutSuffix(host, ".svc."+domain)
	if !ok {
		return ""
	}
	_, ns, ok := strings.Cut(rest, ".")
	if !ok || strings.Contains(ns, ".") {
		return ""
	}
	return ns
}

// foreignDomain reports whether host names a Service under another cluster
// domain than domain: it holds .svc. but does not end in .svc.<domain>.
func foreignDomain(host, domain string) bool {
	return strings.Contains(host, ".svc.") && !strings.HasSuffix(host, ".svc."+domain)
}

// resolveGateway is the gateway a VirtualService of namespace ns binds by
// name, as <namespace>/<name>: ns/name as written, ./name in ns, a name
// with no dot in ns, and the legacy name.namespace.svc.cluster.local as
// namespace/name.
func resolveGateway(name, ns string) string {
	if before, after, ok := strings.Cut(name, "/"); ok {
		if before == "." {
			return ns + "/" + after
		}
		return name
	}
	first, rest, ok := strings.Cut(name, ".")
	if !ok {
		return ns + "/" + name
	}
	gwNS, _, _ := strings.Cut(rest, ".")
	return gwNS + "/" + first
}

// samePort reports whether the ports a and b are one: as numbers when both
// are decimal numbers, so 080 is 80, and else as text.
func samePort(a, b string) bool {
	x, errA := strconv.Atoi(a)
	y, errB := strconv.Atoi(b)
	if errA == nil && errB == nil {
		return x == y
	}
	return a == b
}
