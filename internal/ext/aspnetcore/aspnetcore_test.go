package aspnetcore

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// specOf is a spec as a config writes it, from pairs of a member and its
// value.
func specOf(kv ...string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// cells are the values of an extract reply, each as
// file:line key=text, with "not literal" and the condition after it, or
// the reply's error or no_value as error: and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + " " + *v.Key + "=" + *v.Text
		if v.NotLiteral {
			c += " not literal"
		}
		if v.Condition != nil {
			c += " [" + *v.Condition + "]"
		}
		out = append(out, c)
	}
	return out
}

// sameCells fails the test unless got is want.
func sameCells(t *testing.T, got wire.ExtractReply, want ...string) {
	t.Helper()
	if g := cells(got); !slices.Equal(g, want) {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

// refused fails the test unless got is an error holding each of parts.
func refused(t *testing.T, got wire.ExtractReply, parts ...string) {
	t.Helper()
	if got.Error == nil {
		t.Fatalf("got %q, want an error", cells(got))
	}
	for _, p := range parts {
		if !strings.Contains(*got.Error, p) {
			t.Fatalf("the error %q does not say %q", *got.Error, p)
		}
	}
}

const prod = "environment Production, unless the environment or the command line sets the key"

// describe offers protocol 3, names the kind and its fields in order, and
// each entry's searches: the environment's file, by its own bytes; with a
// profile the launch settings and every appsettings file; with launch
// none. Planted breaks: the profile's search folding its pattern; the
// profile's search leaving out the appsettings pattern.
func TestDescribeNamesTheFilesTheApplicationReads(t *testing.T) {
	d := ext.Describe(t)
	if d.Name != Name || d.Protocol != wire.Protocol3 {
		t.Fatalf("describe is %+v", d)
	}
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
	}
	if want := []string{"environment", "profile", "key", "path", "connection_string", "part", "launch"}; !slices.Equal(names, want) {
		t.Fatalf("fields %q, want %q", names, want)
	}
	for _, c := range []struct {
		spec string
		want []wire.Search
	}{
		{specOf(), []wire.Search{{Names: []string{"appsettings.Production.json"}}}},
		{specOf("environment", "Staging"), []wire.Search{{Names: []string{"appsettings.Staging.json"}}}},
		{specOf("profile", "https"), []wire.Search{{Names: []string{"Properties/launchSettings.json"}, Patterns: []string{"appsettings.*.json"}}}},
		{specOf("launch", "urls"), nil},
	} {
		b := ext.Build(t, c.spec)
		if b.Error != nil || b.Description == nil {
			t.Fatalf("%s: %+v", c.spec, b)
		}
		got := b.Description.Searches
		if len(got) != len(c.want) || len(got) == 1 && (!slices.Equal(got[0].Names, c.want[0].Names) || !slices.Equal(got[0].Patterns, c.want[0].Patterns) || got[0].Fold) {
			t.Fatalf("%s: searches %+v, want %+v", c.spec, got, c.want)
		}
		if !b.Description.NotLiteral {
			t.Fatalf("%s: the description says no value is ever not literal", c.spec)
		}
	}
}

// A build writes the environment out unless a profile or launch names it,
// and labels the entry by what it reads. Planted break: written leaving
// the default environment out.
func TestBuildWritesTheEnvironment(t *testing.T) {
	for _, c := range []struct{ spec, written, label string }{
		{specOf("key", "a"), `{"environment":"Production","key":"a"}`, "aspnetcore, environment Production"},
		{specOf("environment", "Dev", "path", "a.b"), `{"environment":"Dev","path":"a.b"}`, "aspnetcore, environment Dev"},
		{specOf("profile", "p"), `{"profile":"p"}`, "aspnetcore, profile p"},
		{specOf("launch", "ports"), `{"launch":"ports"}`, "aspnetcore, launch profiles"},
		{specOf("launch", "ports", "profile", "p"), `{"profile":"p","launch":"ports"}`, "aspnetcore, launch profile p"},
		{specOf("connection_string", "Db", "part", "host"), `{"environment":"Production","connection_string":"Db","part":"host"}`, "aspnetcore, environment Production"},
	} {
		b := ext.Build(t, c.spec)
		if b.Error != nil || string(b.Spec) != c.written || b.Description.Label != c.label {
			t.Fatalf("%s: %+v, want %s labelled %q", c.spec, b, c.written, c.label)
		}
	}
}

// A spec of members that do not go together, or of a value no
// configuration holds, does not load, and the message says what to write.
// Planted breaks: each case of checkLaunch and checkPairs dropped in turn;
// checkText passing an empty value.
func TestSpecRefusesWhatDoesNotGoTogether(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{specOf("launch", "urls", "environment", "a"), "leave out environment, key"},
		{specOf("launch", "urls", "key", "a"), "leave out environment, key"},
		{specOf("launch", "urls", "path", "a"), "leave out environment, key"},
		{specOf("launch", "urls", "connection_string", "a"), "leave out environment, key"},
		{specOf("launch", "urls", "part", "a"), "leave out environment, key"},
		{specOf("launch", "hosts"), `launch is "hosts"; write urls, ports or variables`},
		{specOf("environment", "a", "profile", "p"), "set one of environment and profile"},
		{specOf("key", "a", "path", "a"), "set one of key and path"},
		{specOf("connection_string", "a", "key", "b"), "leave out key and path"},
		{specOf("connection_string", "a", "path", "b"), "leave out key and path"},
		{specOf("part", "host"), "set connection_string too"},
		{specOf("key", ""), "key is empty"},
		{specOf("profile", ""), "profile is empty"},
		{specOf("environment", "a\tb"), "holds a control character"},
		{specOf("connection_string", "a\ufffd"), "holds a control character"},
		{specOf("part", "", "connection_string", "a"), "part is empty"},
		{specOf("environment", "a/b"), "holds a / or a character"},
		{specOf("environment", "a*"), "holds a / or a character"},
		{specOf("path", "a..b"), "path"},
		{`{"profile":1}`, "profile"},
	} {
		if got := ext.Refusal(t, c.spec); !strings.Contains(got, c.want) {
			t.Fatalf("%s: refused with %q, want %q", c.spec, got, c.want)
		}
	}
}

