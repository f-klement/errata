package rsyslog

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// kind is the kind of a token, as grammar.y names it.
type kind uint8

const (
	tEOF kind = iota
	tIF
	tFOREACH
	tReload
	tThen
	tDo
	tOr
	tAnd
	tNot
	tCmp // a comparison; text is the operator as written
	tIn
	tNumber
	tVar
	tString
	tFunc
	tExists
	tName
	tStop
	tElse
	tCall
	tCallIndirect
	tSet
	tReset
	tUnset
	tContinue
	tBeginObj // text names the object: global, module, input ...
	tBeginTpl
	tBeginRuleset
	tBeginProperty
	tBeginConstant
	tBeginInclude
	tBeginAction
	tEndObj
	tPropFilt
	tPriFilt
	tLegacyAction
	tLegacyRuleset
	tBSDTag
	tBSDHost
	tPunct // one character: ( ) [ ] , = & { } ; + - * / %
)

// state is a start condition of lexer.l.
type state uint8

const (
	sInitial state = iota
	sInObj
	sExpr
	sInCall
	sProcCall
	sComment
	sInclude
	nStates
)

// token is one token the lexer returns: its kind, the text it matched,
// the string it stands for, decoded as the lexer decodes it, and where it
// starts.
type token struct {
	kind kind
	text string
	val  string
	// computed marks a string the lexer takes from a backtick, which
	// rsyslogd fills from the environment or a file.
	computed bool
	file     string
	line     int
	// buf and off are the buffer the token is in and where it starts.
	buf *buffer
	off int
}

// punct reports whether t is the punctuation text.
func (t *token) punct(text string) bool { return t.kind == tPunct && t.text == text }

// rule is one rule of lexer.l: the pattern, compiled to match at the
// start of the text and to take the longest match, whether it matches only
// at the start of a line (flex's ^), the length of a trailing \n that the
// pattern tests and does not take (flex's $), and what a match does.
type rule struct {
	re   *regexp.Regexp
	bol  bool
	tail int
	act  func(l *lexer, text string) (*token, error)
}

// pattern compiles one flex pattern, written in RE2's syntax: flex's
// "case-insensitive" option holds for every rule, and a $ at the end
// tests for a newline it does not take.
func pattern(p string, act func(l *lexer, text string) (*token, error)) rule {
	r := rule{act: act}
	if strings.HasPrefix(p, "^") {
		r.bol, p = true, p[1:]
	}
	if strings.HasSuffix(p, "$") && !strings.HasSuffix(p, `\$`) {
		r.tail, p = 1, p[:len(p)-1]+`\n`
	}
	r.re = regexp.MustCompile(`(?i)^(?:` + p + `)`)
	r.re.Longest()
	return r
}

// lit is a pattern of literal text.
func lit(s string, act func(l *lexer, text string) (*token, error)) rule {
	return pattern(regexp.QuoteMeta(s), act)
}

// emit returns a token of kind k and, when to is not nState, moves the
// lexer to start condition to.
func emit(k kind, to state) func(l *lexer, text string) (*token, error) {
	return func(l *lexer, text string) (*token, error) {
		if to != nStates {
			l.state = to
		}
		return l.tok(k, text, text), nil
	}
}

// skip takes the text and returns no token.
func skip(*lexer, string) (*token, error) { return nil, nil }

// invalid is lexer.l's last rule of a state, a character no other rule
// takes, which rsyslogd reports as an error.
func invalid(where string) func(l *lexer, text string) (*token, error) {
	return func(_ *lexer, text string) (*token, error) {
		return nil, fmt.Errorf("rsyslogd refuses the character %q %s", text, where)
	}
}

// opener returns the token that opens an object, such as module(, of
// kind k, naming the object for tBeginObj, and moves the lexer into it.
func opener(k kind, name string) func(l *lexer, text string) (*token, error) {
	return func(l *lexer, text string) (*token, error) {
		l.state = sInObj
		return l.tok(k, text, name), nil
	}
}

