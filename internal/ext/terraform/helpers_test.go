package terraform

import (
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// tb is what the helpers need of a test, so a property test's *rapid.T
// can call them too.
type tb = accepttest.T

// files is a request's files, path then data, in turn.
func files(pairs ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, accepttest.File(pairs[i], pairs[i+1]))
	}
	return out
}

// shown is each value of an extract reply as file:line=text, with
// " (not literal)" when it is marked so; or the reply's error or no_value
// as error: and no value:.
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
		out = append(out, s)
	}
	return out
}

// read is shown of the extract of spec, a JSON object, over fs.
func read(t tb, spec string, fs ...wire.File) string {
	return strings.Join(shown(ext.Extract(t, spec, fs...)), "\n")
}
