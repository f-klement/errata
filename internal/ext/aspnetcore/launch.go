package aspnetcore

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// launchName is where dotnet run looks for a project's launch profiles,
// from the project's directory.
const launchName = "Properties/launchSettings.json"

// profile is one launch profile of launchSettings.json as dotnet run
// 10.0.404 reads it (LaunchSettingsManager and ProjectLaunchSettingsModel):
// its name and line, its commandName, its environment variables in the
// file's order, a name written twice kept once with its last value, as
// the deserializer keeps it, and its applicationUrl and commandLineArgs;
// broken is why dotnet run cannot apply it, "" when it can.
type profile struct {
	name        string
	line        int
	commandName *string
	vars        []variable
	url         *located
	args        *located
	broken      string
}

// variable is one environment variable a profile sets, at the line of its
// name.
type variable struct {
	name, value string
	line        int
}

// located is a string a profile sets, at the line of its name.
type located struct {
	text string
	line int
}

// readProfiles reads f, a launchSettings.json, into its profiles, in the
// file's order. A file dotnet run cannot read, or whose profiles member is
// no object, is refused, with the message of dotnet run's own refusal; a
// profile that is no object, one that holds a comment between its braces,
// or one a member of which has a type the deserializer refuses, is kept
// with why in broken.
func readProfiles(f wire.File) ([]profile, error) {
	root, err := parseLaunch(f.Data)
	if err != nil {
		return nil, fileErr(f.Path, err)
	}
	ps := last(root, "profiles")
	if root.kind != kindObject || ps == nil || ps.value.kind != kindObject {
		return nil, fmt.Errorf("%s:%d: the profiles member is no object, and dotnet run reads no profile (\"The 'profiles' property of the launch settings document is not a JSON object\")", f.Path, root.line)
	}
	out := make([]profile, 0, len(ps.value.members))
	for _, m := range ps.value.members {
		out = append(out, readProfile(m))
	}
	return out, nil
}

// fileErr is err, a refusal of the JSON reader, as a message naming file.
func fileErr(file string, err error) error {
	if le := (*lineError)(nil); errors.As(err, &le) {
		return fmt.Errorf("%s:%d: %s", file, le.line, le.msg)
	}
	return fmt.Errorf("%s: %w", file, err)
}

// last is the last member of object n named name, in this case alone, as
// JsonElement.TryGetProperty finds it; nil when there is none.
func last(n *node, name string) *member {
	if n.kind != kindObject {
		return nil
	}
	for i := len(n.members) - 1; i >= 0; i-- {
		if n.members[i].name == name {
			return &n.members[i]
		}
	}
	return nil
}

// readProfile reads one member of profiles.
func readProfile(m member) profile {
	p := profile{name: m.name, line: m.line}
	if m.value.kind != kindObject {
		p.broken = "the profile is no JSON object (\"A profile with the specified name isn't a valid JSON object\")"
		return p
	}
	if m.value.commented {
		// dotnet run reads each profile again from its own text with
		// comments disallowed, and starts the application without a
		// profile that holds one.
		p.broken = "the profile holds a comment, which dotnet run refuses inside a profile (\"could not be applied\")"
		return p
	}
	if p.broken = checkTypes(m.value); p.broken != "" {
		return p
	}
	if c := text(m.value, "commandName"); c != nil {
		p.commandName = &c.text
	}
	p.url, p.args = text(m.value, "applicationUrl"), text(m.value, "commandLineArgs")
	p.vars, p.broken = variables(last(m.value, "environmentVariables"))
	return p
}

// memberTypes are the members of a profile ProjectLaunchSettingsModel
// reads, each with the kinds of value it takes: a string or null, or a
// boolean.
var memberTypes = []struct {
	name, want string
	takes      []kind
}{
	{"commandName", "a string", []kind{kindString, kindNull}},
	{"applicationUrl", "a string", []kind{kindString, kindNull}},
	{"launchUrl", "a string", []kind{kindString, kindNull}},
	{"commandLineArgs", "a string", []kind{kindString, kindNull}},
	{"launchBrowser", "true or false", []kind{kindTrue, kindFalse}},
	{"dotnetRunMessages", "true or false", []kind{kindTrue, kindFalse}},
}

