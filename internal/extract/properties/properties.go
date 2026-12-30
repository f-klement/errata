// Package properties is the properties extractor: every value of a key in a
// Java .properties file, read as java.util.Properties.load reads it, through
// core's entry extractor.
package properties

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec returns every value of Key in a Java .properties file. Key is
// the key after its escapes are read, matched as text and never parsed as a
// path, so server.port is the key server.port: the dots the yaml extractor
// reads as steps are characters of the key here.
type Spec struct {
	core.OneFile
	Key string `json:"key"`
	// Encoding is the encoding the program's loader reads the file in:
	// iso-8859-1 or utf-8. Left out, a byte that is not ASCII where it
	// could decide a value is refused (loader.vouch).
	Encoding string `json:"encoding,omitempty"`
}

// Kind is the properties kind, which a rule writes under the key properties.
var Kind = core.Kind[Spec]{Key: "properties", Place: Place, Resolve: Resolve, Describe: Describe}

// Place is p with only what decides where it reads: the file cleaned, and
// no max_bytes, since a limit does not change what is read.
func Place(p Spec) Spec {
	p.OneFile = p.Place()
	return p
}

// Resolve is p with its max_bytes written out, for errata list.
func Resolve(p Spec) Spec {
	p.OneFile = p.Resolved()
	return p
}

// Describe is what p's extractor returns: flat values, not literal in a
// file whose placeholders Spring or Log4j fill in and in a template file,
// as Build marks them.
func Describe(p Spec) check.Description {
	return check.Description{Label: "properties", NotLiteral: notLiteral(p.File) != nil}
}

// notLiteral is the test of a value of file that the tool reading it, or a
// template engine, computes: a ${ in a file of Spring Boot's
// (application.properties, bootstrap.properties and their -profile
// files) or of Log4j's (log4j2.properties, log4j2-test.properties and
// log4j.properties), which fill in ${name} from their own properties and
// the environment, and Log4j writes $${ as ${. A template is tested as
// the file it renders. Java reads any other value as written; a
// placeholder Maven's resource filtering fills in is not modelled, since
// the pom, not the file, turns it on.
func notLiteral(file string) func(*core.Entry) bool {
	_, base := core.FileParts(core.Untemplated(file))
	var test func(*core.Entry) bool
	if placeholderFile(base) {
		test = func(e *core.Entry) bool { return bytes.Contains(e.Value, []byte("${")) }
	}
	return core.TemplateNotLiteral(file, test)
}

// placeholderFile reports whether base names a properties file Spring Boot
// or Log4j reads and fills placeholders in: application, bootstrap,
// log4j2 and log4j, each alone or, but for log4j, with -something after
// it, then .properties.
func placeholderFile(base string) bool {
	stem, ok := strings.CutSuffix(base, ".properties")
	if !ok {
		return false
	}
	if stem == "log4j" {
		return true
	}
	for _, name := range []string{"application", "bootstrap", "log4j2"} {
		if stem == name || strings.HasPrefix(stem, name+"-") {
			return true
		}
	}
	return false
}

// Build checks p and returns its extractor.
func Build(p Spec) (check.Extractor, error) {
	src, err := p.Check(Kind.Key)
	if err != nil {
		return nil, err
	}
	if p.Key == "" {
		return nil, errors.New("properties: key is required")
	}
	enc, err := parseEncoding(p.Encoding)
	if err != nil {
		return nil, err
	}
	l := loader{enc: enc, key: []byte(p.Key)}
	// Java reads every value as written; Spring, Log4j and a template's
	// engine do not.
	return core.EntryExtractor{Source: src, Query: core.Query{Key: l.key, HasKey: true}, Read: core.TemplateRead(p.File, l.read), NotLiteral: notLiteral(p.File)}, nil
}

