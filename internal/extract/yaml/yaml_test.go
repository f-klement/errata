package yaml

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// build is Build without parsers, which no spec of these tests needs: the
// embedded steps are tested in internal/extract/core, through the facade.
func build(s Spec) (check.Extractor, error) { return Build(s, core.Parsers{}) }

// run builds s and extracts from root.
func run(t *testing.T, s Spec, root string) ([]check.Value, error) {
	t.Helper()
	return extracttest.Run(t, build, s, root)
}

// mustRun is run for an extraction that must succeed.
func mustRun(t *testing.T, s Spec, root string) []check.Value {
	t.Helper()
	return extracttest.MustRun(t, build, s, root)
}

// slowOnly skips t under -race, -short and Gremlins' mutation tag, as
// extracttest.SlowOnly says; make slow runs it from the Makefile's
// SLOW_TESTS.
func slowOnly(t *testing.T) {
	t.Helper()
	extracttest.SlowOnly(t)
}

func yamlSpec(path string) Spec { return Spec{File: "f.yaml", Path: path} }

// Each scalar keeps the text the file wrote, not what a decoder makes of it.
func TestYAMLScalarsKeepTheirText(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `float: 1.0
yes: true
null1: null
null2: ~
empty:
quoted: "1.0"
single: 'it''s'
octal: 0o17
date: 2026-10-17
block: |
  line one
  line two
folded: >
  a
  b
`})
	for path, want := range map[string]string{
		"float":  "1.0@1",
		"yes":    "true@2",
		"null1":  "null@3",
		"null2":  "~@4",
		"empty":  "@5",
		"quoted": "1.0@6",
		"single": "it's@7",
		"octal":  "0o17@8",
		"date":   "2026-10-17@9",
		"block":  "line one\nline two\n@10",
		"folded": "a b\n@13",
	} {
		if got := extracttest.Texts(mustRun(t, yamlSpec(path), root)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestYAMLPaths(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `metadata:
  labels:
    app.kubernetes.io/name: web
spec:
  containers:
    - name: a
      image: a:1
    - name: b
      image: b:2
      ports: [80, 443]
`})
	for path, want := range map[string]string{
		"metadata.labels['app.kubernetes.io/name']": "web@3",
		"spec.containers[*].image":                  "a:1@7 b:2@9",
		"spec.containers[-1].ports[*]":              "80@10 443@10",
		"spec.containers[0].ports[*]":               "",
		"spec.absent":                               "",
		"$.spec.containers[5].image":                "",
	} {
		if got := extracttest.Texts(mustRun(t, yamlSpec(path), root)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// The planted break: a path that stops at a mapping and one that stops at a
// sequence. Neither is a scalar, so the rule is unknown rather than empty.
func TestYAMLPathOnAContainerIsAnError(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "spec:\n  ports:\n    - 80\n"})
	_, err := run(t, yamlSpec("spec"), root)
	extracttest.WantError(t, err, `f.yaml: path "spec" selects a mapping at line 2, not a scalar; add [*] to take its members`)
	_, err = run(t, yamlSpec("spec.ports"), root)
	extracttest.WantError(t, err, `f.yaml: path "spec.ports" selects a sequence at line 3, not a scalar`)
}

func TestYAMLAliasAndMergeKey(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `x-common: &common
  image: base:1
  restart: always
x-more: &more
  restart: never
  user: app
services:
  web:
    <<: [*common, *more]
    restart: unless-stopped
  db:
    <<: *common
  copy: *common
`})
	for path, want := range map[string]string{
		"services.web.image":   "base:1@2",
		"services.web.restart": "unless-stopped@10",
		"services.web.user":    "app@6",
		"services.db.restart":  "always@3",
		"services.copy.image":  "base:1@2",
		"services.web['<<']":   "",
	} {
		if got := extracttest.Texts(mustRun(t, yamlSpec(path), root)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestYAMLSelectsDocuments(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": extracttest.Manifests})
	for sel, want := range map[[2]string]string{
		{"Deployment", ""}:    "2@7 3@13",
		{"Deployment", "web"}: "2@7",
		{"", "web"}:           "2@7 9@19",
		{"Service", ""}:       "9@19",
	} {
		s := Spec{File: "f.yaml", Path: "spec.replicas", Kind: sel[0], Name: sel[1]}
		if got := extracttest.Texts(mustRun(t, s, root)); got != want {
			t.Errorf("%v: got %q, want %q", sel, got, want)
		}
	}
}

// The planted breaks: no selector on a file of three documents, and a
// selector that matches none of them.
func TestYAMLDocumentSelectionRefuses(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": extracttest.Manifests})
	_, err := run(t, yamlSpec("spec.replicas"), root)
	extracttest.WantError(t, err, "f.yaml: holds 3 documents; set kind or name to select one")
	_, err = run(t, Spec{File: "f.yaml", Path: "spec.replicas", Kind: "Service", Name: "worker"}, root)
	extracttest.WantError(t, err, `f.yaml: no document has kind "Service" and name "worker"`)
}

func TestYAMLEmptyDocumentsAreSkipped(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"one.yaml":   "---\n# a comment\n---\na: 1\n---\n",
		"empty.yaml": "",
		"null.yaml":  "--- null\n",
	})
	if got := extracttest.Texts(mustRun(t, Spec{File: "one.yaml", Path: "a"}, root)); got != "1@4" {
		t.Errorf("one.yaml: %q", got)
	}
	if got := mustRun(t, Spec{File: "empty.yaml", Path: "a"}, root); len(got) != 0 {
		t.Errorf("empty.yaml: %v", got)
	}
	// A document that says null is not empty: $ selects it.
	if got := extracttest.Texts(mustRun(t, Spec{File: "null.yaml", Path: "$"}, root)); got != "null@1" {
		t.Errorf("null.yaml: %q", got)
	}
}

