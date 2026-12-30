package nix

import (
	"fmt"
	"strconv"
)

// The lexer follows Nix 2.36.1's lexer.l: at each place it takes the
// longest match of flex's rules for the state it is in, the earlier rule
// on a tie, and keeps flex's stack of states, so a } closes the ${ of a
// string and the lexer goes back to the string. A rule that would read a
// path with ${ in it, or a path that ends in a slash, refuses the file:
// Nix refuses the second, and the plugin reads neither.

// kind is a token's kind.
type kind int

const (
	tEOF kind = iota
	tID
	tInt
	tFloat
	tPath  // a path, ~ path included
	tSPath // <nixpkgs>
	tURI
	tIf
	tThen
	tElse
	tAssert
	tWith
	tLet
	tIn
	tRec
	tInherit
	tOrKw
	tEllipsis
	tEq
	tNeq
	tLeq
	tGeq
	tAnd
	tOr
	tImpl
	tUpdate
	tConcat
	tDollarCurly // ${
	tLBrace
	tRBrace
	tQuote     // " that opens or closes a string
	tStr       // a run of a string's text
	tIndOpen   // ''
	tIndStr    // a run of an indented string's text
	tIndClose  // '' that closes an indented string
	tChar      // any other byte, which flex hands the parser as itself
	tHomePath  // ~/x, which pure evaluation refuses
	tPathCurly // the start of a path with ${ in it, which the lexer refuses
)

// keywords are Nix's reserved words, each its token's kind.
var keywords = map[string]kind{
	"if": tIf, "then": tThen, "else": tElse, "assert": tAssert, "with": tWith, "let": tLet,
	"in": tIn, "rec": tRec, "inherit": tInherit, "or": tOrKw,
}

// operators are the two and three byte operators, each its token's kind.
// <| and |> are Nix's pipe operators, which its lexer refuses unless an
// experimental feature is on.
var operators = []struct {
	text string
	kind kind
}{
	{"...", tEllipsis}, {"==", tEq}, {"!=", tNeq}, {"<=", tLeq}, {">=", tGeq}, {"&&", tAnd},
	{"||", tOr}, {"->", tImpl}, {"//", tUpdate}, {"++", tConcat},
}

// token is one token: its kind, its bytes in the file, and for a run of a
// string's text the text it stands for. ind says the run is literal text
// of an indented string, whose spaces count toward its indent, rather than
// an escape.
type token struct {
	kind   kind
	lo, hi int
	text   string
	ind    bool
	value  int64 // an integer's value
	char   byte  // tChar's byte
}

// state is a state of flex's stack.
type state int

const (
	sDefault state = iota
	sString
	sIndString
)

// lexer reads tokens from data in the state on top of its stack.
type lexer struct {
	data  []byte
	pos   int
	stack []state
}

// parseError is a refusal at an offset of the file.
type parseError struct {
	at  int
	msg string
}

func (e *parseError) Error() string { return e.msg }

// errorAt is a refusal at offset at.
func errorAt(at int, format string, args ...any) error {
	return &parseError{at: at, msg: fmt.Sprintf(format, args...)}
}

// top is the state the lexer is in.
func (l *lexer) top() state {
	if len(l.stack) == 0 {
		return sDefault
	}
	return l.stack[len(l.stack)-1]
}

// push enters state s.
func (l *lexer) push(s state) { l.stack = append(l.stack, s) }

// pop leaves the state on top. At the bottom of the stack there is none,
// and flex's rule for } keeps it so.
func (l *lexer) pop() {
	if len(l.stack) > 0 {
		l.stack = l.stack[:len(l.stack)-1]
	}
}

// next is the next token in the state on top of the stack.
func (l *lexer) next() (token, error) {
	switch l.top() {
	case sString:
		return l.inString()
	case sIndString:
		return l.inIndString()
	default:
	}
	return l.inDefault()
}

// inDefault is the next token outside strings, past blanks and comments.
func (l *lexer) inDefault() (token, error) {
	for {
		if l.pos >= len(l.data) {
			return token{kind: tEOF, lo: l.pos, hi: l.pos}, nil
		}
		n := skip(l.data, l.pos)
		if n == 0 {
			break
		}
		l.pos += n
	}
	t, err := l.match()
	if err != nil {
		return t, err
	}
	l.pos = t.hi
	l.enter(t)
	return t, nil
}

