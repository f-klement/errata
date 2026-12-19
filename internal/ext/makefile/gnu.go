package makefile

import (
	"fmt"
	"slices"
	"strings"
)

// dialect is one make's reading of a file: its name in a spec, the names
// it reads with no -f, in its order, and how it reads one logical line,
// returning the index of the last line it took.
type dialect struct {
	name     string
	defaults []string
	line     func(r *reader, lines []logical, i int) int
	// functions is whether $(name args) calls a function, and recipeFirst
	// whether a rule with a recipe puts its prerequisites first.
	functions, recipeFirst bool
	// sets are the variables make itself sets while it reads the files, or
	// once it has read them, whatever a file assigns them.
	sets map[string]bool
	// depend is whether make reads a depend file once it has read the
	// makefiles (readDepend), and firstRecipe whether a target's first
	// recipe is the one make keeps (target.recipe).
	depend, firstRecipe bool
}

var (
	gnu = dialect{name: "gnu", defaults: []string{"GNUmakefile", "makefile", "Makefile"}, line: gnuLine, functions: true, recipeFirst: true, sets: gnuSets}
	bsd = dialect{name: "bsd", defaults: []string{"makefile", "Makefile"}, line: bsdLine, sets: bsdSets, depend: true, firstRecipe: true}
	// dialects are the dialects by their name in a spec.
	dialects = map[string]*dialect{"gnu": &gnu, "bsd": &bsd}
)

// gnuSets are the variables GNU make 4.4.1 sets itself while it reads, or
// once it has, in its sources (make-4.4.1/src): MAKEFILE_LIST, to which
// each file read appends its name (read.c:425); .DEFAULT_GOAL, the first
// target when it is empty (read.c:1978); .VARIABLES, computed where it is
// read (variable.c:411); .SHELLSTATUS, set by each shell function and !=
// (function.c:1630); GNUMAKEFLAGS, emptied once the files are read
// (main.c:2089); .LOADED, appended by each load (load.c:218); MAKEFLAGS
// and MFLAGS, rewritten once the files are read (main.c:3644, 3685).
var gnuSets = setOf("MAKEFILE_LIST", ".DEFAULT_GOAL", ".VARIABLES", ".SHELLSTATUS", "GNUMAKEFLAGS", ".LOADED", "MAKEFLAGS", "MFLAGS")

// gnuSimple are the variables GNU make 4.4.1 defines itself as simple
// ones (define_variable_cname with recursive 0) before or while it reads
// the files, so that a += to one expands its text there and then: in
// main.c .VARIABLES, .RECIPEPREFIX, .SHELLFLAGS, .LOADED, .FEATURES,
// GNUMAKEFLAGS, MAKE_TERMOUT, MAKE_TERMERR, CURDIR, MAKE_COMMAND,
// -*-command-variables-*-, .DEFAULT_GOAL, -*-eval-flags-*-, SUFFIXES and
// MAKECMDGOALS; in variable.c MAKELEVEL, MAKE_VERSION, MAKE_HOST, SHELL
// and MAKEFILES; in read.c MAKEFILE_LIST and .INCLUDE_DIRS; in function.c
// .SHELLSTATUS. default.c's table (CC, .LIBPATTERNS and the rest), MAKE,
// MAKEFLAGS and MFLAGS are recursive (the #59 verify-9 review, J2, probes
// e18 to e35).
var gnuSimple = setOf(".VARIABLES", ".RECIPEPREFIX", ".SHELLFLAGS", ".LOADED", ".FEATURES", "GNUMAKEFLAGS", "MAKE_TERMOUT", "MAKE_TERMERR",
	"CURDIR", "MAKE_COMMAND", "-*-command-variables-*-", ".DEFAULT_GOAL", "-*-eval-flags-*-", "SUFFIXES", "MAKECMDGOALS",
	"MAKELEVEL", "MAKE_VERSION", "MAKE_HOST", "SHELL", "MAKEFILES", "MAKEFILE_LIST", ".INCLUDE_DIRS", ".SHELLSTATUS")

// bsdSets are the variables bmake 20200710 sets itself while it reads, or
// once it has, in its sources: .PARSEFILE and .PARSEDIR at each file it
// reads (parse.c:2404, 2412); .INCLUDEDFROMFILE and .INCLUDEDFROMDIR at
// each .include (parse.c:2370); .MAKE.MAKEFILES, appended by each file
// read (parse.c:2449); .ALLTARGETS, appended by each target or source
// named (targ.c:355); .TARGETS, appended by each target of the default
// rule (parse.c:1048, 3352); .PATH, set again by each .PATH line
// (dir.c:489, from parse.c:1604, 1709, 2025); .INCLUDES and .LIBS, set
// once the files are read (suff.c:1096, from main.c:1485); .OBJDIR, set by
// an .OBJDIR rule (main.c:779, from parse.c:1690); .MAKE.EXPORTED, by each
// .export and .unexport (var.c:744, 842); .MAKEFLAGS and MFLAGS, appended
// once the files are read (main.c:1406, 1422); %POSIX, by .POSIX
// (parse.c:1608); and .MAKE.LEVEL.ENV, set on the command line's level
// before any file is read (main.c:1175), so bmake ignores a file's
// assignment to it (Var_Set, var.c:886). Three more are make's own in
// later releases alone, which ignore a file's assignment, so no value of
// one is literal either; in bmake 20261212's sources: .SHELL, set on the
// command line's level (job.c:2127); .SUFFIXES, computed where it is read
// (var.c:1095, 4524); .SYSPATH, read-only once the system files are read
// (dir.c:585).
var bsdSets = setOf(".SHELL", ".SUFFIXES", ".SYSPATH", ".MAKE.LEVEL.ENV", ".PARSEFILE", ".PARSEDIR", ".INCLUDEDFROMFILE", ".INCLUDEDFROMDIR", ".MAKE.MAKEFILES", ".ALLTARGETS", ".TARGETS", ".PATH", ".INCLUDES", ".LIBS", ".OBJDIR", ".MAKE.EXPORTED", ".MAKEFLAGS", "MFLAGS", "%POSIX")