// What the node tree accepts and decoding refuses, which the walk refuses
// itself. Each body is a planted break; the parser's own refusals come last.
func TestYAMLThatDoesNotDecodeIsAnError(t *testing.T) {
	for body, want := range map[string]string{
		"a: 1\na: 2\n":                          `line 2: key "a" is repeated in one mapping`,
		"a: 1\n'a': 2\n":                        `line 2: key "a" is repeated in one mapping`,
		"x: &k a\nm: {a: 1, *k: 2}\n":           `line 2: key "a" is repeated in one mapping`,
		"b: &b {x: 1}\nm: {<<: *b, <<: *b}\n":   `line 2: key "<<" is repeated in one mapping`,
		"m: {'<<': 1, <<: {x: 1}}\n":            `line 1: key "<<" is repeated in one mapping`,
		"? [a]\n: 1\n":                          "line 1: a key is a mapping or a sequence; errata reads only scalar keys",
		"x: &k {a: 1}\nm: {*k: 1}\n":            "line 2: a key is a mapping or a sequence; errata reads only scalar keys",
		"a: !!int x\n":                          `line 1: "x" is not a valid !!int`,
		"!!bool maybe: 1\n":                     `line 1: "maybe" is not a valid !!bool`,
		"a: !!bool yes\n":                       `line 1: "yes" is not a valid !!bool`,
		"a: !!bool On\n":                        `line 1: "On" is not a valid !!bool`,
		"a: !!binary '%%%'\n":                   `line 1: "%%%" is not a valid !!binary`,
		"a: &x [*x]\n":                          "line 1: alias *x is inside the anchor it names",
		"a: &x {<<: *x}\n":                      "line 1: alias *x is inside the anchor it names",
		"a: {<<: 1}\n":                          "line 1: a merge key (<<) takes a mapping, an alias of one, or a sequence of those",
		"s: &s [1]\na: {<<: *s}\n":              "line 2: a merge key (<<) takes a mapping, an alias of one, or a sequence of those",
		"m: &m {x: 1}\na: {<<: [*m, 1]}\n":      "line 2: a merge key (<<) takes a mapping, an alias of one, or a sequence of those",
		"m: &a x\nn: {*a: 1, k: &a y, *a: 2}\n": "line 2: alias key *a is repeated in one mapping",
		"a: 1\n! aGk=: 2\n!!binary aGk=: 3\n":   "line 3: key \"aGk=\", as written, is repeated in one mapping",
		"a: *nowhere\n":                         "yaml: unknown anchor 'nowhere' referenced",
		"a: [\n":                                "yaml: line 1: did not find expected node content",
		"a: 1\n---\nb: [\n":                     "yaml: line 3: did not find expected node content",
	} {
		root := extracttest.Repo(t, map[string]string{"f.yaml": body})
		_, err := run(t, Spec{File: "f.yaml", Path: "a", Kind: "K"}, root)
		if err == nil || err.Error() != "f.yaml: "+want {
			t.Errorf("%q: error %v, want %q", body, err, "f.yaml: "+want)
		}
	}
}

// What decoding accepts, the walk accepts too: a merge key in each of its
// forms, a quoted "<<" key, keys that decode to the same value but are
// written differently, a tag the text fits, an anchor on a mapping key, an
// alias to an anchor in an earlier document, empty or not, and a later key's
// alias to an anchor inside a merge key's value.
func TestYAMLThatDecodesIsRead(t *testing.T) {
	for _, c := range []struct{ body, path, want string }{
		{"b: &b {x: 1}\na: {<<: *b}\n", "a.x", "1@1"},
		{"a: {<<: {x: 1}}\n", "a.x", "1@1"},
		{"b: &b {x: 1}\nc: &c {x: 2}\na: {<<: [*c, *b]}\n", "a.x", "2@2"},
		{"a: {'<<': 1, x: 2}\n", "a['<<']", "1@1"},
		{"a: {~: 1, null: 2, x: 3}\n", "a.null", "2@1"},
		{"a: {1: 1, 01: 2, x: !!int 3}\n", "a['01']", "2@1"},
		{"a: {&k x: 1, y: *k}\n", "a.y", "x@1"},
		{"--- &d {x: 9}\n--- {a: *d, kind: K}\n", "a.x", "9@1"},
		{"--- &e\n--- {a: {x: *e}}\n", "a.x", "@1"},
		{"x:\n  <<: &m {a: 1}\n  b: *m\n", "x.b.a", "1@2"},
		{"x: {<<: [&m {a: 1}], b: *m}\n", "x.b.a", "1@1"},
		{"x: {<<: {c: &m {a: 1}}, b: *m}\n", "x.b.a", "1@1"},
	} {
		root := extracttest.Repo(t, map[string]string{"f.yaml": c.body})
		got, err := run(t, Spec{File: "f.yaml", Path: c.path, Kind: map[bool]string{true: "K"}[strings.Contains(c.body, "kind")]}, root)
		if err != nil || extracttest.Texts(got) != c.want {
			t.Errorf("%q: got %s, %v, want %s", c.body, extracttest.Texts(got), err, c.want)
		}
		dec := yaml.NewDecoder(strings.NewReader(c.body))
		for {
			var v any
			if err := dec.Decode(&v); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Errorf("%q: yaml.v3 refuses it: %v", c.body, err)
				}
				break
			}
		}
	}
}

// FuzzYAML found this: yaml.v3 puts the empty value of a lone ? on line 2 of
// a one-line file.
func TestYAMLEmptyNodeAtTheEndStaysInsideTheFile(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "?", "g.yaml": "a:"})
	if got := extracttest.Texts(mustRun(t, Spec{File: "f.yaml", Path: "$[*]"}, root)); got != "@1" {
		t.Errorf("f.yaml: got %q", got)
	}
	if got := extracttest.Texts(mustRun(t, Spec{File: "g.yaml", Path: "a"}, root)); got != "@1" {
		t.Errorf("g.yaml: got %q", got)
	}
}

// A document whose kind is not a scalar, or whose metadata is not a mapping,
// matches no selector.
func TestYAMLSelectorSkipsDocumentsOfAnotherShape(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "kind: [Deployment]\nmetadata: web\n---\n- 1\n---\nkind: Deployment\nmetadata: {name: web}\nv: ok\n"})
	for sel, want := range map[[2]string]string{
		{"Deployment", ""}: "ok@8",
		{"", "web"}:        "ok@8",
	} {
		s := Spec{File: "f.yaml", Path: "v", Kind: sel[0], Name: sel[1]}
		if got := extracttest.Texts(mustRun(t, s, root)); got != want {
			t.Errorf("%v: got %q, want %q", sel, got, want)
		}
	}
}

// Aliases and merge keys may add maxExpanded nodes to a file, and no more.
// An anchor of k items stands for k+1 nodes, and each alias of it adds them.
// The planted break is one more alias, which a second document adds, since
// the count is for the whole file.
func TestYAMLExpansionLimit(t *testing.T) {
	const items, aliases = 999, core.MaxExpanded / 1000
	doc := "a: &a [" + strings.TrimSuffix(strings.Repeat("1, ", items), ", ") + "]\nb: [" + strings.TrimSuffix(strings.Repeat("*a, ", aliases), ", ") + "]\nkind: K\n"
	got := mustRun(t, Spec{File: "f.yaml", Path: "b[-1][-1]"}, extracttest.Repo(t, map[string]string{"f.yaml": doc}))
	if extracttest.Texts(got) != "1@1" {
		t.Errorf("at the limit: got %s", extracttest.Texts(got))
	}
	more := doc + "---\nkind: L\nc: *a\n"
	_, err := run(t, Spec{File: "f.yaml", Path: "b[0][0]", Kind: "K"}, extracttest.Repo(t, map[string]string{"f.yaml": more}))
	want := "f.yaml: line 6: aliases and merge keys expand to more than 1000000 nodes, the limit; write the repeated part out, or a regex extractor can still read the file"
	if err == nil || err.Error() != want {
		t.Errorf("error %v, want %q", err, want)
	}
}

