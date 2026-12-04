package pythontool

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Every value lies inside its file, on the line errata counts for the
// option's name, with the text configparser gives it, whatever the INI
// file holds: sections the tool reads and others, options over several
// lines with blank and comment lines among them, and LF, CRLF and lone CR
// line ends, each of which ends a line for errata and for Python. The
// oracle counts the line of the offset each name was written at with
// lineend, as every built in reader counts lines.
func TestPropertyEveryINIValueLiesOnItsNamesLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		want := map[string]string{}
		var asked []string
		for s := range rapid.IntRange(1, 3).Draw(t, "sections") {
			flake8 := s == 0 || rapid.Bool().Draw(t, "flake8")
			name := "other" + strconv.Itoa(s)
			if flake8 && want["section"] == "" {
				name, want["section"] = "flake8", "y"
			}
			g.write("[" + name + "]" + g.end())
			for o := range rapid.IntRange(0, 3).Draw(t, "options") {
				key := "o" + strconv.Itoa(s) + "x" + strconv.Itoa(o)
				line, text := g.option(key)
				asked = append(asked, key)
				if name == "flake8" {
					want[key] = "setup.cfg:" + strconv.Itoa(line) + "=" + text
				}
			}
		}
		data := g.b.String()
		last := len(lineend.Starts([]byte(data)))
		for _, key := range asked {
			r := extractReply(t, `{"tool": "flake8", "key": "`+key+`"}`, file("setup.cfg", data))
			got := strings.Join(shown(r), "\n")
			if w, ok := want[key]; ok && got != w || !ok && !strings.HasPrefix(got, "no value: ") {
				t.Fatalf("%s: got %q, want %q\nfrom %q", key, got, want[key], data)
			}
			for _, v := range r.Values {
				if v.File != "setup.cfg" || v.Line < 1 || v.Line > last {
					t.Fatalf("the value %q is at %s:%d, outside the file of %d lines\n%q", *v.Text, v.File, v.Line, last, data)
				}
			}
		}
	})
}

// Every value lies inside its file, on the line of its scalar, whatever
// the TOML file holds: scalars at the top and in a table, arrays over
// several lines with comments among them, an item at the start of its
// line or indented, and LF and CRLF line ends.
func TestPropertyEveryTOMLValueLiesOnItsScalarsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		var keys []string
		want := map[string][]string{}
		for i := range rapid.IntRange(0, 4).Draw(t, "keys") {
			key := "k" + strconv.Itoa(i)
			keys = append(keys, key)
			g.write(key + " = ")
			want[key] = g.tomlValue()
			g.write(g.tomlEnd())
		}
		g.write("[lint]" + g.tomlEnd() + "select = ")
		keys = append(keys, "lint.select")
		want["lint.select"] = g.tomlValue()
		g.write(g.tomlEnd())
		data := g.b.String()
		last := len(lineend.Starts([]byte(data)))
		for _, key := range keys {
			r := extractReply(t, `{"tool": "ruff", "key": "`+key+`"}`, file("ruff.toml", data))
			if got := shown(r); strings.Join(got, "\n") != strings.Join(want[key], "\n") {
				t.Fatalf("%s: got %q, want %q\nfrom %q", key, got, want[key], data)
			}
			for _, v := range r.Values {
				if v.Line < 1 || v.Line > last {
					t.Fatalf("the value %q is at line %d, outside the file of %d lines\n%q", *v.Text, v.Line, last, data)
				}
			}
		}
	})
}

// gen writes a file and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// line is the line, as errata counts it, the next byte written goes on.
func (g *gen) line() int { return lineend.Line([]byte(g.b.String()+"x"), g.b.Len()) }

// end is an INI line end, LF, CRLF or a lone CR, maybe with a blank line
// or a comment line after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "# c" + nl, "; c" + nl}).Draw(g.t, "after")
}

// option writes key = a value of one or more lines, and returns the line
// of its name and the text configparser gives it: its lines joined with a
// line end, a blank line kept as an empty one, a comment line dropped,
// and the blank lines at its end cut.
func (g *gen) option(key string) (int, string) {
	at := g.line()
	first := rapid.SampledFrom([]string{"", "v", "a = b", "x: y"}).Draw(g.t, "first")
	g.write(key + rapid.SampledFrom([]string{" = ", "=", ": "}).Draw(g.t, "delimiter") + first)
	parts := []string{first}
	for i := range rapid.IntRange(0, 3).Draw(g.t, "continuations") {
		nl := rapid.SampledFrom([]string{"\n", "\r\n", "\r"}).Draw(g.t, "line end")
		switch rapid.IntRange(0, 2).Draw(g.t, "between") {
		case 1:
			g.write(nl)
			parts = append(parts, "")
		case 2:
			g.write(nl + "  # c")
		}
		w := "w" + strconv.Itoa(i)
		g.write(nl + "  " + w)
		parts = append(parts, w)
	}
	g.write(g.end())
	return at, strings.TrimRight(strings.Join(parts, "\n"), "\n")
}

// tomlEnd is a TOML line end, LF or CRLF, maybe with a comment after it.
func (g *gen) tomlEnd() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "# c" + nl}).Draw(g.t, "after")
}

// tomlValue writes a scalar or an array whose items may each sit on a
// line of their own, and returns the values an extract shows for it.
func (g *gen) tomlValue() []string {
	scalar := func() string {
		n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
		at := strconv.Itoa(g.line())
		if rapid.Bool().Draw(g.t, "string") {
			g.write(`"s` + n + `"`)
			return "ruff.toml:" + at + "=s" + n
		}
		g.write(n)
		return "ruff.toml:" + at + "=" + n
	}
	if rapid.Bool().Draw(g.t, "scalar") {
		return []string{scalar()}
	}
	g.write("[")
	out := []string{}
	for range rapid.IntRange(0, 3).Draw(g.t, "items") {
		if rapid.Bool().Draw(g.t, "own line") {
			g.write(g.tomlEnd() + rapid.SampledFrom([]string{"", "  "}).Draw(g.t, "indent"))
		}
		out = append(out, scalar())
		g.write(",")
	}
	g.write(g.tomlEnd() + "]")
	return out
}
