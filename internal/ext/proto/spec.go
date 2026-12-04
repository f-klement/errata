package proto

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the proto kind: the path of steps that selects its
// values.
type spec struct {
	steps []step
}

// step is one step of a path: what it selects, and the name it selects
// or every one.
type step struct {
	word string // package, syntax, edition, option, message, enum, service, field, value, rpc or reserved
	name string // the name it selects: an option's as the file writes it, number or name after reserved
	all  bool   // [*]: every one
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Path *string `json:"path"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or whose path does not parse.
// wire's strict decode refuses a member the kind does not declare, one in
// another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Path == nil {
		return spec{}, errors.New("path is required")
	}
	steps, err := parsePath(*r.Path)
	return spec{steps: steps}, err
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Path string `json:"path"`
	}{pathText(s.steps)})
	return out
}

// fans reports whether the path holds [*], so it may select many values,
// each of which then names the steps it took.
func (s spec) fans() bool {
	return slices.ContainsFunc(s.steps, func(st step) bool { return st.all })
}

// nothing is why the spec found no value in files: nothing matches its
// path.
func (s spec) nothing(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	return "nothing in " + in + " matches the path " + pathText(s.steps)
}

// follows is what each step may be followed by; the first step is one of
// follows[""].
var follows = map[string][]string{
	"":        {"package", "syntax", "edition", "option", "message", "enum", "service"},
	"message": {"field", "message", "enum", "option", "reserved"},
	"enum":    {"value", "option", "reserved"},
	"service": {"rpc", "option"},
	"field":   {"option"},
	"value":   {"option"},
	"rpc":     {"option"},
}

// holds is what a path that ends at each step selects; a message, an enum
// and a service hold no one value.
var holds = map[string]bool{
	"package": true, "syntax": true, "edition": true, "option": true,
	"field": true, "value": true, "rpc": true, "reserved": true,
}

// parsePath reads a path: steps after one another, a dot between each, as
// message.Order.field.id, enum.Status.value[*] or option.go_package. A
// path that does not parse is refused, naming the column where it stops.
func parsePath(text string) ([]step, error) {
	var steps []step
	prev := ""
	for i := 0; ; {
		w := wordAt(text, i)
		if !slices.Contains(follows[prev], w) {
			return nil, pathError(text, i, after(prev))
		}
		st, end, err := stepAt(text, i+len(w), w)
		if err != nil {
			return nil, pathError(text, end, err.Error())
		}
		steps, prev = append(steps, st), w
		if end == len(text) {
			break
		}
		if text[end] != '.' {
			return nil, pathError(text, end, "a step ends at a dot")
		}
		i = end + 1
	}
	if !holds[prev] {
		return nil, fmt.Errorf("path %s selects a %s, which holds no one value; name one of %s in it", strconv.Quote(text), prev, strings.Join(follows[prev], ", "))
	}
	return steps, nil
}

// after is what a path may name after the step prev.
func after(prev string) string {
	switch {
	case prev == "":
		return "a path starts with one of " + strings.Join(follows[""], ", ")
	case follows[prev] == nil:
		return "a path ends after " + prev
	}
	return "after " + prev + " a path names one of " + strings.Join(follows[prev], ", ")
}

// pathError is a path refused at byte at, named by its column from 1.
func pathError(text string, at int, why string) error {
	return fmt.Errorf("path %s: column %d: %s", strconv.Quote(text), utf8.RuneCountInString(text[:at])+1, why)
}

// wordAt is the name that starts at byte i of text, or "".
func wordAt(text string, i int) string {
	end := i
	for end < len(text) && isWord(text[end]) {
		end++
	}
	return text[i:end]
}

// stepAt reads what follows the word w at byte i of text, and returns the
// step and the byte after it: nothing for package, syntax and edition, and
// for the others [*] for every one or a dot and the one it names.
func stepAt(text string, i int, w string) (step, int, error) {
	st := step{word: w}
	switch {
	case w == "package" || w == "syntax" || w == "edition":
		return st, i, nil
	case w != "reserved" && strings.HasPrefix(text[i:], "[*]"):
		st.all = true
		return st, i + 3, nil
	case !dotAt(text, i):
		return st, i, wantsName(w)
	}
	return named(text, i+1, st)
}

// wantsName is the error for a step w that a dot and a name must follow,
// or [*] but after reserved.
func wantsName(w string) error {
	if w == "reserved" {
		return errors.New("after reserved a path names number or name")
	}
	return fmt.Errorf("after %s a path names one, as %s.name, or every one, as %s[*]", w, w, w)
}

// dotAt reports whether byte i of text is a dot.
func dotAt(text string, i int) bool { return i < len(text) && text[i] == '.' }

// named reads the name st selects at byte i of text, and returns the step
// and the byte after it: an option's name, which takes the rest of the
// path; number or name for reserved; a name for the others.
func named(text string, i int, st step) (step, int, error) {
	switch st.word {
	case "option":
		st.name = text[i:]
		if err := optionName(st.name); err != nil {
			return st, i, err
		}
		return st, len(text), nil
	case "reserved":
		st.name = wordAt(text, i)
		if st.name != "number" && st.name != "name" {
			return st, i, errors.New("after reserved a path names number or name")
		}
		return st, i + len(st.name), nil
	}
	st.name = wordAt(text, i)
	if st.name == "" || isDigit(st.name[0]) {
		return st, i, errors.New("a name starts with a letter or _ and goes on with letters, digits and _")
	}
	return st, i + len(st.name), nil
}

// optionName checks an option's name as a path writes it: parts with a
// dot between each, each a name or a full name in parentheses, with a dot
// before it or not, as (my.ext).size or features.field_presence.
func optionName(name string) error {
	for i := 0; ; {
		end, ok := optionPart(name, i)
		switch {
		case !ok:
			return errors.New("an option's name is names with a dot between each, any of them a full name in parentheses, as (my.ext) or (.my.ext)")
		case end == len(name):
			return nil
		case name[end] != '.':
			return errors.New("an option's name is names with a dot between each, any of them a full name in parentheses, as (my.ext) or (.my.ext)")
		}
		i = end + 1
	}
}

// optionPart reads the part of an option's name at byte i, and returns
// the byte after it and whether it is a part.
func optionPart(name string, i int) (int, bool) {
	if i < len(name) && name[i] == '(' {
		end := strings.IndexByte(name[i:], ')') + i
		return end + 1, end > i && fullNameText(strings.TrimPrefix(name[i+1:end], "."))
	}
	w := wordAt(name, i)
	return i + len(w), w != "" && !isDigit(w[0])
}

// fullNameText reports whether s is names with a dot between each.
func fullNameText(s string) bool {
	for part := range strings.SplitSeq(s, ".") {
		if part == "" || wordAt(part, 0) != part || isDigit(part[0]) {
			return false
		}
	}
	return true
}

// pathText writes steps as a path.
func pathText(steps []step) string {
	parts := make([]string, len(steps))
	for i, st := range steps {
		switch {
		case st.all:
			parts[i] = st.word + "[*]"
		case st.name == "":
			parts[i] = st.word
		default:
			parts[i] = st.word + "." + st.name
		}
	}
	return strings.Join(parts, ".")
}
