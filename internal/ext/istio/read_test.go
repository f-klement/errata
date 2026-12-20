package istio

import (
	"fmt"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// read is the reply to spec over the mesh fixture.
func read(t *testing.T, spec string) []string {
	t.Helper()
	return shown(ext.Extract(t, spec, accepttest.File("m.yaml", meshYAML)))
}

// A selector reads its key in each object it selects: from the spec, or
// with route in each destination of the routes it names, every one for
// "*". A DestinationRule is selected by its host as Istio reads it, so a
// short host and the full one select the same rule. An entry that selects
// nothing says why. Planted breaks: routeItems reading only http; matches
// comparing the host as written; selected counting an object it passed
// over.
func TestASelectorReadsItsKey(t *testing.T) {
	vs := `"virtualservice": [{"key": "namespace", "value": "shop"}, {"key": "name", "value": "reviews"}]`
	for spec, want := range map[string][]string{
		`{` + vs + `, "route": "*", "key": "destination.host"}`:                                                                       {"m.yaml:15=reviews", "m.yaml:21=reviews.shop.svc.cluster.local", "m.yaml:26=api.example.com"},
		`{` + vs + `, "route": "canary", "key": "destination.subset"}`:                                                                {"m.yaml:16=v2", "m.yaml:22=v3"},
		`{` + vs + `, "key": "gateways[*]"}`:                                                                                          {"m.yaml:8=public", "m.yaml:8=mesh", "m.yaml:8=edge/ingress"},
		`{"destinationrule": [{"key": "host", "value": "reviews.shop.svc.cluster.local"}], "key": "subsets[*].name"}`:                 {"m.yaml:35=v1", "m.yaml:36=v2"},
		`{"destinationrule": [{"key": "namespace", "value": "shop"}, {"key": "host", "value": "reviews"}], "key": "subsets[*].name"}`: {"m.yaml:35=v1", "m.yaml:36=v2"},
		`{"serviceentry": [], "key": "ports[*].number"}`:                                                                              {"m.yaml:50=443"},
		`{"gateway": [{"key": "namespace", "value": "edge"}], "key": "servers"}`:                                                      {`no value: no Gateway with namespace "edge" in m.yaml`},
		`{"destinationrule": [{"key": "host", "value": "ratings"}], "key": "host"}`:                                                   {`no value: no DestinationRule with host "ratings" in m.yaml`},
		`{` + vs + `, "route": "stable", "key": "destination.host"}`:                                                                  {`no value: the key "destination.host" selects nothing in the 1 object that is VirtualService with namespace "shop", name "reviews"`},
	} {
		if got := read(t, spec); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\ngot  %q\nwant %q", spec, got, want)
		}
	}
}

