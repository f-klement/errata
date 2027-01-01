package edn

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// shown are the values of an extract reply, each as file:line=text, a
// mapping as its JSON, with ! when not literal and {condition} when set,
// or the reply's error or no_value as error: and no value:.
func shownValues(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "="
		if v.Text != nil {
			s += *v.Text
		} else {
			s += accepttest.JSON(v.Data)
		}
		if v.NotLiteral {
			s += " !"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return out
}

// extracted is what the spec reads in one file, data, at deps.edn.
func extracted(t *testing.T, spec, data string) string {
	t.Helper()
	return strings.Join(shownValues(ext.Extract(t, spec, accepttest.File("deps.edn", data))), " | ")
}

// describe offers protocol 1 and the plugin chooses it, naming itself edn
// at its version, with its fields in order and path required. Planted
// break: Where set to file, which a files entry then could not use.
func TestDescribeChoosesProtocol1(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if err := d.Check(); err != nil {
		t.Fatalf("%s: errata refuses the describe: %v", out, err)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+":"+f.Type)
	}
	if d.Protocol != 1 || d.Name != "edn" || d.Version != Version || d.Where != wire.WhereFiles ||
		strings.Join(names, " ") != "path:string as:string fields:map" || !d.Fields[0].Required {
		t.Fatalf("got %s", out)
	}
}

// A build writes the spec out as the extract request carries it back, and
// describes its values as the yaml kind describes its own, flat, mappings
// or records of the fields in name order, and as possibly not literal.
// Planted break: description literal.
func TestBuildWritesTheSpecAndItsShape(t *testing.T) {
	for _, c := range []struct{ spec, written, shape, fields string }{
		{`{"path": ":paths"}`, `{"path":":paths"}`, "flat", ""},
		{`{"path": "$", "as": "map"}`, `{"path":"$","as":"map"}`, "map", ""},
		{`{"path": "$", "as": "record", "fields": [{"key": "z", "value": ":a"}, {"key": "b", "value": "c"}]}`, `{"path":"$","as":"record","fields":[{"key":"z","value":":a"},{"key":"b","value":"c"}]}`, "record", "b z"},
	} {
		b := ext.Build(t, c.spec)
		if b.Error != nil || string(b.Spec) != c.written || b.Description.Label != "edn" || b.Description.Shape != c.shape ||
			strings.Join(b.Description.Fields, " ") != c.fields || !b.Description.NotLiteral || len(b.Description.Reads) != 0 {
			t.Errorf("%s: got %s %+v, %v", c.spec, b.Spec, b.Description, b.Error)
		}
	}
}

// A spec the kind cannot read is refused with the reason, which errata
// makes a config error: core's own for the path, as and fields, with how
// errata read a keyword step. Planted breaks, each its row's: check
// passing fields named twice; readAs dropping the reading.
func TestBuildRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{"path": "a", "Fields": []}`: `the member "Fields" must be written "fields"`,
		`{"path": "a", "where": []}`:  `unknown field "where"`,
		`{"as": "map"}`:               "path is required",
		`{"path": ""}`:                "edn: path is required",
		`{"path": ":a.:b["}`:          `(errata reads the path ":a.:b[" as "[':a'][':b'][", each keyword step quoted)`,
		`{"path": "$..:a"}`:           "recursive descent (..) is not supported",
		`{"path": "a", "as": "list"}`: `edn: as "list" is not one errata reads`,
		`{"path": "a", "fields": [{"key": "x", "value": "y"}]}`:                                              "fields takes as: record",
		`{"path": "a", "as": "record", "fields": [{"key": "n", "value": ":a"}, {"key": "n", "value": "b"}]}`: `fields names the field "n" twice`,
		`{"path": "a", "as": "record", "fields": [{"key": "n", "value": ":a["}]}`:                            `edn`,
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it refused with %q", spec, got, want)
		}
	}
}

// A keyword step is written bare with its colon, at the path's start or
// after a dot, and errata quotes it for core; quoted text, a colon
// elsewhere, and what a keyword's name stops at are left as written.
// A .. before a keyword step stays, so core refuses the recursive descent
// as such. Planted breaks: keywordSteps quoting a colon inside quotes;
// keeping the dot before a keyword step; keywordRune taking a dot;
// dropDot dropping the second dot of ...
func TestKeywordStepsAreQuotedForCore(t *testing.T) {
	for in, want := range map[string]string{
		":aliases.:test.:extra-deps":                  "[':aliases'][':test'][':extra-deps']",
		"$.:deps['org.clojure/clojure'].:mvn/version": "$[':deps']['org.clojure/clojure'][':mvn/version']",
		"a[?@.:port == 8080]":                         "a[?@[':port'] == 8080]",
		"a[?@.x == ':b.:c']":                          "a[?@.x == ':b.:c']",
		`a["x\":y"].:z`:                               `a["x\":y"][':z']`,
		"[':a.b'].:c?":                                "[':a.b'][':c?']",
		":a==1":                                       "[':a']==1",
		"a:b.c":                                       "a:b.c",
		":":                                           ":",
		"a.:é/ü":                                      "a[':é/ü']",
		":a.'open":                                    "[':a'].'open",
		"$..:a":                                       "$..[':a']",
		"b..:a.:c":                                    "b..[':a'][':c']",
		"a.:":                                         "a.:",
	} {
		if got := keywordSteps(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The ticket's path reads deps.edn's alias by keywords written with their
// colons, a symbol key by its text, and a value at its line. Planted
// break: segment naming a keyword without its colon.
func TestAPathReadsKeywordsAndSymbols(t *testing.T) {
	deps := `{:paths ["src" "resources"]
 :deps {org.clojure/clojure {:mvn/version "1.12.0"}}
 :aliases
 {:test {:extra-deps {io.github.cognitect-labs/test-runner {:git/tag "v0.5.1"}}
         :main-opts ["-m" "cognitect.test-runner"]}}}
