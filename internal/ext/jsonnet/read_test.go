package jsonnet

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A literal field reads its value at its own line, through locals,
// imports and objects joined by +.
func TestALiteralValueIsReadAtItsLine(t *testing.T) {
	main := "local lib = import 'lib.libsonnet';\n" +
		"lib + {\n" +
		"  deployment+: {},\n" +
		"  service: {\n" +
		"    port: 8080,\n" +
		"    name: 'api',\n" +
		"  },\n" +
		"}\n"
	lib := "{\n  deployment: { replicas: 3 },\n  mode: '1',\n  service: { port: 1 },\n}\n"
	fs := files("env/main.jsonnet", main, "env/lib.libsonnet", lib)
	want(t, read(t, specOf("service.port", opts{}), fs...), "env/main.jsonnet:5=8080")
	want(t, read(t, specOf("service.name", opts{}), fs...), "env/main.jsonnet:6=api")
	want(t, read(t, specOf("mode", opts{}), fs...), "env/lib.libsonnet:3=1")
	// deployment+: joins the library's object, so its fields are placed
	// at the +: field, the deepest the walk follows.
	want(t, read(t, specOf("deployment.replicas", opts{}), fs...), "env/main.jsonnet:3=3")
}

// A value a function computes is the value jsonnet prints, placed at the
// deepest field the walk reached.
func TestAComputedValueIsPlacedAtItsField(t *testing.T) {
	main := "local c(n, i) = { name: n, image: i };\n" +
		"{\n" +
		"  containers: [\n" +
		"    c('api', 'img:' + '1.2'),\n" +
		"    c('web', 'img:3'),\n" +
		"  ],\n" +
		"  replicas: 1 + 2,\n" +
		"}\n"
	fs := files("main.jsonnet", main)
	want(t, read(t, specOf("replicas", opts{}), fs...), "main.jsonnet:7=3")
	want(t, read(t, specOf("containers[?@.name == 'api'].image", opts{}), fs...), "main.jsonnet:3=img:1.2 key containers[0].image")
	want(t, read(t, specOf("containers[*].name", opts{}), fs...),
		"main.jsonnet:3=api key containers[0].name", "main.jsonnet:3=web key containers[1].name")
}

// Selection is lazy: a field that needs an external variable the entry
// does not give stops only the values that need it.
func TestOnlyTheSelectedValueIsEvaluated(t *testing.T) {
	main := "{\n  a: std.extVar('cluster'),\n  b: 'x',\n}\n"
	fs := files("main.jsonnet", main)
	want(t, read(t, specOf("b", opts{}), fs...), "main.jsonnet:3=x")
	wantContains(t, read(t, specOf("a", opts{}), fs...), "error: ", "main.jsonnet:2", "Undefined external variable: cluster")
	want(t, read(t, specOf("a", opts{extVars: []string{"cluster", "prod"}}), fs...), "main.jsonnet:2=prod")
}

// A file that does not parse, the entry or one it imports, makes the rule
// unknown rather than reading nothing. Planted break: read returning no
// values when the selection fails, which replied "no value".
func TestAFileThatDoesNotParseIsUnknown(t *testing.T) {
	wantContains(t, read(t, specOf("a", opts{}), files("main.jsonnet", "{\n  a: 1,\n")...), "error: ", "main.jsonnet")
	fs := files("main.jsonnet", "local lib = import 'lib.libsonnet';\n{\n  a: lib.b,\n}\n", "lib.libsonnet", "{ b: [ }\n")
	wantContains(t, read(t, specOf("a", opts{}), fs...), "error: ", "lib.libsonnet:1")
}

// A file whose top level is a function is read only when the entry gives
// tla, and then called with it as jsonnet --tla-str calls it.
func TestATopLevelFunctionTakesTheEntrysArguments(t *testing.T) {
	main := "function(cluster, replicas='2') {\n  cluster: cluster,\n  replicas: replicas,\n}\n"
	fs := files("main.jsonnet", main)
	wantContains(t, read(t, specOf("replicas", opts{}), fs...), "error: ", "give them in tla")
	want(t, read(t, specOf("cluster", opts{tla: []string{"cluster", "prod"}}), fs...), "main.jsonnet:2=prod")
	want(t, read(t, specOf("replicas", opts{tla: []string{"cluster", "prod"}}), fs...), "main.jsonnet:3=2")
	wantContains(t, read(t, specOf("cluster", opts{tla: []string{}}), fs...), "error: ", "cluster")
}

