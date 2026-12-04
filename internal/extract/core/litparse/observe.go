package litparse

import (
	"slices"
	"strings"
)

// observer watches every token of the file for a name the file changes
// after it is assigned: a name followed, through members and indices, by an
// assignment, such as X += 1, X["k"] = 1 or X.y = 1; a name whose member is
// called, such as X.append(1); a name a Rebind word binds anew, such as
// def X or for X in; and every name an import binds. The parser marks each
// such name of the root computed, unless the statement is one that sets it.
type observer struct {
	// taints are the statements that change each name, in order, each once.
	taints map[string][]int
	cur    *chain  // the chain being read, nil for none
	saved  []chain // the chains an index [...] interrupts, innermost last
	rebind bool    // the next name is bound anew
	all    bool    // every name to the end of the statement is bound anew
	text   string  // the dotted name the chain has read, such as table.insert
	arg    bool    // a Mutators call just opened: the name after it changes
	// listed are the chains a list of names, a, b = 1, 2, has read before
	// the chain being read, which an assignment after them changes too.
	listed []chain
	// bump is whether a ++ or -- before the next name changes it, and
	// splat whether a * before it lists it, as Python's a, *b = 1, 2.
	bump, splat bool
	// item is whether the statement holds one of the row's Items, writes
	// whether one of its Writers, and loose whether it holds anything but
	// a plain argument.
	item, writes, loose bool
	// lookup is the command of the row's Lookups being read, compile the
	// one of its Compilers, and loads whether that one was given a Loads
	// parameter.
	lookup, compile scan
	loads           bool
	// groups are the brackets open that may hold the names one assignment
	// sets, as [a, b] = 1, 2 and list($a, $b) = ..., innermost last, and
	// inside the names read in them, which the assignment after a group's
	// close changes.
	groups []group
	inside []string
}

// group is a bracket open that may hold names an assignment sets: depth is
// the brackets open with it, from where its names start in inside, and
// bumped whether a ++ or -- before it changes them.
type group struct {
	depth, from int
	bumped      bool
}

// chain is a name and the members and indices after it so far. Self is
// whether the name is a word of the row's Selves, as this or self, whose
// first member, first, a change to the chain changes too.
type chain struct {
	name  string
	state uint8
	depth int // for a saved chain, the brackets open before its index
	self  bool
	first string
	// members counts the members read after the name, and last is the
	// latest of them.
	members int
	last    string
	// lead is whether the chain starts where a list of names may: a
	// statement, a line or a block's body, outside any other bracket.
	lead bool
	// bumped is whether a ++ or -- before the chain changes it.
	bumped bool
}

// The states of a chain.
const (
	sHead    uint8 = iota // the name
	sDot                  // a . after it, before a member
	sMember               // a member
	sIndexed              // an index's ]
)

// end ends the statement: nothing carries into the next.
func (o *observer) end() {
	o.cur, o.saved, o.rebind, o.all, o.listed = nil, o.saved[:0], false, false, o.listed[:0]
	o.bump, o.splat, o.groups, o.inside = false, false, o.groups[:0], o.inside[:0]
	o.item, o.writes, o.loose, o.lookup, o.compile, o.loads = false, false, false, scan{}, scan{}, false
}

// assigns are the operators that change the name before them.
var assigns = map[string]bool{
	"=": true, ":=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, ".=": true, "|=": true,
	"&=": true, "^=": true, "<<=": true, ">>=": true, "**=": true, "??=": true, "||=": true, "&&=": true,
	"//=": true, "++": true, "--": true, "<<": true,
}

// observe reads t, the token the parser moves past.
func (p *parser) observe(t token) {
	o := &p.obs
	bump := o.bump
	if t.kind != tIdent {
		o.bump, o.splat = false, false // a mark sets them again
	}
	p.setters(t, p.prev)
	p.items(t)
	p.lookups(t)
	p.compiles(t)
	if t.kind == tString && !p.inner {
		p.interpolated(p.t.data, 0, t.span)
	}
	switch t.kind {
	case tIdent:
		p.observeIdent(t)
	case tPunct:
		p.observePunct(t)
	case tOpen:
		p.observeOpen(t, bump)
	case tClose:
		p.observeClose(t)
	default:
		o.cur, o.arg, o.listed = nil, false, o.listed[:0]
	}
}