// A merge key counts the nodes of what it names, so a chain of mappings that
// each merge the one before is refused once the copies would pass the limit,
// before they are made. The whole message is asserted, since expandKey's
// refusal starts with the same words: a chain refused there would pass a
// test of the start.
func TestYAMLMergeChainIsCounted(t *testing.T) {
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("- &a0 {k0: 1}\n")
		for i := 1; i < n; i++ {
			b.WriteString("- &a" + strconv.Itoa(i) + " {<<: *a" + strconv.Itoa(i-1) + ", k" + strconv.Itoa(i) + ": 1}\n")
		}
		return b.String()
	}
	got := mustRun(t, Spec{File: "f.yaml", Path: "[-1].k0"}, extracttest.Repo(t, map[string]string{"f.yaml": chain(100)}))
	if extracttest.Texts(got) != "1@1" {
		t.Errorf("a chain of 100: got %s", extracttest.Texts(got))
	}
	_, err := run(t, Spec{File: "f.yaml", Path: "[-1].k0"}, extracttest.Repo(t, map[string]string{"f.yaml": chain(1000)}))
	want := "f.yaml: line 817: aliases and merge keys expand to more than 1000000 nodes, the limit; write the repeated part out, or a regex extractor can still read the file"
	if err == nil || err.Error() != want {
		t.Errorf("error %v, want %q", err, want)
	}
}

// A merge key hashes every key of the mappings it merges, so a merged key
// counts against maxExpanded a node for every mergeKeyBytes bytes it holds.
// The planted break: merges of two keys of 64 KiB each, one merge past the
// limit, which took 212 s at 50000 merges of keys of 2 MB before the count.
func TestYAMLMergedKeyBytesAreCounted(t *testing.T) {
	key := strings.Repeat("k", 64<<10)
	per := 2*len(key)/mergeKeyBytes + 5 // the bytes, and the five nodes the alias of m adds
	file := func(merges int) string {
		var b strings.Builder
		// A key past 1024 characters takes the explicit form, ? key.
		b.WriteString("m: &m\n  ? " + key + "a\n  : 1\n  ? " + key + "b\n  : 2\nrefs:\n")
		for range merges {
			b.WriteString("  - {<<: *m}\n")
		}
		return b.String()
	}
	under := core.MaxExpanded / per
	if _, err := Parse([]byte(file(under))); err != nil {
		t.Fatalf("%d merges: %v", under, err)
	}
	_, err := Parse([]byte(file(under + 1)))
	extracttest.WantError(t, err, fmt.Sprintf("line %d: aliases and merge keys expand to more than 1000000 nodes, the limit, counting an alias key or a merged key as a node for every 64 bytes; write the repeated part out, or a regex extractor can still read the file", under+7))
}

// An alias used as a key stands for its anchor's text, which every mapping
// that uses it hashes, so it counts against maxExpanded one node and one
// more for every mergeKeyBytes bytes of that text. The planted break: alias
// keys of 64 KiB one past the limit, which at 10000 mappings with a key of
// 20 MB took 32.5 s before the count.
func TestYAMLAliasKeyBytesAreCounted(t *testing.T) {
	key := strings.Repeat("k", 64<<10)
	per := 1 + len(key)/mergeKeyBytes
	file := func(mappings int) string {
		var b strings.Builder
		b.WriteString("k:\n  ? &k " + key + "\n  : 1\nrefs:\n")
		for range mappings {
			b.WriteString("  - {*k : 1}\n")
		}
		return b.String()
	}
	under := core.MaxExpanded / per
	if _, err := Parse([]byte(file(under))); err != nil {
		t.Fatalf("%d mappings: %v", under, err)
	}
	_, err := Parse([]byte(file(under + 1)))
	extracttest.WantError(t, err, fmt.Sprintf("line %d: aliases and merge keys expand to more than 1000000 nodes, the limit, counting an alias key or a merged key as a node for every 64 bytes; write the repeated part out, or a regex extractor can still read the file", under+5))
}

// The depth of a value is the count of path steps that reach it. The reader
// reads a value at exactly core.MaxDepth and refuses one a level deeper,
// which is the planted break.
func TestYAMLDepthBoundary(t *testing.T) {
	deep := func(first string, n int) string { return first + strings.Repeat("[0]", n) }
	for _, c := range []struct {
		file, body, path string
	}{
		{"f.yaml", "a: " + extracttest.Nest(core.MaxDepth-1, "1") + "\n", deep("a", core.MaxDepth-1)},
	} {
		s := Spec{File: c.file, Path: c.path}
		if got := extracttest.Texts(mustRun(t, s, extracttest.Repo(t, map[string]string{c.file: c.body}))); got != "1@1" {
			t.Errorf("%s at depth %d: got %q", c.file, core.MaxDepth, got)
		}
		_, err := run(t, s, extracttest.Repo(t, map[string]string{c.file: strings.Replace(c.body, "1", "[1]", 1)}))
		want := c.file + ": line 1: nested more than 1000 levels deep, the limit; a regex extractor can still read the file"
		if err == nil || err.Error() != want {
			t.Errorf("error %v, want %q", err, want)
		}
	}
}

// Build refuses a file outside the repository and an empty path, under the
// yaml kind's name, and a read refuses a file it cannot open and one denser
// than the node limit allows. core's TestBuildRefusesFileOutsideRepository
// and TestNodeLimit find the same through every kind; this is the reader's
// own wiring of each, whose planted break is the refusal passed by.
func TestYAMLBuildAndReadRefuse(t *testing.T) {
	_, err := build(Spec{File: "../f.yaml", Path: "a"})
	extracttest.WantError(t, err, `yaml: file "../f.yaml" is outside the repository`)
	_, err = build(Spec{File: "f.yaml"})
	extracttest.WantError(t, err, "yaml: path is required")
	_, err = run(t, yamlSpec("a"), extracttest.Repo(t, nil))
	extracttest.WantError(t, err, "read f.yaml: no such file or directory")
	_, err = run(t, Spec{File: "f.yaml", Path: "a", MaxBytes: 70}, extracttest.Repo(t, map[string]string{"f.yaml": strings.Repeat("[", 60)}))
	extracttest.WantError(t, err, "f.yaml: the file can hold up to 124 nodes, over the limit of 10")
}

