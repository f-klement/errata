package meson

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/oracle.txtar holds meson.build files, some with a
// meson_options.txt, each with a spec, the verdict the kind gives
// (literal, not literal, refused or no value) and what Meson 1.7.0
// (Debian 13's) and 1.12.1 (PyPI's) made of the argument the spec names.
// Neither is in the CI image, so the oracle's answers are committed.
// TestRegenerateOracle writes them again:
//
//	ERRATA_MESON_ORACLE=<meson>,<meson> go test ./internal/ext/meson -run TestRegenerateOracle
//
// with the path of each meson to ask. It sets each case up and reads what
// Meson made of the call, never the text of its arguments: for project()
// the project's version or name in meson introspect --projectinfo; for
// option() the option's value, description or choices in
// --buildoptions; and for dependency() the names and the version
// requirement of each dependency() call the setup runs, which depwrap
// records as Meson's own lookup receives them, after Meson checked their
// types (no package is installed, so it makes each lookup not required).
// A spec of a call in meson_options.txt reads that file with meson.build
// beside it; any other reads meson.build.

const corpusPath = "testdata/oracle.txtar"

// oracleCase is one case of the corpus.
type oracleCase struct {
	name, spec, build, options, want string
	oracle                           map[string][]string // by Meson's version
	failed                           map[string]string   // Meson's error, by its version
	// failedAt is the line of meson.build a failed setup stopped at, by
	// Meson's version, 0 when Meson named none or another file; before is
	// what the oracle recorded of the argument up to the failure.
	failedAt map[string]int
	before   map[string][]string
	// designed says why a literal reading a Meson fails is the model's
	// design (designedFailure), or "".
	designed string
}

// readCorpus reads the cases of the corpus at path, in order.
func readCorpus(t *testing.T, path string) (*txtar.Archive, []oracleCase) {
	t.Helper()
	a, err := txtar.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*oracleCase{}
	var order []string
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, ".")
		c, ok := byName[name]
		if !ok {
			c = &oracleCase{name: name}
			byName[name] = c
			order = append(order, name)
		}
		c.set(t, part, string(f.Data))
	}
	out := make([]oracleCase, len(order))
	for i, n := range order {
		out[i] = *byName[n]
	}
	return a, out
}

func (c *oracleCase) set(t *testing.T, part, data string) {
	t.Helper()
	switch part {
	case "spec":
		c.spec = strings.TrimSpace(data)
	case "build":
		c.build = data
	case "options":
		c.options = data
	case "want":
		c.want = strings.TrimSpace(data)
	case "designed":
		c.designed = strings.TrimSpace(data)
	case "oracle":
		c.oracle, c.failed, c.failedAt, c.before = map[string][]string{}, map[string]string{}, map[string]int{}, map[string][]string{}
		for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
			version, answer, _ := strings.Cut(line, " ")
			c.answered(version, answer)
		}
	default:
		t.Fatalf("%s: a part %q the corpus does not have", c.name, part)
	}
}

// failure is a Meson's answer for a case it failed to set up: its error,
// the line of meson.build it stopped at (0 when it named none or another
// file), and what the oracle recorded of the argument before it.
type failure struct {
	Error  string   `json:"error"`
	Line   int      `json:"line"`
	Before []string `json:"before"`
}

// answered records the answer of the Meson of version: a JSON list of the
// values it made of the argument, or a failure.
func (c *oracleCase) answered(version, answer string) {
	var vals []string
	if json.Unmarshal([]byte(answer), &vals) == nil {
		c.oracle[version] = vals
		return
	}
	var f failure
	if json.Unmarshal([]byte(answer), &f) != nil {
		f.Error = answer
	}
	c.oracle[version] = nil
	c.failed[version], c.failedAt[version], c.before[version] = f.Error, f.Line, f.Before
}

// read is the files the case's spec reads, and the text of the first,
// which holds the calls.
func (c oracleCase) read(t *testing.T) ([]wire.File, string) {
	t.Helper()
	s, err := parseSpec(json.RawMessage(c.spec))
	if err != nil {
		t.Fatal(err)
	}
	if s.call == "option" {
		return []wire.File{accepttest.File("meson_options.txt", c.options), accepttest.File("meson.build", c.build)}, c.options
	}
	return []wire.File{accepttest.File("meson.build", c.build)}, c.build
}

