package cmake

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// earg is one argument of a call as CMake hands it to the command, or
// what errata knows of it: its text, the offset its text starts at, the
// argument as written, and why it is not literal, or "".
type earg struct {
	text string
	at   int
	raw  string
	why  string
	// word says an argument errata cannot read is still one argument and
	// no keyword: a directory CMake sets, which holds a / (pathWord).
	word bool
}

// literal reports whether CMake hands the command a's text.
func (a earg) literal() bool { return a.why == "" }

// binding is what errata knows of a variable: the value a literal set()
// gave it, at the offset of the value, or nothing when no literal set()
// did or a later call may have changed it.
type binding struct {
	value string
	at    int
}

// state is what the calls before a call have done that its reading
// depends on, as errata walks the file's calls in order.
type state struct {
	data []byte
	// blocks are the blocks the walk stands in, innermost last, elsed
	// whether an else() or elseif() of each has begun another branch, and
	// saved the policies each restores when it closes, for a block with a
	// policy scope of its own.
	blocks []string
	elsed  []bool
	saved  []*policyState
	// guards are the policies whose if(POLICY) opened each block, 0 for
	// any other block (policyGuard).
	guards []int
	// pol is the policies the walk stands under, and loops the offsets of
	// the loops whose bodies set policies (policyLoops).
	pol   policyState
	loops map[int]bool
	// defining counts the function and macro bodies the walk stands in,
	// which CMake records and does not run.
	defining int
	// stopped says why no value from here on is literal: a call the
	// model ends the reading at, or a return(); stoppedAt is the offset
	// of that call.
	stopped   string
	stoppedAt int
	// failed says why no value of the file is literal: the first call the
	// walk has met that may fail the configure. fails is what an earlier
	// walk of the whole file found, which read sets before it reads.
	failed string
	vars   map[string]binding
	// anyVar says a call may have written any variable.
	anyVar bool
	// policies says a cmake_minimum_required() of 3.5 or later ran.
	policies bool
	fails    string
	// prefixes start the names of variables a project() call wrote, and
	// projected is set once a project() call has run.
	projected bool
	// projects are PROJECT and the names of the project() calls.
	prefixes []string
	projects []string
	// touched are the variables a call wrote, literally or not, and
	// foreign the first of them outside compilerSafe.
	touched map[string]bool
	foreign string
	// declared are the content names a FetchContent_Declare gave, lowered;
	// anyContent says one may have declared any name.
	declared   map[string]bool
	anyContent bool
	// defined are the commands the definitions so far define, lowered,
	// and defines those every definition of the file with a literal name
	// does, which a call inside a body may call.
	defined map[string]bool
	defines map[string]bool
	// macros are the names of the definitions the walk stands in, lowered,
	// "" for a name errata cannot read.
	macros []string
	// fetchContent says an include(FetchContent) ran, which defines its
	// functions.
	fetchContent bool
}

func newState(data []byte, invs []invocation) *state {
	st := &state{data: data, vars: map[string]binding{}, touched: map[string]bool{}, declared: map[string]bool{}, defined: map[string]bool{}, defines: map[string]bool{}}
	st.loops = policyLoops(invs)
	return st
}

// within is what the call stands under that may keep it from running as
// written, or "": a block, or what stopped the walk.
func (st *state) within() string {
	if st.fails != "" {
		return st.fails
	}
	if len(st.blocks) > 0 {
		return "inside " + st.blocks[0] + "()"
	}
	return st.stopped
}

// unpoliced is why a call before any cmake_minimum_required() of 3.5 or
// later may not run as written, or "": CMake 4 refuses a top level file
// without one, and a parent's policies decide how another reads.
func (st *state) unpoliced() string {
	if st.policies {
		return ""
	}
	return "before a cmake_minimum_required() of 3.5 or later, without which CMake 4 refuses a top level file"
}

// untouched reports whether no call before may have written name.
func (st *state) untouched(name string) bool {
	_, known := st.lookup(name)
	return !st.touched[name] && !presetVariable(name) && !st.anyVar && (known || !st.prefixed(name))
}

