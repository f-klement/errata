package taskrunner

import (
	"errors"
	"fmt"
	"strings"
)

// The ninja reader ports ninja 1.13.2's lexer (src/lexer.in.cc) and its
// manifest parser (src/manifest_parser.cc). Each function names the one of
// ninja's it stands for, so a reader can hold the two side by side.

// ninjaToken is a token of ninja's lexer, Lexer::Token.
type ninjaToken int

const (
	nError ninjaToken = iota
	nBuild
	nColon
	nDefault
	nEquals
	nIdent
	nInclude
	nIndent
	nNewline
	nPipe
	nPipe2
	nPipeAt
	nPool
	nRuleTok
	nSubninja
	nEOF
)

// ninjaKeywords are the words ReadToken takes for a token of their own
// where its varname rule matches no longer text.
var ninjaKeywords = map[string]ninjaToken{
	"build": nBuild, "pool": nPool, "rule": nRuleTok, "default": nDefault,
	"include": nInclude, "subninja": nSubninja,
}

// ninjaLexer reads one file as Lexer does. The file holds no NUL, which
// ninja reads as its end, and no CR outside a CRLF: the reader refuses
// both before it starts.
type ninjaLexer struct {
	file string
	data []byte
	pos  int // ofs_
	last int // last_token_
}

// errNinja is the error of a file ninja refuses.
var errNinja = errors.New("ninja refuses the file")

// fail is the error Lexer::Error gives, at the line of the last token.
func (l *ninjaLexer) fail(format string, args ...any) error {
	return fmt.Errorf("%s:%d: %w: %s", l.file, lineAt(l.data, l.last), errNinja, fmt.Sprintf(format, args...))
}

// at is the byte at i, 0 past the end, as ninja's input ends in a NUL.
func (l *ninjaLexer) at(i int) byte {
	if i < len(l.data) {
		return l.data[i]
	}
	return 0
}

// isVarChar is varname's class, [a-zA-Z0-9_.-]; isSimpleVarChar is
// simple_varname's, without the dot.
func isVarChar(c byte) bool { return isSimpleVarChar(c) || c == '.' }

func isSimpleVarChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// ninjaVarName reports whether name is a whole varname.
func ninjaVarName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		if !isVarChar(name[i]) {
			return false
		}
	}
	return true
}

// comment is the end of a comment starting at p, [ ]*"#"[^\000\n]*"\n",
// or -1 when none starts there, as at a # with no newline after it.
func (l *ninjaLexer) comment(p int) int {
	for l.at(p) == ' ' {
		p++
	}
	if l.at(p) != '#' {
		return -1
	}
	for ; p < len(l.data); p++ {
		if l.data[p] == '\n' {
			return p + 1
		}
	}
	return -1
}

// newline is the end of [ ]*"\r\n" or [ ]*"\n" at p, or -1.
func (l *ninjaLexer) newline(p int) int {
	for l.at(p) == ' ' {
		p++
	}
	switch {
	case l.at(p) == '\n':
		return p + 1
	case l.at(p) == '\r' && l.at(p+1) == '\n':
		return p + 2
	}
	return -1
}

// readToken is Lexer::ReadToken.
func (l *ninjaLexer) readToken() ninjaToken {
	p := l.pos
	for {
		if end := l.comment(p); end >= 0 {
			p = end
			continue
		}
		break
	}
	start := p
	tok, end := l.tokenAt(p)
	l.last, l.pos = start, end
	if tok != nNewline && tok != nEOF {
		l.eatWhitespace()
	}
	return tok
}

// tokenAt is the token at p that is no comment, and where it ends.
func (l *ninjaLexer) tokenAt(p int) (ninjaToken, int) {
	if end := l.newline(p); end >= 0 {
		return nNewline, end
	}
	switch c := l.at(p); {
	case p >= len(l.data):
		return nEOF, p
	case c == ' ':
		return nIndent, l.span(p, func(b byte) bool { return b == ' ' })
	case isVarChar(c):
		end := l.span(p, isVarChar)
		if k, ok := ninjaKeywords[string(l.data[p:end])]; ok {
			return k, end
		}
		return nIdent, end
	}
	for _, punct := range ninjaPuncts {
		if strings.HasPrefix(string(l.data[p:min(p+2, len(l.data))]), punct.text) {
			return punct.tok, p + len(punct.text)
		}
	}
	return nError, p + 1
}

// ninjaPuncts are the tokens of punctuation, the longer first.
var ninjaPuncts = []struct {
	text string
	tok  ninjaToken
}{{"|@", nPipeAt}, {"||", nPipe2}, {"|", nPipe}, {"=", nEquals}, {":", nColon}}

// span is the end of the run of bytes from p that in takes.
func (l *ninjaLexer) span(p int, in func(byte) bool) int {
	for p < len(l.data) && in(l.data[p]) {
		p++
	}
	return p
}

// unread is Lexer::UnreadToken.
func (l *ninjaLexer) unread() { l.pos = l.last }

// peek is Lexer::PeekToken: whether the next token is t, read when it is.
func (l *ninjaLexer) peek(t ninjaToken) bool {
	if l.readToken() == t {
		return true
	}
	l.unread()
	return false
}

