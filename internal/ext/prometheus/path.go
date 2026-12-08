package prometheus

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// stepKind is what a step of a path selects.
type stepKind int

const (
	stepName  stepKind = iota // a key of a mapping, by name
	stepIndex                 // an item of a list, by its index from 0
	stepAll                   // [*]: every key of a mapping or every item of a list
)

// step is one step of a path.
type step struct {
	kind  stepKind
	name  string
	index int
}

// nameStep is the step that names name.
func nameStep(name string) step { return step{kind: stepName, name: name} }

// parsePath reads a key: steps after one another, each a name after a dot
// (the first without one), a quoted name, an index or [*] in brackets:
// labels.severity, static_configs[0].targets[0], annotations[*],
// labels["app.kubernetes.io/name"]. A path that does not parse is refused,
// naming the column where it stops.
func parsePath(text string) ([]step, error) {
	if text == "" {
		return nil, errors.New(`key is ""; name a key, such as scrape_interval`)
	}
	if i := strings.IndexFunc(text, unicode.IsControl); i >= 0 {
		return nil, pathError(text, i, "a key holds no control character")
	}
	var steps []step
	for i := 0; i < len(text); {
		st, next, err := nextStep(text, i, len(steps) == 0)
		if err != nil {
			return nil, pathError(text, next, err.Error())
		}
		steps = append(steps, st)
		i = next
	}
	return steps, nil
}

// pathError is a key refused at byte at, named by its column from 1.
func pathError(text string, at int, why string) error {
	return fmt.Errorf("key %s: column %d: %s", strconv.Quote(text), utf8.RuneCountInString(text[:at])+1, why)
}

// nextStep reads the step at byte i of text, and returns it with the byte
// after it, or the error with the byte it stopped at.
func nextStep(text string, i int, first bool) (step, int, error) {
	switch {
	case text[i] == '[':
		return bracket(text, i+1)
	case text[i] == '.' && !first:
		return name(text, i+1)
	case first:
		return name(text, i)
	}
	return step{}, i, errors.New("a step starts with . or [")
}

// name reads the name that starts at byte i of text: letters, digits, _
// and -, as Prometheus and Alertmanager write their keys and most label
// names.
func name(text string, i int) (step, int, error) {
	rest := text[i:]
	n := strings.IndexFunc(rest, func(r rune) bool { return !nameRune(r) })
	if n == -1 {
		n = len(rest)
	}
	if n == 0 {
		return step{}, i, errors.New(`a name is letters, digits, _ and -; write ["..."] for a key that holds another character`)
	}
	return nameStep(rest[:n]), i + n, nil
}

// nameRune reports whether r may stand in a name after a dot.
func nameRune(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-')
}

// bracket reads the step in brackets whose inside starts at byte i of
// text: *, an index, or a quoted name.
func bracket(text string, i int) (step, int, error) {
	if i == len(text) {
		return step{}, i, errors.New(`[ is not closed; write [*], an index such as [0], or a quoted name such as ["app.kubernetes.io/name"]`)
	}
	switch c := text[i]; {
	case c == '*':
		return closing(text, i+1, step{kind: stepAll})
	case c == '"' || c == '\'':
		return quoted(text, i)
	case c >= '0' && c <= '9':
		return index(text, i)
	}
	return step{}, i, errors.New(`write [*], an index such as [0], or a quoted name such as ["app.kubernetes.io/name"] in brackets`)
}

// closing returns st when byte i of text is the ] that closes it.
func closing(text string, i int, st step) (step, int, error) {
	if i == len(text) || text[i] != ']' {
		return step{}, i, errors.New("] is missing")
	}
	return st, i + 1, nil
}

// index reads the digits of an index at byte i of text: 0, or up to nine
// digits that do not start with 0.
func index(text string, i int) (step, int, error) {
	end := i
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end-i > 9 || text[i] == '0' && end-i > 1 {
		return step{}, i, errors.New("an index is 0, or up to nine digits that do not start with 0")
	}
	n, _ := strconv.Atoi(text[i:end])
	return closing(text, end, step{kind: stepIndex, index: n})
}

// quoted reads the name quoted at byte i of text, in the quote found
// there, in which \\ is a backslash and a backslash before the quote is the
// quote.
func quoted(text string, i int) (step, int, error) {
	q := text[i]
	var b strings.Builder
	for j := i + 1; j < len(text); j++ {
		switch c := text[j]; {
		case c == q:
			return closing(text, j+1, nameStep(b.String()))
		case c == '\\' && escapes(text, j+1, q):
			j++
			b.WriteByte(text[j])
		case c == '\\':
			return step{}, j, fmt.Errorf(`in a quoted name a backslash is written \\ and the quote \%c`, q)
		default:
			b.WriteByte(c)
		}
	}
	return step{}, len(text), errors.New("the quoted name is not closed")
}

// escapes reports whether byte i of text is one a backslash before it
// escapes in a name quoted with q: q or a backslash.
func escapes(text string, i int, q byte) bool {
	return i < len(text) && (text[i] == q || text[i] == '\\')
}

// pathText writes steps as a key, one way for each: a name of name runes
// after a dot, any other name in double quotes.
func pathText(steps []step) string {
	var b strings.Builder
	for i, st := range steps {
		switch {
		case st.kind == stepAll:
			b.WriteString("[*]")
		case st.kind == stepIndex:
			b.WriteString("[" + strconv.Itoa(st.index) + "]")
		case isName(st.name) && i > 0:
			b.WriteString("." + st.name)
		case isName(st.name):
			b.WriteString(st.name)
		default:
			b.WriteString(`["` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(st.name) + `"]`)
		}
	}
	return b.String()
}

// isName reports whether s is a name a key may write after a dot.
func isName(s string) bool {
	_, end, err := name(s, 0)
	return err == nil && end == len(s)
}
