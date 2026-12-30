package litparse

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// A call the parse reads as the mapping of its arguments carries its
// callee and its text, so a reader can tell os.getenv("X", "d") from
// Path("X", "d"); a literal and a computed value carry none. Planted
// break: call taking the callee after it moves past the (, which gave an
// empty callee.
func TestACallCarriesItsCalleeAndText(t *testing.T) {
	l, _ := core.LanguageNamed("python")
	tree, err := ParseMembers("f", l, []byte("a = os.getenv('X', 'd')\nb = Path ('x')\nc = 'lit'\nd = x + 1\nclass K:\n    e = Field(default=1)\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]Call{
		"a": {Callee: "os.getenv", Text: "os.getenv('X', 'd')"},
		"b": {Callee: "Path", Text: "Path ('x')"},
	} {
		if got, ok := tree.Called(tree.Root.Field[name]); !ok || got != want {
			t.Errorf("%s: Called gives %+v, %v, want %+v", name, got, ok, want)
		}
	}
	for _, name := range []string{"c", "d"} {
		if got, ok := tree.Called(tree.Root.Field[name]); ok {
			t.Errorf("%s: Called gives %+v, want no call", name, got)
		}
	}
	if got, ok := tree.Called(tree.Root.Field["K"].Field["e"]); !ok || got.Callee != "Field" {
		t.Errorf("a class member's call: Called gives %+v, %v, want the callee Field", got, ok)
	}
}
