package makefile

import (
	"fmt"
	"path"
	"slices"
	"strings"

	// The tests name a helper sent.
	sentfiles "github.com/f-klement/errata/internal/plugin/sent"
)

// maxDepth is how deep includes may nest. make itself has no bound, and
// a file that includes itself runs it out of memory.
const maxDepth = 64

// expandCost is how many bytes the expansions of one read may pass over
// for each byte of max_bytes. A file that expands each value a few times
// passes over a few times its size; one whose variables double each other
// passes the bound.
const expandCost = 64

// reader reads a Makefile and the files it includes as make does, line by
// line, into the variables and rules make holds once it has read them.
type reader struct {
	s       spec
	files   *sentfiles.Files
	dir     string
	vars    map[string]*variable
	scoped  map[string][]scopedValue
	slots   map[string]*slots
	targets map[string]*target
	order   []string

	// conds are the conditionals open in the file being read, each where
	// it opens; the reader reads both branches of each.
	conds []string
	// ctxs are the rule contexts of the conditionals open in the file
	// being read, one for each of conds.
	ctxs []condCtx
	// outer are the conditionals open in the files that include the one
	// being read.
	outer []string
	// branches are the branch of each conditional open, outer ones
	// first, each a serial of its own, so a rule knows the branch it
	// stands in.
	branches []int
	serial   int
	// ctx is the rule whose recipe a line that starts with a tab adds to:
	// nil outside a rule, and unsure where the plugin cannot tell.
	ctx *ruleCtx

	// opaque says why every value is unknown, once a line that could
	// change a value set before it is read; unsureTargets why which
	// targets the rules name is unknown.
	opaque, unsureTargets string
	err                   error
	// pastEnd marks err as a stop make reaches only after the end of the
	// reading, which the values before the end stand through.
	pastEnd bool

	// ended says why the reading ended, at the line read as step
	// endStep: the first construct errata does not model, such as a
	// shell, or a line make may stop on. A value set before it stays
	// literal, and every value set at it or after it is not (endWhy).
	ended   string
	endStep int
	// step counts the lines read, across every file, so a value knows
	// whether the end of the reading stood before it.
	step int
	// bound counts, by name, the loops open that give the variable each
	// word of their list: a .for, $(foreach ...) or $(let ...). A
	// reference to one is not literal there, whatever the global of
	// that name holds.
	bound map[string]int
	// gen counts the changes to what an expansion may read, so shellEnv
	// expands the environment once while none changes (envGen, gen+1
	// once it has).
	gen    int
	envGen int
	// absent are the includes of files the repository does not hold,
	// which make reads as absent unless a rule may make one; noDepend is
	// the depend file bmake would read once it has read the makefiles,
	// when the repository does not hold it.
	absent   []absentInclude
	noDepend string
	// wrote is where make first ran a shell or wrote a file while it
	// read, after which a file it reads may not be the repository's.
	wrote string
	// searched is where a bsd .PATH or .SYSPATH rule first stands, after
	// which bmake looks for an included file in the directories it names.
	searched string

	expanding      map[string]bool
	spent, budget  int64
	maxText, depth int
	file           string
	line           int
	read           []string
	secondExpand   bool
	exportAll      bool
	// deep is set once includes nest past maxDepth: the read then stops
	// or is unknown, and reads no more includes, so a file that includes
	// itself twice inside a conditional does not fan out.
	deep bool
	// maybe counts the arguments being expanded that make may not expand,
	// such as the branches of an $(if ...) whose condition errata cannot
	// see: what would stop make there makes every value unknown.
	maybe        int
	grouped      []*rule
	extraPrereqs string
	// snapping is set while the reader expands .EXTRA_PREREQS as make does
	// once it has read the files (snapExtra).
	snapping bool
}

// newReader is a reader of files for s, the request's files, each read
// at most maxBytes together.
func newReader(s spec, files *sentfiles.Files, dir string, maxBytes int64) *reader {
	return &reader{s: s, files: files, dir: dir, vars: map[string]*variable{}, scoped: map[string][]scopedValue{}, slots: map[string]*slots{},
		targets: map[string]*target{}, expanding: map[string]bool{}, budget: maxBytes * expandCost,
		maxText: int(min(maxBytes, 1<<30)), bound: map[string]int{}}
}

// at is where the reader is, as a message names it.
func (r *reader) at() string { return fmt.Sprintf("%s:%d", r.file, r.line) }

