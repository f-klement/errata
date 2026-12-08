package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// version is the release the tests build the plugin as, set the way the
// release sets it.
const version = "0.1.0"

// bin is the plugin, built once for the tests with the release's ldflags;
// syms the functions it calls and base the functions the baseline program
// in testdata/baseline calls, as go tool nm lists them in a build for
// linux/amd64 with inlining off in errata's packages.
var (
	bin  []byte
	syms []string
	base []string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "errata-ext-istio-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	err = build(dir)
	os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// build builds the plugin into dir as the release does and reads it into
// bin, and lists into syms the functions the plugin calls and into base
// the ones the baseline program calls, both built alike.
func build(dir string) error {
	path := filepath.Join(dir, "errata-ext-istio")
	ldflags := "-X github.com/f-klement/errata/internal/ext/istio.Version=" + version
	if err := goBuild(path, ".", nil, "-ldflags", ldflags); err != nil {
		return err
	}
	var err error
	if syms, err = called(filepath.Join(dir, "istio-calls"), "."); err != nil {
		return err
	}
	if base, err = called(filepath.Join(dir, "baseline-calls"), "./testdata/baseline"); err != nil {
		return err
	}
	bin, err = os.ReadFile(path)
	return err
}

// goBuild builds the package pkg into path with the environment and build
// flags given, with cgo off, as the release builds a plugin.
func goBuild(path, pkg string, env []string, flags ...string) error {
	args := append(append([]string{"build"}, flags...), "-o", path, pkg)
	b := exec.CommandContext(context.Background(), "go", args...)
	b.Env = append(append(os.Environ(), "CGO_ENABLED=0"), env...)
	if out, err := b.CombinedOutput(); err != nil {
		return fmt.Errorf("building %s: %w\n%s", pkg, err, out)
	}
	return nil
}

// called builds the package pkg into path with inlining off in errata's
// packages and lists the functions the executable holds: each function of
// the standard library that errata's code calls is one of them, even one a
// release build inlines, as it inlines core's call of syscall.Openat into a
// call of syscall.openat, which the plugin links anyway to open nothing but
// its standard streams. The standard library is built as the release builds
// it, from the build cache. The build is for linux/amd64 on every machine,
// so the plugin and the baseline are compared on the same target wherever
// the test runs.
func called(path, pkg string) ([]string, error) {
	env := []string{"GOOS=linux", "GOARCH=amd64"}
	if err := goBuild(path, pkg, env, "-gcflags=github.com/f-klement/errata/...=-l"); err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(context.Background(), "go", "tool", "nm", path).Output()
	if err != nil {
		return nil, fmt.Errorf("go tool nm: %w", err)
	}
	var fns []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) >= 3 && (f[1] == "T" || f[1] == "t") {
			fns = append(fns, f[2])
		}
	}
	return fns, nil
}

// reachesOut matches the functions of the packages through which a
// program opens, creates, stats, lists or changes a path, starts a program
// or reaches the network: os and the packages below it, syscall,
// golang.org/x/sys and the runtime's own syscall and poll packages, io/fs,
// io/ioutil, path/filepath, net and crypto/tls. Every function of these is
// held to the baseline's, since a name list of the ones that reach out
// misses one it does not name, such as syscall.Openat.
var reachesOut = regexp.MustCompile(`^(os[./]|syscall\.|golang\.org/x/sys/|internal/(poll|syscall)[./]|io/(fs|ioutil)\.|path/filepath\.|net[./]|crypto/tls\.|vendor/golang\.org/x/net/)`)

// The plugin links errata's yaml and json readers, core and core/workload,
// and core also holds the built in readers' reads of files, which import
// os, syscall and path/filepath;
// the linker leaves out every function the plugin cannot call. So the
// plugin is held to the functions of reachesOut that the baseline program
// links: the ones Go's runtime and os link into every program, the reads
// and writes of the standard streams, os.Exit, and path/filepath's Clean
// and ToSlash, which core.FileParts calls on a file's name. A
// function of those packages that the baseline does not link fails, so a
// call through core that reaches out fails here. So does one the baseline
// links and the plugin does not, which keeps the baseline as small as what
// the plugin does. The same toolchain builds both, so a Go release moves
// them together and the test needs no edit on a bump; the baseline sits
// beside the test, so no other plugin's change can widen it.
//
// The symbols cannot show a raw system call: syscall.Syscall and
// syscall.Syscall6, and their Raw forms, are linked by both, since writing
// the reply goes through them, and a call of them in core opens a socket
// as well as a file. forbidigo's pattern for them in .golangci.yml refuses
// that call in every package, under any import name, and its pattern
// ^time\.LoadLocation$ a read of the machine's zone files. depguard's
// istio-is-offline holds the plugin's own package to its imports.
//
// The test finds main.main and istio.Main among the plugin's functions,
// and main.main and encoding/json.Unmarshal among the baseline's, first,
// so a list that read nothing passes no executable. Planted breaks: main
// reading a file with os.Open before it answers; core.CheckPath calling
// os.Stat on the path; the baseline without filepath.Clean.
func TestTheExecutableLinksNothingThatReachesOut(t *testing.T) {
	holds(t, "the plugin", syms, "main.main", "github.com/f-klement/errata/internal/ext/istio.Main")
	holds(t, "the baseline", base, "main.main", "encoding/json.Unmarshal")
	plugin, baseline := outward(syms), outward(base)
	for _, s := range slices.Sorted(maps.Keys(plugin)) {
		if !baseline[s] {
			t.Errorf("the plugin links %s, which the baseline program does not: a function of a package that can reach out of the request", s)
		}
	}
	for _, s := range slices.Sorted(maps.Keys(baseline)) {
		if !plugin[s] {
			t.Errorf("the baseline program links %s, which the plugin does not; keep testdata/baseline to what the plugin does", s)
		}
	}
}

