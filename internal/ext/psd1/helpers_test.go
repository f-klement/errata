package psd1

import (
	"strconv"
	"strings"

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
// [key] after it and "not literal" when it is not; a record's text is its
// fields as name=text, sorted; or the reply's error or no_value as error:
// and no value:.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		text := ""
		if v.Text != nil {
			text = *v.Text
		} else {
			var fs []string
			for _, p := range v.Data.Map {
				fs = append(fs, p.Key+"="+*p.Value.Scalar+"@"+strconv.Itoa(p.Value.Line))
			}
			text = "{" + strings.Join(fs, " ") + "}"
		}
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + text + " [" + *v.Key + "]"
		if v.NotLiteral {
			c += " not literal"
		}
		out = append(out, c)
	}
	return out
}

// cellsOf are the cells of the values the spec reads in one file c.psd1.
func cellsOf(t tb, spec, data string) []string {
	t.Helper()
	return cells(ext.Extract(t, spec, accepttest.File("c.psd1", data)))
}