// A value a function call returns is placed at the deepest field the walk
// reached before the call, since the walk does not follow a call.
func TestAValueACallReturnsIsPlacedBeforeTheCall(t *testing.T) {
	lib := "{\n  make(i):: {\n    image: i,\n    port: 80,\n  },\n}\n"
	main := "local k = import 'k.libsonnet';\n{\n  app:\n    k.make('api:1'),\n}\n"
	fs := files("env/main.jsonnet", main, "env/k.libsonnet", lib)
	want(t, read(t, specOf("app.image", opts{}), fs...), "env/main.jsonnet:3=api:1")
	want(t, read(t, specOf("app.port", opts{}), fs...), "env/main.jsonnet:3=80")
}

// longList is a file whose field l is a list of n objects, item i at line
// i+3 with v 'x<i>'.
func longList(n int) string {
	var b strings.Builder
	b.WriteString("{\n  l: [\n")
	for i := range n {
		fmt.Fprintf(&b, "    { v: 'x%d' },\n", i)
	}
	b.WriteString("  ],\n}\n")
	return b.String()
}

// Each value's walk has a budget of its own, so the last of a long list
// is placed at its literal as the first is. Planted break: locate not
// resetting the walk's steps, which placed the last items at line 1.
func TestEachValueIsPlacedByAWalkOfItsOwn(t *testing.T) {
	n := maxWalk/4 + 500
	got := read(t, specOf("l[*].v", opts{}), files("main.jsonnet", longList(n))...)
	if len(got) != n {
		t.Fatalf("got %d values, want %d", len(got), n)
	}
	last := fmt.Sprintf("main.jsonnet:%d=x%d key l[%d].v", n+2, n-1, n-1)
	if got[0] != "main.jsonnet:3=x0 key l[0].v" || got[n-1] != last {
		t.Fatalf("first %q, last %q, want the last %q", got[0], got[n-1], last)
	}
}

// A selection evaluates the places of each step together, in a few
// snippets, not one or more for each value. Planted break: Select not
// preparing the places a step starts from, which cost a snippet for each
// item of the list.
func TestASelectionEvaluatesEachStepTogether(t *testing.T) {
	n := 3000
	s, err := parseSpec(json.RawMessage(specOf("l[*].v", opts{})))
	if err != nil {
		t.Fatal(err)
	}
	x, err := sent.Index(files("main.jsonnet", longList(n)))
	if err != nil {
		t.Fatal(err)
	}
	im := newImporter(x, s.searched("."), s.jpath, "main.jsonnet", rootCode("main.jsonnet", s))
	ev := &evaluator{vm: newVM(im, s)}
	ms, err := s.sel.Select(ev.root(), wire.MaxValues)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if k, err := m.Node.Kind(); err != nil || !k.Scalar() {
			t.Fatalf("%v, %v", k, err)
		}
		if _, err := m.Node.Text(); err != nil {
			t.Fatal(err)
		}
	}
	if len(ms) != n || ev.evals > 4 {
		t.Fatalf("%d values in %d evaluations, want %d in at most 4", len(ms), ev.evals, n)
	}
}

// A long step is described in snippets of at most maxBatch bytes of
// expressions, so none grows with the selection, and a failure in a later
// snippet ends the selection. Planted break: Prepare not starting a new
// snippet at maxBatch.
func TestALongStepIsDescribedInBoundedSnippets(t *testing.T) {
	old := maxBatch
	t.Cleanup(func() { maxBatch = old })
	maxBatch = 200
	n := 100
	s, err := parseSpec(json.RawMessage(specOf("l[*].v", opts{})))
	if err != nil {
		t.Fatal(err)
	}
	x, err := sent.Index(files("main.jsonnet", longList(n)))
	if err != nil {
		t.Fatal(err)
	}
	im := newImporter(x, s.searched("."), s.jpath, "main.jsonnet", rootCode("main.jsonnet", s))
	ev := &evaluator{vm: newVM(im, s)}
	ms, err := s.sel.Select(ev.root(), wire.MaxValues)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != n || ev.evals < 10 || ev.evals > 30 {
		t.Fatalf("%d values in %d evaluations, want %d in 10 to 30", len(ms), ev.evals, n)
	}
	got := read(t, specOf("l[*].v", opts{}), files("main.jsonnet", strings.Replace(longList(n), "{ v: 'x90' }", "{ v: error 'late' }", 1))...)
	wantContains(t, got, "error: ", "late")
}

// A field name written with an escape is computed to the walk, so a value
// is never placed at a field it overrides. Planted break: literalText
// taking an escaped name as written, which placed 2 at the line of ab: 1.
func TestAnEscapedFieldNameIsNotReadAsWritten(t *testing.T) {
	want(t, read(t, specOf("ab", opts{}), files("main.jsonnet", "{\n  ab: 2,\n} + {\n  'ab': 2,\n}\n")...), "main.jsonnet:4=2")
	want(t, read(t, specOf("ab", opts{}), files("main.jsonnet", "{\n  ab: 1,\n} + {\n  'a\\u0062': 2,\n}\n")...), "main.jsonnet:1=2")
	want(t, read(t, specOf("ab", opts{}), files("main.jsonnet", "{\n  ab: 1,\n} + {\n  @'ab': 2,\n}\n")...), "main.jsonnet:4=2")
	want(t, read(t, specOf("v", opts{}), files("main.jsonnet", "{\n  v:\n    'a\\'b',\n}\n")...), "main.jsonnet:2=a'b")
	want(t, read(t, specOf("v", opts{}), files("main.jsonnet", "{\n  v:\n    @'a''b',\n}\n")...), "main.jsonnet:3=a'b")
}