// reachesOut matches a function of each package through which a program
// reaches out, and none of a package that cannot. Planted break:
// golang.org/x/sys left out of it, whose calls the plugin would then link
// unchecked but for the syscall functions they happen to jump to.
func TestReachesOutNamesEachWayOut(t *testing.T) {
	for _, s := range []string{
		"os.Open", "os/exec.Command", "syscall.Openat", "golang.org/x/sys/unix.Openat",
		"internal/poll.(*FD).Read", "internal/syscall/unix.Fcntl", "io/fs.ReadFile",
		"io/ioutil.ReadFile", "path/filepath.Walk", "net.Dial", "net/http.Get", "crypto/tls.Dial",
		"vendor/golang.org/x/net/dns/dnsmessage.(*Parser).Start",
	} {
		if !reachesOut.MatchString(s) {
			t.Errorf("reachesOut does not match %s", s)
		}
	}
	for _, s := range []string{"encoding/json.Unmarshal", "strings.Cut", "github.com/f-klement/errata/internal/extract/core.CheckPath"} {
		if reachesOut.MatchString(s) {
			t.Errorf("reachesOut matches %s, which reaches nothing", s)
		}
	}
}

// outward is the set of fns that reachesOut matches.
func outward(fns []string) map[string]bool {
	set := map[string]bool{}
	for _, s := range fns {
		if reachesOut.MatchString(s) {
			set[s] = true
		}
	}
	return set
}

// holds fails the test unless fns, the functions of the executable what
// names, holds each of names.
func holds(t *testing.T, what string, fns []string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !slices.Contains(fns, name) {
			t.Fatalf("go tool nm lists no %s among the %d functions of %s", name, len(fns), what)
		}
	}
}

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

// repo is a git repository holding files, and ready as errata.yaml unless
// files holds one, with the plugin vendored at its sum and pinned in
// errata.lock, as errata plugin install --vendor will leave one.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := sha256.Sum256(bin)
	sum := hex.EncodeToString(s[:])
	write(t, plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "istio", version, plugin.Platform(), sum), string(bin), 0o755)
	write(t, filepath.Join(root, plugin.LockFile), "istio "+version+" "+plugin.Platform()+" sha256:"+sum+"\n", 0o644)
	write(t, filepath.Join(root, "errata.yaml"), ready, 0o644)
	for name, text := range files {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		git := exec.CommandContext(t.Context(), "git", args...)
		git.Dir = root
		git.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// check runs errata check in root, as a user runs it, and returns its exit
// status and what it wrote.
func check(t *testing.T, root string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := cli.Execute(t.Context(), []string{"check", "--root", root}, &out, &out)
	return code, out.String()
}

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
	if code, out := check(t, repo(t, files)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	for _, c := range []struct{ old, new, rule, at string }{
		{"subset: v2}", "subset: v3}", "subsets-exist", "mesh/routes.yaml:11"},
		{"{host: reviews, subset: v2}", "{host: ratings}", "hosts-exist", "mesh/routes.yaml:11"},
		{"gateways: [public]", "gateways: [edge/public]", "gateways-exist", "mesh/routes.yaml:6"},
		{"number: 9080", "number: 9081", "ports-exposed", "mesh/routes.yaml:9"},
	} {
		broken := map[string]string{"mesh/routes.yaml": strings.Replace(meshYAML, c.old, c.new, 1), "mesh/service.yaml": serviceYAML}
		code, out := check(t, repo(t, broken))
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
	code, out := check(t, repo(t, files))
	if code != cli.ExitErrata || !strings.Contains(out, "FALSE hosts-exist") || !strings.Contains(out, "shop/reviews.prod.svc.cluster.local") {
		t.Fatalf("exit %d, want hosts-exist false for shop/reviews.prod.svc.cluster.local:\n%s", code, out)
	}
	files["mesh/service.yaml"] = strings.Replace(moved, `"."`, `"*"`, 1)
	if code, out := check(t, repo(t, files)); strings.Contains(out, "hosts-exist") && strings.Contains(out, "FALSE hosts-exist") {
		t.Fatalf("exported to every namespace: exit %d, want hosts-exist to hold:\n%s", code, out)
	}
}

// A file that does not parse makes every rule unknown, with the plugin's
// message naming the file. Planted break: load passing over a file whose
// parse failed.
func TestAFileThatDoesNotParseMakesTheRuleUnknown(t *testing.T) {
	files := map[string]string{"mesh/routes.yaml": meshYAML, "mesh/service.yaml": serviceYAML, "mesh/broken.yaml": "kind: [\n"}
	code, out := check(t, repo(t, files))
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
	write(t, outside, serviceYAML, 0o644)
	files := map[string]string{"mesh/routes.yaml": meshYAML, "errata.yaml": strings.Replace(ready, "files: [mesh/*.yaml], names: route_hosts", "files: [mesh/*.yaml, ../service.yaml], names: route_hosts", 1)}
	code, out := check(t, repo(t, files))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	// A glob leaves a link out of the files it matches, so the entry names
	// the file the link stands at.
	named := strings.ReplaceAll(ready, "files: [mesh/*.yaml]", "files: [mesh/routes.yaml, mesh/service.yaml]")
	root := repo(t, map[string]string{"mesh/routes.yaml": meshYAML, "errata.yaml": named})
	if err := os.Symlink(outside, filepath.Join(root, "mesh", "service.yaml")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
