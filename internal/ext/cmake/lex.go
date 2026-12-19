package cmake

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The kinds of an argument as CMake's lexer reads it.
const (
	aUnquoted = iota
	aQuoted
	aBracket
	aParen // a ( or ) inside the parentheses, which CMake passes on as an argument
)

// rawArg is one argument as the file writes it: its kind, the bytes of
// its content (inside the quotes or the brackets), and for an unquoted
// one whether it holds a piece of CMake's legacy forms, a "..." or a
// $(...), which CMake keeps as written.
type rawArg struct {
	kind     int
	lo, hi   int
	tlo, thi int // the argument as written, quotes and brackets and all
	legacy   bool
	adjacent bool // no blank stands between it and the argument before it
}

// invocation is one command invocation: the command's name as written, its
// offset, and its arguments.
type invocation struct {
	name string
	at   int
	args []rawArg
}

// errAt is an error at an offset of the file, which read names by its
// line.
type errAt struct {
	off int
	msg string
}

func (e *errAt) Error() string { return e.msg }

func errorAt(off int, format string, args ...any) error {
	return &errAt{off, fmt.Sprintf(format, args...)}
}

// bom is the UTF-8 byte order mark.
const bom = "\xEF\xBB\xBF"

// lexer reads a file as cmListFileParser reads it: command invocations,
// each first on its line, with blanks, line comments and bracket comments
// between them.
type lexer struct {
	data []byte
	pos  int
}

// lex is the invocations of data in order, or the error at which CMake's
// parser stops. A UTF-8 byte order mark at the start is skipped, as CMake
// skips it.
func lex(data []byte) ([]invocation, error) {
	l := &lexer{data: data}
	if strings.HasPrefix(string(data), bom) {
		l.pos = 3
	}
	var out []invocation
	newline := true
	for l.pos < len(data) {
		inv, nl, err := l.top(newline)
		if err != nil {
			return nil, err
		}
		if inv != nil {
			out = append(out, *inv)
		}
		newline = nl
	}
	return out, nil
}

// top reads what stands at pos outside a command's arguments: a blank, a
// line end, a comment or a command, which must start its line. It
// returns the command it read, if any, and whether the next byte still
// starts a line.
func (l *lexer) top(newline bool) (*invocation, bool, error) {
	switch l.data[l.pos] {
	case ' ', '\t':
		l.pos++
		return nil, newline, nil
	case '\n', '\r':
		return nil, true, l.lineEnd()
	case '#':
		bracket, err := l.comment()
		return nil, newline && !bracket, err
	}
	if !isNameStart(l.data[l.pos]) {
		return nil, false, errorAt(l.pos, "%s where CMake's parser expects a command name", l.describe())
	}
	if !newline {
		return nil, false, errorAt(l.pos, "a command that does not start its line, which CMake's parser refuses")
	}
	inv, err := l.invocation()
	return &inv, false, err
}

// describe names the byte at pos for a message.
func (l *lexer) describe() string {
	r, _ := utf8.DecodeRune(l.data[l.pos:])
	return strconv.QuoteRune(r)
}

// lineEnd takes a LF or a CRLF. CMake reads a lone CR as no line end, and
// errata ends a line at it, so a file with one is refused.
func (l *lexer) lineEnd() error {
	if l.data[l.pos] == '\r' {
		if l.pos+1 == len(l.data) || l.data[l.pos+1] != '\n' {
			return errorAt(l.pos, "a CR that no LF follows: CMake reads it as no line end and errata ends a line at it; save the file with LF or CRLF line ends")
		}
		l.pos++
	}
	l.pos++
	return nil
}

// comment takes a comment at #: a bracket comment, #[[...]] with any
// number of = between the brackets, or else a line comment, up to the
// line end. It reports whether it was a bracket comment.
func (l *lexer) comment() (bool, error) {
	if n, ok := bracketOpen(l.data, l.pos+1); ok {
		end, err := l.bracketEnd(l.pos, l.pos+1+n, n-2)
		l.pos = end
		return true, err
	}
	for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
		l.pos++
	}
	return false, nil
}

// bracketOpen reports whether a bracket opener, [ then any number of =
// then [, starts at i, and its length.
func bracketOpen(data []byte, i int) (int, bool) {
	if i >= len(data) || data[i] != '[' {
		return 0, false
	}
	j := i + 1
	for j < len(data) && data[j] == '=' {
		j++
	}
	if j < len(data) && data[j] == '[' {
		return j + 1 - i, true
	}
	return 0, false
}

// bracketEnd is the offset after the ] then equals = then ] that closes
// the bracket opened at open, whose content starts at from.
func (l *lexer) bracketEnd(open, from, equals int) (int, error) {
	closer := "]" + strings.Repeat("=", equals) + "]"
	i := strings.Index(string(l.data[from:]), closer)
	if i < 0 {
		return 0, errorAt(open, "a bracket that no %s closes", closer)
	}
	return from + i + len(closer), nil
}