// enter moves the stack as flex's action for token t does.
func (l *lexer) enter(t token) {
	switch t.kind {
	case tDollarCurly, tLBrace:
		l.push(sDefault)
	case tRBrace:
		l.pop()
	case tQuote:
		l.push(sString)
	case tIndOpen:
		l.push(sIndString)
	default:
	}
}

// skip is the length of the blanks or the comment at i, or 0. A comment
// that does not close is no comment, and its /* is read as tokens.
func skip(data []byte, i int) int {
	switch c := data[i]; {
	case isBlank(c):
		return runOf(data, i, isBlank)
	case c == '#':
		return runOf(data, i, func(c byte) bool { return c != '\n' && c != '\r' })
	case c == '/' && i+1 < len(data) && data[i+1] == '*':
		return longComment(data, i)
	}
	return 0
}

// runOf is the length of the run of bytes in at i, each one that in takes.
func runOf(data []byte, i int, in func(byte) bool) int {
	j := i
	for j < len(data) && in(data[j]) {
		j++
	}
	return j - i
}

// longComment is the length of the /* */ comment at i, or 0 when it does
// not close. The rule ([^*]|\*+[^*/])*\*+\/ ends the comment at the first
// */, so /**/ and /***/ are comments too.
func longComment(data []byte, i int) int {
	for j := i + 2; j+1 < len(data); j++ {
		if data[j] == '*' && data[j+1] == '/' {
			return j + 2 - i
		}
	}
	return 0
}

// isBlank reports whether c is one of the blanks Nix's lexer skips.
func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// match is the token at l.pos outside strings: the longest of the rules
// that match there, the earlier in lexer.l on a tie, as flex chooses.
func (l *lexer) match() (token, error) {
	d, i := l.data, l.pos
	if hasAt(d, i, "<|") || hasAt(d, i, "|>") {
		return token{}, errorAt(i, "the pipe operator %s, which Nix refuses unless its experimental feature pipe-operators is on", d[i:i+2])
	}
	// Flex's last rule, {ANY}, takes the one byte no other rule takes.
	best := token{kind: tChar, lo: i, hi: i + 1, char: d[i]}
	n := 0
	for _, c := range candidates(d, i) {
		if c.n > n {
			best, n = token{kind: c.kind, lo: i, hi: i + c.n}, c.n
		}
	}
	if best.kind == tPathCurly {
		return token{}, errorAt(i, "a path with ${ in it, which the plugin does not read")
	}
	return l.finish(best)
}

// candidate is a rule that matches n bytes.
type candidate struct {
	kind kind
	n    int
}

// candidates are the rules of lexer.l that match at i outside strings, in
// the file's order, each with its length.
func candidates(d []byte, i int) []candidate {
	var out []candidate
	idLen := matchID(d, i)
	if k, ok := keywords[string(d[i:i+idLen])]; ok {
		out = append(out, candidate{k, idLen})
	}
	for _, op := range operators {
		if hasAt(d, i, op.text) {
			out = append(out, candidate{op.kind, len(op.text)})
		}
	}
	out = append(out, candidate{tID, idLen}, candidate{tInt, digits(d, i)}, candidate{tFloat, matchFloat(d, i)},
		punctuation(d, i), candidate{tPathCurly, matchPathSegCurly(d, i)}, candidate{tPath, matchPath(d, i)},
		candidate{tHomePath, matchHomePath(d, i)}, candidate{tSPath, matchSPath(d, i)}, candidate{tURI, matchURI(d, i)})
	return out
}

// punctuation is the one or two byte token at i that changes the state:
// ${, }, {, " or the two quotes that open an indented string, which take the
// spaces and the line end after them.
func punctuation(d []byte, i int) candidate {
	switch {
	case hasAt(d, i, "${"):
		return candidate{tDollarCurly, 2}
	case d[i] == '}':
		return candidate{tRBrace, 1}
	case d[i] == '{':
		return candidate{tLBrace, 1}
	case d[i] == '"':
		return candidate{tQuote, 1}
	case hasAt(d, i, "''"):
		return candidate{tIndOpen, indOpen(d, i)}
	}
	return candidate{}
}

// indOpen is the length of the two quotes at i that open an indented
// string, with the spaces and the line end after them when a line end
// follows the spaces.
func indOpen(d []byte, i int) int {
	j := i + 2 + runOf(d, i+2, func(c byte) bool { return c == ' ' })
	if j < len(d) && d[j] == '\n' {
		return j + 1 - i
	}
	return 2
}

