// Command gen writes the cases oracle.sh asks ASP.NET Core about, and
// merges its answers into corpus.jsonl, which oracle_test.go replays:
//
//	go run gen.go cases <dir>
//	go run gen.go merge <dir> <answers> <corpus.jsonl>
//
// A case is a content root: appsettings.json and the files beside it, at
// an environment (mode env, which Program.cs builds in process with
// WebApplicationOptions), or with Properties/launchSettings.json and a
// profile (mode profile, which oracle.sh starts with dotnet run
// --launch-profile, or without the flag for the profile "").
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type genCase struct {
	ID          string
	Mode        string
	Environment string
	Profile     *string
	Files       map[string]string
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "cases" {
		must(writeCases(os.Args[2], cases()))
		return
	}
	if len(os.Args) == 5 && os.Args[1] == "merge" {
		must(merge(cases(), os.Args[3], os.Args[4]))
		return
	}
	fmt.Fprintln(os.Stderr, "usage: gen cases <dir> | gen merge <dir> <answers> <corpus.jsonl>")
	os.Exit(2)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func writeCases(dir string, cs []genCase) error {
	for _, c := range cs {
		root := filepath.Join(dir, c.ID, "root")
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
		meta := map[string]any{"mode": c.Mode, "environment": c.Environment}
		if c.Profile != nil {
			meta["profile"] = *c.Profile
		}
		b, _ := json.Marshal(meta)
		if err := os.WriteFile(filepath.Join(dir, c.ID, "case.json"), b, 0o644); err != nil {
			return err
		}
		for name, text := range c.Files {
			p := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// merge writes one corpus line for each case: the case, and the answer
// line oracle.sh printed for it, or what dotnet run printed when it never
// started the program, with what else dotnet run said in run, such as
// that it could not apply the profile. A file that is not UTF-8 is kept in
// files64.
func merge(cs []genCase, answers, corpus string) error {
	f, err := os.Open(answers)
	if err != nil {
		return err
	}
	defer f.Close()
	got := map[string]json.RawMessage{}
	norun := map[string]string{}
	runs := map[string][]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<26)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "ORACLE:"):
			id, rest, _ := strings.Cut(strings.TrimPrefix(line, "ORACLE:"), " ")
			got[id] = json.RawMessage(rest)
		case strings.HasPrefix(line, "NORUN:"):
			id, rest, _ := strings.Cut(strings.TrimPrefix(line, "NORUN:"), " ")
			norun[id] = rest
		case strings.HasPrefix(line, "# sdk"):
			fmt.Fprintln(os.Stderr, line)
		case strings.HasPrefix(line, "# ") && strings.Contains(line, " run: "):
			id, msg, _ := strings.Cut(strings.TrimPrefix(line, "# "), " run: ")
			if !strings.HasPrefix(msg, "Using launch settings from") {
				runs[id] = append(runs[id], msg)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	out, err := os.Create(corpus)
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufio.NewWriter(out)
	missing := 0
	for _, c := range cs {
		line := map[string]any{"id": c.ID, "mode": c.Mode, "environment": c.Environment}
		if c.Profile != nil {
			line["profile"] = *c.Profile
		}
		files, files64 := map[string]string{}, map[string][]byte{}
		for n, t := range c.Files {
			if utf8.ValidString(t) {
				files[n] = t
			} else {
				files64[n] = []byte(t)
			}
		}
		line["files"] = files
		if len(runs[c.ID]) > 0 {
			line["run"] = runs[c.ID]
		}
		if len(files64) > 0 {
			line["files64"] = files64
		}
		switch a, ok := got[c.ID]; {
		case ok:
			line["answer"] = a
		case norun[c.ID] != "":
			line["norun"] = norun[c.ID]
		default:
			missing++
			continue
		}
		b, err := json.Marshal(line)
		if err != nil {
			return err
		}
		w.Write(b)
		w.WriteByte('\n')
	}
	if missing > 0 {
		fmt.Fprintf(os.Stderr, "%d cases have no answer\n", missing)
	}
	return w.Flush()
}

// cases are every case, in the order of their ids.
func cases() []genCase {
	var cs []genCase
	add := func(prefix string, more []genCase) {
		for i, c := range more {
			c.ID = fmt.Sprintf("%s-%04d", prefix, i)
			cs = append(cs, c)
		}
	}
	add("a-base", baselines())
	add("b-syntax", syntaxCases())
	r := rand.New(rand.NewPCG(77, 1))
	add("c-random", randomSyntax(r, 300))
	add("d-layers", layerCases(r, 200))
	add("e-conn", connCases(r, 60))
	add("f-profile", profileCases(r))
	add("g-more", moreCases())
	add("h-comment", commentCases())
	sort.Slice(cs, func(i, j int) bool { return cs[i].ID < cs[j].ID })
	return cs
}

func env(name string, files map[string]string) genCase {
	return genCase{Mode: "env", Environment: name, Files: files}
}

func one(text string) genCase { return env("Production", map[string]string{"appsettings.json": text}) }

func profile(name string, files map[string]string) genCase {
	return genCase{Mode: "profile", Profile: &name, Files: files}
}

const launch = "Properties/launchSettings.json"

func baselines() []genCase {
	return []genCase{
		env("Production", map[string]string{}),
		env("Development", map[string]string{}),
		profile("p", map[string]string{launch: `{"profiles": {"p": {"commandName": "Project"}}}`}),
	}
}

func syntaxCases() []genCase {
	texts := []string{
		`{}`, ``, "   \n", `[]`, `1`, `"x"`, `null`, `true`, `{"a":1}`, `{"a":1,}`, `{"a":[1,2,],}`, `{"a":1,,}`, `{,}`,
		`{"a":[,]}`, `{"a":[1,,2]}`, `[1]`, `{"a":1}{}`, `{"a":1} x`, `{"a":1}` + "\n\n",
		"// c\n{\"a\":1}", `{"a":/*x*/1}`, `{"a":1}//end`, `{"a":1}/*end*/`, `{"a":1}/*unterminated`, "# c\n{\"a\":1}",
		"{\"a\":1 // x\n}", "{\"a\":1 /* x */ , /**/ \"b\":2 /***/}", `{/**/}`, "{\"a\":1,//x\n}", `{"a": 1 /* a */ /* b */}`, `/` + `{}`,
		`{"a": /* x */ }`, `{"a":1/}`, "{\"a\":1}\n//", "{\"a\":1}\n/", `{"a":1}/**/x`, "\ufeff{\"a\":1}", "\ufeff\ufeff{\"a\":1}", "\ufeff",
		`{"a":true,"b":false,"c":null}`, `{"a":1.0,"b":1e3,"c":-0,"d":1E+2,"e":-1.5e-3}`, `{"a":01}`, `{"a":1.}`, `{"a":.5}`, `{"a":+1}`,
		`{"a":-}`, `{"a":1e}`, `{"a":0x10}`, `{"a":1e400}`, `{"a":123456789012345678901234567890}`, `{"a":-0.0}`, `{"a":NaN}`, `{"a":Infinity}`,
		`{"a":"\u00e9"}`, `{"a":"\ud800"}`, `{"a":"\udc00x"}`, `{"a":"\ud83d\ude00"}`, `{"a":"\ud83dx"}`, "{\"a\":\"a\nb\"}", "{\"a\":\"a\tb\"}",
		`{"a":"\/\b\f\n\r\t\"\\"}`, `{"a":"\x"}`, `{"a":"\u12"}`, `{"a":"\U0041"}`, `{"a":"\u0000"}`, "{\"a\":\"\x7f\"}", `{"a":"` + "\xff" + `"}`,
		`{"a":"` + "\xc3" + `"}`, `{"a":"` + "\xed\xa0\x80" + `"}`, `{"` + "\xff" + `":1}`, `{"a":"é"}`, `{"a":'x'}`, `{a:1}`, `{'a':1}`,
		`{"A":1,"a":2}`, `{"a":1,"a":2}`, `{"a":{"b":1},"A":{"c":2}}`, `{"a":{"b":1},"A":{"B":2}}`, `{"a:b":1,"a":{"b":2}}`, `{"a:b":1}`,
		`{"a":{"b:c":1}}`, `{"a":1,"a:b":2}`, `{"":1}`, `{"a":{"":1}}`, `{"":{"":1}}`, `{"a:":1}`, `{":a":1}`, `{"::":1}`, `{"a b":1}`,
		`{"É":1,"é":2}`, `{"ß":1,"SS":2}`, `{"ı":1,"I":2}`, `{"ǅ":1,"ǆ":2}`, `{"K":1,"\u212a":2}`, `{"ß":1,"ẞ":2}`, `{"σ":1,"ς":2}`, `{"Σ":1,"σ":2}`,
		`{"a":{}}`, `{"a":[]}`, `{"a":[{}]}`, `{"a":[[]]}`, `{"a":[[1,2],[3]]}`, `{"a":[null]}`, `{"a":[{"b":1},{"c":2}]}`, `{"a":{"0":"x","1":"y"}}`,
		`{"a":[1],"a:1":2}`, `{"a":{"b":{}},"a:b":1}`, `{"a":{},"a:b":1}`, `{"a":null,"a:b":1}`, `{"a":[1,2],"A":[3]}`,
		"{\"a\":\u00a01}", "{\"a\":\f1}", "{\"a\":\v1}", "{\"a\":\r\n1}", "{\"a\":\x001}", "{\"a\":1}\x00", "{\"a\"\t:\t1\r}",
		`{"a":"x"   ,   "b"  :  "y"}`, `{"a":"` + strings.Repeat("x", 5000) + `"}`, `{"Logging":{"LogLevel":{"Default":"Information"}},"AllowedHosts":"*"}`,
	}
	for _, d := range []int{62, 63, 64, 65} {
		texts = append(texts, strings.Repeat(`{"a":`, d)+"1"+strings.Repeat("}", d))
		texts = append(texts, `{"a":`+strings.Repeat("[", d)+"1"+strings.Repeat("]", d)+"}")
	}
	var out []genCase
	for _, t := range texts {
		out = append(out, one(t))
	}
	// The environment's file alone, and environments in another case.
	out = append(out,
		env("Staging", map[string]string{"appsettings.Staging.json": `{"a":1}`}),
		env("staging", map[string]string{"appsettings.Staging.json": `{"a":1}`}),
		env("Staging", map[string]string{"appsettings.staging.json": `{"a":1}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": `{`}),
		env("Staging", map[string]string{"appsettings.json": `{`, "appsettings.Staging.json": `{"a":1}`}),
		env("Staging", map[string]string{"appsettings.json": ``, "appsettings.Staging.json": `{"a":1}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": ``}),
		env("Production", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Production.json": `{"a":2}`}),
		env("Development", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Development.json": `{"a":2}`}),
		env("Production", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Development.json": `{"a":2}`}),
		env("Production", map[string]string{"APPSETTINGS.json": `{"a":1}`}),
		env("Production", map[string]string{"appsettings.JSON": `{"a":1}`}),
		env("a.b", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.a.b.json": `{"a":2}`}),
		env("", map[string]string{"appsettings.json": `{"a":1}`, "appsettings..json": `{"a":2}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":{"b":1,"c":2}}`, "appsettings.Staging.json": `{"a":"x"}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":"x"}`, "appsettings.Staging.json": `{"a":{"b":1}}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":[1,2,3]}`, "appsettings.Staging.json": `{"a":[9]}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":[1,2,3]}`, "appsettings.Staging.json": `{"a":[]}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":[1,2,3]}`, "appsettings.Staging.json": `{"a":null}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": `{"a":null}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": `{"a":{}}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": `{"A":2}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":{"B":1}}`, "appsettings.Staging.json": `{"A":{"b":2}}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":[1,2]}`, "appsettings.Staging.json": `{"a":{"5":"x","x":"y"}}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":{"10":1,"9":2,"b":3,"02":4,"2":5}}`}),
		env("Staging", map[string]string{"appsettings.json": `{"a":1}`, "appsettings.Staging.json": `{"a:b":2}`}),
	)
	return out
}

// pool is the keys the random cases choose from, in cases that differ, so
// keys meet in another case and arrays meet objects.
var pool = []string{"a", "A", "b", "B", "c", "Logging", "logging", "0", "1", "10", "x:y", "é", "É", "ConnectionStrings"}

func pick[T any](r *rand.Rand, xs []T) T { return xs[r.IntN(len(xs))] }

type jsonGen struct {
	r      *rand.Rand
	sloppy bool
}

func (g jsonGen) space() string {
	switch g.r.IntN(12) {
	case 0:
		return "\n  "
	case 1:
		return " "
	case 2:
		if g.sloppy {
			return " /* c */ "
		}
	case 3:
		if g.sloppy {
			return " // c\n"
		}
	case 4:
		return "\r\n\t"
	}
	return ""
}

func (g jsonGen) scalar() string {
	return pick(g.r, []string{`1`, `0`, `-2.50`, `1e2`, `true`, `false`, `null`, `""`, `"x"`, `"X Y"`, `"\u00e9"`, `"a\"b"`, `"%HOME%"`, `"0.10"`, `12345678901234567890`})
}

func (g jsonGen) value(depth int) string {
	switch n := g.r.IntN(10); {
	case depth > 3 || n < 5:
		return g.scalar()
	case n < 8:
		return g.object(depth + 1)
	default:
		return g.array(depth + 1)
	}
}

func (g jsonGen) trailing() string {
	if g.sloppy && g.r.IntN(5) == 0 {
		return "," + g.space()
	}
	return ""
}

func (g jsonGen) object(depth int) string {
	n := g.r.IntN(4)
	seen := map[string]bool{}
	var parts []string
	for range n {
		k := pick(g.r, pool)
		if seen[strings.ToUpper(k)] && g.r.IntN(4) != 0 {
			continue
		}
		seen[strings.ToUpper(k)] = true
		parts = append(parts, g.space()+fmt.Sprintf("%q", k)+g.space()+":"+g.space()+g.value(depth))
	}
	if len(parts) == 0 {
		return "{" + g.space() + "}"
	}
	return "{" + strings.Join(parts, ","+g.space()) + g.trailing() + g.space() + "}"
}

func (g jsonGen) array(depth int) string {
	n := g.r.IntN(4)
	var parts []string
	for range n {
		parts = append(parts, g.space()+g.value(depth))
	}
	if len(parts) == 0 {
		return "[" + g.space() + "]"
	}
	return "[" + strings.Join(parts, ","+g.space()) + g.trailing() + g.space() + "]"
}

func randomSyntax(r *rand.Rand, n int) []genCase {
	var out []genCase
	for range n {
		g := jsonGen{r: r, sloppy: r.IntN(2) == 0}
		out = append(out, one(g.space()+g.object(0)+g.space()))
	}
	return out
}

func layerCases(r *rand.Rand, n int) []genCase {
	envs := []string{"Staging", "Development", "Production", "QA"}
	var out []genCase
	for range n {
		e := pick(r, envs)
		g := jsonGen{r: r, sloppy: r.IntN(2) == 0}
		files := map[string]string{"appsettings.json": g.object(0)}
		if r.IntN(8) != 0 {
			files["appsettings."+e+".json"] = g.object(0)
		}
		if r.IntN(6) == 0 {
			files["appsettings."+pick(r, envs)+".json"] = g.object(0)
		}
		out = append(out, env(e, files))
	}
	return out
}

func connString(r *rand.Rand) string {
	keys := []string{"Server", "server", "Host", "Port", "Database", "Initial Catalog", "Data Source", "User Id", "Password", "Trusted_Connection", "Encrypt", " Server ", "Server;", "a=b", "Address", "Addr", "Network Address", "Username", "Uid", "Pwd", "DATABASE"}
	vals := []string{"tcp:db.example.com,1433", "db.example.com", "localhost", "5432", "app", "(localdb)\\mssqllocaldb", "app.db", "sa", "p;w", "p=w", "'q;uoted'", "\"dq\"", "'it''s'", "\"a\"\"b\"", " spaced ", "", "True", "x'y", "'unterminated", "host1,host2", "db:5432"}
	var b strings.Builder
	for i := range 1 + r.IntN(5) {
		if i > 0 {
			b.WriteString(pick(r, []string{";", "; ", ";;", " ;"}))
		}
		b.WriteString(pick(r, keys))
		b.WriteString(pick(r, []string{"=", " = ", "=="}))
		b.WriteString(pick(r, vals))
	}
	if r.IntN(3) == 0 {
		b.WriteString(";")
	}
	return b.String()
}

func connCases(r *rand.Rand, n int) []genCase {
	fixed := []string{
		"Server=tcp:db.example.com,1433;Initial Catalog=app;User ID=sa;Password=x;Encrypt=True;",
		"Host=db;Port=5432;Database=app;Username=u;Password=p",
		"Data Source=app.db", "Server=(localdb)\\mssqllocaldb;Database=app;Trusted_Connection=True;MultipleActiveResultSets=true",
		"server=db;port=3306;database=app;user=u;password=p", "Server=a;Server=b", "Server=a;server=b", "", ";", "=", "a", "a=", "=b", "a b=c",
		"a='b", "a=\"b", "a='b'c", "a='b';c=d", "a=b c;d='e f'", "a==b", "a===b", "a=b=c", "a=;b=c", ";;a=b;;", " a = b ", "a\t=b", "a=\tb\t",
		"a=b\nc=d", "\"a\"=b", "'a'=b", "a=\"b\"\"c\"", "a='b''c'", "a=\"b'c\"", "a='b\"c'",
	}
	var out []genCase
	for i := 0; i < len(fixed); i += 6 {
		m := map[string]string{}
		for j, cs := range fixed[i:min(i+6, len(fixed))] {
			m[fmt.Sprintf("c%d", j)] = cs
		}
		b, _ := json.Marshal(map[string]any{"ConnectionStrings": m})
		out = append(out, one(string(b)))
	}
	for range n {
		m := map[string]string{}
		for j := range 4 {
			m[fmt.Sprintf("c%d", j)] = connString(r)
		}
		b, _ := json.Marshal(map[string]any{"ConnectionStrings": m})
		out = append(out, one(string(b)))
	}
	return out
}

// launchJSON is a launchSettings.json of the profiles given, each a JSON
// object's text, in order.
func launchJSON(profiles ...[2]string) string {
	var parts []string
	for _, p := range profiles {
		parts = append(parts, fmt.Sprintf("    %q: %s", p[0], p[1]))
	}
	return "{\n  \"$schema\": \"https://json.schemastore.org/launchsettings.json\",\n  \"profiles\": {\n" + strings.Join(parts, ",\n") + "\n  }\n}\n"
}

func profileCases(r *rand.Rand) []genCase {
	app := `{"a":"json","Logging":{"LogLevel":{"Default":"Information"}},"urls":"http://json:1"}`
	appNoURL := `{"a":"json","b":{"c":"json"}}`
	dev := `{"a":"dev","d":"dev"}`
	stg := `{"a":"stg"}`
	with := func(name, launchText string, extra ...string) genCase {
		files := map[string]string{launch: launchText, "appsettings.json": appNoURL, "appsettings.Development.json": dev, "appsettings.Staging.json": stg}
		for i := 0; i+1 < len(extra); i += 2 {
			files[extra[i]] = extra[i+1]
		}
		return profile(name, files)
	}
	p := func(body string) [2]string { return [2]string{"p", body} }
	out := []genCase{
		with("p", launchJSON(p(`{"commandName": "Project"}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Development"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"DOTNET_ENVIRONMENT": "Staging"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"DOTNET_ENVIRONMENT": "Staging", "ASPNETCORE_ENVIRONMENT": "Development"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Development", "DOTNET_ENVIRONMENT": "Staging"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"aspnetcore_environment": "Development"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "development"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "env", "b__c": "env", "B__X": "env", "d:e": "env", "f___g": "env", "__h": "env", "i__": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_a": "pre", "DOTNET_b__c": "pre", "ASPNETCORE_ENVIRONMENT": "Development"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_a": "pre", "a": "plain"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_z": "pre", "DOTNET_z": "dot"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "%HOME%", "b__c": "%NOPE%", "x": "$(HOME)", "y": "${HOME}", "z": "100%", "w": "%%", "v": "%HOME"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "", "b__c": " sp "}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": 1}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": true}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": null}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": {"b": "c"}}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": []}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "1", "A": "2"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "1", "a": "2"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": "http://localhost:5000"}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": "https://localhost:7001;http://localhost:5001"}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": "http://localhost:5000"}`)), "appsettings.json", app),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": "http://localhost:5000", "environmentVariables": {"ASPNETCORE_URLS": "http://env:2"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": "http://localhost:5000", "environmentVariables": {"URLS": "http://env:3"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_URLS": "http://env:2"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": ""}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "applicationUrl": 5}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "commandLineArgs": "--a=cli --b:c cli2"}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "commandLineArgs": "--a=cli", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "IISExpress", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Executable", "executablePath": "/bin/true", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Docker", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "project", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON(p(`{"environmentVariables": {"a": "env"}}`))),
		with("P", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "env"}}`))),
		with("q", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "env"}}`))),
		with("p", launchJSON([2]string{"p", `{"commandName": "Project", "environmentVariables": {"a": "one"}}`}, [2]string{"P", `{"commandName": "Project", "environmentVariables": {"a": "two"}}`})),
		with("p", launchJSON([2]string{"p", `{"commandName": "Project", "environmentVariables": {"a": "one"}}`}, [2]string{"p", `{"commandName": "Project", "environmentVariables": {"a": "two"}}`})),
		with("", launchJSON([2]string{"iis", `{"commandName": "IISExpress", "environmentVariables": {"a": "iis"}}`}, [2]string{"first", `{"commandName": "Project", "environmentVariables": {"a": "first"}}`}, [2]string{"second", `{"commandName": "Project", "environmentVariables": {"a": "second"}}`})),
		with("", launchJSON([2]string{"iis", `{"commandName": "IISExpress", "environmentVariables": {"a": "iis"}}`})),
		with("", `{"profiles": {}}`),
		with("p", "{\n  // a comment\n  \"profiles\": {\"p\": {\"commandName\": \"Project\", \"environmentVariables\": {\"a\": \"env\",},},},\n}\n"),
		with("p", `{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}}`),
		with("p", `{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}}} x`),
		with("p", `{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}}, "profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "two"}}}}`),
		with("p", `{"Profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}}}`),
		with("p", `{"profiles": {"p": {"CommandName": "Project", "EnvironmentVariables": {"a": "env"}}}}`),
		with("p", `{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}, "launchBrowser": true, "launchUrl": "swagger", "dotnetRunMessages": true, "inspectUri": "x", "extra": [1, {}]}}}`),
		with("p", `{"profiles": []}`),
		with("p", `{"profiles": {"p": "x"}}`),
		with("p", `[]`),
		with("p", ``),
		with("p", "\ufeff"+launchJSON(p(`{"commandName": "Project", "environmentVariables": {"a": "env"}}`))),
		with("p", `{"iisSettings": {"windowsAuthentication": false}, "profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}}}`),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Development", "a": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Development", "ConnectionStrings__Default": "Host=env;Port=1"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"Logging__LogLevel__Default": "Debug", "logging__loglevel__default": "Trace"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"b": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"b__c__d": "env"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": ""}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "%HOME%"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Staging"}}`)), "appsettings.Staging.json", `{"a":{"x":"stg"}}`),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_ENVIRONMENT": "Development"}}`)), "appsettings.Development.json", `{`),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"HOME": "/elsewhere", "a": "%HOME%"}}`))),
		with("p", launchJSON(p(`{"commandName": "Project", "environmentVariables": {"PATH": "/nowhere"}}`))),
	}
	// Random profiles of environment variables over the pool's keys.
	for range 15 {
		vars := map[string]string{}
		for range 1 + r.IntN(4) {
			k := pick(r, []string{"a", "A", "b__c", "B__C", "Logging__LogLevel__Default", "x__0", "x__1", "ASPNETCORE_a", "DOTNET_b__c", "d"})
			vars[k] = pick(r, []string{"v1", "v2", "", "%HOME%"})
		}
		b, _ := json.Marshal(map[string]any{"commandName": "Project", "environmentVariables": vars})
		out = append(out, with("p", launchJSON(p(string(b))), "appsettings.json", jsonGen{r: r}.object(0)))
	}
	return out
}

// moreCases are the second round's cases: an empty object or array over a
// key set before it, the two letters OrdinalIgnoreCase keeps apart, a
// keyword set empty after a value, a profile member of the wrong type, and
// the variables the provider reads as connection strings.
func moreCases() []genCase {
	var out []genCase
	for _, t := range []string{
		`{"a:b":1,"a":{"b":{}}}`, `{"a":1,"a":{}}`, `{"a":{},"a":{}}`, `{"a":[],"a":1}`, `{"a":1,"a":[]}`, `{"a":{},"a":1}`,
		`{"a":null,"a":1}`, `{"a":1,"a":null}`, `{"\u017f":1,"S":2}`, `{"\u0130":1,"i":2}`, `{"\u01c8":1,"\u01c9":2}`, `{"\u1e9e":1,"\u00df":2}`,
		`{"a":{"b":1},"a":{"c":2}}`, `{"a":[1],"a":[2]}`, `{"a":[{}],"a:0":1}`,
		`{"ConnectionStrings":{"c0":"Server=a;Server=","c1":"Server=a;Server=;Database=d","c2":"Server=a;SERVER= ","c3":"a=b;;;=","c4":"a='b' ;c=d","c5":"a=b\u0000c"}}`,
		`{"ConnectionStrings":{"c0":"a=\u00a0b\u00a0","c1":"\u00a0a=b","c2":"a\u2028=b","c3":"\u0130=1","c4":"a=b;\u0000","c5":"a=\"b\" x"}}`,
	} {
		out = append(out, one(t))
	}
	app := map[string]string{"appsettings.json": `{"a":"json"}`}
	with := func(body string) genCase {
		files := map[string]string{launch: launchJSON([2]string{"p", body})}
		for k, v := range app {
			files[k] = v
		}
		return profile("p", files)
	}
	for _, body := range []string{
		`{"commandName": "Project", "launchBrowser": "yes", "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "dotnetRunMessages": "true", "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "launchUrl": 5, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "commandLineArgs": 5, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "environmentVariables": null}`,
		`{"commandName": 5, "environmentVariables": {"a": "env"}}`,
		`{"commandName": null, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "launchBrowser": null, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "applicationUrl": null, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "workingDirectory": 5, "environmentVariables": {"a": "env"}}`,
		`{"commandName": "Project", "environmentVariables": {"SQLCONNSTR_x": "Server=s", "MYSQLCONNSTR_y": "Server=m", "SQLAZURECONNSTR_z": "Server=z", "CUSTOMCONNSTR_w": "Server=w"}}`,
		`{"commandName": "Project", "environmentVariables": {"sqlconnstr_x": "Server=s", "ASPNETCORE_SQLCONNSTR_y": "Server=y", "DOTNET_CUSTOMCONNSTR_z": "Server=z"}}`,
		`{"commandName": "Project", "environmentVariables": {"SQLCONNSTR_a__b": "Server=s", "CUSTOMCONNSTR_": "Server=e"}}`,
		`{"commandName": "Project", "environmentVariables": {"ASPNETCORE__x": "u", "DOTNET__y": "v", "ASPNETCORE_": "w"}}`,
		`{"commandName": "Project", "applicationUrl": "http://localhost:5000", "environmentVariables": {"aspnetcore_urls": "http://lower:1"}}`,
		`{"commandName": "Project", "applicationUrl": "http://localhost:5000", "environmentVariables": {"ASPNETCORE_URLS": ""}}`,
		`{"commandName": "Project", "applicationUrl": " http://a:1 ; http://b:2 "}`,
		`{"commandName": "Project", "environmentVariables": {"DOTNET_ENVIRONMENT": "Staging", "ENVIRONMENT": "Development"}}`,
		`{"commandName": "Project", "environmentVariables": {"ASPNETCORE_environment": "Development", "DOTNET_ENVIRONMENT": ""}}`,
	} {
		out = append(out, with(body))
	}
	out = append(out,
		profile("p", map[string]string{launch: `{"profiles": {"p": null}}`, "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: `{"profiles": null}`, "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: `{}`, "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: `{"profiles": {"p": {"commandName": "Project"}, "P": 5}}`, "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: `{"profiles": {"p": {"commandName": "Project", "environmentVariables": {"a": "env"}}, "q": {"commandName": 5}}}`, "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: "{\"profiles\": {\"p\": {\"commandName\": \"Project\", \"environmentVariables\": {\"a\": \"env\"}}}} // end", "appsettings.json": `{}`}),
		profile("p", map[string]string{launch: "{\"profiles\" /* c */ : {\"p\": {\"commandName\": \"Project\", \"environmentVariables\": {\"a\": \"env\"}}}}", "appsettings.json": `{}`}),
		profile("\u0130", map[string]string{launch: launchJSON([2]string{"i", `{"commandName": "Project", "environmentVariables": {"a": "env"}}`}), "appsettings.json": `{}`}),
		profile("S", map[string]string{launch: launchJSON([2]string{"\u017f", `{"commandName": "Project", "environmentVariables": {"a": "env"}}`}), "appsettings.json": `{}`}),
	)
	return out
}

// commentCases are launch profiles beside comments: before the document,
// between profiles, before a profile's brace, inside another profile,
// and inside the profile dotnet run is asked for, in its members and in
// its environmentVariables, as a block and as a line.
func commentCases() []genCase {
	const pA = `"p":{"commandName":"Project","environmentVariables":{"A":"1"}}`
	var out []genCase
	for _, l := range []string{
		"// c\n{\"profiles\":{" + pA + "}}",
		"{\"profiles\":{ /* c */ " + pA + "} // c\n}",
		`{"profiles":{"p": /* c */ {"commandName":"Project","environmentVariables":{"A":"1"}}}}`,
		"{\"profiles\":{\"q\":{\"commandName\":\"Project\", // c\n\"environmentVariables\":{\"A\":\"2\"}}," + pA + "}}",
		`{"profiles":{"p":{"commandName":"Project" /* c */,"environmentVariables":{"A":"1"}}}}`,
		`{"profiles":{"p":{"commandName":"Project","environmentVariables":{"A":"1" /* c */}}}}`,
		"{\"profiles\":{\"p\":{\"commandName\":\"Project\", // c\n\"environmentVariables\":{\"A\":\"1\"}}}}",
	} {
		out = append(out, profile("p", map[string]string{launch: l, "appsettings.json": `{"a": "1"}`}))
	}
	return out
}