`
	for path, want := range map[string]string{
		":paths[*]": "deps.edn:1=src | deps.edn:1=resources",
		":deps['org.clojure/clojure'].:mvn/version":                    "deps.edn:2=1.12.0",
		":aliases.:test.:extra-deps[*].:git/tag":                       "deps.edn:4=v0.5.1",
		":aliases.:test.:main-opts[1]":                                 "deps.edn:5=cognitect.test-runner",
		":aliases.:test.:extra-deps":                                   `error: deps.edn: path "[':aliases'][':test'][':extra-deps']" selects a mapping at line 4, not a scalar; add [*] to take its members`,
		"paths":                                                        "no value: nothing in deps.edn matches the path \"paths\"",
		`:deps[?@[':mvn/version'] == '1.12.0']['org.clojure/clojure']`: "no value: nothing in deps.edn matches the path \":deps[?@[':mvn/version'] == '1.12.0']['org.clojure/clojure']\"",
		`:deps[*][?@ == '1.12.0']`:                                     "deps.edn:2=1.12.0",
	} {
		spec := `{"path": ` + strconv.Quote(path) + `}`
		if got := extracted(t, spec, deps); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// Each scalar's text is as the file wrote it, a string's its content: a
// number keeps its N or M, a keyword its colon, a character its
// backslash, an #inst and a #uuid their string. Planted break: atom
// trimming a decimal's M.
func TestScalarsKeepTheirText(t *testing.T) {
	data := `[42 -7N 1.50M 1e3 +0.5 "a\tbé\"" \a \newline :k ns/sym nil true #inst "2026-12-22T10:00:00Z" #uuid "F81D4FAE-7DEC-11D0-A765-00A0C91E6BF6"]`
	want := "deps.edn:1=42 | deps.edn:1=-7N | deps.edn:1=1.50M | deps.edn:1=1e3 | deps.edn:1=+0.5 | deps.edn:1=a\tbé\" | deps.edn:1=\\a | deps.edn:1=\\newline | deps.edn:1=:k | deps.edn:1=ns/sym | deps.edn:1=nil | deps.edn:1=true | deps.edn:1=2026-12-22T10:00:00Z | deps.edn:1=F81D4FAE-7DEC-11D0-A765-00A0C91E6BF6"
	if got := extracted(t, `{"path": "[*]"}`, data); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A filter compares a number by its value, a string, a keyword and a
// symbol by their text, and nil, true and false as JSON's null and
// booleans. Planted break: scalarTypes leaving nil a string.
func TestAFilterComparesByType(t *testing.T) {
	data := "[{:p 8080 :n nil :b true :s \"x\"} {:p 80.0 :n :nil :b \"true\" :s x}]"
	for path, want := range map[string]string{
		"[?@[':p'] == 8080][':s']":   "deps.edn:1=x",
		"[?@[':p'] == 80.0][':s']":   "deps.edn:1=x",
		"[?@[':n'] == null][':s']":   "deps.edn:1=x",
		"[?@[':b'] == true][':s']":   "deps.edn:1=x",
		"[?@[':s'] == 'x'][':p']":    "deps.edn:1=8080 | deps.edn:1=80.0",
		"[?@[':n'] == ':nil'][':p']": "deps.edn:1=80.0",
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(path)+`}`, data); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A tagged element other than #inst and #uuid is what the reading program
// computes: its value is the element as written, not literal, with its
// tag as the condition; a step into it refuses, since what it holds is not
// the file's. Planted breaks: scalar leaving a tagged element literal; the
// condition left out.
func TestATaggedElementIsNotLiteral(t *testing.T) {
	data := `{:port #or [#env "PORT" 8080]
 :db #ig/ref :app/db
 :n 2}
`
	for path, want := range map[string]string{
		":port":    `deps.edn:1=#or [#env "PORT" 8080] ! {#or}`,
		":port[0]": `error: deps.edn: path "[':port'][0]": the path selects nothing in the value "#or [#env \"PORT\" 8080]" at line 1, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it`,
		":db":      `deps.edn:2=#ig/ref :app/db ! {#ig/ref}`,
		"[*]":      `deps.edn:1=#or [#env "PORT" 8080] ! {#or} | deps.edn:2=#ig/ref :app/db ! {#ig/ref} | deps.edn:3=2`,
		":n":       "deps.edn:3=2",
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(path)+`}`, data); got != want {
			t.Errorf("%s: got %q\nwant %q", path, got, want)
		}
	}
}

// A map key that holds a tagged element is computed, and the program may
// compute any key, the one a path names among them. So every value of the
// map is not literal, a key the path finds too, with the computed keys'
// tags as its condition, and a step that finds no key there refuses; a
// map beside it is the file's. Planted breaks: mapping marking only the
// computed key's own value; mapping leaving the map literal; node marking
// no collection under a computed key, so the empty vector names no tag.
func TestAComputedKeyMakesItsWholeMapNotLiteral(t *testing.T) {
	data := `{:a {:port 80
     #profile :x 1
     :tls {:on true}}
 :b {:port 81}
 :c {#k x []}}
`
	for path, want := range map[string]string{
		":a.:port":    "deps.edn:1=80 ! {#profile}",
		":a.:tls.:on": "deps.edn:3=true ! {#profile}",
		":a.:missing": `error: deps.edn: path "[':a'][':missing']": the path selects nothing in a mapping at line 1, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it`,
		":b.:port":    "deps.edn:4=81",
		":b.:missing": `no value: nothing in deps.edn matches the path ":b.:missing"`,
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(path)+`}`, data); got != want {
			t.Errorf("%s: got %q\nwant %q", path, got, want)
		}
	}
	for path, want := range map[string]string{
		":a": `deps.edn:1={"line":1,"map":[{"key":":port","value":{"line":1,"scalar":"80"}},{"key":"#profile :x","value":{"line":2,"scalar":"1"}},{"key":":tls","value":{"line":3,"map":[{"key":":on","value":{"line":3,"scalar":"true"}}]}}]} ! {#profile}`,
		":c": `deps.edn:5={"line":5,"map":[{"key":"#k x","value":{"line":5,"list":[]}}]} ! {#k}`,
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(path)+`, "as": "map"}`, data); got != want {
			t.Errorf("%s as map: got %q\nwant %q", path, got, want)
		}
	}
}