// The strings of each start condition, as lexer.l's patterns take them.
const (
	exprSingle   = `'([^'\\]|\\['"\\$bntr]|\\x[0-9a-f][0-9a-f]|\\[0-7][0-7][0-7])*'`
	exprDouble   = `"([^"\\$]|\\["'\\$bntr]|\\x[0-9a-f][0-9a-f]|\\[0-7][0-7][0-7])*"`
	exprDollar   = `"([^"\\]|\\["'\\$bntr]|\\x[0-9a-f][0-9a-f]|\\[0-7][0-7][0-7])*"`
	exprBacktick = "`([^`\\\\]|\\\\['`\"\\\\bntr]|\\\\x[0-9a-f][0-9a-f]|\\\\[0-7][0-7][0-7])*`"
	objDouble    = `"([^"\\]|\\['"?\\abfnrtv]|\\[0-7]{1,3})*"`
	objBacktick  = "`([^`\\\\]|\\\\['`?\\\\abfnrtv]|\\\\[0-7]{1,3})*`"
)

// rules are lexer.l's rules of each start condition, in the file's order,
// which breaks a tie between two matches of one length.
var rules [nStates][]rule

func init() {
	rules[sInitial] = initialRules()
	rules[sExpr] = exprRules()
	rules[sInObj] = objRules()
	rules[sInCall] = []rule{
		pattern(`[ \t\n]`, skip),
		pattern(`.`, invalid("in a call statement")),
		pattern(`[a-zA-Z][a-zA-Z0-9\-_\.]*`, emit(tName, sInitial)),
	}
	rules[sProcCall] = []rule{
		lit("(", emit(tPunct, nStates)),
		pattern(exprSingle, stringToken(false)),
		pattern(exprDouble, stringToken(false)),
		lit(",", emit(tPunct, nStates)),
		lit(")", emit(tPunct, sInitial)),
		pattern(`[ \t\n]+`, skip),
		pattern(`.`, invalid("in an expression")),
	}
	rules[sComment] = []rule{
		lit("*/", func(l *lexer, _ string) (*token, error) { l.state = l.before; return nil, nil }),
		pattern(`([^*]|\n)+|.`, skip),
	}
	rules[sInclude] = []rule{
		pattern(`.|\n`, skip),
		pattern(`[^ \t\n]+`, func(l *lexer, text string) (*token, error) {
			l.state = sInitial
			return nil, l.includeConfig(text)
		}),
	}
}

