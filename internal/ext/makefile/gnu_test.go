package makefile

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The GNU make manual's examples of setting variables, each read as the
// manual says make reads it: a simple variable expanded where it is set, a
// recursive one that refers to another not literal, the blanks before a
// comment kept, += with a space, a substitution reference and a computed
// name resolved, and a value of the environment, the shell or a function
// not literal. Planted breaks: collapse keeping the blanks before a
// continuation; stop taking a # inside a reference; appended adding no
// space; patsubst replacing every %; setValue reading ?= as =.
func TestTheManualsVariables(t *testing.T) {
	for _, c := range []struct{ text, variable, want string }{
		// 6.2, The Two Flavors of Variables.
		{"x := foo\ny := $(x) bar\nx := later\n", "y", "foo bar@2"},
		{"x := foo\ny := $(x) bar\nx := later\n", "x", "later@3"},
		{"foo = $(bar)\nbar = $(ugh)\nugh = Huh?\n", "foo", "$(bar)@1! [as make expands it where it uses it, since it refers to other variables]"},
		{"foo = $(bar)\nbar = $(ugh)\nugh = Huh?\n", "ugh", "Huh?@3"},
		{"nullstring :=\nspace := $(nullstring) # end of the line\n", "space", " @2"},
		{"dir := /foo/bar    # directory to put the frobs in\n", "dir", "/foo/bar    @1"},
		{"FOO ?= bar\n", "FOO", "bar@1! [unless the environment or make's defaults set FOO, which ?= keeps]"},
		{"FOO = baz\nFOO ?= bar\n", "FOO", "baz@1"},
		// 3.3, a # inside a reference starts no comment.
		{"V = $(A#B) x # c\n", "V", "$(A#B) x @1! [as make expands it where it uses it, since it refers to other variables]"},
		// 6.3.1, Substitution References.
		{"foo := a.o b.o l.a c.o\nbar := $(foo:.o=.c)\n", "bar", "a.c b.c l.a c.c@2"},
		{"foo := a.o b.o l.a c.o\nbar := $(foo:%.o=%.c)\n", "bar", "a.c b.c l.a c.c@2"},
		// 6.3.2, Computed Variable Names.
		{"x = y\ny = z\na := $($(x))\n", "a", "z@3"},
		{"x = variable1\nvariable2 := Hello\ny = $(subst 1,2,$(x))\nz = y\na := $($($(z)))\n", "a", "@5! [as $(subst ...) computes it]"},
		// 6.6, Appending More Text to Variables.
		{"objects = main.o foo.o bar.o utils.o\nobjects += another.o\n", "objects", "main.o foo.o bar.o utils.o another.o@2"},
		{"variable := value\nvariable += more\n", "variable", "value more@2"},
		{"CFLAGS = $(includes) -O\nCFLAGS += -pg\n", "CFLAGS", "$(includes) -O -pg@2! [as make expands it where it uses it, since it refers to other variables]"},
		{"CFLAGS += -pg\n", "CFLAGS", "-pg@1! [unless the environment or make's defaults set CFLAGS, which += appends to]"},
		// 3.1, line continuation outside a recipe.
		{"var := one$\\\n       word\n", "var", "oneword@1"},
		{"x = a \\\n   b\n", "x", "a b@1"},
		// The shell, a function and the environment.
		{"v := $(shell git describe)\n", "v", "@1! [as $(shell ...) computes it]"},
		{"v != git describe\n", "v", "git describe@1! [as the shell prints it: != runs git describe]"},
		{"v := $(wildcard *.c)\n", "v", "@1! [as $(wildcard ...) computes it]"},
		{"v := $(HOME)/bin\n", "v", "/bin@1! [as the environment or make's defaults set HOME, which no file read sets]"},
		{"x = a$$b\n", "x", "a$b@1"},
		{"h := \\#x\n", "h", "#x@1"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.text, c.variable, got, c.want)
		}
	}
}

