package launchsettings

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	ejson "github.com/f-klement/errata/internal/extract/json"
)

// parsers are the parsers the facade hands the reader.
var parsers = core.Parsers{JSON: ejson.Parse}

func build(s Spec) (check.Extractor, error) { return Build(s, parsers) }

const lf = "Properties/launchSettings.json"

func spec(variable, profile string) Spec {
	return Spec{OneFile: core.OneFile{File: lf}, Variable: variable, Profile: profile}
}

// read builds s over a repository holding the file s names with data, and
// returns each value as text@line [origin], a not literal one marked !.
func read(t *testing.T, s Spec, data string) (string, error) {
	t.Helper()
	root := extracttest.Repo(t, map[string]string{s.File: data})
	vs, err := extracttest.Run(t, build, s, root)
	var out []string
	for _, v := range vs {
		if v.At.File != s.File {
			t.Errorf("%q at %s, not %s", v.Text, v.At.File, s.File)
		}
		mark := ""
		if v.NotLiteral {
			mark = "!"
			if v.NotLiteralWhy == "" {
				t.Errorf("%q is not literal and names no cause", v.Text)
			}
		}
		out = append(out, fmt.Sprintf("%s%s@%d [%s]", mark, v.Text, v.At.Line, v.Origin))
	}
	return strings.Join(out, " "), err
}

const launch = `{
  "profiles": {
    "http": {
      "commandName": "Project",
      "applicationUrl": "http://localhost:5000",
      "environmentVariables": {
        "API_PORT": "8080",
        "HOME_DIR": "%HOME%/x"
      }
    },
    "https": {
      "commandName": "Project",
      "applicationUrl": "https://localhost:7001",
      "environmentVariables": {"API_PORT": "8443", "ASPNETCORE_URLS": "https://*:7002"}
    },
    "IIS Express": {
      "commandName": "IISExpress",
      "environmentVariables": {"API_PORT": "44300"}
    },
    "args": {
      "commandName": "Project",
      "commandLineArgs": "--urls http://x:1",
      "environmentVariables": {"API_PORT": "9000"}
    }
  }
}
`

// Each profile gives its value at its line, naming the profile; one that
// dotnet run does not apply, and a %NAME%, give a value not literal, and
// commandLineArgs leave it literal; ASPNETCORE_URLS comes from
// applicationUrl unless the variables set it; profile keeps one profile,
// found in any case. Planted breaks: set reading applicationUrl for every
// variable; unapplied passing a commandName other than Project; the
// profile compared in this case alone.
func TestEachProfileGivesItsValue(t *testing.T) {
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{spec("API_PORT", ""), `8080@7 [profile "http"] 8443@14 [profile "https"] !44300@18 [profile "IIS Express"] 9000@23 [profile "args"]`},
		{spec("ASPNETCORE_URLS", ""), `http://localhost:5000@5 [profile "http"] https://*:7002@14 [profile "https"]`},
		{spec("HOME_DIR", "HTTP"), `!%HOME%/x@8 [profile "http"]`},
		{spec("HOME_DIR", ""), `!%HOME%/x@8 [profile "http"]`},
		{spec("API_PORT", "https"), `8443@14 [profile "https"]`},
	} {
		got, err := read(t, c.s, launch)
		if err != nil || got != c.want {
			t.Errorf("%s %s: %s, %v\nwant %s", c.s.Variable, c.s.Profile, got, err, c.want)
		}
	}
}

// A file with no profile that sets the variable is check.NoValue; a
// profile the spec names that the file does not hold, or holds twice in
// some case, or that is no object, a null value, a file whose profiles are
// no object and one that is not JSON are errors naming the file. Planted
// breaks: checkNamed passing two profiles of one name in some case;
// value passing a null.
func TestNoValueAndUnknown(t *testing.T) {
	_, err := read(t, spec("NOPE", ""), launch)
	var none *check.NoValue
	if !errors.As(err, &none) || !strings.Contains(none.Reason, `no launch profile sets "NOPE"`) {
		t.Errorf("NOPE: %v, want no value", err)
	}
	for _, c := range []struct {
		s          Spec
		data, want string
	}{
		{spec("A", "x"), launch, `no launch profile is named "x"`},
		{spec("A", "p"), `{"profiles": {"p": {}, "P": {}}}`, `two launch profiles are named "p" in some case`},
		{spec("A", "p"), `{"profiles": {"p": 1}}`, `the profile "p" is no JSON object`},
		{spec("A", ""), `{"profiles": {"p": {"environmentVariables": {"A": null}}}}`, `sets "A" to null`},
		{spec("A", ""), `{"profiles": []}`, "the profiles member is no object"},
		{spec("A", ""), `[]`, "the profiles member is no object"},
		{spec("A", ""), `{"profiles": {"p": {}},}`, lf},
		{spec("A", ""), `{"profiles": {"p": {"environmentVariables": {"A": "1", "A": "2"}}}}`, lf},
	} {
		_, err := read(t, c.s, c.data)
		if err == nil || errors.As(err, &none) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error holding %q", c.data, err, c.want)
		}
	}
	got, err := read(t, spec("A", ""), `{"profiles": {"bad": 1, "p": {"commandName": "Project", "environmentVariables": {"A": "1"}}}}`)
	if err != nil || got != `1@1 [profile "p"]` {
		t.Errorf("a profile that is no object beside one that sets A: %s, %v", got, err)
	}
}

