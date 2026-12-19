package makefile

import (
	"strings"
	"testing"
)

// $(if ...), $(or ...) and $(and ...) expand only the arguments make
// reaches, each stripped of its blanks first, so an $(error ...) in a
// branch make does not take stops nothing; where a variable errata cannot
// see decides the branch, the result is not literal, and what the other
// branches would stop on makes every value unknown. Arguments split at
// commas that no bracket of the call's own kind holds, and $(if ...)'s
// third takes the rest. Planted breaks: ifCall expanding both branches;
// orAnd taking a known empty argument as true; splitArgs splitting inside
// brackets; expandMaybe stopping the read where make may not.
func TestLazyFunctions(t *testing.T) {
	for _, c := range []struct{ text, variable, want string }{
		{"V = x\nCHECK := $(if $(V),,$(error V unset))\nW = 1\n", "W", "1@3"},
		{"V = x\nCHECK := $(if $(V),,$(error V unset))\n", "CHECK", "@2"},
		{"CHECK := $(if $(V),,$(error V unset))\nW = 1\n", "W", "1@2! [Makefile:1: make stops at $(error ...), if make expands it]"},
		{"V = x\nC := $(or $(V),$(error no))\n", "C", "x@2"},
		{"C := $(or $(V),$(error no))\nW = 1\n", "W", "1@2! [Makefile:1: make stops at $(error ...), if make expands it]"},
		{"C := $(and a,$(B),c)\n", "C", "@1! [as the environment or make's defaults set B, which no file read sets]"},
		{"C := $(and a, b)\n", "C", "b@1"},
		{"C := $(and a,,b)\n", "C", "@1"},
		{"C := $(if , a,b)\n", "C", "b@1"},
		{"C := $(if x, a ,b)\n", "C", " a @1"},
		{"C := $(or ,  ,c)\n", "C", "c@1"},
		{"E =\nC := $(or $(E),c)\n", "C", "c@2"},
		{"C := $(if a,(b,c),d)\n", "C", "(b,c)@1"},
		{"C := $(if ,a,b,c)\n", "C", "b,c@1"},
		{"C := ${if a,(b,c),d}\n", "C", "(b@1"},
		{"C := $(if a)\n", "C", "error: Makefile:1: $(if ...) with one argument, which make stops on"},
		{"X = $(if $(Y),$(X))\nZ := $(X)\nW = 1\n", "W", "1@3! [Makefile:2: the variable X refers to itself, which make stops on, if make expands it]"},
		{"Y = y\nX = $(if $(Y),$(X))\nZ := $(X)\n", "Z", "error: Makefile:3: the variable X refers to itself, which make stops on"},
		{"Y =\nX = $(if $(Y),$(X))\nZ := $(X)\n", "Z", "@3"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q, %s:\n got %q\nwant %q", c.text, c.variable, got, c.want)
		}
	}
}
