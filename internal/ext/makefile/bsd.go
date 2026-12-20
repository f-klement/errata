package makefile

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	// The tests name a helper sent.
	sentfiles "github.com/f-klement/errata/internal/plugin/sent"
)

// bsdLine reads lines[i] as BSD make (bmake) reads it, and returns the
// index of the last line it took. Its directives start with a . in the
// line's first column, its conditionals are .if and its kin and .for
// loops, it includes with .include, and it has no define, no
// target-specific variable and no function: a reference with a : applies
// a modifier, which computes the value. A line with blanks before its .
// is no directive, as every release reads it (ParseLine, ReadHighLevelLine
// in 20261212; Parse_File in 20200710).
func bsdLine(r *reader, lines []logical, i int) int {
	raw := lines[i].text
	if strings.HasPrefix(raw, "\t") {
		r.bsdTabLine(raw)
		return i
	}
	line := bsdCollapse(raw)
	r.bsdComment(line)
	p := removeComment(line)
	switch {
	case strings.TrimSpace(p) == "":
	case r.bsdDirectiveLine(p), r.bsdSysVInclude(p), r.bsdGmakeExport(p), r.bsdAssign(p):
	case !r.escapedSemicolon(raw):
		r.bsdRule(raw)
	}
	return i
}

// bsdTabLine reads raw, a line that starts with a tab, as every release
// reads one: blanks alone, or a comment after them, are no line at all
// (ParseRawLine), and anything else is a line of the open rule's script,
// which bmake stops on when no rule is open ("Unassociated shell
// command"). An assignment closes the rule, and an include neither closes
// it nor opens another, so a rule an included file leaves open takes the
// script that follows its include; after an include of a file that is not
// there, bmake drops the script (missing).
func (r *reader) bsdTabLine(raw string) {
	rest := strings.TrimLeft(raw, " \t")
	switch {
	case rest == "" || rest[0] == '#':
	case r.ctx == nil:
		r.fail(fmt.Errorf("%s: a line that starts with a tab where no rule is open, which make stops on", r.at()))
	default:
		r.tabLine(bsdCollapse(raw))
	}
}

// bsdComment makes every value unknown when line's comment starts where
// bmake does not start it, or bmake keeps other backslashes before a #:
// bmake takes the first # that no backslash quotes and no [ stands before
// (ParseRawLine), even inside a reference, where the kind passes
// references over, and drops only the one backslash right before a #
// (UnescapeBackslash), where the kind drops half of a run of them.
func (r *reader) bsdComment(line string) {
	if bsdCommentAt(line) != kindCommentAt(line) || strings.Contains(line, `\\#`) {
		r.makeOpaque(fmt.Sprintf("the # at %s, which bmake reads otherwise than errata, as a comment or not or with other backslashes before it", r.at()))
	}
}

// bsdCommentAt is the offset of the # that starts line's comment as bmake
// reads it, or -1.
func bsdCommentAt(line string) int {
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\':
			i++
		case line[i] == '#' && (i == 0 || line[i-1] != '['):
			return i
		}
	}
	return -1
}

// kindCommentAt is the offset of the # that starts line's comment as
// removeComment reads it, or -1.
func kindCommentAt(line string) int {
	for p := 0; p < len(line); {
		switch {
		case line[p] == '$':
			p = skipReference(line, p)
			continue
		case line[p] == '#' && (p-len(strings.TrimRight(line[:p], "\\")))%2 == 0:
			return p
		}
		p++
	}
	return -1
}

// bsdDirective reads a line that starts with a . and a directive's name,
// and reports whether it is one.
func (r *reader) bsdDirective(word, rest string) bool {
	if r.bsdConditional(word, rest) {
		return true
	}
	switch word {
	case "include", "-include", "sinclude", "dinclude":
		r.bsdInclude(rest, word != "include")
	case "undef":
		r.bsdUndef(rest)
	case "info", "warning":
		r.bsdMessage(word, rest)
	case "export", "export-env", "export-literal", "export-all":
		r.bsdExport(word, rest)
	case "unexport", "unexport-env":
		r.bsdUnexport(word, rest)
	case "error":
		r.fail(fmt.Errorf("%s: make stops at .error", r.at()))
	default:
		return false
	}
	return true
}

