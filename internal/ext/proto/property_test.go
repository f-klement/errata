package proto

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies on the line errata counts for the token it was written
// at, whatever the file holds between: fields with and without options,
// enum values, a line end between = and the number, LF, CRLF and lone CR line ends, blank lines, and comments
// that hold a lone CR, which ends a line for errata and neither for
// protoc nor for text/scanner, so emicklei/proto's lines are not
// errata's. The oracle counts the line of the offset each number was
// written at with lineend, as every built in reader counts lines, and
// each value's text is the number the generator wrote.
func TestPropertyEveryValueLiesOnItsTokensLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		g.write("syntax = \"proto3\";" + g.end())
		var fields, values []string
		g.write("message M {" + g.end())
		for i := range rapid.IntRange(0, 5).Draw(t, "fields") {
			name := "f" + strconv.Itoa(i)
			g.write("  int32 " + name + " =" + g.blank())
			fields = append(fields, g.number("message.M.field."+name, name, i+1))
			if rapid.Bool().Draw(t, "options") {
				g.write(" [deprecated =" + g.blank() + "true]")
			}
			g.write(";" + g.end())
		}
		g.write("}" + g.end() + "enum E {" + g.end())
		for i := range rapid.IntRange(0, 5).Draw(t, "values") {
			name := "V" + strconv.Itoa(i)
			g.write("  " + name + " =" + g.newline())
			values = append(values, g.number("enum.E.value."+name, name, i))
			g.write(";" + g.end())
		}
		g.write("}" + g.end())
		data := g.b.String()
		f := accepttest.File("t.proto", data)
		for path, want := range map[string][]string{"message.M.field[*]": fields, "enum.E.value[*]": values} {
			if len(want) == 0 {
				want = []string{"no value: nothing in t.proto matches the path " + path}
			}
			if got := strings.Join(shown(extractPath(t, path, f)), "\n"); got != strings.Join(want, "\n") {
				t.Fatalf("%s: got\n%s\nwant\n%s\nfrom %q", path, got, strings.Join(want, "\n"), data)
			}
		}
	})
}

// gen writes a .proto file and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF, CRLF or a lone CR, maybe with a blank line or a
// comment after it: a line comment or a block comment, each holding a
// lone CR.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "// a\rb\n", "/* a\rb" + nl + "c */" + nl}).Draw(g.t, "after")
}

// blank is a space, or a line end and what may follow one.
func (g *gen) blank() string {
	if rapid.Bool().Draw(g.t, "break") {
		return g.end()
	}
	return " "
}

// newline is a space or a line end alone: emicklei/proto takes no
// comment between an enum value's = and its number.
func (g *gen) newline() string {
	return rapid.SampledFrom([]string{" ", "\n", "\r\n", "\r"}).Draw(g.t, "newline")
}

// number writes n, in decimal or in hex, and returns the value an extract
// shows for it, at the line lineend counts for where it was written.
func (g *gen) number(cond, key string, n int) string {
	at := g.b.Len()
	text := strconv.Itoa(n)
	if rapid.Bool().Draw(g.t, "hex") {
		text = "0x" + strconv.FormatInt(int64(n), 16)
	}
	g.write(text)
	line := len(lineend.Starts([]byte(g.b.String()[:at+1])))
	return "t.proto:" + strconv.Itoa(line) + "=" + strconv.Itoa(n) + " key " + key + " when " + cond
}
