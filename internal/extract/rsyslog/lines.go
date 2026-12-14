package rsyslog

import (
	"bytes"
	"fmt"
	"strings"
)

// maxLine is the longest line readConfFile reads whole, its newline
// included: fgets reads 10239 bytes at a time into a buffer of 10240, and
// a longer line comes back in pieces, each ended with a newline of its
// own, so rsyslogd reads it split where the file does not.
const maxLine = 10239

// buffer is one file as rsyslogd's lexer reads it: the text readConfFile
// builds from the file, and the file's line of each line of that text.
type buffer struct {
	file string
	text []byte
	// lines is, for each line of text, the line of the file it starts on.
	lines []int
}

// lineAt is the line of the file the text's line n, counted from 0, starts
// on.
func (b *buffer) lineAt(n int) int {
	return b.lines[min(n, len(b.lines)-1)]
}

// spaces are the bytes isSpace takes.
const spaces = " \t\n\v\f\r"

// upTo is s up to its first byte of chars and the rest of s from that
// byte, or all of s and nothing when s holds none of them.
func upTo(s, chars string) (string, string) {
	if i := strings.IndexAny(s, chars); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// spaceRune is isSpace for a rune.
func spaceRune(r rune) bool { return strings.ContainsRune(" \t\n\v\f\r", r) }

// isSpace is C's isspace in the C locale: space, \t, \n, \v, \f and \r.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// preprocess is data as readConfFile (rainerscript.c) hands it to the
// lexer: each line's trailing white space dropped, so a CRLF reads as a
// LF; a line ending in \ joined to the next, whose leading white space is
// dropped, the \ itself dropped; and a newline after every line that does
// not continue. A NUL, which fgets keeps and strlen then ends the line at,
// a line longer than fgets reads at once, and a CR before no LF,
// which errata's lines end at and rsyslogd's do not, are refused.
func preprocess(file string, data []byte) (*buffer, error) {
	b := &buffer{file: file, text: make([]byte, 0, len(data))}
	if err := checkBytes(data); err != nil {
		return nil, err
	}
	cont := false
	start := 1
	for n := 1; len(data) > 0; n++ {
		ln := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			ln = data[:i+1]
		}
		data = data[len(ln):]
		if len(ln) > maxLine {
			return nil, fmt.Errorf("line %d: is %d bytes long, and rsyslogd reads a line of more than %d bytes in pieces, as lines of their own", n, len(ln), maxLine)
		}
		if !cont {
			start = n
		}
		cont = b.addLine(ln, cont)
		if !cont {
			b.text = append(b.text, '\n')
			b.lines = append(b.lines, start)
		}
	}
	if cont {
		b.lines = append(b.lines, start)
	}
	if len(b.lines) == 0 {
		b.lines = []int{1}
	}
	return b, nil
}

// checkBytes refuses a NUL and a CR before no LF.
func checkBytes(data []byte) error {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return fmt.Errorf("line %d: holds a NUL byte, at which rsyslogd ends the line and reads on at the next", 1+bytes.Count(data[:i], []byte("\n")))
	}
	if i := loneCR(data); i >= 0 {
		return fmt.Errorf("line %d: holds a CR before no LF, which rsyslogd reads inside the line where errata's lines end", 1+bytes.Count(data[:i], []byte("\n")))
	}
	return nil
}

// loneCR is the index of the first CR in data that no LF follows.
func loneCR(data []byte) int {
	for i := range data {
		if data[i] == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			return i
		}
	}
	return -1
}

// addLine adds one line of the file, read after a line that continues
// when cont is set, and reports whether it continues to the next.
func (b *buffer) addLine(ln []byte, cont bool) bool {
	first := 0
	if cont {
		for first < len(ln) && isSpace(ln[first]) {
			first++
		}
	}
	last := len(ln) - 1
	for last >= first && isSpace(ln[last]) {
		last--
	}
	if last < 0 {
		// A line of white space alone: nothing is added and a line that
		// continued ends here.
		return false
	}
	next := false
	if ln[last] == '\\' {
		last--
		next = true
	}
	b.text = append(b.text, ln[first:last+1]...)
	return next
}
