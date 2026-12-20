package makefile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// row is a spec, the files sent with it as name, text pairs, and the
// cells it wants.
type row struct {
	spec  string
	files []string
	want  string
}

// holdRows holds each row's cells to its want.
func holdRows(t *testing.T, rows []row) {
	t.Helper()
	for _, c := range rows {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.spec, c.files, got, c.want)
		}
	}
}

const (
	rewrote     = "%s after make ran a shell or wrote a file at Makefile:2, which may have written it"
	rewrote1    = "%s after make ran a shell or wrote a file at Makefile:1, which may have written it"
	gnuShellEnd = "the shell at Makefile:%d runs while make reads, and a later line may read what it writes"
	gnuFileEnd  = "the $(file ...) at Makefile:1 may write a file while make reads, which a later line may read"
)

// A shell make runs while it reads, by != or $(shell ...) and under bsd
// by != or :!cmd!, and a $(file ...) that writes, end the reading: a later
// line may read what they write, as an include or bmake's depend file
// does (the #59 verify-6 probes s01, s06, w01, w07). A value set before
// stays literal though make may stop later (the owner's rule of
// 2026-12-19); one set after is not literal. A file make reads after one,
// an include or bmake's depend file, may be one it wrote, which may set
// any variable, so every value is unknown (gnu-6262 case 1418). A $(file
// >) expands to nothing. Planted breaks: shellRuns not ending the reading;
// call passing over a $(file >); includePath passing over wrote;
// readDepend passing over wrote; modifiers passing over a :! shell.
func TestTheReadEndsAtAShell(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "X := $(shell echo 'V1 = sh' > inc.mk)\ninclude inc.mk\nVX = 1\n", "inc.mk", "V1 = repo\n"}, "error: no file read sets V1, and " + fmt.Sprintf(rewrote1, "Makefile:2 reads inc.mk")},
		{`{"variable":"V"}`, []string{"Makefile", "V = 1\nS != echo hi\nW = 2\n"}, "1@1"},
		{`{"variable":"W"}`, []string{"Makefile", "V = 1\nS != echo hi\nW = 2\n"}, "2@3! [" + fmt.Sprintf(gnuShellEnd, 2) + "]"},
		{`{"variable":"V0"}`, []string{"Makefile", "V0 := $(file >inc.mk,t1: fp)\nVX = 1\n"}, "@1! [" + gnuFileEnd + "]"},
		{`{"variable":"VX"}`, []string{"Makefile", "V0 := $(file >inc.mk,t1: fp)\nVX = 1\n"}, "1@2! [" + gnuFileEnd + "]"},
		{`{"target":"t1"}`, []string{"Makefile", "V0 := $(file >inc.mk,t1: fp)\ninclude inc.mk\nt1: p\nVX = 1\n", "inc.mk", "t1: rp\n"}, "p@3! [" + fmt.Sprintf(rewrote1, "Makefile:2 reads inc.mk") + "]"},
		{`{"variable":"W"}`, []string{"Makefile", "V = 1\nX := $(file <in.mk)\nW = 2\n"}, "2@3"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "X != echo 'V1 = sh' > inc.mk\n.include \"inc.mk\"\nVX = 1\n", "inc.mk", "V1 = repo\n", ".depend", ""}, "error: no file read sets V1, and " + fmt.Sprintf(rewrote1, "Makefile:2 reads inc.mk")},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX != echo hi\nV2 = 2\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(rewrote, "bmake, once it has read the makefiles, reads .depend") + "]"},
		{`{"variable":"V2","includes":["inc.mk"]}`, []string{"Makefile", "V2 := a\n$(file >inc.mk,V2 = fw)\ninclude inc.mk\n", "inc.mk", "V4 = 1\n"}, "a@1! [" + fmt.Sprintf(rewrote, "Makefile:3 reads inc.mk") + "]"},
		{`{"variable":"V2","includes":["inc.mk"]}`, []string{"Makefile", "V2 := a\nX := $(shell echo hi)\n-include inc.mk\n"}, "a@1! [" + fmt.Sprintf(rewrote, "Makefile:3 reads inc.mk") + "]"},
		{`{"variable":"V2","dialect":"bsd"}`, []string{"Makefile", "V2 := a\nX != echo 'V2 = sh' > .depend\n", ".depend", "V4 = 1\n"}, "a@1! [" + fmt.Sprintf(rewrote, "bmake, once it has read the makefiles, reads .depend") + "]"},
		{`{"variable":"V2","dialect":"bsd"}`, []string{"Makefile", "V2 := a\nX := ${:!echo hi!}\n.include \"inc.mk\"\n", "inc.mk", "V4 = 1\n", ".depend", ""}, "a@1! [" + fmt.Sprintf(rewrote, "Makefile:3 reads inc.mk") + "]"},
	})
}

