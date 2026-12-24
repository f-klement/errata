package makefile

import (
	"fmt"
	"slices"
	"strings"
)

// variable is what make holds of a variable once the lines read so far
// set it: its value, expanded when it is simple and as written when it is
// recursive, and where the line that last set it stands. why is set when
// errata cannot vouch for the value, and says what it depends on;
// undefined marks a variable an undefine removed, which then holds no
// value of the environment either.
type variable struct {
	text      string
	recursive bool
	why       string
	file      string
	line      int
	undefined bool
	override  bool
	exported  bool
	// unexported marks a variable an unexport names, which make keeps out
	// of a shell's environment even when the environment set it.
	unexported bool
	// prev is the variable a line inside a conditional replaced, which
	// make holds instead when it skips the line.
	prev *variable
	// maybeUnset marks a variable a line inside a conditional set where no
	// file had, so where make skips the line the environment may set it,
	// as a recursive variable, which a += then appends to as one.
	maybeUnset bool
	// unresolved is where a BSD := stands whose expansion was not literal:
	// bmake keeps each reference to a variable no line had set there, as
	// it stood inside the values it expanded, and expands those again
	// wherever it expands the variable, which errata does not model.
	unresolved string
	// defaulted marks a GNU make value ?= set, which make exports only
	// when the environment set the variable, and then holds the
	// environment's text, never this one (shellEnv).
	defaulted bool
	// simpleUnlessEnv marks a GNU make variable an export or unexport
	// defined where no line had: simple and empty unless the environment
	// sets it, and then recursive, so a += to it may expand the text it
	// appends there and then, or may not (exported).
	simpleUnlessEnv bool
	// step is the line that last changed the variable, as the reader
	// counts lines (reader's step).
	step int
	// heldWhy is why errata could not compute the text a GNU make simple
	// variable holds, which make expands again where it expands the text
	// itself, as with .EXTRA_PREREQS (snapExtra). why may name a
	// conditional instead, which says nothing of the text.
	heldWhy string
	// printed marks a variable != set, whose value is what a shell
	// printed, which make expands at each reference.
	printed bool
}

// functions are GNU make 4.4's built in functions. A reference whose first
// word is one of them, followed by a blank or nothing, is a call.
var functions = map[string]bool{
	"abspath": true, "addprefix": true, "addsuffix": true, "and": true, "basename": true, "call": true,
	"dir": true, "error": true, "eval": true, "file": true, "filter": true, "filter-out": true,
	"findstring": true, "firstword": true, "flavor": true, "foreach": true, "guile": true, "if": true,
	"info": true, "intcmp": true, "join": true, "lastword": true, "let": true, "notdir": true,
	"or": true, "origin": true, "patsubst": true, "realpath": true, "shell": true, "sort": true,
	"strip": true, "subst": true, "suffix": true, "value": true, "warning": true, "wildcard": true,
	"word": true, "wordlist": true, "words": true,
}

// automatic are the names of make's automatic variables, which hold
// nothing while make reads its files.
const automatic = "@%<?^+|*"

// expand is s with each reference expanded as make expands it while it
// reads, from the variables the lines read so far define, and why it is
// not literal, "" when it is. A call of eval or call makes every value
// unknown (makeOpaque), since it can define any variable or rule.
func (r *reader) expand(s string) (string, string) {
	r.spend(len(s))
	var b strings.Builder
	why := ""
	for i := 0; i < len(s) && r.err == nil; {
		j := strings.IndexByte(s[i:], '$')
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+j])
		i += j
		end := skipReference(s, i)
		text, w := r.reference(s[i:end])
		b.WriteString(text)
		why = first(why, w)
		i = end
	}
	if b.Len() > r.maxText {
		r.limit(fmt.Errorf("expanding a value passes %d bytes, the max_bytes of the entry's files", r.maxText))
	}
	return b.String(), why
}

