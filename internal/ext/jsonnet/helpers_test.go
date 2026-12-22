package jsonnet

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, through errata's acceptance of its
// replies.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// opts are the optional members of a spec.
type opts struct {
	jpath   []string
	imports []string
	tla     []string // name, value pairs; non-nil for tla: {}
	extVars []string // name, value pairs
}

// specOf is a spec of path, with o's members when set.
func specOf(p string, o opts) string {
	m := map[string]any{"path": p}
	if o.jpath != nil {
		m["jpath"] = o.jpath
	}
	if o.imports != nil {
		m["imports"] = o.imports
	}
	if o.tla != nil {
		m["tla"] = pairs(o.tla)
	}
	if o.extVars != nil {
		m["ext_vars"] = pairs(o.extVars)
	}
	out, _ := json.Marshal(m)
	return string(out)
}

// pairs is a map field as a request carries it, from name, value pairs.
func pairs(kv []string) []wire.KeyValue {
	out := []wire.KeyValue{}
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, wire.KeyValue{Key: kv[i], Value: kv[i+1]})
	}
	return out
}

// cells is a reply as lines: each value as file:line=text, with " key k"
// after it; or "no value: why"; or "error: why".
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		if v.Key != nil {
			c += " key " + *v.Key
		}
		out = append(out, c)
	}
	return out
}

// files is the files of a request, each path then its text.
func files(pathsAndTexts ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pathsAndTexts); i += 2 {
		out = append(out, accepttest.File(pathsAndTexts[i], pathsAndTexts[i+1]))
	}
	return out
}

// read is the cells of an extract of spec over fs.
func read(t *testing.T, spec string, fs ...wire.File) []string {
	t.Helper()
	return cells(ext.Extract(t, spec, fs...))
}

// want fails t unless got is want.
func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// wantContains fails t unless got is one cell holding each of parts.
func wantContains(t *testing.T, got []string, parts ...string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %q, want one cell", got)
	}
	for _, p := range parts {
		if !strings.Contains(got[0], p) {
			t.Fatalf("got %q, want it to hold %q", got[0], p)
		}
	}
}
