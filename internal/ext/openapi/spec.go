package openapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The selectors an entry may name instead of a path, each the values of
// one common claim about an API.
const (
	selectPaths        = "paths"
	selectOperationIDs = "operation_ids"
	selectServerURLs   = "server_urls"
)

// selectors are the selectors, in the order a message lists them.
var selectors = []string{selectPaths, selectOperationIDs, selectServerURLs}

// spec is one entry of the openapi kind: the path of steps that selects
// its values, or the selector that does.
type spec struct {
	steps    []step
	selector string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path   *string `json:"path"`
	Select *string `json:"select"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent, one with both or neither of
// path and select, and one whose path does not parse. wire's strict
// decode refuses a member the kind does not declare, one in another case,
// and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	switch {
	case r.Path != nil && r.Select != nil:
		return spec{}, errors.New("path and select both choose the values; write one of them")
	case r.Select != nil:
		for _, s := range selectors {
			if *r.Select == s {
				return spec{selector: s}, nil
			}
		}
		return spec{}, fmt.Errorf("select is %s, none of %s", strconv.Quote(*r.Select), strings.Join(selectors, ", "))
	case r.Path == nil:
		return spec{}, fmt.Errorf("path or select is required: a path such as servers[*].url, or one of %s", strings.Join(selectors, ", "))
	}
	steps, err := parsePath(*r.Path)
	return spec{steps: steps}, err
}

// written is the spec as a build reply carries it: its path written one
// way, so two entries that select one place are one place, or its
// selector.
func (s spec) written() json.RawMessage {
	if s.selector != "" {
		out, _ := json.Marshal(struct {
			Select string `json:"select"`
		}{s.selector})
		return out
	}
	out, _ := json.Marshal(struct {
		Path string `json:"path"`
	}{pathText(s.steps)})
	return out
}

// fans reports whether the path holds [*], so it may select many values,
// each of which then names the steps it took.
func (s spec) fans() bool {
	for _, st := range s.steps {
		if st.kind == stepAll {
			return true
		}
	}
	return false
}

// stepKind is what a step of a path selects.
type stepKind int

const (
	stepName  stepKind = iota // a member of a mapping, by its key
	stepIndex                 // an element of a list, by its index from 0
	stepAll                   // [*]: every member of a mapping or every element of a list
)

// step is one step of a path.
type step struct {
	kind  stepKind
	name  string
	index int
}

// parsePath reads a path: steps after one another, each a key after a
// dot (the first without one, or after a $), a quoted key, an index or
// [*] in brackets: servers[*].url, paths["/pets"].get.operationId. A path
// that does not parse is refused, naming the column where it stops.
func parsePath(text string) ([]step, error) {
	if err := checkPathText(text); err != nil {
		return nil, err
	}
	i := 0
	if text[0] == '$' {
		i = 1
	}
	var steps []step
	for i < len(text) {
		st, next, err := nextStep(text, i, i == 0)
		if err != nil {
			return nil, pathError(text, next, err.Error())
		}
		if st.kind == stepName && st.name == "$ref" {
			return nil, pathError(text, i, "a $ref is followed, so no path reaches it as a key; read it with the yaml or json kind")
		}
		steps = append(steps, st)
		i = next
	}
	return steps, nil
}

// checkPathText refuses a path that names no value, is not valid UTF-8
// or holds a control character.
func checkPathText(text string) error {
	if text == "" || text == "$" {
		return fmt.Errorf(`path is %s; name a value, such as servers[*].url`, strconv.Quote(text))
	}
	if !utf8.ValidString(text) {
		return errors.New("path is not valid UTF-8")
	}
	if i := strings.IndexFunc(text, unicode.IsControl); i >= 0 {
		return pathError(text, i, "a path holds no control character")
	}
	return nil
}

// pathError is a path refused at byte at, named by its column from 1.
func pathError(text string, at int, why string) error {
	return fmt.Errorf("path %s: column %d: %s", strconv.Quote(text), utf8.RuneCountInString(text[:at])+1, why)
}

// nextStep reads the step at byte i of text, and returns it with the byte
// after it, or the error with the byte it stopped at.
func nextStep(text string, i int, first bool) (step, int, error) {
	switch {
	case text[i] == '[':
		return bracket(text, i+1)
	case text[i] == '.':
		return name(text, i+1)
	case first:
		return name(text, i)
	}
	return step{}, i, errors.New("a step starts with . or [")
}

// name reads the key that starts at byte i of text: a letter, _ or a
// character outside ASCII, then those, digits and -.
func name(text string, i int) (step, int, error) {
	rest := text[i:]
	n := strings.IndexFunc(rest, func(r rune) bool { return !identRune(r, false) })
	if n == -1 {
		n = len(rest)
	}
	if first, _ := utf8.DecodeRuneInString(rest); rest == "" || !identRune(first, true) {
		return step{}, i, errors.New(`a key after a dot starts with a letter or _; write ["..."] for a key that does not, such as ["/pets"] or ["200"]`)
	}
	return step{kind: stepName, name: rest[:n]}, i + n, nil
}

// identRune reports whether r may stand in a key after a dot, first or
// later.
func identRune(r rune, first bool) bool {
	if unicode.IsLetter(r) || r == '_' || r > unicode.MaxASCII && !unicode.IsSpace(r) {
		return true
	}
	return !first && (unicode.IsDigit(r) || r == '-')
}

// bracket reads the step in brackets whose inside starts at byte i of
// text: *, an index, or a quoted key.
func bracket(text string, i int) (step, int, error) {
	if i == len(text) {
		return step{}, i, errors.New(`[ is not closed; write [*], an index such as [0], or a quoted key such as ["/pets"]`)
	}
	switch c := text[i]; {
	case c == '*':
		return closing(text, i+1, step{kind: stepAll})
	case c == '"' || c == '\'':
		return quoted(text, i)
	case c >= '0' && c <= '9':
		return index(text, i)
	}
	return step{}, i, errors.New(`write [*], an index such as [0], or a quoted key such as ["/pets"] in brackets`)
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

// quoted reads the key quoted at byte i of text, in the quote found there,
// in which \\ is a backslash and a backslash before the quote is the
// quote.
func quoted(text string, i int) (step, int, error) {
	q := text[i]
	var b strings.Builder
	for j := i + 1; j < len(text); j++ {
		switch c := text[j]; {
		case c == q:
			return closing(text, j+1, step{kind: stepName, name: b.String()})
		case c == '\\' && escapes(text, j+1, q):
			j++
			b.WriteByte(text[j])
		case c == '\\':
			return step{}, j, fmt.Errorf(`in a quoted key a backslash is written \\ and the quote \%c`, q)
		default:
			b.WriteByte(c)
		}
	}
	return step{}, len(text), errors.New("the quoted key is not closed")
}

// escapes reports whether byte i of text is one a backslash before it
// escapes in a key quoted with q: q or a backslash.
func escapes(text string, i int, q byte) bool {
	return i < len(text) && (text[i] == q || text[i] == '\\')
}

// pathText writes steps as a path, one way for each: a key that may
// stand after a dot after one, any other key in double quotes.
func pathText(steps []step) string {
	var b strings.Builder
	for i, st := range steps {
		b.WriteString(stepText(st, i == 0))
	}
	return b.String()
}

// stepText writes one step, first or after others.
func stepText(st step, first bool) string {
	switch {
	case st.kind == stepAll:
		return "[*]"
	case st.kind == stepIndex:
		return "[" + strconv.Itoa(st.index) + "]"
	case isIdent(st.name) && first:
		return st.name
	case isIdent(st.name):
		return "." + st.name
	}
	return `["` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(st.name) + `"]`
}

// isIdent reports whether s is a key a path may write after a dot.
func isIdent(s string) bool {
	_, end, err := name(s, 0)
	return err == nil && end == len(s)
}
