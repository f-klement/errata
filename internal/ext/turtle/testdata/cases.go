//go:build ignore

// cases.go writes the cases of testdata/cases.json and joins them with
// the triples two references read from each: raptor's rapper and N3.js.
// From the package's directory:
//
//	go run testdata/cases.go gen <dir>
//
// then, in a pod of debian:trixie-slim with raptor2-utils, in <dir>:
//
//	for f in *.ttl; do rapper -q -i turtle -o ntriples "$f" http://example.org/dir/doc.ttl >o 2>/dev/null; echo "#### ${f%.ttl} $?"; cat o; done >rapper.stream
//
// and in a pod of node:22-slim with n3@1.26.0 installed, in <dir>, a node
// script that for each *.ttl parses it with new N3.Parser({baseIRI:
// "http://example.org/dir/doc.ttl", format: "text/turtle"}), writes
// "#### <name> <0 or 1>" with 1 for a throw, then the quads as N-Triples
// by N3.Writer, into n3.stream; then:
//
//	go run testdata/cases.go join <dir> rapper.stream n3.stream >testdata/cases.json
//
// The cases are seeded, so gen writes the same files on every run. Each is
// a document drawn from the parts of Turtle the reader writes by hand:
// directives in both forms, prefixes and relative IRIs resolved against
// bases, blank nodes and collections nested, the numeric and boolean
// shorthands, strings short and long with escapes, language tags and
// datatypes, comments and line ends; one in three then has one byte
// deleted, doubled or put in, which mostly breaks it.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const cases = 2000

func main() {
	switch os.Args[1] {
	case "gen":
		gen(os.Args[2])
	case "join":
		join(os.Args[2], os.Args[3], os.Args[4])
	}
}

func gen(dir string) {
	r := rand.New(rand.NewPCG(306, 1))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	for i := range cases {
		g := &doc{r: r}
		text := g.document()
		if r.IntN(3) == 0 {
			text = g.mutate(text)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.ttl", i)), []byte(text), 0o644); err != nil {
			panic(err)
		}
	}
}

type doc struct {
	r        *rand.Rand
	b        strings.Builder
	prefixes []string
	depth    int
}

func (g *doc) pick(xs ...string) string { return xs[g.r.IntN(len(xs))] }

func (g *doc) ws() string {
	return g.pick(" ", " ", " ", "\n", "\t", "\r\n", "  # note\n", " \r", "")
}

func (g *doc) document() string {
	g.prefixes = nil
	n := 1 + g.r.IntN(4)
	for range n {
		if g.r.IntN(3) == 0 {
			g.b.WriteString(g.directive())
		} else {
			g.b.WriteString(g.statement())
		}
		g.b.WriteString(g.pick("\n", "\r\n", " ", "\n\n", "\r"))
	}
	return g.b.String()
}

func (g *doc) directive() string {
	switch g.r.IntN(5) {
	case 0:
		return "@base " + g.iriRef() + g.ws() + "."
	case 1:
		return g.pick("BASE", "base", "Base") + " " + g.iriRef()
	case 2:
		p := g.prefixName()
		g.prefixes = append(g.prefixes, p)
		return g.pick("PREFIX", "prefix", "PreFix") + " " + p + ":" + g.ws() + g.iriRef()
	}
	p := g.prefixName()
	g.prefixes = append(g.prefixes, p)
	return "@prefix " + p + ":" + g.ws() + g.iriRef() + g.ws() + "."
}

func (g *doc) prefixName() string {
	return g.either([]string{"", "ex", "a", "e.x", "é", "x-y", "p1", "true", "PREFIX"}, []string{"_x", "1p", "x."})
}

// either is one of good, or, once in 25, one of bad, a part that breaks
// the document.
func (g *doc) either(good, bad []string) string {
	if g.r.IntN(25) == 0 {
		return g.pick(bad...)
	}
	return g.pick(good...)
}

