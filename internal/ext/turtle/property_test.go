package turtle

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for the
// start of its object, whatever the document holds around it: statements
// of other subjects and predicates, predicate and object lists, blank
// nodes and collections nested, strings short and long, long ones across
// LF, CRLF and lone CR line ends, comments, and the white space between
// them. The oracle counts the line of the offset each object was written at
// with lineend, as every built in reader counts lines, and knows each
// object's text. Each object is distinct, so none is a duplicate.
func TestPropertyEveryValueLiesOnItsObjectsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		d := &propDoc{t: t}
		d.b.WriteString("@prefix ex: <http://example.org/> .\n")
		for range rapid.IntRange(1, 5).Draw(t, "statements") {
			d.statement()
		}
		data := d.b.String()
		got := values(ext.Extract(t, `{"subject": "ex:s", "predicate": "ex:p"}`, file("p.ttl", data)))
		if len(d.want) == 0 {
			d.want = []string{"no value: p.ttl states no triple with the subject ex:s and the predicate ex:p"}
		}
		if strings.Join(got, "|") != strings.Join(d.want, "|") {
			t.Fatalf("got  %q\nwant %q\nfrom %q", got, d.want, data)
		}
	})
}

// propDoc is a document being drawn, and the values it should give.
type propDoc struct {
	t    *rapid.T
	b    strings.Builder
	want []string
	n    int // objects drawn so far, which makes each one distinct
}

func (d *propDoc) space() {
	d.b.WriteString(rapid.SampledFrom([]string{" ", "\n", "\r\n", "\r", "\t", " # c\n", "  # c\r"}).Draw(d.t, "space"))
}

// statement writes ex:s and predicate lists in which ex:p appears or not,
// or a statement of another subject.
func (d *propDoc) statement() {
	selected := rapid.Bool().Draw(d.t, "selected")
	if selected {
		d.b.WriteString("ex:s")
	} else {
		d.b.WriteString("<http://example.org/t>")
	}
	for i := range rapid.IntRange(1, 3).Draw(d.t, "predicates") {
		if i > 0 {
			d.space()
			d.b.WriteString(";")
		}
		d.space()
		p := rapid.SampledFrom([]string{"ex:p", "<http://example.org/p>", "ex:q", "a"}).Draw(d.t, "predicate")
		d.b.WriteString(p)
		keep := selected && (p == "ex:p" || p == "<http://example.org/p>")
		for j := range rapid.IntRange(1, 3).Draw(d.t, "objects") {
			if j > 0 {
				d.space()
				d.b.WriteString(",")
			}
			d.space()
			d.object(keep, 0)
		}
	}
	d.space()
	d.b.WriteString(".")
	d.space()
}

// object writes an object, and adds it to the values wanted when keep.
func (d *propDoc) object(keep bool, depth int) {
	d.n++
	n := strconv.Itoa(d.n)
	line := strconv.Itoa(lineend.Line([]byte(d.b.String()), d.b.Len()))
	text, cond, written := "", "", ""
	kinds := []string{"short", "long", "number", "iri", "name"}
	if depth < 2 {
		kinds = append(kinds, "list", "collection")
	}
	switch rapid.SampledFrom(kinds).Draw(d.t, "kind") {
	case "short":
		text = "s" + n + rapid.StringMatching(`[a "'\\é\t]{0,4}`).Draw(d.t, "text")
		written, cond = `"`+escaped(text)+`"`, " [datatype <"+xsdString+">]"
	case "long":
		text = "l" + n + rapid.StringMatching(`[a\n\r'é]{0,5}`).Draw(d.t, "text")
		written, cond = "'''"+strings.ReplaceAll(text, "'", `\'`)+"'''", " [language en]"
		written += "@en"
	case "number":
		text, written, cond = n, n, " [datatype <"+xsdInteger+">]"
	case "iri":
		text, written = "http://example.org/o"+n, "<http://example.org/o"+n+">"
	case "name":
		text, written = "http://example.org/o"+n, "ex:o"+n
	case "list":
		d.b.WriteString("[")
		d.space()
		d.b.WriteString("ex:p")
		d.space()
		d.object(false, depth+1)
		d.space()
		d.b.WriteString("]")
		text, cond = "[]", " (not literal)"
	case "collection":
		d.b.WriteString("(")
		d.space()
		d.object(false, depth+1)
		d.space()
		d.b.WriteString(")")
		text, cond = "(...)", " (not literal)"
	}
	d.b.WriteString(written)
	if keep {
		d.want = append(d.want, "p.ttl:"+line+"="+text+cond)
	}
}

// escaped is text as a string in double quotes writes it.
func escaped(text string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\t", `\t`).Replace(text)
}
