package bazel

import (
	"strconv"
	"strings"
	"testing"

	"github.com/bazel-contrib/buildtools/v10/build"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// Every value lies inside its file, on the line errata counts for the
// start of its expression, whatever the file holds: calls across lines,
// lists, literals and expressions the file computes, CRLF and LF line
// ends, blank lines, and comments that hold a lone CR, which ends a line
// for errata and not for buildtools. The oracle counts the line of the
// offset each expression was written at with lineend, as every built in
// reader counts lines. Each value's text and its not literal mark are
// the ones the generator wrote.
func TestPropertyEveryValueLiesOnItsExpressionsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := &gen{t: t}
		var want []string
		calls := rapid.IntRange(0, 5).Draw(t, "calls")
		for i := range calls {
			g.write("f(" + g.end() + "    n = \"" + strconv.Itoa(i%2) + "\"," + g.end() + "    v = ")
			want = append(want, g.value()...)
			g.write("," + g.end() + ")" + g.end())
		}
		data := g.b.String()
		got := shown(read(t, "f", "v", "", accepttest.File("BUILD", data)))
		switch {
		case len(want) > 0:
		case calls == 0:
			want = []string{"no value: no call of f in BUILD"}
		case calls == 1:
			want = []string{"no value: 1 call of f in BUILD, and none passes v"}
		default:
			want = []string{"no value: " + strconv.Itoa(calls) + " calls of f in BUILD, and none passes v"}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got\n%s\nwant\n%s\nfrom %q", strings.Join(got, "\n"), strings.Join(want, "\n"), data)
		}
		for _, v := range read(t, "f", "v", "n=1", accepttest.File("BUILD", data)).Values {
			if v.Line < 1 {
				t.Fatalf("the value %q is at %s:%d, the file as a whole\n%q", *v.Text, v.File, v.Line, data)
			}
		}
	})
}

// gen writes a BUILD file and the values it expects of it.
type gen struct {
	t *rapid.T
	b strings.Builder
}

func (g *gen) write(s string) { g.b.WriteString(s) }

// end is a line end, LF or CRLF, maybe with a blank line or a comment
// holding a lone CR after it.
func (g *gen) end() string {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(g.t, "line end")
	return nl + rapid.SampledFrom([]string{"", nl, "    # a\rb" + nl}).Draw(g.t, "after")
}

// value writes an arg's value, an expression or a list of them, and
// returns the values an extract shows for it.
func (g *gen) value() []string {
	if !rapid.Bool().Draw(g.t, "list") {
		return []string{g.expression()}
	}
	g.write("[" + g.end())
	var out []string
	for range rapid.IntRange(0, 3).Draw(g.t, "items") {
		g.write("        ")
		out = append(out, g.expression())
		g.write("," + g.end())
	}
	g.write("    ]")
	return out
}

// expression writes an expression and returns the value an extract shows
// for it.
func (g *gen) expression() string {
	at := g.b.Len()
	n := strconv.Itoa(rapid.IntRange(0, 99).Draw(g.t, "n"))
	text, written, literal := n, n, true
	switch rapid.IntRange(0, 4).Draw(g.t, "expression") {
	case 1:
		text, written = "s"+n, `"s`+n+`"`
	case 2:
		text, written, literal = "v"+n, "v"+n, false
	case 3:
		text, written = "-"+n, "-"+n
		if n == "0" {
			text = "0"
		}
	case 4:
		text = "g(\r\n  " + n + ")"
		written, literal = text, false
	}
	g.write(written)
	v := "BUILD:" + strconv.Itoa(lineend.Line([]byte(g.b.String()), at)) + "=" + text
	if !literal {
		v += " (not literal)"
	}
	return v + " key v"
}

