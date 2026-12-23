package makefile

import "testing"

// What the releases of bmake the bsd dialect is checked against read
// otherwise, each row run in a pod against Debian 13's 20200710, 20260704
// and 20261212 (the verify-2 review of #59, N4 to N7, and a sweep of bmake
// 20261212's ChangeLog back to 20200710): a value they all read the same
// stays literal, and a line one stops on and another reads past makes
// every value unknown. Planted breaks: modified looking up no variable;
// scriptsAppended marking nothing; readDepend reading a path whole;
// readDepend reading nothing for an empty name; bsdAssign passing over
// bsdReadOnly; bsdUndef passing over bsdReadOnly; bsdSets without .SHELL;
// misspelled matching no directive; trailing passing text; loopNames
// passing a $; conditionSyntax passing a single &; escapedSemicolon
// passing \;; sourceShapes passing an assignment; globbed passing braces or an archive;
// modifiers passing an unknown modifier; the .info with no message read
// on; bsdCondition expanding nothing; modified taking every modifier as
// :U; bsdMakeflags passing .READONLY and .POSIX. A name with :sh in it,
// which bmake 20200710 read as a shell assignment, the kind reads as a
// rule whose source has an =, as the last row shows.
func TestBmakeReleasesDiffer(t *testing.T) {
	v := func(variable string) string { return `{"variable":"` + variable + `","dialect":"bsd"}` }
	tg := `{"target":"t1","dialect":"bsd"}`
	rc := `{"target":"t1","dialect":"bsd","recipe":"."}`
	dep := func(files ...string) []string { return append(files, ".depend", "") }
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		// N4: a variable that refers to itself, expanded as bmake reads.
		{tg, dep("Makefile", "V1 = ${V1:U}x\nt1: p1\nt4: ${V1}\n"), "error: Makefile:3: the variable V1 refers to itself, which make stops on"},
		{tg, []string{"Makefile", "t1: p1\n", ".depend", "V1 = ${V1:U}x\nt4: ${V1}\n"}, "error: .depend:2: the variable V1 refers to itself, which make stops on"},
		{tg, dep("Makefile", "V1 = ${V1:Q}x\nW := ${V1}\nt1: p1\n"), "p1@3! [Makefile:2: the variable V1 refers to itself, which make stops on, if make expands it]"},
		{v("V2"), dep("Makefile", "V1 = ${V1:U}x\nV2 = 1\n"), "1@2"},
		{v("V"), dep("Makefile", "V1 = ${V1}x\n.if ${V1} == a\n.endif\nV = 1\n"), "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		// N5: a script the depend file gives the makefiles' last rule.
		{rc, []string{"Makefile", "t1:\n\techo a\n", ".depend", "t1:\n\techo b\n"}, "echo a@2! [as bmake 20200710 appends the script the depend file gives t1 at .depend:1, and later releases ignore it]"},
		{rc, []string{"Makefile", "t1:\n\techo a\nV = 1\n", ".depend", "t1:\n\techo b\n"}, "echo a@2"},
		{rc, []string{"Makefile", "t1:\n\techo a\n", ".depend", "t1: p9\n"}, "echo a@2"},
		// N6: read-only names, .SHELL and .SUFFIXES.
		{v("V"), dep("Makefile", ".MAKE.OS = x\nV = 1\n"), "1@2! [Makefile:1 changes .MAKE.OS, which bmake 20200710 allows and later releases stop on as read-only]"},
		{v("V"), dep("Makefile", ".MAKE.OS += x\nV = 1\n"), "1@2! [Makefile:1 changes .MAKE.OS, which bmake 20200710 allows and later releases stop on as read-only]"},
		{v("V"), dep("Makefile", ".undef .MAKE.VERSION\nV = 1\n"), "1@2! [Makefile:1 changes .MAKE.VERSION, which bmake 20200710 allows and later releases stop on as read-only]"},
		{v(".SHELL"), dep("Makefile", ".SHELL = /bin/x\n"), "/bin/x@1! [make sets .SHELL itself as it reads, whatever the files assign]"},
		{v(".SUFFIXES"), dep("Makefile", ".SUFFIXES = x\n"), "x@1! [make sets .SUFFIXES itself as it reads, whatever the files assign]"},
		{v("V"), dep("Makefile", ".READONLY: V\nV = 1\n"), "1@2! [Makefile:1 is a .READONLY rule, which later releases of bmake read as making variables read-only or not, and bmake 20200710 as a target]"},
		// The ChangeLog's other differences.
		{v("V"), dep("Makefile", "X = 1\n.undefX\nV = 1\n"), "1@3! [the directive .undefX at Makefile:2, which bmake 20200710 reads as .undef and releases since 20201212 stop on]"},
		{v("W"), dep("Makefile", ".if 1\nV = 1\n.endif FOO\nW = 2\n"), "2@4! [text after .endif at Makefile:3, which releases since 20201220 stop on]"},
		{v("V"), dep("Makefile", ".for $$x in a\nW = 1\n.endfor\nV = 1\n"), "1@4! [the .for variable $$x at Makefile:1, which releases since 20230509 stop on]"},
		{v("V"), dep("Makefile", ".if 1 & 1\nW = 1\n.endif\nV = 1\n"), "1@4! [the condition at Makefile:1, whose & or | or quotes releases since 20240706 read otherwise or stop on]"},
		{tg, dep("Makefile", "t1: a\\;b\n"), "error: no rule read names t1, and a \\; in the rule at Makefile:1, which releases before 20260609 keep in a source and later ones take as the start of the script"},
		{tg, dep("Makefile", "t1: a CFLAGS=-O2 b\n"), "error: the rules of t1 name no prerequisite, and the source CFLAGS=-O2 at Makefile:1, which releases since 20220126 read as an assignment to a variable of the target's own"},
		{tg, dep("Makefile", "t1: {a,{b,c}}.o\n"), "{a,{b,c}}.o@1! [as bmake expands the wildcard, braces or archive member in it]"},
		{tg, dep("Makefile", "t1: lib(a.o b.o) c\n"), "lib(a.o@1! [as bmake expands the wildcard, braces or archive member in it] | b.o)@1! [as bmake expands the wildcard, braces or archive member in it] | c@1"},
		{v("V"), dep("Makefile", "X = a\nY := ${X:Z}\nV = 1\n"), "1@3! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{v("V"), dep("Makefile", "X = a\nY := ${X:M[[}\nV = 1\n"), "1@3! [the modifier :M[[ at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{v("V"), dep("Makefile", ".info\nV = 1\n"), "error: Makefile:1: a .info with no message, which make stops on"},
		{v("V"), dep("Makefile", ".POSIX:\nV = 1\n"), "1@2! [Makefile:1 is a .POSIX rule, after which releases since 20220326 read posix.mk from the system's directories]"},
		{v("V"), dep("Makefile", "A:shoe= echo v\nV = 1\n"), "1@2! [Makefile:1 sets a variable whose name or operator errata does not read as bmake does]"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// Which rule a line that starts with a tab joins, as every release of
// bmake reads it (the #59 verify-3 review, F1): an assignment closes the
// open rule, a tab line with none open stops make, an include neither
// closes it nor restores the one before it, and a directive needs its . in
// the first column. Each row was run against 20200710, 20251111, 20260704
// and 20261212 in a pod. Planted breaks: bsdTabLine reading a tab line
// with no rule open as an assignment; includePath restoring the context
// under bsd; bsdLine trimming the blanks before a directive; bsdTabLine
// keeping a comment line; bsdSysVInclude taking a line after blanks;
// dependencyColon refusing any colon; bsdComment passing a [#, or two
// backslashes before a #; bsdRule keeping the comment of a script after a
// ;; bsdIncludeName searching no further than beside the including file.
func TestBmakeOpenRule(t *testing.T) {
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n.include \"inc.mk\"\n\techo b\n", ".depend", "", "inc.mk", "V = 1\n"}, "error: Makefile:4: a line that starts with a tab where no rule is open, which make stops on"},
		{`{"target":"t2","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n.include \"inc.mk\"\n\techo b\n", ".depend", "", "inc.mk", "t2: x\n"}, "echo b@4"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "\tV = 1\nall:\n", ".depend", ""}, "error: Makefile:1: a line that starts with a tab where no rule is open, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "t1:\n\techo a\nX = 1\n\tV = 2\n", ".depend", ""}, "error: Makefile:4: a line that starts with a tab where no rule is open, which make stops on"},
		{`{"variable":"V","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "V = 1\n .include \"inc.mk\"\n", ".depend", "", "inc.mk", "V = 2\n"}, "error: Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", "V = 1\n .undef V\nW = 2\n", ".depend", ""}, "error: Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n .include \"inc.mk\"\n", ".depend", "", "inc.mk", "V = 2\n"}, "error: Makefile:3: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", ".include \"inc.mk\"\n\techo b\n", ".depend", "", "inc.mk", "t1:\n\techo a"}, "echo a@2 | echo b@2"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", ".include \"inc.mk\"\n", ".depend", "t1:\n\techo b\n", "inc.mk", "t1:\n\techo a\n"}, "echo a@2! [as bmake 20200710 appends the script the depend file gives t1 at .depend:1, and later releases ignore it]"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1:\n\techo a\n.SYSPATH: /nonexistent\n", ".depend", ""}, "echo a@2"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", ".SYSPATH: /nonexistent\nt1:\n\techo a\n", ".depend", ""}, "echo a@3! [Makefile:1 is a .SYSPATH rule, which releases since 2023 read as the system's include path, and bmake 20200710 as a target]"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1:\n\techo a\n\t# c\n\techo b\n", ".depend", ""}, "echo a@2 | echo b@4"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "\t# c\nV = 1\n", ".depend", ""}, "1@2"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "export V = 1\nall:\n", ".depend", ""}, "error: no file read sets V, so its value is the environment's or make's own default, which errata cannot see"},
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1:\n\techo a\nexport V = 1\n\techo b\n", ".depend", ""}, "echo a@2 | echo b@4"},
		{`{"variable":"V","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "V = 1\n include inc.mk\n", ".depend", "", "inc.mk", "V = 2\n"}, "error: Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"variable":"V","dialect":"bsd","includes":["a:b"]}`, []string{"Makefile", "V = 1\ninclude a:b\n", ".depend", "", "a:b", "V = 2\n"}, "2@1"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = a[#b\n", ".depend", ""}, "a[@1! [the # at Makefile:1, which bmake reads otherwise than errata, as a comment or not or with other backslashes before it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = a\\\\#b\n", ".depend", ""}, "a\\@1! [the # at Makefile:1, which bmake reads otherwise than errata, as a comment or not or with other backslashes before it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = a\\\\\\#b\n", ".depend", ""}, "a\\#b@1! [the # at Makefile:1, which bmake reads otherwise than errata, as a comment or not or with other backslashes before it]"},
		{`{"variable":"U","dialect":"bsd"}`, []string{"Makefile", "X = x\nV = ${X:S/x#/y/}\nW := ${V}\nU = 1\n", ".depend", ""}, "1@4! [the # at Makefile:2, which bmake reads otherwise than errata, as a comment or not or with other backslashes before it]"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n.include \"inc.mk\"\n\techo b\n", ".depend", "", "inc.mk", ".if 1\n.endif\n"}, "echo a@2 | echo b@4"},
		{`{"target":"t2","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n.include \"inc.mk\"\n\techo c\n", ".depend", "", "inc.mk", "t2:\n\techo b\n"}, "echo b@2 | echo c@4"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", "t1:\n\techo a\n.include \"inc.mk\"\n", ".depend", "", "inc.mk", "\techo b\n"}, "echo a@2 | echo b@1"},
		{`{"target":"t1","recipe":".","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", ".include \"inc.mk\"\n", ".depend", "\techo b\n", "inc.mk", "t1:\n\techo a\n"}, "error: .depend:1: a line that starts with a tab where no rule is open, which make stops on"},
		// The #59 verify-4 review: the script after a ; loses its comment, and
		// an include not beside a file in another directory, where bmake reads
		// obj/b.mk when there is one (run against the four releases).
		{`{"target":"t1","recipe":".","dialect":"bsd"}`, []string{"Makefile", "t1: ; echo a # c\n", ".depend", ""}, "echo a@1"},
		{`{"variable":"V","dialect":"bsd","includes":["sub/a.mk","b.mk"]}`, []string{"Makefile", ".include \"sub/a.mk\"\n", ".depend", "", "sub/a.mk", ".include \"b.mk\"\n", "b.mk", "V = top\n"}, "top@1! [sub/a.mk:1 includes b.mk, which is not beside it, so bmake looks for it in the directory it runs in, an obj directory when there is one]"},
		{`{"variable":"V","dialect":"bsd","includes":["inc.mk"]}`, []string{"Makefile", ".include \"inc.mk\"\n", ".depend", "", "inc.mk", "V = top\n"}, "top@1"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// What bmake expands as it reads, beyond the lines of a rule and the
// values of := (the #59 verify-3 review, F2): the list of a .for, the
// arguments of .export, .export-env, .info and .warning, the argument of
// .ifdef and .ifmake, the variable empty() names with its modifiers, a
// modifier with a reference in it, and what a shell for != exports. Each
// row was run against the four releases in a pod; a form of condition
// outside the grammar condForms holds every release to makes every value
// unknown. Planted breaks: bsdDirective not expanding an .info; bsdExport
// not expanding its list; bsdExport expanding the list of .export-all;
// bsdUnexport passing .unexport-env x; bsdFor not expanding its list;
// bsdFor passing a list it cannot count; bsdCondition not expanding
// empty(); condForms passing <; plainCondition passing a reference;
// safeModifier passing a modifier with a reference; exportable keeping a
// bsd shell to identifiers. The verify-4 rows: local giving no bsd
// local; bsdSpecial passing .MAKE.SAVE_DOLLARS; argument passing a blank;
// word taking a leading -; assigned marking no := unresolved, as bmake
// keeps a reference to a variable not yet set and expands it again where
// it uses the value. The verify-5 rows, run against the four releases in
// a pod (k01, k07): what bmake kept is the reference inside the values the
// := expanded, here V3's, so the kind expands none of it. Planted break:
// lookup expanding a variable a := left unresolved. Then a line with an =
// but no operator, V1 + = a, which every release stops on (seed 9191 of
// the fix-5 seat, cases 56 and others); planted break: noColon taking an =
// for an operator under bsd.
func TestBmakeExpandsAsItReads(t *testing.T) {
	for _, c := range []struct {
		spec  string
		files []string
		want  string
	}{
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.for x in ${V1}\n.endfor\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.export ${V1}\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.info ${V1}\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.warning ${V1}\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.unexport ${V1}\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "X = a\n.info ${X:Z}\nV = 1\n", ".depend", ""}, "1@3! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "X = a\n.export ${X:Z}\nV = 1\n", ".depend", ""}, "1@3! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: ${X\n", ".depend", ""}, "${X@1! [an unterminated reference]"},
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", "V := ${X\nW = 1\n", ".depend", ""}, "1@2! [the reference ${X at Makefile:1, never closed, which bmake 20200710 reads on past where later releases may stop]"},
		{`{"variable":"W","dialect":"bsd"}`, []string{"Makefile", "V = ${X\nW = 1\n", ".depend", ""}, "1@2"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.if empty(V1)\n.endif\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.if empty(V1:Mx)\n.endif\nV = 1\n", ".depend", ""}, "1@4! [Makefile:2: the variable V1 refers to itself, which make stops on, if make expands it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.ifdef ${V1}\n.endif\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.ifmake ${V1}\n.endif\nV = 1\n", ".depend", ""}, "error: Makefile:2: the variable V1 refers to itself, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "X = a\n.for x in ${X:Z}\n.endfor\nV = 1\n", ".depend", ""}, "1@4! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "X = a\n.if empty(X:Z)\n.endif\nV = 1\n", ".depend", ""}, "1@4! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".for x a b\n.endfor\nV = 1\n", ".depend", ""}, "error: Makefile:1: a .for with no variable or no in, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".for in a\n.endfor\nV = 1\n", ".depend", ""}, "error: Makefile:1: a .for with no variable or no in, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".for a b in 1 2 3\n.endfor\nV = 1\n", ".depend", ""}, "error: Makefile:1: a .for of 2 variables over 3 words, which make stops on"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".for a b in 1 2 3 4\n.endfor\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".unexport-env x\nV = 1\n", ".depend", ""}, "1@2! [the .unexport-env with an argument at Makefile:1, which bmake 20200710 ignores and later releases stop on]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".ifdef A B\n.endif\nV = 1\n", ".depend", ""}, "1@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".ifdef A && !B\n.endif\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".ifmake t1 || (t2)\n.endif\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".ifdef ${X:Ua}\n.endif\nV = 1\n", ".depend", ""}, "1@3! [the condition at Makefile:1 holds a reference, which releases of bmake read otherwise after a .ifdef or .ifmake]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if ${X:Ua} < b\n.endif\nV = 1\n", ".depend", ""}, "1@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if a == ${X:Ua}\n.endif\nV = 1\n", ".depend", ""}, "1@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if ${X:Ua} == \"a\" && (defined(Y) || !empty(Z))\n.endif\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if ${X:Ua} == a b\n.endif\nV = 1\n", ".depend", ""}, "1@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if empty(X:U)\n.endif\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.export-env V1\nV = 1\n", ".depend", ""}, "1@3! [Makefile:2: the variable V1 refers to itself, which make stops on, if make expands it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nV1 = ${V1}x\n.export V1\nW != echo hi\n", ".depend", ""}, "1@1! [bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:4, which may have written it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nV1 = ${V1}x\n.export\nW != echo hi\n", ".depend", ""}, "1@1! [bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:4, which may have written it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nV1 = ${V1}x\n.export-all\nW != echo hi\n", ".depend", ""}, "1@1! [bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:4, which may have written it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.export-all ${V1}\nV = 1\n", ".depend", ""}, "1@3! [the .export-all at Makefile:2, whose list bmake 20200710 expands and later releases ignore]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nV1 = ${V1}x\n.export-literal V1\nW != echo hi\n", ".depend", ""}, "1@1! [bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:4, which may have written it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 = ${V1}x\n.MAKE.EXPORTED = V1\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"U","dialect":"bsd"}`, []string{"Makefile", "X = a\nV = ${X:Z${Y}}\nW := ${V}\nU = 1\n", ".depend", ""}, "1@4! [the modifier :Z${Y} at Makefile:3, which may expand to any modifier, one that sets or removes a variable among them]"},
		{`{"variable":"U","dialect":"bsd"}`, []string{"Makefile", "X = a\nY = [[\nW := ${X:M${Y}}\nU = 1\n", ".depend", ""}, "1@4! [the modifier :M${Y} at Makefile:3, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"variable":"U","dialect":"bsd"}`, []string{"Makefile", "X = a\nW := ${X:U${Y:Z}}\nU = 1\n", ".depend", ""}, "1@3! [the modifier :Z at Makefile:2, which releases since 20201101 may stop on where bmake 20200710 reads on]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".for a b in \"1 2\" 3\n.endfor\nV = 1\n", ".depend", ""}, "1@3! [the .for at Makefile:1 gives 2 variables a list errata cannot count]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V = 1\nA.B = ${A.B}x\n.export A.B\nW != echo hi\nU = 2\n", ".depend", ""}, "1@1! [bmake, once it has read the makefiles, reads .depend after make ran a shell or wrote a file at Makefile:4, which may have written it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".MAKE.EXPORTED != echo V1\nV = 1\n", ".depend", ""}, "1@2! [Makefile:1 sets .MAKE.EXPORTED, the variables bmake exports, to names computed to \"echo V1\"]"},
		// The #59 verify-4 review: bmake's local variables, .MAKE.SAVE_DOLLARS,
		// and function arguments and words every release stops on, each row
		// run against the four releases in a pod; then a := that kept a
		// reference, minimised from a generated case where 20200710 reads on
		// and the later releases stop, and its control, which were not.
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V := a$@b\n", ".depend", ""}, "ab@1! [as bmake expands its local variable @ for each target]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V := $<z\n", ".depend", ""}, "z@1! [as bmake expands its local variable < for each target]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V := $(@F)y\n", ".depend", ""}, "y@1! [as bmake expands its local variable @F for each target]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V := $^e\n", ".depend", ""}, "e@1! [as the environment or make's defaults set ^, which no file read sets]"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: a$@b\n", ".depend", ""}, "ab@1! [as bmake expands its local variable @ for each target]"},
		{`{"target":"t1","dialect":"bsd"}`, []string{"Makefile", "t1: ${.TARGET}.o\n", ".depend", ""}, ".o@1! [as bmake expands its local variable .TARGET for each target]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V := $$$$x\n", ".depend", ""}, "$x@1"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".MAKE.SAVE_DOLLARS = yes\nV := $$$$x\n", ".depend", ""}, "$x@2! [Makefile:1 sets .MAKE.SAVE_DOLLARS, which decides whether := keeps a $$, and errata reads := as bmake does by default]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if exists(a b)\n.endif\nV = 2\n", ".depend", ""}, "2@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if defined( V1 )\n.endif\nV = 2\n", ".depend", ""}, "2@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if -a\n.endif\nV = 2\n", ".depend", ""}, "2@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".ifmake -x\n.endif\nV = 2\n", ".depend", ""}, "2@3! [the condition at Makefile:1, a form errata does not read as every release of bmake does]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 := ${V3:H}\nV3 = ${V3}a\nt4: ${V1}\nV = 1\n", ".depend", ""}, "1@4! [V1, which the := at Makefile:1 left with a reference no line had set, is expanded at Makefile:3, and bmake expands what it kept there]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V2 = ${V3}\nV1 := ${V2}\nV2 = x\nV3 = ${V3}a\nt4: ${V1}\nV = 1\n", ".depend", ""}, "1@6! [V1, which the := at Makefile:2 left with a reference no line had set, is expanded at Makefile:5, and bmake expands what it kept there]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V2 = ${V3}\nV1 := ${V2}\nV2 = x\nV3 = ${V3}a\n.if ${V1} == x\n.endif\nV = 1\n", ".depend", ""}, "1@7! [V1, which the := at Makefile:2 left with a reference no line had set, is expanded at Makefile:5, and bmake expands what it kept there]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V2 = ${V3}\nV1 := ${V2}\nV = 1\n", ".depend", ""}, "1@3"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V1 + = a\nV = 1\n", ".depend", ""}, "error: Makefile:1: a line that is no rule, assignment or directive, which make stops on as a missing separator"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", ".if 0\nV1 + = a\n.endif\nV = 1\n", ".depend", ""}, "1@4! [Makefile:2: a line that is no rule, assignment or directive, which make stops on as a missing separator, unless the conditional at Makefile:1 skips it]"},
		{`{"variable":"V","dialect":"bsd"}`, []string{"Makefile", "V3 = a\nV1 := ${V3}\nV3 = ${V3}a\nt4: ${V1}\nV = 1\n", ".depend", ""}, "1@5"},
	} {
		if got := sent(t, c.spec, c.files...); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.files, got, c.want)
		}
	}
}