// invocation reads a command invocation at its name: blanks, the (, the
// arguments, and the ) that closes it.
func (l *lexer) invocation() (invocation, error) {
	inv := invocation{at: l.pos}
	for l.pos < len(l.data) && isNameByte(l.data[l.pos]) {
		l.pos++
	}
	inv.name = string(l.data[inv.at:l.pos])
	for l.pos < len(l.data) && (l.data[l.pos] == ' ' || l.data[l.pos] == '\t') {
		l.pos++
	}
	if l.pos == len(l.data) || l.data[l.pos] != '(' {
		return inv, errorAt(inv.at, "the command %s without a ( after its name", inv.name)
	}
	l.pos++
	return inv, l.arguments(&inv)
}

// The separations cmListFileParser tracks between arguments: a blank
// before the next, none after a quoted or unquoted one, which CMake warns
// of, and none after a bracket argument or comment, which it refuses.
const (
	sepOkay = iota
	sepWarning
	sepError
)

// arguments reads the arguments of inv up to the ) that closes its
// parentheses, as cmListFileParser::ParseFunction does.
func (l *lexer) arguments(inv *invocation) error {
	depth := 0
	sep := sepOkay
	for l.pos < len(l.data) {
		next, skipped, err := l.separator(sep)
		if err != nil {
			return err
		}
		if !skipped {
			var done bool
			if done, next, err = l.item(inv, &depth, sep); err != nil || done {
				return err
			}
		}
		sep = next
	}
	return errorAt(inv.at, "the command %s without the ) that ends its arguments", inv.name)
}

// separator takes a blank, a line end or a comment between arguments and
// reports the separation after it and whether it took one.
func (l *lexer) separator(sep int) (int, bool, error) {
	switch l.data[l.pos] {
	case ' ', '\t':
		l.pos++
		return sepOkay, true, nil
	case '\n', '\r':
		return sepOkay, true, l.lineEnd()
	case '#':
		bracket, err := l.comment()
		if bracket {
			return sepError, true, err
		}
		return sep, true, err
	}
	return sep, false, nil
}

// item reads a parenthesis or an argument into inv, after the separation
// sep, and reports whether it was the ) that ends the arguments and the
// separation after it.
func (l *lexer) item(inv *invocation, depth *int, sep int) (bool, int, error) {
	c := l.data[l.pos]
	if c == '(' || c == ')' {
		return l.paren(inv, depth, c)
	}
	a, next, err := l.argument()
	if err != nil {
		return false, 0, err
	}
	return false, next, l.add(inv, a, sep)
}

// paren takes a ( or ) c: the ) that ends the arguments at depth 0, else
// an argument of its own, which CMake hands the command.
func (l *lexer) paren(inv *invocation, depth *int, c byte) (bool, int, error) {
	if c == ')' && *depth == 0 {
		l.pos++
		return true, sepOkay, nil
	}
	next := sepOkay
	if c == '(' {
		*depth++
	} else {
		*depth--
		next = sepWarning
	}
	err := l.add(inv, rawArg{kind: aParen, lo: l.pos, hi: l.pos + 1, tlo: l.pos, thi: l.pos + 1}, sepOkay)
	l.pos++
	return false, next, err
}

// add appends a to inv's arguments. One that follows a bracket argument
// or comment with no blank between, or is a bracket argument following
// any argument so, is refused, as CMake refuses it.
func (l *lexer) add(inv *invocation, a rawArg, sep int) error {
	if sep != sepOkay && (sep == sepError || a.kind == aBracket) {
		return errorAt(a.lo, "an argument that no blank parts from the one before it, which CMake refuses")
	}
	a.adjacent = sep != sepOkay
	if a.kind == aQuoted || a.kind == aUnquoted {
		if at := badReference(l.data[a.lo:a.hi]); at >= 0 {
			return errorAt(a.lo+at, "a $NAME{} reference other than $ENV{} and $CACHE{}, which CMake refuses")
		}
	}
	inv.args = append(inv.args, a)
	return nil
}

// namedReference matches the start of a $NAME{} reference.
var namedReference = regexp.MustCompile(`\$([A-Za-z0-9/_.+-]+)\{`)

// badReference is the offset in text of a $NAME{ that no \ escapes and
// whose NAME is neither ENV nor CACHE, which CMake's argument parser
// refuses when it expands the argument, or -1.
func badReference(text []byte) int {
	for _, m := range namedReference.FindAllSubmatchIndex(text, -1) {
		name := string(text[m[2]:m[3]])
		if name != "ENV" && name != "CACHE" && (m[0] == 0 || text[m[0]-1] != '\\') {
			return m[0]
		}
	}
	return -1
}