// app is the content root's appsettings.json of the tests.
const app = `{
  // the defaults
  "Logging": {
    "LogLevel": {"Default": "Information", "Microsoft": "Warning"}
  },
  "Hosts": ["a", "b"],
  "ConnectionStrings": {
    "Db": "Server=tcp:db.local,1433;Database=app;User Id=sa",
    "Pg": "Host=pg:5432;Database=x",
    "Bad": "Server='a",
    "Null": null
  },
}
`

// The configuration lays the environment's file over appsettings.json,
// key by key, in any case; key, path and nothing select as .NET's keys do,
// each value at its line with the environment in its condition. Planted
// breaks: merge taking the first layer; selects comparing in this case
// alone; stepTakes taking any index.
func TestKeysSelectAsTheConfigurationNamesThem(t *testing.T) {
	staging := accepttest.File("appsettings.Staging.json", `{"logging": {"loglevel": {"default": "Debug"}}, "Hosts": ["c"]}`)
	files := []wire.File{accepttest.File("appsettings.json", app), staging}
	st := "environment Staging, unless the environment or the command line sets the key"
	sameCells(t, ext.Extract(t, specOf("environment", "Staging", "key", "LOGGING:LogLevel"), files...),
		"appsettings.Staging.json:1 logging:loglevel:default=Debug ["+st+"]",
		"appsettings.json:4 Logging:LogLevel:Microsoft=Warning ["+st+"]")
	sameCells(t, ext.Extract(t, specOf("environment", "Staging", "path", "hosts[1]"), files...),
		"appsettings.json:6 Hosts:1=b ["+st+"]")
	sameCells(t, ext.Extract(t, specOf("environment", "Staging", "path", "Hosts"), files...),
		"appsettings.Staging.json:1 Hosts:0=c ["+st+"]", "appsettings.json:6 Hosts:1=b ["+st+"]")
	sameCells(t, ext.Extract(t, specOf("key", "Logging:Log"), files...),
		"no value: the configuration of appsettings.json sets no key \"Logging:Log\" with a value; the environment or the command line may set one")
	sameCells(t, ext.Extract(t, specOf("path", "Hosts[2]"), files...),
		"no value: the configuration of appsettings.json sets no key at \"Hosts[2]\" with a value; the environment or the command line may set one")
	sameCells(t, ext.Extract(t, specOf("path", "Logging.LogLevel.Default.x"), files...),
		"no value: the configuration of appsettings.json sets no key at \"Logging.LogLevel.Default.x\" with a value; the environment or the command line may set one")
	sameCells(t, ext.Extract(t, specOf("environment", "Development", "key", "Hosts:0"), files...),
		"appsettings.json:6 Hosts:0=a [environment Development, unless user secrets, the environment or the command line set the key]")
	sameCells(t, ext.Extract(t, specOf("environment", "Production"), accepttest.File("appsettings.json", `{"a": null}`)),
		"no value: the configuration of appsettings.json sets no key with a value")
}

// The entry names the content root's appsettings.json, and a file of
// another name is refused, as is one ASP.NET Core refuses, naming its line.
// Planted breaks: read passing over the entry's name; build passing over
// an environment file that does not parse.
func TestFilesASPNETCoreRefusesAreRefused(t *testing.T) {
	refused(t, ext.Extract(t, specOf(), accepttest.File("config.json", "{}")), "config.json: the entry's file is no appsettings.json")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", "{\n\"a\": 1,\n\"A\": 2}")), "appsettings.json:3: the key \"A\" is set twice")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", "{}"), accepttest.File("appsettings.Production.json", "[]")), "appsettings.Production.json:1: ")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", "\xff{}")), "appsettings.json:1: the file is not UTF-8")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", "\xff\xfe{}")), "appsettings.json: the file starts with a byte order mark of UTF-16")
	refused(t, ext.Extract(t, specOf("launch", "urls"), accepttest.File("app.json", "{}")), "app.json: launch reads a launchSettings.json")
}