// as: map hands a map over whole, a tagged element in it as written and
// the value not literal, its condition naming the tags in it; as: record
// reads its fields. Planted breaks: condition reading no tag of a mapping;
// node marking no collection under a computed key.
func TestAsMapAndRecord(t *testing.T) {
	data := `{:db {:host "h" :port #env PORT}
 :web {:host "w" :port 80}}
`
	got := extracted(t, `{"path": ":db", "as": "map"}`, data)
	if want := `deps.edn:1={"line":1,"map":[{"key":":host","value":{"line":1,"scalar":"h"}},{"key":":port","value":{"line":1,"scalar":"#env PORT"}}]} ! {#env}`; got != want {
		t.Errorf("as map: got %q\nwant %q", got, want)
	}
	got = extracted(t, `{"path": "[*].:a", "as": "map"}`, "{#k x {:a {}}}")
	if want := `deps.edn:1={"line":1,"map":[]} ! {#k}`; got != want {
		t.Errorf("an empty map under a computed key: got %q, want %q", got, want)
	}
	got = extracted(t, `{"path": "[*]", "as": "record", "fields": [{"key": "host", "value": ":host"}, {"key": "port", "value": ":port"}]}`, data)
	if !strings.Contains(got, `"scalar":"#env PORT"`) || !strings.HasSuffix(got, `"scalar":"80"}}]}`) || strings.Count(got, " ! {#env}") != 1 {
		t.Errorf("as record: got %q", got)
	}
}

