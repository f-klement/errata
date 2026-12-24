package po

import (
	"fmt"
	"strconv"
	"strings"
)

// asciiNames are the names of ASCII among gettext's portable charsets,
// which it compares without case, as it compares UTF-8.
var asciiNames = []string{"ASCII", "US-ASCII", "ANSI_X3.4-1968"}

// placeholder is the charset a template (POT) writes before a translator
// chooses one. msgfmt reads a file of it as ASCII, with a warning, and
// refuses one that writes a character past ASCII.
const placeholder = "CHARSET"

// check refuses a catalog whose header has msgid_plural, which names no
// header gettext reads, one whose charset errata does not read, and one
// msgfmt refuses for a message it writes. errata refuses what msgfmt
// --use-fuzzy refuses, since it reads a fuzzy message too.
func (c *catalog) check(path string, src source) error {
	if h := c.header; h != nil && h.plural != nil {
		return fmt.Errorf("%s:%d: the header entry (msgid \"\") has msgid_plural, and a header has one msgstr", path, h.line)
	}
	for _, e := range c.entries {
		if err := e.checkNewlines(path); err != nil {
			return err
		}
	}
	return c.checkCharset(path, src)
}

// written reports whether msgfmt writes e to its MO file: e has a
// translation. A fuzzy one is written with --use-fuzzy.
func (e *entry) written() bool { return e.forms[0].text != "" }

// checkNewlines refuses a written message whose msgid starts or ends with
// a newline where its msgid_plural or a translation does not, or the
// reverse, which msgfmt calls a fatal error.
func (e *entry) checkNewlines(path string) error {
	if !e.written() || e.id.text == "" {
		return nil
	}
	for _, edge := range []struct {
		name string
		has  func(string) bool
	}{
		{"begin", func(s string) bool { return strings.HasPrefix(s, "\n") }},
		{"end", func(s string) bool { return strings.HasSuffix(s, "\n") }},
	} {
		if other, ok := e.unlike(edge.has); !ok {
			return fmt.Errorf("%s:%d: 'msgid' and '%s' entries do not both %s with '\\n', as msgfmt says", path, e.msgstrLine, other, edge.name)
		}
	}
	return nil
}

// unlike names the first of e's msgid_plural and translations for which
// has differs from e's msgid, with ok false; ok is true when none does.
func (e *entry) unlike(has func(string) bool) (string, bool) {
	want := has(e.id.text)
	if e.plural == nil {
		return "msgstr", has(e.forms[0].text) == want
	}
	if has(e.plural.text) != want {
		return "msgid_plural", false
	}
	for i, f := range e.forms {
		if has(f.text) != want {
			return "msgstr[" + strconv.Itoa(i) + "]", false
		}
	}
	return "", true
}

// checkCharset refuses a charset other than UTF-8, ASCII and the
// placeholder; a character past ASCII outside a comment of a file that
// declares ASCII, which msgfmt calls an invalid multibyte sequence, or one
// an escape writes in a message msgfmt writes; and one in a message msgfmt
// writes when the header declares the placeholder or no charset.
func (c *catalog) checkCharset(path string, src source) error {
	charset, line, ok := c.charset()
	if ok && !readable(charset) {
		return fmt.Errorf("%s:%d: the header declares the charset %s; errata reads a catalog in UTF-8 or ASCII and does not decode another, so convert it with msgconv --to-code=UTF-8", path, line, strconv.Quote(charset))
	}
	if ok && strings.EqualFold(charset, "UTF-8") {
		return nil
	}
	if ok && foldIn(asciiNames, charset) {
		return checkASCII(path, src, charset, c.pastASCII(true))
	}
	e := c.pastASCII(false)
	switch {
	case e == nil:
		return nil
	case ok:
		return fmt.Errorf("%s:%d: a character past ASCII in a message of a file whose header declares the charset %s, which msgfmt refuses; declare charset=UTF-8", path, e.line, strconv.Quote(charset))
	}
	return fmt.Errorf("%s:%d: a character past ASCII in a message of a file whose header declares no charset, which msgfmt refuses; add a header entry with Content-Type: text/plain; charset=UTF-8", path, e.line)
}

// checkASCII refuses a character past ASCII outside a comment of src,
// whose header declares charset, one of the names of ASCII, and written, a
// message msgfmt writes whose escapes write one, or nil. msgfmt converts
// each message it writes from the declared charset, its previous strings
// (#|) with it, measured with msgfmt 0.23.1: a fuzzy message whose escapes
// write one is refused with --use-fuzzy alone.
func checkASCII(path string, src source, charset string, written *entry) error {
	if at := stringPastASCII(src.data); at >= 0 {
		return fmt.Errorf("%s:%d: a character past ASCII in a file whose header declares the charset %s, which msgfmt calls an invalid multibyte sequence; declare charset=UTF-8", path, src.lineOf(at), strconv.Quote(charset))
	}
	if written != nil {
		return fmt.Errorf("%s:%d: an escape writes a character past ASCII in a message of a file whose header declares the charset %s, which msgfmt calls input not valid in that encoding; declare charset=UTF-8", path, written.msgstrLine, strconv.Quote(charset))
	}
	return nil
}