// fail records err, the first error of the read, where make would stop.
// Inside a conditional make may skip the line, so the reading ends there
// instead. Past the end of the reading, a stop is no error of the values
// before the end, and the reader reads on: bmake reads past every parse
// error, GNU make 4.4.1 past a variable that refers to itself in a
// shell's environment, and where make does stop, a line after it that
// sets a variable set before the end makes that value not literal, which
// is coarse but never wrong (the #59 verify-7 review, G2).
func (r *reader) fail(err error) {
	switch site := r.condSite(); {
	case r.ended != "":
	case site != "":
		r.end(fmt.Sprintf("%v, unless the conditional at %s skips it", err, site))
	case r.maybe > 0:
		r.end(fmt.Sprintf("%v, if make expands it", err))
	case r.err == nil:
		r.err = err
	}
}

// limit stops the read at err, a bound of errata's own, such as the bytes
// one expansion may give, rather than a line make stops on. Before the
// end of the reading it is a stop as fail records one. Past the end the
// reader cannot read on to see what a later line sets, so the read stops
// with err, which the reply gives.
func (r *reader) limit(err error) {
	if r.ended == "" {
		r.fail(err)
	} else if r.err == nil {
		r.err = err
	}
}

// makeOpaque marks every value unknown, for why: a line that may change a
// value set before it, such as $(eval ...), or the way make reads one.
func (r *reader) makeOpaque(why string) {
	if r.opaque == "" {
		r.opaque = why
	}
}

// end ends the reading at the line being read, for why: a construct
// errata does not model, whose effects reach only the lines after it, or
// a line make may stop on. The first end counts.
func (r *reader) end(why string) { r.endAt(r.step, why) }

// endAt ends the reading at the line read as step, for why, unless it
// ended before.
func (r *reader) endAt(step int, why string) {
	if r.ended == "" || step < r.endStep {
		r.ended, r.endStep = why, step
	}
}

// endWhy is why a value set at the line read as step is not literal: the
// reading ended at it or before it, for that reason. "" when it did not.
func (r *reader) endWhy(step int) string {
	if step < r.endStep {
		return ""
	}
	return r.ended
}

// spend counts n bytes of expansion against the read's budget.
func (r *reader) spend(n int) {
	r.spent += int64(n)
	if r.spent > r.budget && r.err == nil {
		r.err = fmt.Errorf("expanding the files passes %d bytes for each byte of max_bytes; raise max_bytes", expandCost)
	}
}

// condCtx is the rule context around one conditional: the context it
// opened in, which each branch starts from, since make reads one branch
// alone, and the context each branch closed so far ended in.
type condCtx struct {
	entry *ruleCtx
	ends  []*ruleCtx
	other bool
	// loop marks a bsd .for, which only an .endfor closes and which takes
	// no .else or .elif; vars are its variables, bound while it is open.
	loop bool
	vars []string
}

// open opens a conditional at the reader's place, in its first branch.
func (r *reader) open() {
	r.ctxs = append(r.ctxs, condCtx{entry: r.ctx})
	r.conds = append(r.conds, r.at())
	r.serial++
	r.branches = append(r.branches, r.serial)
}

// otherBranch starts the next branch of the innermost conditional, and
// reports false when none is open in the file.
func (r *reader) otherBranch() bool {
	if len(r.conds) == 0 {
		return false
	}
	r.serial++
	r.branches[len(r.branches)-1] = r.serial
	c := &r.ctxs[len(r.ctxs)-1]
	c.ends, c.other = append(c.ends, r.ctx), true
	r.ctx = c.entry
	return true
}

// close closes the innermost conditional, and reports false when none is
// open in the file.
func (r *reader) close() bool {
	if len(r.conds) == 0 {
		return false
	}
	site := r.conds[len(r.conds)-1]
	r.conds = r.conds[:len(r.conds)-1]
	r.branches = r.branches[:len(r.branches)-1]
	c := r.ctxs[len(r.ctxs)-1]
	r.ctxs = r.ctxs[:len(r.ctxs)-1]
	r.bind(c.vars, -1)
	ends := append(slices.Clip(c.ends), r.ctx)
	if !c.other {
		ends = append(ends, c.entry)
	}
	r.ctx = ends[0]
	for _, e := range ends[1:] {
		if e != ends[0] {
			r.ctx = &ruleCtx{unsure: fmt.Sprintf("a line that starts with a tab after the conditional at %s may be a recipe line or not, as the branch make reads may leave a rule open or not", site)}
		}
	}
	return true
}

// branch is the serial of the branch the reader stands in, 0 outside any
// conditional.
func (r *reader) branch() int {
	if len(r.branches) == 0 {
		return 0
	}
	return r.branches[len(r.branches)-1]
}

