package istio

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// meshYAML is a namespace shop with one VirtualService, the
// DestinationRule, Service, ServiceEntry and Gateway it names, and one
// gateway, edge/ingress, that no object is. Its lines are numbered in the
// comments the tests' wants cite.
const meshYAML = `apiVersion: networking.istio.io/v1
kind: VirtualService
metadata:
  name: reviews
  namespace: shop
spec:
  hosts: [reviews]
  gateways: [public, mesh, edge/ingress]
  http:
  - name: canary
    match:
    - gateways: [public]
    route:
    - destination:
        host: reviews
        subset: v2
        port:
          number: 9080
      weight: 10
    - destination:
        host: reviews.shop.svc.cluster.local
        subset: v3
  tcp:
  - route:
    - destination:
        host: api.example.com
        port: {number: 8443}
---
apiVersion: networking.istio.io/v1beta1
kind: DestinationRule
metadata: {name: reviews, namespace: shop}
spec:
  host: reviews
  subsets:
  - name: v1
  - name: v2
---
apiVersion: v1
kind: Service
metadata: {name: reviews, namespace: shop}
spec:
  ports:
  - port: 9080
---
apiVersion: networking.istio.io/v1alpha3
kind: ServiceEntry
metadata: {name: external, namespace: shop}
spec:
  hosts: ["*.example.com"]
  ports: [{number: 443, name: https}]
---
apiVersion: networking.istio.io/v1
kind: Gateway
metadata: {name: public, namespace: shop}
`

// names reads the list of names over files.
func names(t *testing.T, list string, files ...string) []string {
	t.Helper()
	var fs []wire.File
	for i := 0; i+1 < len(files); i += 2 {
		fs = append(fs, accepttest.File(files[i], files[i+1]))
	}
	return shown(ext.Extract(t, `{"names": "`+list+`"}`, fs...))
}

// Each list over the mesh gives what a reader finds by hand: the hosts
// read in shop, a short reviews as reviews.shop.svc.cluster.local; the
// Service that answers it at its name (line 40) and the ServiceEntry
// that answers api.example.com at its wildcard host (line 49); the
// subsets, of which the DestinationRule defines v2 (line 36) and not v3;
// the ports, of which the Service exposes 9080 (line 43) and the
// ServiceEntry not 8443; the gateways bound, mesh left out and public
// read as shop/public, against the one Gateway at its name (line 54).
// Planted breaks: resolveShort leaving a short host as written; refOf
// listing a destination without a subset; hostAnswer passing over a
// wildcard (lookup without the wild map); bound keeping mesh.
func TestEachListOverTheMesh(t *testing.T) {
	vs := " {VirtualService \"shop/reviews\"}"
	for list, want := range map[string][]string{
		routeHosts: {"m.yaml:15=shop/reviews.shop.svc.cluster.local" + vs, "m.yaml:21=shop/reviews.shop.svc.cluster.local" + vs, "m.yaml:26=shop/api.example.com" + vs},
		resolvedHosts: {
			`m.yaml:40=shop/reviews.shop.svc.cluster.local {Service "shop/reviews"}`, `m.yaml:40=shop/reviews.shop.svc.cluster.local {Service "shop/reviews"}`,
			`m.yaml:49=shop/api.example.com {ServiceEntry "shop/external"}`,
		},
		routeSubsets:    {"m.yaml:16=shop/reviews.shop.svc.cluster.local subset v2" + vs, "m.yaml:22=shop/reviews.shop.svc.cluster.local subset v3" + vs},
		resolvedSubsets: {`m.yaml:36=shop/reviews.shop.svc.cluster.local subset v2 {DestinationRule "shop/reviews"}`},
		routePorts:      {"m.yaml:18=shop/reviews.shop.svc.cluster.local port 9080" + vs, "m.yaml:27=shop/api.example.com port 8443" + vs},
		resolvedPorts:   {`m.yaml:43=shop/reviews.shop.svc.cluster.local port 9080 {Service "shop/reviews"}`},
		boundGateways:   {"m.yaml:8=shop/public" + vs, "m.yaml:8=edge/ingress" + vs, "m.yaml:12=shop/public" + vs},
		gateways:        {`m.yaml:54=shop/public {Gateway "shop/public"}`},
	} {
		if got := names(t, list, "m.yaml", meshYAML); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\ngot  %q\nwant %q", list, got, want)
		}
	}
}