// Every case's verdict is the one the corpus wants, and a literal reading
// is what each Meson made of the argument: the same values in the same
// order, from a tree each set up without an error. Planted break: str
// refusing a line end, which Meson reads into the string.
func TestOracle(t *testing.T) {
	_, cases := readCorpus(t, corpusPath)
	if len(cases) < 30 {
		t.Fatalf("the corpus holds %d cases", len(cases))
	}
	for _, c := range cases {
		files, text := c.read(t)
		reply := ext.Extract(t, c.spec, files...)
		got, texts := verdict(cells(reply), reply.Values)
		if got != c.want {
			t.Errorf("%s: the kind's verdict is %s, the corpus wants %s:\n%s\n%s", c.name, got, c.want, text, strings.Join(cells(reply), "\n"))
			continue
		}
		if got != "literal" {
			continue
		}
		if len(c.oracle) < 2 {
			t.Errorf("%s: the corpus holds %d answers, not one for each Meson", c.name, len(c.oracle))
		}
		if designed := c.designedFailure(texts); designed != (c.designed != "") {
			t.Errorf("%s: the corpus marks the case designed %t, and its answers make it %t", c.name, c.designed != "", designed)
			continue
		} else if designed {
			continue
		}
		for version, want := range c.oracle {
			if failed, ok := c.failed[version]; ok {
				t.Errorf("%s: the kind reads %q, and Meson %s fails: %s", c.name, texts, version, failed)
			} else if !slices.Equal(texts, want) {
				t.Errorf("%s: the kind reads %q, and Meson %s %q:\n%s", c.name, texts, version, want, text)
			}
		}
	}
}

// verdict is the kind's verdict on a case from its reply's cells, and the
// texts of its values.
func verdict(cs []string, values []wire.Value) (string, []string) {
	switch {
	case strings.HasPrefix(cs[0], "error: "):
		return "refused", nil
	case strings.HasPrefix(cs[0], "no value: "):
		return "no value", nil
	}
	texts := []string{}
	for _, v := range values {
		if v.NotLiteral {
			return "not literal", nil
		}
		texts = append(texts, *v.Text)
	}
	return "literal", texts
}

// testdata goes to the public mirror, so no file of it names a home
// directory, which Meson's errors would. Planted break: a corpus line
// naming /home/.
func TestTestdataNamesNoHomeDirectory(t *testing.T) {
	homes := []string{"/home/", "/Users/", "/root/"}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		homes = append(homes, home)
	}
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		for _, home := range homes {
			if bytes.Contains(data, []byte(home)) {
				t.Errorf("%s names the home directory %s", path, home)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRegenerateOracle writes the corpus's oracle answers again, from the
// meson executables ERRATA_MESON_ORACLE names (see the top of this file).
// It skips without it, as in CI.
func TestRegenerateOracle(t *testing.T) {
	list := os.Getenv("ERRATA_MESON_ORACLE")
	if list == "" {
		t.Skip("ERRATA_MESON_ORACLE names no meson")
	}
	a, cases := readCorpus(t, corpusPath)
	answers := make([]string, len(cases))
	t.Run("cases", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				var b strings.Builder
				for _, meson := range strings.Split(list, ",") {
					b.WriteString(mesonVersion(t, meson) + " " + ask(t, meson, c) + "\n")
				}
				answers[i] = b.String()
			})
		}
	})
	byName := map[string]string{}
	for i, c := range cases {
		byName[c.name] = answers[i]
	}
	var files []txtar.File
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, ".")
		if part == "oracle" {
			continue
		}
		files = append(files, f)
		if part == "want" {
			files = append(files, txtar.File{Name: name + ".oracle", Data: []byte(byName[name])})
		}
	}
	a.Files = files
	if err := os.WriteFile(corpusPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
	regenerateGenerated(t, list)
}

// mesonVersion is the version meson prints, such as 1.7.0.
func mesonVersion(t *testing.T, meson string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), meson, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// installPath drops the directories before a file of the case in an error
// line, which name where the oracle ran.
var installPath = regexp.MustCompile(`/[^\s:]*/(meson\.build|meson_options\.txt)`)