// A number is Clojure's (core.FormClojure), so a filter compares it as
// Clojure's = and == do: 42N equals 42, and where = and == differ, 1.50M
// against 1.5 or 42.0 against 42, the rule is unknown, naming the line.
// Read plainly, a number is literal and keeps its text, whole in a map
// too. Planted break: scalar marking no number FormClojure.
func TestANumberComparesAsClojureDoesInAFilter(t *testing.T) {
	unclear := func(path, number, literal string) string {
		return `error: deps.edn: path "` + path + `": a filter compares "` + number + `" at line 1 with "` + literal + `", which Clojure's = finds unequal and == equal, since = keeps an integer, a float and an M decimal apart; compare an integer with an integer and a float with a float, or select the value itself`
	}
	for _, c := range []struct{ path, data, want string }{
		{"[?@ == 42]", "[42N 42 1.5M 43N]", "deps.edn:1=42N | deps.edn:1=42"},
		{"[?@ == 1.5]", "[1.50M 1.5]", unclear("[?@ == 1.5]", "1.50M", "1.5")},
		{"[?@ == 42]", "[42 42.0]", unclear("[?@ == 42]", "42.0", "42")},
		{"[?@ == 1e3]", "[1000.0 1e3 1000]", unclear("[?@ == 1e3]", "1000", "1e3")},
		{"[?@[':v'] == 42][':n']", "[{:v 42N :n a} {:v 7 :n b}]", "deps.edn:1=a"},
		{"[?@[':v'] == 7][':n']", "[{:v 7 :n b}\n {:v 8 :n c}]", "deps.edn:1=b"},
		{"[0]", "[42N]", "deps.edn:1=42N"},
		{"[*]", "[42N 1.50M -7 2.5]", "deps.edn:1=42N | deps.edn:1=1.50M | deps.edn:1=-7 | deps.edn:1=2.5"},
		{"[1]", "[#e 1 42N]", "deps.edn:1=42N"},
		{"[?@ == 3]", "[2N\n 3N]", "deps.edn:2=3N"},
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(c.path)+`}`, c.data); got != c.want {
			t.Errorf("%s over %q: got %q\nwant %q", c.path, c.data, got, c.want)
		}
	}
	got := extracted(t, `{"path": "$", "as": "map"}`, "{:v 42N :w 1.50M}")
	if want := `deps.edn:1={"line":1,"map":[{"key":":v","value":{"line":1,"scalar":"42N"}},{"key":":w","value":{"line":1,"scalar":"1.50M"}}]}`; got != want {
		t.Errorf("as map: got %q\nwant %q", got, want)
	}
	got = extracted(t, `{"path": "[*]"}`, "{#k x 42N}")
	if want := "deps.edn:1=42N ! {#k}"; got != want {
		t.Errorf("under a computed key: got %q, want %q", got, want)
	}
}

