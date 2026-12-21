package webserver

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
)

// A path names directives by their names and arguments, block by block,
// and ends at the arguments to read:
//
//	path   = step { "." step | quoted } [ "[" ( index | "*" ) "]" ]
//	first  = name | "*" | quoted
//	step   = ( name | "*" ) [ args ] { filter }
//	quoted = "[" str "]" [ args ] { filter }
//	args   = "(" str { "," str } ")"
//	filter = "[" "?" "@" ( "." name | "[" str "]" ) "==" str "]"
//	index  = [ "-" ] ( "0" | 1-9 *8DIGIT )
//	name   = ( ALPHA | "_" ) { ALPHA | DIGIT | "_" | "-" }
//	str    = "'" chars "'" | '"' chars '"'   (\\ is \, and \ before the quote is the quote)
//
// Blanks may stand inside args and a filter, around each of their parts,
// and nowhere else.

// step is one step of a path: the directives of a name, or every
// directive, whose first arguments are args and that pass each filter.
type step struct {
	name    string
	all     bool
	args    []string
	filters []filter
}

// filter keeps a directive whose block holds a directive child with an
// argument equal to value.
type filter struct {
	child, value string
}

// pick is what a path reads of each directive it ends at: its one
// argument, argument index (from the end when negative), or every one.
type pick struct {
	set   bool
	all   bool
	index int
}

// selector is a parsed path.
type selector struct {
	steps []step
	pick  pick
}

// maxSteps is the most steps a path may hold. A real path holds a few;
// the bound keeps a selection's work in line with the file's size.
const maxSteps = 64

// parsePath reads a path, or says at which column it fails.
func parsePath(text string) (selector, error) {
	if i, r := pathstep.Unheld(text); i >= 0 {
		if r == 0xFFFD {
			return selector{}, fmt.Errorf("path %s: byte %d is not UTF-8", strconv.Quote(text), i+1)
		}
		return selector{}, fmt.Errorf("path %s: column %d holds the control character %U, which no path holds", strconv.Quote(text), i+1, r)
	}
	p := pathParser{text: text}
	sel, err := p.path()
	if err != nil {
		return selector{}, fmt.Errorf("path %s: column %d: %w", strconv.Quote(text), p.pos+1, err)
	}
	return sel, nil
}

// pathParser reads a path from text, from pos on.
type pathParser struct {
	text string
	pos  int
}

func (p *pathParser) path() (selector, error) {
	var sel selector
	if p.pos == len(p.text) {
		return sel, errors.New("the path is empty; name a directive, such as http.server.listen")
	}
	for more := true; more; {
		if len(sel.steps) == maxSteps {
			return sel, fmt.Errorf("the path holds more than %d steps", maxSteps)
		}
		st, err := p.step(len(sel.steps) == 0)
		if err != nil {
			return sel, err
		}
		sel.steps = append(sel.steps, st)
		if more, err = p.joint(&sel); err != nil {
			return sel, err
		}
	}
	return sel, nil
}

// joint reads what follows a step: the end of the path, a dot or a
// quoted name before the next step, or the path's last part into sel.
// It reports whether a step follows.
func (p *pathParser) joint(sel *selector) (bool, error) {
	var err error
	switch {
	case p.pos == len(p.text):
		return false, nil
	case p.text[p.pos] == '.':
		p.pos++
		return true, nil
	case p.quotedAhead():
		return true, nil
	case p.text[p.pos] == '[':
		*sel, err = p.end(*sel)
		return false, err
	default:
		return false, fmt.Errorf("%s cannot follow a step; write . before the next directive's name", strconv.Quote(p.text[p.pos:p.pos+1]))
	}
}

// quotedAhead reports whether a quoted name, [' or [", starts at pos.
func (p *pathParser) quotedAhead() bool {
	return strings.HasPrefix(p.text[p.pos:], "['") || strings.HasPrefix(p.text[p.pos:], `["`)
}

