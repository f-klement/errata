package dotenv

import (
	"strings"
	"unicode/utf8"
)

// python-dotenv 1.0.1 (src/dotenv/parser.py) reads a file one binding at a
// time, each a run of anchored regular expressions with no backtracking
// between them: white space, an optional export, a key, an optional = and
// value, an optional comment and the line's end. A binding any of them
// fails is skipped with a warning; the plugin refuses the file instead.
// The file is opened in text mode, so every line end reads as LF first.
// load_dotenv and dotenv_values then interpolate each value in order
// (main.py, resolve_variables; variables.py), unless interpolate is false.

// pyParser is python-dotenv's Reader over a text.
type pyParser struct {
	text string
	pos  int
	ls   *lines
}

// pyBinding is one binding the parser read: its key, its line, its value
// as the parser decoded it and as the file writes it between its quotes,
// and whether it has one: a key with no = has none.
type pyBinding struct {
	key, value, written string
	line                int
	set                 bool
}

// readPython is what python-dotenv's load_dotenv holds once it reads text.
// A value that interpolates to more than max_bytes is carried as the file
// writes it, not literal, and so is every value that names it. The read
// goes on, so a long key that no field asks for does not refuse the keys
// beside it, and pyResolve builds no value past max_bytes.
func readPython(text string, interpolate bool, b *budget) ([]binding, error) {
	p := &pyParser{text: text, ls: newLines(text)}
	if err := b.spend(len(text)); err != nil {
		return nil, err
	}
	k := newKeep()
	for p.pos < len(text) {
		pb, ok, err := p.binding()
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		bd := binding{key: pb.key, line: pb.line, text: pb.value, written: pb.written, literal: pb.set}
		if pb.set && interpolate {
			if bd.text, bd.literal, err = pyResolve(pb.value, k, b); err != nil {
				return nil, err
			}
		}
		k.set(bd)
	}
	return k.all(), nil
}

// binding is parse_binding: the next binding, false for white space at
// the end of the text or a comment, or the error that makes python-dotenv
// skip the binding.
func (p *pyParser) binding() (pyBinding, bool, error) {
	p.pos = skipRunes(p.text, p.pos, isPySpace)
	if p.pos == len(p.text) {
		return pyBinding{}, false, nil
	}
	p.skipExport()
	at := p.pos
	key, comment, ok := p.key()
	if !ok {
		return pyBinding{}, false, p.refuse(at)
	}
	pb := pyBinding{key: key, line: p.ls.at(at)}
	p.pos = skipRunes(p.text, p.pos, isPyInlineSpace)
	if p.pos < len(p.text) && p.text[p.pos] == '=' {
		p.pos = skipRunes(p.text, p.pos+1, isPyInlineSpace)
		if pb.value, pb.written, ok = p.value(); !ok {
			return pyBinding{}, false, p.refuse(at)
		}
		pb.set = true
	}
	p.comment()
	if !p.endOfLine() {
		return pyBinding{}, false, p.refuse(at)
	}
	return pb, !comment, nil
}

// skipExport moves past export and the white space after it, when the
// binding starts with them.
func (p *pyParser) skipExport() {
	if strings.HasPrefix(p.text[p.pos:], "export") {
		if r, n := utf8.DecodeRuneInString(p.text[p.pos+6:]); n > 0 && isPyInlineSpace(r) {
			p.pos = skipRunes(p.text, p.pos+6, isPyInlineSpace)
		}
	}
}

// refuse is the error of a binding python-dotenv skips, at the line its
// key starts on.
func (p *pyParser) refuse(at int) error {
	return errAt(p.ls.at(at), "python-dotenv skips this line, which it cannot parse, and errata does not vouch for a file whose line is skipped")
}

// key is parse_key: a comment's # reads no key, '([^']+)' a quoted one and
// ([^=\#\s]+) an unquoted one.
func (p *pyParser) key() (key string, comment, ok bool) {
	if p.pos == len(p.text) {
		return "", false, false
	}
	switch p.text[p.pos] {
	case '#':
		return "", true, true
	case '\'':
		end := strings.IndexByte(p.text[p.pos+1:], '\'')
		if end <= 0 {
			return "", false, false
		}
		key = p.text[p.pos+1 : p.pos+1+end]
		p.pos += end + 2
		return key, false, true
	}
	end := p.pos
	for end < len(p.text) {
		r, n := utf8.DecodeRuneInString(p.text[end:])
		if isPythonUnquotedKeyStop(r) {
			break
		}
		end += n
	}
	if end == p.pos {
		return "", false, false
	}
	key, p.pos = p.text[p.pos:end], end
	return key, false, true
}