// A value of a field the file only computes is not literal: under a tag
// errata does not know, and in a template file one that holds the
// engine's tags or lies inside one of its blocks. So is every value of an
// object the selector chose by a computed name. A value that holds {{,
// which a Helm chart's template computes, is not literal in a file of any
// name, as a chart's templates/vs.yaml, both read by a key and in a list.
// Planted breaks: readObject dropping maybe; matches comparing a computed
// name; the call of MarkTemplated left out, which left both template
// values literal; readRoots or marks.computed passing over {{.
func TestAComputedValueIsNotLiteral(t *testing.T) {
	vs := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: !Ref n, namespace: shop}\nspec:\n  hosts: [a, b]\n"
	if got := shown(ext.Extract(t, `{"virtualservice": [{"key": "name", "value": "x"}], "key": "hosts[*]"}`, accepttest.File("vs.yaml", vs))); strings.Join(got, " ") != "vs.yaml:5=a ! vs.yaml:5=b !" {
		t.Errorf("a computed name: got %q", got)
	}
	tmpl := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n  hosts: [\"{{ host }}\", b]\n"
	if got := shown(ext.Extract(t, `{"virtualservice": [], "key": "hosts[*]"}`, accepttest.File("vs.yaml.j2", tmpl))); strings.Join(got, " ") != "vs.yaml.j2:5={{ host }} ! vs.yaml.j2:5=b" {
		t.Errorf("a template: got %q", got)
	}
	chart := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n  http:\n  - route:\n    - destination: {host: a, subset: \"{{ .Values.s }}\"}\n    - destination: {host: a, subset: v1}\n"
	if got := shown(ext.Extract(t, `{"virtualservice": [], "route": "*", "key": "destination.subset"}`, accepttest.File("templates/vs.yaml", chart))); strings.Join(got, " ") != "templates/vs.yaml:7={{ .Values.s }} ! templates/vs.yaml:8=v1" {
		t.Errorf("a Helm template by a key: got %q", got)
	}
	vsCond := ` {VirtualService "shop/r"}`
	if got := shown(ext.Extract(t, `{"names": "route_subsets"}`, accepttest.File("templates/vs.yaml", chart))); strings.Join(got, " ") != "templates/vs.yaml:7=shop/a.shop.svc.cluster.local subset {{ .Values.s }} !"+vsCond+" templates/vs.yaml:8=shop/a.shop.svc.cluster.local subset v1"+vsCond {
		t.Errorf("a Helm template in a list: got %q", got)
	}
	block := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n  hosts:\n  - b\n  # {% if prod %}\n  - c\n  # {% endif %}\n"
	if got := shown(ext.Extract(t, `{"virtualservice": [], "key": "hosts[*]"}`, accepttest.File("vs.yaml.j2", block))); strings.Join(got, " ") != "vs.yaml.j2:6=b vs.yaml.j2:8=c !" {
		t.Errorf("a template's block: got %q", got)
	}
}

// A route whose host the file only computes gives a reference that is not
// literal, and so is its answer. A Service whose name a template computes
// answers no host for certain, so a host no literal object answers gets a
// not literal answer at it, which makes the rule unknown rather than false,
// and so does one whose annotations, which may export it, are computed,
// though its name answers the host. A port the file only computes whole,
// port: !Ref p, is a reference that is not literal, not one left out.
// Planted breaks: refOf leaving the host's mark off; hostAnswer returning
// none in place of maybe; newIndex indexing a computed Service; portOf
// reading only port.number.
func TestAComputedReferenceOrTargetIsNotLiteral(t *testing.T) {
	got := shown(ext.Extract(t, `{"names": "route_hosts"}`, accepttest.File("vs.yaml", vsTo("shop", "!Ref h", ""))))
	if strings.Join(got, "") != `vs.yaml:8=shop/h.shop.svc.cluster.local ! {VirtualService "shop/r"}` {
		t.Errorf("a computed host: got %q", got)
	}
	port := vsTo("shop", "a", "") + "        port: !Ref p\n"
	got = shown(ext.Extract(t, `{"names": "route_ports"}`, accepttest.File("vs.yaml", port)))
	if strings.Join(got, "") != `vs.yaml:9=shop/a.shop.svc.cluster.local port p ! {VirtualService "shop/r"}` {
		t.Errorf("a computed port: got %q", got)
	}
	svc := "apiVersion: v1\nkind: Service\nmetadata: {name: \"{{ name }}\", namespace: shop}\n"
	got = shown(ext.Extract(t, `{"names": "resolved_hosts"}`, accepttest.File("vs.yaml", vsTo("shop", "a", "")), accepttest.File("svc.yaml.j2", svc)))
	if strings.Join(got, "") != `svc.yaml.j2:3=shop/a.shop.svc.cluster.local ! {Service "shop/{{ name }}"}` {
		t.Errorf("a computed Service: got %q", got)
	}
	annotated := "apiVersion: v1\nkind: Service\nmetadata: {name: a, namespace: shop, annotations: !Ref x}\n"
	got = shown(ext.Extract(t, `{"names": "resolved_hosts"}`, accepttest.File("vs.yaml", vsTo("shop", "a", "")), accepttest.File("svc.yaml", annotated)))
	if strings.Join(got, "") != `svc.yaml:3=shop/a.shop.svc.cluster.local ! {Service "shop/a"}` {
		t.Errorf("a Service of computed annotations: got %q", got)
	}
	tagged := "apiVersion: networking.istio.io/v1\nkind: !Ref k\nmetadata: {name: d, namespace: shop}\nspec: {host: a, subsets: [{name: v1}]}\n"
	got = shown(ext.Extract(t, `{"names": "resolved_subsets"}`, accepttest.File("vs.yaml", vsTo("shop", "a", "v1")), accepttest.File("dr.yaml", tagged)))
	if strings.Join(got, "") != `dr.yaml:3=shop/a.shop.svc.cluster.local subset v1 ! {object "shop/d"}` {
		t.Errorf("an object of a computed kind: got %q", got)
	}
}

// With route, a VirtualService whose routes, one route or a route's list
// of destinations the file only computes makes the rule unknown, as it
// does for the lists, rather than giving no value, which allow_empty
// would pass; and a route whose name the file only computes may be the
// route named, so its values are read as not literal. Planted breaks:
// routeLists passing a computed section, route, route list or item of one;
// routeItems passing over a route of a computed name.
func TestARouteSelectorRefusesTheRoutesAFileComputes(t *testing.T) {
	head := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n"
	refused := `VirtualService "shop/r" holds the value %q, which the file only computes`
	for _, c := range []struct {
		spec, http, want string
	}{
		{`"route": "*"`, "  http: !Include routes.yaml\n", fmt.Sprintf("m.yaml:5: "+refused, "routes.yaml")},
		{`"route": "*"`, "  tcp: [!Ref t]\n", fmt.Sprintf("m.yaml:5: "+refused, "t")},
		{`"route": "*"`, "  http:\n  - route: !Ref d\n", fmt.Sprintf("m.yaml:6: "+refused, "d")},
		{`"route": "*"`, "  http:\n  - route: [!Ref d]\n", fmt.Sprintf("m.yaml:6: "+refused, "d")},
		{`"route": "canary"`, "  http:\n  - name: canary\n    route: !Ref d\n", fmt.Sprintf("m.yaml:7: "+refused, "d")},
		{`"route": "canary"`, "  http:\n  - name: !Ref n\n    route: [{destination: {host: a, subset: v1}}]\n  - name: stable\n    route: [{destination: {host: a, subset: v2}}]\n", "m.yaml:7=v1 !"},
	} {
		got := shown(ext.Extract(t, `{"virtualservice": [], `+c.spec+`, "key": "destination.subset"}`, accepttest.File("m.yaml", head+c.http)))
		if strings.Join(got, "\n") != c.want && (len(got) != 1 || !strings.HasPrefix(got[0], "error: "+c.want)) {
			t.Errorf("%s %q:\ngot  %q\nwant %q", c.spec, c.http, got, c.want)
		}
	}
}

// The rule is unknown, naming the file and the line, for a file that does
// not parse, an Istio object of a version the plugin does not read, routes
// the file only computes, and an object of a computed kind that holds
// routes. A computed route, a route's computed route list or a computed
// item of one is refused too. Planted breaks: readKind passing an unknown
// version; hidden passing a tagged scalar; uncertain passing http;
// routeLists passing a computed route, route list or item of one.
func TestWhatErrataCannotReadMakesTheRuleUnknown(t *testing.T) {
	for data, want := range map[string]string{
		"kind: [\n": "m.yaml: ",
		"apiVersion: networking.istio.io/v2\nkind: VirtualService\n":                                                           `m.yaml: line 1: a VirtualService of "networking.istio.io/v2", a version errata-ext-istio does not read`,
		"apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r}\nspec:\n  http: !Include routes.yaml\n": `m.yaml:5: VirtualService "default/r" holds the value "routes.yaml", which the file only computes`,
		"apiVersion: networking.istio.io/v1\nkind: !Ref k\nspec:\n  http: []\n":                                                "m.yaml: the object at line 1 holds http under spec, but the file only computes its kind",
		"--- !Include more.yaml\n": "is a node the file only computes",
		"apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r}\nspec:\n  http: [!Ref r]\n":                     `m.yaml:5: VirtualService "default/r" holds the value "r"`,
		"apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r}\nspec:\n  http:\n  - route: !Ref r\n":           `m.yaml:6: VirtualService "default/r" holds the value "r"`,
		"apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r}\nspec:\n  tls:\n  - route: [!Include d.yaml]\n": `m.yaml:6: VirtualService "default/r" holds the value "d.yaml"`,
	} {
		got := shown(ext.Extract(t, `{"names": "route_hosts"}`, accepttest.File("m.yaml", data)))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], want) {
			t.Errorf("%q: got %q, want an error with %q", data, got, want)
		}
	}
}