// prefixed reports whether name is one only CMake writes, or one a
// project() call wrote.
func (st *state) prefixed(name string) bool {
	if strings.HasPrefix(name, "CMAKE_") {
		return true
	}
	for _, p := range st.prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// lookup is the value a literal set() gave name, when no call since may
// have changed it.
func (st *state) lookup(name string) (binding, bool) {
	if st.anyVar || st.prefixed(name) {
		return binding{}, false
	}
	b, ok := st.vars[name]
	return b, ok
}

// forget records that a call wrote name, to a value errata does not know.
func (st *state) forget(name string) {
	delete(st.vars, name)
	st.touched[name] = true
	if st.foreign == "" && !compilerSafe(name) {
		st.foreign = name
	}
}

// atVar matches a reference @NAME@, which CMake expands in an argument
// under policy CMP0053's OLD behaviour.
var atVar = regexp.MustCompile(`@[A-Za-z0-9/_.+-]+@`)

// args are the arguments CMake hands the command of inv, as errata reads
// them, and whether their count is certain: an unquoted argument errata
// cannot read may stand for any number of arguments, or none.
func (st *state) args(inv invocation) ([]earg, bool) {
	var out []earg
	certain := true
	for _, a := range inv.args {
		raw := st.rawText(a)
		switch a.kind {
		case aParen:
			out = append(out, earg{text: raw, at: a.lo, raw: raw})
		case aBracket:
			out = append(out, st.bracket(a, raw))
		case aQuoted:
			out = append(out, st.quoted(a, raw))
		default:
			pieces, ok := st.unquoted(a, raw)
			out, certain = append(out, pieces...), certain && ok
		}
	}
	return out, certain
}

// rawText is a as the file writes it, with its quotes or brackets.
func (st *state) rawText(a rawArg) string { return string(st.data[a.tlo:a.thi]) }

// bracket is a bracket argument: its content, which CMake reads as
// written and expands no reference in.
func (st *state) bracket(a rawArg, raw string) earg {
	text := string(st.data[a.lo:a.hi])
	return earg{text: text, at: a.lo, raw: raw, why: checkText(text, text)}
}

// quoted is a quoted argument: one argument, with its references
// expanded.
func (st *state) quoted(a rawArg, raw string) earg {
	content := string(st.data[a.lo:a.hi])
	e := earg{at: a.lo, raw: raw}
	if strings.Contains(content, `\`) {
		e.why = "an escape, which errata does not read"
		return e
	}
	text, why := st.expand(content)
	if why == "" {
		why = checkText(content, text)
	}
	e.text, e.why, e.at = text, why, st.whereSet(content, a.lo)
	return e
}

// whereSet is the offset a value written as content at lo comes from: the
// value of the literal set() that gave the variable when content is one
// reference to it alone, which is where a user changes it, else lo.
func (st *state) whereSet(content string, lo int) int {
	name, pre := strings.CutPrefix(content, "${")
	name, suf := strings.CutSuffix(name, "}")
	if !pre || !suf || strings.ContainsAny(name, "${}") {
		return lo
	}
	if b, known := st.lookup(name); known {
		return b.at
	}
	return lo
}

// unquoted is the arguments an unquoted argument stands for: its text with
// its references expanded, split at each ; outside [] into the elements
// of a list,
// none of them empty. Whether the count is certain is false when errata
// cannot read it.
func (st *state) unquoted(a rawArg, raw string) ([]earg, bool) {
	content := string(st.data[a.lo:a.hi])
	switch {
	case a.legacy:
		return []earg{{at: a.lo, raw: raw, why: `CMake's legacy form, a "..." or a $(...) inside an unquoted argument`}}, false
	case strings.Contains(content, `\`):
		return []earg{{at: a.lo, raw: raw, why: "an escape, which errata does not read"}}, false
	}
	text, why := st.expand(content)
	if why == "" {
		why = cmp.Or(checkText(content, text), listWhy(text))
	} else if w, ok := st.pathWord(content); ok {
		return []earg{{at: a.lo, raw: raw, why: w, word: true}}, true
	}
	if why != "" {
		return []earg{{at: a.lo, raw: raw, why: why}}, false
	}
	var out []earg
	plain := text == content
	from := st.whereSet(content, a.lo)
	for _, p := range splitList(text) {
		at := from
		if plain {
			at += p.off
		}
		if p.text != "" {
			out = append(out, earg{text: p.text, at: at, raw: raw})
		}
	}
	return out, true
}

// listWhy is why CMake may split the list text, an unquoted argument's
// expanded text, otherwise than splitList, or "": a \ a reference
// brought in, which escapes a ; there, and brackets that do not balance
// around a ;.
func listWhy(text string) string {
	switch {
	case strings.Contains(text, `\`):
		return "a \\ a reference brings in, which CMake's list split reads as an escape"
	case strings.Contains(text, ";") && !balanced(text):
		return "a ; among brackets that do not balance, which CMake's list split counts as nesting"
	}
	return ""
}

// balanced reports whether every ] in text closes a [ before it and every
// [ is closed.
func balanced(text string) bool {
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// listPiece is an element of a list and its offset in the list's text.
type listPiece struct {
	text string
	off  int
}

// splitList splits text into a list's elements as cmExpandList does: at
// each ; outside square brackets, so a[b;c]d is one element. A ] counts
// down below zero, as there, so x]y;z[w is one element too.
func splitList(text string) []listPiece {
	var out []listPiece
	depth, start := 0, 0
	for i := range len(text) {
		switch text[i] {
		case '[':
			depth++
		case ']':
			depth--
		case ';':
			if depth == 0 {
				out = append(out, listPiece{text[start:i], start})
				start = i + 1
			}
		}
	}
	return append(out, listPiece{text[start:], start})
}

// checkText is why CMake may read the argument written as content, whose
// text errata reads as text, otherwise, or "": a generator expression,
// which CMake evaluates when it generates the build; an @NAME@, which an
// old policy expands; a CR, which errata ends a line at; or text that is
// not UTF-8.
func checkText(content, text string) string {
	switch {
	case strings.Contains(text, "$<"):
		return "a generator expression, which CMake evaluates when it generates the build"
	case atVar.MatchString(content):
		return "an @NAME@, which CMake expands under the OLD behaviour of policy CMP0053"
	case strings.Contains(content, "\r"):
		return "a CR, which errata ends a line at"
	}
	return ""
}

// expand is text with each ${NAME} replaced by the value a literal set()
// earlier in the file gave NAME, or why errata cannot expand it: a
// reference to a variable no such set() gave, or one a later call may
// have changed; a nested reference; $ENV{} and $CACHE{}; and a reference
// that does not end.
func (st *state) expand(text string) (string, string) {
	var b strings.Builder
	for {
		i := strings.IndexByte(text, '$')
		if i < 0 {
			b.WriteString(text)
			return b.String(), ""
		}
		b.WriteString(text[:i])
		v, n, why := st.reference(text[i:])
		if why != "" {
			return "", why
		}
		b.WriteString(v)
		text = text[i+n:]
	}
}

// reference is what the $ that starts rest stands for, and its length:
// the value of a ${NAME}, or the $ alone; or why errata cannot read it.
func (st *state) reference(rest string) (string, int, string) {
	switch {
	case strings.HasPrefix(rest, "$ENV{"), strings.HasPrefix(rest, "$CACHE{"):
		return "", 0, "a reference to the environment or the cache, which errata does not read"
	case !strings.HasPrefix(rest, "${"):
		return "$", 1, ""
	}
	end := strings.IndexAny(rest[2:], "}${")
	if end < 0 || rest[2+end] != '}' {
		return "", 0, "a reference errata does not read: nested, or not ended by }"
	}
	name := rest[2 : 2+end]
	v, ok := st.lookup(name)
	if !ok || !validName(name) {
		return "", 0, "the variable " + strconv.Quote(name) + ", which no literal set() earlier in the file gave a value a later call cannot change"
	}
	return v.value, 3 + end, ""
}

// validName reports whether name is a variable name CMake reads in a
// reference: letters, digits and /_.+-, at least one.
func validName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		if !isNameByte(name[i]) && strings.IndexByte("/.+-", name[i]) < 0 {
			return false
		}
	}
	return true
}

// line is the line of the offset at.
func (st *state) line(at int) int { return lineend.Line(st.data, at) }

// plainReference matches a reference ${NAME} whose name holds no other.
var plainReference = regexp.MustCompile(`\$\{[A-Za-z0-9_/.+-]+\}`)

// pathWord is why an unquoted argument written as content, which errata
// cannot expand, is not literal, and whether it is still one argument
// and no keyword: each reference errata cannot resolve names a directory
// CMake sets (pathVariable), and the rest expands with no ; and no
// escape. A directory is a path that holds a /, never empty; what it
// holds otherwise is the build machine's, as a -D definition is.
func (st *state) pathWord(content string) (string, bool) {
	paths := false
	text := plainReference.ReplaceAllStringFunc(content, func(ref string) string {
		if st.pathVariable(ref[2 : len(ref)-1]) {
			paths = true
			return "/"
		}
		return ref
	})
	expanded, why := st.expand(text)
	if !paths || why != "" || strings.ContainsAny(expanded, ";\\") || checkText(content, expanded) != "" {
		return "", false
	}
	return "a directory CMake sets, which errata does not read", true
}

// cmakeDirectories are the directories CMake sets before the file's first
// call.
var cmakeDirectories = map[string]bool{
	"CMAKE_SOURCE_DIR": true, "CMAKE_BINARY_DIR": true, "CMAKE_CURRENT_SOURCE_DIR": true,
	"CMAKE_CURRENT_BINARY_DIR": true, "CMAKE_CURRENT_LIST_DIR": true, "CMAKE_CURRENT_LIST_FILE": true,
}

// pathVariable reports whether name is a directory CMake set that no call
// since may have written: one of cmakeDirectories, or after a project()
// PROJECT_SOURCE_DIR, PROJECT_BINARY_DIR and those of the project's name.
func (st *state) pathVariable(name string) bool {
	if st.touched[name] || st.anyVar {
		return false
	}
	if cmakeDirectories[name] {
		return true
	}
	for _, p := range st.projects {
		if name == p+"_SOURCE_DIR" || name == p+"_BINARY_DIR" {
			return true
		}
	}
	return false
}