// quotedName reads a quoted name in [ ], from its [.
func (p *pathParser) quotedName() (string, error) {
	p.pos++
	s, err := p.str()
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(p.text[p.pos:], "]") {
		return "", errors.New("a quoted name ends with ]")
	}
	p.pos++
	return s, nil
}

// end reads the path's last part, the arguments to read, which nothing
// may follow.
func (p *pathParser) end(sel selector) (selector, error) {
	p.pos++
	sel.pick.set = true
	if strings.HasPrefix(p.text[p.pos:], "*]") {
		sel.pick.all = true
		p.pos += 2
	} else {
		n, err := p.index()
		if err != nil {
			return sel, err
		}
		sel.pick.index = n
		if !strings.HasPrefix(p.text[p.pos:], "]") {
			return sel, errors.New("an index ends with ]")
		}
		p.pos++
	}
	if p.pos < len(p.text) {
		return sel, errors.New("[n] and [*] pick the arguments of the directives the path ends at, so they end the path")
	}
	return sel, nil
}

// index reads an argument's index, from 0, or from the end when negative.
func (p *pathParser) index() (int, error) {
	start := p.pos
	neg := p.pos < len(p.text) && p.text[p.pos] == '-'
	if neg {
		p.pos++
	}
	digits := p.pos
	for p.pos < len(p.text) && p.text[p.pos] >= '0' && p.text[p.pos] <= '9' {
		p.pos++
	}
	if err := checkIndex(p.text[digits:p.pos], p.text[start:p.pos], neg); err != nil {
		return 0, err
	}
	n, _ := strconv.Atoi(p.text[start:p.pos])
	return n, nil
}

// checkIndex refuses the digits d of an index written as text, negative
// when neg, that are none, start with 0 or run past 9 digits, or are -0.
func checkIndex(d, text string, neg bool) error {
	switch {
	case d == "":
		return errors.New("[ after a step takes a quoted name, ?, an index or *")
	case len(d) > 1 && d[0] == '0', len(d) > 9:
		return fmt.Errorf("the index %s is no index: 0, or 1 to 9 digits without a leading 0", strconv.Quote(text))
	case d == "0" && neg:
		return errors.New("-0 is no index; the last argument is [-1]")
	}
	return nil
}

// step reads a step: its name, *, or a quoted name, then its arguments and
// filters. The first step may be any; a later quoted name stands without
// a dot.
func (p *pathParser) step(first bool) (step, error) {
	st, err := p.stepName(first)
	if err != nil {
		return st, err
	}
	if strings.HasPrefix(p.text[p.pos:], "(") {
		if st.args, err = p.args(); err != nil {
			return st, err
		}
	}
	for strings.HasPrefix(p.text[p.pos:], "[?") || p.filterAhead() {
		f, err := p.filter()
		if err != nil {
			return st, err
		}
		st.filters = append(st.filters, f)
	}
	return st, nil
}

// stepName reads what a step selects by: its name, *, or a quoted name.
func (p *pathParser) stepName(first bool) (step, error) {
	var st step
	var err error
	switch {
	case p.quotedAhead():
		st.name, err = p.quotedName()
	case strings.HasPrefix(p.text[p.pos:], "*"):
		p.pos++
		st.all = true
	default:
		if st.name = p.name(); st.name == "" {
			err = p.noName(first)
		}
	}
	return st, err
}

// noName is the error of a step that starts with no name.
func (p *pathParser) noName(first bool) error {
	if !first && p.pos < len(p.text) && p.text[p.pos] == '.' {
		return errors.New("recursive descent (..) is not supported")
	}
	return errors.New("a step starts with a letter or _, or is * or a quoted name such as ['tune.ssl.default-dh-param']")
}

// filterAhead reports whether a filter starts at pos with blanks before
// its ?.
func (p *pathParser) filterAhead() bool {
	if !strings.HasPrefix(p.text[p.pos:], "[") {
		return false
	}
	rest := strings.TrimLeft(p.text[p.pos+1:], " \t")
	return strings.HasPrefix(rest, "?")
}