// argument reads a bracket, quoted or unquoted argument at pos, and
// returns the separation it leaves for the next.
func (l *lexer) argument() (rawArg, int, error) {
	start := l.pos
	if n, ok := bracketOpen(l.data, start); ok {
		from := start + n
		if from < len(l.data) && l.data[from] == '\n' {
			from++ // CMake drops a LF right after the opener
		}
		end, err := l.bracketEnd(start, start+n, n-2)
		if err != nil {
			return rawArg{}, 0, err
		}
		l.pos = end
		return rawArg{kind: aBracket, lo: from, hi: end - n, tlo: start, thi: end}, sepError, nil
	}
	if l.data[start] == '"' {
		end, err := l.quoted(start)
		if err != nil {
			return rawArg{}, 0, err
		}
		l.pos = end
		return rawArg{kind: aQuoted, lo: start + 1, hi: end - 1, tlo: start, thi: end}, sepWarning, nil
	}
	a, err := l.unquoted()
	return a, sepWarning, err
}

// quoted is the offset after the " that closes the quoted argument at
// start. A \ escapes the byte after it, and a line end may stand inside.
func (l *lexer) quoted(start int) (int, error) {
	for i := start + 1; i < len(l.data); i++ {
		switch l.data[i] {
		case '\\':
			i++
		case '"':
			return i + 1, nil
		}
	}
	return 0, errorAt(start, "a quoted argument that no \" closes")
}

// unquoted reads an unquoted argument: any bytes but blanks, line ends,
// (, ), # and ", and an escape of any byte but a line end; with CMake's
// legacy forms, $(NAME) and a "..." inside it.
func (l *lexer) unquoted() (rawArg, error) {
	a := rawArg{kind: aUnquoted, lo: l.pos}
	if err := l.checkBracketStart(); err != nil {
		return a, err
	}
	for l.pos < len(l.data) {
		stop, err := l.unquotedByte(&a)
		if err != nil {
			return a, err
		}
		if stop {
			break
		}
	}
	a.hi = l.pos
	a.tlo, a.thi = a.lo, a.hi
	return a, nil
}

// unquotedByte takes what stands at pos in the unquoted argument a, and
// reports whether pos ends the argument instead.
func (l *lexer) unquotedByte(a *rawArg) (bool, error) {
	c := l.data[l.pos]
	switch {
	case c == '\\':
		return false, l.unquotedEscape()
	case c == '$' && makeVar(l.data, l.pos) > 0:
		l.pos += makeVar(l.data, l.pos)
		a.legacy = true
	case c == '"':
		end, err := l.legacyQuote()
		if err != nil {
			return false, err
		}
		l.pos, a.legacy = end, true
	case strings.IndexByte(" \t\n\r()#", c) >= 0:
		return true, nil
	default:
		l.pos++
	}
	return false, nil
}

// unquotedEscape takes a \ and the character after it, which may be no
// line end.
func (l *lexer) unquotedEscape() error {
	if l.pos+1 == len(l.data) || l.data[l.pos+1] == '\n' || l.data[l.pos+1] == '\r' {
		return errorAt(l.pos, `a \ before a line end in an unquoted argument, which CMake's lexer refuses`)
	}
	_, size := utf8.DecodeRune(l.data[l.pos+1:])
	l.pos += 1 + size
	return nil
}

// checkBracketStart refuses an unquoted argument that starts with [ and
// equals that no byte of an unquoted argument follows, which CMake's
// lexer splits into arguments of their own.
func (l *lexer) checkBracketStart() error {
	if l.data[l.pos] != '[' {
		return nil
	}
	j := l.pos + 1
	for j < len(l.data) && l.data[j] == '=' {
		j++
	}
	if j == len(l.data) || strings.IndexByte(" \t\n\r()#\"\\", l.data[j]) >= 0 {
		return errorAt(l.pos, "an argument of [ and = alone, which CMake's lexer splits otherwise than errata")
	}
	return nil
}

// makeVar is the length of a $(NAME) at i, CMake's legacy make variable,
// whose name holds letters, digits and _, or 0.
func makeVar(data []byte, i int) int {
	if i+1 >= len(data) || data[i+1] != '(' {
		return 0
	}
	j := i + 2
	for j < len(data) && isNameByte(data[j]) {
		j++
	}
	if j < len(data) && data[j] == ')' {
		return j + 1 - i
	}
	return 0
}

// legacyQuote is the offset after a "..." inside an unquoted argument,
// which CMake's lexer reads only when it holds bytes of an unquoted
// argument, blanks, [ and =, and no line end. Any other is refused.
func (l *lexer) legacyQuote() (int, error) {
	for i := l.pos + 1; i < len(l.data); i++ {
		switch c := l.data[i]; {
		case c == '"':
			return i + 1, nil
		case c == '\\':
			if i+1 == len(l.data) || l.data[i+1] == '\n' || l.data[i+1] == '\r' {
				return 0, errorAt(l.pos, "a quote inside an unquoted argument that CMake's lexer reads otherwise than errata")
			}
			i++
		case strings.IndexByte("\n\r()#", c) >= 0:
			return 0, errorAt(l.pos, "a quote inside an unquoted argument that CMake's lexer reads otherwise than errata")
		}
	}
	return 0, errorAt(l.pos, "a quote inside an unquoted argument that no \" closes")
}

func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
func isNameStart(c byte) bool { return c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z' }
func isNameByte(c byte) bool  { return isNameStart(c) || isDigit(c) }
