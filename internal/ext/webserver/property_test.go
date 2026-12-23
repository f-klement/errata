package webserver

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// drawnWords are words each dialect reads alike, as the file writes them
// and as the server reads them, for each way of writing them.
var drawnWords = []string{"1", "x", "/p", "v.2", "a-b", "10.0.0.1:80"}

// drawnNames are directive names a path names.
var drawnNames = []string{"a", "b", "c"}

// mnode is a directive of a drawn file: its name, its arguments with the
// line each is written on, and its block.
type mnode struct {
	name  string
	args  []string
	lines []int
	block []*mnode
	has   bool
}

// ngxWriter writes a drawn file as nginx reads it, between words a blank,
// a line end, a tab or a comment drawn each time, counting lines; with
// lua, a Lua block drawn after a directive at times.
type ngxWriter struct {
	b    strings.Builder
	line int
	lua  bool
}

func (w *ngxWriter) sep(t *rapid.T) {
	s := rapid.SampledFrom([]string{" ", "\n", " \n\t", "\t", " # a b; {\n"}).Draw(t, "sep")
	w.b.WriteString(s)
	w.line += strings.Count(s, "\n")
}

// word writes s, bare, quoted, or quoted over a line end, and returns
// the text nginx reads from it.
func (w *ngxWriter) word(t *rapid.T, s string) string {
	switch rapid.IntRange(0, 3).Draw(t, "quote") {
	case 1:
		w.b.WriteString("\"" + s + "\"")
	case 2:
		w.b.WriteString("'" + s + "'")
	case 3:
		w.b.WriteString("\"" + s + "\n" + s + "\"")
		w.line++
		return s + "\n" + s
	default:
		w.b.WriteString(s)
	}
	return s
}

// drawNginx draws the directives of a block, depth levels deep at most.
func drawNginx(t *rapid.T, w *ngxWriter, depth int) []*mnode {
	var out []*mnode
	for range rapid.IntRange(0, 3).Draw(t, "directives") {
		n := &mnode{name: rapid.SampledFrom(drawnNames).Draw(t, "name")}
		w.b.WriteString(n.name)
		for range rapid.IntRange(0, 3).Draw(t, "args") {
			w.sep(t)
			line := w.line
			a := w.word(t, rapid.SampledFrom(drawnWords).Draw(t, "arg"))
			n.args, n.lines = append(n.args, a), append(n.lines, line)
		}
		if depth > 0 && rapid.Bool().Draw(t, "block") {
			n.has = true
			w.b.WriteString(" {")
			w.sep(t)
			n.block = drawNginx(t, w, depth-1)
			w.b.WriteString("}")
		} else {
			if len(n.args) == 0 {
				w.b.WriteString(" ")
				a := rapid.SampledFrom(drawnWords).Draw(t, "arg")
				n.args, n.lines = append(n.args, a), append(n.lines, w.line)
				w.b.WriteString(a)
			}
			w.b.WriteString(";")
		}
		w.sep(t)
		w.drawLua(t)
		out = append(out, n)
	}
	return out
}

// expect is the cells a path of names, then [*], selects in a drawn file.
func expect(file string, top []*mnode, names []string) []string {
	cur := top
	var sel []*mnode
	for i, name := range names {
		sel = nil
		for _, n := range cur {
			if n.name == name {
				sel = append(sel, n)
			}
		}
		if i < len(names)-1 {
			cur = nil
			for _, n := range sel {
				cur = append(cur, n.block...)
			}
		}
	}
	var out []string
	for _, n := range sel {
		for i, a := range n.args {
			out = append(out, file+":"+strconv.Itoa(n.lines[i])+"="+a)
		}
	}
	return out
}

// drawPath draws a path of one to three names.
func drawPath(t *rapid.T) []string {
	var out []string
	for range rapid.IntRange(1, 3).Draw(t, "steps") {
		out = append(out, rapid.SampledFrom(drawnNames).Draw(t, "step"))
	}
	return out
}

// check fails t unless the reply's cells are want, or no value for none,
// and every value lies on a line of its file.
func check(t *rapid.T, got, want []string, text string) {
	if len(want) == 0 {
		if len(got) != 1 || !strings.HasPrefix(got[0], "no value: ") {
			t.Fatalf("got %q, want no value\nfrom %q", got, text)
		}
		return
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got  %q\nwant %q\nfrom %q", got, want, text)
	}
	lines := strings.Count(text, "\n") + 1
	for _, c := range got {
		_, rest, _ := strings.Cut(c, ":")
		num, _, _ := strings.Cut(rest, "=")
		n, _ := strconv.Atoi(num)
		if n < 1 || n > lines {
			t.Fatalf("the value %q lies outside its file of %d lines", c, lines)
		}
	}
}