func (g *doc) iriRef() string {
	if g.r.IntN(10) == 0 {
		// The corners of RFC 3986 the references depart from: dot
		// segments, and bases with no authority.
		return "<" + g.pick("../y", "./z/", "a/../b/./c", "..", "g;x=1/../y", "urn:x:", "tag:a/b", "mailto:x@y") + ">"
	}
	return "<" + g.either([]string{
		"http://example.org/", "http://example.org/a/b#", "", "#", "x", "y/z", "/r",
		"//host/p", "?q", "x?y#z", `http://a.example/\u00E9/`, `http://a.example/\U0001F600#`,
		"http://example.org/c/", "urn:isbn:1",
	}, []string{"http://example.org/a b", "http://example.org/{x}", `\u0020`, `a\n`}) + ">"
}

func (g *doc) statement() string {
	g.depth = 0
	var s string
	switch g.r.IntN(6) {
	case 0:
		s = g.propertyList()
		if g.r.IntN(2) == 0 {
			return s + g.ws() + "."
		}
	case 1:
		s = g.collection()
	case 2:
		s = "_:" + g.either([]string{"b1", "b2", "1x", "a.b", "_c", "x-", "é"}, []string{"-x", ".a"})
	default:
		s = g.iri()
	}
	return s + g.ws() + g.predicateObjects() + g.ws() + g.either([]string{".", " .", ";."}, []string{"", ",.", ".."})
}

func (g *doc) predicateObjects() string {
	var parts []string
	for range 1 + g.r.IntN(3) {
		parts = append(parts, g.verb()+g.ws()+g.objects())
	}
	return strings.Join(parts, g.ws()+g.pick(";", ";", "; ;", ";;")+g.ws())
}

func (g *doc) verb() string {
	if g.r.IntN(4) == 0 {
		return "a"
	}
	return g.iri()
}

func (g *doc) objects() string {
	var parts []string
	for range 1 + g.r.IntN(3) {
		parts = append(parts, g.object())
	}
	return strings.Join(parts, g.ws()+","+g.ws())
}

func (g *doc) iri() string {
	if len(g.prefixes) > 0 && g.r.IntN(3) > 0 {
		return g.prefixes[g.r.IntN(len(g.prefixes))] + ":" + g.local()
	}
	return g.iriRef()
}

func (g *doc) local() string {
	return g.either([]string{"", "a", "b1", "1", "a.b", "a:b", "x-", `a\.`, "%41b", `\~x`, `a\,b`, "é", "_", ":", `\-x`},
		[]string{"-x", "a%2", `\q`, ".x"})
}

func (g *doc) object() string {
	if g.depth < 3 {
		switch g.r.IntN(12) {
		case 0:
			return g.propertyList()
		case 1:
			return g.collection()
		}
	}
	switch g.r.IntN(8) {
	case 0, 1:
		return g.iri()
	case 2:
		return g.number()
	case 3:
		return g.either([]string{"true", "false"}, []string{"TRUE", "True"})
	case 4:
		return "_:" + g.pick("b1", "b2", "1x", "a.b")
	}
	return g.literal()
}

func (g *doc) propertyList() string {
	g.depth++
	defer func() { g.depth-- }()
	if g.r.IntN(4) == 0 {
		return "[" + g.ws() + "]"
	}
	return "[" + g.ws() + g.predicateObjects() + g.ws() + g.pick("", ";", "") + "]"
}

func (g *doc) collection() string {
	g.depth++
	defer func() { g.depth-- }()
	var parts []string
	for range g.r.IntN(4) {
		parts = append(parts, g.object())
	}
	return "(" + g.ws() + strings.Join(parts, g.pick(" ", "\n", "\t")) + g.ws() + ")"
}

func (g *doc) number() string {
	return g.either([]string{"0", "+1", "-12", "1.5", "-.5", ".5", "+0.0", "1e3", "1E-3", "1.e2", ".5e+1", "01", "12.30E7"},
		[]string{"1.", "-", "1e", "1.5e", "+"})
}

