package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "istio", Config: ready}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// meshYAML is a namespace shop whose VirtualService routes to the subsets
// v1 and v2 of reviews, through the Gateway public, and to port 9080 of
// the Service reviews, all of which exist.
const meshYAML = `apiVersion: networking.istio.io/v1
kind: VirtualService
metadata: {name: reviews, namespace: shop}
spec:
  hosts: [reviews]
  gateways: [public]
  http:
  - route:
    - destination: {host: reviews, subset: v1, port: {number: 9080}}
      weight: 90
    - destination: {host: reviews, subset: v2}
      weight: 10
---
apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata: {name: reviews, namespace: shop}
spec:
  host: reviews.shop.svc.cluster.local
  subsets:
  - name: v1
  - name: v2
---
apiVersion: networking.istio.io/v1
kind: Gateway
metadata: {name: public, namespace: shop}
`

// serviceYAML is the Service reviews, in a file of its own.
const serviceYAML = `apiVersion: v1
kind: Service
metadata:
  name: reviews
  namespace: shop
spec:
  ports:
  - port: 9080
`

// ready are the ready-made rules docs/reference.md gives: every subset a
// route names is defined, every host it sends to exists, every gateway a
// VirtualService binds exists, and every port it sends to is exposed.
const ready = `checks:
  - id: subsets-exist
    reason: a route to a subset no DestinationRule defines fails at run time and not at apply
    scope: repo
    extract:
      named: {istio: {files: [mesh/*.yaml], names: route_subsets}}
      defined: {istio: {files: [mesh/*.yaml], names: resolved_subsets}}
    allow_empty: [named, defined]
    assert: named.all(s, s in defined)
  - id: hosts-exist
    reason: a route to a host no Service or ServiceEntry has fails at run time and not at apply
    scope: repo
    extract:
      named: {istio: {files: [mesh/*.yaml], names: route_hosts}}
      found: {istio: {files: [mesh/*.yaml], names: resolved_hosts}}
    allow_empty: [named, found]
    assert: named.all(h, h in found)
  - id: gateways-exist
    reason: a VirtualService bound to a gateway that does not exist routes nothing through it
    scope: repo
    extract:
      bound: {istio: {files: [mesh/*.yaml], names: bound_gateways}}
      defined: {istio: {files: [mesh/*.yaml], names: gateways}}
    allow_empty: [bound, defined]
    assert: bound.all(g, g in defined)
  - id: ports-exposed
    reason: a route to a port the Service does not expose sends traffic nowhere
    scope: repo
    extract:
      named: {istio: {files: [mesh/*.yaml], names: route_ports}}
      exposed: {istio: {files: [mesh/*.yaml], names: resolved_ports}}
    allow_empty: [named, exposed]
    assert: named.all(p, p in exposed)
`

// errata runs the built plugin from the lock's pin, and the ready-made
// rules hold on a mesh whose names all resolve; each fails on its own
// break, naming the route's file and line: a subset the DestinationRule
// does not define, a host no Service has, a gateway no Gateway is, a port
// the Service does not expose. Planted breaks: Version left at its
// default, which the lock's 0.1.0 refused; subsetAnswer ignoring the
// subset's name; hostAnswer answering every host; listGateways listing no
// Gateway; portAnswer ignoring the port.
func TestTheReadyMadeRulesHold(t *testing.T) {
	files := map[string]string{"mesh/routes.yaml": meshYAML, "mesh/service.yaml": serviceYAML}
	if code, out := plug.Check(t, plug.Repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for _, c := range []struct{ old, new, rule, at string }{
		{"subset: v2}", "subset: v3}", "subsets-exist", "mesh/routes.yaml:11"},
		{"{host: reviews, subset: v2}", "{host: ratings}", "hosts-exist", "mesh/routes.yaml:11"},
		{"gateways: [public]", "gateways: [edge/public]", "gateways-exist", "mesh/routes.yaml:6"},
		{"number: 9080", "number: 9081", "ports-exposed", "mesh/routes.yaml:9"},
	} {
		broken := map[string]string{"mesh/routes.yaml": strings.Replace(meshYAML, c.old, c.new, 1), "mesh/service.yaml": serviceYAML}
		code, out := plug.Check(t, plug.Repo(t, broken))
		if code != cli.ExitErrata || !strings.Contains(out, "FALSE "+c.rule) || !strings.Contains(out, c.at) || strings.Count(out, "FALSE") != 1 {
			t.Errorf("%s: exit %d, want only %s false, naming %s:\n%s", c.new, code, c.rule, c.at, out)
		}
	}
}

// A Service exported to its own namespace alone answers no route from
// another: the hosts rule holds while the VirtualService is in shop with
// it, and fails once the Service moves to another namespace exported to
// "." and the route names it there. Planted break: hosts skipping visible.
func TestExportToIsHonoured(t *testing.T) {
	moved := strings.Replace(serviceYAML, "namespace: shop", "namespace: prod\n  annotations: {networking.istio.io/exportTo: \".\"}", 1)
	routes := strings.ReplaceAll(meshYAML, "host: reviews,", "host: reviews.prod.svc.cluster.local,")
	files := map[string]string{"mesh/routes.yaml": routes, "mesh/service.yaml": moved}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE hosts-exist") || !strings.Contains(out, "shop/reviews.prod.svc.cluster.local") {
		t.Fatalf("exit %d, want hosts-exist false for shop/reviews.prod.svc.cluster.local:\n%s", code, out)
	}
	files["mesh/service.yaml"] = strings.Replace(moved, `"."`, `"*"`, 1)
	if code, out := plug.Check(t, plug.Repo(t, files)); strings.Contains(out, "hosts-exist") && strings.Contains(out, "FALSE hosts-exist") {
		t.Fatalf("exported to every namespace: exit %d, want hosts-exist to hold:\n%s", code, out)
	}
}

// A file that does not parse makes every rule unknown, with the plugin's
// message naming the file. Planted break: load passing over a file whose
// parse failed.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"mesh/routes.yaml": meshYAML, "mesh/service.yaml": serviceYAML, "mesh/broken.yaml": "kind: [\n"}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "mesh/broken.yaml") {
		t.Fatalf("exit %d, want 1 with the rules unknown, naming mesh/broken.yaml:\n%s", code, out)
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. The refusal is the host's, core.CheckSource,
// whose own tests and the cfn plugin's witness it; this test holds that it
// covers the istio kind's files too.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "service.yaml")
	plugintest.Write(t, outside, serviceYAML, 0o644)
	files := map[string]string{"mesh/routes.yaml": meshYAML, "errata.yaml": strings.Replace(ready, "files: [mesh/*.yaml], names: route_hosts", "files: [mesh/*.yaml, ../service.yaml], names: route_hosts", 1)}
	code, out := plug.Check(t, plug.Repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	// A glob leaves a link out of the files it matches, so the entry names
	// the file the link stands at.
	named := strings.ReplaceAll(ready, "files: [mesh/*.yaml]", "files: [mesh/routes.yaml, mesh/service.yaml]")
	root := plug.Repo(t, map[string]string{"mesh/routes.yaml": meshYAML, "errata.yaml": named})
	if err := os.Symlink(outside, filepath.Join(root, "mesh", "service.yaml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