// ParseNotedBools loads a value tagged !!bool whose text its words take, as
// a boolean that keeps its text, and refuses any other word, and a key
// tagged !!bool with one of its words, as ParseNoted does.
func TestParseNotedBoolsTakesItsWords(t *testing.T) {
	parse := ParseNotedBools(func(text string) bool { return text == "yes" })
	docs, _, err := parse([]byte("a: !!bool yes\nb: !!bool true\n"), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := docs[0].Field["a"]; a.Type != core.TypeBool || a.Text != "yes" {
		t.Errorf("a: type %d, text %q; want a boolean, yes", a.Type, a.Text)
	}
	for body, want := range map[string]string{
		"a: !!bool no\n":  `line 1: "no" is not a valid !!bool`,
		"!!bool yes: 1\n": `line 1: "yes" is not a valid !!bool`,
	} {
		if _, _, err := parse([]byte(body), 0, nil); err == nil || err.Error() != want {
			t.Errorf("%q: error %v, want %q", body, err, want)
		}
	}
}

// ParseNoted notes each node once, an anchor's for its aliases too, with
// the tag the file wrote and whether it is a plain scalar with no tag: a
// quoted, a block or a tagged scalar is not plain, and a node the file
// wrote no tag on has none. Planted breaks: the note on every alias as
// well, which noted the anchored scalar twice; the tag yaml.v3 resolves
// noted, which gave "3.10" the tag !!float.
func TestParseNotedNotesTagsAndPlainScalars(t *testing.T) {
	type note struct {
		tag   string
		plain bool
	}
	got := map[string][]note{}
	docs, _, err := ParseNoted([]byte("a: &x 3.10\nb: '3.10'\nc: !!str 3.10\nd: |\n  t\ne: !reference [j, k]\nf: *x\n"), 0,
		func(n *core.Node, tag string, plain bool) {
			key := n.Text
			if n.Shape != core.Scalar {
				key = fmt.Sprintf("%s@%d", n.Shape, n.Line)
			}
			got[key] = append(got[key], note{tag, plain})
		})
	if err != nil || len(docs) != 1 {
		t.Fatalf("ParseNoted: %v, %d documents", err, len(docs))
	}
	want := map[string][]note{
		"3.10": {{"", true}, {"", false}, {"!!str", false}}, "t\n": {{"", false}},
		"j": {{"", true}}, "k": {{"", true}}, "a sequence@6": {{"!reference", false}}, "a mapping@1": {{"", false}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("noted %v, want %v", got, want)
	}
	if docs[0].Field["f"] != docs[0].Field["a"] {
		t.Fatal("the alias is not its anchor's node")
	}
}

// ParseKeyed notes each key a mapping writes once, in the file's order, a
// key before the keys below its value, with the mapping that holds it, its
// text there, the tag the file wrote, whether its style writes a string,
// and its place: a quoted, a literal or a folded key is quoted whether or
// not it has a tag, a tagged plain key is not, an alias key has its
// anchor's tag and quoting, a merge key is marked, and a key a merge adds
// is not noted again. A key under the non-specific ! has no tag, as
// yaml.v3 resolves it. Planted breaks: the alias key's own quoting noted,
// which left *q not quoted; the key noted after its value, which put the
// keys of b's mapping first; Merge noted false; the folded style left out
// of Quoted; Quoted taken from any style, the tag's too.
func TestParseKeyedNotesEachKeyAsWritten(t *testing.T) {
	data := "a: &p 1.10\nb:\n  '1.10': x\n  \"t\": {!!str 2: y, ! 3: z}\n  ? |-\n    4\n  : w\nc: &q '5'\nd: {*p : 1, *q : 2}\ne: &m {k: v}\nf:\n  <<: *m\ng: {!!str '6': v}\n? >-\n  7\n: u\n"
	var keys []Key
	docs, _, err := ParseKeyed([]byte(data), 0, nil, func(k Key) { keys = append(keys, k) }, nil)
	if err != nil || len(docs) != 1 {
		t.Fatalf("ParseKeyed: %v, %d documents", err, len(docs))
	}
	r := docs[0]
	maps := map[*core.Node]string{r: "root", r.Field["b"]: "b", r.Field["b"].Field["t"]: "t", r.Field["d"]: "d", r.Field["e"]: "e", r.Field["f"]: "f", r.Field["g"]: "g"}
	var got []string
	for _, k := range keys {
		got = append(got, fmt.Sprintf("%s %q %s quoted=%t %s %d:%d alias=%t merge=%t", maps[k.Map], k.Text, k.Tag, k.Quoted, k.Resolved, k.Line, k.Column, k.Alias, k.Merge))
	}
	want := []string{
		`root "a"  quoted=false !!str 1:1 alias=false merge=false`,
		`root "b"  quoted=false !!str 2:1 alias=false merge=false`,
		`b "1.10"  quoted=true !!str 3:3 alias=false merge=false`,
		`b "t"  quoted=true !!str 4:3 alias=false merge=false`,
		`t "2" !!str quoted=false !!str 4:9 alias=false merge=false`,
		`t "3"  quoted=false !!int 4:21 alias=false merge=false`,
		`b "4"  quoted=true !!str 5:5 alias=false merge=false`,
		`root "c"  quoted=false !!str 8:1 alias=false merge=false`,
		`root "d"  quoted=false !!str 9:1 alias=false merge=false`,
		`d "1.10"  quoted=false !!float 9:5 alias=true merge=false`,
		`d "5"  quoted=true !!str 9:13 alias=true merge=false`,
		`root "e"  quoted=false !!str 10:1 alias=false merge=false`,
		`e "k"  quoted=false !!str 10:8 alias=false merge=false`,
		`root "f"  quoted=false !!str 11:1 alias=false merge=false`,
		`f "<<"  quoted=false !!merge 12:3 alias=false merge=true`,
		`root "g"  quoted=false !!str 13:1 alias=false merge=false`,
		`g "6" !!str quoted=true !!str 13:5 alias=false merge=false`,
		`root "7"  quoted=true !!str 14:3 alias=false merge=false`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("noted\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// ParseKeyed notes the tag yaml.v3 resolves each plain key to, as yaml.v3
// v3.0.6 resolved it in a pod for each text of testdata/keys/keys.txt
// (yaml.v3.jsonl, written by testdata/keys/oracle/go): !!bool for True,
// !!null for ~, !!int for 0x10 and 0O17, !!float for 08, !!timestamp for
// 2001-1-1, !!str for 1:20 and 1e400. Planted break: Resolved noted as
// the written tag, "" for every plain key.
func TestParseKeyedNotesTheTagYAMLv3ResolvesAKeyTo(t *testing.T) {
	rows := 0
	for _, row := range keyRows(t, "yaml.v3.jsonl") {
		var keys []Key
		if _, _, err := ParseKeyed([]byte(row[0]+": 0\n"), 0, nil, func(k Key) { keys = append(keys, k) }, nil); err != nil {
			t.Fatalf("%q: %v", row[0], err)
		}
		if len(keys) != 1 || keys[0].Resolved != row[1] {
			t.Errorf("the key %q: noted %+v, want one resolved %s", row[0], keys, row[1])
		}
		rows++
	}
	if rows != 116 {
		t.Fatalf("replayed %d rows of yaml.v3.jsonl, want 116", rows)
	}
}

// keyRows is the rows of the oracle file name in testdata/keys, each a
// JSON array of strings, its first a text of keys.txt, without the row
// that names the loader's release.
func keyRows(t *testing.T, name string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "keys", name))
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for line := range strings.Lines(string(data)) {
		var row []string
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("%s: %q: %v", name, line, err)
		}
		if !strings.HasPrefix(row[0], "#") {
			rows = append(rows, row)
		}
	}
	return rows
}

// ParseKeyed notes each scalar outside a key that the file writes under a
// tag, once, in the file's order, with the tag, whether its style writes a
// string, and the place yaml.v3 gives it, at its anchor or its tag: not a
// tagged key, a tagged mapping or an alias of a tagged scalar, and not a
// scalar under the non-specific !, which yaml.v3 resolves as no tag.
// Planted breaks: a mapping noted; Quoted noted false.
func TestParseKeyedNotesEachTaggedScalar(t *testing.T) {
	data := "a: !!str 1\nb: &x !!str\n  '2'\nc: *x\nd: [!custom 3, ! 4]\ne: !!map {}\n!!str f: 5\n"
	var got []string
	_, _, err := ParseKeyed([]byte(data), 0, nil, nil, func(s Tagged) {
		got = append(got, fmt.Sprintf("%q %s quoted=%t %d:%d", s.Node.Text, s.Tag, s.Quoted, s.Line, s.Column))
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`"1" !!str quoted=false 1:4`, `"2" !!str quoted=true 2:4`, `"3" !custom quoted=false 5:5`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("noted\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// ParseNoted starts its count of the nodes aliases and merge keys add at
// the count it is given and returns where it ends, so two files each under
// core.MaxExpanded are refused together. Planted break: the count started
// at 0, which read the second file.
func TestParseNotedCarriesTheAliasCount(t *testing.T) {
	var b strings.Builder
	b.WriteString("a: &a {")
	for i := range 100 {
		fmt.Fprintf(&b, "k%d: 1, ", i)
	}
	b.WriteString("}\n")
	for i := range 3000 {
		fmt.Fprintf(&b, "m%d: {<<: *a}\n", i)
	}
	data := []byte(b.String())
	_, used, err := ParseNoted(data, 0, nil)
	if err != nil || used < core.MaxExpanded/2 || used > core.MaxExpanded {
		t.Fatalf("one file: %v, count %d; want between %d and %d", err, used, core.MaxExpanded/2, core.MaxExpanded)
	}
	_, _, err = ParseNoted(data, used, nil)
	extracttest.WantError(t, err, "aliases and merge keys expand to more than 1000000 nodes, the limit")
}

// In a set, a file with no document of the kind and name adds no value,
// where one file is refused for it; a file of several documents without a
// selector is refused in a set too. Planted breaks: the set's files read
// as one file, which refused the Service file; a file of one file read as
// a file of a set, which passed the one without the kind.
func TestYAMLFilesSelectByKind(t *testing.T) {
	root := extracttest.Tracked(t, map[string]string{
		"k/svc.yaml":  "kind: Service\nmetadata: {name: web}\n",
		"k/apps.yaml": "kind: Application\nmetadata: {name: a}\nspec: {rev: '1'}\n---\nkind: Application\nmetadata: {name: b}\nspec: {rev: '2'}\n",
		"k/x/c.yaml":  "kind: Application\nmetadata: {name: c}\nspec: {rev: '3'}\n",
	})
	vs, err := extracttest.Run(t, build, Spec{Files: []string{"k/**/*.yaml"}, Path: "spec.rev", Kind: "Application"}, root)
	if err != nil || extracttest.Texts(vs) != "1@3 2@7 3@3" || vs[0].At.File != "k/apps.yaml" || vs[2].At.File != "k/x/c.yaml" {
		t.Errorf("got %v, %v", vs, err)
	}
	_, err = extracttest.Run(t, build, Spec{File: "k/svc.yaml", Path: "spec.rev", Kind: "Application"}, root)
	extracttest.WantError(t, err, `k/svc.yaml: no document has kind "Application"`)
	_, err = extracttest.Run(t, build, Spec{Files: []string{"k/*.yaml"}, Path: "kind"}, root)
	extracttest.WantError(t, err, "k/apps.yaml: holds 2 documents; set kind or name to select one")
}

// merged is the review's shape: an anchor of 100 keys that m mappings
// merge.
func merged(m int) string {
	var b strings.Builder
	b.WriteString("base: &k {")
	for i := range 99 {
		fmt.Fprintf(&b, "k%d: 0, ", i)
	}
	b.WriteString("z: 0}\nm:\n")
	for range m {
		b.WriteString("- {<<: *k}\n")
	}
	return b.String()
}

// The files of a set share the budget on what aliases and merge keys add,
// as they share max_bytes: a file whose merges add more than half the
// budget reads alone and in a set of one, and two of them are refused at
// the second, naming the shared limit. 613 such files at the full budget
// each ran 82 s on builder before. Planted break: each file's parse
// started at 0, which read both.
func TestYAMLFilesShareTheAliasBudget(t *testing.T) {
	one := merged(2600)
	_, n, err := ParseNoted([]byte(one), 0, nil)
	if err != nil || n <= core.MaxExpanded/2 || n > core.MaxExpanded {
		t.Fatalf("one file adds %d nodes, %v; want more than half of %d and at most all", n, err, core.MaxExpanded)
	}
	alone := extracttest.Tracked(t, map[string]string{"d/a.yaml": one})
	if _, err := extracttest.Run(t, build, Spec{Files: []string{"d/*.yaml"}, Path: "m[0].z"}, alone); err != nil {
		t.Fatalf("one file: %v", err)
	}
	two := extracttest.Tracked(t, map[string]string{"d/a.yaml": one, "d/b.yaml": one})
	_, err = extracttest.Run(t, build, Spec{Files: []string{"d/*.yaml"}, Path: "m[0].z"}, two)
	extracttest.WantError(t, err, "d/b.yaml: line ")
	extracttest.WantError(t, err, fmt.Sprintf("aliases and merge keys expand to more than %d nodes", core.MaxExpanded))
	extracttest.WantError(t, err, "; the files of a set share the limits on aliases and merge keys")
	if _, err := extracttest.Run(t, build, Spec{File: "d/b.yaml", Path: "m[0].z"}, two); err != nil {
		t.Errorf("the second file alone: %v", err)
	}
}

// A tracked file whose name holds a newline, matched by a glob, is refused
// before the reader opens it, with the name quoted, so the reader's error
// cannot print it raw and forge a line of the text report: here a mapping
// where a scalar is wanted, which the reader's error would name the file
// for. A file: with a newline is refused when the spec is built. The
// review's shape (wave 4 of v0.2.3). Planted breaks: the control
// character check removed from Files.List, which printed the reader's error
// with the ERRATUM line raw; and from CheckSource, which built the spec.
func TestYAMLRefusesAPathWithAControlCharacter(t *testing.T) {
	forged := "x\nERRATUM forged (repo)\ny.yaml"
	root := extracttest.Tracked(t, map[string]string{forged: "a: {b: 1}\n", "ok.yaml": "a: '2'\n"})
	_, err := run(t, Spec{Files: []string{"*.yaml"}, Path: "a"}, root)
	extracttest.WantError(t, err, `yaml: files lists the glob "*.yaml", which matches "x\nERRATUM forged (repo)\ny.yaml", a tracked path that holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on; rename the file`)
	if vs := mustRun(t, Spec{Files: []string{"o*.yaml"}, Path: "a"}, root); extracttest.Texts(vs) != "2@1" {
		t.Errorf("a glob that matches no such path: %s", extracttest.Texts(vs))
	}
	_, err = build(Spec{File: forged, Path: "a"})
	extracttest.WantError(t, err, `yaml: file "x\nERRATUM forged (repo)\ny.yaml" holds a control character, a direction control or a line or paragraph separator, which a terminal or a report viewer would act on; rename the file`)
}

// A scalar under a tag errata does not know means what the program that
// loads the file makes of it, so its value is not literal, at its line, and
// keeps the text the file wrote; ParseNoted hands a reader the tag beside
// the node. The tags of YAML's core schema, !!timestamp and the
// non-specific ! keep their reading. A !!binary is not literal: every
// loader decodes it, so its text is not its value. Planted breaks:
// unknownTag always false; knownTags without !!str; a key's anchor read
// literal; knownTags with !!binary.
func TestYAMLUnknownTagIsNotLiteral(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `ref: !Ref AmiId
env: !ENV ${HOME}
secret: !secret db_password
include: !include other.yaml
verbatim: !<!Ref> x
"!!python": !!python/str x
str: !!str 8080
int: !!int 8080
float: !!float 1.5
bool: !!bool true
null: !!null ~
binary: !!binary aGk=
date: !!timestamp 2026-10-17
open: ! 12
quoted: "!Ref x"
&k !Ref keyed: 1
alias: *k
`})
	for path, want := range map[string]bool{
		"ref": true, "env": true, "secret": true, "include": true, "verbatim": true, "['!!python']": true,
		"str": false, "int": false, "float": false, "bool": false, "null": false, "binary": true,
		"date": false, "open": false, "quoted": false, "alias": true,
	} {
		vs := mustRun(t, yamlSpec(path), root)
		if len(vs) != 1 || vs[0].NotLiteral != want {
			t.Errorf("%s: %+v, want not literal %t", path, vs, want)
		}
	}
	vs := mustRun(t, yamlSpec("ref"), root)
	if vs[0].Text != "AmiId" || vs[0].At.Line != 1 {
		t.Errorf("ref: %+v, want the text AmiId at line 1", vs[0])
	}
	if Describe(yamlSpec("ref")).NotLiteral != true {
		t.Error("yaml is described as returning literal values only")
	}
}

// A tag of a %TAG directive's handle is a tag of another domain, which
// errata does not know either.
func TestYAMLTagOfADirectiveIsNotLiteral(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "%TAG !e! tag:example.com,2000:\n---\na: !e!foo y\nb: y\n"})
	if vs := mustRun(t, yamlSpec("a"), root); len(vs) != 1 || !vs[0].NotLiteral || vs[0].Text != "y" || vs[0].At.Line != 3 {
		t.Errorf("a: %+v", vs)
	}
	if vs := mustRun(t, yamlSpec("b"), root); len(vs) != 1 || vs[0].NotLiteral {
		t.Errorf("b: %+v", vs)
	}
}

// A filter refuses to compare a scalar under a tag errata does not know,
// and ParseNoted names the tag beside its node, for a reader that gives the
// tag a meaning.
func TestYAMLUnknownTagReadsBesideTheNode(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": "list:\n  - {name: !Ref api, port: 1}\n  - {name: web, port: 2}\n"})
	_, err := run(t, yamlSpec("list[?@.name == 'web'].port"), root)
	if err == nil || !strings.Contains(err.Error(), `a filter compares "api" at line 2, a value the file only computes`) {
		t.Errorf("a filter over a tagged scalar: %v", err)
	}
	tags := map[string]string{}
	_, _, err = ParseNoted([]byte("a: !Ref api\n"), 0, func(n *core.Node, tag string, _ bool) {
		if n.Shape == core.Scalar {
			tags[n.Text] = tag
		}
	})
	if err != nil || tags["api"] != "!Ref" {
		t.Errorf("ParseNoted noted %v, %v", tags, err)
	}
}

// A scalar below a mapping or a sequence under a tag errata does not know,
// such as CloudFormation's !If, or below a key under one, is not literal:
// the program that loads the file decides what the collection stands for,
// so a member's text is not the value it uses. A mapping handed over whole
// that holds such a scalar is not literal either. An alias below such a
// collection marks its anchor's scalars, and so every use of them. !!map,
// !!seq and the non-specific ! change nothing, and nor does a !!binary key,
// which errata reads decoded. Planted breaks: convert not passing the mark
// down; an alias below a tagged collection not marked; mapping not marking
// a value under a tagged key; knownTags without !!seq.
func TestYAMLTaggedCollectionIsNotLiteral(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `img: !If [prod, ami-1, ami-2]
props: {ImageId: !If [prod, ami-1, ami-2]}
m: !Foo {a: 1, b: [x]}
anc: &x a
join: !Join ['', [*x, b]]
base: &b {c: 1}
merged: !Foo {<<: *b}
seq: !!seq [s]
map: !!map {k: v}
open: ! [o]
!Ref key: v
!Ref deep: {d: 1}
!!binary aGk=: decoded
plain: p
`})
	for path, want := range map[string]bool{
		"img[1]": true, "props.ImageId[0]": true, "m.a": true, "m.b[0]": true, "join[1][1]": true,
		"anc": true, "base.c": true, "merged.c": true, "key": true, "deep.d": true,
		"seq[0]": false, "map.k": false, "open[0]": false, "hi": false, "plain": false,
	} {
		vs := mustRun(t, yamlSpec(path), root)
		if len(vs) != 1 || vs[0].NotLiteral != want {
			t.Errorf("%s: %+v, want not literal %t", path, vs, want)
		}
	}
	vs := mustRun(t, Spec{File: "f.yaml", Path: "props", As: "map"}, root)
	if len(vs) != 1 || !vs[0].NotLiteral {
		t.Errorf("props as a map: %+v, want not literal", vs)
	}
	if vs := mustRun(t, yamlSpec("img[1]"), root); vs[0].Text != "ami-1" || vs[0].At.Line != 1 {
		t.Errorf("img[1]: %+v, want the text ami-1 at line 1", vs[0])
	}
}