// A connection string reads in parts, as DbConnectionStringBuilder splits
// it: the named parts, or one part, a host's port and instance split off,
// in any case. Planted breaks: hostPort leaving tcp: on; choosePart
// comparing in this case alone; connection reading a refused string.
func TestConnectionStringsReadInParts(t *testing.T) {
	f := accepttest.File("appsettings.json", app)
	cs := "connection string db, " + prod
	sameCells(t, ext.Extract(t, specOf("connection_string", "db"), f),
		"appsettings.json:8 host=db.local ["+cs+"]", "appsettings.json:8 port=1433 ["+cs+"]",
		"appsettings.json:8 database=app ["+cs+"]", "appsettings.json:8 user=sa ["+cs+"]")
	sameCells(t, ext.Extract(t, specOf("connection_string", "Pg", "part", "PORT"), f),
		"appsettings.json:9 port=5432 [connection string Pg, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("connection_string", "Db", "part", "user id"), f),
		"appsettings.json:8 user id=sa [connection string Db, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("connection_string", "Db", "part", "timeout"), f),
		"no value: the connection string Db of the configuration of appsettings.json holds no part timeout")
	sameCells(t, ext.Extract(t, specOf("connection_string", "Null"), f),
		"no value: the configuration of appsettings.json sets no connection string Null with a value; the environment or the command line may set one")
	refused(t, ext.Extract(t, specOf("connection_string", "Bad"), f), "appsettings.json:10: the connection string Bad: the connection string does not parse")
}

// A host splits as SqlClient and Npgsql write one.
func TestHostPortSplitsAsTheProvidersWriteIt(t *testing.T) {
	for _, c := range []struct{ in, host, port string }{
		{"db", "db", ""},
		{"tcp:db,1433", "db", "1433"},
		{"TCP:db", "db", ""},
		{`db\SQLEXPRESS,1500`, "db", "1500"},
		{`db\SQLEXPRESS`, "db", ""},
		{"a,b", "a,b", ""},
		{"[::1]:5432", "::1", "5432"},
		{"[::1]", "[::1]", ""},
		{"[::1]:x", "[::1]:x", ""},
		{"pg:5432", "pg", "5432"},
		{"pg:x", "pg:x", ""},
		{"::1", "::1", ""},
		{`\x`, `\x`, ""},
	} {
		if h, p := hostPort(c.in); h != c.host || p != c.port {
			t.Fatalf("hostPort(%q) = %q, %q, want %q, %q", c.in, h, p, c.host, c.port)
		}
	}
}

// launch is the Properties/launchSettings.json of the tests.
const launch = `{
  "profiles": {
    "http": {
      "commandName": "Project",
      "applicationUrl": "http://localhost:5000;;http://[::1]",
      "environmentVariables": {
        "ASPNETCORE_ENVIRONMENT": "Development",
        "DOTNET_Logging__LogLevel__Default": "Trace",
        "Home": "%HOME%/x",
        "SQLCONNSTR_Db": "Server=dev"
      }
    },
    "https": {
      "commandName": "Project",
      "applicationUrl": "https://localhost:7001",
      "environmentVariables": {"ASPNETCORE_URLS": "https://*:7002;http://h"}
    },
    "IIS": {"commandName": "IISExpress"}
  }
}
`

// launch reads each profile's URLs, ports and variables, the variable over
// applicationUrl, a %NAME% not literal, each in its profile's condition.
// Planted break: urls taking applicationUrl over the variable.
func TestLaunchReadsWhatEachProfileSets(t *testing.T) {
	f := accepttest.File("Properties/launchSettings.json", launch)
	const lf = "Properties/launchSettings.json"
	sameCells(t, ext.Extract(t, specOf("launch", "urls"), f),
		lf+":5 url=http://localhost:5000 [profile http]", lf+":5 url=http://[::1] [profile http]",
		lf+":16 url=https://*:7002 [profile https]", lf+":16 url=http://h [profile https]")
	sameCells(t, ext.Extract(t, specOf("launch", "ports", "profile", "HTTPS"), f),
		lf+":16 port=7002 [profile https]", lf+":16 port=80 [profile https]")
	sameCells(t, ext.Extract(t, specOf("launch", "ports", "profile", "http"), f),
		lf+":5 port=5000 [profile http]", lf+":5 port=80 [profile http]")
	sameCells(t, ext.Extract(t, specOf("launch", "variables", "profile", "http"), f),
		lf+":7 ASPNETCORE_ENVIRONMENT=Development [profile http]", lf+":8 DOTNET_Logging__LogLevel__Default=Trace [profile http]",
		lf+":9 Home=%HOME%/x not literal [profile http]", lf+":10 SQLCONNSTR_Db=Server=dev [profile http]")
	sameCells(t, ext.Extract(t, specOf("launch", "variables", "profile", "IIS"), f),
		"no value: no launch profile of Properties/launchSettings.json sets an environment variable")
	refused(t, ext.Extract(t, specOf("launch", "urls", "profile", "x"), f), "holds no launch profile \"x\"")
}