// Every value an nginx path selects is each argument of each directive
// the names reach, block by block, at the line its word starts on and
// inside its file, whatever blanks, line ends, comments and quotes stand
// between the words and inside a quoted word. Planted break: readToken
// giving a word the line it ends on, which put a quoted word over a line
// end a line late.
func TestPropertyNginxEveryValueOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := &ngxWriter{line: 1}
		top := drawNginx(t, w, 2)
		names := drawPath(t)
		got := cells(ext.Extract(t, specOf("nginx", strings.Join(names, ".")+"[*]", nil), files("n.conf", w.b.String())...))
		check(t, got, expect("n.conf", top, names), w.b.String())
	})
}

// Every value a Caddyfile path selects is each argument of each
// directive the names reach in the site, at its line and inside its
// file, whatever quotes, backticks, comment lines and blank lines stand
// around them. Planted break: the lexer counting no line end inside a
// backtick token.
func TestPropertyCaddyEveryValueOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		b.WriteString("example.com {\n")
		line := 2
		var draw func(depth int) []*mnode
		draw = func(depth int) []*mnode {
			var out []*mnode
			for range rapid.IntRange(0, 3).Draw(t, "directives") {
				if rapid.IntRange(0, 3).Draw(t, "filler") == 0 {
					s := rapid.SampledFrom([]string{"\n", "# a { b\n", "\t\n"}).Draw(t, "comment")
					b.WriteString(s)
					line++
				}
				n := &mnode{name: rapid.SampledFrom(drawnNames).Draw(t, "name")}
				b.WriteString("\t" + n.name)
				for range rapid.IntRange(1, 3).Draw(t, "args") {
					a := rapid.SampledFrom(drawnWords).Draw(t, "arg")
					n.args, n.lines = append(n.args, a), append(n.lines, line)
					switch rapid.IntRange(0, 3).Draw(t, "quote") {
					case 1:
						b.WriteString(" \"" + a + "\"")
					case 2:
						b.WriteString(" `" + a + "`")
					case 3:
						b.WriteString(" `" + a + "\n`")
						n.args[len(n.args)-1] = a + "\n"
						line++
					default:
						b.WriteString(" " + a)
					}
				}
				if depth > 0 && rapid.Bool().Draw(t, "block") {
					b.WriteString(" {\n")
					line++
					n.block = draw(depth - 1)
					b.WriteString("\t}")
				}
				b.WriteString("\n")
				line++
				out = append(out, n)
			}
			return out
		}
		top := draw(2)
		b.WriteString("}\n")
		names := drawPath(t)
		got := cells(ext.Extract(t, specOf("caddy", "site('example.com')."+strings.Join(names, ".")+"[*]", nil), files("Caddyfile", b.String())...))
		check(t, got, expect("Caddyfile", top, names), b.String())
	})
}

// Every value an HAProxy path selects is each argument of each line of
// the keyword in the backend, at its line and inside its file, whatever
// quotes, escapes, comments and blank lines stand around them. Planted
// break: haWords ending a word at a blank inside double quotes.
func TestPropertyHAProxyEveryValueOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var b strings.Builder
		b.WriteString("backend api\n")
		line := 2
		var top []*mnode
		for range rapid.IntRange(0, 6).Draw(t, "lines") {
			if rapid.IntRange(0, 3).Draw(t, "filler") == 0 {
				b.WriteString(rapid.SampledFrom([]string{"\n", "  # server x\n", " \t\n"}).Draw(t, "comment"))
				line++
			}
			n := &mnode{name: rapid.SampledFrom([]string{"server", "bind", "acl"}).Draw(t, "keyword")}
			b.WriteString("  " + n.name)
			for range rapid.IntRange(1, 3).Draw(t, "args") {
				a := rapid.SampledFrom([]string{"1", "x y", "a#b", "10.0.0.1:80"}).Draw(t, "arg")
				n.args, n.lines = append(n.args, a), append(n.lines, line)
				switch {
				case strings.ContainsAny(a, " #") && rapid.Bool().Draw(t, "single"):
					b.WriteString(" '" + a + "'")
				case strings.ContainsAny(a, " #"):
					b.WriteString(" \"" + a + "\"")
				default:
					b.WriteString(" " + a)
				}
			}
			b.WriteString(rapid.SampledFrom([]string{"\n", " # c\n", "\t\n"}).Draw(t, "end"))
			line++
			top = append(top, n)
		}
		name := rapid.SampledFrom([]string{"server", "bind", "acl"}).Draw(t, "path")
		got := cells(ext.Extract(t, specOf("haproxy", "backend('api')."+name+"[*]", nil), files("h.cfg", b.String())...))
		check(t, got, expect("h.cfg", top, []string{name}), b.String())
	})
}
