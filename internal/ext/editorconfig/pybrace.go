package editorconfig

import (
	"errors"
	"regexp"
	"strings"
)

// errUnclosedGroup is the refusal of a section name in which
// editorconfig-core-py opens a group for a { and never closes it.
var errUnclosedGroup = errors.New("a { that editorconfig-core-py reads as a choice of strings that no } closes, so its expression does not compile")

// pyNumberRange is editorconfig-core-py's NUMERIC_RANGE, which it matches
// at the start of a brace's text only. Python's \d takes any decimal digit
// Unicode knows.
var pyNumberRange = regexp.MustCompile(`^[+-]?\p{Nd}+\.\.[+-]?\p{Nd}+`)

// checkBraces refuses a section name of a file in dir whose braces
// editorconfig-core-py cannot compile. It reads the glob as core-py's
// matches_filename hands it to translate, and follows translate's braces.
// The repository's root holds no glob character: errata searches in no
// root whose path holds one (checkRoot in internal/plugin). checkClasses
// has run first, so each [ of the name opens a class of letters, digits
// and the like, and no path errata takes holds a \.
func checkBraces(name, dir string) error {
	return pyBraces(pyGlob(name, dir))
}

// pyGlob is the glob editorconfig-core-py translates for the section name
// of a file in dir: the name joined to the file's directory when it holds
// a /, or put after **/ when it does not. core-py first drops the \ of a
// \# or \;, which leaves the braces read as they were: the character
// after the # or ; is unescaped either way.
func pyGlob(name, dir string) string {
	if !strings.Contains(name, "/") {
		return "**/" + name
	}
	g := strings.TrimPrefix(name, "/")
	if strings.HasPrefix(g, "/") {
		return g
	}
	if dir == "." {
		return "/" + g
	}
	return "/" + dir + "/" + g
}

// braceStop is where editorconfig-core-py's scan for a brace's } ends: at
// a } or a , no \ escapes, or at the end of the glob.
type braceStop struct {
	at    int
	comma bool
}

// pyBraceReader is the state of editorconfig-core-py's translate that its
// braces depend on.
type pyBraceReader struct {
	pat      string
	stops    []braceStop // the scan's end from each index, unescaped
	matching bool        // whether the glob has as many { as }
	level    int         // the groups open
	escaped  bool        // whether the last character was a \ that escapes
}

// pyBraces follows the braces of translate over pat, recursing into a
// {...} with no comma as translate does, and fails when a group it opens
// stays open.
func pyBraces(pat string) error {
	r := pyBraceReader{
		pat:      pat,
		stops:    braceStops(pat),
		matching: unescapedCount(pat, '{') == unescapedCount(pat, '}'),
	}
	for i := 0; i < len(pat); {
		var err error
		if i, err = r.step(i); err != nil {
			return err
		}
	}
	if r.level > 0 {
		return errUnclosedGroup
	}
	return nil
}

// unescapedCount is how many c pat holds with no \ just before it,
// however many \ there are, as editorconfig-core-py's LEFT_BRACE and
// RIGHT_BRACE count them.
func unescapedCount(pat string, c byte) int {
	n := 0
	for i := range len(pat) {
		if pat[i] == c && (i == 0 || pat[i-1] != '\\') {
			n++
		}
	}
	return n
}

// braceStops is, for each index of pat and its end, where a scan for a }
// that starts there unescaped ends. A \ escapes the character after it,
// so the scan past a \ goes on two characters further.
func braceStops(pat string) []braceStop {
	stops := make([]braceStop, len(pat)+1)
	stops[len(pat)] = braceStop{at: len(pat)}
	for p := len(pat) - 1; p >= 0; p-- {
		switch pat[p] {
		case '}':
			stops[p] = braceStop{at: p}
		case ',':
			stops[p] = braceStop{at: p, comma: true}
		case '\\':
			stops[p] = stops[min(p+2, len(pat))]
		default:
			stops[p] = stops[p+1]
		}
	}
	return stops
}

// step reads the character at i and returns the index of the next one
// translate reads.
func (r *pyBraceReader) step(i int) (int, error) {
	c, next := r.pat[i], i+1
	var err error
	switch c {
	case '[':
		next = r.bracket(next)
	case '{':
		next, err = r.brace(next)
	case '}':
		if r.level > 0 && !r.escaped {
			r.level--
		}
	}
	r.escaped = c == '\\' && !r.escaped
	return next, err
}

// bracket reads a [ before index as translate does. Before a / that
// comes ahead of any ], translate copies the text up to the / and does
// not read it, so a brace there counts for nothing but matching; a [ of
// the directory can do that. Otherwise the [ starts a class, which holds
// no brace. A [ inside a class is itself to translate, and this scan finds
// the same ] the class's own [ found, since no \ stands in it.
func (r *pyBraceReader) bracket(index int) int {
	end := strings.IndexAny(r.pat[index:], "]/")
	if end >= 0 && r.pat[index+end] == '/' {
		return index + end + 1
	}
	return index
}

// brace reads a { before index as translate does. A } after it with no
// comma before it closes it: a range of numbers, or a nested glob that
// translate reads alone. Otherwise, when the glob has as many { as }, it
// opens a group, which a } closes; else it is itself.
func (r *pyBraceReader) brace(index int) (int, error) {
	stop := r.stops[index]
	if r.escaped && index < len(r.pat) {
		// The scan starts in the state of the { itself, so a \ before
		// the { escapes the character after it.
		stop = r.stops[index+1]
	}
	if !stop.comma && stop.at < len(r.pat) {
		inner := r.pat[index:stop.at]
		if pyNumberRange.MatchString(inner) {
			return stop.at + 1, nil
		}
		return stop.at + 1, pyBraces(inner)
	}
	if r.matching {
		r.level++
	}
	return index, nil
}