// A URL Kestrel binds gives its port. Planted break: urlPort giving 80
// for https.
func TestURLPortIsThePortKestrelBinds(t *testing.T) {
	for _, c := range []struct{ in, port, err string }{
		{"http://a:1", "1", ""},
		{"HTTPS://a", "443", ""},
		{"http://a/p:9", "80", ""},
		{"http://[::1]:8080", "8080", ""},
		{"http://a:123456", "", "no port Kestrel reads"},
		{"http://a:", "", "no port Kestrel reads"},
		{"ftp://a", "", "its scheme has none"},
		{"localhost:5000", "", "has no scheme"},
	} {
		p, err := urlPort(c.in)
		if p != c.port || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Fatalf("urlPort(%q) = %q, %v, want %q, %q", c.in, p, err, c.port, c.err)
		}
	}
}

// A profile lays its variables in ASP.NET Core's order: the DOTNET_ ones
// below the files, every one by its whole name over them, its
// environment's file read, a connection string's prefix read as .NET
// reads it, a %NAME% not literal, each value at its line with the profile
// in its condition. Planted breaks: envLayer keeping the prefix;
// profileRun laying the whole-name layer below the files.
func TestAProfileLaysItsVariablesInOrder(t *testing.T) {
	files := []wire.File{
		accepttest.File("appsettings.json", `{"Logging": {"LogLevel": {"Default": "Information"}}, "Home": "h", "ConnectionStrings": {"Db": "Server=prod"}}`),
		accepttest.File("appsettings.Development.json", `{"Logging": {"LogLevel": {"Default": "Debug"}}}`),
		accepttest.File("Properties/launchSettings.json", launch),
	}
	const lf = "Properties/launchSettings.json"
	dev := "profile http, environment Development, unless user secrets, the environment or the command line set the key"
	sameCells(t, ext.Extract(t, specOf("profile", "http", "key", "Logging"), files...),
		"appsettings.Development.json:1 Logging:LogLevel:Default=Debug ["+dev+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "http", "key", "Home"), files...),
		lf+":9 Home=%HOME%/x not literal ["+dev+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "http", "key", "ConnectionStrings"), files...),
		lf+":10 ConnectionStrings:Db=Server=dev ["+dev+"]",
		lf+":10 ConnectionStrings:Db_ProviderName=System.Data.SqlClient ["+dev+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "http", "key", "DOTNET_Logging"), files...),
		lf+":8 DOTNET_Logging:LogLevel:Default=Trace ["+dev+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "https", "key", "URLS"), files...),
		lf+":16 URLS=https://*:7002;http://h [profile https, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "http", "key", "urls"), files...),
		lf+":5 URLS=http://localhost:5000;;http://[::1] ["+dev+"]")
	refused(t, ext.Extract(t, specOf("profile", "IIS"), files...), `the profile "IIS" has commandName "IISExpress"`)
	refused(t, ext.Extract(t, specOf("profile", "http"), files[0]), "Properties/launchSettings.json is not in the repository")
}

// profiled is the files of a content root whose launch profile p is body.
func profiled(body string) []wire.File {
	return []wire.File{
		accepttest.File("appsettings.json", `{"a": "1"}`),
		accepttest.File("Properties/launchSettings.json", `{"profiles": {"p": `+body+`}}`),
	}
}

