package taskrunner

import (
	"fmt"
	"slices"
	"strings"
)

// The just reader ports just 1.43.1's lexer (src/lexer.rs), parser
// (src/parser.rs) and the checks of its analyzer and resolvers
// (src/analyzer.rs, src/assignment_resolver.rs, src/recipe_resolver.rs)
// that refuse a justfile. Each function names the one of just's it stands
// for.

// jKind is a token's kind, TokenKind.
type jKind int

const (
	jEOF jKind = iota
	jAmpAmp
	jAsterisk
	jAt
	jBangEquals
	jBangTilde
	jBarBar
	jBackslashNewline
	jBacktick
	jBraceL
	jBraceR
	jBracketL
	jBracketR
	jColon
	jColonColon
	jColonEquals
	jComma
	jComment
	jDedent
	jDollar
	jEol
	jEquals
	jEqualsEquals
	jEqualsTilde
	jIdentifier
	jIndent
	jInterpEnd
	jInterpStart
	jParenL
	jParenR
	jPlus
	jQuestion
	jSlash
	jString
	jText
	jWhitespace
)

// jToken is a token: its kind, its text and where it starts.
type jToken struct {
	kind jKind
	text string
	off  int
}

// jLexer is just's Lexer over one file.
type jLexer struct {
	file        string
	src         string
	pos, start  int
	tokens      []jToken
	indentation []string
	recipeBody  bool
	bodyPending bool
	interpStack []int
	openDelims  []byte
}

// errJust is the error of a file just refuses.
type justError struct {
	file string
	line int
	why  string
}

func (e justError) Error() string {
	return fmt.Sprintf("%s:%d: just refuses the file: %s", e.file, e.line, e.why)
}

// fail is an error at offset off of the lexer's file.
func (l *jLexer) fail(off int, format string, args ...any) error {
	return justError{l.file, lineAt([]byte(l.src), off), fmt.Sprintf(format, args...)}
}

// lexJust is Lexer::lex: the tokens of src, or why just refuses it.
func lexJust(file, src string) ([]jToken, error) {
	l := &jLexer{file: file, src: src, indentation: []string{""}}
	if err := l.tokenize(); err != nil {
		return nil, err
	}
	return l.tokens, nil
}

// token emits the text from start to pos as a token of kind k.
func (l *jLexer) token(k jKind) {
	l.tokens = append(l.tokens, jToken{kind: k, text: l.src[l.start:l.pos], off: l.start})
	l.start = l.pos
}

func (l *jLexer) rest() string { return l.src[l.pos:] }

func (l *jLexer) atLineStart() bool { return l.pos == 0 || l.src[l.pos-1] == '\n' }

func (l *jLexer) indent() string { return l.indentation[len(l.indentation)-1] }

// tokenize is Lexer::tokenize.
func (l *jLexer) tokenize() error {
	for l.pos < len(l.src) {
		if err := l.step(); err != nil {
			return err
		}
	}
	return l.finish()
}

// step lexes what starts at pos: a line's indentation first at a line's
// start, then an interpolation's tokens, a recipe line's text or a token.
func (l *jLexer) step() error {
	if l.atLineStart() && l.start == l.pos {
		if err := l.lineStart(); err != nil || l.pos >= len(l.src) {
			return err
		}
	}
	switch {
	case len(l.interpStack) > 0:
		return l.lexInterpolation()
	case l.recipeBody:
		l.lexBody()
		return nil
	}
	return l.lexNormal()
}

// finish refuses an interpolation or a delimiter left open at the end,
// and closes every indentation.
func (l *jLexer) finish() error {
	if len(l.interpStack) > 0 {
		return l.fail(l.interpStack[len(l.interpStack)-1], "unterminated interpolation")
	}
	if len(l.openDelims) > 0 {
		return l.fail(l.pos, "unclosed delimiter %q", l.openDelims[len(l.openDelims)-1])
	}
	for len(l.indentation) > 1 {
		l.dedent()
	}
	l.token(jEOF)
	return nil
}

// lineStart is Lexer::lex_line_start: a blank line, the same indentation,
// less, or more.
func (l *jLexer) lineStart() error {
	rest := l.rest()
	n := len(rest) - len(strings.TrimLeft(rest, " \t"))
	ws, after := rest[:n], rest[n:]
	if lineEnds(after) {
		l.whitespace(ws)
		return nil
	}
	ind := l.indent()
	switch {
	case ws == ind || l.recipeBody && strings.HasPrefix(ws, ind):
		l.whitespace(ind)
	case slices.Contains(l.indentation, ws):
		for l.indent() != ws {
			l.dedent()
		}
		l.whitespace(ws)
	default:
		return l.indentMore(ws, ind)
	}
	return nil
}

// lineEnds reports whether s is empty or starts with a line end.
func lineEnds(s string) bool { return s == "" || s[0] == '\n' || strings.HasPrefix(s, "\r\n") }

