package xcconfig

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// The reader below follows Swift Build's MacroConfigFileParser, the
// xcconfig parser of Xcode's build system, line by line. Where Xcode
// reports a diagnostic and reads on, the reader stops with an error: what
// Xcode makes of the rest is its recovery, and an error is never a wrong
// value.

// statement is one line an xcconfig holds that is not blank: an include of
// the file name, optional for #include?, or an assignment of value to the
// setting name under conds.
type statement struct {
	include  bool
	optional bool
	name     string
	conds    []condition
	value    string
	line     int
}

// condition is one [param=pattern] of an assignment.
type condition struct {
	param, pattern string
}

// lineError is an error at a line of the file being read.
type lineError struct {
	line int
	msg  string
}

func (e lineError) Error() string { return "line " + strconv.Itoa(e.line) + ": " + e.msg }

// separators are U+2028 and U+2029, which Xcode ends a line at and errata
// does not (lineend), so a value's line would differ.
var separators = []string{" ", " "}

// parseFile is the statements of data, or the error that stops Xcode's
// parser or errata's reading of them.
func parseFile(data []byte) ([]statement, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("it is not UTF-8, which Xcode reads it as")
	}
	for _, s := range separators {
		if i := bytes.Index(data, []byte(s)); i >= 0 {
			line := lineend.Count(data, 0, i) + 1
			return nil, lineError{line, "it holds a line or paragraph separator, at which Xcode ends a line and errata does not"}
		}
	}
	p := &parser{b: lineend.Fold(data), line: 1}
	if err := p.parse(); err != nil {
		return nil, err
	}
	return p.out, nil
}

// parser reads one file whose line ends are each one LF.
type parser struct {
	b    []byte
	i    int
	line int
	out  []statement
}

func (p *parser) cur() byte {
	if p.i < len(p.b) {
		return p.b[p.i]
	}
	return 0
}

func (p *parser) peek() byte {
	if p.i+1 < len(p.b) {
		return p.b[p.i+1]
	}
	return 0
}

func (p *parser) atEnd() bool     { return p.i >= len(p.b) }
func (p *parser) atEOL() bool     { return p.atEnd() || p.b[p.i] == '\n' }
func (p *parser) atComment() bool { return p.cur() == '/' && p.peek() == '/' }

// fail is the error of what Xcode reports at the current line.
func (p *parser) fail(format string, args ...any) error {
	return lineError{p.line, fmt.Sprintf(format, args...)}
}

// isSpace reports whether c is a blank the parser skips: a space, a tab, a
// vertical tab or a form feed.
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' }