// eatWhitespace is Lexer::EatWhitespace: blanks and escaped line ends.
func (l *ninjaLexer) eatWhitespace() {
	for {
		switch {
		case l.at(l.pos) == ' ':
			l.pos++
		case l.at(l.pos) == '$' && l.at(l.pos+1) == '\n':
			l.pos += 2
		case l.at(l.pos) == '$' && l.at(l.pos+1) == '\r' && l.at(l.pos+2) == '\n':
			l.pos += 3
		default:
			return
		}
	}
}

// readIdent is Lexer::ReadIdent: a varname, or false.
func (l *ninjaLexer) readIdent() (string, bool) {
	start := l.pos
	end := start
	for isVarChar(l.at(end)) {
		end++
	}
	l.last = start
	if end == start {
		return "", false
	}
	l.pos = end
	l.eatWhitespace()
	return string(l.data[start:end]), true
}

// evalPiece is a piece of an EvalString: text, or a variable to look up.
type evalPiece struct {
	text  string
	isVar bool
}

// evalString is ninja's EvalString, with the text the file wrote for it
// and where that text starts.
type evalString struct {
	pieces []evalPiece
	raw    string
	start  int
}

// literal reports whether e names no variable, so its text is its value.
func (e evalString) literal() bool {
	for _, p := range e.pieces {
		if p.isVar {
			return false
		}
	}
	return true
}

// text is e's text, when it is literal.
func (e evalString) text() string {
	var b strings.Builder
	for _, p := range e.pieces {
		b.WriteString(p.text)
	}
	return b.String()
}

// empty is EvalString::empty: it holds no piece.
func (e evalString) empty() bool { return len(e.pieces) == 0 }

func (e *evalString) addText(s string) {
	if n := len(e.pieces); n > 0 && !e.pieces[n-1].isVar {
		e.pieces[n-1].text += s
		return
	}
	e.pieces = append(e.pieces, evalPiece{text: s})
}

// readEvalString is Lexer::ReadEvalString: a path, which a blank, a :, a
// | or a line end ends, or a value, which runs to its line's end.
func (l *ninjaLexer) readEvalString(path bool) (evalString, error) {
	e := evalString{start: l.pos}
	p := l.pos
	for {
		end, done, err := l.evalStep(&e, p, path)
		if done || err != nil {
			return e, err
		}
		p = end
	}
}

// evalStep reads into e what starts at p, and is where it ends; done is
// whether the string ended there.
func (l *ninjaLexer) evalStep(e *evalString, p int, path bool) (int, bool, error) {
	if p >= len(l.data) {
		l.last = p
		return p, false, l.fail("unexpected EOF")
	}
	if l.evalEnds(p, path) {
		l.endAt(e, p, path)
		return p, true, nil
	}
	switch c := l.data[p]; c {
	case ' ', ':', '|':
		e.addText(string(c))
		return p + 1, false, nil
	case '$':
		end, err := l.dollar(e, p)
		return end, false, err
	case '\r':
		l.last = p
		return p, false, l.fail("unexpected CR")
	}
	end := l.span(p, func(b byte) bool { return !strings.ContainsRune("$ :\r\n|", rune(b)) })
	e.addText(string(l.data[p:end]))
	return end, false, nil
}

// evalEnds reports whether a string ends at p: at a line end, or for a
// path at a blank, a : or a |.
func (l *ninjaLexer) evalEnds(p int, path bool) bool {
	c := l.at(p)
	return c == '\n' || c == '\r' && l.at(p+1) == '\n' || path && strings.IndexByte(" :|", c) >= 0
}

// endAt ends a read at p: a value takes its line end, and a path leaves
// what ended it and eats the blanks after it.
func (l *ninjaLexer) endAt(e *evalString, p int, path bool) {
	e.raw = string(l.data[e.start:p])
	if !path {
		p = l.newline(p)
	}
	l.pos = p
	if path {
		l.eatWhitespace()
	}
}

// dollar reads the $ escape at p into e and is where it ends.
func (l *ninjaLexer) dollar(e *evalString, p int) (int, error) {
	switch n := l.at(p + 1); {
	case strings.IndexByte("$ :", n) >= 0:
		e.addText(string(n))
		return p + 2, nil
	case l.newline(p+1) >= 0:
		return l.span(l.newline(p+1), func(b byte) bool { return b == ' ' }), nil
	case n == '{':
		if end, ok := l.braced(e, p); ok {
			return end, nil
		}
	case isSimpleVarChar(n):
		end := l.span(p+1, isSimpleVarChar)
		e.pieces = append(e.pieces, evalPiece{text: string(l.data[p+1 : end]), isVar: true})
		return end, nil
	}
	l.last = p
	return 0, l.fail("bad $-escape (literal $ must be written as $$)")
}

// braced reads ${name} at p into e, and is where it ends; ok is false
// when no name and } follow the {.
func (l *ninjaLexer) braced(e *evalString, p int) (int, bool) {
	end := l.span(p+2, isVarChar)
	if end == p+2 || l.at(end) != '}' {
		return 0, false
	}
	e.pieces = append(e.pieces, evalPiece{text: string(l.data[p+2 : end]), isVar: true})
	return end + 1, true
}