// whitespace emits ws, the whitespace at pos, unless it is empty.
func (l *jLexer) whitespace(ws string) {
	if ws != "" {
		l.pos += len(ws)
		l.token(jWhitespace)
	}
}

// indentMore lexes ws, an indentation that is none of the open ones: an
// inconsistent or mixed one is refused, and a deeper one opens an indent,
// and a recipe's body after its colon. just's body_whitespace is always
// empty (it takes the index of the first character), so its checks of a
// body's mixed or inconsistent indentation reduce to these.
func (l *jLexer) indentMore(ws, ind string) error {
	switch {
	case !l.recipeBody && strings.Contains(ws, " ") && strings.Contains(ws, "\t"):
		return l.fail(l.pos, "mixed leading whitespace")
	case len(ws) < len(ind), !strings.HasPrefix(ws, ind):
		return l.fail(l.pos, "inconsistent leading whitespace")
	}
	l.pos += len(ws)
	if len(l.openDelims) > 0 {
		l.token(jWhitespace)
		return nil
	}
	l.indentation = append(l.indentation, ws)
	l.token(jIndent)
	if l.bodyPending {
		l.recipeBody = true
	}
	return nil
}

// dedent is Lexer::lex_dedent.
func (l *jLexer) dedent() {
	l.token(jDedent)
	l.indentation = l.indentation[:len(l.indentation)-1]
	l.bodyPending, l.recipeBody = false, false
}

// lexInterpolation is Lexer::lex_interpolation: tokens up to }} on one
// line.
func (l *jLexer) lexInterpolation() error {
	switch rest := l.rest(); {
	case strings.HasPrefix(rest, "}}"):
		l.interpStack = l.interpStack[:len(l.interpStack)-1]
		l.pos += 2
		l.token(jInterpEnd)
		return nil
	case rest[0] == '\n' || strings.HasPrefix(rest, "\r\n"):
		return l.fail(l.interpStack[len(l.interpStack)-1], "unterminated interpolation")
	}
	return l.lexNormal()
}

// lexBody is Lexer::lex_body: a recipe line's text up to its end or a {{,
// where {{{{ is text.
func (l *jLexer) lexBody() {
	l.bodyText()
	if l.pos > l.start {
		l.token(jText)
	}
	switch rest := l.rest(); {
	case rest == "":
	case rest[0] == '\n':
		l.pos++
		l.token(jEol)
	case rest[0] == '\r':
		l.pos += 2
		l.token(jEol)
	default:
		l.pos += 2
		l.token(jInterpStart)
		l.interpStack = append(l.interpStack, l.pos-2)
	}
}

// bodyText moves pos past a recipe line's text, to its end or to a {{
// that is not {{{{.
func (l *jLexer) bodyText() {
	for rest := l.rest(); !lineEnds(rest); rest = l.rest() {
		switch {
		case strings.HasPrefix(rest, "{{{{"):
			l.pos += 4
		case strings.HasPrefix(rest, "{{"):
			return
		default:
			l.pos++
		}
	}
}

// jSingles are the tokens of one character lex_normal emits as they are.
var jSingles = map[byte]jKind{'$': jDollar, '*': jAsterisk, '+': jPlus, ',': jComma, '/': jSlash, '?': jQuestion, '@': jAt}

// jLexers lex the tokens that start with each character lex_normal
// treats apart; any other is lexOperator's.
var jLexers = map[byte]func(*jLexer, byte) error{
	' ': (*jLexer).lexBlanks, '\t': (*jLexer).lexBlanks, '#': (*jLexer).lexComment,
	'\n': (*jLexer).lexEol, '\r': (*jLexer).lexEol, '\'': (*jLexer).lexString, '"': (*jLexer).lexString,
	'`': (*jLexer).lexString, '\\': (*jLexer).lexEscape, '(': (*jLexer).openDelim, '[': (*jLexer).openDelim,
	'{': (*jLexer).openDelim, ')': (*jLexer).closeDelim, ']': (*jLexer).closeDelim, '}': (*jLexer).closeDelim,
}

// lexNormal is Lexer::lex_normal.
func (l *jLexer) lexNormal() error {
	c := l.src[l.pos]
	if k, ok := jSingles[c]; ok {
		l.pos++
		l.token(k)
		return nil
	}
	if lex, ok := jLexers[c]; ok {
		return lex(l, c)
	}
	return l.lexOperator(c)
}

// lexBlanks lexes a run of spaces and tabs.
func (l *jLexer) lexBlanks(byte) error {
	for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t') {
		l.pos++
	}
	l.token(jWhitespace)
	return nil
}

// lexComment lexes a comment to the line's end.
func (l *jLexer) lexComment(byte) error {
	for !lineEnds(l.rest()) {
		l.pos++
	}
	l.token(jComment)
	return nil
}

// openDelim opens the delimiter c.
func (l *jLexer) openDelim(c byte) error {
	l.openDelims = append(l.openDelims, c)
	l.pos++
	l.token(map[byte]jKind{'(': jParenL, '[': jBracketL, '{': jBraceL}[c])
	return nil
}