// setters reads t, prev standing before it, for a command that may set
// any name: one of the row's Setters, as Set-Variable a 1, or a string a
// word processes, whose code the reader does not read; the call operator
// before a command the reader cannot name; and one of its Definers, past
// which any command may be a setter.
func (p *parser) setters(t, prev token) {
	if slices.ContainsFunc(p.syn.Setters, func(w string) bool { return p.setter(t, prev, w) }) || p.processed(t, prev) {
		p.setsAny()
	}
	if p.callsUnnamed(t) {
		p.runs(p.peek())
	}
	if p.defines(t, prev) || p.reflects(t, prev) {
		p.every = true // Set-Alias s Set-Variable makes s a setter
	}
}

// runs notes what the command a call operator or a Source before n runs
// may change: a command the file computes may be a Definer, so any name
// anywhere; a block, a bare word or a script file, the names before it.
func (p *parser) runs(n token) {
	if p.builtName(n) {
		p.every = true
		return
	}
	p.setsAny()
}

// builtName reports whether n, after a call operator or a Source, starts
// a command's name the file computes: anything but a block, a bare word or
// a string that names a command or a script file.
func (p *parser) builtName(n token) bool {
	switch {
	case p.t.is(n, "{"):
		return false
	case n.kind == tString:
		return !p.namesCommand(n)
	}
	return !p.bare(n)
}

// bare reports whether a bare word starts at n: bytes up to a blank or a
// mark that ends a command's name, with no variable, string, escape,
// splat or wildcard in them, as git, ./b.ps1 or C:\b\c.ps1.
func (p *parser) bare(n token) bool {
	rest := p.src[n.start:]
	if end := strings.IndexAny(rest, " \t\r\n;|&(){},"); end >= 0 {
		rest = rest[:end]
	}
	return rest != "" && !strings.ContainsAny(rest, "$'\"`@*?["+typographicQuotes)
}

// namesCommand reports whether n, a string with nothing glued after it,
// names a command the reader reads, its text holding no variable, escape
// or wildcard, as & 'git' or & 'Set-Variable', which the Definers match
// too; or a script file, its text ending in .ps1 or .psm1, which pwsh 7.7
// resolves to no cmdlet, alias or function the file does not define, as
// & 'Set-Alias.ps1' or . "$PSScriptRoot\defs.ps1". What a file it runs
// defines is outside the file read, as an import's is.
func (p *parser) namesCommand(n token) bool {
	if n.end < len(p.src) && !strings.ContainsRune(" \t\r\n;|&)}", rune(p.src[n.end])) {
		return false
	}
	s := strings.TrimRight(p.src[n.start:n.end], "'\"\r\n"+typographicQuotes)
	return !strings.ContainsAny(s, "$`*?[") || foldsSuffix(s, ".ps1") || foldsSuffix(s, ".psm1")
}

// foldsSuffix reports whether s ends with w, folded.
func foldsSuffix(s, w string) bool {
	return len(s) >= len(w) && foldsTo(s[len(s)-len(w):], w)
}

// defines reports whether t, prev standing before it, is one of the row's
// Definers, but no type constraint's type, or in a Commands row part of a
// command's name the reader cannot read as written, which may be any of
// them.
func (p *parser) defines(t, prev token) bool {
	return slices.ContainsFunc(p.syn.Definers, func(w string) bool { return p.definer(t, prev, w) }) && !p.constraint(t) ||
		p.syn.Commands && p.unreadName(t, prev)
}

// observeIdent reads t, a name or a word: an Exits word or a control
// inside a statement at the top, a name a Rebind word binds, the name a Mutators call
// changes, a chain's member, or the start of a chain.
func (p *parser) observeIdent(t token) {
	o := &p.obs
	p.exitIn(t) // if ($c) { exit }
	name := p.key(t)
	if p.rebinds(t, name) {
		return
	}
	if o.arg {
		o.taint(name, p.stmt) // table.insert(deps, 'b') changes deps
	}
	o.arg = false
	if o.cur != nil && o.cur.state == sDot {
		p.observeMember(name)
		return
	}
	p.observeName(t, name)
}

// setter reports whether t, a word or a string after prev, is w, one of
// the row's Setters: a word or a string that starts with w, a drive; after
// a dash glued to it, a parameter's name w writes with its dash; and
// otherwise a command's name, which no parameter's is, as -ScriptBlock.
func (p *parser) setter(t, prev token, w string) bool {
	if strings.HasSuffix(w, ":") {
		return p.onDrive(t, w, false)
	}
	param, ok := strings.CutPrefix(w, "-")
	dashed := t.glued && p.t.is(prev, "-")
	if !ok {
		return !dashed && p.commandNamed(t, w)
	}
	return dashed && p.parameter(t, param)
}