// finish reads the value of token t and refuses what Nix refuses of it: an
// integer past 64 bits, and a path that ends in a slash or goes on in ${.
func (l *lexer) finish(t token) (token, error) {
	switch t.kind {
	case tInt:
		v, err := strconv.ParseInt(string(l.data[t.lo:t.hi]), 10, 64)
		if err != nil {
			return t, errorAt(t.lo, "the integer %s, past 64 bits, which Nix refuses", l.data[t.lo:t.hi])
		}
		t.value = v
	case tPath, tHomePath:
		return l.pathEnd(t)
	default:
	}
	return t, nil
}

// pathEnd refuses a path that ends in a slash, which Nix refuses unless
// ${ follows, and a path that ${ follows, which the plugin does not read.
func (l *lexer) pathEnd(t token) (token, error) {
	d := l.data
	if hasAt(d, t.hi, "${") {
		return t, errorAt(t.lo, "a path with ${ in it, which the plugin does not read")
	}
	if d[t.hi-1] != '/' {
		return t, nil
	}
	// After a trailing slash flex's INPATH_SLASH state takes a path, a
	// path segment or path characters as more of the path.
	if n := max(matchPath(d, t.hi), matchPathSeg(d, t.hi), matchPathChars(d, t.hi)); n > 0 {
		t.hi += n
		return l.pathEnd(t)
	}
	return t, errorAt(t.lo, "the path %s ends in a slash, which Nix refuses", d[t.lo:t.hi])
}

// hasAt reports whether data holds s at i.
func hasAt(data []byte, i int, s string) bool {
	return len(data)-i >= len(s) && string(data[i:i+len(s)]) == s
}

// matchID is the length of {ID} at i: [a-zA-Z_][a-zA-Z0-9_'-]*.
func matchID(d []byte, i int) int {
	if i >= len(d) || !isLetter(d[i]) && d[i] != '_' {
		return 0
	}
	j := i + 1
	for j < len(d) && isIDByte(d[j]) {
		j++
	}
	return j - i
}

// isIDByte reports whether c may follow an identifier's first byte.
func isIDByte(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '_' || c == '\'' || c == '-'
}

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digits is the length of the run of digits at i.
func digits(d []byte, i int) int {
	j := i
	for j < len(d) && isDigit(d[j]) {
		j++
	}
	return j - i
}

// matchFloat is the length of {FLOAT} at i:
// (([1-9][0-9]*\.[0-9]*)|(0?\.[0-9]+))([Ee][+-]?[0-9]+)?
func matchFloat(d []byte, i int) int {
	whole, needFrac := 0, true
	if i < len(d) && d[i] >= '1' && d[i] <= '9' {
		whole, needFrac = digits(d, i), false
	} else if hasAt(d, i, "0") {
		whole = 1
	}
	j := i + whole
	if !hasAt(d, j, ".") {
		return 0
	}
	frac := digits(d, j+1)
	if needFrac && frac == 0 {
		return 0
	}
	j += 1 + frac
	return j - i + exponent(d, j)
}

// exponent is the length of an exponent at j, [Ee][+-]?[0-9]+, or 0.
func exponent(d []byte, j int) int {
	if j >= len(d) || d[j] != 'e' && d[j] != 'E' {
		return 0
	}
	k := j + 1
	if k < len(d) && (d[k] == '+' || d[k] == '-') {
		k++
	}
	if n := digits(d, k); n > 0 {
		return k + n - j
	}
	return 0
}

// isPathChar reports whether c is a {PATH_CHAR}: [a-zA-Z0-9._+-].
func isPathChar(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '.' || c == '_' || c == '-' || c == '+'
}

// matchPathChars is the length of the run of path characters at i.
func matchPathChars(d []byte, i int) int {
	j := i
	for j < len(d) && isPathChar(d[j]) {
		j++
	}
	return j - i
}

// matchPath is the length of {PATH} at i:
// {PATH_CHAR}*(\/{PATH_CHAR}+)+\/?
func matchPath(d []byte, i int) int {
	j := i + matchPathChars(d, i)
	return slashes(d, i, j)
}

// slashes is the length from i of a path whose segments start at j:
// (\/{PATH_CHAR}+)+\/?, or 0 when no segment does.
func slashes(d []byte, i, j int) int {
	segments := 0
	for j < len(d) && d[j] == '/' {
		n := matchPathChars(d, j+1)
		if n == 0 {
			break
		}
		j += 1 + n
		segments++
	}
	if segments == 0 {
		return 0
	}
	if j < len(d) && d[j] == '/' {
		j++
	}
	return j - i
}

