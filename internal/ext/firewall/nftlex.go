package firewall

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// nft's scanner (src/scanner.l in nftables 1.1.3) reads a file into tokens:
// a word of letters, digits and _ . / - : *, a string in double quotes that
// may run over lines, a $ or an @ before a name, punctuation, and a line
// end. A # starts a comment that runs to the line's end, and a \ before a
// line end joins the next line. A word that holds a : is split there, as
// the scanner reads 22:accept as three tokens, unless it is an IPv6 or a
// MAC address.

// The kinds of a token.
const (
	tWord    = iota
	tString  // in double quotes, without them
	tPunct   // { } [ ] ( ) , ; : = | & ^ ! < > + == != <= >= << >> .
	tNewline // a line end the scanner hands the parser
	tVar     // $name, the name without the $
	tSetRef  // @name, the name without the @
)

// tok is one token and where it stands. unresolved marks a token that
// stands for a define errata could not resolve, kept as $name; defined one
// that a define's value gave, which nft takes only where a value stands;
// flagList a comma such a value joins its values with outside { }.
type tok struct {
	kind       int
	text       string
	file       string
	line       int
	unresolved bool
	defined    bool
	flagList   bool // a comma that joins a define's values outside a set, a list nft takes only of flags
}

// is reports whether t is the word or punctuation text.
func (t tok) is(text string) bool {
	return (t.kind == tWord || t.kind == tPunct) && t.text == text
}

// sep reports whether t ends a statement: a line end or a ;.
func (t tok) sep() bool {
	return t.kind == tNewline || t.kind == tPunct && t.text == ";"
}

// wordByte reports whether c is a byte of a word.
func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_./:-*", c) >= 0
}

// twoPunct are the punctuation tokens of two bytes.
var twoPunct = []string{"==", "!=", "<=", ">=", "<<", ">>"}

// lexer is the state of one file's scan.
type lexer struct {
	file string
	data string
	pos  int
	line int
	out  []tok
	max  int
}

// lexNft scans one file into tokens, refusing what the scanner refuses: a
// string that does not end, a \ before anything but a line end, and a byte
// no token takes. max bounds the tokens, so a file of more is refused.
func lexNft(file string, data []byte, max int) ([]tok, error) {
	l := &lexer{file: file, data: string(data), line: 1, max: max}
	for l.pos < len(l.data) {
		if err := l.next(); err != nil {
			return nil, &keyedRefusal{key: "syntax token", at: tok{file: file, line: l.line}, err: fmt.Errorf("%s:%d: %w", file, l.line, err)}
		}
		if len(l.out) > l.max {
			return nil, &keyedRefusal{key: "limit max_bytes", err: fmt.Errorf("%s: more than %d tokens, the most max_bytes allows; raise max_bytes", file, l.max)}
		}
	}
	return l.out, nil
}

// emit adds a token at the current line.
func (l *lexer) emit(kind int, text string) {
	l.out = append(l.out, tok{kind: kind, text: text, file: l.file, line: l.line})
}

// next scans the token, blank or comment at pos.
func (l *lexer) next() error {
	c := l.data[l.pos]
	if blank, err := l.space(c); blank || err != nil {
		return err
	}
	switch {
	case c == '\\':
		return l.backslash()
	case c == '"':
		return l.str()
	case c == '$' || c == '@':
		return l.ref(c)
	case wordByte(c):
		l.word()
	default:
		return l.punct(c)
	}
	return nil
}

// space passes over the blank, line end or comment at pos, and reports
// whether there was one; a line end is a token.
func (l *lexer) space(c byte) (bool, error) {
	switch c {
	case ' ', '\t':
		l.pos++
	case '\n':
		l.emit(tNewline, "\n")
		l.pos++
		l.line++
	case '#':
		return true, l.comment()
	default:
		return false, nil
	}
	return true, nil
}