// What can make a value another than the file writes is not literal: a
// conditional around the line, an override, a target-specific value,
// which comes with its targets as its condition, and an eval, which makes
// every value unknown. An undefine leaves no value. Planted breaks: set
// ignoring condWhy; call reading eval as any other function.
func TestWhatMakeMayResolveOtherwise(t *testing.T) {
	for _, c := range []struct{ text, variable, want string }{
		{"ifeq ($(OS),Windows_NT)\nEXE = .exe\nendif\n", "EXE", ".exe@2! [if the conditional at Makefile:1 reads this line]"},
		{"V = 1\nifdef CI\nV = 2\nendif\nV = 3\n", "V", "3@5"},
		{"override CFLAGS = -g\nCFLAGS = -O2\n", "CFLAGS", "-g@1"},
		{"CFLAGS = -O2\noverride CFLAGS += -g\n", "CFLAGS", "-O2 -g@2! [unless the command line sets CFLAGS, which the override += at Makefile:2 appends to]"},
		{"CFLAGS = -O2\nprog: CFLAGS = -g\n", "CFLAGS", "-O2@1 | -g@2! [for prog and their prerequisites, in their recipes]"},
		{"%.o: CFLAGS += -fPIC\n", "CFLAGS", "-fPIC@1! [for %.o and their prerequisites, in their recipes]"},
		{"V = 1\n$(eval V = 2)\n", "V", "1@1! [$(eval ...) at Makefile:2 can define any variable or rule]"},
		{"V = 1\nundefine V\n", "V", "no value: the undefine at Makefile:2 removes V"},
		{"V = 1\nundefine V\nV ?= 2\n", "V", "2@3"},
		{"X = 1\n", "V", "error: no file read sets V, so its value is the environment's or make's own default, which errata cannot see"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.text, c.variable, got, c.want)
		}
	}
}

// A variable whose name is computed from a variable no file sets, or by a
// function, may be any variable, so every value after it is not literal;
// so is every value after a line that sets how make reads, and a name
// that expands to nothing stops make. Planted break: varName passing an
// unknown name.
func TestComputedNames(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"N = V\n$(N) = 1\n", "1@2"},
		{"$(shell echo V) = 1\nV = 2\n", "2@2! [Makefile:1 sets a variable whose name is computed as $(shell ...) computes it]"},
		{"$(E) = 1\nV = 2\n", "2@2! [Makefile:1 sets a variable whose name is computed as the environment or make's defaults set E, which no file read sets]"},
		{".RECIPEPREFIX = >\nV = 2\n", "2@2! [Makefile:1 sets .RECIPEPREFIX, which changes how make reads the lines after it]"},
		{"MAKEFLAGS += -R\nV = 2\n", "2@2! [Makefile:1 sets MAKEFLAGS, which changes how make reads the lines after it]"},
		{"E :=\n$(E) = 1\nV = 2\n", "error: Makefile:2: a variable with an empty name, which make stops on"},
	} {
		if got := strings.Join(read(t, c.text, "V"), " | "); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
	for name, want := range map[string]bool{"A_1": true, "_a": true, "1A": false, "A-B": false, "": false} {
		if identifier(name) != want {
			t.Errorf("identifier(%q) is %v", name, !want)
		}
	}
}

// A define's body is the variable's value, its lines joined by newlines,
// and define with an operator sets the variable as that operator does; a
// nested define is no shape the kind reads, so its value is not literal.
// Planted break: defineBody leaving out the nesting of define.
func TestDefine(t *testing.T) {
	for _, c := range []struct{ text, variable, want string }{
		{"define two-lines\necho foo\necho bar\nendef\n", "two-lines", "echo foo\necho bar@1"},
		{"define V :=\na\ndefine W\nb\nendef\nendef\n", "V", "a\ndefine W\nb\nendef@1"},
		{"X = 1\ndefine V :=\n$(X) \\\n  2\nendef\n", "V", "1 2@2"},
		{"define V\n", "V", "error: Makefile:1: the define has no endef, which make stops on"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.text, c.variable, got, c.want)
		}
	}
}

// targetCells are the cells of a target's prerequisites, or with recipe its
// recipe lines that match it.
func targetCells(t *testing.T, text, target, recipe string) []string {
	t.Helper()
	spec := `{"target":"` + target + `"`
	if recipe != "" {
		spec += `,"recipe":"` + recipe + `"`
	}
	return cells(ext.Extract(t, spec+"}", accepttest.File("Makefile", text)))
}