const loopEnd = "Makefile:2: make stops at $(error ...), if make expands it"

// A .for, foreach or let gives its variables each word of its list, not
// the value of the global of the same name, so a reference to one in the
// body is not literal: a name, an include or a line made from it makes
// every value unknown, and a lazy function that reads it may take either
// branch (the #59 verify-6 probes f01 to f09 and e01 to e10). A foreach of
// an empty list never expands its body (e04). Planted breaks: lookup
// passing over a bound name; loop expanding the body of an empty list;
// bsdConditional binding no .for variable.
func TestLoopVariablesAreTheLoops(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"VX"}`, []string{"Makefile", "x =\nV0 := $(foreach x,a,$(if $(x),$(error boom)))\nVX = 1\n"}, "1@3! [" + loopEnd + "]"},
		{`{"variable":"VX"}`, []string{"Makefile", "x =\nV0 := $(let x,a,$(if $(x),$(error boom)))\nVX = 1\n"}, "1@3! [" + loopEnd + "]"},
		{`{"variable":"VX"}`, []string{"Makefile", "Y = $(if $(x),$(error y))\nx =\nV0 := $(foreach x,a,$(Y))\nVX = 1\n"}, "1@4! [Makefile:3: make stops at $(error ...), if make expands it]"},
		{`{"variable":"VX"}`, []string{"Makefile", "x := \nV0 := $(let x y,a b,$(if $(y),$(error boom)))\ny =\nVX = 1\n"}, "1@4! [" + loopEnd + "]"},
		{`{"variable":"V0"}`, []string{"Makefile", "x = a\nV0 := $(foreach x,,$(error boom))\nVX = 1\n"}, "@2"},
		{`{"variable":"VX"}`, []string{"Makefile", "x = a\nV0 := $(foreach x,,$(error boom))\nVX = 1\n"}, "1@3"},
		{`{"variable":"W"}`, []string{"Makefile", "x = 1\nV := $(foreach x,a b,$(x))\nW := $(x)\n"}, "1@3"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nx = V2\n.for x in V1\n.undef ${x}\n.endfor\nVX = 1\n", ".depend", ""}, "1@1! [Makefile:4 undefines a variable whose name expands as a loop gives x each word of its list]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nx = V2\n.for x in V1\n$x = 6\n.endfor\nVX = 1\n", ".depend", ""}, "1@1! [Makefile:4 sets a variable whose name is computed as a loop gives x each word of its list]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nx = inc.mk\n.for x in deps.mk\n.include \"${x}\"\n.endfor\nVX = 1\n", "inc.mk", "V3 = 3\n", "deps.mk", "V1 = 2\n", ".depend", ""}, "1@1! [Makefile:4 includes a file whose name is computed as a loop gives x each word of its list]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "x = :\n.for x in a\nt1 ${x} p\n.endfor\nVX = 1\n", ".depend", ""}, "1@5! [the line at Makefile:3 expands as a loop gives x each word of its list, which may make it a rule, an assignment, or a line make stops on]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "x = a\n.for x in b\n.if ${x} == a\n.error stop\n.endif\n.endfor\nVX = 1\n", ".depend", ""}, "1@7! [Makefile:4: make stops at .error, unless the conditional at Makefile:3 skips it]"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "x = a\n.for x in b\nt${x}: q\n.endfor\nt1: p\nVX = 1\n", ".depend", ""}, "p@5! [the targets of the rule at Makefile:3 are computed as a loop gives x each word of its list]"},
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", "x = 1\n.for x in a b\nV += ${x}\n.endfor\nW := ${x}\n", ".depend", ""}, "1@5"},
	})
}

// An .endfor in a branch a conditional may skip ends the reading, and
// leaves every conditional open, as bmake passes over it where it skips
// the branch: the lines after it are read, so a later value or source is
// one make holds (seed 8585, case 718). Planted break: bsdClose closing
// a conditional of the other kind.
func TestBmakeReadsOnPastASkippedClose(t *testing.T) {
	why := "Makefile:3: a .endfor where the innermost of .if and .for open is the other, which make stops on, unless the conditional at Makefile:2 skips it"
	holdRows(t, []row{
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: p1\n.if 0\n.endfor\n.endif\n", ".depend", "t1: x.h\n"}, "p1@1 | x.h@1! [" + why + "]"},
		{`{"variable":"V2","dialect":"bsd"}`, []string{"Makefile", "V2 = 1\n.if 0\n.endfor\n.endif\nV2 = 2\n", ".depend", ""}, "2@5! [" + why + "]"},
	})
}

const bsdNameWhy = "Makefile:1 sets a variable whose name or operator errata does not read as bmake does"

// A bsd assignment is a line bmake's Parse_IsVar takes for one: it counts
// each ( and { up and each ) and } down before the operator, so a name
// with a bracket no partner closes is a rule line, which every release
// stops on as one with no operator (the #59 verify-6 probes n01 to n08).
// A name with a balanced bracket bmake reads as errata does not, so every
// value is unknown. Planted breaks: isVar not counting brackets; plainName
// passing a bracket.
func TestBmakeNamesAsParseIsVar(t *testing.T) {
	stop := "error: Makefile:%d: a line that is no rule, assignment or directive, which make stops on as a missing separator"
	holdRows(t, []row{
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1{ = 2\nVX = 1\n", ".depend", ""}, fmt.Sprintf(stop, 1)},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1( = 2\nVX = 1\n", ".depend", ""}, fmt.Sprintf(stop, 1)},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1} = 2\nVX = 1\n", ".depend", ""}, fmt.Sprintf(stop, 1)},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1) = 2\nVX = 1\n", ".depend", ""}, fmt.Sprintf(stop, 1)},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1 = a\nV1{ += b\nVX = 1\n", ".depend", ""}, fmt.Sprintf(stop, 2)},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V{1=2} = 3\nVX = 1\n", ".depend", ""}, "1@2! [" + bsdNameWhy + "]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1(=) = 4\nVX = 1\n", ".depend", ""}, "1@2! [" + bsdNameWhy + "]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1{a} = 2\nVX = 1\n", ".depend", ""}, "1@2! [" + bsdNameWhy + "]"},
		{`{"variable":"A.B-C/D","dialect":"bsd"}`, []string{"Makefile", "A.B-C/D = 1\n", ".depend", ""}, "1@1"},
	})
}

// Under bsd a $ before a blank is held as bmake holds a reference to a
// variable no line sets, so the value is not literal (probes d01, d04),
// and a $ that ends the text is a split of the releases, 20200710
// stopping on it (d02, d03). An empty ; script adds no command, so a later
// rule's script is the first (seed 9191, cases 832 and 893). Planted
// breaks: reference reading $ and a blank as GNU make does; bsdRule
// adding an empty script.
func TestBmakeDollarsAndEmptyScripts(t *testing.T) {
	keep := "as bmake keeps a $ before a blank where it keeps a reference to a variable no line sets"
	last := "the $ that ends the text at Makefile:%d, which bmake 20200710 stops on and later releases read on past"
	holdRows(t, []row{
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 := a$ b\nVX = 1\n", ".depend", ""}, "ab@1! [" + keep + "]"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: a$ b\nVX = 1\n", ".depend", ""}, "ab@1! [" + keep + "]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1 = a$\nV2 := ${V1}\nVX = 1\n", ".depend", ""}, "1@3! [" + fmt.Sprintf(last, 2) + "]"},
		{`{"variable":"VX","dialect":"bsd"}`, []string{"Makefile", "V1 := a$\nVX = 1\n", ".depend", ""}, "1@2! [" + fmt.Sprintf(last, 1) + "]"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1: ;\nt1:\n\t@echo $$HOME\n", ".depend", ""}, "@echo $HOME@3"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1: ;\n", ".depend", "t1:\n\techo from-depend\n"}, "echo from-depend@2"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1: ; @echo semi\nt1:\n\t@echo $$HOME\n", ".depend", ""}, "@echo semi@1"},
	})
}

// A System V substitution, ${SRC:.c=.o}, of the forms every release was
// measured to read alike (the #59 fix-6 seat's probes m01 to m22 on
// 20200710, 20251111, 20260704 and 20261212) ends nothing, and gives each
// word that ends in old with new instead. With a modifier after it, which
// bmake takes as text of the new, or of a variable no line sets, which a
// := keeps whole, or with a word that is the old text alone, which bmake
// leaves out of a rule's sources as a suffix, the value is not literal.
// Planted breaks: safeModifier passing over sysV; sysVValue taking a word
// that is old alone.
func TestBmakeSystemVSubstitution(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "SRC = a.c b.c\nV1 := ${SRC:.c=.o}\n", ".depend", ""}, "a.o b.o@2"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "SRC = a.c\nV1 := ${SRC:=.o}\n", ".depend", ""}, "a.c.o@2"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "SRC = a.c b.c\nt1: ${SRC:.c=.o}\n", ".depend", ""}, "a.o@2 | b.o@2"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "SRC = a.c\nV1 := ${SRC:.c=.o:Q}\n", ".depend", ""}, "@2! [as a modifier computes it]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 := ${UNDEF:.c=.o}\nVX = 1\n", ".depend", ""}, "@1! [as a modifier computes it]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "SRC = a.c .c\nV1 := ${SRC:.c=.o}\n", ".depend", ""}, "@2! [as a modifier computes it]"},
	})
}

// The guards round 5 added (the #59 verify-6 review, F10, plants 9 and
// 10): a BSD := left unresolved and then replaced inside a conditional is
// still expanded where make may take it, and a variable bmake sets itself
// keeps what the := left unresolved. Planted breaks: alternatives passing
// over unresolved; maintained dropping unresolved.
func TestBmakeUnresolvedGuards(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", "V := ${U}\n.if defined(X)\nV = 2\n.endif\nY := ${V}\nW = 1\n", ".depend", ""}, "1@6! [V, which the := at Makefile:1 left with a reference no line had set, is expanded at Makefile:5, and bmake expands what it kept there]"},
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", ".PATH := ${U}\nY := ${.PATH}\nW = 1\n", ".depend", ""}, "1@3! [.PATH, which the := at Makefile:1 left with a reference no line had set, is expanded at Makefile:2, and bmake expands what it kept there]"},
	})
}

// GNU make exports a ?= variable to a shell only when the environment set
// it, and then with the environment's text, so the file's ?= $(shell ...)
// is no reference of the shell's own (fzf's GOOS, the #59 verify-6 review,
// F9), and an eval in it runs at no shell. A define outside any conditional ends where make ends it, an endef
// with a comment or a nested define too (F11). Planted breaks: exportable
// passing a defaulted variable; defineShape refusing a define outside a
// conditional.
func TestGNUDefaultsAndDefines(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V"}`, []string{"Makefile", "GOOS ?= $(shell go env GOOS)\nV = 1\nS := $(shell echo hi)\n"}, "1@2"},
		{`{"variable":"V"}`, []string{"Makefile", "X ?= $(eval V = 2)\nV = 1\nS := $(shell echo hi)\n"}, "1@2"},
		{`{"variable":"V"}`, []string{"Makefile", "define X\nx\nendef # c\nV = 1\n"}, "1@4"},
		{`{"variable":"X"}`, []string{"Makefile", "define X\na\ndefine W\nb\nendef\nendef\nV = 1\n"}, "a\ndefine W\nb\nendef@1"},
		{`{"variable":"V"}`, []string{"Makefile", "ifdef Y\ndefine X\nx\nendef # c\nendif\nV = 1\n"}, "1@6! [the define at Makefile:2 is of a form errata does not read (its endef at line 4 holds more than endef), which GNU make may end at another line in a branch it skips]"},
	})
}