// yaml.v3 merges what a merge value names whatever tag the value carries
// (decoder.merge never reads it), and a merged key keeps the first value it
// gets, its own mapping's before any merged one. A loader that gives the tag
// a meaning may make the mapping something else, so a key merged from under a
// tag errata does not know is not literal, and one under a tag of YAML's own
// schema, the non-specific ! among them, reads as the file writes it. A key
// the mapping sets itself, or that an untagged source gives first, is the
// file's. FuzzYAML's seed 2b4959b50c1c16c3 is the local tag !: (#406).
// Planted break: convert not marking below a merge value's unknown tag.
func TestYAMLTaggedMergeValue(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `colon: {<<: !: {a: 1}}
open: {<<: ! {a: 1}}
verbatim: {<<: !<!> {a: 1}}
map: {<<: !!map {a: 1}}
str: {<<: !!str {a: 1}}
local: {<<: !x {a: 1, n: {b: 2}, s: [3]}}
set: {<<: !!set {a: 1}}
own: {a: 2, <<: !x {a: 1}}
seq: {<<: [{a: 1}, !x {a: 2, b: 3}]}
seqfirst: {<<: [!x {a: 1}, {a: 2, b: 3}]}
seqtag: {<<: !x [{a: 1}]}
anchor: &t !x {a: 1}
alias: {<<: *t}
key: {<<: {!x k: 1, j: 2}}
nested: {<<: {<<: !x {a: 1}, b: 2}}
outer: {<<: !x {<<: {a: 1}}}
`})
	for path, want := range map[string]bool{
		"colon.a": true, "local.a": true, "local.n.b": true, "local.s[0]": true, "set.a": true,
		"seq.b": true, "seqfirst.a": true, "seqtag.a": true, "alias.a": true, "key.k": true,
		"nested.a": true, "outer.a": true,
		"open.a": false, "verbatim.a": false, "map.a": false, "str.a": false, "own.a": false,
		"seq.a": false, "seqfirst.b": false, "key.j": false, "nested.b": false,
	} {
		if vs := mustRun(t, yamlSpec(path), root); len(vs) != 1 || vs[0].NotLiteral != want {
			t.Errorf("%s: %+v, want not literal %t", path, vs, want)
		}
	}
	if vs := mustRun(t, yamlSpec("own.a"), root); len(vs) != 1 || vs[0].Text != "2" {
		t.Errorf("own.a: %+v, want the mapping's own 2", vs)
	}
}

