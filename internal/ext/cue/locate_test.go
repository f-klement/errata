package cue

import (
	"testing"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/parser"
)

// The literal of a disjunction is its default, marked with *, and only
// when the value is that default; of a conjunction, its one literal.
// Planted break: literal reading a disjunction's default when the value
// is not its default.
func TestALiteralIsTheDefaultOnlyForTheDefault(t *testing.T) {
	f, err := parser.ParseFile("x.cue", "a: *1 | 2\nb: >=1 & 7 & int\nc: 1 & 2\n")
	if err != nil {
		t.Fatal(err)
	}
	field := func(i int) ast.Node { return f.Decls[i] }
	if lit := literal(field(0), true); lit == nil || lit.Value != "1" {
		t.Fatalf("got %v, want the default 1", lit)
	}
	if lit := literal(field(0), false); lit != nil {
		t.Fatalf("got %s, want no literal for a value that is not the default", lit.Value)
	}
	if lit := literal(field(1), false); lit == nil || lit.Value != "7" {
		t.Fatalf("got %v, want the one literal 7", lit)
	}
	if lit := literal(field(2), false); lit != nil {
		t.Fatalf("got %s, want no literal among two", lit.Value)
	}
}
