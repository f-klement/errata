package devloop

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// tiltBase is a Tiltfile that builds two images, one by position and one
// by keyword, deploys a chart and names a resource's port forwards.
const tiltBase = `load('ext://restart_process', 'docker_build_with_restart')
docker_build('ghcr.io/shop/api', 'api', dockerfile='api/Dockerfile.dev')
docker_build(ref='ghcr.io/shop/web', context='web')
k8s_yaml(helm('chart', name='shop', values=['chart/values.yaml', 'chart/dev.yaml']))
k8s_resource('api', port_forwards=8080, resource_deps=['db'])
`

// readTilt reads spec in text, a Tiltfile, beside the other files.
func readTiltfile(t *testing.T, spec, text string, other ...wire.File) string {
	t.Helper()
	files := append([]wire.File{accepttest.File("Tiltfile", text)}, other...)
	return strings.Join(shown(ext.Extract(t, spec, files...)), " ")
}

// An argument is read by keyword or by the position Tilt's signature gives
// it, a list item by item, an int in decimal; where picks calls by a
// literal argument. Planted breaks: lookup counting keyword arguments as
// positions; signatures with context before ref.
func TestTiltArguments(t *testing.T) {
	for spec, want := range map[string]string{
		`{"call": "docker_build", "arg": "ref"}`:                                                             "Tiltfile:2=ghcr.io/shop/api Tiltfile:3=ghcr.io/shop/web",
		`{"call": "docker_build", "arg": "context"}`:                                                         "Tiltfile:2=api Tiltfile:3=web",
		`{"call": "docker_build", "arg": "dockerfile"}`:                                                      "Tiltfile:2=api/Dockerfile.dev",
		`{"call": "docker_build", "arg": "context", "where": [{"key": "ref", "value": "ghcr.io/shop/web"}]}`: `Tiltfile:3=web {where ref is "ghcr.io/shop/web"}`,
		`{"call": "helm", "arg": "values"}`:                                                                  "Tiltfile:4=chart/values.yaml Tiltfile:4=chart/dev.yaml",
		`{"call": "helm", "arg": "paths"}`:                                                                   "Tiltfile:4=chart",
		`{"call": "k8s_yaml", "arg": "yaml"}`:                                                                `Tiltfile:4=helm('chart', name='shop', values=['chart/values.yaml', 'chart/dev.yaml']) !`,
		`{"call": "k8s_resource", "arg": "port_forwards"}`:                                                   "Tiltfile:5=8080",
		`{"call": "k8s_resource", "arg": "workload", "where": [{"key": "new_name", "value": "x"}]}`:          "no value: gives no value",
		`{"list": "images"}`:                                                                                 "Tiltfile:2=ghcr.io/shop/api Tiltfile:3=ghcr.io/shop/web",
	} {
		if got := readTiltfile(t, spec, tiltBase); got != want && (!strings.HasPrefix(want, "no value: ") || !strings.Contains(got, want[len("no value: "):])) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// A call that may run more than once or not at all, one of a name the
// file binds, and an argument Starlark computes or that a *args may fill
// are not literal; a string whose escapes the plugin does not read is
// returned as written. Planted breaks: sure taking an if at the top;
// starString taking an escape it does not know; lookup ignoring
// **kwargs.
func TestTiltNotLiteral(t *testing.T) {
	for text, want := range map[string]string{
		"if True:\n  docker_build('a', '.')\n":                              "Tiltfile:2=a !",
		"for s in ['a']:\n  docker_build(s, s)\n":                           "Tiltfile:2=s !",
		"def docker_build(ref, context):\n  pass\ndocker_build('a', '.')\n": "Tiltfile:3=a !",
		"docker_build('a' + 'b', '.')\n":                                    "Tiltfile:1='a' + 'b' !",
		"docker_build(*args)\n":                                             "Tiltfile:1=docker_build(*args) !",
		"docker_build(context='.', **kw)\n":                                 "Tiltfile:1=docker_build(context='.', **kw) !",
		"docker_build(None, '.')\n":                                         "error: Tiltfile:1: docker_build takes no None for ref, so Tilt refuses the call",
		"None = 1\ndocker_build(None, '.')\n":                               "Tiltfile:2=None !",
		"x = docker_build('a', '.')\n":                                      "Tiltfile:1=a",
	} {
		if got := readTiltfile(t, `{"call": "docker_build", "arg": "ref"}`, text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	// A string of no rule and a value of any kind: target and cache.
	for _, c := range []struct{ spec, text, want string }{
		{`{"call": "docker_build", "arg": "target"}`, "docker_build('a', '.', target='\\x41')\n", `Tiltfile:1='\x41' !`},
		{`{"call": "docker_build", "arg": "target"}`, "docker_build('a', '.', target=r'a\\b')\n", `Tiltfile:1=a\b`},
		{`{"call": "docker_build", "arg": "target"}`, "docker_build('a', '.', target='a\\tb')\n", "Tiltfile:1=a\tb"},
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=0x10)\n", "Tiltfile:1=0x10 !"},
		{`{"call": "docker_build", "arg": "cache"}`, "docker_build('a', '.', cache=-5)\n", "Tiltfile:1=-5"},
	} {
		if got := readTiltfile(t, c.spec, c.text); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
	// None passed for an optional parameter Tilt takes a None for leaves
	// it unset, so it gives no value; Tilt refuses a None for ref, above,
	// and for the parameters of noneRefused. Planted break: unset taking
	// no None as unset.
	if got := readTiltfile(t, `{"call": "docker_build", "arg": "dockerfile"}`, "docker_build('a', '.', dockerfile=None)\n"); strings.Contains(got, "None") {
		t.Errorf("dockerfile=None: got %q, want no value", got)
	}
}

// A Tiltfile that loads or includes a file of the repository the request
// does not hold, or one it computes, makes the rule unknown; an extension
// and a file the request holds do not. What Starlark refuses makes it
// unknown too, and so do the arguments Tilt refuses to unpack, wherever
// the call stands. Planted breaks: loads passing a path not sent; keywords
// passing a positional argument after a keyword; numberError passing
// a float written as two tokens; unpack passing a keyword
// a position fills; escapeError taking any escape; compKind taking a list
// comprehension as a dict; passed taking a dockerfile beside
// dockerfile_contents; isNone taking a bound None.
func TestTiltRefusals(t *testing.T) {
	lib := accepttest.File("lib/util.star", "x = 1\n")
	for _, c := range []struct {
		text string
		with []wire.File
		want string
	}{
		{"load('./lib/util.star', 'x')\ndocker_build('a', '.')\n", nil, "lib/util.star, which the request does not hold"},
		{"load('./lib/util.star', 'x')\ndocker_build('a', '.')\n", []wire.File{lib}, "Tiltfile:2=a"},
		{"include('./lib/util.star')\n", nil, "which the request does not hold"},
		{"include(path)\n", nil, "a value the file computes"},
		{"load('../x.star', 'x')\n", nil, "outside the repository"},
		{"docker_build(context='.', 'a')\n", nil, "positional argument after a keyword"},
		{"docker_build('a', '.', ref='b')\n", nil, "gets two values for ref"},
		{"if False:\n  docker_build('a')\n", nil, "needs its argument context"},
		{"docker_build('a', '.', dockerfil='D')\n", nil, "takes no argument dockerfil"},
		{"k8s_yaml('a', True, 3)\n", nil, "takes at most 2 arguments"},
		{"k8s_yaml(yaml='a', -1)\n", nil, "positional argument after a keyword"},
		{"docker_build('a\\qb', '.')\n", nil, "the escape \\q"},
		{"docker_build('\\x80', '.')\n", nil, "past 127"},
		{"docker_build('\\ud800', '.')\n", nil, "surrogate"},
		{"docker_build('\\x4', '.')\n", nil, "escape"},
		{"docker_build('a', 017)\n", nil, "obsolete form of octal"},
		{"docker_build('a', 1_0)\n", nil, "the number 1_0, which its grammar of numbers ends before _0"},
		{"docker_build('a', 0x)\n", nil, "the number 0x, a base prefix with no digit after it"},
		{"docker_build('a', 1e400)\n", nil, "the number 1e400, a float with no digits in its exponent, or past"},
		{"docker_build('a', 0o" + strings.Repeat("7", 22) + ")\n", nil, "an int past 2^63-1"},
		{"docker_build('a', 08)\n", nil, "the number 08, a decimal int that starts with 0"},
		{"docker_build('a', 1 .5)\n", nil, "the number 1.5, written as two tokens"},
		{"docker_build('a', (1\n.5))\n", nil, "the number 1.5, written as two tokens"},
		{"docker_build('a', '.', cache=00)\n", nil, "Tiltfile:1=a"},
		{"x = b'a'\ndocker_build('a', '.')\n", nil, "syntax error"},
		{"x = rb'a'\ndocker_build('a', '.')\n", nil, "syntax error"},
		{"docker_build('a', context='.', context='b')\n", nil, "keyword argument context twice"},
		{"x = 1 if a is b else 2\n", nil, "no operator is"},
		{"x = a < b < c\n", nil, "chained without parentheses"},
		{"x = {1, 2}\n", nil, "set literal"},
		{"docker_build(\n", nil, "Tiltfile:2"},
		{"docker_build('a', '.', build_args={'x': '1'})\n", nil, "Tiltfile:1=a"},
		{"docker_build(*['a', '.'], dockerfile='D')\n", nil, "keyword argument after a *args"},
		{"docker_build(dockerfile='D', *['a', '.'])\n", nil, "Tiltfile:1=docker_build(dockerfile='D', *['a', '.']) !"},
		{"if True: docker_build('a', '.')\n# c\nelif False: pass\n", nil, "Tiltfile:1=a !"},
		{"docker_build('a', '.', build_args=['x'])\n", nil, "takes a dict for build_args"},
		{"docker_build('a', '.', build_args=[k for k in 'x'])\n", nil, "takes a dict for build_args"},
		{"docker_build('a', '.', build_args={k: 'v' for k in ['x']})\n", nil, "Tiltfile:1=a"},
		{"custom_build('a', 'c', ['.'], env=True)\ndocker_build('b', '.')\n", nil, "takes a dict for env"},
		{"docker_build('a', '.', dockerfile='D', dockerfile_contents='FROM x')\n", nil, "one of dockerfile and dockerfile_contents"},
		{"docker_build('a', '.', dockerfile=None, dockerfile_contents='FROM x')\n", nil, "Tiltfile:1=a"},
		{"docker_build('a', '.', container_args=None)\n", nil, "takes no None for container_args"},
	} {
		if got := readTiltfile(t, `{"call": "docker_build", "arg": "ref"}`, c.text, c.with...); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
	if got := readTiltfile(t, `{"call": "docker_build", "arg": "build_args"}`, "docker_build('a', '.', build_args={'x': '1'})\n"); !strings.Contains(got, "holds a dict") {
		t.Fatalf("got %q", got)
	}
}

// A literal of a kind Tilt does not take for an argument makes the rule
// unknown, an item of a list and a value of a dict too, and so does a
// string Tilt holds to a rule it breaks: a ref that is no image
// reference, a resource name or a label Kubernetes refuses, a mode Tilt
// does not know. A ref whose escapes the plugin does not read is refused,
// since it cannot be checked. Planted breaks: kinds passing every kind;
// itemKinds passing every item; dictKinds passing every value; kinds
// skipping filled; texts skipping its rule; ports passing every port; normalizedRef taking an upper case repository;
// validDigest taking any algorithm; nameRefusal passing a /; constantKind
// taking None as no literal; kAny without None; isNone not looking inside
// parentheses. A None is refused as an item, a key or a value wherever
// Tilt refuses one, and read where Tilt takes any value (cache) or only a
// dict's keys (ignore); a None in parentheses is a None.
func TestTiltKindsAndTexts(t *testing.T) {
	hex64 := strings.Repeat("a", 64)
	for _, c := range []struct{ text, want string }{
		{"docker_build(1, '.')\n", "takes a string for ref, not an int"},
		{"docker_build('a', '.', only=[None])\n", "takes a string as an item of only, not None"},
		{"docker_build('a', '.', build_args={'x': None})\n", "as a key or a value of build_args, not None"},
		{"docker_build('a', '.', build_args={None: 'x'})\n", "as a key or a value of build_args, not None"},
		{"k8s_resource('a', extra_pod_selectors=[{'a': None}])\ndocker_build('a', '.')\n", "as a key or a value of extra_pod_selectors, not None"},
		{"docker_build('a', '.', dockerfile=(None), ignore={'x': None}, cache=[None, {'x': None}])\n", "Tiltfile:1=a"},
		{"docker_build((None), '.')\n", "takes no None for ref"},
		{"docker_build(-1.5, '.')\n", "takes a string for ref, not a float"},
		{"docker_build(('a'), '.')\n", "Tiltfile:1=('a') !"},
		{"docker_build(['a'], '.')\n", "takes a string for ref, not a list"},
		{"docker_build('a', '.', dockerfile=['D'])\n", "takes a string for dockerfile, not a list"},
		{"docker_build('a', '.', pull=1)\n", "takes a bool for pull, not an int"},
		{"docker_build('a', '.', live_update='x')\n", "takes a list or a tuple or a dict for live_update, not a string"},
		{"docker_build('a', '.', live_update={'x': 1})\n", "takes no literal as an item of live_update, not a string"},
		{"docker_build('a', '.', ignore={'x': 1}, container_args={'y': {}})\n", "Tiltfile:1=a"},
		{"docker_build('a', '.', container_args={1: 'y'})\n", "takes a string as an item of container_args, not an int"},
		{"custom_build('a', [], ['.'])\n", "takes no empty list for command"},
		{"custom_build('a', '', ['.'])\n", "takes no empty string for command"},
		{"k8s_yaml(())\ndocker_build('a', '.')\n", "takes no empty tuple for yaml"},
		{"k8s_resource('a', port_forwards=['8000', 65536])\ndocker_build('a', '.')\n", "no port 65536"},
		{"k8s_resource('a', port_forwards=-1)\ndocker_build('a', '.')\n", "no port -1"},
		{"k8s_resource('a', port_forwards=0x10000)\ndocker_build('a', '.')\n", "no port 65536"},
		{"k8s_resource('a', port_forwards={'x': 1})\ndocker_build('a', '.')\n", "takes no port_forwards \"x\""},
		{"k8s_resource('a', port_forwards='bad_host:1:2')\ndocker_build('a', '.')\n", "its host is no host name"},
		{"k8s_resource('a', port_forwards='8000:x')\ndocker_build('a', '.')\n", "a port is an int from 0 to 65535"},
		{"k8s_resource('a', port_forwards=['localhost:8000:80', '10.0.0.1:1:2', '8000:80'])\ndocker_build('a', '.')\n", "Tiltfile:2=a"},
		{"docker_build('a', '.', live_update=['x'])\n", "takes no literal as an item of live_update"},
		{"docker_build('a', '.', live_update=[], ignore=('x',), entrypoint='e')\n", "Tiltfile:1=a"},
		{"docker_build('a', '.', container_args=[1])\n", "takes a string as an item of container_args, not an int"},
		{"docker_build('a', '.', build_args={'x': 1})\n", "as a key or a value of build_args, not an int"},
		{"docker_build('a', '.', build_args={1: 'x'})\n", "as a key or a value of build_args, not an int"},
		{"docker_build('a', '.', cache=[1, {2: 3}])\n", "Tiltfile:1=a"},
		{"k8s_resource('a', trigger_mode=1)\ndocker_build('a', '.')\n", "takes no literal for trigger_mode, not an int"},
		{"k8s_resource('a', extra_pod_selectors=[{'a': 1}])\ndocker_build('a', '.')\n", "as a key or a value of extra_pod_selectors"},
		{"k8s_resource('a', extra_pod_selectors=('x',))\ndocker_build('a', '.')\n", "for extra_pod_selectors, not a tuple"},
		{"k8s_resource('a', port_forwards=[8000, '9000:80'])\ndocker_build('a', '.')\n", "Tiltfile:2=a"},
		{"docker_build('API', '.')\n", "as it is no image reference"},
		{"docker_build('a\\\\b', '.')\n", "no image reference"},
		{"docker_build('a@sha256:bad', '.')\n", "no image reference"},
		{"docker_build('a@sha256:" + hex64 + "', '.')\n", "Tiltfile:1=a@sha256:" + hex64},
		{"docker_build('a@md5:" + hex64 + "', '.')\n", "digest is not one go-digest reads"},
		{"docker_build('" + hex64 + "', '.')\n", "image ID"},
		{"docker_build('gcr.io/P/a:1', '.')\n", "as it is no image reference"},
		{"docker_build('Gcr.io/p/a:1', '.')\n", "Tiltfile:1=Gcr.io/p/a:1"},
		{"docker_build('a/" + strings.Repeat("b", 255) + "', '.')\n", "longer than 255"},
		{"docker_build('a', '.', extra_tag=['a:1', 'B'])\n", "takes no extra_tag \"B\""},
		{"docker_build('\\x61', '.')\n", "escapes the plugin does not read"},
		{"k8s_resource('a/b')\ndocker_build('a', '.')\n", "may not be . or .."},
		{"k8s_resource('a', labels=['ok', 'a b'])\ndocker_build('a', '.')\n", "a label is 1 to 63"},
		{"k8s_resource('a', pod_readiness='x')\ndocker_build('a', '.')\n", "must be one of wait, ignore, succeeded"},
		{"k8s_resource('a', discovery_strategy='selectors-only', pod_readiness='')\ndocker_build('a', '.')\n", "Tiltfile:2=a"},
	} {
		if got := readTiltfile(t, `{"call": "docker_build", "arg": "ref"}`, c.text); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

// A call of Tilt's fail() refuses the file where it surely runs and
// leaves no value literal where it may; a fail the file binds is the
// file's. Two calls of one image ref that both surely run are refused, as
// Tilt refuses a ref defined twice, Docker Hub's names for one image
// included; where one may not run, no value of the file is literal. Planted
// breaks: runs taking every fail as one that may run; add ignoring
// failing; collisions passing two sure calls; image comparing refs as
// written; collisions leaving the file literal beside a call that may run.
func TestTiltFailAndCollisions(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"docker_build('a', '.')\nfail('stop')\n", "calls fail() where it always runs"},
		{"x = [fail('stop')]\ndocker_build('a', '.')\n", "calls fail() where it always runs"},
		{"if c:\n  fail('stop')\ndocker_build('a', '.')\n", "Tiltfile:3=a !"},
		{"def g():\n  fail('stop')\ndocker_build('a', '.')\n", "Tiltfile:3=a !"},
		{"def fail(m):\n  pass\nfail('x')\ndocker_build('a', '.')\n", "Tiltfile:4=a"},
		{"docker_build('a', '.')\ndocker_build('a', 'b')\n", "of docker.io/library/a ran already"},
		{"docker_build('a', '.')\ncustom_build('docker.io/library/a', 'c', ['.'])\n", "ran already"},
		{"docker_build('a', '.')\ndocker_build('index.docker.io/a', 'b')\n", "ran already"},
		{"docker_build('a', '.')\ndocker_build('a:1', 'b')\n", "Tiltfile:1=a Tiltfile:2=a:1"},
		{"docker_build('a', '.')\nif c:\n  docker_build('a', 'b')\n", "Tiltfile:1=a ! Tiltfile:3=a !"},
		{"docker_build('b', '.')\ndocker_build('a', '.')\nif c:\n  docker_build('a', 'b')\n", "Tiltfile:1=b !"},
		{"docker_build('a', '.')\ndocker_build('b', '.')\n", "Tiltfile:1=a Tiltfile:2=b"},
	} {
		if got := readTiltfile(t, `{"list": "images"}`, c.text); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

// A dict literal that writes one key twice, by the value Starlark gives
// it, is refused where it surely runs and leaves no value literal where it
// may; the literal arguments of Tilt's helper calls (live update steps,
// port_forward, link) are held to Tilt as the five functions' are, and a
// live_update of steps to Tilt's order of them. The first seventeen rows
// are i95-verify3's witnesses. Planted breaks: duplicates passing a
// repeated key; keyIdentity comparing strings as written; numberIdentity
// telling 1 from 1.0; callNode checking no helper call; stepsRefusal
// passing a step out of order; stepsRefusal passing no sync and no run.
func TestTiltHelpersAndDuplicates(t *testing.T) {
	k, r := "k8s_yaml('k8s.yaml')\n", "docker_build('api', '.')\nk8s_yaml('k8s.yaml')\n"
	for _, c := range []struct{ text, want string }{
		{"docker_build('api', '.', build_args={'A': 'b', 'A': 'c'})\n", "writes the key \"A\" twice"},
		{"x = {'a': 1, 'a': 2}\ndocker_build('api', '.')\n", "writes the key \"a\" twice"},
		{"docker_build('api', '.', build_args={'A': 'b', 'A': 'b'})\n", "twice"},
		{"docker_build('api', '.', ignore={'a': 1, 'a': 1})\n", "twice"},
		{k + "k8s_resource('api', extra_pod_selectors={'a': 'b', 'a': 'c'})\ndocker_build('api', '.')\n", "twice"},
		{"docker_build('api', '.', build_args={'A': 'b', ('A'): 'c'})\n", "twice"},
		{"docker_build('api', '.', live_update=[sync('.', None)])\n", "sync takes no None for remote_path"},
		{r + "k8s_resource('api', port_forwards=[port_forward(8000, None)])\n", "port_forward takes no None for container_port"},
		{r + "k8s_resource('api', links=[link('http://x', None)])\n", "link takes no None for name"},
		{"docker_build('api', '.', live_update=[sync(1, '/app')])\n", "sync takes a string for local_path, not an int"},
		{"docker_build('api', '.', live_update=[run(None)])\n", "run takes no None for cmd"},
		{"docker_build('api', '.', live_update=[fall_back_on(None)])\n", "hold no sync and no run"},
		{r + "k8s_resource('api', port_forwards=[port_forward('a')])\n", "port_forward takes an int for local_port, not a string"},
		{r + "k8s_resource('api', links=[link(5)])\n", "link takes a string for url, not an int"},
		{r + "k8s_resource('api', port_forwards=port_forward(8000, name=5))\n", "port_forward takes a string for name, not an int"},
		{"docker_build('api', '.', live_update=[sync('.', '/app'), run('x', trigger=[None])])\n", "as an item of trigger, not None"},
		{"docker_build('api', '.', live_update=[restart_container(None)])\n", "so Tilt refuses the call"},
		{"docker_build('api', '.', live_update=[sync('.', '/a'), restart_container(None)])\n", "restart_container takes at most 0 arguments"},
		{"x = {1: 'a', 1.0: 'b'}\ndocker_build('api', '.')\n", "the key 1 twice"},
		{"x = {'A': 1, '\\x41': 2}\ndocker_build('api', '.')\n", "twice"},
		{"x = {0x10: 1, -0: 2, 16: 3}\ndocker_build('api', '.')\n", "the key 16 twice"},
		{"x = {(1, None): 1, (1.0, None): 2}\ndocker_build('api', '.')\n", "twice"},
		{"x = {1.5: 1, 1.50: 2}\ndocker_build('api', '.')\n", "the key 1.5 twice"},
		{"x = {100000000000000000000: 1, 1e20: 2}\ndocker_build('api', '.')\n", "the key 100000000000000000000 twice"},
		{"x = {True: 1, 1: 2, 'a': 3, b: 4, b: 5, -1.5: 6, 'a' + 'b': 7, (b,): 9}\ndocker_build('api', '.')\n", "Tiltfile:2=api"},
		{"True = 1\nx = {True: 1, True: 2}\ndocker_build('api', '.')\n", "Tiltfile:3=api"},
		{"if c:\n  x = {'a': 1, 'a': 2}\ndocker_build('api', '.')\n", "Tiltfile:3=api !"},
		{"docker_build('api', '.', live_update=[sync('.', 'app')])\n", "a sync destination is an absolute path"},
		{"docker_build('api', '.', live_update=[run('x'), sync('.', '/app')])\n", "are not in the order"},
		{"docker_build('api', '.', live_update=(sync('.', '/app'), initial_sync()))\n", "are not in the order"},
		{"docker_build('api', '.', live_update=[initial_sync(), initial_sync(), sync('.', '/app')])\n", "are not in the order"},
		{"docker_build('api', '.', live_update=fall_back_on('a'))\n", "hold no sync and no run"},
		{"docker_build('api', '.', live_update=[initial_sync(), fall_back_on(None), fall_back_on('a'), sync('.', '/a'), sync('.', '/'), run(''), run({'a': 1}), restart_container()])\n", "Tiltfile:1=api"},
		{"docker_build('api', '.', live_update=[s, fall_back_on('a')])\n", "Tiltfile:1=api"},
		{"def sync(a, b):\n  pass\ndocker_build('api', '.', live_update=[sync(1, 'a')])\n", "Tiltfile:3=api"},
		{"docker_build('api', '.', live_update={'a': 1}.keys())\n", "Tiltfile:1=api"},
		{r + "k8s_resource('api', links=[link('localhost:8000'), link('http://x', name='')], port_forwards=port_forward(70000, -1, host='h', link_path=''))\n", "Tiltfile:1=api"},
		{r + "k8s_resource('api', links=[link('')])\n", "a link is no empty URL"},
		{r + "k8s_resource('api', links=[link('::')])\n", "net/url does not parse it"},
		{r + "k8s_resource('api', port_forwards=[port_forward(8000, link_path='%zz')])\n", "net/url does not parse it"},
		{r + "k8s_resource('api', port_forwards=[port_forward(True)])\n", "takes an int for local_port, not a bool"},
		{"docker_build('api', '.', live_update=[sync('.', '/app', 1)])\n", "sync takes at most 2 arguments"},
		{"docker_build('api', '.', live_update=[run('x', trigger=1)])\n", "run takes a string or a list or a tuple or a dict for trigger"},
	} {
		if got := readTiltfile(t, `{"list": "images"}`, c.text); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}
