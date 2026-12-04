package autotools

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// The scanner reads a configure.ac as GNU m4 reads it under autoconf: [ and
// ] quote, # comments to the line's end, a name is a letter or _ and then
// letters, digits and _, and a name with ( right after it is a call, whose
// arguments m4 collects up to the ) that closes it. It expands nothing. It
// finds each call of the macro a spec reads, at the top level or inside
// quotes or another call's arguments, which m4 may expand later, once, more
// than once or never; and the names the file defines, which m4 expands
// wherever they stand in an argument.

// span is the text of an argument, from lo to hi, after the blanks m4
// skips before it.
type span struct{ lo, hi int }

// call is one call of the macro a spec reads.
type call struct {
	at   int    // the offset of the macro's name
	args []span // its arguments; none when no ( follows the name
	// within is what the call stands inside: "" at the top level, where m4
	// expands it once, else "quotes" or the macro whose argument holds it.
	within string
}

// scanner holds what a scan of one file found.
type scanner struct {
	data    []byte
	macro   string
	calls   []call
	defined map[string]bool
	// unseen is whether a call of the read macro hands m4 text errata
	// never sees in its arguments. That text can define any macro, and
	// autoconf expands at AC_OUTPUT what earlier calls stored, such as
	// AC_CONFIG_FILES' case labels, so it changes every call.
	unseen bool
	// dnlAfterCall is whether a dnl stands right after a call's ), where
	// it joins the call's expansion as one name unless that is empty.
	dnlAfterCall bool
}

// place is where text stands: within, as call.within names it; readAt,
// the offset of the call of the read macro whose argument holds it, or -1;
// quoted, whether it is inside quotes, which m4 may read later as a
// macro's body, where $# is a parameter and no comment; and depth, how
// deep quotes and calls nest there.
type place struct {
	within string
	readAt int
	quoted bool
	depth  int
}

// maxDepth is how deep quotes and calls may nest in a file the scanner
// reads; a file nested deeper is refused, so a scan's recursion is bounded.
const maxDepth = 100

// errAt is an error at the offset off of the scanned file, which read
// names with the file's path and the offset's line.
type errAt struct {
	off int
	msg string
}

func (e *errAt) Error() string { return e.msg }

func errorAt(off int, format string, args ...any) error {
	return &errAt{off, fmt.Sprintf(format, args...)}
}

// changesSyntax are the builtins after which m4 reads the file otherwise:
// with other quotes, other comments or other names.
var changesSyntax = map[string]bool{
	"changequote": true, "m4_changequote": true, "changecom": true, "m4_changecom": true,
	"changeword": true, "m4_changeword": true, "changesyntax": true, "m4_changesyntax": true,
}

// readsUnseen are the builtins that hand m4 text errata never sees: the
// output of a shell command or the contents of another file. Inside the
// arguments of a call the spec reads, such a call makes that call and
// every later one not literal; anywhere else the file is refused, since
// the text could define any macro, the read one too.
var readsUnseen = map[string]bool{
	"esyscmd": true, "m4_esyscmd": true, "m4_esyscmd_s": true, "syscmd": true, "m4_syscmd": true,
	"include": true, "m4_include": true, "sinclude": true, "m4_sinclude": true,
}

// definers are the macros that define or undefine a macro, each with the
// places of its arguments that name one: -1 for all of them. Every other
// macro that defines one is refused (names.go).
var definers = map[string][]int{
	"m4_define": {0}, "m4_pushdef": {0}, "m4_define_default": {0},
	"m4_undefine": {-1}, "m4_popdef": {-1},
	"AC_DEFUN": {0}, "AC_DEFUN_ONCE": {0}, "AU_DEFUN": {0},
	"m4_defun": {0}, "m4_defun_once": {0}, "m4_defun_init": {0},
}

// scan reads data, a configure.ac, for the calls of macro.
func scan(data []byte, macro string) (*scanner, error) {
	s := &scanner{data: data, macro: macro, defined: map[string]bool{}}
	if err := s.text(span{0, len(data)}, place{readAt: -1}); err != nil {
		return nil, err
	}
	if err := s.checkDnlJoins(); err != nil {
		return nil, err
	}
	return s, newView(data).check(s.known)
}

