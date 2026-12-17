package taskrunner

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// justMaxDepth is how deep parse_expression recurses before just refuses
// the file, as it does on every platform but Windows.
const justMaxDepth = 256

// consume advances past the next significant token and moves the end of
// the expression being read to its end.
func (p *jParser) consume() jToken {
	t := p.advance()
	p.end = t.off + len(t.text)
	return t
}

// parseExpression is Parser::parse_expression: a disjunct, or one || an
// expression, which only set unstable allows.
func (p *jParser) parseExpression() (*jExpr, error) {
	if p.depth == justMaxDepth {
		return nil, p.fail(p.peek(), "the expression nests deeper than %d", justMaxDepth)
	}
	p.depth++
	defer func() { p.depth-- }()
	start := p.peek().off
	lhs, err := p.parseDisjunct()
	if err != nil || p.peek().kind != jBarBar {
		return lhs, err
	}
	p.ast.unstable = append(p.ast.unstable, p.consume())
	rhs, err := p.parseExpression()
	return p.compound(start, err, lhs, rhs)
}

// compound is an expression of the parts, which is never a literal.
func (p *jParser) compound(start int, err error, parts ...*jExpr) (*jExpr, error) {
	if err != nil {
		return nil, err
	}
	e := &jExpr{kind: jeOther, start: start, end: p.end}
	for _, part := range parts {
		e.vars = append(e.vars, part.vars...)
	}
	return e, nil
}

// parseDisjunct is Parser::parse_disjunct: a conjunct, or one && a
// disjunct.
func (p *jParser) parseDisjunct() (*jExpr, error) {
	start := p.peek().off
	lhs, err := p.parseConjunct()
	if err != nil || p.peek().kind != jAmpAmp {
		return lhs, err
	}
	p.ast.unstable = append(p.ast.unstable, p.consume())
	rhs, err := p.parseDisjunct()
	return p.compound(start, err, lhs, rhs)
}

// parseConjunct is Parser::parse_conjunct: a conditional, a / before a
// conjunct, or a value with / or + and a conjunct after it.
func (p *jParser) parseConjunct() (*jExpr, error) {
	start := p.peek().off
	if p.keyword("if") {
		p.consume()
		return p.parseConditional(start)
	}
	if p.peek().kind == jSlash {
		p.consume()
		rhs, err := p.parseConjunct()
		return p.compound(start, err, rhs)
	}
	value, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	if k := p.peek().kind; k == jSlash || k == jPlus {
		p.consume()
		rhs, err := p.parseConjunct()
		return p.compound(start, err, value, rhs)
	}
	return value, nil
}

// parseConditional is Parser::parse_conditional, after its if.
func (p *jParser) parseConditional(start int) (*jExpr, error) {
	cond, err := p.parseCondition()
	if err != nil {
		return nil, err
	}
	then, err := p.braced()
	if err != nil {
		return nil, err
	}
	if !p.keyword("else") {
		return nil, p.unexpected()
	}
	p.consume()
	var otherwise *jExpr
	if p.keyword("if") {
		p.consume()
		otherwise, err = p.parseConditional(p.peek().off)
	} else {
		otherwise, err = p.braced()
	}
	return p.compound(start, err, cond, then, otherwise)
}

// braced is an expression between braces.
func (p *jParser) braced() (*jExpr, error) {
	if err := p.expectIn(jBraceL); err != nil {
		return nil, err
	}
	e, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	err = p.expectIn(jBraceR)
	return e, err
}

// expectIn is expect inside an expression, which moves its end.
func (p *jParser) expectIn(k jKind) error {
	if p.peek().kind != k {
		return p.unexpected()
	}
	p.consume()
	return nil
}

// parseCondition is Parser::parse_condition: two expressions and ==, !=,
// =~ or !~ between them.
func (p *jParser) parseCondition() (*jExpr, error) {
	start := p.peek().off
	lhs, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case jBangEquals, jEqualsTilde, jBangTilde, jEqualsEquals:
		p.consume()
	default:
		return nil, p.unexpected()
	}
	rhs, err := p.parseExpression()
	return p.compound(start, err, lhs, rhs)
}