func (g *doc) literal() string {
	s := g.either([]string{
		`"plain"`, `'single'`, `""`, `"a\"b"`, `'it\'s'`, `"tab\there"`, `"é\U0001F600"`,
		"\"\"\"long\nstring\"\"\"", `'''two''quotes'''`, `"""a""b"""`, `"""ends"""`, `"\b\f\r\n\\"`,
		`'''x'y'''`, `"é"`, `"""a\"""b"""`, `''''''`, "'''a\r\nb'''",
	}, []string{`"bad\q"`, `"\uD800"`, `"unclosed`, "\"line\nend\"", `"""q"""""`, `"\U00110000"`})
	switch g.r.IntN(4) {
	case 0:
		return s + g.pick("", " ") + "@" + g.either([]string{"en", "en-GB", "de-1996", "x-a-b", "EN"}, []string{"1e", "en-", "e_n"})
	case 1:
		return s + g.pick("", " ") + "^^" + g.pick("", " ") + g.iri()
	}
	return s
}

func (g *doc) mutate(text string) string {
	if text == "" {
		return text
	}
	i := g.r.IntN(len(text))
	switch g.r.IntN(3) {
	case 0:
		return text[:i] + text[i+1:]
	case 1:
		return text[:i] + text[i:i+1] + text[i:]
	}
	return text[:i] + g.pick(".", ";", ",", "[", "]", "(", ")", "\"", "'", "<", ">", ":", "@", "^", "\\", "#", "_", " ", "a", "1") + text[i:]
}

// reading is what one reference made of each case: whether it read it,
// and the N-Triples it wrote, sorted, or none when it refused the case.
type reading struct {
	ok    bool
	lines []string
}

// readStream reads a reference's stream: for each case a line
// "#### <name> <status>", 0 when it read the case, then its N-Triples.
func readStream(stream string) map[string]*reading {
	f, err := os.Open(stream)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	got := map[string]*reading{}
	var cur *reading
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "#### "); ok {
			name, status, _ := strings.Cut(rest, " ")
			cur = &reading{ok: status == "0"}
			got[name] = cur
			continue
		}
		if strings.TrimSpace(line) != "" {
			cur.lines = append(cur.lines, line)
		}
	}
	for _, r := range got {
		sort.Strings(r.lines)
		if !r.ok || r.lines == nil {
			r.lines = []string{}
		}
	}
	return got
}

// join writes the cases as JSON, each with rapper's reading and N3.js's.
func join(dir, rapper, n3 string) {
	byRapper, byN3 := readStream(rapper), readStream(n3)
	type jcase struct {
		Text     string   `json:"text"`
		RapperOK bool     `json:"rapper_ok"`
		Rapper   []string `json:"rapper"`
		N3OK     bool     `json:"n3_ok"`
		N3       []string `json:"n3"`
	}
	fmt.Println(`{"rapper": "raptor2-utils 2.0.16-6 (Debian trixie)", "n3": "n3 1.26.0 on Node 22", "base": "http://example.org/dir/doc.ttl", "cases": [`)
	for i := range cases {
		name := fmt.Sprintf("%04d", i)
		text, err := os.ReadFile(filepath.Join(dir, name+".ttl"))
		if err != nil {
			panic(err)
		}
		r, n := byRapper[name], byN3[name]
		if r == nil || n == nil {
			panic("no reading of " + name)
		}
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if err := e.Encode(jcase{string(text), r.ok, r.lines, n.ok, n.lines}); err != nil {
			panic(err)
		}
		sep := ","
		if i == cases-1 {
			sep = ""
		}
		fmt.Printf("%s%s\n", bytes.TrimSuffix(b.Bytes(), []byte("\n")), sep)
	}
	fmt.Println("]}")
}