// initialRules are the rules of INITIAL.
func initialRules() []rule {
	r := []rule{
		lit("if", emit(tIF, sExpr)),
		lit("foreach", emit(tFOREACH, sExpr)),
		lit("reload_lookup_table", emit(tReload, sProcCall)),
		lit("&", emit(tPunct, nStates)),
		lit("{", emit(tPunct, nStates)),
		lit("}", emit(tPunct, nStates)),
		lit("stop", emit(tStop, nStates)),
		lit("else", emit(tElse, nStates)),
		lit("call", emit(tCall, sInCall)),
		lit("call_indirect", emit(tCallIndirect, sExpr)),
		lit("set", emit(tSet, sExpr)),
		lit("reset", emit(tReset, sExpr)),
		lit("unset", emit(tUnset, sExpr)),
		lit("continue", emit(tContinue, nStates)),
		lit("preprocfilelinenumber(", invalid("that rsyslogd's own line numbering writes; errata reads no line that sets it")),
	}
	objs := []struct {
		name string
		k    kind
	}{
		{"main_queue", tBeginObj}, {"timezone", tBeginObj}, {"parser", tBeginObj}, {"global", tBeginObj},
		{"template", tBeginTpl}, {"ruleset", tBeginRuleset}, {"property", tBeginProperty},
		{"constant", tBeginConstant}, {"input", tBeginObj}, {"module", tBeginObj},
		{"lookup_table", tBeginObj}, {"dyn_stats", tBeginObj}, {"percentile_stats", tBeginObj},
		{"include", tBeginInclude}, {"action", tBeginAction},
	}
	for _, o := range objs {
		r = append(r, pattern(regexp.QuoteMeta(o.name)+`[ \n\t]*\(`, opener(o.k, o.name)))
	}
	return append(r,
		pattern(`^[ \t]*:\$?[a-z\-]+[ ]*,[ ]*!?[a-z]+[ ]*,[ ]*"(\\"|[^"])*"`, filterToken(tPropFilt)),
		pattern(`^[ \t]*[\*a-z][\*a-z]*[0-7]*[\.,][,!=;\.\*a-z0-7]+`, filterToken(tPriFilt)),
		pattern("~|\\*|\\-/[^*][^\\n]*|/[^*][^\\n]*|:[a-z0-9]+:[^\\n]*|[\\|\\.\\-@\\^?~>][^\\n]+|[a-z0-9_][a-z0-9_\\-\\+,;]*", emit(tLegacyAction, nStates)),
		lit("/*", func(l *lexer, _ string) (*token, error) { l.before, l.state = l.state, sComment; return nil, nil }),
		pattern(`\$[a-z]+.*$`, directive),
		pattern(`![^ \t\n]+[ \t]*$`, emit(tBSDTag, nStates)),
		pattern(`[+-]\*[ \t\n]*#.*$`, emit(tBSDHost, nStates)),
		pattern(`[+-]\*[ \t\n]*$`, emit(tBSDHost, nStates)),
		pattern(`^[ \t]*[+-][a-z0-9.:-]+[ \t]*$`, emit(tBSDHost, nStates)),
		pattern(`\#.*\n`, skip),
		pattern(`[\n\t ]`, skip),
		pattern(`.`, invalid("here")),
	)
}

// exprRules are the rules of EXPR, the expression after if, set and their
// kind.
func exprRules() []rule {
	r := []rule{
		lit("(", emit(tPunct, nStates)),
		lit("then", emit(tThen, sInitial)),
		lit("do", emit(tDo, sInitial)),
		lit(";", emit(tPunct, sInitial)),
		lit("or", emit(tOr, nStates)),
		lit("and", emit(tAnd, nStates)),
		lit("not", emit(tNot, nStates)),
	}
	for _, c := range []string{"=", ",", "*", "/", "%", "+", "&", "-", "[", "]", ")"} {
		r = append(r, lit(c, emit(tPunct, nStates)))
	}
	for _, c := range []string{"==", "<=", ">=", "!=", "<>", "<", ">", "contains"} {
		r = append(r, lit(c, emit(tCmp, nStates)))
	}
	r = append(r, lit("in", emit(tIn, nStates)))
	for _, c := range []string{"contains_i", "startswith", "startswith_i"} {
		r = append(r, lit(c, emit(tCmp, nStates)))
	}
	return append(r,
		pattern(`0[0-7]+|0x[0-9a-f]+|([1-9][0-9]*|0)`, emit(tNumber, nStates)),
		pattern(`\$[$!./]?[@a-z_]*[!@a-z0-9\-_\.\[\]]*`, emit(tVar, nStates)),
		pattern(exprSingle, stringToken(false)),
		pattern(exprBacktick, stringToken(true)),
		pattern(exprDouble, stringToken(false)),
		pattern(exprDollar, func(_ *lexer, text string) (*token, error) {
			return nil, fmt.Errorf("rsyslogd refuses a $ in double quotes that no \\ escapes, in %s", text)
		}),
		pattern(`[ \t\n]`, skip),
		lit("exists", emit(tExists, nStates)),
		pattern(`[a-z][a-z0-9_]*`, emit(tFunc, nStates)),
		lit("/*", func(l *lexer, _ string) (*token, error) { l.before, l.state = l.state, sComment; return nil, nil }),
		pattern(`.`, invalid("in an expression")),
	)
}