// bind binds each of names, by += 1, or unbinds it, by -1: a loop opens
// or closes that gives it each word of its list.
func (r *reader) bind(names []string, by int) {
	for _, n := range names {
		r.bound[n] += by
	}
	if len(names) > 0 {
		r.gen++
	}
}

// readCost is the least a read of a file counts against the budget, so
// many reads of small files are bounded as one of a large file is.
const readCost = 1024

// readFile reads the file name, whose bytes are data, line by line. Each
// read counts its bytes against the budget, as make reads a file again
// each time an include names it.
func (r *reader) readFile(name string, data []byte) {
	r.spend(max(len(data), readCost))
	if r.err != nil {
		return
	}
	if err := checkText(name, data); err != nil {
		r.limit(err)
		return
	}
	r.read = append(r.read, name)
	outer, ctxs := r.conds, r.ctxs
	r.outer = append(r.outer, outer...)
	r.conds, r.ctxs = nil, nil
	lines := splitLogical(string(data))
	for i := 0; i < len(lines) && r.err == nil; i++ {
		r.file, r.line = name, lines[i].line
		r.step++
		i = r.s.dialect.line(r, lines, i)
	}
	if len(r.conds) > 0 && r.err == nil {
		r.err = fmt.Errorf("%s: the conditional opened at %s has no endif, which make stops on", name, r.conds[len(r.conds)-1])
	}
	r.conds, r.ctxs = outer, ctxs
	r.outer = r.outer[:len(r.outer)-len(outer)]
}

// include reads the file name names, from the directory make runs in, as
// an include line at the reader's place asks: optional for -include. A
// file outside the repository, and one errata does not send, make every
// value unknown, since either may set any variable; one the repository
// does not hold is absent (missing).
func (r *reader) include(name string, optional bool) {
	at := r.at()
	p, err := sentfiles.Name(r.dir, name)
	switch {
	case r.deep:
		r.makeOpaque(fmt.Sprintf("%s includes %s after includes nested deeper than %d, past which errata reads no include", at, name, maxDepth))
	case err != nil:
		r.makeOpaque(fmt.Sprintf("%s: %v", at, err))
	case strings.ContainsAny(name, "*?["):
		r.includeGlob(at, p, optional)
	default:
		r.includePath(at, p, optional)
	}
}

// includeGlob reads the files the pattern p matches, in sorted order, as
// make globs the names an include line gives. It reads them only when the
// spec's includes list p, or a * in its directory, so errata sent every
// file it matches; otherwise every value is unknown. A pattern that
// matches no file is read as the name itself, as make does.
func (r *reader) includeGlob(at, p string, optional bool) {
	if !r.s.listedPattern(p) {
		r.makeOpaque(fmt.Sprintf("%s includes %s, whose matches errata cannot list unless includes names that pattern or %s", at, p, path.Join(path.Dir(p), "*")))
		return
	}
	var names []string
	for _, f := range r.files.Names() {
		if ok, _ := path.Match(p, f); ok && (!strings.HasPrefix(path.Base(f), ".") || strings.HasPrefix(path.Base(p), ".")) {
			names = append(names, f)
		}
	}
	if len(names) == 0 {
		r.missing(at, p, optional)
		return
	}
	slices.Sort(names)
	for _, f := range names {
		r.includePath(at, f, optional)
	}
}

// includePath reads the file at p, from the top of the repository. bmake
// keeps one open rule across an include, which an assignment in the file
// closes and a rule there replaces (parse.c, no FinishDependencyGroup at
// an include or at its end), so the bsd dialect leaves the context as the
// file leaves it.
func (r *reader) includePath(at, p string, optional bool) {
	f, ok := r.files.File(p)
	data := f.Data
	switch {
	case r.deep:
	case r.wrote != "":
		r.makeOpaque(r.rewritten(at, p))
	case ok && r.depth >= maxDepth:
		r.deep = true
		r.limit(fmt.Errorf("%s: includes nest deeper than %d", at, maxDepth))
	case ok:
		r.depth++
		file, line, ctx := r.file, r.line, r.ctx
		r.readFile(p, data)
		r.file, r.line = file, line
		if r.s.dialect.functions {
			r.ctx = ctx
		}
		r.depth--
	default:
		r.missing(at, p, optional)
	}
}