// A profile dotnet run would not apply, or one whose environment or
// arguments errata cannot read, is refused, naming its line; arguments
// that may set only keys make every value not literal; two variables of
// one key in some case are not literal. Planted breaks: argsWhy passing a
// --environment; choose passing a broken profile; environmentOf reading
// an expanded environment.
func TestAProfileErrataCannotReadIsRefused(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`1`, "the profile is no JSON object"},
		{`{"commandName": 1}`, "commandName is a number, and dotnet run reads a string there"},
		{`{"commandName": "Project", "launchBrowser": "yes"}`, "launchBrowser is a string, and dotnet run reads true or false there"},
		{`{"commandName": "Project", "environmentVariables": []}`, "environmentVariables is an array"},
		{`{"commandName": "Project", "environmentVariables": {"a": 1}}`, "a is a number"},
		{`{}`, "has no commandName"},
		{`{"commandName": "Project", "commandLineArgs": "--environment X"}`, "commandLineArgs may set environment"},
		{`{"commandName": "Project", "commandLineArgs": "--contentRoot=/x"}`, "may set contentroot"},
		{`{"commandName": "Project", "environmentVariables": {"DOTNET_ENVIRONMENT": "%E%"}}`, "the profile's environment is not one errata can read"},
		{`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "a/b"}}`, "holds a /"},
	} {
		refused(t, ext.Extract(t, specOf("profile", "p"), profiled(c.body)...), c.want)
	}
	const lf = "Properties/launchSettings.json"
	sameCells(t, ext.Extract(t, specOf("profile", "P"), profiled(`{"commandName": "Project", "commandLineArgs": "--a=2"}`)...),
		"appsettings.json:1 a=1 not literal [profile p, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "p"), profiled(`{"commandName": "Project", "commandLineArgs": "  "}`)...),
		"appsettings.json:1 a=1 [profile p, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "b"), profiled(`{"commandName": "Project", "environmentVariables": {"b": "1", "B": "2", "b": "3"}}`)...),
		lf+":1 B=2 not literal [profile p, "+prod+"]")
	sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "a"), profiled(`{"commandName": "Project", "environmentVariables": {"DOTNET_ENVIRONMENT": "Staging", "ASPNETCORE_ENVIRONMENT": "Development"}}`)...),
		"appsettings.json:1 a=1 [profile p, environment Staging, unless the environment or the command line sets the key]")
	sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "a"), profiled(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": ""}}`)...),
		`appsettings.json:1 a=1 [profile p, environment "", unless the environment or the command line sets the key]`)
	refused(t, ext.Extract(t, specOf("profile", "p"), []wire.File{
		accepttest.File("appsettings.json", "{}"),
		accepttest.File("Properties/launchSettings.json", `{"profiles": {"p": {"commandName": "Project"}, "P": {}}}`),
	}...), `two launch profiles are named "p" in some case`)
	refused(t, ext.Extract(t, specOf("launch", "urls"), accepttest.File(lf, `{"profiles": []}`)), "the profiles member is no object")
	refused(t, ext.Extract(t, specOf("launch", "urls"), accepttest.File(lf, `{"profiles": {"p": {},}}`)), lf+":1: a comma before")
	refused(t, ext.Extract(t, specOf("launch", "urls"), accepttest.File(lf, `{"profiles": {"p": 1}}`)), `dotnet run cannot apply the profile "p"`)
	refused(t, ext.Extract(t, specOf("launch", "ports"), accepttest.File(lf, `{"profiles": {"p": {"applicationUrl": "x"}}}`)), `the URL "x" has no scheme`)
}

// A comment between a profile's braces makes dotnet run 10.0.404 refuse
// the profile ("could not be applied"), since it reads each profile again
// from its own text with comments disallowed; a comment anywhere else in
// the file, before the profile's brace included, is skipped. The files are
// the oracle's cases h-comment-0000 to 0006, in order. Planted breaks:
// object never marking an object commented, which reads the last three as
// applied; object marking every object after the file's first comment,
// which refuses the first two.
func TestACommentInsideAProfileBreaksIt(t *testing.T) {
	const lf = "Properties/launchSettings.json"
	const pA = `"p":{"commandName":"Project","environmentVariables":{"A":"1"}}`
	at := func(launch string) []wire.File {
		return []wire.File{accepttest.File("appsettings.json", `{"a": "1"}`), accepttest.File(lf, launch)}
	}
	for _, c := range []struct {
		launch string
		line   int
	}{
		{"// c\n{\"profiles\":{" + pA + "}}", 2},
		{"{\"profiles\":{ /* c */ " + pA + "} // c\n}", 1},
		{`{"profiles":{"p": /* c */ {"commandName":"Project","environmentVariables":{"A":"1"}}}}`, 1},
		{"{\"profiles\":{\"q\":{\"commandName\":\"Project\", // c\n\"environmentVariables\":{\"A\":\"2\"}}," + pA + "}}", 2},
	} {
		sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "A"), at(c.launch)...),
			lf+":"+strconv.Itoa(c.line)+" A=1 [profile p, "+prod+"]")
		sameCells(t, ext.Extract(t, specOf("launch", "variables", "profile", "p"), accepttest.File(lf, c.launch)),
			lf+":"+strconv.Itoa(c.line)+" A=1 [profile p]")
	}
	for _, launch := range []string{
		`{"profiles":{"p":{"commandName":"Project" /* c */,"environmentVariables":{"A":"1"}}}}`,
		`{"profiles":{"p":{"commandName":"Project","environmentVariables":{"A":"1" /* c */}}}}`,
		"{\"profiles\":{\"p\":{\"commandName\":\"Project\", // c\n\"environmentVariables\":{\"A\":\"1\"}}}}",
	} {
		refused(t, ext.Extract(t, specOf("profile", "p", "key", "A"), at(launch)...),
			lf+`:1: dotnet run cannot apply the profile "p" and starts the application without it: the profile holds a comment, which dotnet run refuses inside a profile`)
		refused(t, ext.Extract(t, specOf("launch", "variables", "profile", "p"), accepttest.File(lf, launch)),
			lf+`:1: dotnet run cannot apply the profile "p": the profile holds a comment`)
	}
}