// A path names a map key as written, 42N and not 42, where clojure.edn
// finds the key by its value (babashka 1.13.232 finds {+42 :a} by 42,
// {-0 :a} by 0, {1.50 :a} by 1.5 and {[+1] :a} by [1]): a step or a
// filter that finds no key in a map with a key that is, or holds, a
// number written with N or M, an integer written with + or as -0, or a
// float refuses, with the number as the reason, rather than read the file
// as holding nothing there. A step that finds its key reads it, and the
// map read whole is literal. The note goes to no map on a line that holds
// a map marked for another reason, whose refusal names the same line.
// Planted breaks: mapping marking no map for such a key; numberKey looking
// at the key alone and not into it, marking no float, and marking no
// integer written with +; mapping keeping no spot, so the map read whole
// is not literal; keyNote adding no note for a map, adding it to any
// refusal that names the map, and ignoring computedMaps.
func TestAKeyWithASuffixIsNamedAsWritten(t *testing.T) {
	refused := func(path string, line int) string {
		return `error: deps.edn: path "` + path + `": the path selects nothing in a mapping at line ` + strconv.Itoa(line) + `, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it; errata marks a map so when a key is, or holds, a number written with N or M, an integer written with + or as -0, or a float, since a path names that key as written, 42N and not 42, where clojure.edn finds it by its value`
	}
	unnoted := func(path string) string {
		return `error: deps.edn: path "` + path + `": the path selects nothing in a mapping at line 1, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it`
	}
	for _, c := range []struct{ path, data, want string }{
		{"['42']", "{42N :a}", refused("['42']", 1)},
		{"['1']", "{:b 2\n 1.0M :a}", refused("['1']", 1)},
		{"[?@[':x'] == 1][':x']", "[{42N :a :x 1}]", "deps.edn:1=1"},
		{"[':x']['[1]']", "{:x\n {[1N] :a}}", refused("[':x']['[1]']", 2)},
		{"['42N']", "{42N :a}", "deps.edn:1=:a"},
		{"[':b']", "{:b 2 1.0M :a}", "deps.edn:1=2"},
		{"['42']", "{42 :a}", "deps.edn:1=:a"},
		{"['43']", "{42 :a}", `no value: nothing in deps.edn matches the path "['43']"`},
		{"[0]", "[{42N :a}]", `error: deps.edn: path "[0]" selects a mapping at line 1, not a scalar; add [*] to take its members`},
		{"[?@[':y'] == 1][':x']", "[{42N :a :x 1}]", refused("[?@[':y'] == 1][':x']", 1)},
		{"['42']", "{+42 :a}", refused("['42']", 1)},
		{"['0']", "{-0 :a}", refused("['0']", 1)},
		{"['1.5']", "{1.50 :a}", refused("['1.5']", 1)},
		{"['1000.0']", "{1e3 :a}", refused("['1000.0']", 1)},
		{"['2']", "{1.5 :a}", refused("['2']", 1)},
		{"['[1]']", "{[+1] :a}", refused("['[1]']", 1)},
		{"['+42']", "{+42 :a}", "deps.edn:1=:a"},
		{"['1.5']", "{1.5 :a}", "deps.edn:1=:a"},
		{"['0']", "{0 :a}", "deps.edn:1=:a"},
		{"['-7']", "{-7 :a}", "deps.edn:1=:a"},
		{"['-8']", "{-7 :a}", `no value: nothing in deps.edn matches the path "['-8']"`},
		{"[':b'][':nope']", "{:a {42N :x} :b {#k y 1}}", unnoted("[':b'][':nope']")},
		{"[':b'][':nope']", "{:a {42N :x}\n :b {#k y 1}}", `error: deps.edn: path "[':b'][':nope']": the path selects nothing in a mapping at line 2, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it`},
		{"[':a'][':nope']", "{:a {42N :x}\n :b {#k y 1}}", refused("[':a'][':nope']", 1)},
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(c.path)+`}`, c.data); got != c.want {
			t.Errorf("%s over %q: got %q\nwant %q", c.path, c.data, got, c.want)
		}
	}
	got := extracted(t, `{"path": "$", "as": "map"}`, "{42N :a}")
	if want := `deps.edn:1={"line":1,"map":[{"key":"42N","value":{"line":1,"scalar":":a"}}]}`; got != want {
		t.Errorf("as map: got %q\nwant %q", got, want)
	}
	got = extracted(t, `{"path": "$", "as": "map"}`, "{1.50 :a}")
	if want := `deps.edn:1={"line":1,"map":[{"key":"1.50","value":{"line":1,"scalar":":a"}}]}`; got != want {
		t.Errorf("as map, a float key: got %q\nwant %q", got, want)
	}
}

