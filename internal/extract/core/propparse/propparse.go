// Package propparse reads a Java .properties file as
// java.util.Properties.load reads it, each key and value with the line its
// key starts on. The properties reader and the gradle plugin, which reads
// gradle.properties, share it. It is core's, kept apart and importing only
// the standard library and core/lineend, so that a plugin can link it
// (ADR 0024).
package propparse

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// Budget is charged as Parse reads, and stops it with its error once
// spent.
type Budget interface{ Charge(n int) error }

// Options are how Parse reads a file.
type Options struct {
	// Latin1 reads each byte above 0x7F as the character of its value, as
	// Properties.load(InputStream) does, two bytes of UTF-8 in the key or
	// the value. Without it such a byte is kept as it is, and Pair says
	// whether the key or the value holds one, for the caller to vouch for.
	Latin1 bool
	// Budget is charged each logical line's bytes and LineWork for each
	// line end it took, the comment and blank lines skipped before it too;
	// nil charges nothing.
	Budget Budget
	// LineWork is what a line end costs.
	LineWork int
}

// Pair is one key and its value, their escapes read, at the line where the
// key starts. Key and Value are Parse's own buffer, which the next pair
// overwrites.
type Pair struct {
	Key, Value []byte
	Line       int
	// KeyHigh and ValueHigh are whether the key and the value hold a byte
	// above 0x7F, before their escapes are read.
	KeyHigh, ValueHigh bool
}

// Error is a refusal of the file at a line, in the words core.LineError
// writes.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Parse reads data as java.util.Properties.load does (its LineReader and
// loadConvert, ported step for step), and visits every key and value in
// file order, at the line where the key starts:
//
//   - a line ends at \n, \r or \r\n; space, \t and \f are white space;
//   - a line whose first character other than white space is # or ! is a
//     comment, and so is one that starts a logical line after a \ ended the
//     line before it with nothing else on it;
//   - an odd number of \ at the end of a line joins the next line to it,
//     without the \, the line break and the white space the next line starts
//     with; a comment line is never joined;
//   - the key runs to the first =, : or white space no \ escapes; then
//     white space, at most one = or :, and white space are skipped, and the
//     rest of the line is the value;
//   - \t \n \r \f and \uXXXX are escapes, and \ before any other character
//     is dropped; a \u without four hex digits is an error, as in Java.
//
// Properties.load keeps the last value of a key set twice; Parse visits
// every one. No byte above 0x7F is a separator, an escape or a line break
// under any encoding, so the lines are read on bytes alike. A \uXXXX
// surrogate pair is its one character, and a surrogate escape on its own
// is refused, since UTF-8 cannot hold the character Java keeps for it.
// Lines are numbered at the same line ends as every reader numbers them
// (core/lineend), so a file that ends its lines with a lone \r has as many
// lines as an editor shows. It stops at visit's first error, or the
// budget's, and returns it; a refusal is an *Error.
func Parse(data []byte, o Options, visit func(*Pair) error) error {
	r := propertiesReader{data: data, lines: &cursor{data: data, line: 1}, latin1: o.Latin1}
	var p Pair
	// Each logical line is charged its bytes and LineWork for each line end
	// it took, the comment and blank lines skipped before it too, a lone \r
	// as much as a \n.
	last, lastLine := 0, 1
	for ; r.logicalLine(); last = r.pos {
		line := r.lines.at(r.pos)
		if err := o.charge(o.LineWork*max(1, line-lastLine) + r.pos - last); err != nil {
			return err
		}
		// The escapes are read in place: none is shorter than what it
		// stands for, so each key and value is a part of buf.
		keyEnd, valueStart := splitProperty(r.buf)
		// No byte above 0x7F is a separator or white space, so a key holds
		// one when the line's first is before the value starts, and the
		// value when its last is at or past that; the escapes are read over
		// them after.
		p.KeyHigh, p.ValueHigh = r.firstHigh < valueStart, r.lastHigh >= valueStart
		var err error
		if p.Key, err = unescape(r.buf[:0], r.buf[:keyEnd]); err != nil {
			return &Error{r.start, "the key: " + err.Error()}
		}
		if p.Value, err = unescape(r.buf[valueStart:valueStart], r.buf[valueStart:]); err != nil {
			return &Error{r.start, "the value: " + err.Error()}
		}
		p.Line = r.start
		if err := visit(&p); err != nil {
			return err
		}
		lastLine = line
	}
	return o.charge(o.LineWork*(r.lines.at(len(r.data))-lastLine) + len(r.data) - last)
}

// charge charges n to the budget, if there is one.
func (o Options) charge(n int) error {
	if o.Budget == nil {
		return nil
	}
	return o.Budget.Charge(n)
}

// cursor is the line of an offset, counted from 1, past the line ends
// before it as core/lineend counts them: \n, \r\n and a lone \r. An offset
// before the one asked before counts back.
type cursor struct {
	data []byte
	off  int
	line int
}