// A filter compares by type, as errata's own filters do: '80' selects the
// string, 80 the number, and true, false and null themselves. Planted
// break: Kind taking a number for a string.
func TestAFilterComparesByType(t *testing.T) {
	code := "{\n  l: [\n    { p: 80, n: 'num' },\n    { p: '80', n: 'str' },\n    { p: true, n: 'bool' },\n    { p: null, n: 'null' },\n  ],\n}\n"
	fs := files("main.jsonnet", code)
	want(t, read(t, specOf("l[?@.p == '80'].n", opts{}), fs...), "main.jsonnet:4=str key l[1].n")
	want(t, read(t, specOf("l[?@.p == 8e1].n", opts{}), fs...), "main.jsonnet:3=num key l[0].n")
	want(t, read(t, specOf("l[?@.p == true].n", opts{}), fs...), "main.jsonnet:5=bool key l[2].n")
	want(t, read(t, specOf("l[?@.p == null].n", opts{}), fs...), "main.jsonnet:6=null key l[3].n")
	wantContains(t, read(t, specOf("l[?@.p == 'true'].n", opts{}), fs...), "no value: ")
}

// A number filter compares as jsonnet's own == does, as doubles: 0.1
// selects p: 0.1, which jsonnet prints as 0.10000000000000001, and an
// integer past 2^53 selects the number written the same way, which it
// prints rounded. Planted break: the node without SameNumber, which
// compared the literal's exact decimal with the printed text and selected
// nothing.
func TestANumberFilterComparesAsJsonnetDoes(t *testing.T) {
	code := "{\n  l: [\n    { p: 0.1, n: 'tenth' },\n    { p: 123456789012345678, n: 'big' },\n    { p: 0.3, n: 'three' },\n  ],\n}\n"
	fs := files("main.jsonnet", code)
	want(t, read(t, specOf("l[?@.p == 0.1].n", opts{}), fs...), "main.jsonnet:3=tenth key l[0].n")
	want(t, read(t, specOf("l[?@.p == 1e-1].n", opts{}), fs...), "main.jsonnet:3=tenth key l[0].n")
	want(t, read(t, specOf("l[?@.p == 123456789012345678].n", opts{}), fs...), "main.jsonnet:4=big key l[1].n")
	wantContains(t, read(t, specOf("l[?@.p == 0.30000000000000004].n", opts{}), fs...), "no value: ")
	wantContains(t, read(t, specOf("l[?@.p == 1e400].n", opts{}), fs...), "no value: ")
}

// A batch prints no long string: a filter over many long strings, which
// it only types, prints a few bytes for each, and a long string the path
// selects is read alone, whole. Planted break: the describer printing
// every string, which printed each 5000 characters.
func TestABatchPrintsNoLongString(t *testing.T) {
	n := 200
	code := "local s(i) = '" + strings.Repeat("x", 5000) + "' + i;\n{\n  l: [s(std.toString(i)) for i in std.range(1, " + strconv.Itoa(n) + ")] + [{ k: 1, v: s('!') }],\n}\n"
	s, err := parseSpec(json.RawMessage(specOf("l[?@.k == 1].v", opts{})))
	if err != nil {
		t.Fatal(err)
	}
	x, err := sent.Index(files("main.jsonnet", code))
	if err != nil {
		t.Fatal(err)
	}
	im := newImporter(x, s.searched("."), s.jpath, "main.jsonnet", rootCode("main.jsonnet", s))
	ev := &evaluator{vm: newVM(im, s)}
	ms, err := s.sel.Select(ev.root(), wire.MaxValues)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 {
		t.Fatalf("%d values, want 1", len(ms))
	}
	if ev.printed > 100*n {
		t.Errorf("the selection printed %d bytes for %d long strings, want at most %d", ev.printed, n, 100*n)
	}
	text, err := ms[0].Node.Text()
	if err != nil || text != strings.Repeat("x", 5000)+"!" {
		t.Errorf("the long value: %d bytes ending %q, %v", len(text), text[max(0, len(text)-3):], err)
	}
	evals := ev.evals
	if again, _ := ms[0].Node.Text(); again != text || ev.evals != evals {
		t.Errorf("a second Text: %d bytes in %d more evaluations", len(again), ev.evals-evals)
	}
}
