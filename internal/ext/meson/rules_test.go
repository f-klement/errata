package meson

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// rule is a file, a spec and the cells the kind reads from it.
type rule struct {
	spec, text string
	want       []string
}

func checkRules(t *testing.T, rules map[string]rule) {
	t.Helper()
	for name, r := range rules {
		got := cellsOf(t, r.spec, r.text)
		if strings.Join(got, "\n") != strings.Join(r.want, "\n") {
			t.Errorf("%s: got\n  %s\nwant\n  %s", name, strings.Join(got, "\n  "), strings.Join(r.want, "\n  "))
		}
	}
}

const version = `{"call": "project", "kwarg": "version"}`

const dep = `{"call": "dependency", "kwarg": "version", "name": "z"}`

// optO is the spec of the value of the option o.
const optO = `{"call": "option", "kwarg": "value", "name": "o"}`

// The kind reads a literal value at its line and gives each value it
// cannot read as Meson would as not literal, with the reason. Planted
// breaks, each failing its row: ifblock not marking its body;
// foreachblock not marking its body; e1 not marking a branch of ?:; the
// right of and not marked; read not marking calls after subdir_done();
// argumentOf passing a keyword argument given twice; escape decoding \x
// as literal; matches passing a name that is not literal; scalars naming
// an escape for an integer past 64 bits; typeWhy passing an integer
// version; versionWhy passing an array of one. An error() ends the
// reading: the values before it stay literal, as the rows "error" and
// "error in if" show.
func TestRules(t *testing.T) {
	checkRules(t, map[string]rule{
		"literal":       {version, "project('p',\n  version: '1.2')\n", []string{"c:2=1.2 [version]"}},
		"multiline":     {version, "project('p', version: '1.\n2')\n", []string{"c:1=1.\n2 [version]"}},
		"sum":           {version, "project('p', version: '1' + '.2')\n", []string{"c:1='1' + '.2' [version] (an expression Meson evaluates, which errata does not) not literal"}},
		"inside if":     {dep, "if x\n  dependency('z', version: '1')\nendif\n", []string{"c:2='1' [version] (inside if) not literal"}},
		"foreach":       {dep, "foreach x : y\n  dependency('z', version: '1')\nendforeach\n", []string{"c:2='1' [version] (inside foreach) not literal"}},
		"ternary":       {dep, "d = x ? dependency('z', version: '1') : 2\n", []string{"c:1='1' [version] (in a branch of ?:) not literal"}},
		"and":           {dep, "d = x and dependency('z', version: '1').found()\n", []string{"c:1='1' [version] (after and) not literal"}},
		"subdir done":   {dep, "subdir_done()\ndependency('z', version: '1')\n", []string{"c:2='1' [version] (after subdir_done()) not literal"}},
		"twice":         {version, "project('p', version: '1', version: '2')\n", []string{"c:1='2' [version] (the keyword argument is given more than once) not literal"}},
		"hex escape":    {version, "project('p', version: '\\x31')\n", []string{"c:1='\\x31' [version] (the string at line 1, with an escape outside the model, which Meson's lexer may refuse) not literal"}},
		"fstring":       {version, "project('p', version: f'1')\n", []string{"c:1=f'1' [version] (an expression Meson evaluates, which errata does not) not literal"}},
		"name var":      {dep, "dependency(n, version: '1')\n", []string{"c:1='1' [version] (its name is not literal) not literal"}},
		"in an array":   {dep, "x = [dependency('z', version: '1')]\n", []string{"c:1=1 [version]"}},
		"version type":  {version, "project('p', version: 42)\n", []string{"c:1=42 [version] (a version Meson refuses: it takes a string) not literal"}},
		"version array": {version, "project('p', version: ['1.0'])\n", []string{"c:1=['1.0'] [version] (an array, which project()'s version takes only of a File) not literal"}},
		"error":         {version, "project('p', version: '1')\nerror('stop')\n", []string{"c:1=1 [version]"}},
		"error in if":   {version, "project('p', version: '1')\nif x\n  error('stop')\nendif\n", []string{"c:1=1 [version]"}},
		"no value":      {version, "project('p')\n", []string{"no value: no call of project in c gives a value of its keyword argument version"}},
	})
}

// A file Meson would not parse makes the kind refuse it, naming the line,
// or only the file for bytes that are not UTF-8.
// Planted breaks, each failing its row: lex passing a double quote; e1
// passing a nested ternary; read passing bytes that are not UTF-8.
func TestAFileMesonRefusesIsAnError(t *testing.T) {
	for text, want := range map[string]string{
		"project(\"p\")\n":             "c:1: ",
		"x = \"a\"'\n":                 "c:1: ",
		"x = a ? b ? c : d : e\n":      "c:1: ",
		"project(version: '1', 'p')\n": "c:1: ",
		"project('p\\\n')\n":           "c:1: ",
		"project('\xff')\n":            "c: ",
		"project('p',\n":               "c:",
	} {
		got := cellsOf(t, version, text)
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: "+want) {
			t.Errorf("%q: got %q, want an error at %s", text, got, want)
		}
	}
}

// An options file's value is literal only when the request carries the
// meson.build beside it and that file's project() gives no
// default_options that may set the option, since a setup takes those
// over the declared default. Planted breaks, each failing its row:
// optionsWhy passing a request without the meson.build;
// defaultsModelWhy passing default_options that name the option.
func TestOptionDefaults(t *testing.T) {
	options := accepttest.File("sub/meson_options.txt", "option('o', type: 'string', value: 'x')\n")
	for name, r := range map[string]struct {
		build string
		want  string
	}{
		"no meson.build": {"", "sub/meson_options.txt:1='x' [value] (the request carries no meson.build beside the file, whose project() default_options may set the option) not literal"},
		"no defaults":    {"project('p')\n", "sub/meson_options.txt:1=x [value]"},
		"other defaults": {"project('p', default_options: ['warning_level=2'])\n", "sub/meson_options.txt:1=x [value]"},
		"defaults":       {"project('p', default_options: ['o=b'])\n", "sub/meson_options.txt:1='x' [value] (project()'s default_options, which set the option) not literal"},
		"subproject key": {"project('p', default_options: [':o=b'])\n", "sub/meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options entry \":o=b\", which names no option() of the options file and no builtin the model takes, which Meson refuses) not literal"},
		"dict":           {"project('p', default_options: {'o': 'b'})\n", "sub/meson_options.txt:1='x' [value] (the meson.build beside the file: project()'s default_options, which errata cannot read) not literal"},
	} {
		files := []wire.File{options}
		if r.build != "" {
			files = append(files, accepttest.File("sub/meson.build", r.build))
		}
		got := cells(ext.Extract(t, optO, files...))
		if strings.Join(got, "\n") != r.want {
			t.Errorf("%s: got %q, want %q", name, got, r.want)
		}
	}
}