// A step that names a key in a spelling other than the file prints it
// in, 42N, +42, 0x2A or 4\u0032N for 42, -0 for 0, [1N] for [1], [1,2]
// for [1 2], finds its key in clojure.edn (babashka 1.13.232) and none
// here, where a path names a key as written: so a map with a key of that
// kind refuses a miss, with the spelling as the reason, rather than read
// the file as holding nothing there. A step that finds its key reads it,
// and a map with no key of that kind still holds no value. A filter's
// literal is no step. Planted breaks: keys marking no map for the
// spelling; respelling taking an unread name for no number; otherInt
// looking at the name alone and not into it; respelling taking a name
// that prints otherwise for its own; respelledIn reading a filter's
// literal as a step; unescaped reading \' or a bare " as written; check
// reading no fields; printedAtoms leaving out a string, a character, an
// #inst or a #uuid, each its row's. A step errata's reader refuses names
// in clojure.edn (Clojure 1.12.8) the value of its first form, read by
// Clojure's grammar, so [0x1], [1/1], [\o101] or [1] x finds [1], foo
// bar finds foo, and #uuid "1-1-1-1-1" finds the #uuid of those groups:
// a map with a key of the kind it may read as refuses a miss. The first
// form is read past Java's white space and metadata, so ^:m foo finds
// foo; a step whose first form errata cannot read (#_0x1 foo finds foo),
// or that holds none (an empty step finds nil), may name a key of any
// kind. Planted breaks: unreadKinds reading no first form; each
// unreadMarks row left out, each failing its rows; unreadKinds giving no
// kind, not every kind, for a step leading cannot read; the bound of
// respelling's parse one form short, which refuses ['1'] over {2 :a};
// javaSpace's range U+001C to U+001F one short at either end; allKinds
// without its last kind, a set, which reads a miss over {#{1} :a}.
func TestAStepSpelledOtherwiseRefusesAMiss(t *testing.T) {
	refused := func(path string, line int) string {
		return `error: deps.edn: path "` + path + `": the path selects nothing in a mapping at line ` + strconv.Itoa(line) + `, a node the file only computes, so that it holds nothing there is not the file's; select a value outside it; errata marks a map so when the path names a key of its kind in a spelling other than the file prints it in, such as 42N, +42 or 0x2A for 42, since a path names a key as written, where clojure.edn finds it by its value; write the key as the file does`
	}
	nothing := func(path string) string {
		return `no value: nothing in deps.edn matches the path "` + path + `"`
	}
	for _, c := range []struct{ path, data, want string }{
		{"['42N']", "{42 :a}", refused("['42N']", 1)},
		{"['+42']", "{42 :a}", refused("['+42']", 1)},
		{"['-0']", "{0 :a}", refused("['-0']", 1)},
		{"['[1N]']", "{[1] :a}", refused("['[1N]']", 1)},
		{"['[1,2]']", "{[1 2] :a}", refused("['[1,2]']", 1)},
		{"['0x2A']", "{42 :a}", refused("['0x2A']", 1)},
		{`['4\u0032N']`, "{42 :a}", refused(`['4\\u0032N']`, 1)},
		{`['4\'2N']`, "{42 :a}", refused(`['4\\'2N']`, 1)},
		{`['a"1']`, "{42 :a}", refused(`['a\"1']`, 1)},
		{"[':x']['42N']", "{:x\n {42 :a}}", refused("[':x']['42N']", 2)},
		{"['[1]']", "{(1) :a}", refused("['[1]']", 1)},
		{"['#{1 2}']", "{#{2 1} :a}", refused("['#{1 2}']", 1)},
		{`['\\u0061']`, `{\a :a}`, refused(`['\\\\u0061']`, 1)},
		{`['\\b']`, `{\a :a}`, refused(`['\\\\b']`, 1)},
		{`['#uuid "00000000-0000-0000-0000-000000000000"']`, `{#uuid "00000000-0000-0000-0000-000000000001" :a}`, refused(`['#uuid \"00000000-0000-0000-0000-000000000000\"']`, 1)},
		{`['#inst "2020-01-01"']`, `{#inst "2020-01-01T00:00:00Z" :a}`, refused(`['#inst \"2020-01-01\"']`, 1)},
		{`['"42"']`, `{"42" :a}`, refused(`['\"42\"']`, 1)},
		{"['[0x1]']", "{[1] :a}", refused("['[0x1]']", 1)},
		{"['[1/1]']", "{[1] :a}", refused("['[1/1]']", 1)},
		{`['[\\o101]']`, `{[\A] :a}`, refused(`['[\\\\o101]']`, 1)},
		{`['[\\backspace]']`, `{[\u0008] :a}`, refused(`['[\\\\backspace]']`, 1)},
		{"['[1] x']", "{[1] :a}", refused("['[1] x']", 1)},
		{"['(1) x']", "{(1) :a}", refused("['(1) x']", 1)},
		{"['[:a]x']", "{(:a) :b}", refused("['[:a]x']", 1)},
		{"['#{:a} :c']", "{#{:a} :b}", refused("['#{:a} :c']", 1)},
		{"['{:a :b} x']", "{{:a :b} :c}", refused("['{:a :b} x']", 1)},
		{`['\\backspace']`, `{\u0008 :a}`, refused(`['\\\\backspace']`, 1)},
		{`['#uuid "1-1-1-1-1"']`, `{#uuid "00000001-0001-0001-0001-000000000001" :a}`, refused(`['#uuid \"1-1-1-1-1\"']`, 1)},
		{`['#inst "2020-05:00"']`, `{#inst "2020-01-01T05:00:00Z" :a}`, refused(`['#inst \"2020-05:00\"']`, 1)},
		{`['"\\101"']`, `{"A" :a}`, refused(`['\"\\\\101\"']`, 1)},
		{"['foo bar']", "{foo :b}", refused("['foo bar']", 1)},
		{"['nil x']", "{nil :b}", refused("['nil x']", 1)},
		{"[':a x']", "{:a :b}", refused("[':a x']", 1)},
		{"['^:m foo']", "{foo :a}", refused("['^:m foo']", 1)},
		{"['#^:m foo']", "{foo :a}", refused("['#^:m foo']", 1)},
		{"['^:m foo']", `{"x" :a}`, nothing("['^:m foo']")},
		{"['#_0x1 foo']", "{foo :a}", refused("['#_0x1 foo']", 1)},
		{"['#_0x1 foo']", `{"x" :a}`, refused("['#_0x1 foo']", 1)},
		{`['\u2028foo']`, "{foo :a}", refused(`['\\u2028foo']`, 1)},
		{`['\u2028foo']`, `{"x" :a}`, nothing(`['\\u2028foo']`)},
		{`['\u000bfoo']`, `{"x" :a}`, nothing(`['\\u000bfoo']`)},
		{`['\u000cfoo']`, `{"x" :a}`, nothing(`['\\u000cfoo']`)},
		{`['\u001cfoo']`, `{"x" :a}`, nothing(`['\\u001cfoo']`)},
		{`['\u001ffoo']`, `{"x" :a}`, nothing(`['\\u001ffoo']`)},
		{"['#_0x1 foo']", "{#{1} :a}", refused("['#_0x1 foo']", 1)},
		{"['#_0x1 #{foo}']", "{#{foo} :a}", refused("['#_0x1 #{foo}']", 1)},
		{"['']", "{nil :x}", refused("['']", 1)},
		{"[' ']", "{nil :x}", refused("[' ']", 1)},
		{"[';c']", "{nil :x}", refused("[';c']", 1)},
		{"['#_x']", "{nil :x}", refused("['#_x']", 1)},
		{"['1']", "{2 :a}", nothing("['1']")},
		{"['my repo']", `{"my repo" :a}`, "deps.edn:1=:a"},
		{"['my repo']", `{"x" :a}`, nothing("['my repo']")},
		{"['[1] x']", "{:b 1}", nothing("['[1] x']")},
		{"['[1]']", "{[1] :a}", "deps.edn:1=:a"},
		{`['\\a']`, `{\a :a}`, "deps.edn:1=:a"},
		{"['42N']", "{42N :a}", "deps.edn:1=:a"},
		{"['42N']", `{"42N" :a}`, "deps.edn:1=:a"},
		{"['42N']", "{:b 1}", nothing("['42N']")},
		{"['42']", "{43 :a}", nothing("['42']")},
		{"['1.5']", "{1 :a}", nothing("['1.5']")},
		{"[?@[':k'] == '42N'][':m']['43']", `[{:k "42N" :m {42 :a}}]`, nothing("[?@[':k'] == '42N'][':m']['43']")},
	} {
		if got := extracted(t, `{"path": `+strconv.Quote(c.path)+`}`, c.data); got != c.want {
			t.Errorf("%s over %q: got %q\nwant %q", c.path, c.data, got, c.want)
		}
	}
	got := extracted(t, `{"path": "$", "as": "map"}`, "{42 :a}")
	if want := `deps.edn:1={"line":1,"map":[{"key":"42","value":{"line":1,"scalar":":a"}}]}`; got != want {
		t.Errorf("as map: got %q\nwant %q", got, want)
	}
	s, err := parseSpec([]byte(`{"path": "[*]", "as": "record", "fields": [{"key": "n", "value": "['42N']"}]}`))
	if err != nil || !s.respelled.has(kindInt) {
		t.Errorf("fields: %v, respelled %b", err, s.respelled)
	}
}

