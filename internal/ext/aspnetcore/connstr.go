package aspnetcore

import (
	"errors"
	"strings"
	"unicode"
)

// pair is one keyword and value of a connection string.
type pair struct{ key, value string }

// parseConnection reads s as .NET 10's DbConnectionStringBuilder reads a
// connection string (DbConnectionOptions.GetKeyValuePair, without ODBC's
// rules): pairs of keyword=value apart by ;, white space and empty pairs
// skipped; a keyword ends at the first = not doubled, == stands for = in
// it, and it is trimmed at its end and written in lower case; a value is
// trimmed, or in ' or " with the quote doubled inside, and an unquoted
// value may not end in a quote. A keyword with an empty value sets nothing,
// and the last pair of a keyword holds. What it refuses DbConnectionString
// Builder refuses.
func parseConnection(s string) ([]pair, error) {
	ws, err := connWrites(s)
	var out []pair
	for _, w := range ws {
		out = setPair(out, w.key, w.value)
	}
	return out, err
}

// write is one keyword=value pair of a connection string as written, its
// value nil when it is empty.
type write struct {
	key   string
	value *string
}

// connWrites is every pair of s in the order it writes them, a keyword
// written twice twice, as DbConnectionOptions chains them and a
// provider's builder sets them one by one; nil when s does not parse, as
// parseConnection reads it.
func connWrites(s string) ([]write, error) {
	var out []write
	rs := []rune(s)
	for i := 0; i < len(rs); {
		p := &connParser{}
		next, err := p.pair(rs, i)
		if err != nil {
			return nil, err
		}
		i = next
		if p.key != "" {
			out = append(out, write{key: p.key, value: p.value})
		}
	}
	return out, nil
}

// setPair gives key its value in pairs: a nil value takes the keyword out,
// and a keyword already there keeps its place.
func setPair(pairs []pair, key string, value *string) []pair {
	for i, p := range pairs {
		if p.key != key {
			continue
		}
		if value == nil {
			return append(pairs[:i], pairs[i+1:]...)
		}
		pairs[i].value = *value
		return pairs
	}
	if value == nil {
		return pairs
	}
	return append(pairs, pair{key: key, value: *value})
}

// errConnSyntax is DbConnectionOptions' refusal of a string it cannot read.
var errConnSyntax = errors.New("the connection string does not parse as DbConnectionStringBuilder reads one (\"Format of the initialization string does not conform to specification\")")

// state is a state of connParser, DbConnectionOptions' ParserState.
type state int

const (
	nothingYet state = iota
	inKey
	keyEqual
	keyEnd
	unquoted
	doubleQuoted
	doubleQuotedQuote
	singleQuoted
	singleQuotedQuote
	quotedEnd
	nullEnd
)

// step is what a state makes of a character: the next state, whether the
// character goes in the buffer, and whether the pair ends there, before it.
type step struct {
	next state
	keep bool
	end  bool
}

// connParser reads one pair: the buffer of the keyword or the value being
// read, and the keyword and value read.
type connParser struct {
	buf   []rune
	key   string
	value *string
}

// pair reads the pair at rs[i:] and returns where the next pair starts.
func (p *connParser) pair(rs []rune, i int) (int, error) {
	st, c := nothingYet, rune(0)
	for ; i < len(rs); i++ {
		c = rs[i]
		s, err := p.step(st, c)
		if err != nil {
			return 0, err
		}
		st = s.next
		if s.end {
			break
		}
		if s.keep {
			p.buf = append(p.buf, c)
		}
	}
	if err := p.finish(st); err != nil {
		return 0, err
	}
	if c == ';' && i < len(rs) {
		i++
	}
	return i, nil
}

// step takes c in state st, by the state's own method.
func (p *connParser) step(st state, c rune) (step, error) { return steps[st](p, c) }

// steps are the states' methods, by state.
var steps = [...]func(*connParser, rune) (step, error){
	nothingYet:        (*connParser).nothingYet,
	inKey:             (*connParser).inKey,
	keyEqual:          (*connParser).keyEqual,
	keyEnd:            (*connParser).keyEnd,
	unquoted:          (*connParser).unquoted,
	doubleQuoted:      quotedIn(doubleQuoted),
	doubleQuotedQuote: quoteAfter(doubleQuotedQuote),
	singleQuoted:      quotedIn(singleQuoted),
	singleQuotedQuote: quoteAfter(singleQuotedQuote),
	quotedEnd:         (*connParser).quotedEnd,
	nullEnd:           (*connParser).nullEnd,
}

// to is the step to next, keeping the character in the buffer or not.
func to(next state, keep bool) (step, error) { return step{next: next, keep: keep}, nil }