// The JSON reader refuses what System.Text.Json refuses, at the line it
// stands on. Planted breaks: after taking a second comma; low taking a
// high surrogate after a high one; container reading 65 deep.
func TestTheReaderRefusesAtItsLine(t *testing.T) {
	for _, c := range []struct {
		in       string
		trailing bool
		line     int
		want     string
	}{
		{"", true, 1, "holds no JSON value"},
		{"\xef\xbb\xbf ", true, 1, "holds no JSON value"},
		{"{} x", true, 1, "after the top-level value"},
		{"{\n/x", true, 2, "starts no comment"},
		{"{\n/* x", true, 2, "is not closed"},
		{"{\"a\"/**/:1}", true, 1, "a comment may not stand before it"},
		{"{a:1}", true, 1, "a property name in double quotes"},
		{"{\"a\":1,,}", true, 1, "a second comma"},
		{"[1,]", false, 1, "a comma before"},
		{"[1 2]", true, 1, "where a comma or"},
		{"[tru]", true, 1, "where a value starts"},
		{"[truex]", true, 1, "right after a value"},
		{"[01]", true, 1, "right after a value"},
		{"[-]", true, 1, "a number with no digit"},
		{"[1.]", true, 1, "no digit after its point"},
		{"[1e+]", true, 1, "no digit in its exponent"},
		{"[\"a\n\"]", true, 1, "a control character"},
		{"[\"a", true, 1, "is not closed"},
		{"[\"\\", true, 1, "ends inside an escape"},
		{"[\"\\x\"]", true, 1, "the escape \\x"},
		{"[\"\\u12\"]", true, 1, "fewer than four hexadecimal digits"},
		{"[\"\\uDC00\"]", true, 1, "a low surrogate with no high one"},
		{"[\"\\uD800\"]", true, 1, "no low surrogate after it"},
		{"[\"\\uD800\\uD800\"]", true, 1, "no low surrogate after it"},
		{"[\"\\uD800\\u12\"]", true, 1, "fewer than four"},
		{"[", true, 1, "a value is missing"},
		{"{\n\"a", true, 2, "is not closed"},
		{"[1,\n/x", true, 2, "starts no comment"},
		{"[1\n/x", true, 2, "starts no comment"},
		{strings.Repeat("[", 65) + strings.Repeat("]", 65), true, 1, "nest more than 64 deep"},
	} {
		_, err := parse([]byte(c.in), c.trailing)
		var le *lineError
		if !errors.As(err, &le) || le.line != c.line || !strings.Contains(le.msg, c.want) || le.Error() != "line "+strconv.Itoa(c.line)+": "+le.msg {
			t.Fatalf("parse(%q) = %v, want line %d: %q", c.in, err, c.line, c.want)
		}
	}
}

// The reader reads what System.Text.Json reads: escapes, numbers as
// written, comments where it takes them, 64 deep, and a trailing comma
// where the configuration takes one.
func TestTheReaderReadsWhatSystemTextJSONReads(t *testing.T) {
	n, err := parse([]byte("\xef\xbb\xbf// c\n[\"\\\"\\\\\\/\\b\\f\\n\\r\\t\\u00e9\\uD83D\\uDE00\", -0.5e+3, 0, true, false, null, {}, /* c */ [],]"), true)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, it := range n.items {
		texts = append(texts, it.text)
	}
	if want := []string{"\"\\/\b\f\n\r\té😀", "-0.5e+3", "0", "true", "false", "null", "", ""}; !slices.Equal(texts, want) {
		t.Fatalf("items %q, want %q", texts, want)
	}
	if _, err := parse([]byte(strings.Repeat("[", 64)+strings.Repeat("]", 64)), false); err != nil {
		t.Fatalf("64 deep: %v", err)
	}
	if _, err := parse([]byte("{\"a\" \n:1}"), false); err != nil {
		t.Fatalf("white space before a colon: %v", err)
	}
}

// The values the kind gives are capped: the key bytes a file may make, and
// the values of a reply. Planted breaks: flatten passing the budget;
// values passing wire.MaxValues.
func TestLimitsHold(t *testing.T) {
	long := strings.Repeat("k", 300)
	var b strings.Builder
	b.WriteString(`{"` + long + `": [`)
	for i := range 200 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("1")
	}
	b.WriteString("]}")
	refused(t, ext.Within(int64(b.Len())).Extract(t, specOf(), accepttest.File("appsettings.json", b.String())), "the keys of the file hold more than 16 bytes")
	b.Reset()
	b.WriteString("[")
	for i := range wire.MaxValues + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("1")
	}
	b.WriteString("]")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", `{"a":`+b.String()+`}`)), "more than "+strconv.Itoa(wire.MaxValues)+" values")
}