// objRules are the rules of INOBJ, the parameters of an object such as
// action(...).
func objRules() []rule {
	return []rule{
		lit(")", emit(tEndObj, sInitial)),
		pattern(`[a-z][a-z0-9_\.]*`, emit(tName, nStates)),
		lit(",", emit(tPunct, nStates)),
		lit("[", emit(tPunct, nStates)),
		lit("]", emit(tPunct, nStates)),
		lit("=", emit(tPunct, nStates)),
		pattern(objDouble, stringToken(false)),
		pattern(objBacktick, stringToken(true)),
		lit("/*", func(l *lexer, _ string) (*token, error) { l.before, l.state = l.state, sComment; return nil, nil }),
		pattern(`#.*$`, skip),
		pattern(`[ \n\t]`, skip),
		pattern(`.`, invalid("in an object's parameters")),
	}
}

// stringToken returns a quoted string's token, its text unescaped as
// unescapeStr does; computed marks a backtick's.
func stringToken(computed bool) func(l *lexer, text string) (*token, error) {
	return func(l *lexer, text string) (*token, error) {
		v, err := unescape(text[1 : len(text)-1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", text, err)
		}
		if computed && !strings.HasPrefix(v, "echo ") && !strings.HasPrefix(v, "cat ") {
			return nil, fmt.Errorf("%s: rsyslogd runs only echo and cat in backticks (expand_backticks, lexer.l), and reports any other", text)
		}
		t := l.tok(tString, text, v)
		t.computed = computed
		return t, nil
	}
}

// filterToken returns a PRIFILT's or a PROPFILT's token, its text without
// the white space before it, as rmLeadingSpace leaves it.
func filterToken(k kind) func(l *lexer, text string) (*token, error) {
	return func(l *lexer, text string) (*token, error) {
		return l.tok(k, text, strings.TrimLeft(text, " \t")), nil
	}
}

// directive takes a $ line: $IncludeConfig, whose first 14 bytes rsyslogd
// compares, reads the path after it; $RuleSet followed by a space is a
// token of the grammar; any other is handed to the directive's handler.
func directive(l *lexer, text string) (*token, error) {
	low := strings.ToLower(text)
	if strings.HasPrefix(low, "$includeconfig") {
		l.unread = len(text) - len("$includeconfig")
		l.state = sInclude
		return nil, nil
	}
	if strings.HasPrefix(low, "$ruleset ") {
		return l.tok(tLegacyRuleset, text, text), nil
	}
	return nil, l.onDirective(text, l.line())
}

// unescape is s with the escapes unescapeStr (rainerscript.c) reads, as
// it reads them: a letter or a quote after \, and \x and an octal escape of
// two and three digits. rsyslogd reads \v, an octal escape of fewer than
// three digits, one above \377 and \000 in ways the text does not say (a
// ?, bytes it reads past, a byte that wraps, and the end of the string),
// so errata refuses them.
func unescape(s string) (string, error) {
	if !strings.Contains(s, `\`) {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		c, n, err := escaped(s[i:])
		if err != nil {
			return "", err
		}
		b.WriteByte(c)
		i += n - 1
	}
	return b.String(), nil
}

// simpleEscapes are the bytes after \ that doUnescape reads as one byte.
var simpleEscapes = map[byte]byte{'a': 7, 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', '\'': '\'', '"': '"', '?': '?', '$': '$', '\\': '\\'}

// escaped is the byte the escape at the start of s, after its \, stands
// for, and how many bytes of s it takes. The lexer's pattern has made sure
// a byte follows the \.
func escaped(s string) (byte, int, error) {
	if c, ok := simpleEscapes[s[0]]; ok {
		return c, 1, nil
	}
	switch {
	case isHexEscape(s):
		if c := hexVal(s[1])<<4 | hexVal(s[2]); c != 0 {
			return c, 3, nil
		}
		return 0, 0, errors.New("\\x00 ends the string where rsyslogd hands it on")
	case isOctalEscape(s):
		c := (s[0]-'0')<<6 | (s[1]-'0')<<3 | (s[2] - '0')
		if c == 0 {
			return 0, 0, errors.New("\\000 ends the string where rsyslogd hands it on")
		}
		return c, 3, nil
	}
	return 0, 0, fmt.Errorf("rsyslogd reads the escape \\%c in a way the text does not say", s[0])
}

// isHexEscape reports x and two hex digits at the start of s.
func isHexEscape(s string) bool {
	return len(s) >= 3 && s[0] == 'x' && isHex(s[1]) && isHex(s[2])
}

// isOctalEscape reports three octal digits at the start of s, below 0400.
func isOctalEscape(s string) bool {
	return len(s) >= 3 && s[0] >= '0' && s[0] <= '3' && isOctal(s[1]) && isOctal(s[2])
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

func hexVal(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// lexer is rsyslogd's lexer over a stack of buffers: a file an include
// reads is read next, and the file that included it goes on after it.
type lexer struct {
	stack []*frame
	state state
	// before is the start condition a comment returns to.
	before state
	// unread is how many bytes of the last match to give back, as yyless.
	unread int
	// onDirective handles a $ line other than $IncludeConfig and $RuleSet.
	onDirective func(text string, line int) error
	// onInclude reads, in place, the files the path of an
	// $IncludeConfig names.
	onInclude func(path string, line int) error
	meter     func(n int) error
}

// frame is a buffer the lexer reads and where it is in it.
type frame struct {
	b   *buffer
	pos int
	// nl is how many newlines of the text lie before pos.
	nl int
}

// push makes b the buffer the lexer reads next.
func (l *lexer) push(b *buffer) { l.stack = append(l.stack, &frame{b: b}) }

// top is the buffer the lexer reads.
func (l *lexer) top() *frame { return l.stack[len(l.stack)-1] }

// line is the line of the file the lexer is at.
func (l *lexer) line() int {
	f := l.top()
	return f.b.lineAt(f.nl)
}

// file is the file the lexer reads.
func (l *lexer) file() string { return l.top().b.file }

// tok is a token of kind k that matched text, standing for val, at the
// lexer's place.
func (l *lexer) tok(k kind, text, val string) *token {
	f := l.top()
	return &token{kind: k, text: text, val: val, file: f.b.file, line: f.b.lineAt(f.nl), buf: f.b, off: f.pos}
}

// includeConfig hands the path of an $IncludeConfig to onInclude.
func (l *lexer) includeConfig(path string) error { return l.onInclude(path, l.line()) }

// next is the next token, an EOF token once every buffer is read.
func (l *lexer) next() (*token, error) {
	for len(l.stack) > 0 {
		f := l.top()
		if f.pos >= len(f.b.text) {
			l.stack = l.stack[:len(l.stack)-1]
			continue
		}
		t, err := l.scan(f)
		if t != nil || err != nil {
			return t, err
		}
	}
	return &token{kind: tEOF}, nil
}

// scan takes the longest match of the start condition's rules at f's
// place, the first of two of one length, and runs its rule. It returns no
// token for a rule that takes text and returns none. Every start condition
// ends on a rule that takes any one byte, so a rule always matches.
func (l *lexer) scan(f *frame) (*token, error) {
	rest := f.b.text[f.pos:]
	bol := f.pos == 0 || f.b.text[f.pos-1] == '\n'
	best, size := 0, -1
	for i, r := range rules[l.state] {
		if r.bol && !bol {
			continue
		}
		if loc := r.re.FindIndex(rest); loc != nil {
			if n := loc[1] - r.tail; n > size {
				best, size = i, n
			}
		}
	}
	if err := l.meter(size + len(rules[l.state])); err != nil {
		return nil, err
	}
	text := string(rest[:size])
	t, err := rules[l.state][best].act(l, text)
	size -= l.unread
	l.unread = 0
	f.pos += size
	f.nl += strings.Count(text[:size], "\n")
	return t, err
}

// clipText is s cut for a message.
func clipText(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}