// A merge key tagged !!merge, written short, verbatim or through a %TAG
// handle, is the merge key yaml.v3 reads as a bare one (isMerge), so its tag
// marks nothing: not the keys it merges, nor an anchor it aliases, which
// every other use of the anchor would read not literal too. Planted break:
// mapping marking a merge key's value under its own tag.
func TestYAMLMergeKeyTagMarksNothing(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"f.yaml": `short: {!!merge <<: {a: 1}}
verbatim: {!<tag:yaml.org,2002:merge> <<: {a: 1}}
own: {a: 1, !!merge <<: {b: 2}}
anchor: &m {a: 1}
alias: {!!merge <<: *m}
inner: {<<: {!!merge <<: {a: 1}, b: 2}}
`,
		"g.yaml": "%TAG !e! tag:yaml.org,2002:\n---\nhandle: {!e!merge <<: {a: 1}}\n",
	})
	for _, path := range []string{"short.a", "verbatim.a", "own.a", "own.b", "anchor.a", "alias.a", "inner.a", "inner.b"} {
		if vs := mustRun(t, yamlSpec(path), root); len(vs) != 1 || vs[0].NotLiteral {
			t.Errorf("%s: %+v, want one literal value", path, vs)
		}
	}
	if vs := mustRun(t, Spec{File: "g.yaml", Path: "handle.a"}, root); len(vs) != 1 || vs[0].NotLiteral || vs[0].Text != "1" {
		t.Errorf("handle.a: %+v, want the literal 1", vs)
	}
}