// ask is what the meson at path made of the case's argument, as a JSON
// list of strings, or a failure. Each setup runs under oraclewrap, which
// records the project() and, for a dependency spec, each lookup as Meson
// makes them, so a failed setup keeps what it recorded before it.
func ask(t *testing.T, meson string, c oracleCase) string {
	t.Helper()
	s, err := parseSpec(json.RawMessage(c.spec))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	src := filepath.Join(work, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"meson.build": c.build, "meson_options.txt": c.options} {
		if text == "" && name != "meson.build" {
			continue
		}
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	record, wrap := filepath.Join(work, "records.json"), filepath.Join(work, "oraclewrap.py")
	if err := os.WriteFile(wrap, []byte(oraclewrap), 0o644); err != nil {
		t.Fatal(err)
	}
	mode := "project"
	if s.call == "dependency" {
		mode = "dependency"
	}
	out, err := run(python(t, meson), work, wrap, record, mode, meson, "setup", filepath.Join(work, "b"), src)
	if err == nil && s.call != "dependency" {
		what := "--projectinfo"
		if s.call == "option" {
			what = "--buildoptions"
		}
		out, err = run(meson, work, "introspect", filepath.Join(work, "b"), what)
		if err == nil {
			return marshal(introspected(t, s, out))
		}
	}
	data, rerr := os.ReadFile(record)
	if rerr != nil && !os.IsNotExist(rerr) {
		t.Fatal(rerr)
	}
	vals, verr := recordedValues(s, data)
	if verr != nil {
		t.Fatal(verr)
	}
	if err != nil {
		msg := mesonError(out)
		return marshal(failure{Error: "error: " + msg, Line: failedLine(msg), Before: vals})
	}
	return marshal(vals)
}

// marshal is v as JSON.
func marshal(v any) string {
	j, _ := json.Marshal(v)
	return string(j)
}

// errorLine finds the line of meson.build an error names.
var errorLine = regexp.MustCompile(`^src/meson\.build:(\d+):`)

// failedLine is the line of meson.build the error msg names, or 0.
func failedLine(msg string) int {
	m := errorLine.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// run runs meson with args in dir and returns its output.
func run(meson, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(context.Background(), meson, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		return append(stdout.Bytes(), stderr.Bytes()...), err
	}
	return stdout.Bytes(), nil
}

// mesonError is the line of Meson's output that says ERROR, the oracle's
// paths dropped.
func mesonError(out []byte) string {
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, "ERROR") {
			return installPath.ReplaceAllString(strings.TrimSpace(l), "$1")
		}
	}
	return "meson failed"
}

// introspected is the project's or an option's answer to the spec.
func introspected(t *testing.T, s spec, out []byte) []string {
	t.Helper()
	if s.call == "project" {
		var p struct {
			Version         string `json:"version"`
			DescriptiveName string `json:"descriptive_name"`
		}
		if err := json.Unmarshal(out, &p); err != nil {
			t.Fatal(err)
		}
		if s.positional == 0 {
			return []string{p.DescriptiveName}
		}
		return []string{p.Version}
	}
	var opts []map[string]any
	if err := json.Unmarshal(out, &opts); err != nil {
		t.Fatal(err)
	}
	return optionAnswer(s, opts)
}

// optionAnswer is the spec's keyword of its user option among opts, as
// introspection lists options.
func optionAnswer(s spec, opts []map[string]any) []string {
	for _, o := range opts {
		if o["name"] == s.name && o["section"] == "user" {
			return scalarsOf(o[s.kwarg])
		}
	}
	return []string{}
}

// scalarsOf is a JSON value as the kind writes its values: a string as it
// is, a boolean as true or false, a number in decimal, and a list as each
// of its elements.
func scalarsOf(v any) []string {
	switch v := v.(type) {
	case nil:
		return []string{}
	case string:
		return []string{v}
	case bool:
		return []string{strconv.FormatBool(v)}
	case float64:
		return []string{strconv.FormatFloat(v, 'f', -1, 64)}
	case []any:
		out := []string{}
		for _, e := range v {
			out = append(out, scalarsOf(e)...)
		}
		return out
	}
	return []string{fmt.Sprint(v)}
}

