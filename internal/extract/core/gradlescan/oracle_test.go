package gradlescan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"
)

// The corpus testdata/oracle.txtar holds build scripts in both DSLs, each
// with the readings the scan makes of it (want) and what Gradle 9.9.4 made
// of the same script (oracle). Gradle is not in the CI image, so its
// answers are committed. TestRegenerateOracle writes them again:
//
//	ERRATA_GRADLE_ORACLE=<gradle> go test ./internal/extract/core/gradlescan -run TestRegenerateOracle
//
// with the path of the gradle launcher to ask, under a JDK it runs on. It
// runs gradle help in a project of the case's script alone, with an init
// script (oracleInit) that prints what Gradle itself made of the script,
// never its text: each plugin request the plugin resolution strategy is
// asked about, and after the project is evaluated its version, its group,
// its ext properties and each declared dependency of each configuration.
//
// Gradle reports no position of a declaration and no reference a value
// made, so the corpus checks values: each reading of the scan is one
// Gradle made, a literal's or a reference's. A case may hold a
// gradle.properties and a gradle/libs.versions.toml beside its script, and
// the test resolves each reference the scan reads from them and from what
// the script set before it (resolver). Positions are held by the property
// test instead (TestEveryLineLiesInsideItsFile, FuzzScan).

const oraclePath = "testdata/oracle.txtar"

// oracleInit is the init script that prints Gradle's answers, each line
// starting ORACLE and a value as JSON.
const oracleInit = `import groovy.json.JsonOutput
settingsEvaluated { s ->
  s.pluginManagement.resolutionStrategy.eachPlugin { d ->
    println "ORACLE plugin ${d.requested.id.id} ${JsonOutput.toJson(String.valueOf(d.requested.version))}"
  }
}
gradle.afterProject { p ->
  println "ORACLE version ${JsonOutput.toJson(String.valueOf(p.version))}"
  println "ORACLE group ${JsonOutput.toJson(String.valueOf(p.group))}"
  p.extensions.extraProperties.properties.each { k, v ->
    println "ORACLE ext ${k} ${JsonOutput.toJson(String.valueOf(v))}"
  }
  p.configurations.each { c ->
    c.dependencies.each { d ->
      println "ORACLE dep ${c.name} ${JsonOutput.toJson(d.group + ':' + d.name + ':' + d.version)}"
    }
  }
}
`

// oracleCase is one case of the corpus.
type oracleCase struct {
	name   string
	file   string // build.gradle or build.gradle.kts
	script []byte
	// files are the case's other files, by their path in the project:
	// gradle.properties and gradle/libs.versions.toml.
	files  map[string][]byte
	want   []string
	oracle []string
	// fails is how the line Gradle failed with starts, "" for a script it
	// evaluates. The lines after it in the corpus say why, for the reader.
	fails string
}

// projectFiles are the parts of a case that are files of its project
// beside the script.
var projectFiles = map[string]bool{"gradle.properties": true, "gradle/libs.versions.toml": true}

// readOracle reads the corpus's cases in order.
func readOracle(t *testing.T) (*txtar.Archive, []*oracleCase) {
	t.Helper()
	a, err := txtar.ParseFile(oraclePath)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*oracleCase{}
	var out []*oracleCase
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, "/")
		c := byName[name]
		if c == nil {
			c = &oracleCase{name: name, files: map[string][]byte{}}
			byName[name] = c
			out = append(out, c)
		}
		switch {
		case part == "build.gradle" || part == "build.gradle.kts":
			c.file, c.script = part, f.Data
		case projectFiles[part]:
			c.files[part] = f.Data
		case part == "want":
			c.want = corpusLines(f.Data)
		case part == "fails":
			c.fails, _, _ = strings.Cut(strings.TrimSpace(string(f.Data)), "\n")
		case part == "oracle":
			c.oracle = corpusLines(f.Data)
		default:
			t.Fatalf("%s: a part %q the corpus does not have", name, part)
		}
	}
	return a, out
}