// checkTypes is why dotnet run cannot apply the profile obj, a member of
// which holds a kind of value the deserializer refuses there; "" when
// none does.
func checkTypes(obj *node) string {
	for _, t := range memberTypes {
		if c := last(obj, t.name); c != nil && !slices.Contains(t.takes, c.value.kind) {
			return typeErr(c, t.want)
		}
	}
	return ""
}

// typeErr is why dotnet run cannot apply a profile whose member c is not of
// the type want.
func typeErr(c *member, want string) string {
	return fmt.Sprintf("line %d: %s is %s, and dotnet run reads %s there (\"The JSON value could not be converted\")", c.line, c.name, kindName(c.value.kind), want)
}

// text is the string member name of n sets, nil when it sets none or null.
func text(n *node, name string) *located {
	c := last(n, name)
	if c == nil || c.value.kind != kindString {
		return nil
	}
	return &located{text: c.value.text, line: c.line}
}

// variables reads environmentVariables, m, nil when the profile sets none:
// an object of strings, each name kept once with its last value. A value
// that is no string is why dotnet run cannot apply the profile; a null it
// crashes on ("Value cannot be null"), and so does the plugin refuse it.
func variables(m *member) ([]variable, string) {
	if m == nil {
		return nil, ""
	}
	if m.value.kind != kindObject {
		return nil, typeErr(m, "an object of strings")
	}
	var out []variable
	at := map[string]int{}
	for _, v := range m.value.members {
		if v.value.kind != kindString {
			return nil, typeErr(&v, "a string")
		}
		if i, ok := at[v.name]; ok {
			out[i].value, out[i].line = v.value.text, v.line
			continue
		}
		at[v.name] = len(out)
		out = append(out, variable{name: v.name, value: v.value.text, line: v.line})
	}
	return out, ""
}

// choose is the profile named name, as dotnet run --launch-profile applies
// it (find), refused too when dotnet run cannot apply it or start it, since
// dotnet run then starts the application without it and says so.
func choose(file string, ps []profile, name string) (profile, error) {
	p, err := find(file, ps, name)
	if err != nil {
		return profile{}, err
	}
	switch {
	case p.broken != "":
		return profile{}, fmt.Errorf("%s:%d: dotnet run cannot apply the profile %s and starts the application without it: %s", file, p.line, strconv.Quote(p.name), p.broken)
	case p.commandName == nil:
		return profile{}, fmt.Errorf("%s:%d: the profile %s has no commandName, and dotnet run applies only a profile whose commandName is Project", file, p.line, strconv.Quote(p.name))
	case *p.commandName != "Project":
		return profile{}, fmt.Errorf("%s:%d: the profile %s has commandName %s, and dotnet run applies only a profile whose commandName is Project", file, p.line, strconv.Quote(p.name), strconv.Quote(*p.commandName))
	}
	return p, nil
}

// expands reports whether .NET's Environment.ExpandEnvironmentVariables,
// which dotnet run applies to each value, may change v: whether two
// percent signs in a row of v's hold a name between them, as %HOME% does
// and 100% and %% do not. What the name holds lies in the environment
// dotnet run starts from, which errata does not see.
func expands(v string) bool {
	prev := -1
	for i := range len(v) {
		if v[i] != '%' {
			continue
		}
		if prev >= 0 && i > prev+1 {
			return true
		}
		prev = i
	}
	return false
}

// urlsVariable is the variable dotnet run sets from a profile's
// applicationUrl, unless the profile sets it itself.
const urlsVariable = "ASPNETCORE_URLS"