// parameter reports whether t is the parameter's name param, written
// without its dash; a * in param matches any name that starts with the
// part before it and, past that, starts the name param spells without the
// *, as exp*andproperty matches exp, expand and expandproperty.
func (p *parser) parameter(t token, param string) bool {
	pre, rest, ok := strings.Cut(param, "*")
	text := p.t.text(t)
	if !ok {
		return foldsTo(text, param)
	}
	full := pre + rest
	return len(text) >= len(pre) && foldsTo(text[:len(pre)], pre) && (rest == "" || len(text) <= len(full) && foldsTo(text, full[:len(text)]))
}

// onDrive reports whether t, a word or a string, starts with the drive w,
// as variable:a or 'variable:a' do, and when vars is set a variable on it,
// as $alias:s or ${alias:s}. A string is matched past its quotes, the
// typographic ones PowerShell reads as quotes among them.
func (p *parser) onDrive(t token, w string, vars bool) bool {
	s := p.src[t.start:]
	switch {
	case t.kind == tString:
		s = strings.TrimLeft(p.src[t.start:t.end], "@'\""+typographicQuotes)
	case vars && p.variable(t):
		s = strings.TrimPrefix(s[1:], "{")
	}
	return len(s) >= len(w) && foldsTo(s[:len(w)], w)
}

// items reads t in a row with Items: one of the Locations, past which
// a relative path may stand on the variable drive; one of the Items; or
// an argument that is not plain. A statement that holds one of the Items
// may set any name when it holds an argument that is not plain, as
// Set-Item $p 'b', or a Locations command stands before it.
func (p *parser) items(t token) {
	o := &p.obs
	if len(p.syn.Items) == 0 {
		return
	}
	switch {
	case p.commandOf(t, p.syn.Locations):
		p.moved = true
	case p.commandOf(t, p.syn.Items):
		o.item = true
		o.writes = o.writes || p.commandOf(t, p.syn.Writers)
	case !p.plain(t):
		o.loose = true
	}
	p.itemSets()
}

// itemSets notes what an Items statement may change once it holds an
// argument that is not plain, or a Locations command stood before it:
// any name assigned before it, or with one of the Writers, which may
// define an alias or a function, any name anywhere.
func (p *parser) itemSets() {
	o := &p.obs
	switch {
	case !o.item || !o.loose && !p.moved:
	case o.writes:
		p.every = true
	default:
		p.setsAny()
	}
}

// lookups reads t in a row with Lookups: one of them starts a lookup, and
// in the lookup's own arguments anything but a plain argument or a block,
// as Get-Command $n, ForEach-Object ('Invoke'+'Script') or .ForEach($n),
// or a word that holds the row's Invokes, as ForEach-Object Invoke, may
// reach any command or member, a Definer among them.
func (p *parser) lookups(t token) {
	o := &p.obs
	switch {
	case p.looksUp(t):
		o.lookup = scan{on: true, depth: len(p.open), calls: p.callsLookup(t)}
		if p.member(p.prev) {
			o.lookup.depth++ // .ForEach(...)'s arguments stand in its bracket
		}
	case o.lookup.inHash(p):
		p.every = p.every || !p.hashPart(t, o.lookup.hash)
	case o.lookup.arg(p, t) && p.lookupArg(t):
		p.every = true
	}
}

// lookupArg reads t, an argument of the lookup being read, and reports
// whether it gives a name the reader cannot read: anything but a plain
// argument, a block or a calculated property, whose parts hashPart reads
// from here on; a word that holds the row's Invokes; or a member a Calls
// lookup calls that is not one of Pure.
func (p *parser) lookupArg(t token) bool {
	if p.calculated(t) {
		p.obs.lookup.hash = len(p.open) + 1 // the depth inside its {
		return false
	}
	return p.runTimeArg(t) || t.kind == tIdent && p.invokeWord(t) || p.impureName(t)
}

// calculated reports whether t is the @ of a hashtable literal, glued
// to its {, as a calculated property @{n='p'; e={ $_.Name }}, whose parts
// hashPart reads. Any other @, a splat or an array, is not plain.
func (p *parser) calculated(t token) bool {
	n := p.peek()
	return p.t.is(t, "@") && n.glued && p.t.is(n, "{")
}

// inHash reports whether the token being read stands inside the
// hashtable literal s's arguments hold, and ends s's hold of it once it
// closes.
func (s *scan) inHash(p *parser) bool {
	if s.hash > 0 && len(p.open) < s.hash {
		s.hash = 0
	}
	return s.hash > 0
}

