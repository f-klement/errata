// Package pathstep is the step grammar by which the cfn, prometheus and
// hcl plugins read the key or the path of a spec, and the rule for the
// characters a path may hold, which core's own path grammar refuses by too.
// It is core's, kept apart and importing only the standard library, so
// that a plugin can link it (ADR 0024) and the three plugins and core keep
// one rule rather than copies that drift.
//
// The grammar is narrower than core's: no $, no filter, no negative
// index, and in quotes only the quote and the backslash are escaped.
//
//	path   = ( name | "[" step "]" ) { "." name | "[" step "]" }
//	step   = "*" | index | quoted
//	index  = "0" | 1-9 *8DIGIT
//	quoted = "'" chars "'" | '"' chars '"'    (\\ is \, and \ before the quote is the quote)
//
// What a name is, and the words of the messages, are each plugin's own
// (Grammar).
package pathstep

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is what a step of a path selects.
type Kind int

// The kinds of step.
const (
	Name  Kind = iota // a key of a mapping, a label or an attribute, by name
	Index             // an item of a list, by its index from 0
	All               // [*]: every key of a mapping or every item of a list
)

// Step is one step of a path.
type Step struct {
	Kind  Kind
	Name  string
	Index int
}

// Unheld finds the first character no path may hold: a byte that is not
// valid UTF-8, or a control character below U+0020. It returns that
// character's byte in text and the character, utf8.RuneError for a byte
// that is not UTF-8, or -1 when text holds none. U+007F and U+0080 to
// U+009F are held, as RFC 9535 lets a name hold them, so a quoted name
// may hold a key a YAML or HCL file writes with one.
func Unheld(text string) (int, rune) {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r < 0x20 || r == utf8.RuneError && size == 1 {
			return i, r
		}
		i += size
	}
	return -1, 0
}

// Grammar is what the paths of one plugin differ in.
type Grammar struct {
	// Noun is what a message calls the text: "key" or "path".
	Noun string
	// Empty is the message that refuses an empty text.
	Empty string
	// Example is a quoted name the messages about brackets show, such as
	// Fn::Sub.
	Example string
	// Name reads the name that starts at byte i of text, written without
	// quotes, and returns the byte after it, or why there is none there.
	Name func(text string, i int) (int, error)
}

// Parse reads text: steps after one another, each a name after a dot (the
// first without one), a quoted name, an index or [*] in brackets. Text
// that does not parse is refused, naming the column where it stops.
func (g Grammar) Parse(text string) ([]Step, error) {
	if text == "" {
		return nil, errors.New(g.Empty)
	}
	switch at, r := Unheld(text); {
	case r == utf8.RuneError:
		return nil, g.error(text, at, "the "+g.Noun+" is not valid UTF-8")
	case at >= 0:
		return nil, g.error(text, at, "a "+g.Noun+" holds no control character")
	}
	var steps []Step
	for i := 0; i < len(text); {
		st, next, err := g.next(text, i, len(steps) == 0)
		if err != nil {
			return nil, g.error(text, next, err.Error())
		}
		steps = append(steps, st)
		i = next
	}
	return steps, nil
}

// error is text refused at byte at, named by its column from 1.
func (g Grammar) error(text string, at int, why string) error {
	return fmt.Errorf("%s %s: column %d: %s", g.Noun, strconv.Quote(text), utf8.RuneCountInString(text[:at])+1, why)
}

// next reads the step at byte i of text, and returns it with the byte
// after it, or the error with the byte it stopped at.
func (g Grammar) next(text string, i int, first bool) (Step, int, error) {
	switch {
	case text[i] == '[':
		return g.bracket(text, i+1)
	case text[i] == '.' && !first:
		return g.name(text, i+1)
	case first:
		return g.name(text, i)
	}
	return Step{}, i, errors.New("a step starts with . or [")
}

// name reads the name that starts at byte i of text by the grammar's Name.
func (g Grammar) name(text string, i int) (Step, int, error) {
	end, err := g.Name(text, i)
	if err != nil {
		return Step{}, i, err
	}
	return Step{Kind: Name, Name: text[i:end]}, end, nil
}

