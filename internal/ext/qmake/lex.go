package qmake

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// logical is one logical line of a project file: its text, the comment cut
// off and the lines a trailing \ joins put together with a space between,
// for each byte of text the line of the file it came from, and the lines
// it starts and ends on.
type logical struct {
	text        string
	lines       []int
	first, last int
}

// lineAt is the line of the file the byte at i of the text came from, the
// line the logical line ends on for i past its end.
func (l logical) lineAt(i int) int {
	if i < len(l.lines) {
		return l.lines[i]
	}
	return l.last
}

// add joins code, the code of the file's line line, to l, after a space
// when l holds a line already.
func (l *logical) add(code string, line int) {
	if l.first == 0 {
		l.first = line
	} else {
		l.text += " "
		l.lines = append(l.lines, line)
	}
	l.text += code
	for range len(code) {
		l.lines = append(l.lines, line)
	}
	l.last = line
}

// lex splits f into logical lines as qmake's parser reads a project file:
// a # starts a comment to the end of the line, wherever it stands, since
// qmake has no way to quote one; a \ at the end of a line, blanks after it
// allowed, joins the next line to it. It refuses what qmake reads
// otherwise than errata could say: a NUL byte, bytes that are not UTF-8, a
// CR that ends a line alone, which qmake does not end a line at, and a \
// before a comment or at the end of one, which qmake reads by rules errata
// has not modelled. A # inside quotes still starts a comment, and qmake
// refuses the quote it leaves open; so does errata, as it refuses any
// logical line that leaves a quote open.
func lex(f wire.File) ([]logical, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	var out []logical
	cur := logical{}
	starts := lineend.Starts(f.Data)
	for i := range starts {
		code, joins, err := lineCode(lineOf(f.Data, starts, i))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", f.Path, i+1, err)
		}
		cur.add(code, i+1)
		if !joins {
			if out, err = closed(out, cur, f.Path); err != nil {
				return nil, err
			}
			cur = logical{}
		}
	}
	if cur.first != 0 {
		return closed(out, cur, f.Path)
	}
	return out, nil
}

// closed is out with l added, or why qmake refuses l: a quote it opens
// and never closes, which qmake's parser stops at.
func closed(out []logical, l logical, path string) ([]logical, error) {
	if quoted(l.text) {
		return nil, fmt.Errorf("%s:%d: a quote that is never closed, which qmake refuses", path, l.first)
	}
	return append(out, l), nil
}

// quoted reports whether text ends inside a quote it opens.
func quoted(text string) bool {
	var s scanner
	for i := range len(text) {
		s.next(text[i])
	}
	return s.quote != 0
}

// lineOf is the text of line i of data, whose lines start at starts,
// without its line end.
func lineOf(data []byte, starts []int, i int) string {
	end := len(data)
	if i+1 < len(starts) {
		end = starts[i+1]
	}
	return strings.TrimRight(string(data[starts[i]:end]), "\r\n")
}

// lineCode is the code of one line of the file, raw, with its comment cut
// off and a \ that ends it, and whether that \ joins the next line to it.
func lineCode(raw string) (string, bool, error) {
	code, comment, commented := strings.Cut(raw, "#")
	trimmed := strings.TrimRight(code, " \t")
	switch {
	case commented && quoted(code):
		return "", false, errors.New("a # inside quotes, which qmake reads as a comment that leaves the quote open, and refuses")
	case commented && strings.HasSuffix(trimmed, `\`):
		return "", false, errors.New("a \\ before a comment, which qmake reads by rules errata has not modelled")
	case commented && strings.HasSuffix(strings.TrimRight(comment, " \t"), `\`):
		return "", false, errors.New("a comment that ends in a \\, which qmake reads by rules errata has not modelled")
	case strings.HasSuffix(trimmed, `\`):
		return strings.TrimSuffix(trimmed, `\`), true, nil
	}
	return code, false, nil
}

// checkBytes refuses a file qmake would read otherwise than errata: one
// that holds a NUL byte, bytes that are not UTF-8, or a CR that no LF
// follows, which ends a line for errata and not for qmake.
func checkBytes(f wire.File) error {
	if i := bytes.IndexByte(f.Data, 0); i >= 0 {
		return fmt.Errorf("%s:%d: a NUL byte, which errata does not read in a project file", f.Path, lineend.Line(f.Data, i))
	}
	if !utf8.Valid(f.Data) {
		return fmt.Errorf("%s: the file is not UTF-8", f.Path)
	}
	for i := bytes.IndexByte(f.Data, '\r'); i >= 0; {
		if i+1 == len(f.Data) || f.Data[i+1] != '\n' {
			return fmt.Errorf("%s:%d: a CR that ends a line alone, which qmake does not read as a line end", f.Path, lineend.Line(f.Data, i))
		}
		next := bytes.IndexByte(f.Data[i+1:], '\r')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return nil
}