// reference expands ref, one reference that starts with its $.
func (r *reader) reference(ref string) (string, string) {
	switch {
	case len(ref) == 1:
		return r.lastDollar()
	case ref[1] == '$':
		return "$", ""
	case !r.s.dialect.functions && isBlank(ref[1]):
		return "", "as bmake keeps a $ before a blank where it keeps a reference to a variable no line sets"
	case ref[1] != '(' && ref[1] != '{':
		return r.lookup(ref[1:2])
	}
	return r.bracketed(ref)
}

// bracketed expands ref, a reference whose $ a ( or a { follows.
func (r *reader) bracketed(ref string) (string, string) {
	closer := ")"
	if ref[1] == '{' {
		closer = "}"
	}
	switch {
	case strings.HasSuffix(ref, closer):
	case !r.s.dialect.functions:
		r.releaseEnd("the reference "+ref, "never closed, which bmake 20200710 reads on past where later releases may stop")
		r.unclosedModifiers(ref)
		return "", "an unterminated reference"
	default:
		r.fail(fmt.Errorf("%s: the reference %s is never closed, which make stops on", r.at(), ref))
		return "", "an unterminated reference"
	}
	return r.inner(ref[2:len(ref)-1], ref[1])
}

// unclosedModifiers makes every value unknown for a bsd reference ref
// with modifiers that errata finds never closed: a bracket in a modifier's
// body, such as the { of ${V:S/{/x/:_=V1}, which bmake reads as text,
// leaves errata counting one close too few, while bmake closes the
// reference and runs every modifier in it, one that sets a variable among
// them (the #59 fix-9 seat's sweep beside J3).
func (r *reader) unclosedModifiers(ref string) {
	if strings.Contains(ref, ":") {
		r.makeOpaque(fmt.Sprintf("the modifiers of the reference %s at %s, which bmake may close where errata does not, and run", ref, r.at()))
	}
}

// lastDollar expands a $ that ends the text being expanded: a $ to GNU
// make. bmake 20200710 stops on it ("Undefined variable"), where later
// releases read on, so under bsd the reading ends there.
func (r *reader) lastDollar() (string, string) {
	if r.s.dialect.functions {
		return "$", ""
	}
	r.releaseEnd("the $ that ends the text", "which bmake 20200710 stops on and later releases read on past")
	return "", "a $ that ends the text"
}

// inner expands the text between a reference's brackets, open being the
// first: a call of a function, a substitution reference such as
// $(SRCS:.c=.o), or a name.
func (r *reader) inner(in string, open byte) (string, string) {
	if name, args := firstWordRaw(in); functions[name] && r.s.dialect.functions {
		return r.call(name, args, open)
	}
	if !r.s.dialect.functions && strings.Contains(in, ":") {
		return r.modified(in, open)
	}
	if strings.Contains(in, "$") {
		name, why := r.expand(in)
		if why != "" {
			r.makeOpaque(fmt.Sprintf("the variable name %s at %s is computed from %s", in, r.at(), why))
			return "", why
		}
		in = name
	}
	if colon := strings.IndexByte(in, ':'); colon >= 0 && strings.Contains(in[colon+1:], "=") {
		return r.substitute(in[:colon], in[colon+1:])
	}
	return r.lookup(in)
}

// modified expands a BSD reference with modifiers, in: its name and
// modifiers, for what an expansion inside them does, and the variable it
// names, as bmake expands its value before :U or :D apply, so a variable
// that refers to itself stops it ("Variable V1 is recursive"). Before any
// other modifier it is a value bmake may expand or not, by release
// (expandMaybe): a reference to itself makes every value unknown. The
// value is not literal, but for one System V substitution of a variable
// that has a value (sysVValue). Where bmake may read the bracket that
// ends the reference as text of a modifier and read on (runsPast), what
// it reads after may set a variable, so every value is unknown, as it is
// after a modifier whose argument a release refuses (refusals).
func (r *reader) modified(in string, open byte) (string, string) {
	const computed = "as a modifier computes it"
	r.expand(in)
	colon := topLevel(in, ':')
	if colon < 0 {
		return "", computed
	}
	name, mods := in[:colon], in[colon+1:]
	r.modifiers(mods)
	if runsPast(mods, open) {
		r.makeOpaque(fmt.Sprintf("the modifiers :%s at %s, which bmake may read on past the bracket after them, through a modifier that sets a variable", mods, r.at()))
	}
	r.refusals(mods)
	if name == "" || strings.Contains(name, "$") {
		return "", computed
	}
	if !strings.HasPrefix(mods, "U") && !strings.HasPrefix(mods, "D") {
		r.maybe++
		defer func() { r.maybe-- }()
	}
	value, why := r.lookup(name)
	if v, ok := sysVValue(mods, value, why); ok {
		return v, ""
	}
	return "", computed
}