// shellExpanded reports whether the next tokens are x and a string with
// nothing between them, next_is_shell_expanded_string.
func (p *jParser) shellExpanded() bool {
	i := p.next
	for i < len(p.tokens) && p.tokens[i].kind == jWhitespace {
		i++
	}
	return i+1 < len(p.tokens) && p.tokens[i].kind == jIdentifier && p.tokens[i].text == "x" && p.tokens[i+1].kind == jString
}

// parseValue is Parser::parse_value.
func (p *jParser) parseValue() (*jExpr, error) {
	t := p.peek()
	switch {
	case t.kind == jString || p.shellExpanded():
		return p.parseStringValue(t)
	case t.kind == jBacktick:
		return p.parseBacktick(t)
	case t.kind == jIdentifier && t.text == "assert":
		return p.parseAssert()
	case t.kind == jIdentifier:
		return p.parseName(t)
	case t.kind == jParenL:
		return p.parseGroup(t)
	}
	return nil, p.unexpected()
}

// parseStringValue reads a string, from t.
func (p *jParser) parseStringValue(t jToken) (*jExpr, error) {
	lit, err := p.parseStringLiteral()
	if err != nil {
		return nil, err
	}
	p.end = lit.tok.off + len(lit.tok.text)
	return &jExpr{kind: jeString, plain: lit.plain, cooked: lit.cooked, start: t.off, end: p.end}, nil
}

// parseName reads the name t: a call when a ( follows, else a variable.
func (p *jParser) parseName(t jToken) (*jExpr, error) {
	p.consume()
	if p.peek().kind == jParenL {
		return p.parseCall(t)
	}
	return &jExpr{kind: jeVar, vars: []jToken{t}, start: t.off, end: p.end}, nil
}

// parseBacktick reads the backtick t, refusing one that starts with #!.
func (p *jParser) parseBacktick(t jToken) (*jExpr, error) {
	p.consume()
	n := 1
	if indented(t.text) {
		n = 3
	}
	contents := t.text[n : len(t.text)-n]
	if n == 3 {
		contents = unindent(contents)
	}
	if strings.HasPrefix(contents, "#!") {
		return nil, p.fail(t, "a backtick may not start with #!")
	}
	return &jExpr{kind: jeBacktick, start: t.off, end: p.end}, nil
}

// parseGroup reads an expression between parentheses, from t.
func (p *jParser) parseGroup(t jToken) (*jExpr, error) {
	p.consume()
	inner, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if err := p.expectIn(jParenR); err != nil {
		return nil, err
	}
	return &jExpr{kind: jeGroup, vars: inner.vars, start: t.off, end: p.end}, nil
}

// parseAssert reads assert(condition, expression).
func (p *jParser) parseAssert() (*jExpr, error) {
	start := p.consume().off
	if err := p.expectIn(jParenL); err != nil {
		return nil, err
	}
	cond, err := p.parseCondition()
	if err != nil {
		return nil, err
	}
	if err := p.expectIn(jComma); err != nil {
		return nil, err
	}
	msg, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	err = p.expectIn(jParenR)
	return p.compound(start, err, cond, msg)
}

// parseCall reads a call's arguments, parse_sequence, and holds it to a
// function just has, with the count of arguments it takes, as
// Thunk::resolve does. which is unstable.
func (p *jParser) parseCall(name jToken) (*jExpr, error) {
	p.consume()
	var args []*jExpr
	for p.peek().kind != jParenR {
		arg, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.peek().kind != jComma {
			break
		}
		p.consume()
	}
	if err := p.expectIn(jParenR); err != nil {
		return nil, err
	}
	arity, ok := justFunctions[name.text]
	if !ok {
		return nil, p.fail(name, "unknown function %s", name.text)
	}
	if len(args) < arity[0] || len(args) > arity[1] {
		return nil, p.fail(name, "the function %s takes %d to %d arguments and is given %d", name.text, arity[0], arity[1], len(args))
	}
	if name.text == "which" {
		p.ast.unstable = append(p.ast.unstable, name)
	}
	e, err := p.compound(name.off, nil, args...)
	e.kind = jeCall
	return e, err
}

