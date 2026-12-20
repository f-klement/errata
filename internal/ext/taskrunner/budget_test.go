package taskrunner

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// doubling is a ninja file whose binding xN is x(N-1) twice, n deep, and
// a build edge whose output is the last: ninja would evaluate 2^n bytes.
func doubling(n int) string {
	var b strings.Builder
	b.WriteString("x0 = ab\n")
	for i := 1; i <= n; i++ {
		prev := "$x" + strconv.Itoa(i-1)
		b.WriteString("x" + strconv.Itoa(i) + " = " + prev + prev + "\n")
	}
	b.WriteString("build $x" + strconv.Itoa(n) + ": phony\n")
	return b.String()
}

// An output whose value doubles at each of 60 bindings is refused once it
// passes ninjaMaxValue, within a second of CPU time, where evaluating it
// would take 2^61 bytes (extracttest.WithinTime). Planted break: eval
// leaving out the check of ninjaMaxValue.
func TestANinjaValueThatDoublesIsRefusedInTime(t *testing.T) {
	src := doubling(60)
	extracttest.WithinTime(t, time.Second, func() {
		expectCells(t, ninjaVar("x0", ""), "error: evaluates to more than 1048576 bytes", accepttest.File("build.ninja", src))
	}, nil)
}

// An expression nested deeper than just's parser takes is refused within a
// second of CPU time, and one level less is read. Planted break:
// parseExpression leaving out the check of justMaxDepth.
func TestAJustExpressionNestedTooDeepIsRefusedInTime(t *testing.T) {
	nested := func(n int) string {
		return "v := " + strings.Repeat("(", n) + "'x'" + strings.Repeat(")", n) + "\n"
	}
	extracttest.WithinTime(t, time.Second, func() {
		expectCells(t, justVar("v"), "error: ", accepttest.File("justfile", nested(100000)))
	}, nil)
	expectCells(t, justVar("v"), "justfile:1="+nested(justMaxDepth - 2)[5:len(nested(justMaxDepth-2))-1]+" (not literal)", accepttest.File("justfile", nested(justMaxDepth-2)))
}
