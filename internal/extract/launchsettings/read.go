package launchsettings

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// urlsVariable is the variable dotnet run sets from a profile's
// applicationUrl, unless the profile's environmentVariables set it.
const urlsVariable = "ASPNETCORE_URLS"

// fromData reads the profiles of a launchSettings.json, as dotnet run of
// the .NET SDK 10 reads them: a byte order mark skipped, no comment and no
// trailing comma, the profiles member an object of profiles. Each profile
// that sets the variable, in its environmentVariables by the name in this
// case alone, as Linux keeps a process environment, gives the value dotnet
// run starts the application with, at its line and naming the profile;
// ASPNETCORE_URLS comes from applicationUrl when the variables do not set
// it. A profile the extractor names that the file does not hold, or holds
// twice in some case, is an error.
func (e extractor) fromData(data []byte) ([]check.Value, error) {
	ps, err := e.profiles(data)
	if err != nil {
		return nil, err
	}
	if err := e.checkNamed(ps); err != nil {
		return nil, err
	}
	out, err := e.values(ps)
	if err == nil && len(out) == 0 {
		return nil, &check.NoValue{Reason: fmt.Sprintf("%s: no launch profile sets %s; the environment dotnet run starts from may set it, which errata cannot read", e.File, core.Quote(e.variable))}
	}
	return out, err
}

// profiles parses data and returns its profiles member, refused when it is
// no object.
func (e extractor) profiles(data []byte) (*core.Node, error) {
	root, err := e.ParseManifest(data, "JSON", core.JSONFormat, e.json, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.File, err)
	}
	ps := root.Field["profiles"]
	if root.Shape != core.Mapping || ps == nil || ps.Shape != core.Mapping {
		return nil, fmt.Errorf("%s:%d: the profiles member is no object, and dotnet run reads no profile from the file", e.File, root.Line)
	}
	return ps, nil
}