// hashPart reports whether t, inside a hashtable literal whose parts stand
// at depth, its { among them, names no member at run time: a plain key or
// value, an = or a ;, or a block, whose body a calculated property runs
// and the reader reads. A bracket of any other kind, as
// e=('PSVar'+'iable'), or a variable, as e=$n, is not.
func (p *parser) hashPart(t token, depth int) bool {
	n := len(p.open)
	switch {
	case n > depth+1 || n == depth+1 && t.kind != tOpen || t.kind == tClose:
		return true // inside a block or a bracket judged at its open
	case t.kind == tOpen:
		return p.src[t.start] == '{'
	}
	return p.plain(t) || p.t.is(t, "=") || p.t.is(t, ";")
}

// looksUp reports whether one of the row's Lookups starts at t.
func (p *parser) looksUp(t token) bool {
	return slices.ContainsFunc(p.syn.Lookups, func(w string) bool { return p.lookupAt(t, w) })
}

// lookupAt reports whether t is w, one of the row's Lookups: a parameter,
// written with its dash, of any command; written after a ., a member of
// that name glued to a ( after it, as .ForEach(; a mark or a keyword, as %
// or foreach, after a |; or a command anywhere but after a dash, where it
// is a parameter's name, as -Group.
func (p *parser) lookupAt(t token, w string) bool {
	if strings.HasPrefix(w, "-") {
		return p.setter(t, p.prev, w)
	}
	if m, ok := strings.CutPrefix(w, "."); ok {
		return p.memberLookupAt(t, m)
	}
	word := identStart(w[0]) && !slices.Contains(p.syn.Keywords, w)
	dashed := t.glued && p.t.is(p.prev, "-")
	return (word || p.t.is(p.prev, "|")) && !p.member(p.prev) && !dashed && p.commandNamed(t, w)
}

// memberLookupAt reports whether t is the member m after a ., glued to a (
// after it. The name may stand in quotes, as .'ForEach'( or ."ForEach"(,
// which pwsh calls as .ForEach( and pure trims as well.
func (p *parser) memberLookupAt(t token, m string) bool {
	n := p.peek()
	name := strings.Trim(p.src[t.start:t.end], "'\""+typographicQuotes)
	return p.t.is(p.prev, ".") && foldsTo(name, m) && n.glued && p.t.is(n, "(")
}

// scan is a command whose arguments the observer reads: on while the
// observer reads it, and depth the brackets open around its arguments.
type scan struct {
	on    bool
	depth int
	from  int // where its arguments start, past its name
	// calls is whether it is one of the row's Calls, and named whether
	// it has read the member's name or a block.
	calls, named bool
	// hash is the depth of the hashtable literal its own arguments hold,
	// as a calculated property, while the observer reads it, 0 for none.
	hash int
}

// arg reports whether t stands in the arguments of s, a command being
// read: an argument of its own, or a bracket that opens one. A | of its own,
// the close of a bracket around it, or a line end it does not go on past
// ends it.
func (s *scan) arg(p *parser, t token) bool {
	n := len(p.open)
	switch {
	case !s.on:
		return false
	case n < s.depth || n == s.depth && (p.t.is(t, "|") || p.endsCommand(t)):
		s.on = false
		return false
	case t.kind == tOpen:
		return n == s.depth+1
	}
	return n == s.depth && t.kind != tClose && t.start >= s.from
}

// nameEnd is where the command's name that starts at t ends: at the first
// blank or mark that ends a name, as after Add-Type.
func (p *parser) nameEnd(t token) int {
	if end := strings.IndexAny(p.src[t.start:], " \t\r\n;|(){}"); end >= 0 {
		return t.start + end
	}
	return len(p.src)
}

// endsCommand reports whether t, first on its line, starts a command of its
// own: neither an operator nor a backtick ends the line before it, as a
// , or a ` there goes on with the command.
func (p *parser) endsCommand(t token) bool {
	return t.line && !p.continues(t) && !p.t.is(p.prev, "`")
}

// runTimeArg reports whether t, an argument of a command or a bracket that
// opens one, gives a name the reader cannot read: any bracket but a block,
// or anything but a plain argument or a backtick that ends its line, which
// only goes on with the command.
func (p *parser) runTimeArg(t token) bool {
	switch {
	case t.kind == tOpen:
		return p.src[t.start] != '{'
	case p.t.is(t, "`"):
		return !p.peek().line
	}
	return !p.plain(t)
}

