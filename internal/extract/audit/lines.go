package audit

import (
	"bytes"
	"fmt"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// lineSize is the buffer auditctl reads a line into (LINE_SIZE in
// auditctl.c): fgets fills it with lineSize-1 bytes at most, so a longer
// line is read as two, and the second is read as a rule of its own.
const lineSize = 6144

// line is one line auditctl reads: its text without its line end, and
// where it is.
type line struct {
	text []byte
	at   check.Location
}

// lineErr is the refusal of the line at at.
func lineErr(at check.Location, format string, args ...any) error {
	return fmt.Errorf("%s: line %d: %s", at.File, at.Line, fmt.Sprintf(format, args...))
}

// splitLines is the lines of file as auditctl reads them, ended by a LF
// alone, as fgets ends them. With merged, each is the line augenrules
// writes, its CR read by mergedEnd. Without, a CR before the LF stays in
// the line's last word, as auditctl reads it. A NUL byte, which ends
// fgets' string, a lone CR, which errata numbers as a line end and
// auditctl reads as part of the line, and a line too long for auditctl's
// buffer are refused.
func splitLines(file string, data []byte, merged bool, m *core.Meter) ([]line, error) {
	var out []line
	for n, start := 1, 0; start < len(data); n++ {
		end := bytes.IndexByte(data[start:], '\n')
		next := start + end + 1
		if end < 0 {
			end, next = len(data)-start, len(data)
		}
		text := data[start : start+end]
		at := check.Location{File: file, Line: n}
		err := m.Charge(core.LineWork + len(text))
		if err != nil {
			return nil, err
		}
		if err = checkLine(text, at); err != nil {
			return nil, err
		}
		if merged {
			if text, err = mergedEnd(text, at); err != nil {
				return nil, err
			}
		}
		if len(text) >= lineSize-1 {
			return nil, lineErr(at, "the line is %d bytes long, and auditctl reads a line of %d bytes or more as two", len(text), lineSize-1)
		}
		out = append(out, line{text: text, at: at})
		start = next
	}
	return out, nil
}

// mergedEnd is text as augenrules writes it, and refuses a line that ends
// in a CR unless augenrules drops it as a comment. augenrules 3.1.1 and
// later take the CR off (awk's sub(/\r$/, "")); earlier ones, such as
// Debian 12's 3.0.9 and Ubuntu 22.04's 3.0.7, keep it, and auditctl reads
// it in the line's last word: -e 2 and a CR locks nothing, and -p wa and
// a CR stops the load.
func mergedEnd(text []byte, at check.Location) ([]byte, error) {
	cut, ok := bytes.CutSuffix(text, []byte("\r"))
	if ok && classify(cut, gawkSpace) != classComment {
		return nil, lineErr(at, "the line ends in a CR, which augenrules 3.1.1 and later take off and earlier ones, such as Debian 12's 3.0.9, leave in the line's last word for auditctl to read; end the line with a LF alone")
	}
	return cut, nil
}

// checkLine refuses a line that holds a NUL byte or a CR anywhere but
// right before its LF.
func checkLine(text []byte, at check.Location) error {
	if bytes.IndexByte(text, 0) >= 0 {
		return lineErr(at, "the line holds a NUL byte, at which auditctl stops reading it")
	}
	if bytes.IndexByte(text, markSpace) >= 0 || bytes.IndexByte(text, markBackslash) >= 0 {
		return lineErr(at, "the line holds a byte 0x07 or 0x04, which auditctl reads as one of its marks for an escape, with the byte after it")
	}
	if i := bytes.IndexByte(text, '\r'); i >= 0 && i != len(text)-1 {
		return lineErr(at, "the line holds a CR before its end, which errata reads as a line end and auditctl as part of the line")
	}
	return nil
}

// class is what augenrules' awk makes of a line.
type class uint8

const (
	classRule    class = iota // kept in place
	classComment              // dropped
	classEnable               // -e, of which the last is written last
	classDelete               // -D alone, of which the last is written first
	classFailure              // -f, of which the last is written third
	classBacklog              // -b, of which the last is written second
)

// classify is the class augenrules' awk gives text, with space as the
// bytes its regexes' \s matches: ^\s*#, ^\s*-e, ^\s*-D\s*$, ^\s*-f and
// ^\s*-b, tried in that order.
func classify(text []byte, space func(byte) bool) class {
	rest := trimSpace(text, space)
	switch {
	case bytes.HasPrefix(rest, []byte("#")):
		return classComment
	case bytes.HasPrefix(rest, []byte("-e")):
		return classEnable
	case bytes.HasPrefix(rest, []byte("-D")) && len(trimSpace(rest[2:], space)) == 0:
		return classDelete
	case bytes.HasPrefix(rest, []byte("-f")):
		return classFailure
	case bytes.HasPrefix(rest, []byte("-b")):
		return classBacklog
	}
	return classRule
}

// gawkSpace is what \s matches in gawk and in busybox awk: the white space
// of the C locale.
func gawkSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// mawkSpace is what \s matches in mawk, Debian's awk, which reads it as
// the letter s.
func mawkSpace(c byte) bool { return c == 's' }

// merge is the lines augenrules writes for the lines of the files it
// reads, in order: the last -D alone, the last -b and the last -f, then
// every other line but the empty ones and the comments, then the last -e,
// as its awk program moves them. A line the two awks class apart, such as
// an indented -e or comment, is refused, since where auditctl reads it,
// or whether it reads it at all, depends on the awk the host runs.
func merge(lines []line) ([]line, error) {
	var last [classBacklog + 1]*line
	var rest []line
	for i := range lines {
		l := &lines[i]
		c, err := awkClass(l)
		switch {
		case err != nil:
			return nil, err
		case c == classRule:
			rest = append(rest, *l)
		case c != classComment:
			last[c] = l
		}
	}
	var out []line
	for _, c := range []class{classDelete, classBacklog, classFailure} {
		if last[c] != nil {
			out = append(out, *last[c])
		}
	}
	out = append(out, rest...)
	if last[classEnable] != nil {
		out = append(out, *last[classEnable])
	}
	return out, nil
}

// trimSpace is text past the bytes at its start that space matches.
func trimSpace(text []byte, space func(byte) bool) []byte {
	for len(text) > 0 && space(text[0]) {
		text = text[1:]
	}
	return text
}

// awkClass is l's class, a comment for an empty line, and refuses a line
// gawk and mawk class apart.
func awkClass(l *line) (class, error) {
	if len(l.text) == 0 {
		return classComment, nil
	}
	c := classify(l.text, gawkSpace)
	if m := classify(l.text, mawkSpace); m != c {
		return c, lineErr(l.at, "augenrules' awk reads the line as %s in gawk and as %s in mawk, so where auditctl reads it depends on the host's awk; take the white space off its start, or off the end of a -D", c, m)
	}
	return c, nil
}

// String names c for a refusal.
func (c class) String() string {
	return [...]string{"a rule, kept in place", "a comment, dropped", "a -e line, of which the last goes last", "a -D line, of which the last goes first", "a -f line, of which the last goes third", "a -b line, of which the last goes second"}[c]
}

// tokens are the words auditctl reads from text, nil for a blank line or
// a comment. As fileopt does, it passes over a line of spaces alone,
// marks each \ before a space or a \ (preprocess), splits the line at
// spaces alone, a tab staying in its word (audit_strsplit), and in every
// word but the first writes each mark back as the space or the \ it
// stands for (postprocess). A line whose first word starts with # is a
// comment.
func tokens(text []byte) []string {
	if len(bytes.Trim(text, " ")) == 0 {
		return nil
	}
	buf := preprocess(text)
	var out []string
	for _, w := range bytes.Split(buf, []byte(" ")) {
		if len(w) == 0 {
			continue
		}
		if len(out) == 0 {
			if w[0] == '#' {
				return nil
			}
			out = append(out, string(w))
			continue
		}
		out = append(out, string(postprocess(w)))
	}
	return out
}

// The bytes preprocess writes over an escape and its \, which postprocess
// reads back.
const (
	markSpace     = 0x07
	markBackslash = 0x04
)

// preprocess is text with each \ before a space written, with the space,
// as two markSpace bytes, and each \ before a \ as two markBackslash
// bytes, as auditctl's preprocess does.
func preprocess(text []byte) []byte {
	buf := bytes.Clone(text)
	esc := false
	for i, c := range buf {
		switch {
		case c == '\\' && !esc:
			esc = true
		case esc && c == ' ':
			buf[i-1], buf[i], esc = markSpace, markSpace, false
		case esc && c == '\\':
			buf[i-1], buf[i], esc = markBackslash, markBackslash, false
		default:
			esc = false
		}
	}
	return buf
}

// postprocess is w with each mark and the byte after it written as the
// space or the \ the mark stands for, as auditctl's postprocess does,
// a mark the file itself holds included.
func postprocess(w []byte) []byte {
	var out []byte
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case markSpace:
			out = append(out, ' ')
			i++
		case markBackslash:
			out = append(out, '\\')
			i++
		default:
			out = append(out, w[i])
		}
	}
	return out
}
