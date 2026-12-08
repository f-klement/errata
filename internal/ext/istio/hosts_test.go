package istio

import "testing"

// Each rule reads a host as Istio's own function does, on the cases its
// comments and tests name. Planted breaks: resolveShort resolving an IPv6
// address; hostMatches comparing the longer wildcard's suffix against the
// shorter's; resolveGateway reading the legacy FQDN's second label as the
// name; samePort comparing text alone; hostNamespace taking a host of
// three labels before .svc.
func TestTheHostRulesAreIstios(t *testing.T) {
	for _, c := range []struct{ host, ns, want string }{
		{"reviews", "shop", "reviews.shop.svc.cluster.local"},
		{"reviews.shop", "shop", "reviews.shop"},
		{"*", "shop", "*"},
		{"", "shop", ""},
		{"10.0.0.1", "shop", "10.0.0.1"},
		{"fe80::1", "shop", "fe80::1"},
	} {
		if got := resolveShort(c.host, c.ns, "cluster.local"); got != c.want {
			t.Errorf("resolveShort(%q, %q) = %q, want %q", c.host, c.ns, got, c.want)
		}
	}
	for _, c := range []struct {
		n, o string
		want bool
	}{
		{"a.com", "a.com", true}, {"a.com", "b.com", false},
		{"*.a.com", "x.a.com", true}, {"*.a.com", "x.y.a.com", true}, {"*.a.com", "a.com", false},
		{"x.a.com", "*.a.com", true}, {"*", "anything", true},
		{"*.a.com", "*.b.a.com", true}, {"*.b.a.com", "*.a.com", true}, {"*.b.com", "*.a.com", false},
		{"*foo.com", "barfoo.com", true},
	} {
		if got := hostMatches(c.n, c.o); got != c.want {
			t.Errorf("hostMatches(%q, %q) = %v, want %v", c.n, c.o, got, c.want)
		}
	}
	for _, c := range []struct{ name, want string }{
		{"public", "shop/public"}, {"edge/ingress", "edge/ingress"}, {"./public", "shop/public"},
		{"ingress.edge.svc.cluster.local", "edge/ingress"}, {"ingress.edge", "edge/ingress"},
	} {
		if got := resolveGateway(c.name, "shop"); got != c.want {
			t.Errorf("resolveGateway(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"80", "080", true}, {"80", "81", false}, {"http", "http", true}, {"80", "x", false}} {
		if got := samePort(c.a, c.b); got != c.want {
			t.Errorf("samePort(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	for host, want := range map[string]string{
		"a.shop.svc.cluster.local": "shop", "a.b.shop.svc.cluster.local": "", "shop.svc.cluster.local": "", "a.shop.svc.corp": "",
	} {
		if got := hostNamespace(host, "cluster.local"); got != want {
			t.Errorf("hostNamespace(%q) = %q, want %q", host, got, want)
		}
	}
}

// exportTo is read as Istio reads it. Planted breaks: visible taking "~"
// as every namespace; privateOnly passing two entries; privateOnly taking
// "." as exported.
func TestExportToIsReadAsIstioReadsIt(t *testing.T) {
	for _, c := range []struct {
		exp          []string
		own, client  string
		vis, private bool
	}{
		{nil, "a", "b", true, false},
		{[]string{"*"}, "a", "b", true, false},
		{[]string{"."}, "a", "a", true, true},
		{[]string{"."}, "a", "b", false, true},
		{[]string{"a"}, "a", "b", false, true},
		{[]string{"~"}, "a", "a", false, false},
		{[]string{"b", "."}, "a", "b", true, false},
		{[]string{".", "b"}, "a", "b", true, false},
	} {
		if got := visible(c.exp, c.own, c.client); got != c.vis {
			t.Errorf("visible(%q, %q, %q) = %v", c.exp, c.own, c.client, got)
		}
		if got := privateOnly(c.exp, c.own); got != c.private {
			t.Errorf("privateOnly(%q, %q) = %v", c.exp, c.own, got)
		}
	}
}
