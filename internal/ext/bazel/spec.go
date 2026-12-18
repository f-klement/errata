package bazel

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// spec is one entry of the bazel kind: the call whose argument it reads,
// by the name the file calls, such as bazel_dep or maven.install; the
// keyword argument whose value it reads; and the keyword arguments a call
// must pass, each with the value it must pass, to be read (where).
type spec struct {
	call  []string
	arg   string
	where []wire.KeyValue
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Call  *string         `json:"call"`
	Arg   *string         `json:"arg"`
	Where []wire.KeyValue `json:"where"`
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
		return spec{}, errors.New("call is required: the function the file calls, such as bazel_dep or maven.install")
	}
	if r.Arg == nil {
		return spec{}, errors.New("arg is required: the keyword argument of the call whose value to read, such as version")
	}
	s := spec{call: strings.Split(*r.Call, "."), arg: *r.Arg, where: r.Where}
	return s, s.check(*r.Call)
}

// check refuses a call that is not identifiers joined by dots, an arg or a
// where key that is no identifier, and a where key written twice or that
// names the arg: Bazel passes no keyword argument twice.
func (s spec) check(call string) error {
	for _, name := range s.call {
		if !isIdent(name) {
			return fmt.Errorf("call is %s; write the name the file calls, identifiers joined by dots, such as bazel_dep or maven.install", strconv.Quote(call))
		}
	}
	if !isIdent(s.arg) {
		return fmt.Errorf("arg is %s, no keyword argument's name; write one such as version", strconv.Quote(s.arg))
	}
	for i, kv := range s.where {
		switch {
		case !isIdent(kv.Key):
			return fmt.Errorf("where names %s, no keyword argument's name", strconv.Quote(kv.Key))
		case kv.Key == s.arg:
			return fmt.Errorf("where names %s, the arg itself; a call passes a keyword argument once", strconv.Quote(kv.Key))
		case slices.ContainsFunc(s.where[:i], func(o wire.KeyValue) bool { return o.Key == kv.Key }):
			return fmt.Errorf("where names %s twice", strconv.Quote(kv.Key))
		}
	}
	return nil
}

// isIdent reports whether name is an identifier as Bazel's lexer reads
// one: ASCII letters, digits and _, not starting with a digit, and none of
// its keywords.
func isIdent(name string) bool {
	if name == "" || name[0] >= '0' && name[0] <= '9' || keywords[name] {
		return false
	}
	for i := range len(name) {
		if !identByte(name[i]) {
			return false
		}
	}
	return true
}

// identByte reports whether b may stand in an identifier for Bazel.
func identByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// written is the spec as a build reply carries it, where only when it
// names a keyword.
func (s spec) written() json.RawMessage {
	out, _ := json.Marshal(struct {
		Call  string          `json:"call"`
		Arg   string          `json:"arg"`
		Where []wire.KeyValue `json:"where,omitempty"`
	}{strings.Join(s.call, "."), s.arg, s.where})
	return out
}

// callText is the call as a message names it, with its where: bazel_dep
// where name = "rules_go".
func (s spec) callText() string {
	text := strings.Join(s.call, ".")
	if len(s.where) == 0 {
		return text
	}
	return text + " where " + s.condition()
}

// condition is what a value's condition says of the call it came from:
// each where key and the value it must pass, such as name = "rules_go".
func (s spec) condition() string {
	parts := make([]string, len(s.where))
	for i, kv := range s.where {
		parts[i] = kv.Key + " = " + strconv.Quote(kv.Value)
	}
	return strings.Join(parts, ", ")
}

// nothing is why the spec found no value in files: no call matched, or
// none that matched passed the arg.
func (s spec) nothing(files []wire.File, calls int) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	if calls == 0 {
		return "no call of " + s.callText() + " in " + in
	}
	return fmt.Sprintf("%d %s of %s in %s, and none passes %s", calls, map[bool]string{true: "call", false: "calls"}[calls == 1], s.callText(), in, s.arg)
}
