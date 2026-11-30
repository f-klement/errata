package dotenv

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The dialects, each a loader at the release the package's doc names.
const (
	dialectNode   = "node"
	dialectPython = "python"
	dialectRuby   = "ruby"
	dialectVite   = "vite"
)

// spec is one entry of the dotenv kind: the loader whose reading is the
// value, the key to read (nil for every key) and whether the loader
// expands references in a value.
type spec struct {
	dialect string
	name    *string
	expand  bool
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Dialect *string `json:"dialect"`
	Name    *string `json:"name"`
	Expand  *bool   `json:"expand"`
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
	if r.Dialect == nil {
		return spec{}, errors.New("dialect is required: no file name says which loader reads it; write node, python, ruby or vite")
	}
	s := spec{dialect: *r.Dialect, name: r.Name}
	var err error
	if s.expand, err = expandOf(s.dialect, r.Expand); err != nil {
		return spec{}, err
	}
	if s.name != nil {
		return s, s.checkName(*s.name)
	}
	return s, nil
}

// expandOf is whether a spec of dialect expands: node's dotenv expands
// only with dotenv-expand, which expand: true adds; python-dotenv
// interpolates unless expand is false, as interpolate=False turns it off;
// ruby's dotenv and Vite always expand, so expand: false is refused there.
func expandOf(dialect string, expand *bool) (bool, error) {
	switch dialect {
	case dialectNode:
		return expand != nil && *expand, nil
	case dialectPython:
		return expand == nil || *expand, nil
	case dialectRuby, dialectVite:
		if expand != nil && !*expand {
			return false, fmt.Errorf("expand is false, and %s always expands references; leave expand out", dialectLoader(dialect))
		}
		return true, nil
	}
	return false, fmt.Errorf("dialect is %s; write node, python, ruby or vite", strconv.Quote(dialect))
}

// dialectLoader is the loader a message names for a dialect.
func dialectLoader(dialect string) string {
	switch dialect {
	case dialectNode:
		return "node's dotenv"
	case dialectPython:
		return "python-dotenv"
	case dialectRuby:
		return "ruby's dotenv"
	}
	return "Vite"
}

// checkName refuses a name no line of the dialect can set: node and Vite
// read a key of ASCII letters, digits, _, . and -, ruby one of letters,
// digits, _ and ., and python any text, but a key that starts with ' or
// holds =, # or white space only between ' and ', which a key then cannot
// hold. Node drops a key __proto__, so it is refused there too.
func (s spec) checkName(name string) error {
	if name == "" || !utf8.ValidString(name) || !s.setsName(name) {
		return fmt.Errorf("name is %s, which no line %s reads can set", strconv.QuoteToASCII(name), dialectLoader(s.dialect))
	}
	return nil
}

// setsName reports whether a line of the dialect can set the key name,
// which is UTF-8 and not empty.
func (s spec) setsName(name string) bool {
	switch s.dialect {
	case dialectNode, dialectVite:
		return allBytes(name, isNodeKey) && name != "__proto__"
	case dialectRuby:
		return allBytes(name, isRubyKey)
	}
	return !strings.ContainsRune(name, '\'') || name[0] != '\'' && !strings.ContainsFunc(name, isPythonUnquotedKeyStop)
}

// allBytes reports whether every byte of s is one is accepts.
func allBytes(s string, is func(byte) bool) bool {
	for i := range len(s) {
		if !is(s[i]) {
			return false
		}
	}
	return true
}

// written is the spec with every default written out, as a build reply
// carries it: name only when the spec names a key.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Dialect string  `json:"dialect"`
		Name    *string `json:"name,omitempty"`
		Expand  bool    `json:"expand"`
	}{s.dialect, s.name, s.expand})
	return out
}

// label is the kind as a message names it: dotenv and the dialect, with
// expand for node's and no expansion for python's when they differ from
// the loader's default.
func (s spec) label() string {
	l := "dotenv, " + s.dialect + " dialect"
	switch {
	case s.dialect == dialectNode && s.expand:
		return l + " with dotenv-expand"
	case s.dialect == dialectPython && !s.expand:
		return l + " without interpolation"
	}
	return l
}

// noKey is why the spec found no value in files: none sets its key.
func (s spec) noKey(files []wire.File) string {
	in := "none of the " + strconv.Itoa(len(files)) + " files sets"
	if len(files) == 1 {
		in = files[0].Path + " sets no"
	}
	return in + " key " + strconv.Quote(*s.name)
}