// sysVValue is the value of a System V substitution mods, :old=new, of a
// variable whose value is value, known when why is empty: each word that
// ends in old ends in new instead, as every release was measured to read
// it (sysV). It is known only for a variable with a value (why empty), as
// bmake keeps the reference whole in a := where the variable has none, for
// old and new with no blank, : or $, and where no word is old alone: a
// word such as .c gives .o, which bmake leaves out of a rule's sources as
// a suffix (seed 6464, case 527).
func sysVValue(mods, value, why string) (string, bool) {
	if why != "" || !sysV(mods) || strings.ContainsAny(mods, " :$") {
		return "", false
	}
	old, repl, _ := strings.Cut(mods, "=")
	if slices.Contains(strings.Fields(value), old) {
		return "", false
	}
	return patsubst("%"+old, "%"+repl, value), true
}

// firstWordRaw is s split at its first blank, as make finds a function's
// name: the name, and the arguments after the blanks that follow it, or
// "" and s when s holds no blank but is not a function's name alone.
func firstWordRaw(s string) (string, string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}

// call expands a call of the function name. info and warning print and
// expand to nothing; eval, call and guile can define anything, so they make
// every value unknown; any other function is computed, so its value is not
// literal. Its arguments are expanded either way, so an eval inside them
// is found; if, or and and expand theirs as make does (lazy), whose
// reference opens with open, and foreach and let theirs with their
// variables bound (loop). A shell, and a $(file ...) that writes, end the
// reading: what they write, a later line may read.
func (r *reader) call(name, args string, open byte) (string, string) {
	switch name {
	case "if", "or", "and":
		return r.lazy(name, args, open)
	case "foreach", "let":
		return r.loop(name, args, open)
	case "eval", "call", "guile":
		r.makeOpaque(fmt.Sprintf("$(%s ...) at %s can define any variable or rule", name, r.at()))
		return "", "$(" + name + " ...) runs"
	case "error":
		r.expand(args)
		r.fail(fmt.Errorf("%s: make stops at $(error ...)", r.at()))
		return "", "make stops at $(error ...)"
	}
	return r.plainCall(name, args)
}

// plainCall expands a call of the function name that defines nothing and
// expands each of its arguments once (call).
func (r *reader) plainCall(name, args string) (string, string) {
	_, why := r.expand(args)
	switch {
	case name == "shell":
		r.shellRuns()
	case name == "file" && writes(args):
		r.written(fmt.Sprintf("the $(file ...) at %s may write a file while make reads, which a later line may read", r.at()))
		if strings.HasPrefix(strings.TrimLeft(args, " \t"), ">") {
			return "", ""
		}
	case name == "info" || name == "warning":
		return "", why
	}
	return "", fmt.Sprintf("as $(%s ...) computes it", name)
}

// writes reports whether $(file ...) of args may write a file: its first
// argument starts with > or >>, or with a reference, which may expand to
// either. A write expands to nothing.
func writes(args string) bool {
	op := strings.TrimLeft(args, " \t")
	return strings.HasPrefix(op, ">") || strings.HasPrefix(op, "$")
}

