package meson

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the meson kind: the function whose calls it reads,
// the argument of each call, a keyword argument by its name or a
// positional one by its place from 0, and the name a call's first
// positional argument must give for the call to count, or "" for every
// call.
type spec struct {
	call       string
	kwarg      string
	positional int // -1 when the spec names a keyword argument
	name       string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Call       *string `json:"call"`
	Kwarg      *string `json:"kwarg"`
	Positional *int    `json:"positional"`
	Name       *string `json:"name"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Call == nil {
		return spec{}, errors.New("call is required: the function whose calls the entry reads, such as project")
	}
	if !isName(*r.Call) {
		return spec{}, fmt.Errorf("call is %s, which is no name of a Meson function", strconv.Quote(*r.Call))
	}
	s := spec{call: *r.Call, positional: -1}
	if err := s.argumentFrom(r); err != nil {
		return spec{}, err
	}
	if r.Name != nil {
		if *r.Name == "" {
			return spec{}, errors.New(`name is ""; write the first positional argument of the calls to read, such as a dependency's name`)
		}
		if strings.ContainsFunc(*r.Name, actedOn) {
			return spec{}, fmt.Errorf("name %s holds a control character, a direction control or a line or paragraph separator", strconv.Quote(*r.Name))
		}
		s.name = *r.Name
	}
	return s, nil
}

// actedOn reports whether r is a rune errata refuses in a build reply's
// label (check.ActedOn there): a control character, a direction control,
// or a line or paragraph separator. The label names the name, so a spec whose
// name holds one is refused here; otherwise errata refuses the whole build
// reply, and every entry of the plugin's kind is unknown.
func actedOn(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// argumentFrom sets the argument the spec r names, a keyword or a place.
func (s *spec) argumentFrom(r rawSpec) error {
	switch {
	case r.Kwarg != nil && r.Positional != nil:
		return errors.New("kwarg and positional are both given; write one: the argument of each call the entry reads")
	case r.Kwarg != nil:
		if !isName(*r.Kwarg) {
			return fmt.Errorf("kwarg is %s, which is no name of a keyword argument", strconv.Quote(*r.Kwarg))
		}
		s.kwarg = *r.Kwarg
	case r.Positional != nil:
		if *r.Positional < 0 {
			return fmt.Errorf("positional is %d; write the place of a positional argument, from 0", *r.Positional)
		}
		s.positional = *r.Positional
	default:
		return errors.New("kwarg or positional is required: the keyword argument, such as version, or the place of the positional argument, from 0, of each call")
	}
	return nil
}

// isName reports whether s is an identifier as Meson's lexer reads one:
// a letter or _, then letters, digits and _, all ASCII.
func isName(s string) bool {
	if s == "" || isDigit(s[0]) {
		return false
	}
	for i := range len(s) {
		if !isNameByte(s[i]) {
			return false
		}
	}
	return true
}

// written is the spec as a build reply carries it: kwarg or positional,
// and name only when it names one.
func (s spec) written() json.RawMessage {
	w := struct {
		Call       string `json:"call"`
		Kwarg      string `json:"kwarg,omitempty"`
		Positional *int   `json:"positional,omitempty"`
		Name       string `json:"name,omitempty"`
	}{Call: s.call, Kwarg: s.kwarg, Name: s.name}
	if s.positional >= 0 {
		p := s.positional
		w.Positional = &p
	}
	out, _ := json.Marshal(w)
	return out
}

// key is the argument as a value's key names it: the keyword argument's
// name, or the positional argument's place.
func (s spec) key() string {
	if s.positional >= 0 {
		return strconv.Itoa(s.positional)
	}
	return s.kwarg
}

// argument is the argument as a message names it.
func (s spec) argument() string {
	if s.positional >= 0 {
		return "positional argument " + strconv.Itoa(s.positional)
	}
	return "keyword argument " + s.kwarg
}

// label is the kind as a message names it, with the function, the
// argument and the name.
func (s spec) label() string {
	l := "meson, " + s.call + " " + s.argument()
	if s.name != "" {
		l += ", name " + s.name
	}
	return l
}

// noValue is why the spec found no value in files.
func (s spec) noValue(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	of := "no call of " + s.call
	if s.name != "" {
		of += " named " + strconv.Quote(s.name)
	}
	return of + " in " + in + " gives a value of its " + s.argument()
}
