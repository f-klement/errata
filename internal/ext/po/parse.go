package po

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The grammar follows gettext 0.23.1's po-gram.y as msgfmt was measured to
// read it. A message is, in order: comments; previous strings ("#|"), which
// must come right before msgctxt or msgid, with no comment between; an
// optional msgctxt; msgid; and either msgstr, or msgid_plural and the forms
// msgstr[0], msgstr[1] and on, numbered from 0 without a gap. Each keyword
// takes one or more strings, which are joined. Every token of a message is
// obsolete ("#~") or none is. Two messages of one msgctxt and msgid are
// refused, obsolete ones included, and a message without msgctxt is not
// one whose msgctxt is "". The header is the message whose msgid is "" and
// which has no msgctxt.

// str is a string list's text, its strings joined after their escapes,
// and the line its first string starts on.
type str struct {
	text string
	line int
}

// comment is a comment the kind keeps: its kind, the character after its
// '#' (',' or '!' for flags, '.' for an extracted comment, ':' for
// references), its text after that, and its line.
type comment struct {
	kind byte
	text string
	line int
}

// segment is where one string of a header's msgstr starts in the joined
// text, and its line.
type segment struct {
	start, line int
}

// entry is one message: the line its msgctxt or msgid starts on, whether it
// is obsolete or fuzzy, its context (nil without msgctxt), msgid,
// msgid_plural (nil without one), the forms of its msgstr, the comments it
// keeps, and for the header the strings of its msgstr.
type entry struct {
	line     int
	obsolete bool
	fuzzy    bool
	ctx      *str
	id       str
	plural   *str
	forms    []str
	// msgstrLine is the line of the first msgstr keyword, where msgfmt
	// reports a translation it refuses.
	msgstrLine int
	// previous is the strings of its "#|" lines, which msgfmt converts
	// from the declared charset with the message.
	previous []str
	comments []comment
	segments []segment
}

// isHeader reports whether e is the header entry.
func (e *entry) isHeader() bool { return !e.obsolete && e.ctx == nil && e.id.text == "" }

// catalog is a file's messages: those not obsolete, in the file's order,
// and the header among them, or nil.
type catalog struct {
	entries []*entry
	header  *entry
}

// unitBytes is the bytes of max_bytes the reader allows each entry or
// comment of a file: a file holding more keywords msgid and '#' than
// max_bytes over unitBytes is refused before it is read. What the reader
// builds is an entry for each msgid and a kept comment for each '#', so the
// bound holds a read to some 23 times max_bytes in all it allocates
// (TestTheReadCostsBoundedMemory); a real catalog writes 60 bytes or more
// for each.
const unitBytes = 8

// parse reads data, the file path, as a catalog, or says why msgfmt or
// errata refuses it.
func parse(path string, data []byte, maxBytes int64) (*catalog, error) {
	if err := vouch(path, data, maxBytes); err != nil {
		return nil, err
	}
	p := &parser{l: newLexer(path, data), seen: map[string]int{}, cat: &catalog{}}
	if err := p.messages(); err != nil {
		return nil, err
	}
	return p.cat, p.cat.check(path, p.l.source)
}

// vouch refuses a binary MO file, by the magic number either byte order
// writes; a file that starts with a byte order mark, which msgfmt calls a
// syntax error; bytes that are not UTF-8; a CR that no LF follows; or more
// entries and comments than max_bytes allows (unitBytes).
func vouch(path string, data []byte, maxBytes int64) error {
	if bytes.HasPrefix(data, []byte("\xde\x12\x04\x95")) || bytes.HasPrefix(data, []byte("\x95\x04\x12\xde")) {
		return fmt.Errorf("%s: a binary MO catalog, which errata does not read; name the PO file msgfmt compiles it from", path)
	}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		return fmt.Errorf("%s:1: the file starts with a byte order mark, which msgfmt calls a syntax error; save the file without it", path)
	}
	if at := invalidUTF8(data); at >= 0 {
		return fmt.Errorf("%s:%d: a byte that is not UTF-8; errata reads a catalog in UTF-8 and does not guess another encoding", path, lineOf(data, at))
	}
	if at := loneCR(data); at >= 0 {
		return fmt.Errorf("%s:%d: a CR that no LF follows, where errata ends a line and msgfmt does not; save the file with LF or CRLF line ends", path, lineOf(data, at))
	}
	units := int64(bytes.Count(data, []byte("msgid")) + bytes.Count(data, []byte("#")))
	if limit := maxBytes / unitBytes; units > limit {
		return fmt.Errorf("%s: the file holds %d keywords msgid and comments, more than the %d that max_bytes %d allows (one for every %d bytes); raise max_bytes", path, units, limit, maxBytes, unitBytes)
	}
	return nil
}

