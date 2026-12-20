package makefile

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// sent are the cells of spec's reply to the files given as name, text
// pairs, sent as they are.
func sent(t *testing.T, spec string, files ...string) string {
	t.Helper()
	var fs []wire.File
	for i := 0; i < len(files); i += 2 {
		fs = append(fs, accepttest.File(files[i], files[i+1]))
	}
	return strings.Join(cells(ext.Extract(t, spec, fs...)), " | ")
}

// bmake 20200710, run plainly, reads ${.MAKE.DEPENDFILE:T}, .depend unless
// a file sets it, once it has read the makefiles (main.c:1391), from the
// directory it runs in, as the review of #59 measured: a value or a
// prerequisite the depend file gives is make's. Without the depend file in
// the request, which make depend or mkdep writes and a repository seldom
// holds, the kind reads none, as bmake skips one that is not there (the
// owner's rule of 2026-12-19); every value is unknown when the variable is
// not literal, and when it names .., outside the repository. Planted
// breaks: read skipping readDepend; readDepend reading .depend whatever
// the variable says; readDepend taking the name whole rather than its
// last name; readDepend passing over a value that is not literal;
// readDepend keeping the makefiles' last rule open; readDepend reading ..
// as a file not sent.
func TestBSDReadsTheDependFile(t *testing.T) {
	v := `{"variable":"V","dialect":"bsd","includes":["deps.mk","sub/deps.mk"]}`
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{v, []string{"Makefile", "V = 1\n", ".depend", "V = 2\n"}, "2@1"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = deps.mk\nV = 1\n", ".depend", "V = 2\n", "deps.mk", "V = 3\n"}, "3@1"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = sub/deps.mk\nV = 1\n", ".depend", "", "deps.mk", "V = 4\n", "sub/deps.mk", "V = 5\n"}, "1@2! [bmake 20200710 reads the depend file sub/deps.mk names by its last name, and later releases by the path as written]"},
		{v, []string{"Makefile", "V = 1\n"}, "1@1"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = deps.mk\nV = 1\n", ".depend", "V = 2\n"}, "1@2"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = other.mk\nV = 1\n", ".depend", ""}, "1@2! [bmake reads other.mk, which the entry does not send, once it has read the makefiles: add other.mk to includes]"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = ..\nV = 1\n", ".depend", ""}, "1@2! [bmake reads the depend file once it has read the makefiles: the path \"..\" names a file outside the repository, which errata never reads]"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = ${D}\nV = 1\n", ".depend", ""}, "1@2! [bmake reads the file .MAKE.DEPENDFILE names once it has read the makefiles, and its value is not literal: as the environment or make's defaults set D, which no file read sets]"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE = a b\nV = 1\n", ".depend", ""}, "1@2! [bmake reads the file .MAKE.DEPENDFILE names once it has read the makefiles, and it names 2]"},
		{v, []string{"Makefile", ".MAKE.DEPENDFILE =\nV = 1\n"}, "1@2"},
		{v, []string{"Makefile", "V = 1\n", ".depend", "\techo x\n"}, "error: .depend:1: a line that starts with a tab where no rule is open, which make stops on"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: p1\n", ".depend", "t1: p9\n"}, "p1@1 | p9@1"},
		{`{"target":"t1","dialect":"bsd","recipe":"."}`, []string{"Makefile", "t1: p1\n", ".depend", "\techo x\n"}, "error: .depend:1: a line that starts with a tab where no rule is open, which make stops on"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: p1\n"}, "p1@1"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"src/Makefile", "t1: p1\n", "src/.depend", "t1: p8\n", ".depend", "t1: p7\n"}, "p1@1 | p8@1"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// GNU make and bmake set some variables themselves while they read, or
// once they have, whatever a file assigns (gnuSets, bsdSets, from their
// sources); a value of one, or one that refers to one, is not literal.
// undefine .DEFAULT_GOAL makes GNU make 4.4.1 read memory it freed, so it
// stops the read, or inside a conditional makes every value unknown.
// Values measured in the review of #59. Planted breaks: set passing over
// the dialect's list; gnuSets without .DEFAULT_GOAL; bsdSets without
// .PARSEFILE; bsdSets without .MAKE.LEVEL.ENV, which bmake 20200710 keeps
// at MAKELEVEL whatever a file assigns; assign reading undefine .DEFAULT_GOAL as any undefine.
func TestVariablesMakeSetsItself(t *testing.T) {
	g := func(variable string) string { return `{"variable":"` + variable + `","includes":["inc.mk"]}` }
	b := func(variable string) string {
		return `{"variable":"` + variable + `","dialect":"bsd","includes":["inc.mk"]}`
	}
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{g("V1"), []string{"Makefile", ".DEFAULT_GOAL :=\nt1: p1\nV1 := $(.DEFAULT_GOAL)\n"}, "@3! [make sets .DEFAULT_GOAL itself as it reads, whatever the files assign]"},
		{g(".DEFAULT_GOAL"), []string{"Makefile", ".DEFAULT_GOAL :=\nt1: p1\n"}, "@1! [make sets .DEFAULT_GOAL itself as it reads, whatever the files assign]"},
		{g("MAKEFILE_LIST"), []string{"Makefile", "MAKEFILE_LIST := x\ninclude inc.mk\n", "inc.mk", ""}, "x@1! [make sets MAKEFILE_LIST itself as it reads, whatever the files assign]"},
		{g("V1"), []string{"Makefile", ".VARIABLES := x\nV1 := $(.VARIABLES)\n"}, "x@2! [make sets .VARIABLES itself as it reads, whatever the files assign]"},
		{g("V1"), []string{"Makefile", ".SHELLSTATUS = 5\nV1 := $(.SHELLSTATUS)\n"}, "5@2! [make sets .SHELLSTATUS itself as it reads, whatever the files assign]"},
		{g("GNUMAKEFLAGS"), []string{"Makefile", "GNUMAKEFLAGS = -k\n"}, "-k@1! [make sets GNUMAKEFLAGS itself as it reads, whatever the files assign]"},
		{g("V1"), []string{"Makefile", "V1 = 1\nundefine .DEFAULT_GOAL\nt1:\n"}, "error: Makefile:2: undefine .DEFAULT_GOAL, after which GNU make 4.4.1 reads memory it freed when it reads a rule: it crashes or names another goal"},
		{g("V1"), []string{"Makefile", "V1 = 1\nifdef X\nundefine .DEFAULT_GOAL\nendif\nV2 = 2\n"}, "1@1"},
		{g("V2"), []string{"Makefile", "V1 = 1\nifdef X\nundefine .DEFAULT_GOAL\nendif\nV2 = 2\n"}, "2@5! [Makefile:3: undefine .DEFAULT_GOAL, after which GNU make 4.4.1 reads memory it freed when it reads a rule: it crashes or names another goal, unless the conditional at Makefile:2 skips it]"},
		{g("V1"), []string{"Makefile", "V1 = 1\nundefine MAKEFILE_LIST\n"}, "1@1"},
		{g("MAKEFILE_LIST"), []string{"Makefile", "undefine MAKEFILE_LIST\n"}, "@1! [make sets MAKEFILE_LIST itself as it reads, whatever the files assign]"},
		{b("X"), []string{"Makefile", ".PARSEFILE = x\n.include \"inc.mk\"\nX := ${.PARSEFILE}\n", "inc.mk", "", ".depend", ""}, "x@3! [make sets .PARSEFILE itself as it reads, whatever the files assign]"},
		{b(".PARSEDIR"), []string{"Makefile", ".PARSEDIR = x\n", ".depend", ""}, "x@1! [make sets .PARSEDIR itself as it reads, whatever the files assign]"},
		{b(".INCLUDEDFROMFILE"), []string{"Makefile", ".INCLUDEDFROMFILE = x\n", ".depend", ""}, "x@1! [make sets .INCLUDEDFROMFILE itself as it reads, whatever the files assign]"},
		{b(".MAKE.MAKEFILES"), []string{"Makefile", ".MAKE.MAKEFILES = x\n", ".depend", ""}, "x@1! [make sets .MAKE.MAKEFILES itself as it reads, whatever the files assign]"},
		{b("Y"), []string{"Makefile", ".ALLTARGETS = x\nt1: p1\nY := ${.ALLTARGETS}\n", ".depend", ""}, "x@3! [make sets .ALLTARGETS itself as it reads, whatever the files assign]"},
		{b(".DEFAULT_GOAL"), []string{"Makefile", ".DEFAULT_GOAL = x\n", ".depend", ""}, "x@1"},
		{b(".MAKE.LEVEL.ENV"), []string{"Makefile", ".MAKE.LEVEL.ENV = x\n", ".depend", ""}, "error: no file read sets .MAKE.LEVEL.ENV, and Makefile:1 changes .MAKE.LEVEL.ENV, which bmake 20200710 allows and later releases stop on as read-only"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// What bmake 20200710's corpus (testdata/bmake.json) and a hand pass in a
// pod showed it does otherwise than GNU make: a target with both : and !
// rules stops it; a .if that refers to a variable which may not be defined
// stops it, unless :U gives one; after .undef the environment's value
// shows; += adds a blank even to an empty value or an empty addition; the
// attribute sources and .WAIT name no source; a target keeps its first
// script; a continued recipe line is joined; a $ a source's expansion
// leaves is expanded again. Planted breaks: bsdOperator passing ! over;
// bsdCondition passing an undefined variable; lookup reading an undefined
// variable under bsd as empty; appended adding no blank under bsd;
// bsdRule keeping .PHONY as a source; recipe keeping the last script under
// bsd; bsdLine leaving a recipe line uncollapsed; bsdRule taking a source
// with a $ as literal; bsdUndef removing the name unexpanded; bsdUndef
// passing a name not literal; bsdUndef passing a line of two names;
// setValue taking ?= after .undef as literal under bsd, where bmake keeps
// the environment's value. bmake
// expands an .undef's name, and 20200710 removes the first word alone
// where 20261212 removes each (the second review of #59, in a pod).
func TestBmakeReadsOtherwise(t *testing.T) {
	v := func(variable string) string { return `{"variable":"` + variable + `","dialect":"bsd"}` }
	tg := `{"target":"t1","dialect":"bsd"}`
	rc := `{"target":"t1","dialect":"bsd","recipe":"."}`
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{v("V"), []string{"Makefile", "t1! p1\nt1: p2\nV = 1\n", ".depend", ""}, "error: Makefile:2: t1 has both : and ! rules, which make stops on"},
		{v("V"), []string{"Makefile", ".if ${X} == a\nV = 1\n.endif\nV = 2\n", ".depend", ""}, "2@4! [the condition at Makefile:1 refers to X, which may not be defined there, and bmake stops on that]"},
		{v("V"), []string{"Makefile", ".if ${X:U} == a\nV = 1\n.endif\nV = 2\n", ".depend", ""}, "2@4"},
		{v("W"), []string{"Makefile", "V = a\n.undef V\nW := ${V}\n", ".depend", ""}, "@3! [as the environment may set V, which bmake reads once .undef removes it]"},
		{v("V"), []string{"Makefile", "V =\nV += x\n", ".depend", ""}, " x@2"},
		{v("V4"), []string{"Makefile", "V4 = 1\n.undef V4\nV4 ?= dq\n", ".depend", ""}, "dq@3! [unless the environment or make's defaults set V4, which ?= keeps]"},
		{v("V"), []string{"Makefile", "V = a\nV +=\n", ".depend", ""}, "a @2"},
		{tg, []string{"Makefile", "t1: .PHONY p1 .WAIT p2\n", ".depend", ""}, "p1@1 | p2@1"},
		{rc, []string{"Makefile", "t1: p1\n\techo first\nt1: p2\n\techo second\n", ".depend", ""}, "echo first@2"},
		{rc, []string{"Makefile", "t1: p1\n\techo a \\\n\tb\n", ".depend", ""}, "echo a  b@2"},
		{tg, []string{"Makefile", "V = $$z\nt1: ${V}\n", ".depend", ""}, "$z@2! [as bmake expands the $ a source's expansion leaves again]"},
		{v("V1"), []string{"Makefile", "N = V1\nV1 = 1\n.undef ${N}\n", ".depend", ""}, "no value: the undefine at Makefile:3 removes V1"},
		{v("V1"), []string{"Makefile", "V1 = 1\n.undef ${N}\n", ".depend", ""}, "1@1! [Makefile:2 undefines a variable whose name expands as the environment or make's defaults set N, which no file read sets]"},
		{v("V1"), []string{"Makefile", "N = A B\nV1 = 1\n.undef ${N}\n", ".depend", ""}, "1@2! [Makefile:3 undefines a variable whose name expands to \"A B\"]"},
		{v("V2"), []string{"Makefile", "V1 = 1\nV2 = 2\n.undef V1 V2\n", ".depend", ""}, "2@2! [Makefile:3 undefines 2 names: bmake 20200710 removes the first alone, and later releases each]"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// The rest of a BSD rule line: a ; starts the recipe, a line with no
// operator is no rule, and computed targets errata cannot see leave a tab
// line after them unknown, as bmake 20200710 read each in a pod.
func TestBSDRuleLines(t *testing.T) {
	rc := `{"target":"t1","dialect":"bsd","recipe":"."}`
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{rc, []string{"Makefile", "t1: p1 ; echo x\n", ".depend", ""}, "echo x@1"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nfoo\n", ".depend", ""}, "error: Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "${X}: p1\n\tV = 2\nV = 1\n", ".depend", ""}, "1@3! [the targets of the rule at Makefile:1 are computed as the environment or make's defaults set X, which no file read sets]"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}