// matchPathSeg is the length of {PATH_SEG} at i: {PATH_CHAR}*\/.
func matchPathSeg(d []byte, i int) int {
	j := i + matchPathChars(d, i)
	if j < len(d) && d[j] == '/' {
		return j + 1 - i
	}
	return 0
}

// matchPathSegCurly is the length of {PATH_SEG}\$\{ or {HPATH_START}\$\{ at
// i, the start of a path with ${ in it, or 0.
func matchPathSegCurly(d []byte, i int) int {
	if n := matchPathSeg(d, i); n > 0 && hasAt(d, i+n, "${") {
		return n + 2
	}
	if hasAt(d, i, "~/${") {
		return 4
	}
	return 0
}

// matchHomePath is the length of {HPATH} at i: \~(\/{PATH_CHAR}+)+\/?
func matchHomePath(d []byte, i int) int {
	if i >= len(d) || d[i] != '~' {
		return 0
	}
	return slashes(d, i, i+1)
}

// matchSPath is the length of {SPATH} at i:
// \<{PATH_CHAR}+(\/{PATH_CHAR}+)*\>
func matchSPath(d []byte, i int) int {
	if i >= len(d) || d[i] != '<' {
		return 0
	}
	j := i + 1
	n := matchPathChars(d, j)
	if n == 0 {
		return 0
	}
	j += n
	for j < len(d) && d[j] == '/' {
		n := matchPathChars(d, j+1)
		if n == 0 {
			break
		}
		j += 1 + n
	}
	if j < len(d) && d[j] == '>' {
		return j + 1 - i
	}
	return 0
}

// matchURI is the length of {URI} at i:
// [a-zA-Z][a-zA-Z0-9+.-]*:[a-zA-Z0-9%/?:@&=+$,_.!~*'-]+
func matchURI(d []byte, i int) int {
	if i >= len(d) || !isLetter(d[i]) {
		return 0
	}
	j := i + 1 + runOf(d, i+1, isSchemeByte)
	if !hasAt(d, j, ":") {
		return 0
	}
	n := runOf(d, j+1, isURIByte)
	if n == 0 {
		return 0
	}
	return j + 1 + n - i
}

// isSchemeByte reports whether c may follow the first letter of a URI's
// scheme.
func isSchemeByte(c byte) bool { return isLetter(c) || isDigit(c) || c == '+' || c == '-' || c == '.' }

// isURIByte reports whether c may stand after a URI's colon.
func isURIByte(c byte) bool {
	if isLetter(c) || isDigit(c) {
		return true
	}
	switch c {
	case '%', '/', '?', ':', '@', '&', '=', '+', '$', ',', '-', '_', '.', '!', '~', '*', '\'':
		return true
	}
	return false
}

// inString is the next token inside a "string": a run of text, ${, or the
// closing quote. A $ or a \ that the end of the file cuts off is the end
// of the input to Nix's parser, which then refuses the file.
func (l *lexer) inString() (token, error) {
	d, i := l.data, l.pos
	switch {
	case i >= len(d):
		return token{kind: tEOF, lo: i, hi: i}, nil
	case d[i] == '"':
		l.pos++
		l.pop()
		return token{kind: tQuote, lo: i, hi: i + 1}, nil
	case hasAt(d, i, "${"):
		l.pos += 2
		l.push(sDefault)
		return token{kind: tDollarCurly, lo: i, hi: i + 2}, nil
	}
	j, cut := stringRun(d, i)
	if j == i {
		return token{kind: tEOF, lo: i, hi: i}, nil
	}
	l.pos = j
	if cut {
		return token{kind: tEOF, lo: j, hi: j}, nil
	}
	text, err := unescape(d[i:j], i)
	return token{kind: tStr, lo: i, hi: j, text: text}, err
}

// stringRun is where the run of a string's text that starts at i ends: its
// elements are a byte other than $, " and \, a $ before a byte other than
// {, " and \, a \ and the byte after it, and a $\ and the byte after them,
// with a $ before the closing quote. cut says the file ends inside an
// element, which Nix reads as the end of its input.
func stringRun(d []byte, i int) (int, bool) {
	j := i
	for j < len(d) {
		switch d[j] {
		case '"':
			return j, false
		case '\\':
			if j+1 >= len(d) {
				return j, true
			}
			j += 2
		case '$':
			n, stop, cut := dollar(d, j)
			if stop || cut {
				return j + n, cut
			}
			j += n
		default:
			j++
		}
	}
	return j, false
}