func (p *connParser) nothingYet(c rune) (step, error) {
	switch {
	case c == ';' || unicode.IsSpace(c):
		return to(nothingYet, false)
	case c == 0:
		return to(nullEnd, false)
	case c == '=':
		return to(keyEqual, false)
	}
	// A control character starts a keyword, which inKey and finish refuse.
	return to(inKey, true)
}

func (p *connParser) inKey(c rune) (step, error) {
	switch {
	case c == '=':
		return to(keyEqual, false)
	case !unicode.IsSpace(c) && unicode.IsControl(c):
		return step{}, errConnSyntax
	}
	return to(inKey, true)
}

// keyEqual follows an =: a second one is an = of the keyword, and else
// the keyword ends and c is the first character after it.
func (p *connParser) keyEqual(c rune) (step, error) {
	if c == '=' {
		return to(inKey, true)
	}
	if p.key = keyName(p.buf); p.key == "" {
		return step{}, errConnSyntax
	}
	p.buf = p.buf[:0]
	return p.keyEnd(c)
}

func (p *connParser) keyEnd(c rune) (step, error) {
	switch {
	case unicode.IsSpace(c):
		return to(keyEnd, false)
	case c == '\'':
		return to(singleQuoted, false)
	case c == '"':
		return to(doubleQuoted, false)
	case c == ';' || c == 0:
		return step{next: keyEnd, end: true}, nil
	case unicode.IsControl(c):
		return step{}, errConnSyntax
	}
	return to(unquoted, true)
}

func (p *connParser) unquoted(c rune) (step, error) {
	if !unicode.IsSpace(c) && (unicode.IsControl(c) || c == ';') {
		return step{next: unquoted, end: true}, nil
	}
	return to(unquoted, true)
}

// quotedIn is the state inside a value quoted with st's quote: the quote
// may end it, and a NUL is refused.
func quotedIn(st state) func(*connParser, rune) (step, error) {
	return func(_ *connParser, c rune) (step, error) {
		switch c {
		case quoteOf(st):
			return to(st+1, false)
		case 0:
			return step{}, errConnSyntax
		}
		return to(st, true)
	}
}

// quoteAfter is the state after a quote inside a quoted value, st: a second
// quote is the quote itself, and else the value ended before c.
func quoteAfter(st state) func(*connParser, rune) (step, error) {
	return func(p *connParser, c rune) (step, error) {
		if c == quoteOf(st) {
			return to(st-1, true)
		}
		v := string(p.buf)
		p.value = &v
		return p.quotedEnd(c)
	}
}

func (p *connParser) quotedEnd(c rune) (step, error) {
	switch {
	case unicode.IsSpace(c):
		return to(quotedEnd, false)
	case c == ';':
		return step{next: quotedEnd, end: true}, nil
	case c == 0:
		return to(nullEnd, false)
	}
	return step{}, errConnSyntax
}

func (p *connParser) nullEnd(c rune) (step, error) {
	if c == 0 || unicode.IsSpace(c) {
		return to(nullEnd, false)
	}
	return step{}, errConnSyntax
}

// quoteOf is the quote of a quoted state.
func quoteOf(st state) rune {
	if st == doubleQuoted || st == doubleQuotedQuote {
		return '"'
	}
	return '\''
}

// finish ends the pair in state st, at the end of the string, a ; or a
// character that ends a value.
func (p *connParser) finish(st state) error {
	switch st {
	case inKey, doubleQuoted, singleQuoted:
		return errConnSyntax
	case keyEqual:
		if p.key = keyName(p.buf); p.key == "" {
			return errConnSyntax
		}
	case unquoted:
		v := strings.TrimFunc(string(p.buf), unicode.IsSpace)
		if strings.HasSuffix(v, "'") || strings.HasSuffix(v, `"`) {
			return errConnSyntax
		}
		p.value = &v
	case doubleQuotedQuote, singleQuotedQuote:
		v := string(p.buf)
		p.value = &v
	case nothingYet, keyEnd, quotedEnd, nullEnd:
		// Nothing, an empty value, or a value already kept.
	}
	return nil
}

// keyName is a keyword as DbConnectionOptions keeps it: trimmed at its end
// and in lower case as ToLowerInvariant writes it, each rune by its simple
// lower case but İ (U+0130), which .NET's invariant casing keeps.
func keyName(buf []rune) string {
	return strings.Map(func(r rune) rune {
		if r == 'İ' {
			return r
		}
		return unicode.ToLower(r)
	}, strings.TrimRightFunc(string(buf), unicode.IsSpace))
}