// comment passes over a comment to its line's end. A comment that is all
// its line holds but blanks takes the line end too, as the scanner's
// comment_line, ^[ \t]*#.*\n, does: after a \ that joins it to the line
// before, the line after it goes on with the same statement. Both of the
// scanner's comment rules end at a line end, so a comment that ends the
// file with none is no token nft takes.
func (l *lexer) comment() error {
	whole := strings.TrimLeft(l.data[strings.LastIndexByte(l.data[:l.pos], '\n')+1:l.pos], " \t") == ""
	for l.pos < len(l.data) && l.data[l.pos] != '\n' {
		l.pos++
	}
	if l.pos == len(l.data) {
		return errors.New("a comment that ends the file with no line end, which nft refuses")
	}
	if whole {
		l.pos++
		l.line++
	}
	return nil
}

// backslash reads a \ before a line end, which joins the lines.
func (l *lexer) backslash() error {
	if l.pos+1 >= len(l.data) || l.data[l.pos+1] != '\n' {
		return errors.New("a \\ before no line end, which nft refuses")
	}
	l.pos += 2
	l.line++
	return nil
}

// str reads a string in double quotes, which holds no quote and may hold
// a line end.
func (l *lexer) str() error {
	end := strings.IndexByte(l.data[l.pos+1:], '"')
	if end < 0 {
		return errors.New("a string with no closing \", which nft refuses")
	}
	text := l.data[l.pos+1 : l.pos+1+end]
	l.emit(tString, text)
	l.line += strings.Count(text, "\n")
	l.pos += end + 2
	return nil
}

// ref reads $name or @name.
func (l *lexer) ref(c byte) error {
	start := l.pos + 1
	end := start
	for end < len(l.data) && wordByte(l.data[end]) && l.data[end] != ':' && l.data[end] != '*' {
		end++
	}
	if end == start {
		return fmt.Errorf("a %c with no name after it, which nft refuses", c)
	}
	kind := tVar
	if c == '@' {
		kind = tSetRef
	}
	l.emit(kind, l.data[start:end])
	l.pos = end
	return nil
}

// word reads a word, split at each : that is no part of an address.
func (l *lexer) word() {
	start := l.pos
	for l.pos < len(l.data) && wordByte(l.data[l.pos]) {
		l.pos++
	}
	w := l.data[start:l.pos]
	if !strings.Contains(w, ":") || colonWord(w) {
		l.emit(tWord, w)
		return
	}
	for i, part := range strings.Split(w, ":") {
		if i > 0 {
			l.emit(tPunct, ":")
		}
		if part != "" {
			l.emit(tWord, part)
		}
	}
}

// colonWord reports whether w, a word that holds a :, is one token to nft:
// an IPv6 address, prefix or range, or a MAC address.
func colonWord(w string) bool {
	for _, part := range strings.Split(w, "-") {
		host, _, _ := strings.Cut(part, "/")
		if _, err := netip.ParseAddr(host); err != nil && !macAddr(host) {
			return false
		}
	}
	return true
}

// macAddr reports whether w is six pairs of hex digits joined by :.
func macAddr(w string) bool {
	parts := strings.Split(w, ":")
	if len(parts) != 6 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.ParseUint(p, 16, 8); err != nil || p == "" || len(p) > 2 {
			return false
		}
	}
	return true
}

// punct reads punctuation, or refuses a byte no token takes.
func (l *lexer) punct(c byte) error {
	if l.pos+1 < len(l.data) {
		two := l.data[l.pos : l.pos+2]
		for _, p := range twoPunct {
			if two == p {
				l.emit(tPunct, two)
				l.pos += 2
				return nil
			}
		}
	}
	if strings.IndexByte("{}[](),;=|&^!<>+~", c) < 0 {
		return fmt.Errorf("the byte %s, which no token of nft takes", strconv.QuoteRune(rune(c)))
	}
	l.emit(tPunct, string(c))
	l.pos++
	return nil
}
