// Package evaltree is what the plugins that evaluate a configuration
// language share: the path grammar by which an entry selects values in the
// evaluated value, the selection itself over a value the evaluator hands
// over lazily, one node at a time, and the record of which import
// candidates errata looked at, so a plugin can tell a file the repository
// lacks from one nobody asked for (ADR 0030).
//
// The grammar is the plugins' pathstep grammar with the filter webserver
// ships, here over the fields of a JSON value:
//
//	path   = first { "." name | bracket }
//	first  = name | bracket
//	bracket = "[" ( "*" | index | quoted | "?" filter ) "]"
//	filter = "@" ( "." name | "[" quoted "]" ) "==" literal
//	literal = quoted | number | "true" | "false" | "null"
//	number = [ "-" ] ( "0" | 1-9 *DIGIT ) [ "." 1*DIGIT ] [ ( "e" | "E" ) [ "+" | "-" ] 1*DIGIT ]
//	index  = "0" | 1-9 *8DIGIT
//	name   = 1*( ALPHA | DIGIT | "_" | "-" )
//	quoted = "'" chars "'" | '"' chars '"'   (\\ is \, and \ before the quote is the quote)
//
// Blanks may stand inside a filter, around its parts, and nowhere else.
// A filter compares by kind, as errata's own filters and RFC 9535 do: a
// quoted literal equals a string alone, a number a number of the same
// value, and true, false and null themselves, so '80' does not equal 80.
//
// It imports only the standard library packages that open no file, start
// no program and use no network, and wire, sent and pathstep, so it stays
// inside plugin-is-offline (ADR 0024) while the evaluators that use it do
// not.
package evaltree

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
)

// StepKind is what a step of a path selects.
type StepKind int

// The kinds of step.
const (
	Name   StepKind = iota // a field by name
	Index                  // a list's item by its index from 0
	All                    // [*]: every field of an object or item of a list
	Filter                 // [?@.f == 'v']: each item or field value whose field f is v
)

// Step is one step of a path: its kind, the name of a Name step, the
// index of an Index step, and the field a Filter compares and its literal:
// the literal's kind, and its text (a string's without its quotes, a
// number's as written).
type Step struct {
	Kind    StepKind
	Name    string
	Index   int
	Field   string
	Literal Kind
	Value   string
}

// Selector is a parsed path.
type Selector struct {
	Steps []Step
}

// MaxSteps is the most steps a path may hold. A real path holds a few; the
// bound keeps a selection's work in line with what it reads.
const MaxSteps = 64

// grammar is pathstep's, for the names this grammar shares with it and
// for the text of a concrete path.
var grammar = pathstep.Grammar{Noun: "path", Empty: "the path is empty", Example: "app.kubernetes.io/name", Name: pathstep.Word}

// Parse reads a path, or says at which column it fails.
func Parse(text string) (Selector, error) {
	if text == "" {
		return Selector{}, errors.New("the path is empty; name the field to read, such as spec.replicas")
	}
	if i, r := pathstep.Unheld(text); i >= 0 {
		if r == 0xFFFD {
			return Selector{}, fmt.Errorf("path %s: byte %d is not UTF-8", strconv.Quote(text), i+1)
		}
		return Selector{}, fmt.Errorf("path %s: column %d holds the control character %U, which no path holds", strconv.Quote(text), i+1, r)
	}
	p := parser{text: text}
	sel, err := p.path()
	if err != nil {
		return Selector{}, fmt.Errorf("path %s: column %d: %w", strconv.Quote(text), p.pos+1, err)
	}
	return sel, nil
}

// parser reads a path from text, from pos on.
type parser struct {
	text string
	pos  int
}

func (p *parser) path() (Selector, error) {
	var sel Selector
	for p.pos < len(p.text) {
		if len(sel.Steps) == MaxSteps {
			return sel, fmt.Errorf("the path holds more than %d steps", MaxSteps)
		}
		st, err := p.step(len(sel.Steps) == 0)
		if err != nil {
			return sel, err
		}
		sel.Steps = append(sel.Steps, st)
	}
	return sel, nil
}

// step reads one step: a name, after a dot unless it is the first, or a
// step in brackets.
func (p *parser) step(first bool) (Step, error) {
	switch {
	case p.text[p.pos] == '[':
		return p.bracket()
	case p.text[p.pos] == '.' && !first:
		p.pos++
		return p.name()
	case first && p.text[p.pos] == '.':
		return Step{}, errors.New("a path starts with a name or [")
	case first:
		return p.name()
	}
	return Step{}, errors.New("a step starts with . or [")
}

