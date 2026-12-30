package devloop

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The tools whose files the kind reads.
const (
	skaffold = "skaffold"
	devspace = "devspace"
	tilt     = "tilt"
)

// tools are the values tool takes, in the order the docs give them.
var tools = []string{skaffold, devspace, tilt}

// The lists list takes.
const (
	listImages   = "images"
	listProfiles = "profiles"
)

// spec is one entry of the devloop kind: the tool whose files it reads, or
// "" to tell each file's tool by its name; and one of a key read in the
// effective configuration of a YAML tool with the profiles named applied,
// a call's argument in a Tiltfile, or a list.
type spec struct {
	tool     string
	profiles []string
	keyText  string
	key      core.Path
	call     string
	arg      string
	where    []wire.KeyValue
	list     string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Tool     *string         `json:"tool"`
	Profiles []string        `json:"profiles"`
	Key      *string         `json:"key"`
	Call     *string         `json:"call"`
	Arg      *string         `json:"arg"`
	Where    []wire.KeyValue `json:"where"`
	List     *string         `json:"list"`
}

// maxName is the longest profile name, call, arg and where value that
// loads, in bytes, so each comparison is a constant cost.
const maxName = 1024

// ident is a Starlark identifier, the name of a call or an argument.
var ident = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// isName reports whether name is a Starlark identifier of at most maxName
// bytes.
func isName(name string) bool { return ident.MatchString(name) && len(name) <= maxName }

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	s := spec{profiles: r.Profiles, where: r.Where}
	for _, f := range []struct{ to, from *string }{{&s.tool, r.Tool}, {&s.keyText, r.Key}, {&s.call, r.Call}, {&s.arg, r.Arg}, {&s.list, r.List}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	for _, check := range []func(rawSpec) error{s.checkChoice, s.checkTool, s.checkProfiles, s.checkCall, s.checkList} {
		if err := check(r); err != nil {
			return spec{}, err
		}
	}
	if r.Key == nil {
		return s, nil
	}
	var err error
	s.key, err = core.CheckPath(Name, s.keyText)
	return s, err
}

// checkChoice refuses a spec that sets none, or more than one, of key,
// call and list.
func (s *spec) checkChoice(r rawSpec) error {
	set := 0
	for _, p := range []*string{r.Key, r.Call, r.List} {
		if p != nil {
			set++
		}
	}
	if set != 1 {
		return errors.New("devloop: set one of key, the path to read in a skaffold.yaml or a devspace.yaml; call with arg, the argument to read in a Tiltfile; and list")
	}
	return nil
}

// checkTool refuses a tool the kind does not read, and one the rest of
// the spec cannot apply to: a key or profiles for Tilt, a call for the
// YAML tools.
func (s *spec) checkTool(r rawSpec) error {
	switch {
	case r.Tool == nil:
		return nil
	case !slices.Contains(tools, s.tool):
		return fmt.Errorf("devloop: tool %s is not one the kind reads; write one of %s", core.Quote(s.tool), joined(tools))
	case s.tool == tilt && (r.Key != nil || r.Profiles != nil):
		return errors.New("devloop: a Tiltfile has no key path and no profiles; read it with call and arg")
	case s.tool != tilt && r.Call != nil:
		return fmt.Errorf("devloop: call reads a Tiltfile; read a %s file with key", s.tool)
	}
	return nil
}

// checkProfiles refuses profiles with a call, and a profile name that is
// empty, overlong, written twice or starts with -, which Skaffold reads as
// turning a profile off.
func (s *spec) checkProfiles(r rawSpec) error {
	if r.Profiles == nil {
		return nil
	}
	if r.Call != nil {
		return errors.New("devloop: profiles are Skaffold's and DevSpace's; a Tiltfile has none")
	}
	for i, p := range s.profiles {
		switch {
		case p == "" || len(p) > maxName:
			return fmt.Errorf("devloop: profiles[%d] is no profile's name, which is 1 to %d bytes long", i, maxName)
		case strings.HasPrefix(p, "-"):
			return fmt.Errorf("devloop: profiles[%d] is %s; the kind applies the profiles named, and turns none off", i, core.Quote(p))
		case slices.Contains(s.profiles[:i], p):
			return fmt.Errorf("devloop: profiles names %s twice", core.Quote(p))
		}
	}
	return nil
}