// stringPastASCII is the offset in data of the first line that holds a
// character past ASCII and is no comment, or -1. data is read as lex_getc
// reads it, so a comment that a backslash runs on over the next line holds
// that line too. A line of an obsolete message or of previous strings is
// no comment: msgfmt reads its strings too.
func stringPastASCII(data string) int {
	off := 0
	for line := range strings.Lines(data) {
		t := strings.TrimLeft(line, " \t\f\v")
		comment := strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#~") && !strings.HasPrefix(t, "#|")
		if !comment && strings.IndexFunc(line, func(r rune) bool { return r > 0x7f }) >= 0 {
			return off
		}
		off += len(line)
	}
	return -1
}

// pastASCII is the first message msgfmt writes that holds a character
// past ASCII in its msgctxt, msgid, msgid_plural or a translation, or in
// its previous strings when previous is set, or nil. A message msgfmt does
// not write may hold one: msgfmt does not look. Only an ASCII file was
// measured to count the previous strings, so the others do not.
func (c *catalog) pastASCII(previous bool) *entry {
	for _, e := range c.entries {
		if !e.written() {
			continue
		}
		strs := append([]str{e.id}, e.forms...)
		if previous {
			strs = append(strs, e.previous...)
		}
		if e.ctx != nil {
			strs = append(strs, *e.ctx)
		}
		if e.plural != nil {
			strs = append(strs, *e.plural)
		}
		for _, s := range strs {
			if strings.IndexFunc(s.text, func(r rune) bool { return r > 0x7f }) >= 0 {
				return e
			}
		}
	}
	return nil
}

// readable reports whether errata reads a file whose header declares
// charset: UTF-8, ASCII by any of its names, or the placeholder.
func readable(charset string) bool {
	return strings.EqualFold(charset, "UTF-8") || charset == placeholder || foldIn(asciiNames, charset)
}

// charset is the charset the header declares, as gettext reads it: the
// text after the first "charset=" of its msgstr up to a blank or a line
// end; the line of the string that holds it; and whether there is one.
func (c *catalog) charset() (string, int, bool) {
	h := c.header
	if h == nil {
		return "", 0, false
	}
	text := h.forms[0].text
	at := strings.Index(text, "charset=")
	if at < 0 {
		return "", 0, false
	}
	start := at + len("charset=")
	end := strings.IndexAny(text[start:], " \t\n")
	if end < 0 {
		end = len(text) - start
	}
	return text[start : start+end], h.lineAt(at), true
}

// foldIn reports whether names holds s, case ignored.
func foldIn(names []string, s string) bool {
	for _, n := range names {
		if strings.EqualFold(n, s) {
			return true
		}
	}
	return false
}

// lineAt is the line of the string of the header's msgstr that holds byte
// off of its text, or of its last string when off is the text's end.
func (e *entry) lineAt(off int) int {
	line := e.forms[0].line
	for _, s := range e.segments {
		if s.start > off {
			break
		}
		line = s.line
	}
	// Strings that are empty start where the next one does: the last of
	// those at off is the one that holds it, which the loop keeps.
	return line
}

// field is a field of the header: its value, and the line of the string
// that holds the value's start.
type field struct {
	value string
	line  int
}

// field is the header field name, found as gettext finds a field: a line of
// the msgstr that starts with the name and a colon. Its value is the rest of
// that line after the blanks that follow the colon. A field written twice is
// refused, since the two values may differ and errata would have to choose.
func (e *entry) field(path, name string) (field, bool, error) {
	at := valueStarts(e.forms[0].text, name)
	switch len(at) {
	case 0:
		return field{}, false, nil
	case 1:
		return e.fieldAt(at[0]), true, nil
	}
	return field{}, false, fmt.Errorf("%s:%d: the header sets %s twice, at lines %d and %d, and errata does not choose between them; remove one", path, e.lineAt(at[1]), name, e.lineAt(at[0]), e.lineAt(at[1]))
}

// fieldAt is the field whose value starts at offset at of the msgstr's
// text and runs to its line's end.
func (e *entry) fieldAt(at int) field {
	text := e.forms[0].text
	end := strings.IndexByte(text[at:], '\n')
	if end < 0 {
		end = len(text) - at
	}
	return field{value: text[at : at+end], line: e.lineAt(at)}
}

// valueStarts are the offsets in text where the value of each line that
// sets the field name starts, after the colon and the blanks after it.
func valueStarts(text, name string) []int {
	var out []int
	for start := 0; start <= len(text); {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text) - start
		}
		if strings.HasPrefix(text[start:start+end], name+":") {
			at := start + len(name) + 1
			for at < start+end && (text[at] == ' ' || text[at] == '\t') {
				at++
			}
			out = append(out, at)
		}
		start += end + 1
	}
	return out
}