// A file errata cannot read as clojure.edn reads it makes the rule
// unknown, naming the file, the line and why. Planted breaks, each its
// row's: closed passing a map key written twice; value comparing integers
// by their text, so 1 and 1N pass; once naming clojure.edn's refusal for a
// tagged member; doubleBits keeping -0.0; dispatch reading #? as a tag; atomKind
// reading a hexadecimal integer as a symbol; document reading the first
// of two forms.
func TestAFileItCannotVouchForIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"{:a 1\n :a 2}":        "deps.edn:1: the map opened here holds the key :a twice, at lines 1 and 2, which clojure.edn refuses",
		"#{1 1N}":              "deps.edn:1: the set opened here holds 1 twice, at lines 1 and 1, which clojure.edn refuses",
		"#{#foo 1 #foo 1N}":    "deps.edn:1: the set opened here holds #foo 1 twice, at lines 1 and 1, as errata compares the tagged elements in them; clojure.edn compares what a tag tags as Java does, and may read both",
		"{[#a 1] 1 [#a 1] 2}":  "deps.edn:1: the map opened here holds the key a vector twice, at lines 1 and 1, as errata compares the tagged elements",
		"#{1.5 1.50}":          "deps.edn:1: the set opened here holds 1.5 twice",
		"#{0.0 -0.0}":          "deps.edn:1: the set opened here holds 0.0 twice",
		"#{+1M 1.0M}":          "deps.edn:1: the set opened here holds +1M twice",
		"#{0M -0.00M}":         "deps.edn:1: the set opened here holds 0M twice",
		"#:a{:b 1}":            "deps.edn:1: #: opens a namespaced map",
		"[##Inf]":              "deps.edn:1: ## writes a symbolic value such as ##Inf",
		"[1 #":                 "deps.edn:1: the file ends after #",
		"[1\n #a]":             "deps.edn:2: the tag #a tags no form",
		"{[1 2] :a (1 2) :b}":  "deps.edn:1: the map opened here holds the key a vector twice",
		"{\"a\" 1 a 2}":        `deps.edn:1: the map opened at line 1 holds two keys that a path names "a"`,
		"{:a #?(:clj 1)}":      "deps.edn:1: #? opens a reader conditional",
		"[\n0x1F]":             `deps.edn:2: "0x1F" is no number EDN writes`,
		"{} {}":                "deps.edn:1: a second form after the file's first",
		"; nothing\n":          "deps.edn:2: the file holds no form",
		"{:a 1":                "deps.edn:1: the map opened here is not closed",
		"[1 #_]":               "deps.edn:1: #_ discards the next form, and there is none",
		"{:a}":                 "deps.edn:1: the map opened here holds a key without a value, :a",
		"\"a\xffb\"":           "deps.edn:1: a byte that is not UTF-8",
		"\ufeff{}":             "deps.edn:1: the file starts with a byte order mark",
		"#inst \"1500-01-01\"": "deps.edn:1: #inst \"1500-01-01\": a year before 1583",
		"#uuid \"1-1-1-1-1\"":  "deps.edn:1: #uuid tags a string of 32 hexadecimal digits",
	} {
		got := extracted(t, `{"path": "$"}`, data)
		if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want an error with %q", data, got, want)
		}
	}
}