// environment is the process environment dotnet run starts the application
// with, of what the profile sets: its variables, and ASPNETCORE_URLS from
// its applicationUrl when it sets one and its variables do not. The rest
// of the environment is the shell's, which errata does not see.
func (p profile) environment() []variable {
	out := append([]variable(nil), p.vars...)
	if p.url == nil || p.url.text == "" {
		return out
	}
	for _, v := range out {
		if v.name == urlsVariable {
			return out
		}
	}
	return append(out, variable{name: urlsVariable, value: p.url.text, line: p.url.line})
}

// The prefixes of the variables EnvironmentVariablesConfigurationProvider
// reads as a connection string, each with the provider name it sets
// beside it, "" for none: the constants and the calls of
// HandleMatchedConnectionStringPrefix in Load, in Load's order, of
// src/libraries/Microsoft.Extensions.Configuration.EnvironmentVariables/src/EnvironmentVariablesConfigurationProvider.cs
// in dotnet/runtime's release/10.0, and measured on 10.0.15.
var connPrefixes = []struct{ prefix, provider string }{
	{"MYSQLCONNSTR_", "MySql.Data.MySqlClient"},
	{"SQLAZURECONNSTR_", "System.Data.SqlClient"},
	{"SQLCONNSTR_", "System.Data.SqlClient"},
	{"POSTGRESQLCONNSTR_", "Npgsql"},
	{"APIHUBCONNSTR_", ""},
	{"DOCDBCONNSTR_", ""},
	{"EVENTHUBCONNSTR_", ""},
	{"NOTIFICATIONHUBCONNSTR_", ""},
	{"REDISCACHECONNSTR_", ""},
	{"SERVICEBUSCONNSTR_", ""},
	{"CUSTOMCONNSTR_", ""},
}

// envLayer is the configuration AddEnvironmentVariables(prefix), prefix in
// upper case ASCII, reads from
// vars, as EnvironmentVariablesConfigurationProvider 10.0 reads it: each
// name with each __ written as :, kept when it starts with the prefix in
// any case and then without it; a name that starts with a connection
// string's prefix as ConnectionStrings:<rest>, with <rest>_ProviderName
// beside it. Two names the provider reads as one key in any case are set
// in the order the environment lists them, which no file says, so such a
// key is not literal. A value ExpandEnvironmentVariables may change is not
// literal either.
func envLayer(file, prefix string, vars []variable) []setting {
	var out []setting
	at := map[string]int{}
	add := func(key, value string, line int, why string) {
		if len(key) < len(prefix) || fold(key[:len(prefix)]) != prefix {
			return
		}
		key = key[len(prefix):]
		s := setting{key: key, value: &value, file: file, line: line, why: why}
		if i, ok := at[fold(key)]; ok {
			s.why = "two environment variables set " + strconv.Quote(key) + " in some case, and the provider takes them in the order the environment lists them"
			out[i] = s
			return
		}
		at[fold(key)] = len(out)
		out = append(out, s)
	}
	for _, v := range vars {
		why := ""
		if expands(v.value) {
			why = "dotnet run expands the %NAME% in its value from an environment errata does not see"
		}
		cp, ok := connPrefix(v.name)
		if !ok {
			add(normalize(v.name), v.value, v.line, why)
			continue
		}
		key := "ConnectionStrings:" + normalize(v.name[len(cp.prefix):])
		add(key, v.value, v.line, why)
		if cp.provider != "" {
			add(key+"_ProviderName", cp.provider, v.line, "")
		}
	}
	return out
}

// normalize is a variable's name as the provider reads it: each __ a :.
func normalize(name string) string { return strings.ReplaceAll(name, "__", ":") }

// connPrefix is the connection string's prefix name starts with in any
// case, the first of connPrefixes.
func connPrefix(name string) (struct{ prefix, provider string }, bool) {
	for _, c := range connPrefixes {
		if len(name) >= len(c.prefix) && fold(name[:len(c.prefix)]) == c.prefix {
			return c, true
		}
	}
	return struct{ prefix, provider string }{}, false
}