// The prerequisites of a target: each word of its rules, a rule with a
// recipe before the rules read before it as make holds them, order-only
// ones after the others, a static pattern rule's made from the stem, and
// a computed one not literal, nor one make expands into files, as a
// wildcard or an archive's members. Planted breaks: prereqValues appending a
// rule with a recipe; staticPattern replacing no %; gnuGlobbed passing
// a wildcard or an archive.
func TestPrerequisites(t *testing.T) {
	for _, c := range []struct{ text, target, want string }{
		{"build: a b\n", "build", "a@1 | b@1"},
		{"t: a\nt: b\n\techo\n", "t", "b@2 | a@1"},
		{"t: a | o\nt: b\n", "t", "a@1 | b@2 | o@1 [order-only]"},
		{"objects = foo.o bar.o\n$(objects): %.o: %.c\n", "bar.o", "bar.c@2"},
		{"SRC = a.c\nt: $(SRC:.c=.o)\n", "t", "a.o@2"},
		{"t: $(wildcard *.c)\n", "t", "$(wildcard *.c)@1! [as $(wildcard ...) computes it]"},
		{"t: *.c x\n", "t", "*.c@1! [as make expands the wildcard or archive member in it] | x@1"},
		{"t: lib(a.o b.o) | o\n", "t", "lib(a.o@1! [as make expands the wildcard or archive member in it] | b.o)@1! [as make expands the wildcard or archive member in it] | o@1 [order-only]"},
		{"t: a\n", "u", "no value: no rule names u; make may still make it from an implicit rule"},
		{"t:\n", "t", "no value: the rules of t name no prerequisite"},
		{"t:: a\nt:: b\n", "t", "a@1 | b@2"},
		{"t: a\nt:: b\n", "t", "error: Makefile:2: t has both : and :: rules, which make stops on"},
	} {
		if got := strings.Join(targetCells(t, c.text, c.target, ""), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.text, c.target, got, c.want)
		}
	}
}

// The recipe lines of a target that match a pattern, as make hands them to
// the shell: $$ a $, a continuation kept with the next line's tab dropped,
// a reference not literal, the last rule's recipe for a target of single
// colons, and a recipe after a ;, with the blank after the ; that make
// keeps. Planted breaks: addRecipe keeping the
// tab of a continuation; recipeValues reading every rule of a single-colon
// target.
func TestRecipes(t *testing.T) {
	for _, c := range []struct{ text, target, recipe, want string }{
		{"lint:\n\tgo run x@v1 \\\n\t  ./...\n\t@echo $$HOME\n", "lint", ".", "go run x@v1 \\\n  ./...@2 | @echo $HOME@4"},
		{"lint:\n\tgolangci-lint run\n\techo $(V)\n", "lint", "echo", "echo $(V)@3! [as make expands it when it runs the recipe of lint]"},
		{"t: ; echo one\nt:\n\techo two\n", "t", "echo", "echo two@3"},
		{"t: ; echo one\n", "t", "echo", " echo one@1"},
		{"t:\n# a comment\n\n\techo a\nV = 1\n\techo b\n", "t", "echo", "error: Makefile:6: a recipe line before the first rule, which make stops on"},
		{"t:\n\techo a\n", "t", "^go", "no value: no recipe line of t matches ^go"},
		{"t:\nifdef CI\n\techo ci\nendif\n", "t", "echo", "echo ci@3! [if the conditional at Makefile:2 reads this line]"},
	} {
		if got := strings.Join(targetCells(t, c.text, c.target, c.recipe), " | "); got != c.want {
			t.Errorf("%q, %s: got %q, want %q", c.text, c.target, got, c.want)
		}
	}
}