// checkCall refuses a call that is no identifier, a call without an arg,
// an arg or where without a call, an arg or a where key that is no
// identifier, a where key twice or one that is the arg, and an overlong
// where value.
func (s *spec) checkCall(r rawSpec) error {
	switch {
	case r.Call == nil && (r.Arg != nil || r.Where != nil):
		return errors.New("devloop: arg and where read a Tiltfile's call; write call too")
	case r.Call == nil:
		return nil
	case !isName(s.call):
		return fmt.Errorf("devloop: call is %s; write the name of the function the Tiltfile calls, such as docker_build", strconv.Quote(s.call))
	case r.Arg == nil:
		return errors.New("devloop: arg is required with call: the argument whose value to read, such as dockerfile")
	case !isName(s.arg):
		return fmt.Errorf("devloop: arg is %s, no argument's name; write one such as dockerfile", strconv.Quote(s.arg))
	}
	if err := s.checkWhere(); err != nil {
		return err
	}
	return s.checkSignature()
}

// checkWhere refuses a where key that is no identifier, is written twice
// or is the arg, and an overlong where value.
func (s *spec) checkWhere() error {
	for i, kv := range s.where {
		switch {
		case !isName(kv.Key):
			return fmt.Errorf("devloop: where key %s is no argument's name", strconv.Quote(kv.Key))
		case kv.Key == s.arg:
			return fmt.Errorf("devloop: where names the arg %s; a call passes an argument once", kv.Key)
		case slices.ContainsFunc(s.where[:i], func(o wire.KeyValue) bool { return o.Key == kv.Key }):
			return fmt.Errorf("devloop: where names %s twice", kv.Key)
		case len(kv.Value) > maxName:
			return fmt.Errorf("devloop: where.%s is %d bytes long, over the limit of %d", kv.Key, len(kv.Value), maxName)
		}
	}
	return nil
}

// checkSignature refuses an arg or a where key that a Tilt function the
// plugin knows does not take, which Tilt refuses when a call passes it.
func (s *spec) checkSignature() error {
	params, known := signatures[s.call]
	if !known {
		return nil
	}
	for _, name := range append([]string{s.arg}, keys(s.where)...) {
		if !slices.Contains(params, name) {
			return fmt.Errorf("devloop: %s takes no argument %s; it takes %s", s.call, name, strings.Join(params, ", "))
		}
	}
	return nil
}

// keys are the keys of kvs, in order.
func keys(kvs []wire.KeyValue) []string {
	out := make([]string, len(kvs))
	for i, kv := range kvs {
		out[i] = kv.Key
	}
	return out
}

// checkList refuses a list the kind does not make, and profiles with
// list: profiles, which lists every profile whatever is applied.
func (s *spec) checkList(r rawSpec) error {
	switch {
	case r.List == nil:
		return nil
	case s.list != listImages && s.list != listProfiles:
		return fmt.Errorf("devloop: list %s is not one the kind makes; write %s or %s", core.Quote(s.list), strconv.Quote(listImages), strconv.Quote(listProfiles))
	case s.list == listProfiles && r.Profiles != nil:
		return errors.New("devloop: list: profiles lists every profile the files define; leave out profiles")
	case s.list == listProfiles && s.tool == tilt:
		return errors.New("devloop: a Tiltfile has no profiles to list")
	}
	return nil
}

// joined is names, quoted and joined for a message.
func joined(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}

// written is the spec as a build reply carries it.
func (s spec) written() json.RawMessage {
	w := map[string]any{}
	for _, f := range []struct{ name, v string }{{"tool", s.tool}, {"key", s.keyText}, {"call", s.call}, {"arg", s.arg}, {"list", s.list}} {
		if f.v != "" {
			w[f.name] = f.v
		}
	}
	if s.profiles != nil {
		w["profiles"] = s.profiles
	}
	if s.where != nil {
		w["where"] = s.where
	}
	out, _ := json.Marshal(w)
	return out
}

// condition is the where of a call as a value's condition: where ref is
// "api", dockerfile is "Dockerfile".
func (s spec) condition() string {
	parts := make([]string, len(s.where))
	for i, kv := range s.where {
		parts[i] = kv.Key + " is " + strconv.Quote(kv.Value)
	}
	return "where " + strings.Join(parts, ", ")
}

// what names what the spec reads, for a message.
func (s spec) what() string {
	switch {
	case s.call != "":
		return "the arg " + s.arg + " of a call of " + s.call
	case s.list != "":
		return "the " + s.list + " to list"
	}
	return "the key " + core.Quote(s.keyText)
}