// Which conditional an .endif, .endfor, .else or .elif closes or turns,
// as every release of bmake reads it (the #59 verify-4 review): bmake reads
// a .for's body to its .endfor before it reads a line of it, so an .endif
// or an .else where the innermost is a .for, or an .endfor where it is a
// .if, stops make. Each row but the last was run against 20200710,
// 20251111, 20260704 and 20261212 in a pod; each stops on all four. Such a
// line closes nothing, as bmake passes over it in a branch it skips, so a
// conditional it would close stays open to the end of the file. Planted
// break: bsdClose passing the other kind; bsdConditional turning a .for.
func TestBmakeClosesWhatItOpened(t *testing.T) {
	v := `{"variable":"V","dialect":"bsd"}`
	for _, c := range []struct {
		makefile string
		want     string
	}{
		{".for x in a\n.endif\nV = 1\n", "error: Makefile: the conditional opened at Makefile:1 has no endif, which make stops on"},
		{".if 1\n.endfor\nV = 1\n", "error: Makefile: the conditional opened at Makefile:1 has no endif, which make stops on"},
		{".for x in a\n.else\n.endfor\nV = 1\n", "1@4! [Makefile:2: a .else with no .if open, which make stops on, unless the conditional at Makefile:1 skips it]"},
		{".for x in a\n.elif 1\n.endfor\nV = 1\n", "1@4! [Makefile:2: a .elif with no .if open, which make stops on, unless the conditional at Makefile:1 skips it]"},
		{".if 1\n.for x in a\n.endif\n.endfor\nV = 1\n", "error: Makefile: the conditional opened at Makefile:1 has no endif, which make stops on"},
		{".for x in a\n.if 1\n.endfor\n.endif\nV = 1\n", "error: Makefile: the conditional opened at Makefile:1 has no endif, which make stops on"},
		{".if 1\n.for x in a\n.endfor\n.else\n.endif\nV = 1\n", "1@6"},
	} {
		if got := sent(t, v, "Makefile", c.makefile, ".depend", ""); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.makefile, got, c.want)
		}
	}
}