// [*] takes every key at its step, and a request with no file has no
// values.
// Planted break: stepTakes taking no key at [*].
func TestEveryStepAndNoFile(t *testing.T) {
	sameCells(t, ext.Extract(t, specOf("path", "Logging.LogLevel[*]"), accepttest.File("appsettings.json", app)),
		"appsettings.json:4 Logging:LogLevel:Default=Information ["+prod+"]", "appsettings.json:4 Logging:LogLevel:Microsoft=Warning ["+prod+"]")
	sameCells(t, ext.Extract(t, specOf("key", "a")))
}

// A connection string's white space, control characters and NULs read as
// DbConnectionOptions.GetKeyValuePair reads them. Planted breaks: inKey
// taking a control character; nullEnd taking a character after a NUL;
// quotedEnd taking a character after the closing quote.
func TestConnectionStringControlCharacters(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []pair
	}{
		{" a = b ;", []pair{{"a", "b"}}},
		{"a=b\x00", []pair{{"a", "b"}}},
		{"\x00", nil},
		{"\x00 \x00", nil},
		{"a='b'\x00", []pair{{"a", "b"}}},
		{"a='b' ; c=d", []pair{{"a", "b"}, {"c", "d"}}},
		{"a=\x00", nil},
		{"a\x01=b", nil},
		{"\x01", nil},
		{"a=\x01", nil},
		{"a='b'x", nil},
		{"a='b\x00'", nil},
		{"\x00x", nil},
		{"a\t=b", []pair{{"a", "b"}}},
	} {
		got, err := parseConnection(c.in)
		if c.want == nil && strings.ContainsAny(c.in, "\x01x") || c.in == "a='b\x00'" {
			if err == nil {
				t.Fatalf("parseConnection(%q) = %v, want it refused", c.in, got)
			}
			continue
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Fatalf("parseConnection(%q) = %v, %v, want %v", c.in, got, err, c.want)
		}
	}
}

// launch holds its reply to wire.MaxValues values over every profile, and
// a request whose files errata could not have sent is refused. Planted
// break: readLaunch passing the limit.
func TestLaunchHoldsTheLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"profiles": {`)
	for i := range wire.MaxValues/2 + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"p` + strconv.Itoa(i) + `": {"applicationUrl": "http://a:1;http://b:2"}`)
	}
	b.WriteString("}}")
	refused(t, ext.Extract(t, specOf("launch", "ports"), accepttest.File("Properties/launchSettings.json", b.String())), "the profiles hold more than")
	refused(t, ext.Extract(t, specOf(), accepttest.File("appsettings.json", "{}"), accepttest.File("appsettings.json", "{}")), "")
}