// A spec the file only computes, such as spec: !Include s.yaml, may hold
// any route, gateway, host or subset, so every mode refuses it rather than
// read no value: the lists, route and key mode on a VirtualService, a
// DestinationRule chosen by its host, and an object whose kind the file
// computes too, whatever is read. The gateways bound are refused on any
// node on the way to a match's gateways. Planted breaks: routeLists, roots
// and uncertain passing a computed spec; matches passing over a computed
// spec for the host; gatewayLists passing the spec, a section, a route or
// a match's item.
func TestAComputedSpecIsRefusedInEveryMode(t *testing.T) {
	vs := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\n"
	drSpec := "apiVersion: networking.istio.io/v1\nkind: DestinationRule\nmetadata: {name: d, namespace: shop}\nspec: !Include s.yaml\n"
	uncertain := "apiVersion: networking.istio.io/v1\nkind: !Ref k\nmetadata: {name: r, namespace: shop}\nspec: !Include s.yaml\n"
	refused := `m.yaml:4: VirtualService "shop/r" holds the value "%s", which the file only computes`
	for _, c := range []struct{ spec, data, want string }{
		{`{"names": "route_hosts"}`, vs + "spec: !Include s.yaml\n", fmt.Sprintf(refused, "s.yaml")},
		{`{"names": "route_subsets"}`, vs + "spec: !Include s.yaml\n", fmt.Sprintf(refused, "s.yaml")},
		{`{"names": "bound_gateways"}`, vs + "spec: !Include s.yaml\n", fmt.Sprintf(refused, "s.yaml")},
		{`{"virtualservice": [], "route": "*", "key": "destination.subset"}`, vs + "spec: !Include s.yaml\n", fmt.Sprintf(refused, "s.yaml")},
		{`{"virtualservice": [], "route": "canary", "key": "destination.subset"}`, vs + "spec: !Include s.yaml\n", fmt.Sprintf(refused, "s.yaml")},
		{`{"virtualservice": [], "key": "http[*].route[*].destination.subset"}`, vs + "spec: !Include s.yaml\n", `m.yaml:4: the spec of VirtualService "shop/r" is the value "s.yaml", which the file only computes`},
		{`{"destinationrule": [{"key": "host", "value": "reviews"}], "key": "subsets[*].name"}`, drSpec, `m.yaml:4: the spec of DestinationRule "shop/d" is the value "s.yaml", which the file only computes`},
		{`{"names": "resolved_subsets"}`, uncertain, `m.yaml: the object at line 1 holds the value "s.yaml" under spec, which the file only computes`},
		{`{"destinationrule": [], "key": "host"}`, uncertain, `m.yaml: the object at line 1 holds the value "s.yaml" under spec, which the file only computes`},
		{`{"names": "bound_gateways"}`, vs + "spec:\n  http: !Include h.yaml\n", `m.yaml:5: VirtualService "shop/r" holds the value "h.yaml"`},
		{`{"names": "bound_gateways"}`, vs + "spec:\n  tcp: [!Ref t]\n", `m.yaml:5: VirtualService "shop/r" holds the value "t"`},
		{`{"names": "bound_gateways"}`, vs + "spec:\n  http:\n  - match: [!Ref m]\n", `m.yaml:6: VirtualService "shop/r" holds the value "m"`},
	} {
		got := shown(ext.Extract(t, c.spec, accepttest.File("m.yaml", c.data)))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], c.want) {
			t.Errorf("%s %q:\ngot  %q\nwant an error with %q", c.spec, c.data, got, c.want)
		}
	}
}