// An include is read where it stands, from the directory make runs in; an
// include errata does not send or that is not there makes every value
// unknown, saying what to add. An include of a pattern reads the files it
// matches in sorted order, as make globs it, but no hidden file; one whose
// matches errata cannot know it sent makes every value unknown. Planted
// breaks: include reading from the root rather than the Makefile's
// directory; listed ignoring a pattern; includeGlob reading the files in
// reverse order; includeGlob reading hidden files; listedPattern taking
// any pattern; covers taking no pattern.
func TestIncludes(t *testing.T) {
	for _, c := range []struct {
		files    []string
		includes string
		want     string
	}{
		{[]string{"Makefile", "V = 1\ninclude inc.mk\n", "inc.mk", "V += 2\n"}, `["inc.mk"]`, "1 2@1"},
		{[]string{"Makefile", "include inc.mk\nV = 3\n", "inc.mk", "V = 2\n"}, `["inc.mk"]`, "3@2"},
		{[]string{"sub/Makefile", "-include ../mk/v.mk\n", "mk/v.mk", "V = 4\n"}, `["mk/*.mk"]`, "4@1"},
		{[]string{"Makefile", "V = 1\ninclude inc.mk\n"}, `[]`, "1@1! [Makefile:2 includes inc.mk, which the entry does not send: add inc.mk to includes]"},
		{[]string{"Makefile", "V = 1\n-include local.mk\n"}, `["local.mk"]`, "1@1"},
		{[]string{"Makefile", "V = 1\n-include mk/local.mk\n"}, `["mk/*.mk"]`, "1@1"},
		{[]string{"Makefile", "V = 1\ninclude /etc/x.mk\n"}, `[]`, `1@1! [Makefile:2: the path "/etc/x.mk" names a file outside the repository, which errata never reads]`},
		{[]string{"Makefile", "V = 1\ninclude ../x.mk\n"}, `[]`, `1@1! [Makefile:2: the path "../x.mk" names a file outside the repository, which errata never reads]`},
		{[]string{"Makefile", "V = 1\ninclude inc.mk\ninc.mk:\n\tcp a inc.mk\n", "inc.mk", ""}, `["inc.mk"]`, "1@1! [make may make inc.mk before it reads it, from Makefile:3]"},
		{[]string{"Makefile", "V = 1\n", "makefile", "V = 2\n"}, `[]`, "error: make reads makefile, which is there, before Makefile"},
		{[]string{"Makefile", "include mk/*.mk\n", "mk/b.mk", "V = b\n", "mk/a.mk", "V = a\n"}, `["mk/*.mk"]`, "b@1"},
		{[]string{"Makefile", "include mk/a*.mk\n", "mk/b.mk", "V = b\n", "mk/a.mk", "V = a\n"}, `["mk/*.mk"]`, "a@1"},
		{[]string{"Makefile", "V = 0\n-include mk/*.mk\n", "mk/.a.mk", "V = a\n"}, `["mk/*.mk"]`, "0@1"},
		{[]string{"Makefile", "V = 0\ninclude mk/*.mk\n", "mk/a.mk", "V = a\n"}, `["mk/a.mk"]`, "0@1! [Makefile:2 includes mk/*.mk, whose matches errata cannot list unless includes names that pattern or mk/*]"},
	} {
		var fs []wire.File
		for i := 0; i < len(c.files); i += 2 {
			fs = append(fs, accepttest.File(c.files[i], c.files[i+1]))
		}
		if got := strings.Join(cells(ext.Extract(t, `{"variable":"V","includes":`+c.includes+`}`, fs...)), " | "); got != c.want {
			t.Errorf("%q: got %q, want %q", c.files, got, c.want)
		}
	}
}

// What make stops on, or the plugin cannot read as make does, is an error
// that names the file and line. Planted break: checkText passing a lone
// CR.
func TestRefusals(t *testing.T) {
	for text, want := range map[string]string{
		"V = 1\r2\n":           "Makefile:1: the line holds a CR that ends no line",
		"\ufeffV = 1\n":        "starts with a byte order mark",
		"V = \x00\n":           "Makefile:1: the line holds a NUL",
		"V = 1\nfoo\n":         "Makefile:2: a line that is no rule, assignment or directive",
		"ifdef X\nV = 1\n":     "the conditional opened at Makefile:1 has no endif",
		"endif\n":              "Makefile:1: an endif with no conditional open",
		"V := $(X\n":           "Makefile:1: the reference $(X is never closed",
		"V = $(V)\nW := $(V)":  "Makefile:2: the variable V refers to itself",
		"V = 1\n$(error no)\n": "Makefile:2: make stops at $(error ...)",
		"ifeq a b\nendif\n":    "Makefile:1: ifeq compares no (a,b) or two quoted strings",
	} {
		if got := strings.Join(read(t, text, "V"), ""); !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want an error holding %q", text, got, want)
		}
	}
}