// Each cause that makes a value not literal is named: a member of a type
// dotnet run cannot read, another variable that is no string, an
// environmentVariables that is no object beside applicationUrl, a missing
// commandName, and two profiles of one name in some case; arguments, which
// go to the application and not to its environment, and %% and 100% keep
// it literal. Planted breaks: unapplied
// passing a launchBrowser that is a string; variablesWhy passing a
// variable that is a number; expands taking %%.
func TestNotLiteralNamesItsCause(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"commandName": "Project", "launchBrowser": "yes", "environmentVariables": {"A": "1"}}`, "launchBrowser is of a type dotnet run cannot read"},
		{`{"commandName": "Project", "dotnetRunMessages": true, "launchUrl": 1, "environmentVariables": {"A": "1"}}`, "launchUrl is of a type"},
		{`{"commandName": "Project", "environmentVariables": {"A": "1", "B": 2}}`, `variable "B" is no string`},
		{`{"commandName": "Project", "environmentVariables": {"A": 1}}`, `variable "A" is no string`},
		{`{"commandName": "Project", "environmentVariables": {"A": "1", "B": null}}`, `variable "B" is no string`},
		{`{"commandName": "Project", "environmentVariables": [], "applicationUrl": "http://a:1"}`, "environmentVariables is no object"},
		{`{"environmentVariables": {"A": "1"}}`, "commandName is Project"},
		{`{"commandName": "project", "environmentVariables": {"A": "1"}}`, "commandName is Project"},
		{`{"commandName": "Project", "environmentVariables": {"A": "%B%"}}`, "expands the %NAME%"},
	} {
		name := "A"
		if strings.Contains(c.body, "applicationUrl") {
			name = urlsVariable
		}
		x, err := build(spec(name, ""))
		if err != nil {
			t.Fatal(err)
		}
		vs, err := x.(extractor).fromData([]byte(`{"profiles": {"p": ` + c.body + `}}`))
		if err != nil || len(vs) != 1 || !vs[0].NotLiteral || !strings.Contains(vs[0].NotLiteralWhy, c.want) {
			t.Errorf("%s: %+v, %v; want not literal for %q", c.body, vs, err, c.want)
		}
	}
	x, _ := build(spec("A", ""))
	vs, err := x.(extractor).fromData([]byte(`{"profiles": {"p": {"commandName": "Project", "commandLineArgs": "--A=2 --urls http://x:1", "environmentVariables": {"A": "100%%"}}, "q": {"commandName": "Project", "environmentVariables": {"A": "a%b"}}}}`))
	if err != nil || len(vs) != 2 || vs[0].NotLiteral || vs[1].NotLiteral {
		t.Errorf("arguments, 100%%%% and a lone %%: %+v, %v; want both literal", vs, err)
	}
	vs, err = x.(extractor).fromData([]byte(`{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"A": "1"}}, "P": {"commandName": "Project"}}}`))
	if err != nil || len(vs) != 1 || !strings.Contains(vs[0].NotLiteralWhy, `two launch profiles are named "p"`) {
		t.Errorf("two profiles of one name in some case: %+v, %v", vs, err)
	}
}

// A spec loads with a variable of up to 1024 bytes holding no = and no
// NUL, and a profile of up to 1024 bytes. Planted break: Build passing an
// empty variable.
func TestBuildRefuses(t *testing.T) {
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{spec("", ""), "variable is required"},
		{spec("A=B", ""), "no name a process environment holds"},
		{spec("A\x00", ""), "no name a process environment holds"},
		{spec(strings.Repeat("A", maxName+1), ""), "no name a process environment holds"},
		{spec("A", strings.Repeat("p", maxName+1)), "over the limit of 1024"},
		{Spec{Variable: "A"}, "launch-settings"},
	} {
		_, err := build(c.s)
		extracttest.WantError(t, err, c.want)
	}
	if _, err := build(spec(strings.Repeat("A", maxName), strings.Repeat("p", maxName))); err != nil {
		t.Errorf("names of %d bytes: %v", maxName, err)
	}
}

// The kind is env's reader of a file named launchSettings.json, in any
// directory, at its own Order; its envRead reads every profile, and Place,
// Resolve and Describe say what the extractor reads and returns. Planted
// break: chooses comparing the name in any case. The end to end run is
// internal/cli's launch_settings script.
func TestTheKindIsAnEnvReader(t *testing.T) {
	for file, want := range map[string]bool{lf: true, "src/A/Properties/launchSettings.json": true, "launchSettings.json": true, "Properties/launchsettings.json": false, "launchSettings.json.bak": false} {
		if got := Kind.Env.Chooses(file); got != want {
			t.Errorf("%s: chooses %t", file, got)
		}
	}
	x, err := Kind.EnvRead(lf, "API_PORT", 0, parsers)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.(extractor).fromData([]byte(launch))
	if err != nil || len(vs) != 4 {
		t.Errorf("envRead: %d values, %v", len(vs), err)
	}
	s := Spec{OneFile: core.OneFile{File: "./" + lf, MaxBytes: 7}, Variable: "A", Profile: "p"}
	if p := Place(s); p.File != lf || p.MaxBytes != 0 || p.Variable != "A" || p.Profile != "p" {
		t.Errorf("Place: %+v", p)
	}
	if r := Resolve(Spec{Variable: "A"}); r.MaxBytes != core.MaxBytes(0) {
		t.Errorf("Resolve: %+v", r)
	}
	if d := Describe(s); d.Label != kindKey || !d.NotLiteral {
		t.Errorf("Describe: %+v", d)
	}
}

// dotnetCase is a case testdata/dotnetrun/ ran through dotnet run
// --launch-profile of the .NET SDK 10.0.404 in a pod (run.sh, Program.cs):
// the file, the profile, whether dotnet run started the application with
// it, and the environment the application then had, but for the variables
// of the pod and the SDK's own.
type dotnetCase struct {
	ID      string            `json:"id"`
	Profile string            `json:"profile"`
	File    string            `json:"file"`
	Applied bool              `json:"applied"`
	Env     map[string]string `json:"env"`
}

// The reader reads each case as dotnet run starts the application: every
// variable the application had, and API_PORT and ASPNETCORE_URLS, has the
// value dotnet run gave it, or is not literal, or the rule is unknown; a
// profile dotnet run did not apply gives no literal value. It leaves out
// only DOTNET_LAUNCH_PROFILE where the file does not set it. Planted
// breaks: set reading an empty applicationUrl, which read e-appurl-empty
// wrong; set reading the name in upper case, which read e-var-case wrong;
// ParseManifest keeping the byte order mark, which made e-bom unknown;
// set leaving applicationUrl out when a variable names ASPNETCORE_URLS in
// another case, which gave v-urls-lower no value.
func TestEachCaseReadsAsDotnetRunStartsIt(t *testing.T) {
	f, err := os.Open(path.Join("testdata", "dotnetrun", "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	agree, unknown, cases := 0, []string{}, 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var c dotnetCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		cases++
		names := []string{"API_PORT", urlsVariable}
		for k := range c.Env {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
		for _, name := range names {
			x, err := build(spec(name, c.Profile))
			if err != nil {
				t.Fatal(err)
			}
			vs, err := x.(extractor).fromData([]byte(c.File))
			var none *check.NoValue
			want, set := c.Env[name]
			switch {
			case errors.As(err, &none):
				if set && (name != "DOTNET_LAUNCH_PROFILE" || strings.Contains(c.File, name)) {
					t.Errorf("%s %s: no value, and dotnet run gave %q", c.ID, name, want)
				}
			case err != nil:
				unknown = append(unknown, c.ID)
			case len(vs) != 1:
				t.Errorf("%s %s: %d values of one profile", c.ID, name, len(vs))
			case vs[0].NotLiteral:
			case !c.Applied:
				t.Errorf("%s %s: %q literal, and dotnet run did not apply the profile", c.ID, name, vs[0].Text)
			case !set || vs[0].Text != want:
				t.Errorf("%s %s: %q, and dotnet run gave %q (set %t)", c.ID, name, vs[0].Text, want, set)
			default:
				agree++
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if cases < 30 {
		t.Fatalf("%d cases, fewer than the 30 the corpus was written with", cases)
	}
	slices.Sort(unknown)
	unknown = slices.Compact(unknown)
	if want := []string{"e-comment", "e-dupprofile", "e-dupvar", "e-null"}; !slices.Equal(unknown, want) {
		t.Errorf("unknown in %v, want only %v", unknown, want)
	}
	t.Logf("%d cases, %d values agree, unknown in %v", cases, agree, unknown)
}