// name reads a name: a letter or _, then letters, digits, _ and -.
func (p *pathParser) name() string {
	start := p.pos
	for p.pos < len(p.text) && nameByte(p.text[p.pos], p.pos == start) {
		p.pos++
	}
	return p.text[start:p.pos]
}

// nameByte reports whether c goes in a name, first or after the first.
func nameByte(c byte, first bool) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' {
		return true
	}
	return !first && (c >= '0' && c <= '9' || c == '-')
}

// blanks skips blanks.
func (p *pathParser) blanks() {
	for p.pos < len(p.text) && (p.text[p.pos] == ' ' || p.text[p.pos] == '\t') {
		p.pos++
	}
}

// args reads ("a", "b"), one or more quoted arguments.
func (p *pathParser) args() ([]string, error) {
	p.pos++
	var out []string
	for {
		p.blanks()
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		out = append(out, s)
		p.blanks()
		switch {
		case strings.HasPrefix(p.text[p.pos:], ","):
			p.pos++
		case strings.HasPrefix(p.text[p.pos:], ")"):
			p.pos++
			return out, nil
		default:
			return nil, errors.New("the arguments in ( ) are quoted strings with , between them and ) after")
		}
	}
}

// filter reads [?@.child == 'value'] or [?@['child'] == 'value'].
func (p *pathParser) filter() (filter, error) {
	var f filter
	p.pos++
	p.blanks()
	p.pos++ // the ?
	p.blanks()
	if !strings.HasPrefix(p.text[p.pos:], "@") {
		return f, errors.New("a filter reads [?@.name == 'value'], the arguments of a directive in the block")
	}
	p.pos++
	var err error
	if f.child, err = p.filterChild(); err != nil {
		return f, err
	}
	p.blanks()
	if !strings.HasPrefix(p.text[p.pos:], "==") {
		return f, errors.New("a filter compares with ==, and with nothing else")
	}
	p.pos += 2
	p.blanks()
	if f.value, err = p.str(); err != nil {
		return f, err
	}
	p.blanks()
	if !strings.HasPrefix(p.text[p.pos:], "]") {
		return f, errors.New("a filter ends with ]")
	}
	p.pos++
	return f, nil
}

// quoteAhead reports whether a quote, ' or ", is at pos.
func (p *pathParser) quoteAhead() bool {
	return p.pos < len(p.text) && (p.text[p.pos] == '\'' || p.text[p.pos] == '"')
}

// escapes reports whether the \ at pos escapes \ or the quote q.
func (p *pathParser) escapes(q byte) bool {
	return p.pos+1 < len(p.text) && (p.text[p.pos+1] == '\\' || p.text[p.pos+1] == q)
}

// filterChild reads the directive a filter compares, after its @.
func (p *pathParser) filterChild() (string, error) {
	switch {
	case p.quotedAhead():
		return p.quotedName()
	case strings.HasPrefix(p.text[p.pos:], "."):
		p.pos++
		if c := p.name(); c != "" {
			return c, nil
		}
		return "", errors.New("@. takes a directive's name, a letter or _ then letters, digits, _ and -")
	default:
		return "", errors.New("@ takes .name or ['name'], the directive whose arguments the filter compares")
	}
}

// str reads a quoted string: \\ is \ and \ before the opening quote is
// that quote; a \ before anything else is refused.
func (p *pathParser) str() (string, error) {
	if !p.quoteAhead() {
		return "", errors.New("a string here is quoted, in ' or \"")
	}
	q := p.text[p.pos]
	p.pos++
	var b strings.Builder
	for p.pos < len(p.text) {
		c := p.text[p.pos]
		switch c {
		case q:
			p.pos++
			return b.String(), nil
		case '\\':
			if !p.escapes(q) {
				return "", fmt.Errorf("\\ in a string escapes \\ or %c and nothing else", q)
			}
			b.WriteByte(p.text[p.pos+1])
			p.pos += 2
		default:
			b.WriteByte(c)
			p.pos++
		}
	}
	return "", fmt.Errorf("the string has no closing %c", q)
}