// vsTo is a VirtualService of namespace ns whose one route sends to host,
// at subset when it is set.
func vsTo(ns, host, subset string) string {
	out := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: " + ns + "}\nspec:\n  http:\n  - route:\n    - destination:\n        host: " + host + "\n"
	if subset != "" {
		out += "        subset: " + subset + "\n"
	}
	return out
}

// A Service exported to "." answers only its own namespace, from the
// annotation Istio reads, and a ServiceEntry exported to one namespace
// only that one: the VirtualService in shop sees neither, the one in
// ratings sees the Service, and the one in web the ServiceEntry. Planted
// breaks: hosts skipping visible; exports reading spec.exportTo of a
// Service; visible taking "." as every namespace.
func TestExportToHidesAHostFromOtherNamespaces(t *testing.T) {
	svc := "apiVersion: v1\nkind: Service\nmetadata:\n  name: ratings\n  namespace: ratings\n  annotations:\n    networking.istio.io/exportTo: \" ., web2\"\n"
	se := "apiVersion: networking.istio.io/v1\nkind: ServiceEntry\nmetadata: {name: x, namespace: ext}\nspec:\n  hosts: [x.example.com]\n  exportTo: [web]\n"
	for _, c := range []struct {
		ns, host string
		want     []string
	}{
		{"shop", "ratings.ratings.svc.cluster.local", nil},
		{"ratings", "ratings", []string{`svc.yaml:4=ratings/ratings.ratings.svc.cluster.local {Service "ratings/ratings"}`}},
		{"web2", "ratings.ratings.svc.cluster.local", []string{`svc.yaml:4=web2/ratings.ratings.svc.cluster.local {Service "ratings/ratings"}`}},
		{"shop", "x.example.com", nil},
		{"web", "x.example.com", []string{`se.yaml:5=web/x.example.com {ServiceEntry "ext/x"}`}},
	} {
		got := names(t, resolvedHosts, "vs.yaml", vsTo(c.ns, c.host, ""), "svc.yaml", svc, "se.yaml", se)
		if c.want == nil {
			c.want = []string{"no value: the files hold nothing resolved_hosts lists, in the 3 files"}
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s from %s:\ngot  %q\nwant %q", c.host, c.ns, got, c.want)
		}
	}
}

// dr is a DestinationRule of namespace ns for host, exported to exportTo
// when it is set, that defines the subset subset at line 7 of its file.
func dr(ns, host, exportTo, subset string) string {
	return "apiVersion: networking.istio.io/v1\nkind: DestinationRule\nmetadata: {name: d, namespace: " + ns + "}\nspec:\n  host: \"" + host + "\"\n  exportTo: [" + exportTo + "]\n  subsets: [{name: " + subset + "}]\n"
}