// text reads the text of sp as m4 reads text it expands: at the top level,
// or quoted text or an argument m4 may read again later, standing at p.
func (s *scanner) text(sp span, p place) error {
	if p.depth > maxDepth {
		return errorAt(sp.lo, "quotes and calls nest deeper than %d", maxDepth)
	}
	for i := sp.lo; i < sp.hi; {
		var err error
		switch c := s.data[i]; {
		case isParamHash(s.data, i, sp.hi, p.quoted):
			i += 2
		case c == '#':
			i = lineEnd(s.data, i, sp.hi)
		case c == '[':
			i, err = s.quoted(i, sp.hi, p)
		case isNameStart(c):
			i, err = s.name(i, sp.hi, p)
		default:
			i++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// isParamHash reports whether $# stands at i before hi inside quotes: in
// a macro's body m4 puts the number of arguments there before it reads
// the body, so the # starts no comment.
func isParamHash(data []byte, i, hi int, quoted bool) bool {
	return quoted && data[i] == '$' && i+1 < hi && data[i+1] == '#'
}

// quoted reads the quoted text whose [ is at i as text m4 may read again
// once the quotes are gone, and returns the offset after its ].
func (s *scanner) quoted(i, hi int, p place) (int, error) {
	end, err := s.quoteEnd(i, hi)
	if err != nil {
		return 0, err
	}
	if p.within == "" {
		p.within = "quotes"
	}
	p.quoted = true
	p.depth++
	return end, s.text(span{i + 1, end - 1}, p)
}

// name reads the name at i and, when ( follows it, its call, and returns
// where the text after them starts.
func (s *scanner) name(i, hi int, p place) (int, error) {
	j := nameEnd(s.data, i, hi)
	if end, done, err := s.builtin(i, j, hi, p); done {
		return end, err
	}
	isCall := j < hi && s.data[j] == '('
	if err := checkName(string(s.data[i:j]), i, isCall); err != nil {
		return 0, err
	}
	if !isCall {
		s.note(call{at: i, within: p.within}, j)
		return j, nil
	}
	return s.call(i, j, hi, p)
}

// builtin reads the name from i to j when it is a builtin the scanner
// refuses or notes, or dnl, which drops the rest of its line; done is
// false for any other name.
func (s *scanner) builtin(i, j, hi int, p place) (end int, done bool, err error) {
	name := string(s.data[i:j])
	switch {
	case changesSyntax[name]:
		return 0, true, errorAt(i, "%s changes how m4 reads the file, and errata reads it with autoconf's quotes [ and ] and # comments", name)
	case readsUnseen[name] && p.readAt < 0:
		return 0, true, errorAt(i, "%s hands m4 text errata cannot see, which can define any macro", name)
	case readsUnseen[name]:
		s.unseen = true
		return 0, false, nil
	case name != "dnl":
		return 0, false, nil
	case j < hi && s.data[j] == '(':
		return 0, true, errorAt(i, "dnl with ( after it: m4 collects arguments for it before it drops the line")
	}
	return lineEnd(s.data, j, hi), true, nil
}

// call reads the call whose name is at i and whose ( is at open: it notes
// the call when it is of the read macro and the names it defines, and
// reads each argument as text m4 may read again. It returns where the text
// after the call starts.
func (s *scanner) call(i, open, hi int, p place) (int, error) {
	args, end, err := s.args(i, open, hi, p.quoted)
	if err != nil {
		return 0, err
	}
	s.note(call{at: i, args: args, within: p.within}, open)
	name := string(s.data[i:open])
	if err := s.define(name, i, args); err != nil {
		return 0, err
	}
	if err := s.afterCall(i, end); err != nil {
		return 0, err
	}
	p = p.into(name, i, s.macro)
	for _, a := range args {
		if err := s.text(a, p); err != nil {
			return 0, err
		}
	}
	return end, nil
}

// into is the place of the arguments of the call of name at at, standing
// at p, where macro is the read macro.
func (p place) into(name string, at int, macro string) place {
	if name == macro && p.readAt < 0 {
		p.readAt = at
	}
	p.within = name
	p.depth++
	return p
}

// afterCall refuses what follows the ) at end-1 of the call whose name is
// at at when m4 would read it together with the call's expansion, which
// it reads before the text after the call: a name or a digit, a ( or a
// parameter, with quotes between them or not, since m4 may take the quotes
// off first. Such text can make a name, a call or an argument the scanner
// never sees. A definer's call expands to nothing, so the text after it
// is let through. So is a dnl with nothing after it on its line: the
// expansion joined with it is a name ending in dnl, which checkDnlJoins
// refuses when the file defines one.
func (s *scanner) afterCall(at, end int) error {
	j := skipQuotes(s.data, end)
	switch {
	case j == len(s.data) || definers[string(s.data[at:nameEnd(s.data, at, len(s.data))])] != nil:
		return nil
	case s.dnlToLineEnd(j):
		s.dnlAfterCall = true
		return nil
	case joinsName(s.data, j):
		return errorAt(at, "the call of %s has %s right after its ), which m4 reads together with what the call expands to", s.data[at:nameEnd(s.data, at, len(s.data))], strconv.Quote(string(s.data[j])))
	}
	return nil
}

// skipQuotes is the offset of the first byte from i that is no quote.
func skipQuotes(data []byte, i int) int {
	for i < len(data) && (data[i] == '[' || data[i] == ']') {
		i++
	}
	return i
}

// joinsName reports whether the byte at j of data, after a call, joins the
// call's expansion: a name byte or a digit, a ( or a parameter.
func joinsName(data []byte, j int) bool {
	return isNameByte(data[j]) || data[j] == '(' || isParam(data, j)
}

// dnlToLineEnd reports whether a dnl stands at i with nothing but blanks
// after it on its line.
func (s *scanner) dnlToLineEnd(i int) bool {
	j := nameEnd(s.data, i, len(s.data))
	if string(s.data[i:j]) != "dnl" {
		return false
	}
	rest := s.data[j:lineEnd(s.data, j, len(s.data))]
	return len(bytes.TrimLeft(rest, " \t\n")) == 0
}

// checkDnlJoins refuses a file with a dnl right after a call's ) that
// defines a name ending in dnl, which the call's expansion and the dnl
// could make.
func (s *scanner) checkDnlJoins() error {
	if !s.dnlAfterCall {
		return nil
	}
	for n := range s.defined {
		if strings.HasSuffix(n, "dnl") {
			return fmt.Errorf("the file defines %s and has a dnl right after a call's ), which m4 can read with the call's expansion as %s", n, n)
		}
	}
	return nil
}

// note keeps c when its name, which ends at end, is the read macro's.
func (s *scanner) note(c call, end int) {
	if string(s.data[c.at:end]) == s.macro {
		s.calls = append(s.calls, c)
	}
}

// args collects the arguments of the call whose name is at at and whose (
// is at open, as m4 collects them: it skips the blanks before each, and an
// argument ends at a , or a ) outside quotes, comments and parentheses. It
// returns them and where the text after the call's ) starts.
func (s *scanner) args(at, open, hi int, quoted bool) ([]span, int, error) {
	var out []span
	for i := open; ; {
		lo := skipBlanks(s.data, i+1, hi)
		end, err := s.argEnd(at, open, lo, hi, quoted)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, span{lo, end})
		if s.data[end] == ')' {
			return out, end + 1, nil
		}
		i = end
	}
}

// argEnd is the offset of the , or ) that ends the argument that starts at
// i, of the call whose name is at at and whose ( is at open; quoted is
// whether the call stands inside quotes.
func (s *scanner) argEnd(at, open, i, hi int, quoted bool) (int, error) {
	nest := 0
	for i < hi {
		next, err := s.skip(i, hi, quoted)
		if err != nil {
			return 0, err
		}
		if next > i {
			i = next
			continue
		}
		c := s.data[i]
		if (c == ')' || c == ',') && nest == 0 {
			return i, nil
		}
		nest += parenStep(c)
		i++
	}
	return 0, errorAt(at, "no ) closes the call of %s", s.data[at:open])
}

// skip is the offset after the quoted text, the comment or the name at i,
// which m4 collects into an argument whole, or i when none starts there. A
// dnl drops the rest of its line, as m4 expands it while it collects.
// Inside quotes, $# is a parameter, as text reads it.
func (s *scanner) skip(i, hi int, quoted bool) (int, error) {
	switch c := s.data[i]; {
	case isParamHash(s.data, i, hi, quoted):
		return i + 2, nil
	case c == '[':
		return s.quoteEnd(i, hi)
	case c == '#':
		return lineEnd(s.data, i, hi), nil
	case isNameStart(c):
		j := nameEnd(s.data, i, hi)
		if string(s.data[i:j]) == "dnl" {
			j = lineEnd(s.data, j, hi)
		}
		return j, nil
	}
	return i, nil
}

// parenStep is how far c moves the parentheses' nesting.
func parenStep(c byte) int {
	switch c {
	case '(':
		return 1
	case ')':
		return -1
	}
	return 0
}

// define notes the names a call of a definer defines or undefines. A name
// m4 computes, or one the read macro may call, refuses the file: errata
// cannot tell what the read macro then does.
func (s *scanner) define(name string, at int, args []span) error {
	places := definers[name]
	for i, a := range args {
		if !names(places, i) {
			continue
		}
		n, ok := s.definedName(a)
		if !ok {
			return errorAt(at, "%s defines a macro whose name m4 computes", name)
		}
		if n == s.macro || reserved(n) {
			return errorAt(at, "%s defines %s, a name autoconf, automake, pkg.m4 or m4 defines, which the read macro may call, so errata cannot tell what a call of it does", name, n)
		}
		s.defined[n] = true
	}
	return nil
}

// definedName is the name an argument of a definer names, and false when
// it is not one name as written.
func (s *scanner) definedName(a span) (string, bool) {
	t := s.arg(a)
	n := strings.TrimSpace(string(t.text))
	return n, isName(n) && !t.brackets && !t.comment && !t.unquoted
}

// names reports whether an argument at place i of a definer whose places
// are places names a macro.
func names(places []int, i int) bool {
	for _, p := range places {
		if p == -1 || p == i {
			return true
		}
	}
	return false
}

// quoteEnd is the offset after the ] that closes the [ at i, counting the
// quotes nested in it.
func (s *scanner) quoteEnd(i, hi int) (int, error) {
	nest := 0
	for j := i; j < hi; j++ {
		switch s.data[j] {
		case '[':
			nest++
		case ']':
			nest--
			if nest == 0 {
				return j + 1, nil
			}
		}
	}
	return 0, errorAt(i, "no ] closes this [, so m4 stops at the end of the file")
}

// lineEnd is the offset after the LF that ends the line i is on, or hi.
func lineEnd(data []byte, i, hi int) int {
	for ; i < hi; i++ {
		if data[i] == '\n' {
			return i + 1
		}
	}
	return hi
}

// skipBlanks is the offset of the first byte from i that is not a blank
// m4 skips before an argument.
func skipBlanks(data []byte, i, hi int) int {
	for i < hi && isBlank(data[i]) {
		i++
	}
	return i
}

// isBlank reports whether c is white space as m4 reads it before an
// argument: C's isspace.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

func isNameStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isNameByte(c byte) bool { return isNameStart(c) || ('0' <= c && c <= '9') }

// nameEnd is the offset after the name that starts at i.
func nameEnd(data []byte, i, hi int) int {
	for i++; i < hi && isNameByte(data[i]); i++ {
	}
	return i
}

// isName reports whether n is one m4 name.
func isName(n string) bool {
	return n != "" && isNameStart(n[0]) && nameEnd([]byte(n), 0, len(n)) == len(n)
}