// setOf is a set of names.
func setOf(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// assignment is a line that sets a variable, as GNU make's
// parse_var_assignment reads it: its modifiers, the name as written, the
// operator, and the value after the blanks that follow the operator.
type assignment struct {
	override, define, undefine bool
	export                     int
	name, op, value            string
}

// gnuLine reads lines[i] as GNU make 4.4's eval does, and returns the
// index of the last line it took: a define takes the lines to its endef.
func gnuLine(r *reader, lines []logical, i int) int {
	raw := lines[i].text
	if strings.HasPrefix(raw, "\t") && r.ctx != nil {
		r.tabLine(raw)
		return i
	}
	p := strings.TrimLeft(removeComment(collapse(raw)), " \t\f\v")
	if a, ok := parseAssignment(p); ok {
		r.ctx = nil
		if a.define {
			return r.define(a, lines, i)
		}
		r.assign(a)
		return i
	}
	if strings.TrimSpace(p) == "" {
		return i
	}
	word, rest := firstWord(p)
	if r.conditional(word, rest) || r.directive(word, rest) {
		return i
	}
	if strings.HasPrefix(raw, "\t") {
		r.fail(fmt.Errorf("%s: a recipe line before the first rule, which make stops on", r.at()))
		return i
	}
	r.ruleLine(raw)
	return i
}

// tabLine reads raw, a line that starts with a tab after a rule line, as
// a line of its recipe: make reads it so whenever it read the rule, even a
// line such as ifeq. Where make may not have read that rule, the line may
// be a recipe line, an assignment or a conditional, so every value is
// unknown: when the line stands outside the conditional branch the rule
// stands in, and when the rule stands in one and the line reads as a
// conditional or a define, which make counts as one in a branch it skips.
func (r *reader) tabLine(raw string) {
	word, _ := firstWord(removeComment(collapse(raw)))
	switch {
	case strings.TrimSpace(raw) == "":
	case r.ctx.unsure != "":
		r.makeOpaque(r.ctx.unsure)
		return
	case r.ctx.branch != 0 && (!slices.Contains(r.branches, r.ctx.branch) || structural[word]):
		r.makeOpaque(fmt.Sprintf("the line at %s starts with a tab after the rule at %s, which make reads only if the conditional around it does, so the line may be a recipe line or not", r.at(), r.ctx.at))
		return
	}
	r.addRecipe(raw[1:])
}

// parseAssignment reads p, a line without its comment, as an assignment:
// any of the modifiers export, unexport, override and private, then a
// variable definition, or define or undefine and what follows them.
func parseAssignment(p string) (assignment, bool) {
	var a assignment
	for {
		if name, op, value, ok := parseDefinition(p); ok {
			a.name, a.op, a.value = name, op, value
			return a, true
		}
		word, rest := firstWord(p)
		if word == "define" || word == "undefine" {
			a.define, a.undefine = word == "define", word == "undefine"
			a.name = rest
			return a, true
		}
		if !a.modify(word) || rest == "" {
			return a, false
		}
		p = rest
	}
}

// modify takes word as a modifier of the assignment, or reports that it
// is none.
func (a *assignment) modify(word string) bool {
	switch word {
	case "private":
	case "export":
		a.export = 1
	case "unexport":
		a.export = -1
	case "override":
		a.override = true
	default:
		return false
	}
	return true
}

// operators are GNU make's assignment operators but =, the longest first.
var operators = []string{":::=", "::=", ":=", "+=", "?=", "!="}

// parseDefinition is GNU make's parse_variable_definition: the name before
// the first operator outside a reference, which holds no blank but at its
// end, the operator and the value after its blanks. A # or a lone : before
// any operator makes the line no definition.
func parseDefinition(p string) (string, string, string, bool) {
	p = strings.TrimLeft(p, " \t")
	i, blank, op := scanDefinition(p)
	if op == "" {
		return "", "", "", false
	}
	end := i
	if blank >= 0 {
		end = blank
	}
	return p[:end], op, strings.TrimLeft(p[i+len(op):], " \t"), true
}

// scanDefinition finds the operator of a line that sets a variable: the
// index it starts at, that of the blanks before it or -1, and the
// operator, or "" when the line sets none. Before the operator stands one
// word, with references in it, and then blanks.
func scanDefinition(p string) (int, int, string) {
	blank := -1
	for i := 0; i < len(p); i++ {
		if op := operatorAt(p, i); op != "" {
			return i, blank, op
		}
		c := p[i]
		switch {
		case isBlank(c):
			if blank < 0 {
				blank = i
			}
		case blank >= 0 || c == '#' || c == ':':
			return 0, 0, ""
		case c == '$':
			i = skipReference(p, i) - 1
		}
	}
	return 0, 0, ""
}

// operatorAt is the assignment operator that starts at p[i], or "".
func operatorAt(p string, i int) string {
	if p[i] == '=' {
		return "="
	}
	for _, op := range operators {
		if strings.HasPrefix(p[i:], op) {
			return op
		}
	}
	return ""
}

// assign reads an assignment that is not a define.
func (r *reader) assign(a assignment) {
	name, ok := r.varName(a.name)
	if !ok {
		return
	}
	if a.undefine && name == ".DEFAULT_GOAL" {
		r.fail(fmt.Errorf("%s: undefine .DEFAULT_GOAL, after which GNU make 4.4.1 reads memory it freed when it reads a rule: it crashes or names another goal", r.at()))
		return
	}
	if a.undefine {
		r.set(name, &variable{undefined: true, file: r.file, line: r.line}, a.override)
		return
	}
	r.setValue(name, a.op, a.value, a.override)
	r.markExport(name, a.export)
}

// markExport marks name exported for export, 1, or not for unexport, -1:
// make expands each exported variable whenever it runs a shell.
func (r *reader) markExport(name string, export int) {
	if v := r.vars[name]; v != nil && export != 0 {
		v.exported, v.unexported = export > 0, export < 0
	}
}

// shellEnv expands each exported variable, as make does to give a shell
// its environment when $(shell ...) or != runs one while it reads, so a
// reference to itself or an eval in one is found. make exports a variable
// the environment set too, even once a file sets it, so each other one a
// shell could take is expanded as well. The shell has ended the reading
// (shellRuns) before this runs, so a stop in one of these expansions changes
// no answer (fail passes over it) and the two lists need no maybe count. The
// environment expanded once is not expanded again until a line changes
// what an expansion reads (gen): the same expansion finds the same eval,
// and a value in it may run a shell of its own, whose environment is the
// one being expanded, so without this each such shell expands every
// other variable again, and the work grows with the depth of that nesting
// (Prometheus's Makefile.common, the #59 verify-6 review, F8).
func (r *reader) shellEnv() {
	if r.envGen == r.gen+1 {
		return
	}
	r.envGen = r.gen + 1
	sure, maybe := r.exportable()
	for _, n := range sure {
		r.lookup(n)
	}
	for _, n := range maybe {
		r.lookup(n)
	}
}

// exportable are the variables make gives a shell, each sorted: those it
// exports, and those it exports when the environment set them, but for one
// ?= set: GNU make exports that only when the environment set it, and then
// holds the environment's text, never the file's (F9 of the #59 verify-6
// review: GOOS ?= $(shell go env GOOS) refers to no shell of its own). bmake
// exports what .export, .export-all and .MAKE.EXPORTED name, of any name,
// and expands each in the shell's child in 20200710 but in make itself
// later, so every variable is one it may expand.
func (r *reader) exportable() (sure, maybe []string) {
	for n, v := range r.vars {
		switch {
		case v.undefined:
		case v.exported || r.exportAll && identifier(n):
			sure = append(sure, n)
		case r.mayExport(n, v):
			maybe = append(maybe, n)
		}
	}
	slices.Sort(sure)
	slices.Sort(maybe)
	return sure, maybe
}

// mayExport reports whether make exports v, named n, when the environment
// set it (exportable).
func (r *reader) mayExport(n string, v *variable) bool {
	return !r.s.dialect.functions || !v.unexported && !v.defaulted && identifier(n)
}

// identifier reports whether name is one a shell takes for a variable,
// which alone export with no name exports.
func identifier(name string) bool {
	for i, c := range name {
		if !letter(c) && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return name != ""
}

// letter reports whether c may start a shell variable's name.
func letter(c rune) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// varName is the name an assignment sets, expanded when it holds a
// reference. A name make computes from what errata cannot see makes every
// value unknown, and an empty one stops make.
func (r *reader) varName(written string) (string, bool) {
	name, why := r.expand(strings.TrimRight(written, " \t"))
	switch {
	case why != "":
		r.makeOpaque(fmt.Sprintf("%s sets a variable whose name is computed %s", r.at(), why))
		return "", false
	case strings.TrimSpace(name) == "":
		r.fail(fmt.Errorf("%s: a variable with an empty name, which make stops on", r.at()))
		return "", false
	case name == ".RECIPEPREFIX" || name == "MAKEFLAGS" || name == "MFLAGS":
		r.makeOpaque(fmt.Sprintf("%s sets %s, which changes how make reads the lines after it", r.at(), name))
	case name == ".EXTRA_PREREQS":
		r.extraPrereqs = r.at()
	}
	return strings.TrimSpace(name), true
}

// setValue sets name by op to value, as the line at the reader's place
// writes them.
func (r *reader) setValue(name, op, value string, override bool) {
	old := r.vars[name]
	cleared := old != nil && old.undefined
	if cleared {
		old = nil
	}
	var v *variable
	switch op {
	case "?=":
		if old != nil {
			return
		}
		v = r.defaulted(name, value, cleared)
	case "+=":
		v = r.appended(name, old, cleared, value)
		if override {
			v.why = first(v.why, r.overrideAppend(name))
		}
	default:
		v = r.assigned(op, value)
	}
	r.set(name, v, override)
}

// defaulted is the variable ?= sets to value when no line holds name:
// the environment or make's defaults may hold it, unless an undefine
// cleared it under GNU make; bmake reads the environment's value once
// .undef removes one. Where GNU make keeps a simple variable of its own
// (gnuSimple), a += to it may expand its text there and then.
func (r *reader) defaulted(name, value string, cleared bool) *variable {
	v := &variable{text: value, recursive: true, file: r.file, line: r.line, defaulted: true}
	if !cleared || !r.s.dialect.functions {
		v.why = "unless the environment or make's defaults set " + name + ", which ?= keeps"
		v.simpleUnlessEnv = r.s.dialect.functions && gnuSimple[name]
	}
	return v
}

// overrideAppend is why an override += of name is not literal: it appends
// to what the command line sets.
func (r *reader) overrideAppend(name string) string {
	return "unless the command line sets " + name + ", which the override += at " + r.at() + " appends to"
}

// assigned is the variable that op sets to value, for the operators that
// do not read the variable's old value. BSD make has no simple variables:
// it expands a := value where it is set and again where it is used, so a
// $ the first expansion leaves is a reference.
func (r *reader) assigned(op, value string) *variable {
	v := &variable{file: r.file, line: r.line}
	switch op {
	case "=":
		v.text, v.recursive = value, true
	case ":=", "::=":
		v.text, v.why = r.expand(value)
		v.recursive = !r.s.dialect.functions
		if v.recursive && v.why != "" {
			v.unresolved = r.at()
		}
	case ":::=":
		text, why := r.expand(value)
		v.text, v.recursive, v.why = strings.ReplaceAll(text, "$", "$$"), true, why
	case "!=":
		r.expand(value)
		r.shellRuns()
		v.text, v.recursive, v.why = value, true, "as the shell prints it: != runs "+value
	}
	return v
}

// appended is the variable += makes of old with value appended: a space
// between them when old is not empty, value expanded when old is simple,
// and old unchanged when value is empty. Where old is simple only when the
// environment does not set it, value is expanded as make may expand it
// (expandMaybe), and kept as text.
// A variable no file read sets may come from the environment or make's
// defaults, so its value is not literal. One GNU make defines simple
// itself (gnuSimple) may still hold make's value where += appends, when no
// file set it or a line inside a conditional make may skip did, and make
// may expand the text there and then (the #59 verify-9 review, J2).
func (r *reader) appended(name string, old *variable, cleared bool, value string) *variable {
	v := &variable{file: r.file, line: r.line, recursive: true, text: value}
	makeSimple := r.s.dialect.functions && gnuSimple[name]
	switch {
	case old == nil && (!cleared || !r.s.dialect.functions):
		v.why = "unless the environment or make's defaults set " + name + ", which += appends to"
		if makeSimple {
			r.expandMaybe([]string{value})
		}
		return v
	case old == nil:
		return v
	}
	*v = *old
	v.file, v.line, v.defaulted = r.file, r.line, false
	if old.maybeUnset {
		v.prev = &variable{text: value, recursive: true, file: r.file, line: r.line, prev: old.prev}
	}
	add, why := r.appendedText(old, value, makeSimple)
	v.why = first(v.why, why)
	v.text = r.joined(v.text, add)
	return v
}

// appendedText is the text a += of value appends to old, and why it is not
// literal: value expanded where old is simple, and expanded as make may
// expand it (expandMaybe) where old may be simple or not, as after an
// export (simpleUnlessEnv) or where a line inside a conditional set one
// of make's own simple variables (makeSimple).
func (r *reader) appendedText(old *variable, value string, makeSimple bool) (string, string) {
	if old.simpleUnlessEnv || old.maybeUnset && makeSimple {
		r.expandMaybe([]string{value})
	}
	if old.recursive {
		return value, ""
	}
	return r.expand(value)
}

// joined is the value += makes of old and add: GNU make adds a blank
// between two that are not empty, bmake one in any case (Var_Append).
func (r *reader) joined(old, add string) string {
	switch {
	case !r.s.dialect.functions:
		return old + " " + add
	case add == "":
		return old
	case old == "":
		return add
	}
	return old + " " + add
}

// set stores v as name's variable. make ignores a line that sets a
// variable an override set without override; an override undefine leaves
// no override behind. Inside a conditional make
// may skip the line, so the value is not literal; an undefine there
// leaves the old value, not literal, since make may remove it or not.
func (r *reader) set(name string, v *variable, override bool) {
	old := r.vars[name]
	if old != nil && old.override && !override {
		return
	}
	v = r.maintained(name, v)
	v.step = r.step
	r.gen++
	if v.undefined && r.condWhy() != "" {
		r.undefineMaybe(name, old)
		return
	}
	if old != nil {
		v.exported, v.unexported = old.exported, old.unexported
	}
	v.override = override && !v.undefined
	r.conditionally(v, old)
	r.vars[name] = v
}

// conditionally marks v, which replaces old, when a conditional holds the
// line: make keeps old where it skips the line, or no value when old is
// none, and v is not literal.
func (r *reader) conditionally(v, old *variable) {
	if r.condWhy() == "" {
		return
	}
	v.prev = old
	v.maybeUnset = old == nil || old.undefined
	v.why = first(r.condWhy(), v.why)
}

// maintained is v, which a file sets name to, as the plugin keeps it: for
// a variable make sets itself (dialect.sets), defined and not literal,
// whatever the file says.
func (r *reader) maintained(name string, v *variable) *variable {
	if !r.s.dialect.sets[name] {
		return v
	}
	return &variable{text: v.text, recursive: v.recursive, file: v.file, line: v.line, unresolved: v.unresolved, defaulted: v.defaulted,
		why: first(v.why, fmt.Sprintf("make sets %s itself as it reads, whatever the files assign", name))}
}

// undefineMaybe reads an undefine of name inside a conditional, when old
// is its variable. A variable no file set, or one already undefined, is
// left as it is: either way the environment may set it, or nothing does.
// One a file set keeps its value, which make may remove.
func (r *reader) undefineMaybe(name string, old *variable) {
	if old == nil || old.undefined {
		return
	}
	kept := *old
	kept.why = first(old.why, fmt.Sprintf("unless the undefine at %s removes %s, if the conditional at %s reads it", r.at(), name, r.condSite()))
	kept.step = r.step
	r.vars[name] = &kept
}

// define reads a define, which takes the lines to its matching endef, and
// returns the index of that endef.
func (r *reader) define(a assignment, lines []logical, i int) int {
	nameOp := strings.TrimSpace(a.name)
	name, op := nameOp, "="
	if n, o, v, ok := parseDefinition(nameOp); ok && strings.TrimSpace(v) == "" {
		name, op = n, o
	}
	file, line := r.file, r.line
	body, end := defineBody(lines, i)
	if end < 0 {
		r.fail(fmt.Errorf("%s: the define has no endef, which make stops on", r.at()))
		return len(lines) - 1
	}
	r.defineShape(nameOp, lines[i+1:end+1])
	if n, ok := r.varName(name); ok {
		r.file, r.line = file, line
		r.setValue(n, op, body, a.override)
		r.markExport(n, a.export)
	}
	return end
}

// defineShape makes every value unknown when the define whose name and
// operator are nameOp, and whose body and endef are lines, is not of the
// one shape errata reads: a name, a body none of whose lines starts with
// define or endef after its blanks, and an endef line of endef and blanks
// alone, when it stands inside a conditional, its own file's or an
// including file's. GNU make ends a define it reads by counting the nested
// defines of lines that start with no tab, as defineBody does, and one in
// a branch it skips at the first endef line, a comment after it or not, so
// outside that shape the define may end at another line in some
// environment (the #59 verify-5 review). Outside a conditional make reads
// every define, and the two end it at the same line.
func (r *reader) defineShape(nameOp string, lines []logical) {
	at := r.at()
	if r.condSite() == "" {
		r.endefText(at, lines[len(lines)-1])
		return
	}
	why := ""
	if nameOp == "" {
		why = "it names no variable"
	}
	for _, l := range lines[:len(lines)-1] {
		if t := strings.TrimLeft(l.text, " \t"); strings.HasPrefix(t, "define") || strings.HasPrefix(t, "endef") {
			why = first(why, fmt.Sprintf("its line %d starts with %s", l.line, firstWordOf(t)))
		}
	}
	if endef := lines[len(lines)-1]; strings.TrimRight(endef.text, " \t") != "endef" {
		why = first(why, fmt.Sprintf("its endef at line %d holds more than endef", endef.line))
	}
	if why != "" {
		r.makeOpaque(fmt.Sprintf("the define at %s is of a form errata does not read (%s), which GNU make may end at another line in a branch it skips", at, why))
	}
}

// endefText ends the reading at the define at at, outside a conditional,
// whose endef line holds more than endef and a comment: GNU make reports
// the text and ends the define there, as the kind does, but a release
// may stop on it.
func (r *reader) endefText(at string, endef logical) {
	if strings.TrimSpace(removeComment(strings.TrimPrefix(strings.TrimLeft(endef.text, " \t"), "endef"))) != "" {
		r.end(fmt.Sprintf("the endef at %s:%d of the define at %s holds more than endef and a comment, which make reports", r.file, endef.line, at))
	}
}

// firstWordOf is the first word of t, up to a blank or a #.
func firstWordOf(t string) string {
	if i := strings.IndexAny(t, " \t#"); i >= 0 {
		return t[:i]
	}
	return t
}

// defineBody is the value of the define at lines[i]: the lines up to its
// matching endef joined by newlines, each with its continuations collapsed
// as on any other line, and the index of that endef, -1 when none
// matches. A line that starts with a tab is never define or endef.
func defineBody(lines []logical, i int) (string, int) {
	depth := 1
	var body []string
	for j := i + 1; j < len(lines); j++ {
		t := lines[j].text
		if !strings.HasPrefix(t, "\t") {
			word, _ := firstWord(t)
			switch word {
			case "define":
				depth++
			case "endef":
				depth--
			}
			if depth == 0 {
				return strings.Join(body, "\n"), j
			}
		}
		body = append(body, collapse(t))
	}
	return "", -1
}

// conditional reads a conditional directive, and reports whether the line
// is one. The reader reads both branches, so each line inside one is not
// literal; the test is expanded only to find an eval in it.
func (r *reader) conditional(word, rest string) bool {
	switch word {
	case "ifdef", "ifndef", "ifeq", "ifneq":
		r.test(word, rest)
		r.open()
	case "else":
		if !r.otherBranch() {
			r.fail(fmt.Errorf("%s: an else with no conditional open, which make stops on", r.at()))
			return true
		}
		if w, more := firstWord(rest); conditionals[w] {
			r.test(w, more)
		}
	case "endif":
		if !r.close() {
			r.fail(fmt.Errorf("%s: an endif with no conditional open, which make stops on", r.at()))
		}
	default:
		return false
	}
	return true
}

// test reads the test of a conditional: ifdef and ifndef name one
// variable, which make expands, and ifeq and ifneq compare two strings,
// written (a,b) or each between quotes. make stops on any other form. The
// test is expanded to find an eval in it, and the reader reads both
// branches whatever it says.
func (r *reader) test(word, rest string) {
	rest = strings.TrimRight(rest, " \t")
	if word == "ifdef" || word == "ifndef" {
		name, why := r.expand(rest)
		switch {
		case why != "":
			r.end(fmt.Sprintf("the %s at %s names a variable computed %s, which make stops on if it holds a blank", word, r.at(), why))
		case len(strings.Fields(name)) != 1:
			r.fail(fmt.Errorf("%s: %s names %q, not one variable, which make stops on", r.at(), word, name))
		}
		return
	}
	if !comparison(rest) {
		r.fail(fmt.Errorf("%s: %s compares no (a,b) or two quoted strings, which make stops on", r.at(), word))
		return
	}
	r.expand(rest)
}

// comparison reports whether s is a comparison of ifeq: (a,b), its comma
// outside any reference, or two strings each between ' or ".
func comparison(s string) bool {
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		return topLevel(s[1:len(s)-1], ',') >= 0
	}
	rest, ok := quoted(s)
	if !ok {
		return false
	}
	rest, ok = quoted(strings.TrimLeft(rest, " \t"))
	return ok && rest == ""
}

// quoted is what follows the string between the quotes s starts with, '
// or ", and reports whether s starts with such a string.
func quoted(s string) (string, bool) {
	if s == "" || s[0] != '"' && s[0] != '\'' {
		return "", false
	}
	end := strings.IndexByte(s[1:], s[0])
	if end < 0 {
		return "", false
	}
	return s[end+2:], true
}

// structural are the words of a line make reads as a conditional or a
// define even where it starts with a tab, when no rule is open.
var structural = map[string]bool{"ifdef": true, "ifndef": true, "ifeq": true, "ifneq": true, "else": true, "endif": true, "define": true, "endef": true}

// conditionals are the words that open a conditional.
var conditionals = map[string]bool{"ifdef": true, "ifndef": true, "ifeq": true, "ifneq": true}

// directive reads a directive that is no assignment and no conditional,
// and reports whether the line is one.
func (r *reader) directive(word, rest string) bool {
	switch word {
	case "include", "-include", "sinclude":
		r.ctx = nil
		names, why := r.expand(rest)
		if why != "" {
			r.makeOpaque(fmt.Sprintf("%s includes files whose names are computed %s", r.at(), why))
			return true
		}
		for _, n := range strings.Fields(names) {
			r.include(n, word != "include")
		}
	case "export", "unexport":
		r.exported(word, rest)
	case "vpath":
		r.expand(rest)
	case "load", "-load":
		r.makeOpaque(r.at() + " loads an object, which can define any variable or function")
	case "endef":
		r.fail(fmt.Errorf("%s: an endef with no define, which make stops on", r.at()))
	default:
		return false
	}
	return true
}

// exported reads an export or unexport of the variables names lists: make
// defines each it does not hold yet, simple and empty, unless the
// environment holds it (read.c, define_variable_global with recursive 0).
// After an undefine the name is simple for sure, unless a conditional make
// may skip holds the line; otherwise the environment may hold it, as a
// recursive variable (the #59 verify-8 review, H1). A variable that may
// be absent there (mayBeUndefined: set, or undefined, only inside a
// conditional make may skip) may be the simple one the export defines,
// so a += to it may expand its text there and then (verify 9, J1).
func (r *reader) exported(word, names string) {
	list, why := r.expand(names)
	switch {
	case why != "":
		r.end(fmt.Sprintf("%s exports variables whose names are computed %s", r.at(), why))
		return
	case strings.TrimSpace(list) == "":
		r.exportAll = word == "export"
		return
	}
	for _, n := range strings.Fields(list) {
		switch v := r.vars[n]; {
		case v == nil:
			r.set(n, &variable{recursive: true, simpleUnlessEnv: true, file: r.file, line: r.line, why: "unless the environment sets " + n + ", which the export at " + r.at() + " keeps"}, false)
		case v.undefined:
			maybe := r.condWhy() != ""
			r.set(n, &variable{recursive: maybe, simpleUnlessEnv: maybe, file: r.file, line: r.line}, false)
		case r.mayBeUndefined(n):
			maybe := *v
			maybe.simpleUnlessEnv = true
			r.vars[n] = &maybe
		}
		r.markExport(n, map[string]int{"export": 1, "unexport": -1}[word])
	}
}

// ruleLine reads raw, a logical line that is no assignment and no
// directive, as a rule line: targets, a : or ::, then prerequisites or a
// target-specific assignment, then after a ; the first recipe line.
func (r *reader) ruleLine(raw string) {
	s, stopAt := stop(raw, ";#")
	head, recipe := s, ""
	hasRecipe := false
	if stopAt >= 0 {
		head = s[:stopAt]
		hasRecipe = s[stopAt] == ';'
		recipe = s[stopAt+1:]
	}
	head = collapse(head)
	colon := topLevel(head, ':')
	if colon < 0 {
		r.noColon(head)
		return
	}
	r.ctx = r.rule(head[:colon], head[colon+1:], recipe, hasRecipe)
	if hasRecipe && r.ctx != nil && r.ctx.unsure == "" {
		r.addRecipe(recipe)
	}
}

// noColon reads a rule line with no : outside a reference: one that
// expands to nothing, such as $(info ...), is passed over, and one that
// expands to a rule is read as one; anything else stops make. GNU make
// reads an = there as an assignment's, bmake a ! as a rule's operator,
// and bmake stops on a line such as V + = a, which is neither (every
// release, the #59 fix-5 seat's seed 9191).
func (r *reader) noColon(head string) {
	text, why := r.expand(head)
	operator := "="
	if !r.s.dialect.functions {
		operator = "!"
	}
	switch {
	case why != "":
		r.unsure(fmt.Sprintf("the line at %s expands %s, which may make it a rule", r.at(), why))
		r.makeOpaque(fmt.Sprintf("the line at %s expands %s, which may make it a rule, an assignment, or a line make stops on", r.at(), why))
	case strings.TrimSpace(text) == "":
		return
	case strings.Contains(text, ":") || strings.Contains(text, operator):
		r.unsure(fmt.Sprintf("the line at %s is a rule only once expanded", r.at()))
	default:
		r.fail(fmt.Errorf("%s: a line that is no rule, assignment or directive, which make stops on as a missing separator", r.at()))
	}
}

// unsure marks which targets the rules name as unknown, for why, and the
// recipe lines that follow as lines the plugin cannot place.
func (r *reader) unsure(why string) {
	if r.unsureTargets == "" {
		r.unsureTargets = why
	}
	r.ctx = &ruleCtx{unsure: why}
}

// topLevel is the offset of the first c in s outside a reference, or -1.
func topLevel(s string, c byte) int {
	for i := 0; i < len(s); {
		switch s[i] {
		case '$':
			i = skipReference(s, i)
			continue
		case c:
			return i
		}
		i++
	}
	return -1
}

// rule reads a rule line split at its first colon into the targets before
// it and what follows, and returns the context its recipe lines add to:
// none for a target-specific assignment, whose value make takes with the
// ; and recipe after it (read.c, semip).
// When the line as written has no ;, hasRecipe unset, make looks for one
// in the expanded prerequisites, and what follows it is the first recipe
// line. A prerequisite list errata cannot see may hold a colon where the
// part it does see holds one, which makes the rule a static pattern rule.
func (r *reader) rule(targets, after, recipe string, hasRecipe bool) *ruleCtx {
	double := strings.HasPrefix(after, ":")
	if double {
		after = after[1:]
	}
	targets = strings.TrimRight(targets, " \t")
	grouped := strings.HasSuffix(targets, "&")
	names, why := r.expand(strings.TrimSuffix(targets, "&"))
	why = escaped(names, why, "target")
	if why != "" {
		r.unsure(fmt.Sprintf("the targets of the rule at %s are computed %s", r.at(), why))
		return r.ctx
	}
	if r.targetAssignment(strings.Join(strings.Fields(names), " "), after, recipe, hasRecipe) {
		return nil
	}
	prereqs, pwhy := r.expand(after)
	pwhy = escaped(prereqs, pwhy, "prerequisite")
	if pwhy != "" {
		return r.unknownRule(strings.Fields(names), after, prereqs, pwhy, hasRecipe, double)
	}
	prereqs, recipe, semi := expandedRecipe(prereqs, hasRecipe)
	ctx := r.addRule(strings.Fields(names), r.prereqs(prereqs), double)
	if grouped && len(ctx.rules) > 0 {
		r.grouped = append(r.grouped, ctx.rules[0])
	}
	if semi {
		r.ctx = ctx
		r.addRecipe(recipe)
	}
	return ctx
}

// targetAssignment reads after, the text after a rule's colon, as a
// target-specific assignment for the targets names, and reports whether
// it is one. make takes the ; and the recipe after it into the value.
func (r *reader) targetAssignment(names, after, recipe string, hasRecipe bool) bool {
	a, ok := parseAssignment(strings.TrimLeft(after, " \t"))
	if !ok || a.define {
		return false
	}
	if hasRecipe {
		a.value += ";" + recipe
	}
	r.scope(names, a)
	return true
}

// unknownRule records a rule of the targets names whose prerequisites,
// after as written, expand to prereqs, which errata cannot see whole
// (pwhy): they are not literal, a colon in them may make it a static
// pattern rule, and a ; in them starts the recipe, so no line of that is
// literal either.
func (r *reader) unknownRule(names []string, after, prereqs, pwhy string, hasRecipe, double bool) *ruleCtx {
	r.unknownStatic(after)
	r.unknownStatic(prereqs)
	ctx := r.addRule(names, same([]prereq{{text: strings.TrimSpace(after), why: pwhy}}), double)
	if _, recipe, semi := expandedRecipe(prereqs, hasRecipe); semi {
		ctx.why = fmt.Sprintf("a ; in the prerequisites at %s starts the recipe, and they expand %s", r.at(), pwhy)
		r.ctx = ctx
		r.addRecipe(recipe)
	}
	return ctx
}

// expandedRecipe splits prereqs, a rule's expanded prerequisites, at a ;
// no backslash quotes, which make takes for the start of the recipe when
// the line as written has none: the prerequisites, the recipe line, and
// whether there is one.
func expandedRecipe(prereqs string, hasRecipe bool) (string, string, bool) {
	if hasRecipe {
		return prereqs, "", false
	}
	s, semi := stop(prereqs, ";")
	if semi < 0 {
		return s, "", false
	}
	return s[:semi], s[semi+1:], true
}

// escaped is why, or when text is known and holds a backslash, which make
// reads as an escape in a target or prerequisite, why it is not literal.
func escaped(text, why, what string) string {
	if why == "" && strings.Contains(text, "\\") {
		return "as make reads a \\ in a " + what + " as an escape"
	}
	return why
}

// unknownStatic reads the colons of after, the text after a rule's first
// colon, when it expands to what the plugin cannot see: two more outside a
// reference stop make, and one makes a static pattern rule whose pattern
// make may stop on.
func (r *reader) unknownStatic(after string) {
	first := topLevel(after, ':')
	switch {
	case first < 0:
	case topLevel(after[first+1:], ':') >= 0:
		r.fail(fmt.Errorf("%s: a rule with more than two colons, which make stops on as multiple target patterns", r.at()))
	default:
		r.end(fmt.Sprintf("the static pattern rule at %s has a pattern computed from what errata cannot see, which make may stop on", r.at()))
	}
}

// prereqs are the prerequisites text gives each of names, as make expanded
// it, as a function of the target: a static pattern rule's, its second :
// apart, are made from its pattern for each target.
func (r *reader) prereqs(text string) func(string) []prereq {
	why := ""
	if r.secondExpand && strings.Contains(text, "$") {
		why = first(why, "as make expands the prerequisites again under .SECONDEXPANSION")
	}
	if strings.Contains(text, "\n") {
		why = first(why, "as make keeps a newline the expansion leaves inside a prerequisite's name")
	}
	pattern, rest, static := strings.Cut(text, ":")
	switch {
	case !static:
		return same(splitPrereqs(text, why))
	case strings.Contains(rest, ":"):
		r.fail(fmt.Errorf("%s: a rule with more than two colons, which make stops on as multiple target patterns", r.at()))
		return same(nil)
	case len(strings.Fields(pattern)) != 1:
		r.fail(fmt.Errorf("%s: a static pattern rule with more than one target pattern, which make stops on", r.at()))
		return same(nil)
	case !strings.Contains(pattern, "%"):
		r.fail(fmt.Errorf("%s: the static pattern rule's target pattern %s holds no %%, which make stops on", r.at(), strings.TrimSpace(pattern)))
		return same(nil)
	}
	return func(target string) []prereq { return staticPattern(target, strings.TrimSpace(pattern), rest, why) }
}

// same is the function that gives every target list.
func same(list []prereq) func(string) []prereq {
	return func(string) []prereq { return list }
}

// scope records a target-specific or pattern-specific assignment a, for
// the targets names, as written: make applies it in their recipes and
// those of their prerequisites, never where it reads the files.
func (r *reader) scope(names string, a assignment) {
	name, why := r.expand(strings.TrimSpace(a.name))
	if why != "" {
		r.makeOpaque(fmt.Sprintf("%s sets a target-specific variable whose name is computed %s", r.at(), why))
		return
	}
	if name == ".EXTRA_PREREQS" {
		r.extraPrereqs = r.at()
	}
	switch a.op {
	case ":=", "::=", ":::=":
		r.expand(a.value)
	case "!=":
		r.expand(a.value)
		r.shellRuns()
	}
	r.scoped[name] = append(r.scoped[name], scopedValue{targets: names, text: a.value, file: r.file, line: r.line})
}