// shellRuns ends the reading where make runs a shell while it reads, for
// $(shell ...) or !=: what the shell writes, a later line may read, as an
// include or the depend file. make gives the shell its environment, so
// the variables it exports are expanded (shellEnv).
func (r *reader) shellRuns() {
	r.written(fmt.Sprintf("the shell at %s runs while make reads, and a later line may read what it writes", r.at()))
	r.shellEnv()
}

// written ends the reading where make runs a shell or writes a file while
// it reads, for why, and marks where it first did: a file make reads
// after it may hold what it wrote (rewritten).
func (r *reader) written(why string) {
	r.end(why)
	if r.wrote == "" {
		r.wrote = r.at()
	}
}

// rewritten is why every value is unknown where make reads the file p,
// at at, after it ran a shell or wrote a file at r.wrote: the file may be
// one that wrote, which errata does not see, and may set any variable.
func (r *reader) rewritten(at, p string) string {
	return fmt.Sprintf("%s reads %s after make ran a shell or wrote a file at %s, which may have written it", at, p, r.wrote)
}

// lookup expands a reference to the variable name. A recursive value is
// expanded even when it is not literal, so an eval or a reference to
// itself in it is found.
func (r *reader) lookup(name string) (string, string) {
	if r.bound[name] > 0 {
		return "", "as a loop gives " + name + " each word of its list"
	}
	if why, ok := r.local(name); ok {
		return "", why
	}
	v := r.vars[name]
	r.alternatives(name, v)
	switch {
	case v == nil || v.undefined:
		return "", r.unsetWhy(name, v)
	case !v.recursive:
		return v.text, v.why
	case r.expanding[name]:
		r.selfReference(name)
		return "", "a variable that refers to itself"
	}
	if r.unresolved(name, v) {
		return "", v.why
	}
	r.snapPrinted(name, v)
	r.expanding[name] = true
	defer delete(r.expanding, name)
	text, why := r.expand(v.text)
	return text, first(v.why, why)
}

// unresolved ends the reading where make expands v, the variable
// name, when a BSD := left a reference in it unresolved (variable's
// unresolved): bmake expands what it kept against the variables set where
// it expands it, so the value may refer to itself, run a modifier that
// stops make, or hold anything else, and errata gives none of it.
func (r *reader) unresolved(name string, v *variable) bool {
	if v.unresolved == "" {
		return false
	}
	r.end(fmt.Sprintf("%s, which the := at %s left with a reference no line had set, is expanded at %s, and bmake expands what it kept there", name, v.unresolved, r.at()))
	return true
}

// unsetWhy is why the value of name, which no file sets (v nil) or an
// undefine removed, is not literal: the environment or make's defaults may
// set it, and bmake reads the environment's once .undef removes it, while
// GNU make's undefine removes that too.
func (r *reader) unsetWhy(name string, v *variable) string {
	switch {
	case v == nil:
		return fmt.Sprintf("as the environment or make's defaults set %s, which no file read sets", name)
	case !r.s.dialect.functions:
		return fmt.Sprintf("as the environment may set %s, which bmake reads once .undef removes it", name)
	}
	return ""
}

// alternatives expands the recursive values v replaced inside
// conditionals, which make expands instead where it skipped those lines,
// as ones make may expand (expandMaybe): an eval in one, or a reference to
// itself, makes every value unknown, and so does one != set where make
// expands .EXTRA_PREREQS once it has read the files (snapPrinted).
func (r *reader) alternatives(name string, v *variable) {
	if v == nil {
		return
	}
	for p := v.prev; p != nil; p = p.prev {
		if !p.recursive || p.undefined || r.unresolved(name, p) {
			continue
		}
		r.snapPrinted(name, p)
		r.maybe++
		if r.expanding[name] {
			r.selfReference(name)
		} else {
			r.expanding[name] = true
			r.expand(p.text)
			delete(r.expanding, name)
		}
		r.maybe--
	}
}