// Read reads data as java.util.Properties.load reads it in encoding,
// iso-8859-1 or utf-8 as Spec.Encoding names them, and calls visit with
// every key and value in file order, at the line where the key starts. It
// is the reader of a plugin that reads a properties file as a JVM tool
// loads it, such as Spring Boot or Log4j, so the plugin reads the bytes as
// this kind does. Its work is bounded by the file's size, as Build's is.
func Read(data []byte, encoding string, visit func(key, value string, line int) error) error {
	enc, err := parseEncoding(encoding)
	if err != nil || enc == asciiOnly {
		return fmt.Errorf("properties: Read takes iso-8859-1 or utf-8, not %s", core.Quote(encoding))
	}
	return loader{enc: enc}.read(data, core.NewMeter(len(data)), func(e *core.Entry) error {
		return visit(string(e.Key), string(e.Value), e.Line)
	})
}

// An encoding is how the loader that reads a file turns its bytes into
// characters. Java's loaders differ, and a \uXXXX escape reads the same
// under all of them:
//
//   - java.util.Properties.load(InputStream) takes each byte as the
//     character of its value, ISO 8859-1 (Properties.LineReader.readLine,
//     "(char)(byteBuf[off++] & 0xFF) is equivalent to calling a ISO8859-1
//     decoder", JDK 21);
//   - Spring Boot reads application.properties with the same
//     (OriginTrackedPropertiesLoader.CharacterReader, an InputStreamReader of
//     StandardCharsets.ISO_8859_1, 3.5.x and main);
//   - ResourceBundle on Java 9 and later reads UTF-8, and on a byte that is
//     not UTF-8 reads the decoder's buffer again as ISO 8859-1
//     (PropertyResourceBundle(InputStream) and
//     sun.util.PropertyResourceBundleCharset's decodeLoop, JDK 21).
type encoding uint8

const (
	// asciiOnly is no encoding named: a file whose loader errata does not
	// know, where a byte that is not ASCII is text errata cannot vouch for.
	asciiOnly encoding = iota
	latin1             // iso-8859-1: each byte is the character U+0000 to U+00FF
	utf8Only           // utf-8: the file is UTF-8, or refused
)

// parseEncoding is the encoding name sets, asciiOnly for none.
func parseEncoding(name string) (encoding, error) {
	switch name {
	case "":
		return asciiOnly, nil
	case "iso-8859-1":
		return latin1, nil
	case "utf-8":
		return utf8Only, nil
	}
	return asciiOnly, fmt.Errorf("properties: encoding %s is not one errata reads; write iso-8859-1, as Properties.load and Spring Boot read, or utf-8, as ResourceBundle reads, or leave it out to refuse a byte that is not ASCII", core.Quote(name))
}

// loader reads a file as the loader of its encoding does, for the spec's key.
type loader struct {
	enc encoding
	key []byte
}

// errNotASCII is the refusal of a byte that is not ASCII under no encoding.
const errNotASCII = "%s holds a byte that is not ASCII, which Properties.load and Spring Boot read as ISO 8859-1 and ResourceBundle as UTF-8; set encoding: to iso-8859-1 or utf-8 for the loader that reads the file, or write the character as a \\uXXXX escape"