// name reads a bare name.
func (p *parser) name() (Step, error) {
	if p.pos < len(p.text) && p.text[p.pos] == '.' {
		return Step{}, errors.New("recursive descent (..) is not supported")
	}
	end, err := pathstep.Word(p.text, p.pos)
	if err != nil {
		return Step{}, err
	}
	st := Step{Kind: Name, Name: p.text[p.pos:end]}
	p.pos = end
	return st, nil
}

// bracket reads the step in brackets that starts at pos.
func (p *parser) bracket() (Step, error) {
	p.pos++
	if p.pos == len(p.text) {
		return Step{}, errors.New(`[ is not closed; write [*], an index such as [0], a quoted name such as ['app.kubernetes.io/name'] or a filter such as [?@.name == 'api']`)
	}
	st, err := p.inside()
	if err != nil {
		return st, err
	}
	return st, p.close()
}

// inside reads what a bracket holds, from pos up to its ].
func (p *parser) inside() (st Step, err error) {
	switch c := p.text[p.pos]; {
	case c == '*':
		p.pos++
		st = Step{Kind: All}
	case c == '"' || c == '\'':
		st.Kind = Name
		st.Name, err = p.quoted()
	case c >= '0' && c <= '9':
		st.Kind = Index
		st.Index, err = p.index()
	case c == '?':
		p.pos++
		st, err = p.filter()
	default:
		err = errors.New(`write [*], an index such as [0], a quoted name such as ['app.kubernetes.io/name'] or a filter such as [?@.name == 'api'] in brackets`)
	}
	return st, err
}

// close reads the ] that ends a bracket.
func (p *parser) close() error {
	if p.pos == len(p.text) || p.text[p.pos] != ']' {
		return errors.New("] is missing")
	}
	p.pos++
	return nil
}

// index reads the digits of an index: 0, or up to nine digits that do not
// start with 0.
func (p *parser) index() (int, error) {
	start := p.pos
	for p.pos < len(p.text) && p.text[p.pos] >= '0' && p.text[p.pos] <= '9' {
		p.pos++
	}
	d := p.text[start:p.pos]
	if len(d) > 9 || len(d) > 1 && d[0] == '0' {
		p.pos = start
		return 0, errors.New("an index is 0, or up to nine digits that do not start with 0")
	}
	n, _ := strconv.Atoi(d)
	return n, nil
}

// quoted reads the string quoted at pos, in the quote found there, in
// which \\ is a backslash and a backslash before the quote is the quote.
func (p *parser) quoted() (string, error) {
	q := p.text[p.pos]
	var b strings.Builder
	for j := p.pos + 1; j < len(p.text); j++ {
		switch c := p.text[j]; {
		case c == q:
			p.pos = j + 1
			return b.String(), nil
		case c == '\\' && j+1 < len(p.text) && (p.text[j+1] == q || p.text[j+1] == '\\'):
			j++
			b.WriteByte(p.text[j])
		case c == '\\':
			p.pos = j
			return "", fmt.Errorf(`in a quoted string a backslash is written \\ and the quote \%c`, q)
		default:
			b.WriteByte(c)
		}
	}
	p.pos = len(p.text)
	return "", errors.New("the quoted string is not closed")
}

// blanks skips blanks.
func (p *parser) blanks() {
	for p.pos < len(p.text) && (p.text[p.pos] == ' ' || p.text[p.pos] == '\t') {
		p.pos++
	}
}

// filter reads what follows [? in a filter, up to its ].
func (p *parser) filter() (Step, error) {
	st := Step{Kind: Filter}
	p.blanks()
	if !strings.HasPrefix(p.text[p.pos:], "@") {
		return st, errors.New("a filter reads [?@.name == 'value']: @ and the field to compare")
	}
	p.pos++
	var err error
	if st.Field, err = p.filterField(); err != nil {
		return st, err
	}
	st.Literal, st.Value, err = p.filterValue()
	return st, err
}