// compiles reads t in a row with Compilers: one of them starts a command
// that compiles, and in its own arguments anything but one of the row's
// Loads parameters and the plain names after it, as Add-Type
// -TypeDefinition $c or Add-Type 'class C {}', is code the file runs,
// which may define any command.
func (p *parser) compiles(t token) {
	o := &p.obs
	switch {
	case p.commandOf(t, p.syn.Compilers):
		o.compile, o.loads = scan{on: true, depth: len(p.open), from: p.nameEnd(t)}, false
	case !o.compile.arg(p, t) || p.t.is(t, "-"):
	case p.compiled(t):
		p.every = true
	}
}

// compiled reads t, an argument of a Compilers command, and reports
// whether it gives code: a parameter other than the row's Loads, or
// anything before one of them or not plain after it.
func (p *parser) compiled(t token) bool {
	o := &p.obs
	if t.glued && p.t.is(p.prev, "-") && p.loadsAssembly(t) {
		o.loads = true
		return false
	}
	return !o.loads || p.runTimeArg(t) || p.t.is(p.prev, "-")
}

// loadsAssembly reports whether t, a parameter's name, is one of the
// row's Loads.
func (p *parser) loadsAssembly(t token) bool {
	return slices.ContainsFunc(p.syn.Loads, func(w string) bool { return p.setter(t, p.prev, w) })
}

// reflects reports whether t, prev standing before it, in a row with
// Invokes, reaches code the reader cannot see: a member or a string that
// holds the Invokes word, as .Invoke( or 'InvokeScript', or a . or a ::
// that is no Source before a member named at run time, a variable, a
// bracket or a string that is not plain, as $o.$n( or $o.('a'+'b')(.
func (p *parser) reflects(t, prev token) bool {
	if p.syn.Invokes == "" {
		return false
	}
	held := t.kind == tString || t.kind == tIdent && p.member(prev)
	return held && p.holdsInvoke(t) || p.member(t) && p.namedAtRunTime(t) || p.impure(t)
}

// namedAtRunTime reports whether t, a member's mark, stands glued before a
// name the reader cannot read: a variable, a bracket other than a block,
// or a string that is not plain. A Source there runs, which runs reads.
// The file's end is glued to nothing, so a mark that ends the file names
// nothing.
func (p *parser) namedAtRunTime(t token) bool {
	n := p.peek()
	if !n.glued {
		return false
	}
	runTime := p.variable(n) || n.kind == tOpen && p.src[n.start] != '{' || n.kind == tString && !p.plain(n)
	return runTime && !p.sources(t)
}

// holdsInvoke reports whether t's text holds the row's Invokes word, in
// any case.
func (p *parser) holdsInvoke(t token) bool {
	return strings.Contains(strings.ToLower(p.src[t.start:t.end]), p.syn.Invokes)
}

// invokeWord reports whether t, a word, holds the row's Invokes word and is
// no part of a command's name the tokenizer split at a dash, as
// Invoke-Build is.
func (p *parser) invokeWord(t token) bool {
	dashed := t.start > 0 && p.src[t.start-1] == '-' || t.end < len(p.src) && p.src[t.end] == '-'
	return !dashed && p.syn.Invokes != "" && p.holdsInvoke(t)
}

// setsAny notes that the statement being read may set any name: every
// name assigned before it, and when a block holds it, which may run after
// any statement, every name of the file.
func (p *parser) setsAny() {
	p.star = p.stmt
	if slices.ContainsFunc(p.open, func(o opened) bool { return o.close == '}' }) {
		p.every = true
	}
}

// callsUnnamed reports whether t, in a Commands row, is the call operator
// & before a command the reader cannot name: anything but a bare word that
// starts with a name, which the Setters and the Definers name, or a block,
// which runs in a scope of its own. A word with a $, a string, a backtick
// or a wildcard in it, as & Set$v or & Set-'Variable', names a command
// built as it runs. An & after a >, as in 2>&1, redirects, and one that
// ends its line runs a job in a process of its own.
func (p *parser) callsUnnamed(t token) bool {
	if !p.syn.Commands || !p.t.is(t, "&") || strings.HasSuffix(p.t.text(p.prev), ">") {
		return false
	}
	n := p.peek()
	named := n.kind == tIdent && p.bare(n)
	return !named && !n.line && !p.t.is(n, "{") // the end of the file starts a line too
}

// commandOf reports whether one of the commands ws starts at t.
func (p *parser) commandOf(t token, ws []string) bool {
	return slices.ContainsFunc(ws, func(w string) bool { return p.commandNamed(t, w) })
}

// plain reports whether t is an argument a path reads as its text: a word,
// a string or a number with no variable, escape or wildcard in it, or one
// of the marks a path or a parameter is written with.
func (p *parser) plain(t token) bool {
	if t.kind == tPunct {
		return slices.Contains(pathMarks, p.t.text(t))
	}
	text := t.kind == tIdent || t.kind == tString || t.kind == tNumber
	return text && !strings.ContainsAny(p.src[t.start:t.end], "$`*?[")
}