// values are the variable's values in the profiles of ps the extractor
// reads, the one it names or every one, in the file's order.
func (e extractor) values(ps *core.Node) ([]check.Value, error) {
	out := []check.Value{}
	for i, name := range ps.Keys {
		if e.profile != "" && !strings.EqualFold(name, e.profile) {
			continue
		}
		v, ok, err := e.value(ps, name, ps.Vals[i])
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// checkNamed refuses a profile the extractor names that ps does not hold,
// or holds twice in some case, which dotnet run refuses ("several launch
// profiles with case-sensitive names").
func (e extractor) checkNamed(ps *core.Node) error {
	if e.profile == "" {
		return nil
	}
	switch n := twins(ps.Keys, e.profile); {
	case n == 0:
		return fmt.Errorf("%s: no launch profile is named %s", e.File, core.Quote(e.profile))
	case n > 1:
		return fmt.Errorf("%s: two launch profiles are named %s in some case, and dotnet run applies neither", e.File, core.Quote(e.profile))
	}
	return nil
}

// twins is how many of names are name in any case.
func twins(names []string, name string) int {
	n := 0
	for _, k := range names {
		if strings.EqualFold(k, name) {
			n++
		}
	}
	return n
}

// value is the variable's value in the profile name of ps, p, and whether
// the profile sets it. A value dotnet run may not start the application
// with is not literal, naming why: the profile is one dotnet run does not
// apply, or the value holds a %NAME% that dotnet run expands from its own
// environment. A null value, on which
// dotnet run stops, is an error, and so is a profile the extractor names
// that is no object.
func (e extractor) value(ps *core.Node, name string, p *core.Node) (check.Value, bool, error) {
	if p.Shape != core.Mapping {
		if e.profile != "" {
			return check.Value{}, false, fmt.Errorf("%s:%d: the profile %s is no JSON object, and dotnet run cannot apply it", e.File, p.Line, core.Quote(name))
		}
		return check.Value{}, false, nil
	}
	v := set(p, e.variable)
	if v == nil {
		return check.Value{}, false, nil
	}
	if v.Shape == core.Scalar && v.Type == core.TypeNull {
		return check.Value{}, false, fmt.Errorf("%s:%d: the profile %s sets %s to null, and dotnet run stops on it (\"Value cannot be null\")", e.File, v.Line, core.Quote(name), core.Quote(e.variable))
	}
	why := unapplied(ps, name, p)
	if why == "" {
		why = passed(v)
	}
	return check.Value{Text: v.Text, At: check.Location{File: e.File, Line: v.Line}, NotLiteral: why != "", NotLiteralWhy: why,
		Origin: "profile " + core.Quote(name)}, true, nil
}

// set is the node profile p gives the variable name: its
// environmentVariables member of that name, else for ASPNETCORE_URLS a
// non-empty applicationUrl; nil when it gives none.
func set(p *core.Node, name string) *core.Node {
	if vars := p.Field["environmentVariables"]; vars != nil && vars.Shape == core.Mapping {
		if v := vars.Field[name]; v != nil {
			return v
		}
	}
	if u := text(p, "applicationUrl"); name == urlsVariable && u != nil && u.Text != "" {
		return u
	}
	return nil
}

// text is the string member name of p, nil when it holds none or another
// kind of value.
func text(p *core.Node, name string) *core.Node {
	if v := p.Field[name]; v != nil && v.Shape == core.Scalar && v.Type == core.TypeString {
		return v
	}
	return nil
}

// passed is why the value v dotnet run passes on is not the file's: a
// %NAME% in it; "" when it is the file's.
func passed(v *core.Node) string {
	if expands(v.Text) {
		return "dotnet run expands the %NAME% in it from an environment errata does not see"
	}
	return ""
}

// expands reports whether .NET's Environment.ExpandEnvironmentVariables,
// which dotnet run applies to each value, may change s: whether two percent
// signs of s hold a name between them, as %HOME% does and 100% and %% do
// not. What the name holds lies in the environment dotnet run starts from.
func expands(s string) bool {
	prev := -1
	for i := range len(s) {
		if s[i] != '%' {
			continue
		}
		if prev >= 0 && i > prev+1 {
			return true
		}
		prev = i
	}
	return false
}

// memberTypes are the members of a profile dotnet run reads, each with
// what it takes: a string or null, or a boolean.
var memberTypes = []struct {
	name string
	flag bool
}{
	{"commandName", false},
	{"applicationUrl", false},
	{"launchUrl", false},
	{"commandLineArgs", false},
	{"launchBrowser", true},
	{"dotnetRunMessages", true},
}

// unapplied is why dotnet run does not start the application with the
// profile name of ps, p, as it is written, "" when it does: two profiles of
// the name in some case, a member of a type it cannot read, or a
// commandName other than Project. Its commandLineArgs go to the application and leave
// the environment as the profile sets it.
func unapplied(ps *core.Node, name string, p *core.Node) string {
	if twins(ps.Keys, name) > 1 {
		return "two launch profiles are named " + core.Quote(name) + " in some case, and dotnet run applies neither"
	}
	for _, m := range memberTypes {
		if v := p.Field[m.name]; v != nil && !takes(v, m.flag) {
			return "the profile's " + m.name + " is of a type dotnet run cannot read, and it does not apply the profile"
		}
	}
	if why := variablesWhy(p.Field["environmentVariables"]); why != "" {
		return why
	}
	if c := text(p, "commandName"); c == nil || c.Text != "Project" {
		return "dotnet run applies only a profile whose commandName is Project"
	}
	return ""
}

// variablesWhy is why dotnet run does not apply a profile whose
// environmentVariables member is vars, nil for none: it is no object, or a
// variable of it is no string, null among them, on which dotnet run stops.
func variablesWhy(vars *core.Node) string {
	switch {
	case vars == nil:
		return ""
	case vars.Shape != core.Mapping:
		return "the profile's environmentVariables is no object, and dotnet run does not apply the profile"
	}
	for i, v := range vars.Vals {
		if v.Shape != core.Scalar || v.Type != core.TypeString {
			return "the profile's variable " + core.Quote(vars.Keys[i]) + " is no string, and dotnet run does not apply the profile"
		}
	}
	return ""
}

// takes reports whether v is a value of the type a member takes: a boolean
// when flag, else a string or null.
func takes(v *core.Node, flag bool) bool {
	if v.Shape != core.Scalar {
		return false
	}
	if flag {
		return v.Type == core.TypeBool
	}
	return v.Type == core.TypeString || v.Type == core.TypeNull
}