// isWhite reports whether c ends a directive's keyword, as isspace() does.
func isWhite(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// skipRest moves to the end of the line.
func (p *parser) skipRest() {
	for !p.atEOL() {
		p.i++
	}
}

// skipBlanks moves past blanks and a // comment, never past the line's end.
func (p *parser) skipBlanks() {
	for !p.atEnd() {
		switch {
		case isSpace(p.b[p.i]):
			p.i++
		case p.atComment():
			p.skipRest()
		default:
			return
		}
	}
}

// eol moves past the line end the parser stands at, if any.
func (p *parser) eol() {
	if p.cur() == '\n' {
		p.i++
		p.line++
	}
}

// parse reads every line: blank, a directive or an assignment.
func (p *parser) parse() error {
	for !p.atEnd() {
		p.skipBlanks()
		var err error
		switch c := p.cur(); {
		case p.atEOL():
		case c == '#':
			err = p.directive()
		case isAlpha(c) || c == '_':
			err = p.assignment()
		default:
			err = p.fail("unexpected character %s", strconv.QuoteRune(p.rune()))
		}
		if err != nil {
			return err
		}
		p.eol()
	}
	return nil
}

// rune is the character at the cursor, for a message.
func (p *parser) rune() rune {
	r, _ := utf8.DecodeRune(p.b[p.i:])
	return r
}

// directive reads #include "name" or #include? "name", and refuses any
// other directive and anything after the name but blanks and a comment.
func (p *parser) directive() error {
	p.i++
	p.skipBlanks()
	if p.atEOL() {
		return p.fail("unexpected end of line after #")
	}
	mark := p.i
	for !p.atEnd() && !isWhite(p.b[p.i]) {
		p.i++
	}
	word := string(p.b[mark:p.i])
	if word != "include" && word != "include?" {
		return p.fail("unsupported preprocessor directive %s", strconv.Quote(word))
	}
	p.skipBlanks()
	name, err := p.quoted()
	if err != nil {
		return err
	}
	p.skipBlanks()
	if !p.atEOL() {
		return p.fail("unexpected character at end of line: %s", strconv.QuoteRune(p.rune()))
	}
	p.out = append(p.out, statement{include: true, optional: word == "include?", name: name, line: p.line})
	return nil
}

// quoted reads the quoted name of an include, the cursor at its first ".
func (p *parser) quoted() (string, error) {
	if p.cur() != '"' {
		return "", p.fail("expected the quoted name of the file to include")
	}
	p.i++
	mark := p.i
	for !p.atEOL() && p.b[p.i] != '"' {
		p.i++
	}
	if p.cur() != '"' {
		return "", p.fail("unterminated file name")
	}
	p.i++
	return string(p.b[mark : p.i-1]), nil
}

// assignment reads NAME [param=pattern]... = value, the value running on
// over each line a backslash ends.
func (p *parser) assignment() error {
	mark := p.i
	p.i++
	for !p.atEnd() && isNameByte(p.b[p.i]) {
		p.i++
	}
	st := statement{name: string(p.b[mark:p.i]), line: p.line}
	p.skipBlanks()
	for p.cur() == '[' {
		c, err := p.condition()
		if err != nil {
			return err
		}
		st.conds = append(st.conds, c)
		p.skipBlanks()
	}
	if p.cur() != '=' {
		return p.fail("expected a = after %s", st.name)
	}
	p.i++
	value, err := p.value()
	if err != nil {
		return err
	}
	st.value = value
	p.out = append(p.out, st)
	return nil
}

// condition reads one [param=pattern], the cursor at its [.
func (p *parser) condition() (condition, error) {
	p.i++
	mark := p.i
	for !p.atEOL() && p.b[p.i] != '=' && p.b[p.i] != ']' {
		p.i++
	}
	if p.atEOL() {
		return condition{}, p.fail("unterminated condition")
	}
	if p.b[p.i] == ']' {
		return condition{}, p.fail("expected a = in the condition")
	}
	param := string(p.b[mark:p.i])
	p.i++
	mark = p.i
	for !p.atEOL() && p.b[p.i] != ']' {
		p.i++
	}
	if p.atEOL() {
		return condition{}, p.fail("unterminated condition")
	}
	pattern := string(p.b[mark:p.i])
	p.i++
	return condition{param, pattern}, nil
}

// value reads an assignment's value after its =: each piece a line holds,
// a piece that ends in a backslash continued on the next line, the pieces
// joined by one space and a continued piece that is blank left out.
func (p *parser) value() (string, error) {
	var pieces []string
	for {
		piece, ok := p.piece()
		if !ok {
			break
		}
		cut, continued := strings.CutSuffix(piece, `\`)
		if !continued {
			pieces = append(pieces, piece)
			break
		}
		if cut != "" && (cut[0] >= utf8.RuneSelf || cut[len(cut)-1] >= utf8.RuneSelf) {
			return "", p.fail("a value continued with a backslash starts or ends its line with a character beyond ASCII, which Xcode may trim as a blank")
		}
		if cut = strings.Trim(cut, " \t"); cut != "" {
			pieces = append(pieces, cut)
		}
		p.eol()
	}
	return strings.Join(pieces, " "), nil
}

// piece is what one line holds of a value: from the first character that
// is no blank to a // comment or the line's end, its trailing blanks and
// one trailing ; with the blanks before it trimmed; false when the line
// holds nothing but blanks and a comment.
func (p *parser) piece() (string, bool) {
	p.skipBlanks()
	if p.atEOL() {
		return "", false
	}
	mark := p.i
	for !p.atEOL() && !p.atComment() {
		p.i++
	}
	end := p.i
	if p.atComment() {
		p.skipRest()
	}
	end = p.trimBlanks(mark, end)
	if p.b[end-1] == ';' {
		end = p.trimBlanks(mark, end-1)
	}
	return string(p.b[mark:end]), true
}

// trimBlanks is end moved back past the blanks that end p.b[mark:end].
func (p *parser) trimBlanks(mark, end int) int {
	for end > mark && isSpace(p.b[end-1]) {
		end--
	}
	return end
}