func (c *cursor) at(off int) int {
	if off >= c.off {
		c.line += lineend.Count(c.data, c.off, off)
	} else {
		c.line -= lineend.Count(c.data, off, c.off)
	}
	c.off = off
	return c.line
}

// propertiesReader is Java's LineReader over data: logicalLine reads the
// next logical line into buf, without its comments, continuations and line
// breaks, and start is the line of its first character.
type propertiesReader struct {
	data  []byte
	pos   int
	lines *cursor
	buf   []byte
	start int
	// latin1 reads each byte above 0x7F as the character of its value, two
	// bytes of UTF-8; any other encoding keeps the byte.
	latin1 bool
	// firstHigh and lastHigh are where in buf the first and the last byte
	// above 0x7F read into the logical line went, len(buf) and -1 for none.
	firstHigh, lastHigh int
}

func isPropertiesSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\f' }

// lineState is where logicalLine is in the logical line it reads.
type lineState struct {
	skipSpace bool // space, and line breaks unless joined, are skipped before the next character
	joined    bool // a continuation joined the next physical line, whose line break ends the line
	backslash bool // the last character read is a \ that escapes the next
	sized     bool // buf has room for the rest of the physical line
}

// logicalLine reports whether there is another logical line, and reads it.
func (r *propertiesReader) logicalLine() bool {
	r.buf = r.buf[:0]
	r.firstHigh, r.lastHigh = maxInt, -1
	st := lineState{skipSpace: true}
	for r.pos < len(r.data) {
		c := r.data[r.pos]
		r.pos++
		// The order of the cases matters: skip ends the skipping at the
		// first character it does not skip, and lineBreak moves pos and
		// the state, so each runs only when no case before it took c.
		switch {
		case st.skip(c):
		case r.commentStart(c):
			r.skipComment()
			st.skipSpace = true
		case c != '\n' && c != '\r':
			r.appendChar(c, &st)
		case r.lineBreak(c, &st):
			return true
		}
	}
	return r.lastLine(st.backslash)
}

// skip reports whether c is space to skip before the line's next
// character, and stops the skipping at the first character that is not.
func (st *lineState) skip(c byte) bool {
	if !st.skipSpace {
		return false
	}
	if isPropertiesSpace(c) || (!st.joined && (c == '\r' || c == '\n')) {
		return true
	}
	st.skipSpace, st.joined = false, false
	return false
}

// commentStart reports whether c, read where no logical line has begun,
// starts a comment.
func (r *propertiesReader) commentStart(c byte) bool {
	return len(r.buf) == 0 && (c == '#' || c == '!')
}

// maxInt is past the end of any buffer.
const maxInt = int(^uint(0) >> 1)

// appendChar appends c, the byte read before pos and no line break, in the
// reader's encoding.
func (r *propertiesReader) appendChar(c byte, st *lineState) {
	if len(r.buf) == 0 {
		r.start = r.lines.at(r.pos - 1)
	}
	if !st.sized {
		st.sized = true
		r.reserve()
	}
	if c >= utf8.RuneSelf {
		r.firstHigh, r.lastHigh = min(r.firstHigh, len(r.buf)), len(r.buf)
	}
	if c >= utf8.RuneSelf && r.latin1 {
		r.buf = utf8.AppendRune(r.buf, rune(c))
	} else {
		r.buf = append(r.buf, c)
	}
	st.backslash = c == '\\' && !st.backslash
}

// reserve makes room in buf for the physical line from pos-1 on, in the
// reader's encoding, in one allocation, so a line of bytes above 0x7F read
// as ISO 8859-1, two bytes each, is not grown into by appends.
func (r *propertiesReader) reserve() {
	rest := r.data[r.pos-1:]
	if i := bytes.IndexAny(rest, "\r\n"); i >= 0 {
		rest = rest[:i]
	}
	if need := r.decodedLen(rest); cap(r.buf)-len(r.buf) < need {
		// At least doubled, for a value joined over many lines; make and
		// copy, not slices.Grow, whose make is a second allocation under
		// the race detector.
		grown := make([]byte, len(r.buf), max(len(r.buf)+need, 2*cap(r.buf)))
		copy(grown, r.buf)
		r.buf = grown
	}
}

// decodedLen is the length of b in the reader's encoding.
func (r *propertiesReader) decodedLen(b []byte) int {
	if !r.latin1 {
		return len(b)
	}
	n := len(b)
	for _, c := range b {
		n += int(c >> 7) // one more for each byte above 0x7F
	}
	return n
}

// lineBreak reads c, a line break, and reports whether it ends the logical
// line. A break after a \ joins the next physical line, and a break before
// the line's first character is skipped.
func (r *propertiesReader) lineBreak(c byte, st *lineState) bool {
	switch {
	case len(r.buf) == 0:
		st.skipSpace = true
		return false
	case r.pos >= len(r.data):
		return r.lastLine(st.backslash)
	case st.backslash:
		r.buf = r.buf[:len(r.buf)-1]
		*st = lineState{skipSpace: true, joined: true}
		if c == '\r' && r.data[r.pos] == '\n' {
			r.pos++
		}
		return false
	}
	return true
}