// missing reads an include of the file p that errata did not send. One
// the spec does not list may be in the repository, so every value is
// unknown, and the message says to list it. One the spec lists is not in
// the repository, and make reads it as a fresh checkout's plain make does:
// absent (checkAbsent).
//
// bmake drops the script lines that follow such an include, as it drops
// those of a rule that names no target, where the rule before it stays
// open across an include it reads (the #59 fix-6 seat's probes i1 to i9,
// on 20200710, 20251111, 20260704 and 20261212).
func (r *reader) missing(at, p string, optional bool) {
	switch {
	case !r.s.listed(p):
		r.makeOpaque(fmt.Sprintf("%s includes %v: add %s to includes", at, &sentfiles.NotSent{Name: p}, p))
		return
	case r.searched != "":
		r.makeOpaque(fmt.Sprintf("%s includes %s, which is not beside it, so bmake looks for it in the directories the rule at %s adds", at, p, r.searched))
		return
	}
	r.absent = append(r.absent, absentInclude{at: at, path: p, plain: !optional, step: r.step, cond: r.condSite()})
	if !r.s.dialect.functions && r.ctx != nil {
		r.ctx = &ruleCtx{none: true, at: at, branch: r.branch()}
	}
}

// absentInclude is an include of a file the repository does not hold:
// where it stands, the file, whether make stops without it (an include
// with no - or s), the line it was read at, and the conditional open
// there, if any.
type absentInclude struct {
	at, path, cond string
	plain          bool
	step           int
}

// maker is where a rule stands that may make name, which the repository
// does not hold, for an include of it: one makes finds, or under GNU a
// .DEFAULT rule with a recipe, which make runs for a file no rule makes
// and then reads what it made (the #59 verify-7 review, G3, probes r09,
// r12 and r13 on GNU make 4.4.1).
func (r *reader) maker(name string) string {
	if why := r.makes(name); why != "" {
		return why
	}
	if d := r.targets[".DEFAULT"].recipe(r.s.dialect.firstRecipe); d != nil {
		return "the .DEFAULT rule at " + d.at
	}
	return ""
}

// checkAbsent reads the includes of files the repository does not hold,
// once every rule is read. GNU make makes such a file from a rule that may
// make it, and reads it, which errata cannot see. Otherwise make skips an
// optional one, -include, sinclude, .-include, .sinclude or .dinclude, and
// stops at a plain one, once it has read the files.
func (r *reader) checkAbsent() {
	for _, a := range r.absent {
		if why := r.maker(strings.TrimPrefix(a.path, r.dir+"/")); why != "" && r.s.dialect.functions {
			r.makeOpaque(fmt.Sprintf("%s includes %s, which the repository does not hold, and make may make it from %s and read it", a.at, a.path, why))
			return
		}
		if !a.plain {
			continue
		}
		err := fmt.Errorf("%s: includes %s, which the repository does not hold, and make stops without it", a.at, a.path)
		switch {
		case a.cond != "":
			r.endAt(a.step, fmt.Sprintf("%v, unless the conditional at %s skips it", err, a.cond))
		case r.err == nil:
			r.err, r.pastEnd = err, r.endWhy(a.step) != ""
		}
	}
}

// checkGrouped stops the read at a rule of grouped targets, &:, that has
// no recipe, as make stops on one; one inside a conditional ends the
// reading there, since make may skip it.
func (r *reader) checkGrouped() {
	for _, ru := range r.grouped {
		switch {
		case ru.recipes:
		case ru.why != "":
			r.endAt(ru.step, fmt.Sprintf("the grouped targets at %s have no recipe, which make stops on if it reads them", ru.at))
		case r.err == nil:
			r.err, r.pastEnd = fmt.Errorf("%s: grouped targets with no recipe, which make stops on", ru.at), r.endWhy(ru.step) != ""
		}
	}
}

// remade makes every value unknown when a rule could make a file the
// reader read: make then makes it before it reads it, and reads it again.
func (r *reader) remade() {
	for _, f := range r.read {
		name := strings.TrimPrefix(f, r.dir+"/")
		if why := r.makes(name); why != "" {
			r.makeOpaque(fmt.Sprintf("make may make %s before it reads it, from %s", f, why))
			return
		}
	}
}

// makes is where a rule with a recipe that could make name stands, the
// first of its explicit rule and a pattern rule that matches it, or "".
func (r *reader) makes(name string) string {
	if t := r.targets[name]; t != nil && t.recipe(r.s.dialect.firstRecipe) != nil {
		return t.recipe(r.s.dialect.firstRecipe).at
	}
	for _, n := range r.order {
		if strings.Contains(n, "%") && matches(n, name) && r.targets[n].recipe(r.s.dialect.firstRecipe) != nil {
			return "the pattern rule at " + r.targets[n].recipe(r.s.dialect.firstRecipe).at
		}
	}
	return ""
}

// matches reports whether pattern, with one %, matches name.
func matches(pattern, name string) bool {
	pre, post, _ := strings.Cut(pattern, "%")
	return len(name) >= len(pre)+len(post) && strings.HasPrefix(name, pre) && strings.HasSuffix(name, post)
}