// bsdUndef reads an .undef. bmake expands the name before it removes the
// variable (Var_Delete, var.c:519), and bmake 20200710 takes only the first
// word of the line (parse.c:3103) where later releases take each, so a line
// of more than one name, or a name that is not literal, makes every value
// unknown.
func (r *reader) bsdUndef(rest string) {
	words := strings.Fields(rest)
	if len(words) != 1 {
		r.makeOpaque(fmt.Sprintf("%s undefines %d names: bmake 20200710 removes the first alone, and later releases each", r.at(), len(words)))
		return
	}
	name, why := r.expand(words[0])
	if why == "" && len(strings.Fields(name)) != 1 {
		why = "to " + strconv.Quote(name)
	}
	if why != "" {
		r.makeOpaque(fmt.Sprintf("%s undefines a variable whose name expands %s", r.at(), why))
		return
	}
	if bsdReadOnly[name] {
		r.readOnly(name)
		return
	}
	r.set(name, &variable{undefined: true, file: r.file, line: r.line}, false)
}

// bsdMessage reads an .info or .warning, whose message every release
// expands, and stops on when it has none.
func (r *reader) bsdMessage(word, rest string) {
	if strings.TrimSpace(rest) == "" {
		r.fail(fmt.Errorf("%s: a .%s with no message, which make stops on", r.at(), word))
	}
	r.expand(rest)
}

// bsdExport reads an .export, .export-env, .export-literal or
// .export-all of the names rest lists. Every release expands the list but
// that of .export-all, which bmake 20200710 reads as an .export of the
// names -all and the rest, and later releases as an export of every
// variable without reading the list. .export-env expands each variable it
// names at once, unless it was exported before. Every release expands the
// variables an export marks when it runs a shell for a != (shellEnv).
func (r *reader) bsdExport(word, rest string) {
	if word == "export-all" {
		if strings.Contains(rest, "$") {
			r.releaseEnd("the .export-all", "whose list bmake 20200710 expands and later releases ignore")
		}
		return
	}
	names, why := r.expand(rest)
	if why == "" && !plainNames(names) {
		why = "to " + strconv.Quote(names)
	}
	if why != "" {
		r.end(fmt.Sprintf("%s exports variables whose names are computed %s", r.at(), why))
		return
	}
	if word != "export-env" {
		return
	}
	r.maybe++
	defer func() { r.maybe-- }()
	for _, n := range strings.Fields(names) {
		r.lookup(n)
	}
}

// bsdUnexport reads an .unexport or .unexport-env of the names rest lists,
// which no release expands: a name no variable has changes nothing, and
// one a variable has is taken out of .MAKE.EXPORTED by a pattern, which
// only a plain name leaves as written. bmake 20200710 ignores what follows
// .unexport-env, where later releases stop on it.
func (r *reader) bsdUnexport(word, rest string) {
	if word == "unexport-env" && strings.TrimSpace(rest) != "" {
		r.releaseEnd("the .unexport-env with an argument", "which bmake 20200710 ignores and later releases stop on")
		return
	}
	for _, n := range strings.Fields(rest) {
		if r.vars[n] != nil && !plainNames(n) {
			r.end(fmt.Sprintf("%s unexports %s, a name bmake matches as a pattern", r.at(), n))
			return
		}
	}
}

// plainNames reports whether each word of s is a plain variable name:
// letters, digits, _, . and -.
func plainNames(s string) bool {
	return strings.IndexFunc(s, func(c rune) bool { return !isNameByte(c) && c != '.' && c != '-' && c != ' ' && c != '\t' }) < 0
}

