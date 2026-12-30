package nix

import (
	"strconv"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// tb is what the helpers need of a test, so a property test's *rapid.T
// can call them too.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

// cells are the values of an extract reply, each as file:line=text, with
// [key] after it, (condition) when it has one and "not literal" when it is
// not, or the reply's error or no_value as error: and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text + " [" + *v.Key + "]"
		if v.Condition != nil {
			c += " (" + *v.Condition + ")"
		}
		if v.NotLiteral {
			c += " not literal"
		}
		out = append(out, c)
	}
	return out
}

// cellsIn are the cells of the values the spec reads in the file path.
func cellsIn(t tb, spec, path, data string) []string {
	t.Helper()
	return cells(ext.Extract(t, spec, accepttest.File(path, data)))
}

// cellsOf are the cells of the values the spec reads in one file
// default.nix.
func cellsOf(t tb, spec, data string) []string {
	t.Helper()
	return cellsIn(t, spec, "default.nix", data)
}