// lastLine reports whether the data's end leaves a logical line in buf, and
// drops a \ at its end, which escapes nothing.
func (r *propertiesReader) lastLine(backslash bool) bool {
	if len(r.buf) == 0 {
		return false
	}
	if backslash {
		r.buf = r.buf[:len(r.buf)-1]
	}
	return true
}

// skipComment reads to the end of the line, through its \r or \n.
func (r *propertiesReader) skipComment() {
	for r.pos < len(r.data) {
		c := r.data[r.pos]
		r.pos++
		if c == '\r' || c == '\n' {
			return
		}
	}
}

// splitProperty finds where the key of a logical line ends and its value
// starts, as Properties.load0 does.
func splitProperty(line []byte) (keyEnd, valueStart int) {
	keyEnd, valueStart, sep := keyBound(line)
	return keyEnd, skipSeparator(line, valueStart, sep)
}

// keyBound finds where the key of line ends: at the first = or : or space
// that no \ escapes. valueStart is just past it, and sep reports whether it
// is a separator rather than a space.
func keyBound(line []byte) (keyEnd, valueStart int, sep bool) {
	backslash := false
	for ; keyEnd < len(line); keyEnd++ {
		c := line[keyEnd]
		if !backslash && (c == '=' || c == ':') {
			return keyEnd, keyEnd + 1, true
		}
		if !backslash && isPropertiesSpace(c) {
			return keyEnd, keyEnd + 1, false
		}
		backslash = c == '\\' && !backslash
	}
	return keyEnd, len(line), false
}

// skipSeparator skips the space after a key from i, and the one = or : in
// it unless sep says the key ended at one, to where the value starts.
func skipSeparator(line []byte, i int, sep bool) int {
	for ; i < len(line); i++ {
		c := line[i]
		if isPropertiesSpace(c) {
			continue
		}
		if sep || (c != '=' && c != ':') {
			break
		}
		sep = true
	}
	return i
}

var errUnicodeEscape = errors.New("a \\u is not followed by four hex digits, which Properties.load refuses")

// errHalfSurrogate is the refusal of a surrogate escape that no escape
// pairs: Java keeps it as a character, which a Go string cannot hold, so no
// value errata returns could be the one Java reads.
const errHalfSurrogate = "a %s escape is half a surrogate pair, a character Java keeps and UTF-8 cannot hold"

// unescape appends in, with its escapes read as loadConvert reads them, to
// out.
func unescape(out, in []byte) ([]byte, error) {
	for i := 0; i < len(in); i++ {
		c := in[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		// The line reader leaves no \ at the end of a key or a value
		// that escapes nothing; one there is dropped, as no escape.
		if i++; i == len(in) {
			break
		}
		if in[i] != 'u' {
			out = append(out, escaped(in[i]))
			continue
		}
		var err error
		if out, i, err = appendUnicode(out, in, i); err != nil {
			return out, err
		}
	}
	return out, nil
}

// escaped is the character that c, after a \ and no u, stands for.
func escaped(c byte) byte {
	switch c {
	case 't':
		return '\t'
	case 'r':
		return '\r'
	case 'n':
		return '\n'
	case 'f':
		return '\f'
	}
	return c
}

// appendUnicode appends the \u escape whose u is in[i], after its \, and a
// low surrogate escape after it that completes a pair, to out, and returns
// the index of the escape's last byte. A high surrogate with no low one
// after it, or a low one alone, is refused (errHalfSurrogate).
func appendUnicode(out, in []byte, i int) ([]byte, int, error) {
	u, ok := hex4(in[i+1:])
	if !ok {
		return out, i, errUnicodeEscape
	}
	escape := in[i-1 : i+5]
	i += 4
	r := rune(u)
	if 0xd800 <= r && r < 0xe000 {
		low, ok := lowSurrogate(in[i+1:])
		if !ok || u >= 0xdc00 {
			return out, i, fmt.Errorf(errHalfSurrogate, escape)
		}
		r = 0x10000 + (r-0xd800)<<10 + rune(low) - 0xdc00
		i += 6
	}
	return utf8.AppendRune(out, r), i, nil
}

// hex4 reads four hex digits at the start of b.
func hex4(b []byte) (uint16, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var u uint16
	for _, c := range b[:4] {
		d, ok := hexDigit(c)
		if !ok {
			return 0, false
		}
		u = u<<4 | uint16(d)
	}
	return u, true
}

// hexDigit is the value of the hex digit c.
func hexDigit(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// lowSurrogate reads a \uXXXX escape of a low surrogate at the start of b.
func lowSurrogate(b []byte) (uint16, bool) {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return 0, false
	}
	u, ok := hex4(b[2:])
	return u, ok && 0xdc00 <= u && u <= 0xdfff
}
