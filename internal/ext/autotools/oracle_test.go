package autotools

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus testdata/oracle.txtar holds configure.ac files, each with a
// spec, the verdict the kind gives (literal, not literal, refused or no
// value) and what autoconf 2.69 and 2.72 made of the argument the spec
// names. Neither is in the CI image, so the oracle's answers are
// committed. TestRegenerateOracle writes them again from installs of
// autoconf 2.72, autoconf 2.69, automake 1.17 and pkgconf's pkg.m4 (as
// Debian 13 ships them):
//
//	ERRATA_AUTOTOOLS_ORACLE=<dir> go test ./internal/ext/autotools -run TestRegenerateOracle
//
// where <dir>/2.72 and <dir>/2.69 each hold an autoconf and its autom4te,
// <dir>/aclocal is automake's aclocal, which runs the autom4te of the
// version it runs for, and <dir>/acdir the directory aclocal finds pkg.m4
// in.
//
// The oracle's answer for AC_INIT is the PACKAGE_ variable of the
// configure script, since AC_INIT reads its arguments again; for
// PKG_CHECK_MODULES' modules the list the configure script hands pkg-config
// and for PKG_PROG_PKG_CONFIG's version its _pkg_min_version; for every
// other argument autoconf's --trace, which automake and aclocal read. A
// macro whose argument the configure script reads again has a second
// answer, under <version>-configure: what the configure script, run with
// --no-create, and its config.status read (configureAnswer). For the
// others that line says which program reads the trace instead. For the
// macros whose words name files, a third answer, under <version>-status,
// is the files config.status created when it ran (statusAnswer). The
// oracle's shells run with HOME set to oracleHome.

const corpusPath = "testdata/oracle.txtar"

// oracleCase is one case of the corpus.
type oracleCase struct {
	name, spec, ac, want string
	oracle               map[string][]string // by autoconf's version
	failed               map[string]string   // autoconf's error, by its version
}

// readCorpus reads the corpus's cases, in order.
func readCorpus(t *testing.T) (*txtar.Archive, []oracleCase) {
	t.Helper()
	a, err := txtar.ParseFile(corpusPath)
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
		c.spec = data
	case "ac":
		c.ac = data
	case "want":
		c.want = strings.TrimSpace(data)
	case "oracle":
		c.oracle, c.failed = map[string][]string{}, map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
			version, vals, _ := strings.Cut(line, " ")
			var vs []string
			if err := json.Unmarshal([]byte(vals), &vs); err != nil {
				c.failed[version] = vals
			}
			c.oracle[version] = vs
		}
	default:
		t.Fatalf("%s: a part %q the corpus does not have", c.name, part)
	}
}

