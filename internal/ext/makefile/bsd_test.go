package makefile

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// bsdRead is the cells of variable in BSD make files, the first the
// Makefile.
func bsdRead(t *testing.T, variable string, files ...string) []string {
	t.Helper()
	var fs []wire.File
	for i := 0; i < len(files); i += 2 {
		fs = append(fs, accepttest.File(files[i], files[i+1]))
	}
	return cells(ext.Extract(t, `{"variable":"`+variable+`","dialect":"bsd","includes":["sub/*.mk"]}`, withDepend(fs)...))
}

// withDepend is fs with an empty .depend beside the Makefile unless fs has
// one: bmake reads it once it has read the makefiles (readDepend), and an
// empty one changes nothing.
func withDepend(fs []wire.File) []wire.File {
	for _, f := range fs {
		if f.Path == dependFile {
			return fs
		}
	}
	return append(fs, accepttest.File(dependFile, ""))
}

// BSD make, as bmake 20200710 read each of these: a value loses its
// trailing blanks, a continued line keeps the blanks before the backslash,
// .include "file" is read from the including file's directory, := expands,
// a modifier and != compute, and a line inside .if or .for is not literal.
// Planted breaks: bsdCollapse dropping the blanks before the backslash;
// bsdInclude reading from the directory make runs in alone; inner reading
// ${A:S/1/9/} as a variable's name.
func TestBSDMake(t *testing.T) {
	for _, c := range []struct {
		variable string
		files    []string
		want     string
	}{
		{"A", []string{"Makefile", "A = 1 2   \n"}, "1 2@1"},
		{"B", []string{"Makefile", "A = 1 2\nB := ${A} x\n"}, "1 2 x@2"},
		{"H", []string{"Makefile", "H = a \\\n    b\n"}, "a  b@1"},
		{"J", []string{"Makefile", "J = a # c\n"}, "a@1"},
		{"M", []string{"Makefile", ".include \"sub/inc.mk\"\n", "sub/inc.mk", ".include \"more.mk\"\n", "sub/more.mk", "M = inc\n"}, "inc@1"},
		{"L", []string{"Makefile", "A = 1\nL := ${A:S/1/9/}\n"}, "@2! [as a modifier computes it]"},
		{"F", []string{"Makefile", "F != echo hi\n"}, "echo hi@1! [as the shell prints it: != runs echo hi]"},
		{"K", []string{"Makefile", ".if defined(CI)\nK = 1\n.endif\n"}, "1@2! [if the conditional at Makefile:1 reads this line]"},
		{"K", []string{"Makefile", ".for x in a b\nK += ${x}\n.endfor\n"}, "${x}@2! [if the conditional at Makefile:1 reads this line]"},
		{"K", []string{"Makefile", "K = 1\n.undef K\n"}, "no value: the undefine at Makefile:2 removes K"},
		{"K", []string{"Makefile", "K = 1\n.include <bsd.prog.mk>\n"}, "1@1! [Makefile:2 includes <bsd.prog.mk>, a system makefile or a name errata does not read]"},
		{"K", []string{"Makefile", ".endif\n"}, "error: Makefile:1: a .endif with no .if or .for open, which make stops on"},
		{"K", []string{"Makefile", "K = 1\n.error stop\n"}, "error: Makefile:2: make stops at .error"},
		{"K", []string{"Makefile", "K = $(info x)\nW := ${K}\n"}, "$(info x)@1! [as make expands it where it uses it, since it refers to other variables]"},
	} {
		if got := strings.Join(bsdRead(t, c.variable, c.files...), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.files, c.variable, got, c.want)
		}
	}
}

// A BSD make rule's targets and sources, with :, :: or !, and its recipe.
// Planted break: topLevelAny taking the last of : and ! rather than the
// first.
func TestBSDRules(t *testing.T) {
	text := "t: p1\nt: p2\n\techo $$X\nu! a:b\nv:: c\n"
	for _, c := range []struct{ target, recipe, want string }{
		{"t", "", "p1@1 | p2@2"},
		{"t", "echo", "echo $X@3"},
		{"u", "", "a:b@4"},
		{"v", "", "c@5"},
	} {
		spec := `{"target":"` + c.target + `","dialect":"bsd"`
		if c.recipe != "" {
			spec += `,"recipe":"` + c.recipe + `"`
		}
		if got := strings.Join(cells(ext.Extract(t, spec+"}", withDepend([]wire.File{accepttest.File("Makefile", text)})...)), " | "); got != c.want {
			t.Errorf("%s: got %q, want %q", c.target, got, c.want)
		}
	}
}