// pathMarks are the marks a plain path or a parameter is written with, as
// -Path C:\a\b.txt or ../x.
var pathMarks = []string{"-", ",", ".", "..", "/", "\\", ":", "~"}

// typographicQuotes are the quotes past ASCII PowerShell reads as ' and "
// (CharExtensions.cs, IsSingleQuote and IsDoubleQuote).
const typographicQuotes = "\u2018\u2019\u201a\u201b\u201c\u201d\u201e"

// commandNamed reports whether the command's name w, which may hold dashes the
// tokenizer splits a word at, as Set-Variable, starts at t and ends with
// the word there.
func (p *parser) commandNamed(t token, w string) bool {
	end := t.start + len(w)
	return end <= len(p.src) && foldsTo(p.src[t.start:end], w) && (end == len(p.src) || !identByte(p.src[end]) && p.src[end] != '-')
}

// rebinds notes name, t's, as changed when a Rebind word binds it anew,
// and reports whether t is a Rebind word itself, which starts no chain.
// After import or from, every name to the end of the statement is bound
// anew.
func (p *parser) rebinds(t token, name string) bool {
	o := &p.obs
	switch w := p.t.text(t); {
	case o.all || o.rebind:
		o.taint(name, p.stmt)
		o.rebind = false
	case p.t.oneOf(t, p.syn.Rebind):
		o.rebind = true
		o.all = w == "import" || w == "from"
		o.cur = nil
		return true
	}
	return false
}

// observeMember reads name, the member after a chain's dot.
func (p *parser) observeMember(name string) {
	o := &p.obs
	c := o.cur
	c.state = sMember
	if c.first == "" {
		c.first = name
	}
	c.members++
	c.last = name
	if c.self && c.members == 1 {
		p.firstMember(c, name)
	}
	if p.syn.Command {
		// A row that calls without parentheses may call the member:
		// LIST.push 'b' changes LIST as LIST.push('b') does.
		o.call(p, c)
	}
	o.text += "." + name
}

// firstMember notes name, the first member of c, a chain from one of the
// row's Selves, as changed when a ++ or -- before c changes it, and as
// one of a group's names.
func (p *parser) firstMember(c *chain, name string) {
	o := &p.obs
	if c.bumped {
		o.taint(name, p.stmt)
	}
	if len(o.groups) > 0 {
		o.inside = append(o.inside, name)
	}
}

// observeName starts a chain at name, t's, unless it is a member's name, a
// word of the language other than one of the row's Selves, or in a
// Commands row a word without the Sigil, which names a command. A ++ or --
// before it changes the chain, and a group open holds its name.
func (p *parser) observeName(t token, name string) {
	o := &p.obs
	o.cur = nil
	self := p.members && slices.Contains(p.syn.Selves, name)
	bump, splat := o.bump, o.splat
	o.bump, o.splat = false, false
	if !p.startsChain(t, self) {
		o.listed = o.listed[:0]
		return
	}
	o.cur = &chain{name: name, self: self, lead: len(o.listed) > 0 || splat || p.leads(t), bumped: bump}
	o.text = name
	if bump {
		o.change(o.cur, p.stmt)
	}
	if len(o.groups) > 0 {
		o.inside = append(o.inside, name)
	}
}

// startsChain reports whether t, a name, starts a chain: it is no member's
// name, no word of the language unless one of the Selves, and in a
// Commands row it has the Sigil.
func (p *parser) startsChain(t token, self bool) bool {
	return !p.member(p.prev) && (!p.keyword(t) || self) && (!p.syn.Commands || p.variable(t))
}

// leads reports whether t may start a list of names that an assignment
// changes, a, b = 1, 2: it starts the statement or its line, or follows a
// { or a ;, and no bracket but a { is open around it, so a call's
// arguments f(a, b = 1) list none.
func (p *parser) leads(t token) bool { return p.leadsIn(t, len(p.open)) }

// leadsIn is leads with the n brackets that open first standing around t.
func (p *parser) leadsIn(t token, n int) bool {
	if n > 0 && p.open[n-1].close != '}' {
		return false
	}
	return t.first || t.start == p.first || p.t.is(p.prev, "{") || p.t.is(p.prev, ";")
}