// The DestinationRule whose subsets count is the one Istio applies: the
// most specific host among the client's namespace's own rules, else among
// those the service's namespace exports to the client, else the root
// namespace's; so a rule nearer the client shadows one that defines the
// subset. Each case reads a route from shop to reviews.prod subset v1.
// Planted breaks: destinationRules returning the first namespace's rules
// it finds by any host; mostSpecific preferring a shorter wildcard;
// localTo passing a rule exported to another namespace; the exported
// filter dropping visible; privateOnly taking ["."] as exported, which then
// shadowed the wildcard rule prod exports; the visibility filter run before
// mostSpecific, which let prod's wildcard rule answer past the exact rule
// it exports to another namespace; localTo taking every rule as a root
// client's own, which let the exported rule answer past the private one.
// The last two cases read the route from the root namespace. Rules of one
// host in one namespace whose exportTo sets differ may not merge in Istio,
// so a subset found among them is not literal; equal sets, written in
// another order or with a repeat, merge. Planted breaks: mixedExports
// always false; mixedExports comparing the lists as written; the exported
// group's mix read after the visibility filter.
func TestTheSubsetIsTheAppliedDestinationRules(t *testing.T) {
	host := "reviews.prod.svc.cluster.local"
	found := `b.yaml:7=shop/reviews.prod.svc.cluster.local subset v1 {DestinationRule "%s/d"}`
	none := "no value: the files hold nothing resolved_subsets lists, in the 3 files"
	root := `b.yaml:7=istio-system/reviews.prod.svc.cluster.local subset v1 {DestinationRule "istio-system/d"}`
	for name, c := range map[string]struct {
		a, b   string
		want   string
		client string
	}{
		"the service's namespace exports it":              {"", dr("prod", "reviews", "", "v1"), strings.Replace(found, "%s", "prod", 1), ""},
		"the client's own rule shadows it":                {dr("shop", host, "", "v2"), dr("prod", "reviews", "", "v1"), none, ""},
		"the client's own rule of a wildcard shadows it":  {dr("shop", "*.prod.svc.cluster.local", "", "v2"), dr("prod", "reviews", "", "v1"), none, ""},
		"a client rule exported elsewhere is not its own": {dr("shop", host, "other", "v2"), dr("prod", "reviews", "", "v1"), strings.Replace(found, "%s", "prod", 1), ""},
		"the longer wildcard wins":                        {dr("shop", "*.svc.cluster.local", "", "v1"), dr("shop", "*.prod.svc.cluster.local", "", "v1"), strings.Replace(found, "%s", "shop", 1), ""},
		"the longer wildcard shadows":                     {dr("shop", "*.prod.svc.cluster.local", "", "v1"), dr("shop", "*.svc.cluster.local", "", "v1") + "  # longer first\n", strings.Replace(strings.Replace(found, "b.yaml", "a.yaml", 1), "%s", "shop", 1), ""},
		"a rule kept to its namespace is not exported":    {"", dr("prod", "reviews", `"."`, "v1"), none, ""},
		"a rule exported to another client is not seen":   {"", dr("prod", "reviews", "web", "v1"), none, ""},
		"a rule kept to its namespace hides nothing":      {dr("prod", host, `"."`, "v2"), dr("prod", "*.prod.svc.cluster.local", "", "v1"), strings.Replace(found, "%s", "prod", 1), ""},
		"the root namespace's exported rule":              {"", dr("istio-system", host, "", "v1"), strings.Replace(found, "%s", "istio-system", 1), ""},
		"the service namespace's rule before the root's":  {dr("prod", "reviews", "", "v2"), dr("istio-system", host, "", "v1"), none, ""},
		"the most specific rule before visibility":        {dr("prod", "reviews", "other", "v2"), dr("prod", "*.prod.svc.cluster.local", "", "v1"), none, ""},
		"a root client's own rule is its private one":     {dr("istio-system", host, `"."`, "v2"), dr("istio-system", host, "", "v1"), none, "istio-system"},
		"a root client reads exported rules past its own": {"", dr("istio-system", host, "", "v1"), root, "istio-system"},
		"one namespace's rules of mixed exportTo":         {dr("prod", host, `"*"`, "v2"), dr("prod", host, `"*", "shop"`, "v1"), strings.Replace(strings.Replace(found, "%s", "prod", 1), "v1 {", "v1 ! {", 1), ""},
		"one namespace's rules of one exportTo":           {dr("prod", host, `"shop", "*"`, "v2"), dr("prod", host, `"*", "shop", "*"`, "v1"), strings.Replace(found, "%s", "prod", 1), ""},
		"a mix the client sees one side of":               {dr("prod", host, `"other"`, "v2"), dr("prod", host, `"*"`, "v1"), strings.Replace(strings.Replace(found, "%s", "prod", 1), "v1 {", "v1 ! {", 1), ""},
		"a client's own rules of mixed exportTo":          {dr("shop", host, `"*"`, "v2"), dr("shop", host, `"."`, "v1"), strings.Replace(strings.Replace(found, "%s", "shop", 1), "v1 {", "v1 ! {", 1), ""},
	} {
		if c.client == "" {
			c.client = "shop"
		}
		got := names(t, resolvedSubsets, "vs.yaml", vsTo(c.client, host, "v1"), "a.yaml", c.a, "b.yaml", c.b)
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, c.want)
		}
	}
}

