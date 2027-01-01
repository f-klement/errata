package aspnetcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// production is the environment ASP.NET Core runs in when nothing names
// one (Environments.Production).
const production = "Production"

// The selections of launch: what a launch profile says the application
// listens on, and the variables it sets.
const (
	launchURLs      = "urls"
	launchPorts     = "ports"
	launchVariables = "variables"
)

// spec is one entry of the aspnetcore kind. It reads the configuration
// WebApplication.CreateBuilder builds from appsettings.json, in
// environment, or in the environment and with the variables profile
// starts the application with; of it the keys at key, at path, every key,
// or the parts of a connection string. Or, with launch, it reads what the
// launch profiles of a launchSettings.json say.
type spec struct {
	environment string
	profile     *string
	key         *string
	path        []pathstep.Step
	pathText    *string
	connection  *string
	part        *string
	launch      *string
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Environment *string `json:"environment,omitempty"`
	Profile     *string `json:"profile,omitempty"`
	Key         *string `json:"key,omitempty"`
	Path        *string `json:"path,omitempty"`
	Connection  *string `json:"connection_string,omitempty"`
	Part        *string `json:"part,omitempty"`
	Launch      *string `json:"launch,omitempty"`
}

// grammar is the grammar of path: names of ASCII letters, digits, _ and -
// after dots, any other name in quotes, and an array's index in brackets,
// so Logging.LogLevel.Default is the key Logging:LogLevel:Default and
// Hosts[0] the key Hosts:0.
var grammar = pathstep.Grammar{Noun: "path", Empty: "path is empty; write a path such as Logging.LogLevel.Default", Example: "Kestrel:Endpoints", Name: pathstep.Word}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if err := r.check(); err != nil {
		return spec{}, err
	}
	s := spec{environment: production, profile: r.Profile, key: r.Key, pathText: r.Path, connection: r.Connection, part: r.Part, launch: r.Launch}
	if r.Environment != nil {
		s.environment = *r.Environment
	}
	if r.Path != nil {
		var err error
		if s.path, err = grammar.Parse(*r.Path); err != nil {
			return spec{}, err
		}
	}
	return s, nil
}

// check refuses members that do not go together, and values no
// configuration can hold.
func (r rawSpec) check() error {
	if err := r.checkLaunch(); err != nil {
		return err
	}
	if err := r.checkPairs(); err != nil {
		return err
	}
	for _, c := range []struct {
		name string
		v    *string
	}{{"environment", r.Environment}, {"profile", r.Profile}, {"key", r.Key}, {"connection_string", r.Connection}, {"part", r.Part}} {
		if err := checkText(c.name, c.v); err != nil {
			return err
		}
	}
	if r.Environment != nil && strings.ContainsAny(*r.Environment, `/\*{}?[],`) {
		return fmt.Errorf("environment %s holds a / or a character a search reads as a pattern, and no appsettings file is named with one", strconv.Quote(*r.Environment))
	}
	return nil
}

// checkLaunch refuses a launch beside the members that read the
// configuration, and a launch that selects nothing the kind reads.
func (r rawSpec) checkLaunch() error {
	switch {
	case r.Launch == nil:
		return nil
	case anySet(r.Environment, r.Key, r.Path, r.Connection, r.Part):
		return errors.New("launch reads a launch profile, and takes profile alone beside it; leave out environment, key, path, connection_string and part")
	case !slices.Contains([]string{launchURLs, launchPorts, launchVariables}, *r.Launch):
		return fmt.Errorf("launch is %s; write urls, ports or variables", strconv.Quote(*r.Launch))
	}
	return nil
}

// checkPairs refuses two members of which an entry sets one, and part
// without the connection string it names a part of.
func (r rawSpec) checkPairs() error {
	switch {
	case anySet(r.Environment) && anySet(r.Profile):
		return errors.New("set one of environment and profile: a launch profile names its environment with ASPNETCORE_ENVIRONMENT or DOTNET_ENVIRONMENT")
	case anySet(r.Key) && anySet(r.Path):
		return errors.New("set one of key and path: key: Logging:LogLevel:Default and path: Logging.LogLevel.Default name the same key")
	case anySet(r.Connection) && anySet(r.Key, r.Path):
		return errors.New("connection_string names a key of its own, ConnectionStrings:<name>; leave out key and path")
	case anySet(r.Part) && !anySet(r.Connection):
		return errors.New("part names a part of a connection string; set connection_string too")
	}
	return nil
}

// anySet reports whether any of vs is set.
func anySet(vs ...*string) bool {
	return slices.ContainsFunc(vs, func(v *string) bool { return v != nil })
}

// checkText refuses v, the member name, when it is empty or holds a
// control character or a byte that is not UTF-8.
func checkText(name string, v *string) error {
	switch {
	case v == nil:
		return nil
	case *v == "":
		return fmt.Errorf("%s is empty", name)
	case strings.ContainsFunc(*v, unicode.IsControl) || strings.ContainsRune(*v, '�'):
		return fmt.Errorf("%s %s holds a control character or a byte that is not UTF-8", name, strconv.QuoteToASCII(*v))
	}
	return nil
}

// written is the spec with every default written out, as a build reply
// carries it: the environment, Production when nothing names one, unless
// a profile names it or launch reads a profile.
func (s spec) written() json.RawMessage {
	r := rawSpec{Profile: s.profile, Key: s.key, Path: s.pathText, Connection: s.connection, Part: s.part, Launch: s.launch}
	if s.profile == nil && s.launch == nil {
		r.Environment = &s.environment
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings always marshal
	return out
}

// label is the kind as a message names it.
func (s spec) label() string {
	switch {
	case s.launch != nil && s.profile != nil:
		return Name + ", launch profile " + *s.profile
	case s.launch != nil:
		return Name + ", launch profiles"
	case s.profile != nil:
		return Name + ", profile " + *s.profile
	}
	return Name + ", environment " + s.environment
}