// Each of the eleven prefixes .NET 10 reads in any case gives a
// connection string, with the provider name ASP.NET Core 10.0.15 was
// measured to set beside four of them; one under ASPNETCORE_ is a plain
// key (cases p-connprefixes and u-servicebus of the review's and the fix
// round's oracles). Planted break: connPrefixes without POSTGRESQLCONNSTR_.
func TestEveryConnectionStringPrefixReads(t *testing.T) {
	for _, c := range []struct{ name, provider string }{
		{"SQLCONNSTR_", "System.Data.SqlClient"},
		{"MYSQLCONNSTR_", "MySql.Data.MySqlClient"},
		{"SQLAZURECONNSTR_", "System.Data.SqlClient"},
		{"POSTGRESQLCONNSTR_", "Npgsql"},
		{"postgresqlconnstr_", "Npgsql"},
		{"APIHUBCONNSTR_", ""},
		{"DOCDBCONNSTR_", ""},
		{"EVENTHUBCONNSTR_", ""},
		{"NOTIFICATIONHUBCONNSTR_", ""},
		{"REDISCACHECONNSTR_", ""},
		{"SERVICEBUSCONNSTR_", ""},
		{"servicebusconnstr_", ""},
		{"CUSTOMCONNSTR_", ""},
	} {
		files := profiled(`{"commandName": "Project", "environmentVariables": {"` + c.name + `db": "Host=env"}}`)
		files[0] = accepttest.File("appsettings.json", `{"ConnectionStrings": {"db": "Host=json"}}`)
		want := []string{"Properties/launchSettings.json:1 ConnectionStrings:db=Host=env [profile p, " + prod + "]"}
		if c.provider != "" {
			want = append(want, "Properties/launchSettings.json:1 ConnectionStrings:db_ProviderName="+c.provider+" [profile p, "+prod+"]")
		}
		sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "ConnectionStrings"), files...), want...)
	}
	sameCells(t, ext.Extract(t, specOf("profile", "p", "key", "REDISCACHECONNSTR_r"), profiled(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_REDISCACHECONNSTR_r": "x"}}`)...),
		"Properties/launchSettings.json:1 REDISCACHECONNSTR_r=x [profile p, "+prod+"]")
}

// A named part takes the last pair that writes any of its keywords, and an
// empty one takes it away, as SqlClient 6.1.3, Npgsql 10.0.1 and
// MySqlConnector 2.5.0 were measured to read each string (the review's
// oracle2 and the fix round's oracle). Where the providers differ, as on
// User ID=a;Username= (SqlClient a, which knows no Username, the others
// none), no value is the safe reading. Planted break: splitParts keeping
// the first keyword it finds.
func TestANamedPartTakesTheLastSynonym(t *testing.T) {
	for _, c := range []struct{ in, part, want string }{
		{"Host=a;Server=b", "host", "b"},
		{"Server=a;Host=b", "host", "b"},
		{"Server=a;Data Source=b", "host", "b"},
		{"Data Source=a;Server=b", "host", "b"},
		{"Address=x;Addr=y", "host", "y"},
		{"Address=x;Network Address=y", "host", "y"},
		{"Server=a;Address=b", "host", "b"},
		{"Host=a;Server=b;Host=c", "host", "c"},
		{"Server=a;Server=;Host=b", "host", "b"},
		{"Database=a;Initial Catalog=b", "database", "b"},
		{"Initial Catalog=a;Database=b", "database", "b"},
		{"User ID=a;Username=b", "user", "b"},
		{"Username=a;User ID=b", "user", "b"},
		{"Uid=a;User=b", "user", "b"},
		{"User Id=a;Uid=b;User Name=c", "user", "c"},
		{"Host=a;Server=", "host", ""},
		{"Host=a;Host=", "host", ""},
		{"Host=a;Server=b;Server=", "host", ""},
		{"Data Source=a;Server=", "host", ""},
		{"Server=a;Data Source=", "host", ""},
		{"Database=a;Initial Catalog=", "database", ""},
		{"Initial Catalog=a;Database=", "database", ""},
		{"User ID=a;Username=", "user", ""},
	} {
		f := accepttest.File("appsettings.json", `{"ConnectionStrings": {"db": "`+c.in+`"}}`)
		want := "no value: the connection string db of the configuration of appsettings.json holds no part " + c.part
		if c.want != "" {
			want = "appsettings.json:1 " + c.part + "=" + c.want + " [connection string db, " + prod + "]"
		}
		sameCells(t, ext.Extract(t, specOf("connection_string", "db", "part", c.part), f), want)
	}
}

// launch urls and ports read the key urls of the profile's variables as
// the host lays them, in any case: DOTNET_URLS over applicationUrl, URLS
// over both, a name in lower case, two in one layer in some case not
// literal, and arguments, which may pass --urls, not literal. Each as
// ASP.NET Core 10.0.15 was measured to bind (cases u-* of the review's
// oracle2 and the fix round's oracle, and p-urls-lower-var). Planted
// break: urls reading only the ASPNETCORE_ layer.
func TestLaunchURLsAreTheMergedKey(t *testing.T) {
	const lf = "Properties/launchSettings.json"
	for _, c := range []struct{ vars, args, want string }{
		{`{"DOTNET_URLS": "http://dn:2"}`, "", "url=http://dn:2"},
		{`{"dotnet_urls": "http://dn:2"}`, "", "url=http://dn:2"},
		{`{"URLS": "http://plain:3"}`, "", "url=http://plain:3"},
		{`{"URLS": "http://plain:3", "DOTNET_URLS": "http://dn:2"}`, "", "url=http://plain:3"},
		{`{"ASPNETCORE_URLS": "http://var:2"}`, "", "url=http://var:2"},
		{`{"aspnetcore_urls": "http://var:2"}`, "", "url=http://app:1 not literal"},
		{`{"ASPNETCORE_HTTP_PORTS": "8081"}`, "", "url=http://app:1"},
		{`{}`, "--urls http://cli:4", "url=http://app:1 not literal"},
	} {
		body := `{"commandName": "Project", "applicationUrl": "http://app:1", "commandLineArgs": "` + c.args + `", "environmentVariables": ` + c.vars + `}`
		sameCells(t, ext.Extract(t, specOf("launch", "urls", "profile", "p"), accepttest.File(lf, `{"profiles": {"p": `+body+`}}`)),
			lf+":1 "+c.want+" [profile p]")
	}
	sameCells(t, ext.Extract(t, specOf("launch", "ports"), accepttest.File(lf, `{"profiles": {"p": {"environmentVariables": {"URLS": "http://a:3"}}}}`)),
		lf+":1 port=3 [profile p]")
	sameCells(t, ext.Extract(t, specOf("launch", "ports"), accepttest.File(lf, `{"profiles": {"p": {"environmentVariables": {"ASPNETCORE_HTTP_PORTS": "8081"}}}}`)),
		"no value: no launch profile of Properties/launchSettings.json sets a URL")
}