// observePunct reads t, a punctuation mark: the * of an import of every
// name, a dot that sources a file, a chain's dot, a , or * that lists
// names, a ++ or -- before a name, or an assignment that changes the
// chain and the names listed before it.
func (p *parser) observePunct(t token) {
	o := &p.obs
	o.arg = false
	w := p.t.text(t)
	switch {
	case p.importsAll(t, w):
	case o.chained() && p.member(t):
		o.cur.state = sDot
		return
	case o.lists(w):
		o.list()
		return
	case p.splats(t, w):
		o.splat = true
		return
	case o.bumps(t, w):
		o.bump = true
	case o.assignsTo(w):
		o.assigned(p.stmt)
	}
	o.cur, o.listed = nil, o.listed[:0]
}

// importsAll reads t, w, for what an import of every name or a Source
// may change, and reports whether it is one: the * of an import of every
// name, which may set any name assigned before it, or a dot that sources
// a file or a block, which runs says.
func (p *parser) importsAll(t token, w string) bool {
	switch {
	case p.obs.all && w == "*":
		p.setsAny()
	case p.sources(t):
		p.runs(p.peek())
	default:
		return false
	}
	return true
}

// list moves the chain, if any, to the names listed.
func (o *observer) list() {
	if o.cur != nil {
		o.listed = append(o.listed, *o.cur)
	}
	o.cur = nil
}

// bumps reports whether t, w, is a ++ or -- before the next name: no chain
// stands before it, or it is first on its line, and so never the line
// before's.
func (o *observer) bumps(t token, w string) bool {
	return (w == "++" || w == "--") && (o.cur == nil || t.line)
}

// assignsTo reports whether w assigns to the chain, or to the names listed
// with no chain since.
func (o *observer) assignsTo(w string) bool {
	return assigns[w] && (o.chained() || o.cur == nil && len(o.listed) > 0)
}

// sources reports whether t is the row's Source, which runs another file
// or a block in the file's own scope, where it may set any name, as an
// import of every name does. With a blank after it, as . ./b.ps1 or
// $y =. ./b.ps1, it sources whatever stands before it: PowerShell reads no
// member there. Glued to a variable, a string, a block or a bracket after
// it, as .$f, ."./b.ps1", .{ ... } or .(Join-Path $d b.ps1), it sources
// unless an operand stands glued before it, as $h.$k or @{}.$k, a member.
// A path glued to it, as ./b.ps1, runs the file in a scope of its own.
func (p *parser) sources(t token) bool {
	return p.sourcesAt(t, p.prev, p.peek(), p.shut.block)
}

// sourcesAt is sources with prev and n the tokens before and after t, and
// block whether a } before t closes a block that holds no value.
func (p *parser) sourcesAt(t, prev, n token, block bool) bool {
	if p.syn.Source == "" || !p.t.is(t, p.syn.Source) {
		return false
	}
	if !n.glued {
		return true
	}
	runs := n.kind == tString || n.kind == tOpen && strings.IndexByte("{(", p.src[n.start]) >= 0 || p.variable(n)
	return runs && (!t.glued || !p.operand(prev, block))
}

// operand reports whether t, the token glued before a Source, ends an
// operand whose member the Source may reach: a name, a string, a number or
// a closing bracket, but no } that closes a block, a control's or a
// function's, as block tells, which holds no value: if ($c) {}.$f sources.
func (p *parser) operand(t token, block bool) bool {
	return slices.Contains([]kind{tIdent, tString, tNumber, tClose}, t.kind) && (!block || !p.t.is(t, "}"))
}

// lists reports whether w, after the chain or after names listed with no
// chain since, as Ruby's a, = 1, lists them with the names after it on an
// assignment's left: a , after a chain that leads.
func (o *observer) lists(w string) bool {
	return w == "," && (o.chained() && o.cur.lead || o.cur == nil && len(o.listed) > 0)
}

// splats reports whether t, w, is a * where a list of names may go on or
// start, which lists the name after it, as a, *b = 1, 2.
func (p *parser) splats(t token, w string) bool {
	o := &p.obs
	return (w == "*" || w == "**") && o.cur == nil && (len(o.listed) > 0 || p.leads(t))
}

// assigned changes, in statement stmt, the chain, if any, and every chain
// listed before it.
func (o *observer) assigned(stmt int) {
	if o.cur != nil {
		o.change(o.cur, stmt)
	}
	for i := range o.listed {
		o.change(&o.listed[i], stmt)
	}
}