// bracket reads the step in brackets whose inside starts at byte i of
// text: *, an index, or a quoted name.
func (g Grammar) bracket(text string, i int) (Step, int, error) {
	if i == len(text) {
		return Step{}, i, fmt.Errorf(`[ is not closed; write [*], an index such as [0], or a quoted name such as ["%s"]`, g.Example)
	}
	switch c := text[i]; {
	case c == '*':
		return closing(text, i+1, Step{Kind: All})
	case c == '"' || c == '\'':
		return quoted(text, i)
	case c >= '0' && c <= '9':
		return index(text, i)
	}
	return Step{}, i, fmt.Errorf(`write [*], an index such as [0], or a quoted name such as ["%s"] in brackets`, g.Example)
}

// closing returns st when byte i of text is the ] that closes it.
func closing(text string, i int, st Step) (Step, int, error) {
	if i == len(text) || text[i] != ']' {
		return Step{}, i, errors.New("] is missing")
	}
	return st, i + 1, nil
}

// index reads the digits of an index at byte i of text: 0, or up to nine
// digits that do not start with 0.
func index(text string, i int) (Step, int, error) {
	end := i
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end-i > 9 || text[i] == '0' && end-i > 1 {
		return Step{}, i, errors.New("an index is 0, or up to nine digits that do not start with 0")
	}
	n, _ := strconv.Atoi(text[i:end])
	return closing(text, end, Step{Kind: Index, Index: n})
}

// quoted reads the name quoted at byte i of text, in the quote found
// there, in which \\ is a backslash and a backslash before the quote is the
// quote.
func quoted(text string, i int) (Step, int, error) {
	q := text[i]
	var b strings.Builder
	for j := i + 1; j < len(text); j++ {
		switch c := text[j]; {
		case c == q:
			return closing(text, j+1, Step{Kind: Name, Name: b.String()})
		case c == '\\' && escapes(text, j+1, q):
			j++
			b.WriteByte(text[j])
		case c == '\\':
			return Step{}, j, fmt.Errorf(`in a quoted name a backslash is written \\ and the quote \%c`, q)
		default:
			b.WriteByte(c)
		}
	}
	return Step{}, len(text), errors.New("the quoted name is not closed")
}

// escapes reports whether byte i of text is one a backslash before it
// escapes in a name quoted with q: q or a backslash.
func escapes(text string, i int, q byte) bool {
	return i < len(text) && (text[i] == q || text[i] == '\\')
}

// Text writes steps one way for each: a name the grammar's Name reads
// whole after a dot (the first without one), any other name in double
// quotes, so two texts that select one place are one text.
func (g Grammar) Text(steps []Step) string {
	var b strings.Builder
	for i, st := range steps {
		switch {
		case st.Kind == All:
			b.WriteString("[*]")
		case st.Kind == Index:
			b.WriteString("[" + strconv.Itoa(st.Index) + "]")
		case g.isName(st.Name) && i > 0:
			b.WriteString("." + st.Name)
		case g.isName(st.Name):
			b.WriteString(st.Name)
		default:
			b.WriteString(`["` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(st.Name) + `"]`)
		}
	}
	return b.String()
}

// isName reports whether s is a name the grammar writes after a dot.
func (g Grammar) isName(s string) bool {
	end, err := g.Name(s, 0)
	return err == nil && end == len(s)
}

// Word is the Name of cfn and prometheus: ASCII letters, digits, _ and -,
// as a logical id, a property, a mapping's key and most label names are
// written.
func Word(text string, i int) (int, error) {
	n := strings.IndexFunc(text[i:], func(r rune) bool { return !wordRune(r) })
	if n == -1 {
		n = len(text) - i
	}
	if n == 0 {
		return i, errors.New(`a name is letters, digits, _ and -; write ["..."] for a key that holds another character`)
	}
	return i + n, nil
}

// wordRune reports whether r may stand in a Word.
func wordRune(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
}