// A mapping or a sequence errata cannot vouch for is not literal even when
// no marked scalar sits below it: one under a tag errata does not know, one
// below such a node, a mapping that holds a key under one, and a mapping
// that merges such a mapping, and an anchor an alias below such a node
// names. A mapping handed over whole that holds one is
// not literal; a step that selects nothing in one, a filter that tests for a
// key in one, and a comparison whose path misses in one each refuse, since
// no values and no refusal would read as the file's. A value beside a
// tagged key, and a step that misses in a node with no mark, read as ever.
// Planted breaks: convert not marking a collection; setOwn not marking a
// mapping for a tagged key; merge not taking a source's mark; the whole
// walk reading the mark on scalars alone; markAll marking scalars alone;
// missed always nil, in apply and in follow; exists stepping from a marked
// node.
func TestYAMLComputedNodeWithNoMarkedScalar(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `a: {!Ref key: {}}
b: {m: !Foo {}}
c: {m: !Foo []}
e: !Foo []
items: [{name: a, !Ref debug: 1}, {name: b}]
cmp: [{!Ref k: 1}]
mb: &mb {!Ref k: 1}
mx: {<<: *mb}
n: !Foo {s: [{}]}
an: &an {s: []}
al: !Foo [*an]
plain: {m: {}, l: []}
`})
	for path, want := range map[string]bool{"a": true, "b": true, "c": true, "n": true, "plain": false} {
		vs := mustRun(t, Spec{File: "f.yaml", Path: path, As: "map"}, root)
		if len(vs) != 1 || vs[0].NotLiteral != want {
			t.Errorf("%s as a map: %+v, want not literal %t", path, vs, want)
		}
	}
	for _, path := range []string{"e[*]", "e[0]", "e[?@ == 1]", "b.m.k", "c.m[*]", "n.s[0][*]", "a.other",
		"items[?@.debug].name", "items[?!@.debug].name", "items[?@.debug.x].name", "cmp[?@.x == 1]", "mx.other", "an.s[*]"} {
		_, err := run(t, yamlSpec(path), root)
		if err == nil || !strings.Contains(err.Error(), "the file only computes") {
			t.Errorf("%s: %v, want a refusal of a node the file only computes", path, err)
		}
	}
	_, err := run(t, Spec{File: "f.yaml", Path: "b", As: "record", Fields: map[string]string{"k": "m.k"}}, root)
	if err == nil || !strings.Contains(err.Error(), "the file only computes") {
		t.Errorf("a record's field that misses in a tagged mapping: %v", err)
	}
	for path, want := range map[string]string{"items[0].name": "a", "items[1].name": "b"} {
		if vs := mustRun(t, yamlSpec(path), root); len(vs) != 1 || vs[0].Text != want || vs[0].NotLiteral {
			t.Errorf("%s: %+v, want %s literal", path, vs, want)
		}
	}
	for _, path := range []string{"plain.m[*]", "plain.l[*]", "plain.m.k", "items[1].debug"} {
		if vs := mustRun(t, yamlSpec(path), root); len(vs) != 0 {
			t.Errorf("%s: %+v, want no values", path, vs)
		}
	}
	vs := mustRun(t, Spec{File: "f.yaml", Path: "b", As: "record", Fields: map[string]string{"m": "m"}}, root)
	if len(vs) != 1 || !vs[0].NotLiteral {
		t.Errorf("a record of a tagged empty mapping: %+v, want not literal", vs)
	}
}