// cookEscapes is cook_string: the value of a " string's text, or why just
// refuses an escape in it.
func cookEscapes(raw string) (string, string) {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			b.WriteByte(raw[i])
			continue
		}
		i++
		if i == len(raw) {
			return "", "unterminated escape"
		}
		n, bad := cookEscape(&b, raw[i:])
		if bad != "" {
			return "", bad
		}
		i += n
	}
	return b.String(), ""
}

// jEscapes are the escapes of one character after a \, and what each
// writes; a \ before a line end writes nothing.
var jEscapes = map[byte]string{'n': "\n", 'r': "\r", 't': "\t", '\\': "\\", '"': "\"", '\n': ""}

// cookEscape writes to b what the escape after a \, at the start of rest,
// stands for, and is how many bytes past its first it runs.
func cookEscape(b *strings.Builder, rest string) (int, string) {
	if text, ok := jEscapes[rest[0]]; ok {
		b.WriteString(text)
		return 0, ""
	}
	if rest[0] != 'u' {
		return 0, "invalid escape sequence \\" + string([]rune(rest)[:1])
	}
	r, n, bad := unicodeEscape(rest[1:])
	if bad != "" {
		return 0, bad
	}
	b.WriteRune(r)
	return n, ""
}

// unicodeEscape reads {hex} after \u: the character, how many bytes it
// took, or why just refuses it.
func unicodeEscape(s string) (rune, int, string) {
	if !strings.HasPrefix(s, "{") {
		return 0, 0, "a \\u escape needs a {"
	}
	end := strings.IndexByte(s, '}')
	if end < 0 {
		end = len(s)
	}
	hex := s[1:end]
	if msg := hexDigits(hex); msg != "" {
		return 0, 0, msg
	}
	switch {
	case end == len(s):
		return 0, 0, "an unterminated \\u escape"
	case hex == "":
		return 0, 0, "an empty \\u escape"
	}
	v, _ := strconv.ParseUint(hex, 16, 32)
	if v > utf8.MaxRune || v >= 0xD800 && v <= 0xDFFF {
		return 0, 0, "a \\u escape out of Unicode's range"
	}
	return rune(v), end + 1, ""
}

// hexDigits refuses hex, the digits of a \u escape, unless each is a hex
// digit and they are 6 at most.
func hexDigits(hex string) string {
	for i := range len(hex) {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(hex[i])) {
			return "a \\u escape holds a character that is no hex digit"
		}
		if i == 6 {
			return "a \\u escape has more than 6 hex digits"
		}
	}
	return ""
}

// unindent is just's unindent: the text with the indentation its lines
// share taken off, a blank first or last line dropped, and each blank
// line between them one line end.
func unindent(text string) string {
	lines := splitLines(text)
	common := commonIndent(lines)
	var b strings.Builder
	for i, line := range lines {
		switch {
		case !blankLine(line):
			b.WriteString(line[len(common):])
		case i != 0 && i != len(lines)-1:
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// splitLines is text's lines, each with its line end.
func splitLines(text string) []string {
	var lines []string
	start := 0
	for i := range len(text) {
		if text[i] == '\n' || i == len(text)-1 {
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	return lines
}

// commonIndent is the longest indentation every line that is not blank
// starts with.
func commonIndent(lines []string) string {
	common, found := "", false
	for _, line := range lines {
		if blankLine(line) {
			continue
		}
		ind := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if !found {
			common, found = ind, true
			continue
		}
		n := 0
		for n < len(common) && n < len(ind) && common[n] == ind[n] {
			n++
		}
		common = common[:n]
	}
	return common
}

// blankLine is just's blank: only spaces, tabs, CRs and LFs.
func blankLine(line string) bool {
	return strings.Trim(line, " \t\r\n") == ""
}