// A file an optional include names, which the request lists and the
// repository does not hold, is absent, as a depend file bmake would read
// is (the owner's rule of 2026-12-19); a plain include of one stops make,
// unless a rule may make it. One the request does not list may be in the
// repository, so errata asks for it, and so may one bmake looks for in the
// directories a .PATH rule adds (seed 8585, case 1283). bmake drops the
// script lines after a missing include, where it keeps the rule open
// across one it reads (the #59 fix-6 seat's probes i1 to i9). Planted
// breaks: checkAbsent passing over a plain include; readDepend asking for
// a missing .depend; missing passing over searched; missing keeping the
// rule open under bsd.
func TestMissingIncludes(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "V = 1\n-include none.mk\n"}, "1@1"},
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "V = 1\ninclude none.mk\n"}, "error: Makefile:2: includes none.mk, which the repository does not hold, and make stops without it"},
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "ifdef X\ninclude none.mk\nendif\nV = 1\n"}, "1@4! [Makefile:2: includes none.mk, which the repository does not hold, and make stops without it, unless the conditional at Makefile:1 skips it]"},
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "V = 1\n-include none.mk\nnone.mk:\n\techo V = 2 > $@\n"}, "1@1! [Makefile:2 includes none.mk, which the repository does not hold, and make may make it from Makefile:3 and read it]"},
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "V = 1\n-include none.mk\n.DEFAULT:\n\techo V = 2 > $@\n"}, "1@1! [Makefile:2 includes none.mk, which the repository does not hold, and make may make it from the .DEFAULT rule at Makefile:3 and read it]"},
		{`{"variable":"V","includes":["none.mk"]}`, []string{"Makefile", "V = 1\nsinclude none.mk\n.DEFAULT: ; echo V = 2 > $@\n"}, "1@1! [Makefile:2 includes none.mk, which the repository does not hold, and make may make it from the .DEFAULT rule at Makefile:3 and read it]"},
		{`{"variable":"V"}`, []string{"Makefile", "V = 1\n-include none.mk\n"}, "1@1! [Makefile:2 includes none.mk, which the entry does not send: add none.mk to includes]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\n"}, "1@1"},
		{`{"variable":"V1","dialect":"bsd","includes":["deps.mk"]}`, []string{"Makefile", "V1 = 1\n.PATH: sub\n.-include \"deps.mk\"\n", "sub/deps.mk", "V1 = sub\n", ".depend", ""}, "1@1! [Makefile:3 includes deps.mk, which is not beside it, so bmake looks for it in the directories the rule at Makefile:2 adds]"},
		{`{"target":"t2","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t2:\n\t@echo one\n.-include \"inc.mk\"\n\techo after\n", ".depend", ""}, "@echo one@2"},
		{`{"target":"t3","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t2:\n\t@echo one\n.include \"inc.mk\"\n\techo after\n", "inc.mk", "t3:\n\techo three\n", ".depend", ""}, "echo three@2 | echo after@4"},
	})
}