// bmake parses a reference's modifiers in place, so a } or ) in the body
// of :S, :C, :!...!, :[...] or the first branch of :?, after a \, or
// nested in a pattern of :M or :N, is text, and the reference runs on to
// a later bracket, through what follows (the #59 verify-9 review, J3:
// probes m05 to m11, m14, m15, m17 to m19, on 20200710, 20251111,
// 20260704 and 20261212; the fix-9 seat's n01 to n22). Planted breaks:
// modified passing over runsPast; each arm of openBody; the unclosed
// reference read as an end alone.
func TestBmakeModifierBodyHoldsTheBracket(t *testing.T) {
	var rows []row
	for _, c := range []struct{ line, want string }{
		{"X := ${V2:S/2/}/:_=V1}", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:C/2/}/:_=V1}", "1@1! [the modifiers :C/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:S/2/\\/}/:_=V1}", "1@1! [the modifiers :S/2/\\/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:Q:S,2,},:_=V1}", "1@1! [the modifiers :Q:S,2, at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:S/2/}/:@V1@x@}", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:M(}:_=V1}", "1@1! [the modifiers :M( at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:N(}:_=V1}", "1@1! [the modifiers :N( at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:Ma\\}:_=V1}", "1@1! [the modifiers :Ma\\ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"M = _=V1\nX := ${V2:M(}:${M}}", "1@1! [the modifiers :M( at Makefile:4, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"t1: ${V2:S/2/}/:_=V1}", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{".if ${V2:S/2/}/:_=V1}\n.endif", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"Y := ${V2:M(}:S/2/3/:_=V1}\nX := ${V1}", "1@1! [the modifiers :M( at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:S/{/x/:_=V1} a", "1@1! [the modifiers of the reference ${V2:S/{/x/:_=V1} a at Makefile:3, which bmake may close where errata does not, and run]"},
		{"X := ${V2:S/{/x/:_=V1}", "1@1! [the modifiers :S/{/x/:_=V1 at Makefile:3 set or remove a variable while bmake reads, whatever line set it before]"},
		{"X := ${V2:U{:_=V1}", "1@1! [the modifiers :U{:_=V1 at Makefile:3 set or remove a variable while bmake reads, whatever line set it before]"},
		{"X := ${V2:D{:_=V1}", "1@1! [the modifiers :D{:_=V1 at Makefile:3 set or remove a variable while bmake reads, whatever line set it before]"},
		{"X := ${V2:Ua\\}:_=V1}", "1@1! [the modifiers :Ua\\ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:S,2,\\},:_=V1}", "1@1! [the modifiers :S,2,\\ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:!echo }!:_=V1}", "1@1! [the modifiers :!echo  at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := $(V2:M{):_=V1)", "1@1! [the modifiers :M{ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:?a}:_=V1}", "1@1! [the modifiers :?a at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:[1..}]:_=V1}", "1@1! [the modifiers :[1.. at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := $(V2:S/2/)/:_=V1)", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{".for i in ${V2:S/2/}/:_=V1}\n.endfor", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{".if empty(V2:S/2/)/:_=V1)\n.endif", "1@1! [the modifiers :S/2/ at Makefile:3, which bmake may read on past the bracket after them, through a modifier that sets a variable]"},
		{"X := ${V2:S/2/3/}", "1@1"},
		{"X := ${V2:S/2/\\//}", "1@1"},
		{"X := ${V2:M*}${V2:N2}", "1@1"},
		{"X := ${V2:S/2/(/}", "1@1"},
	} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\n" + c.line + "\n", ".depend", ""}, c.want})
	}
	holdRows(t, rows)
}

// A modifier argument bmake refuses stops make on the whole file, so no
// value of it is literal, those set before the reference among them (the
// #59 verify-10 review, K2: probes b28 and b29). Each row was run against
// 20200710, 20251111, 20260704 and 20261212 in a pod (the #391 seat's
// probes q01 to q57): a refused row is refused by at least one release
// in a :=, and an accepted row read by all four, V1 = 1. Planted breaks:
// modified passing over refusals; refused passing each argument; separator
// taking any text after \; refused taking a [ never closed; selection
// taking a range of one 0; wordIndex taking 0b and _; refusals checking
// every part, stopping at the first :S or :C, or ending its body at the
// second delimiter or two bytes short of its third; bodyLen counting an
// escaped delimiter or the first.
func TestBmakeRefusesModifierArguments(t *testing.T) {
	refusedBy := func(m string) string {
		return "1@1! [the modifier :" + m + " at Makefile:3, whose argument a release of bmake may refuse, and a refusal stops make on the whole file]"
	}
	var rows []row
	for _, m := range []string{"mtime=", "mtime=x", "mtime=error", "mtime=1x", "range=", "range=x", "range=-1",
		"gmtime=", "gmtime=x", "localtime=1x", `ts\x`, `ts\400`, `ts\8`, "tsab", "tsa=b", `ts\x100`,
		"[]", "[x]", "[0..1]", "[1..]", "[08]", "[1]x", "[2147483648]", "[0b1]", "[1_0]"} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + m + "}\n", ".depend", ""}, refusedBy(m)})
	}
	for _, m := range []string{"mtime=5", "range", "range=3", "gmtime=5", "localtime=0", "ts", "ts,", `ts\n`, `ts\t`,
		`ts\101`, `ts\x41`, `ts\377`, `ts\xff`, "[1]", "[-1]", "[*]", "[@]", "[0]", "[1..2]", "[+2]", "[010]", "[0x1b]", "[2147483647]"} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + m + "}\n", ".depend", ""}, "1@1"})
	}
	// bmake reads [1:2] whole, and refuses it; errata splits it at the :.
	rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:[1:2]}\n", ".depend", ""}, refusedBy("[1")})
	// The body of an :S or :C is no modifier, whatever : it holds, and a
	// modifier after the body is checked (the #391 review's probes r01 to
	// r04, and the fix seat's r05 to r07: an escaped delimiter, a : in the
	// replacement, and a : just before the last delimiter).
	for _, m := range []string{"C/:[0-9]*//", "S/:ts/x/", "C/:[[:digit:]]+//", `S/\//:mtime=/`, "S/2/:mtime=/", "S]2]:[]"} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + m + "}\n", ".depend", ""}, "1@1"})
	}
	rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:C/:[0-9]*//:mtime=}\n", ".depend", ""}, refusedBy("mtime=")})
	// No part after a :? is a modifier: its else branch runs to the bracket
	// (the #391 verify's probes v01 to v03, v13 and v14, read by every
	// release; planted break: bodyLen returning 0 for a :?).
	for _, m := range []string{"?a:ts12", "?a:[x]", "?a:b:mtime=", `?a\:ts12:b`, "?a:tsort -q"} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + m + "}\n", ".depend", ""}, "1@1"})
	}
	// A ? after a \: in the value of a :U or :D is value text, not a :?,
	// so a modifier after it is checked (the #391 verify 2's probes w01,
	// w03 and w04, refused by every release that reads the modifier;
	// planted break: the guard in refusals dropped). After an :S body a :?
	// is one (w08, read by every release).
	for _, c := range [][2]string{{`Ua\:?x:mtime=`, "mtime="}, {`Da\:?x:ts12`, "ts12"}, {`Ua\:?x:ts12`, "ts12"}} {
		rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + c[0] + "}\n", ".depend", ""}, refusedBy(c[1])})
	}
	rows = append(rows, row{`{"variable":"V1","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:S,a,b,:?x:y:ts12}\n", ".depend", ""}, "1@1"})
	// b28 and b29 as the review ran them, a } and text after the argument.
	for _, m := range []string{"mtime=", "range="} {
		rows = append(rows, row{`{"variable":"V2","dialect":"bsd"}`, []string{"Makefile", "V1 = 1\nV2 = 2\nX := ${V2:" + m + "}:_=V1}\n", ".depend", ""}, "2@2! [the modifier :" + m + " at Makefile:3, whose argument a release of bmake may refuse, and a refusal stops make on the whole file]"})
	}
	holdRows(t, rows)
}