// jPairs are the tokens of two characters.
var jPairs = map[string]jKind{"!=": jBangEquals, "!~": jBangTilde, "&&": jAmpAmp, "||": jBarBar, "==": jEqualsEquals, "=~": jEqualsTilde, ":=": jColonEquals, "::": jColonColon}

// lexOperator lexes the tokens of more than one form: !, &, |, = and :,
// and an identifier.
func (l *jLexer) lexOperator(c byte) error {
	if k, ok := jPairs[l.src[l.pos:min(l.pos+2, len(l.src))]]; ok {
		l.pos += 2
		l.token(k)
		return nil
	}
	switch {
	case c == '=':
		l.pos++
		l.token(jEquals)
	case c == ':':
		l.pos++
		l.token(jColon)
		l.bodyPending = true
	case justIdentStart(c):
		l.pos++
		for l.pos < len(l.src) && justIdentContinue(l.src[l.pos]) {
			l.pos++
		}
		l.token(jIdentifier)
	default:
		return l.lexOther()
	}
	return nil
}

// lexOther takes a byte order mark at the start of the file and refuses
// anything else lex_normal has no token for.
func (l *jLexer) lexOther() error {
	switch {
	case l.pos == 0 && strings.HasPrefix(l.src, "\ufeff"):
		// just's parser takes a byte order mark as the file's first token
		// and drops it; anywhere else it is an unexpected token.
		l.pos += len("\ufeff")
		l.start = l.pos
	case strings.HasPrefix(l.rest(), "!include"):
		return l.fail(l.pos, "!include is no longer supported; use import")
	default:
		return l.fail(l.pos, "unknown start of token %q", []rune(l.rest())[0])
	}
	return nil
}

// closeDelim pops the delimiter c closes, refusing a mismatched one.
func (l *jLexer) closeDelim(c byte) error {
	open := map[byte]byte{')': '(', ']': '[', '}': '{'}[c]
	if len(l.openDelims) == 0 || l.openDelims[len(l.openDelims)-1] != open {
		return l.fail(l.pos, "unexpected or mismatched closing delimiter %q", c)
	}
	l.openDelims = l.openDelims[:len(l.openDelims)-1]
	l.pos++
	l.token(map[byte]jKind{')': jParenR, ']': jBracketR, '}': jBraceR}[c])
	return nil
}

// lexEol is Lexer::lex_eol: a line end, which is whitespace inside an
// open delimiter.
func (l *jLexer) lexEol(byte) error {
	if l.src[l.pos] == '\r' {
		l.pos++
	}
	l.pos++
	if len(l.openDelims) > 0 {
		l.token(jWhitespace)
	} else {
		l.token(jEol)
	}
	return nil
}

// lexEscape is Lexer::lex_escape: a \ before a line end, which joins the
// next line as whitespace.
func (l *jLexer) lexEscape(byte) error {
	l.pos++
	switch {
	case strings.HasPrefix(l.rest(), "\n"):
		l.pos++
	case strings.HasPrefix(l.rest(), "\r\n"):
		l.pos += 2
	default:
		return l.fail(l.pos-1, "invalid escape sequence outside a string")
	}
	for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t') {
		l.pos++
	}
	l.token(jWhitespace)
	return nil
}

// stringDelimiters are the delimiters lex_string tries, the indented ones
// first, StringKind::ALL.
var stringDelimiters = []string{"```", "`", `"""`, `"`, "'''", "'"}

// lexString is Lexer::lex_string: a string or a backtick to its closing
// delimiter, where in a " string a \ escapes the character after it.
func (l *jLexer) lexString(byte) error {
	delim := stringDelimiter(l.rest())
	escapes := delim[0] == '"'
	l.pos += len(delim)
	escape := false
	for {
		if l.pos >= len(l.src) {
			return l.fail(l.start, "unterminated string")
		}
		if !escape && strings.HasPrefix(l.rest(), delim) {
			l.pos += len(delim)
			l.token(map[bool]jKind{true: jBacktick, false: jString}[delim[0] == '`'])
			return nil
		}
		escape = escapes && !escape && l.src[l.pos] == '\\'
		l.pos++
	}
}

// stringDelimiter is the delimiter s starts with, the longest first.
func stringDelimiter(s string) string {
	for _, d := range stringDelimiters {
		if strings.HasPrefix(s, d) {
			return d
		}
	}
	return ""
}

// justIdentStart and justIdentContinue are Lexer::is_identifier_start and
// is_identifier_continue.
func justIdentStart(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }

func justIdentContinue(c byte) bool { return justIdentStart(c) || c >= '0' && c <= '9' || c == '-' }

// justIdentifier reports whether s is an identifier.
func justIdentifier(s string) bool {
	if s == "" || !justIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !justIdentContinue(s[i]) {
			return false
		}
	}
	return true
}