// invalidUTF8 is the offset of the first byte of data that is not UTF-8,
// or -1 when it all is.
func invalidUTF8(data []byte) int {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

// loneCR is the offset of the first CR of data that no LF follows, or -1.
func loneCR(data []byte) int {
	for i := bytes.IndexByte(data, '\r'); i >= 0; {
		if i+1 == len(data) || data[i+1] != '\n' {
			return i
		}
		k := bytes.IndexByte(data[i+1:], '\r')
		if k < 0 {
			return -1
		}
		i += 1 + k
	}
	return -1
}

// lineOf is the line of offset off in data, which holds no lone CR.
func lineOf(data []byte, off int) int { return bytes.Count(data[:off], []byte("\n")) + 1 }

// parser reads a file's messages from its tokens, with one token of
// lookahead. pending are the comments read since the last message, fuzzy
// whether one of them flags the next message fuzzy, and seen the line of
// each message by its msgctxt and msgid.
type parser struct {
	l       lexer
	tok     token
	peeked  bool
	pending []comment
	fuzzy   bool
	seen    map[string]int
	cat     *catalog
}

// peek is the next token, which stays next.
func (p *parser) peek() (token, error) {
	if !p.peeked {
		t, err := p.l.next()
		if err != nil {
			return token{}, err
		}
		p.tok, p.peeked = t, true
	}
	return p.tok, nil
}

// take drops the token peek returned.
func (p *parser) take() { p.peeked = false }

// syntax is msgfmt's syntax error at t, saying what errata read there.
func (p *parser) syntax(t token, what string) error {
	return p.l.errAt(t.line, "a syntax error, as msgfmt says: %s", what)
}

// messages reads the file's messages and the comments between them.
func (p *parser) messages() error {
	for {
		t, err := p.peek()
		switch {
		case err != nil:
			return err
		case t.kind == tEOF:
			return nil
		case t.kind == tComment:
			p.take()
			p.keep(t)
		case startsMessage(t):
			if err := p.message(t.obsolete); err != nil {
				return err
			}
		default:
			return p.syntax(t, describe(t)+" where a message starts with msgctxt or msgid")
		}
	}
}

// startsMessage reports whether t starts a message: its msgctxt or msgid,
// or its previous strings.
func startsMessage(t token) bool {
	return t.previous || isKeyword(t, "msgctxt") || isKeyword(t, "msgid")
}

// isKeyword reports whether t is the keyword name, and not a previous one.
func isKeyword(t token, name string) bool {
	return t.kind == tKeyword && t.text == name && !t.previous
}

// keep holds comment t for the next message: its flags, extracted comments
// and references, and whether it flags the message fuzzy.
func (p *parser) keep(t token) {
	if t.text == "" {
		return
	}
	switch k := t.text[0]; k {
	case ',', '!':
		// Measured: msgfmt 0.23.1 takes the fuzzy flag from the last
		// flag line alone, so "#, fuzzy" then "#, c-format" is not fuzzy.
		p.fuzzy = hasFlag(t.text[1:], "fuzzy")
		p.pending = append(p.pending, comment{kind: k, text: t.text[1:], line: t.line})
	case '.', ':':
		p.pending = append(p.pending, comment{kind: k, text: t.text[1:], line: t.line})
	}
}

// message reads one message, obsolete or not, and the comments before it.
func (p *parser) message(obsolete bool) error {
	e := &entry{obsolete: obsolete, fuzzy: p.fuzzy, comments: p.pending}
	p.pending, p.fuzzy = nil, false
	var err error
	if e.previous, err = p.previous(obsolete); err != nil {
		return err
	}
	t, err := p.keyword(obsolete, "msgctxt", "msgid")
	if err != nil {
		return err
	}
	e.line = t.line
	if t.text == "msgctxt" {
		ctx, err := p.strings(t, obsolete, nil)
		if err != nil {
			return err
		}
		e.ctx = &ctx
		if t, err = p.keyword(obsolete, "msgid"); err != nil {
			return err
		}
	}
	if e.id, err = p.strings(t, obsolete, nil); err != nil {
		return err
	}
	if err := p.translation(e); err != nil {
		return err
	}
	return p.add(e)
}

// previous reads the previous strings of a message, "#|" lines of an
// optional msgctxt, msgid and an optional msgid_plural, and returns their
// strings, which errata returns as no value: they say what the msgid was
// before it changed.
func (p *parser) previous(obsolete bool) ([]str, error) {
	kws := []string{"msgctxt", "msgid", "msgid_plural"}
	var strs []str
	for len(kws) > 0 {
		t, err := p.peek()
		if err != nil || !t.previous {
			return strs, err
		}
		var s str
		if kws, s, err = p.previousKeyword(t, kws, obsolete); err != nil {
			return nil, err
		}
		strs = append(strs, s)
	}
	return strs, nil
}

// previousKeyword takes t, which must be one of kws, and its strings, and
// returns the keywords that may follow it and the strings.
func (p *parser) previousKeyword(t token, kws []string, obsolete bool) ([]string, str, error) {
	i := slices.Index(kws, t.text)
	switch {
	case t.kind != tKeyword || i < 0:
		return nil, str{}, p.syntax(t, describe(t)+" in the previous strings (#|), which hold msgctxt, msgid and msgid_plural in that order")
	case t.obsolete != obsolete:
		return nil, str{}, p.l.errAt(t.line, "inconsistent use of #~, as msgfmt says: a message is obsolete in every line or in none")
	}
	p.take()
	s, err := p.strings(t, obsolete, nil)
	return kws[i+1:], s, err
}

// keyword takes the next token, which must be one of names, not previous,
// and obsolete as the message is.
func (p *parser) keyword(obsolete bool, names ...string) (token, error) {
	t, err := p.peek()
	if err != nil {
		return token{}, err
	}
	switch {
	case t.kind == tComment:
		return token{}, p.syntax(t, "a comment inside a message, where "+strings.Join(names, " or ")+" was due; a message's comments come before it, and its previous strings (#|) right before its msgctxt or msgid")
	case t.kind != tKeyword || t.previous || !slices.Contains(names, t.text):
		return token{}, p.syntax(t, describe(t)+" where "+strings.Join(names, " or ")+" was due")
	case t.obsolete != obsolete:
		return token{}, p.l.errAt(t.line, "inconsistent use of #~, as msgfmt says: a message is obsolete in every line or in none")
	}
	p.take()
	return t, nil
}

// translation reads e's msgstr, or its msgid_plural and the forms after it.
func (p *parser) translation(e *entry) error {
	t, err := p.peek()
	switch {
	case err != nil:
		return err
	case isKeyword(t, "msgid_plural"):
		return p.plural(e)
	case isKeyword(t, "msgstr"):
		return p.singular(e)
	}
	return p.l.errAt(e.line, "missing 'msgstr' section, as msgfmt says: a message's msgid is followed by its msgstr")
}

// plural reads e's msgid_plural and its forms.
func (p *parser) plural(e *entry) error {
	t, err := p.keyword(e.obsolete, "msgid_plural")
	if err != nil {
		return err
	}
	plural, err := p.strings(t, e.obsolete, nil)
	if err != nil {
		return err
	}
	e.plural = &plural
	return p.forms(e)
}

// singular reads e's msgstr, keeping where its strings start for the
// header.
func (p *parser) singular(e *entry) error {
	t, err := p.keyword(e.obsolete, "msgstr")
	if err != nil {
		return err
	}
	e.msgstrLine = t.line
	n, err := p.peek()
	if err != nil {
		return err
	}
	if n.kind == tOpen {
		return p.l.errAt(e.line, "missing 'msgid_plural' section, as msgfmt says: msgstr[n] is a plural form, and the message has no msgid_plural")
	}
	var segs *[]segment
	if e.isHeader() {
		segs = &e.segments
	}
	form, err := p.strings(t, e.obsolete, segs)
	e.forms = []str{form}
	return err
}

// forms reads the plural forms of e, msgstr[0] first, each index one more
// than the one before.
func (p *parser) forms(e *entry) error {
	for {
		t, err := p.peek()
		if err != nil {
			return err
		}
		if !isKeyword(t, "msgstr") {
			if len(e.forms) == 0 {
				return p.l.errAt(e.line, "missing 'msgstr' section, as msgfmt says: a message's msgid_plural is followed by msgstr[0]")
			}
			return nil
		}
		if _, err := p.keyword(e.obsolete, "msgstr"); err != nil {
			return err
		}
		if len(e.forms) == 0 {
			e.msgstrLine = t.line
		}
		if err := p.index(t, len(e.forms)); err != nil {
			return err
		}
		form, err := p.strings(t, e.obsolete, nil)
		if err != nil {
			return err
		}
		e.forms = append(e.forms, form)
	}
}

// index reads the [n] after the msgstr at, which must be want.
func (p *parser) index(at token, want int) error {
	got, err := p.bracketed(at)
	if err != nil {
		return err
	}
	if n := strings.TrimLeft(got, "0"); n == strconv.Itoa(want) || n == "" && want == 0 {
		return nil
	}
	if want == 0 {
		return p.l.errAt(at.line, "first plural form has nonzero index, as msgfmt says: msgstr[%s], where msgstr[0] was due", got)
	}
	return p.l.errAt(at.line, "plural form has wrong index, as msgfmt says: msgstr[%s], where msgstr[%d] was due", got, want)
}

// bracketed reads the '[', number and ']' after the msgstr at, and returns
// the number's digits.
func (p *parser) bracketed(at token) (string, error) {
	var got string
	for i, kind := range []int{tOpen, tNumber, tClose} {
		t, err := p.peek()
		if err != nil {
			return "", err
		}
		if t.kind != kind || t.obsolete != at.obsolete || t.previous {
			return "", p.syntax(t, describe(t)+" where msgstr[n] was due: after msgid_plural, each msgstr is numbered")
		}
		if i == 1 {
			got = t.text
		}
		p.take()
	}
	return got, nil
}

// strings reads the strings after the keyword kw, one or more, joined, and
// refuses a text whose escapes wrote bytes that are not UTF-8. segs, when
// not nil, gets where each string starts in the text.
func (p *parser) strings(kw token, obsolete bool, segs *[]segment) (str, error) {
	out, err := p.joined(kw, obsolete, segs)
	if err != nil {
		return str{}, err
	}
	if out.line < 0 {
		t, _ := p.peek()
		return str{}, p.syntax(t, kw.text+" is followed by "+describe(t)+", where a string was due")
	}
	if strings.IndexByte(out.text, 4) >= 0 {
		return str{}, p.l.errAt(out.line, "context separator <EOT> within string, as msgfmt says: an escape writes the byte 4, which gettext keeps to separate a msgctxt from its msgid")
	}
	if !utf8.ValidString(out.text) {
		return str{}, p.l.errAt(out.line, "the escapes of the %s string write bytes that are not UTF-8; errata reads a catalog in UTF-8, so write the character itself", kw.text)
	}
	return out, nil
}

// joined reads the strings after kw, previous as kw is and obsolete as the
// message is, as one text at the line of the first; at line -1 when there
// is none.
func (p *parser) joined(kw token, obsolete bool, segs *[]segment) (str, error) {
	var b strings.Builder
	out := str{line: -1}
	for {
		t, err := p.peek()
		if err != nil {
			return str{}, err
		}
		if t.kind != tString || t.previous != kw.previous {
			out.text = b.String()
			return out, nil
		}
		if t.obsolete != obsolete {
			return str{}, p.l.errAt(t.line, "inconsistent use of #~, as msgfmt says: a message is obsolete in every line or in none")
		}
		p.take()
		if out.line < 0 {
			out.line = t.line
		}
		if segs != nil {
			*segs = append(*segs, segment{start: b.Len(), line: t.line})
		}
		b.WriteString(t.text)
	}
}

// add keeps e, refusing a second message of its msgctxt and msgid.
func (p *parser) add(e *entry) error {
	key := "\x00" + e.id.text
	if e.ctx != nil {
		key = "\x01" + e.ctx.text + "\x04" + e.id.text
	}
	if first, ok := p.seen[key]; ok {
		return p.l.errAt(e.line, "duplicate message definition, as msgfmt says: %s was defined first at line %d", name(e), first)
	}
	p.seen[key] = e.line
	if e.obsolete {
		return nil
	}
	p.cat.entries = append(p.cat.entries, e)
	if e.isHeader() {
		p.cat.header = e
	}
	return nil
}

// name names e's message in a message.
func name(e *entry) string {
	if e.ctx == nil {
		return "msgid " + strconv.Quote(e.id.text)
	}
	return "msgid " + strconv.Quote(e.id.text) + " with msgctxt " + strconv.Quote(e.ctx.text)
}

// describe names token t in a message.
func describe(t token) string {
	switch t.kind {
	case tEOF:
		return "the end of the file"
	case tKeyword:
		return "the keyword " + t.text
	case tString:
		return "a string"
	case tComment:
		return "a comment"
	case tNumber:
		return "the number " + t.text
	}
	return strconv.Quote(t.text)
}

// hasFlag reports whether the flags text, a "#," or "#!" comment after
// those two characters, holds the word flag. Words are split at commas and
// blanks, as gettext splits them, so "#, c-format fuzzy" is fuzzy. It
// splits nothing off, since a line of many flags would cost a word each.
func hasFlag(text, flag string) bool {
	for {
		at := strings.Index(text, flag)
		if at < 0 {
			return false
		}
		end := at + len(flag)
		if (at == 0 || isFlagSep(text[at-1])) && (end == len(text) || isFlagSep(text[end])) {
			return true
		}
		text = text[end:]
	}
}

// isFlagSep reports whether c ends a word of flags.
func isFlagSep(c byte) bool { return c == ',' || c == ' ' || c == '\t' }
