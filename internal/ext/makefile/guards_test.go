package makefile

import (
	"strings"
	"testing"
)

// Each line that changes how make reads what follows, or can define
// anything, makes every value unknown: .POSIX, load, MFLAGS, $(guile ...).
// With .EXPORT_ALL_VARIABLES a variable a $(shell ...) expands that
// refers to itself does not stop GNU make 4.4.1 (the #59 verify-7 probes
// g1 to g3), so the line after the shell is read, while an eval in one
// makes every value unknown, and one unexport names is not expanded. An
// include past 64 levels stops make; inside a conditional, an include
// read after it, which errata no longer reads, makes every value
// unknown; and .EXTRA_PREREQS marks every prerequisite. Planted breaks, one for each row: special passing
// .POSIX over; directive passing load over; varName passing MFLAGS over;
// call reading guile as another function; special passing
// .EXPORT_ALL_VARIABLES over; exportable passing over an unexport;
// maxDepth of 2; include passing over an include after deep; prereqs
// passing .EXTRA_PREREQS over.
func TestLinesThatChangeTheRead(t *testing.T) {
	for _, c := range []struct{ text, variable, want string }{
		{".POSIX:\nV = 1\n", "V", "1@2! [Makefile:1 names .POSIX, which makes make read the lines after it otherwise]"},
		{"load x.so\nV = 1\n", "V", "1@2! [Makefile:1 loads an object, which can define any variable or function]"},
		{"MFLAGS = -k\nV = 1\n", "V", "1@2! [Makefile:1 sets MFLAGS, which changes how make reads the lines after it]"},
		{"V = 1\n$(guile (gmk-eval \"V = 2\"))\n", "V", "1@1! [$(guile ...) at Makefile:2 can define any variable or rule]"},
		{".EXPORT_ALL_VARIABLES:\nA = $(A)\nS := $(shell true)\nV = 1\n", "V", "1@4! [the shell at Makefile:3 runs while make reads, and a later line may read what it writes]"},
		{"A = $(A)\nS := $(shell true)\nV = 1\n", "V", "1@3! [the shell at Makefile:2 runs while make reads, and a later line may read what it writes]"},
		{"V = 1\nunexport A\nA = $(eval B = 1)\nS := $(shell true)\n", "V", "1@1"},
		{"V = 1\nA = $(eval B = 1)\nS := $(shell true)\n", "V", "1@1! [$(eval ...) at Makefile:3 can define any variable or rule]"},
		{"V = 1\n" + strings.Repeat("\n", 3) + "include Makefile\n", "V", "error: Makefile:5: includes nest deeper than 64"},
		{"V = 1\nifdef X\ninclude Makefile\ninclude Makefile\nendif\n", "U", "error: no file read sets U, and Makefile:4 includes Makefile after includes nested deeper than 64, past which errata reads no include"},
	} {
		if got := strings.Join(read(t, c.text, c.variable), " | "); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.text, got, c.want)
		}
	}
	if got := strings.Join(targetCells(t, ".EXTRA_PREREQS = x\nt: a\n", "t", ""), " | "); got != "a@2! [with the prerequisites .EXTRA_PREREQS at Makefile:1 adds]" {
		t.Errorf(".EXTRA_PREREQS: got %q", got)
	}
}