// The elif levels depth counts for a file are never fewer than the
// levels of elif chains in the tree buildtools parses from it, and at
// most 2 more, the if and else words a line of the chain counts until
// its end. The files are defs of if, elif, else if and else chains
// nested in one another's branches, with single line and block suites,
// blank, CR and comment lines at any indent, and tabs, CRs and
// backslash line continuations spliced into a line's leading spaces,
// which buildtools does not count as indent. Each check draws 20 files,
// 2000 in a run: a shape that tells a wrong count apart, such as a
// chain in the else of a chain, is rare enough that 100 files of one a
// check missed it. A file the plugin refuses, buildtools refusing it
// with its comments and without them, is left out, and a check whose files it all refuses is drawn again. The tree's depth counts an IfStmt
// that is the lone False of the one before and starts at its else, as
// an elif or else if does; a plain else adds none.
func TestPropertyElifLevelsFollowBuildtoolsTree(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		parsed := 0
		for range 20 {
			g := &chainGen{t: t}
			g.b.WriteString("def f():\n")
			g.block(rapid.IntRange(1, 3).Draw(t, "indent"), 0)
			src := []byte(g.b.String())
			f, err := parse("x.bzl", src)
			if err != nil {
				continue
			}
			parsed++
			var body []build.Expr
			for _, s := range f.Stmt {
				if d, ok := s.(*build.DefStmt); ok {
					body = d.Body
				}
			}
			tree, model := elifDepth(body, 0), deepestLevel(src)
			if model < tree || model > tree+2 {
				t.Fatalf("depth counts %d levels, buildtools' tree %d elif levels, in\n%q", model, tree, src)
			}
		}
		if parsed == 0 {
			t.Skip("buildtools refuses every file drawn")
		}
	})
}

// chainGen writes a def body of nested if chains.
type chainGen struct {
	t *rapid.T
	b strings.Builder
}

// noise writes blank, CR and comment lines, or none.
func (g *chainGen) noise() {
	for range rapid.IntRange(0, 2).Draw(g.t, "noise lines") {
		ind := strings.Repeat(" ", rapid.IntRange(0, 7).Draw(g.t, "noise indent"))
		g.b.WriteString(rapid.SampledFrom([]string{"\n", ind + "# c\n", ind + "\n", "\r\n"}).Draw(g.t, "noise"))
	}
}

// line writes s after ind spaces, with tabs, CRs and line continuations
// spliced into them.
func (g *chainGen) line(ind int, s string) {
	g.noise()
	lead := strings.Repeat(" ", ind)
	for range rapid.IntRange(0, 2).Draw(g.t, "splices") {
		k := rapid.IntRange(0, len(lead)).Draw(g.t, "splice at")
		lead = lead[:k] + rapid.SampledFrom([]string{"\t", "\\\n", "\r"}).Draw(g.t, "splice") + lead[k:]
	}
	g.b.WriteString(lead + s + "\n")
}

// block writes one to three statements at ind, each a plain one or, up
// to four levels down, a chain.
func (g *chainGen) block(ind, lvl int) {
	for range rapid.IntRange(1, 3).Draw(g.t, "statements") {
		if lvl > 3 || !rapid.Bool().Draw(g.t, "chain") {
			g.line(ind, "a")
			continue
		}
		g.chain(ind, lvl)
	}
}

// suite writes a branch's head and its suite, on the head's line or as
// a block deeper than it.
func (g *chainGen) suite(ind, lvl int, head string) {
	if rapid.Bool().Draw(g.t, "one line") {
		g.line(ind, head+" a")
		return
	}
	g.line(ind, head)
	g.block(ind+rapid.IntRange(1, 3).Draw(g.t, "deeper"), lvl+1)
}

// chain writes an if, up to four elif or else if branches and maybe an
// else.
func (g *chainGen) chain(ind, lvl int) {
	g.suite(ind, lvl, "if 1:")
	for range rapid.IntRange(0, 4).Draw(g.t, "elifs") {
		g.suite(ind, lvl, rapid.SampledFrom([]string{"elif 1:", "else if 1:"}).Draw(g.t, "elif"))
	}
	if rapid.Bool().Draw(g.t, "else") {
		g.suite(ind, lvl, "else:")
	}
}

// elifDepth is the most elif levels in the tree of stmts, acc levels
// already counted above them.
func elifDepth(stmts []build.Expr, acc int) int {
	m := acc
	for _, s := range stmts {
		if i, ok := s.(*build.IfStmt); ok {
			m = max(m, ifDepth(i, acc))
		}
	}
	return m
}

// ifDepth is the most elif levels in the tree of the if statement i, acc
// levels already counted above it. An IfStmt that is i's lone False and
// starts where i's else does is an elif branch, one level deeper.
func ifDepth(i *build.IfStmt, acc int) int {
	m := elifDepth(i.True, acc)
	if len(i.False) == 1 {
		if in, ok := i.False[0].(*build.IfStmt); ok && in.If == i.ElsePos.Pos {
			return max(m, ifDepth(in, acc+1))
		}
	}
	return max(m, elifDepth(i.False, acc))
}

// deepestLevel is the most levels depth counts at any token of data.
func deepestLevel(data []byte) int {
	d := depth{chains: []int{0}, lineStart: true}
	m := 0
	for i := 0; i < len(data); {
		i = d.take(data, i)
		m = max(m, d.now)
	}
	return m
}
