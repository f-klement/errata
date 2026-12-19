package makefile

import (
	"strings"
	"testing"
)

// A value make reads otherwise once the environment sets a variable a
// conditional tests, or one a file sets, is not literal; and what would
// stop make in some environment makes every value unknown. Each row was
// read by GNU make 4.4.1 with no environment and with FOO=1 (the review of
// #59, and the oracle's second run):
//
//   - an undefine inside a conditional leaves the old value, not literal,
//     for :=, ?=, += and export after it, as make removes it or not;
//   - an override sets a value no environment changes, while override +=
//     appends to what the command line may set;
//   - a line that expands to text errata cannot see may be anything;
//   - a colon in the part of the prerequisites errata sees makes the rule
//     a static pattern rule, and a ; in them starts the recipe;
//   - a conditional whose branches leave different rules open leaves a
//     tab line after it unknown;
//   - a shell expands each variable the environment may export, and a
//     conditional assignment keeps what it replaced for make to expand,
//     and a += to a variable only a conditional line set appends, where
//     make skips the line, to what the environment may set;
//   - a ; in prerequisites errata cannot see whole starts the recipe.
//
// Planted breaks: set storing a conditional undefine as an undefine;
// set giving override = a reason; set keeping an override undefine's
// override; setValue giving override += no reason; noColon leaving an
// unknown line a rule; rule passing over a colon in the expansion;
// expandedRecipe reading no ; in the expansion; close keeping the last
// branch's context; otherBranch keeping the first branch's context;
// exportable expanding exported variables alone; lookup expanding no
// alternative; appended keeping no alternative for a variable only a
// conditional line set; unknownRule passing a ; over.
func TestWhatTheEnvironmentChanges(t *testing.T) {
	undef := "X = 1\nifdef FOO\nundefine X\nendif\n"
	removed := "! [unless the undefine at Makefile:3 removes X, if the conditional at Makefile:2 reads it]"
	for _, c := range []struct{ text, variable, want string }{
		{undef + "Y := $(X)\n", "Y", "1@5" + removed},
		{undef + "X ?= 2\n", "X", "1@1" + removed},
		{undef + "X += 2\n", "X", "1 2@5" + removed},
		{undef + "export X\n", "X", "1@1" + removed},
		{"ifdef FOO\nundefine X\nendif\nX ?= 2\n", "X", "2@4! [unless the environment or make's defaults set X, which ?= keeps]"},
		{"override V = x\nV = y\n", "V", "x@1"},
		{"override undefine V\nV = 1\n", "V", "1@2"},
		{"override V := $(W)x\nW = 1\n", "V", "x@1! [as the environment or make's defaults set W, which no file read sets]"},
		{"V = a\noverride V += b\n", "V", "a b@2! [unless the command line sets V, which the override += at Makefile:2 appends to]"},
		{"V = 1\n$(FOO)\n", "V", "1@1! [the line at Makefile:2 expands as the environment or make's defaults set FOO, which no file read sets, which may make it a rule, an assignment, or a line make stops on]"},
		{"P := a:b$(FOO)\nt: $(P)\n\techo\nV = 1\n", "V", "1@4! [the static pattern rule at Makefile:2 has a pattern computed from what errata cannot see, which make may stop on]"},
		{"W = 0\nt: a\n\techo\nifdef FOO\nV = 1\nelse\nu:\nendif\n\tV = 2\n", "W", "0@1! [a line that starts with a tab after the conditional at Makefile:4 may be a recipe line or not, as the branch make reads may leave a rule open or not]"},
		{"A = $(eval V = 2)\nV = 1\nS := $(shell true)\n", "V", "1@2! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{"unexport A\nA = $(eval V = 2)\nV = 1\nS := $(shell true)\n", "V", "1@3"},
		{"X = $(eval V = 2)\nifdef FOO\nX := 1\nendif\nV = 1\nY := $(X)\n", "V", "1@5! [$(eval ...) at Makefile:6 can define any variable or rule]"},
		{"ifndef V3\nV2 :=\nendif\nV2 += ${V2}\nt3: $(V2)\nV4 = 1\n", "V4", "1@6! [the variable V2 may refer to itself at Makefile:5, which make stops on]"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q, %s:\n got %q\nwant %q", c.text, c.variable, got, c.want)
		}
	}
	for _, c := range []struct{ text, target, recipe, want string }{
		{"P = a;echo $$x\nt: $(P)\n", "t", "", "a@2"},
		{"P = a;echo $$x\nt: $(P)\n", "t", ".", "echo $x@2! [as make expands it when it runs the recipe of t]"},
		{"P = a;echo hi\nt: $(P)\n", "t", ".", "echo hi@2"},
		{"P := a;b$(FOO)\nt: $(P)\n\techo x\n", "t", ".", "b@2! [a ; in the prerequisites at Makefile:2 starts the recipe, and they expand as the environment or make's defaults set FOO, which no file read sets] | echo x@3! [a ; in the prerequisites at Makefile:2 starts the recipe, and they expand as the environment or make's defaults set FOO, which no file read sets]"},
		{"t: a\nifdef FOO\n\techo 1\nelse\nt: b\nendif\n", "t", "", "a@1 | b@5! [if the conditional at Makefile:2 reads this line]"},
		{"t: a\nifdef FOO\nV = 1\nelse\n\techo x\nendif\n", "t", ".", "echo x@5! [if the conditional at Makefile:2 reads this line]"},
	} {
		if got := strings.Join(targetCells(t, c.text, c.target, c.recipe), " | "); got != c.want {
			t.Errorf("%q, %s:\n got %q\nwant %q", c.text, c.target, got, c.want)
		}
	}
}