// A tag the reader gives a meaning marks nothing, on a scalar or on a
// collection, but a tag errata does not know below it still marks. A
// key's anchor below a tagged collection is not literal where an alias
// names it. Planted breaks: unknownTag not reading meaningful; key not
// taking the mapping's mark.
func TestYAMLMeaningfulTagMarksNothing(t *testing.T) {
	data := []byte("a: !override [x, !Ref y]\nb: !override z\nc: !Foo {&k k: 1}\nd: *k\n")
	marks := map[string]bool{}
	docs, _, err := ParseNoted(data, 0, nil, "!override")
	if err != nil {
		t.Fatal(err)
	}
	d := docs[0]
	marks["a[0]"], marks["a[1]"], marks["b"], marks["d"] = d.Field["a"].Items[0].NotLiteral, d.Field["a"].Items[1].NotLiteral, d.Field["b"].NotLiteral, d.Field["d"].NotLiteral
	want := map[string]bool{"a[0]": false, "a[1]": true, "b": false, "d": true}
	if !maps.Equal(marks, want) {
		t.Errorf("marks %v, want %v", marks, want)
	}
	docs, _, err = ParseNoted(data, 0, nil)
	if err != nil || !docs[0].Field["a"].Items[0].NotLiteral || !docs[0].Field["b"].NotLiteral {
		t.Errorf("without !override meaningful: %+v, %v", docs, err)
	}
}

// A document chosen by a kind or a metadata.name the file only computes may
// not be the document the program that loads the file reads as that kind,
// so every node of it is not literal, as in k8s's Object.computed: a value
// read from it, the document handed over whole, and a step that selects
// nothing in it, which refuses. Such a document is chosen whatever text
// the tag holds, beside a literal one, since the loader may make it the
// kind the selector names; a field a tagged node would hold counts as
// computed, and a literal field that differs still passes the document
// over. A computed field the selector does not choose by changes nothing.
// Planted breaks: chosen marking nothing, or reading the kind or the name
// alone, or each field whether the selector names it or not; mayBe
// comparing the text alone, or taking a computed node of any text;
// nodeAt dropping its holder's mark.
func TestYAMLDocumentChosenByAComputedFieldIsNotLiteral(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{
		"kind.yaml":   "kind: A\nk: 1\n---\nkind: !Ref B\nk: 2\n",
		"meta.yaml":   "kind: A\nmetadata: !Foo {name: api}\nk: 3\n",
		"both.yaml":   "kind: !Ref A\nmetadata: {name: x}\nk: 4\n",
		"name.yaml":   "kind: A\nmetadata: {name: !Ref x}\nk: 5\n",
		"tagged.yaml": "kind: A\nmetadata: !Ref m\nk: 6\n",
		"incl.yaml":   "kind: A\nk: 1\n--- !Include more.yaml\n",
	})
	for _, c := range []struct {
		name, file, kind, meta, want string
	}{
		{"a computed kind", "kind.yaml", "B", "", "2@5 not literal"},
		{"a literal kind, and a computed one that may match", "kind.yaml", "A", "", "1@2 2@5 not literal"},
		{"a literal kind that differs", "kind.yaml", "C", "", "2@5 not literal"},
		{"a name under computed metadata", "tagged.yaml", "A", "api", "6@3 not literal"},
		{"a name under computed metadata, chosen by name", "tagged.yaml", "", "x", "6@3 not literal"},
		{"a computed name", "meta.yaml", "A", "api", "3@3 not literal"},
		{"a computed kind", "both.yaml", "A", "", "4@3 not literal"},
		{"a computed kind, chosen by name", "both.yaml", "", "x", "4@3"},
		{"a computed name, chosen by kind", "name.yaml", "A", "", "5@3"},
		{"a computed name, chosen by it", "name.yaml", "", "x", "5@3 not literal"},
	} {
		vs := mustRun(t, Spec{File: c.file, Path: "k", Kind: c.kind, Name: c.meta}, root)
		if got := literalTexts(vs); got != c.want {
			t.Errorf("%s in %s: got %q, want %q", c.name, c.file, got, c.want)
		}
	}
	vs := mustRun(t, Spec{File: "both.yaml", Path: "metadata", Kind: "A", As: "map"}, root)
	if len(vs) != 1 || !vs[0].NotLiteral {
		t.Errorf("metadata of a document of a computed kind, as a map: %+v, want not literal", vs)
	}
	_, err := run(t, Spec{File: "both.yaml", Path: "metadata.other", Kind: "A"}, root)
	extracttest.WantError(t, err, `the path selects nothing in a mapping at line 2, a node the file only computes`)
	_, err = run(t, Spec{File: "incl.yaml", Path: "k", Kind: "A"}, root)
	extracttest.WantError(t, err, `the path selects nothing in the value "more.yaml" at line 3, a node the file only computes`)
}

// literalTexts is each value's text at its line, then not literal when it
// is not.
func literalTexts(vs []check.Value) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Text + "@" + strconv.Itoa(v.At.Line)
		if v.NotLiteral {
			out[i] += " not literal"
		}
	}
	return strings.Join(out, " ")
}

// A step that selects something in a node the file only computes reads as
// ever, and one that selects nothing refuses: an index past the end of a
// tagged sequence that holds items, [*] over a tagged mapping that holds
// members, and a key a mapping lacks that merges a marked mapping, after
// a plain one. Each refusal names the node: a scalar by its quoted text, a
// mapping or a sequence by its shape; a filter's refusal tells a comparison
// of a computed value from a test for a key in a computed mapping.
// Planted breaks: missed refusing a name alone; missed counting a
// sequence's items alone; merge taking the mark of its first source alone;
// computedStepError and notLiteralError each with one wording for both
// shapes.
func TestYAMLStepInAComputedNode(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.yaml": `s: !Foo [a]
m: !Foo {a: 1}
plain: &plain {p: 1}
marked: &marked {!Ref k: 1}
d: {<<: [*plain, *marked]}
r: !Ref x
f: [{n: !Ref a}, {!Ref k: 1}]
`})
	if got := literalTexts(mustRun(t, yamlSpec("m[*]"), root)); got != "1@2 not literal" {
		t.Errorf("m[*]: got %q, want 1@2 not literal", got)
	}
	for path, want := range map[string]string{
		"s[5]":           `the path selects nothing in a sequence at line 1, a node the file only computes`,
		"d.other":        `the path selects nothing in a mapping at line 5, a node the file only computes`,
		"r.k":            `the path selects nothing in the value "x" at line 6, a node the file only computes`,
		"f[?@.n == 'a']": `a filter compares "a" at line 7, a value the file only computes`,
		"f[?@.k]":        `a filter tests a key in a mapping at line 7, a node the file only computes`,
	} {
		_, err := run(t, yamlSpec(path), root)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error containing %q", path, err, want)
		}
	}
}