// oraclewrap runs meson's main and records what the setup makes, one
// JSON line for each in the file argv[1] names: the top project()'s name,
// version and user options as introspection lists them, once project()
// returned; and in mode argv[2] "dependency", each dependency lookup's
// names and version requirement, as Meson hands its lookup them after
// checking their types, which it then makes not required, since no
// package is installed. argv[3] is the meson it stands for; the rest of
// the setup is Meson's own.
const oraclewrap = `import inspect, json, sys
from mesonbuild.interpreter import dependencyfallbacks
from mesonbuild.interpreter import interpreter
from mesonbuild import mintro, mesonmain
record = open(sys.argv[1], 'a')
project = interpreter.Interpreter.func_project
def projected(self, node, args, kwargs):
    out = project(self, node, args, kwargs)
    if not self.subproject:
        built = (self.build, self.backend) if 'builddata' in inspect.signature(mintro.list_buildoptions).parameters else ()
        options = [o for o in mintro.list_buildoptions(self.coredata, *built) if o.get('section') == 'user']
        record.write(json.dumps({'project': self.build.project_name, 'version': self.project_version, 'options': options}, default=str) + '\n')
        record.flush()
    return out
interpreter.Interpreter.func_project = projected
if sys.argv[2] == 'dependency':
    lookup = dependencyfallbacks.DependencyFallbacksHolder.lookup
    def recorded(self, kwargs, *args, **kw):
        record.write(json.dumps({'names': list(self.names), 'version': kwargs.get('version')}) + '\n')
        record.flush()
        kwargs = dict(kwargs)
        kwargs['required'] = False
        return lookup(self, kwargs, *args, **kw)
    dependencyfallbacks.DependencyFallbacksHolder.lookup = recorded
sys.argv = sys.argv[3:]
sys.exit(mesonmain.main())
`

// python is the interpreter the meson at path runs under, from its first
// line.
func python(t *testing.T, meson string) string {
	t.Helper()
	data, err := os.ReadFile(meson)
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(data), "\n")
	interpreter, ok := strings.CutPrefix(first, "#!")
	if !ok {
		t.Fatalf("%s starts with no #! line", meson)
	}
	return strings.Fields(interpreter)[0]
}

// recordedValues are the values of the spec s in what oraclewrap
// recorded, data: a dependency spec's from the lookups
// (dependencyValues), and a project() or option() spec's from the top
// project(), as introspection gives them.
func recordedValues(s spec, data []byte) ([]string, error) {
	var lookups, projects []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		switch {
		case strings.HasPrefix(line, `{"names"`):
			lookups = append(lookups, line)
		case strings.HasPrefix(line, `{"project"`):
			projects = append(projects, line)
		}
	}
	if s.call == "dependency" {
		return dependencyValues(s, []byte(strings.Join(lookups, "\n")))
	}
	if len(projects) == 0 {
		return []string{}, nil
	}
	var p struct {
		Project string           `json:"project"`
		Version string           `json:"version"`
		Options []map[string]any `json:"options"`
	}
	if err := json.Unmarshal([]byte(projects[0]), &p); err != nil {
		return nil, err
	}
	switch {
	case s.call == "option":
		return optionAnswer(s, p.Options), nil
	case s.positional == 0:
		return []string{p.Project}, nil
	}
	return []string{p.Version}, nil
}

// dependencyValues are the values of the spec s in the lines depwrap
// recorded, data: the first name each call looked up, for positional 0,
// which a call whose names Meson dropped to none does not have; or the
// version requirements of each call of the named dependency. The oracle
// answers no other spec.
func dependencyValues(s spec, data []byte) ([]string, error) {
	if s.positional != 0 && s.kwarg != "version" {
		return nil, fmt.Errorf("the oracle cannot answer the spec %s: it records the names and the version", s.written())
	}
	vals := []string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var d struct {
			Names   []string `json:"names"`
			Version any      `json:"version"`
		}
		if err := json.Unmarshal([]byte(line), &d); err != nil {
			return nil, err
		}
		switch {
		case s.positional == 0 && len(d.Names) > 0:
			vals = append(vals, d.Names[0])
		case s.positional == 0:
		case s.name == "" || len(d.Names) > 0 && d.Names[0] == s.name:
			vals = append(vals, scalarsOf(d.Version)...)
		}
	}
	return vals, nil
}