// What GNU make 4.4.1 holds where the #59 verify-4 review's corpus found
// the kind reading otherwise, each row run against make: .EXTRA_PREREQS
// adds its final value to every target, a rule read before it or a target
// that sets it of its own included, and a target with no rule or no
// prerequisite of its own, which make's database gives them (the #59
// verify-5 review's x09); a define of any shape but a name, a body with no
// line that starts with define or endef, and a plain endef, which make
// reads one way where it reads the branch and another where it skips it,
// so it stops in some environment (verify-5's e02, e08, e13 and e16, the
// last row the shape it reads alike); and a newline an expansion leaves in
// a prerequisite stays in its name. Planted breaks: extraWhy giving
// nothing; scope passing .EXTRA_PREREQS over; targetValues leaving
// extraWhy out of a target no rule names; defineShape passing a body line,
// passing an endef with more after it, and passing a define with no name;
// prereqs passing a newline. Last, a target-specific assignment with a ;
// keeps it and what follows in its value, as make does, and opens no
// recipe (a fuzz find of the fix-5 seat: rule giving no context there);
// planted break: rule dropping the text after the ;.
func TestGNUHoldsAsItMakes(t *testing.T) {
	for _, c := range []struct {
		text, target, variable, want string
	}{
		{"t: a\n.EXTRA_PREREQS = x\n", "t", "", "a@1! [with the prerequisites .EXTRA_PREREQS at Makefile:2 adds]"},
		{"t: .EXTRA_PREREQS = x\nt: a\n", "t", "", "a@2! [with the prerequisites .EXTRA_PREREQS at Makefile:1 adds]"},
		{"t1: p\nt1 t2: private .EXTRA_PREREQS = x\n", "t2", "", "error: no rule read names t2, and with the prerequisites .EXTRA_PREREQS at Makefile:2 adds"},
		{"t1:\n.EXTRA_PREREQS = x\n", "t1", "", "error: the rules of t1 name no prerequisite, and with the prerequisites .EXTRA_PREREQS at Makefile:2 adds"},
		{"t1:\nt2: V = x\n", "t2", "", "no value: no rule names t2; make may still make it from an implicit rule"},
		{"ifeq (a,b)\ndefine X\nendef extra\nendif\nV = 1\n", "", "V", "1@5! [the define at Makefile:2 is of a form errata does not read (its endef at line 3 holds more than endef), which GNU make may end at another line in a branch it skips]"},
		{"ifeq (a,b)\ndefine X\nendef # c\nendif\nV = 1\n", "", "V", "1@5! [the define at Makefile:2 is of a form errata does not read (its endef at line 3 holds more than endef), which GNU make may end at another line in a branch it skips]"},
		{"ifeq ($(V1),a)\ndefine X\nendef#c\nendif\nV2 = 1\nendef\nendif\nV = 2\n", "", "V", "2@8! [the define at Makefile:2 is of a form errata does not read (its line 3 starts with endef), which GNU make may end at another line in a branch it skips]"},
		{"ifeq ($(V1),a)\ndefine X\n\tendef\nendif\nV2 = 1\nendef\nendif\nV = 2\n", "", "V", "2@8! [the define at Makefile:2 is of a form errata does not read (its line 3 starts with endef), which GNU make may end at another line in a branch it skips]"},
		{"ifeq ($(V1),a)\ndefine X\ndefine Y\nendef\nendif\nV2 = 1\nendef\nendif\nV = 2\n", "", "V", "2@9! [the define at Makefile:2 is of a form errata does not read (its line 3 starts with define), which GNU make may end at another line in a branch it skips]"},
		{"ifeq ($(V1),a)\ndefine X\n define\nendef\nendif\nV2 = 1\nendef\nendif\nV = 2\n", "", "V", "2@9! [the define at Makefile:2 is of a form errata does not read (its line 3 starts with define), which GNU make may end at another line in a branch it skips]"},
		{"ifeq ($(V1),a)\ndefine\nendef\nendif\nV = 2\n", "", "V", "2@5! [the define at Makefile:2 is of a form errata does not read (it names no variable), which GNU make may end at another line in a branch it skips]"},
		{"define X\nx\nendef extra\nV = 1\n", "", "V", "1@4! [the endef at Makefile:3 of the define at Makefile:1 holds more than endef and a comment, which make reports]"},
		{"ifeq ($(V1),a)\ndefine X =\n  d # e\n\tY = define\nendef \t\nendif\nV = 1\n", "", "V", "1@7"},
		{"t1: V = a;b\n", "", "V", "a;b@1! [for t1 and their prerequisites, in their recipes]"},
		{":0=;\nV = 1\n", "", "V", "1@2"},
		{"define V1\nx\ny\nendef\nt1: $(V1)\n", "t1", "", "x@5! [as make keeps a newline the expansion leaves inside a prerequisite's name] | y@5! [as make keeps a newline the expansion leaves inside a prerequisite's name]"},
	} {
		got := ""
		if c.target != "" {
			got = strings.Join(targetCells(t, c.text, c.target, ""), " | ")
		} else {
			got = strings.Join(read(t, c.text, c.variable), " | ")
		}
		if got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.text, got, c.want)
		}
	}
}