// corpusLines is the lines of a part of the corpus that are not empty.
func corpusLines(data []byte) []string {
	var out []string
	for l := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// quote is s as JSON, as the init script prints a value.
func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// readings are the scan's readings of a script, in the oracle's form: the
// last version and group it sets, when the resolver reads their value;
// each ext property's last value, the same way; each dependency with a
// literal notation and no version { } block, and each plugin requested by
// id with a literal id and version. A declaration that may run other than
// once is not read, and makes the version, the group or an ext property
// it sets unknown.
func readings(data []byte, dsl DSL, files map[string][]byte) ([]string, error) {
	r := newResolver(files)
	last := map[string]resolved{}
	var keys, out []string
	err := Scan(data, dsl, nil, func(d Decl) error {
		r.declare(d)
		if key, v, ok := r.sets(d); ok {
			if _, seen := last[key]; !seen {
				keys = append(keys, key)
			}
			v.ok = v.ok && !d.Cond
			last[key] = v
		}
		if d.Cond {
			return nil
		}
		switch d.Kind {
		case Dependency:
			// Gradle lists a constraint apart from the dependencies.
			if d.Rich != nil || slices.Contains(d.Path, "constraints") {
				return nil
			}
			if coord, ok := notation(d.Value); ok {
				out = append(out, "dep "+d.Conf+" "+quote(coord))
			}
		case Plugin:
			if d.Via != "id" || !literal(d.Value) || d.Version != nil && !literal(d.Version) {
				return nil
			}
			version := "null"
			if d.Version != nil {
				version = d.Version.Value
			}
			out = append(out, "plugin "+d.Value.Value+" "+quote(version))
		default:
		}
		return nil
	})
	for _, k := range keys {
		if v := last[k]; v.ok {
			out = append(out, k+" "+quote(v.s))
		}
	}
	slices.Sort(out)
	return out, err
}

// sets is the reading d sets, the version, the group or an ext property,
// and the value the resolver reads for it, false for a declaration that
// sets none of them. A path whose first name is a top level local writes
// the local, as declare reads it: a script local shadows the project's
// property of the same name.
func (r *resolver) sets(d Decl) (string, resolved, bool) {
	if len(d.Path) == 0 || r.local(d.Path[0]) {
		return "", resolved{}, false
	}
	project := len(d.Path) == 1 && (d.Path[0] == "version" || d.Path[0] == "group")
	switch {
	case d.Kind == Assign && project:
		return d.Path[0], r.value(d.Value), true
	case d.Kind == Assign && len(d.Path) == 2 && d.Path[0] == "ext":
		return "ext " + d.Path[1], r.ext[d.Path[1]], true
	case d.Kind == Call && project && d.Command && len(d.Args) == 1 && d.Args[0].Name == "":
		return d.Path[0], r.value(d.Args[0].Value), true
	}
	return "", resolved{}, false
}

// resolved is a value the resolver read, ok false for one it did not.
type resolved struct {
	s  string
	ok bool
}

// resolver reads the value of an expression as Gradle would at the point
// the scan has reached: a literal; a template whose parts it reads; a
// reference to a top level local, an ext property the script set, a
// project property, a Gradle property of gradle.properties, or a catalog
// version. A project property's lookup takes an ext property the script
// set before gradle.properties; a Gradle property's reads
// gradle.properties alone. A provider not read is no value: a template
// writes its own text.
type resolver struct {
	props, versions map[string]string
	ext, locals     map[string]resolved
}

func newResolver(files map[string][]byte) *resolver {
	return &resolver{
		props: properties(files["gradle.properties"]), versions: catalogVersions(files["gradle/libs.versions.toml"]),
		ext: map[string]resolved{}, locals: map[string]resolved{},
	}
}

// declare records what d sets: an ext property, a top level local, a
// write to one, or a by project delegate, which reads as the project
// property. One that may run other than once makes the ext property or
// the local it sets unknown.
func (r *resolver) declare(d Decl) {
	if len(d.Path) == 0 {
		return
	}
	name := d.Path[len(d.Path)-1]
	_, local := r.locals[name]
	switch {
	case d.Kind == Assign && len(d.Path) == 2 && d.Path[0] == "ext":
		v := r.value(d.Value)
		v.ok = v.ok && !d.Cond
		r.ext[d.Path[1]] = v
	case d.Kind == Assign && local:
		// v = '2' after def v = '1' writes the local. Inside a block the
		// same name may be the local or a property of the block's
		// object, so the local is no longer read there either.
		v := r.value(d.Value)
		v.ok = v.ok && !d.Cond && len(d.Path) == 1
		r.locals[name] = v
	case len(d.Path) != 1 || d.Cond:
		// A local of a block, or one that may not run, is not read.
	case d.Kind == Local:
		r.locals[name] = r.value(d.Value)
	case d.Kind == ByProject:
		// Kotlin's val x by project reads the project property x
		// whenever the script reads x.
		delete(r.locals, name)
	}
}

// local is whether name is a top level local the script declared.
func (r *resolver) local(name string) bool {
	_, ok := r.locals[name]
	return ok
}

// value is what e reads.
func (r *resolver) value(e *Expr) resolved {
	switch {
	case e == nil:
		return resolved{}
	case e.Kind == Literal:
		return resolved{e.Value, true}
	case e.Kind == Template:
		var b strings.Builder
		for _, p := range e.Parts {
			v := resolved{p.Text, true}
			if p.Code != nil {
				v = r.value(p.Code)
			}
			if !v.ok {
				return resolved{}
			}
			b.WriteString(v.s)
		}
		return resolved{b.String(), true}
	}
	ref, ok := RefOf(e)
	if !ok || ref.Provider {
		return resolved{}
	}
	return r.ref(ref)
}

// ref is what the reference ref reads.
func (r *resolver) ref(ref Ref) resolved {
	switch ref.Kind {
	case RefCatalog:
		v, ok := r.versions[strings.TrimPrefix(ref.Name, "versions.")]
		return resolved{v, ok && strings.HasPrefix(ref.Name, "versions.")}
	case RefExt:
		return r.ext[ref.Name]
	case RefName:
		if v, ok := r.locals[ref.Name]; ok {
			return v
		}
		return r.property(ref.Name)
	case RefProperty, RefProject:
		return r.property(ref.Name)
	case RefGradleProperty:
		v, ok := r.props[ref.Name]
		return resolved{v, ok}
	}
	return resolved{}
}

// property is the project property name: the ext property the script set,
// else gradle.properties's.
func (r *resolver) property(name string) resolved {
	if v, ok := r.ext[name]; ok {
		return v
	}
	v, ok := r.props[name]
	return resolved{v, ok}
}

// properties is a gradle.properties file's keys and values, written
// key=value one a line.
func properties(data []byte) map[string]string {
	out := map[string]string{}
	for _, l := range corpusLines(data) {
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// catalogVersions is the [versions] table of a catalog, written key =
// "value" one a line.
func catalogVersions(data []byte) map[string]string {
	out := map[string]string{}
	in := false
	for _, l := range corpusLines(data) {
		if strings.HasPrefix(l, "[") {
			in = l == "[versions]"
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && in {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}

// literal reports whether e is a literal the scan read.
func literal(e *Expr) bool { return e != nil && e.Kind == Literal }

// notation is the coordinates a literal dependency notation writes: a
// string, or a map of literal group, name and version.
func notation(e *Expr) (string, bool) {
	switch {
	case e.Kind == Literal && e.Lit == LitString:
		return e.Value, true
	case e.Kind == Map:
		parts := map[string]string{}
		for _, a := range e.Args {
			if !literal(a.Value) {
				return "", false
			}
			parts[a.Name] = a.Value.Value
		}
		if len(parts) != 3 || parts["group"] == "" || parts["name"] == "" || parts["version"] == "" {
			return "", false
		}
		return parts["group"] + ":" + parts["name"] + ":" + parts["version"], true
	}
	return "", false
}

// TestReadingsUnknown holds the readings no Gradle answer checks: a
// declaration that may run other than once makes what it sets unknown, and
// a write to a top level local is the local's new value, read only at the
// top level and run once, and never the project's version or group. The
// planted breaks: readings skipping a conditional set, the resolver keeping
// a local's first value, and sets reading a local's write as the project's.
func TestReadingsUnknown(t *testing.T) {
	for _, c := range []struct {
		dsl    DSL
		script string
		want   []string
	}{
		{Groovy, "ext.a = '1'\nversion = '3'\n", []string{`ext a "1"`, `version "3"`}},
		{Groovy, "ext.a = '1'\nif (c) { ext.a = '2' }\n", nil},
		{Groovy, "version = '1'\nif (c) { version = '2' }\n", nil},
		{Groovy, "group = '1'\nfor (x in y) { group '2' }\n", nil},
		{Groovy, "def v = '1'\nv = '2'\nversion = v\n", []string{`version "2"`}},
		{Groovy, "def v = '1'\nif (c) { v = '2' }\nversion = v\n", nil},
		{Groovy, "def v = '1'\nafterEvaluate { v = '2' }\nversion = v\n", nil},
		{Groovy, "def v = '1'\njava { v = '2' }\nversion = v\n", nil},
		{Kotlin, "var v = \"1\"\nv = \"2\"\nversion = v\n", []string{`version "2"`}},
		{Groovy, "def version = '1'\nversion = '2'\n", nil},
		{Groovy, "def group = '1'\ngroup '2'\n", nil},
		{Kotlin, "var version = \"1\"\nversion = \"2\"\n", nil},
		{Kotlin, "var group = \"1\"\ngroup = \"2\"\n", nil},
	} {
		got, err := readings([]byte(c.script), c.dsl, nil)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("readings(%q) = %q, %v; want %q", c.script, got, err, c.want)
		}
	}
}

// Every case's readings are the ones the corpus wants, and each is a value
// Gradle made of the script. A case Gradle fails to evaluate, such as a
// plugin request no repository answers offline, is marked so in the corpus
// by a fails part that holds how Gradle's failed line starts, and its
// readings are held to what Gradle printed before it stopped. An unmarked
// case Gradle failed, a marked one it evaluated, or one it failed with
// another line, fails the test, so a script that stops Gradle before what
// the scan reads, or for another reason than the case is about, cannot
// pass unseen. Planted breaks: Groovy's \s decoded as s, a line that
// starts with a . read as a statement of its own, and the failed line not
// compared.
func TestOracle(t *testing.T) {
	_, cases := readOracle(t)
	if len(cases) < 30 {
		t.Fatalf("the corpus holds %d cases", len(cases))
	}
	for _, c := range cases {
		for _, problem := range oracleProblems(c) {
			t.Error(problem)
		}
	}
}

// oracleProblems is what is wrong with c: its readings are not its want,
// or one of them is no value Gradle made, or c is not marked as failing
// exactly when Gradle failed, with the line Gradle failed with.
func oracleProblems(c *oracleCase) []string {
	got, err := readings(c.script, DSLOf(c.file), c.files)
	if err != nil {
		got = append(got, "error "+err.Error())
	}
	if !slices.Equal(got, c.want) {
		return []string{fmt.Sprintf("%s: the scan reads\n  %s\nthe corpus wants\n  %s", c.name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))}
	}
	if len(c.oracle) == 0 {
		return []string{c.name + ": the corpus holds no answer of Gradle's: run TestRegenerateOracle"}
	}
	var out []string
	i := slices.IndexFunc(c.oracle, func(o string) bool { return strings.HasPrefix(o, "failed ") })
	failed := i >= 0
	switch {
	case failed != (c.fails != ""):
		out = append(out, fmt.Sprintf("%s: Gradle failed %t, and the corpus marks the case as one Gradle fails %t:\n  %s", c.name, failed, c.fails != "", strings.Join(c.oracle, "\n  ")))
	case failed && !strings.HasPrefix(strings.TrimPrefix(c.oracle[i], "failed "), c.fails):
		out = append(out, fmt.Sprintf("%s: Gradle failed with\n  %s\nand the corpus says it fails with\n  %s", c.name, c.oracle[i], c.fails))
	}
	for _, r := range c.want {
		switch {
		case strings.HasPrefix(r, "error "):
			if !failed {
				out = append(out, c.name+": the scan refuses the script, which Gradle evaluated")
			}
		case !slices.Contains(c.oracle, r):
			out = append(out, fmt.Sprintf("%s: the scan reads %s, which Gradle did not make:\n  %s", c.name, r, strings.Join(c.oracle, "\n  ")))
		}
	}
	return out
}

// TestOracleProblems holds what oracleProblems finds wrong with a case.
// The planted break: the line Gradle failed with not compared.
func TestOracleProblems(t *testing.T) {
	script := []byte("version = '1'\n")
	for _, c := range []struct {
		name   string
		oracle []string
		fails  string
		want   string
	}{
		{"agrees", []string{`version "1"`}, "", ""},
		{"fails as marked", []string{`version "1"`, "failed Script compilation failed here"}, "Script compilation failed", ""},
		{"not marked", []string{`version "1"`, "failed x"}, "", "Gradle failed true, and the corpus marks the case as one Gradle fails false"},
		{"marked, evaluated", []string{`version "1"`}, "x", "Gradle failed false, and the corpus marks the case as one Gradle fails true"},
		{"fails otherwise", []string{`version "1"`, "failed Plugin [id: 'x'] was not found"}, "Script compilation failed", "Gradle failed with"},
		{"another value", []string{`version "2"`}, "", `the scan reads version "1", which Gradle did not make`},
		{"no answer", nil, "", "the corpus holds no answer of Gradle's"},
	} {
		oc := &oracleCase{name: c.name, file: "build.gradle", script: script, want: []string{`version "1"`}, oracle: c.oracle, fails: c.fails}
		got := strings.Join(oracleProblems(oc), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: the problems are %q, want one with %q", c.name, got, c.want)
		}
	}
	if got := oracleProblems(&oracleCase{name: "x", file: "build.gradle", script: script}); len(got) != 1 || !strings.Contains(got[0], "the corpus wants") {
		t.Errorf("a case whose want is not the scan's readings has problems %q", got)
	}
}

// TestRegenerateOracle asks the gradle ERRATA_GRADLE_ORACLE names for
// each case's answers, and writes the corpus again with them.
func TestRegenerateOracle(t *testing.T) {
	gradle := os.Getenv("ERRATA_GRADLE_ORACLE")
	if gradle == "" {
		t.Skip("set ERRATA_GRADLE_ORACLE to write the oracle corpus again")
	}
	a, cases := readOracle(t)
	dir := t.TempDir()
	init := filepath.Join(dir, "oracle.init.gradle")
	if err := os.WriteFile(init, []byte(oracleInit), 0o600); err != nil {
		t.Fatal(err)
	}
	answers := map[string][]byte{}
	for _, c := range cases {
		proj := filepath.Join(dir, c.name)
		settings := "settings.gradle"
		if strings.HasSuffix(c.file, ".kts") {
			settings += ".kts"
		}
		if err := os.MkdirAll(proj, 0o700); err != nil {
			t.Fatal(err)
		}
		files := map[string][]byte{c.file: c.script, settings: nil}
		maps.Copy(files, c.files)
		for name, data := range files {
			path := filepath.Join(proj, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), gradle, "--offline", "-q", "-I", init, "help")
		cmd.Dir = proj
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		runErr := cmd.Run()
		var out []string
		for l := range strings.SplitSeq(stdout.String(), "\n") {
			if rest, ok := strings.CutPrefix(l, "ORACLE "); ok {
				out = append(out, rest)
			}
		}
		slices.Sort(out)
		if runErr != nil {
			out = append(out, "failed "+wentWrong(stderr.String()))
		}
		answers[c.name] = []byte(strings.Join(out, "\n") + "\n")
	}
	var files []txtar.File
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, "/")
		if part == "oracle" {
			continue
		}
		files = append(files, f)
		if part == "want" {
			files = append(files, txtar.File{Name: name + "/oracle", Data: answers[name]})
		}
	}
	a.Files = files
	if err := os.WriteFile(oraclePath, txtar.Format(a), 0o600); err != nil {
		t.Fatal(err)
	}
}

// wentWrong is the first line of what Gradle says went wrong, on one line.
func wentWrong(stderr string) string {
	_, after, ok := strings.Cut(stderr, "* What went wrong:\n")
	if !ok {
		return strings.TrimSpace(strings.SplitN(strings.TrimSpace(stderr), "\n", 2)[0])
	}
	// The first line is often Gradle's "A problem occurred evaluating", and
	// the second says what.
	two := strings.SplitN(after, "\n", 3)
	return strings.Join(strings.Fields(strings.Join(two[:min(2, len(two))], " ")), " ")
}