// observeOpen reads t, an opening bracket: after a ++ or --, as bump
// tells, a group whose names it changes; an index after a chain, which
// saves the chain; a call of a chain's member; or a group of names.
func (p *parser) observeOpen(t token, bump bool) {
	o := &p.obs
	switch {
	case bump:
		// ++($x) changes the names in the bracket.
		o.groups = append(o.groups, group{depth: len(p.open), from: len(o.inside), bumped: true})
	case o.chained() && p.src[t.start] == '[':
		c := *o.cur
		c.depth = len(p.open)
		o.saved = append(o.saved, c)
	case o.cur != nil && o.cur.state == sMember && p.src[t.start] == '(':
		o.call(p, o.cur)
		o.arg = slices.Contains(p.syn.Mutators, o.text)
		o.cur, o.listed = nil, o.listed[:0]
		return
	case p.groups(t):
		o.groups = append(o.groups, group{depth: len(p.open), from: len(o.inside)})
	default:
		o.listed = o.listed[:0]
	}
	o.arg = false
	o.cur = nil
}

// groups reports whether t, an opening bracket, may open a group of the
// names one assignment sets: inside another group; after a name that
// leads, as PHP's list($a, $b); after names listed, as a, [b, c]; where a
// list of names may start, as [a, b] or (a, b); or after a Declare word,
// as JavaScript's var [a, b]. Brackets that only hold an expression are
// groups too, and their names change only when an assignment follows.
func (p *parser) groups(t token) bool {
	o := &p.obs
	switch {
	case len(o.groups) > 0 || len(o.listed) > 0 && o.cur == nil:
		return true
	case o.cur != nil:
		return o.cur.state == sHead && o.cur.lead && p.src[t.start] == '('
	}
	return p.leadsIn(t, len(p.open)-1) || p.t.oneOf(p.prev, p.syn.Declare)
}

// observeClose reads t, a closing bracket: the ] of an index takes up the
// chain it saved, now indexed, and the close of a group changes its names
// when an assignment follows.
func (p *parser) observeClose(t token) {
	o := &p.obs
	o.cur, o.arg = nil, false
	if n := len(o.saved); n > 0 && o.saved[n-1].depth == len(p.open)+1 && p.src[t.start] == ']' {
		c := o.saved[n-1]
		o.saved = o.saved[:n-1]
		c.state = sIndexed
		o.cur = &c
		return
	}
	if n := len(o.groups); n > 0 && o.groups[n-1].depth == len(p.open)+1 && p.closeGroup(o.groups[n-1]) {
		return
	}
	o.listed = o.listed[:0]
}

// closeGroup closes g, the innermost group: a ++ or -- before it or an
// assignment after it changes its names and those listed before it, and a , after the outermost lists
// its names with those after it, which it reports. A group with no such
// mark leaves its names to the group around it, if any.
func (p *parser) closeGroup(g group) bool {
	o := &p.obs
	o.groups = o.groups[:len(o.groups)-1]
	n := p.peek()
	names := o.inside[g.from:]
	switch {
	case g.bumped || p.assign(n):
		for _, name := range names {
			o.taint(name, p.stmt)
		}
		o.assigned(p.stmt)
		o.inside = o.inside[:g.from]
	case len(o.groups) == 0 && p.t.is(n, ","):
		for _, name := range names {
			o.listed = append(o.listed, chain{name: name})
		}
		o.inside = o.inside[:0]
		return true
	}
	if len(o.groups) == 0 {
		o.inside = o.inside[:0]
	}
	return false
}

// chained reports whether a chain is being read and is not waiting for a
// member after its dot.
func (o *observer) chained() bool { return o.cur != nil && o.cur.state != sDot }

// taint notes that statement stmt changes name.
func (o *observer) taint(name string, stmt int) {
	if o.taints == nil {
		o.taints = map[string][]int{}
	}
	if l := o.taints[name]; len(l) == 0 || l[len(l)-1] != stmt {
		o.taints[name] = append(l, stmt)
	}
}

// call notes the change a call of c's last member makes: any call changes
// the name it is called on, NAME.upper() as NAME.append(1), since the
// reader cannot tell them apart; but a call through this or self, as
// self.HOST.rstrip('/'), changes its member only when the method is one of
// the row's Methods, and self.f() changes nothing.
func (o *observer) call(p *parser, c *chain) {
	if !c.self {
		o.change(c, p.stmt)
		return
	}
	if c.members >= 2 && slices.Contains(p.syn.Methods, c.last) {
		o.taint(c.first, p.stmt)
	}
}

// change notes that statement stmt changes c's name, and for a chain from
// this or self in a class, the member of the class it names first: this.x
// = 1 in a method changes the class's x.
func (o *observer) change(c *chain, stmt int) {
	o.taint(c.name, stmt)
	if c.self && c.first != "" {
		o.taint(c.first, stmt)
	}
}