// A route's host under another cluster domain than the entry's is not
// read as a Service, and its condition says why; with cluster_domain set
// to that domain, the Service answers it. Planted break: listRef leaving
// the note out.
func TestAHostUnderAnotherClusterDomainSaysSo(t *testing.T) {
	svc := "apiVersion: v1\nkind: Service\nmetadata: {name: a, namespace: shop}\n"
	vs := vsTo("shop", "a.shop.svc.corp", "")
	got := names(t, routeHosts, "vs.yaml", vs)
	if len(got) != 1 || !strings.Contains(got[0], "the host is under another cluster domain than cluster.local") {
		t.Fatalf("got %q", got)
	}
	r := ext.Extract(t, `{"names": "resolved_hosts", "cluster_domain": "corp"}`, accepttest.File("vs.yaml", vs), accepttest.File("svc.yaml", svc))
	if g := shown(r); strings.Join(g, "") != `svc.yaml:3=shop/a.shop.svc.corp {Service "shop/a"}` {
		t.Fatalf("with cluster_domain corp: got %q", g)
	}
}

// A DestinationRule with a workloadSelector applies only to the workloads
// it selects, and errata cannot tell which workloads send a route's
// requests, so such a rule for the host makes the subset's answer not
// literal: one it alone defines is answered at the rule, not literal, and
// one a rule without a selector defines is answered there, not literal,
// whether the selector's rule lacks it or holds it too. With no such rule
// the answer is literal. Planted breaks: addDR indexing a rule with a
// selector among the others, where it shadowed prod's rule; subsetAnswer
// leaving scoped out of a found answer's mark.
func TestADestinationRuleOfAWorkloadSelectorIsNotLiteral(t *testing.T) {
	host := "reviews.prod.svc.cluster.local"
	sel := "  workloadSelector: {matchLabels: {app: web}}\n"
	none := "no value: the files hold nothing resolved_subsets lists, in the 3 files"
	for name, c := range map[string]struct{ a, b, want string }{
		"only the selector's rule defines it": {dr("shop", host, "", "v1") + sel, "", `a.yaml:3=shop/reviews.prod.svc.cluster.local subset v1 ! {DestinationRule "shop/d"}`},
		"the selector's rule lacks it":        {dr("shop", host, "", "v2") + sel, dr("prod", "reviews", "", "v1"), `b.yaml:7=shop/reviews.prod.svc.cluster.local subset v1 ! {DestinationRule "prod/d"}`},
		"a selector's rule of a wildcard":     {dr("prod", "*.prod.svc.cluster.local", "", "v1") + sel, dr("prod", "reviews", "", "v1"), `b.yaml:7=shop/reviews.prod.svc.cluster.local subset v1 ! {DestinationRule "prod/d"}`},
		"a selector's rule of another host":   {dr("shop", "ratings.prod.svc.cluster.local", "", "v1") + sel, dr("prod", "reviews", "", "v1"), `b.yaml:7=shop/reviews.prod.svc.cluster.local subset v1 {DestinationRule "prod/d"}`},
		"a null selector is none":             {dr("shop", host, "", "v2") + "  workloadSelector: null\n", dr("prod", "reviews", "", "v1"), none},
	} {
		got := names(t, resolvedSubsets, "vs.yaml", vsTo("shop", host, "v1"), "a.yaml", c.a, "b.yaml", c.b)
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, c.want)
		}
	}
}