// vouch refuses an entry, its key unescaped and whether its key and its
// value hold a byte that is not ASCII, whose text hangs on an encoding no
// spec named. A key with such a byte is text that is not ASCII under
// ISO 8859-1 and UTF-8, the encodings Java's loaders read, so it is refused
// only when the spec's key is not ASCII either; a value only when its key
// is the spec's. Any other entry reads on, since neither encoding makes it
// one the spec selects. An encoding whose bytes above 0x7F may decode to
// ASCII, such as Shift_JIS read through load(Reader), is not one of them.
func (l loader) vouch(key []byte, keyHigh, valueHigh bool) error {
	switch {
	case l.enc != asciiOnly:
		return nil
	case keyHigh && !isASCII(l.key):
		return fmt.Errorf(errNotASCII, "the key")
	case valueHigh && bytes.Equal(key, l.key):
		return fmt.Errorf(errNotASCII, "the value")
	}
	return nil
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// notUTF8 refuses data, read as utf-8, at the line of its first byte that
// is not UTF-8, charging m for the bytes it looked at.
func notUTF8(data []byte, lines *core.LineCursor, m *core.Meter) error {
	if err := m.Charge(len(data)); err != nil || utf8.Valid(data) {
		return err
	}
	i := 0
	for {
		r, w := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && w == 1 {
			return core.LineError(lines.At(i), "a byte that is not UTF-8, on which ResourceBundle reads the file as ISO 8859-1 instead")
		}
		i += w
	}
}

// read reads a .properties file as java.util.Properties.load does
// (its LineReader and loadConvert, ported step for step), and visits every
// key and value in file order, at the line where the key starts:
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
// Properties.load keeps the last value of a key set twice; errata returns
// every one, so an agree rule sees the file disagree with itself. The bytes
// are characters as l's encoding says: under iso-8859-1 each byte above
// 0x7F is the character of its value, under utf-8 the file is UTF-8 or
// refused, and under none such a byte is kept and refused where it could
// decide a value (vouch). No byte above 0x7F is a separator, an escape or a
// line break under any of them, so the lines are read on bytes alike. A
// \uXXXX surrogate pair is its one character, and a surrogate escape on its
// own is refused, since UTF-8 cannot hold the character Java keeps for it.
// Lines are numbered at the same line ends, as every extractor numbers them
// (core.LineCursor), so a file that ends its lines with a lone \r has as
// many lines as an editor shows.
func (l loader) read(data []byte, m *core.Meter, visit func(*core.Entry) error) error {
	r := propertiesReader{data: data, lines: core.NewLineCursor(data), latin1: l.enc == latin1}
	if l.enc == utf8Only {
		if err := notUTF8(data, r.lines, m); err != nil {
			return err
		}
	}
	var e core.Entry
	// Each logical line is charged its bytes and lineWork for each line end
	// it took, the comment and blank lines skipped before it too, a lone \r
	// as much as a \n.
	last, lastLine := 0, 1
	for ; r.logicalLine(); last = r.pos {
		line := r.lines.At(r.pos)
		if err := m.Charge(core.LineWork*max(1, line-lastLine) + r.pos - last); err != nil {
			return err
		}
		// The escapes are read in place: none is shorter than what it
		// stands for, so each key and value is a part of buf.
		keyEnd, valueStart := splitProperty(r.buf)
		// No byte above 0x7F is a separator or white space, so a key holds
		// one when the line's first is before the value starts, and the
		// value when its last is at or past that; the escapes are read over
		// them after.
		keyHigh, valueHigh := r.firstHigh < valueStart, r.lastHigh >= valueStart
		var err error
		if e.Key, err = unescape(r.buf[:0], r.buf[:keyEnd]); err != nil {
			return core.LineError(r.start, "the key: %v", err)
		}
		if e.Value, err = unescape(r.buf[valueStart:valueStart], r.buf[valueStart:]); err != nil {
			return core.LineError(r.start, "the value: %v", err)
		}
		if err := l.vouch(e.Key, keyHigh, valueHigh); err != nil {
			return core.LineError(r.start, "%v", err)
		}
		e.Line = r.start
		if err := visit(&e); err != nil {
			return err
		}
		lastLine = line
	}
	return m.Charge(core.LineWork*(r.lines.At(len(r.data))-lastLine) + len(r.data) - last)
}

// propertiesReader is Java's LineReader over data: logicalLine reads the
// next logical line into buf, without its comments, continuations and line
// breaks, and start is the line of its first character.
type propertiesReader struct {
	data  []byte
	pos   int
	lines *core.LineCursor // the line of an offset, past the line ends before it: \n, \r\n and a lone \r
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
		r.start = r.lines.At(r.pos - 1)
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
	if utf16.IsSurrogate(r) {
		low, ok := lowSurrogate(in[i+1:])
		if !ok || u >= 0xdc00 {
			return out, i, fmt.Errorf(errHalfSurrogate, escape)
		}
		r = utf16.DecodeRune(r, rune(low))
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