// dollar reads the $ at j of a string's run: how many bytes it takes, stop
// when the run ends after them, and cut when the file ends inside it.
func dollar(d []byte, j int) (n int, stop, cut bool) {
	if j+1 >= len(d) {
		return 0, false, true
	}
	switch d[j+1] {
	case '{':
		return 0, true, false
	case '"':
		return 1, true, false
	case '\\':
		if j+2 >= len(d) {
			return 0, false, true
		}
		return 3, false, false
	}
	return 2, false, false
}

// unescape is the text of a run of a string as Nix's unescapeStr reads it:
// \n, \r and \t are a line end, a carriage return and a tab, a \ before
// any other byte is that byte, and a CR or a CRLF outside an escape is one
// LF. A NUL byte is refused, as Nix refuses it.
func unescape(run []byte, at int) (string, error) {
	out := make([]byte, 0, len(run))
	for i := 0; i < len(run); i++ {
		c := run[i]
		switch c {
		case 0:
			return "", errorAt(at+i, "a NUL byte in a string, which Nix refuses")
		case '\\':
			i++
			out = append(out, escaped(run[i]))
			if run[i] == 0 {
				return "", errorAt(at+i, "a NUL byte in a string, which Nix refuses")
			}
		case '\r':
			out = append(out, '\n')
			if i+1 < len(run) && run[i+1] == '\n' {
				i++
			}
		default:
			out = append(out, c)
		}
	}
	return string(out), nil
}

// escaped is the byte \c stands for.
func escaped(c byte) byte {
	switch c {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	}
	return c
}

// inIndString is the next token inside an indented string: a run of
// literal text, an escape, ${, or the two quotes that close it.
func (l *lexer) inIndString() (token, error) {
	d, i := l.data, l.pos
	if i >= len(d) {
		return token{kind: tEOF, lo: i, hi: i}, nil
	}
	if n := indRun(d, i); n > 0 {
		l.pos += n
		if j := indexNUL(d[i : i+n]); j >= 0 {
			return token{}, errorAt(i+j, "a NUL byte in a string, which Nix refuses")
		}
		return token{kind: tIndStr, lo: i, hi: i + n, text: string(d[i : i+n]), ind: true}, nil
	}
	t, err := indOther(d, i)
	l.pos = t.hi
	switch t.kind {
	case tDollarCurly:
		l.push(sDefault)
	case tIndClose:
		l.pop()
	default:
	}
	return t, err
}

// indexNUL is the place of the first NUL byte in b, or -1.
func indexNUL(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return -1
}

// indRun is the length of the run of an indented string's literal text at
// i: ([^$']|\$[^{']|'[^'$])+.
func indRun(d []byte, i int) int {
	j := i
	for j < len(d) {
		switch d[j] {
		case '$', '\'':
			if indRunEnds(d, j) {
				return j - i
			}
			j += 2
		default:
			j++
		}
	}
	return j - i
}

// indRunEnds reports whether the $ or the quote at j ends a run of text in
// an indented string: at the end of the file, before a quote, as ${ or
// as '$.
func indRunEnds(d []byte, j int) bool {
	return j+1 >= len(d) || d[j+1] == '\'' || d[j] == '$' && d[j+1] == '{' || d[j] == '\'' && d[j+1] == '$'
}

// indOther is the token at i of an indented string where no run of
// literal text starts: two quotes then $, and a lone $, stand for $; three
// quotes for two; two quotes, a backslash and a byte for the escape; ${
// starts an interpolation; two quotes close the string; and one quote
// stands for itself.
func indOther(d []byte, i int) (token, error) {
	switch {
	case hasAt(d, i, "'''"):
		return token{kind: tIndStr, lo: i, hi: i + 3, text: "''"}, nil
	case hasAt(d, i, "''$"):
		return token{kind: tIndStr, lo: i, hi: i + 3, text: "$"}, nil
	case hasAt(d, i, "''\\") && i+3 < len(d):
		text, err := unescape(d[i+2:i+4], i+2)
		return token{kind: tIndStr, lo: i, hi: i + 4, text: text}, err
	case hasAt(d, i, "''"):
		return token{kind: tIndClose, lo: i, hi: i + 2}, nil
	case hasAt(d, i, "${"):
		return token{kind: tDollarCurly, lo: i, hi: i + 2}, nil
	}
	return token{kind: tIndStr, lo: i, hi: i + 1, text: string(d[i])}, nil
}
