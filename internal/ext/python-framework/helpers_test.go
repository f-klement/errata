package pyframework

import (
	"slices"
	"strconv"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// shown are the values of an extract reply, each as file:line=text, with
// (not literal) after one that is and [condition] after one that has a
// condition, or the reply's error or no_value as error: and no value:.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s += " (not literal)"
		}
		if v.Condition != nil {
			s += " [" + *v.Condition + "]"
		}
		out = append(out, s)
	}
	return out
}

// files are a request's files from path, text pairs.
func files(pairs ...string) []wire.File {
	out := make([]wire.File, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, accepttest.File(pairs[i], pairs[i+1]))
	}
	return out
}

// expect is one case of a table: a spec, the request's files as path,
// text pairs, and the reply shown as shown shows it.
type expect struct {
	spec  string
	files []string
	want  []string
}

// run checks each case of a table.
func run(t *testing.T, cases []expect) {
	t.Helper()
	for _, c := range cases {
		got := shown(ext.Extract(t, c.spec, files(c.files...)...))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s\n got  %q\n want %q", c.spec, got, c.want)
		}
	}
}