// Each shell expands the variables make may give its environment, and a
// value may itself run a shell, whose environment holds the others; the
// environment is expanded once until a line changes what an expansion
// reads, so many such values read in time linear in their number
// (Prometheus's Makefile.common, the #59 verify-6 review, F8). Planted
// break: shellEnv expanding the environment it is expanding.
func TestShellEnvironmentExpandsOnce(t *testing.T) {
	read := func(n int) func() {
		var b strings.Builder
		b.WriteString("V = 1\n")
		for i := range n {
			fmt.Fprintf(&b, "V%d = $(shell echo %d)\n", i, i)
		}
		b.WriteString("S := $(shell true)\n")
		files := []wire.File{accepttest.File("Makefile", b.String())}
		return func() {
			done := make(chan wire.ExtractReply, 1)
			go func() { done <- spec{variable: "V", dialect: &gnu}.resolve(files, 1<<20) }()
			select {
			case r := <-done:
				if r.Error != nil || len(r.Values) == 0 {
					t.Errorf("%d: %+v", n, r)
				}
			case <-time.After(time.Minute):
				t.Fatalf("%d: still reading after a minute", n)
			}
		}
	}
	extracttest.WithinTime(t, 0, read(4000), read(1000))
}

// bmake's modifiers that assign, ::=, ::+=, ::!=, :_=V and :@V@...@,
// change a variable set before them wherever bmake expands them while it
// reads: a := (the #59 verify-7 probes b09, b50, b52, b48, b49), an .if
// (b11) or a rule line (b63). They make every value unknown. A :: inside
// a pattern is no assignment. Planted breaks: modifiers passing over
// assigns; assigns passing over the :: family; assigns passing over :@.
func TestBmakeModifiersThatAssign(t *testing.T) {
	const assigned = "the modifiers :%s at Makefile:%d set or remove a variable while bmake reads, whatever line set it before"
	holdRows(t, []row{
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX := ${V1::=5}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, ":=5", 2) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX := ${V1::+=5}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, ":+=5", 2) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX := ${V1::!=echo 9!}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, ":!=echo 9!", 2) + "]"},
		{`{"variable":"V2","dialect":"bsd"}`, []string{"Makefile", "V2 = 2\nX := ${V1:@V2@x@}\n", ".depend", ""}, "2@1! [" + fmt.Sprintf(assigned, "@V2@x@", 2) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:_=V1}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, "_=V1", 3) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\n.if ${V1::=6}\n.endif\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, ":=6", 2) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nt1: ${V1::=8}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(assigned, ":=8", 2) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX := ${V1:S/::/x/}\n", ".depend", ""}, "1@1"},
	})
}