// bsdConditional opens, turns or closes a .if or .for for word, or
// reports that word is none of those directives. bmake reads a .for's
// body to its .endfor before it reads a line of it, so every release
// stops on an .else, .elif or .endif where the innermost is a .for, and on
// an .endfor where it is a .if (if-less else, for-less endfor). It puts
// each word of the list in place of a reference to a .for's variable
// before it reads the body, so a .for binds its variables (bind) until it
// closes: a reference to one there is not literal, whatever the global of
// that name holds (F1 of the #59 verify-6 review).
func (r *reader) bsdConditional(word, rest string) bool {
	r.releaseChecks(word, rest)
	switch word {
	case "if", "ifdef", "ifndef", "ifmake", "ifnmake":
		r.open()
	case "for":
		r.open()
		c := &r.ctxs[len(r.ctxs)-1]
		c.loop, c.vars = true, forVars(rest)
		r.bind(c.vars, 1)
	case "elif", "elifdef", "elifndef", "elifmake", "elifnmake", "else":
		if r.inLoop() || !r.otherBranch() {
			r.fail(fmt.Errorf("%s: a .%s with no .if open, which make stops on", r.at(), word))
		}
	case "endif", "endfor":
		r.bsdClose(word)
	default:
		return false
	}
	return true
}

// inLoop reports whether the innermost conditional open is a .for.
func (r *reader) inLoop() bool {
	return len(r.ctxs) > 0 && r.ctxs[len(r.ctxs)-1].loop
}

// bsdClose closes the innermost conditional at word, an .endif or an
// .endfor, and stops where that is the other kind. Where a conditional may
// skip that line, bmake reads on with every conditional still open, as it
// passes over an .endfor in a branch it skips (seed 8585, case 718), so
// the line closes none.
func (r *reader) bsdClose(word string) {
	if len(r.ctxs) > 0 && r.inLoop() != (word == "endfor") {
		r.fail(fmt.Errorf("%s: a .%s where the innermost of .if and .for open is the other, which make stops on", r.at(), word))
		return
	}
	if !r.close() {
		r.fail(fmt.Errorf("%s: a .%s with no .if or .for open, which make stops on", r.at(), word))
	}
}

// bsdCondition makes every value unknown when the condition of a .if or
// .elif refers to a variable that may not be defined where it stands:
// bmake stops on such a reference ("Malformed conditional", cond.c) unless
// a :U or :D modifier gives it a value. A variable no file sets may come
// from sys.mk or the environment, or not at all. bmake expands the
// condition's references, and the variable each empty() names with its
// modifiers, so one to a variable that refers to itself stops it.
func (r *reader) bsdCondition(cond string) {
	r.expand(cond)
	for _, arg := range emptyArgs(cond) {
		r.expand("$(" + arg + ")")
	}
	for _, name := range bareRefs(cond) {
		if r.mayBeUndefined(name) {
			r.end(fmt.Sprintf("the condition at %s refers to %s, which may not be defined there, and bmake stops on that", r.at(), name))
			return
		}
	}
}

// bareRefs are the names of the references in s with no :U or :D
// modifier, outermost first, up to the first reference never closed.
func bareRefs(s string) []string {
	var out []string
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '$' || s[i+1] != '{' && s[i+1] != '(' {
			continue
		}
		end := closing(s, i+1)
		if end < 0 {
			break
		}
		name, mods, _ := strings.Cut(s[i+2:end], ":")
		if !strings.HasPrefix(mods, "U") && !strings.HasPrefix(mods, "D") {
			out = append(out, name)
		}
		i = end
	}
	return out
}

// mayBeUndefined reports whether the variable name may be undefined where
// the reader stands: no file sets it, an undefine removed it, or only a
// line inside a conditional set it. A .for's variable holds a word of its
// list in its body.
func (r *reader) mayBeUndefined(name string) bool {
	if r.bound[name] > 0 {
		return false
	}
	v := r.vars[name]
	return v == nil || v.undefined || v.maybeUnset || strings.HasPrefix(v.why, "unless the undefine")
}