// value is parse_value: a quoted value with its escapes decoded, "" at
// the end of a line, or an unquoted value without its comment and the
// white space at its end. written is the value as the file writes it, its
// quotes taken off.
func (p *pyParser) value() (value, written string, ok bool) {
	if p.pos == len(p.text) || p.text[p.pos] == '\n' {
		return "", "", true
	}
	switch q := p.text[p.pos]; q {
	case '\'', '"':
		c, found := pyClosingQuote(p.text, p.pos)
		if !found {
			return "", "", false
		}
		written = p.text[p.pos+1 : c]
		p.pos = c + 1
		return pyDecode(written, q), written, true
	}
	end := lineEnd(p.text, p.pos)
	part := p.text[p.pos:end]
	p.pos = end
	if i := pyCommentAt(part); i >= 0 {
		part = part[:i]
	}
	part = strings.TrimRightFunc(part, isPySpace)
	return part, part, true
}

// pyClosingQuote is the quote that closes the one at s for
// '((?:\\'|[^'])*)', in the order Python's engine tries them: the first
// quote no \ comes before, and when there is none, the last quote, of a
// \' pair, the greedy run gives back.
func pyClosingQuote(text string, s int) (int, bool) {
	q := text[s]
	for e := s + 1; e < len(text); e++ {
		if text[e] == q && text[e-1] != '\\' {
			return e, true
		}
	}
	c := strings.LastIndexByte(text[s+1:], q)
	return s + 1 + c, c >= 0
}

// pyDecode reads the escapes of a quoted value, as decode_escapes does with
// codecs' unicode-escape: in "...", \ before one of \'"abfnrtv, and in
// '...', \ before \ or '.
func pyDecode(s string, quote byte) string {
	escapes := `\'`
	if quote == '"' {
		escapes = `\'"abfnrtv`
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(escapes, s[i+1]) >= 0 {
			i++
			out.WriteByte(pyEscape(s[i]))
			continue
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

// pyEscape is the character unicode-escape reads for \ and c.
func pyEscape(c byte) byte {
	if i := strings.IndexByte("abfnrtv", c); i >= 0 {
		return "\a\b\f\n\r\t\v"[i]
	}
	return c
}

// pyCommentAt is where re.sub(r"\s+#.*", "", part) starts cutting part: at
// the white space before the first # that white space comes before, or -1.
func pyCommentAt(part string) int {
	for i := 1; i < len(part); i++ {
		if part[i] != '#' {
			continue
		}
		start := i
		for start > 0 {
			r, n := utf8.DecodeLastRuneInString(part[:start])
			if !isPySpace(r) {
				break
			}
			start -= n
		}
		if start < i {
			return start
		}
	}
	return -1
}

// comment is _comment, (?:[^\S\r\n]*#[^\r\n]*)?: white space and a comment
// to the end of the line, or nothing.
func (p *pyParser) comment() {
	if i := skipRunes(p.text, p.pos, isPyInlineSpace); i < len(p.text) && p.text[i] == '#' {
		p.pos = lineEnd(p.text, i)
	}
}

// endOfLine is _end_of_line: white space, then a LF or the end.
func (p *pyParser) endOfLine() bool {
	p.pos = skipRunes(p.text, p.pos, isPyInlineSpace)
	if p.pos == len(p.text) {
		return true
	}
	if p.text[p.pos] == '\n' {
		p.pos++
		return true
	}
	return false
}

// pyResolve interpolates value as resolve_variables does: each ${name} or
// ${name:-default} replaced with what the keys read so far give the name,
// and load_dotenv lets the environment override them. A name the file has
// not set by then, or set with no value, comes from the environment, and
// the value is not literal. So is a value past max_bytes. pyResolve first
// measures the value, building and charging nothing, and builds it, charged
// to b, only when it is literal and within max_bytes.
func pyResolve(value string, k *keep, b *budget) (string, bool, error) {
	n := 0
	if !pyPieces(value, k, func(s string) { n += len(s) }) || int64(n) > b.maxValue {
		return "", false, nil
	}
	if err := b.spend(n); err != nil {
		return "", false, err
	}
	var out strings.Builder
	out.Grow(n)
	pyPieces(value, k, func(s string) { out.WriteString(s) })
	return out.String(), true, nil
}

// pyPieces gives each the pieces value interpolates to, in order, and
// reports false, at the first name the file has not set by then or set to
// a value that is not literal.
func pyPieces(value string, k *keep, each func(string)) bool {
	for {
		i := strings.Index(value, "${")
		if i < 0 {
			each(value)
			return true
		}
		name, end, ok := pyVariable(value[i:])
		if !ok {
			each(value[:i+1])
			value = value[i+1:]
			continue
		}
		bd, set := k.by[name]
		if !set || !bd.literal {
			return false
		}
		each(value[:i])
		each(bd.text)
		value = value[i+end:]
	}
}

// pyVariable matches \$\{(?P<name>[^\}:]*)(?::-(?P<default>[^\}]*))?\} at
// the start of s, and returns the name and where the match ends.
func pyVariable(s string) (string, int, bool) {
	n := strings.IndexAny(s[2:], "}:")
	if n < 0 {
		return "", 0, false
	}
	n += 2
	name := s[2:n]
	if s[n] == '}' {
		return name, n + 1, true
	}
	if !strings.HasPrefix(s[n:], ":-") {
		return "", 0, false
	}
	d := strings.IndexByte(s[n+2:], '}')
	if d < 0 {
		return "", 0, false
	}
	return name, n + 3 + d, true
}