// A literal match item names no gateway: bound_gateways lists the
// gateways under it, never the item. Planted break: gatewayLists counting
// a route's match list among the lists of gateways.
func TestAMatchItemIsNoGateway(t *testing.T) {
	vs := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nmetadata: {name: r, namespace: shop}\nspec:\n  http:\n  - match: [web, {gateways: [public]}]\n"
	got := names(t, boundGateways, "m.yaml", vs)
	if want := `m.yaml:6=shop/public {VirtualService "shop/r"}`; strings.Join(got, "\n") != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// The values are held to max_bytes and to wire.MaxValues, and the
// matching of hosts to max_bytes comparisons. Planted breaks: add never
// refusing on bytes; charge never refusing.
func TestTheWorkIsBound(t *testing.T) {
	long := vsTo("shop", strings.Repeat("a", 3000)+".com", "")
	got := shown(ext.Within(2500).Extract(t, `{"names": "route_hosts"}`, accepttest.File("m.yaml", long)))
	if len(got) != 1 || !strings.Contains(got[0], "more than 2500 bytes in all") {
		t.Errorf("max_bytes: got %q", got)
	}
	var b strings.Builder
	for range wire.MaxValues + 1 {
		b.WriteString("- a\n")
	}
	vs := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nspec:\n  hosts:\n" + strings.ReplaceAll(b.String(), "- ", "  - ")
	got = shown(ext.Extract(t, `{"virtualservice": [], "key": "hosts[*]"}`, accepttest.File("m.yaml", vs)))
	if len(got) != 1 || !strings.Contains(got[0], "more than 100000 values") {
		t.Errorf("max values: got %.200q", got)
	}
	// 300 wildcard hosts, each compared with each of 300 ServiceEntry
	// hosts: 90000 comparisons, past the 50000 of max_bytes, in a file
	// whose nodes max_bytes allows.
	routes := "apiVersion: networking.istio.io/v1\nkind: VirtualService\nspec:\n  http:\n  - route:\n" + strings.Repeat("    - destination: {host: '*.a'}\n", 300)
	entries := "---\napiVersion: networking.istio.io/v1\nkind: ServiceEntry\nspec:\n  hosts:\n" + strings.Repeat("  - '*x.example'\n", 300)
	got = shown(ext.Within(50000).Extract(t, `{"names": "resolved_hosts"}`, accepttest.File("m.yaml", routes+entries)))
	if len(got) != 1 || !strings.Contains(got[0], "comparisons max_bytes allows") {
		t.Errorf("comparisons: got %.300q", got)
	}
}