// A shell modifier after one the kind does not know still runs, so the
// depend file bmake reads after it may be one it wrote (the #59 verify-7
// probes s1, s4, s7). Planted break: modifiers returning at the first
// unsafe modifier before it checks the rest for a shell.
func TestBmakeShellAfterAnUnknownModifier(t *testing.T) {
	const depend3 = "bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:%d, which may have written it"
	holdRows(t, []row{
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX = echo V1 = sh > .depend\nY := ${X:[1..-1]:sh}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(depend3, 3) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nX = echo V1 = sh > .depend\n.if ${X:[1..-1]:sh}\n.endif\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(depend3, 3) + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nY := ${X:[1]:!echo V1 = sh > .depend!}\n", ".depend", ""}, "1@1! [" + fmt.Sprintf(depend3, 2) + "]"},
	})
}

// Past the end of the reading, a line make may stop on does not stop the
// read: bmake reads on past every parse error, and GNU make 4.4.1 past a
// variable that refers to itself in a shell's environment, so a later
// line that sets a variable set before the end makes it not literal
// (the #59 verify-7 probes v1, g1 and g4, seeds 7676 case 1210 and 7575
// case 2420). A bound of errata's own past the end stops the read with an
// error, as the reader cannot read on to see a later line. Planted breaks:
// fail stopping the read past the end; limit reading on past the end.
func TestTheReadGoesOnPastAStop(t *testing.T) {
	double := strings.Repeat("A := $(A)$(A)\n", 21)
	const osEnd = "Makefile:2 changes .MAKE.OS, which bmake 20200710 allows and later releases stop on as read-only"
	holdRows(t, []row{
		{`{"variable":"V2","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "V2 = V2\n.MAKE.OS = x\n", ".depend", ".include \"inc.mk\"\n\techo dinc\nV2 += dep\n"}, "V2 dep@3! [" + osEnd + "]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\n.MAKE.OS = x\n\techo stray\nV1 = 2\n", ".depend", ""}, "2@4! [" + osEnd + "]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 0\nexport A = $(A)\nS := $(shell true)\nV1 = 1\n"}, "1@4! [" + fmt.Sprintf(gnuShellEnd, 3) + "]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 0\nS := $(shell true)\nA := x\n" + double + "V1 = 1\n"}, "error: expanding a value passes 1048576 bytes, the max_bytes of the entry's files"},
	})
}

// GNU make defines a name an export or unexport finds no variable of as
// simple and empty, unless the environment sets it, so a += to it may
// expand the text it appends at that line; after an undefine it does so
// for sure (the #59 verify-8 review, H1: probes h01, h02, h04, h09 to h11
// and seed 7575 case 1382, on GNU make 4.4.1). Planted breaks: appended
// passing over simpleUnlessEnv; exported defining an undefined name
// recursive.
func TestGNUAppendAfterAnExport(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport V2\nV2 += $(eval V1 = 2)\n"}, "1@1! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport V2 V3\nV3 += $(eval V1 = 4)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{`{"target":"t1"}`, []string{"Makefile", "V1 = 1\nunexport V2\nV2 += $(error stop)\nt1: a\n\techo hi\n"}, "a@4! [Makefile:3: make stops at $(error ...), if make expands it]"},
		{`{"target":"t1"}`, []string{"Makefile", "V1 = 1\nundefine V2\nexport V2\nV2 += $(error stop)\nt1: a\n"}, "error: Makefile:4: make stops at $(error ...)"},
		{`{"variable":"V4"}`, []string{"Makefile", "V1 = 1\nundefine V2\nexport V2\nV2 += $(V3)\nV3 = 2\nV4 := $(V2)\n"}, "@6! [as the environment or make's defaults set V3, which no file read sets]"},
		{`{"target":"t1"}`, []string{"Makefile", "V1 = 1\nundefine V2\nunexport V2\nV2 += $(V1)\nV1 = 2\nt1: $(V2)\n"}, "1@6"},
		{`{"target":"t1"}`, []string{"Makefile", "unexport V2\nV2+=$(if a,(b,c),d)$(.FEATURES)$( # c\nt1:\n"}, "error: the rules of t1 name no prerequisite, and Makefile:2: the reference $( # c is never closed, which make stops on, if make expands it"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport V2 = x\nV2 += $(error stop)\nt1: a\n"}, "1@1"},
		{`{"target":"t1"}`, []string{"Makefile", "V1 = 1\nundefine V2\nifdef X\nexport V2\nendif\nV2 += $(error stop)\nt1: a\n"}, "a@7! [Makefile:6: make stops at $(error ...), if make expands it]"},
	})
}

// bmake applies an indirect modifier, ${V:${M}}, as the modifiers M
// expands to, so one may set a variable or run a shell (the #59 verify-8
// review, H2: probes k01 to k03, k06 to k11, on 20200710, 20251111,
// 20260704 and 20261212). Planted break: modifiers passing over a
// reference outside :U and :D.
func TestBmakeIndirectModifiers(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nM = _=V1\nX := ${V2:${M}}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = a\nM = @V1@x@\nX := ${V2:${M}}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nM = :=5\nX := ${V1:${M}}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:3, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nM = _=V1\n.if ${V2:${M}}\n.endif\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:${:U_=V1}}\n", ".depend", ""}, "1@1! [the modifier :${:U_=V1} at Makefile:3, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nM = _=V1\nt1: ${V2:${M}}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nM = S/2/3/:_=V1\nX := ${V2:${M}}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nV3 = ${V2:${M}}\nM = _=V1\nt1: ${V3}\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:5, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "V1 = 1\nM = sh\nV2 = echo V1 = sh > inc.mk\nX := ${V2:${M}}\n.-include \"inc.mk\"\n", ".depend", ""}, "1@1! [the modifier :${M} at Makefile:4, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nM = tu\nX := ${V2:U${M}}\n", ".depend", ""}, "1@1"},
	})
}

// GNU make defines an export's name simple where no variable holds it, so
// a += to a variable set or undefined only inside a conditional make may
// skip may expand its text there and then (the #59 verify-9 review, J1:
// probes e11 and e13, GNU make 4.4.1). Planted break: exported passing
// over a variable mayBeUndefined calls possibly absent.
func TestGNUExportOfAMaybeAbsentName(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifdef VZ\nV2 = a\nendif\nexport V2\nV2 += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:6 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nV2 = a\nifndef VZ\nundefine V2\nendif\nexport V2\nV2 += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:7 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifdef VZ\nV2 := a\nendif\nunexport V2\nV2 += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:6 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nV2 = a\nexport V2\nV2 += $(eval V1 = 2)\nt1: a\n"}, "1@1"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifdef VZ\nV2 = a\nelse\nV2 = b\nendif\nexport V2\nV2 += $(eval V1 = 2)\nt1: a\n"}, "1@1"},
	})
}

// GNU make defines SHELL, CURDIR, MAKE_VERSION and the rest of gnuSimple
// as simple variables before it reads a file, so a += to one expands its
// text there and then, also after a ?= that keeps make's value and after
// a line inside a conditional make may skip (the #59 verify-9 review, J2:
// probes e18 to e26, e30, e33, e34; the fix-9 seat's f01, f02, f19).
// Planted breaks: appended passing over gnuSimple for a name no file set;
// defaulted not marking one.
func TestGNUAppendToAMakeDefinedName(t *testing.T) {
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nSHELL += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:2 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nCURDIR += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:2 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nMAKEFILES += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:2 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\n.VARIABLES += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:2 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nSHELL ?= x\nSHELL += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifdef VZ\nSHELL = a\nendif\nSHELL += $(eval V1 = 2)\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:5 can define any variable or rule]"},
		{`{"target":"t1"}`, []string{"Makefile", "V1 = 1\nMAKE_VERSION += $(error stop)\nt1: a\n"}, "a@3! [Makefile:2: make stops at $(error ...), if make expands it]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nMAKE += $(eval V1 = 2)\nt1: a\n"}, "1@1"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nCC ?= x\nCC += $(eval V1 = 2)\nt1: a\n"}, "1@1"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifdef VZ\nCC = a\nendif\nCC += $(eval V1 = 2)\nt1: a\n"}, "1@1"},
	})
}

// A shell make runs while it reads gets each exported variable expanded:
// one unexport names is not given it, and export with no names exports
// each variable whose name a shell takes (letters, digits and _, no digit
// first), even one ?= set, which unexport with no names leaves to the
// environment. Planted breaks (mutants of the round-10 run): modify taking
// unexport for export; identifier refusing 0, 9, a or A; exported setting
// exportAll for unexport.
func TestGNUExportsToTheShell(t *testing.T) {
	eval := "1@1! [$(eval ...) at Makefile:4 can define any variable or rule]"
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nunexport V2 = $(eval V1 = 2)\nX != true\nt1: a\n"}, "1@1"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport V2 = $(eval V1 = 2)\nX != true\nt1: a\n"}, "1@1! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\nV2 ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, eval},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nunexport\nV2 ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, "1@1"},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\nV0 ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, eval},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\nV9 ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, eval},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\na ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, eval},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\nA ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, eval},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nexport\n0V ?= $(eval V1 = 2)\nX != true\nt1: a\n"}, "1@1"},
	})
}

// ifeq takes (a,b) with an empty first argument and two strings between
// single quotes; a ; that the expanded prerequisites start with starts the
// recipe; a \ in a prerequisite as written is an escape; and prerequisites
// computed from what errata cannot see make a static pattern rule from a
// colon they start with, and stop make on two colons in a row. Planted
// breaks (mutants of the round-10 run): comparison refusing a comma first;
// quoted refusing '; expandedRecipe passing over a ; first; escaped
// passing over a known prerequisite; unknownStatic passing over a colon
// first, or taking :: for one colon.
func TestGNURuleAndConditionalEdges(t *testing.T) {
	cond := "2@3! [if the conditional at Makefile:2 reads this line]"
	holdRows(t, []row{
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifeq 'a' 'a'\nV1 = 2\nendif\n"}, cond},
		{`{"variable":"V1"}`, []string{"Makefile", "V1 = 1\nifeq (,$(V1))\nV1 = 2\nendif\n"}, cond},
		{`{"target":"t1"}`, []string{"Makefile", "S = ;echo hi\nt1:$(S)\n"}, "no value: the rules of t1 name no prerequisite"},
		{`{"target":"t1","recipe":"echo"}`, []string{"Makefile", "S = ;echo hi\nt1:$(S)\n"}, "echo hi@2"},
		{`{"target":"t1"}`, []string{"Makefile", "t1: a\\b\n"}, "a\\b@1! [as make reads a \\ in a prerequisite as an escape]"},
		{`{"variable":"V1"}`, []string{"Makefile", "C = :a\nt1:$(C)$(VZ)\nV1 = 2\n"}, "2@3! [the static pattern rule at Makefile:2 has a pattern computed from what errata cannot see, which make may stop on]"},
		{`{"variable":"V1"}`, []string{"Makefile", "t1: x::$(VZ)\nV1 = 2\n"}, "error: Makefile:1: a rule with more than two colons, which make stops on as multiple target patterns"},
	})
}
