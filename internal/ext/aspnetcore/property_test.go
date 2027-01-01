package aspnetcore

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// drawn is a JSON document being drawn, with the line its text has reached
// and, for each key it gives a value, the line and text of that value.
type drawn struct {
	b    strings.Builder
	line int
	want map[string]string
}

// write adds s to the document, counting its line ends.
func (d *drawn) write(s string) {
	d.b.WriteString(s)
	d.line += strings.Count(s, "\n")
}

// gap writes what may stand between tokens: blanks, line ends and
// comments, a comment never between a name and its colon.
func (d *drawn) gap(t *rapid.T, label string) {
	d.write(rapid.SampledFrom([]string{"", " ", "\n", "\r\n  ", "\t// c\n", "/* a\nb */", "\n\n"}).Draw(t, label))
}

// value writes a value at key, depth deep, and records each scalar's line
// and text.
func (d *drawn) value(t *rapid.T, key string, depth int) {
	switch k := rapid.IntRange(0, 4).Draw(t, "kind"); {
	case k == 0 && depth < 3:
		d.object(t, key, depth+1)
	case k == 1 && depth < 3:
		d.array(t, key, depth+1)
	case k == 2:
		n := strconv.Itoa(rapid.IntRange(-99, 999).Draw(t, "number"))
		d.want[key] = strconv.Itoa(d.line) + "=" + n
		d.write(n)
	default:
		s := rapid.StringMatching(`[a-z ]{0,6}`).Draw(t, "string")
		d.want[key] = strconv.Itoa(d.line) + "=" + s
		d.write(strconv.Quote(s))
	}
}

// object writes an object of members whose names are distinct in any
// case, so the file sets no key twice.
func (d *drawn) object(t *rapid.T, key string, depth int) {
	d.write("{")
	n := rapid.IntRange(1, 3).Draw(t, "members")
	for i := range n {
		d.gap(t, "before name")
		name := "m" + strconv.Itoa(i)
		d.write(strconv.Quote(name))
		d.write(rapid.SampledFrom([]string{":", " :", ": ", ":\n"}).Draw(t, "colon"))
		d.value(t, key+":"+name, depth)
		if i < n-1 || rapid.Bool().Draw(t, "trailing comma") {
			d.gap(t, "before comma")
			d.write(",")
		}
	}
	d.gap(t, "before close")
	d.write("}")
}

// array writes an array of one item or more.
func (d *drawn) array(t *rapid.T, key string, depth int) {
	d.write("[")
	n := rapid.IntRange(1, 3).Draw(t, "items")
	for i := range n {
		d.gap(t, "before item")
		d.value(t, key+":"+strconv.Itoa(i), depth)
		if i < n-1 {
			d.write(",")
		}
	}
	d.gap(t, "before close")
	d.write("]")
}

// Every value of an appsettings.json lies on the line its scalar is
// written on, as errata counts lines, with the key its names join to and
// the text as written, whatever blanks, line ends and comments stand
// between the tokens. Planted break: value giving a scalar its member's
// line, which a value after ":\n" fails.
func TestPropertyEachValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		d := &drawn{line: 1, want: map[string]string{}}
		d.gap(t, "lead")
		d.write("{")
		n := rapid.IntRange(1, 4).Draw(t, "top")
		for i := range n {
			d.gap(t, "before name")
			name := "k" + strconv.Itoa(i)
			d.write(strconv.Quote(name) + ":")
			d.gap(t, "after colon")
			d.value(t, name, 0)
			if i < n-1 {
				d.write(",")
			}
		}
		d.gap(t, "before close")
		d.write("}")
		r := ext.Extract(t, specOf(), accepttest.File("appsettings.json", d.b.String()))
		if r.Error != nil {
			t.Fatalf("%s\nfrom %q", *r.Error, d.b.String())
		}
		if len(r.Values) != len(d.want) {
			t.Fatalf("%d values, want %d, from %q", len(r.Values), len(d.want), d.b.String())
		}
		for _, v := range r.Values {
			if got := strconv.Itoa(v.Line) + "=" + *v.Text; d.want[*v.Key] != got || v.NotLiteral {
				t.Fatalf("the key %s reads %s, want %s, from %q", *v.Key, got, d.want[*v.Key], d.b.String())
			}
		}
	})
}