// More of bmake 20200710's reading, measured in the review of #59: a :=
// value keeps no simple flavor, so a $ its expansion leaves is expanded
// again where it is used; a rule of .MAKEFLAGS or .MFLAGS sets variables as
// the command line does; include, -include and sinclude without a dot read
// files as .include "file" does, on a line with no colon; an .undef inside
// a .if leaves the old value, not literal; and a missing include is looked
// for where bmake looks. Planted breaks: assigned keeping a BSD := value
// simple; bsdMakeflags passing .MAKEFLAGS over; bsdSysVInclude taking no
// line; undefineMaybe removing the value; missing giving GNU's directories.
func TestBSDReadsAsBmake(t *testing.T) {
	expands := "! [as make expands it where it uses it, since it refers to other variables]"
	for _, c := range []struct{ text, variable, want string }{
		{"b = Q\nX = a$$b\nY := ${X}\n", "Y", "a$b@3" + expands},
		{"b = Q\nY := a$$b\n", "Y", "a$b@2" + expands},
		{"Y := ab\n", "Y", "ab@1"},
		{"V = y\n.MAKEFLAGS: V=x\n", "V", "y@1! [Makefile:2 adds to .MAKEFLAGS, which can set any variable as the command line does]"},
		{"V = y\n.MFLAGS: V=x\n", "V", "y@1! [Makefile:2 adds to .MFLAGS, which can set any variable as the command line does]"},
		{"include sub/a.mk\n", "A", "1@1"},
		{"sinclude sub/a.mk sub/b.mk\n", "A", "2@1"},
		{"V = 1\n-include sub/none.mk\n", "V", "1@1"},
		{"X = 1\n.ifdef FOO\n.undef X\n.endif\nY := ${X}\n", "Y", "1@5! [unless the undefine at Makefile:3 removes X, if the conditional at Makefile:2 reads it]"},
	} {
		if got := strings.Join(bsdRead(t, c.variable, "Makefile", c.text, "sub/a.mk", "A = 1\n", "sub/b.mk", "A = 2\n"), " | "); got != c.want {
			t.Errorf("%q, %s:\n got %q\nwant %q", c.text, c.variable, got, c.want)
		}
	}
}

// More of bmake's reading: an .export of a name that is no plain name
// ends the reading; an .export-env leaves no expansion after it one make
// may skip; an .endfor or .else with nothing open stops make; a condition
// that refers bare to a variable set only inside a .if, by $() or ${},
// ends the reading; a word with a trailing blank is no assignment; :sh is
// passed over only after a : and a blank; a name with a byte after a
// reference that bmake reads otherwise makes every value unknown; and an
// include line is a rule when a colon ends it or a blank follows one.
// Planted breaks (mutants of the round-10 run): bsdExport or plainNames
// taking A* as plain; bsdExport's maybe count left raised; bsdClose and
// inLoop indexing an empty stack; bareRefs passing over $( or reading the
// byte before the $; isVar reading past the end; varOperator taking sh
// after any byte or reading before the colon; plainName passing over the
// byte after a reference; dependencyColon reading the byte before a colon
// or past the end.
func TestBSDReadsAsBmakeMore(t *testing.T) {
	b := `{"variable":"V1","dialect":"bsd"}`
	maybe := "V1 = 1\n.if defined(VZ)\nV2 = 1\n.endif\n"
	refers := "2@7! [the condition at Makefile:5 refers to V2, which may not be defined there, and bmake stops on that]"
	opaque := "1@1! [Makefile:2 sets a variable whose name or operator errata does not read as bmake does]"
	missing := "error: Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator"
	holdRows(t, []row{
		{b, []string{"Makefile", "V1 = 1\n.export A*\nV1 = 2\n"}, "2@3! [Makefile:2 exports variables whose names are computed to \"A*\"]"},
		{b, []string{"Makefile", "V1 = 1\n.export A-b.c\nV1 = 2\n"}, "2@3"},
		{b, []string{"Makefile", "V1 = 1\nV2 = ${V2}\n.export-env V3\nX := ${V2}\n"}, "error: Makefile:4: the variable V2 refers to itself, which make stops on"},
		{b, []string{"Makefile", "V1 = 1\n.endfor\n"}, "error: Makefile:2: a .endfor with no .if or .for open, which make stops on"},
		{b, []string{"Makefile", "V1 = 1\n.else\n"}, "error: Makefile:2: a .else with no .if open, which make stops on"},
		{b, []string{"Makefile", maybe + ".if $(V2) == 1\n.endif\nV1 = 2\n"}, refers},
		{b, []string{"Makefile", maybe + ".if ${V2} == 1\n.endif\nV1 = 2\n"}, refers},
		{b, []string{"Makefile", maybe + ".if ${V2:U} == 1\n.endif\nV1 = 2\n"}, "2@7"},
		{b, []string{"Makefile", "V1 = 1\nX \n"}, missing},
		{b, []string{"Makefile", "V1 = 1\nV2 :sh = echo hi\n"}, opaque},
		{b, []string{"Makefile", "V1 = 1\nV2 xsh = 1\n"}, missing},
		{b, []string{"Makefile", "V1 = 1\nV2${V3}+ = 1\n"}, opaque},
		{b, []string{"Makefile", "V1 = 1\ninclude a:\n"}, "1@1"},
		{b, []string{"Makefile", "V1 = 1\ninclude a: b\n"}, "1@1"},
		{b, []string{"Makefile", "V1 = 1\ninclude a :b\n"}, "1@1! [Makefile:2 includes a, which the entry does not send: add a to includes]"},
	})
}