// Values count to max_bytes in all, their conditions too, as errata counts
// them, and the files share one count. Planted break: add counting no
// condition.
func TestValuesHoldToMaxBytes(t *testing.T) {
	data := "[#e " + strings.Repeat("A", 30) + "]" // three forms, a value of 33 bytes and its condition #e
	if got := shownValues(ext.Within(35).Extract(t, `{"path": "[*]"}`, accepttest.File("c.edn", data))); len(got) != 1 || !strings.HasSuffix(got[0], "! {#e}") {
		t.Errorf("at the bound: got %q", got)
	}
	got := strings.Join(shownValues(ext.Within(34).Extract(t, `{"path": "[*]"}`, accepttest.File("c.edn", data))), "")
	if !strings.Contains(got, "c.edn:1: the values hold more than 34 bytes in all") {
		t.Errorf("past the bound: got %q", got)
	}
}

// A file may hold one form for every 8 bytes of max_bytes, those a
// discard drops counted, and no more. Planted break: form counting no
// discarded form.
func TestAFileHoldsOneFormForEvery8Bytes(t *testing.T) {
	data := "[1 #_ 2 3]" // four forms
	if got := shownValues(ext.Within(32).Extract(t, `{"path": "[0]"}`, accepttest.File("c.edn", data))); strings.Join(got, "") != "c.edn:1=1" {
		t.Errorf("at the bound: got %q", got)
	}
	got := strings.Join(shownValues(ext.Within(31).Extract(t, `{"path": "[0]"}`, accepttest.File("c.edn", data))), "")
	if !strings.Contains(got, "c.edn:1: the file holds more than 3 forms, one for every 8 bytes of max_bytes") {
		t.Errorf("past the bound: got %q", got)
	}
}

// The files of a set are read in order, each value at its own file.
// Planted break: extract reading the first file alone.
func TestEachFileOfASet(t *testing.T) {
	got := shownValues(ext.Extract(t, `{"path": ":v"}`, accepttest.File("a.edn", "{:v 1}"), accepttest.File("b.edn", "{:w 1}"), accepttest.File("c.edn", "\n{:v 3}")))
	if strings.Join(got, " | ") != "a.edn:1=1 | c.edn:2=3" {
		t.Errorf("got %q", got)
	}
}

// A request that breaks the protocol gets no reply, and Main exits 2 with
// the reason on stderr, as package serve answers for every plugin.
func TestARequestThatBreaksTheProtocolIsRefused(t *testing.T) {
	for req, want := range map[string]string{
		`{"op": "list"}`: `the request's op is "list"`,
		`{"protocol": 1, "op": "extract", "spec": {"path": ""}, "files": [], "values": {}, "max_bytes": 1}`: `the extract request's spec: edn: path is required`,
	} {
		var stdout, stderr bytes.Buffer
		code := Main(strings.NewReader(req), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-edn: ") || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", req, code, stdout.String(), stderr.String(), want)
		}
	}
}

// Main writes the reply to stdout and exits 0, and fails on a stream it
// cannot read or write, as package serve answers for every plugin.
func TestMainWritesTheReply(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op": "describe", "protocols": [1]}`), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var d wire.DescribeReply
	if err := wire.Decode(stdout.Bytes(), &d); err != nil || d.Name != "edn" {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
	stderr.Reset()
	if code := Main(failing{}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "broken") {
		t.Errorf("a broken stdin: exit %d, stderr %q", code, stderr.String())
	}
}

// failing is a stream that fails every read and write.
type failing struct{}

func (failing) Read([]byte) (int, error)  { return 0, errBroken }
func (failing) Write([]byte) (int, error) { return 0, errBroken }

var errBroken = errors.New("broken")