// closing is the offset of the bracket that closes the one at s[open], or
// -1.
func closing(s string, open int) int {
	want := byte('}')
	if s[open] == '(' {
		want = ')'
	}
	depth := 0
	for j := open; j < len(s); j++ {
		switch s[j] {
		case s[open]:
			depth++
		case want:
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// bsdDirectiveLine reads p when it is a directive, a dot and a word.
func (r *reader) bsdDirectiveLine(p string) bool {
	if !strings.HasPrefix(p, ".") {
		return false
	}
	word, rest := firstWord(strings.TrimLeft(p[1:], " \t"))
	return r.misspelled(word) || r.bsdDirective(word, rest)
}

// bsdAssign reads p when it sets a variable, as bmake's Parse_IsVar finds
// one (isVar), and strips the blanks that end a value. The kind reads the
// name and operator as GNU make does (parseDefinition), so where the name
// holds a byte other than those of plainName outside a reference, or the
// two find no such assignment, bmake may set another variable than the
// kind (a name with a { of its own, such as V{1=2} = 3), or one the kind
// reads as none (::=, :sh=), and every value is unknown (F4 of the #59
// verify-6 review).
func (r *reader) bsdAssign(p string) bool {
	if !isVar(p) {
		return false
	}
	r.ctx = nil
	name, op, value, ok := parseDefinition(p)
	if !ok || op == "::=" || op == ":::=" || !plainName(name) {
		r.makeOpaque(r.at() + " sets a variable whose name or operator errata does not read as bmake does")
		return true
	}
	n, ok := r.varName(name)
	if ok && !r.bsdSpecial(n, op, value) {
		r.setValue(n, op, strings.TrimRight(value, " \t"), false)
	}
	return true
}

// isVar reports whether bmake reads p as an assignment: Parse_IsVar of
// bmake 20261212 (parse.c), and in the same terms that of 20200710. Before
// its operator, = or one of + : ? ! right before an =, it counts every (
// and { up and every ) and } down, looking for the operator only where the
// count is 0, so a bracket with no partner hides it; after a blank only
// the operator may follow; and it passes over :sh, as bmake built with
// SUNSHCMD does.
func isVar(p string) bool {
	p = strings.TrimLeft(p, " \t")
	level, blank := 0, false
	for i := 0; i < len(p); i++ {
		if d := bracket(p[i]); d != 0 || level != 0 {
			level += d
			continue
		}
		for isBlank(p[i]) && i+1 < len(p) {
			blank, i = true, i+1
		}
		done, is, skip := varOperator(p, i, blank)
		if done {
			return is
		}
		i += skip
	}
	return false
}

// bracket is 1 for a ( or {, which isVar counts up, -1 for a ) or }, which
// it counts down, and 0 for any other byte.
func bracket(c byte) int {
	switch c {
	case '(', '{':
		return 1
	case ')', '}':
		return -1
	}
	return 0
}

// varOperator reads p at i, outside brackets and past any blank, as isVar
// does: done when the byte settles whether p is an assignment, which is,
// and otherwise how many bytes more to pass over (the sh of :sh).
func varOperator(p string, i int, blank bool) (done, is bool, skip int) {
	c := p[i]
	switch {
	case isBlank(c):
		return true, false, 0
	case c == ':' && strings.HasPrefix(p[i+1:], "sh"):
		return false, false, 2
	case c == '=', i+1 < len(p) && p[i+1] == '=' && strings.IndexByte("+:?!", c) >= 0:
		return true, true, 0
	}
	return blank, false, 0
}

// plainName reports whether name, an assignment's name as written, holds
// only letters, digits and _ . - / outside its references: bytes bmake and
// the kind both read as part of a name.
func plainName(name string) bool {
	name = strings.TrimRight(name, " \t")
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '$':
			i = skipReference(name, i) - 1
		case !isNameByte(rune(c)) && strings.IndexByte("._-/", c) < 0:
			return false
		}
	}
	return name != ""
}

// bsdSpecial reads an assignment to a variable that changes how bmake
// reads, and reports whether it took the line, which then sets nothing:
// one of bsdReadOnly, and .MAKE.EXPORTED when exportList cannot read it.
// .MAKE.SAVE_DOLLARS decides whether := keeps a $$ (save_dollars, var.c),
// which the kind does not follow, so every value is unknown after it.
func (r *reader) bsdSpecial(n, op, value string) bool {
	switch n {
	case ".MAKE.EXPORTED":
		return !r.exportList(op, value)
	case ".MAKE.SAVE_DOLLARS":
		r.end(r.at() + " sets .MAKE.SAVE_DOLLARS, which decides whether := keeps a $$, and errata reads := as bmake does by default")
	}
	if bsdReadOnly[n] {
		r.readOnly(n)
	}
	return bsdReadOnly[n]
}

// exportList reads an assignment to .MAKE.EXPORTED, whose value every
// release expands, as .export expands its list, and exports, and reports
// whether the kind reads it so: a value of plain names, set by any
// operator but !=.
func (r *reader) exportList(op, value string) bool {
	names, why := r.expand(value)
	if why == "" && (op == "!=" || !plainNames(names)) {
		why = "to " + strconv.Quote(names)
	}
	if why != "" {
		r.end(fmt.Sprintf("%s sets .MAKE.EXPORTED, the variables bmake exports, to names computed %s", r.at(), why))
	}
	return why == ""
}

// bsdReadOnly are the variables later releases of bmake set read-only and
// stop on an assignment to, or an .undef of, while bmake 20200710 takes
// it: Global_Set_ReadOnly in bmake 20261212's main.c (1365 to 1436).
var bsdReadOnly = setOf(".MAKE.OS", ".MAKE.VERSION", ".newline", ".MAKE.JOBS.C", ".MAKE.LEVEL.ENV",
	".MAKE.PID", ".MAKE.PPID", ".MAKE.UID", ".MAKE.GID")

// readOnly makes every value unknown where a line assigns or removes
// name, one of bsdReadOnly: bmake 20200710 reads on, later releases stop
// ("Cannot overwrite ... as it is read-only").
func (r *reader) readOnly(name string) {
	r.end(fmt.Sprintf("%s changes %s, which bmake 20200710 allows and later releases stop on as read-only", r.at(), name))
}

// bsdInclude reads an .include of a file between quotes, which BSD make
// looks for in the including file's directory and then in the directory
// it runs in; one between < and > is the system's, out of the plugin's
// sight.
func (r *reader) bsdInclude(rest string, optional bool) {
	rest = strings.TrimSpace(rest)
	if len(rest) < 2 || rest[0] != '"' || !strings.HasSuffix(rest, "\"") {
		r.makeOpaque(fmt.Sprintf("%s includes %s, a system makefile or a name errata does not read", r.at(), rest))
		return
	}
	name, why := r.expand(rest[1 : len(rest)-1])
	if why != "" {
		r.makeOpaque(fmt.Sprintf("%s includes a file whose name is computed %s", r.at(), why))
		return
	}
	r.bsdIncludeName(name, optional)
}

// bsdSysVInclude reads p when it is an include without a dot, as bmake
// reads one: include, -include or sinclude in the line's first column, a
// blank, and no colon that ends the line or stands before a blank or
// another colon (IsSysVInclude). Each word of it, expanded, is a file read
// as .include "file" reads it.
func (r *reader) bsdSysVInclude(p string) bool {
	word, rest := firstWord(p)
	if word != "include" && word != "-include" && word != "sinclude" || !strings.HasPrefix(p, word) || len(p) == len(word) || dependencyColon(p) {
		return false
	}
	names, why := r.expand(rest)
	if why != "" {
		r.makeOpaque(fmt.Sprintf("%s includes files whose names are computed %s", r.at(), why))
		return true
	}
	for _, n := range strings.Fields(names) {
		r.bsdIncludeName(n, word != "include")
	}
	return true
}

// dependencyColon reports whether p holds a colon that makes it a rule
// rather than an include: one at its end, or before a blank or a colon.
func dependencyColon(p string) bool {
	p = strings.TrimRight(p, " \t")
	for i := strings.IndexByte(p, ':'); i >= 0; i = nextColon(p, i) {
		if i+1 == len(p) || p[i+1] == ':' || isBlank(p[i+1]) {
			return true
		}
	}
	return false
}

// nextColon is the offset of the next : in p after i, or -1.
func nextColon(p string, i int) int {
	j := strings.IndexByte(p[i+1:], ':')
	if j < 0 {
		return -1
	}
	return i + 1 + j
}

// bsdGmakeExport reads p when it is GNU make's export line, export, a
// blank and no colon, as every release reads it (ParseGmakeExport): it
// expands the value after the first = and puts it in the environment under
// the name before it, blanks and all, which sets no variable of the files,
// opens and closes no rule, and stops make when the line has no =.
func (r *reader) bsdGmakeExport(p string) bool {
	if !strings.HasPrefix(p, "export") || len(p) == 6 || !isBlank(p[6]) || strings.Contains(p, ":") {
		return false
	}
	_, value, ok := strings.Cut(p[6:], "=")
	if !ok {
		r.fail(fmt.Errorf("%s: an export with no =, which make stops on", r.at()))
		return true
	}
	r.expand(value)
	return true
}

// bsdIncludeName reads the file name names, from the including file's
// directory when it is there or listed, as BSD make looks there first.
// Otherwise bmake looks on its search path, whose first directory is the
// one it runs in, an obj directory when there is one, so a file in
// another directory than the Makefile's
// makes every value unknown when it includes a name that is not beside it.
func (r *reader) bsdIncludeName(name string, optional bool) {
	if !strings.HasPrefix(name, "/") {
		here := path.Join(path.Dir(r.file), name)
		_, ok := r.files.File(here)
		switch {
		case ok || r.s.listed(here):
			name = strings.TrimPrefix(here, r.dir+"/")
		case path.Dir(r.file) != r.dir:
			r.makeOpaque(fmt.Sprintf("%s includes %s, which is not beside it, so bmake looks for it in the directory it runs in, an obj directory when there is one", r.at(), name))
		}
	}
	r.include(name, optional)
}

// bsdRule reads a rule line: targets, then :, :: or !, then sources, and
// after a ; the first line of the script, which loses its comment, its
// continuations and its blanks at either end as the rest of a line that
// starts with no tab does (ReadLowLevelLine). An empty one is no line of
// the script: bmake skips an empty command (ParseLine_ShellCommand in
// 20261212, ParseDoDependency in 20200710), so a later rule's script may
// be the target's first (F6 of the #59 verify-6 review).
func (r *reader) bsdRule(raw string) {
	s, stopAt := stop(raw, ";#")
	head, recipe, hasRecipe := s, "", false
	if stopAt >= 0 {
		head, hasRecipe, recipe = s[:stopAt], s[stopAt] == ';', s[stopAt+1:]
	}
	head = bsdCollapse(head)
	at := topLevelAny(head, ":!")
	if at < 0 {
		r.noColon(head)
		return
	}
	after := head[at+1:]
	double := head[at] == ':' && strings.HasPrefix(after, ":")
	if double {
		after = after[1:]
	}
	names, why := r.expand(head[:at])
	if why != "" {
		r.unsure(fmt.Sprintf("the targets of the rule at %s are computed %s", r.at(), why))
		return
	}
	r.bsdMakeflags(names)
	force := head[at] == '!'
	if !r.bsdOperator(strings.Fields(names), force) {
		return
	}
	r.ctx = r.addRule(strings.Fields(names), same(r.bsdSources(after)), double)
	for _, n := range strings.Fields(names) {
		r.targets[n].force = force
	}
	if hasRecipe {
		r.firstScript(recipe)
	}
}

// firstScript adds the text after a rule line's ; as the first line of its
// script, unless it is empty (bsdRule).
func (r *reader) firstScript(recipe string) {
	if line := strings.Trim(removeComment(bsdCollapse(recipe)), " \t"); line != "" {
		r.addRecipe(line)
	}
}

// bsdSources are the sources of a rule whose text after the operator is
// after: its expanded words but the attributes, each not literal when
// errata cannot see the expansion whole, or when a $ is left in it, which
// bmake expands again; the text as written when an unknown expansion
// leaves no word.
func (r *reader) bsdSources(after string) []prereq {
	prereqs, pwhy := r.expand(after)
	if r.sourceShapes(strings.Fields(prereqs)) {
		return nil
	}
	var list []prereq
	for _, w := range strings.Fields(prereqs) {
		if bsdAttributes[w] {
			continue
		}
		why := first(pwhy, globbed(w))
		if strings.Contains(w, "$") {
			why = first(why, "as bmake expands the $ a source's expansion leaves again")
		}
		list = append(list, prereq{text: w, why: why})
	}
	if pwhy != "" && len(list) == 0 {
		list = []prereq{{text: strings.TrimSpace(after), why: pwhy}}
	}
	return list
}

// dependName is the name of the depend file, as every release of bmake
// reads it, or false when they read it otherwise or errata cannot see it.
// Every value is unknown for a value that is not literal, more than one
// name, or a path with a /, which bmake 20200710 reads by its last name
// (main.c:1394, ${.MAKE.DEPENDFILE:T}) and later releases as written. The
// reading ends after the makefiles for none, where bmake 20200710 opens a
// directory and stops and later releases read nothing.
func (r *reader) dependName() (string, bool) {
	name, why := dependFile, ""
	if r.vars[".MAKE.DEPENDFILE"] != nil {
		name, why = r.lookup(".MAKE.DEPENDFILE")
	}
	words := strings.Fields(name)
	const reads = "bmake reads the file .MAKE.DEPENDFILE names once it has read the makefiles"
	switch {
	case why != "":
		r.makeOpaque(reads + ", and its value is not literal: " + why)
	case len(words) == 0:
		r.end(reads + ", and it names none: bmake 20200710 opens the directory it runs in, or an obj directory, and stops, where later releases read nothing")
	case len(words) > 1:
		r.makeOpaque(fmt.Sprintf("%s, and it names %d", reads, len(words)))
	case strings.Contains(words[0], "/"):
		r.makeOpaque(fmt.Sprintf("bmake 20200710 reads the depend file %s names by its last name, and later releases by the path as written", words[0]))
	default:
		return words[0], true
	}
	return "", false
}

// ruleCounts is how many rules each target has so far.
func (r *reader) ruleCounts() map[string]int {
	out := make(map[string]int, len(r.targets))
	for n, t := range r.targets {
		out[n] = len(t.rules)
	}
	return out
}

// scriptsAppended marks the script of each target of open, the rule the
// makefiles leave open with a script, that the depend file gives a script
// too, since its rules are those after before's counts: bmake 20200710
// never closes the last rule of a file it reads (Parse_File, parse.c:3070),
// so it appends the depend file's script, where later releases ignore it.
func (r *reader) scriptsAppended(open *ruleCtx, before map[string]int) {
	if open == nil || open.recipe == nil {
		return
	}
	for _, ru := range open.rules {
		t := r.targets[ru.target]
		for _, later := range t.rules[before[ru.target]:] {
			if later.recipes {
				t.scriptWhy = fmt.Sprintf("as bmake 20200710 appends the script the depend file gives %s at %s, and later releases ignore it", ru.target, later.at)
			}
		}
	}
}

// bsdAttributes are the sources that give a target an attribute, or order
// its sources, rather than name a source: the keywords of bmake's
// parseKeywords with an operator, and .WAIT (parse.c:307, ParseDoSrc).
var bsdAttributes = setOf(".EXEC", ".IGNORE", ".INVISIBLE", ".JOIN", ".MADE", ".MAKE", ".META", ".NOMETA", ".NOMETA_CMP",
	".NOPATH", ".NOTMAIN", ".OPTIONAL", ".PHONY", ".PRECIOUS", ".RECURSIVE", ".SILENT", ".USE", ".USEBEFORE", ".WAIT")

// bsdOperator checks the operator of a rule of the targets names, ! when
// force, and reports whether bmake goes on: a target whose rules take both
// : and ! stops it ("Inconsistent operator", parse.c ParseDoOp).
func (r *reader) bsdOperator(names []string, force bool) bool {
	for _, n := range names {
		if t := r.targets[n]; t != nil && t.force != force && !t.double {
			r.fail(fmt.Errorf("%s: %s has both : and ! rules, which make stops on", r.at(), n))
			return false
		}
	}
	return true
}

// topLevelAny is the offset of the first byte of set in s outside a
// reference, or -1.
func topLevelAny(s, set string) int {
	best := -1
	for i := range len(set) {
		if j := topLevel(s, set[i]); j >= 0 && (best < 0 || j < best) {
			best = j
		}
	}
	return best
}

// dependFile is the depend file bmake reads unless a file sets
// .MAKE.DEPENDFILE (main.c:1114).
const dependFile = ".depend"

// readDepend reads the depend file, as bmake does once it has read the
// makefiles, without -r (main.c:1391): ${.MAKE.DEPENDFILE:T}, the last name
// of what that variable holds, from the directory make runs in
// (ReadMakefile, main.c:1547). make depend and mkdep write such a file of
// prerequisites, a build output: a request without it is read as a fresh
// checkout's plain make reads it, which skips a depend file that is not
// there. Any line in one can change any value, so when errata does not
// send a name the search could not find, every value is unknown.
func (r *reader) readDepend() {
	r.step++
	name, ok := r.dependName()
	if !ok {
		return
	}
	p, err := sentfiles.Name(r.dir, name)
	f, ok := r.files.File(p)
	data := f.Data
	switch {
	case err != nil:
		r.makeOpaque(fmt.Sprintf("bmake reads the depend file once it has read the makefiles: %v", err))
	case r.wrote != "":
		r.makeOpaque(r.rewritten("bmake, once it has read the makefiles,", p))
	case ok:
		open, before := r.ctx, r.ruleCounts()
		r.ctx = nil
		r.readFile(p, data)
		r.scriptsAppended(open, before)
	case path.Base(p) == dependFile || r.s.listed(p):
		r.noDepend = p
	default:
		r.makeOpaque(fmt.Sprintf("bmake reads %v, once it has read the makefiles: add %s to includes", &sentfiles.NotSent{Name: p}, p))
	}
}

// bsdMakeflags makes every value unknown at a rule of .MAKEFLAGS or
// .MFLAGS, whose sources bmake reads as its command line: an assignment
// there, such as V=x, sets V over every line of the files.
func (r *reader) bsdMakeflags(names string) {
	for _, n := range strings.Fields(names) {
		if n == ".PATH" || strings.HasPrefix(n, ".PATH.") || n == ".SYSPATH" {
			r.searched = first(r.searched, r.at())
		}
		switch n {
		case ".MAKEFLAGS", ".MFLAGS":
			r.makeOpaque(fmt.Sprintf("%s adds to %s, which can set any variable as the command line does", r.at(), n))
		case ".POSIX":
			r.makeOpaque(r.at() + " is a .POSIX rule, after which releases since 20220326 read posix.mk from the system's directories")
		case ".READONLY", ".NOREADONLY":
			r.end(fmt.Sprintf("%s is a %s rule, which later releases of bmake read as making variables read-only or not, and bmake 20200710 as a target", r.at(), n))
		case ".SYSPATH":
			r.end(r.at() + " is a .SYSPATH rule, which releases since 2023 read as the system's include path, and bmake 20200710 as a target")
		}
	}
}