// selfReference stops the read where a recursive variable refers to
// itself, as make does, or ends the reading there when a variable of the
// chain may hold another value, such as one set inside a conditional.
func (r *reader) selfReference(name string) {
	for n := range r.expanding {
		if r.vars[n].why != "" {
			r.end(fmt.Sprintf("the variable %s may refer to itself at %s, which make stops on", name, r.at()))
			return
		}
	}
	r.fail(fmt.Errorf("%s: the variable %s refers to itself, which make stops on", r.at(), name))
}

// isAutomaticPart reports whether name is the D or F form of an automatic
// variable, such as @D.
func isAutomaticPart(name string) bool {
	return len(name) == 2 && strings.ContainsRune(automatic, rune(name[0])) && (name[1] == 'D' || name[1] == 'F')
}

// bsdLocals are bmake's local variables, which hold a target's own values
// (var.c, the "local variables" of the manual), with their one-letter
// names; and bsdShortLocals those names.
var (
	bsdLocals      = setOf(".TARGET", ".PREFIX", ".MEMBER", ".ARCHIVE", ".IMPSRC", ".OODATE", ".ALLSRC")
	bsdShortLocals = "@*%!<?>"
)

// local reports whether name is a variable make sets for each target
// alone, and why its value is not literal. GNU make's automatic variables
// hold nothing while it reads. bmake keeps $@, $*, $% and $! as $(.TARGET)
// and its kin, which a source or a value expands for each target, and :=
// keeps a reference to any other local variable for a recipe to expand
// (UndefinedShortVarValue, VarnameIsDynamic); ^, + and | are no locals of
// bmake, but variables like any other.
func (r *reader) local(name string) (string, bool) {
	switch {
	case name == " ":
		return "", true
	case r.s.dialect.functions:
		return "", len(name) == 1 && strings.Contains(automatic, name) || isAutomaticPart(name)
	case isBSDLocal(name):
		return "as bmake expands its local variable " + name + " for each target", true
	}
	return "", false
}

// isBSDLocal reports whether name is one of bmake's local variables, by
// its long or its one-letter name, or the D or F form of the latter.
func isBSDLocal(name string) bool {
	short := len(name) > 0 && strings.ContainsRune(bsdShortLocals, rune(name[0]))
	return bsdLocals[name] || short && (len(name) == 1 || len(name) == 2 && strings.ContainsRune("DF", rune(name[1])))
}

// substitute expands $(name:subst), a substitution reference: each word of
// the variable that ends in the pattern's text, or matches its % when it
// holds one, takes the replacement.
func (r *reader) substitute(name, subst string) (string, string) {
	eq := strings.IndexByte(subst, '=')
	pat, rep := subst[:eq], subst[eq+1:]
	value, why := r.lookup(name)
	if why != "" || value == "" {
		return value, why
	}
	if strings.Contains(pat+rep, "\\") {
		return "", "as a substitution reference with a \\ computes it"
	}
	if !strings.Contains(pat, "%") {
		pat, rep = "%"+pat, "%"+rep
	}
	return patsubst(pat, rep, value), ""
}

// patsubst is make's patsubst of the words of text: each word pat matches,
// its % standing for any run of bytes, takes rep with its first % replaced
// by that run; the words joined by one space.
func patsubst(pat, rep, text string) string {
	pre, post, _ := strings.Cut(pat, "%")
	words := strings.Fields(text)
	for i, w := range words {
		if len(w) < len(pre)+len(post) || !strings.HasPrefix(w, pre) || !strings.HasSuffix(w, post) {
			continue
		}
		stem := w[len(pre) : len(w)-len(post)]
		if a, b, ok := strings.Cut(rep, "%"); ok {
			words[i] = a + stem + b
		} else {
			words[i] = rep
		}
	}
	return strings.Join(words, " ")
}

// hasReference reports whether s, a recursive variable's value, holds a
// reference that make expands to something other than a $.
func hasReference(s string) bool {
	return strings.Contains(strings.ReplaceAll(s, "$$", ""), "$")
}

// first is a when it is not empty, else b.
func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