// testdata goes to the public mirror, so no file of it names a home
// directory: the oracle's installs live under one, and the errors of m4
// and autom4te name the program's path. Planted break: a corpus line
// naming /home/.
func TestTestdataNamesNoHomeDirectory(t *testing.T) {
	homes := []string{"/home/", "/Users/"}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		homes = append(homes, home)
	}
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		for _, home := range homes {
			if i := bytes.Index(data, []byte(home)); i >= 0 {
				t.Errorf("%s:%d names the home directory %s", path, bytes.Count(data[:i], []byte("\n"))+1, home)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Every case's verdict is the one the corpus wants, and a literal value is
// what autoconf 2.69 and 2.72 both made of the argument, in the trace and
// in the configure script, and for a list of files the files
// config.status created; every trace answer has the configure script's
// beside it, and for a list of files config.status's too. Planted breaks:
// textLiteral passing the bytes of a name, which read files-defined-lower's
// [hello] as literal where config.status reads EVIL; scalarBytes holding a
// blank or ~, and wordBytes holding <, > or ~; m4VersionLiteral passing :
// or =, or a field of any length, and AC_PREREQ's version read as a
// scalar; textLiteral reading a prefix by scalarBytes; output not cutting
// a word at its first :; the scanner skipping comments, which read the
// AC_INIT in one; a configure answer of files-digits changed; one dropped;
// a status answer of files-punct-dot changed; one of links-digits dropped.
func TestOracle(t *testing.T) {
	_, cases := readCorpus(t)
	if len(cases) < 40 {
		t.Fatalf("the corpus holds %d cases", len(cases))
	}
	for _, c := range cases {
		reply := ext.Extract(t, c.spec, accepttest.File("configure.ac", c.ac))
		got, texts := verdict(t, c, cells(reply), reply.Values)
		if got != c.want {
			t.Errorf("%s: the kind's verdict is %s, the corpus wants %s:\n%s\n%s", c.name, got, c.want, c.ac, strings.Join(cells(reply), "\n"))
			continue
		}
		if got != "literal" {
			continue
		}
		for _, label := range c.answers(t) {
			got := texts
			if strings.HasSuffix(label, "-status") {
				got = outputs(texts)
			}
			if want := c.oracle[label]; !slices.Equal(got, want) {
				t.Errorf("%s: the kind reads %q, and autoconf %s %q:\n%s", c.name, got, label, want, c.ac)
			}
		}
	}
}

// answers are the labels of the case's answers a literal value must
// equal: each version's trace or script, its configure line and the files
// config.status created, but for a version that lacks the macro and a
// configure line that says the configure script does not read the
// argument. Against the files, each word counts as the file it names.
func (c oracleCase) answers(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, version := range []string{"2.69", "2.72"} {
		if strings.Contains(c.failed[version], "possibly undefined macro: "+specMacro(t, c.spec)) {
			continue // a macro this version of autoconf does not have
		}
		out = append(out, version)
		out = append(out, c.configureLabel(t, version)...)
		out = append(out, c.statusLabel(t, version)...)
	}
	return out
}

// statusLabel is the label of the files config.status created for
// version, for a macro whose words name files. It fails the test when
// autoconf traced an answer and the corpus holds no such answer beside it.
func (c oracleCase) statusLabel(t *testing.T, version string) []string {
	t.Helper()
	label := version + "-status"
	_, ok := c.oracle[label]
	_, failed := c.failed[version]
	switch {
	case ok:
		return []string{label}
	case !failed && createsFiles[specMacro(t, c.spec)]:
		t.Errorf("%s: autoconf %s traced an answer, and the corpus holds no answer of config.status beside it", c.name, version)
	}
	return nil
}

// outputs are the files config.status creates for words.
func outputs(words []string) []string {
	out := []string{}
	for _, w := range words {
		out = append(out, output(w))
	}
	return out
}

// configureLabel is the label of the configure script's answer for
// version when a literal value must equal it. It fails the test when
// autoconf traced an answer and the corpus holds no configure answer
// beside it.
func (c oracleCase) configureLabel(t *testing.T, version string) []string {
	t.Helper()
	label := version + "-configure"
	_, ok := c.oracle[label]
	_, failed := c.failed[version]
	macro := specMacro(t, c.spec)
	_, script := scriptReaders[macro]
	_, trace := readsTrace[macro]
	switch {
	case !ok && !failed && (script || trace):
		t.Errorf("%s: autoconf %s traced an answer, and the corpus holds no configure answer beside it", c.name, version)
	case ok && !strings.HasPrefix(c.failed[label], "none: "):
		return []string{label}
	}
	return nil
}

// verdict is the kind's verdict on a case from its reply's cells, and the
// texts of its values as the oracle writes them: a module list's names,
// comparisons and versions one by one.
func verdict(t *testing.T, c oracleCase, cs []string, values []wire.Value) (string, []string) {
	t.Helper()
	switch {
	case strings.HasPrefix(cs[0], "error: "):
		return "refused", nil
	case strings.HasPrefix(cs[0], "no value: "):
		return "no value", nil
	}
	var texts []string
	for _, v := range values {
		if v.NotLiteral {
			return "not literal", nil
		}
		texts = append(texts, *v.Text)
		if strings.HasPrefix(specMacro(t, c.spec), "PKG_CHECK_") && v.Condition != nil {
			texts = append(texts, strings.Fields(*v.Condition)...)
		}
	}
	return "literal", texts
}

// specMacro is the macro a spec names.
func specMacro(t *testing.T, spec string) string {
	t.Helper()
	var s struct{ Macro string }
	if err := json.Unmarshal([]byte(spec), &s); err != nil {
		t.Fatal(err)
	}
	return s.Macro
}

// TestRegenerateOracle writes the corpus's oracle answers again, from the
// installs ERRATA_AUTOTOOLS_ORACLE names (see the top of this file). It
// skips without it, as in CI.
func TestRegenerateOracle(t *testing.T) {
	dir := os.Getenv("ERRATA_AUTOTOOLS_ORACLE")
	if dir == "" {
		t.Skip("ERRATA_AUTOTOOLS_ORACLE names no installs of autoconf")
	}
	a, cases := readCorpus(t)
	answers := make([]string, len(cases))
	t.Run("cases", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				var b strings.Builder
				for _, version := range []string{"2.69", "2.72"} {
					trace, script, status := ask(t, dir, version, c)
					b.WriteString(version + " " + trace + "\n")
					if script != "" {
						b.WriteString(version + "-configure " + script + "\n")
					}
					if status != "" {
						b.WriteString(version + "-status " + status + "\n")
					}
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
}

// installPath is the path of a program before its name in an error line,
// as m4 writes its own in "/usr/bin/m4:configure.ac:2: ...". ask drops it,
// since the corpus is published and the path names where the oracle's
// installs live, a user's home among them.
var installPath = regexp.MustCompile(`[^\s:]*/(m4|autom4te|autoconf|aclocal):`)

// ask is what autoconf version made of the case's argument, as a JSON list
// of strings, or the first line of its error; the configure script's
// answer, or "" for a macro whose first answer is the script's; and the
// files config.status creates, or "" for a macro whose words name none.
// aclocal
// failing is no answer: autoconf runs without the macros it copies, and
// its error, if any, is the answer.
func ask(t *testing.T, dir, version string, c oracleCase) (string, string, string) {
	t.Helper()
	var s struct{ Macro, Argument string }
	if err := json.Unmarshal([]byte(c.spec), &s); err != nil {
		t.Fatal(err)
	}
	if s.Argument == "" {
		s.Argument = macros[s.Macro][0].name
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "configure.ac"), []byte(c.ac), 0o644); err != nil {
		t.Fatal(err)
	}
	autom4te := filepath.Join(dir, version, "autom4te")
	if _, err := os.Stat(autom4te); err != nil {
		t.Fatalf("aclocal runs autom4te: %v", err)
	}
	_, _ = runEnv(t, work, []string{"AUTOM4TE=" + autom4te}, filepath.Join(dir, "aclocal"), "--system-acdir="+filepath.Join(dir, "acdir"))
	// aclocal copies no macro pkg.m4 defines with m4_defun, such as
	// PKG_PREREQ, so pkg.m4 is included whole.
	include := "m4_include([" + filepath.Join(dir, "acdir", "pkg.m4") + "])\n"
	f, err := os.OpenFile(filepath.Join(work, "aclocal.m4"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(include); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	autoconf := filepath.Join(dir, version, "autoconf")
	if out, err := run(t, work, autoconf, "-o", "configure"); err != nil {
		first, _, _ := strings.Cut(out, "\n")
		return "error: " + installPath.ReplaceAllString(first, "$1:"), "", ""
	}
	vals := answer(t, work, autoconf, s.Macro, s.Argument)
	out, _ := json.Marshal(vals)
	return string(out), configureAnswer(t, work, s.Macro, vals), statusAnswer(t, work, s.Macro, vals)
}

// answer reads the oracle's answer for macro's argument from the configure
// script in work, or from autoconf's trace.
func answer(t *testing.T, work, autoconf, macro, argument string) []string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(work, "configure"))
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case macro == "AC_INIT":
		return []string{shellVar(t, script, initVars[argument])}
	case macro == "PKG_PROG_PKG_CONFIG":
		var out []string
		for _, l := range submatches(script, `(?m)^\s*(_pkg_min_version=.*)$`) {
			out = append(out, shellVar(t, []byte(l), "_pkg_min_version"))
		}
		return out
	case argument == "modules":
		var out []string
		for _, l := range dedupe(submatches(script, `\(\$PKG_CONFIG --exists --print-errors "([^"]*)"\)`)) {
			out = append(out, strings.FieldsFunc(l, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })...)
		}
		return out
	}
	place := argPlace(macro, argument)
	trace, _ := run(t, work, autoconf, "--trace="+macro+":<<<$"+place+">>>")
	vals := submatches([]byte(trace), `(?s)<<<(.*?)>>>`)
	if kind(macro, argument) == words {
		var out []string
		for _, v := range vals {
			out = append(out, strings.Fields(v)...)
		}
		return out
	}
	return vals
}

var initVars = map[string]string{
	"package": "PACKAGE_NAME", "version": "PACKAGE_VERSION", "bug-report": "PACKAGE_BUGREPORT",
	"tarname": "PACKAGE_TARNAME", "url": "PACKAGE_URL",
}

// shellVar is the value the configure script's assignment of name gives,
// read by sh, or what sh wrote on its error output.
func shellVar(t *testing.T, script []byte, name string) string {
	t.Helper()
	line := submatches(script, `(?m)^(`+name+`=.*)$`)
	if len(line) == 0 {
		return "(not set)"
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", line[0]+`; printf %s "$`+name+`"`)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "HOME="+oracleHome)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil || errs.Len() > 0 {
		return "(sh: " + strings.TrimSpace(errs.String()) + ")"
	}
	return out.String()
}

// oracleHome is the home directory the oracle's shells run with, where ~
// goes: the corpus is published, and the user's own names where they
// live.
const oracleHome = "/oracle-home"

func argPlace(macro, argument string) string {
	for _, a := range macros[macro] {
		if a.name == argument {
			return string(rune('1' + a.pos))
		}
	}
	return "1"
}

func kind(macro, argument string) int {
	for _, a := range macros[macro] {
		if a.name == argument {
			return a.kind
		}
	}
	return scalar
}

func submatches(data []byte, pattern string) []string {
	var out []string
	for _, m := range regexp.MustCompile(pattern).FindAllSubmatch(data, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

func dedupe(xs []string) []string {
	var out []string
	for _, x := range xs {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// run runs a program in dir and returns what it wrote.
func run(t *testing.T, dir, prog string, args ...string) (string, error) {
	t.Helper()
	return runEnv(t, dir, nil, prog, args...)
}

// runEnv runs a program in dir, with env added to the environment, and
// returns what it wrote.
func runEnv(t *testing.T, dir string, env []string, prog string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), prog, args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "HOME="+oracleHome), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}