// filterField reads the field a filter compares, after its @.
func (p *parser) filterField() (field string, err error) {
	switch {
	case strings.HasPrefix(p.text[p.pos:], "."):
		p.pos++
		var n Step
		n, err = p.name()
		field = n.Name
	case strings.HasPrefix(p.text[p.pos:], "['") || strings.HasPrefix(p.text[p.pos:], `["`):
		p.pos++
		if field, err = p.quoted(); err == nil {
			err = p.close()
		}
	default:
		err = errors.New("a filter names its field as @.name or @['name']")
	}
	return field, err
}

// filterValue reads the == and the literal a filter compares with, and
// returns the literal's kind and text.
func (p *parser) filterValue() (Kind, string, error) {
	p.blanks()
	if !strings.HasPrefix(p.text[p.pos:], "==") {
		return 0, "", errors.New("a filter compares with ==, and with nothing else")
	}
	p.pos += 2
	p.blanks()
	k, v, err := p.literal()
	if err != nil {
		return 0, "", err
	}
	p.blanks()
	return k, v, nil
}

// literal reads a filter's literal: a quoted string, a number as JSON
// writes it, true, false or null.
func (p *parser) literal() (Kind, string, error) {
	rest := p.text[p.pos:]
	switch {
	case rest == "":
	case rest[0] == '\'' || rest[0] == '"':
		v, err := p.quoted()
		return String, v, err
	case rest[0] == '-' || rest[0] >= '0' && rest[0] <= '9':
		return p.number()
	}
	for _, w := range []struct {
		word string
		kind Kind
	}{{"true", Boolean}, {"false", Boolean}, {"null", Null}} {
		if strings.HasPrefix(rest, w.word) {
			p.pos += len(w.word)
			return w.kind, w.word, nil
		}
	}
	return 0, "", errors.New("a filter compares with a quoted string such as 'api', a number such as 8080, true, false or null")
}

// number reads a number as JSON writes it.
func (p *parser) number() (Kind, string, error) {
	start := p.pos
	err := p.integer()
	if err == nil {
		err = p.fraction()
	}
	if err == nil {
		err = p.exponent()
	}
	if err != nil {
		return 0, "", err
	}
	return Number, p.text[start:p.pos], nil
}

// integer reads a number's integer part, with its -.
func (p *parser) integer() error {
	if p.text[p.pos] == '-' {
		p.pos++
	}
	switch {
	case !p.digitAt():
		return errors.New("a number has digits after its -")
	case p.text[p.pos] == '0' && p.digitAt1():
		return errors.New("a number has no leading zero")
	}
	p.digits()
	return nil
}

// fraction reads a number's . and the digits after it, if one is there.
func (p *parser) fraction() error {
	if p.pos == len(p.text) || p.text[p.pos] != '.' {
		return nil
	}
	p.pos++
	if !p.digitAt() {
		return errors.New("a number has digits after its decimal point")
	}
	p.digits()
	return nil
}

// exponent reads a number's exponent, if one is there.
func (p *parser) exponent() error {
	if p.pos == len(p.text) || p.text[p.pos] != 'e' && p.text[p.pos] != 'E' {
		return nil
	}
	p.pos++
	if p.pos < len(p.text) && (p.text[p.pos] == '+' || p.text[p.pos] == '-') {
		p.pos++
	}
	if !p.digitAt() {
		return errors.New("a number has digits in its exponent")
	}
	p.digits()
	return nil
}

// digitAt reports whether a digit stands at pos.
func (p *parser) digitAt() bool { return p.pos < len(p.text) && isDigit(p.text[p.pos]) }

// digitAt1 reports whether a digit stands after pos.
func (p *parser) digitAt1() bool { return p.pos+1 < len(p.text) && isDigit(p.text[p.pos+1]) }

// digits skips a run of digits.
func (p *parser) digits() {
	for p.digitAt() {
		p.pos++
	}
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// Seg is one step of a concrete path, a value's place in the evaluated
// value: a field by name, or a list's item by index.
type Seg struct {
	Name    string
	Index   int
	IsIndex bool
}

// Text writes a concrete path as the grammar reads it: a name of letters,
// digits, _ and - after a dot (the first without one), any other in double
// quotes, an index in brackets. Parse reads the text back to the same
// place.
func Text(segs []Seg) string {
	steps := make([]pathstep.Step, len(segs))
	for i, s := range segs {
		if s.IsIndex {
			steps[i] = pathstep.Step{Kind: pathstep.Index, Index: s.Index}
		} else {
			steps[i] = pathstep.Step{Kind: pathstep.Name, Name: s.Name}
		}
	}
	return grammar.Text(steps)
}
